package api

import "time"

type UserStatus string

const (
	UserActive    UserStatus = "active"
	UserInvited   UserStatus = "invited"
	UserSuspended UserStatus = "suspended"
)

func StatusOf(u User) UserStatus {
	switch {
	case u.SuspendedAt != nil:
		return UserSuspended
	case u.LastLoginAt == nil:
		return UserInvited
	}
	return UserActive
}

type AdminUser struct {
	User
	Status          UserStatus `json:"status"`
	Running         int        `json:"running"`
	Sandboxes       int        `json:"sandboxes"`
	RunningHours30d float64    `json:"runningHours30d"`
	OpenFlags       int        `json:"openFlags"`
}

type AdminUserPage struct {
	Users       []AdminUser `json:"users"`
	Total       int         `json:"total"`
	Offset      int         `json:"offset"`
	Limit       int         `json:"limit"`
	InviteQuota Quota       `json:"inviteQuota"`
}

type DayCount struct {
	Day   string  `json:"day"`
	Value float64 `json:"value"`
}

type SignIn struct {
	At        time.Time `json:"at"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"userAgent"`
	Method    string    `json:"method"`
}

type AdminSandbox struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	State         SandboxState `json:"state"`
	Size          string       `json:"size"`
	CPUs          int          `json:"cpus"`
	MemoryMB      int          `json:"memoryMB"`
	DiskGB        int          `json:"diskGB"`
	NodeName      string       `json:"nodeName"`
	WorkerOffline bool         `json:"workerOffline,omitempty"`
	CreatedAt     time.Time    `json:"createdAt"`
	LastActiveAt  *time.Time   `json:"lastActiveAt,omitempty"`
	SentBytes24h  int64        `json:"sentBytes24h"`
	Template      bool         `json:"template,omitempty"`
}

type AdminUserDetail struct {
	AdminUser
	SandboxList []AdminSandbox `json:"sandboxList"`
	HoursByDay  []DayCount     `json:"hoursByDay"`
	SignIns     []SignIn       `json:"signIns"`
	Flags       []AbuseFlag    `json:"flags"`
	Panels      bool           `json:"panels"`
	Owner       bool           `json:"owner,omitempty"`
}

type SetAdminRequest struct {
	Admin bool `json:"admin"`
}

type SuspendRequest struct {
	Reason string `json:"reason"`
}

type AbuseFlag struct {
	ID          int64      `json:"id"`
	SandboxID   string     `json:"sandboxId"`
	SandboxName string     `json:"sandboxName"`
	SandboxGone bool       `json:"sandboxGone,omitempty"`
	State       string     `json:"state,omitempty"`
	UserID      string     `json:"userId"`
	Login       string     `json:"login"`
	Suspended   bool       `json:"suspended,omitempty"`
	Kind        string     `json:"kind"`
	Reason      string     `json:"reason"`
	FirstAt     time.Time  `json:"firstAt"`
	LastAt      time.Time  `json:"lastAt"`
	DismissedAt *time.Time `json:"dismissedAt,omitempty"`
}

const (
	FlagEgress           = "egress"
	FlagNewAccountEgress = "new_account_egress"
	FlagSustainedCPU     = "sustained_cpu"
	FlagCreationBurst    = "creation_burst"
)

type TopUser struct {
	ID        string  `json:"id"`
	Login     string  `json:"login"`
	AvatarURL string  `json:"avatarUrl,omitempty"`
	Hours     float64 `json:"hours"`
}

type AdminOverview struct {
	Signups         []DayCount    `json:"signups"`
	Users           int           `json:"users"`
	Active7d        int           `json:"active7d"`
	Active30d       int           `json:"active30d"`
	Suspended       int           `json:"suspended"`
	Running         int           `json:"running"`
	RunningCPUs     int           `json:"runningCPUs"`
	RunningMemoryMB int           `json:"runningMemoryMB"`
	CapacityCPUs    int           `json:"capacityCPUs"`
	CapacityMemMB   int           `json:"capacityMemoryMB"`
	Workers         int           `json:"workers"`
	WorkersOnline   int           `json:"workersOnline"`
	StartedToday    int           `json:"startedToday"`
	CreatedToday    int           `json:"createdToday"`
	TopUsers        []TopUser     `json:"topUsers"`
	Flags           []AbuseFlag   `json:"flags"`
	Thresholds      Thresholds    `json:"thresholds"`
	Signup          Signup        `json:"signup"`
	Database        Database      `json:"database"`
	Update          *ServerUpdate `json:"update,omitempty"`
}

type ServerUpdate struct {
	Source        string        `json:"source"`
	Repo          string        `json:"repo"`
	Channel       string        `json:"channel"`
	Current       string        `json:"current"`
	CurrentCommit string        `json:"currentCommit,omitempty"`
	Latest        string        `json:"latest,omitempty"`
	LatestCommit  string        `json:"latestCommit,omitempty"`
	Behind        int           `json:"behind,omitempty"`
	Available     bool          `json:"available"`
	CheckedAt     *time.Time    `json:"checkedAt,omitempty"`
	Error         string        `json:"error,omitempty"`
	Install       string        `json:"install"`
	Command       string        `json:"command,omitempty"`
	Installing    bool          `json:"installing,omitempty"`
	Workers       []WorkerBuild `json:"workers,omitempty"`
}

type WorkerBuild struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	Version  string `json:"version"`
	Commit   string `json:"commit,omitempty"`
	Outdated bool   `json:"outdated"`
	Updating bool   `json:"updating,omitempty"`
}

type Database struct {
	Engine    string             `json:"engine"`
	Location  string             `json:"location"`
	FromEnv   bool               `json:"fromEnv"`
	Migration *DatabaseMigration `json:"migration,omitempty"`
}

type DatabaseMigration struct {
	From     string  `json:"from"`
	To       string  `json:"to"`
	Tables   int     `json:"tables"`
	Rows     int64   `json:"rows"`
	Verified int     `json:"verified"`
	QueryMS  float64 `json:"queryMs"`
	Migrated bool    `json:"migrated"`
}

type Signup struct {
	Mode     string `json:"mode"`
	Limit    int    `json:"limit"`
	Accounts int    `json:"accounts"`
}

type Thresholds struct {
	EgressGBPerDay     float64 `json:"egressGBPerDay"`
	NewAccountEgressGB float64 `json:"newAccountEgressGB"`
	NewAccountDays     float64 `json:"newAccountDays"`
	CPUPercent         float64 `json:"cpuPercent"`
	CPUMinutes         float64 `json:"cpuMinutes"`
	SandboxesPerHour   int     `json:"sandboxesPerHour"`
}

type AuditEntry struct {
	ID          int64          `json:"id"`
	At          time.Time      `json:"at"`
	ActorID     string         `json:"actorId"`
	ActorLogin  string         `json:"actorLogin"`
	Action      string         `json:"action"`
	TargetKind  string         `json:"targetKind,omitempty"`
	TargetID    string         `json:"targetId,omitempty"`
	TargetLabel string         `json:"targetLabel,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

type AuditPage struct {
	Entries []AuditEntry `json:"entries"`
	Next    int64        `json:"next,omitempty"`
	Actions []string     `json:"actions"`
}

type AdminPanelRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type AdminPanel struct {
	Title string          `json:"title"`
	Rows  []AdminPanelRow `json:"rows"`
	Link  *Link           `json:"link,omitempty"`
	Error string          `json:"error,omitempty"`
}

type SandboxHostStats struct {
	SentBytes     uint64 `json:"sentBytes"`
	ReceivedBytes uint64 `json:"receivedBytes"`
	CPUMicros     uint64 `json:"cpuMicros"`
}
