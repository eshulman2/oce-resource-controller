package controller

import (
	"testing"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/utils/ptr"
)

const policyPath = agentPath + "/sandbox-policy/networking"
const nextRev = "rev_11234567-0123-4123-8123-0123456789ab"

func managedNetwork(t *testing.T) (*fixture, *api.OceAgent) {
	t.Helper()
	a := agent()
	a.Spec.NetworkPolicy = &api.AgentNetworkPolicy{Additions: []api.NetworkGrant{}}
	f := setupAgent(t, a)
	f.createAgent(a)
	return f, a
}
func policyView() oce.NetworkPolicyView {
	yes := oce.NetworkAction{Available: true}
	return oce.NetworkPolicyView{
		Policy:     oce.NetworkPolicy{ID: "sbp_" + uuid, NamespaceID: nsID, AgentID: agentID, Version: 2, Additions: []oce.NetworkGrant{}},
		Capability: &oce.NetworkCapability{Live: true}, EditingEnabled: true, ProtectedExecution: ptr.To(false),
		Configuration:      &oce.NetworkConfiguration{Actions: oce.NetworkActions{Read: yes, Validate: yes, Save: yes, Apply: yes}},
		DefaultsRevisionID: revID, DeployedPolicyVersion: 1,
	}
}
func (f *fixture) runningRevision(id string) {
	a := remoteAgent()
	a.DesiredRuntimeState = "running"
	a.ActiveRevisionID = id
	f.readAgent(a)
	f.expect("GET "+agentPath+"/deployments/"+id, 200, oce.Deployment{AgentID: agentID, NamespaceID: nsID, DeploymentID: id, Status: "succeeded"})
	rev := revision()
	rev.ID = id
	f.expect("GET "+agentPath+"/revisions/"+id, 200, rev)
}
func (f *fixture) runningPolicy(v oce.NetworkPolicyView) {
	f.runningRevision(revID)
	f.expect("GET "+policyPath, 200, v)
}

func TestNetworkPreviewAndCASBeforeDeploy(t *testing.T) {
	f, a := managedNetwork(t)
	v := policyView()
	v.DefaultsRevisionID, v.DeployedPolicyVersion = "", 0
	v.Policy.Additions = remoteRules()
	read := func() {
		f.readAgent(remoteAgent())
		f.expect("GET "+policyPath, 200, v)
	}
	read()
	f.expect("POST "+policyPath+"/validate", 200, map[string]any{"success": false}, expectVersion(t, 2))
	f.run(a)
	readyReason(t, a.Status, "InvalidSpec")
	for _, version := range []int{2, 3} {
		v.Policy.Version = int32(version)
		read()
		f.expect("POST "+policyPath+"/validate", 200, preview("additions", []oce.NetworkGrant{}), expectVersion(t, version))
		if version == 2 {
			f.expect("PUT "+policyPath, 409, nil, expectVersion(t, version))
			f.run(a)
			readyReason(t, a.Status, "Conflict")
			continue
		}
		v.Policy.Version = 4
		v.Policy.Additions = []oce.NetworkGrant{}
		f.expect("PUT "+policyPath, 200, v.Policy, expectVersion(t, version))
		f.run(a)
		readyReason(t, a.Status, "Progressing")
	}
	read()
	f.expect("GET "+agentPath+"/revisions?limit=1", 200, []any{})
	f.expect("POST "+agentPath+"/deploy-first", 202, oce.DeploymentReceipt{AgentID: agentID, NamespaceID: nsID, RevisionID: revID, ConfigurationID: cfgID, ConfigurationGeneration: 1})
	f.run(a)
	readyReason(t, a.Status, "Deploying")
	v.DefaultsRevisionID = revID
	v.DeployedPolicyVersion = 4
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "Ready")
	if a.Status.NetworkPolicy.Version != 4 || a.Status.NetworkPolicy.EnforcedRevisionID != revID {
		t.Fatal("missing deployment proof")
	}
}

