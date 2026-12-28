package oce

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	fixtureUUID = "123e4567-e89b-42d3-a456-426614174000"
	nsID        = "ns_" + fixtureUUID
	cfgID       = "cfg_" + fixtureUUID
	agtID       = "agt_" + fixtureUUID
	revID       = "rev_" + fixtureUUID
	csID        = "cs_" + fixtureUUID
	ctpID       = "ctp_" + fixtureUUID
	reqID       = "req_" + fixtureUUID
)

var fixtureIDs = strings.NewReplacer("@ns", nsID, "@cfg", cfgID, "@agt", agtID, "@rev", revID, "@cs", csID, "@ctp", ctpID, "@req", reqID, "@pre", "pre_"+fixtureUUID, "@sa", "sa_"+fixtureUUID)

const (
	namespaceFixture     = `{"id":"@ns","name":"demo","status":"ready","existingNamespace":"backing"}`
	configurationFixture = `{"id":"@cfg","namespaceId":"@ns","kind":"agent","generation":3,"values":{"nested":[1,false]}}`
	agentFixture         = `{"id":"@agt","namespaceId":"@ns","name":"A","status":"active","configurationId":"@cfg","executionMode":"dedicated","desiredRuntimeState":"running","activeRevisionId":"@rev","harnessAuth":null}`
	revisionFixture      = `{"id":"@rev","agentId":"@agt","namespaceId":"@ns","configurationId":"@cfg","revision":1,"configurationGeneration":2,"configuration":{},"harness":{"id":"demo","version":"1","mode":"embedded"},"plugins":{"driver":{"id":"demo","implementation":"test"},"plugins":{"p":{"enabled":true,"driverPolicy":{"visible":true}}}}}`
	summaryFixture       = `{"id":"@rev","agentId":"@agt","namespaceId":"@ns","configurationId":"@cfg","revision":1,"configurationGeneration":2,"harness":{"id":"demo","version":"1","mode":"embedded"},"deploymentStatus":"succeeded","deploymentErrorCode":null}`
	receiptFixture       = `{"revisionId":"@rev","agentId":"@agt","namespaceId":"@ns","configurationId":"@cfg","configurationGeneration":2}`
	deploymentFixture    = `{"deploymentId":"@rev","agentId":"@agt","namespaceId":"@ns","status":"succeeded"}`
	credentialFixture    = `{"id":"@cs","namespaceId":"@ns","name":"key","type":"static","config":{},"state":"ready","connectionTemplateId":"@ctp"}`
	templateFixture      = `{"id":"@ctp","namespaceId":"@ns","displayName":"T","current":{"mode":"static","version":2,"destinations":[{"host":"svc.invalid","port":443,"path":"/api","method":"GET"}]}}`
)

