// Package oce implements the subset of the OCE HTTPS API used by the controller.
package oce

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const ContractProfile = "05d11db76c6584d3ea3a91fdd23f23c7e1b15b14"
const maxResponse = 4 << 20

var (
	ErrInvalid      = errors.New("invalid OCE request")
	ErrUnauthorized = errors.New("OCE authentication required")
	ErrForbidden    = errors.New("OCE permission denied")
	ErrNotFound     = errors.New("OCE resource unavailable (not found)")
	ErrConflict     = errors.New("OCE resource conflict")
	ErrRateLimited  = errors.New("OCE request rate limited")
	ErrServer       = errors.New("OCE server error")
	ErrTransport    = errors.New("OCE transport failure")
	ErrProtocol     = errors.New("unexpected OCE response")
	ErrUnsupported  = errors.New("operation unsupported by OCE contract profile")
	safeSegment     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*$`)
)

type Options struct {
	URL     string
	APIKey  string
	CAPEM   []byte
	Timeout time.Duration
}

type Client struct {
	origin string
	key    string
	http   *http.Client
}

func New(o Options) (*Client, error) {
	u, err := url.Parse(o.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(o.URL, "#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return nil, fmt.Errorf("%w: provide an HTTPS origin", ErrInvalid)
	}
	if strings.TrimSpace(o.APIKey) == "" || strings.IndexFunc(o.APIKey, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
		return nil, fmt.Errorf("%w: API key must contain visible header characters", ErrInvalid)
	}
	if o.Timeout < 0 {
		return nil, fmt.Errorf("%w: negative timeout", ErrInvalid)
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if len(o.CAPEM) > 0 {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			return nil, fmt.Errorf("%w: cannot load system trust roots", ErrInvalid)
		}
		if !roots.AppendCertsFromPEM(o.CAPEM) {
			return nil, fmt.Errorf("%w: CA bundle contains no certificates", ErrInvalid)
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	return &Client{origin: "https://" + u.Host, key: o.APIKey, http: &http.Client{Transport: transport, Timeout: o.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }

// HTTPError exposes only the numerical HTTP status and a recognized domain code.
// Unknown server strings, URLs and response bodies must never reach status or logs.
type HTTPError struct {
	Status int
	Code   string
	kind   error
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("%s (HTTP %d)", e.kind, e.Status)
	if e.Code != "" {
		msg += " " + e.Code
	}
	return msg
}
func (e *HTTPError) Unwrap() error { return e.kind }

func responseError(status int, body io.Reader) error {
	kind := ErrProtocol
	switch status {
	case 400, 422:
		kind = ErrInvalid
	case 401:
		kind = ErrUnauthorized
	case 403:
		kind = ErrForbidden
	case 404:
		kind = ErrNotFound
	case 405, 501:
		kind = ErrUnsupported
	case 409, 412:
		kind = ErrConflict
	case 429:
		kind = ErrRateLimited
	default:
		if status >= 500 {
			kind = ErrServer
		}
	}
	var envelope struct{ Error struct{ Code string } }
	_ = json.NewDecoder(io.LimitReader(body, 8192)).Decode(&envelope)
	e := &HTTPError{Status: status, kind: kind}
	switch envelope.Error.Code {
	case "NAMESPACE_NOT_EMPTY", "SAVED_CONFIGURATION_UNREADABLE", "UNKNOWN_OUTCOME":
		e.Code = envelope.Error.Code
	}
	return e
}

type responseMeta struct {
	RequestID  string          `json:"requestId"`
	NextCursor json.RawMessage `json:"nextCursor"`
}

func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return ErrTransport
}

// request reads one bounded envelope. Only receipt recovery can accept explicit null.
func (c *Client) request(ctx context.Context, method string, segments []string, query url.Values, body any, status int, out any, allowNull bool) (responseMeta, error) {
	return c.requestBounded(ctx, method, segments, query, body, status, out, allowNull, maxResponse)
}

func (c *Client) requestBounded(ctx context.Context, method string, segments []string, query url.Values, body any, status int, out any, allowNull bool, limit int64) (responseMeta, error) {
	var meta responseMeta
	for _, s := range segments {
		if !safeSegment.MatchString(s) {
			return meta, fmt.Errorf("%w: invalid path segment", ErrInvalid)
		}
	}
	return c.requestPath(ctx, method, strings.Join(segments, "/"), query, body, status, out, allowNull, limit)
}

// requestPath expects a validated, already escaped relative path.
func (c *Client) requestPath(ctx context.Context, method, path string, query url.Values, body any, status int, out any, allowNull bool, limit int64) (responseMeta, error) {
	var meta responseMeta
	target := c.origin + "/" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return meta, fmt.Errorf("%w: invalid JSON body", ErrInvalid)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return meta, ErrInvalid
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return meta, transportError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		return meta, responseError(resp.StatusCode, resp.Body)
	}
	if status == http.StatusNoContent {
		return meta, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return meta, transportError(ctx, err)
	}
	if int64(len(b)) > limit {
		return meta, fmt.Errorf("%w: response too large", ErrProtocol)
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
		Meta responseMeta    `json:"meta"`
	}
	if json.Unmarshal(b, &envelope) != nil || !validID(envelope.Meta.RequestID, "req") || len(envelope.Data) == 0 || (!allowNull && bytes.Equal(envelope.Data, []byte("null"))) {
		return meta, ErrProtocol
	}
	if out != nil && json.Unmarshal(envelope.Data, out) != nil {
		return meta, ErrProtocol
	}
	return envelope.Meta, nil
}

func object[T any](ctx context.Context, c *Client, method string, segments []string, query url.Values, body any, status int) (*T, error) {
	var data T
	_, err := c.request(ctx, method, segments, query, body, status, &data, false)
	if err != nil {
		return nil, err
	}
	return &data, nil
}
func list[T any](ctx context.Context, c *Client, segments []string) ([]T, error) {
	rows, err := object[[]T](ctx, c, http.MethodGet, segments, nil, nil, 200)
	if err != nil {
		return nil, err
	}
	return *rows, nil
}
func (c *Client) delete(ctx context.Context, segments []string, status int) error {
	_, err := c.request(ctx, http.MethodDelete, segments, nil, nil, status, nil, false)
	return err
}
func nsPath(namespaceID string, rest ...string) []string {
	return append([]string{"namespaces", namespaceID}, rest...)
}
func agentPath(namespaceID, agentID string, rest ...string) []string {
	return append(nsPath(namespaceID, "agents", agentID), rest...)
}
