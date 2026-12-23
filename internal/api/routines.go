package api

import "time"

type SessionState string

const (
	SessionStopped    SessionState = "stopped"
	SessionStarting   SessionState = "starting"
	SessionIdle       SessionState = "idle"
	SessionBusy       SessionState = "busy"
	SessionNeedsInput SessionState = "needs_input"
	SessionFailed     SessionState = "failed"
)

type Origin struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

const SourceHeader = "X-Ent-Source"

type MessageMode string

const (
	DeliverQueue     MessageMode = "queue"
	DeliverInterrupt MessageMode = "interrupt"
)

type MessageStatus string

const (
	MessagePending    MessageStatus = "pending"
	MessageDelivering MessageStatus = "delivering"
	MessageDelivered  MessageStatus = "delivered"
	MessageAnswered   MessageStatus = "answered"
	MessageCancelled  MessageStatus = "cancelled"
	MessageExpired    MessageStatus = "expired"
	MessageFailed     MessageStatus = "failed"
)

type MessageKind string

const (
	KindPerson  MessageKind = "person"
	KindRoutine MessageKind = "routine"
	KindAPI     MessageKind = "api"
	KindSlack   MessageKind = "slack"
)

type Message struct {
	ID          string        `json:"id"`
	SessionKey  string        `json:"sessionKey"`
	SandboxID   string        `json:"sandboxId"`
	ClaudeID    string        `json:"claudeId"`
	Seq         int64         `json:"seq"`
	Source      string        `json:"source"`
	Kind        MessageKind   `json:"kind"`
	Author      string        `json:"author"`
	Text        string        `json:"text"`
	Mode        MessageMode   `json:"mode"`
	RunID       string        `json:"runId,omitempty"`
	RoutineID   string        `json:"routineId,omitempty"`
	RoutineName string        `json:"routineName,omitempty"`
	Reminder    bool          `json:"reminder,omitempty"`
	Status      MessageStatus `json:"status"`
	Route       string        `json:"route,omitempty"`
	StateDetail string        `json:"stateDetail,omitempty"`
	Error       string        `json:"error,omitempty"`
	Reply       string        `json:"reply,omitempty"`
	PromptID    string        `json:"promptId,omitempty"`
	IdemKey     string        `json:"idempotencyKey,omitempty"`
	Priority    int           `json:"priority,omitempty"`
	ExpiresAt   *time.Time    `json:"expiresAt,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	DeliveredAt *time.Time    `json:"deliveredAt,omitempty"`
	AnsweredAt  *time.Time    `json:"answeredAt,omitempty"`
}

type SendMessage struct {
	Text           string      `json:"text"`
	Mode           MessageMode `json:"mode,omitempty"`
	IdempotencyKey string      `json:"idempotencyKey,omitempty"`
	Wait           bool        `json:"wait,omitempty"`
	TimeoutSeconds int         `json:"timeoutSeconds,omitempty"`
	At             string      `json:"at,omitempty"`
	Timezone       string      `json:"timezone,omitempty"`
}

type SendResult struct {
	Message *Message `json:"message,omitempty"`
	Routine *Routine `json:"routine,omitempty"`
}

type RoutineAction string

const (
	ActionMessage RoutineAction = "message"
	ActionStart   RoutineAction = "start"
)

type Place struct {
	Kind     string `json:"kind"`
	Sandbox  string `json:"sandbox,omitempty"`
	Template string `json:"template,omitempty"`
	Size     string `json:"size,omitempty"`
	Cleanup  string `json:"cleanup,omitempty"`
}

type SessionOpts struct {
	Cwd            string `json:"cwd,omitempty"`
	Model          string `json:"model,omitempty"`
	SubagentModel  string `json:"subagentModel,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
}

