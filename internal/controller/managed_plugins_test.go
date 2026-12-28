package controller

import (
	"encoding/json"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

// Decode the public CR and HTTP shapes so dropping a pin at either boundary
// cannot make a stale revision appear to satisfy the requested release.
func managedPlugin(t *testing.T, pin string) api.AgentPlugin {
	t.Helper()
	var plugin api.AgentPlugin
	if err := json.Unmarshal([]byte(`{"catalogID":"occ-plugin:cve-workflow@0.1.3","enabled":true,"releaseSha256":"`+pin+`"}`), &plugin); err != nil {
		t.Fatal(err)
	}
	return plugin
}

func managedSelections(t *testing.T, pin, policy string) oce.PluginSelections {
	t.Helper()
	if policy != "" {
		policy = `,"driverPolicy":` + policy
	}
	var plugins oce.PluginSelections
	if err := json.Unmarshal([]byte(`{"occ-plugin:cve-workflow@0.1.3":{"enabled":true,"releaseSha256":"`+pin+`"`+policy+`}}`), &plugins); err != nil {
		t.Fatal(err)
	}
	return plugins
}

func TestManagedPluginPinThroughDeployment(t *testing.T) {
	const id = "occ-plugin:cve-workflow@0.1.3"
	pin := strings.Repeat("a", 64)
	a := agent()
	a.Spec.Plugins = []api.AgentPlugin{managedPlugin(t, pin)}
	f := setupAgent(t, a)
	remote := remoteAgent()
	remote.Plugins = managedSelections(t, pin, "")
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("POST "+root+"/configurations", 201, remoteConfig())
	f.run(a)
	f.expect("GET "+root+"/agents", 200, []any{})
	f.expect("GET "+cfgPath, 200, remoteConfig())
	f.expect("POST "+root+"/agents", 201, remote, func(body map[string]any) {
		plugins, _ := body["plugins"].(map[string]any)
		selection, _ := plugins[id].(map[string]any)
		if selection["releaseSha256"] != pin || selection["driverPolicy"] != nil {
			t.Errorf("skills-only plugin lost its top-level pin: %v", selection)
		}
	})
	f.run(a)
	if a.Status.RemoteID != agentID {
		t.Fatalf("Agent was not created: %+v", a.Status)
	}
	f.readAgent(remote)
	f.expect("GET "+agentPath+"/revisions?limit=1", 200, []any{})
	f.expect("POST "+agentPath+"/deploy-first", 202, oce.DeploymentReceipt{AgentID: agentID, NamespaceID: nsID, RevisionID: revID, ConfigurationID: cfgID, ConfigurationGeneration: 1})
	f.run(a)
	remote.DesiredRuntimeState, remote.ActiveRevisionID = "running", revID
	saved := revision()
	saved.Plugins = &oce.SavedPlugins{Driver: oce.PluginDriver{ID: "occ-plugin", Implementation: "openclaw"}, Plugins: managedSelections(t, pin, "")}
	f.readAgent(remote)
	f.deployment("succeeded")
	f.expect("GET "+agentPath+"/revisions/"+revID, 200, saved)
	f.run(a)
	readyReason(t, a.Status, "Ready")

	// A changed release behind the same catalog ID is drift, even though the
	// Gateway is healthy. It must not be reported Ready with the old pin.
	saved.Plugins.Plugins = managedSelections(t, strings.Repeat("b", 64), "")
	f.readAgent(remote)
	f.deployment("succeeded")
	f.expect("GET "+agentPath+"/revisions/"+revID, 200, saved)
	stopped := remote
	stopped.DesiredRuntimeState = "stopped"
	f.expect("POST "+agentPath+"/stop?expectedActiveRevisionId="+revID, 202, stopped)
	f.run(a)
	readyReason(t, a.Status, "Stopping")
}

func TestManagedPluginRequiresPinBeforeRemoteWrites(t *testing.T) {
	for _, pin := range []string{"", "latest", strings.Repeat("A", 64)} {
		t.Run("pin="+pin, func(t *testing.T) {
			a := agent()
			a.Spec.Plugins = []api.AgentPlugin{managedPlugin(t, pin)}
			f := setupAgent(t, a)
			f.run(a)
			readyReason(t, a.Status, "InvalidSpec")
		})
	}
}

func TestManagedPluginCredentialSnapshots(t *testing.T) {
	pin := strings.Repeat("a", 64)
	const derived = "cs_21234567-0123-4123-8123-0123456789ab"
	for _, tc := range []struct{ name, policy string }{
		{"skill account", `{"credentials":{"jira":"` + derived + `"}}`},
		{"MCP tools", `{"servers":{"reports":{"sourceId":"` + derived + `","tools":{"read_report":{}}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugins := managedSelections(t, pin, tc.policy)
			direct := []oce.CredentialBinding{{SourceID: sourceID}}
			want := agentInputs{draft: oce.AgentDraft{ExecutionMode: "dedicated", Plugins: &plugins, CredentialSources: &direct, HarnessAuth: harnessAuth()}}
			saved := revision()
			saved.Plugins = &oce.SavedPlugins{Plugins: plugins}
			saved.CredentialSources = append(saved.CredentialSources, oce.CredentialBinding{SourceID: derived})
			if match, err := want.matchesRevision(&saved); err != nil || !match {
				t.Fatalf("legitimate plugin credential rejected: match=%v, err=%v", match, err)
			}
			saved.CredentialSources = saved.CredentialSources[:1]
			if match, err := want.matchesRevision(&saved); err == nil || match {
				t.Fatal("missing plugin credential was accepted")
			}
		})
	}
}

func TestManagedPluginIdleMCPAccount(t *testing.T) {
	pin := strings.Repeat("a", 64)
	plugins := managedSelections(t, pin, `{"servers":{"reports":{"sourceId":"cs_21234567-0123-4123-8123-0123456789ab","tools":{}}}}`)
	direct := []oce.CredentialBinding{{SourceID: sourceID}}
	want := agentInputs{draft: oce.AgentDraft{ExecutionMode: "dedicated", Plugins: &plugins, CredentialSources: &direct, HarnessAuth: harnessAuth()}}
	saved := revision()
	// OCE retains an idle account in the draft, but omits it and its credential
	// from the revision. That supported state must not trigger a restart loop.
	saved.Plugins = &oce.SavedPlugins{Plugins: managedSelections(t, pin, "")}
	if match, err := want.matchesRevision(&saved); err != nil || !match {
		t.Fatalf("idle account caused false drift: match=%v, err=%v", match, err)
	}
}

func TestManagedPluginPolicyValidation(t *testing.T) {
	for _, tc := range []struct{ name, id, policy string }{
		{"unversioned catalog key", "occ-plugin:cve-workflow", ""},
		{"empty version", "occ-plugin:cve-workflow@", ""},
		{"legacy pin location", "occ-plugin:cve-workflow@0.1.3", `{"driverPolicy":{"releaseSha256":"` + strings.Repeat("a", 64) + `","servers":{}}}`},
		{"unsupported top-level tools", "occ-plugin:cve-workflow@0.1.3", `{"tools":{"write":{}}}`},
		{"missing MCP source choice", "occ-plugin:cve-workflow@0.1.3", `{"driverPolicy":{"servers":{"reports":{"tools":{"read":{}}}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agent()
			p := managedPlugin(t, strings.Repeat("a", 64))
			p.CatalogID = tc.id
			if tc.policy != "" {
				p.Policy = &runtime.RawExtension{Raw: []byte(tc.policy)}
			}
			a.Spec.Plugins = []api.AgentPlugin{p}
			f := setupAgent(t, a)
			f.run(a)
			if a.Status.RemoteID != "" || len(f.expected) != 0 {
				t.Fatal("invalid plugin was admitted")
			}
			readyReason(t, a.Status, "InvalidSpec")
		})
	}
}

func TestManagedPluginPublishedIDs(t *testing.T) {
	for _, id := range []string{"occ-plugin:1plugin@1.0", "occ-plugin:my.plugin@unversioned", "occ-plugin:@team/plugin@~MS4wK2J1aWxk"} {
		selection := managedSelections(t, strings.Repeat("a", 64), "")["occ-plugin:cve-workflow@0.1.3"]
		if err := validatePlugin(id, selection); err != nil {
			t.Errorf("published catalog ID %q rejected: %v", id, err)
		}
	}
}
