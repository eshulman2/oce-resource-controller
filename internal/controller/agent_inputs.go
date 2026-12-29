package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
	core "k8s.io/api/core/v1"
)

type agentInputs struct {
	draft oce.AgentDraft
	files map[string]string
}

func (s *session) agentInputs(spec api.OceAgentSpec) (agentInputs, error) {
	want := agentInputs{files: map[string]string{}}
	for _, file := range spec.WorkspaceFiles {
		if !slices.Contains([]string{"AGENTS.md", "SOUL.md", "IDENTITY.md", "USER.md"}, file.Name) || (file.Inline == nil) == (file.ConfigMapKeyRef == nil) {
			return want, oce.ErrInvalid
		}
		if _, exists := want.files[file.Name]; exists {
			return want, oce.ErrInvalid
		}
		var content string
		if ref := file.ConfigMapKeyRef; ref != nil {
			cm := &core.ConfigMap{}
			if err := s.get(ref.Name, cm); err != nil {
				return want, err
			}
			var ok bool
			if content, ok = cm.Data[ref.Key]; !ok {
				return want, problem("ConfigMapUnavailable", "Provide the selected key in the local ConfigMap data.")
			}
		} else {
			content = *file.Inline
		}
		if !utf8.ValidString(content) || len(content) > 16<<10 || strings.ContainsRune(content, 0) {
			return want, oce.ErrInvalid
		}
		want.files[file.Name] = content
	}
	plugins := oce.PluginSelections{}
	for _, p := range spec.Plugins {
		if p.PluginReleaseRef != nil {
			return want, problem("Unsupported", "Select a published occ-import ID pinned by its digest. This API cannot verify a plugin release reference.")
		}
		if _, dup := plugins[p.CatalogID]; dup || p.CatalogID == "" {
			return want, oce.ErrInvalid
		}
		selection := oce.PluginSelection{Enabled: p.Enabled, ReleaseSHA256: p.ReleaseSHA256}
		if p.Policy != nil {
			var fields map[string]json.RawMessage
			if json.Unmarshal(p.Policy.Raw, &fields) != nil || fields == nil {
				return want, oce.ErrInvalid
			}
			for k, v := range fields {
				switch k {
				case "driverPolicy":
					selection.DriverPolicy = v
				case "approvers":
					selection.Approvers = v
				case "toolDefaults":
					selection.ToolDefaults = v
				case "tools":
					selection.Tools = v
				default:
					return want, problem("InvalidSpec", "Use only driverPolicy, approvers, toolDefaults or tools under plugin policy.")
				}
			}
		}
		if err := validatePlugin(p.CatalogID, selection); err != nil {
			return want, err
		}
		plugins[p.CatalogID] = selection
	}
	bindings, auth, err := s.credentialBindings(spec)
	if err != nil {
		return want, err
	}
	mode := spec.ExecutionMode
	if mode == "" {
		mode = "dedicated"
	}
	want.draft = oce.AgentDraft{ExecutionMode: mode, Plugins: &plugins, CredentialSources: &bindings, HarnessAuth: auth}
	return want, nil
}

