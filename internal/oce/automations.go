package oce

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// AutomationDefinition is the OCC write contract. Native jobs returned by the
// Gateway have a different shape and additional settings this client never sends.
type AutomationDefinition struct {
	Name     string             `json:"name"`
	Enabled  bool               `json:"enabled"`
	Schedule AutomationSchedule `json:"schedule"`
	Prompt   string             `json:"prompt"`
}
type AutomationSchedule struct {
	Kind    string `json:"kind"`
	At      string `json:"at,omitempty"`
	EveryMs int64  `json:"everyMs,omitempty"`
	Expr    string `json:"expr,omitempty"`
	TZ      string `json:"tz,omitempty"`
}

func boundedText(s string, limit int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit
}
func (s AutomationSchedule) valid() bool {
	switch s.Kind {
	case "at":
		_, err := time.Parse(time.RFC3339Nano, s.At)
		return err == nil && len(s.At) <= 64 && s.EveryMs == 0 && s.Expr == "" && s.TZ == ""
	case "every":
		return s.EveryMs > 0 && s.EveryMs <= 9007199254740991 && s.At == "" && s.Expr == "" && s.TZ == ""
	case "cron":
		return s.At == "" && s.EveryMs == 0 && boundedText(s.Expr, 256) && (s.TZ == "" || boundedText(s.TZ, 128))
	default:
		return false
	}
}
func (d AutomationDefinition) valid() bool {
	return boundedText(d.Name, 200) && boundedText(d.Prompt, 16384) && d.Schedule.valid()
}
func validJobID(id string) bool {
	if !boundedText(id, 200) || id == "." || id == ".." || strings.ContainsAny(id, "/\\%") {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool { return r < 32 || r == 127 }) < 0
}
func validConfigRevision(revision string) bool {
	return boundedText(revision, 128) && strings.TrimSpace(revision) != ""
}

type AutomationJob struct {
	ID, Name, ConfigRevision, Prompt string
	Enabled                          bool
	Schedule                         AutomationSchedule
	Editable                         bool
}

// Matches compares only OCC-managed fields. Native interval anchors and cron
// stagger settings are not writable here. One-time dates normalize to UTC.
func (j AutomationJob) Matches(in AutomationDefinition) bool {
	if !j.Editable || j.Name != in.Name || j.Enabled != in.Enabled || j.Prompt != in.Prompt || j.Schedule.Kind != in.Schedule.Kind {
		return false
	}
	if j.Schedule.Kind == "at" {
		a, err := time.Parse(time.RFC3339Nano, j.Schedule.At)
		b, otherErr := time.Parse(time.RFC3339Nano, in.Schedule.At)
		return err == nil && otherErr == nil && a.UnixMilli() == b.UnixMilli()
	}
	return j.Schedule == in.Schedule
}

type nativeJob struct {
	ID, Name, ConfigRevision, SessionTarget string
	Enabled                                 *bool
	Schedule                                json.RawMessage
	Payload                                 struct{ Kind, Message string }
	Delivery                                struct{ Mode string }
}

// The native agentId belongs to the Gateway, not the OCE Agent. OCC scopes
// the Gateway via the request path. Preserve other native jobs for name checks.
func (n nativeJob) job(expectedID string, listing bool) (AutomationJob, error) {
	if !validJobID(n.ID) || !matches(expectedID, n.ID) || n.Name == "" || n.Enabled == nil || (!listing && !validConfigRevision(n.ConfigRevision)) {
		return AutomationJob{}, ErrProtocol
	}
	j := AutomationJob{ID: n.ID, Name: n.Name, Enabled: *n.Enabled, ConfigRevision: n.ConfigRevision}
	if n.Payload.Kind == "agentTurn" && n.SessionTarget == "isolated" && n.Delivery.Mode == "none" && validConfigRevision(n.ConfigRevision) && json.Unmarshal(n.Schedule, &j.Schedule) == nil && j.Schedule.valid() && boundedText(n.Payload.Message, 16384) {
		j.Prompt = n.Payload.Message
		j.Editable = true
	}
	return j, nil
}

func automationPath(ns, agent, id string) string {
	path := strings.Join(agentPath(ns, agent, "automations"), "/")
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	return path
}

