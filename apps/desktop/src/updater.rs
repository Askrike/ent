use std::fs::File;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::Duration;

use sha2::{Digest, Sha256};

pub enum Outcome {
    UpToDate,
    Installed,
    Available(String),
}

pub fn asset_name() -> Option<&'static str> {
    if cfg!(all(target_os = "linux", target_arch = "x86_64")) {
        Some("ent-desktop-linux-x86_64")
    } else if cfg!(all(target_os = "linux", target_arch = "aarch64")) {
        Some("ent-desktop-linux-aarch64")
    } else if cfg!(all(target_os = "windows", target_arch = "x86_64")) {
        Some("ent-desktop-windows-x86_64.exe")
    } else if cfg!(all(target_os = "windows", target_arch = "aarch64")) {
        Some("ent-desktop-windows-aarch64.exe")
    } else if cfg!(target_os = "macos") {
        Some("ent-desktop-macos-universal")
    } else {
        None
    }
}

static EXE: std::sync::OnceLock<Option<PathBuf>> = std::sync::OnceLock::new();

pub fn remember_exe() {
    EXE.get_or_init(|| std::env::current_exe().ok().and_then(|p| p.canonicalize().ok()));
}

fn current_exe() -> Option<PathBuf> {
    EXE.get_or_init(|| std::env::current_exe().ok().and_then(|p| p.canonicalize().ok())).clone()
}

pub fn enabled() -> bool {
    let off = std::env::var("ENT_DESKTOP_AUTO_UPDATE")
        .map(|v| matches!(v.trim().to_lowercase().as_str(), "0" | "off" | "false" | "no"))
        .unwrap_or(false);
    let from_build_tree = current_exe().is_some_and(|p| in_build_tree(&p));
    !off && !from_build_tree
}

fn sha256_file(path: &Path) -> Option<String> {
    let mut file = File::open(path).ok()?;
    let mut hasher = Sha256::new();
    let mut buffer = vec![0u8; 1 << 16];
    loop {
        let read = file.read(&mut buffer).ok()?;
        if read == 0 {
            break;
        }
        hasher.update(&buffer[..read]);
    }
    Some(hex(&hasher.finalize()))
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}

fn writable(dir: &Path) -> bool {
    let probe = dir.join(format!(".ent-desktop-probe-{}", std::process::id()));
    let ok = File::create(&probe).is_ok();
    let _ = std::fs::remove_file(&probe);
    ok
}

fn agent() -> ureq::Agent {
    ureq::Agent::config_builder()
        .http_status_as_error(false)
        .timeout_connect(Some(Duration::from_secs(10)))
        .user_agent(concat!("ent-desktop/", env!("CARGO_PKG_VERSION")))
        .build()
        .into()
}

pub fn check_and_install(server: &str) -> Result<Outcome, String> {
    let Some(name) = asset_name() else {
        return Ok(Outcome::UpToDate);
    };
    let exe = current_exe().ok_or("cannot find the running app")?;
    let url = format!("{server}/download/{name}");
    let agent = agent();
    let head = agent.head(&url).call().map_err(|e| e.to_string())?;
    if head.status().as_u16() == 404 {
        return Ok(Outcome::UpToDate);
    }
    if !head.status().is_success() {
        return Err(format!("update check failed ({})", head.status()));
    }
    let Some(expected) = head
        .headers()
        .get("etag")
        .and_then(|v| v.to_str().ok())
        .map(|v| v.trim_matches('"').to_lowercase())
        .filter(|v| v.len() == 64)
    else {
        return Ok(Outcome::UpToDate);
    };
    if sha256_file(&exe).as_deref() == Some(expected.as_str()) {
        return Ok(Outcome::UpToDate);
    }
    let dir = exe.parent().ok_or("cannot find the app's folder")?;
    if cfg!(target_os = "macos") || !writable(dir) {
        return Ok(Outcome::Available(url));
    }
    let staged = dir.join(format!(".ent-desktop-update-{}", std::process::id()));
    let result = download(&agent, &url, &staged, &expected).and_then(|_| swap(&staged, &exe));
    if result.is_err() {
        let _ = std::fs::remove_file(&staged);
    }
    result.map(|_| Outcome::Installed)
}

fn download(agent: &ureq::Agent, url: &str, to: &Path, expected: &str) -> Result<(), String> {
    let response = agent.get(url).call().map_err(|e| e.to_string())?;
    if !response.status().is_success() {
        return Err(format!("download failed ({})", response.status()));
    }
    let mut reader = response.into_body().into_with_config().limit(1 << 30).reader();
    let mut file = File::create(to).map_err(|e| e.to_string())?;
    let mut hasher = Sha256::new();
    let mut buffer = vec![0u8; 1 << 16];
    loop {
        let read = reader.read(&mut buffer).map_err(|e| e.to_string())?;
        if read == 0 {
            break;
        }
        hasher.update(&buffer[..read]);
        file.write_all(&buffer[..read]).map_err(|e| e.to_string())?;
    }
    file.sync_all().map_err(|e| e.to_string())?;
    if hex(&hasher.finalize()) != expected {
        return Err("the downloaded update did not match its checksum".into());
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        std::fs::set_permissions(to, std::fs::Permissions::from_mode(0o755)).map_err(|e| e.to_string())?;
    }
    Ok(())
}

fn swap(staged: &Path, exe: &Path) -> Result<(), String> {
    if cfg!(windows) {
        let old = exe.with_extension("old.exe");
        let _ = std::fs::remove_file(&old);
        std::fs::rename(exe, &old).map_err(|e| e.to_string())?;
        if let Err(error) = std::fs::rename(staged, exe) {
            let _ = std::fs::rename(&old, exe);
            return Err(error.to_string());
        }
        return Ok(());
    }
    std::fs::rename(staged, exe).map_err(|e| e.to_string())
}

pub fn relaunch() -> bool {
    let Some(exe) = current_exe() else { return false };
    std::process::Command::new(exe).args(std::env::args_os().skip(1)).spawn().is_ok()
}

pub const BUILD: &str = env!("ENT_BUILD_COMMIT");

pub fn version_label() -> String {
    let date = env!("ENT_BUILD_DATE");
    if date.is_empty() {
        format!("{} ({BUILD})", env!("CARGO_PKG_VERSION"))
    } else {
        format!("{} ({BUILD}, built {date} UTC)", env!("CARGO_PKG_VERSION"))
    }
}

pub fn in_build_tree(path: &std::path::Path) -> bool {
    path.components().any(|c| c.as_os_str().to_string_lossy().ends_with("target"))
}
