package controller

import (
	"testing"

	core "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
)

const (
	jobsPath = agentPath + "/automations"
	listJobs = "GET " + jobsPath + "?limit=25&offset=0"
	jobPath  = jobsPath + "/job:1"
)

func automationAgent(t *testing.T) (*fixture, *api.OceAgent) {
	t.Helper()
	a := agent()
	a.Spec.Automations = []api.Automation{{Name: "review", Prompt: "private-prompt", Schedule: api.AutomationSchedule{Kind: "every", EveryMs: 60000}}}
	f := setupAgent(t, a)
	f.createAgent(a)
	return f, a
}
func nativeJob(revision string) map[string]any {
	return map[string]any{"id": "job:1", "name": "review", "enabled": false, "configRevision": revision, "schedule": map[string]any{"kind": "every", "everyMs": 60000, "anchorMs": 1000}, "sessionTarget": "isolated", "payload": map[string]any{"kind": "agentTurn", "message": "private-prompt"}, "delivery": map[string]string{"mode": "none"}}
}
func inventory(jobs ...any) any {
	return map[string]any{"jobs": append([]any{}, jobs...), "nextOffset": nil}
}
func TestAutomationCreateObserveDriftClear(t *testing.T) {
	f, a := automationAgent(t)
	f.runningRevision(revID)
	f.expect(listJobs, 200, inventory(map[string]any{"name": "unmanaged", "id": "other", "enabled": true}))
	key := client.ObjectKeyFromObject(a)
	f.expect("POST "+jobsPath, 201, nativeJob("first"), func(body map[string]any) {
		current := &api.OceAgent{}
		if err := f.Get(t.Context(), key, current); err != nil || len(current.Status.Automations) != 1 || current.Status.Automations[0].PendingOperation != "Create" || current.Status.Automations[0].DesiredHash == "" {
			t.Error("create dispatched without persisted intent")
		}
		if len(body) != 4 || body["enabled"] != false || body["name"] != "review" || body["prompt"] != "private-prompt" {
			t.Error("unexpected native job definition")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	if len(a.Status.Automations) != 1 || a.Status.Automations[0].JobID != "job:1" || a.Status.Automations[0].ConfigRevision != "first" {
		t.Fatal("lost native identity")
	}
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("first"))
	f.run(a)
	readyReason(t, a.Status, "Ready")
	drift := nativeJob("live")
	drift["enabled"] = true
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, drift)
	f.expect("PATCH "+jobPath, 200, nativeJob("new"), func(body map[string]any) {
		if body["expectedConfigRevision"] != "live" || body["enabled"] != false || len(body) != 5 {
			t.Error("unguarded update")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("new"))
	f.run(a)
	readyReason(t, a.Status, "Ready")
	a.Spec.Automations = nil
	f.save(a)
	f.runningRevision(revID)
	f.run(a)
	readyReason(t, a.Status, "Ready")
	if len(a.Status.Automations) != 1 {
		t.Fatal("omission forgot owned ID")
	}
	a.Spec.Automations = []api.Automation{}
	f.save(a)
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("current"))
	f.expect("DELETE "+jobPath+"?expectedConfigRevision=current", 204, nil)
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	if len(a.Status.Automations) != 1 {
		t.Fatal("released job before confirming absence")
	}
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 404, nil)
	f.run(a)
	if len(a.Status.Automations) != 0 {
		t.Fatal("kept deleted job")
	}
	f.runningRevision(revID)
	f.run(a)
	readyReason(t, a.Status, "Ready")
}

func TestAutomationConflictAdoptAndUnknownPatch(t *testing.T) {
	f, a := automationAgent(t)
	f.runningRevision(revID)
	f.expect(listJobs, 200, map[string]any{"jobs": []any{map[string]any{"name": "other", "id": "other", "enabled": true}}, "nextOffset": 1})
	f.expect("GET "+jobsPath+"?limit=25&offset=1", 200, inventory(nativeJob("first")))
	f.run(a)
	readyReason(t, a.Status, "Conflict")
	a.Spec.Automations[0].AdoptID = "job:1"
	f.save(a)
	unsupported := nativeJob("first")
	unsupported["sessionTarget"] = "main"
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, unsupported)
	f.run(a)
	readyReason(t, a.Status, "Unsupported")
	mismatch := nativeJob("first")
	mismatch["name"] = "wrong"
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, mismatch)
	f.run(a)
	readyReason(t, a.Status, "ReplacementRequired")
	drift := nativeJob("first")
	drift["enabled"] = true
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, drift)
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	if len(a.Status.Automations) != 1 || a.Status.Automations[0].JobID != "job:1" {
		t.Fatal("missing adoption")
	}
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, drift)
	f.expect("PATCH "+jobPath, 503, nil, func(body map[string]any) {
		if body["adoptID"] != nil || body["expectedConfigRevision"] != "first" {
			t.Error("wrong adoption update")
		}
	})
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("updated"))
	f.run(a)
	readyReason(t, a.Status, "Ready")
	if a.Status.Automations[0].PendingOperation != "" || a.Status.Automations[0].ConfigRevision != "updated" {
		t.Fatal("did not recover job update")
	}
}

