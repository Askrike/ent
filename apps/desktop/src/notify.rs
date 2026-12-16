use std::process::{Command, Stdio};

pub fn send(title: &str, body: &str) {
    let (title, body) = (title.to_string(), body.to_string());
    std::thread::Builder::new()
        .name("ent-notify".into())
        .spawn(move || {
            if let Some(mut command) = command(&title, &body) {
                let _ = command.stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::null()).status();
            }
        })
        .ok();
}

#[cfg(target_os = "linux")]
fn command(title: &str, body: &str) -> Option<Command> {
    let mut command = Command::new("notify-send");
    command.args(["--app-name=ent", "--icon=ent-desktop", "--", title, body]);
    Some(command)
}

#[cfg(target_os = "macos")]
fn command(title: &str, body: &str) -> Option<Command> {
    let mut command = Command::new("osascript");
    command.args(["-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run", title, body]);
    Some(command)
}

#[cfg(target_os = "windows")]
const WINDOWS_TOAST: &str = r#"
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$title = [System.Security.SecurityElement]::Escape($env:ENT_NOTIFY_TITLE)
$body = [System.Security.SecurityElement]::Escape($env:ENT_NOTIFY_BODY)
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$title</text><text>$body</text></binding></visual></toast>")
$app = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($app).Show([Windows.UI.Notifications.ToastNotification]::new($xml))
"#;

#[cfg(target_os = "windows")]
fn command(title: &str, body: &str) -> Option<Command> {
    use std::os::windows::process::CommandExt;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    let mut command = Command::new("powershell.exe");
    command
        .args(["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", WINDOWS_TOAST])
        .env("ENT_NOTIFY_TITLE", title)
        .env("ENT_NOTIFY_BODY", body)
        .creation_flags(CREATE_NO_WINDOW);
    Some(command)
}

#[cfg(not(any(target_os = "linux", target_os = "macos", target_os = "windows")))]
fn command(_: &str, _: &str) -> Option<Command> {
    None
}

const BODY_LIMIT: usize = 180;

pub fn body(what: &str, sandbox: &str, detail: &str) -> String {
    let lead = format!("Claude {what} · {sandbox}");
    let detail = detail.split_whitespace().collect::<Vec<_>>().join(" ");
    if detail.is_empty() {
        return lead;
    }
    let chars: Vec<char> = detail.chars().collect();
    let detail = if chars.len() > BODY_LIMIT { format!("{}…", chars[..BODY_LIMIT - 1].iter().collect::<String>()) } else { detail };
    format!("{lead}\n{detail}")
}

#[derive(Clone, Copy, PartialEq, Eq)]
pub struct SessionMark {
    pub needs_you: bool,
    pub working: bool,
}

pub enum Alert {
    NeedsYou,
    Finished,
}

pub fn alert_for(before: SessionMark, now: SessionMark) -> Option<Alert> {
    if now.needs_you && !before.needs_you {
        return Some(Alert::NeedsYou);
    }
    if before.working && !now.working && !now.needs_you {
        return Some(Alert::Finished);
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    fn mark(needs_you: bool, working: bool) -> SessionMark {
        SessionMark { needs_you, working }
    }

    #[test]
    fn words_bodies_like_web_push() {
        assert_eq!(body("finished", "box", "  line one\n\nline   two "), "Claude finished · box\nline one line two");
        assert_eq!(body("needs you", "box", ""), "Claude needs you · box");
    }

    #[test]
    fn tells_when_claude_starts_waiting_or_finishes() {
        assert!(matches!(alert_for(mark(false, true), mark(true, false)), Some(Alert::NeedsYou)));
        assert!(matches!(alert_for(mark(false, true), mark(false, false)), Some(Alert::Finished)));
        assert!(alert_for(mark(false, false), mark(false, true)).is_none());
        assert!(alert_for(mark(true, false), mark(true, false)).is_none());
        assert!(alert_for(mark(true, false), mark(false, false)).is_none());
    }
}
