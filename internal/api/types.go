package api

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type SandboxState string

const (
	SandboxPending  SandboxState = "pending"
	SandboxCreating SandboxState = "creating"
	SandboxStarting SandboxState = "starting"
	SandboxRunning  SandboxState = "running"
	SandboxStopping SandboxState = "stopping"
	SandboxMoving   SandboxState = "moving"
	SandboxStopped  SandboxState = "stopped"
	SandboxDeleting SandboxState = "deleting"
	SandboxError    SandboxState = "error"
)

type Size struct {
	Name     string `json:"name"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memoryMB"`
	DiskGB   int    `json:"diskGB"`
	Price    string `json:"price,omitempty"`
	Default  bool   `json:"default,omitempty"`
}

func (s Size) AlreadyOnDisk() Size {
	s.DiskGB = 0
	return s
}

var Sizes = []Size{
	{Name: "small", CPUs: 2, MemoryMB: 4096, DiskGB: 30},
	{Name: "medium", CPUs: 4, MemoryMB: 8192, DiskGB: 50},
	{Name: "large", CPUs: 8, MemoryMB: 16384, DiskGB: 100},
}

const DefaultSize = "medium"

const DesktopMemoryMB = 2048

const DesktopMemoryHint = "Claude Code and the desktop browser together need at least 2 GB of memory; with less they run out and hang."

type SizeList []Size

func (l SizeList) Choices() string {
	names := make([]string, len(l))
	for i, s := range l {
		names[i] = s.Name
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func (l SizeList) ByName(name string) (Size, bool) {
	for _, s := range l {
		if s.Name == name {
			return s, true
		}
	}
	return Size{}, false
}

func SizeChoices() string { return SizeList(Sizes).Choices() }

func SizeByName(name string) (Size, bool) { return SizeList(Sizes).ByName(name) }

const CustomSizeName = "custom"

var sizeNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func ParseSizes(spec string) (SizeList, error) {
	var out SizeList
	for _, entry := range strings.Split(spec, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		name, shape, ok := strings.Cut(entry, "=")
		name = strings.TrimSpace(name)
		parts := strings.Split(shape, "/")
		if !ok || len(parts) != 3 {
			return nil, fmt.Errorf("size %q: write name=vCPUs/memory GB/disk GB, such as small=2/4/30", entry)
		}
		if !sizeNamePattern.MatchString(name) || name == CustomSizeName {
			return nil, fmt.Errorf("size name %q: use lowercase letters, digits and dashes, and not %q", name, CustomSizeName)
		}
		if _, dup := out.ByName(name); dup {
			return nil, fmt.Errorf("size %q is listed twice", name)
		}
		var numbers [3]int
		for i, part := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("size %q: %q is not a positive whole number", name, part)
			}
			numbers[i] = n
		}
		out = append(out, Size{Name: name, CPUs: numbers[0], MemoryMB: numbers[1] * 1024, DiskGB: numbers[2]})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no sizes in %q", spec)
	}
	return out, nil
}

type Port struct {
	Port       int    `json:"port"`
	Public     bool   `json:"public"`
	URL        string `json:"url"`
	TCPPort    int    `json:"tcpPort,omitempty"`
	TCPAddress string `json:"tcpAddress,omitempty"`
}

type ListeningPort struct {
	Port       int    `json:"port"`
	Address    string `json:"address"`
	Process    string `json:"process,omitempty"`
	PID        int    `json:"pid,omitempty"`
	ServesHome bool   `json:"servesHome,omitempty"`
}

func ServesHomeFolder(listening []ListeningPort, port int) bool {
	for _, p := range listening {
		if p.Port == port {
			return p.ServesHome
		}
	}
	return false
}

