package oce

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	automationsPath  = "/namespaces/" + nsID + "/agents/" + agtID + "/automations"
	automationInput  = `{"name":"Review","enabled":false,"schedule":{"kind":"every","everyMs":1000},"prompt":"Review documents"}`
	automationNative = `{"id":"job:1","name":"Review","agentId":"main","enabled":false,"configRevision":"new","schedule":{"kind":"every","everyMs":1000,"anchorMs":1740000000000},"sessionTarget":"isolated","payload":{"kind":"agentTurn","message":"Review documents"},"delivery":{"mode":"none"}}`
)

func automationFixture() AutomationDefinition {
	return AutomationDefinition{Name: "Review", Schedule: AutomationSchedule{Kind: "every", EveryMs: 1000}, Prompt: "Review documents"}
}

func TestNativeAutomationLifecycle(t *testing.T) {
	ctx := t.Context()
	in := automationFixture()
	c := contractClient(t, "POST", automationsPath, automationInput, 201, automationNative)
	got, err := c.CreateAutomation(ctx, nsID, agtID, in)
	if err != nil || got.ID != "job:1" || got.ConfigRevision != "new" || !got.Matches(in) {
		t.Fatalf("create %+v %v", got, err)
	}
	c = contractClient(t, "GET", automationsPath+"/job%20%3F%23", "", 200, strings.Replace(automationNative, "job:1", "job ?#", 1))
	if job, err := c.GetAutomation(ctx, nsID, agtID, "job ?#"); err != nil || !job.Editable || job.Schedule.EveryMs != 1000 || job.Prompt != in.Prompt {
		t.Fatalf("GET %+v %v", job, err)
	}
	patch := `{"expectedConfigRevision":"r+1&z",` + automationInput[1:]
	c = contractClient(t, "PATCH", automationsPath+"/job:1", patch, 200, automationNative)
	if job, err := c.UpdateAutomation(ctx, nsID, agtID, "job:1", "r+1&z", in); err != nil || job.ConfigRevision != "new" {
		t.Fatalf("patch %+v %v", job, err)
	}
	c = contractClient(t, "DELETE", automationsPath+"/job:1?expectedConfigRevision=r%2B1%26z", "", 204, "")
	if err := c.DeleteAutomation(ctx, nsID, agtID, "job:1", "r+1&z"); err != nil {
		t.Fatal(err)
	}
	c = contractClient(t, "GET", automationsPath+"/job:1/runs?limit=25&offset=0", "", 200, `{"entries":[{"ts":1,"jobId":"job:1","runId":"run:1","action":"finished","status":"ok","summary":"private"}],"nextOffset":null}`)
	if runs, err := c.ListAutomationRuns(ctx, nsID, agtID, "job:1"); err != nil || len(runs) != 1 || runs[0].TS != 1 || runs[0].RunID != "run:1" || runs[0].Status != "ok" {
		t.Fatalf("runs %+v %v", runs, err)
	}
}

func TestNativePages(t *testing.T) {
	ctx := t.Context()
	c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case automationsPath + "?limit=25&offset=0":
			fmt.Fprint(w, fixtureIDs.Replace(dataEnvelope(`{"jobs":[`+automationNative+`],"offset":0,"hasMore":true,"nextOffset":1,"total":2}`)))
		case automationsPath + "?limit=25&offset=1":
			fmt.Fprint(w, fixtureIDs.Replace(dataEnvelope(`{"jobs":[{"id":"other","name":"Review","enabled":false,"payload":{"kind":"systemEvent"}}],"offset":1,"hasMore":false,"nextOffset":null,"total":2}`)))
		default:
			t.Errorf("unexpected page %s", r.URL.RequestURI())
			w.WriteHeader(400)
		}
	}))
	jobs, err := c.ListAutomations(ctx, nsID, agtID)
	if err != nil || len(jobs) != 2 || !jobs[0].Editable || jobs[1].Editable || jobs[1].Name != "Review" {
		t.Fatalf("jobs %+v %v", jobs, err)
	}
	for _, bad := range []string{
		`{"jobs":[]}`, `{"jobs":null,"nextOffset":null}`, `{"jobs":[],"hasMore":true,"nextOffset":null}`,
		`{"jobs":[],"offset":1,"nextOffset":null}`, `{"jobs":[],"total":1,"nextOffset":null}`,
		`{"jobs":[` + automationNative + `],"nextOffset":0}`, `{"jobs":[` + automationNative + `],"nextOffset":2}`,
		`{"jobs":[` + automationNative + `,` + automationNative + `],"nextOffset":null}`, `{"jobs":[` + automationNative + `],"nextOffset":1}`,
	} {
		c = fixtureClient(t, 200, dataEnvelope(bad))
		if jobs, err := c.ListAutomations(ctx, nsID, agtID); !errors.Is(err, ErrProtocol) || jobs != nil {
			t.Errorf("accepted %s: %v", bad, err)
		}
	}
	c = fixtureClient(t, 200, dataEnvelope(`{"entries":[{"ts":1,"jobId":"other","runId":"run","action":"finished","status":"ok"}],"nextOffset":null}`))
	if _, err := c.ListAutomationRuns(ctx, nsID, agtID, "job:1"); !errors.Is(err, ErrProtocol) {
		t.Errorf("wrong job: %v", err)
	}
}

