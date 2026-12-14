use std::path::PathBuf;
use std::sync::Arc;

const ICON_256: &[u8] = include_bytes!("../assets/app/icon-256.png");
const ICON_512: &[u8] = include_bytes!("../assets/app/icon-512.png");

pub fn window_icon() -> Option<Arc<image::RgbaImage>> {
    image::load_from_memory_with_format(ICON_256, image::ImageFormat::Png)
        .ok()
        .map(|decoded| Arc::new(decoded.to_rgba8()))
}

pub fn install_launcher_entry() {
    if cfg!(windows) {
        install_start_menu_shortcut();
        return;
    }
    if !cfg!(target_os = "linux") {
        return;
    }
    std::thread::spawn(|| {
        let Some(exe) = std::env::current_exe().ok().and_then(|p| p.canonicalize().ok()) else { return };
        if exe.components().any(|c| c.as_os_str() == "target") {
            return;
        }
        let Some(data) = std::env::var_os("XDG_DATA_HOME")
            .map(PathBuf::from)
            .or_else(|| std::env::var_os("HOME").map(|h| PathBuf::from(h).join(".local/share")))
        else {
            return;
        };
        let icon = data.join("icons/hicolor/512x512/apps/ent-desktop.png");
        if std::fs::read(&icon).ok().as_deref() != Some(ICON_512) {
            if let Some(parent) = icon.parent() {
                let _ = std::fs::create_dir_all(parent);
            }
            let _ = std::fs::write(&icon, ICON_512);
        }
        let exec = exe.to_string_lossy().replace('\\', "\\\\").replace('"', "\\\"");
        let entry = format!(
            "[Desktop Entry]\nType=Application\nName=ent\nComment=Your sandboxes and Claude sessions\nExec=\"{exec}\"\nIcon=ent-desktop\nTerminal=false\nCategories=Development;\nStartupWMClass=ent-desktop\n"
        );
        let path = data.join("applications/ent-desktop.desktop");
        if std::fs::read_to_string(&path).ok().as_deref() != Some(entry.as_str()) {
            if let Some(parent) = path.parent() {
                let _ = std::fs::create_dir_all(parent);
            }
            let _ = std::fs::write(&path, entry);
        }
    });
}

fn install_start_menu_shortcut() {
    std::thread::spawn(|| {
        let Some(exe) = std::env::current_exe().ok() else { return };
        if exe.components().any(|c| c.as_os_str() == "target") {
            return;
        }
        let Some(programs) = std::env::var_os("APPDATA").map(|a| PathBuf::from(a).join("Microsoft\\Windows\\Start Menu\\Programs")) else { return };
        let shortcut = programs.join("ent.lnk");
        let marker = crate::settings::config_dir().join("start-menu-shortcut");
        let target = exe.to_string_lossy().to_string();
        if shortcut.exists() && std::fs::read_to_string(&marker).ok().as_deref() == Some(target.as_str()) {
            return;
        }
        let quote = |value: &str| value.replace('\'', "''");
        let script = format!(
            "$s = (New-Object -ComObject WScript.Shell).CreateShortcut('{}'); $s.TargetPath = '{}'; $s.IconLocation = '{},0'; $s.Description = 'Your sandboxes and Claude sessions'; $s.Save()",
            quote(&shortcut.to_string_lossy()),
            quote(&target),
            quote(&target)
        );
        let mut command = std::process::Command::new("powershell.exe");
        command.args(["-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", &script]);
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            command.creation_flags(0x0800_0000);
        }
        if command.status().is_ok_and(|status| status.success()) {
            if let Some(parent) = marker.parent() {
                let _ = std::fs::create_dir_all(parent);
            }
            let _ = std::fs::write(&marker, target);
        }
    });
}
