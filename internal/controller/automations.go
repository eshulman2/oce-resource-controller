package controller

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	api "github.com/eshulman2/oce-resource-controller/api/v1alpha1"
	"github.com/eshulman2/oce-resource-controller/internal/oce"
)

var (
	duplicateJob        = problem("OwnershipConflict", "Use a distinct native job ID for each automation.")
	unsupportedJob      = problem("Unsupported", "Manage only isolated agent turns with no delivery and a supported native schedule.")
	finishedJob         = problem("OneTimeAutomationFinished", "This one-time job has run or its time has elapsed. Review its history before scheduling another job.")
	missingRecurringJob = problem("RemoteNotFound", "Verify the bound native job ID and API key scope before recovery.")
	missingJob          = problem("OneTimeAutomationMissing", "The one-time job may already have run. Verify its history before removing the ownership record.")
)

func definition(in api.Automation) oce.AutomationDefinition {
	return oce.AutomationDefinition{Name: in.Name, Enabled: in.Enabled, Prompt: in.Prompt, Schedule: oce.AutomationSchedule(in.Schedule)}
}

func jobHash(d oce.AutomationDefinition) string {
	raw, _ := json.Marshal(d)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Resolve all claims before any pruning. In particular, a new name cannot
// adopt the ID of an entry removed from the same declaration.
func jobClaims(desired []api.Automation, owned []api.AutomationStatus) (map[string]api.Automation, error) {
	byName := make(map[string]api.Automation, len(desired))
	names := map[string]string{}
	for _, d := range desired {
		if _, ok := byName[d.Name]; ok {
			return nil, duplicateJob
		}
		byName[d.Name] = d
		if d.AdoptID != "" {
			if _, ok := names[d.AdoptID]; ok {
				return nil, duplicateJob
			}
			names[d.AdoptID] = d.Name
		}
	}
	for _, j := range owned {
		d := byName[j.Name]
		if j.JobID == "" {
			if j.PendingOperation != "Create" || d.AdoptID == "" {
				return nil, unknown
			}
			continue
		}
		if d.AdoptID != "" && d.AdoptID != j.JobID {
			return nil, replacement
		}
		if other, ok := names[j.JobID]; ok && other != j.Name {
			return nil, duplicateJob
		}
		names[j.JobID] = j.Name
	}
	return byName, nil
}

// Limit each reconciliation to one write. The next observation must read
// the owned job by ID before it can contribute to Ready.
func (s *session) syncAutomations(desired []api.Automation) error {
	if desired == nil {
		return nil
	}
	st := s.status
	byName, err := jobClaims(desired, st.Automations)
	if err != nil {
		return err
	}
	// Finish an admitted removal before starting another with the same
	// credential pin. Restoring a name does not authorize a second DELETE.
	for i, j := range st.Automations {
		if j.PendingOperation == "Delete" || j.PendingOperation == "AwaitDelete" {
			_, restored := byName[j.Name]
			return s.removeJob(i, restored)
		}
	}
	// Keep a blocked job's claim and report it once independent removals
	// and pauses have drained. Never start, adopt or re-arm jobs around it.
	var blocked error
	for i, j := range st.Automations {
		d, keep := byName[j.Name]
		if blocked != nil && keep && (d.Enabled || j.JobID == "") {
			continue
		}
		switch {
		case !keep:
			err = s.removeJob(i, false)
		case j.JobID == "":
			return s.adoptJob(i, d)
		default:
			err = s.syncJob(i, definition(d))
		}
		if err == missingJob || err == missingRecurringJob || err == finishedJob || err == unsupportedJob {
			if blocked == nil {
				blocked = err
			}
			continue
		}
		if err != nil {
			return err
		}
		delete(byName, j.Name)
	}
	if blocked != nil {
		return blocked
	}
	for _, d := range desired {
		if _, exists := byName[d.Name]; !exists {
			continue
		}
		if d.AdoptID != "" {
			return s.adoptJob(len(st.Automations), d)
		}
		return s.createJob(definition(d))
	}
	return nil
}

func (s *session) adoptJob(i int, d api.Automation) error {
	st := s.status
	job, err := s.remote.GetAutomation(s.ctx, st.RemoteNamespaceID, st.RemoteID, d.AdoptID)
	if err != nil {
		return err
	}
	if job.Name != d.Name {
		return replacement
	}
	if !job.Editable {
		return unsupportedJob
	}
	if i == len(st.Automations) {
		st.Automations = append(st.Automations, api.AutomationStatus{})
	}
	st.Automations[i] = api.AutomationStatus{Name: d.Name, JobID: job.ID, ConfigRevision: job.ConfigRevision, ScheduleKind: job.Schedule.Kind, DesiredHash: jobHash(definition(d))}
	return observing
}

func (s *session) checkJobName(name string) error {
	st := s.status
	jobs, err := s.remote.ListAutomations(s.ctx, st.RemoteNamespaceID, st.RemoteID)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Name == name {
			return conflict
		}
	}
	return nil
}