type Policy struct {
	Overlap       string `json:"overlap"`
	Catchup       string `json:"catchup"`
	CatchupWindow string `json:"catchupWindow,omitempty"`
	MaxRunsPerDay int    `json:"maxRunsPerDay"`
	Timeout       string `json:"timeout"`
	PauseAfter    int    `json:"pauseAfterFailures"`
	DeliverWithin string `json:"deliverWithin,omitempty"`
	Notify        string `json:"notify,omitempty"`
	Tries         int    `json:"tries,omitempty"`
	RetryAfter    string `json:"retryAfter,omitempty"`
}

type TriggerKind string

const (
	TriggerOnce     TriggerKind = "once"
	TriggerCron     TriggerKind = "cron"
	TriggerInterval TriggerKind = "interval"
	TriggerWebhook  TriggerKind = "webhook"
	TriggerGitHub   TriggerKind = "github"
)

const (
	GitHubPush        = "push"
	GitHubPullRequest = "pull_request"
	GitHubTag         = "tag"
)

type RoutineTrigger struct {
	ID         string      `json:"id"`
	Kind       TriggerKind `json:"kind"`
	At         *time.Time  `json:"at,omitempty"`
	Cron       string      `json:"cron,omitempty"`
	Every      string      `json:"every,omitempty"`
	URL        string      `json:"url,omitempty"`
	Signed     bool        `json:"signed,omitempty"`
	Secret     string      `json:"secret,omitempty"`
	Repo       string      `json:"repo,omitempty"`
	Events     []string    `json:"events,omitempty"`
	Branch     string      `json:"branch,omitempty"`
	Describe   string      `json:"describe,omitempty"`
	NextFireAt *time.Time  `json:"nextFireAt,omitempty"`
	LastFireAt *time.Time  `json:"lastFireAt,omitempty"`
	Enabled    bool        `json:"enabled"`
}

type RoutineStatus string

const (
	RoutineActive    RoutineStatus = "active"
	RoutineSuggested RoutineStatus = "suggested"
	RoutinePaused    RoutineStatus = "paused"
	RoutineDone      RoutineStatus = "done"
	RoutineExpired   RoutineStatus = "expired"
)

type SessionRef struct {
	Key         string `json:"key"`
	SandboxID   string `json:"sandboxId"`
	SandboxName string `json:"sandboxName"`
	ClaudeID    string `json:"claudeId"`
	Title       string `json:"title,omitempty"`
}

type Routine struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Title        string           `json:"title,omitempty"`
	Reminder     bool             `json:"reminder,omitempty"`
	Prompt       string           `json:"prompt"`
	Status       RoutineStatus    `json:"status"`
	StatusReason string           `json:"statusReason,omitempty"`
	Action       RoutineAction    `json:"action"`
	Session      *SessionRef      `json:"session,omitempty"`
	Place        *Place           `json:"place,omitempty"`
	PlaceName    string           `json:"placeName,omitempty"`
	SessionOpts  SessionOpts      `json:"sessionOpts"`
	Consult      bool             `json:"consult"`
	Policy       Policy           `json:"policy"`
	Timezone     string           `json:"timezone"`
	Triggers     []RoutineTrigger `json:"triggers"`
	Describe     string           `json:"describe,omitempty"`
	Target       string           `json:"target,omitempty"`
	CreatedBy    string           `json:"createdBy"`
	CreatedIn    *SessionRef      `json:"createdIn,omitempty"`
	ExpiresAt    *time.Time       `json:"expiresAt,omitempty"`
	NextFireAt   *time.Time       `json:"nextFireAt,omitempty"`
	LastRun      *Run             `json:"lastRun,omitempty"`
	RunsToday    int              `json:"runsToday"`
	Version      int              `json:"version"`
	Owner        string           `json:"owner,omitempty"`
	CreatedAt    time.Time        `json:"createdAt"`
	UpdatedAt    time.Time        `json:"updatedAt"`
}

