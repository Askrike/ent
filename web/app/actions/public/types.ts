export type SandboxState =
  | 'pending'
  | 'creating'
  | 'starting'
  | 'running'
  | 'stopping'
  | 'moving'
  | 'stopped'
  | 'deleting'
  | 'error'

export interface Size {
  name: string
  cpus: number
  memoryMB: number
  diskGB: number
}

export interface Port {
  port: number
  public: boolean
  url: string
}

export interface ListeningPort {
  port: number
  address: string
  process?: string
  pid?: number
  servesHome?: boolean
}

export interface Sandbox {
  id: string
  name: string
  nodeId: string
  nodeName: string
  group?: string
  state: SandboxState
  size: string
  cpus: number
  memoryMB: number
  diskGB: number
  ip?: string
  repos: string[] | null
  ports: Port[] | null
  error?: string
  createdAt: string
  updatedAt: string
  startedAt?: string
  admin: boolean
  tools?: Record<string, boolean>
  userId?: string
  owner?: string
  template?: string
  templateId?: string
  templateVersion?: number
  setup?: SandboxSetup
}

export type SetupState = 'pending' | 'running' | 'done' | 'failed'

export interface SandboxSetup {
  command: string
  state: SetupState
  log?: string
}

export type TemplateState = 'saving' | 'ready' | 'failed'

export interface Template {
  id: string
  name: string
  version: number
  state: TemplateState
  error?: string
  sourceId?: string
  sourceName?: string
  setup?: string
  nodeId?: string
  nodeName?: string
  size?: string
  cpus?: number
  memoryMB?: number
  diskGB?: number
  userId: string
  owner?: string
  createdAt: string
  updatedAt: string
}

export interface SandboxStats {
  uptime: number
  load1: number
  memTotalMB: number
  memUsedMB: number
  diskTotalGB: number
  diskUsedGB: number
  desktop: boolean
  cpu?: number
  usage?: UsageSample[]
}

export interface UsageSample {
  t: number
  cpu: number
  memUsedMB: number
}

export type NodeState = 'online' | 'draining' | 'offline'

export type ImageState = 'missing' | 'building' | 'ready' | 'error'

export interface ImageStatus {
  state: ImageState
  step?: string
  progress: number
  error?: string
  builtAt?: string
  version?: string
}

export interface NodeInfo {
  hostname: string
  os: string
  kernel: string
  arch: string
  cpuModel: string
  cpus: number
  memoryMB: number
  diskGB: number
  kvm: boolean
  hypervisor: string
  version: string
}

export interface NodeStats {
  cpuPercent: number
  load1: number
  memUsedMB: number
  diskFreeGB: number
}

export interface Worker {
  id: string
  name: string
  group: string
  state: NodeState
  connected: boolean
  address?: string
  info: NodeInfo
  stats: NodeStats
  image: ImageStatus
  sandboxes: number
  running: number
  allocCPUs: number
  allocMemoryMB: number
  lastSeenAt?: string
  createdAt: string
  schedulable: boolean
}

export interface JoinToken {
  id: string
  token?: string
  command?: string
  createdAt: string
  expiresAt: string
  usedAt?: string
  nodeId?: string
}

export interface ApiToken {
  id: string
  name: string
  prefix: string
  token?: string
  createdAt: string
  lastUsedAt?: string
}

export interface Status {
  version: string
  setupRequired: boolean
  passwordLogin: boolean
  authenticated: boolean
  baseUrl: string
  previewDomain: string
  user?: User
}

export interface Quota {
  cpus: number
  memoryMB: number
  diskGB: number
}

export interface Usage {
  cpus: number
  memoryMB: number
  diskGB: number
  sandboxes: number
}

export interface User {
  id: string
  login: string
  githubId?: number
  name?: string
  avatarUrl?: string
  admin: boolean
  quota: Quota
  usage: Usage
  createdAt: string
  lastLoginAt?: string
}

export interface GitHubIntegration {
  configured: boolean
  installed: boolean
  appId?: number
  appSlug?: string
  appUrl?: string
  installUrl?: string
  installationId?: number
  account?: string
  accounts?: string[]
  owner?: string
  private?: boolean
  visibilityUrl?: string
  callbackUrl?: string
  settingsUrl?: string
  signInNeeded?: boolean
}

export interface ClaudeIntegration {
  configured: boolean
  id?: string
  label?: string
  kind?: string
  hint?: string
  account?: string
  updatedAt?: string
  expiresAt?: string
}

export interface ClaudeUsageWindow {
  name: string
  label: string
  utilization: number
  resetsAt?: string
}

export interface ClaudeUsage {
  checkedAt: string
  status?: string
  windows?: ClaudeUsageWindow[]
  error?: string
}

export interface ClaudeAccount {
  id: string
  label?: string
  account?: string
  hint: string
  kind: string
  active: boolean
  updatedAt: string
  expiresAt?: string
  usage?: ClaudeUsage
}

export interface ClaudeLoginStart {
  url: string
  state: string
}

export interface GitIdentity {
  name: string
  email: string
}

export interface SandboxAccessSettings {
  enabled: boolean
}

export interface SessionModelSettings {
  model: string
}

export interface Integrations {
  github: GitHubIntegration
  claude: ClaudeIntegration
  sandboxAccess: SandboxAccessSettings
  sessionModel: SessionModelSettings
  git: GitIdentity
}