type Sandbox struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	NodeID    string          `json:"nodeId"`
	NodeName  string          `json:"nodeName"`
	Group     string          `json:"group,omitempty"`
	State     SandboxState    `json:"state"`
	Size      string          `json:"size"`
	CPUs      int             `json:"cpus"`
	MemoryMB  int             `json:"memoryMB"`
	DiskGB    int             `json:"diskGB"`
	IP        string          `json:"ip,omitempty"`
	Repos     []string        `json:"repos"`
	Ports     []Port          `json:"ports"`
	Error     string          `json:"error,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	StartedAt *time.Time      `json:"startedAt,omitempty"`
	ParentID  string          `json:"parentId,omitempty"`
	Admin     bool            `json:"admin"`
	Clean     bool            `json:"clean,omitempty"`
	Tools     map[string]bool `json:"tools"`
	UserID    string          `json:"userId,omitempty"`
	Owner     string          `json:"owner,omitempty"`
	Access    SandboxRole     `json:"access,omitempty"`

	WorkerOffline bool  `json:"workerOffline,omitempty"`
	CopiedBytes   int64 `json:"copiedBytes,omitempty"`

	Template        string        `json:"template,omitempty"`
	TemplateID      string        `json:"templateId,omitempty"`
	TemplateVersion int           `json:"templateVersion,omitempty"`
	Setup           *SandboxSetup `json:"setup,omitempty"`
	ForkedFrom      *ForkOrigin   `json:"forkedFrom,omitempty"`

	AutoStop               string     `json:"autoStop,omitempty"`
	AutoStopSeconds        int64      `json:"autoStopSeconds"`
	AutoStopFrom           string     `json:"autoStopFrom,omitempty"`
	AutoStopDefaultSeconds *int64     `json:"autoStopDefaultSeconds,omitempty"`
	IdleSince              *time.Time `json:"idleSince,omitempty"`
	StoppedAt              *time.Time `json:"stoppedAt,omitempty"`
	StopReason             string     `json:"stopReason,omitempty"`
	DeleteAt               *time.Time `json:"deleteAt,omitempty"`
	DeleteWarning          bool       `json:"deleteWarning,omitempty"`
}

type SandboxRole string

const (
	RoleView SandboxRole = "view"
	RoleUse  SandboxRole = "use"
)

func (r SandboxRole) Valid() bool {
	return r == RoleView || r == RoleUse
}

type SandboxMember struct {
	UserID    string      `json:"userId"`
	Login     string      `json:"login"`
	Name      string      `json:"name,omitempty"`
	AvatarURL string      `json:"avatarUrl,omitempty"`
	Role      SandboxRole `json:"role"`
	CreatedAt time.Time   `json:"createdAt"`
}

type ShareSandboxRequest struct {
	Login string      `json:"login"`
	Role  SandboxRole `json:"role"`
}

type ForkOrigin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted,omitempty"`
}

type SetupState string

const (
	SetupPending SetupState = "pending"
	SetupRunning SetupState = "running"
	SetupDone    SetupState = "done"
	SetupFailed  SetupState = "failed"
)

func (s SetupState) Finished() bool {
	return s == SetupDone || s == SetupFailed
}

type SandboxSetup struct {
	Command string     `json:"command"`
	State   SetupState `json:"state"`
	Log     string     `json:"log,omitempty"`
}

type CreateSandboxRequest struct {
	Name     string            `json:"name,omitempty"`
	Size     string            `json:"size,omitempty"`
	CPUs     int               `json:"cpus,omitempty"`
	MemoryMB int               `json:"memoryMB,omitempty"`
	DiskGB   int               `json:"diskGB,omitempty"`
	Node     string            `json:"node,omitempty"`
	Group    string            `json:"group,omitempty"`
	Repos    []string          `json:"repos,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	From     string            `json:"from,omitempty"`
	Tools    map[string]bool   `json:"tools,omitempty"`
	AutoStop string            `json:"autoStop,omitempty"`
	Clean    bool              `json:"clean,omitempty"`
}

type MoveSandboxRequest struct {
	Node string `json:"node,omitempty"`
}

type ForkSandboxRequest struct {
	Name string `json:"name,omitempty"`
}

type UpdateSandboxRequest struct {
	Name     *string         `json:"name,omitempty"`
	Admin    *bool           `json:"admin,omitempty"`
	Tools    map[string]bool `json:"tools,omitempty"`
	AutoStop *string         `json:"autoStop,omitempty"`
}

type ExecRequest struct {
	Command string            `json:"command"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	User    string            `json:"user,omitempty"`
	Timeout int               `json:"timeout,omitempty"`
}

