package extend

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Extension interface {
	Name() string
	Attach(Host) error
}

type Host interface {
	BaseURL() string
	Logger() *slog.Logger
	CurrentUser(r *http.Request) (User, bool)
	User(ctx context.Context, id string) (User, error)
	Running(ctx context.Context, userID string) (Running, error)
	StopUserSandboxes(ctx context.Context, userID string) ([]string, error)
	UsageSegments(ctx context.Context, after int64, limit int) ([]UsageSegment, error)
}

type ReasonedStopHost interface {
	Host
	StopUserSandboxesBecause(ctx context.Context, userID, reason string) ([]string, error)
}

type ToolHost interface {
	Host
	EnsureExternalUser(ctx context.Context, ext ExternalUser) (User, error)
	RegisterTools(ctx context.Context, server *mcp.Server, userID string) error
}

type ExternalUser struct {
	Provider string
	Ref      string
	Name     string
}

type StartChecker interface {
	CheckStart(ctx context.Context, start Start) error
}

type RouteProvider interface {
	Routes() []Route
}

type SettingsLinker interface {
	SettingsLinks(ctx context.Context, user User) []Link
}

type AdminUserPaneler interface {
	AdminUserPanel(ctx context.Context, userID string) Panel
}

type SignInNoter interface {
	SignInNote() SignInNote
}

type SignInNote struct {
	Text  string
	Links []Link
}

type SizePricer interface {
	SizePrices() map[string]string
}

type UsageReader interface {
	ReadsUsage()
}

type Action string

const (
	ActionCreate Action = "create"
	ActionStart  Action = "start"
	ActionFork   Action = "fork"
)

type User struct {
	ID        string
	Login     string
	Name      string
	Admin     bool
	CreatedAt time.Time
}

type Sandbox struct {
	ID       string
	Name     string
	Size     string
	CPUs     int
	MemoryMB int
	DiskGB   int
}

type Running struct {
	Count    int
	CPUs     int
	MemoryMB int
}

type Start struct {
	Action  Action
	User    User
	Sandbox Sandbox
	Running Running
}

type Refusal struct {
	Message string
	Link    Link
}

func (r *Refusal) Error() string {
	return r.Message
}

type Link struct {
	Label       string
	Href        string
	Description string
}

type Row struct {
	Label string
	Value string
}

type Panel struct {
	Title string
	Rows  []Row
	Link  Link
	Error string
}

type Auth int

const (
	AuthSelf Auth = iota
	AuthUser
	AuthAdmin
)

type Route struct {
	Pattern string
	Auth    Auth
	Handler http.HandlerFunc
}

type UsageSegment struct {
	ID        int64     `json:"id"`
	UserID    string    `json:"user_id"`
	SandboxID string    `json:"sandbox_id"`
	Size      string    `json:"size"`
	CPUs      int       `json:"cpus"`
	MemoryMB  int       `json:"memory_mb"`
	DiskGB    int       `json:"disk_gb"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
}
