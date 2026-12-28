package controller

import (
	"context"
	"encoding/json"
	"errors"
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

func TestRefuseNativeAdminBeforeWrites(t *testing.T) {
	a := agent()
	native := true
	a.Spec.NativeAdmin = &native
	f := setupAgent(t, a)
	f.run(a)
	readyReason(t, a.Status, "Unsupported")
	// Simulate an older controller's existing agent with generated admin settings.
	a.Status.RemoteID = agentID
	a.Status.ConfigurationID = cfgID
	a.Status.ConfigurationOwned = true
	a.Status.NativeAdminAtCreation = &native
	if err := f.Status().Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	a.Spec.Configuration.Raw = []byte(`{"model":"changed"}`)
	f.save(a)
	f.run(a)
	readyReason(t, a.Status, "Unsupported")
	if err := f.Delete(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	remote := remoteAgent()
	f.expect("GET "+agentPath, 200, remote)
	remote.Status = "deleting"
	f.expect("DELETE "+agentPath, 202, remote)
	f.run(a)
	readyReason(t, a.Status, "Deleting")
}

func TestRunningRequiresExplicitAuth(t *testing.T) {
	a := agent()
	a.Spec.HarnessCredentialSourceRef = nil
	f := setupAgent(t, a)
	f.run(a)
	readyReason(t, a.Status, "InvalidSpec")
	a.Spec.ExecutionMode = "embedded"
	f.save(a)
	f.run(a)
	readyReason(t, a.Status, "InvalidSpec")
}
func TestStoppedDraftPreservesRuntimeBinding(t *testing.T) {
	a := agent()
	a.Spec.HarnessCredentialSourceRef = nil
	a.Spec.RuntimeState = api.RuntimeStopped
	a.Spec.ExecutionMode = "embedded"
	a.Spec.AdoptID = agentID
	id := "occ-import:" + strings.Repeat("a", 64)
	a.Spec.Plugins = []api.AgentPlugin{{CatalogID: id, Enabled: true}}
	f := setupAgent(t, a)
	remote := remoteAgent()
	remote.ExecutionMode = "embedded"
	remote.HarnessAuth = json.RawMessage(`{"method":"runtime"}`)
	remote.CredentialSources = nil
	f.readAgent(remote)
	f.run(a)
	f.readAgent(remote)
	remote.Plugins = oce.PluginSelections{id: {Enabled: true}}
	f.expect("PATCH "+agentPath, 200, remote, func(body map[string]any) {
		if auth, found := body["harnessAuth"]; found {
			m, _ := auth.(map[string]any)
			if m["method"] != "runtime" {
				t.Error("unrelated update cleared runtime auth")
			}
		}
	})
	f.run(a)
	f.readAgent(remote)
	f.run(a)
	readyReason(t, a.Status, "Ready")
}
func TestUnboundDraftIsBoundBeforeDeploy(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.createAgent(a)
	remote := remoteAgent()
	remote.HarnessAuth = json.RawMessage("null")
	f.readAgent(remote)
	f.expect("PATCH "+agentPath, 200, remoteAgent(), func(body map[string]any) {
		auth, _ := body["harnessAuth"].(map[string]any)
		if auth["method"] != "credential_source" || auth["sourceId"] != sourceID {
			t.Error("missing authorization in draft update")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "Progressing")
}
func TestFailedStatusCheckpointAndLostPostObservation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt int
	}{{"before post", 1}, {"after post", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			a := agent()
			f := setupAgent(t, a)
			sentinel := errors.New("one-shot status failure")
			calls := 0
			wrapped := interceptor.NewClient(f.Client.(client.WithWatch), interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, name string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				calls++
				if calls == tc.failAt {
					return sentinel
				}
				return c.SubResource(name).Update(ctx, obj, opts...)
			}})
			r := &reconciler{Client: wrapped, namespace: "test", prototype: a, poll: time.Minute, newAPI: oce.New}
			f.expect("GET "+root+"/agents", 200, []any{})
			if tc.failAt == 2 {
				f.expect("POST "+root+"/configurations", 201, remoteConfig())
			}
			key := client.ObjectKeyFromObject(a)
			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); !errors.Is(err, sentinel) {
				t.Errorf("checkpoint failure lost: %v", err)
			}
			if calls != tc.failAt {
				t.Fatalf("unexpected second status write after failure (%d)", calls)
			}
			if err := f.Get(t.Context(), key, a); err != nil {
				t.Fatal(err)
			}
			if tc.failAt == 1 {
				if a.Status.PendingOperation != "" {
					t.Fatal("recorded a fictitious operation")
				}
				f.expect("GET "+root+"/agents", 200, []any{})
				f.expect("POST "+root+"/configurations", 201, remoteConfig())
				f.run(a)
				if a.Status.ConfigurationID != cfgID {
					t.Fatal("normal retry did not create configuration")
				}
			} else {
				f.run(a)
				readyReason(t, a.Status, "AdmissionUnknown")
			}
		})
	}
}

