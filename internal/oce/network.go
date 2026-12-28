package oce

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

// A policy view may include two full grant lists, a driver schema and defaults.
const maxPolicyResponse = 64 << 20

type PortRange struct {
	From int32 `json:"from"`
	To   int32 `json:"to"`
}
type NetworkGrant struct {
	ID     string      `json:"id"`
	Binary string      `json:"binary"`
	Host   string      `json:"host"`
	Ports  []PortRange `json:"ports"`
}

// Ignore unrelated view metadata, but never silently drop a selector or range.
func (g *NetworkGrant) UnmarshalJSON(data []byte) error {
	type wire NetworkGrant
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode((*wire)(g))
}

var (
	grantID     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
	executable  = regexp.MustCompile(`^/[^\s\x00-\x1f\x7f]+$`)
	destination = regexp.MustCompile(`^[a-z0-9*.-]{1,253}$`)
)

func validGrants(grants []NetworkGrant) bool {
	if grants == nil || len(grants) > 16384 {
		return false
	}
	ids := make(map[string]bool, len(grants))
	for _, g := range grants {
		if !grantID.MatchString(g.ID) || ids[g.ID] || !destination.MatchString(g.Host) || !executable.MatchString(g.Binary) || utf8.RuneCountInString(g.Binary) > 512 || len(g.Ports) == 0 || len(g.Ports) > 16 {
			return false
		}
		ids[g.ID] = true
		for part := range strings.SplitSeq(g.Binary[1:], "/") {
			if part == "" || part == "." || part == ".." {
				return false
			}
		}
		for _, r := range g.Ports {
			if r.From < 1 || r.From > r.To || r.To > 65535 {
				return false
			}
		}
	}
	return true
}

type NetworkPolicy struct {
	ID          string              `json:"id"`
	NamespaceID string              `json:"namespaceId"`
	AgentID     string              `json:"agentId"`
	Version     int32               `json:"version"`
	Additions   []NetworkGrant      `json:"additions"`
	Application *NetworkApplication `json:"application,omitempty"`
	Applied     *NetworkApplied     `json:"applied,omitempty"`
}
type NetworkApplication struct {
	ID            string `json:"id"`
	RevisionID    string `json:"revisionId"`
	PolicyVersion int32  `json:"policyVersion"`
	State         string `json:"state"`
}
type NetworkApplied struct {
	RevisionID    string `json:"revisionId"`
	PolicyVersion int32  `json:"policyVersion"`
}

func (p NetworkPolicy) validFor(ns, agent string) bool {
	if p.ID != "sbp_"+strings.TrimPrefix(agent, "agt_") || p.NamespaceID != ns || p.AgentID != agent || p.Version < 1 || !validGrants(p.Additions) {
		return false
	}
	if a := p.Application; a != nil && (!uuidV4.MatchString(a.ID) || !validID(a.RevisionID, "rev") || a.PolicyVersion != p.Version || !oneOf(a.State, "pending", "applied", "failed")) {
		return false
	}
	a := p.Applied
	return a == nil || (validID(a.RevisionID, "rev") && a.PolicyVersion > 0 && a.PolicyVersion <= p.Version)
}

type NetworkPolicyView struct {
	Policy                NetworkPolicy         `json:"policy"`
	EditingEnabled        bool                  `json:"editingEnabled"`
	ProtectedExecution    *bool                 `json:"protectedExecution"`
	Capability            *NetworkCapability    `json:"capability"`
	Configuration         *NetworkConfiguration `json:"configuration,omitempty"`
	DefaultsRevisionID    string                `json:"defaultsRevisionId,omitempty"`
	DeployedPolicyVersion int32                 `json:"deployedPolicyVersion,omitempty"`
}
type NetworkCapability struct {
	Live                    bool  `json:"live"`
	Wildcards               bool  `json:"wildcards"`
	PortRanges              bool  `json:"portRanges"`
	DistinguishesExecutable *bool `json:"distinguishesExecutable,omitempty"`
}
type NetworkConfiguration struct {
	Actions NetworkActions `json:"actions"`
}
type NetworkActions struct {
	Read     NetworkAction `json:"read"`
	Validate NetworkAction `json:"validate"`
	Save     NetworkAction `json:"save"`
	Apply    NetworkAction `json:"apply"`
}
type NetworkAction struct {
	Available bool `json:"available"`
}