func TestAutomationNeverRepeatsUncertainCreate(t *testing.T) {
	f, a := automationAgent(t)
	for _, code := range []int{401, 403, 503} {
		f.runningRevision(revID)
		f.expect(listJobs, 200, inventory())
		f.expect("POST "+jobsPath, code, nil)
		f.run(a)
		if code == 503 {
			readyReason(t, a.Status, "AdmissionUnknown")
		} else {
			readyReason(t, a.Status, "AccessDenied")
		}
	}
	for range 2 {
		f.runningRevision(revID)
		f.run(a)
		readyReason(t, a.Status, "AdmissionUnknown")
		a.Spec.Automations = []api.Automation{}
		f.save(a)
	}
}
func TestAutomationOneTimeJobsNeverRearmedOrRecreated(t *testing.T) {
	f, a := automationAgent(t)
	schedule := api.AutomationSchedule{Kind: "at", At: "2099-01-02T03:04:05Z"}
	a.Spec.Automations[0].Schedule = schedule
	a.Spec.Automations[0].Enabled = true
	a.Spec.Automations[0].AdoptID = "job:1"
	f.save(a)
	done := nativeJob("first")
	done["schedule"] = schedule
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, done)
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, done)
	f.expect("GET "+jobPath+"/runs?limit=25&offset=0", 200, map[string]any{"entries": []any{map[string]any{"jobId": "job:1", "action": "finished", "ts": 1}}, "nextOffset": nil})
	f.run(a)
	readyReason(t, a.Status, "OneTimeAutomationFinished")
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 404, nil)
	f.run(a)
	readyReason(t, a.Status, "OneTimeAutomationMissing")
	if len(a.Status.Automations) != 1 {
		t.Fatal("lost identity for a missing one-time job")
	}
}
func TestAutomationsRequireRunningConvergedAgent(t *testing.T) {
	f, a := automationAgent(t)
	a.Spec.RuntimeState = api.RuntimeStopped
	f.save(a)
	f.readAgent(remoteAgent())
	f.run(a)
	readyReason(t, a.Status, "AutomationsRequireRunning")
	a.Spec.Suspend = true
	a.Spec.RuntimeState = api.RuntimeRunning
	f.save(a)
	f.run(a)
	readyReason(t, a.Status, "Suspended")
	a.Spec.Suspend = false
	a.Spec.NetworkPolicy = &api.AgentNetworkPolicy{Additions: []api.NetworkGrant{}}
	f.save(a)
	v := policyView()
	v.Policy.Application = application("pending")
	f.runningPolicy(v)
	f.run(a)
	readyReason(t, a.Status, "PolicyApplying")
}
func TestAutomationRejectsDuplicateClaimsBeforeWrites(t *testing.T) {
	f, a := automationAgent(t)
	a.Spec.Automations[0].AdoptID = "job:1"
	other := a.Spec.Automations[0]
	other.Name = "other"
	a.Spec.Automations = append(a.Spec.Automations, other)
	f.save(a)
	f.runningRevision(revID)
	f.run(a)
	readyReason(t, a.Status, "OwnershipConflict")
}

