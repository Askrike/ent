#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod api;
mod app_icon;
mod bench;
mod desktop_view;
mod dialogs;
mod ext_page;
mod inbox;
mod input;
mod markdown;
mod models;
mod new_sandbox;
mod new_session;
mod notify;
mod pages;
mod parts;
mod modals;
mod routine_form;
mod routines_page;
mod sandbox_page;
mod sandbox_tabs;
mod palette;
mod plain;
mod selectable;
mod sessions_page;
mod settings;
mod settings_apps;
mod settings_logins;
mod settings_page;
mod settings_types;
mod settings_ui;
mod signin;
mod store;
mod terminal;
mod theme;
mod time;
mod tool_format;
mod transcript;
mod transcript_items;
mod ui;
mod updater;
mod views;
mod vnc;
mod workspace;

use std::borrow::Cow;
use std::time::Instant;

use gpui::{App, AppContext as _, Bounds, TitlebarOptions, WindowBounds, WindowOptions, point, px, size};

use crate::settings::{Settings, Snapshot};
use crate::store::Store;
use crate::theme::Theme;
use crate::workspace::Workspace;

fn load_fonts(cx: &mut App) {
    let fonts: Vec<Cow<'static, [u8]>> = vec![
        Cow::Borrowed(include_bytes!("../assets/fonts/Geist-Regular.ttf")),
        Cow::Borrowed(include_bytes!("../assets/fonts/Geist-Medium.ttf")),
        Cow::Borrowed(include_bytes!("../assets/fonts/Geist-SemiBold.ttf")),
        Cow::Borrowed(include_bytes!("../assets/fonts/GeistMono-Regular.ttf")),
    ];
    if let Err(error) = cx.text_system().add_fonts(fonts) {
        log::warn!("could not load bundled fonts: {error}");
    }
}

#[allow(deprecated)]
fn install_crypto() {
    let _ = rustls::crypto::ring::default_provider().install_default();
}

fn main() {
    let started = Instant::now();
    updater::remember_exe();
    env_logger::Builder::from_env(env_logger::Env::default().default_filter_or("warn")).init();
    install_crypto();
    let args: Vec<String> = std::env::args().collect();
    if args.iter().any(|a| a == "--version") {
        println!("ent-desktop {}", env!("CARGO_PKG_VERSION"));
        return;
    }
    gpui_platform::application().with_assets(ui::Assets).run(move |cx: &mut App| {
        load_fonts(cx);
        input::bind_keys(cx);
        input::watch_enter_presses(cx);
        transcript::bind_keys(cx);
        selectable::bind_keys(cx);
        dialogs::bind_keys(cx);
        new_session::bind_keys(cx);
        workspace::bind_keys(cx);
        cx.on_action(|_: &workspace::Quit, cx| cx.quit());
        if let Some(bench) = bench::from_args(&args) {
            bench::run(bench, started, cx);
            return;
        }
        app_icon::install_launcher_entry();
        let settings = Settings::load();
        let snapshot = if settings.signed_in { Snapshot::load() } else { Snapshot::default() };
        cx.set_global(Theme::resolve(settings.theme, cx.window_appearance()));
        let store = cx.new(|_| Store::new(snapshot));
        let exit_after_first_frame = args.iter().any(|a| a == "--exit-after-first-frame");
        let open_at_start = args.iter().position(|a| a == "--open").and_then(|i| args.get(i + 1)).and_then(|v| palette::Command::from_open_flag(v));
        let bounds = Bounds::centered(None, size(px(1280.), px(840.)), cx);
        let options = WindowOptions {
            window_bounds: Some(WindowBounds::Windowed(bounds)),
            titlebar: Some(TitlebarOptions {
                title: Some("ent".into()),
                appears_transparent: theme::MAC,
                traffic_light_position: theme::MAC.then(|| point(px(16.), px(18.))),
            }),
            app_id: Some("ent-desktop".into()),
            window_min_size: Some(size(px(640.), px(420.))),
            icon: app_icon::window_icon(),
            ..Default::default()
        };
        let opened = cx.open_window(options, move |window, cx| {
            let workspace = cx.new(|cx| Workspace::new(store, settings, window, cx));
            if let Some(command) = open_at_start {
                let opening = workspace.downgrade();
                window
                    .spawn(cx, async move |cx| {
                        cx.background_executor().timer(std::time::Duration::from_millis(1500)).await;
                        opening.update_in(cx, |workspace, window, cx| workspace.run(command, window, cx)).ok();
                    })
                    .detach();
            }
            window.on_next_frame(move |_, cx| {
                let elapsed = started.elapsed().as_secs_f64() * 1000.;
                log::info!("first frame after {elapsed:.1} ms");
                if exit_after_first_frame {
                    println!("first_frame_ms {elapsed:.1}");
                    cx.quit();
                }
            });
            workspace
        });
        cx.spawn(async move |cx| {
            if let Err(error) = opened.await {
                eprintln!("could not open a window: {error:#}");
                cx.update(|cx| cx.quit());
            }
        })
        .detach();
        cx.activate(true);
    });
}
