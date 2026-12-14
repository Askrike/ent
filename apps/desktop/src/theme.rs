use gpui::{App, Global, Hsla, Rgba, WindowAppearance, rgb, rgba};

use crate::settings::ThemeChoice;

pub const UI_FONT: &str = if cfg!(target_os = "macos") { ".SystemUIFont" } else { "Geist" };
pub const MONO_FONT: &str = if cfg!(target_os = "macos") { "Menlo" } else { "Geist Mono" };

#[derive(Clone, Copy)]
pub struct Theme {
    pub dark: bool,
    pub app: Hsla,
    pub page: Hsla,
    pub sidebar: Hsla,
    pub surface: Hsla,
    pub elevated: Hsla,
    pub control: Hsla,
    pub field: Hsla,
    pub border: Hsla,
    pub border_strong: Hsla,
    pub text: Hsla,
    pub muted: Hsla,
    pub faint: Hsla,
    pub accent: Hsla,
    pub accent_text: Hsla,
    pub accent_soft: Hsla,
    pub hover: Hsla,
    pub selected: Hsla,
    pub success: Hsla,
    pub warning: Hsla,
    pub danger: Hsla,
    pub code_bg: Hsla,
    pub user_bg: Hsla,
    pub overlay: Hsla,
    pub focus_ring: Hsla,
    pub link: Hsla,
}

fn c(value: u32) -> Hsla {
    Rgba::from(rgb(value)).into()
}

fn ca(value: u32) -> Hsla {
    Rgba::from(rgba(value)).into()
}

impl Theme {
    pub fn dark() -> Self {
        Self {
            dark: true,
            app: c(0x151517),
            page: c(0x151517),
            sidebar: c(0x111113),
            surface: c(0x1a1a1d),
            elevated: c(0x1e1e21),
            control: c(0x232327),
            field: ca(0xffffff0d),
            border: ca(0xffffff12),
            border_strong: ca(0xffffff1f),
            text: c(0xe6e6e8),
            muted: c(0x9b9ba1),
            faint: c(0x67676d),
            accent: c(0xe6e6e8),
            accent_text: c(0x151517),
            accent_soft: ca(0x8fa8ff26),
            hover: ca(0xffffff0a),
            selected: ca(0xffffff12),
            success: c(0x4cc38a),
            warning: c(0xf0a43a),
            danger: c(0xf0645a),
            code_bg: c(0x101012),
            user_bg: c(0x202024),
            overlay: ca(0x00000080),
            focus_ring: ca(0xffffff2e),
            link: c(0x8fa8ff),
        }
    }

    pub fn light() -> Self {
        Self {
            dark: false,
            app: c(0xffffff),
            page: c(0xffffff),
            sidebar: c(0xfafaf9),
            surface: c(0xffffff),
            elevated: c(0xffffff),
            control: c(0xffffff),
            field: ca(0x1c1c1a0a),
            border: ca(0x1c1c1a14),
            border_strong: ca(0x1c1c1a24),
            text: c(0x1c1c1a),
            muted: c(0x6b6b67),
            faint: c(0x9d9d98),
            accent: c(0x1c1c1a),
            accent_text: c(0xffffff),
            accent_soft: ca(0x2e6bd91a),
            hover: ca(0x1c1c1a08),
            selected: ca(0x1c1c1a0f),
            success: c(0x3a8f4e),
            warning: c(0xc27a14),
            danger: c(0xd1453b),
            code_bg: c(0xf7f7f5),
            user_bg: c(0xf3f3f1),
            overlay: ca(0x1c1c1a33),
            focus_ring: ca(0x1c1c1a40),
            link: c(0x2e6bd9),
        }
    }

    pub fn resolve(choice: ThemeChoice, appearance: WindowAppearance) -> Self {
        let dark = match choice {
            ThemeChoice::Dark => true,
            ThemeChoice::Light => false,
            ThemeChoice::System => matches!(
                appearance,
                WindowAppearance::Dark | WindowAppearance::VibrantDark
            ),
        };
        if dark { Self::dark() } else { Self::light() }
    }
}

impl Global for Theme {}

pub trait ActiveTheme {
    fn theme(&self) -> &Theme;
}

impl ActiveTheme for App {
    fn theme(&self) -> &Theme {
        self.global::<Theme>()
    }
}
pub const MAC: bool = cfg!(target_os = "macos");