type ExecResult struct {
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timedOut,omitempty"`
}

type HostPortRequest struct {
	Port   int  `json:"port"`
	Public bool `json:"public"`
	TCP    bool `json:"tcp,omitempty"`
}

type AccessURL struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type NodeState string

const (
	NodeOnline   NodeState = "online"
	NodeDraining NodeState = "draining"
	NodeOffline  NodeState = "offline"
)

type ImageState string

const (
	ImageMissing  ImageState = "missing"
	ImageBuilding ImageState = "building"
	ImageReady    ImageState = "ready"
	ImageError    ImageState = "error"
)

type ImageStatus struct {
	State    ImageState `json:"state"`
	Step     string     `json:"step,omitempty"`
	Progress int        `json:"progress"`
	Error    string     `json:"error,omitempty"`
	BuiltAt  *time.Time `json:"builtAt,omitempty"`
	Version  string     `json:"version,omitempty"`
}

type NodeInfo struct {
	Hostname         string   `json:"hostname"`
	OS               string   `json:"os"`
	Kernel           string   `json:"kernel"`
	Arch             string   `json:"arch"`
	CPUModel         string   `json:"cpuModel"`
	CPUs             int      `json:"cpus"`
	MemoryMB         int      `json:"memoryMB"`
	DiskGB           int      `json:"diskGB"`
	KVM              bool     `json:"kvm"`
	Hypervisor       string   `json:"hypervisor"`
	Version          string   `json:"version"`
	Commit           string   `json:"commit,omitempty"`
	Features         []string `json:"features,omitempty"`
	ReservedMemoryMB int      `json:"reservedMemoryMB,omitempty"`
	ReservedDiskGB   int      `json:"reservedDiskGB,omitempty"`
}

const (
	FeatureFork     = "fork"
	FeatureTemplate = "template"
	FeatureMove     = "move"
	FeatureLayers   = "move-layers"
)

func (i NodeInfo) Supports(feature string) bool {
	return slices.Contains(i.Features, feature)
}

type NodeStats struct {
	CPUPercent    float64        `json:"cpuPercent"`
	Load1         float64        `json:"load1"`
	MemUsedMB     int            `json:"memUsedMB"`
	DiskFreeGB    int            `json:"diskFreeGB"`
	SandboxDiskMB map[string]int `json:"sandboxDiskMB"`

	SandboxHost map[string]SandboxHostStats `json:"sandboxHost,omitempty"`
}

type Node struct {
	ID                    string      `json:"id"`
	Name                  string      `json:"name"`
	Group                 string      `json:"group"`
	State                 NodeState   `json:"state"`
	Connected             bool        `json:"connected"`
	Address               string      `json:"address,omitempty"`
	Info                  NodeInfo    `json:"info"`
	Stats                 NodeStats   `json:"stats"`
	Image                 ImageStatus `json:"image"`
	Sandboxes             int         `json:"sandboxes"`
	Running               int         `json:"running"`
	AllocCPUs             int         `json:"allocCPUs"`
	AllocMemMB            int         `json:"allocMemoryMB"`
	ReservedMemMB         int         `json:"reservedMemoryMB"`
	ReservedMemOverrideMB int         `json:"reservedMemoryOverrideMB,omitempty"`
	DiskGrowthMB          int         `json:"diskGrowthMB"`
	LastSeenAt            *time.Time  `json:"lastSeenAt,omitempty"`
	CreatedAt             time.Time   `json:"createdAt"`
	Schedulable           bool        `json:"schedulable"`
}

const (
	DefaultGroup          = "default"
	MinReservedMemoryMB   = 2048
	ReservedMemoryPercent = 15
	NodeReservedDiskGB    = 5
	CPUOvercommit         = 4
	DiskOvercommit        = 2
)

func DefaultReservedMemoryMB(totalMB int) int {
	return max(MinReservedMemoryMB, totalMB*ReservedMemoryPercent/100)
}

