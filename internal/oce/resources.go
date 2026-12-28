package oce

import (
	"context"
	"encoding/json"
)

type Namespace struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	ExistingNamespace string `json:"existingNamespace,omitempty"`
	Status            string `json:"status"`
}
type CreateNamespaceRequest struct {
	Name              string `json:"name"`
	ExistingNamespace string `json:"existingNamespace,omitempty"`
}

func (c *Client) ListNamespaces(ctx context.Context) ([]Namespace, error) {
	return resourceList[Namespace](ctx, c, []string{"namespaces"}, expectation{})
}
func (c *Client) GetNamespace(ctx context.Context, id string) (*Namespace, error) {
	return resource[Namespace](ctx, c, "GET", nsPath(id), nil, nil, 200, expectation{id: id})
}
func (c *Client) CreateNamespace(ctx context.Context, in CreateNamespaceRequest) (*Namespace, error) {
	v, err := resource[Namespace](ctx, c, "POST", []string{"namespaces"}, nil, in, 201, expectation{name: in.Name})
	if err == nil && v.ExistingNamespace != in.ExistingNamespace {
		return nil, ErrProtocol
	}
	return v, err
}
func (c *Client) DeleteNamespace(ctx context.Context, id string) error {
	_, err := resource[Namespace](ctx, c, "DELETE", nsPath(id), nil, nil, 202, expectation{id: id})
	return err
}

type Configuration struct {
	ID             string          `json:"id"`
	NamespaceID    string          `json:"namespaceId"`
	Kind           string          `json:"kind"`
	Generation     int64           `json:"generation"`
	Values         json.RawMessage `json:"values"`
	SecretBindings json.RawMessage `json:"secretBindings,omitempty"`
}
type CreateConfigurationRequest struct {
	Values         json.RawMessage `json:"values"`
	SecretBindings json.RawMessage `json:"secretBindings,omitempty"`
}
type UpdateConfigurationRequest struct {
	Values             json.RawMessage `json:"values"`
	ExpectedGeneration int64           `json:"expectedGeneration"`
	SecretBindings     json.RawMessage `json:"secretBindings,omitempty"`
}

func (c *Client) CreateConfiguration(ctx context.Context, ns string, in CreateConfigurationRequest) (*Configuration, error) {
	body := struct {
		Kind string `json:"kind"`
		CreateConfigurationRequest
	}{"agent", in}
	return resource[Configuration](ctx, c, "POST", nsPath(ns, "configurations"), nil, body, 201, expectation{ns: ns})
}
func (c *Client) GetConfiguration(ctx context.Context, ns, id string) (*Configuration, error) {
	return resource[Configuration](ctx, c, "GET", nsPath(ns, "configurations", id), nil, nil, 200, expectation{ns: ns, id: id})
}
func (c *Client) UpdateConfiguration(ctx context.Context, ns, id string, in UpdateConfigurationRequest) (*Configuration, error) {
	if in.ExpectedGeneration < 1 {
		return nil, ErrInvalid
	}
	return resource[Configuration](ctx, c, "PATCH", nsPath(ns, "configurations", id), nil, in, 200, expectation{ns: ns, id: id, generation: in.ExpectedGeneration + 1})
}
func (c *Client) DeleteConfiguration(ctx context.Context, ns, id string) error {
	return c.delete(ctx, nsPath(ns, "configurations", id), 204)
}

type CredentialSource struct {
	ID                   string            `json:"id"`
	NamespaceID          string            `json:"namespaceId"`
	Name                 string            `json:"name"`
	Type                 string            `json:"type"`
	State                string            `json:"state"`
	ConnectionTemplateID string            `json:"connectionTemplateId,omitempty"`
	Config               map[string]string `json:"config,omitempty"`
}
type CreateCredentialSourceRequest struct {
	Name                 string            `json:"name"`
	Secret               string            `json:"secret"`
	Config               map[string]string `json:"config,omitempty"`
	ConnectionTemplateID string            `json:"connectionTemplateId,omitempty"`
}
type UpdateCredentialSourceRequest struct {
	Secret *string            `json:"secret,omitempty"`
	Config *map[string]string `json:"config,omitempty"`
}