func TestAutomationUnknownDeleteDoesNotDeleteRestoredJob(t *testing.T) {
	f, a := automationAgent(t)
	a.Spec.Automations[0].AdoptID = "job:1"
	f.save(a)
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("first"))
	f.run(a)
	desired := a.Spec.Automations
	a.Spec.Automations = []api.Automation{}
	f.save(a)
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("current"))
	f.expect("DELETE "+jobPath+"?expectedConfigRevision=current", 503, nil)
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
	a.Spec.Automations = desired
	f.save(a)
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("current"))
	f.run(a)
	readyReason(t, a.Status, "AdmissionUnknown")
}
func TestAutomationDeleteCannotTrustChangedKey(t *testing.T) {
	f, a := automationAgent(t)
	a.Spec.Automations[0].AdoptID = "job:1"
	f.save(a)
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("first"))
	f.run(a)
	a.Spec.Automations = []api.Automation{}
	f.save(a)
	f.runningRevision(revID)
	f.expect("GET "+jobPath, 200, nativeJob("current"))
	f.expect("DELETE "+jobPath+"?expectedConfigRevision=current", 204, nil)
	f.run(a)
	readyReason(t, a.Status, "Progressing")
	sec := &core.Secret{}
	if err := f.Get(t.Context(), client.ObjectKey{Namespace: "test", Name: "access"}, sec); err != nil {
		t.Fatal(err)
	}
	sec.Data["unused"] = []byte("rotated")
	f.save(sec)
	f.runningRevision(revID)
	f.run(a)
	readyReason(t, a.Status, "DeletionBlocked")
	if len(a.Status.Automations) != 1 {
		t.Fatal("released claim using a changed credential")
	}
}

func TestAutomationMissingJobDoesNotBlockIndependentWork(t *testing.T) {
	t.Run("one-time", func(t *testing.T) {
		checkIndependentWork(t, api.AutomationSchedule{Kind: "at", At: "2001-01-01T00:00:00Z"}, "OneTimeAutomationMissing")
	})
	t.Run("recurring", func(t *testing.T) {
		checkIndependentWork(t, api.AutomationSchedule{Kind: "every", EveryMs: 60000}, "RemoteNotFound")
	})
}
func checkIndependentWork(t *testing.T, schedule api.AutomationSchedule, reason string) {
	for _, tc := range []struct {
		name                 string
		missingFirst, remove bool
	}{
		{"remove after missing", true, true}, {"remove before missing", false, true},
		{"pause after missing", true, false}, {"pause before missing", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, a := automationAgent(t)
			if tc.remove {
				a.Spec.Automations = []api.Automation{}
			} else {
				a.Spec.Automations = append(a.Spec.Automations, api.Automation{Name: "past", Schedule: schedule, Prompt: "private-past"})
			}
			f.save(a)
			past := api.AutomationStatus{Name: "past", JobID: "old", ScheduleKind: schedule.Kind, ConfigRevision: "1"}
			recurring := api.AutomationStatus{Name: "review", JobID: "job:1", ScheduleKind: "every", ConfigRevision: "1"}
			a.Status.Automations = []api.AutomationStatus{recurring, past}
			if tc.missingFirst {
				a.Status.Automations = []api.AutomationStatus{past, recurring}
			}
			if err := f.Status().Update(t.Context(), a); err != nil {
				t.Fatal(err)
			}
			f.runningRevision(revID)
			if tc.missingFirst {
				f.expect("GET "+jobsPath+"/old", 404, nil)
			}
			live := nativeJob("live")
			live["enabled"] = true
			f.expect("GET "+jobPath, 200, live)
			if tc.remove {
				f.expect("DELETE "+jobPath+"?expectedConfigRevision=live", 204, nil)
			} else {
				f.expect("PATCH "+jobPath, 200, nativeJob("new"), func(body map[string]any) {
					if body["expectedConfigRevision"] != "live" || body["enabled"] != false {
						t.Error("pause not guarded by live revision")
					}
				})
			}
			f.run(a)
			readyReason(t, a.Status, "Progressing")
			if tc.remove {
				f.runningRevision(revID)
				f.expect("GET "+jobPath, 404, nil)
				f.run(a)
				if len(a.Status.Automations) != 1 || a.Status.DeletionSecretUID != "" {
					t.Fatal("did not finish independent removal")
				}
			}
			f.runningRevision(revID)
			if !tc.remove && !tc.missingFirst {
				f.expect("GET "+jobPath, 200, nativeJob("new"))
			}
			f.expect("GET "+jobsPath+"/old", 404, nil)
			if !tc.remove && tc.missingFirst {
				f.expect("GET "+jobPath, 200, nativeJob("new"))
			}
			f.run(a)
			readyReason(t, a.Status, reason)
			found := false
			for _, j := range a.Status.Automations {
				if j == past {
					found = true
				}
			}
			if !found {
				t.Fatal("lost the missing job binding")
			}
		})
	}
}

