package api

import "time"

type ScheduleKind string

const (
	ScheduleClaude  ScheduleKind = "claude"
	ScheduleCrontab ScheduleKind = "crontab"
	ScheduleTimer   ScheduleKind = "timer"
)

type ScheduleState string

const (
	ScheduleActive   ScheduleState = "active"
	ScheduleOrphaned ScheduleState = "orphaned"
	ScheduleInactive ScheduleState = "inactive"
)

type Schedule struct {
	ID           string        `json:"id"`
	Kind         ScheduleKind  `json:"kind"`
	SandboxID    string        `json:"sandboxId"`
	SandboxName  string        `json:"sandboxName"`
	Expression   string        `json:"expression"`
	Summary      string        `json:"summary,omitempty"`
	Name         string        `json:"name,omitempty"`
	Command      string        `json:"command"`
	Owner        string        `json:"owner,omitempty"`
	Source       string        `json:"source,omitempty"`
	SessionID    string        `json:"sessionId,omitempty"`
	SessionTitle string        `json:"sessionTitle,omitempty"`
	Recurring    bool          `json:"recurring"`
	State        ScheduleState `json:"state"`
	StateReason  string        `json:"stateReason,omitempty"`
	Timezone     string        `json:"timezone,omitempty"`
	CreatedAt    *time.Time    `json:"createdAt,omitempty"`
	ExpiresAt    *time.Time    `json:"expiresAt,omitempty"`
	LastRunAt    *time.Time    `json:"lastRunAt,omitempty"`
	NextRunAt    *time.Time    `json:"nextRunAt,omitempty"`
	Upcoming     []time.Time   `json:"upcoming"`
	MoreUpcoming bool          `json:"moreUpcoming,omitempty"`
}
