package controller

import (
	"context"
	"reflect"
	"time"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

type registration struct {
	obj          client.Object
	list         client.ObjectList
	dependencies []client.Object
}

var kinds = []registration{
	{&api.OCEConnection{}, &api.OCEConnectionList{}, []client.Object{&core.Secret{}}},
	{&api.OceNetworkPolicyCeiling{}, &api.OceNetworkPolicyCeilingList{}, []client.Object{&api.OCEConnection{}}},
	{&api.OceNamespace{}, &api.OceNamespaceList{}, []client.Object{&api.OCEConnection{}}},
	{&api.OceConnectionTemplate{}, &api.OceConnectionTemplateList{}, []client.Object{&api.OCEConnection{}, &api.OceNamespace{}}},
	{&api.OceCredentialSource{}, &api.OceCredentialSourceList{}, []client.Object{&api.OCEConnection{}, &api.OceNamespace{}, &api.OceConnectionTemplate{}, &core.Secret{}}},
	{&api.OcePluginRelease{}, &api.OcePluginReleaseList{}, []client.Object{&api.OCEConnection{}, &api.OceNamespace{}, &core.ConfigMap{}}},
	{&api.OceAgent{}, &api.OceAgentList{}, []client.Object{&api.OCEConnection{}, &api.OceNamespace{}, &api.OceCredentialSource{}, &api.OcePluginRelease{}, &core.ConfigMap{}}},
}

// SetupControllers registers the namespaced controllers. Primary status
// updates do not shorten the fixed poll, but do notify dependent declarations.
func SetupControllers(mgr ctrl.Manager, namespace string, poll time.Duration) error {
	if _, err := ManagerOptions(namespace, poll); err != nil {
		return err
	}
	filter := predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() || !e.ObjectOld.GetDeletionTimestamp().Equal(e.ObjectNew.GetDeletionTimestamp()) || !reflect.DeepEqual(e.ObjectOld.GetFinalizers(), e.ObjectNew.GetFinalizers())
	}}
	for _, k := range kinds {
		r := &reconciler{Client: mgr.GetClient(), direct: mgr.GetAPIReader(), prototype: k.obj, namespace: namespace, poll: poll, newAPI: oce.New}
		b := ctrl.NewControllerManagedBy(mgr).For(k.obj, builder.WithPredicates(filter))
		for _, dep := range k.dependencies {
			b = b.Watches(dep, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []ctrl.Request {
				requests, err := consumers(ctx, r.Client, k, o)
				if err != nil {
					ctrl.LoggerFrom(ctx).Error(err, "cannot list dependent declarations")
				}
				return requests
			}))
		}
		if err := b.Complete(r); err != nil {
			return err
		}
	}
	return nil
}

func isReady(o client.Object) bool {
	st, _, _ := fields(o)
	return o.GetDeletionTimestamp().IsZero() && st.RemoteID != "" && st.ObservedGeneration == o.GetGeneration() && meta.IsStatusConditionTrue(st.Conditions, "Ready")
}

func (s *session) reference(name string, o client.Object) (string, error) {
	if err := s.get(name, o); err != nil {
		return "", err
	}
	st, m, ns := fields(o)
	if m.ConnectionRef.Name != s.conn.Name || ns != s.namespaceRef || st.ConnectionUID != s.conn.UID || st.EndpointHash != s.status.EndpointHash || st.RemoteNamespaceID != s.status.RemoteNamespaceID {
		return "", mismatch
	}
	if m.Suspend || !isReady(o) {
		return "", pendingRef
	}
	return st.RemoteID, nil
}

func (s *session) ownershipReader() client.Reader {
	if s.direct != nil {
		return s.direct
	}
	return s.Client
}