// Missing support information must never be decoded as explicit non-live support.
func (c *NetworkCapability) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Live, Wildcards, PortRanges, DistinguishesExecutable *bool
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Live == nil || wire.Wildcards == nil || wire.PortRanges == nil {
		return ErrProtocol
	}
	*c = NetworkCapability{Live: *wire.Live, Wildcards: *wire.Wildcards, PortRanges: *wire.PortRanges, DistinguishesExecutable: wire.DistinguishesExecutable}
	return nil
}

// Enforced checks policy evidence only. The caller must also confirm the
// revision is active and its deployment has succeeded.
func (v NetworkPolicyView) Enforced(revisionID string) bool {
	p := v.Policy
	if !validID(revisionID, "rev") || p.Version < 1 {
		return false
	}
	live := p.Applied != nil && p.Applied.RevisionID == revisionID && p.Applied.PolicyVersion == p.Version
	if a := p.Application; a != nil && a.RevisionID == revisionID {
		return a.State == "applied" && a.PolicyVersion == p.Version && live
	}
	return live || (v.DefaultsRevisionID == revisionID && v.DeployedPolicyVersion == p.Version)
}

func policyRequest[T any](ctx context.Context, c *Client, method string, path []string, body any, status int) (*T, error) {
	var result T
	if _, err := c.requestBounded(ctx, method, path, nil, body, status, &result, false, maxPolicyResponse); err != nil {
		return nil, err
	}
	return &result, nil
}
func networkPath(ns, agent string, rest ...string) []string {
	return append(agentPath(ns, agent, "sandbox-policy", "networking"), rest...)
}
func agentScope(ns, agent string) bool { return validID(ns, "ns") && validID(agent, "agt") }

func (c *Client) GetNetworkPolicy(ctx context.Context, ns, agent string) (*NetworkPolicyView, error) {
	if !agentScope(ns, agent) {
		return nil, ErrInvalid
	}
	type wire struct {
		NetworkPolicyView
		EditingEnabled        *bool  `json:"editingEnabled"`
		DeployedPolicyVersion *int32 `json:"deployedPolicyVersion"`
	}
	data, err := policyRequest[wire](ctx, c, "GET", networkPath(ns, agent), nil, 200)
	if err != nil {
		return nil, err
	}
	v := &data.NetworkPolicyView
	if !v.Policy.validFor(ns, agent) || data.EditingEnabled == nil || (v.DefaultsRevisionID != "" && !validID(v.DefaultsRevisionID, "rev")) {
		return nil, ErrProtocol
	}
	v.EditingEnabled = *data.EditingEnabled
	if version := data.DeployedPolicyVersion; version != nil {
		if *version <= 0 || *version > v.Policy.Version || v.DefaultsRevisionID == "" {
			return nil, ErrProtocol
		}
		v.DeployedPolicyVersion = *version
	}
	return v, nil
}

type networkDraft struct {
	ExpectedVersion int32          `json:"expectedVersion"`
	Additions       []NetworkGrant `json:"additions"`
}
type ceilingDraft struct {
	ExpectedVersion int32          `json:"expectedVersion"`
	Rules           []NetworkGrant `json:"rules"`
}

func (c *Client) preview(ctx context.Context, path []string, draft any, field string) ([]NetworkGrant, error) {
	type result struct {
		Success *bool                      `json:"success"`
		Data    map[string]json.RawMessage `json:"data"`
	}
	response, err := policyRequest[result](ctx, c, "POST", path, draft, 200)
	if err != nil {
		return nil, err
	}
	if response.Success == nil {
		return nil, ErrProtocol
	}
	if !*response.Success {
		return nil, ErrInvalid
	}
	var grants []NetworkGrant
	if json.Unmarshal(response.Data[field], &grants) != nil || !validGrants(grants) {
		return nil, ErrProtocol
	}
	return grants, nil
}

func (c *Client) ValidateNetworkPolicy(ctx context.Context, ns, agent string, version int32, additions []NetworkGrant) ([]NetworkGrant, error) {
	if !agentScope(ns, agent) || version < 1 || !validGrants(additions) {
		return nil, ErrInvalid
	}
	return c.preview(ctx, networkPath(ns, agent, "validate"), networkDraft{version, additions}, "additions")
}

