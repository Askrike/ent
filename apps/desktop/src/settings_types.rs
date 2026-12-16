use serde::{Deserialize, Serialize};

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct FullIntegrations {
    pub github: GitHub,
    pub claude: ClaudeSignIn,
    pub claude_auto_switch: Option<AutoSwitch>,
    pub sandbox_access: Enabled,
    pub session_model: SessionModel,
    pub ai_search: Option<Enabled>,
    pub git: GitIdentity,
    pub auto_stop: Option<AutoStop>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct GitHub {
    pub configured: bool,
    pub installed: bool,
    pub app_slug: String,
    pub app_url: String,
    pub install_url: String,
    pub account: String,
    pub accounts: Vec<String>,
    pub owner: String,
    pub private: bool,
    pub visibility_url: String,
    pub sign_in_needed: bool,
    pub app_missing_permissions: Vec<String>,
    pub permissions_url: String,
    pub pending_permissions: Vec<PendingPermissions>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PendingPermissions {
    pub account: String,
    pub url: String,
    pub permissions: Vec<String>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ClaudeSignIn {
    pub configured: bool,
    pub id: String,
    pub label: String,
    pub account: String,
    pub hint: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AutoSwitch {
    pub enabled: bool,
    pub last_switch: Option<SwitchEvent>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SwitchEvent {
    pub from: String,
    pub to: String,
    pub at: String,
    pub reason: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct Enabled {
    pub enabled: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionModel {
    pub model: String,
    pub subagent_model: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct GitIdentity {
    pub name: String,
    pub email: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AutoStop {
    pub auto_stop: String,
    pub server_default: String,
    pub stopped_retention: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ClaudeAccount {
    pub id: String,
    pub label: String,
    pub account: String,
    pub hint: String,
    pub kind: String,
    pub active: bool,
    pub usage: Option<ClaudeUsage>,
}

impl ClaudeAccount {
    pub fn name(&self) -> String {
        account_name(&self.label, &self.account, &self.hint)
    }
}

pub fn account_name(label: &str, account: &str, hint: &str) -> String {
    [label, account, hint].into_iter().find(|s| !s.is_empty()).unwrap_or("Claude account").to_string()
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ClaudeUsage {
    pub checked_at: String,
    pub status: String,
    pub windows: Vec<UsageWindow>,
    pub error: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct UsageWindow {
    pub label: String,
    pub utilization: f64,
    pub resets_at: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct LoginStart {
    pub url: String,
    pub state: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ApiToken {
    pub id: String,
    pub name: String,
    pub prefix: String,
    pub token: String,
    pub created_at: String,
    pub last_used_at: String,
    pub expires_at: String,
    pub connector: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct EnvVar {
    pub key: String,
    pub value: String,
    pub secret: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Repo {
    pub full_name: String,
    pub private: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MyUser {
    pub id: String,
    pub login: String,
    pub github_id: u64,
    pub admin: bool,
    pub timezone: String,
    pub quota: Quota,
    pub usage: Quota,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct Quota {
    pub cpus: u32,
    #[serde(rename = "memoryMB")]
    pub memory_mb: u32,
    #[serde(rename = "diskGB")]
    pub disk_gb: u32,
}

impl Quota {
    pub fn any(&self) -> bool {
        self.cpus > 0 || self.memory_mb > 0 || self.disk_gb > 0
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MySandbox {
    pub id: String,
    pub name: String,
    pub state: String,
    pub user_id: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct LoginField {
    pub name: String,
    pub label: String,
    pub kind: String,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub optional: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub hint: String,
}

impl LoginField {
    pub fn new(name: &str, label: &str, kind: &str, optional: bool) -> Self {
        Self { name: name.into(), label: label.into(), kind: kind.into(), optional, hint: String::new() }
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SavedLogin {
    pub id: String,
    pub site: String,
    pub username: String,
    pub has_totp: bool,
    pub fields: Vec<LoginField>,
    pub filled: Option<Vec<String>>,
    pub sandboxes: Vec<String>,
    pub other_sites: Vec<String>,
    pub label: String,
    pub via: String,
    pub created_by: Option<LoginCreator>,
    pub created_at: String,
    pub refreshed_at: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct LoginCreator {
    pub sandbox_id: String,
    pub sandbox_name: String,
    pub generated: bool,
    pub at: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AppsList {
    pub apps: Vec<AppEntry>,
    pub admin: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AppEntry {
    pub id: String,
    pub name: String,
    pub description: String,
    pub category: String,
    pub domain: String,
    pub source: String,
    pub auth: AppAuth,
    pub enabled: bool,
    pub ready: bool,
    pub needs_admin: String,
    pub connection: Option<AppConnection>,
    pub connections: Option<Vec<AppConnection>>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AppAuth {
    pub kind: String,
    pub key_url: String,
    pub shared: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AppConnection {
    pub account: String,
    pub identity: String,
    pub status: String,
    pub error: String,
    pub tools: u32,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SlackStatus {
    pub configured: bool,
    pub bot_name: String,
    pub installations: Vec<SlackInstallation>,
    pub links: Vec<SlackLink>,
    pub admin: bool,
    pub link_url: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SlackInstallation {
    pub team_id: String,
    pub team_name: String,
    pub team_domain: String,
    pub installed_by: String,
    pub installed_at: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SlackLink {
    pub team_id: String,
    pub team_name: String,
    pub slack_user_id: String,
    pub slack_name: String,
    pub default_sandbox: String,
}