func fixtureClient(t *testing.T, status int, body string) *Client {
	t.Helper()
	return checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, fixtureIDs.Replace(body))
	}))
}
func dataEnvelope(data string) string { return `{"data":` + data + `,"meta":{"requestId":"@req"}}` }
func TestInvalidIdentityAndScope(t *testing.T) {
	ctx := t.Context()
	first := DeployFirstRequest{Key: "k", ExpectedConfigurationID: cfgID, ExpectedGeneration: 2}
	var other = "ns_123e4567-e89b-42d3-a456-426614174111"
	tests := []struct {
		name   string
		status int
		data   string
		call   func(*Client) error
	}{
		{"configuration create missing ID", 201, `{}`, func(c *Client) error {
			_, err := c.CreateConfiguration(ctx, nsID, CreateConfigurationRequest{Values: json.RawMessage("{}")})
			return err
		}},
		{"configuration create wrong namespace", 201, strings.Replace(configurationFixture, "@ns", other, 1), func(c *Client) error {
			_, err := c.CreateConfiguration(ctx, nsID, CreateConfigurationRequest{Values: json.RawMessage("{}")})
			return err
		}},
		{"configuration get missing generation", 200, strings.Replace(configurationFixture, `"generation":3,`, "", 1), func(c *Client) error { _, err := c.GetConfiguration(ctx, nsID, cfgID); return err }},
		{"configuration patch stale generation", 200, configurationFixture, func(c *Client) error {
			_, err := c.UpdateConfiguration(ctx, nsID, cfgID, UpdateConfigurationRequest{ExpectedGeneration: 3, Values: json.RawMessage("{}")})
			return err
		}},
		{"namespace get wrong ID", 200, strings.Replace(namespaceFixture, "@ns", other, 1), func(c *Client) error { _, err := c.GetNamespace(ctx, nsID); return err }},
		{"namespace list null row", 200, `[null]`, func(c *Client) error { _, err := c.ListNamespaces(ctx); return err }},
		{"agent create wrong configuration", 201, strings.Replace(agentFixture, "@cfg", "cfg_123e4567-e89b-42d3-a456-426614174111", 1), func(c *Client) error {
			_, err := c.CreateAgent(ctx, nsID, CreateAgentRequest{Name: "A", AgentDraft: AgentDraft{ConfigurationID: cfgID}})
			return err
		}},
		{"agent status missing state", 200, strings.Replace(agentFixture, `"desiredRuntimeState":"running",`, "", 1), func(c *Client) error { _, err := c.GetAgent(ctx, nsID, agtID); return err }},
		{"async delete unrelated agent", 202, strings.Replace(agentFixture, "@ns", other, 1), func(c *Client) error { return c.DeleteAgent(ctx, nsID, agtID) }},
		{"first deployment empty", 202, `{}`, func(c *Client) error { _, err := c.DeployFirst(ctx, nsID, agtID, first); return err }},
		{"first deployment wrong generation", 202, strings.Replace(receiptFixture, ":2", ":3", 1), func(c *Client) error { _, err := c.DeployFirst(ctx, nsID, agtID, first); return err }},
		{"recovery wrong configuration", 200, strings.Replace(receiptFixture, "@cfg", "cfg_123e4567-e89b-42d3-a456-426614174111", 1), func(c *Client) error { _, err := c.GetFirstDeploymentReceipt(ctx, nsID, agtID, first); return err }},
		{"recovery wrong agent", 200, strings.Replace(receiptFixture, "@agt", "agt_123e4567-e89b-42d3-a456-426614174111", 1), func(c *Client) error { _, err := c.GetFirstDeploymentReceipt(ctx, nsID, agtID, first); return err }},
		{"deployment missing status", 200, strings.Replace(deploymentFixture, `,"status":"succeeded"`, "", 1), func(c *Client) error { _, err := c.GetDeployment(ctx, nsID, agtID, revID); return err }},
		{"deployment admission partial", 202, `{"id":"@rev","agentId":"@agt","namespaceId":"@ns","revision":1,"configurationReadError":{"code":"SAVED_CONFIGURATION_UNREADABLE","field":"configuration"}}`, func(c *Client) error { _, err := c.DeployAgent(ctx, nsID, agtID, DeployRequest{}); return err }},
		{"source list wrong namespace", 200, "[" + strings.Replace(credentialFixture, "@ns", other, 1) + "]", func(c *Client) error { _, err := c.ListCredentialSources(ctx, nsID); return err }},
		{"template create wrong scope", 201, strings.Replace(templateFixture, "@ns", other, 1), func(c *Client) error {
			_, err := c.CreateConnectionTemplate(ctx, CreateConnectionTemplateRequest{NamespaceID: nsID, DisplayName: "T"})
			return err
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fixtureClient(t, tc.status, dataEnvelope(tc.data))
			if err := tc.call(c); !errors.Is(err, ErrProtocol) {
				t.Fatalf("expected protocol failure, got %v", err)
			}
		})
	}
}

func TestRevisionMetadata(t *testing.T) {
	tests := []struct {
		body, cursor string
		valid        bool
	}{
		{`{"data":[],"meta":{"requestId":"@req","nextCursor":"v1.12"}}`, "v1.12", true},
		{`{"data":[],"meta":{"requestId":"@req","nextCursor":null}}`, "", true},
		{`{"data":[]}`, "", false},
		{`{"data":[],"meta":{"requestId":"@req"}}`, "", false},
		{`{"data":[],"meta":{"nextCursor":null}}`, "", false},
		{`{"data":[],"meta":{"requestId":"@req","nextCursor":""}}`, "", false},
		{`{"data":[],"meta":{"requestId":"@req","nextCursor":"opaque"}}`, "", false},
		{`{"data":[null],"meta":{"requestId":"@req","nextCursor":null}}`, "", false},
	}
	for _, tc := range tests {
		c := fixtureClient(t, 200, tc.body)
		page, err := c.ListRevisions(t.Context(), nsID, agtID, 50, "")
		if tc.valid {
			if err != nil || page.NextCursor != tc.cursor {
				t.Errorf("cursor recovery failed: %v", err)
			}
		} else if !errors.Is(err, ErrProtocol) {
			t.Errorf("accepted invalid revision page: %s", tc.body)
		}
	}
}

