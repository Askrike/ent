use std::io::{BufRead, BufReader};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use ureq::http;

#[derive(Clone, Debug, Default)]
pub struct ApiError {
    pub status: u16,
    pub message: String,
    pub link: Option<ServerLink>,
    pub fits: Option<Size>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct ServerLink {
    pub label: String,
    pub href: String,
    pub description: String,
}

impl ServerLink {
    pub fn web(&self) -> bool {
        self.href.starts_with("https://") || self.href.starts_with("http://")
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct LoginLink {
    pub url: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SignedInStatus {
    pub settings_links: Vec<ServerLink>,
    pub pages: Vec<PageRef>,
    pub fixed_sizes: bool,
    pub tcp_host: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct PageRef {
    pub extension: String,
    pub id: String,
    pub title: String,
    pub place: String,
    pub path: String,
    pub keywords: Vec<String>,
}

impl PageRef {
    pub fn path(&self) -> String {
        format!("/api/v1/pages/{}/{}", escape(&self.extension), escape(&self.id))
    }

    pub fn action_path(&self, action: &str) -> String {
        format!("{}/actions/{}", self.path(), escape(action))
    }
}

pub fn settings_pages(pages: Vec<PageRef>) -> Vec<PageRef> {
    pages
        .into_iter()
        .filter(|p| p.place == "settings" && !p.extension.is_empty() && !p.id.is_empty() && !p.title.trim().is_empty())
        .collect()
}

#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum Tone {
    Info,
    Success,
    Warning,
    Error,
    #[default]
    #[serde(other)]
    None,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct Page {
    pub extension: String,
    pub id: String,
    pub title: String,
    pub sections: Vec<PageSection>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageSection {
    pub title: String,
    pub note: String,
    pub tone: Tone,
    pub text: String,
    pub stats: Vec<PageStat>,
    pub table: Option<PageTable>,
    pub choices: Vec<PageChoice>,
    pub fields: Vec<PageField>,
    pub actions: Vec<PageAction>,
    pub footnote: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageStat {
    pub label: String,
    pub value: String,
    pub note: String,
    pub tone: Tone,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageTable {
    pub columns: Vec<PageColumn>,
    pub rows: Vec<PageTableRow>,
    pub empty: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageColumn {
    pub label: String,
    pub numeric: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageTableRow {
    pub cells: Vec<String>,
    pub href: String,
    pub strong: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageChoice {
    pub title: String,
    pub detail: String,
    pub points: Vec<String>,
    pub current: bool,
    pub action: Option<PageAction>,
}

#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum FieldKind {
    Email,
    Number,
    #[default]
    #[serde(other)]
    Text,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageField {
    pub name: String,
    pub label: String,
    pub kind: FieldKind,
    pub value: String,
    pub placeholder: String,
    pub required: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageAction {
    pub id: String,
    pub label: String,
    pub primary: bool,
    pub danger: bool,
    pub disabled: bool,
    pub confirm: String,
    pub values: std::collections::BTreeMap<String, String>,
}

impl PageAction {
    pub fn body<'a>(&self, fields: impl IntoIterator<Item = (&'a str, &'a str)>) -> serde_json::Value {
        let mut values = serde_json::Map::new();
        for (name, value) in fields {
            values.insert(name.to_string(), serde_json::Value::String(value.trim().to_string()));
        }
        for (name, value) in &self.values {
            values.insert(name.clone(), serde_json::Value::String(value.clone()));
        }
        serde_json::json!({ "values": values })
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct PageActionResult {
    pub message: String,
    pub tone: Tone,
    pub open: String,
}

impl PageActionResult {
    pub fn link(&self) -> Option<&str> {
        let open = self.open.trim();
        (open.starts_with("https://") || open.starts_with("http://")).then_some(open)
    }
}

impl ApiError {
    fn network(error: impl std::fmt::Display) -> Self {
        Self {
            status: 0,
            message: format!("Could not reach the ent server: {error}"),
            link: None,
            fits: None,
        }
    }

    pub fn unauthorized(&self) -> bool {
        self.status == 401
    }
}

impl std::fmt::Display for ApiError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.message)
    }
}

pub type ApiResult<T> = Result<T, ApiError>;

pub fn failure_message(action: &str, error: &ApiError) -> String {
    let message = error.message.trim();
    if error.status == 0 {
        return message.to_string();
    }
    if message.is_empty() {
        return format!("{action}.");
    }
    if message.starts_with(|c: char| c.is_ascii_lowercase()) { format!("{action}: {message}") } else { message.to_string() }
}

#[derive(Clone)]
pub struct Client {
    pub base: Arc<str>,
    token: Arc<str>,
    agent: ureq::Agent,
    stream_agent: ureq::Agent,
}

const STREAM_SILENCE_LIMIT: Duration = Duration::from_secs(65);

fn agent(timeout: Option<Duration>) -> ureq::Agent {
    agent_with(timeout, None)
}

fn agent_with(timeout: Option<Duration>, per_read: Option<Duration>) -> ureq::Agent {
    ureq::Agent::config_builder()
        .http_status_as_error(false)
        .timeout_global(timeout)
        .timeout_per_read(per_read)
        .timeout_connect(Some(Duration::from_secs(10)))
        .user_agent(concat!("ent-desktop/", env!("CARGO_PKG_VERSION")))
        .build()
        .into()
}

pub fn normalize_server(input: &str) -> String {
    let trimmed = input.trim().trim_end_matches('/');
    if trimmed.is_empty() {
        return String::new();
    }
    if trimmed.starts_with("http://") || trimmed.starts_with("https://") {
        trimmed.to_string()
    } else {
        format!("https://{trimmed}")
    }
}

pub fn host_of(url: &str) -> String {
    url.trim_start_matches("https://")
        .trim_start_matches("http://")
        .split('/')
        .next()
        .unwrap_or_default()
        .to_string()
}

pub fn escape(segment: &str) -> String {
    let mut out = String::with_capacity(segment.len());
    for byte in segment.bytes() {
        match byte {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(byte as char)
            }
            _ => out.push_str(&format!("%{byte:02X}")),
        }
    }
    out
}

fn read_response<T: DeserializeOwned>(
    response: ureq::http::Response<ureq::Body>,
) -> ApiResult<T> {
    let status = response.status().as_u16();
    let body = response
        .into_body()
        .into_with_config()
        .limit(64 << 20)
        .read_to_string()
        .map_err(ApiError::network)?;
    if !(200..300).contains(&status) {
        return Err(error_from(status, &body));
    }
    let text = if body.trim().is_empty() { "null" } else { &body };
    serde_json::from_str(text).map_err(|e| ApiError {
        status,
        message: format!("Unexpected answer from the server: {e}"),
        link: None,
        fits: None,
    })
}

fn error_from(status: u16, body: &str) -> ApiError {
    let parsed = serde_json::from_str::<ErrorBody>(body).ok();
    let link = parsed.as_ref().and_then(|e| e.link.clone()).filter(ServerLink::web);
    let message = parsed
        .map(|e| plain(e.error))
        .filter(|m| !m.is_empty())
        .unwrap_or_else(|| match status {
            401 => "Your sign-in expired. Sign in again.".to_string(),
            404 => "Not found".to_string(),
            _ if is_plain_message(body) => body.trim().to_string(),
            500.. => format!("The ent server had a problem ({status}). Try again in a moment."),
            _ => format!("Request failed ({status})"),
        });
    let fits = parsed_fits(body);
    ApiError { status, message, link, fits }
}

fn is_plain_message(text: &str) -> bool {
    let trimmed = text.trim();
    !trimmed.is_empty() && trimmed.chars().count() <= 300 && !trimmed.starts_with('<')
}

fn plain(message: String) -> String {
    if message.starts_with("no worker can take this sandbox") || message.starts_with("no other worker can take ") {
        return "There's no room for a sandbox this size right now. Stop a sandbox you aren't using, pick a smaller size, or try again in a few minutes.".to_string();
    }
    message
}

fn parsed_fits(body: &str) -> Option<Size> {
    #[derive(Deserialize)]
    struct Fits {
        fits: Option<Size>,
    }
    serde_json::from_str::<Fits>(body).ok().and_then(|f| f.fits)
}

#[derive(Deserialize)]
struct ErrorBody {
    #[serde(default)]
    error: String,
    #[serde(default)]
    link: Option<ServerLink>,
}

pub fn public_get<T: DeserializeOwned>(base: &str, path: &str) -> ApiResult<T> {
    let response = agent(Some(Duration::from_secs(15)))
        .get(format!("{base}{path}"))
        .call()
        .map_err(ApiError::network)?;
    read_response(response)
}

pub fn public_post<B: Serialize, T: DeserializeOwned>(base: &str, path: &str, body: &B) -> ApiResult<T> {
    let response = agent(Some(Duration::from_secs(15)))
        .post(format!("{base}{path}"))
        .send_json(body)
        .map_err(ApiError::network)?;
    read_response(response)
}

pub enum StreamEnd {
    Stopped,
    Closed,
}

impl Client {
    pub fn new(base: &str, token: &str) -> Self {
        Self {
            base: base.into(),
            token: token.into(),
            agent: agent(Some(Duration::from_secs(45))),
            stream_agent: agent_with(None, Some(STREAM_SILENCE_LIMIT)),
        }
    }

    pub fn token(&self) -> &str {
        &self.token
    }

    fn request(&self, method: http::Method, path: &str, body: Option<Vec<u8>>) -> ApiResult<http::Response<ureq::Body>> {
        let mut builder = http::Request::builder()
            .method(method)
            .uri(format!("{}{}", self.base, path))
            .header("Authorization", format!("Bearer {}", self.token))
            .header("Accept", "application/json");
        if body.is_some() {
            builder = builder.header("Content-Type", "application/json");
        }
        let request = builder
            .body(body.unwrap_or_default())
            .map_err(ApiError::network)?;
        self.agent.run(request).map_err(ApiError::network)
    }

    pub fn get<T: DeserializeOwned>(&self, path: &str) -> ApiResult<T> {
        read_response(self.request(http::Method::GET, path, None)?)
    }

    pub fn send<T: DeserializeOwned>(&self, method: http::Method, path: &str, body: Option<serde_json::Value>) -> ApiResult<T> {
        let bytes = body.map(|b| serde_json::to_vec(&b).unwrap_or_default());
        read_response(self.request(method, path, bytes)?)
    }

    pub fn post<T: DeserializeOwned>(&self, path: &str, body: serde_json::Value) -> ApiResult<T> {
        self.send(http::Method::POST, path, Some(body))
    }

    pub fn post_unit(&self, path: &str, body: serde_json::Value) -> ApiResult<()> {
        self.post::<serde_json::Value>(path, body).map(|_| ())
    }

    pub fn patch<T: DeserializeOwned>(&self, path: &str, body: serde_json::Value) -> ApiResult<T> {
        self.send(http::Method::PATCH, path, Some(body))
    }

    pub fn get_bytes(&self, path: &str) -> ApiResult<Vec<u8>> {
        let request = http::Request::builder()
            .method(http::Method::GET)
            .uri(if path.starts_with("http") { path.to_string() } else { format!("{}{}", self.base, path) })
            .header("Authorization", format!("Bearer {}", self.token))
            .body(Vec::new())
            .map_err(ApiError::network)?;
        let response = self.agent.run(request).map_err(ApiError::network)?;
        let status = response.status().as_u16();
        if !(200..300).contains(&status) {
            return Err(error_from(status, ""));
        }
        response.into_body().into_with_config().limit(64 << 20).read_to_vec().map_err(ApiError::network)
    }

    pub fn upload<T: DeserializeOwned>(&self, path: &str, bytes: Vec<u8>) -> ApiResult<T> {
        let request = http::Request::builder()
            .method(http::Method::POST)
            .uri(format!("{}{}", self.base, path))
            .header("Authorization", format!("Bearer {}", self.token))
            .header("Accept", "application/json")
            .header("Content-Type", "application/octet-stream")
            .body(bytes)
            .map_err(ApiError::network)?;
        read_response(self.agent.run(request).map_err(ApiError::network)?)
    }

    pub fn delete(&self, path: &str) -> ApiResult<()> {
        self.send::<serde_json::Value>(http::Method::DELETE, path, None).map(|_| ())
    }

    pub fn put<T: DeserializeOwned>(&self, path: &str, body: serde_json::Value) -> ApiResult<T> {
        self.send(http::Method::PUT, path, Some(body))
    }


    pub fn stream(
        &self,
        path: &str,
        stop: &AtomicBool,
        mut on_event: impl FnMut(&str, &str),
    ) -> ApiResult<StreamEnd> {
        let request = http::Request::builder()
            .method(http::Method::GET)
            .uri(format!("{}{}", self.base, path))
            .header("Authorization", format!("Bearer {}", self.token))
            .header("Accept", "text/event-stream")
            .body(Vec::new())
            .map_err(ApiError::network)?;
        let response = self.stream_agent.run(request).map_err(ApiError::network)?;
        let status = response.status().as_u16();
        if !(200..300).contains(&status) {
            return read_response::<serde_json::Value>(response).map(|_| StreamEnd::Closed);
        }
        let reader = response.into_body().into_with_config().limit(u64::MAX).reader();
        let mut reader = BufReader::with_capacity(1 << 16, reader);
        let mut event = String::new();
        let mut data = String::new();
        let mut line = String::new();
        loop {
            if stop.load(Ordering::Relaxed) {
                return Ok(StreamEnd::Stopped);
            }
            line.clear();
            let read = reader.read_line(&mut line).map_err(ApiError::network)?;
            if read == 0 {
                return Ok(StreamEnd::Closed);
            }
            let content = line.trim_end_matches(['\n', '\r']);
            if content.is_empty() {
                if !data.is_empty() || !event.is_empty() {
                    let name = if event.is_empty() { "message" } else { event.as_str() };
                    on_event(name, &data);
                }
                event.clear();
                data.clear();
            } else if let Some(rest) = content.strip_prefix("data:") {
                if !data.is_empty() {
                    data.push('\n');
                }
                data.push_str(rest.strip_prefix(' ').unwrap_or(rest));
            } else if let Some(rest) = content.strip_prefix("event:") {
                event = rest.trim().to_string();
            }
        }
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Status {
    pub version: String,
    pub setup_required: bool,
    pub authenticated: bool,
    pub base_url: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DeviceCode {
    pub code: String,
    pub user_code: String,
    pub verify_url: String,
    pub interval_ms: u64,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct DevicePoll {
    pub status: String,
    pub token: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Me {
    pub id: String,
    pub login: String,
    pub name: String,
    pub admin: bool,
    pub timezone: String,
    pub avatar_url: String,
    pub quota: Resources,
    pub usage: Resources,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Resources {
    pub cpus: u32,
    #[serde(rename = "memoryMB")]
    pub memory_mb: u32,
    #[serde(rename = "diskGB")]
    pub disk_gb: u32,
    pub sandboxes: u32,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Stats {
    pub uptime: f64,
    pub load1: f64,
    #[serde(rename = "memTotalMB")]
    pub mem_total_mb: f64,
    #[serde(rename = "memUsedMB")]
    pub mem_used_mb: f64,
    #[serde(rename = "diskTotalGB")]
    pub disk_total_gb: f64,
    #[serde(rename = "diskUsedGB")]
    pub disk_used_gb: f64,
    pub cpu: f64,
    pub desktop: bool,
    #[serde(deserialize_with = "null_as_default")]
    pub usage: Vec<UsageSample>,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct UsageSample {
    pub t: f64,
    pub cpu: f64,
    #[serde(rename = "memUsedMB")]
    pub mem_used_mb: f64,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Template {
    pub id: String,
    pub name: String,
    pub clean: bool,
    pub version: u32,
    pub state: String,
    pub error: String,
    pub source_name: String,
    pub setup: String,
    pub size: String,
    pub cpus: u32,
    #[serde(rename = "memoryMB")]
    pub memory_mb: u32,
    #[serde(rename = "diskGB")]
    pub disk_gb: u32,
    pub user_id: String,
    pub owner: String,
    pub updated_at: String,
    pub node_id: String,
    pub node_name: String,
    pub created_at: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct ClaudeStatus {
    pub configured: bool,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Worker {
    pub id: String,
    pub name: String,
    pub group: String,
    pub connected: bool,
    pub schedulable: bool,
    pub info: WorkerInfo,
    pub stats: WorkerStats,
    #[serde(rename = "allocMemoryMB")]
    pub alloc_memory_mb: i64,
    #[serde(rename = "reservedMemoryMB")]
    pub reserved_memory_mb: i64,
    #[serde(rename = "diskGrowthMB")]
    pub disk_growth_mb: i64,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct WorkerInfo {
    #[serde(rename = "memoryMB")]
    pub memory_mb: i64,
    #[serde(rename = "reservedDiskGB")]
    pub reserved_disk_gb: i64,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct WorkerStats {
    #[serde(rename = "diskFreeGB")]
    pub disk_free_gb: i64,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Repo {
    pub full_name: String,
    pub private: bool,
    pub description: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct EnvVar {
    pub key: String,
    pub secret: bool,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct UsageWindow {
    pub name: String,
    pub label: String,
    pub utilization: f64,
    pub resets_at: Option<String>,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct ClaudeUsage {
    pub status: String,
    pub windows: Vec<UsageWindow>,
    pub error: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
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

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct GitHubStatus {
    pub configured: bool,
    pub installed: bool,
    pub account: String,
    pub accounts: Vec<String>,
    pub install_url: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct ModelSetting {
    pub model: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct GitIdentity {
    pub name: String,
    pub email: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Integrations {
    pub github: GitHubStatus,
    pub claude: ClaudeStatus,
    pub session_model: ModelSetting,
    pub git: GitIdentity,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Port {
    pub port: u16,
    pub public: bool,
    pub url: String,
    pub tcp_port: u16,
    pub tcp_address: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ListeningPort {
    pub port: u16,
    pub address: String,
    pub process: String,
    pub serves_home: bool,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Sandbox {
    pub id: String,
    pub name: String,
    pub node_name: String,
    pub state: String,
    pub size: String,
    pub cpus: u32,
    #[serde(rename = "memoryMB")]
    pub memory_mb: u32,
    #[serde(rename = "diskGB")]
    pub disk_gb: u32,
    pub ports: Option<Vec<Port>>,
    pub error: String,
    pub created_at: String,
    pub started_at: Option<String>,
    pub admin: bool,
    pub worker_offline: bool,
    pub template: String,
    pub owner: String,
    pub user_id: String,
    pub access: String,
    #[serde(deserialize_with = "null_as_default")]
    pub repos: Vec<String>,
    pub forked_from: Option<ForkOrigin>,
    pub stop_reason: String,
    pub delete_at: Option<String>,
    pub delete_warning: bool,
    pub node_id: String,
    pub group: String,
    pub ip: String,
    pub tools: Option<std::collections::BTreeMap<String, bool>>,
    pub copied_bytes: u64,
    pub template_version: u32,
    pub setup: Option<SandboxSetup>,
    pub auto_stop: String,
    pub auto_stop_seconds: u64,
    pub auto_stop_from: String,
    pub idle_since: Option<String>,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SandboxSetup {
    pub command: String,
    pub state: String,
    pub log: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct ForkOrigin {
    pub id: String,
    pub name: String,
    pub deleted: bool,
}

impl Sandbox {
    pub fn running(&self) -> bool {
        self.state == "running"
    }

    pub fn busy(&self) -> bool {
        matches!(
            self.state.as_str(),
            "pending" | "creating" | "starting" | "stopping" | "moving" | "deleting"
        )
    }

    pub fn ports(&self) -> &[Port] {
        self.ports.as_deref().unwrap_or_default()
    }

    pub fn owned_by(&self, me: Option<&Me>) -> bool {
        let Some(me) = me else { return true };
        if !self.access.is_empty() {
            return false;
        }
        if !self.user_id.is_empty() {
            return self.user_id == me.id;
        }
        self.owner.is_empty() || self.owner == me.login
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Session {
    pub id: String,
    pub sandbox_id: String,
    pub sandbox_name: String,
    pub title: String,
    pub parent_id: String,
    pub cwd: String,
    pub first_prompt: String,
    pub last_prompt: String,
    pub last_message: String,
    pub model: String,
    pub subagent_model: String,
    pub started_at: String,
    pub updated_at: String,
    pub running: bool,
    pub working: bool,
    pub waiting: bool,
    pub waiting_for: String,
    pub sign_in: String,
    pub starting: bool,
    pub archived: bool,
    pub unread: bool,
    pub pending: u32,
    pub opened_at: String,
    pub parent_sandbox_id: String,
    pub secret: String,
    pub last_reply_at: String,
    pub attached: bool,
    pub origin: Option<SessionOrigin>,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionOrigin {
    pub kind: String,
    pub id: String,
    pub name: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionFolders {
    pub home: String,
    pub folders: Vec<String>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Upload {
    pub path: String,
}

pub fn session_for_link<'a>(sessions: &'a [Session], sandbox: &str, session_id: &str) -> Option<&'a Session> {
    let in_sandbox = |s: &&Session| s.sandbox_name == sandbox || s.sandbox_id == sandbox;
    if let Some(exact) = sessions.iter().filter(in_sandbox).find(|s| s.id == session_id) {
        return Some(exact);
    }
    if session_id.len() < 4 {
        return None;
    }
    let mut lengthened = sessions.iter().filter(in_sandbox).filter(|s| s.id.starts_with(session_id));
    match (lengthened.next(), lengthened.next()) {
        (Some(only), None) => Some(only),
        _ => None,
    }
}

impl Session {
    pub fn display_title(&self) -> &str {
        [&self.title, &self.first_prompt, &self.last_prompt]
            .into_iter()
            .map(|s| s.trim())
            .find(|s| !s.is_empty())
            .unwrap_or("Untitled session")
    }

    pub fn needs_you(&self) -> bool {
        self.running && (self.waiting || !self.sign_in.is_empty())
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionImage {
    pub media_type: String,
    pub size: u64,
    pub data: String,
    #[serde(rename = "ref")]
    pub reference: String,
    pub preview: bool,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct QueuedMessage {
    pub id: String,
    pub sandbox_id: String,
    pub claude_id: String,
    pub seq: i64,
    pub kind: String,
    pub author: String,
    pub text: String,
    pub mode: String,
    pub routine_name: String,
    pub reminder: bool,
    pub status: String,
    pub state_detail: String,
    pub source: String,
    pub created_at: String,
    pub error: String,
    pub route: String,
    pub priority: i64,
}

impl QueuedMessage {
    pub fn troubled(&self) -> bool {
        (self.status == "expired" || self.status == "failed") && self.kind == "person"
    }

    pub fn waiting(&self) -> bool {
        self.status == "pending" || self.status == "delivering"
    }

    pub fn pending(&self) -> bool {
        self.status == "pending"
    }

    pub fn interrupts(&self) -> bool {
        self.mode == "interrupt"
    }

    fn delivery_order(&self) -> (bool, i64, bool, i64) {
        (self.status != "delivering", -self.priority, self.kind != "person", self.seq)
    }

    pub fn tag(&self) -> Option<&'static str> {
        match (self.kind.as_str(), self.source.as_str()) {
            ("routine", _) if self.reminder => Some("reminder"),
            ("routine", _) => Some("routine"),
            ("slack", _) => Some("Slack"),
            ("api", _) | (_, "api") => Some("API"),
            (_, "cli") => Some("CLI"),
            _ => None,
        }
    }

    pub fn sender(&self) -> String {
        match self.kind.as_str() {
            "routine" if self.reminder => "reminder".into(),
            "routine" if !self.routine_name.is_empty() => format!("routine {}", self.routine_name),
            "routine" => "a routine".into(),
            "person" if self.author.is_empty() => "you".into(),
            "slack" => format!("Slack · {}", self.author),
            _ if self.author.is_empty() => "API".into(),
            _ => self.author.clone(),
        }
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct LoginField {
    pub name: String,
    pub label: String,
    pub kind: String,
    pub optional: bool,
    pub hint: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SavedLogin {
    pub id: String,
    pub site: String,
    pub username: String,
    pub has_totp: bool,
    pub fields: Vec<LoginField>,
    pub filled: Option<Vec<String>>,
    pub other_sites: Vec<String>,
    pub domains: Vec<String>,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SlashCommand {
    pub name: String,
    pub description: String,
    pub source: String,
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionShare {
    pub id: String,
    pub url: String,
    pub access: String,
}

pub fn already_gone_is_done(result: ApiResult<()>) -> ApiResult<()> {
    match result {
        Err(error) if error.status == 404 => Ok(()),
        other => other,
    }
}

pub fn waiting_in_order(messages: &[QueuedMessage]) -> Vec<QueuedMessage> {
    let mut waiting: Vec<QueuedMessage> = messages.iter().filter(|m| m.waiting()).cloned().collect();
    waiting.sort_by_key(|m| m.delivery_order());
    waiting
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MessageFrom {
    pub kind: String,
    pub sender: String,
    pub routine: String,
    pub message_id: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionEvent {
    pub id: String,
    pub time: String,
    pub kind: String,
    pub text: String,
    pub tool: String,
    pub input: String,
    pub tool_use_id: String,
    pub is_error: bool,
    pub truncated: bool,
    pub images: Vec<SessionImage>,
    pub removed: Vec<String>,
    pub from: Option<MessageFrom>,
    pub command: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct PromptOption {
    pub key: String,
    pub label: String,
    pub keys: Option<Vec<String>>,
    pub selected: bool,
    pub detail: String,
}

impl PromptOption {
    pub fn keys(&self) -> Vec<String> {
        match &self.keys {
            Some(keys) if !keys.is_empty() => keys.clone(),
            _ if self.key.chars().count() == 1 => vec![self.key.clone()],
            _ => Vec::new(),
        }
    }

    pub fn typed(&self) -> bool {
        let label = self.label.trim().to_lowercase();
        label.starts_with("type something") || label.starts_with("tell claude what to change")
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionPrompt {
    pub title: String,
    pub body: Vec<String>,
    pub question: String,
    pub closes_in: u32,
    pub options: Vec<PromptOption>,
    pub input: bool,
    pub screen: Vec<String>,
    pub draft: String,
    pub problem: String,
    pub links: Vec<String>,
    pub plan: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct LoginRequest {
    pub id: String,
    pub sandbox_id: String,
    pub sandbox_name: String,
    pub claude_id: String,
    pub site: String,
    pub reason: String,
    pub url: String,
    pub state: String,
    pub method: String,
    pub detail: String,
    pub failure: String,
    pub created_at: String,
    pub tool_use_id: String,
    pub domains: Vec<String>,
    pub fields: Vec<LoginField>,
    pub browser: String,
    pub terminals: Vec<String>,
    pub alternatives: Vec<String>,
    pub needs_access: Vec<String>,
    pub problem: String,
    pub app: String,
    pub updated_at: String,
}

impl LoginRequest {
    pub fn open(&self) -> bool {
        matches!(
            self.state.as_str(),
            "asking" | "signing_in" | "importing" | "verifying" | "failed"
        )
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SecretRequest {
    pub id: String,
    pub sandbox_id: String,
    pub sandbox_name: String,
    pub claude_id: String,
    pub name: String,
    pub reason: String,
    pub state: String,
    pub tool_use_id: String,
    pub saved_name: String,
    pub detail: String,
    pub updated_at: String,
}

impl SecretRequest {
    pub fn open(&self) -> bool {
        self.state == "asking"
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct AppRequest {
    pub id: String,
    pub kind: String,
    pub sandbox_id: String,
    pub sandbox_name: String,
    pub claude_id: String,
    pub app_name: String,
    pub account: String,
    pub reason: String,
    pub state: String,
    pub connect_url: String,
    pub error: String,
    pub tool_use_id: String,
    pub app_id: String,
    pub auth_kind: String,
    pub created_at: String,
    pub updated_at: String,
}

impl AppRequest {
    pub fn open(&self) -> bool {
        self.state == "asking"
    }

    pub fn pay(&self) -> bool {
        self.kind == "pay"
    }

    pub fn app_label(&self) -> String {
        if self.account.is_empty() {
            self.app_name.clone()
        } else {
            format!("{} ({})", self.app_name, self.account)
        }
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct SessionRef {
    pub sandbox_id: String,
    pub sandbox_name: String,
    pub claude_id: String,
    pub title: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Run {
    pub id: String,
    pub routine_id: String,
    pub routine_name: String,
    pub status: String,
    pub reason: String,
    pub outcome: String,
    pub summary: String,
    pub sandbox_name: String,
    pub session: Option<SessionRef>,
    pub manual: bool,
    pub created_at: String,
    pub started_at: Option<String>,
    pub finished_at: Option<String>,
    pub scheduled_for: Option<String>,
    pub state_detail: String,
    pub retry_at: Option<String>,
    pub attempt: u32,
    pub tries: u32,
    pub event: String,
}

impl Run {
    pub fn active(&self) -> bool {
        matches!(
            self.status.as_str(),
            "queued" | "starting" | "delivering" | "running"
        )
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Trigger {
    pub id: String,
    pub kind: String,
    pub describe: String,
    pub enabled: bool,
    pub at: Option<String>,
    pub cron: String,
    pub every: String,
    pub url: Option<String>,
    pub signed: bool,
    pub secret: Option<String>,
    pub next_fire_at: Option<String>,
    pub last_fire_at: Option<String>,
    pub repo: String,
    pub events: Vec<String>,
    pub branch: String,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "camelCase", default)]
pub struct Routine {
    pub id: String,
    pub name: String,
    pub title: String,
    pub reminder: bool,
    pub prompt: String,
    pub status: String,
    pub status_reason: String,
    pub describe: String,
    pub place_name: String,
    pub session: Option<SessionRef>,
    pub next_fire_at: Option<String>,
    pub last_run: Option<Run>,
    pub runs_today: u32,
    pub triggers: Vec<Trigger>,
    pub updated_at: String,
    pub action: String,
    pub place: Option<serde_json::Value>,
    pub session_opts: Option<serde_json::Value>,
    pub policy: Option<serde_json::Value>,
    pub timezone: String,
    pub owner: String,
    pub created_by: String,
    pub created_in: Option<SessionRef>,
    pub expires_at: Option<String>,
}

impl Routine {
    pub fn display_name(&self) -> &str {
        if self.title.trim().is_empty() {
            &self.name
        } else {
            &self.title
        }
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Size {
    pub name: String,
    pub cpus: u32,
    #[serde(rename = "memoryMB")]
    pub memory_mb: u32,
    #[serde(rename = "diskGB")]
    pub disk_gb: u32,
    pub price: String,
    pub default: bool,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct AccessUrl {
    pub url: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct ApiToken {
    pub id: String,
    pub name: String,
    pub prefix: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
pub struct LiveEvent {
    #[serde(rename = "type")]
    pub kind: String,
    pub sandbox: Option<Sandbox>,
    pub routine: Option<Routine>,
    pub run: Option<Run>,
    #[serde(rename = "loginRequest")]
    pub login_request: Option<LoginRequest>,
    #[serde(rename = "appRequest")]
    pub app_request: Option<AppRequest>,
    #[serde(rename = "secretRequest")]
    pub secret_request: Option<SecretRequest>,
    pub template: Option<Template>,
    pub message: Option<QueuedMessage>,
    pub deleted: String,
    #[serde(rename = "sandboxId")]
    pub sandbox_id: String,
}

fn null_as_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: serde::Deserializer<'de>,
    T: Default + Deserialize<'de>,
{
    Ok(Option::<T>::deserialize(deserializer)?.unwrap_or_default())
}

pub fn sandbox_path(id: &str) -> String {
    format!("/api/v1/sandboxes/{}", escape(id))
}

pub fn session_path(sandbox_id: &str, session_id: &str) -> String {
    format!("{}/sessions/{}", sandbox_path(sandbox_id), escape(session_id))
}

#[cfg(test)]
mod page_tests {
    use super::*;

    #[test]
    fn keeps_only_settings_pages() {
        let status: SignedInStatus = serde_json::from_str(
            r#"{"settingsLinks":[],"pages":[
                {"extension":"billing","id":"billing","title":"Billing","place":"settings","path":"/settings/x/billing/billing"},
                {"extension":"billing","id":"customers","title":"Customers","place":"admin","path":"/admin/x/billing/customers"},
                {"extension":"billing","id":"customer","title":"Billing","place":"admin-user"},
                {"extension":"help","id":"help","title":" ","place":"settings"}
            ]}"#,
        )
        .unwrap();
        let pages = settings_pages(status.pages);
        assert_eq!(pages.len(), 1);
        assert_eq!(pages[0].title, "Billing");
        assert_eq!(pages[0].path(), "/api/v1/pages/billing/billing");
        assert_eq!(pages[0].action_path("top-up"), "/api/v1/pages/billing/billing/actions/top-up");
    }

    #[test]
    fn status_without_pages_parses() {
        let status: SignedInStatus = serde_json::from_str(r#"{"version":"x"}"#).unwrap();
        assert!(status.pages.is_empty());
    }

    #[test]
    fn parses_a_whole_page() {
        let page: Page = serde_json::from_str(
            r#"{"extension":"billing","id":"billing","title":"Billing","sections":[
                {"title":"Balance","note":"Prepaid","tone":"warning","text":"Low **balance**",
                 "stats":[{"label":"Balance","value":"$4.20","tone":"warning"},{"label":"Plan","value":"Hobby"}],
                 "fields":[{"name":"email","label":"Invoice email","kind":"email","value":"a@b.c","required":true},{"name":"n","label":"N","kind":"weird"}],
                 "actions":[{"id":"top-up","label":"Add funds","primary":true,"confirm":"Sure?","values":{"amount":"20"}},{"id":"cancel","label":"Cancel","danger":true,"disabled":true}],
                 "footnote":"Charged monthly."},
                {"table":{"columns":[{"label":"Day"},{"label":"Cost","numeric":true}],"rows":[{"cells":["Mon","$1"],"href":"https://x.test/1"},{"cells":["Total","$1"],"strong":true}],"empty":"Nothing yet"}},
                {"choices":[{"title":"Team","detail":"$20","points":["8 CPUs"],"current":true,"action":{"id":"plan","label":"Switch","values":{"plan":"team"}}},{"title":"Free"}]},
                {"tone":"sparkly"}
            ]}"#,
        )
        .unwrap();
        assert_eq!(page.sections.len(), 4);
        let first = &page.sections[0];
        assert_eq!(first.tone, Tone::Warning);
        assert_eq!(first.stats[0].tone, Tone::Warning);
        assert_eq!(first.stats[1].tone, Tone::None);
        assert_eq!(first.fields[0].kind, FieldKind::Email);
        assert!(first.fields[0].required);
        assert_eq!(first.fields[1].kind, FieldKind::Text);
        assert!(first.actions[0].primary && !first.actions[0].danger);
        assert!(first.actions[1].danger && first.actions[1].disabled);
        assert_eq!(first.actions[0].values.get("amount").map(String::as_str), Some("20"));
        let table = page.sections[1].table.as_ref().unwrap();
        assert!(table.columns[1].numeric && !table.columns[0].numeric);
        assert!(table.rows[1].strong);
        assert_eq!(table.rows[0].href, "https://x.test/1");
        assert_eq!(table.empty, "Nothing yet");
        let choices = &page.sections[2].choices;
        assert!(choices[0].current);
        assert_eq!(choices[0].action.as_ref().unwrap().id, "plan");
        assert!(choices[1].action.is_none());
        assert_eq!(page.sections[3].tone, Tone::None);
    }

    #[test]
    fn action_body_merges_fields_and_keeps_the_extensions_values() {
        let action = PageAction { id: "save".into(), values: [("plan".to_string(), "team".to_string())].into(), ..Default::default() };
        let body = action.body([("email", " a@b.c "), ("plan", "free")]);
        assert_eq!(body, serde_json::json!({ "values": { "email": "a@b.c", "plan": "team" } }));
        assert_eq!(PageAction::default().body([]), serde_json::json!({ "values": {} }));
    }

    #[test]
    fn opens_only_web_links() {
        let result: PageActionResult = serde_json::from_str(r#"{"message":"Opening checkout","tone":"info","open":"https://pay.test/c/1"}"#).unwrap();
        assert_eq!(result.link(), Some("https://pay.test/c/1"));
        assert_eq!(result.tone, Tone::Info);
        let bad = PageActionResult { open: "file:///etc/passwd".into(), ..Default::default() };
        assert!(bad.link().is_none());
        assert!(PageActionResult::default().link().is_none());
    }
}

#[cfg(test)]
mod error_tests {
    use super::*;

    #[test]
    fn keeps_the_link_of_a_start_refusal() {
        let error = error_from(403, r#"{"error":"You are out of credit.","code":"start_refused","link":{"label":"Add funds","href":"https://billing.example.com/top-up"}}"#);
        assert_eq!(error.message, "You are out of credit.");
        let link = error.link.expect("link");
        assert_eq!(link.label, "Add funds");
        assert_eq!(link.href, "https://billing.example.com/top-up");
    }

    #[test]
    fn drops_links_that_are_not_web_pages() {
        let error = error_from(403, r#"{"error":"no","link":{"label":"Run","href":"file:///etc/passwd"}}"#);
        assert!(error.link.is_none());
    }

    #[test]
    fn says_no_room_without_naming_workers() {
        let error = error_from(503, r#"{"error":"no worker can take this sandbox: gcp-n2 has 0 MB memory free","fits":{"name":"custom","cpus":1,"memoryMB":2048,"diskGB":20}}"#);
        assert!(!error.message.contains("gcp-n2"));
        assert!(error.message.contains("no room"));
        assert_eq!(error.fits.map(|f| f.memory_mb), Some(2048));
    }

    #[test]
    fn plain_errors_have_no_link() {
        let error = error_from(500, "boom");
        assert_eq!(error.message, "boom");
        assert!(error.link.is_none());
    }
}

#[cfg(test)]
mod queued_message_tests {
    use super::*;

    #[test]
    fn deleting_what_is_already_gone_is_done() {
        let gone = ApiError { status: 404, message: "session not found".into(), link: None, fits: None };
        assert!(already_gone_is_done(Err(gone)).is_ok());
        let refused = ApiError { status: 403, message: "no".into(), link: None, fits: None };
        assert!(already_gone_is_done(Err(refused)).is_err());
    }

    fn message(id: &str, seq: i64, status: &str, mode: &str) -> QueuedMessage {
        QueuedMessage { id: id.into(), seq, status: status.into(), mode: mode.into(), kind: "person".into(), ..Default::default() }
    }

    #[test]
    fn turns_a_proxy_error_page_into_a_sentence() {
        assert_eq!(error_from(502, "<html><body>Bad Gateway</body></html>").message, "The ent server had a problem (502). Try again in a moment.");
        assert_eq!(error_from(400, &"x".repeat(400)).message, "Request failed (400)");
        assert_eq!(error_from(503, "upstream connect error").message, "upstream connect error");
        assert_eq!(error_from(409, r#"{"error":"name taken"}"#).message, "name taken");
    }

    #[test]
    fn orders_like_the_dashboard() {
        let list = vec![
            message("queued", 1, "pending", "queue"),
            message("done", 2, "delivered", "queue"),
            message("urgent", 3, "pending", "interrupt"),
            message("sending", 4, "delivering", "queue"),
            message("later", 5, "pending", "queue"),
        ];
        let ids: Vec<String> = waiting_in_order(&list).into_iter().map(|m| m.id).collect();
        assert_eq!(ids, ["sending", "queued", "urgent", "later"]);
    }

    #[test]
    fn orders_by_priority_then_people_before_routines() {
        let routine = QueuedMessage { kind: "routine".into(), ..message("routine", 1, "pending", "queue") };
        let urgent = QueuedMessage { kind: "routine".into(), priority: 1, ..message("urgent", 9, "pending", "queue") };
        let list = vec![routine, message("one", 3, "pending", "queue"), urgent, message("two", 5, "pending", "queue")];
        let ids: Vec<String> = waiting_in_order(&list).into_iter().map(|m| m.id).collect();
        assert_eq!(ids, ["urgent", "one", "two", "routine"]);
    }

    #[test]
    fn tags_messages_like_the_dashboard() {
        let mut m = message("a", 1, "pending", "queue");
        assert_eq!(m.tag(), None);
        m.source = "cli".into();
        assert_eq!(m.tag(), Some("CLI"));
        m.kind = "routine".into();
        assert_eq!(m.tag(), Some("routine"));
        m.reminder = true;
        assert_eq!(m.tag(), Some("reminder"));
    }

    #[test]
    fn describes_the_sender() {
        let mut m = message("a", 1, "pending", "queue");
        assert_eq!(m.sender(), "you");
        m.kind = "routine".into();
        m.routine_name = "nightly".into();
        assert_eq!(m.sender(), "routine nightly");
        m.reminder = true;
        assert_eq!(m.sender(), "reminder");
    }

    #[test]
    fn reads_the_live_event() {
        let event: LiveEvent = serde_json::from_str(r#"{"type":"message","message":{"id":"m1","sandboxId":"sb","claudeId":"c1","seq":7,"kind":"person","text":"hi","mode":"queue","status":"pending","createdAt":"2026-12-14T10:00:00Z"}}"#).unwrap();
        let message = event.message.unwrap();
        assert_eq!((message.claude_id.as_str(), message.seq, message.pending()), ("c1", 7, true));
    }
}

#[cfg(test)]
mod session_link_tests {
    use super::{session_for_link, Session};

    fn session(id: &str, sandbox: &str) -> Session {
        Session { id: id.into(), sandbox_id: format!("sb-{sandbox}"), sandbox_name: sandbox.into(), ..Default::default() }
    }

    #[test]
    fn a_link_with_the_start_of_a_session_id_opens_the_only_session_it_fits() {
        let sessions = vec![session("1a2b3c4d-aaaa", "box"), session("1a2b9999-bbbb", "box"), session("77ff0000-cccc", "other")];
        assert_eq!(session_for_link(&sessions, "box", "1a2b3c4d-aaaa").map(|s| s.id.as_str()), Some("1a2b3c4d-aaaa"));
        assert_eq!(session_for_link(&sessions, "box", "1a2b3c").map(|s| s.id.as_str()), Some("1a2b3c4d-aaaa"));
        assert_eq!(session_for_link(&sessions, "sb-box", "1a2b9").map(|s| s.id.as_str()), Some("1a2b9999-bbbb"));
        assert!(session_for_link(&sessions, "box", "1a2b").is_none());
        assert!(session_for_link(&sessions, "box", "1a2").is_none());
        assert!(session_for_link(&sessions, "box", "77ff").is_none());
    }
}

#[cfg(test)]
mod live_event_tests {
    use super::LiveEvent;

    #[test]
    fn reads_secret_requests_from_the_event_stream() {
        let event: LiveEvent = serde_json::from_str(r#"{"type":"secret_request","secretRequest":{"id":"sr_1","sandboxId":"sb","claudeId":"c","name":"TOKEN","state":"asking"}}"#).unwrap();
        let request = event.secret_request.unwrap();
        assert_eq!(request.name, "TOKEN");
        assert!(request.open());
    }

    #[test]
    fn reads_a_sign_in_event_whose_sandbox_has_no_repos() {
        let event: LiveEvent = serde_json::from_str(
            r#"{"type":"login_request","sandbox":{"id":"sb1","name":"claude-home","nodeId":"","state":"","repos":null,"ports":null,"tools":null,"userId":"u1"},"loginRequest":{"id":"lr1","sandboxId":"sb1","site":"github.com","state":"declined","failure":"Claude stopped waiting"}}"#,
        )
        .unwrap();
        let request = event.login_request.unwrap();
        assert_eq!(request.state, "declined");
        assert!(!request.open());
        assert!(event.sandbox.unwrap().repos.is_empty());
    }
}
