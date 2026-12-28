package controller

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

const (
	uuid       = "01234567-0123-4123-8123-0123456789ab"
	nsID       = "ns_" + uuid
	sourceID   = "cs_" + uuid
	agentID    = "agt_" + uuid
	cfgID      = "cfg_" + uuid
	revID      = "rev_" + uuid
	root       = "/namespaces/" + nsID
	agentPath  = root + "/agents/" + agentID
	sourcePath = root + "/credential-sources/" + sourceID
	cfgPath    = root + "/configurations/" + cfgID
)

type response struct {
	route  string
	status int
	data   any
	check  func(map[string]any)
}
type fixture struct {
	t *testing.T
	client.Client
	conn     *api.OCEConnection
	ns       *api.OceNamespace
	expected chan response
}

func metadata(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: "test", Name: name, UID: types.UID(name), Generation: 1}
}
func managed() api.ManagedSpec {
	return api.ManagedSpec{ConnectionRef: api.LocalReference{Name: "connection"}}
}
func remoteNS() oce.Namespace { return oce.Namespace{ID: nsID, Name: "project", Status: "ready"} }
func setup(t *testing.T, objects ...client.Object) *fixture {
	t.Helper()
	f := &fixture{t: t, expected: make(chan response, 100)}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "fixture-key" {
			t.Error("missing authentication")
		}
		route := r.Method + " " + r.URL.RequestURI()
		select {
		case step := <-f.expected:
			if route != step.route {
				t.Errorf("unexpected %s, wanted %s", route, step.route)
				w.WriteHeader(500)
				return
			}
			if step.check != nil {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				step.check(body)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(step.status)
			if step.status >= 400 {
				io.WriteString(w, `{"error":{"message":"private-remote-error"}}`)
				return
			}
			if step.status != 204 {
				if err := json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"requestId": "req_" + uuid, "nextCursor": nil}, "data": step.data}); err != nil {
					t.Error(err)
				}
			}
		default:
			t.Errorf("unexpected network operation %s", route)
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(func() {
		server.Close()
		if n := len(f.expected); n != 0 {
			t.Errorf("%d missing HTTP calls, first %s", n, (<-f.expected).route)
		}
	})
	scheme := runtime.NewScheme()
	if err := core.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := api.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	f.conn = &api.OCEConnection{ObjectMeta: metadata("connection"), Spec: api.OCEConnectionSpec{URL: server.URL, APIKeySecretRef: api.KeyReference{Name: "access", Key: "key"}, CASecretRef: &api.KeyReference{Name: "access", Key: "ca"}, PollInterval: &metav1.Duration{Duration: 17 * time.Second}}}
	key := &core.Secret{ObjectMeta: metadata("access"), Data: map[string][]byte{"key": []byte("fixture-key"), "ca": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})}}
	f.ns = &api.OceNamespace{ObjectMeta: metadata("ns"), Spec: api.OceNamespaceSpec{ManagedSpec: managed(), Name: "project"}}
	f.ns.Spec.AdoptID = nsID
	objects = append(objects, f.conn, key, f.ns)
	f.Client = fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&api.OCEConnection{}, &api.OceNamespace{}, &api.OceCredentialSource{}, &api.OceAgent{}, &api.OceConnectionTemplate{}, &api.OcePluginRelease{}, &api.OceNetworkPolicyCeiling{}).WithObjects(objects...).Build()
	return f
}
func (f *fixture) expect(route string, status int, data any, check ...func(map[string]any)) {
	s := response{route: route, status: status, data: data}
	if len(check) > 0 {
		s.check = check[0]
	}
	f.expected <- s
}
func (f *fixture) save(o client.Object) {
	f.t.Helper()
	if err := f.Update(context.Background(), o); err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) run(o client.Object) ctrl.Result {
	f.t.Helper()
	r := &reconciler{Client: f.Client, namespace: "test", prototype: o, poll: time.Minute, newAPI: oce.New}
	key := client.ObjectKeyFromObject(o)
	result, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	if err != nil {
		f.t.Fatal(err)
	}
	if err = f.Get(context.Background(), key, o); err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return result
}
func readyReason(t *testing.T, s api.ResourceStatus, want string) {
	t.Helper()
	v := meta.FindStatusCondition(s.Conditions, "Ready")
	if v == nil || v.Reason != want || (v.Status == metav1.ConditionTrue) != (want == "Ready") {
		t.Fatalf("wanted %s, got %+v", want, v)
	}
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "private-") {
		t.Fatal("sensitive data in status")
	}
}
func (f *fixture) bootstrap() {
	f.t.Helper()
	f.expect("GET /namespaces", 200, []oce.Namespace{remoteNS()})
	f.run(f.conn)
	readyReason(f.t, f.conn.Status, "Ready")
	f.expect("GET "+root, 200, remoteNS())
	if got := f.run(f.ns); got.RequeueAfter != 17*time.Second {
		f.t.Error("connection poll override ignored")
	}
	readyReason(f.t, f.ns.Status, "Ready")
	if f.ns.Status.RemoteID != nsID || len(f.ns.Finalizers) != 1 {
		f.t.Fatal("missing adopted identity or finalizer")
	}
}
func TestAdoptAndPinConnection(t *testing.T) {
	f := setup(t)
	f.bootstrap()
	f.conn.Spec.URL = "https://different.invalid"
	f.save(f.conn)
	f.run(f.ns)
	readyReason(t, f.ns.Status, "ReplacementRequired")
}
func TestNameConflictAndIdentityMismatch(t *testing.T) {
	f := setup(t)
	f.ns.Spec.AdoptID = ""
	f.save(f.ns)
	f.expect("GET /namespaces", 200, []oce.Namespace{remoteNS()})
	f.run(f.ns)
	readyReason(t, f.ns.Status, "Conflict")
	f.ns.Spec.AdoptID = nsID
	f.ns.Spec.Name = "different"
	f.save(f.ns)
	f.expect("GET "+root, 200, remoteNS())
	f.run(f.ns)
	readyReason(t, f.ns.Status, "ReplacementRequired")
	if f.ns.Status.RemoteID != "" {
		t.Fatal("adopted a conflicting identity")
	}
}
func TestConnectionAndNamespaceDeletionGuards(t *testing.T) {
	f := setup(t)
	f.bootstrap()
	for _, o := range []client.Object{f.conn, f.ns} {
		if err := f.Delete(context.Background(), o); err != nil {
			t.Fatal(err)
		}
	}
	f.run(f.conn)
	readyReason(t, f.conn.Status, "DeletionBlocked")
	f.expect("GET "+root, 200, remoteNS())
	f.run(f.ns)
	readyReason(t, f.ns.Status, "DeletionBlocked")
}
func source() *api.OceCredentialSource {
	c := &api.OceCredentialSource{ObjectMeta: metadata("source"), Spec: api.OceCredentialSourceSpec{ManagedSpec: managed(), NamespaceRef: api.LocalReference{Name: "ns"}, Name: "credential"}}
	c.Spec.AdoptID = sourceID
	return c
}
func remoteSource() map[string]any {
	return map[string]any{"id": sourceID, "namespaceId": nsID, "name": "credential", "state": "ready", "type": "static", "config": map[string]string{}}
}
func TestSuspendedDeletionAndConflict(t *testing.T) {
	c := source()
	f := setup(t, c)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	readyReason(t, c.Status, "Ready")
	c.Spec.Suspend = true
	f.save(c)
	if err := f.Delete(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.run(c)
	readyReason(t, c.Status, "Suspended")
	c.Spec.Suspend = false
	f.save(c)
	f.conn.Spec.Suspend = true
	f.save(f.conn)
	f.run(c)
	readyReason(t, c.Status, "Suspended")
	f.conn.Spec.Suspend = false
	f.save(f.conn)
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.expect("DELETE "+sourcePath, 409, nil)
	f.run(c)
	readyReason(t, c.Status, "DeletionBlocked")
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.expect("DELETE "+sourcePath, 204, nil)
	f.run(c)
	if len(c.Finalizers) == 0 {
		t.Fatal("removed finalizer before confirmed absence")
	}
	f.expect("GET "+sourcePath, 404, nil)
	f.run(c)
	if err := f.Get(context.Background(), client.ObjectKeyFromObject(c), c); !apierrors.IsNotFound(err) {
		t.Fatalf("still finalized: %v", err)
	}
}
func TestSecretRotation(t *testing.T) {
	c := source()
	c.Spec.AdoptID = ""
	c.Spec.SecretRef = &api.KeyReference{Name: "token", Key: "k"}
	s := &core.Secret{ObjectMeta: metadata("token"), Data: map[string][]byte{"k": []byte("private-first")}}
	f := setup(t, c, s)
	f.bootstrap()
	check := func(want string) func(map[string]any) {
		return func(body map[string]any) {
			if body["secret"] != want {
				t.Error("wrong credential version")
			}
		}
	}
	f.expect("GET "+root+"/credential-sources", 200, []any{})
	f.expect("POST "+root+"/credential-sources", 201, remoteSource(), check("private-first"))
	f.run(c)
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	readyReason(t, c.Status, "Ready")
	s.Data["k"] = []byte("private-second")
	f.save(s)
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.expect("PATCH "+sourcePath, 200, remoteSource(), check("private-second"))
	f.run(c)
	if c.Status.ObservedSecretResourceVersion != s.ResourceVersion || c.Status.ObservedSecretUID != s.UID {
		t.Error("rotation tracking missing")
	}
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	readyReason(t, c.Status, "Ready")
}
func TestUnsupportedAndNamespaceMismatch(t *testing.T) {
	p := &api.OcePluginRelease{ObjectMeta: metadata("plugin"), Spec: api.OcePluginReleaseSpec{ManagedSpec: managed(), NamespaceRef: api.LocalReference{Name: "ns"}}}
	c := source()
	f := setup(t, p, c)
	f.bootstrap()
	f.run(p)
	readyReason(t, p.Status, "Unsupported")
	f.ns.Status.ConnectionUID = "other"
	if err := f.Status().Update(context.Background(), f.ns); err != nil {
		t.Fatal(err)
	}
	f.run(c)
	readyReason(t, c.Status, "ReferenceMismatch")
}
func TestUnverifiedCommit(t *testing.T) {
	f := setup(t)
	f.conn.Spec.ExpectedServerCommit = "fec0f783"
	f.save(f.conn)
	f.run(f.ns)
	readyReason(t, f.ns.Status, "Unsupported")
}

func TestStaticTemplateScopeAndMethod(t *testing.T) {
	spec := api.OceConnectionTemplateSpec{ManagedSpec: managed(), NamespaceRef: api.LocalReference{Name: "ns"}, DisplayName: "http", Destinations: []api.TemplateDestination{{Host: "example.org", Path: "/", Port: 443, Method: "GET"}}}
	obj := &api.OceConnectionTemplate{ObjectMeta: metadata("template"), Spec: spec}
	f := setup(t, obj)
	f.bootstrap()
	tpl := oce.ConnectionTemplate{ID: "ctp_" + uuid, DisplayName: "http", NamespaceID: nsID, Current: oce.TemplateVersion{Version: 1, Mode: "static", Destinations: []oce.Destination{{Host: "example.org", Path: "/", Port: 443, Method: "GET"}}}}
	f.expect("GET /connection-templates", 200, []any{})
	f.expect("POST /connection-templates", 201, tpl, func(b map[string]any) {
		data, _ := json.Marshal(b["destinations"])
		if b["namespaceId"] != nsID || !strings.Contains(string(data), `"method":"GET"`) {
			t.Error("incorrect template shape")
		}
	})
	f.run(obj)
	tpl.NamespaceID = ""
	f.expect("GET /connection-templates/"+tpl.ID, 200, tpl)
	f.run(obj)
	readyReason(t, obj.Status, "ReferenceMismatch")
}

func TestUnconfirmedNotFoundRetainsOwnership(t *testing.T) {
	c := source()
	f := setup(t, c)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	if err := f.Delete(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.expect("GET "+sourcePath, 404, nil)
	f.run(c)
	if err := f.Get(context.Background(), client.ObjectKeyFromObject(c), c); err != nil {
		t.Fatalf("lost ownership on a potentially hidden resource: %v", err)
	}
	readyReason(t, c.Status, "DeletionBlocked")
}

func TestDeletingUnusedDeclarationWithMissingConnection(t *testing.T) {
	c := source()
	c.Spec.ConnectionRef.Name = "missing"
	f := setup(t, c)
	f.run(c)
	if err := f.Delete(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.run(c)
	if err := f.Get(context.Background(), client.ObjectKeyFromObject(c), c); !apierrors.IsNotFound(err) {
		t.Errorf("unbound declaration stuck: %v", err)
	}
}

func TestManagedStaticSourceClearsConfigDrift(t *testing.T) {
	c := source()
	c.Spec.AdoptID = ""
	c.Spec.SecretRef = &api.KeyReference{Name: "token", Key: "k"}
	s := &core.Secret{ObjectMeta: metadata("token"), Data: map[string][]byte{"k": []byte("private-first")}}
	f := setup(t, c, s)
	f.bootstrap()
	f.expect("GET "+root+"/credential-sources", 200, []any{})
	f.expect("POST "+root+"/credential-sources", 201, remoteSource())
	f.run(c)
	drift := remoteSource()
	drift["config"] = map[string]string{"provider": "external"}
	f.expect("GET "+sourcePath, 200, drift)
	f.expect("PATCH "+sourcePath, 200, remoteSource(), func(body map[string]any) {
		cfg, ok := body["config"].(map[string]any)
		if !ok || len(cfg) != 0 || len(body) != 1 {
			t.Error("expected explicit empty config without secret update")
		}
	})
	f.run(c)
	readyReason(t, c.Status, "Progressing")
}
func TestDeletionDoesNotTrustRotatedAPIKey(t *testing.T) {
	c := source()
	f := setup(t, c)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	if err := f.Delete(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.expect("DELETE "+sourcePath, 204, nil)
	f.run(c)
	credentials := &core.Secret{}
	if err := f.Get(context.Background(), client.ObjectKey{Namespace: "test", Name: "access"}, credentials); err != nil {
		t.Fatal(err)
	}
	credentials.Data["key"] = []byte("private-different")
	f.save(credentials)
	f.run(c)
	readyReason(t, c.Status, "DeletionBlocked")
}

func TestDuplicateAdoptionCannotClaimOrDeletePeer(t *testing.T) {
	first := source()
	second := source()
	second.ObjectMeta = metadata("other-source")
	f := setup(t, first, second)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(first)
	readyReason(t, first.Status, "Ready")
	f.run(second)
	readyReason(t, second.Status, "OwnershipConflict")
	if second.Status.RemoteID != "" {
		t.Fatal("competing ownership recorded")
	}
	if err := f.Delete(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	f.run(second)
	if err := f.Get(context.Background(), client.ObjectKeyFromObject(first), first); err != nil {
		t.Fatal(err)
	}
}

func TestAdoptExternalSourceWithUnmanagedTemplate(t *testing.T) {
	c := source()
	f := setup(t, c)
	f.bootstrap()
	remote := remoteSource()
	remote["connectionTemplateId"] = "ctp_" + uuid
	remote["config"] = map[string]string{"provider": "external"}
	for range 2 {
		f.expect("GET "+sourcePath, 200, remote)
		f.run(c)
		readyReason(t, c.Status, "Ready")
	}
	c.Spec.SecretRef = &api.KeyReference{Name: "access", Key: "key"}
	f.save(c)
	f.expect("GET "+sourcePath, 200, remote)
	f.run(c)
	readyReason(t, c.Status, "ReplacementRequired")
}
