package controller

import (
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

var (
	deploying = problem("Deploying", "Waiting for the expected deployment to succeed and become active.")
	stopping  = problem("Stopping", "Waiting for the active revision to stop.")
	failed    = problem("DeploymentFailed", "Inspect the failed deployment in OCE before retrying.")
)

func (s *session) firstRequest() oce.DeployFirstRequest {
	return oce.DeployFirstRequest{Key: "oce-" + string(s.obj.GetUID()), ExpectedConfigurationID: s.status.ConfigurationID, ExpectedGeneration: s.status.ConfigurationGeneration}
}
func (s *session) latest() (string, error) {
	st := s.status
	page, err := s.remote.ListRevisions(s.ctx, st.RemoteNamespaceID, st.RemoteID, 1, "")
	if err != nil {
		return "", err
	}
	if len(page.Items) == 0 {
		return "", nil
	}
	return page.Items[0].ID, nil
}
func (s *session) deploy() error {
	st := s.status
	latest, err := s.latest()
	if err != nil {
		return err
	}
	st.PreviousRevision = latest
	if latest == "" {
		if err := s.begin("DeployFirst"); err != nil {
			return err
		}
		receipt, err := s.remote.DeployFirst(s.ctx, st.RemoteNamespaceID, st.RemoteID, s.firstRequest())
		if err = s.admitted(err); err != nil {
			return err
		}
		st.DesiredRevision = receipt.RevisionID
	} else {
		if err := s.begin("Deploy"); err != nil {
			return err
		}
		revision, err := s.remote.DeployAgent(s.ctx, st.RemoteNamespaceID, st.RemoteID, oce.DeployRequest{})
		if err = s.admitted(err); err != nil {
			return err
		}
		st.DesiredRevision = revision.ID
	}
	st.PendingOperation = "AwaitDeployment"
	return deploying
}

// A missing receipt or unchanged history cannot exclude admission. Wait for
// evidence instead of repeating either POST after an ambiguous response.
func (s *session) recoverDeployment() error {
	st := s.status
	if st.PendingOperation == "DeployFirst" {
		receipt, err := s.remote.GetFirstDeploymentReceipt(s.ctx, st.RemoteNamespaceID, st.RemoteID, s.firstRequest())
		if err != nil {
			return err
		}
		if receipt == nil {
			return unknown
		}
		st.DesiredRevision = receipt.RevisionID
	} else {
		id, err := s.latest()
		if err != nil {
			return err
		}
		if id == "" || id == st.PreviousRevision {
			return unknown
		}
		st.DesiredRevision = id
	}
	st.PendingOperation = "AwaitDeployment"
	return deploying
}

func (s *session) deployment(id string) error {
	st := s.status
	d, err := s.remote.GetDeployment(s.ctx, st.RemoteNamespaceID, st.RemoteID, id)
	if err != nil {
		return err
	}
	switch d.Status {
	case "succeeded":
		return nil
	case "failed":
		return failed
	default:
		return deploying
	}
}

func (s *session) running(a *oce.Agent, want agentInputs, stop bool) error {
	st := s.status
	if st.PendingOperation == "Stop" {
		return stopping
	}
	if st.PendingOperation != "AwaitDeployment" {
		// A successful out-of-band deployment still has to match the entire draft.
		st.DesiredRevision = a.ActiveRevisionID
	}
	if st.DesiredRevision == "" {
		return deploying
	}
	if err := s.deployment(st.DesiredRevision); err != nil {
		return err
	}
	if st.DesiredRevision != a.ActiveRevisionID {
		return deploying
	}
	st.PendingOperation = ""
	if stop {
		return s.stop(a.ActiveRevisionID)
	}
	rev, err := s.remote.GetRevision(s.ctx, st.RemoteNamespaceID, a.ID, st.DesiredRevision)
	if err != nil {
		return err
	}
	if len(rev.ConfigurationReadError) > 0 || rev.Harness == nil {
		return problem("IncompleteRevision", "Restore access to the deployed revision before comparing it.")
	}
	var plugins oce.PluginSelections
	if rev.Plugins != nil {
		plugins = rev.Plugins.Plugins
	}
	if rev.ConfigurationID != st.ConfigurationID || rev.ConfigurationGeneration != st.ConfigurationGeneration || !want.matches(rev.Harness.Mode, plugins, rev.CredentialSources, rev.HarnessAuth) {
		return s.stop(a.ActiveRevisionID)
	}
	return s.workspace(want.files)
}

func (s *session) stop(active string) error {
	st := s.status
	if err := s.begin("Stop"); err != nil {
		return err
	}
	_, err := s.remote.StopAgent(s.ctx, st.RemoteNamespaceID, st.RemoteID, active)
	if err = s.admitted(err); err != nil {
		return err
	}
	st.PendingOperation = "Stop"
	return stopping
}
