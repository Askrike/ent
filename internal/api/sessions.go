package api

import "time"

type ClaudeSession struct {
	ID              string    `json:"id"`
	SandboxID       string    `json:"sandboxId"`
	SandboxName     string    `json:"sandboxName"`
	Engine          string    `json:"engine,omitempty"`
	Title           string    `json:"title"`
	ParentID        string    `json:"parentId,omitempty"`
	ParentSandboxID string    `json:"parentSandboxId,omitempty"`
	Cwd             string    `json:"cwd,omitempty"`
	FirstPrompt     string    `json:"firstPrompt,omitempty"`
	LastPrompt      string    `json:"lastPrompt,omitempty"`
	LastMessage     string    `json:"lastMessage,omitempty"`
	Model           string    `json:"model,omitempty"`
	SubagentModel   string    `json:"subagentModel,omitempty"`
	StartedAt       time.Time `json:"startedAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
	Running         bool      `json:"running"`
	Working         bool      `json:"working"`
	Waiting         bool      `json:"waiting,omitempty"`
	WaitingFor      string    `json:"waitingFor,omitempty"`
	SignIn          string    `json:"signIn,omitempty"`
	Secret          string    `json:"secret,omitempty"`
	Tmux            string    `json:"tmux,omitempty"`
	Starting        bool      `json:"starting,omitempty"`
	Archived        bool      `json:"archived,omitempty"`
	Attached        bool      `json:"attached,omitempty"`
	LastReplyAt     time.Time `json:"lastReplyAt,omitzero"`
	Unread          bool      `json:"unread,omitempty"`
	OpenedAt        time.Time `json:"openedAt,omitzero"`
	Size            int64     `json:"size"`
	Key             string    `json:"key,omitempty"`
	Origin          *Origin   `json:"origin,omitempty"`
	Guest           *GuestRun `json:"guest,omitempty"`
	Pending         int       `json:"pending,omitempty"`
	Paused          bool      `json:"paused,omitempty"`
	Channel         bool      `json:"channel,omitempty"`
}

type SessionEventKind string

const (
	SessionUser       SessionEventKind = "user"
	SessionAssistant  SessionEventKind = "assistant"
	SessionToolUse    SessionEventKind = "tool_use"
	SessionToolResult SessionEventKind = "tool_result"
	SessionNotice     SessionEventKind = "notice"
	SessionQueued     SessionEventKind = "queued"
	SessionDequeued   SessionEventKind = "dequeued"
	SessionUnqueued   SessionEventKind = "unqueued"
	SessionRewound    SessionEventKind = "rewound"
	SessionTurnEnded  SessionEventKind = "turn_end"
)

type SessionImage struct {
	MediaType string `json:"mediaType"`
	Data      string `json:"data,omitempty"`
	Ref       string `json:"ref"`
	Size      int    `json:"size"`
	Preview   bool   `json:"preview,omitempty"`
}

type SessionEvent struct {
	ID        string           `json:"id"`
	Time      time.Time        `json:"time"`
	Kind      SessionEventKind `json:"kind"`
	Text      string           `json:"text,omitempty"`
	Tool      string           `json:"tool,omitempty"`
	Input     string           `json:"input,omitempty"`
	ToolUseID string           `json:"toolUseId,omitempty"`
	IsError   bool             `json:"isError,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
	Images    []SessionImage   `json:"images,omitempty"`
	Removed   []string         `json:"removed,omitempty"`
	From      *MessageFrom     `json:"from,omitempty"`
	PromptID  string           `json:"promptId,omitempty"`
	Reason    string           `json:"reason,omitempty"`
	Command   bool             `json:"command,omitempty"`
}

