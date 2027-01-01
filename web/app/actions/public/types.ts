import type { ServerLink } from './api.ts'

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
  price?: string
  default?: boolean
}

export interface Port {
  port: number
  public: boolean
  url: string
  tcpPort?: number
  tcpAddress?: string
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
  clean?: boolean
  tools?: Record<string, boolean>
  userId?: string
  owner?: string
  access?: SandboxRole
  workerOffline?: boolean
  copiedBytes?: number
  template?: string
  templateId?: string
  templateVersion?: number
  setup?: SandboxSetup
  forkedFrom?: { id: string; name: string; deleted?: boolean }
  autoStop?: string
  autoStopSeconds?: number
  autoStopFrom?: 'sandbox' | 'user' | 'server'
  autoStopDefaultSeconds?: number
  idleSince?: string
  stoppedAt?: string
  stopReason?: string
  deleteAt?: string
  deleteWarning?: boolean
}

export type SandboxRole = 'view' | 'use'

export interface SandboxMember {
  userId: string
  login: string
  name?: string
  avatarUrl?: string
  role: SandboxRole
  createdAt: string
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
  clean?: boolean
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
  reservedMemoryMB?: number
  reservedDiskGB?: number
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
  reservedMemoryMB: number
  reservedMemoryOverrideMB?: number
  diskGrowthMB: number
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
  expiresAt?: string
  connector?: boolean
  permissions?: string[]
  limited?: boolean
  sandboxes?: TokenSandbox[]
}

export interface TokenSandbox {
  id: string
  name: string
  created?: boolean
}

export interface Status {
  version: string
  setupRequired: boolean
  passwordLogin: boolean
  authenticated: boolean
  baseUrl: string
  previewDomain: string
  tcpHost?: string
  user?: User
  settingsLinks?: ServerLink[]
  signup?: string
  fixedSizes?: boolean
  signInNote?: string
  signInLinks?: ServerLink[]
  pages?: PageRef[]
  publicPages?: PageRef[]
  updatesNeeded?: number
}

export type PagePlace = 'settings' | 'admin' | 'admin-user' | 'public'

export interface PageRef {
  extension: string
  id: string
  title: string
  place: PagePlace
  path?: string
  keywords?: string[]
}

export type PageTone = '' | 'info' | 'success' | 'warning' | 'error'

export interface ExtensionPage {
  extension: string
  id: string
  title: string
  sections: PageSection[]
  clearQuery?: string[]
}

export interface PageSection {
  title?: string
  note?: string
  tone?: PageTone
  text?: string
  stats?: PageStat[]
  table?: PageTable
  choices?: PageChoice[]
  fields?: PageField[]
  actions?: PageAction[]
  footnote?: string
}

export interface PageStat {
  label: string
  value: string
  note?: string
  tone?: PageTone
}

export interface PageTable {
  columns: { label: string; numeric?: boolean }[]
  rows: { cells: string[]; href?: string; strong?: boolean }[]
  empty?: string
}

export interface PageChoice {
  title: string
  detail?: string
  points?: string[]
  current?: boolean
  action?: PageAction
}

export type PageFieldKind = 'text' | 'email' | 'number'

export interface PageField {
  name: string
  label: string
  kind: PageFieldKind
  value?: string
  placeholder?: string
  required?: boolean
}

export interface PageAction {
  id: string
  label: string
  primary?: boolean
  danger?: boolean
  disabled?: boolean
  confirm?: string
  values?: Record<string, string>
}

export interface PageActionResult {
  message?: string
  tone?: PageTone
  open?: string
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
  timezone?: string
  lastSeenAt?: string
  suspendedAt?: string
  suspendReason?: string
  githubCreatedAt?: string
}

export type UserStatus = 'active' | 'invited' | 'suspended'

export interface AdminUser extends User {
  status: UserStatus
  running: number
  sandboxes: number
  runningHours30d: number
  openFlags: number
}

export interface AdminUserPage {
  users: AdminUser[]
  total: number
  offset: number
  limit: number
  inviteQuota?: Quota
}

export interface DayCount {
  day: string
  value: number
}

export interface SignIn {
  at: string
  ip: string
  userAgent: string
  method: string
}