func (n Node) HostMemoryMB() int {
	switch {
	case n.ReservedMemOverrideMB > 0:
		return n.ReservedMemOverrideMB
	case n.Info.ReservedMemoryMB > 0:
		return n.Info.ReservedMemoryMB
	}
	return DefaultReservedMemoryMB(n.Info.MemoryMB)
}

func (n Node) HostDiskGB() int {
	if n.Info.ReservedDiskGB > 0 {
		return n.Info.ReservedDiskGB
	}
	return NodeReservedDiskGB
}

func (n Node) FreeMemoryMB() int {
	return n.Info.MemoryMB - n.HostMemoryMB() - n.AllocMemMB
}

func (n Node) DiskUsedGB(sandboxID string, diskGB int) int {
	if n.Stats.SandboxDiskMB == nil {
		return 0
	}
	used, ok := n.Stats.SandboxDiskMB[sandboxID]
	if !ok {
		return diskGB
	}
	return min(ceilGB(used), diskGB)
}

func (n Node) DiskGrowthOf(sandboxID string, diskGB int) int {
	if n.Stats.SandboxDiskMB == nil {
		return 0
	}
	used, ok := n.Stats.SandboxDiskMB[sandboxID]
	if !ok {
		return diskGB * 1024
	}
	return max(diskGB*1024-used, 0)
}

func (n Node) Unavailable() string {
	switch {
	case !n.Connected:
		return n.Name + " is offline"
	case n.State == NodeDraining:
		return n.Name + " is draining"
	case !n.Info.KVM:
		return n.Name + " has no KVM"
	case n.Image.State == ImageBuilding:
		return fmt.Sprintf("%s is still preparing its sandbox image (%s, %d%%)", n.Name, n.Image.Step, n.Image.Progress)
	case n.Image.State == ImageError:
		return n.Name + " failed to build its image: " + n.Image.Error
	case n.Image.State != ImageReady:
		return n.Name + " is still preparing its sandbox image"
	}
	return ""
}

func (n Node) Shortfall(want Size) string {
	if free := n.FreeMemoryMB(); want.MemoryMB > 0 && free < want.MemoryMB {
		return fmt.Sprintf("%s has %d MB memory free", n.Name, max(free, 0))
	}
	if n.Info.CPUs > 0 && want.CPUs > n.Info.CPUs {
		return fmt.Sprintf("%s has %d threads, fewer than %d vCPUs", n.Name, n.Info.CPUs, want.CPUs)
	}
	if limit := n.Info.CPUs * CPUOvercommit; want.CPUs > 0 && limit > 0 && n.AllocCPUs+want.CPUs > limit {
		return fmt.Sprintf("%s already has %d vCPUs allocated on %d threads", n.Name, n.AllocCPUs, n.Info.CPUs)
	}
	return n.DiskShortfall(want.DiskGB)
}

func (n Node) DiskShortfall(wantGB int) string {
	reserve := n.HostDiskGB()
	if n.Stats.DiskFreeGB < reserve {
		return fmt.Sprintf("%s has %d GB disk free", n.Name, n.Stats.DiskFreeGB)
	}
	if wantGB <= 0 {
		return ""
	}
	usable := n.Stats.DiskFreeGB - reserve
	room := usable*1024*DiskOvercommit - n.DiskGrowthMB
	if wantGB <= usable && room >= wantGB*1024 {
		return ""
	}
	if room >= usable*1024 {
		return fmt.Sprintf("%s has %d GB disk free after the %d GB it keeps for itself, too little for a %d GB disk", n.Name, usable, reserve, wantGB)
	}
	if n.DiskGrowthMB == 0 {
		return fmt.Sprintf("%s has %d GB disk free", n.Name, n.Stats.DiskFreeGB)
	}
	growth := fmt.Sprintf("%s has %d GB disk free, and its running sandboxes can still grow by %d GB", n.Name, n.Stats.DiskFreeGB, ceilGB(n.DiskGrowthMB))
	if largest := n.LargestDiskGB(); largest > 0 {
		return fmt.Sprintf("%s, which leaves room for a disk of %d GB at most", growth, largest)
	}
	return growth + ", which leaves no room for another disk"
}

