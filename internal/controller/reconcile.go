package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

const finalizer = "oce.openclaw.dev/finalizer"

type reconciler struct {
	client.Client
	namespace string
	prototype client.Object
	direct    client.Reader
	poll      time.Duration
	newAPI    func(oce.Options) (*oce.Client, error)
}

// One session owns a single fresh Kubernetes observation and its remote client.
type session struct {
	*reconciler
	ctx           context.Context
	obj           client.Object
	status        *api.ResourceStatus
	managed       *api.ManagedSpec
	namespaceRef  string
	conn          *api.OCEConnection
	access        *core.Secret
	remote        *oce.Client
	deleting      bool
	checkpointed  bool
	checkpointErr error
	pollAfter     time.Duration
	policyProof   string
	policyStopped bool
}

type issue struct{ reason, message string }

func (i issue) Error() string          { return i.message }
func problem(reason, msg string) error { return issue{reason, msg} }

var (
	replacement = problem("ReplacementRequired", "Restore the original identity or create a separate declaration.")
	conflict    = problem("Conflict", "A resource with this name already exists. Verify ownership and specify adoptID.")
	mismatch    = problem("ReferenceMismatch", "Use references with the same connection and remote namespace.")
	pendingRef  = problem("DependencyNotReady", "Check that the referenced declaration exists and is Ready in this Kubernetes namespace.")
	unknown     = problem("AdmissionUnknown", "Verify the previous operation with an administrator before clearing its pending status.")
	deleting    = problem("Deleting", "Waiting for the remote resource to disappear.")
	observing   = problem("Progressing", "Waiting for the next remote observation.")
)

func fields(o client.Object) (*api.ResourceStatus, *api.ManagedSpec, string) {
	switch v := o.(type) {
	case *api.OCEConnection:
		return &v.Status, nil, ""
	case *api.OceNetworkPolicyCeiling:
		return &v.Status, &v.Spec.ManagedSpec, ""
	case *api.OceNamespace:
		return &v.Status, &v.Spec.ManagedSpec, ""
	case *api.OceConnectionTemplate:
		return &v.Status, &v.Spec.ManagedSpec, v.Spec.NamespaceRef.Name
	case *api.OceCredentialSource:
		return &v.Status, &v.Spec.ManagedSpec, v.Spec.NamespaceRef.Name
	case *api.OcePluginRelease:
		return &v.Status, &v.Spec.ManagedSpec, v.Spec.NamespaceRef.Name
	case *api.OceAgent:
		return &v.Status, &v.Spec.ManagedSpec, v.Spec.NamespaceRef.Name
	default:
		panic("unregistered resource type")
	}
}