func (c *Client) nativeJob(ctx context.Context, ns, agent, id, method string, body any, status int) (*AutomationJob, error) {
	if !agentScope(ns, agent) || (method != "POST" && !validJobID(id)) {
		return nil, ErrInvalid
	}
	var wire nativeJob
	if _, err := c.requestPath(ctx, method, automationPath(ns, agent, id), nil, body, status, &wire, false, maxResponse); err != nil {
		return nil, err
	}
	j, err := wire.job(id, false)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (c *Client) GetAutomation(ctx context.Context, ns, agent, id string) (*AutomationJob, error) {
	return c.nativeJob(ctx, ns, agent, id, "GET", nil, 200)
}
func (c *Client) CreateAutomation(ctx context.Context, ns, agent string, in AutomationDefinition) (*AutomationJob, error) {
	if !in.valid() {
		return nil, ErrInvalid
	}
	j, err := c.nativeJob(ctx, ns, agent, "", "POST", in, 201)
	if err != nil {
		return nil, err
	}
	if !j.Matches(in) {
		return nil, ErrProtocol
	}
	return j, nil
}
func (c *Client) UpdateAutomation(ctx context.Context, ns, agent, id, expectedConfigRevision string, in AutomationDefinition) (*AutomationJob, error) {
	if !in.valid() || !validConfigRevision(expectedConfigRevision) {
		return nil, ErrInvalid
	}
	body := struct {
		AutomationDefinition
		ExpectedConfigRevision string `json:"expectedConfigRevision"`
	}{in, expectedConfigRevision}
	j, err := c.nativeJob(ctx, ns, agent, id, "PATCH", body, 200)
	if err != nil {
		return nil, err
	}
	if !j.Matches(in) {
		return nil, ErrProtocol
	}
	return j, nil
}
func (c *Client) DeleteAutomation(ctx context.Context, ns, agent, id, expectedConfigRevision string) error {
	if !agentScope(ns, agent) || !validJobID(id) || !validConfigRevision(expectedConfigRevision) {
		return ErrInvalid
	}
	q := url.Values{"expectedConfigRevision": {expectedConfigRevision}}
	_, err := c.requestPath(ctx, "DELETE", automationPath(ns, agent, id), q, nil, 204, nil, false, maxResponse)
	return err
}

// AutomationRun excludes prompt output, execution logs and delivery details.
type AutomationRun struct {
	TS     int64  `json:"ts"`
	JobID  string `json:"jobId"`
	RunID  string `json:"runId,omitempty"`
	Action string `json:"action"`
	Status string `json:"status,omitempty"`
}

// A finished log entry may have neither a run identifier nor a status.
// Distinguish absence from explicit null or an invalid value.
func (r *AutomationRun) UnmarshalJSON(data []byte) error {
	var wire struct {
		TS     *int64          `json:"ts"`
		JobID  string          `json:"jobId"`
		Action string          `json:"action"`
		RunID  json.RawMessage `json:"runId"`
		Status json.RawMessage `json:"status"`
	}
	if json.Unmarshal(data, &wire) != nil || wire.TS == nil || *wire.TS < 0 || wire.JobID == "" || wire.Action != "finished" {
		return ErrProtocol
	}
	run := AutomationRun{TS: *wire.TS, JobID: wire.JobID, Action: wire.Action}
	if wire.RunID != nil && (json.Unmarshal(wire.RunID, &run.RunID) != nil || run.RunID == "") {
		return ErrProtocol
	}
	if wire.Status != nil && (json.Unmarshal(wire.Status, &run.Status) != nil || !oneOf(run.Status, "ok", "error", "skipped")) {
		return ErrProtocol
	}
	*r = run
	return nil
}

type nativePage struct {
	Jobs       []nativeJob     `json:"jobs"`
	Entries    []AutomationRun `json:"entries"`
	NextOffset json.RawMessage `json:"nextOffset"`
	HasMore    *bool           `json:"hasMore"`
	Offset     *int            `json:"offset"`
	Total      *int            `json:"total"`
}

const (
	automationPageSize = 25
	// Bound cost even when the remote inventory changes continuously.
	maxAutomationPages = 400
)

// next returns zero only for an explicit, consistent end of the inventory.
func (p nativePage) next(offset, size int) (int, error) {
	if size > automationPageSize || (p.Offset != nil && *p.Offset != offset) {
		return 0, ErrProtocol
	}
	more := string(p.NextOffset) != "null"
	if p.HasMore != nil && *p.HasMore != more {
		return 0, ErrProtocol
	}
	end := offset + size
	if p.Total != nil && (*p.Total < end || (*p.Total > end) != more) {
		return 0, ErrProtocol
	}
	if !more {
		return 0, nil
	}
	var next int
	if size == 0 || json.Unmarshal(p.NextOffset, &next) != nil || next != end {
		return 0, ErrProtocol
	}
	return next, nil
}

func (c *Client) nativePages(ctx context.Context, path string, consume func(nativePage) (int, error)) error {
	offset := 0
	for range maxAutomationPages {
		q := url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(automationPageSize)}}
		var page nativePage
		if _, err := c.requestPath(ctx, "GET", path, q, nil, 200, &page, false, maxResponse); err != nil {
			return err
		}
		size, err := consume(page)
		if err != nil {
			return err
		}
		offset, err = page.next(offset, size)
		if err != nil || offset == 0 {
			return err
		}
	}
	return ErrProtocol
}

func (c *Client) ListAutomations(ctx context.Context, ns, agent string) ([]AutomationJob, error) {
	if !agentScope(ns, agent) {
		return nil, ErrInvalid
	}
	jobs := []AutomationJob{}
	seen := map[string]bool{}
	err := c.nativePages(ctx, automationPath(ns, agent, ""), func(p nativePage) (int, error) {
		if p.Jobs == nil {
			return 0, ErrProtocol
		}
		for _, n := range p.Jobs {
			j, err := n.job("", true)
			if err != nil || seen[j.ID] {
				return 0, ErrProtocol
			}
			seen[j.ID] = true
			jobs = append(jobs, j)
		}
		return len(p.Jobs), nil
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func (c *Client) ListAutomationRuns(ctx context.Context, ns, agent, id string) ([]AutomationRun, error) {
	if !agentScope(ns, agent) || !validJobID(id) {
		return nil, ErrInvalid
	}
	runs := []AutomationRun{}
	seen := map[string]bool{}
	err := c.nativePages(ctx, automationPath(ns, agent, id)+"/runs", func(p nativePage) (int, error) {
		if p.Entries == nil {
			return 0, ErrProtocol
		}
		for _, run := range p.Entries {
			if run.JobID != id || seen[run.RunID] {
				return 0, ErrProtocol
			}
			if run.RunID != "" {
				seen[run.RunID] = true
			}
			runs = append(runs, run)
		}
		return len(p.Entries), nil
	})
	if err != nil {
		return nil, err
	}
	return runs, nil
}
