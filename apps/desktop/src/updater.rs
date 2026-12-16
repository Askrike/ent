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

pub const DEFAULT_FEED: &str = match option_env!("ENT_DESKTOP_UPDATE_URL") {
    Some(url) => url,
    None => "https://github.com/Askrike/ent/releases/download/desktop",
};

pub const MANIFEST: &str = "ent-desktop.json";

const MAC_BUNDLE: &str = "ent-desktop-macos.zip";

fn public_key() -> Option<&'static str> {
    option_env!("ENT_RELEASE_PUBLIC_KEY").map(str::trim).filter(|k| !k.is_empty())
}

pub fn feed() -> String {
    std::env::var("ENT_DESKTOP_UPDATE_URL")
        .ok()
        .map(|v| v.trim().to_string())
        .filter(|v| !v.is_empty())
        .unwrap_or_else(|| DEFAULT_FEED.to_string())
        .trim_end_matches('/')
        .to_string()
}

#[derive(serde::Deserialize, Debug, Default)]
#[serde(default)]
pub struct Manifest {
    pub build: String,
    pub date: String,
    pub files: std::collections::HashMap<String, ManifestFile>,
}

#[derive(serde::Deserialize, Debug, Default, Clone)]
#[serde(default)]
pub struct ManifestFile {
    pub sha256: String,
    pub size: u64,
}

impl Manifest {
    fn checksum(&self, name: &str) -> Result<Option<String>, String> {
        let Some(file) = self.files.get(name) else { return Ok(None) };
        let sum = file.sha256.trim().to_lowercase();
        if sum.len() != 64 || !sum.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Err(format!("the published checksum of {name} is malformed"));
        }
        Ok(Some(sum))
    }
}

fn fetch(agent: &ureq::Agent, url: &str, limit: u64) -> Result<Option<Vec<u8>>, String> {
    let response = agent.get(url).call().map_err(|e| format!("could not reach {}: {e}", crate::api::host_of(url)))?;
    if response.status().as_u16() == 404 {
        return Ok(None);
    }
    if !response.status().is_success() {
        return Err(format!("update check failed ({})", response.status()));
    }
    response.into_body().into_with_config().limit(limit).read_to_vec().map(Some).map_err(|e| e.to_string())
}

pub fn verify_signature(public_key: &str, name: &str, data: &[u8], signature: &[u8]) -> Result<String, String> {
    use base64::Engine as _;
    let engine = base64::engine::general_purpose::STANDARD;
    let invalid = || format!("the signature of {name} is missing or invalid");
    let key = engine.decode(public_key.trim()).map_err(|_| "the built-in release key is not base64".to_string())?;
    let text = std::str::from_utf8(signature).map_err(|_| invalid())?.trim();
    let (head, rest) = text.split_once('\n').ok_or_else(invalid)?;
    let version = head.strip_prefix("ent-release-v2 ").map(str::trim).filter(|v| !v.is_empty()).ok_or_else(invalid)?;
    let sig = engine.decode(rest.trim()).map_err(|_| invalid())?;
    let message = format!("ent-release-v2\n{name}\n{version}\n{}\n", hex(&Sha256::digest(data)));
    ring::signature::UnparsedPublicKey::new(&ring::signature::ED25519, key)
        .verify(message.as_bytes(), &sig)
        .map_err(|_| invalid())?;
    Ok(version.to_string())
}

fn manifest(agent: &ureq::Agent, feed: &str) -> Result<Option<Manifest>, String> {
    let Some(bytes) = fetch(agent, &format!("{feed}/{MANIFEST}"), 1 << 20)? else {
        return Ok(None);
    };
    if let Some(key) = public_key() {
        let signature = fetch(agent, &format!("{feed}/{MANIFEST}.sig"), 4096)?.ok_or_else(|| format!("the signature of {MANIFEST} is missing"))?;
        verify_signature(key, MANIFEST, &bytes, &signature)?;
    }
    serde_json::from_slice(&bytes).map(Some).map_err(|e| format!("could not read {MANIFEST}: {e}"))
}

