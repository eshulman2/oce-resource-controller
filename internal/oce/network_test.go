package oce

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	installationID = "ins_" + fixtureUUID
	networkingPath = "/namespaces/" + nsID + "/agents/" + agtID + "/sandbox-policy/networking"
	ceilingPath    = "/installation/sandbox-network-policy-ceiling"
	grantJSON      = `{"id":"docs","binary":"/usr/bin/curl","host":"docs.example.test","ports":[{"from":443,"to":443}]}`
	policyBase     = `{"id":"sbp_` + fixtureUUID + `","namespaceId":"@ns","agentId":"@agt","version":2,"additions":[` + grantJSON + `]`
	pendingJSON    = `,"application":{"id":"` + fixtureUUID + `","revisionId":"@rev","policyVersion":2,"state":"pending","requestedBy":"user","requestedAt":"2026-12-10T10:00:00Z"}`
	viewJSON       = `{"policy":` + policyBase + `},"editingEnabled":true,"protectedExecution":false,"ceiling":[],"repositoryNetworkPolicyCeiling":[],"defaults":null,"capability":{"wildcards":true,"portRanges":true,"live":true},"defaultsRevisionId":"@rev","deployedPolicyVersion":2,"configuration":{"actions":{"apply":{"available":true}}}}`
	ceilingJSON    = `{"installationId":"` + installationID + `","version":2,"rules":[` + grantJSON + `],"updatedAt":"2026-12-24T00:00:00Z","updatedBy":"user"}`
)

func contractClient(t *testing.T, method, uri, body string, status int, data string) *Client {
	t.Helper()
	return checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.RequestURI() != uri || r.Header.Get("x-api-key") != testKey || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if body == "" {
			if len(b) > 0 {
				t.Errorf("unexpected body %s", b)
			}
		} else {
			var want, got any
			if r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(b, &got) != nil || json.Unmarshal([]byte(fixtureIDs.Replace(body)), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected body %s, want %s", b, body)
			}
		}
		w.WriteHeader(status)
		if status != 204 {
			fmt.Fprint(w, fixtureIDs.Replace(dataEnvelope(data)))
		}
	}))
}

func TestNetworkLifecycle(t *testing.T) {
	ctx := t.Context()
	grants := []NetworkGrant{{ID: "docs", Binary: "/usr/bin/curl", Host: "docs.example.test", Ports: []PortRange{{From: 443, To: 443}}}}
	c := contractClient(t, "GET", networkingPath, "", 200, viewJSON)
	v, err := c.GetNetworkPolicy(ctx, nsID, agtID)
	if err != nil || !v.Enforced(revID) || !v.EditingEnabled || v.ProtectedExecution == nil || *v.ProtectedExecution || v.Capability == nil || !v.Capability.Live || v.Capability.DistinguishesExecutable != nil || v.Configuration == nil || !v.Configuration.Actions.Apply.Available || v.Configuration.Actions.Save.Available {
		t.Fatalf("view=%+v err=%v", v, err)
	}
	if v.Enforced("rev_123e4567-e89b-42d3-a456-426614174111") {
		t.Error("stale deployment proof")
	}
	const body = `{"expectedVersion":1,"additions":[` + grantJSON + `]}`
	c = contractClient(t, "POST", networkingPath+"/validate", body, 200, `{"success":true,"data":{"additions":[`+grantJSON+`],"restrictions":[]}}`)
	normalized, err := c.ValidateNetworkPolicy(ctx, nsID, agtID, 1, grants)
	if err != nil || !reflect.DeepEqual(normalized, grants) {
		t.Fatalf("preview %v %v", normalized, err)
	}
	c = contractClient(t, "PUT", networkingPath, body, 200, policyBase+"}")
	if saved, err := c.SaveNetworkPolicy(ctx, nsID, agtID, 1, grants); err != nil || saved.Version != 2 {
		t.Fatalf("save %v %v", saved, err)
	}
	c = contractClient(t, "POST", networkingPath+"/apply", `{"expectedVersion":2,"revisionId":"@rev"}`, 202, policyBase+pendingJSON+"}")
	if p, err := c.ApplyNetworkPolicy(ctx, nsID, agtID, 2, revID); err != nil || p.Application.ID != fixtureUUID {
		t.Fatalf("apply %v %v", p, err)
	}
	c = contractClient(t, "GET", ceilingPath, "", 200, ceilingJSON)
	if got, err := c.GetNetworkPolicyCeiling(ctx); err != nil || got.InstallationID != installationID {
		t.Fatalf("ceiling %v %v", got, err)
	}
	const ceilingBody = `{"expectedVersion":1,"rules":[` + grantJSON + `]}`
	c = contractClient(t, "POST", ceilingPath+"/validate", ceilingBody, 200, `{"success":true,"data":{"rules":[`+grantJSON+`]}}`)
	if got, err := c.ValidateNetworkPolicyCeiling(ctx, 1, grants); err != nil || !reflect.DeepEqual(got, grants) {
		t.Fatalf("ceiling preview %v %v", got, err)
	}
	c = contractClient(t, "PUT", ceilingPath, ceilingBody, 200, ceilingJSON)
	if got, err := c.SaveNetworkPolicyCeiling(ctx, installationID, 1, grants); err != nil || got.Version != 2 {
		t.Fatalf("ceiling save %v %v", got, err)
	}
}