func (c *Client) SaveNetworkPolicy(ctx context.Context, ns, agent string, version int32, additions []NetworkGrant) (*NetworkPolicy, error) {
	if !agentScope(ns, agent) || version < 1 || !validGrants(additions) {
		return nil, ErrInvalid
	}
	p, err := policyRequest[NetworkPolicy](ctx, c, "PUT", networkPath(ns, agent), networkDraft{version, additions}, 200)
	if err != nil {
		return nil, err
	}
	if !p.validFor(ns, agent) || p.Version != version+1 || !reflect.DeepEqual(p.Additions, additions) {
		return nil, ErrProtocol
	}
	return p, nil
}

func (c *Client) ApplyNetworkPolicy(ctx context.Context, ns, agent string, version int32, revisionID string) (*NetworkPolicy, error) {
	if !agentScope(ns, agent) || version < 1 || !validID(revisionID, "rev") {
		return nil, ErrInvalid
	}
	body := struct {
		ExpectedVersion int32  `json:"expectedVersion"`
		RevisionID      string `json:"revisionId"`
	}{version, revisionID}
	p, err := policyRequest[NetworkPolicy](ctx, c, "POST", networkPath(ns, agent, "apply"), body, 202)
	if err != nil {
		return nil, err
	}
	a := p.Application
	if !p.validFor(ns, agent) || p.Version != version || a == nil || a.RevisionID != revisionID || a.State != "pending" {
		return nil, ErrProtocol
	}
	return p, nil
}

type NetworkPolicyCeiling struct {
	InstallationID string         `json:"installationId"`
	Version        int32          `json:"version"`
	Rules          []NetworkGrant `json:"rules"`
}

func installationCeilingPath(rest ...string) []string {
	return append([]string{"installation", "sandbox-network-policy-ceiling"}, rest...)
}
func (c *Client) GetNetworkPolicyCeiling(ctx context.Context) (*NetworkPolicyCeiling, error) {
	v, err := policyRequest[NetworkPolicyCeiling](ctx, c, "GET", installationCeilingPath(), nil, 200)
	if err != nil {
		return nil, err
	}
	if !validID(v.InstallationID, "ins") || v.Version < 1 || !validGrants(v.Rules) {
		return nil, ErrProtocol
	}
	return v, nil
}
func (c *Client) ValidateNetworkPolicyCeiling(ctx context.Context, version int32, rules []NetworkGrant) ([]NetworkGrant, error) {
	if version < 1 || !validGrants(rules) {
		return nil, ErrInvalid
	}
	return c.preview(ctx, installationCeilingPath("validate"), ceilingDraft{version, rules}, "rules")
}
func (c *Client) SaveNetworkPolicyCeiling(ctx context.Context, installationID string, version int32, rules []NetworkGrant) (*NetworkPolicyCeiling, error) {
	if !validID(installationID, "ins") || version < 1 || !validGrants(rules) {
		return nil, ErrInvalid
	}
	v, err := policyRequest[NetworkPolicyCeiling](ctx, c, "PUT", installationCeilingPath(), ceilingDraft{version, rules}, 200)
	if err != nil {
		return nil, err
	}
	// A no-op replacement retains the current version.
	if v.InstallationID != installationID || v.Version < 1 || (v.Version != version && v.Version != version+1) || !reflect.DeepEqual(v.Rules, rules) {
		return nil, ErrProtocol
	}
	return v, nil
}

// SetNetworkPolicyEditing uses the temporary administrative endpoint. Saving
// additions never calls this implicitly.
func (c *Client) SetNetworkPolicyEditing(ctx context.Context, ns, agent string, enabled bool) (*Agent, error) {
	if !agentScope(ns, agent) {
		return nil, ErrInvalid
	}
	type reply struct {
		Agent
		Editing *bool `json:"sandboxPolicyEditing"`
	}
	data, err := object[reply](ctx, c, "PATCH", networkPath(ns, agent, "editing"), nil, map[string]bool{"enabled": enabled}, 200)
	if err != nil {
		return nil, err
	}
	if !data.Agent.valid(expectation{ns: ns, id: agent}) || data.Editing == nil || *data.Editing != enabled {
		return nil, ErrProtocol
	}
	return &data.Agent, nil
}