type RoutineTriggerInput struct {
	ID     string      `json:"id,omitempty"`
	Kind   TriggerKind `json:"kind"`
	At     string      `json:"at,omitempty"`
	Cron   string      `json:"cron,omitempty"`
	Every  string      `json:"every,omitempty"`
	Secret *string     `json:"secret,omitempty"`
	Repo   string      `json:"repo,omitempty"`
	Events []string    `json:"events,omitempty"`
	Branch string      `json:"branch,omitempty"`
}

type WebhookSigningRequest struct {
	Secret string `json:"secret,omitempty"`
}

const GenerateWebhookSecret = "random"

type RoutineInput struct {
	Name        *string               `json:"name,omitempty"`
	Title       *string               `json:"title,omitempty"`
	Prompt      *string               `json:"prompt,omitempty"`
	Action      RoutineAction         `json:"action,omitempty"`
	Session     *SessionRef           `json:"session,omitempty"`
	Place       *Place                `json:"place,omitempty"`
	SessionOpts *SessionOpts          `json:"sessionOpts,omitempty"`
	Consult     *bool                 `json:"consult,omitempty"`
	Policy      *Policy               `json:"policy,omitempty"`
	Timezone    *string               `json:"timezone,omitempty"`
	Triggers    []RoutineTriggerInput `json:"triggers,omitempty"`
	Status      *RoutineStatus        `json:"status,omitempty"`
	ExpiresAt   *string               `json:"expiresAt,omitempty"`
}

type RunStatus string

const (
	RunQueued     RunStatus = "queued"
	RunStarting   RunStatus = "starting"
	RunDelivering RunStatus = "delivering"
	RunRunning    RunStatus = "running"
	RunSucceeded  RunStatus = "succeeded"
	RunFailed     RunStatus = "failed"
	RunSkipped    RunStatus = "skipped"
	RunMissed     RunStatus = "missed"
	RunCancelled  RunStatus = "cancelled"
	RunExpired    RunStatus = "expired"
)

type Run struct {
	ID           string      `json:"id"`
	RoutineID    string      `json:"routineId"`
	RoutineName  string      `json:"routineName,omitempty"`
	TriggerID    string      `json:"triggerId"`
	TriggerKind  TriggerKind `json:"triggerKind,omitempty"`
	Manual       bool        `json:"manual,omitempty"`
	ScheduledFor *time.Time  `json:"scheduledFor,omitempty"`
	Status       RunStatus   `json:"status"`
	Reason       string      `json:"reason,omitempty"`
	Outcome      string      `json:"outcome,omitempty"`
	Summary      string      `json:"summary,omitempty"`
	Prompt       string      `json:"prompt,omitempty"`
	Event        string      `json:"event,omitempty"`
	SandboxID    string      `json:"sandboxId,omitempty"`
	SandboxName  string      `json:"sandboxName,omitempty"`
	Session      *SessionRef `json:"session,omitempty"`
	MessageID    string      `json:"messageId,omitempty"`
	StateDetail  string      `json:"stateDetail,omitempty"`
	URL          string      `json:"url,omitempty"`
	Attempt      int         `json:"attempt"`
	Tries        int         `json:"tries"`
	FirstRunID   string      `json:"firstRunId,omitempty"`
	PrevRunID    string      `json:"prevRunId,omitempty"`
	NextRunID    string      `json:"nextRunId,omitempty"`
	RetryAt      *time.Time  `json:"retryAt,omitempty"`
	CreatedAt    time.Time   `json:"createdAt"`
	StartedAt    *time.Time  `json:"startedAt,omitempty"`
	FinishedAt   *time.Time  `json:"finishedAt,omitempty"`
}

type RunReport struct {
	ClaudeID string `json:"claudeId,omitempty"`
	PID      int    `json:"pid,omitempty"`
	Outcome  string `json:"outcome"`
	Summary  string `json:"summary"`
}

type HookWebhookResponse struct {
	Runs []Run `json:"runs"`
}