func (n Node) LargestDiskGB() int {
	usable := n.Stats.DiskFreeGB - n.HostDiskGB()
	if usable <= 0 {
		return 0
	}
	return min(usable, (usable*1024*DiskOvercommit-n.DiskGrowthMB)/1024)
}

func ceilGB(mb int) int {
	return (mb + 1023) / 1024
}

func GroupOrDefault(group string) string {
	if group == "" {
		return DefaultGroup
	}
	return group
}

type UpdateNodeRequest struct {
	Name             *string    `json:"name,omitempty"`
	Group            *string    `json:"group,omitempty"`
	State            *NodeState `json:"state,omitempty"`
	ReservedMemoryMB *int       `json:"reservedMemoryMB,omitempty"`
}

type JoinToken struct {
	ID        string     `json:"id"`
	Token     string     `json:"token,omitempty"`
	Command   string     `json:"command,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	UsedAt    *time.Time `json:"usedAt,omitempty"`
	NodeID    string     `json:"nodeId,omitempty"`
}

type APIToken struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Prefix      string         `json:"prefix"`
	Token       string         `json:"token,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
	LastUsedAt  *time.Time     `json:"lastUsedAt,omitempty"`
	ExpiresAt   *time.Time     `json:"expiresAt,omitempty"`
	Connector   bool           `json:"connector,omitempty"`
	Permissions []string       `json:"permissions,omitempty"`
	Limited     bool           `json:"limited,omitempty"`
	Sandboxes   []TokenSandbox `json:"sandboxes,omitempty"`
}

type TokenSandbox struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Created bool   `json:"created,omitempty"`
}

type CreateAPITokenRequest struct {
	Name        string   `json:"name"`
	ExpiresIn   string   `json:"expiresIn,omitempty"`
	ReadOnly    bool     `json:"readOnly,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Limited     bool     `json:"limited,omitempty"`
	Sandboxes   []string `json:"sandboxes,omitempty"`
}

type SignOutEverywhereRequest struct {
	KeepCurrent bool `json:"keepCurrent"`
}

type SignOutEverywhereResult struct {
	EndedSessions int `json:"endedSessions"`
	RevokedTokens int `json:"revokedTokens"`
}

type Status struct {
	Version       string    `json:"version"`
	SetupRequired bool      `json:"setupRequired"`
	PasswordLogin bool      `json:"passwordLogin"`
	Authenticated bool      `json:"authenticated"`
	BaseURL       string    `json:"baseUrl"`
	PreviewDomain string    `json:"previewDomain"`
	User          *User     `json:"user,omitempty"`
	SettingsLinks []Link    `json:"settingsLinks,omitempty"`
	Pages         []PageRef `json:"pages,omitempty"`
	PublicPages   []PageRef `json:"publicPages,omitempty"`
	Signup        string    `json:"signup,omitempty"`
	FixedSizes    bool      `json:"fixedSizes,omitempty"`
	SignInNote    string    `json:"signInNote,omitempty"`
	SignInLinks   []Link    `json:"signInLinks,omitempty"`
	UpdatesNeeded int       `json:"updatesNeeded,omitempty"`
	TCPHost       string    `json:"tcpHost,omitempty"`
}

type Quota struct {
	CPUs     int `json:"cpus"`
	MemoryMB int `json:"memoryMB"`
	DiskGB   int `json:"diskGB"`
}

type Usage struct {
	CPUs      int `json:"cpus"`
	MemoryMB  int `json:"memoryMB"`
	DiskGB    int `json:"diskGB"`
	Sandboxes int `json:"sandboxes"`
}

type User struct {
	ID          string     `json:"id"`
	Login       string     `json:"login"`
	GitHubID    int64      `json:"githubId,omitempty"`
	Name        string     `json:"name,omitempty"`
	AvatarURL   string     `json:"avatarUrl,omitempty"`
	Admin       bool       `json:"admin"`
	Quota       Quota      `json:"quota"`
	Usage       Usage      `json:"usage"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
	Timezone    string     `json:"timezone,omitempty"`

	LastSeenAt      *time.Time `json:"lastSeenAt,omitempty"`
	SuspendedAt     *time.Time `json:"suspendedAt,omitempty"`
	SuspendReason   string     `json:"suspendReason,omitempty"`
	GitHubCreatedAt *time.Time `json:"githubCreatedAt,omitempty"`
}

