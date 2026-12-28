package oce

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// OCE allocates type-prefixed UUIDv4 identities. Bind successful replies to
// the known IDs in the request before callers record ownership or admission.
var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var revisionCursor = regexp.MustCompile(`^v1\.[1-9][0-9]{0,14}$`)

func validID(id, prefix string) bool {
	value, ok := strings.CutPrefix(id, prefix+"_")
	return ok && uuidV4.MatchString(value)
}
func matches(want, got string) bool          { return want == "" || want == got }
func validObject(raw json.RawMessage) bool   { return len(raw) > 0 && raw[0] == '{' }
func oneOf(s string, options ...string) bool { return slices.Contains(options, s) }

type expectation struct {
	revisionSummary             bool
	id, ns, agent, config, name string
	generation                  int64
	allowPartial                bool
}
type managed interface{ valid(expectation) bool }

func resource[T managed](ctx context.Context, c *Client, method string, path []string, query url.Values, body any, status int, expect expectation) (*T, error) {
	data, err := object[T](ctx, c, method, path, query, body, status)
	if err != nil {
		return nil, err
	}
	if !(*data).valid(expect) {
		return nil, ErrProtocol
	}
	return data, nil
}
func resourceList[T managed](ctx context.Context, c *Client, path []string, expect expectation) ([]T, error) {
	rows, err := list[T](ctx, c, path)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if !row.valid(expect) {
			return nil, ErrProtocol
		}
	}
	return rows, nil
}

func (n Namespace) valid(e expectation) bool {
	return validID(n.ID, "ns") && matches(e.id, n.ID) && n.Name != "" && matches(e.name, n.Name) && oneOf(n.Status, "ready", "provisioning", "failed", "deleting")
}
func (v Configuration) valid(e expectation) bool {
	return validID(v.ID, "cfg") && matches(e.id, v.ID) && v.NamespaceID == e.ns && validID(v.NamespaceID, "ns") && v.Kind == "agent" && v.Generation > 0 && v.Generation >= e.generation && validObject(v.Values)
}
func validReadError(raw json.RawMessage) bool {
	var issue struct{ Code, Field string }
	return json.Unmarshal(raw, &issue) == nil && issue.Code == "SAVED_CONFIGURATION_UNREADABLE" && issue.Field != ""
}
func (a Agent) valid(e expectation) bool {
	if !validID(a.ID, "agt") || !matches(e.id, a.ID) || a.NamespaceID != e.ns || !validID(a.NamespaceID, "ns") || a.Name == "" || !matches(e.name, a.Name) || !validID(a.ConfigurationID, "cfg") || !matches(e.config, a.ConfigurationID) {
		return false
	}
	if len(a.ConfigurationReadError) == 0 && len(a.HarnessAuth) == 0 {
		return false
	}
	if len(a.ConfigurationReadError) > 0 && !(e.allowPartial && validReadError(a.ConfigurationReadError)) {
		return false
	}
	return oneOf(a.Status, "active", "deleting") && oneOf(a.DesiredRuntimeState, "stopped", "running") && oneOf(a.ExecutionMode, "embedded", "dedicated") && (a.ActiveRevisionID == "" || validID(a.ActiveRevisionID, "rev"))
}
func (v DeploymentReceipt) valid(e expectation) bool {
	return validID(v.RevisionID, "rev") && validID(v.NamespaceID, "ns") && v.NamespaceID == e.ns && validID(v.AgentID, "agt") && v.AgentID == e.agent && validID(v.ConfigurationID, "cfg") && v.ConfigurationID == e.config && v.ConfigurationGeneration == e.generation
}
func (v Revision) valid(e expectation) bool {
	if !validID(v.ID, "rev") || !matches(e.id, v.ID) || v.NamespaceID != e.ns || !validID(v.NamespaceID, "ns") || v.AgentID != e.agent || !validID(v.AgentID, "agt") || v.Revision < 1 {
		return false
	}
	if len(v.ConfigurationReadError) > 0 {
		return e.allowPartial && validReadError(v.ConfigurationReadError)
	}
	if !e.revisionSummary && !validObject(v.Configuration) {
		return false
	}
	if !validID(v.ConfigurationID, "cfg") || v.ConfigurationGeneration < 1 || v.Harness == nil || v.Harness.ID == "" || v.Harness.Version == "" || !oneOf(v.Harness.Mode, "embedded", "dedicated") {
		return false
	}
	return v.Plugins == nil || (v.Plugins.Plugins != nil && v.Plugins.Driver.ID != "" && v.Plugins.Driver.Implementation != "")
}
func (d Deployment) valid(e expectation) bool {
	return validID(d.DeploymentID, "rev") && d.DeploymentID == e.id && validID(d.NamespaceID, "ns") && d.NamespaceID == e.ns && validID(d.AgentID, "agt") && d.AgentID == e.agent && oneOf(d.Status, "queued", "running", "succeeded", "failed")
}
func (s CredentialSource) valid(e expectation) bool {
	if !validID(s.ID, "cs") || !matches(e.id, s.ID) || !validID(s.NamespaceID, "ns") || s.NamespaceID != e.ns || s.Name == "" || !matches(e.name, s.Name) {
		return false
	}
	switch s.Type {
	case "static":
		return s.Config != nil && oneOf(s.State, "ready", "deleting")
	case "oauth2-refresh-token", "github-app-installation":
		return oneOf(s.State, "registering", "ready", "deleting")
	default:
		return false
	}
}
func (t ConnectionTemplate) valid(e expectation) bool {
	// Usable templates may be installation-wide or owned by the URL namespace.
	if !validID(t.ID, "ctp") || !matches(e.id, t.ID) || (t.NamespaceID != "" && (!validID(t.NamespaceID, "ns") || !matches(e.ns, t.NamespaceID))) || t.DisplayName == "" || !matches(e.name, t.DisplayName) || t.Current.Version < 1 {
		return false
	}
	if t.Current.Mode == "static" {
		if len(t.Current.Destinations) == 0 {
			return false
		}
		for _, d := range t.Current.Destinations {
			if d.Host == "" || d.Path == "" || d.Port < 1 || d.Port > 65535 || d.Method == "" {
				return false
			}
		}
		return true
	}
	return oneOf(t.Current.Mode, "manual", "mcp_discovery")
}
func (r NamedResource) valid(e expectation) bool {
	return validID(r.ID, e.id) && r.Name != "" && r.NamespaceID == e.ns && validID(r.NamespaceID, "ns")
}
