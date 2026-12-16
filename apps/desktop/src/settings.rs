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

#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(default)]
pub struct SavedServer {
    pub url: String,
    pub login: String,
    pub token_origin: TokenOrigin,
    pub last_session: Option<(String, String)>,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct Settings {
    pub server: String,
    pub servers: Vec<SavedServer>,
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
    pub last_sandbox: Option<String>,
    pub folders: std::collections::BTreeMap<String, String>,
    pub sort_by_opened: bool,
    pub open_families: Vec<String>,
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
        let mut settings: Self = read_json(config_dir().join("settings.json"));
        settings.migrate();
        settings
    }

    fn migrate(&mut self) {
        if self.signed_in && !self.server.is_empty() && self.saved(&self.server).is_none() {
            self.servers.push(SavedServer {
                url: self.server.clone(),
                login: String::new(),
                token_origin: self.token_origin,
                last_session: self.last_session.clone(),
            });
        }
    }

    pub fn saved(&self, url: &str) -> Option<&SavedServer> {
        self.servers.iter().find(|s| s.url == url)
    }

    pub fn remember_server(&mut self, url: &str, origin: TokenOrigin) {
        match self.servers.iter_mut().find(|s| s.url == url) {
            Some(saved) => saved.token_origin = origin,
            None => self.servers.push(SavedServer { url: url.to_string(), token_origin: origin, ..Default::default() }),
        }
    }

    pub fn forget_server(&mut self, url: &str) {
        self.servers.retain(|s| s.url != url);
    }

    pub fn set_last_session(&mut self, session: Option<(String, String)>) {
        if let Some(saved) = self.servers.iter_mut().find(|s| s.url == self.server) {
            saved.last_session = session.clone();
        }
        self.last_session = session;
    }

    pub fn set_login(&mut self, url: &str, login: &str) -> bool {
        match self.servers.iter_mut().find(|s| s.url == url) {
            Some(saved) if saved.login != login => {
                saved.login = login.to_string();
                true
            }
            _ => false,
        }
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_the_server_signed_in_before_servers_were_saved() {
        let mut settings: Settings = serde_json::from_str(r#"{"server":"https://ent.example.com","signed_in":true,"token_origin":"cli","last_session":["sb","ss"]}"#).unwrap();
        settings.migrate();
        assert_eq!(settings.servers.len(), 1);
        assert_eq!(settings.servers[0].url, "https://ent.example.com");
        assert_eq!(settings.servers[0].token_origin, TokenOrigin::Cli);
        assert_eq!(settings.servers[0].last_session, Some(("sb".into(), "ss".into())));
        settings.migrate();
        assert_eq!(settings.servers.len(), 1);
    }

    #[test]
    fn remembers_and_forgets_servers() {
        let mut settings = Settings::default();
        settings.remember_server("https://a.example", TokenOrigin::Browser);
        settings.remember_server("https://b.example", TokenOrigin::Browser);
        settings.remember_server("https://a.example", TokenOrigin::Cli);
        assert_eq!(settings.servers.len(), 2);
        assert_eq!(settings.saved("https://a.example").unwrap().token_origin, TokenOrigin::Cli);
        settings.server = "https://b.example".into();
        settings.set_last_session(Some(("x".into(), "y".into())));
        assert_eq!(settings.saved("https://b.example").unwrap().last_session, Some(("x".into(), "y".into())));
        assert!(settings.set_login("https://b.example", "karl"));
        assert!(!settings.set_login("https://b.example", "karl"));
        settings.forget_server("https://a.example");
        assert_eq!(settings.servers.len(), 1);
    }
}
