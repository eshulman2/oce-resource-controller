package v1alpha1

// AutomationSchedule selects a timestamp, a fixed interval, or a cron expression.
// +kubebuilder:validation:XValidation:rule="(self.kind == 'at') == has(self.at) && (self.kind == 'every') == has(self.everyMs) && (self.kind == 'cron') == has(self.expr) && (!has(self.tz) || self.kind == 'cron')",message="provide only at, everyMs, or expr with optional tz for the selected schedule"
type AutomationSchedule struct {
	// +kubebuilder:validation:Enum=at;every;cron
	Kind string `json:"kind"`
	// +kubebuilder:validation:Format=date-time
	// +kubebuilder:validation:MaxLength=64
	At string `json:"at,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=9007199254740991
	EveryMs int64 `json:"everyMs,omitempty"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	Expr string `json:"expr,omitempty"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	TZ string `json:"tz,omitempty"`
}

// Automation declares one native cron job on a running agent.
type Automation struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=200
	Name string `json:"name"`
	// AdoptID selects a specific existing job. Matching names alone do not establish ownership.
	// +kubebuilder:validation:MaxLength=200
	// +kubebuilder:validation:Pattern=`^[^/\\%\x00-\x1f\x7f]+$`
	// +kubebuilder:validation:XValidation:rule="self != '.' && self != '..'",message="job ID must be a safe path segment"
	AdoptID  string             `json:"adoptID,omitempty"`
	Enabled  bool               `json:"enabled"`
	Schedule AutomationSchedule `json:"schedule"`
	// Prompt is visible to readers of this resource. Keep credentials out of it.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=16384
	Prompt string `json:"prompt"`
}

// AutomationStatus binds a local name to an owned job and records outstanding writes.
type AutomationStatus struct {
	Name             string `json:"name"`
	JobID            string `json:"jobID,omitempty"`
	ConfigRevision   string `json:"configRevision,omitempty"`
	ScheduleKind     string `json:"scheduleKind,omitempty"`
	PendingOperation string `json:"pendingOperation,omitempty"`
	DesiredHash      string `json:"desiredHash,omitempty"`
}