func TestPolicyEnforcementEvidence(t *testing.T) {
	v := NetworkPolicyView{Policy: NetworkPolicy{Version: 2}, DefaultsRevisionID: revID, DeployedPolicyVersion: 2}
	a := &NetworkApplication{RevisionID: revID, PolicyVersion: 2, State: "pending"}
	v.Policy.Application = a
	v.Policy.Applied = &NetworkApplied{RevisionID: revID, PolicyVersion: 2}
	if v.Enforced(revID) {
		t.Error("pending overrides historical evidence")
	}
	a.State = "failed"
	if v.Enforced(revID) {
		t.Error("failed overrides historical evidence")
	}
	a.State = "applied"
	v.DeployedPolicyVersion = 1
	if !v.Enforced(revID) {
		t.Error("live confirmation missing")
	}
	v.Policy.Applied.PolicyVersion = 1
	if v.Enforced(revID) {
		t.Error("stale live confirmation")
	}
	v.Policy.Applied = nil
	if v.Enforced(revID) {
		t.Error("missing live confirmation")
	}
	v.Policy.Application = nil
	v.DeployedPolicyVersion = 2
	v.DefaultsRevisionID = ""
	if v.Enforced(revID) || v.Enforced("") {
		t.Error("missing deployment identity")
	}
}

func TestNetworkRefusals(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		data string
		want error
	}{
		{`{"success":false,"error":{"details":[{"code":"SECRET_VALUE"}]}}`, ErrInvalid},
		{`{"success":true,"data":{}}`, ErrProtocol},
		{`{"data":{"rules":[],"additions":[]}}`, ErrProtocol},
	} {
		c := fixtureClient(t, 200, dataEnvelope(tc.data))
		_, err := c.ValidateNetworkPolicy(ctx, nsID, agtID, 1, []NetworkGrant{})
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "SECRET_VALUE") {
			t.Errorf("agent: %v", err)
		}
		_, err = c.ValidateNetworkPolicyCeiling(ctx, 1, []NetworkGrant{})
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "SECRET_VALUE") {
			t.Errorf("ceiling: %v", err)
		}
	}
	for _, bad := range []string{
		strings.Replace(viewJSON, "@ns", "ns_123e4567-e89b-42d3-a456-426614174111", 1),
		strings.Replace(viewJSON, "sbp_", "agt_", 1),
		strings.Replace(viewJSON, "@agt", "agt_123e4567-e89b-42d3-a456-426614174111", 1),
		strings.Replace(viewJSON, `"version":2`, `"version":0`, 1),
		strings.Replace(viewJSON, `"live":true`, `"live":null`, 1),
		strings.Replace(viewJSON, `"from":443`, `"from":444`, 1),
		strings.Replace(viewJSON, `"from":443`, `"extra":true,"from":443`, 1),
		strings.Replace(viewJSON, `"id":"docs"`, `"subject":"retired","id":"docs"`, 1),
		strings.Replace(viewJSON, "@rev", "wrong", 1),
	} {
		if _, err := fixtureClient(t, 200, dataEnvelope(bad)).GetNetworkPolicy(ctx, nsID, agtID); !errors.Is(err, ErrProtocol) {
			t.Errorf("accepted %s: %v", bad, err)
		}
	}
	for _, bad := range []string{policyBase + "}", policyBase + strings.Replace(pendingJSON, "pending", "applied", 1) + "}", policyBase + strings.Replace(pendingJSON, `"policyVersion":2`, `"policyVersion":1`, 1) + "}", policyBase + strings.Replace(pendingJSON, "@rev", "rev_123e4567-e89b-42d3-a456-426614174111", 1) + "}"} {
		if _, err := fixtureClient(t, 202, dataEnvelope(bad)).ApplyNetworkPolicy(ctx, nsID, agtID, 2, revID); !errors.Is(err, ErrProtocol) {
			t.Errorf("invalid admission: %v", err)
		}
	}
	if _, err := fixtureClient(t, 200, dataEnvelope(ceilingJSON)).SaveNetworkPolicyCeiling(ctx, "ins_123e4567-e89b-42d3-a456-426614174111", 1, []NetworkGrant{}); !errors.Is(err, ErrProtocol) {
		t.Errorf("wrong installation: %v", err)
	}
	if _, err := fixtureClient(t, 200, dataEnvelope(policyBase+"}")).SaveNetworkPolicy(ctx, nsID, agtID, 2, []NetworkGrant{}); !errors.Is(err, ErrProtocol) {
		t.Errorf("stale save: %v", err)
	}
}

func TestLargeLegacyPolicyView(t *testing.T) {
	data := strings.Replace(viewJSON, `"protectedExecution":false`, `"protectedExecution":null`, 1)
	data = strings.Replace(data, `"capability":{"wildcards":true,"portRanges":true,"live":true}`, `"capability":null`, 1)
	c := fixtureClient(t, 200, strings.Repeat(" ", maxResponse)+dataEnvelope(data))
	v, err := c.GetNetworkPolicy(t.Context(), nsID, agtID)
	if err != nil || v.Capability != nil || v.ProtectedExecution != nil {
		t.Fatalf("large legacy view: %+v %v", v, err)
	}
}

func TestSetNetworkPolicyEditing(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		body := fmt.Sprintf(`{"enabled":%t}`, enabled)
		reply := fmt.Sprintf(`{"sandboxPolicyEditing":%t,`, enabled) + agentFixture[1:]
		c := contractClient(t, "PATCH", networkingPath+"/editing", body, 200, reply)
		if _, err := c.SetNetworkPolicyEditing(t.Context(), nsID, agtID, enabled); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{agentFixture, `{"sandboxPolicyEditing":false,` + agentFixture[1:], `{"sandboxPolicyEditing":true,` + strings.Replace(agentFixture[1:], "@ns", "ns_123e4567-e89b-42d3-a456-426614174111", 1)} {
		if _, err := fixtureClient(t, 200, dataEnvelope(bad)).SetNetworkPolicyEditing(t.Context(), nsID, agtID, true); !errors.Is(err, ErrProtocol) {
			t.Errorf("accepted invalid editing response: %v", err)
		}
	}
}