func TestAutomationRestoredOneTimeAfterConfirmedDeleteRetainsClaimOnly(t *testing.T) {
	f, a := automationAgent(t)
	a.Spec.Automations = append(a.Spec.Automations, api.Automation{Name: "past", Schedule: api.AutomationSchedule{Kind: "at", At: "2001-01-01T00:00:00Z"}, Prompt: "private-past"})
	f.save(a)
	a.Status.Automations = []api.AutomationStatus{{Name: "past", JobID: "old", ScheduleKind: "at", ConfigRevision: "1", PendingOperation: "AwaitDelete"}}
	if err := f.Status().Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.runningRevision(revID)
		f.expect("GET "+jobsPath+"/old", 404, nil)
		f.run(a)
		readyReason(t, a.Status, "OneTimeAutomationMissing")
		if len(a.Status.Automations) != 1 || a.Status.Automations[0].JobID != "old" || a.Status.Automations[0].PendingOperation != "" || a.Status.DeletionSecretUID != "" {
			t.Fatal("retained deletion pin or lost one-time claim")
		}
	}
}

func TestAutomationAccessDenialBlocksFurtherJobOperations(t *testing.T) {
	f, a := automationAgent(t)
	a.Spec.Automations = []api.Automation{}
	f.save(a)
	a.Status.Automations = []api.AutomationStatus{
		{Name: "past", JobID: "old", ScheduleKind: "at", ConfigRevision: "1"},
		{Name: "review", JobID: "job:1", ScheduleKind: "every", ConfigRevision: "1"},
	}
	if err := f.Status().Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	f.runningRevision(revID)
	f.expect("GET "+jobsPath+"/old", 403, nil)
	f.run(a)
	readyReason(t, a.Status, "AccessDenied")
}

func TestAutomationNotFoundOutsideExactReadStopsProcessing(t *testing.T) {
	for _, operation := range []string{"delete", "patch", "inventory", "history"} {
		t.Run(operation, func(t *testing.T) {
			f, a := automationAgent(t)
			job := nativeJob("current")
			job["enabled"] = true
			switch operation {
			case "delete":
				a.Spec.Automations = []api.Automation{}
			case "inventory":
				job["name"] = "renamed"
			case "history":
				a.Spec.Automations[0].Enabled = true
				a.Spec.Automations[0].Schedule = api.AutomationSchedule{Kind: "at", At: "2099-01-02T03:04:05Z"}
			}
			f.save(a)
			a.Status.Automations = []api.AutomationStatus{
				{Name: "review", JobID: "job:1", ScheduleKind: "every", ConfigRevision: "1"},
				{Name: "other", JobID: "second", ScheduleKind: "every", ConfigRevision: "1"},
			}
			if err := f.Status().Update(t.Context(), a); err != nil {
				t.Fatal(err)
			}
			f.runningRevision(revID)
			f.expect("GET "+jobPath, 200, job)
			switch operation {
			case "delete":
				f.expect("DELETE "+jobPath+"?expectedConfigRevision=current", 404, nil)
			case "patch":
				f.expect("PATCH "+jobPath, 404, nil)
			case "inventory":
				f.expect(listJobs, 404, nil)
			case "history":
				f.expect("GET "+jobPath+"/runs?limit=25&offset=0", 404, nil)
			}
			f.run(a)
			readyReason(t, a.Status, "RemoteNotFound")
			if len(a.Status.Automations) != 2 || a.Status.Automations[0].JobID != "job:1" || a.Status.Automations[0].PendingOperation != "" {
				t.Fatal("unexpected ownership change on operation failure")
			}
		})
	}
}

func TestAutomationMissingDuringUncertainWriteStillBlocks(t *testing.T) {
	for _, op := range []string{"Update", "Delete"} {
		t.Run(op, func(t *testing.T) {
			f, a := automationAgent(t)
			if op == "Delete" {
				a.Spec.Automations = []api.Automation{}
				f.save(a)
			}
			a.Status.Automations = []api.AutomationStatus{
				{Name: "review", JobID: "job:1", ScheduleKind: "every", ConfigRevision: "1", PendingOperation: op},
				{Name: "other", JobID: "second", ScheduleKind: "every", ConfigRevision: "1"},
			}
			if err := f.Status().Update(t.Context(), a); err != nil {
				t.Fatal(err)
			}
			f.runningRevision(revID)
			f.expect("GET "+jobPath, 404, nil)
			f.run(a)
			readyReason(t, a.Status, "AdmissionUnknown")
			if len(a.Status.Automations) != 2 || a.Status.Automations[0].PendingOperation != op {
				t.Fatal("lost pending job on ambiguous outcome")
			}
		})
	}
}
