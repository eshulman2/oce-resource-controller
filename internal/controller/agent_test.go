package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func agent() *api.OceAgent {
	return &api.OceAgent{ObjectMeta: metadata("agent"), Spec: api.OceAgentSpec{ManagedSpec: managed(), NamespaceRef: api.LocalReference{Name: "ns"}, Name: "assistant", Configuration: runtime.RawExtension{Raw: []byte(`{"model":"a"}`)}, RuntimeState: api.RuntimeRunning, ExecutionMode: "dedicated", HarnessCredentialSourceRef: &api.LocalReference{Name: "source"}}}
}
func harnessAuth() json.RawMessage {
	return json.RawMessage(`{"method":"credential_source","sourceId":"` + sourceID + `"}`)
}

func setupAgent(t *testing.T, a *api.OceAgent, others ...client.Object) *fixture {
	t.Helper()
	c := source()
	f := setup(t, append(others, c, a)...)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	readyReason(t, c.Status, "Ready")
	return f
}
func remoteAgent() oce.Agent {
	return oce.Agent{ID: agentID, NamespaceID: nsID, Name: "assistant", Status: "active", ConfigurationID: cfgID, ExecutionMode: "dedicated", DesiredRuntimeState: "stopped", HarnessAuth: harnessAuth(), CredentialSources: []oce.CredentialBinding{{SourceID: sourceID}}}
}
func remoteConfig() oce.Configuration {
	return oce.Configuration{ID: cfgID, NamespaceID: nsID, Kind: "agent", Generation: 1, Values: json.RawMessage(`{"model":"a"}`)}
}
func revision() oce.Revision {
	return oce.Revision{AgentID: agentID, NamespaceID: nsID, ID: revID, Revision: 1, ConfigurationID: cfgID, ConfigurationGeneration: 1, Harness: &oce.RevisionHarness{ID: "h", Version: "1", Mode: "dedicated"}, Configuration: remoteConfig().Values, HarnessAuth: harnessAuth(), CredentialSources: []oce.CredentialBinding{{SourceID: sourceID}}}
}
func (f *fixture) readAgent(a oce.Agent) {
	f.expect("GET "+agentPath, 200, a)
	f.expect("GET "+cfgPath, 200, remoteConfig())
}
func (f *fixture) deployment(status string) {
	f.expect("GET "+agentPath+"/deployments/"+revID, 200, oce.Deployment{AgentID: agentID, NamespaceID: nsID, DeploymentID: revID, Status: status})
}
func (f *fixture) createAgent(a *api.OceAgent) {
	f.t.Helper()
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("POST "+root+"/configurations", 201, remoteConfig())
	f.run(a)
	if a.Status.ConfigurationID != cfgID || a.Status.RemoteID != "" {
		f.t.Fatal("did not persist configuration before creating the agent")
	}
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("GET "+cfgPath, 200, remoteConfig())
	f.expect("POST "+root+"/agents", 201, remoteAgent(), func(body map[string]any) {
		auth, _ := body["harnessAuth"].(map[string]any)
		if auth["method"] != "credential_source" || auth["sourceId"] != sourceID {
			f.t.Error("agent cannot deploy without a bound source")
		}
		if body["expectedConfigurationGeneration"] != float64(1) || body["configurationId"] != cfgID || body["executionMode"] != "dedicated" {
			f.t.Error("unguarded creation")
		}
	})
	f.run(a)
	if a.Status.RemoteID != agentID {
		f.t.Fatalf("missing agent ID %+v", a.Status)
	}
}
func TestPersistCreateAndResumeDeployment(t *testing.T) {
	a := agent()
	cm := &core.ConfigMap{ObjectMeta: metadata("docs"), Data: map[string]string{"text": "first"}}
	a.Spec.WorkspaceFiles = []api.WorkspaceFile{{Name: "USER.md", ConfigMapKeyRef: &api.KeyReference{Name: "docs", Key: "text"}}}
	f := setupAgent(t, a, cm)
	f.createAgent(a)
	remote := remoteAgent()
	f.readAgent(remote)
	f.expect("GET "+agentPath+"/revisions?limit=1", 200, []any{})
	f.expect("POST "+agentPath+"/deploy-first", 202, oce.DeploymentReceipt{AgentID: agentID, NamespaceID: nsID, RevisionID: revID, ConfigurationID: cfgID, ConfigurationGeneration: 1})
	f.run(a)
	if a.Status.DesiredRevision != revID {
		t.Fatalf("missing deployment receipt %+v", a.Status)
	}
	remote.DesiredRuntimeState = "running"
	remote.ActiveRevisionID = revID
	f.readAgent(remote)
	f.deployment("queued")
	f.run(a)
	readyReason(t, a.Status, "Deploying")
	path := agentPath + "/workspace/files/USER.md"
	observe := func(content string) {
		f.readAgent(remote)
		f.deployment("succeeded")
		f.expect("GET "+agentPath+"/revisions/"+revID, 200, revision())
		f.expect("GET "+path, 200, oce.WorkspaceFile{Name: "USER.md", Content: content})
	}
	observe("first")
	f.run(a)
	readyReason(t, a.Status, "Ready")
	cm.Data["text"] = "second"
	f.save(cm)
	observe("first")
	f.expect("PUT "+path, 200, oce.WorkspaceWriteResult{Name: "USER.md"}, func(b map[string]any) {
		if b["content"] != "second" {
			t.Error("stale workspace write")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "WorkspaceUpdating")
	observe("second")
	f.run(a)
	readyReason(t, a.Status, "Ready")
	a.Spec.RuntimeState = api.RuntimeStopped
	f.save(a)
	f.readAgent(remote)
	f.deployment("succeeded")
	remote.DesiredRuntimeState = "stopped"
	f.expect("POST "+agentPath+"/stop?expectedActiveRevisionId="+revID, 202, remote)
	f.run(a)
	readyReason(t, a.Status, "Stopping")
	f.readAgent(remote)
	f.run(a)
	readyReason(t, a.Status, "Stopping")
	remote.ActiveRevisionID = ""
	f.readAgent(remote)
	f.run(a)
	readyReason(t, a.Status, "Unsupported")
	a.Spec.WorkspaceFiles = nil
	f.save(a)
	f.readAgent(remote)
	f.run(a)
	readyReason(t, a.Status, "Ready")
}
func TestNoBlindConfigurationRetry(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("POST "+root+"/configurations", 500, nil)
	f.run(a)
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
}
func TestAdoptionNeverMutatesSharedConfiguration(t *testing.T) {
	a := agent()
	a.Spec.AdoptID = agentID
	a.Spec.Configuration.Raw = []byte(`{"model":"b"}`)
	f := setupAgent(t, a)
	f.readAgent(remoteAgent())
	f.run(a)
	readyReason(t, a.Status, "UnsupportedSharedConfiguration")
}
func TestRejectInvalidWorkspaceAndPolicy(t *testing.T) {
	a := agent()
	cm := &core.ConfigMap{ObjectMeta: metadata("docs"), Data: map[string]string{"text": strings.Repeat("é", 8193)}}
	a.Spec.WorkspaceFiles = []api.WorkspaceFile{{Name: "USER.md", ConfigMapKeyRef: &api.KeyReference{Name: "docs", Key: "text"}}}
	f := setupAgent(t, a, cm)
	f.run(a)
	readyReason(t, a.Status, "InvalidSpec")
	a.Spec.WorkspaceFiles = nil
	a.Spec.Plugins = []api.AgentPlugin{{CatalogID: "tool", Enabled: true, Policy: &runtime.RawExtension{Raw: []byte(`{"releaseSha256":"wrong"}`)}}}
	f.save(a)
	f.run(a)
	readyReason(t, a.Status, "InvalidSpec")
}
func TestAgentDeleteWaitsForAbsence(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.createAgent(a)
	if err := f.Delete(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	remote := remoteAgent()
	f.expect("GET "+agentPath, 200, remote)
	remote.Status = "deleting"
	f.expect("DELETE "+agentPath, 202, remote)
	f.run(a)
	f.expect("GET "+agentPath, 200, remote)
	f.run(a)
	readyReason(t, a.Status, "Deleting")
	f.expect("GET "+agentPath, 404, nil)
	f.expect("GET "+cfgPath, 200, remoteConfig())
	f.expect("DELETE "+cfgPath, 204, nil)
	f.run(a)
	if len(a.Finalizers) == 0 {
		t.Fatal("did not wait for configuration absence")
	}
	f.expect("GET "+cfgPath, 404, nil)
	f.run(a)
}

func TestAgentCredentialBindingAndPluginPolicy(t *testing.T) {
	c := source()
	a := agent()
	a.Spec.HarnessCredentialSourceRef = &api.LocalReference{Name: c.Name}
	a.Spec.CredentialSources = []api.AgentCredentialSource{{SourceRef: api.LocalReference{Name: c.Name}}}
	digest := strings.Repeat("a", 64)
	id := "occ-import:" + digest
	policy := `{"driverPolicy":{"releaseSha256":"` + digest + `","servers":{"repo":{"sourceId":"cs_11234567-0123-4123-8123-0123456789ab","toolNames":["read"]}}}}`
	a.Spec.Plugins = []api.AgentPlugin{{CatalogID: id, Enabled: true, Policy: &runtime.RawExtension{Raw: []byte(policy)}}}
	f := setup(t, c, a)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("POST "+root+"/configurations", 201, remoteConfig())
	f.run(a)
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("GET "+cfgPath, 200, remoteConfig())
	f.expect("POST "+root+"/agents", 201, remoteAgent(), func(b map[string]any) {
		plugins, _ := b["plugins"].(map[string]any)
		selection, _ := plugins[id].(map[string]any)
		driver, _ := selection["driverPolicy"].(map[string]any)
		servers, _ := driver["servers"].(map[string]any)
		repo, _ := servers["repo"].(map[string]any)
		tools, _ := json.Marshal(repo["toolNames"])
		if driver["releaseSha256"] != digest || selection["releaseSha256"] != nil || repo["sourceId"] != "cs_11234567-0123-4123-8123-0123456789ab" || string(tools) != `["read"]` {
			t.Error("invalid hosted plugin policy")
		}
		for _, field := range []string{"credentialSources", "harnessAuth"} {
			data, _ := json.Marshal(b[field])
			if !strings.Contains(string(data), sourceID) {
				t.Errorf("missing source in %s", field)
			}
		}
	})
	f.run(a)
}

func TestOwnedConfigurationGeneration(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.createAgent(a)
	a.Spec.Configuration.Raw = []byte(`{"model":"b"}`)
	f.save(a)
	f.readAgent(remoteAgent())
	cfg := remoteConfig()
	cfg.Generation = 2
	cfg.Values = a.Spec.Configuration.Raw
	f.expect("PATCH "+cfgPath, 200, cfg, func(b map[string]any) {
		if b["expectedGeneration"] != float64(1) {
			t.Error("unguarded config patch")
		}
	})
	f.run(a)
	if a.Status.ConfigurationGeneration != 2 {
		t.Error("new generation not recorded")
	}
}

func TestRecoverAdmissionAndWaitOnStaleStoppedRead(t *testing.T) {
	a := agent()
	f := setupAgent(t, a)
	f.createAgent(a)
	f.readAgent(remoteAgent())
	f.expect("GET "+agentPath+"/revisions?limit=1", 200, []any{})
	f.expect("POST "+agentPath+"/deploy-first", 500, nil)
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
	f.expect("GET "+agentPath, 200, remoteAgent())
	f.expect("GET "+agentPath+"/deploy-first/oce-agent/"+cfgID+"/1", 200, oce.DeploymentReceipt{NamespaceID: nsID, AgentID: agentID, RevisionID: revID, ConfigurationID: cfgID, ConfigurationGeneration: 1})
	f.run(a)
	if a.Status.DesiredRevision != revID {
		t.Fatalf("receipt not recovered: %+v", a.Status)
	}
	f.expect("GET "+agentPath, 200, remoteAgent())
	f.deployment("queued")
	f.run(a)
	readyReason(t, a.Status, "Deploying")
}

func TestRequeueConsumersInOneNamespace(t *testing.T) {
	a := agent()
	a.Spec.WorkspaceFiles = []api.WorkspaceFile{{Name: "USER.md", ConfigMapKeyRef: &api.KeyReference{Name: "doc", Key: "text"}}}
	f := setup(t, a)
	cm := &core.ConfigMap{ObjectMeta: metadata("doc")}
	for _, k := range kinds {
		if _, ok := k.obj.(*api.OceAgent); !ok {
			continue
		}
		requests, err := consumers(context.Background(), f.Client, k, cm)
		if err != nil || len(requests) != 1 || requests[0].Name != a.Name {
			t.Fatalf("missing ConfigMap consumer %v %v", requests, err)
		}
		cm.Namespace = "other"
		requests, err = consumers(context.Background(), f.Client, k, cm)
		if err != nil || len(requests) != 0 {
			t.Fatalf("cross-namespace request %v %v", requests, err)
		}
		return
	}
	t.Fatal("missing agent registration")
}

func TestHarnessSourceIncludedAsBinding(t *testing.T) {
	c := source()
	a := agent()
	a.Spec.HarnessCredentialSourceRef = &api.LocalReference{Name: c.Name}
	f := setup(t, c, a)
	f.bootstrap()
	f.expect("GET "+sourcePath, 200, remoteSource())
	f.run(c)
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("POST "+root+"/configurations", 201, remoteConfig())
	f.run(a)
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("GET "+cfgPath, 200, remoteConfig())
	f.expect("POST "+root+"/agents", 201, remoteAgent(), func(body map[string]any) {
		b, _ := json.Marshal(body["credentialSources"])
		if !strings.Contains(string(b), sourceID) {
			t.Error("harness source missing from authorized bindings")
		}
	})
	f.run(a)
}
