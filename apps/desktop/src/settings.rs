use std::path::PathBuf;

use serde::{Deserialize, Serialize};

use crate::api::{Me, Routine, Sandbox, Session};

#[derive(Clone, Copy, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum ThemeChoice {
    #[default]
    System,
    Light,
    Dark,
}

#[derive(Clone, Copy, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum TokenOrigin {
    #[default]
    Browser,
    Cli,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct Settings {
    pub server: String,
    pub signed_in: bool,
    pub token_origin: TokenOrigin,
    pub theme: ThemeChoice,
    pub sidebar_hidden: bool,
    pub collapsed: Vec<String>,
    pub last_session: Option<(String, String)>,
    pub last_build: String,
    pub quiet: bool,
    pub last_model: Option<String>,
    pub last_subagent_model: Option<String>,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct Snapshot {
    pub server: String,
    pub me: Option<Me>,
    pub sandboxes: Vec<Sandbox>,
    pub sessions: Vec<Session>,
    pub routines: Vec<Routine>,
}

pub fn config_dir() -> PathBuf {
    if let Some(dir) = std::env::var_os("ENT_DESKTOP_CONFIG") {
        return PathBuf::from(dir);
    }
    let home = std::env::var_os("HOME")
        .or_else(|| std::env::var_os("USERPROFILE"))
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("."));
    if cfg!(target_os = "macos") {
        return home.join("Library/Application Support/ent-desktop");
    }
    if cfg!(target_os = "windows") {
        return std::env::var_os("APPDATA")
            .map(PathBuf::from)
            .unwrap_or(home)
            .join("ent-desktop");
    }
    std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .unwrap_or_else(|| home.join(".config"))
        .join("ent-desktop")
}

fn cache_dir() -> PathBuf {
    if cfg!(target_os = "linux") && std::env::var_os("ENT_DESKTOP_CONFIG").is_none() {
        if let Some(dir) = std::env::var_os("XDG_CACHE_HOME") {
            return PathBuf::from(dir).join("ent-desktop");
        }
        if let Some(home) = std::env::var_os("HOME") {
            return PathBuf::from(home).join(".cache/ent-desktop");
        }
    }
    config_dir()
}

fn read_json<T: for<'de> Deserialize<'de> + Default>(path: PathBuf) -> T {
    std::fs::read(path)
        .ok()
        .and_then(|bytes| serde_json::from_slice(&bytes).ok())
        .unwrap_or_default()
}

fn write_json<T: Serialize>(path: PathBuf, value: &T) {
    if let Some(parent) = path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    let Ok(bytes) = serde_json::to_vec(value) else {
        return;
    };
    let tmp = path.with_extension("tmp");
    if std::fs::write(&tmp, bytes).is_ok() {
        let _ = std::fs::rename(tmp, path);
    }
}

impl Settings {
    pub fn load() -> Self {
        read_json(config_dir().join("settings.json"))
    }

    pub fn save(&self) {
        let settings = self.clone();
        std::thread::spawn(move || write_json(config_dir().join("settings.json"), &settings));
    }
}

impl Snapshot {
    pub fn load() -> Self {
        read_json(cache_dir().join("snapshot.json"))
    }

    pub fn save(self) {
        std::thread::spawn(move || write_json(cache_dir().join("snapshot.json"), &self));
    }

    pub fn clear() {
        let _ = std::fs::remove_file(cache_dir().join("snapshot.json"));
    }
}

#[derive(Deserialize, Default)]
#[serde(default)]
pub struct CliConfig {
    pub url: String,
    pub token: String,
}

pub fn cli_config() -> Option<CliConfig> {
    let path = if let Some(path) = std::env::var_os("ENT_CONFIG") {
        PathBuf::from(path)
    } else {
        let base = std::env::var_os("XDG_CONFIG_HOME")
            .map(PathBuf::from)
            .or_else(|| {
                std::env::var_os("HOME")
                    .or_else(|| std::env::var_os("USERPROFILE"))
                    .map(|h| PathBuf::from(h).join(".config"))
            })?;
        base.join("ent").join("config.json")
    };
    let config: CliConfig = read_json(path);
    (!config.url.is_empty() && !config.token.is_empty()).then_some(config)
}