type MessageFrom struct {
	Kind      string `json:"kind"`
	Sender    string `json:"sender,omitempty"`
	Routine   string `json:"routine,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	PeerPID   int    `json:"-"`
}

type SessionRead struct {
	Through time.Time `json:"through,omitzero"`
	Opened  bool      `json:"opened,omitempty"`
}

type SessionInput struct {
	Text   string          `json:"text"`
	Expect *PromptOnScreen `json:"expect,omitempty"`
}

type SessionKeys struct {
	Keys   []string        `json:"keys"`
	Expect *PromptOnScreen `json:"expect,omitempty"`
}

type PromptOnScreen struct {
	Title    string   `json:"title"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

type SessionPromptOption struct {
	Key      string   `json:"key,omitempty"`
	Label    string   `json:"label"`
	Keys     []string `json:"keys,omitempty"`
	Selected bool     `json:"selected,omitempty"`
	Detail   string   `json:"detail,omitempty"`
}

type SessionPrompt struct {
	Title    string                `json:"title,omitempty"`
	Body     []string              `json:"body,omitempty"`
	Question string                `json:"question,omitempty"`
	ClosesIn int                   `json:"closesIn,omitempty"`
	Options  []SessionPromptOption `json:"options"`
	Input    bool                  `json:"input,omitempty"`
	Links    []string              `json:"links,omitempty"`
	Screen   []string              `json:"screen,omitempty"`
	Draft    string                `json:"draft,omitempty"`
	Problem  string                `json:"problem,omitempty"`
	Plan     string                `json:"plan,omitempty"`
}

type NewSession struct {
	Prompt         string     `json:"prompt"`
	Cwd            string     `json:"cwd,omitempty"`
	Model          string     `json:"model,omitempty"`
	SubagentModel  string     `json:"subagentModel,omitempty"`
	Parent         *ParentRef `json:"parent,omitempty"`
	Wait           bool       `json:"wait,omitempty"`
	TimeoutSeconds int        `json:"timeoutSeconds,omitempty"`
	Engine         string     `json:"engine,omitempty"`
	Claude         string     `json:"claude,omitempty"`
}

type GuestRun struct {
	Label string `json:"label"`
	Title string `json:"title"`
}

const (
	ClaudeMine  = "mine"
	ClaudeOwner = "owner"
)

type SessionEngine struct {
	Engine string `json:"engine"`
}

type ParentRef struct {
	SandboxID string `json:"sandboxId"`
	SessionID string `json:"sessionId"`
}

type SessionModel struct {
	Model string `json:"model"`
}

type SessionModelChange struct {
	Model   string `json:"model"`
	Confirm bool   `json:"confirm,omitempty"`
}

type SessionModelSettings struct {
	Model         string  `json:"model"`
	SubagentModel *string `json:"subagentModel,omitempty"`
}

type SessionFolders struct {
	Home    string   `json:"home"`
	Folders []string `json:"folders"`
}

type PushSubscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type SlashCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
}

type SessionShareAccess string

const (
	ShareMembers SessionShareAccess = "members"
	SharePublic  SessionShareAccess = "public"
)

type SessionShare struct {
	ID        string             `json:"id"`
	URL       string             `json:"url"`
	Access    SessionShareAccess `json:"access"`
	CreatedAt time.Time          `json:"createdAt"`
}

type ShareSessionRequest struct {
	Access SessionShareAccess `json:"access"`
}

type SharedSession struct {
	Access      SessionShareAccess `json:"access"`
	SharedBy    string             `json:"sharedBy,omitempty"`
	SandboxName string             `json:"sandboxName"`
	Available   bool               `json:"available"`
	Session     *ClaudeSession     `json:"session,omitempty"`
}

type Upload struct {
	Path string `json:"path"`
	Size int    `json:"size"`
}

type AISearchSettings struct {
	Enabled bool `json:"enabled"`
}

type SessionSearchRequest struct {
	Query string `json:"query"`
}

type SessionSearchMatch struct {
	SandboxID string `json:"sandboxId"`
	ID        string `json:"id"`
}

type SessionSearchResult struct {
	Enabled bool                 `json:"enabled"`
	Matches []SessionSearchMatch `json:"matches"`
	Error   string               `json:"error,omitempty"`
}