func TestNetworkGateAndStoppedState(t *testing.T) {
	f, a := managedNetwork(t)
	a.Spec.RuntimeState = api.RuntimeStopped
	f.save(a)
	v := policyView()
	v.Policy.Additions = remoteRules()
	v.EditingEnabled = false
	read := func() { f.readAgent(remoteAgent()); f.expect("GET "+policyPath, 200, v) }
	read()
	f.run(a)
	readyReason(t, a.Status, "PolicyEditingDisabled")
	a.Spec.NetworkPolicy.EditingEnabled = ptr.To(false)
	f.save(a)
	read()
	f.run(a)
	readyReason(t, a.Status, "PolicyEditingDisabled")
	a.Spec.NetworkPolicy.EditingEnabled = ptr.To(true)
	f.save(a)
	read()
	f.expect("PATCH "+policyPath+"/editing", 200, struct {
		oce.Agent
		Editing bool `json:"sandboxPolicyEditing"`
	}{remoteAgent(), true}, func(body map[string]any) {
		if body["enabled"] != true {
			t.Error("wrong gate")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	v.Policy.Additions = []oce.NetworkGrant{}
	v.EditingEnabled = true
	read()
	f.run(a)
	readyReason(t, a.Status, "Ready")
	if !meta.IsStatusConditionFalse(a.Status.Conditions, "NetworkPolicyEnforced") {
		t.Fatal("stopped agent claimed enforcement")
	}
}

func application(state string) *oce.NetworkApplication {
	return &oce.NetworkApplication{ID: uuid, RevisionID: revID, PolicyVersion: 2, State: state}
}
func TestNetworkLiveApplyRequiresMatchingWorkerProof(t *testing.T) {
	f, a := managedNetwork(t)
	v := policyView()
	v.Policy.Applied = &oce.NetworkApplied{RevisionID: nextRev, PolicyVersion: 2}
	f.runningPolicy(v)
	v.Policy.Application = application("pending")
	f.expect("POST "+policyPath+"/apply", 202, v.Policy, func(body map[string]any) {
		if body["revisionId"] != revID || body["expectedVersion"] != float64(2) || len(body) != 2 {
			t.Error("wrong apply target")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "PolicyApplying")
	if a.Status.NetworkPolicy.ApplicationID != uuid {
		t.Fatal("missing application identity")
	}
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyApplying")
	v.Policy.Application = application("applied")
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyUnconfirmed")
	v.Policy.Applied = &oce.NetworkApplied{RevisionID: revID, PolicyVersion: 2}
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "Ready")
	if !meta.IsStatusConditionTrue(a.Status.Conditions, "NetworkPolicyEnforced") {
		t.Fatal("missing enforcement proof")
	}
}
func TestNetworkNoUnsafeFallback(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		mutate       func(*oce.NetworkPolicyView)
	}{
		{"unknown capability", "PolicyUnavailable", func(v *oce.NetworkPolicyView) { v.Capability = nil }},
		{"unknown protection", "PolicyUnavailable", func(v *oce.NetworkPolicyView) { v.ProtectedExecution = nil }},
		{"missing revision", "PolicyUnconfirmed", func(v *oce.NetworkPolicyView) {
			v.DefaultsRevisionID = ""
			v.DeployedPolicyVersion = 0
			v.Capability.Live = false
		}},
		{"ineligible", "PolicyUnavailable", func(v *oce.NetworkPolicyView) { v.Configuration.Actions.Apply.Available = false }},
		{"pending worker", "PolicyApplying", func(v *oce.NetworkPolicyView) {
			v.Policy.Application = application("pending")
			v.Policy.Additions = remoteRules()
		}},
		{"failed worker", "PolicyApplyFailed", func(v *oce.NetworkPolicyView) {
			v.Policy.Application = application("failed")
			v.Capability.Live = false
			v.DeployedPolicyVersion = 2
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a := managedNetwork(t)
			v := policyView()
			tc.mutate(&v)
			f.runningPolicy(v)
			f.run(a)
			readyReason(t, a.Status, tc.reason)
		})
	}
}
func TestNetworkAmbiguousApplyAndAccessDenial(t *testing.T) {
	f, a := managedNetwork(t)
	v := policyView()
	f.runningPolicy(v)
	f.expect("POST "+policyPath+"/apply", 403, nil)
	f.run(a)
	readyReason(t, a.Status, "AccessDenied")
	f.runningPolicy(v)
	f.expect("POST "+policyPath+"/apply", 503, nil)
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
	v.Capability.Live = false
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
	v.Policy.Application = application("failed")
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyApplyFailed")
}
func TestNetworkRedeployRequiresFreshVersionEvidence(t *testing.T) {
	for _, protected := range []bool{true, false} {
		f, a := managedNetwork(t)
		v := policyView()
		v.Capability.Live = protected
		v.ProtectedExecution = &protected
		v.Configuration.Actions.Apply.Available = false
		f.runningPolicy(v)
		f.expect("POST "+policyPath+"/validate", 200, preview("additions", v.Policy.Additions), expectVersion(t, 2))
		f.expect("POST "+agentPath+"/stop?expectedActiveRevisionId="+revID, 202, remoteAgent())
		f.run(a)
		readyReason(t, a.Status, "Stopping")
		f.readAgent(remoteAgent())
		f.expect("GET "+policyPath, 200, v)
		f.expect("GET "+agentPath+"/revisions?limit=1", 200, []oce.Revision{revision()})
		next := revision()
		next.ID = nextRev
		f.expect("POST "+agentPath+"/deploy", 202, next)
		f.run(a)
		readyReason(t, a.Status, "Deploying")
		v.DefaultsRevisionID = nextRev
		for range 2 {
			f.runningRevision(nextRev)
			f.expect("GET "+policyPath, 200, v)
			f.run(a)
			readyReason(t, a.Status, "PolicyUnconfirmed")
		}
		v.DeployedPolicyVersion = 2
		f.runningRevision(nextRev)
		f.expect("GET "+policyPath, 200, v)
		f.run(a)
		readyReason(t, a.Status, "Ready")
	}
}

func TestNetworkFailedAdmissionRemainsBlockedOnInconsistentRead(t *testing.T) {
	f, a := managedNetwork(t)
	v := policyView()
	v.Policy.Application = application("failed")
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyApplyFailed")
	v.Policy.Application = nil
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyApplyFailed")
}

func TestNetworkNoRestartOnPreviewRefusal(t *testing.T) {
	f, a := managedNetwork(t)
	v := policyView()
	v.Capability.Live = false
	f.runningPolicy(v)
	f.expect("POST "+policyPath+"/validate", 200, map[string]any{"success": false})
	f.run(a)
	readyReason(t, a.Status, "InvalidSpec")
	f.runningPolicy(v)
	f.expect("POST "+policyPath+"/validate", 403, nil)
	f.run(a)
	readyReason(t, a.Status, "AccessDenied")
}

func TestNetworkHistoricalLiveProofCannotAuthorizeANewerRevision(t *testing.T) {
	f, a := managedNetwork(t)
	v := policyView()
	v.Policy.Application = application("applied")
	v.Policy.Applied = &oce.NetworkApplied{RevisionID: revID, PolicyVersion: 2}
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "Ready")
	// OCE rolls over between the agent and policy GETs. The previous live
	// confirmation is still present but the new revision has not been checked.
	a.Spec.WorkspaceFiles = []api.WorkspaceFile{{Name: "USER.md", Inline: ptr.To("document")}}
	a.Spec.Automations = []api.Automation{{Name: "scheduled", Prompt: "private-test", Schedule: api.AutomationSchedule{Kind: "every", EveryMs: 60000}}}
	f.save(a)
	v.DefaultsRevisionID = nextRev
	v.DeployedPolicyVersion = 2
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyUnconfirmed")
	if a.Status.NetworkPolicy.EnforcedRevisionID != "" || meta.IsStatusConditionTrue(a.Status.Conditions, "NetworkPolicyEnforced") {
		t.Fatal("stale enforcement status")
	}
	// The same contradiction must also prevent edits and disruptive fallback.
	v.Policy.Additions = remoteRules()
	v.Capability.Live = false
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyUnconfirmed")
}
