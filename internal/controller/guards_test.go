package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

func TestRejectedRetargetRetainsOriginalConnection(t *testing.T) {
	f := setup(t)
	f.bootstrap()
	other := &api.OCEConnection{ObjectMeta: metadata("other"), Spec: f.conn.Spec}
	if err := f.Create(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	f.ns.Spec.ConnectionRef.Name = other.Name
	f.save(f.ns)
	f.run(f.ns)
	readyReason(t, f.ns.Status, "ReplacementRequired")
	if err := f.Delete(t.Context(), f.conn); err != nil {
		t.Fatal(err)
	}
	// Simulate a cache without any consumers. Only the direct reader can see
	// that the namespace still owns a remote ID on the original connection.
	stale := interceptor.NewClient(f.Client.(client.WithWatch), interceptor.Funcs{List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error { return nil }})
	r := reconciler{Client: stale, direct: f.Client, namespace: "test", prototype: f.conn, poll: time.Minute, newAPI: oce.New}
	key := client.ObjectKeyFromObject(f.conn)
	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := f.Get(t.Context(), key, f.conn); err != nil {
		t.Fatalf("lost connection while it still owns the remote namespace: %v", err)
	}
	readyReason(t, f.conn.Status, "DeletionBlocked")
	f.ns.Spec.ConnectionRef.Name = f.conn.Name
	f.save(f.ns)
	if err := f.Delete(t.Context(), f.ns); err != nil {
		t.Fatal(err)
	}
	// Restoring the reference still allows exact remote cleanup observations.
	n := remoteNS()
	n.Status = "deleting"
	f.expect("GET "+root, 200, n)
	f.run(f.ns)
	readyReason(t, f.ns.Status, "Deleting")
	f.expect("GET "+root, 404, nil)
	f.run(f.ns)
	f.run(f.conn)
	if err := f.Get(t.Context(), key, f.conn); err == nil {
		t.Fatal("released namespace continued to block connection deletion")
	}
}

func TestRejectUnpinnedPluginsBeforeAgentWrites(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, tc := range []struct{ name, id, policy, want string }{
		{"bundled", "hosted-tool", "", "Unsupported"},
		{"moving digest", "occ-import:latest", "", "InvalidSpec"},
		{"uppercase", "occ-import:" + strings.ToUpper(digest), "", "InvalidSpec"},
		{"wrong pin field", "occ-import:" + digest, `{"driverPolicy":{"releaseSHA256":"` + digest + `","servers":{}}}`, "InvalidSpec"},
		{"missing pin", "occ-import:" + digest, `{"driverPolicy":{"servers":{}}}`, "InvalidSpec"},
		{"mismatched pin", "occ-import:" + digest, `{"driverPolicy":{"releaseSha256":"` + strings.Repeat("b", 64) + `","servers":{}}}`, "InvalidSpec"},
		{"missing server binding", "occ-import:" + digest, `{"driverPolicy":{"releaseSha256":"` + digest + `","servers":{"repo":{}}}}`, "InvalidSpec"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agent()
			p := api.AgentPlugin{Enabled: true, CatalogID: tc.id}
			if tc.policy != "" {
				p.Policy = &runtime.RawExtension{Raw: []byte(tc.policy)}
			}
			a.Spec.Plugins = []api.AgentPlugin{p}
			f := setupAgent(t, a)
			f.run(a)
			readyReason(t, a.Status, tc.want)
			a.Status.RemoteID = agentID
			a.Status.ConfigurationOwned = true
			a.Status.ConfigurationID = cfgID
			a.Status.ActiveRevision = revID
			if err := f.Status().Update(t.Context(), a); err != nil {
				t.Fatal(err)
			}
			f.run(a)
			readyReason(t, a.Status, tc.want)
		})
	}
}