export interface AdminSandbox {
  id: string
  name: string
  state: SandboxState
  size: string
  cpus: number
  memoryMB: number
  diskGB: number
  nodeName: string
  workerOffline?: boolean
  createdAt: string
  lastActiveAt?: string
  sentBytes24h: number
  template?: boolean
}

export interface AbuseFlag {
  id: number
  sandboxId: string
  sandboxName: string
  sandboxGone?: boolean
  state?: string
  userId: string
  login: string
  suspended?: boolean
  kind: string
  reason: string
  firstAt: string
  lastAt: string
  dismissedAt?: string
}

export interface AdminUserDetail extends AdminUser {
  sandboxList: AdminSandbox[]
  hoursByDay: DayCount[]
  signIns: SignIn[]
  flags: AbuseFlag[]
  panels: boolean
  owner?: boolean
}

export interface TopUser {
  id: string
  login: string
  avatarUrl?: string
  hours: number
}

export interface AbuseThresholds {
  egressGBPerDay: number
  newAccountEgressGB: number
  newAccountDays: number
  cpuPercent: number
  cpuMinutes: number
  sandboxesPerHour: number
}

export interface AdminOverview {
  signups: DayCount[]
  users: number
  active7d: number
  active30d: number
  suspended: number
  running: number
  runningCPUs: number
  runningMemoryMB: number
  capacityCPUs: number
  capacityMemoryMB: number
  workers: number
  workersOnline: number
  startedToday: number
  createdToday: number
  topUsers: TopUser[]
  flags: AbuseFlag[]
  thresholds: AbuseThresholds
  signup: SignupSettings
  database: DatabaseSettings
  update?: ServerUpdate
}

export interface DatabaseSettings {
  engine: 'sqlite' | 'postgres'
  location: string
  fromEnv: boolean
  migration?: DatabaseMigration
}

export interface DatabaseMigration {
  from: 'sqlite' | 'postgres'
  to: 'sqlite' | 'postgres'
  tables: number
  rows: number
  verified: number
  queryMs: number
  migrated: boolean
}

export interface ServerUpdate {
  source: 'release' | 'main' | ''
  repo: string
  channel: string
  current: string
  currentCommit?: string
  latest?: string
  latestCommit?: string
  behind?: number
  available: boolean
  checkedAt?: string
  error?: string
  install: 'timer' | 'docker' | 'manual' | 'source'
  command?: string
  installing?: boolean
  workers?: WorkerBuild[]
}

export interface WorkerBuild {
  id: string
  name: string
  online: boolean
  version: string
  commit?: string
  outdated: boolean
  updating?: boolean
}

export interface SignupSettings {
  mode: 'invite' | 'open'
  limit: number
  accounts: number
}

export interface AuditEntry {
  id: number
  at: string
  actorId: string
  actorLogin: string
  action: string
  targetKind?: string
  targetId?: string
  targetLabel?: string
  details?: Record<string, string | number | boolean | null | Record<string, string | number | boolean | null>>
}

export interface AuditPage {
  entries: AuditEntry[]
  next?: number
  actions: string[]
}

export interface AdminPanel {
  title: string
  rows: { label: string; value: string }[]
  link?: ServerLink
  error?: string
}