var extraBindings = json.RawMessage(`{"KEY":{"source":{"kind":"credential_source","namespaceId":"` + nsID + `","id":"` + sourceID + `"},"delivery":{"type":"env"}}}`)

func TestConfigBindingsAreAuthoritative(t *testing.T) {
	for _, changed := range []bool{false, true} {
		a := agent()
		f := setupAgent(t, a)
		f.createAgent(a)
		if changed {
			a.Spec.Configuration.Raw = []byte(`{"model":"b"}`)
			f.save(a)
		}
		cfg := remoteConfig()
		cfg.SecretBindings = extraBindings
		f.expect("GET "+agentPath, 200, remoteAgent())
		f.expect("GET "+cfgPath, 200, cfg)
		next := remoteConfig()
		next.Generation = 2
		next.Values = a.Spec.Configuration.Raw
		f.expect("PATCH "+cfgPath, 200, next, func(b map[string]any) {
			bindings, ok := b["secretBindings"].(map[string]any)
			if !ok || len(bindings) != 0 || b["expectedGeneration"] != float64(1) {
				t.Error("missing explicit empty binding set or generation guard")
			}
		})
		f.run(a)
		readyReason(t, a.Status, "Progressing")
	}
}
func TestSharedConfigBindingsAreNotMutated(t *testing.T) {
	a := agent()
	a.Spec.AdoptID = agentID
	f := setupAgent(t, a)
	cfg := remoteConfig()
	cfg.SecretBindings = extraBindings
	f.expect("GET "+agentPath, 200, remoteAgent())
	f.expect("GET "+cfgPath, 200, cfg)
	f.run(a)
	readyReason(t, a.Status, "UnsupportedSharedConfiguration")
}
func (f *fixture) observeRunning(remote oce.Agent, rev oce.Revision) {
	remote.DesiredRuntimeState = "running"
	remote.ActiveRevisionID = revID
	f.readAgent(remote)
	f.deployment("succeeded")
	f.expect("GET "+agentPath+"/revisions/"+revID, 200, rev)
}
func TestUnmanagedRevisionBindings(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.createAgent(a)
	rev := revision()
	rev.SecretBindings = extraBindings
	f.observeRunning(remoteAgent(), rev)
	f.run(a)
	readyReason(t, a.Status, "Unsupported")
}
func TestPluginDerivedCredentialsDoNotRestartAgent(t *testing.T) {
	const pluginSource = "cs_11234567-0123-4123-8123-0123456789ab"
	digest := strings.Repeat("a", 64)
	policy := `{"releaseSha256":"` + digest + `","servers":{"reports":{"sourceId":"` + pluginSource + `","toolNames":["read"]}}}`
	id := "occ-import:" + digest
	a := agent()
	a.Spec.Plugins = []api.AgentPlugin{{CatalogID: id, Enabled: true, Policy: &runtime.RawExtension{Raw: []byte(`{"driverPolicy":` + policy + `}`)}}}
	f := setupAgent(t, a)
	f.createAgent(a)
	remote := remoteAgent()
	remote.Plugins = oce.PluginSelections{id: {Enabled: true, DriverPolicy: json.RawMessage(policy)}}
	rev := revision()
	rev.Plugins = &oce.SavedPlugins{Plugins: remote.Plugins, Driver: oce.PluginDriver{ID: "driver", Implementation: "hosted"}}
	rev.CredentialSources = []oce.CredentialBinding{{SourceID: pluginSource}, {SourceID: sourceID}}
	for range 2 {
		f.observeRunning(remote, rev)
		f.run(a)
		readyReason(t, a.Status, "Ready")
	}
	for _, tc := range []struct {
		name    string
		sources []oce.CredentialBinding
	}{
		{"missing plugin source", []oce.CredentialBinding{{SourceID: sourceID}}},
		{"duplicate plugin source", []oce.CredentialBinding{{SourceID: sourceID}, {SourceID: pluginSource}, {SourceID: pluginSource}}},
		{"unexplained source", []oce.CredentialBinding{{SourceID: sourceID}, {SourceID: "cs_21234567-0123-4123-8123-0123456789ab"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rev.CredentialSources = tc.sources
			f.observeRunning(remote, rev)
			f.run(a)
			readyReason(t, a.Status, "Unsupported")
		})
	}
}

func TestMissingWorkspaceFileIsCreatedAndVerified(t *testing.T) {
	a := agent()
	empty := ""
	a.Spec.WorkspaceFiles = []api.WorkspaceFile{{Name: "USER.md", Inline: &empty}}
	f := setupAgent(t, a)
	f.createAgent(a)
	path := agentPath + "/workspace/files/USER.md"
	f.observeRunning(remoteAgent(), revision())
	f.expect("GET "+path, 404, nil)
	f.expect("PUT "+path, 200, oce.WorkspaceWriteResult{Name: "USER.md"}, func(b map[string]any) {
		if b["content"] != "" {
			t.Error("expected empty declared file")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "WorkspaceUpdating")
	f.observeRunning(remoteAgent(), revision())
	f.expect("GET "+path, 200, oce.WorkspaceFile{Name: "USER.md", Content: ""})
	f.run(a)
	readyReason(t, a.Status, "Ready")
	f.observeRunning(remoteAgent(), revision())
	f.expect("GET "+path, 403, nil)
	f.run(a)
	readyReason(t, a.Status, "AccessDenied")
	f.expect("GET "+agentPath, 404, nil)
	f.run(a)
	readyReason(t, a.Status, "RemoteNotFound")
}

func TestOrdinaryDeploySupersededAndStopped(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.createAgent(a)
	old := revision()
	old.ID = "rev_21234567-0123-4123-8123-0123456789ab"
	next := revision()
	next.Revision = 2
	f.readAgent(remoteAgent())
	f.expect("GET "+agentPath+"/revisions?limit=1", 200, []oce.Revision{old})
	f.expect("POST "+agentPath+"/deploy", 202, next)
	f.run(a)
	readyReason(t, a.Status, "Deploying")
	if a.Status.DesiredRevision != revID {
		t.Fatal("regular deployment receipt not saved")
	}
	superseded := remoteAgent()
	superseded.ActiveRevisionID = "rev_31234567-0123-4123-8123-0123456789ab"
	superseded.DesiredRuntimeState = "running"
	f.expect("GET "+agentPath, 200, superseded)
	f.deployment("succeeded")
	f.run(a)
	readyReason(t, a.Status, "DeploymentSuperseded")
	a.Spec.RuntimeState = api.RuntimeStopped
	f.save(a)
	f.expect("GET "+agentPath, 200, remoteAgent())
	f.deployment("succeeded")
	f.expect("GET "+cfgPath, 200, remoteConfig())
	f.run(a)
	readyReason(t, a.Status, "Ready")
	if a.Status.DesiredRevision != "" || a.Status.PendingOperation != "" {
		t.Fatal("completed requested stop left a pending deployment")
	}
}

func TestRevisionDirectEnvironmentDrift(t *testing.T) {
	a := agent()
	const directID = "cs_21234567-0123-4123-8123-0123456789ab"
	direct := source()
	direct.ObjectMeta = metadata("direct-source")
	direct.Spec.AdoptID = directID
	direct.Spec.Name = "direct"
	a.Spec.CredentialSources = []api.AgentCredentialSource{{SourceRef: api.LocalReference{Name: direct.Name}, Environment: "DECLARED"}}
	f := setupAgent(t, a, direct)
	metadata := remoteSource()
	metadata["id"] = directID
	metadata["name"] = direct.Spec.Name
	metadata["connectionTemplateId"] = "ctp_" + uuid
	f.expect("GET "+root+"/credential-sources/"+directID, 200, metadata)
	f.run(direct)
	readyReason(t, direct.Status, "Ready")
	f.createAgent(a)
	remote := remoteAgent()
	remote.CredentialSources = []oce.CredentialBinding{{SourceID: directID, Environment: "DECLARED"}, {SourceID: sourceID}}
	rev := revision()
	rev.CredentialSources = []oce.CredentialBinding{{SourceID: directID, Environment: "STALE"}, {SourceID: sourceID}}
	f.observeRunning(remote, rev)
	f.expect("POST "+agentPath+"/stop?expectedActiveRevisionId="+revID, 202, remote)
	f.run(a)
	readyReason(t, a.Status, "Stopping")
}
