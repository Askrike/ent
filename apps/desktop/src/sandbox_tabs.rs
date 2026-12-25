use gpui::{AnyElement, ClipboardItem, Context, Focusable, FontWeight, SharedString, Window, div, prelude::*, px};
use serde::Deserialize;
use serde_json::json;

use crate::api::{self, AccessUrl, Port, Sandbox};
use crate::input::{InputEvent, TextInput};
use crate::palette::Command;
use crate::parts;
use crate::sandbox_page::{SandboxTab, reachable};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
use crate::ui::{self, Icon, button};
use crate::workspace::Workspace;

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Memory {
    pub path: String,
    pub scope: String,
    pub name: String,
    pub description: String,
    #[serde(rename = "type")]
    pub kind: String,
    pub content: String,
    pub truncated: bool,
    pub updated_at: String,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MemoryProject {
    pub key: String,
    pub dir: String,
    pub active_at: Option<String>,
    #[serde(deserialize_with = "null_list")]
    pub memories: Vec<Memory>,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Memories {
    #[serde(deserialize_with = "null_list")]
    pub global: Vec<Memory>,
    #[serde(deserialize_with = "null_list")]
    pub projects: Vec<MemoryProject>,
}

fn null_list<'de, D: serde::Deserializer<'de>, T: Deserialize<'de>>(deserializer: D) -> Result<Vec<T>, D::Error> {
    Ok(Option::<Vec<T>>::deserialize(deserializer)?.unwrap_or_default())
}

fn short_path(path: &str) -> String {
    if path == "/home/user" {
        return "~".into();
    }
    match path.strip_prefix("/home/user/") {
        Some(rest) => format!("~/{rest}"),
        None => path.to_string(),
    }
}

fn file_name(path: &str) -> &str {
    path.rsplit('/').next().unwrap_or(path)
}

fn instruction(memory: &Memory) -> bool {
    memory.scope != "auto"
}

fn memory_title(memory: &Memory) -> String {
    if memory.scope == "auto" {
        if memory.kind == "index" {
            return "Index".into();
        }
        if !memory.name.is_empty() {
            return memory.name.clone();
        }
        return file_name(&memory.path).trim_end_matches(".md").to_string();
    }
    short_path(&memory.path)
}

fn memory_label(memory: &Memory) -> String {
    if memory.scope == "auto" && !memory.kind.is_empty() {
        return if memory.kind == "index" { "MEMORY.md".into() } else { crate::routines_page::upper_first(&memory.kind) };
    }
    match memory.scope.as_str() {
        "policy" => "Set by ent",
        "user" => "All projects",
        "project" => "Project",
        "local" => "Only this sandbox",
        "parent" => "Parent folder",
        _ => "Memory",
    }
    .into()
}

fn matches(memory: &Memory, query: &str) -> bool {
    let needle = query.trim().to_lowercase();
    if needle.is_empty() {
        return true;
    }
    [&memory.path, &memory.name, &memory.description, &memory.kind, &memory.content].iter().any(|f| f.to_lowercase().contains(&needle))
}

fn delete_target(memory: &Memory) -> Option<(String, String)> {
    if memory.scope != "auto" || memory.kind == "index" {
        return None;
    }
    let rest = memory.path.split("/.claude/projects/").nth(1)?;
    let (project, tail) = rest.split_once('/')?;
    let file = tail.strip_prefix("memory/")?;
    (!file.contains('/') && file.ends_with(".md")).then(|| (project.to_string(), file.to_string()))
}

const TCP_WARNING: &str = "Anyone with this address can connect, so protect the service itself, for example with a whitelist.";

fn base_url(port: &Port) -> String {
    port.url.split('?').next().unwrap_or_default().trim_end_matches('/').to_string()
}

const COMMON_PORTS: [u16; 6] = [3000, 5173, 8000, 8080, 4000, 5000];

fn placeholder_port(suggested: Option<u16>, hosted: &[Port]) -> Option<u16> {
    suggested.or_else(|| COMMON_PORTS.into_iter().find(|port| !hosted.iter().any(|p| p.port == *port)))
}

impl Workspace {
    pub fn sandbox_tab(&mut self, sandbox: &Sandbox, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        match self.sandbox_ui.tab {
            SandboxTab::Overview => div().into_any_element(),
            SandboxTab::Terminal => self.terminal_tab(sandbox, cx),
            SandboxTab::Desktop => {
                let view = self.render_desktop(&sandbox.id, window, cx);
                let theme = *cx.theme();
                div().h(px(640.)).w_full().rounded(px(10.)).overflow_hidden().border_1().border_color(theme.border).child(view).into_any_element()
            }
            SandboxTab::Ports => self.ports_tab(sandbox, window, cx),
            SandboxTab::Memory => self.memory_tab(sandbox, window, cx),
        }
    }

    fn not_running(&mut self, sandbox: &Sandbox, icon: Icon, what: &str, detail: String, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let stopped = sandbox.state == "stopped" || sandbox.state == "error";
        let title = if sandbox.worker_offline && sandbox.running() {
            format!("{} is offline", sandbox.node_name)
        } else if stopped {
            format!("{} is {}", sandbox.name, sandbox.state)
        } else {
            format!("{} is {}…", sandbox.name, sandbox.state)
        };
        let id = sandbox.id.clone();
        let offline = sandbox.worker_offline;
        let _ = what;
        ui::grouped(&theme)
            .p_8()
            .items_center()
            .gap_2()
            .child(ui::icon(icon, 24., theme.faint))
            .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title))
            .child(div().max_w(px(440.)).text_center().text_size(px(13.)).text_color(theme.muted).child(detail))
            .when(stopped && sandbox.access != "view", |d| {
                d.child(div().pt_2().child(button("tab-start", "Start sandbox").icon(Icon::Play).primary().disabled(offline).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StartSandbox(id.clone()), window, cx)))))
            })
            .into_any_element()
    }

    fn terminal_tab(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        if !sandbox.running() {
            let stopped = sandbox.state == "stopped" || sandbox.state == "error";
            let detail = if stopped && sandbox.worker_offline {
                format!("{} is offline. You can start {} once it is back.", if sandbox.node_name.is_empty() { "Its worker" } else { &sandbox.node_name }, sandbox.name)
            } else if stopped {
                "Start the sandbox to open the terminal.".into()
            } else {
                "The terminal connects automatically once the sandbox is running.".into()
            };
            return self.not_running(sandbox, Icon::Terminal, "terminal", detail, cx);
        }
        let copied = self.sandbox_ui.copied.clone().unwrap_or_default();
        let (open_id, browser_id) = (sandbox.id.clone(), sandbox.id.clone());
        let name = sandbox.name.clone();
        ui::grouped(&theme)
            .child(
                div()
                    .px_4()
                    .py_3()
                    .flex()
                    .items_center()
                    .gap_3()
                    .border_b_1()
                    .border_color(theme.border)
                    .child(ui::chip("Running", theme.success))
                    .child(div().flex_1().min_w_0().truncate().text_size(px(12.)).text_color(theme.faint).child("Shell in /home/user. It keeps running while you are away."))
                    .child(button("terminal-browser", "Open in browser").icon(Icon::External).small().on_click(cx.listener(move |this, _, _, cx| {
                        let name = this.store.read(cx).any_sandbox(&browser_id).map(|s| s.name.clone()).unwrap_or_default();
                        this.store.update(cx, |store, cx| store.open_dashboard(&format!("/sandboxes/{}?tab=terminal", api::escape(&name)), cx));
                    }))),
            )
            .child(
                div()
                    .p_6()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_3()
                    .child(ui::icon(Icon::Terminal, 26., theme.faint))
                    .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("The terminal opens in a window of its own"))
                    .child(div().max_w(px(460.)).text_center().text_size(px(13.)).text_color(theme.muted).child("It runs ent ssh in your computer’s terminal app, so copy, paste, scrollback and your own keyboard shortcuts work as usual."))
                    .child(button("terminal-open", "Open terminal").icon(Icon::Terminal).primary().shortcut("secondary-t").on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenTerminal(open_id.clone()), window, cx))))
                    .child(div().w(px(420.)).pt_2().child(self.copy_block("terminal-ssh", format!("ent ssh {name}"), &copied, cx))),
            )
            .into_any_element()
    }

    fn update_ports(&mut self, sandbox_id: &str, ports: Vec<Port>, cx: &mut Context<Self>) {
        let id = sandbox_id.to_string();
        self.store.update(cx, |store, cx| {
            if let Some(sandbox) = store.sandboxes.iter_mut().chain(store.shared_sandboxes.iter_mut()).find(|s| s.id == id) {
                let mut ports = ports;
                ports.sort_by_key(|p| p.port);
                sandbox.ports = Some(ports);
            }
            cx.notify();
        });
    }

    fn host_port(&mut self, sandbox_id: String, port: u16, public: bool, tcp: bool, done: impl FnOnce(&mut Workspace, Result<Port, String>, &mut Context<Workspace>) + 'static, cx: &mut Context<Self>) {
        let path = format!("{}/ports", api::sandbox_path(&sandbox_id));
        let task = parts::request(&self.store, cx, move |c| c.post::<Port>(&path, json!({ "port": port, "public": public, "tcp": tcp })));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                let result = match result {
                    Ok(hosted) => {
                        if !public {
                            this.sandbox_ui.signed.insert(port, hosted.url.clone());
                        }
                        let mut ports: Vec<Port> = this.store.read(cx).any_sandbox(&sandbox_id).map(|s| s.ports().to_vec()).unwrap_or_default();
                        ports.retain(|p| p.port != port);
                        ports.push(hosted.clone());
                        this.update_ports(&sandbox_id, ports, cx);
                        Ok(hosted)
                    }
                    Err(error) => Err(error.message),
                };
                done(this, result, cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn fresh_link(&mut self, sandbox_id: String, port: Port, then: impl FnOnce(&mut Workspace, String, &mut Context<Workspace>) + 'static, failure: &'static str, cx: &mut Context<Self>) {
        if port.public {
            then(self, port.url.clone(), cx);
            return;
        }
        let number = port.port;
        let path = format!("{}/ports/{}/url", api::sandbox_path(&sandbox_id), number);
        let task = parts::request(&self.store, cx, move |c| c.post::<AccessUrl>(&path, json!({})));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| match result {
                Ok(access) => {
                    this.sandbox_ui.signed.insert(number, access.url.clone());
                    then(this, access.url, cx);
                }
                Err(error) => this.store.update(cx, |store, cx| store.toast(format!("{failure} {number}"), Some(error.message), true, cx)),
            })
            .ok();
        })
        .detach();
    }

    fn ports_tab(&mut self, sandbox: &Sandbox, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        if self.sandbox_ui.port_input.is_none() {
            let input = cx.new(|cx| TextInput::new(cx, "3000"));
            let subscription = cx.subscribe(&input, |this: &mut Self, _, event: &InputEvent, cx| match event {
                InputEvent::Submit => {
                    let id = this.sandbox_ui.id.clone();
                    this.submit_port(id, cx);
                }
                _ => cx.notify(),
            });
            self.sandbox_ui.subscriptions.push(subscription);
            self.sandbox_ui.port_input = Some(input);
        }
        let mut ports: Vec<Port> = sandbox.ports().to_vec();
        ports.sort_by_key(|p| p.port);
        self.sandbox_ui.signed.retain(|number, _| ports.iter().any(|p| p.port == *number));
        let listening = self.store.read(cx).listening.get(&sandbox.id).cloned();
        let listening = listening.filter(|_| self.sandbox_ui.listening_loaded && reachable(sandbox));
        let detected: Vec<api::ListeningPort> = listening.iter().flatten().filter(|l| !ports.iter().any(|p| p.port == l.port)).cloned().collect();
        let suggested = detected.first().map(|l| l.port);
        let example = suggested.or_else(|| ports.last().map(|p| p.port)).unwrap_or(3000);
        let tcp_host = self.store.read(cx).tcp_host.clone();
        let public_flag = if self.sandbox_ui.port_public { " --public" } else { "" };
        let tcp_flag = if self.sandbox_ui.port_tcp && !tcp_host.is_empty() { " --tcp" } else { "" };
        let stopped = sandbox.state != "running";
        let copied = self.sandbox_ui.copied.clone().unwrap_or_default();
        let mut card = ui::grouped(&theme).child(
            div()
                .px_4()
                .py_3()
                .flex()
                .flex_col()
                .gap_1()
                .border_b_1()
                .border_color(theme.border)
                .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Hosted ports"))
                .child(parts::hint(
                    format!(
                        "Serve a port from inside the sandbox on its own URL. Private links carry a signed token that works for 7 days; public URLs are open to anyone.{}",
                        if tcp_host.is_empty() { "" } else { " A TCP address gives game servers, databases and other non-HTTP services a host:port that anyone who has it can connect to." }
                    ),
                    &theme,
                )),
        );
        if ports.is_empty() {
            let text = if stopped {
                "No ports hosted yet. Add one below; its link works once the sandbox is running."
            } else if !detected.is_empty() {
                "No ports hosted yet. Share a detected port below, or add one by number."
            } else {
                "No ports hosted yet. Add one below, or run this inside the sandbox:"
            };
            let mut empty = div().p_4().flex().flex_col().gap_3().child(div().text_size(px(13.)).text_color(theme.muted).child(text));
            if detected.is_empty() && !stopped {
                empty = empty.child(div().max_w(px(420.)).child(self.copy_block("ports-expose-empty", format!("expose {example}{public_flag}"), &copied, cx)));
            }
            card = card.child(empty);
        } else {
            card = card.child(
                div()
                    .px_4()
                    .py_2()
                    .flex()
                    .gap_3()
                    .text_size(px(11.5))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(theme.faint)
                    .border_b_1()
                    .border_color(theme.border)
                    .child(div().w(px(170.)).child("Port"))
                    .child(div().w(px(120.)).child("Access"))
                    .child(div().flex_1().child("URL")),
            );
            for (i, port) in ports.iter().enumerate() {
                let listener = listening.as_ref().and_then(|l| l.iter().find(|l| l.port == port.port).cloned());
                let link = if port.public { Some(port.url.clone()) } else { self.sandbox_ui.signed.get(&port.port).cloned() };
                let number = port.port;
                let id = sandbox.id.clone();
                let (toggle_id, copy_id, open_id, remove_id) = (id.clone(), id.clone(), id.clone(), id.clone());
                let (copy_port, open_port) = (port.clone(), port.clone());
                let (tcp_id, tcp_public) = (id.clone(), port.public);
                let tcp_address = port.tcp_address.clone();
                let offer_tcp = !tcp_host.is_empty() && tcp_address.is_empty();
                let busy = self.sandbox_ui.port_busy.contains(&number);
                let public = port.public != self.sandbox_ui.port_flipping.contains(&number);
                let copy_key = format!("port-{number}");
                let is_copied = copied == copy_key;
                card = card.child(
                    div()
                        .px_4()
                        .py_2()
                        .flex()
                        .items_center()
                        .gap_3()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .child(
                            div()
                                .w(px(170.))
                                .flex()
                                .flex_col()
                                .gap_1()
                                .child(
                                    div()
                                        .flex()
                                        .items_center()
                                        .gap_2()
                                        .min_w_0()
                                        .when(listening.is_some(), |d| d.child(ui::dot(if listener.is_some() { theme.success } else { theme.border_strong })))
                                        .child(div().font_family(MONO_FONT).text_size(px(13.)).text_color(theme.text).child(number.to_string()))
                                        .when_some(listener.as_ref().filter(|l| !l.process.is_empty()), |d, l| d.child(div().truncate().text_size(px(12.)).text_color(theme.muted).child(l.process.clone()))),
                                )
                                .when(listener.as_ref().is_some_and(|l| l.serves_home), |d| d.child(div().flex().child(parts::badge("Serves your home folder", theme.warning, &theme)))),
                        )
                        .child(
                            div()
                                .w(px(120.))
                                .flex()
                                .items_center()
                                .gap_2()
                                .child(parts::switch(("port-public", i), public, false, &theme).on_click(cx.listener(move |this, _, _, cx| {
                                    if this.sandbox_ui.port_busy.contains(&number) {
                                        return;
                                    }
                                    this.sandbox_ui.port_busy.insert(number);
                                    this.sandbox_ui.port_flipping.insert(number);
                                    this.host_port(
                                        toggle_id.clone(),
                                        number,
                                        !public,
                                        false,
                                        move |this, result, cx| {
                                            this.sandbox_ui.port_busy.remove(&number);
                                            this.sandbox_ui.port_flipping.remove(&number);
                                            this.store.update(cx, |store, cx| match result {
                                                Ok(_) => store.toast(format!("Port {number} is now {}", if public { "private" } else { "public" }), None, false, cx),
                                                Err(error) => store.toast("Could not change access", Some(error), true, cx),
                                            });
                                        },
                                        cx,
                                    );
                                    cx.notify();
                                })))
                                .child(div().flex().items_center().gap_1().text_size(px(12.)).text_color(if public { theme.link } else { theme.muted }).child(ui::icon(if public { Icon::Globe } else { Icon::Lock }, 11., if public { theme.link } else { theme.muted })).child(div().flex().flex_col().child(if public { "Public" } else { "Private" }).child(div().h_0().invisible().child(if public { "Private" } else { "Public" })))),
                        )
                        .child(
                            div()
                                .id(("port-url", i))
                                .flex_1()
                                .min_w_0()
                                .truncate()
                                .text_size(px(12.5))
                                .when(link.is_some(), |d| d.text_color(theme.link).cursor_pointer())
                                .when(link.is_none(), |d| d.font_family(MONO_FONT).text_color(theme.muted))
                                .child(base_url(port))
                                .when_some(link.clone(), |d, link| d.on_click(move |_, _, cx| cx.open_url(&link))),
                        )
                        .when(offer_tcp, |d| {
                            d.child(div().id(("port-tcp-tip", i)).tooltip(crate::transcript_items::tip("Give this port a public host:port address for services that do not speak HTTP, such as game servers")).child(
                                button(("port-tcp", i), "TCP address")
                                    .icon(Icon::Plus)
                                    .small()
                                    .disabled(busy)
                                    .on_click(cx.listener(move |this, _, _, cx| {
                                        if this.sandbox_ui.port_busy.contains(&number) {
                                            return;
                                        }
                                        this.sandbox_ui.port_busy.insert(number);
                                        this.host_port(
                                            tcp_id.clone(),
                                            number,
                                            tcp_public,
                                            true,
                                            move |this, result, cx| {
                                                this.sandbox_ui.port_busy.remove(&number);
                                                this.store.update(cx, |store, cx| match result {
                                                    Ok(hosted) => store.toast(format!("Port {number} is at {}", hosted.tcp_address), Some(TCP_WARNING.into()), false, cx),
                                                    Err(error) => store.toast(format!("Could not give port {number} a TCP address"), Some(error), true, cx),
                                                });
                                            },
                                            cx,
                                        );
                                        cx.notify();
                                    })),
                            ))
                        })
                        .child(button(("port-copy", i), if is_copied { "Copied" } else { "Copy link" }).icon(if is_copied { Icon::Check } else { Icon::Copy }).small().on_click(cx.listener(move |this, _, _, cx| {
                            let key = format!("port-{number}");
                            let private = !copy_port.public;
                            this.fresh_link(
                                copy_id.clone(),
                                copy_port.clone(),
                                move |this, url, cx| {
                                    cx.write_to_clipboard(ClipboardItem::new_string(url));
                                    this.flash_copied(key, cx);
                                    if private {
                                        this.store.update(cx, |store, cx| store.toast(format!("Copied the link to port {number}"), Some("It works for 7 days, until you stop hosting the port.".into()), false, cx));
                                    }
                                },
                                "Could not copy the link to port",
                                cx,
                            );
                        })))
                        .child(button(("port-open", i), "Open").icon(Icon::External).small().on_click(cx.listener(move |this, _, _, cx| {
                            this.fresh_link(open_id.clone(), open_port.clone(), |_, url, cx| cx.open_url(&url), "Could not open port", cx);
                        })))
                        .child(
                            ui::icon_button(("port-remove", i), Icon::Trash, &theme)
                                .tooltip(crate::transcript_items::tip(if !tcp_address.is_empty() {
                                    format!("Stop hosting and free {tcp_address}")
                                } else if public {
                                    "Stop hosting".to_string()
                                } else {
                                    "Stop hosting and revoke its links".to_string()
                                }))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    if this.sandbox_ui.port_busy.contains(&number) {
                                        return;
                                    }
                                    this.sandbox_ui.port_busy.insert(number);
                                    let path = format!("{}/ports/{}", api::sandbox_path(&remove_id), number);
                                    let task = parts::request(&this.store, cx, move |c| c.delete(&path));
                                    let sandbox_id = remove_id.clone();
                                    cx.spawn(async move |this, cx| {
                                        let result = task.await;
                                        this.update(cx, |this, cx| {
                                            this.sandbox_ui.port_busy.remove(&number);
                                            match result {
                                                Ok(()) => {
                                                    this.sandbox_ui.signed.remove(&number);
                                                    let ports: Vec<Port> = this.store.read(cx).any_sandbox(&sandbox_id).map(|s| s.ports().iter().filter(|p| p.port != number).cloned().collect()).unwrap_or_default();
                                                    this.update_ports(&sandbox_id, ports, cx);
                                                    this.store.update(cx, |store, cx| store.toast(format!("Stopped hosting port {number}"), None, false, cx));
                                                }
                                                Err(error) => this.store.update(cx, |store, cx| store.toast(format!("Could not stop hosting port {number}"), Some(error.message), true, cx)),
                                            }
                                            cx.notify();
                                        })
                                        .ok();
                                    })
                                    .detach();
                                    cx.notify();
                                })),
                        ),
                );
                if !tcp_address.is_empty() {
                    let copy_address = tcp_address.clone();
                    card = card.child(
                        div()
                            .px_4()
                            .pb_2()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(
                                div()
                                    .id(("port-tcp-badge", i))
                                    .tooltip(crate::transcript_items::tip("Anyone who has this address can connect, whatever the port’s access"))
                                    .flex()
                                    .items_center()
                                    .gap_1()
                                    .text_size(px(12.))
                                    .text_color(theme.link)
                                    .child(ui::icon(Icon::Globe, 11., theme.link))
                                    .child("Public TCP"),
                            )
                            .child(div().id(("port-tcp-copy-tip", i)).tooltip(crate::transcript_items::tip("Copy the TCP address")).child(button(("port-tcp-copy", i), tcp_address.clone()).icon(Icon::Copy).small().on_click(cx.listener(move |this, _, _, cx| {
                                cx.write_to_clipboard(ClipboardItem::new_string(copy_address.clone()));
                                let copied = format!("Copied {copy_address}");
                                this.store.update(cx, |store, cx| store.toast(copied, None, false, cx));
                            })))),
                    );
                }
            }
        }
        if !detected.is_empty() {
            let mut list = div().flex().flex_col().gap_1();
            for (i, candidate) in detected.iter().enumerate() {
                let number = candidate.port;
                let busy = self.sandbox_ui.port_busy.contains(&number);
                let id = sandbox.id.clone();
                list = list.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .py_1()
                        .child(ui::dot(theme.success))
                        .child(div().font_family(MONO_FONT).text_size(px(13.)).text_color(theme.text).child(number.to_string()))
                        .when(!candidate.process.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(candidate.process.clone())))
                        .when(candidate.serves_home, |d| d.child(parts::badge("Serves your home folder", theme.warning, &theme)))
                        .child(button(("port-share", i), "Share").icon(Icon::Lock).small().disabled(busy).on_click(cx.listener(move |this, _, _, cx| {
                            this.sandbox_ui.port_busy.insert(number);
                            this.host_port(
                                id.clone(),
                                number,
                                false,
                                false,
                                move |this, result, cx| {
                                    this.sandbox_ui.port_busy.remove(&number);
                                    this.store.update(cx, |store, cx| match result {
                                        Ok(_) => store.toast(format!("Sharing port {number}"), Some("Only people with the signed link can open it. Copy it from the table.".into()), false, cx),
                                        Err(error) => store.toast(format!("Could not share port {number}"), Some(error), true, cx),
                                    });
                                },
                                cx,
                            );
                            cx.notify();
                        }))),
                );
            }
            card = card.child(
                div()
                    .px_4()
                    .py_3()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .border_t_1()
                    .border_color(theme.border)
                    .child(div().flex().items_baseline().gap_2().child(parts::label("Detected", &theme)).child(parts::hint("Listening inside the sandbox, not shared yet", &theme)))
                    .child(list),
            );
        }
        if stopped && !ports.is_empty() {
            card = card.child(div().px_4().py_3().border_t_1().border_color(theme.border).child(parts::hint(
                format!("{} is {}. {} again once it is running.", sandbox.name, sandbox.state, if ports.len() == 1 { "Its link opens" } else { "Their links open" }),
                &theme,
            )));
        }
        let input = self.sandbox_ui.port_input.clone().expect("port input");
        input.update(cx, |input, cx| input.set_placeholder(placeholder_port(suggested, &ports).map(|p| p.to_string()).unwrap_or_default(), cx));
        let focused = input.read(cx).focus_handle(cx).is_focused(window);
        let submit_id = sandbox.id.clone();
        let public = self.sandbox_ui.port_public;
        card = card.child(
            div()
                .px_4()
                .py_3()
                .flex()
                .items_end()
                .gap_3()
                .border_t_1()
                .border_color(theme.border)
                .bg(theme.field.opacity(0.4))
                .child(div().w(px(140.)).flex().flex_col().gap_1p5().child(parts::label("Port", &theme)).child(crate::modals::field(&input, focused, false, &theme).font_family(MONO_FONT)))
                .child(
                    div()
                        .h(px(38.))
                        .flex()
                        .items_center()
                        .gap_2()
                        .child(parts::switch("port-make-public", public, false, &theme).on_click(cx.listener(|this, _, _, cx| {
                            this.sandbox_ui.port_public = !this.sandbox_ui.port_public;
                            cx.notify();
                        })))
                        .child(div().text_size(px(13.)).text_color(theme.text).child("Public")),
                )
                .when(!tcp_host.is_empty(), |d| {
                    d.child(
                        div()
                            .id("port-make-tcp-row")
                            .tooltip(crate::transcript_items::tip("Also give it a public host:port address for game servers, databases and anything else that does not speak HTTP"))
                            .h(px(38.))
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(parts::switch("port-make-tcp", self.sandbox_ui.port_tcp, false, &theme).on_click(cx.listener(|this, _, _, cx| {
                                this.sandbox_ui.port_tcp = !this.sandbox_ui.port_tcp;
                                cx.notify();
                            })))
                            .child(div().text_size(px(13.)).text_color(theme.text).child("TCP address")),
                    )
                })
                .child(div().h(px(38.)).flex().items_center().child(button("port-host", "Host port").icon(Icon::Plus).primary().disabled(self.sandbox_ui.port_pending).on_click(cx.listener(move |this, _, _, cx| this.submit_port(submit_id.clone(), cx))))),
        );
        let mut column = div().flex().flex_col().gap_4().child(card);
        if let Some(error) = self.sandbox_ui.port_error.clone() {
            column = column.child(div().text_size(px(12.5)).text_color(theme.danger).child(error));
        }
        column
            .child(
                ui::grouped(&theme).child(
                    div()
                        .p_4()
                        .flex()
                        .gap_4()
                        .child(div().flex_1().min_w_0().flex().flex_col().gap_1p5().child(parts::label("From your machine", &theme)).child(self.copy_block("ports-host-cli", format!("ent host {} {example}{public_flag}{tcp_flag}", sandbox.name), &copied, cx)))
                        .child(div().flex_1().min_w_0().flex().flex_col().gap_1p5().child(parts::label("Inside the sandbox", &theme)).child(self.copy_block("ports-expose", format!("expose {example}{public_flag}{tcp_flag}"), &copied, cx))),
                ),
            )
            .into_any_element()
    }

    fn submit_port(&mut self, sandbox_id: String, cx: &mut Context<Self>) {
        let Some(input) = self.sandbox_ui.port_input.clone() else { return };
        let typed = input.read(cx).text().trim().to_string();
        let suggested = self
            .store
            .read(cx)
            .listening
            .get(&sandbox_id)
            .and_then(|l| l.iter().find(|l| !self.store.read(cx).any_sandbox(&sandbox_id).is_some_and(|s| s.ports().iter().any(|p| p.port == l.port))).map(|l| l.port));
        let port = if typed.is_empty() { suggested } else { typed.parse::<u16>().ok().filter(|p| *p > 0) };
        let Some(port) = port else {
            self.sandbox_ui.port_error = Some("Enter a port number from 1 to 65535.".into());
            cx.notify();
            return;
        };
        let tcp = self.sandbox_ui.port_tcp && !self.store.read(cx).tcp_host.is_empty();
        let existing = self.store.read(cx).any_sandbox(&sandbox_id).and_then(|s| s.ports().iter().find(|p| p.port == port).map(|p| (p.public, p.tcp_address.is_empty())));
        if let Some((existing_public, no_tcp)) = existing {
            if !(tcp && no_tcp) {
                self.sandbox_ui.port_public = false;
                self.sandbox_ui.port_tcp = false;
                self.sandbox_ui.port_error = None;
                if let Some(input) = self.sandbox_ui.port_input.clone() {
                    input.update(cx, |input, cx| input.set_text("", cx));
                }
                let detail = if existing_public { "It is public. Change that with its switch in the table." } else { "Its signed link has not changed. Copy it from the table." };
                self.store.update(cx, |store, cx| store.toast(format!("Port {port} is already hosted"), Some(detail.into()), false, cx));
                return;
            }
        }
        let public = existing.map(|(existing_public, _)| existing_public).unwrap_or(self.sandbox_ui.port_public);
        self.sandbox_ui.port_pending = true;
        self.sandbox_ui.port_error = None;
        self.host_port(
            sandbox_id,
            port,
            public,
            tcp,
            move |this, result, cx| {
                this.sandbox_ui.port_pending = false;
                match result {
                    Ok(hosted) => {
                        this.sandbox_ui.port_public = false;
                        this.sandbox_ui.port_tcp = false;
                        if let Some(input) = this.sandbox_ui.port_input.clone() {
                            input.update(cx, |input, cx| input.set_text("", cx));
                        }
                        this.store.update(cx, |store, cx| {
                            if hosted.tcp_address.is_empty() {
                                store.toast(format!("Hosting port {port}"), Some(if public { "Anyone with the URL can open it.".into() } else { "Only people with the signed link can open it.".into() }), false, cx)
                            } else {
                                store.toast(format!("Port {port} is at {}", hosted.tcp_address), Some(TCP_WARNING.into()), false, cx)
                            }
                        });
                    }
                    Err(error) => this.sandbox_ui.port_error = Some(error),
                }
            },
            cx,
        );
        cx.notify();
    }

    pub fn load_memories(&mut self, force: bool, cx: &mut Context<Self>) {
        let id = self.sandbox_ui.id.clone();
        if !self.store.read(cx).any_sandbox(&id).is_some_and(reachable) {
            return;
        }
        if !force && self.sandbox_ui.memories_for.as_deref() == Some(id.as_str()) {
            return;
        }
        self.sandbox_ui.memories_for = Some(id.clone());
        self.sandbox_ui.memories_loading = true;
        let path = format!("{}/memories", api::sandbox_path(&id));
        let task = parts::request(&self.store, cx, move |c| c.get::<Memories>(&path));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if this.sandbox_ui.id != id {
                    return;
                }
                this.sandbox_ui.memories_loading = false;
                match result {
                    Ok(memories) => {
                        this.sandbox_ui.memories = Some(memories);
                        this.sandbox_ui.memories_error = None;
                    }
                    Err(error) => this.sandbox_ui.memories_error = Some(error.message),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn memory_item(&mut self, section: &str, memory: &Memory, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let key = format!("{section}:{}", memory.path);
        let open = self.sandbox_ui.memory_open.contains(&key);
        let title = memory_title(memory);
        let mut item = div().flex().flex_col().border_t_1().border_color(theme.border).child(
            div()
                .id(SharedString::from(format!("memory-{key}")))
                .px_4()
                .py_2p5()
                .flex()
                .items_start()
                .gap_2p5()
                .cursor_pointer()
                .hover(|s| s.bg(theme.hover))
                .on_click(cx.listener(move |this, _, _, cx| {
                    if !this.sandbox_ui.memory_open.remove(&key) {
                        this.sandbox_ui.memory_open.insert(key.clone());
                    }
                    cx.notify();
                }))
                .child(div().pt(px(2.)).child(ui::icon(if instruction(memory) { Icon::File } else { Icon::Bot }, 14., theme.muted)))
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .flex_col()
                        .gap_0p5()
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .child(div().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).when(instruction(memory), |d| d.font_family(MONO_FONT)).child(title.clone()))
                                .child(parts::badge(memory_label(memory), if memory.scope == "policy" { theme.link } else { theme.muted }, theme)),
                        )
                        .when(!memory.description.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(memory.description.clone()))),
                )
                .child(div().flex_none().text_size(px(12.)).text_color(theme.faint).child(parts::time_ago(&memory.updated_at))),
        );
        if open {
            let mut body = div().px_4().pb_3().pl(px(40.)).flex().flex_col().gap_2();
            if memory.scope == "policy" {
                body = body.child(parts::hint("ent writes this file when the sandbox starts, so changes to it do not last. Put your own instructions in ~/.claude/CLAUDE.md instead.", theme));
            }
            if memory.content.trim().is_empty() {
                body = body.child(div().text_size(px(13.)).text_color(theme.muted).child("This file is empty."));
            } else {
                let mut text = div().flex().flex_col().gap_2().text_size(px(13.)).text_color(theme.text);
                for (block_ix, block) in crate::markdown::parse(&memory.content).iter().enumerate() {
                    text = text.child(crate::transcript::render_block(300_000, block_ix, block, theme));
                }
                body = body.child(text);
            }
            if memory.truncated {
                body = body.child(parts::hint("Only the first 256 KB of this file is shown.", theme));
            }
            let target = delete_target(memory);
            body = body.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0().truncate().font_family(MONO_FONT).text_size(px(11.5)).text_color(theme.faint).child(memory.path.clone()))
                    .when_some(target, |d, (project, file)| {
                        let id = self.sandbox_ui.id.clone();
                        let title = title.clone();
                        d.child(button(SharedString::from(format!("memory-delete-{}", memory.path)), "Delete").icon(Icon::Trash).small().ghost().danger(true).on_click(cx.listener(move |this, _, window, cx| {
                            let (id, project, file, title) = (id.clone(), project.clone(), file.clone(), title.clone());
                            this.confirm(
                                format!("Delete {title}?"),
                                "Claude forgets this in new sessions. The file is removed from the sandbox along with its line in MEMORY.md, and it cannot be restored.",
                                "Delete memory",
                                true,
                                move |this, _, cx| {
                                    let path = format!("{}/memories", api::sandbox_path(&id));
                                    let task = parts::request(&this.store, cx, move |c| c.send::<serde_json::Value>(ureq::http::Method::DELETE, &path, Some(json!({ "project": project, "file": file }))));
                                    cx.spawn(async move |this, cx| {
                                        let result = task.await;
                                        this.update(cx, |this, cx| {
                                            this.store.update(cx, |store, cx| match result {
                                                Ok(_) => store.toast(format!("Deleted {title}"), Some("Claude will not see it in new sessions. Sessions already running keep what they read at the start.".into()), false, cx),
                                                Err(error) => store.toast(format!("Could not delete {title}"), Some(error.message), true, cx),
                                            });
                                            this.load_memories(true, cx);
                                        })
                                        .ok();
                                    })
                                    .detach();
                                },
                                window,
                                cx,
                            );
                        })))
                    }),
            );
            item = item.child(body);
        }
        item.into_any_element()
    }

    fn memory_project(&mut self, project: &MemoryProject, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let memories = project.memories.iter().filter(|m| m.scope == "auto" && m.kind != "index").count();
        let instructions = project.memories.iter().filter(|m| instruction(m)).count();
        let mut hint = if memories > 0 { format!("{memories} {}", if memories == 1 { "memory" } else { "memories" }) } else { "No memories yet".into() };
        if instructions > 0 {
            hint.push_str(&format!(" · {instructions} CLAUDE.md {}", if instructions == 1 { "file" } else { "files" }));
        }
        if let Some(active) = &project.active_at {
            hint.push_str(&format!(" · last session {}", parts::time_ago(active)));
        }
        let mut card = ui::grouped(theme).child(
            div()
                .px_4()
                .py_3()
                .flex()
                .flex_col()
                .gap_0p5()
                .child(div().flex().items_center().gap_1p5().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(ui::icon(Icon::Folder, 15., theme.muted)).child(div().font_family(MONO_FONT).child(if project.dir.is_empty() { project.key.clone() } else { short_path(&project.dir) })))
                .child(parts::hint(hint, theme)),
        );
        for memory in &project.memories {
            card = card.child(self.memory_item(&project.key, memory, theme, cx));
        }
        card.into_any_element()
    }

    fn memory_tab(&mut self, sandbox: &Sandbox, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        if !reachable(sandbox) {
            let stopped = sandbox.state == "stopped" || sandbox.state == "error";
            let detail = if sandbox.worker_offline {
                "Claude’s memories are files inside the sandbox, so its worker has to be online and the sandbox running to read them."
            } else if stopped {
                "Claude’s memories are files inside the sandbox. Start it to read them."
            } else {
                "Claude’s memories are files inside the sandbox. They show once it is running."
            };
            return self.not_running(sandbox, Icon::Bot, "memories", detail.into(), cx);
        }
        self.load_memories(false, cx);
        if self.sandbox_ui.memory_query.is_none() {
            let input = cx.new(|cx| TextInput::new(cx, "Search memories"));
            let subscription = cx.subscribe(&input, |_: &mut Self, _, _: &InputEvent, cx| cx.notify());
            self.sandbox_ui.subscriptions.push(subscription);
            self.sandbox_ui.memory_query = Some(input);
        }
        let Some(listing) = self.sandbox_ui.memories.clone() else {
            return match self.sandbox_ui.memories_error.clone() {
                Some(error) => ui::grouped(&theme)
                    .p_4()
                    .gap_3()
                    .child(div().text_size(px(12.5)).text_color(theme.danger).child(format!("Could not read memories: {error}")))
                    .child(div().child(button("memories-retry", "Try again").small().on_click(cx.listener(|this, _, _, cx| this.load_memories(true, cx)))))
                    .into_any_element(),
                None => ui::grouped(&theme).p_8().items_center().text_size(px(13.)).text_color(theme.muted).child("Reading Claude’s memory files…").into_any_element(),
            };
        };
        let query_input = self.sandbox_ui.memory_query.clone().expect("memory query");
        let query = query_input.read(cx).text().to_string();
        let focused = query_input.read(cx).focus_handle(cx).is_focused(window);
        let total = listing.global.len() + listing.projects.iter().map(|p| p.memories.len()).sum::<usize>();
        let everywhere: Vec<Memory> = listing.global.iter().filter(|m| matches(m, &query)).cloned().collect();
        let projects: Vec<MemoryProject> = listing
            .projects
            .iter()
            .map(|p| MemoryProject { memories: p.memories.iter().filter(|m| matches(m, &query)).cloned().collect(), ..p.clone() })
            .filter(|p| !p.memories.is_empty())
            .collect();
        let remembered: Vec<&MemoryProject> = projects.iter().filter(|p| p.memories.iter().any(|m| m.scope == "auto")).collect();
        let instructions_only: Vec<&MemoryProject> = projects.iter().filter(|p| !p.memories.iter().any(|m| m.scope == "auto")).collect();
        let loading = self.sandbox_ui.memories_loading;
        let mut column = div().flex().flex_col().gap_4().child(
            div()
                .flex()
                .items_start()
                .gap_4()
                .child(div().flex_1().min_w_0().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child("What Claude Code reads at the start of every session in this sandbox: CLAUDE.md files with instructions, and memories Claude saved for itself while working. Memories are kept per project, which is the folder Claude was started in."))
                .when(total > 0, |d| {
                    d.child(
                        div()
                            .w(px(220.))
                            .h(px(30.))
                            .px_2p5()
                            .flex()
                            .items_center()
                            .gap_2()
                            .rounded(px(8.))
                            .border_1()
                            .border_color(if focused { theme.focus_ring } else { theme.border_strong })
                            .bg(theme.app)
                            .child(ui::icon(Icon::Search, 14., theme.faint))
                            .child(div().flex_1().min_w_0().text_size(px(13.)).text_color(theme.text).child(query_input.clone())),
                    )
                })
                .child(button("memories-refresh", "Refresh").icon(Icon::Restart).small().disabled(loading).on_click(cx.listener(|this, _, _, cx| this.load_memories(true, cx)))),
        );
        if let Some(error) = self.sandbox_ui.memories_error.clone() {
            column = column.child(div().text_size(px(12.5)).text_color(theme.danger).child(format!("Could not refresh: {error}")));
        }
        if total == 0 {
            return column
                .child(
                    ui::grouped(&theme)
                        .p_8()
                        .items_center()
                        .gap_2()
                        .child(ui::icon(Icon::Bot, 22., theme.faint))
                        .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("No memories yet"))
                        .child(div().max_w(px(460.)).text_center().text_size(px(13.)).text_color(theme.muted).child("Claude saves memories when you tell it something worth keeping, like \"remember that we deploy on Fridays\". CLAUDE.md files you add show up here too.")),
                )
                .into_any_element();
        }
        if everywhere.is_empty() && projects.is_empty() {
            return column
                .child(
                    div()
                        .p_6()
                        .flex()
                        .flex_col()
                        .items_center()
                        .gap_2()
                        .child(ui::icon(Icon::Search, 18., theme.faint))
                        .child(div().text_size(px(13.)).text_color(theme.muted).child(format!("No memories match \u{201c}{}\u{201d}.", query.trim())))
                        .child(button("memories-clear", "Clear search").small().on_click(cx.listener(|this, _, _, cx| {
                            if let Some(input) = this.sandbox_ui.memory_query.clone() {
                                input.update(cx, |input, cx| input.set_text("", cx));
                            }
                        }))),
                )
                .into_any_element();
        }
        for project in &remembered {
            column = column.child(self.memory_project(project, &theme, cx));
        }
        if !everywhere.is_empty() {
            let mut card = ui::grouped(&theme).child(
                div()
                    .px_4()
                    .py_3()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(div().flex().items_center().gap_1p5().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(ui::icon(Icon::Globe, 15., theme.muted)).child("Every project"))
                    .child(parts::hint("Instructions Claude reads in every session, wherever it starts.", &theme)),
            );
            for memory in &everywhere {
                card = card.child(self.memory_item("global", memory, &theme, cx));
            }
            column = column.child(card);
        }
        if !instructions_only.is_empty() {
            let open = self.sandbox_ui.more_folders_open || !query.trim().is_empty() || remembered.is_empty();
            let count = instructions_only.len();
            column = column.child(
                div()
                    .id("memory-more")
                    .flex()
                    .items_center()
                    .gap_1()
                    .text_size(px(12.5))
                    .text_color(theme.muted)
                    .cursor_pointer()
                    .child(ui::icon(if open { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.muted))
                    .child(format!("{count} more {} with CLAUDE.md files and no memories", if count == 1 { "folder" } else { "folders" }))
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.sandbox_ui.more_folders_open = !this.sandbox_ui.more_folders_open;
                        cx.notify();
                    })),
            );
            if open {
                for project in &instructions_only {
                    column = column.child(self.memory_project(project, &theme, cx));
                }
            }
        }
        column.into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn hosted(numbers: &[u16]) -> Vec<Port> {
        numbers.iter().map(|&port| Port { port, ..Default::default() }).collect()
    }

    #[test]
    fn placeholder_port_prefers_suggested_then_a_free_common_port() {
        assert_eq!(placeholder_port(Some(8000), &hosted(&[3000])), Some(8000));
        assert_eq!(placeholder_port(None, &hosted(&[])), Some(3000));
        assert_eq!(placeholder_port(None, &hosted(&[3000])), Some(5173));
        assert_eq!(placeholder_port(None, &hosted(&[3000, 5173])), Some(8000));
    }
}