// JSON object order and whitespace are insignificant. Preserve number precision.
func jsonEqual(a, b any) bool {
	canonical := func(v any) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		var value any
		if d.Decode(&value) != nil {
			return nil
		}
		out, _ := json.Marshal(value)
		return out
	}
	left, right := canonical(a), canonical(b)
	return left != nil && bytes.Equal(left, right)
}
func (d agentInputs) matchesDraft(a *oce.Agent) bool {
	return slices.Equal(a.CredentialSources, *d.draft.CredentialSources) && d.matchesSettings(a.ExecutionMode, a.Plugins, a.HarnessAuth)
}
func (d agentInputs) matchesSettings(mode string, plugins oce.PluginSelections, auth json.RawMessage) bool {
	if mode != d.draft.ExecutionMode {
		return false
	}
	if (len(plugins) > 0 || len(*d.draft.Plugins) > 0) && !jsonEqual(plugins, d.draft.Plugins) {
		return false
	}
	// Saved revisions may include driver-specific fields alongside the binding.
	var expected, got struct{ Method, SourceID string }
	if json.Unmarshal(d.draft.HarnessAuth, &expected) != nil {
		return false
	}
	if len(auth) != 0 && json.Unmarshal(auth, &got) != nil {
		return false
	}
	return expected == got
}
func (s *session) workspace(files map[string]string) error {
	st := s.status
	for name, content := range files {
		file, err := s.remote.GetWorkspaceFile(s.ctx, st.RemoteNamespaceID, st.RemoteID, name)
		// Called only after the exact agent, deployment and revision match.
		// A file GET can return 404 for a document that PUT can create.
		if err != nil && !errors.Is(err, oce.ErrNotFound) {
			return err
		}
		if file == nil || file.Content != content {
			_, err = s.remote.PutWorkspaceFile(s.ctx, st.RemoteNamespaceID, st.RemoteID, name, content)
			if err != nil {
				return err
			}
			return problem("WorkspaceUpdating", "Waiting to verify updated workspace content.")
		}
	}
	return nil
}

// OCE saves one snapshot per source ID, combining explicit bindings with
// credentials selected by hosted plugin servers. Only direct bindings carry
// environment names. Repository snapshots do not expose a source-ID mapping.
func (d agentInputs) matchesRevision(rev *oce.Revision) (bool, error) {
	if !emptyBindings(rev.SecretBindings) {
		return false, problem("Unsupported", "The active revision contains unmanaged configuration credentials. Inspect its bindings before redeploying.")
	}
	var plugins oce.PluginSelections
	if rev.Plugins != nil {
		plugins = rev.Plugins.Plugins
	}
	// OCE removes idle MCP bindings from revisions, while preserving them in
	// the editable draft. Compare the same admitted selection shape.
	expected := d
	activePlugins := revisionPlugins(*d.draft.Plugins)
	expected.draft.Plugins = &activePlugins
	if !expected.matchesSettings(rev.Harness.Mode, plugins, rev.HarnessAuth) {
		return false, nil
	}
	direct := make(map[string]string)
	for _, binding := range *d.draft.CredentialSources {
		direct[binding.SourceID] = binding.Environment
	}
	derived := map[string]bool{}
	for id, selection := range plugins {
		if !selection.Enabled {
			continue
		}
		if strings.HasPrefix(id, "occ-plugin:") {
			policy, err := parseManagedPolicy(selection.DriverPolicy)
			if err != nil {
				return false, err
			}
			for _, source := range policy.Credentials {
				derived[source] = true
			}
			for _, server := range policy.Servers {
				if source := server.sourceID(); source != "" {
					derived[source] = true
				}
			}
			continue
		}
		if !strings.HasPrefix(id, "occ-import:") {
			continue
		}
		var policy importedPolicy
		if json.Unmarshal(selection.DriverPolicy, &policy) != nil {
			continue
		}
		for _, server := range policy.Servers {
			if server.SourceID != "" {
				derived[server.SourceID] = true
			}
		}
	}
	// Consume each ID once, including sources selected both directly and by
	// a plugin. A second occurrence cannot satisfy either group again.
	environmentDrift := false
	for _, binding := range rev.CredentialSources {
		id := binding.SourceID
		expected, isDirect := direct[id]
		if !isDirect && (!derived[id] || binding.Environment != "") {
			return false, problem("Unsupported", "The active revision has a duplicate or unexplained credential binding. Check repository and driver-managed sources.")
		}
		if isDirect && expected != binding.Environment {
			environmentDrift = true
		}
		delete(direct, id)
		delete(derived, id)
	}
	if len(derived) > 0 {
		return false, problem("Unsupported", "The active revision lacks a credential source required by an enabled plugin. Check its server bindings in OCE.")
	}
	return len(direct) == 0 && !environmentDrift, nil
}