func (u User) Suspended() bool {
	return u.SuspendedAt != nil
}

type AddUserRequest struct {
	Login string `json:"login"`
	Quota *Quota `json:"quota,omitempty"`
}

var InviteQuota = Quota{CPUs: 8, MemoryMB: 16384, DiskGB: 200}

type UpdateUserRequest struct {
	Quota *Quota `json:"quota,omitempty"`
}

type LoginRequest struct {
	Password string `json:"password"`
}

type DeviceCode struct {
	Code       string    `json:"code"`
	UserCode   string    `json:"userCode"`
	VerifyURL  string    `json:"verifyUrl"`
	ExpiresAt  time.Time `json:"expiresAt"`
	IntervalMS int       `json:"intervalMs"`
}

type DevicePoll struct {
	Status string `json:"status"`
	Token  string `json:"token,omitempty"`
}

type DeviceInfo struct {
	UserCode string `json:"userCode"`
	Name     string `json:"name"`
}

type DeviceApproveRequest struct {
	UserCode string `json:"userCode"`
}

type GitHubIntegration struct {
	Mode           string   `json:"mode,omitempty"`
	Configured     bool     `json:"configured"`
	Installed      bool     `json:"installed"`
	AppID          int64    `json:"appId,omitempty"`
	AppSlug        string   `json:"appSlug,omitempty"`
	AppURL         string   `json:"appUrl,omitempty"`
	InstallURL     string   `json:"installUrl,omitempty"`
	InstallationID int64    `json:"installationId,omitempty"`
	Account        string   `json:"account,omitempty"`
	Accounts       []string `json:"accounts,omitempty"`
	Owner          string   `json:"owner,omitempty"`
	Private        bool     `json:"private,omitempty"`
	VisibilityURL  string   `json:"visibilityUrl,omitempty"`
	CallbackURL    string   `json:"callbackUrl,omitempty"`
	SettingsURL    string   `json:"settingsUrl,omitempty"`
	SignInNeeded   bool     `json:"signInNeeded,omitempty"`

	AppMissingPermissions []string                   `json:"appMissingPermissions,omitempty"`
	PermissionsURL        string                     `json:"permissionsUrl,omitempty"`
	PendingPermissions    []GitHubPendingPermissions `json:"pendingPermissions,omitempty"`
	Events                *GitHubEvents              `json:"events,omitempty"`
}

type GitHubEvents struct {
	Ready       bool       `json:"ready"`
	Missing     []string   `json:"missing,omitempty"`
	LastEventAt *time.Time `json:"lastEventAt,omitempty"`
	SettingsURL string     `json:"settingsUrl"`
	EventsURL   string     `json:"eventsUrl"`
}

type GitHubPendingPermissions struct {
	Account     string   `json:"account"`
	URL         string   `json:"url"`
	Permissions []string `json:"permissions"`
}

type ClaudeIntegration struct {
	Configured bool       `json:"configured"`
	ID         string     `json:"id,omitempty"`
	Label      string     `json:"label,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Hint       string     `json:"hint,omitempty"`
	Account    string     `json:"account,omitempty"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
}

