package oce

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "unit-test-api-key"

func options(t *testing.T, handler http.HandlerFunc) Options {
	t.Helper()
	s := httptest.NewTLSServer(handler)
	t.Cleanup(s.Close)
	return Options{URL: s.URL, APIKey: testKey, CAPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})}
}

func checkedClient(t *testing.T, opt Options) *Client {
	t.Helper()
	c, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func TestAuthenticatedEnvelope(t *testing.T) {
	c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/namespaces" || r.Method != "GET" || r.Header.Get("x-api-key") != testKey || r.Header.Get("Accept") != "application/json" {
			t.Errorf("wrong origin request or headers")
		}
		fmt.Fprint(w, fixtureIDs.Replace(dataEnvelope("["+namespaceFixture+"]")))
	}))
	ns, err := c.ListNamespaces(t.Context())
	if err != nil || len(ns) != 1 || ns[0].ID != nsID || ns[0].Status != "ready" {
		t.Fatalf("unexpected result %v %v", ns, err)
	}
}

func TestTLSVerificationAndOptions(t *testing.T) {
	opt := options(t, func(http.ResponseWriter, *http.Request) { t.Error("untrusted server received request") })
	opt.CAPEM = nil
	_, err := checkedClient(t, opt).ListNamespaces(t.Context())
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("untrusted CA: %v", err)
	}
	for _, o := range []Options{{URL: "http://localhost", APIKey: testKey}, {URL: "https://user:password@example.invalid", APIKey: testKey}, {URL: "https://example.invalid/path", APIKey: testKey}, {URL: "https://example.invalid?key=abc", APIKey: testKey}, {URL: "https://example.invalid#fragment", APIKey: testKey}, {URL: opt.URL}, {URL: opt.URL, APIKey: "bad\r\nkey"}, {URL: opt.URL, APIKey: testKey, CAPEM: []byte("invalid")}, {URL: opt.URL, APIKey: testKey, Timeout: -1}} {
		if _, err := New(o); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected invalid options; got %v", err)
		}
	}
}

func TestNoRedirectEvenOnSameHost(t *testing.T) {
	var hits atomic.Int32
	dst := options(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	src := options(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusTemporaryRedirect)
	})
	_, err := checkedClient(t, src).ListNamespaces(t.Context())
	if !errors.Is(err, ErrProtocol) || hits.Load() != 0 {
		t.Fatalf("redirect %v hits %v", err, hits.Load())
	}
}

