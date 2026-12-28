package controller

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

const (
	verifyDeployment = "VerifyDeployment"
	applyPolicy      = "Apply"
	policyCondition  = "NetworkPolicyEnforced"
)

var (
	policyApplying    = problem("PolicyApplying", "Waiting for OCE to confirm the pending network application.")
	policyFailed      = problem("PolicyApplyFailed", "Inspect the failed network application in OCE before requesting another change.")
	policyUnconfirmed = problem("PolicyUnconfirmed", "Check the saved policy version and enforcement evidence for the active revision.")
	policyUnavailable = problem("PolicyUnavailable", "Check driver support, policy permissions and action availability for this revision.")
	editingDisabled   = problem("PolicyEditingDisabled", "Have an administrator enable policy editing or explicitly request editingEnabled on this agent.")
)

// Recompute this separately from Ready. Workspace and job operations can still
// be incomplete when the policy is confirmed, and a stopped draft has no runtime.
func (s *session) networkCondition() {
	a, ok := s.obj.(*api.OceAgent)
	if !ok {
		return
	}
	if st := s.status.NetworkPolicy; st != nil {
		st.EnforcedRevisionID = s.policyProof
	}
	if a.Spec.NetworkPolicy == nil {
		meta.RemoveStatusCondition(&s.status.Conditions, policyCondition)
		return
	}
	c := metav1.Condition{Type: policyCondition, ObservedGeneration: a.Generation, Status: metav1.ConditionUnknown, Reason: "Unconfirmed", Message: "No current enforcement proof for the desired network policy."}
	if s.policyStopped {
		c.Status, c.Reason, c.Message = metav1.ConditionFalse, "Stopped", "The desired network policy is saved. The agent is stopped."
	}
	if s.policyProof != "" {
		c.Status, c.Reason, c.Message = metav1.ConditionTrue, "Enforced", "The active revision enforces the saved network policy."
	}
	meta.SetStatusCondition(&s.status.Conditions, c)
}

// Called only on a converged draft, either stopped or with an exact active,
// successful deployment whose revision matches the desired configuration.
func (s *session) syncNetwork(spec *api.AgentNetworkPolicy, active string) error {
	if spec == nil {
		return nil
	}
	if spec.Additions == nil {
		return oce.ErrInvalid
	}
	st := s.status
	v, err := s.remote.GetNetworkPolicy(s.ctx, st.RemoteNamespaceID, st.RemoteID)
	if err != nil {
		return err
	}
	// The policy GET resolves the active revision again. A rollout can
	// leave historical live proof for the revision we just verified.
	if active != "" && v.DefaultsRevisionID != active {
		return policyUnconfirmed
	}
	if st.NetworkPolicy == nil {
		st.NetworkPolicy = &api.NetworkPolicyStatus{}
	}
	n := st.NetworkPolicy
	if err := observeApplication(n, v.Policy); err != nil {
		return err
	}
	if spec.EditingEnabled != nil && *spec.EditingEnabled != v.EditingEnabled {
		if _, err := s.remote.SetNetworkPolicyEditing(s.ctx, st.RemoteNamespaceID, st.RemoteID, *spec.EditingEnabled); err != nil {
			return err
		}
		return observing
	}
	want := networkGrants(spec.Additions)
	if !sameGrants(v.Policy.Additions, want) {
		return s.validateNetwork(v, want, true)
	}
	if active == "" {
		s.policyStopped = true
		n.PendingOperation = ""
		return nil
	}
	return s.enforceNetwork(v, active)
}

