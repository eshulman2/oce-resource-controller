package oce

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

type CredentialBinding struct {
	SourceID    string `json:"sourceId"`
	Environment string `json:"environment,omitempty"`
}

// PluginSelections is the editable agent map. Saved revisions wrap it with a driver.
type PluginSelections map[string]PluginSelection
type PluginSelection struct {
	Enabled       bool            `json:"enabled"`
	ReleaseSHA256 string          `json:"releaseSha256,omitempty"`
	Approvers     json.RawMessage `json:"approvers,omitempty"`
	DriverPolicy  json.RawMessage `json:"driverPolicy,omitempty"`
	ToolDefaults  json.RawMessage `json:"toolDefaults,omitempty"`
	Tools         json.RawMessage `json:"tools,omitempty"`
}

func (p *PluginSelection) UnmarshalJSON(raw []byte) error {
	type fields PluginSelection
	var v struct {
		fields
		Enabled *bool `json:"enabled"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Enabled == nil || v.ReleaseSHA256 != "" && !validDigest.MatchString(v.ReleaseSHA256) {
		return ErrProtocol
	}
	*p = PluginSelection(v.fields)
	p.Enabled = *v.Enabled
	return nil
}

type SavedPlugins struct {
	Driver  PluginDriver     `json:"driver"`
	Plugins PluginSelections `json:"plugins"`
}
type PluginDriver struct {
	ID             string `json:"id"`
	Implementation string `json:"implementation"`
}
type RevisionHarness struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Mode    string `json:"mode"`
}

type Agent struct {
	ID                     string              `json:"id"`
	NamespaceID            string              `json:"namespaceId"`
	Name                   string              `json:"name"`
	ConfigurationID        string              `json:"configurationId"`
	ConfigurationReadError json.RawMessage     `json:"configurationReadError,omitempty"`
	Status                 string              `json:"status"`
	DesiredRuntimeState    string              `json:"desiredRuntimeState"`
	ActiveRevisionID       string              `json:"activeRevisionId,omitempty"`
	ExecutionMode          string              `json:"executionMode"`
	GatewayManagedMode     bool                `json:"gatewayManagedMode"`
	CredentialSources      []CredentialBinding `json:"credentialSources,omitempty"`
	Plugins                PluginSelections    `json:"plugins,omitempty"`
	HarnessAuth            json.RawMessage     `json:"harnessAuth,omitempty"`
	NetworkProxy           json.RawMessage     `json:"networkProxy,omitempty"`
}
type AgentDraft struct {
	ConfigurationID   string               `json:"configurationId"`
	ExecutionMode     string               `json:"executionMode,omitempty"`
	CredentialSources *[]CredentialBinding `json:"credentialSources,omitempty"`
	Plugins           *PluginSelections    `json:"plugins,omitempty"`
	HarnessAuth       json.RawMessage      `json:"harnessAuth,omitempty"`
}
type CreateAgentRequest struct {
	AgentDraft
	Name                            string            `json:"name"`
	ExpectedConfigurationGeneration int64             `json:"expectedConfigurationGeneration,omitempty"`
	InitialWorkspaceFiles           map[string]string `json:"initialWorkspaceFiles,omitempty"`
	NativeAdmin                     *bool             `json:"nativeAdmin,omitempty"`
}
type UpdateAgentRequest struct{ AgentDraft }

func (c *Client) ListAgents(ctx context.Context, ns string) ([]Agent, error) {
	return resourceList[Agent](ctx, c, nsPath(ns, "agents"), expectation{ns: ns, allowPartial: true})
}
func (c *Client) GetAgent(ctx context.Context, ns, id string) (*Agent, error) {
	return resource[Agent](ctx, c, "GET", agentPath(ns, id), nil, nil, 200, expectation{id: id, ns: ns, allowPartial: true})
}
func (c *Client) CreateAgent(ctx context.Context, ns string, in CreateAgentRequest) (*Agent, error) {
	for name, content := range in.InitialWorkspaceFiles {
		if !validWorkspaceName(name) || !validContent(content) {
			return nil, ErrInvalid
		}
	}
	return resource[Agent](ctx, c, "POST", nsPath(ns, "agents"), nil, in, 201, expectation{ns: ns, name: in.Name, config: in.ConfigurationID})
}
func (c *Client) UpdateAgent(ctx context.Context, ns, id string, in UpdateAgentRequest) (*Agent, error) {
	return resource[Agent](ctx, c, "PATCH", agentPath(ns, id), nil, in, 200, expectation{ns: ns, id: id, config: in.ConfigurationID})
}
func (c *Client) DeleteAgent(ctx context.Context, ns, id string) error {
	_, err := resource[Agent](ctx, c, "DELETE", agentPath(ns, id), nil, nil, 202, expectation{ns: ns, id: id})
	return err
}
func (c *Client) StopAgent(ctx context.Context, ns, id, expectedActiveRevisionID string) (*Agent, error) {
	if expectedActiveRevisionID == "" {
		return nil, ErrInvalid
	}
	query := url.Values{"expectedActiveRevisionId": {expectedActiveRevisionID}}
	return resource[Agent](ctx, c, "POST", agentPath(ns, id, "stop"), query, nil, 202, expectation{ns: ns, id: id})
}

type DeployFirstRequest struct {
	Key                     string          `json:"key"`
	ExpectedConfigurationID string          `json:"expectedConfigurationId"`
	ExpectedGeneration      int64           `json:"expectedGeneration"`
	Development             bool            `json:"development,omitempty"`
	HarnessOverrides        json.RawMessage `json:"harnessOverrides,omitempty"`
}
type DeployRequest struct {
	Development      bool            `json:"development,omitempty"`
	HarnessOverrides json.RawMessage `json:"harnessOverrides,omitempty"`
}
type DeploymentReceipt struct {
	NamespaceID             string `json:"namespaceId"`
	AgentID                 string `json:"agentId"`
	RevisionID              string `json:"revisionId"`
	ConfigurationID         string `json:"configurationId"`
	ConfigurationGeneration int64  `json:"configurationGeneration"`
}
type Revision struct {
	Harness                 *RevisionHarness    `json:"harness,omitempty"`
	ID                      string              `json:"id"`
	NamespaceID             string              `json:"namespaceId"`
	AgentID                 string              `json:"agentId"`
	Revision                int64               `json:"revision"`
	ConfigurationID         string              `json:"configurationId"`
	ConfigurationGeneration int64               `json:"configurationGeneration"`
	Configuration           json.RawMessage     `json:"configuration,omitempty"`
	ConfigurationReadError  json.RawMessage     `json:"configurationReadError,omitempty"`
	CredentialSources       []CredentialBinding `json:"credentialSources,omitempty"`
	Plugins                 *SavedPlugins       `json:"plugins,omitempty"`
	HarnessAuth             json.RawMessage     `json:"harnessAuth,omitempty"`
	SecretBindings          json.RawMessage     `json:"secretBindings,omitempty"`
	DeploymentStatus        string              `json:"deploymentStatus,omitempty"`
}
type RevisionPage struct {
	Items      []Revision
	NextCursor string
}
type Deployment struct {
	DeploymentID string `json:"deploymentId"`
	NamespaceID  string `json:"namespaceId"`
	AgentID      string `json:"agentId"`
	Status       string `json:"status"`
}

func (in DeployFirstRequest) valid() bool {
	return len(in.Key) <= 128 && safeSegment.MatchString(in.Key) && safeSegment.MatchString(in.ExpectedConfigurationID) && in.ExpectedGeneration > 0
}
func (c *Client) DeployFirst(ctx context.Context, ns, id string, in DeployFirstRequest) (*DeploymentReceipt, error) {
	if !in.valid() {
		return nil, ErrInvalid
	}
	return resource[DeploymentReceipt](ctx, c, "POST", agentPath(ns, id, "deploy-first"), nil, in, 202, expectation{ns: ns, agent: id, config: in.ExpectedConfigurationID, generation: in.ExpectedGeneration})
}
func (c *Client) GetFirstDeploymentReceipt(ctx context.Context, ns, id string, in DeployFirstRequest) (*DeploymentReceipt, error) {
	if !in.valid() {
		return nil, ErrInvalid
	}
	query := url.Values{}
	if in.Development {
		query.Set("development", "true")
	}
	if len(in.HarnessOverrides) > 0 {
		b, err := json.Marshal(in.HarnessOverrides)
		if err != nil {
			return nil, ErrInvalid
		}
		query.Set("harnessOverrides", string(b))
	}
	p := agentPath(ns, id, "deploy-first", in.Key, in.ExpectedConfigurationID, strconv.FormatInt(in.ExpectedGeneration, 10))
	var receipt *DeploymentReceipt
	_, err := c.request(ctx, "GET", p, query, nil, 200, &receipt, true)
	if err != nil {
		return nil, err
	}
	if receipt != nil && !receipt.valid(expectation{ns: ns, agent: id, config: in.ExpectedConfigurationID, generation: in.ExpectedGeneration}) {
		return nil, ErrProtocol
	}
	return receipt, nil
}
func (c *Client) DeployAgent(ctx context.Context, ns, id string, in DeployRequest) (*Revision, error) {
	return resource[Revision](ctx, c, "POST", agentPath(ns, id, "deploy"), nil, in, 202, expectation{ns: ns, agent: id})
}
func (c *Client) GetDeployment(ctx context.Context, ns, id, rev string) (*Deployment, error) {
	return resource[Deployment](ctx, c, "GET", agentPath(ns, id, "deployments", rev), nil, nil, 200, expectation{ns: ns, agent: id, id: rev})
}
func (c *Client) ListRevisions(ctx context.Context, ns, id string, limit int, cursor string) (*RevisionPage, error) {
	if limit < 0 || limit > 100 || (cursor != "" && !revisionCursor.MatchString(cursor)) {
		return nil, ErrInvalid
	}
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	var page RevisionPage
	meta, err := c.request(ctx, "GET", agentPath(ns, id, "revisions"), query, nil, 200, &page.Items, false)
	if err != nil {
		return nil, err
	}
	if len(meta.NextCursor) == 0 {
		return nil, ErrProtocol
	}
	if string(meta.NextCursor) != "null" {
		if json.Unmarshal(meta.NextCursor, &page.NextCursor) != nil || !revisionCursor.MatchString(page.NextCursor) {
			return nil, ErrProtocol
		}
	}
	for _, r := range page.Items {
		if !r.valid(expectation{ns: ns, agent: id, revisionSummary: true}) {
			return nil, ErrProtocol
		}
	}
	return &page, nil
}
func (c *Client) GetRevision(ctx context.Context, ns, id, rev string) (*Revision, error) {
	return resource[Revision](ctx, c, "GET", agentPath(ns, id, "revisions", rev), nil, nil, 200, expectation{ns: ns, agent: id, id: rev, allowPartial: true})
}

type WorkspaceFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}
type WorkspaceWriteResult struct {
	Name string `json:"name"`
	Size *int   `json:"size,omitempty"`
}

func validWorkspaceName(name string) bool {
	switch name {
	case "AGENTS.md", "SOUL.md", "IDENTITY.md", "USER.md":
		return true
	}
	return false
}
func validContent(s string) bool {
	return len(s) <= 16<<10 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
func (c *Client) GetWorkspaceFile(ctx context.Context, ns, id, name string) (*WorkspaceFile, error) {
	if !validWorkspaceName(name) {
		return nil, ErrInvalid
	}
	type workspaceRead struct {
		Name    string  `json:"name"`
		Content *string `json:"content"`
	}
	file, err := object[workspaceRead](ctx, c, "GET", agentPath(ns, id, "workspace", "files", name), nil, nil, 200)
	if err != nil {
		return nil, err
	}
	if file.Name != name || file.Content == nil {
		return nil, ErrProtocol
	}
	return &WorkspaceFile{Name: name, Content: *file.Content}, nil
}
func (c *Client) PutWorkspaceFile(ctx context.Context, ns, id, name, content string) (*WorkspaceWriteResult, error) {
	if !validWorkspaceName(name) || !validContent(content) {
		return nil, ErrInvalid
	}
	in := struct {
		Content string `json:"content"`
	}{content}
	file, err := object[WorkspaceWriteResult](ctx, c, "PUT", agentPath(ns, id, "workspace", "files", name), nil, in, 200)
	if err != nil {
		return nil, err
	}
	if file.Name != name {
		return nil, ErrProtocol
	}
	return file, nil
}