type LoginLink struct {
	URL       string    `json:"url"`
	Next      string    `json:"next,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type LoginLinkRequest struct {
	Next string `json:"next,omitempty"`
}

type SandboxAccessSettings struct {
	Enabled bool `json:"enabled"`
}

type ClaudeAccount struct {
	ID        string       `json:"id"`
	Label     string       `json:"label,omitempty"`
	Account   string       `json:"account,omitempty"`
	Hint      string       `json:"hint"`
	Kind      string       `json:"kind"`
	Active    bool         `json:"active"`
	UpdatedAt time.Time    `json:"updatedAt"`
	ExpiresAt *time.Time   `json:"expiresAt,omitempty"`
	Usage     *ClaudeUsage `json:"usage,omitempty"`
}

type ClaudeUsage struct {
	CheckedAt time.Time           `json:"checkedAt"`
	Status    string              `json:"status,omitempty"`
	Windows   []ClaudeUsageWindow `json:"windows,omitempty"`
	Error     string              `json:"error,omitempty"`
}

type ClaudeUsageWindow struct {
	Name        string     `json:"name"`
	Label       string     `json:"label"`
	Utilization float64    `json:"utilization"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
}

type ClaudeAutoSwitch struct {
	Enabled    bool                   `json:"enabled"`
	LastSwitch *ClaudeAutoSwitchEvent `json:"lastSwitch,omitempty"`
}

type ClaudeAutoSwitchEvent struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

type ClaudeAccountUpdate struct {
	Label    *string `json:"label,omitempty"`
	Position *int    `json:"position,omitempty"`
}

type ClaudeLoginStart struct {
	URL      string `json:"url"`
	ShortURL string `json:"shortUrl,omitempty"`
	State    string `json:"state"`
}

type ClaudeLoginComplete struct {
	Code     string `json:"code"`
	State    string `json:"state,omitempty"`
	Activate bool   `json:"activate,omitempty"`
}

type SetClaudeRequest struct {
	Token    string `json:"token"`
	Label    string `json:"label,omitempty"`
	Activate bool   `json:"activate,omitempty"`
}

type GitIdentity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Integrations struct {
	GitHub        GitHubIntegration     `json:"github"`
	Claude        ClaudeIntegration     `json:"claude"`
	ClaudeSwitch  ClaudeAutoSwitch      `json:"claudeAutoSwitch"`
	SandboxAccess SandboxAccessSettings `json:"sandboxAccess"`
	SessionModel  SessionModelSettings  `json:"sessionModel"`
	AISearch      AISearchSettings      `json:"aiSearch"`
	Git           GitIdentity           `json:"git"`
	AutoStop      AutoStopSettings      `json:"autoStop"`
}

type EnvVar struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Secret bool   `json:"secret"`
}

type SetEnvRequest struct {
	Vars map[string]string `json:"vars"`
}

type TemplateState string

const (
	TemplateSaving TemplateState = "saving"
	TemplateReady  TemplateState = "ready"
	TemplateFailed TemplateState = "failed"
)

type Template struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Version    int           `json:"version"`
	State      TemplateState `json:"state"`
	Error      string        `json:"error,omitempty"`
	SourceID   string        `json:"sourceId,omitempty"`
	SourceName string        `json:"sourceName,omitempty"`
	Setup      string        `json:"setup,omitempty"`
	NodeID     string        `json:"nodeId,omitempty"`
	NodeName   string        `json:"nodeName,omitempty"`
	Size       string        `json:"size,omitempty"`
	CPUs       int           `json:"cpus,omitempty"`
	MemoryMB   int           `json:"memoryMB,omitempty"`
	DiskGB     int           `json:"diskGB,omitempty"`
	Clean      bool          `json:"clean,omitempty"`
	UserID     string        `json:"userId"`
	Owner      string        `json:"owner,omitempty"`
	CreatedAt  time.Time     `json:"createdAt"`
	UpdatedAt  time.Time     `json:"updatedAt"`
}

type SaveTemplateRequest struct {
	Name    string  `json:"name"`
	Sandbox string  `json:"sandbox"`
	Setup   *string `json:"setup,omitempty"`
}

type Event struct {
	AdminOnly     bool              `json:"-"`
	Type          string            `json:"type"`
	Sandbox       *Sandbox          `json:"sandbox,omitempty"`
	Node          *Node             `json:"node,omitempty"`
	Message       *Message          `json:"message,omitempty"`
	Routine       *Routine          `json:"routine,omitempty"`
	Run           *Run              `json:"run,omitempty"`
	Template      *Template         `json:"template,omitempty"`
	LoginRequest  *SiteLoginRequest `json:"loginRequest,omitempty"`
	AppRequest    *AppRequest       `json:"appRequest,omitempty"`
	SecretRequest *SecretRequest    `json:"secretRequest,omitempty"`
	UserID        string            `json:"-"`
	Deleted       string            `json:"deleted,omitempty"`
	SandboxID     string            `json:"sandboxId,omitempty"`
}