// An uncertain POST cannot be retried merely because a later GET lacks a
// matching application. Preserve the checkpoint until OCE supplies evidence.
func observeApplication(n *api.NetworkPolicyStatus, p oce.NetworkPolicy) error {
	a := p.Application
	if n.PendingOperation == applyPolicy && (a == nil || a.PolicyVersion != n.ApplicationVersion || a.RevisionID != n.ApplicationRevisionID || (n.ApplicationID != "" && a.ID != n.ApplicationID)) {
		return unknown
	}
	if n.Version != p.Version || n.PendingOperation == applyPolicy {
		n.PendingOperation = ""
	}
	n.Version = p.Version
	if a == nil {
		// Do not forget a terminal observation if a stale read omits it.
		if n.ApplicationVersion == p.Version && (n.ApplicationState == "failed" || n.ApplicationState == "applied") {
			return nil
		}
		n.ApplicationID, n.ApplicationRevisionID, n.ApplicationVersion, n.ApplicationState = "", "", 0, ""
		return nil
	}
	n.ApplicationID, n.ApplicationRevisionID, n.ApplicationVersion, n.ApplicationState = a.ID, a.RevisionID, a.PolicyVersion, a.State
	if a.State == "pending" {
		n.PendingOperation = applyPolicy
		return policyApplying
	}
	return nil
}

func (s *session) validateNetwork(v *oce.NetworkPolicyView, want []oce.NetworkGrant, save bool) error {
	if !v.EditingEnabled {
		return editingDisabled
	}
	if v.Configuration == nil || !v.Configuration.Actions.Validate.Available || (save && !v.Configuration.Actions.Save.Available) {
		return policyUnavailable
	}
	st := s.status
	reviewed, err := s.remote.ValidateNetworkPolicy(s.ctx, st.RemoteNamespaceID, st.RemoteID, v.Policy.Version, want)
	if err != nil {
		return err
	}
	if !sameGrants(reviewed, want) {
		return oce.ErrProtocol
	}
	if !save {
		return nil
	}
	if _, err = s.remote.SaveNetworkPolicy(s.ctx, st.RemoteNamespaceID, st.RemoteID, v.Policy.Version, reviewed); err != nil {
		return err
	}
	return observing // Re-read before deployment, live application or Ready.
}

func (s *session) enforceNetwork(v *oce.NetworkPolicyView, active string) error {
	n := s.status.NetworkPolicy
	if n.ApplicationRevisionID == active && n.ApplicationState == "failed" {
		return policyFailed
	}
	deployed := v.DeployedPolicyVersion == v.Policy.Version
	if v.Enforced(active) && (n.PendingOperation != verifyDeployment || deployed) {
		n.PendingOperation = ""
		s.policyProof = active
		return nil
	}
	if n.PendingOperation == verifyDeployment || n.ApplicationRevisionID == active || v.DeployedPolicyVersion == 0 {
		return policyUnconfirmed
	}
	if !v.EditingEnabled {
		return editingDisabled
	}
	if v.Capability == nil || v.ProtectedExecution == nil {
		return policyUnavailable
	}
	if *v.ProtectedExecution || !v.Capability.Live {
		// Revalidate the already saved version against the current ceiling and
		// draft before a disruptive operation. A refusal never selects a restart.
		if err := s.validateNetwork(v, v.Policy.Additions, false); err != nil {
			return err
		}
		return s.stop(active)
	}
	if v.Configuration == nil || !v.Configuration.Actions.Apply.Available {
		return policyUnavailable
	}
	return s.applyNetwork(active)
}

func (s *session) applyNetwork(active string) error {
	st := s.status
	n := st.NetworkPolicy
	n.PendingOperation = applyPolicy
	n.ApplicationRevisionID, n.ApplicationVersion = active, n.Version
	n.ApplicationID, n.ApplicationState = "", ""
	if err := s.checkpoint(); err != nil {
		return err
	}
	// Status updates can replace nested fields while decoding the reply.
	n = st.NetworkPolicy
	result, err := s.remote.ApplyNetworkPolicy(s.ctx, st.RemoteNamespaceID, st.RemoteID, n.Version, active)
	if uncertainAdmission(err) {
		return unknown
	}
	if err != nil {
		n.PendingOperation = ""
		return err
	}
	return observeApplication(n, *result)
}
