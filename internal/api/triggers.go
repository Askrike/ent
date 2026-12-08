package api

import "time"

const (
	TriggerSourceWebhook = "webhook"

	TriggerTargetFork    = "fork"
	TriggerTargetSandbox = "sandbox"

	TriggerCleanupStop   = "stop"
	TriggerCleanupDelete = "delete"
	TriggerCleanupKeep   = "keep"

	TriggerConcurrencySkip     = "skip"
	TriggerConcurrencyParallel = "parallel"
)

type TriggerRunStatus string

const (
	TriggerRunQueued   TriggerRunStatus = "queued"
	TriggerRunStarting TriggerRunStatus = "starting"
	TriggerRunRunning  TriggerRunStatus = "running"
	TriggerRunFinished TriggerRunStatus = "finished"
	TriggerRunFailed   TriggerRunStatus = "failed"
	TriggerRunSkipped  TriggerRunStatus = "skipped"
)

func (s TriggerRunStatus) Done() bool {
	return s == TriggerRunFinished || s == TriggerRunFailed || s == TriggerRunSkipped
}

type TriggerOutcome string

const (
	TriggerOutcomePass    TriggerOutcome = "pass"
	TriggerOutcomeFail    TriggerOutcome = "fail"
	TriggerOutcomeUnknown TriggerOutcome = "unknown"
)

type Trigger struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Source      string      `json:"source"`
	Target      string      `json:"target"`
	SandboxID   string      `json:"sandboxId"`
	SandboxName string      `json:"sandboxName"`
	Prompt      string      `json:"prompt"`
	Cwd         string      `json:"cwd,omitempty"`
	Model       string      `json:"model,omitempty"`
	Cleanup     string      `json:"cleanup"`
	Concurrency string      `json:"concurrency"`
	Enabled     bool        `json:"enabled"`
	UserID      string      `json:"userId"`
	Owner       string      `json:"owner,omitempty"`
	CreatedAt   time.Time   `json:"createdAt"`
	LastRunAt   *time.Time  `json:"lastRunAt,omitempty"`
	LastRun     *TriggerRun `json:"lastRun,omitempty"`
	URL         string      `json:"url,omitempty"`
}

type CreateTriggerRequest struct {
	Name        string `json:"name"`
	Target      string `json:"target"`
	Sandbox     string `json:"sandbox"`
	Prompt      string `json:"prompt"`
	Cwd         string `json:"cwd,omitempty"`
	Model       string `json:"model,omitempty"`
	Cleanup     string `json:"cleanup,omitempty"`
	Concurrency string `json:"concurrency,omitempty"`
}

type UpdateTriggerRequest struct {
	Name        *string `json:"name,omitempty"`
	Prompt      *string `json:"prompt,omitempty"`
	Cwd         *string `json:"cwd,omitempty"`
	Model       *string `json:"model,omitempty"`
	Cleanup     *string `json:"cleanup,omitempty"`
	Concurrency *string `json:"concurrency,omitempty"`
	Enabled     *bool   `json:"enabled,omitempty"`
}

type TriggerRun struct {
	ID          string           `json:"id"`
	TriggerID   string           `json:"triggerId"`
	TriggerName string           `json:"triggerName,omitempty"`
	SandboxID   string           `json:"sandboxId,omitempty"`
	SandboxName string           `json:"sandboxName,omitempty"`
	SessionID   string           `json:"sessionId,omitempty"`
	SessionURL  string           `json:"sessionUrl,omitempty"`
	Status      TriggerRunStatus `json:"status"`
	Outcome     TriggerOutcome   `json:"outcome"`
	Summary     string           `json:"summary,omitempty"`
	Error       string           `json:"error,omitempty"`
	Event       string           `json:"event,omitempty"`
	CreatedAt   time.Time        `json:"createdAt"`
	FinishedAt  *time.Time       `json:"finishedAt,omitempty"`
}

type TriggerFired struct {
	Run       string `json:"run,omitempty"`
	StatusURL string `json:"statusUrl,omitempty"`
	Skipped   bool   `json:"skipped,omitempty"`
}

type TriggerReport struct {
	Run     string         `json:"run,omitempty"`
	Outcome TriggerOutcome `json:"outcome"`
	Summary string         `json:"summary"`
}