const EventSandboxRevoked = "sandbox.revoked"

const EventSettings = "settings"

const ErrorStartRefused = "start_refused"

const ErrorNoRoom = "no_room"

type Link struct {
	Label       string `json:"label"`
	Href        string `json:"href"`
	Description string `json:"description,omitempty"`
}

type Error struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
	Fits  *Size  `json:"fits,omitempty"`
	Link  *Link  `json:"link,omitempty"`
}

type FileLinkRequest struct {
	Path string `json:"path"`
}

type FileLinkState string

const (
	FileReady   FileLinkState = "ready"
	FileStopped FileLinkState = "stopped"
	FileMissing FileLinkState = "missing"
)

type FileLink struct {
	URL         string        `json:"url"`
	Name        string        `json:"name"`
	State       FileLinkState `json:"state"`
	Size        int64         `json:"size"`
	ContentType string        `json:"contentType,omitempty"`
	ModifiedAt  *time.Time    `json:"modifiedAt,omitempty"`
	ExpiresAt   time.Time     `json:"expiresAt"`
	SandboxName string        `json:"sandboxName"`
}

type TimezoneRequest struct {
	Timezone string `json:"timezone"`
	Detected bool   `json:"detected,omitempty"`
}

type PageRef struct {
	Extension string   `json:"extension"`
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Place     string   `json:"place"`
	Path      string   `json:"path,omitempty"`
	Keywords  []string `json:"keywords,omitempty"`
}

type Page struct {
	Extension  string        `json:"extension"`
	ID         string        `json:"id"`
	Title      string        `json:"title"`
	Sections   []PageSection `json:"sections"`
	ClearQuery []string      `json:"clearQuery,omitempty"`
}

type PageSection struct {
	Title    string       `json:"title,omitempty"`
	Note     string       `json:"note,omitempty"`
	Tone     string       `json:"tone,omitempty"`
	Text     string       `json:"text,omitempty"`
	Stats    []PageStat   `json:"stats,omitempty"`
	Table    *PageTable   `json:"table,omitempty"`
	Choices  []PageChoice `json:"choices,omitempty"`
	Fields   []PageField  `json:"fields,omitempty"`
	Actions  []PageAction `json:"actions,omitempty"`
	Footnote string       `json:"footnote,omitempty"`
}

type PageStat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
	Tone  string `json:"tone,omitempty"`
}

type PageTable struct {
	Columns []PageColumn   `json:"columns"`
	Rows    []PageTableRow `json:"rows"`
	Empty   string         `json:"empty,omitempty"`
}

type PageColumn struct {
	Label   string `json:"label"`
	Numeric bool   `json:"numeric,omitempty"`
}

type PageTableRow struct {
	Cells  []string `json:"cells"`
	Href   string   `json:"href,omitempty"`
	Strong bool     `json:"strong,omitempty"`
}

type PageChoice struct {
	Title   string      `json:"title"`
	Detail  string      `json:"detail,omitempty"`
	Points  []string    `json:"points,omitempty"`
	Current bool        `json:"current,omitempty"`
	Action  *PageAction `json:"action,omitempty"`
}

type PageField struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Kind        string `json:"kind"`
	Value       string `json:"value,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type PageAction struct {
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Primary  bool              `json:"primary,omitempty"`
	Danger   bool              `json:"danger,omitempty"`
	Disabled bool              `json:"disabled,omitempty"`
	Confirm  string            `json:"confirm,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
}

type PageActionRequest struct {
	Values map[string]string `json:"values"`
}

type PageActionResult struct {
	Message string `json:"message,omitempty"`
	Tone    string `json:"tone,omitempty"`
	Open    string `json:"open,omitempty"`
}
