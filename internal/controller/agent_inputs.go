package controller

import (
	"bytes"
	"encoding/json"
	"reflect"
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
			return want, problem("Unsupported", "Select an existing catalogID. This API cannot verify a plugin release reference.")
		}
		if _, dup := plugins[p.CatalogID]; dup || p.CatalogID == "" {
			return want, oce.ErrInvalid
		}
		selection := oce.PluginSelection{Enabled: p.Enabled}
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
		plugins[p.CatalogID] = selection
	}
	bindings := []oce.CredentialBinding{}
	for _, binding := range spec.CredentialSources {
		id, err := s.reference(binding.SourceRef.Name, &api.OceCredentialSource{})
		if err != nil {
			return want, err
		}
		bindings = append(bindings, oce.CredentialBinding{SourceID: id, Environment: binding.Environment})
	}
	auth := json.RawMessage("null")
	if ref := spec.HarnessCredentialSourceRef; ref != nil {
		id, err := s.reference(ref.Name, &api.OceCredentialSource{})
		if err != nil {
			return want, err
		}
		if !slices.ContainsFunc(bindings, func(b oce.CredentialBinding) bool { return b.SourceID == id }) {
			bindings = append(bindings, oce.CredentialBinding{SourceID: id})
		}
		auth, _ = json.Marshal(map[string]string{"method": "credential_source", "sourceId": id})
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
func (d agentInputs) matches(mode string, plugins oce.PluginSelections, sources []oce.CredentialBinding, auth json.RawMessage) bool {
	if mode != d.draft.ExecutionMode || !slices.Equal(sources, *d.draft.CredentialSources) {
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
	if expected.Method == "" && got.Method == "runtime" {
		return true
	}
	return reflect.DeepEqual(expected, got)
}
func (s *session) workspace(files map[string]string) error {
	st := s.status
	for name, content := range files {
		file, err := s.remote.GetWorkspaceFile(s.ctx, st.RemoteNamespaceID, st.RemoteID, name)
		if err != nil {
			return err
		}
		if file.Content != content {
			_, err = s.remote.PutWorkspaceFile(s.ctx, st.RemoteNamespaceID, st.RemoteID, name, content)
			if err != nil {
				return err
			}
			return problem("WorkspaceUpdating", "Waiting to verify updated workspace content.")
		}
	}
	return nil
}