pub fn check_and_install() -> Result<Outcome, String> {
    let Some(name) = asset_name() else {
        return Ok(Outcome::UpToDate);
    };
    let exe = current_exe().ok_or("cannot find the running app")?;
    let feed = feed();
    let agent = agent();
    let Some(manifest) = manifest(&agent, &feed)? else {
        return Ok(Outcome::UpToDate);
    };
    let Some(expected) = manifest.checksum(name)? else {
        return Ok(Outcome::UpToDate);
    };
    if manifest.build == BUILD || sha256_file(&exe).as_deref() == Some(expected.as_str()) {
        return Ok(Outcome::UpToDate);
    }
    if cfg!(target_os = "macos") {
        return install_mac_bundle(&agent, &feed, &manifest, &exe);
    }
    let url = format!("{feed}/{name}");
    let dir = exe.parent().ok_or("cannot find the app's folder")?;
    if !writable(dir) {
        return Ok(Outcome::Available(url));
    }
    let staged = dir.join(format!(".ent-desktop-update-{}", std::process::id()));
    let result = download(&agent, &url, &staged, &expected).and_then(|_| swap(&staged, &exe));
    if result.is_err() {
        let _ = std::fs::remove_file(&staged);
    }
    result.map(|_| Outcome::Installed)
}

fn install_mac_bundle(agent: &ureq::Agent, feed: &str, manifest: &Manifest, exe: &Path) -> Result<Outcome, String> {
    let url = format!("{feed}/{MAC_BUNDLE}");
    let Some(expected) = manifest.checksum(MAC_BUNDLE)? else {
        return Ok(Outcome::UpToDate);
    };
    let bundle = exe.ancestors().nth(3).filter(|p| p.extension().is_some_and(|e| e == "app")).map(Path::to_path_buf);
    let Some(bundle) = bundle else {
        return Ok(Outcome::Available(url));
    };
    let Some(dir) = bundle.parent().filter(|d| writable(d)) else {
        return Ok(Outcome::Available(url));
    };
    let pid = std::process::id();
    let zip = dir.join(format!(".ent-desktop-update-{pid}.zip"));
    let unpacked = dir.join(format!(".ent-desktop-update-{pid}"));
    let old = dir.join(format!(".ent-desktop-old-{pid}.app"));
    let result = (|| {
        download(agent, &url, &zip, &expected)?;
        let _ = std::fs::remove_dir_all(&unpacked);
        let status = std::process::Command::new("/usr/bin/ditto")
            .arg("-x")
            .arg("-k")
            .arg(&zip)
            .arg(&unpacked)
            .status()
            .map_err(|e| e.to_string())?;
        if !status.success() {
            return Err("could not unpack the update".to_string());
        }
        let fresh = unpacked.join("ent.app");
        if !fresh.join("Contents/MacOS/ent").is_file() {
            return Err("the update has no ent.app inside".to_string());
        }
        std::fs::rename(&bundle, &old).map_err(|e| e.to_string())?;
        if let Err(error) = std::fs::rename(&fresh, &bundle) {
            let _ = std::fs::rename(&old, &bundle);
            return Err(error.to_string());
        }
        Ok(())
    })();
    let _ = std::fs::remove_file(&zip);
    let _ = std::fs::remove_dir_all(&unpacked);
    let _ = std::fs::remove_dir_all(&old);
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

#[cfg(test)]
mod tests {
    use super::*;

    const KEY: &str = "6kpsY+KcUgq+9VB7Ey7F+ZVHdq6+vnuSQh7qaRRG0iw=";
    const SIGNATURE: &str = "ent-release-v2 v0.1.0-desktop.abc1234\ntfLxVFEDIBAFvybkW0I/kWjT+tifhlq3L9y7loP9/opwum2jWZYp4SyOtA8T2gv3zqb089T8GJYrjeK/1x4zAQ==\n";

    #[test]
    fn accepts_a_signature_from_ent_release_sign() {
        assert_eq!(verify_signature(KEY, MANIFEST, b"{}\n", SIGNATURE.as_bytes()).unwrap(), "v0.1.0-desktop.abc1234");
    }

    #[test]
    fn rejects_a_changed_file_name_or_signature() {
        assert!(verify_signature(KEY, MANIFEST, b"{ }\n", SIGNATURE.as_bytes()).is_err());
        assert!(verify_signature(KEY, "other.json", b"{}\n", SIGNATURE.as_bytes()).is_err());
        assert!(verify_signature(KEY, MANIFEST, b"{}\n", SIGNATURE.replace("desktop", "desktoq").as_bytes()).is_err());
        assert!(verify_signature(KEY, MANIFEST, b"{}\n", b"").is_err());
    }

    #[test]
    fn reads_the_manifest() {
        let manifest: Manifest = serde_json::from_str(r#"{"build":"abc1234","date":"2026-12-16 10:00","files":{"ent-desktop-linux-x86_64":{"sha256":"AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01AB01","size":3},"bad":{"sha256":"xyz"}}}"#).unwrap();
        assert_eq!(manifest.checksum("ent-desktop-linux-x86_64").unwrap().unwrap(), "ab01".repeat(16));
        assert!(manifest.checksum("missing").unwrap().is_none());
        assert!(manifest.checksum("bad").is_err());
    }
}
