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

#[cfg(not(any(target_os = "linux", target_os = "macos")))]
fn command(_: &str, _: &str) -> Option<Command> {
    None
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
    fn tells_when_claude_starts_waiting_or_finishes() {
        assert!(matches!(alert_for(mark(false, true), mark(true, false)), Some(Alert::NeedsYou)));
        assert!(matches!(alert_for(mark(false, true), mark(false, false)), Some(Alert::Finished)));
        assert!(alert_for(mark(false, false), mark(false, true)).is_none());
        assert!(alert_for(mark(true, false), mark(true, false)).is_none());
        assert!(alert_for(mark(true, false), mark(false, false)).is_none());
    }
}
