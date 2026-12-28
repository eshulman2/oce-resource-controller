package controller

import (
	"encoding/json"
	"errors"
	"reflect"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

func (s *session) syncAgent(spec api.OceAgentSpec) error {
	if s.deleting {
		return s.deleteAgent()
	}
	if spec.NativeAdmin != nil && *spec.NativeAdmin {
		return problem("Unsupported", "Native admin generates protected gateway settings that this controller cannot preserve.")
	}
	if spec.RuntimeState == api.RuntimeRunning && spec.HarnessCredentialSourceRef == nil {
		return problem("InvalidSpec", "Set harnessCredentialSourceRef for a running agent. This API profile cannot infer runtime authentication from the execution mode.")
	}
	st := s.status
	ns := st.RemoteNamespaceID
	want, err := s.agentInputs(spec)
	if err != nil {
		return err
	}
	if s.id() == "" {
		list, err := s.remote.ListAgents(s.ctx, ns)
		if err != nil {
			return err
		}
		for _, item := range list {
			if item.Name == spec.Name {
				return conflict
			}
		}
		if st.ConfigurationID == "" {
			if err := s.begin("CreateConfiguration"); err != nil {
				return err
			}
			cfg, err := s.remote.CreateConfiguration(s.ctx, ns, oce.CreateConfigurationRequest{Values: spec.Configuration.Raw})
			if err = s.admitted(err); err != nil {
				return err
			}
			st.ConfigurationID, st.ConfigurationGeneration, st.ConfigurationOwned = cfg.ID, cfg.Generation, true
			return observing // Persist the configuration identity before Agent POST.
		}
		if !st.ConfigurationOwned {
			return replacement
		}
		if err := s.configuration(spec, nil); err != nil {
			return err
		}
		want.draft.ConfigurationID = st.ConfigurationID
		st.NativeAdminAtCreation = spec.NativeAdmin
		if err := s.begin("CreateAgent"); err != nil {
			return err
		}
		agent, err := s.remote.CreateAgent(s.ctx, ns, oce.CreateAgentRequest{AgentDraft: want.draft, Name: spec.Name, NativeAdmin: spec.NativeAdmin, InitialWorkspaceFiles: want.files, ExpectedConfigurationGeneration: st.ConfigurationGeneration})
		if err = s.admitted(err); err != nil {
			return err
		}
		st.RemoteID = agent.ID
		return observing
	}
	a, err := s.remote.GetAgent(s.ctx, ns, s.id())
	if err != nil {
		return err
	}
	if a.Name != spec.Name || st.ConfigurationID != "" && a.ConfigurationID != st.ConfigurationID || !reflect.DeepEqual(st.NativeAdminAtCreation, spec.NativeAdmin) {
		return replacement
	}
	if a.Status != "active" {
		return observing
	}
	if len(a.ConfigurationReadError) > 0 {
		return problem("IncompleteDraft", "Restore read access to the saved agent configuration.")
	}
	if st.PendingOperation == "DeployFirst" || st.PendingOperation == "Deploy" {
		return s.recoverDeployment()
	}
	if st.PendingOperation == "AwaitDeployment" && (a.DesiredRuntimeState != "running" || a.ActiveRevisionID != st.DesiredRevision) {
		if err := s.deployment(st.DesiredRevision); err != nil {
			return err
		}
		if a.DesiredRuntimeState != "stopped" || a.ActiveRevisionID != "" || spec.RuntimeState != api.RuntimeStopped {
			return problem("DeploymentSuperseded", "The successful deployment is no longer selected. Inspect OCE and request a confirmed stop before redeploying.")
		}
		// A later, completed stop can satisfy the new desired state even if this
		// controller never observed the admitted revision while it was running.
		st.PendingOperation = ""
		st.DesiredRevision = ""
	}
	adopting := st.RemoteID == ""
	if adopting && a.ExecutionMode != want.draft.ExecutionMode {
		return replacement
	}
	if adopting {
		st.ConfigurationID = a.ConfigurationID
	}
	st.ActiveRevision = a.ActiveRevisionID
	if err := s.configuration(spec, a); err != nil {
		return err
	}
	if adopting {
		st.RemoteID = a.ID
		return observing // Persist verified ownership before any mutation.
	}
	want.draft.ConfigurationID = st.ConfigurationID
	// Runtime authentication is selected explicitly by the host operator.
	// A stopped draft may preserve it, but omission never opts into runtime.
	if spec.HarnessCredentialSourceRef == nil && jsonEqual(a.HarnessAuth, json.RawMessage(`{"method":"runtime"}`)) {
		want.draft.HarnessAuth = a.HarnessAuth
	}
	drift := !want.matchesDraft(a)
	if a.DesiredRuntimeState == "stopped" {
		if a.ActiveRevisionID != "" {
			return stopping
		}
		st.PendingOperation = ""
		st.DesiredRevision = ""
		if drift {
			_, err := s.remote.UpdateAgent(s.ctx, ns, a.ID, oce.UpdateAgentRequest{AgentDraft: want.draft})
			if err != nil {
				return err
			}
			return observing
		}
		if err := s.syncNetwork(spec.NetworkPolicy, ""); err != nil {
			return err
		}
		if spec.RuntimeState == api.RuntimeStopped {
			if len(want.files) > 0 {
				return problem("Unsupported", "Workspace files can only be verified while an agent is running.")
			}
			if spec.Automations != nil && (len(spec.Automations) > 0 || len(st.Automations) > 0) {
				return problem("AutomationsRequireRunning", "Start the agent to manage native jobs or omit automations to leave them unchanged.")
			}
			return nil
		}
		if spec.NetworkPolicy != nil {
			st.NetworkPolicy.PendingOperation = verifyDeployment
		}
		return s.deploy()
	}
	if err := s.running(a, want, drift || spec.RuntimeState == api.RuntimeStopped); err != nil {
		return err
	}
	if err := s.syncNetwork(spec.NetworkPolicy, a.ActiveRevisionID); err != nil {
		return err
	}
	if err := s.workspace(want.files); err != nil {
		return err
	}
	return s.syncAutomations(spec.Automations)
}

func emptyBindings(raw json.RawMessage) bool {
	return len(raw) == 0 || jsonEqual(raw, json.RawMessage(`{}`))
}

func (s *session) configuration(spec api.OceAgentSpec, a *oce.Agent) error {
	st := s.status
	cfg, err := s.remote.GetConfiguration(s.ctx, st.RemoteNamespaceID, st.ConfigurationID)
	if err != nil {
		return err
	}
	st.ConfigurationGeneration = cfg.Generation
	if jsonEqual(cfg.Values, json.RawMessage(spec.Configuration.Raw)) && emptyBindings(cfg.SecretBindings) {
		return nil
	}
	if !st.ConfigurationOwned {
		return problem("UnsupportedSharedConfiguration", "The adopted agent uses an external configuration. Match its values and remove external secret bindings separately, or create a managed agent.")
	}
	if a != nil {
		if a.DesiredRuntimeState == "running" {
			if st.PendingOperation == "Stop" {
				return stopping
			}
			if a.ActiveRevisionID == "" {
				return deploying
			}
			if err := s.deployment(a.ActiveRevisionID); err != nil {
				return err
			}
			return s.stop(a.ActiveRevisionID)
		}
		if a.ActiveRevisionID != "" {
			return stopping
		}
	}
	updated, err := s.remote.UpdateConfiguration(s.ctx, st.RemoteNamespaceID, cfg.ID, oce.UpdateConfigurationRequest{ExpectedGeneration: cfg.Generation, Values: spec.Configuration.Raw, SecretBindings: json.RawMessage(`{}`)})
	if err != nil {
		return err
	}
	st.ConfigurationGeneration = updated.Generation
	return observing
}

func (s *session) deleteAgent() error {
	st := s.status
	ns := st.RemoteNamespaceID
	if st.RemoteID != "" {
		a, err := s.remote.GetAgent(s.ctx, ns, st.RemoteID)
		if err == nil {
			if a.Status == "deleting" {
				return s.waitAfterDelete("DeleteAgent", nil)
			}
			return s.waitAfterDelete("DeleteAgent", s.remote.DeleteAgent(s.ctx, ns, st.RemoteID))
		}
		if !errors.Is(err, oce.ErrNotFound) {
			return err
		}
		if err := s.absent("DeleteAgent"); err != nil {
			return err
		}
		st.RemoteID = ""
	}
	if !st.ConfigurationOwned {
		return nil
	}
	_, err := s.remote.GetConfiguration(s.ctx, ns, st.ConfigurationID)
	if errors.Is(err, oce.ErrNotFound) {
		return s.absent("DeleteConfiguration")
	}
	if err != nil {
		return err
	}
	return s.waitAfterDelete("DeleteConfiguration", s.remote.DeleteConfiguration(s.ctx, ns, st.ConfigurationID))
}
