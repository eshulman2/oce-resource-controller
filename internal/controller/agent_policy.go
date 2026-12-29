package controller

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

var (
	releaseDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
	serverName    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)
)

type importedPolicy struct {
	ReleaseSHA256 string `json:"releaseSha256"`
	Servers       map[string]struct {
		SourceID  string                                `json:"sourceId"`
		ToolNames []string                              `json:"toolNames"`
		Tools     map[string]map[string]json.RawMessage `json:"tools,omitempty"`
	} `json:"servers"`
}

// Preserve the original policy bytes when sending the reviewed selection.
func validatePlugin(id string, selection oce.PluginSelection) error {
	if selection.ReleaseSHA256 != "" && !releaseDigest.MatchString(selection.ReleaseSHA256) {
		return problem("InvalidSpec", "Use 64 lowercase hexadecimal digits for releaseSha256.")
	}
	if !selection.Enabled {
		return nil
	}
	if strings.HasPrefix(id, "occ-plugin:") {
		return validateManagedPlugin(id, selection)
	}
	digest, ok := strings.CutPrefix(id, "occ-import:")
	if !ok {
		return problem("Unsupported", "Enable a published occ-import ID or a versioned occ-plugin ID with releaseSha256.")
	}
	if !releaseDigest.MatchString(digest) {
		return problem("InvalidSpec", "Use occ-import: followed by the 64 lowercase hexadecimal digits of the release digest.")
	}
	if selection.ReleaseSHA256 != "" && selection.ReleaseSHA256 != digest {
		return problem("InvalidSpec", "The imported catalog digest and releaseSha256 must match.")
	}
	if len(selection.DriverPolicy) == 0 {
		return nil
	}
	// Go struct field decoding also accepts case-insensitive keys. The wire
	// contract requires these exact spellings for a pinned policy.
	var fields map[string]json.RawMessage
	if json.Unmarshal(selection.DriverPolicy, &fields) != nil || len(fields) != 2 || fields["releaseSha256"] == nil || fields["servers"] == nil {
		return problem("InvalidSpec", "Imported driverPolicy requires exactly releaseSha256 and servers.")
	}
	var policy importedPolicy
	decoder := json.NewDecoder(bytes.NewReader(selection.DriverPolicy))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&policy) != nil || policy.ReleaseSHA256 != digest || policy.Servers == nil {
		return problem("InvalidSpec", "Set driverPolicy.releaseSha256 to the imported digest and specify the servers object.")
	}
	for name, server := range policy.Servers {
		if !serverName.MatchString(name) || !strings.HasPrefix(server.SourceID, "cs_") || server.ToolNames == nil {
			return problem("InvalidSpec", "Each imported server needs a valid name, credential sourceId and toolNames list.")
		}
	}
	return nil
}

func (s *session) credentialBindings(spec api.OceAgentSpec) ([]oce.CredentialBinding, json.RawMessage, error) {
	auth := json.RawMessage("null")
	var harnessID string
	if ref := spec.HarnessCredentialSourceRef; ref != nil {
		source := &api.OceCredentialSource{}
		id, err := s.reference(ref.Name, source)
		if err != nil {
			return nil, nil, err
		}
		if source.Status.SourceType == "" {
			return nil, nil, pendingRef
		}
		if source.Status.SourceType == "github-app-installation" {
			return nil, nil, problem("InvalidSpec", "Use a compatible model credential for harness authentication.")
		}
		harnessID = id
		auth, _ = json.Marshal(map[string]string{"method": "credential_source", "sourceId": id})
	}
	bindings := []oce.CredentialBinding{}
	ids := map[string]bool{}
	envs := map[string]bool{}
	for _, binding := range spec.CredentialSources {
		source := &api.OceCredentialSource{}
		id, err := s.reference(binding.SourceRef.Name, source)
		if err != nil {
			return nil, nil, err
		}
		if source.Status.SourceType == "" {
			return nil, nil, pendingRef
		}
		if ids[id] {
			return nil, nil, problem("InvalidSpec", "List each credential source only once.")
		}
		ids[id] = true
		env := binding.Environment
		switch {
		case id == harnessID || source.Status.SourceType == "github-app-installation":
			if env != "" {
				return nil, nil, problem("InvalidSpec", "Omit environment on the model login and GitHub App credentials.")
			}
		case !source.Status.HasConnectionTemplate:
			return nil, nil, problem("InvalidSpec", "Direct service credentials require an associated OCE connection template.")
		default:
			key := env
			if env == "Z_AI_API_KEY" {
				key = "ZAI_API_KEY"
			}
			if !allowedEnvironment(env) || envs[key] {
				return nil, nil, problem("InvalidSpec", "Set a distinct, non-reserved uppercase environment name for each direct template-backed credential.")
			}
			envs[key] = true
		}
		bindings = append(bindings, oce.CredentialBinding{SourceID: id, Environment: env})
	}
	if harnessID != "" && !ids[harnessID] {
		bindings = append(bindings, oce.CredentialBinding{SourceID: harnessID})
	}
	if len(bindings) > 64 {
		return nil, nil, problem("InvalidSpec", "Use at most 64 credential sources including the model login.")
	}
	return bindings, auth, nil
}