func TestSanitizedFailure(t *testing.T) {
	for _, tc := range []struct {
		status int
		kind   error
	}{{400, ErrInvalid}, {401, ErrUnauthorized}, {403, ErrForbidden}, {404, ErrNotFound}, {409, ErrConflict}, {429, ErrRateLimited}, {500, ErrServer}} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"error":{"code":"EXFILTRATED_KEY","message":"private material"},"meta":{"requestId":"SECRET_VALUE"}}`)
			}))
			err := c.DeleteCredentialSource(t.Context(), "ns_x", "cs_x")
			if !errors.Is(err, tc.kind) {
				t.Fatalf("category %v", err)
			}
			for _, secret := range []string{"EXFILTRATED_KEY", "SECRET_VALUE", testKey, "private material", "cs_x"} {
				if strings.Contains(err.Error(), secret) {
					t.Error("sensitive error details")
				}
			}
		})
	}
}

func TestCancellationAndTimeout(t *testing.T) {
	opt := options(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	opt.Timeout = 100 * time.Millisecond
	c := checkedClient(t, opt)
	_, err := c.ListNamespaces(t.Context())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.ListNamespaces(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestInvalidSuccessEnvelopeAndBound(t *testing.T) {
	for _, body := range []string{`{}`, `{"data":null}`, `{"data":{}}`, `{"data":[]}trailing`, strings.Repeat(" ", (4<<20)+1) + `{"data":[]}`} {
		c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		if _, err := c.ListNamespaces(t.Context()); !errors.Is(err, ErrProtocol) {
			t.Errorf("accepted invalid envelope (%d bytes): %v", len(body), err)
		}
	}
}

func TestGuardedNoIO(t *testing.T) {
	c := checkedClient(t, options(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid or unsupported request reached server") }))
	for _, id := range []string{"", ".", "..", "a/b", "a?b", "a%2fb", "a#b"} {
		_, err := c.GetNamespace(t.Context(), id)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("unsafe ID %q: %v", id, err)
		}
	}
	_, err := c.StopAgent(t.Context(), "ns", "agt", "")
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("unguarded stop: %v", err)
	}
	_, err = c.UpdateConfiguration(t.Context(), "ns", "cfg", UpdateConfigurationRequest{Values: json.RawMessage(`{}`)})
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("unguarded config: %v", err)
	}
	_, err = c.GetWorkspaceFile(t.Context(), "ns", "agt", "other")
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("unexpected file: %v", err)
	}
	_, err = c.PutWorkspaceFile(t.Context(), "ns", "agt", "USER.md", strings.Repeat("é", 8200))
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("oversize file: %v", err)
	}
	_, err = c.GetPluginRelease(t.Context(), "ns", "x")
	if !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	_, err = c.ListPluginReleases(t.Context(), "ns")
	if !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	if err = c.DeletePluginRelease(t.Context(), "ns", "x"); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
	_, err = c.ImportGitPluginRelease(t.Context(), "ns", GitPluginSource{})
	if !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

func TestRoutesAndPayloads(t *testing.T) {
	ctx := t.Context()
	var emptyBindings = []CredentialBinding{}
	cfg := json.RawMessage(`{"nested":[1,false]}`)
	dest := []Destination{{Host: "svc.invalid", Port: 443, Path: "/api", Method: "GET"}}
	first := DeployFirstRequest{Key: "first-key", ExpectedConfigurationID: cfgID, ExpectedGeneration: 2, Development: true, HarnessOverrides: json.RawMessage(`{"test":1}`)}
	raw := []byte("abc")
	digest := strings.Repeat("a", 64)
	archiveSHA := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	reviewed := `{"digest":"` + digest + `","archiveSha256":"` + archiveSHA + `","name":"p"}`
	calls := []struct {
		method, path, body string
		status             int
		data               string
		call               func(*Client) error
	}{
		{"GET", "/namespaces/@ns", "", 200, namespaceFixture, func(c *Client) error { _, err := c.GetNamespace(ctx, nsID); return err }},
		{"POST", "/namespaces", `{"name":"demo","existingNamespace":"backing"}`, 201, namespaceFixture, func(c *Client) error {
			_, err := c.CreateNamespace(ctx, CreateNamespaceRequest{Name: "demo", ExistingNamespace: "backing"})
			return err
		}},
		{"DELETE", "/namespaces/@ns", "", 202, strings.Replace(namespaceFixture, "ready", "deleting", 1), func(c *Client) error { return c.DeleteNamespace(ctx, nsID) }},
		{"POST", "/namespaces/@ns/configurations", `{"kind":"agent","values":{"nested":[1,false]}}`, 201, configurationFixture, func(c *Client) error {
			_, err := c.CreateConfiguration(ctx, nsID, CreateConfigurationRequest{Values: cfg})
			return err
		}},
		{"GET", "/namespaces/@ns/configurations/@cfg", "", 200, configurationFixture, func(c *Client) error { _, err := c.GetConfiguration(ctx, nsID, cfgID); return err }},
		{"PATCH", "/namespaces/@ns/configurations/@cfg", `{"expectedGeneration":2,"values":{"nested":[1,false]},"secretBindings":{}}`, 200, configurationFixture, func(c *Client) error {
			_, err := c.UpdateConfiguration(ctx, nsID, cfgID, UpdateConfigurationRequest{ExpectedGeneration: 2, Values: cfg, SecretBindings: json.RawMessage(`{}`)})
			return err
		}},
		{"DELETE", "/namespaces/@ns/configurations/@cfg", "", 204, "", func(c *Client) error { return c.DeleteConfiguration(ctx, nsID, cfgID) }},
		{"POST", "/namespaces/@ns/agents", `{"name":"A","configurationId":"@cfg","executionMode":"embedded","expectedConfigurationGeneration":2,"initialWorkspaceFiles":{"USER.md":""},"nativeAdmin":false}`, 201, strings.Replace(agentFixture, "dedicated", "embedded", 1), func(c *Client) error {
			v := false
			_, err := c.CreateAgent(ctx, nsID, CreateAgentRequest{Name: "A", ExpectedConfigurationGeneration: 2, InitialWorkspaceFiles: map[string]string{"USER.md": ""}, NativeAdmin: &v, AgentDraft: AgentDraft{ConfigurationID: cfgID, ExecutionMode: "embedded"}})
			return err
		}},
		{"GET", "/namespaces/@ns/agents", "", 200, "[" + agentFixture + "]", func(c *Client) error { _, err := c.ListAgents(ctx, nsID); return err }},
		{"GET", "/namespaces/@ns/agents/@agt", "", 200, agentFixture, func(c *Client) error { _, err := c.GetAgent(ctx, nsID, agtID); return err }},
		{"PATCH", "/namespaces/@ns/agents/@agt", `{"configurationId":"@cfg","credentialSources":[],"plugins":{"p":{"enabled":true,"driverPolicy":{"visible":true}}},"harnessAuth":null}`, 200, agentFixture, func(c *Client) error {
			_, err := c.UpdateAgent(ctx, nsID, agtID, UpdateAgentRequest{AgentDraft: AgentDraft{ConfigurationID: cfgID, CredentialSources: &emptyBindings, Plugins: &PluginSelections{"p": {Enabled: true, DriverPolicy: json.RawMessage(`{"visible":true}`)}}, HarnessAuth: json.RawMessage("null")}})
			return err
		}},
		{"POST", "/namespaces/@ns/agents/@agt/stop?expectedActiveRevisionId=@rev", "", 202, strings.Replace(agentFixture, "running", "stopped", 1), func(c *Client) error { _, err := c.StopAgent(ctx, nsID, agtID, revID); return err }},
		{"POST", "/namespaces/@ns/agents/@agt/deploy-first", `{"key":"first-key","expectedConfigurationId":"@cfg","expectedGeneration":2,"development":true,"harnessOverrides":{"test":1}}`, 202, receiptFixture, func(c *Client) error { _, err := c.DeployFirst(ctx, nsID, agtID, first); return err }},
		{"GET", "/namespaces/@ns/agents/@agt/deploy-first/first-key/@cfg/2?development=true&harnessOverrides=%7B%22test%22%3A1%7D", "", 200, "null", func(c *Client) error {
			v, err := c.GetFirstDeploymentReceipt(ctx, nsID, agtID, first)
			if v != nil {
				t.Error("null receipt decoded as confirmed deployment")
			}
			return err
		}},
		{"POST", "/namespaces/@ns/agents/@agt/deploy", `{}`, 202, revisionFixture, func(c *Client) error { _, err := c.DeployAgent(ctx, nsID, agtID, DeployRequest{}); return err }},
		{"GET", "/namespaces/@ns/agents/@agt/deployments/@rev", "", 200, deploymentFixture, func(c *Client) error {
			v, err := c.GetDeployment(ctx, nsID, agtID, revID)
			if err == nil && v.DeploymentID != revID {
				t.Error("deployment ID lost")
			}
			return err
		}},
		{"GET", "/namespaces/@ns/agents/@agt/revisions?cursor=v1.3&limit=2", "", 200, "[" + summaryFixture + "]", func(c *Client) error {
			v, err := c.ListRevisions(ctx, nsID, agtID, 2, "v1.3")
			if err == nil && (len(v.Items) != 1 || v.NextCursor != "v1.2") {
				t.Error("pagination lost")
			}
			return err
		}},
		{"GET", "/namespaces/@ns/agents/@agt/revisions/@rev", "", 200, revisionFixture, func(c *Client) error { _, err := c.GetRevision(ctx, nsID, agtID, revID); return err }},
		{"DELETE", "/namespaces/@ns/agents/@agt", "", 202, strings.Replace(agentFixture, "active", "deleting", 1), func(c *Client) error { return c.DeleteAgent(ctx, nsID, agtID) }},
		{"GET", "/namespaces/@ns/agents/@agt/workspace/files/USER.md", "", 200, `{"name":"USER.md","content":""}`, func(c *Client) error { _, err := c.GetWorkspaceFile(ctx, nsID, agtID, "USER.md"); return err }},
		{"PUT", "/namespaces/@ns/agents/@agt/workspace/files/USER.md", `{"content":"document"}`, 200, `{"name":"USER.md","size":8}`, func(c *Client) error {
			_, err := c.PutWorkspaceFile(ctx, nsID, agtID, "USER.md", "document")
			return err
		}},
		{"GET", "/namespaces/@ns/credential-sources", "", 200, "[" + credentialFixture + "]", func(c *Client) error { _, err := c.ListCredentialSources(ctx, nsID); return err }},
		{"GET", "/namespaces/@ns/credential-sources/@cs", "", 200, credentialFixture, func(c *Client) error { _, err := c.GetCredentialSource(ctx, nsID, csID); return err }},
		{"POST", "/namespaces/@ns/credential-sources", `{"name":"key","type":"static","secret":"test-only","connectionTemplateId":"@ctp"}`, 201, credentialFixture, func(c *Client) error {
			_, err := c.CreateCredentialSource(ctx, nsID, CreateCredentialSourceRequest{Name: "key", Secret: "test-only", ConnectionTemplateID: ctpID})
			return err
		}},
		{"PATCH", "/namespaces/@ns/credential-sources/@cs", `{"config":{}}`, 200, credentialFixture, func(c *Client) error {
			x := map[string]string{}
			_, err := c.UpdateCredentialSource(ctx, nsID, csID, UpdateCredentialSourceRequest{Config: &x})
			return err
		}},
		{"DELETE", "/namespaces/@ns/credential-sources/@cs", "", 204, "", func(c *Client) error { return c.DeleteCredentialSource(ctx, nsID, csID) }},
		{"GET", "/connection-templates", "", 200, "[" + templateFixture + "]", func(c *Client) error { _, err := c.ListConnectionTemplates(ctx); return err }},
		{"GET", "/namespaces/@ns/connection-templates", "", 200, "[" + templateFixture + "]", func(c *Client) error { _, err := c.ListUsableConnectionTemplates(ctx, nsID); return err }},
		{"GET", "/connection-templates/@ctp", "", 200, templateFixture, func(c *Client) error { _, err := c.GetConnectionTemplate(ctx, ctpID); return err }},
		{"POST", "/connection-templates", `{"mode":"static","displayName":"T","namespaceId":"@ns","destinations":[{"host":"svc.invalid","port":443,"path":"/api","method":"GET"}]}`, 201, templateFixture, func(c *Client) error {
			_, err := c.CreateConnectionTemplate(ctx, CreateConnectionTemplateRequest{DisplayName: "T", NamespaceID: nsID, Destinations: dest})
			return err
		}},
		{"PATCH", "/connection-templates/@ctp", `{"displayName":"new"}`, 200, strings.Replace(templateFixture, `"T"`, `"new"`, 1), func(c *Client) error {
			_, err := c.UpdateConnectionTemplate(ctx, ctpID, UpdateConnectionTemplateRequest{DisplayName: "new"})
			return err
		}},
		{"PATCH", "/connection-templates/@ctp", `{"mode":"static","destinations":[{"host":"svc.invalid","port":443,"path":"/api","method":"GET"}]}`, 200, templateFixture, func(c *Client) error {
			_, err := c.UpdateConnectionTemplate(ctx, ctpID, UpdateConnectionTemplateRequest{Destinations: dest})
			return err
		}},
		{"DELETE", "/connection-templates/@ctp", "", 204, "", func(c *Client) error { return c.DeleteConnectionTemplate(ctx, ctpID) }},
		{"POST", "/namespaces/@ns/plugin-releases/preview", `{"archiveBase64":"YWJj","marketplaceEntry":"p"}`, 200, reviewed, func(c *Client) error {
			_, err := c.PreviewPluginArchive(ctx, nsID, PluginArchive{Archive: raw, MarketplaceEntry: "p"})
			return err
		}},
		{"POST", "/namespaces/@ns/plugin-releases", `{"archiveBase64":"YWJj","marketplaceEntry":"p","digest":"` + digest + `","archiveSha256":"` + archiveSHA + `"}`, 200, reviewed, func(c *Client) error {
			_, err := c.PublishPluginArchive(ctx, nsID, PluginArchive{Archive: raw, MarketplaceEntry: "p"}, digest, archiveSHA)
			return err
		}},
		{"GET", "/namespaces/@ns/presets", "", 200, "[" + `{"id":"@pre","name":"preset","namespaceId":"@ns"}` + "]", func(c *Client) error { _, err := c.ListPresets(ctx, nsID); return err }},
		{"GET", "/namespaces/@ns/service-accounts", "", 200, "[" + `{"id":"@sa","name":"sa","namespaceId":"@ns"}` + "]", func(c *Client) error { _, err := c.ListServiceAccounts(ctx, nsID); return err }},
	}
	for _, tc := range calls {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.method || r.URL.RequestURI() != fixtureIDs.Replace(tc.path) || r.Header.Get("x-api-key") != testKey {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
				}
				b, _ := io.ReadAll(r.Body)
				if !(len(b) == 0 && tc.body == "") && !sameJSON(string(b), fixtureIDs.Replace(tc.body)) {
					t.Errorf("wrong request payload")
				}
				if tc.body != "" && r.Header.Get("Content-Type") != "application/json" {
					t.Error("missing content type")
				}
				w.WriteHeader(tc.status)
				if tc.status != 204 {
					fmt.Fprint(w, fixtureIDs.Replace(`{"data":`+tc.data+`,"meta":{"nextCursor":"v1.2","requestId":"@req"}}`))
				}
			}))
			if err := tc.call(c); err != nil {
				t.Error(err)
			}
		})
	}
}
