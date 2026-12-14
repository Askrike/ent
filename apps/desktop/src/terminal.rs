use std::path::PathBuf;
use std::process::{Command, Stdio};

fn find_cli() -> Option<PathBuf> {
    let names: &[&str] = if cfg!(windows) { &["ent.exe", "bat.exe"] } else { &["ent", "bat"] };
    let path = std::env::var_os("PATH")?;
    for name in names {
        for dir in std::env::split_paths(&path) {
            let candidate = dir.join(name);
            if candidate.is_file() {
                return Some(candidate);
            }
        }
    }
    None
}

fn spawn(program: &str, args: &[&str]) -> bool {
    Command::new(program)
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .is_ok()
}

fn shell_quote(value: &str) -> String {
    format!("'{}'", value.replace('\'', "'\\''"))
}

pub fn open(sandbox: &str) -> Result<String, String> {
    let cli = find_cli().ok_or_else(|| "the ent CLI is not installed".to_string())?;
    let cli = cli.to_string_lossy().to_string();
    let line = format!("{} ssh {}", shell_quote(&cli), shell_quote(sandbox));
    if cfg!(target_os = "macos") {
        let script = format!("tell application \"Terminal\" to do script \"{}\"\ntell application \"Terminal\" to activate", line.replace('\\', "\\\\").replace('"', "\\\""));
        return if spawn("osascript", &["-e", &script]) { Ok("Terminal.app, ent ssh".into()) } else { Err("could not start Terminal".into()) };
    }
    if cfg!(windows) {
        if spawn("wt.exe", &["new-tab", &cli, "ssh", sandbox]) {
            return Ok("Windows Terminal, ent ssh".into());
        }
        return if spawn("cmd.exe", &["/c", "start", "", &cli, "ssh", sandbox]) { Ok("ent ssh".into()) } else { Err("could not start a terminal".into()) };
    }
    if let Ok(term) = std::env::var("TERMINAL") {
        if spawn(&term, &["-e", &cli, "ssh", sandbox]) {
            return Ok(format!("{term}, ent ssh"));
        }
    }
    let candidates: [(&str, Vec<&str>); 8] = [
        ("x-terminal-emulator", vec!["-e", &cli, "ssh", sandbox]),
        ("gnome-terminal", vec!["--", &cli, "ssh", sandbox]),
        ("konsole", vec!["-e", &cli, "ssh", sandbox]),
        ("xfce4-terminal", vec!["-x", &cli, "ssh", sandbox]),
        ("kitty", vec![&cli, "ssh", sandbox]),
        ("alacritty", vec!["-e", &cli, "ssh", sandbox]),
        ("wezterm", vec!["start", "--", &cli, "ssh", sandbox]),
        ("xterm", vec!["-e", &cli, "ssh", sandbox]),
    ];
    for (program, args) in candidates {
        if spawn(program, &args) {
            return Ok(format!("{program}, ent ssh"));
        }
    }
    Err(format!("no terminal emulator found to run {line}"))
}