func (s *session) createJob(d oce.AutomationDefinition) error {
	if err := s.checkJobName(d.Name); err != nil {
		return err
	}
	if d.Enabled && elapsed(d.Schedule) {
		return finishedJob
	}
	st := s.status
	i := len(st.Automations)
	st.Automations = append(st.Automations, api.AutomationStatus{Name: d.Name, ScheduleKind: d.Schedule.Kind, DesiredHash: jobHash(d), PendingOperation: "Create"})
	if err := s.checkpoint(); err != nil {
		return err
	}
	job, err := s.remote.CreateAutomation(s.ctx, st.RemoteNamespaceID, st.RemoteID, d)
	if uncertainAdmission(err) {
		return unknown
	}
	if err != nil {
		st.Automations = st.Automations[:i]
		return err
	}
	// A malformed provider must not bind the same ID twice.
	for _, j := range st.Automations[:i] {
		if j.JobID == job.ID {
			return duplicateJob
		}
	}
	j := &st.Automations[i]
	j.JobID, j.ConfigRevision, j.PendingOperation = job.ID, job.ConfigRevision, ""
	return observing
}

// Only a 404 from an exact owned-job read can be deferred. Errors from
// writes, inventory and history must still stop the whole reconciliation.
func missingOwnedJob(j *api.AutomationStatus, desiredKind string) error {
	if j.PendingOperation != "" {
		return unknown
	}
	if j.ScheduleKind == "at" || desiredKind == "at" {
		return missingJob
	}
	return missingRecurringJob
}

func (s *session) syncJob(i int, d oce.AutomationDefinition) error {
	st := s.status
	j := &st.Automations[i]
	job, err := s.remote.GetAutomation(s.ctx, st.RemoteNamespaceID, st.RemoteID, j.JobID)
	if errors.Is(err, oce.ErrNotFound) {
		return missingOwnedJob(j, d.Schedule.Kind)
	}
	if err != nil {
		return err
	}
	if !job.Editable {
		return unsupportedJob
	}
	j.ConfigRevision = job.ConfigRevision
	if job.Matches(d) {
		j.PendingOperation, j.ScheduleKind, j.DesiredHash = "", job.Schedule.Kind, jobHash(d)
		return nil
	}
	if job.Name != d.Name {
		if err := s.checkJobName(d.Name); err != nil {
			return err
		}
	}
	if d.Enabled && (job.Schedule.Kind == "at" || d.Schedule.Kind == "at" || j.ScheduleKind == "at") {
		if err := s.checkOneTime(job, d); err != nil {
			return err
		}
	}
	j.PendingOperation, j.DesiredHash = "Update", jobHash(d)
	if err := s.checkpoint(); err != nil {
		return err
	}
	// A lost response is recovered by comparing the next GET. If still
	// different, CAS prevents two updates against the same revision.
	updated, err := s.remote.UpdateAutomation(s.ctx, st.RemoteNamespaceID, st.RemoteID, job.ID, job.ConfigRevision, d)
	if uncertainAdmission(err) {
		return unknown
	}
	j = &st.Automations[i]
	j.PendingOperation = ""
	if err != nil {
		return err
	}
	j.ConfigRevision, j.ScheduleKind = updated.ConfigRevision, updated.Schedule.Kind
	return observing
}

func elapsed(schedule oce.AutomationSchedule) bool {
	if schedule.Kind != "at" {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, schedule.At)
	return err != nil || !at.After(time.Now())
}
func (s *session) checkOneTime(job *oce.AutomationJob, d oce.AutomationDefinition) error {
	if elapsed(job.Schedule) || elapsed(d.Schedule) {
		return finishedJob
	}
	st := s.status
	runs, err := s.remote.ListAutomationRuns(s.ctx, st.RemoteNamespaceID, st.RemoteID, job.ID)
	if err != nil {
		return err
	}
	if len(runs) > 0 {
		return finishedJob
	}
	return nil
}

func (s *session) clearDeletionKey() {
	st := s.status
	st.DeletionSecretUID, st.DeletionSecretResourceVersion, st.DeletionSecretKey = "", "", ""
}

func (s *session) removeJob(i int, restored bool) error {
	st := s.status
	j := &st.Automations[i]
	if j.PendingOperation == "Delete" || j.PendingOperation == "AwaitDelete" {
		if err := s.pinDeletionKey(); err != nil {
			return err
		}
	}
	job, err := s.remote.GetAutomation(s.ctx, st.RemoteNamespaceID, st.RemoteID, j.JobID)
	if errors.Is(err, oce.ErrNotFound) {
		// A hidden job, or a timed-out DELETE with no receipt, is not proof of absence.
		if j.PendingOperation == "AwaitDelete" {
			s.clearDeletionKey()
			if restored && j.ScheduleKind == "at" {
				// Deletion is confirmed. Retain the identity to prevent
				// replaying this one-time job after its name was restored.
				j.PendingOperation = ""
				return missingJob
			}
			st.Automations = slices.Delete(st.Automations, i, i+1)
			return observing
		}
		return missingOwnedJob(j, "")
	}
	if err != nil {
		return err
	}
	if j.PendingOperation == "AwaitDelete" {
		return observing
	}
	if restored {
		return unknown
	}
	if !job.Editable {
		return unsupportedJob
	}
	if err := s.pinDeletionKey(); err != nil {
		return err
	}
	j.PendingOperation, j.ConfigRevision = "Delete", job.ConfigRevision
	if err := s.checkpoint(); err != nil {
		return err
	}
	err = s.remote.DeleteAutomation(s.ctx, st.RemoteNamespaceID, st.RemoteID, job.ID, job.ConfigRevision)
	if uncertainAdmission(err) {
		return unknown
	}
	j = &st.Automations[i]
	if err != nil {
		s.clearDeletionKey()
		j.PendingOperation = ""
		return err
	}
	j.PendingOperation = "AwaitDelete"
	return observing
}