func TestSavedHarnessAndPluginShape(t *testing.T) {
	agent, err := fixtureClient(t, 200, dataEnvelope(agentFixture)).GetAgent(t.Context(), nsID, agtID)
	if err != nil || agent.ExecutionMode != "dedicated" {
		t.Fatalf("draft: %v", err)
	}
	saved, err := fixtureClient(t, 200, dataEnvelope(revisionFixture)).GetRevision(t.Context(), nsID, agtID, revID)
	if err != nil || saved.Harness == nil || saved.Harness.Mode != "embedded" {
		t.Fatalf("saved execution mode: %v", err)
	}
	if saved.Plugins == nil || saved.Plugins.Driver.ID != "demo" || !saved.Plugins.Plugins["p"].Enabled || !sameJSON(string(saved.Plugins.Plugins["p"].DriverPolicy), `{"visible":true}`) {
		t.Fatal("saved selections unavailable")
	}
	admitted, err := fixtureClient(t, 202, dataEnvelope(revisionFixture)).DeployAgent(t.Context(), nsID, agtID, DeployRequest{})
	if err != nil || admitted.Harness.Mode != "embedded" {
		t.Fatalf("saved admission: %v", err)
	}
	page, err := fixtureClient(t, 200, `{"data":[`+summaryFixture+`],"meta":{"requestId":"@req","nextCursor":null}}`).ListRevisions(t.Context(), nsID, agtID, 1, "")
	if err != nil || page.Items[0].Harness.Mode != "embedded" {
		t.Fatalf("revision summary: %v", err)
	}
	partial := `{"id":"@rev","namespaceId":"@ns","agentId":"@agt","revision":1,"configurationReadError":{"code":"SAVED_CONFIGURATION_UNREADABLE","field":"plugins"}}`
	saved, err = fixtureClient(t, 200, dataEnvelope(partial)).GetRevision(t.Context(), nsID, agtID, revID)
	if err != nil || saved.Harness != nil || len(saved.ConfigurationReadError) == 0 {
		t.Fatalf("incomplete revision: %v", err)
	}
	for _, data := range []string{strings.Replace(revisionFixture, `"enabled":true,`, "", 1), strings.Replace(revisionFixture, `"plugins":{"p"`, `"selections":{"p"`, 1)} {
		_, err := fixtureClient(t, 200, dataEnvelope(data)).GetRevision(t.Context(), nsID, agtID, revID)
		if !errors.Is(err, ErrProtocol) {
			t.Error("accepted malformed saved selections")
		}
	}
}

func TestIncompleteDraftOrSavedConfiguration(t *testing.T) {
	draft := strings.Replace(agentFixture, `,"harnessAuth":null`, "", 1)
	_, err := fixtureClient(t, 200, dataEnvelope(draft)).GetAgent(t.Context(), nsID, agtID)
	if !errors.Is(err, ErrProtocol) {
		t.Error("ordinary draft omitted required harness authentication")
	}
	partial := strings.Replace(draft, `"executionMode":`, `"configurationReadError":{"code":"SAVED_CONFIGURATION_UNREADABLE","field":"plugins"},"executionMode":`, 1)
	observed, err := fixtureClient(t, 200, dataEnvelope(partial)).GetAgent(t.Context(), nsID, agtID)
	if err != nil || len(observed.ConfigurationReadError) == 0 {
		t.Fatalf("unreadable draft: %v", err)
	}
	incomplete := strings.Replace(revisionFixture, `"configuration":{},`, "", 1)
	_, err = fixtureClient(t, 200, dataEnvelope(incomplete)).GetRevision(t.Context(), nsID, agtID, revID)
	if !errors.Is(err, ErrProtocol) {
		t.Error("full revision omitted saved configuration")
	}
}
