use gpui::{App, Global, Hsla, Rgba, WindowAppearance, rgb, rgba};

use crate::settings::ThemeChoice;

pub const UI_FONT: &str = "Inter";
pub const MONO_FONT: &str = "JetBrains Mono";

#[derive(Clone, Copy)]
pub struct Theme {
    pub dark: bool,
    pub app: Hsla,
    pub sidebar: Hsla,
    pub surface: Hsla,
    pub elevated: Hsla,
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
            app: c(0x1f2228),
            sidebar: c(0x1a1c21),
            surface: c(0x272a31),
            elevated: c(0x2c3038),
            border: c(0x31353d),
            border_strong: c(0x40454f),
            text: c(0xdfe2e7),
            muted: c(0x9aa1ad),
            faint: c(0x6b717c),
            accent: c(0x74ade8),
            accent_text: c(0x10151c),
            accent_soft: ca(0x74ade82e),
            hover: ca(0xffffff0d),
            selected: ca(0x74ade824),
            success: c(0x8fc27e),
            warning: c(0xe0b45f),
            danger: c(0xe5737a),
            code_bg: c(0x181a1f),
            user_bg: c(0x2a2e36),
            overlay: ca(0x0000008c),
            focus_ring: ca(0x74ade899),
        }
    }

    pub fn light() -> Self {
        Self {
            dark: false,
            app: c(0xfbfbfa),
            sidebar: c(0xf2f2f0),
            surface: c(0xffffff),
            elevated: c(0xffffff),
            border: c(0xe3e3e0),
            border_strong: c(0xcfcfcb),
            text: c(0x1f2126),
            muted: c(0x5f636b),
            faint: c(0x8e9199),
            accent: c(0x3b6fd6),
            accent_text: c(0xffffff),
            accent_soft: ca(0x3b6fd61f),
            hover: ca(0x0000000a),
            selected: ca(0x3b6fd61a),
            success: c(0x3f8f3a),
            warning: c(0xa8740a),
            danger: c(0xc8423f),
            code_bg: c(0xf4f4f2),
            user_bg: c(0xf1f1ee),
            overlay: ca(0x00000052),
            focus_ring: ca(0x3b6fd680),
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