func TestDisabledUnpinnedSelection(t *testing.T) {
	a := agent()
	a.Spec.Plugins = []api.AgentPlugin{{CatalogID: "bundled-tool", Enabled: false}}
	f := setupAgent(t, a)
	f.createAgent(a)
}
func TestCredentialProjectionValidation(t *testing.T) {
	for _, tc := range []struct {
		name, sourceName, env string
		template              bool
	}{
		{"model cannot project", "source", "MODEL_KEY", false},
		{"template needs environment", "secondary", "", true},
		{"template cannot use reserved name", "secondary", "PATH", true},
		{"template requires valid name", "secondary", "not-a-name", true},
		{"unbound source cannot project", "secondary", "SERVICE_KEY", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agent()
			secondary := source()
			secondary.ObjectMeta = metadata("secondary")
			secondary.Spec.AdoptID = "cs_21234567-0123-4123-8123-0123456789ab"
			secondary.Spec.Name = "secondary"
			f := setupAgent(t, a, secondary)
			remote := remoteSource()
			remote["id"] = secondary.Spec.AdoptID
			remote["name"] = secondary.Spec.Name
			if tc.template {
				remote["connectionTemplateId"] = "ctp_" + uuid
			}
			f.expect("GET "+root+"/credential-sources/"+secondary.Spec.AdoptID, 200, remote)
			f.run(secondary)
			readyReason(t, secondary.Status, "Ready")
			f.createAgent(a)
			a.Spec.CredentialSources = []api.AgentCredentialSource{{SourceRef: api.LocalReference{Name: tc.sourceName}, Environment: tc.env}}
			f.save(a)
			f.run(a)
			readyReason(t, a.Status, "InvalidSpec")
		})
	}
}

func TestAdoptedConfigSurvivesFinalizerJSON(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config map[string]string
	}{{"preserve omitted", nil}, {"clear explicit empty", map[string]string{}}} {
		t.Run(tc.name, func(t *testing.T) {
			c := source()
			c.Spec.Config = tc.config
			f := setup(t, c)
			f.bootstrap()
			serialized := false
			f.Client = interceptor.NewClient(f.Client.(client.WithWatch), interceptor.Funcs{Update: func(ctx context.Context, k client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				source := obj.(*api.OceCredentialSource)
				body, err := json.Marshal(source)
				if err != nil {
					return err
				}
				var decoded api.OceCredentialSource
				if err = json.Unmarshal(body, &decoded); err != nil {
					return err
				}
				if len(decoded.Finalizers) == 0 || ((decoded.Spec.Config == nil) != (tc.config == nil)) {
					t.Errorf("finalizer PUT changed config presence: %s", body)
				}
				serialized = true
				if err = k.Update(ctx, &decoded, opts...); err != nil {
					return err
				}
				*source = decoded
				return nil
			}})
			remote := remoteSource()
			remote["config"] = map[string]string{"provider": "external"}
			f.expect("GET "+sourcePath, 200, remote)
			f.run(c)
			if !serialized {
				t.Fatal("finalizer installation not observed")
			}
			f.expect("GET "+sourcePath, 200, remote)
			if tc.config != nil {
				f.expect("PATCH "+sourcePath, 200, remoteSource(), func(body map[string]any) {
					config, ok := body["config"].(map[string]any)
					if !ok || len(config) != 0 || len(body) != 1 {
						t.Error("expected only an empty config")
					}
				})
				f.run(c)
				readyReason(t, c.Status, "Progressing")
				f.expect("GET "+sourcePath, 200, remoteSource())
			}
			f.run(c)
			readyReason(t, c.Status, "Ready")
		})
	}
}

func TestRetargetWithPendingCreateStillProtectsConnection(t *testing.T) {
	f := setup(t)
	f.expect("GET /namespaces", 200, []oce.Namespace{})
	f.run(f.conn)
	f.ns.Spec.AdoptID = ""
	f.save(f.ns)
	f.expect("GET /namespaces", 200, []oce.Namespace{})
	f.expect("POST /namespaces", 500, nil)
	f.run(f.ns)
	readyReason(t, f.ns.Status, "AdmissionUnknown")
	f.ns.Spec.ConnectionRef.Name = "new-target"
	f.save(f.ns)
	if err := f.Delete(t.Context(), f.conn); err != nil {
		t.Fatal(err)
	}
	f.run(f.conn)
	readyReason(t, f.conn.Status, "DeletionBlocked")
}