func (r *reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.namespace {
		return ctrl.Result{}, nil
	}
	obj := reflect.New(reflect.TypeOf(r.prototype).Elem()).Interface().(client.Object)
	if err := r.Get(ctx, req.NamespacedName, obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	s := &session{reconciler: r, ctx: ctx, obj: obj, deleting: !obj.GetDeletionTimestamp().IsZero(), pollAfter: r.poll}
	if s.deleting && !controllerutil.ContainsFinalizer(obj, finalizer) {
		return ctrl.Result{}, nil
	}
	if !s.deleting && controllerutil.AddFinalizer(obj, finalizer) {
		if err := r.Update(ctx, obj); err != nil {
			return ctrl.Result{}, err
		}
	}
	s.status, s.managed, s.namespaceRef = fields(obj)
	before := s.status.DeepCopy()
	err := s.sync()
	if s.remote != nil {
		s.remote.CloseIdleConnections()
	}
	if s.checkpointErr != nil {
		// A failed admission checkpoint has an unknown persistence outcome.
		// Never persist the mutated in-memory intent a second time.
		return ctrl.Result{}, s.checkpointErr
	}
	if s.deleting && err == nil {
		controllerutil.RemoveFinalizer(obj, finalizer)
		return ctrl.Result{}, r.Update(ctx, obj)
	}
	s.condition(err)
	if s.checkpointed || !reflect.DeepEqual(before, s.status) {
		if err := r.Status().Update(ctx, obj); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: s.pollAfter}, nil
}

func (s *session) condition(err error) {
	s.networkCondition()
	condition := metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready", Message: "The declared state matches the remote observation.", ObservedGeneration: s.obj.GetGeneration()}
	if s.managed == nil {
		condition.Message = "Authenticated namespace probe succeeded. Server revision is unverified."
	}
	if err != nil {
		condition.Status = metav1.ConditionFalse
		var i issue
		switch {
		case errors.As(err, &i):
			condition.Reason, condition.Message = i.reason, i.message
		case errors.Is(err, oce.ErrConflict) && s.deleting:
			condition.Reason, condition.Message = "DeletionBlocked", "Resolve remote dependencies or conflicts before deletion."
		case errors.Is(err, oce.ErrConflict):
			condition.Reason, condition.Message = "Conflict", "Check ownership, concurrent changes and remote dependencies."
		case errors.Is(err, oce.ErrUnauthorized), errors.Is(err, oce.ErrForbidden):
			condition.Reason, condition.Message = "AccessDenied", "Check the API key and OCE grants."
		case errors.Is(err, oce.ErrUnsupported):
			condition.Reason, condition.Message = "Unsupported", "The configured API profile does not support this operation."
		case errors.Is(err, oce.ErrNotFound):
			condition.Reason, condition.Message = "RemoteNotFound", "Verify the bound remote identity and API key scope before recovery."
		case errors.Is(err, oce.ErrInvalid):
			condition.Reason, condition.Message = "InvalidSpec", "Check the resource fields and OCE API requirements."
		case errors.Is(err, oce.ErrProtocol):
			condition.Reason, condition.Message = "InvalidResponse", "Verify server compatibility and the returned resource identity."
		default:
			condition.Reason, condition.Message = "ObservationFailed", "Check connectivity, TLS trust and Kubernetes references."
		}
	}
	s.status.ObservedGeneration = s.obj.GetGeneration()
	meta.SetStatusCondition(&s.status.Conditions, condition)
}

func (s *session) get(name string, o client.Object) error {
	if name == "" {
		return pendingRef
	}
	if err := s.Get(s.ctx, client.ObjectKey{Namespace: s.namespace, Name: name}, o); err != nil {
		return pendingRef
	}
	return nil
}

func (s *session) sync() error {
	if _, ceiling := s.obj.(*api.OceNetworkPolicyCeiling); ceiling && s.deleting {
		return problem("DeletionBlocked", "The installation ceiling cannot be deleted. Removing this declaration would leave it unmanaged.")
	}
	if s.deleting && s.managed != nil && s.status.RemoteID == "" && !s.status.ConfigurationOwned && s.status.PendingOperation == "" {
		// A never-bound declaration has no remote cleanup to perform.
		return s.checkDependents()
	}
	if s.managed == nil {
		s.conn = s.obj.(*api.OCEConnection)
	} else {
		if s.managed.Suspend {
			return problem("Suspended", "Resume this declaration to reconcile remote changes.")
		}
		s.conn = &api.OCEConnection{}
		if err := s.get(s.managed.ConnectionRef.Name, s.conn); err != nil {
			return err
		}
	}
	c := s.conn
	if c.Spec.PollInterval != nil && c.Spec.PollInterval.Duration > 0 {
		s.pollAfter = c.Spec.PollInterval.Duration
	}
	if c.Spec.Suspend {
		return problem("Suspended", "Remote writes are paused on this connection.")
	}
	if s.deleting {
		if err := s.checkDependents(); err != nil {
			return err
		}
		if s.managed == nil {
			return nil
		} // No remote installation is ever deleted.
	}
	if !s.deleting && !c.DeletionTimestamp.IsZero() {
		return pendingRef
	}
	if c.Spec.ExpectedServerCommit != "" {
		return problem("Unsupported", "The API cannot verify expectedServerCommit. No writes are permitted.")
	}
	endpoint := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(c.Spec.URL), "/"), ":443"))))
	st := s.status
	if st.ConnectionUID != "" && (st.ConnectionUID != c.UID || st.EndpointHash != endpoint) {
		return replacement
	}
	if c.UID == "" {
		return pendingRef
	}
	st.ConnectionUID, st.EndpointHash = c.UID, endpoint
	if s.managed != nil && st.RemoteID != "" && s.managed.AdoptID != "" && st.RemoteID != s.managed.AdoptID {
		return replacement
	}
	if s.namespaceRef != "" {
		ns := &api.OceNamespace{}
		if err := s.get(s.namespaceRef, ns); err != nil {
			return err
		}
		if ns.Spec.ConnectionRef.Name != c.Name || ns.Status.ConnectionUID != c.UID || ns.Status.EndpointHash != endpoint {
			return mismatch
		}
		if st.RemoteNamespaceID != "" && st.RemoteNamespaceID != ns.Status.RemoteID {
			return replacement
		}
		if ns.Status.RemoteID == "" || (!s.deleting && !isReady(ns)) {
			return pendingRef
		}
		st.RemoteNamespaceID = ns.Status.RemoteID
	}
	if s.managed != nil && s.id() != "" {
		if err := s.checkOwnership(); err != nil {
			return err
		}
	}
	if _, ok := s.obj.(*api.OcePluginRelease); ok {
		return problem("Unsupported", "This API cannot observe or remove published plugins. Select a published occ-import ID pinned by its digest on the agent.")
	}
	if err := s.connect(); err != nil {
		return err
	}
	if strings.HasPrefix(st.PendingOperation, "Create") {
		return unknown
	}
	switch o := s.obj.(type) {
	case *api.OCEConnection:
		if o.Spec.ProbeNamespaceID != "" {
			_, err := s.remote.GetNamespace(s.ctx, o.Spec.ProbeNamespaceID)
			return err
		}
		_, err := s.remote.ListNamespaces(s.ctx)
		return err
	case *api.OceNetworkPolicyCeiling:
		return s.syncCeiling(o.Spec)
	case *api.OceNamespace:
		return s.syncNamespace(o.Spec)
	case *api.OceConnectionTemplate:
		return s.syncTemplate(o.Spec)
	case *api.OceCredentialSource:
		return s.syncSource(o.Spec)
	case *api.OceAgent:
		return s.syncAgent(o.Spec)
	}
	return oce.ErrUnsupported
}