// The controller processes one object of a given kind at a time. A direct
// list avoids missing the previous reconcile's claim while its cache catches
// up. OCE exposes no cross-installation ownership or reservation primitive.
func (s *session) checkOwnership() error {
	reader := s.ownershipReader()
	for _, kind := range kinds {
		if reflect.TypeOf(kind.obj) != reflect.TypeOf(s.obj) {
			continue
		}
		list := kind.list.DeepCopyObject().(client.ObjectList)
		if err := reader.List(s.ctx, list, client.InNamespace(s.namespace)); err != nil {
			return err
		}
		peers, err := meta.ExtractList(list)
		if err != nil {
			return err
		}
		for _, peer := range peers {
			other := peer.(client.Object)
			if other.GetName() == s.obj.GetName() {
				continue
			}
			status, _, _ := fields(other)
			// The installation UUID identifies the singleton even through
			// different origins pointing at the same installation.
			_, ceiling := s.obj.(*api.OceNetworkPolicyCeiling)
			if status.RemoteID != s.id() || (!ceiling && status.EndpointHash != s.status.EndpointHash) {
				continue
			}
			if s.namespaceRef == "" || status.RemoteNamespaceID == s.status.RemoteNamespaceID {
				return problem("OwnershipConflict", "Another declaration already owns this remote identity. Resolve the duplicate claim before continuing.")
			}
		}
	}
	return nil
}
func (s *session) checkDependents() error {
	for _, k := range kinds {
		for _, dep := range k.dependencies {
			if reflect.TypeOf(dep) != reflect.TypeOf(s.obj) {
				continue
			}
			items, err := consumers(s.ctx, s.ownershipReader(), k, s.obj)
			if err != nil || len(items) > 0 {
				return problem("DeletionBlocked", "Remove dependent declarations and verify list permissions before deleting this resource.")
			}
		}
	}
	return nil
}
func consumers(ctx context.Context, c client.Reader, k registration, dep client.Object) ([]ctrl.Request, error) {
	l := k.list.DeepCopyObject().(client.ObjectList)
	if err := c.List(ctx, l, client.InNamespace(dep.GetNamespace())); err != nil {
		return nil, err
	}
	items, err := meta.ExtractList(l)
	if err != nil {
		return nil, err
	}
	var out []ctrl.Request
	for _, item := range items {
		o := item.(client.Object)
		if references(o, dep) {
			out = append(out, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(o)})
		}
	}
	return out, nil
}

func references(o, dep client.Object) bool {
	if o.GetNamespace() != dep.GetNamespace() {
		return false
	}
	name := dep.GetName()
	st, m, ns := fields(o)
	// A rejected spec move does not release the old target. Protect claims
	// and in-flight admissions until the declaration completes cleanup.
	bound := st.RemoteID != "" || st.ConfigurationOwned || st.PendingOperation != ""
	switch target := dep.(type) {
	case *api.OCEConnection:
		return m != nil && (m.ConnectionRef.Name == name || bound && st.ConnectionUID != "" && st.ConnectionUID == target.UID)
	case *api.OceNamespace:
		return ns == name || bound && st.RemoteNamespaceID != "" && st.RemoteNamespaceID == target.Status.RemoteID && st.ConnectionUID == target.Status.ConnectionUID
	}
	switch v := o.(type) {
	case *api.OCEConnection:
		return v.Spec.APIKeySecretRef.Name == name || (v.Spec.CASecretRef != nil && v.Spec.CASecretRef.Name == name)
	case *api.OceCredentialSource:
		switch dep.(type) {
		case *core.Secret:
			return v.Spec.SecretRef != nil && v.Spec.SecretRef.Name == name
		case *api.OceConnectionTemplate:
			return v.Spec.ConnectionTemplateRef != nil && v.Spec.ConnectionTemplateRef.Name == name
		}
	case *api.OcePluginRelease:
		ref := v.Spec.Source.ArchiveConfigMapKeyRef
		return ref != nil && ref.Name == name
	case *api.OceAgent:
		switch dep.(type) {
		case *core.ConfigMap:
			for _, file := range v.Spec.WorkspaceFiles {
				if file.ConfigMapKeyRef != nil && file.ConfigMapKeyRef.Name == name {
					return true
				}
			}
		case *api.OcePluginRelease:
			for _, plugin := range v.Spec.Plugins {
				if plugin.PluginReleaseRef != nil && plugin.PluginReleaseRef.Name == name {
					return true
				}
			}
		case *api.OceCredentialSource:
			if v.Spec.HarnessCredentialSourceRef != nil && v.Spec.HarnessCredentialSourceRef.Name == name {
				return true
			}
			for _, source := range v.Spec.CredentialSources {
				if source.SourceRef.Name == name {
					return true
				}
			}
		}
	}
	return false
}