func (c *Client) ListCredentialSources(ctx context.Context, ns string) ([]CredentialSource, error) {
	return resourceList[CredentialSource](ctx, c, nsPath(ns, "credential-sources"), expectation{ns: ns})
}
func (c *Client) GetCredentialSource(ctx context.Context, ns, id string) (*CredentialSource, error) {
	return resource[CredentialSource](ctx, c, "GET", nsPath(ns, "credential-sources", id), nil, nil, 200, expectation{ns: ns, id: id})
}
func (c *Client) CreateCredentialSource(ctx context.Context, ns string, in CreateCredentialSourceRequest) (*CredentialSource, error) {
	body := struct {
		Type string `json:"type"`
		CreateCredentialSourceRequest
	}{"static", in}
	v, err := resource[CredentialSource](ctx, c, "POST", nsPath(ns, "credential-sources"), nil, body, 201, expectation{ns: ns, name: in.Name})
	if err == nil && (v.Type != "static" || v.ConnectionTemplateID != in.ConnectionTemplateID) {
		return nil, ErrProtocol
	}
	return v, err
}
func (c *Client) UpdateCredentialSource(ctx context.Context, ns, id string, in UpdateCredentialSourceRequest) (*CredentialSource, error) {
	if in.Secret == nil && in.Config == nil {
		return nil, ErrInvalid
	}
	return resource[CredentialSource](ctx, c, "PATCH", nsPath(ns, "credential-sources", id), nil, in, 200, expectation{ns: ns, id: id})
}
func (c *Client) DeleteCredentialSource(ctx context.Context, ns, id string) error {
	return c.delete(ctx, nsPath(ns, "credential-sources", id), 204)
}

type Destination struct {
	Host   string `json:"host"`
	Port   int32  `json:"port"`
	Path   string `json:"path"`
	Method string `json:"method"`
}
type TemplateVersion struct {
	Mode         string        `json:"mode"`
	Version      int64         `json:"version"`
	Destinations []Destination `json:"destinations"`
}
type ConnectionTemplate struct {
	ID          string          `json:"id"`
	NamespaceID string          `json:"namespaceId,omitempty"`
	DisplayName string          `json:"displayName"`
	Current     TemplateVersion `json:"current"`
}
type CreateConnectionTemplateRequest struct {
	NamespaceID  string        `json:"namespaceId,omitempty"`
	DisplayName  string        `json:"displayName"`
	Destinations []Destination `json:"destinations"`
}
type UpdateConnectionTemplateRequest struct {
	DisplayName  string        `json:"displayName,omitempty"`
	Destinations []Destination `json:"destinations,omitempty"`
}

func (c *Client) ListConnectionTemplates(ctx context.Context) ([]ConnectionTemplate, error) {
	return resourceList[ConnectionTemplate](ctx, c, []string{"connection-templates"}, expectation{})
}
func (c *Client) ListUsableConnectionTemplates(ctx context.Context, ns string) ([]ConnectionTemplate, error) {
	return resourceList[ConnectionTemplate](ctx, c, nsPath(ns, "connection-templates"), expectation{ns: ns})
}
func (c *Client) GetConnectionTemplate(ctx context.Context, id string) (*ConnectionTemplate, error) {
	return resource[ConnectionTemplate](ctx, c, "GET", []string{"connection-templates", id}, nil, nil, 200, expectation{id: id})
}
func (c *Client) CreateConnectionTemplate(ctx context.Context, in CreateConnectionTemplateRequest) (*ConnectionTemplate, error) {
	body := struct {
		Mode string `json:"mode"`
		CreateConnectionTemplateRequest
	}{"static", in}
	v, err := resource[ConnectionTemplate](ctx, c, "POST", []string{"connection-templates"}, nil, body, 201, expectation{ns: in.NamespaceID, name: in.DisplayName})
	if err == nil && (v.NamespaceID != in.NamespaceID || v.Current.Mode != "static") {
		return nil, ErrProtocol
	}
	return v, err
}
func (c *Client) UpdateConnectionTemplate(ctx context.Context, id string, in UpdateConnectionTemplateRequest) (*ConnectionTemplate, error) {
	mode := ""
	if in.Destinations != nil {
		if len(in.Destinations) == 0 {
			return nil, ErrInvalid
		}
		mode = "static"
	} else if in.DisplayName == "" {
		return nil, ErrInvalid
	}
	body := struct {
		Mode string `json:"mode,omitempty"`
		UpdateConnectionTemplateRequest
	}{mode, in}
	return resource[ConnectionTemplate](ctx, c, "PATCH", []string{"connection-templates", id}, nil, body, 200, expectation{id: id, name: in.DisplayName})
}
func (c *Client) DeleteConnectionTemplate(ctx context.Context, id string) error {
	return c.delete(ctx, []string{"connection-templates", id}, 204)
}

// Dependency lists contain only resources visible to the caller.
type NamedResource struct {
	ID          string `json:"id"`
	NamespaceID string `json:"namespaceId"`
	Name        string `json:"name"`
}

func (c *Client) ListPresets(ctx context.Context, ns string) ([]NamedResource, error) {
	return resourceList[NamedResource](ctx, c, nsPath(ns, "presets"), expectation{ns: ns, id: "pre"})
}
func (c *Client) ListServiceAccounts(ctx context.Context, ns string) ([]NamedResource, error) {
	return resourceList[NamedResource](ctx, c, nsPath(ns, "service-accounts"), expectation{ns: ns, id: "sa"})
}