func (s *session) secret(ref api.KeyReference) (*core.Secret, []byte, error) {
	sec := &core.Secret{}
	if s.get(ref.Name, sec) != nil || len(sec.Data[ref.Key]) == 0 {
		return nil, nil, problem("SecretUnavailable", "Provide a nonempty key in the referenced local Secret.")
	}
	return sec, sec.Data[ref.Key], nil
}
func (s *session) connect() error {
	spec := s.conn.Spec
	secret, key, err := s.secret(spec.APIKeySecretRef)
	if err != nil {
		return err
	}
	s.access = secret
	if s.deleting {
		if err := s.pinDeletionKey(); err != nil {
			return err
		}
	}
	opts := oce.Options{URL: spec.URL, APIKey: string(key)}
	if spec.CASecretRef != nil {
		_, opts.CAPEM, err = s.secret(*spec.CASecretRef)
		if err != nil {
			return err
		}
	}
	s.remote, err = s.newAPI(opts)
	if err != nil {
		return problem("InvalidConnection", "Check the HTTPS origin, API key and CA bundle.")
	}
	return nil
}

// A changed API key may turn a formerly readable resource into a 404.
func (s *session) pinDeletionKey() error {
	st, key, selector := s.status, s.access, s.conn.Spec.APIKeySecretRef.Key
	if st.DeletionSecretUID != "" && (st.DeletionSecretUID != key.UID || st.DeletionSecretResourceVersion != key.ResourceVersion || st.DeletionSecretKey != selector) {
		return problem("DeletionBlocked", "The API key Secret changed during deletion. Verify access and deletion status before resetting the deletion credential metadata.")
	}
	st.DeletionSecretUID, st.DeletionSecretResourceVersion, st.DeletionSecretKey = key.UID, key.ResourceVersion, selector
	return nil
}

// Checkpoint before POST. A crash, transport error or malformed success leaves
// durable intent, so a later reconcile cannot blindly repeat the operation.
func (s *session) begin(op string) error {
	s.status.PendingOperation = op
	return s.checkpoint()
}
func (s *session) checkpoint() error {
	s.checkpointed = true
	s.condition(observing)
	s.checkpointErr = s.Status().Update(s.ctx, s.obj)
	return s.checkpointErr
}
func (s *session) admitted(err error) error {
	if uncertainAdmission(err) {
		return unknown
	}
	s.status.PendingOperation = ""
	return err
}
func uncertainAdmission(err error) bool {
	if err == nil || err == oce.ErrInvalid {
		return false
	}
	var e *oce.HTTPError
	return !errors.As(err, &e) || e.Code == "UNKNOWN_OUTCOME" || e.Status < 400 || e.Status >= 500 || e.Status == 408
}
func (s *session) id() string {
	if s.status.RemoteID != "" {
		return s.status.RemoteID
	}
	return s.managed.AdoptID
}

// A 404 can mask a change of permission. Require an accepted DELETE or an
// observed deleting state before treating a subsequent exact-ID 404 as absence.
func (s *session) absent(operation string) error {
	if s.status.PendingOperation != operation {
		return problem("DeletionBlocked", "The API can hide inaccessible resources. Verify the bound identity and restore access before completing deletion.")
	}
	return nil
}
func (s *session) waitAfterDelete(operation string, err error) error {
	if err != nil {
		return err
	}
	s.status.PendingOperation = operation
	return deleting
}
