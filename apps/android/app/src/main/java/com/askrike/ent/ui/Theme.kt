package com.askrike.ent.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp

/**
 * The desktop app's and dashboard's colors, the same values as the iOS app's Theme.swift:
 * warm grey pages, near-black (near-white in dark mode) buttons for the main action, and
 * the same greens, ambers and reds for status.
 */
@Immutable
data class EntColors(
    val page: Color,
    val card: Color,
    val ink: Color,
    val inkText: Color,
    val success: Color,
    val warning: Color,
    val danger: Color,
    val neutral: Color,
    val accent: Color,
    val label: Color,
    val secondary: Color,
    val tertiary: Color,
    val separator: Color,
    val fill: Color,
    val dark: Boolean,
)

val LightEnt = EntColors(
    page = Color(0xFFF5F5F3),
    card = Color(0xFFFFFFFF),
    ink = Color(0xFF1C1C1A),
    inkText = Color(0xFFFFFFFF),
    success = Color(0xFF147D44),
    warning = Color(0xFFB86E00),
    danger = Color(0xFFCC2A30),
    neutral = Color(0xFFA3A39E),
    accent = Color(0xFF0B5CFF),
    label = Color(0xFF000000),
    secondary = Color(0x993C3C43),
    tertiary = Color(0x4D3C3C43),
    separator = Color(0x4A3C3C43),
    fill = Color(0x1F767680),
    dark = false,
)

val DarkEnt = EntColors(
    page = Color(0xFF111113),
    card = Color(0xFF1C1C1E),
    ink = Color(0xFFE6E6E8),
    inkText = Color(0xFF151517),
    success = Color(0xFF3FCA7F),
    warning = Color(0xFFF0A92E),
    danger = Color(0xFFFF5C63),
    neutral = Color(0xFF6F6F75),
    accent = Color(0xFF5B93FF),
    label = Color(0xFFFFFFFF),
    secondary = Color(0x99EBEBF5),
    tertiary = Color(0x4DEBEBF5),
    separator = Color(0x99545458),
    fill = Color(0x3D767680),
    dark = true,
)

val LocalEnt = staticCompositionLocalOf { LightEnt }

object Ent {
    val colors: EntColors
        @Composable get() = LocalEnt.current
}

/** iOS's Dynamic Type sizes, so text reads at the same scale as the iPhone app. */
private val EntTypography = Typography(
    displaySmall = TextStyle(fontSize = 34.sp, fontWeight = FontWeight.Bold, lineHeight = 41.sp, letterSpacing = 0.37.sp),
    headlineSmall = TextStyle(fontSize = 22.sp, fontWeight = FontWeight.Bold, lineHeight = 28.sp),
    titleLarge = TextStyle(fontSize = 20.sp, fontWeight = FontWeight.SemiBold, lineHeight = 25.sp),
    titleMedium = TextStyle(fontSize = 17.sp, fontWeight = FontWeight.SemiBold, lineHeight = 22.sp),
    titleSmall = TextStyle(fontSize = 15.sp, fontWeight = FontWeight.SemiBold, lineHeight = 20.sp),
    bodyLarge = TextStyle(fontSize = 17.sp, lineHeight = 22.sp, letterSpacing = (-0.41).sp),
    bodyMedium = TextStyle(fontSize = 15.sp, lineHeight = 20.sp, letterSpacing = (-0.24).sp),
    bodySmall = TextStyle(fontSize = 13.sp, lineHeight = 18.sp, letterSpacing = (-0.08).sp),
    labelLarge = TextStyle(fontSize = 17.sp, fontWeight = FontWeight.SemiBold, lineHeight = 22.sp),
    labelMedium = TextStyle(fontSize = 13.sp, lineHeight = 18.sp),
    labelSmall = TextStyle(fontSize = 11.sp, lineHeight = 13.sp, letterSpacing = 0.07.sp),
)

enum class Appearance(val label: String) { System("System"), Light("Light"), Dark("Dark") }

@Composable
fun EntTheme(appearance: Appearance = Appearance.System, content: @Composable () -> Unit) {
    val dark = when (appearance) {
        Appearance.System -> isSystemInDarkTheme()
        Appearance.Light -> false
        Appearance.Dark -> true
    }
    val ent = if (dark) DarkEnt else LightEnt
    val scheme = if (dark) {
        darkColorScheme(
            primary = ent.ink, onPrimary = ent.inkText, background = ent.page, surface = ent.card,
            surfaceContainer = ent.card, surfaceContainerHigh = ent.card, surfaceContainerLow = ent.page,
            onSurface = ent.label, onBackground = ent.label, error = ent.danger, secondary = ent.accent,
            onSurfaceVariant = ent.secondary, outlineVariant = ent.separator,
        )
    } else {
        lightColorScheme(
            primary = ent.ink, onPrimary = ent.inkText, background = ent.page, surface = ent.card,
            surfaceContainer = ent.card, surfaceContainerHigh = ent.card, surfaceContainerLow = ent.page,
            onSurface = ent.label, onBackground = ent.label, error = ent.danger, secondary = ent.accent,
            onSurfaceVariant = ent.secondary, outlineVariant = ent.separator,
        )
    }
    CompositionLocalProvider(LocalEnt provides ent) {
        MaterialTheme(colorScheme = scheme, typography = EntTypography, content = content)
    }
}