type RoutinesHealth struct {
	Running          bool       `json:"running"`
	LastTick         *time.Time `json:"lastTick,omitempty"`
	LagSeconds       float64    `json:"lagSeconds"`
	JobsReady        int        `json:"jobsReady"`
	OldestJobAge     float64    `json:"oldestJobAgeSeconds"`
	AutomationPaused bool       `json:"automationPaused"`
	RunsToday        int        `json:"runsToday"`
	Stuck            []string   `json:"stuck,omitempty"`
}

type HookEvent struct {
	Event                string `json:"hook_event_name"`
	SessionID            string `json:"session_id"`
	PromptID             string `json:"prompt_id,omitempty"`
	Prompt               string `json:"prompt,omitempty"`
	LastAssistantMessage string `json:"last_assistant_message,omitempty"`
	TranscriptPath       string `json:"transcript_path,omitempty"`
	Cwd                  string `json:"cwd,omitempty"`
	PermissionMode       string `json:"permission_mode,omitempty"`
	StopHookActive       bool   `json:"stop_hook_active,omitempty"`
	BackgroundTasks      any    `json:"background_tasks,omitempty"`
	SessionCrons         any    `json:"session_crons,omitempty"`
	Message              string `json:"message,omitempty"`
	NotificationType     string `json:"notification_type,omitempty"`
	ClaudePID            int    `json:"ent_claude_pid,omitempty"`
}

type ToolCaller struct {
	ClaudeID  string `json:"claudeId"`
	PID       int    `json:"pid"`
	ToolUseID string `json:"toolUseId,omitempty"`
}

type ScheduleRequest struct {
	Caller        ToolCaller `json:"caller"`
	Prompt        string     `json:"prompt"`
	At            string     `json:"at"`
	Timezone      string     `json:"timezone,omitempty"`
	DeliverWithin string     `json:"deliverWithin,omitempty"`
	Consult       bool       `json:"consult,omitempty"`
	Name          string     `json:"name,omitempty"`
}

type SuggestRoutineRequest struct {
	Caller    ToolCaller          `json:"caller"`
	Name      string              `json:"name"`
	Prompt    string              `json:"prompt"`
	Cron      string              `json:"cron,omitempty"`
	Every     string              `json:"every,omitempty"`
	Webhook   bool                `json:"webhook,omitempty"`
	GitHub    *GitHubTriggerInput `json:"github,omitempty"`
	Place     string              `json:"place"`
	Timezone  string              `json:"timezone,omitempty"`
	Expires   string              `json:"expires,omitempty"`
	Consult   bool                `json:"consult,omitempty"`
	Confirmed bool                `json:"confirmed,omitempty"`
}

type GitHubTriggerInput struct {
	Repo   string   `json:"repo"`
	Events []string `json:"events,omitempty"`
	Branch string   `json:"branch,omitempty"`
}

type RoutineToolResult struct {
	Routine Routine `json:"routine"`
	Text    string  `json:"text"`
}

type DeliverRequest struct {
	ClaudeID  string    `json:"claudeId"`
	MessageID string    `json:"messageId"`
	Text      string    `json:"text"`
	Kind      string    `json:"kind"`
	Sender    string    `json:"sender,omitempty"`
	Routine   string    `json:"routine,omitempty"`
	Since     time.Time `json:"since"`
	Interrupt bool      `json:"interrupt,omitempty"`
	TurnOpen  bool      `json:"turnOpen,omitempty"`
}

type DeliverOutcome string

const (
	DeliverDelivered  DeliverOutcome = "delivered"
	DeliverAbsorbed   DeliverOutcome = "absorbed"
	DeliverWait       DeliverOutcome = "wait"
	DeliverNotRunning DeliverOutcome = "not_running"
	DeliverUnseen     DeliverOutcome = "unseen"
)

type DeliverResult struct {
	Result   DeliverOutcome `json:"result"`
	Route    string         `json:"route,omitempty"`
	PromptID string         `json:"promptId,omitempty"`
	Reason   string         `json:"reason,omitempty"`
	PID      int            `json:"pid,omitempty"`
}
