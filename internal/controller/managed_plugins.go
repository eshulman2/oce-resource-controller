package controller

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

// OCE encodes unusual manifest versions as ~ followed by base64url. Copy the
// published catalog ID rather than deriving an ID from a display version.
var managedPluginID = regexp.MustCompile(`^occ-plugin:\S+@([a-zA-Z0-9._-]+|~[a-zA-Z0-9_-]+)$`)
var credentialSlot = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

type managedToolPolicy struct {
	Approval string `json:"approval,omitempty"`
}

type managedServer struct {
	SourceID json.RawMessage              `json:"sourceId"`
	Tools    map[string]managedToolPolicy `json:"tools"`
}

func (s managedServer) sourceID() string {
	var id string
	_ = json.Unmarshal(s.SourceID, &id)
	return id
}

type managedPolicy struct {
	Credentials map[string]string        `json:"credentials,omitempty"`
	Servers     map[string]managedServer `json:"servers,omitempty"`
}

func validateManagedPlugin(id string, selection oce.PluginSelection) error {
	if !managedPluginID.MatchString(id) || !releaseDigest.MatchString(selection.ReleaseSHA256) {
		return problem("InvalidSpec", "Copy the versioned occ-plugin catalog ID and set its reviewed releaseSha256.")
	}
	if len(selection.Approvers) > 0 || len(selection.ToolDefaults) > 0 || len(selection.Tools) > 0 {
		return problem("InvalidSpec", "Managed plugins accept enablement, releaseSha256 and component bindings in driverPolicy.")
	}
	_, err := parseManagedPolicy(selection.DriverPolicy)
	return err
}

func parseManagedPolicy(raw json.RawMessage) (managedPolicy, error) {
	var policy managedPolicy
	if len(raw) == 0 {
		return policy, nil
	}
	invalid := problem("InvalidSpec", "Managed driverPolicy accepts credentials or servers with sourceId and selected tools. Keep the release pin at the selection's top level.")
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&policy) != nil || policy.Credentials == nil && policy.Servers == nil {
		return policy, invalid
	}
	if policy.Credentials != nil {
		if len(policy.Credentials) != 1 {
			return policy, invalid
		}
		for slot, source := range policy.Credentials {
			if !credentialSlot.MatchString(slot) || !strings.HasPrefix(source, "cs_") {
				return policy, invalid
			}
		}
	}
	for _, server := range policy.Servers {
		if server.Tools == nil || len(server.SourceID) == 0 || string(server.SourceID) != "null" && !strings.HasPrefix(server.sourceID(), "cs_") {
			return policy, invalid
		}
		for _, tool := range server.Tools {
			if tool.Approval != "" && tool.Approval != "none" && tool.Approval != "all_actions" {
				return policy, invalid
			}
		}
	}
	return policy, nil
}

// Match OCE's revisionSelections: an idle MCP account remains in the draft,
// but contributes neither a server selection nor a credential to the revision.
func revisionPlugins(plugins oce.PluginSelections) oce.PluginSelections {
	active := make(oce.PluginSelections, len(plugins))
	for id, selection := range plugins {
		if selection.Enabled && strings.HasPrefix(id, "occ-plugin:") && len(selection.DriverPolicy) > 0 {
			policy, err := parseManagedPolicy(selection.DriverPolicy)
			if err == nil && policy.Servers != nil {
				for slot, server := range policy.Servers {
					if len(server.Tools) == 0 {
						delete(policy.Servers, slot)
					}
				}
				selection.DriverPolicy = nil
				if len(policy.Servers) > 0 || policy.Credentials != nil {
					// OCE keeps an explicit servers object beside skill credentials.
					raw, _ := json.Marshal(map[string]any{"servers": policy.Servers})
					if policy.Credentials != nil {
						raw, _ = json.Marshal(map[string]any{"credentials": policy.Credentials, "servers": policy.Servers})
					}
					selection.DriverPolicy = raw
				}
			}
		}
		active[id] = selection
	}
	return active
}