export interface GitHubEventsStatus {
  ready: boolean
  missing?: string[]
  lastEventAt?: string
  settingsUrl?: string
  eventsUrl?: string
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
  events?: GitHubEventsStatus
  signInNeeded?: boolean
  appMissingPermissions?: string[]
  permissionsUrl?: string
  pendingPermissions?: { account: string; url: string; permissions: string[] }[]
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

export interface ClaudeAutoSwitchEvent {
  from: string
  to: string
  at: string
  reason: string
}

export interface ClaudeAutoSwitch {
  enabled: boolean
  lastSwitch?: ClaudeAutoSwitchEvent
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
  subagentModel?: string
}

export interface Integrations {
  github: GitHubIntegration
  claude: ClaudeIntegration
  claudeAutoSwitch?: ClaudeAutoSwitch
  sandboxAccess: SandboxAccessSettings
  sessionModel: SessionModelSettings
  aiSearch?: { enabled: boolean }
  git: GitIdentity
  autoStop?: AutoStopSettings
}

export interface AutoStopSettings {
  autoStop?: string
  serverDefault: string
  stoppedRetention?: string
}

export interface EnvVar {
  key: string
  value?: string
  secret: boolean
}

export type SecretRequestState = 'asking' | 'saved' | 'declined' | 'ended'

export interface SecretRequest {
  id: string
  sandboxId: string
  sandboxName: string
  claudeId?: string
  toolUseId?: string
  name: string
  reason?: string
  state: SecretRequestState
  savedName?: string
  shadowed?: boolean
  detail?: string
  createdAt: string
  updatedAt: string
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
  parentId?: string
  parentSandboxId?: string
  cwd?: string
  firstPrompt?: string
  lastPrompt?: string
  lastMessage?: string
  model?: string
  subagentModel?: string
  engine?: string
  startedAt: string
  updatedAt: string
  tmux?: string
  running: boolean
  working: boolean
  waiting?: boolean
  signIn?: string
  secret?: string
  waitingFor?: string
  starting?: boolean
  archived?: boolean
  attached?: boolean
  lastReplyAt?: string
  unread?: boolean
  openedAt?: string
  size: number
  key?: string
  origin?: Origin
  guest?: { label: string; title: string }
  pending?: number
  paused?: boolean
  channel?: boolean
}

export type OriginKind = 'routine' | 'terminal' | 'dashboard' | 'api' | 'slack'

export interface Origin {
  kind: OriginKind
  id?: string
  name?: string
}

export interface SessionFolders {
  home: string
  folders: string[]
}

export type SessionEventKind = 'user' | 'assistant' | 'tool_use' | 'tool_result' | 'notice' | 'queued' | 'dequeued' | 'unqueued' | 'rewound' | 'turn_end'

export interface SessionImage {
  mediaType: string
  data?: string
  ref: string
  size: number
  preview?: boolean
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
  plan?: string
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
  from?: MessageFrom
  promptId?: string
  reason?: string
  command?: boolean
}

export interface MessageFrom {
  kind: string
  sender?: string
  routine?: string
  messageId?: string
}

export type LiveEvent =
  | { type: 'sandbox'; sandbox: Sandbox }
  | { type: 'node'; node: Worker }
  | { type: 'sandbox.deleted'; deleted: string }
  | { type: 'sandbox.revoked'; deleted: string }
  | { type: 'node.deleted'; deleted: string }
  | { type: 'routine'; routine: Routine }
  | { type: 'routine.deleted'; deleted: string }
  | { type: 'run'; run: Run }
  | { type: 'message'; message: Message }
  | { type: 'template'; template: Template }
  | { type: 'template.deleted'; deleted: string }
  | { type: 'login_request'; loginRequest: SiteLoginRequest }
  | { type: 'app_request'; appRequest: AppRequest }
  | { type: 'secret_request'; secretRequest: SecretRequest }
  | { type: 'apps' }
  | { type: 'settings' }
  | { type: 'sessions'; sandboxId: string }
  | { type: 'session.deleted'; sandboxId: string; deleted: string }
  | { type: 'admin.flag' }
  | { type: 'resync' }

export type SiteLoginState = 'asking' | 'signing_in' | 'importing' | 'verifying' | 'credentials' | 'signed_in' | 'declined' | 'failed'

export type SiteLoginMethod = 'here' | 'import' | 'password'

export interface ScreenRect {
  x: number
  y: number
  width: number
  height: number
}

export interface SiteLoginRequest {
  id: string
  sandboxId: string
  sandboxName: string
  toolUseId?: string
  claudeId?: string
  site: string
  reason?: string
  url?: string
  domains: string[]
  fields?: LoginField[]
  state: SiteLoginState
  method?: SiteLoginMethod
  browser?: string
  detail?: string
  loginId?: string
  loginFields?: LoginField[]
  terminals: string[]
  needsAccess?: string[]
  problem?: 'full_disk_access'
  app?: string
  alternatives?: string[]
  failure?: string
  window?: ScreenRect
  createdAt: string
  updatedAt: string
}

export type LoginFieldKind = 'text' | 'secret' | 'totp'

export interface LoginField {
  name: string
  label: string
  kind: LoginFieldKind
  optional?: boolean
  hint?: string
}

export interface SiteLoginAnswer {
  action: SiteLoginMethod | 'done' | 'decline' | 'retry'
  browser?: string
  values?: Record<string, string>
  username?: string
  password?: string
  totp?: string
  save?: boolean
  loginId?: string
}

export interface SavedLogin {
  id: string
  site: string
  username: string
  hasTotp: boolean
  fields?: LoginField[]
  filled?: string[]
  sandboxes: string[]
  otherSites?: string[]
  domains?: string[]
  label?: string
  via?: string
  createdBy?: LoginCreator
  createdAt: string
  refreshedAt?: string
}

export interface LoginCreator {
  sandboxId: string
  sandboxName: string
  generated?: boolean
  at: string
}

export interface SavedLoginSecret {
  value: string
  kind?: LoginFieldKind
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

export type MessageMode = 'queue' | 'interrupt'

export type MessageStatus = 'pending' | 'delivering' | 'delivered' | 'answered' | 'cancelled' | 'expired' | 'failed'

export type MessageKind = 'person' | 'routine' | 'api' | 'slack'

export type MessageRoute = 'paste' | 'channel' | 'argument'

export interface Message {
  id: string
  sessionKey: string
  sandboxId: string
  claudeId: string
  seq: number
  priority?: number
  source: string
  kind: MessageKind
  author: string
  text: string
  mode: MessageMode
  runId?: string
  routineId?: string
  routineName?: string
  reminder?: boolean
  status: MessageStatus
  route?: MessageRoute
  stateDetail?: string
  error?: string
  reply?: string
  promptId?: string
  idempotencyKey?: string
  expiresAt?: string
  createdAt: string
  deliveredAt?: string
  answeredAt?: string
}

export interface SendMessage {
  text: string
  mode?: MessageMode
  idempotencyKey?: string
}

export interface SendResult {
  message?: Message
  routine?: Routine
}

export type RoutineAction = 'message' | 'start'

export type PlaceKind = 'sandbox' | 'fork' | 'template'

export interface Place {
  kind: PlaceKind
  sandbox?: string
  template?: string
  size?: string
  cleanup?: string
}

export interface SessionOpts {
  cwd?: string
  model?: string
  subagentModel?: string
  permissionMode?: string
}

export type OverlapPolicy = 'skip' | 'queue' | 'parallel'

export type CatchupPolicy = 'skip' | 'once'

export interface Policy {
  overlap: OverlapPolicy
  catchup: CatchupPolicy
  catchupWindow?: string
  maxRunsPerDay: number
  timeout: string
  pauseAfterFailures: number
  deliverWithin?: string
  notify?: string
  tries?: number
  retryAfter?: string
}

export type TriggerKind = 'once' | 'cron' | 'interval' | 'webhook' | 'github'

export type GitHubEvent = 'push' | 'pull_request' | 'tag'

export interface RoutineTrigger {
  id: string
  kind: TriggerKind
  at?: string
  cron?: string
  every?: string
  repo?: string
  events?: GitHubEvent[]
  branch?: string
  url?: string
  signed?: boolean
  secret?: string
  describe?: string
  nextFireAt?: string
  lastFireAt?: string
  enabled: boolean
}

export type RoutineStatus = 'active' | 'suggested' | 'paused' | 'done' | 'expired'

export interface SessionRef {
  key: string
  sandboxId: string
  sandboxName: string
  claudeId: string
  title?: string
}

export interface Routine {
  id: string
  name: string
  title?: string
  reminder?: boolean
  prompt: string
  status: RoutineStatus
  statusReason?: string
  action: RoutineAction
  session?: SessionRef
  place?: Place
  placeName?: string
  sessionOpts: SessionOpts
  consult: boolean
  policy: Policy
  timezone: string
  triggers: RoutineTrigger[]
  describe?: string
  target?: string
  createdBy: string
  createdIn?: SessionRef
  expiresAt?: string
  nextFireAt?: string
  lastRun?: Run
  runsToday: number
  version: number
  owner?: string
  createdAt: string
  updatedAt: string
}

export interface RoutineTriggerInput {
  kind: TriggerKind
  at?: string
  cron?: string
  every?: string
  repo?: string
  events?: GitHubEvent[]
  branch?: string
}

export interface RoutineInput {
  name?: string
  title?: string
  prompt?: string
  action?: RoutineAction
  session?: Partial<SessionRef>
  place?: Place
  sessionOpts?: SessionOpts
  consult?: boolean
  policy?: Policy
  timezone?: string
  triggers?: RoutineTriggerInput[]
  status?: RoutineStatus
  expiresAt?: string
}

export type RunStatus = 'queued' | 'starting' | 'delivering' | 'running' | 'succeeded' | 'failed' | 'skipped' | 'missed' | 'cancelled' | 'expired'

export interface Run {
  id: string
  routineId: string
  routineName?: string
  triggerId: string
  triggerKind?: TriggerKind
  manual?: boolean
  scheduledFor?: string
  status: RunStatus
  reason?: string
  outcome?: string
  summary?: string
  prompt?: string
  event?: string
  sandboxId?: string
  sandboxName?: string
  session?: SessionRef
  messageId?: string
  stateDetail?: string
  url?: string
  attempt?: number
  tries?: number
  firstRunId?: string
  prevRunId?: string
  nextRunId?: string
  retryAt?: string
  createdAt: string
  startedAt?: string
  finishedAt?: string
}

export interface RoutinesHealth {
  running: boolean
  lastTick?: string
  lagSeconds: number
  jobsReady: number
  oldestJobAgeSeconds: number
  automationPaused: boolean
  runsToday: number
  stuck?: string[]
}

export interface SavedLoginCreate {
  site: string
  fields: LoginField[]
  values: Record<string, string>
  via?: string
  sandboxes?: string[]
  otherSites?: string[]
}

export interface SavedLoginUpdate {
  values?: Record<string, string>
  otherSites?: string[]
}

export type AppAuthKind = 'oauth' | 'key' | 'none' | 'slack' | 'custom'

export interface AppAuth {
  kind: AppAuthKind
  scopes?: string[]
  clientId?: string
  hasClientSecret?: boolean
  setupUrl?: string
  setupHint?: string
  needsClient?: boolean
  header?: string
  prefix?: string
  keyUrl?: string
  shared?: boolean
  hasSharedKey?: boolean
}

export type AppConnectionStatus = 'connected' | 'needs_reauth'

export interface AppConnection {
  account?: string
  identity?: string
  status: AppConnectionStatus
  error?: string
  connectedAt: string
  tools: number
}

export interface App {
  id: string
  name: string
  description?: string
  category?: string
  domain?: string
  mcpUrl: string
  source: 'builtin' | 'custom' | 'file'
  auth: AppAuth
  enabled: boolean
  ready: boolean
  needsAdmin?: string
  connection?: AppConnection
  connections?: AppConnection[]
  warning?: string
}

export interface AppsList {
  apps: App[]
  admin: boolean
  redirectUrl: string
  fileErrors?: string[]
  appsDir?: string
}

export type AppRequestState = 'asking' | 'connected' | 'declined' | 'expired' | 'paid'

export interface AppRequest {
  id: string
  kind?: 'pay'
  payReason?: string
  sandboxId: string
  sandboxName: string
  claudeId?: string
  toolUseId?: string
  appId: string
  appName: string
  account?: string
  appDomain?: string
  authKind: AppAuthKind
  reason?: string
  state: AppRequestState
  connectUrl: string
  error?: string
  createdAt: string
  updatedAt: string
}

export interface SlackInstallation {
  teamId: string
  teamName: string
  teamDomain?: string
  botUserId: string
  installedBy?: string
  installedAt: string
}

export interface SlackLink {
  teamId: string
  teamName?: string
  slackUserId: string
  slackName?: string
  defaultSandbox?: string
  linkedAt: string
}

export interface SlackStatus {
  configured: boolean
  appId?: string
  botName: string
  installations: SlackInstallation[]
  links: SlackLink[]
  admin: boolean
  createAppUrl?: string
  manifest?: string
  installUrl?: string
  linkUrl?: string
  eventsUrl: string
  redirectUrl: string
}

export interface SlackAppRequest {
  configToken?: string
  appId?: string
  clientId?: string
  clientSecret?: string
  signingSecret?: string
  botName?: string
}