export interface EnvVar {
  key: string
  value?: string
  secret: boolean
}

export interface Repo {
  fullName: string
  private: boolean
  defaultBranch: string
  pushedAt: string
  description: string
}

export interface AccessUrl {
  url: string
  expiresAt: string
}

export interface ClaudeSession {
  id: string
  sandboxId: string
  sandboxName: string
  title: string
  cwd?: string
  firstPrompt?: string
  lastPrompt?: string
  lastMessage?: string
  model?: string
  startedAt: string
  updatedAt: string
  tmux?: string
  running: boolean
  working: boolean
  waiting?: boolean
  waitingFor?: string
  starting?: boolean
  archived?: boolean
  attached?: boolean
  lastReplyAt?: string
  unread?: boolean
  size: number
}

export interface SessionFolders {
  home: string
  folders: string[]
}

export type SessionEventKind = 'user' | 'assistant' | 'tool_use' | 'tool_result' | 'notice' | 'queued' | 'dequeued' | 'unqueued' | 'rewound'

export interface SessionImage {
  mediaType: string
  data?: string
  ref: string
  size: number
}

export interface SessionPromptOption {
  key?: string
  label: string
  keys?: string[]
  selected?: boolean
  detail?: string
}

export interface SessionPrompt {
  title?: string
  body?: string[]
  question?: string
  closesIn?: number
  options: SessionPromptOption[]
  input?: boolean
  links?: string[]
  screen?: string[]
  draft?: string
  problem?: string
}

export interface SlashCommand {
  name: string
  description?: string
  source: 'built-in' | 'skill' | 'command'
}

export interface SessionEvent {
  id: string
  time: string
  kind: SessionEventKind
  text?: string
  tool?: string
  input?: string
  toolUseId?: string
  isError?: boolean
  truncated?: boolean
  images?: SessionImage[]
  removed?: string[]
}

export type LiveEvent =
  | { type: 'sandbox'; sandbox: Sandbox }
  | { type: 'node'; node: Worker }
  | { type: 'sandbox.deleted'; deleted: string }
  | { type: 'node.deleted'; deleted: string }
  | { type: 'trigger.run'; triggerRun: TriggerRun }
  | { type: 'template'; template: Template }
  | { type: 'template.deleted'; deleted: string }
  | { type: 'resync' }

export type ScheduleKind = 'claude' | 'crontab' | 'timer'

export type ScheduleState = 'active' | 'orphaned' | 'inactive'

export interface Schedule {
  id: string
  kind: ScheduleKind
  sandboxId: string
  sandboxName: string
  expression: string
  summary?: string
  name?: string
  command: string
  owner?: string
  source?: string
  sessionId?: string
  sessionTitle?: string
  recurring: boolean
  state: ScheduleState
  stateReason?: string
  timezone?: string
  createdAt?: string
  expiresAt?: string
  lastRunAt?: string
  nextRunAt?: string
  upcoming: string[]
  moreUpcoming?: boolean
}

export type TriggerTarget = 'fork' | 'sandbox' | 'template'

export type TriggerCleanup = 'stop' | 'delete' | 'keep'

export type TriggerConcurrency = 'skip' | 'parallel'

export type TriggerRunStatus = 'queued' | 'starting' | 'running' | 'finished' | 'failed' | 'skipped'

export type TriggerOutcome = 'pass' | 'fail' | 'unknown'

export interface TriggerRun {
  id: string
  triggerId: string
  triggerName?: string
  sandboxId?: string
  sandboxName?: string
  templateVersion?: number
  sessionId?: string
  sessionUrl?: string
  status: TriggerRunStatus
  outcome: TriggerOutcome
  summary?: string
  error?: string
  event?: string
  createdAt: string
  finishedAt?: string
}

export interface Trigger {
  id: string
  name: string
  source: string
  target: TriggerTarget
  sandboxId: string
  sandboxName: string
  templateId?: string
  templateName?: string
  prompt: string
  cwd?: string
  model?: string
  cleanup: TriggerCleanup
  concurrency: TriggerConcurrency
  maxRunsPerDay: number
  enabled: boolean
  userId: string
  owner?: string
  createdAt: string
  lastRunAt?: string
  lastRun?: TriggerRun
  url?: string
  githubWorkflow?: string
}

export type SessionShareAccess = 'members' | 'public'

export interface SessionShare {
  id: string
  url: string
  access: SessionShareAccess
  createdAt: string
}

export interface SharedSession {
  access: SessionShareAccess
  sharedBy?: string
  sandboxName: string
  available: boolean
  session?: ClaudeSession
}

export type FileLinkState = 'ready' | 'stopped' | 'missing'

export interface FileLink {
  url: string
  name: string
  state: FileLinkState
  size: number
  contentType?: string
  modifiedAt?: string
  expiresAt: string
  sandboxName: string
}

export type MemoryScope = 'policy' | 'user' | 'project' | 'local' | 'parent' | 'auto'

export interface ClaudeMemory {
  path: string
  scope: MemoryScope
  name?: string
  description?: string
  type?: string
  content: string
  size: number
  truncated?: boolean
  updatedAt: string
}

export interface ClaudeMemoryProject {
  key: string
  dir?: string
  activeAt?: string
  memories: ClaudeMemory[]
}

export interface ClaudeMemories {
  global: ClaudeMemory[]
  projects: ClaudeMemoryProject[]
}