func TestNativeAutomationEvidence(t *testing.T) {
	ctx := t.Context()
	in := automationFixture()
	for _, bad := range []string{
		strings.Replace(automationNative, "job:1", "different", 1),
		strings.Replace(automationNative, `"enabled":false,`, "", 1),
		strings.Replace(automationNative, `"new"`, `""`, 1),
		strings.Replace(automationNative, `"none"`, `"announce"`, 1),
		strings.Replace(automationNative, `"isolated"`, `"main"`, 1),
		strings.Replace(automationNative, "agentTurn", "systemEvent", 1),
		strings.Replace(automationNative, "Review documents", "private", 1),
		strings.Replace(automationNative, "1000", "2000", 1),
	} {
		c := fixtureClient(t, 200, dataEnvelope(bad))
		if _, err := c.UpdateAutomation(ctx, nsID, agtID, "job:1", "old", in); !errors.Is(err, ErrProtocol) {
			t.Errorf("accepted reply %s: %v", bad, err)
		}
	}
	c := fixtureClient(t, 200, dataEnvelope(automationNative))
	if _, err := c.GetAutomation(ctx, nsID, agtID, "job:2"); !errors.Is(err, ErrProtocol) {
		t.Error("accepted another job")
	}
	var count atomic.Int32
	c = checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.WriteHeader(503)
		fmt.Fprint(w, `{"error":{"code":"UNKNOWN_OUTCOME","message":"private"}}`)
	}))
	_, err := c.CreateAutomation(ctx, nsID, agtID, in)
	var failure *HTTPError
	if !errors.Is(err, ErrServer) || !errors.As(err, &failure) || failure.Code != "UNKNOWN_OUTCOME" || strings.Contains(err.Error(), "private") || count.Load() != 1 {
		t.Fatalf("ambiguous create: %v", err)
	}
}

func TestNativeInputAndNormalization(t *testing.T) {
	ctx := t.Context()
	c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid input was sent") }))
	for _, id := range []string{"", ".", "..", "job/1", "job\\1", "bad\n", "%2e%2e", strings.Repeat("z", 201)} {
		if _, err := c.GetAutomation(ctx, nsID, agtID, id); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted id %q", id)
		}
	}
	if err := c.DeleteAutomation(ctx, nsID, agtID, "job:1", ""); !errors.Is(err, ErrInvalid) {
		t.Error("missing CAS precondition")
	}
	if _, err := c.ListAutomations(ctx, "ns_fake", agtID); !errors.Is(err, ErrInvalid) {
		t.Error("bad scope")
	}
	in := automationFixture()
	for _, s := range []AutomationSchedule{{Kind: "at", At: "Monday"}, {Kind: "every"}, {Kind: "every", EveryMs: 1, TZ: "UTC"}, {Kind: "cron"}, {Kind: "cron", Expr: "* * * * *", EveryMs: 1}} {
		in.Schedule = s
		if _, err := c.CreateAutomation(ctx, nsID, agtID, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted schedule %+v", s)
		}
	}
	in.Schedule = AutomationSchedule{Kind: "at", At: "2031-02-03T12:00:00+02:00"}
	native := strings.Replace(automationNative, `"kind":"every","everyMs":1000,"anchorMs":1740000000000`, `"kind":"at","at":"2031-02-03T10:00:00.000Z"`, 1)
	job, err := fixtureClient(t, 201, dataEnvelope(native)).CreateAutomation(ctx, nsID, agtID, in)
	if err != nil || !job.Matches(in) {
		t.Fatalf("equivalent instant %v %v", job, err)
	}
}

func TestAutomationRunPagesAllowMissingOptionalFields(t *testing.T) {
	c := checkedClient(t, options(t, func(w http.ResponseWriter, r *http.Request) {
		var data string
		switch r.URL.Query().Get("offset") {
		case "0":
			data = `{"entries":[{"ts":0,"jobId":"job:1","action":"finished"},{"ts":1,"jobId":"job:1","action":"finished","runId":"r1","status":"error"}],"nextOffset":2}`
		case "2":
			data = `{"entries":[{"ts":2,"jobId":"job:1","action":"finished","status":"skipped"},{"ts":3,"jobId":"job:1","action":"finished","runId":"r2"}],"nextOffset":null}`
		default:
			t.Errorf("unexpected offset %q", r.URL.Query().Get("offset"))
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, fixtureIDs.Replace(dataEnvelope(data)))
	}))
	runs, err := c.ListAutomationRuns(t.Context(), nsID, agtID, "job:1")
	if err != nil || len(runs) != 4 || runs[0].RunID != "" || runs[0].Status != "" || runs[1].Status != "error" || runs[2].Status != "skipped" || runs[2].RunID != "" || runs[3].RunID != "r2" || runs[3].Status != "" {
		t.Fatalf("runs %+v %v", runs, err)
	}
}

func TestAutomationRunRejectsInvalidEvidence(t *testing.T) {
	const row = `{"ts":1,"jobId":"job:1","action":"finished","runId":"r","status":"ok"}`
	for _, bad := range []string{
		strings.Replace(row, `"ts":1,`, "", 1),
		strings.Replace(row, `"ts":1`, `"ts":null`, 1),
		strings.Replace(row, `"ts":1`, `"ts":-1`, 1),
		strings.Replace(row, `"ts":1`, `"ts":1.2`, 1),
		strings.Replace(row, `"r"`, `""`, 1),
		strings.Replace(row, `"r"`, `null`, 1),
		strings.Replace(row, `"ok"`, `"unknown"`, 1),
		strings.Replace(row, `"ok"`, `null`, 1),
		strings.Replace(row, `"finished"`, `"starting"`, 1),
		row + "," + row,
	} {
		c := fixtureClient(t, 200, dataEnvelope(`{"entries":[`+bad+`],"nextOffset":null}`))
		if runs, err := c.ListAutomationRuns(t.Context(), nsID, agtID, "job:1"); !errors.Is(err, ErrProtocol) || runs != nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
