package com.askrike.ent.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.widget.Toast
import androidx.browser.customtabs.CustomTabColorSchemeParams
import androidx.browser.customtabs.CustomTabsIntent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBackIos
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Cancel
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.ShownError
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

// ---------------------------------------------------------------------------------------------
// Screens: an iOS-style navigation bar with a large title that collapses into a small one.
// ---------------------------------------------------------------------------------------------

/**
 * A full screen in the iOS app's layout: a navigation bar (back button, centered title once the large title
 * scrolls away, trailing actions), an optional search field under the large title, pull to refresh, and
 * the content as a lazy list on the warm grey page.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun EntScreen(
    title: String,
    modifier: Modifier = Modifier,
    largeTitle: Boolean = true,
    onBack: (() -> Unit)? = null,
    backLabel: String = "Back",
    leading: (@Composable RowScope.() -> Unit)? = null,
    actions: @Composable RowScope.() -> Unit = {},
    search: MutableState<String>? = null,
    searchPrompt: String = "Search",
    onRefresh: (suspend () -> Unit)? = null,
    listState: LazyListState = rememberLazyListState(),
    background: Color = Ent.colors.page,
    contentPadding: PaddingValues = PaddingValues(bottom = 24.dp),
    overlay: @Composable () -> Unit = {},
    bottomBar: @Composable () -> Unit = {},
    content: LazyListScope.() -> Unit,
) {
    val collapsed by remember(largeTitle) {
        derivedStateOf { !largeTitle || listState.firstVisibleItemIndex > 0 || listState.firstVisibleItemScrollOffset > 40 }
    }
    Column(modifier.fillMaxSize().background(background)) {
        NavBar(
            title = title,
            showTitle = collapsed,
            onBack = onBack,
            backLabel = backLabel,
            leading = leading,
            actions = actions,
            background = background,
        )
        Box(Modifier.weight(1f).fillMaxWidth().imePadding()) {
            val list: @Composable () -> Unit = {
                LazyColumn(state = listState, modifier = Modifier.fillMaxSize(), contentPadding = contentPadding) {
                    if (largeTitle) {
                        item(key = "__largeTitle") {
                            Text(
                                title,
                                style = MaterialTheme.typography.displaySmall,
                                color = Ent.colors.label,
                                modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 2.dp, bottom = 8.dp),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    if (search != null) {
                        item(key = "__search") {
                            SearchField(search.value, { search.value = it }, searchPrompt, Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
                        }
                    }
                    content()
                }
            }
            if (onRefresh != null) {
                var refreshing by remember { mutableStateOf(false) }
                val scope = rememberCoroutineScope()
                PullToRefreshBox(
                    isRefreshing = refreshing,
                    onRefresh = {
                        scope.launch {
                            refreshing = true
                            try {
                                onRefresh()
                            } finally {
                                refreshing = false
                            }
                        }
                    },
                ) { list() }
            } else {
                list()
            }
            overlay()
        }
        bottomBar()
    }
}

@Composable
fun NavBar(
    title: String,
    showTitle: Boolean = true,
    onBack: (() -> Unit)? = null,
    backLabel: String = "Back",
    leading: (@Composable RowScope.() -> Unit)? = null,
    actions: @Composable RowScope.() -> Unit = {},
    background: Color = Ent.colors.page,
) {
    Box(
        Modifier
            .fillMaxWidth()
            .background(background)
            .windowInsetsPadding(WindowInsets.statusBars)
            .height(48.dp),
    ) {
        Row(Modifier.align(Alignment.CenterStart).padding(start = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            if (onBack != null) {
                Row(
                    Modifier
                        .clip(RoundedCornerShape(8.dp))
                        .combinedClickable(onClick = onBack)
                        .padding(horizontal = 8.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Icon(Icons.AutoMirrored.Filled.ArrowBackIos, contentDescription = backLabel, tint = Ent.colors.accent, modifier = Modifier.size(18.dp))
                    Text(backLabel, color = Ent.colors.accent, style = MaterialTheme.typography.bodyLarge, maxLines = 1)
                }
            }
            leading?.invoke(this)
        }
        AnimatedVisibility(showTitle, Modifier.align(Alignment.Center).padding(horizontal = 96.dp), enter = fadeIn(), exit = fadeOut()) {
            Text(title, style = MaterialTheme.typography.titleMedium, color = Ent.colors.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Row(Modifier.align(Alignment.CenterEnd).padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            CompositionLocalProvider(LocalContentColor provides Ent.colors.accent) { actions() }
        }
    }
}

/** A toolbar button: an icon in the accent color, like an iOS bar button item. */
@Composable
fun BarIcon(icon: ImageVector, description: String, enabled: Boolean = true, tint: Color = Ent.colors.accent, onClick: () -> Unit) {
    IconButton(onClick = onClick, enabled = enabled) {
        Icon(icon, contentDescription = description, tint = tint, modifier = Modifier.alpha(if (enabled) 1f else 0.35f))
    }
}

/** A toolbar text button ("Done", "Cancel", "Save"). */
@Composable
fun BarText(text: String, bold: Boolean = false, enabled: Boolean = true, color: Color = Ent.colors.accent, onClick: () -> Unit) {
    TextButton(onClick = onClick, enabled = enabled) {
        Text(
            text,
            color = color.copy(alpha = if (enabled) 1f else 0.35f),
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = if (bold) FontWeight.SemiBold else FontWeight.Normal,
        )
    }
}

// ---------------------------------------------------------------------------------------------
// Grouped lists: rounded cards on the page, like SwiftUI's inset grouped List.
// ---------------------------------------------------------------------------------------------

/** One inset-grouped section: a small header, a rounded card holding rows, and an optional footer. Separate rows with [RowDivider]. */
fun LazyListScope.section(
    key: Any? = null,
    header: String? = null,
    footer: String? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    item(key = key) {
        GroupedSection(header, footer, content = content)
    }
}

@Composable
fun GroupedSection(
    header: String? = null,
    footer: String? = null,
    modifier: Modifier = Modifier,
    headerTrailing: (@Composable () -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    Column(modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = if (header != null) 18.dp else 18.dp)) {
        if (header != null || headerTrailing != null) {
            Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 6.dp), verticalAlignment = Alignment.Bottom) {
                Text(
                    (header ?: "").uppercase(),
                    style = MaterialTheme.typography.bodySmall,
                    color = Ent.colors.secondary,
                    modifier = Modifier.weight(1f),
                )
                headerTrailing?.invoke()
            }
        }
        Column(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(10.dp))
                .background(Ent.colors.card),
            content = content,
        )
        if (footer != null) {
            Text(
                footer,
                style = MaterialTheme.typography.bodySmall,
                color = Ent.colors.secondary,
                modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 6.dp),
            )
        }
    }
}

@Composable
fun RowDivider(inset: Dp = 16.dp) {
    HorizontalDivider(Modifier.padding(start = inset), thickness = 0.5.dp, color = Ent.colors.separator)
}

/** A list row: optional leading icon, a title with an optional subtitle, a trailing value or view, and a chevron when it navigates. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun ListRow(
    title: String,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    value: String? = null,
    icon: ImageVector? = null,
    iconTint: Color = Ent.colors.accent,
    titleColor: Color = Ent.colors.label,
    chevron: Boolean = false,
    enabled: Boolean = true,
    subtitleLines: Int = 2,
    onLongClick: (() -> Unit)? = null,
    onClick: (() -> Unit)? = null,
    trailing: (@Composable () -> Unit)? = null,
) {
    val clickable = if (onClick != null || onLongClick != null) {
        Modifier.combinedClickable(enabled = enabled, onClick = { onClick?.invoke() }, onLongClick = onLongClick)
    } else {
        Modifier
    }
    Row(
        modifier
            .fillMaxWidth()
            .then(clickable)
            .heightIn(min = 44.dp)
            .padding(horizontal = 16.dp, vertical = 10.dp)
            .alpha(if (enabled) 1f else 0.4f),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) {
            Icon(icon, contentDescription = null, tint = iconTint, modifier = Modifier.size(22.dp))
            Spacer(Modifier.width(14.dp))
        }
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge, color = titleColor, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (!subtitle.isNullOrEmpty()) {
                Text(subtitle, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary, maxLines = subtitleLines, overflow = TextOverflow.Ellipsis)
            }
        }
        if (value != null) {
            Spacer(Modifier.width(8.dp))
            Text(value, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.secondary, maxLines = 1, textAlign = TextAlign.End)
        }
        if (trailing != null) {
            Spacer(Modifier.width(8.dp))
            trailing()
        }
        if (chevron) {
            Spacer(Modifier.width(6.dp))
            Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, contentDescription = null, tint = Ent.colors.tertiary, modifier = Modifier.size(22.dp))
        }
    }
}

/** A row that is a button: accent text (red when destructive), like a Button inside an iOS List. */
@Composable
fun ButtonRow(
    title: String,
    icon: ImageVector? = null,
    destructive: Boolean = false,
    enabled: Boolean = true,
    busy: Boolean = false,
    onClick: () -> Unit,
) {
    val color = if (destructive) Ent.colors.danger else Ent.colors.accent
    ListRow(title = title, icon = icon, iconTint = color, titleColor = color, enabled = enabled && !busy, onClick = onClick, trailing = if (busy) ({ Spinner(18.dp) }) else null)
}

/** A section header for plain lists (the Sessions inbox): small, bold, on the page. */
@Composable
fun PlainHeader(text: String, modifier: Modifier = Modifier) {
    Text(
        text,
        style = MaterialTheme.typography.titleSmall,
        color = Ent.colors.label,
        modifier = modifier.fillMaxWidth().background(Ent.colors.page).padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 4.dp),
    )
}

// ---------------------------------------------------------------------------------------------
// Buttons and small pieces
// ---------------------------------------------------------------------------------------------

enum class ControlSize { Small, Regular, Large }

/** The main action: a near-black capsule with white text (inverted in dark mode), the iOS app's InkButtonStyle. */
@Composable
fun InkButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    size: ControlSize = ControlSize.Regular,
    icon: ImageVector? = null,
    busy: Boolean = false,
    fill: Boolean = false,
) {
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val horizontal = when (size) { ControlSize.Small -> 12.dp; ControlSize.Regular -> 16.dp; ControlSize.Large -> 20.dp }
    val vertical = when (size) { ControlSize.Small -> 6.dp; ControlSize.Regular -> 8.dp; ControlSize.Large -> 13.dp }
    val style = if (size == ControlSize.Small) MaterialTheme.typography.titleSmall else MaterialTheme.typography.labelLarge
    Row(
        modifier
            .then(if (fill) Modifier.fillMaxWidth() else Modifier)
            .alpha(if (enabled) (if (pressed) 0.75f else 1f) else 0.4f)
            .clip(CircleShape)
            .background(Ent.colors.ink)
            .combinedClickable(interactionSource = interaction, indication = null, enabled = enabled && !busy, onClick = onClick)
            .padding(horizontal = horizontal, vertical = vertical),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (busy) {
            Spinner(16.dp, Ent.colors.inkText)
            Spacer(Modifier.width(8.dp))
        } else if (icon != null) {
            Icon(icon, contentDescription = null, tint = Ent.colors.inkText, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(6.dp))
        }
        Text(text, style = style, color = Ent.colors.inkText, maxLines = 1)
    }
}

/** A secondary button: a tinted capsule, like iOS's bordered button style. */
@Composable
fun SoftButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    size: ControlSize = ControlSize.Regular,
    icon: ImageVector? = null,
    color: Color = Ent.colors.accent,
    fill: Boolean = false,
) {
    val horizontal = when (size) { ControlSize.Small -> 12.dp; ControlSize.Regular -> 16.dp; ControlSize.Large -> 20.dp }
    val vertical = when (size) { ControlSize.Small -> 6.dp; ControlSize.Regular -> 8.dp; ControlSize.Large -> 13.dp }
    val style = if (size == ControlSize.Small) MaterialTheme.typography.titleSmall else MaterialTheme.typography.labelLarge
    Row(
        modifier
            .then(if (fill) Modifier.fillMaxWidth() else Modifier)
            .alpha(if (enabled) 1f else 0.4f)
            .clip(CircleShape)
            .background(color.copy(alpha = 0.14f))
            .combinedClickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = horizontal, vertical = vertical),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) {
            Icon(icon, contentDescription = null, tint = color, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(6.dp))
        }
        Text(text, style = style, color = color, maxLines = 1)
    }
}

@Composable
fun Spinner(size: Dp = 20.dp, color: Color = Ent.colors.secondary) {
    androidx.compose.material3.CircularProgressIndicator(modifier = Modifier.size(size), color = color, strokeWidth = 2.dp)
}

@Composable
fun StatusDot(color: Color, size: Dp = 8.dp, modifier: Modifier = Modifier) {
    Box(modifier.size(size).clip(CircleShape).background(color))
}

/** The rounded grey search field under a large title. */
@Composable
fun SearchField(query: String, onChange: (String) -> Unit, prompt: String, modifier: Modifier = Modifier) {
    Row(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(Ent.colors.fill)
            .padding(horizontal = 8.dp, vertical = 7.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Default.Search, contentDescription = null, tint = Ent.colors.secondary, modifier = Modifier.size(20.dp))
        Spacer(Modifier.width(6.dp))
        Box(Modifier.weight(1f)) {
            if (query.isEmpty()) Text(prompt, color = Ent.colors.secondary, style = MaterialTheme.typography.bodyLarge)
            BasicTextField(
                value = query,
                onValueChange = onChange,
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyLarge.copy(color = Ent.colors.label),
                cursorBrush = androidx.compose.ui.graphics.SolidColor(Ent.colors.accent),
                keyboardOptions = KeyboardOptions(imeAction = androidx.compose.ui.text.input.ImeAction.Search),
                modifier = Modifier.fillMaxWidth(),
            )
        }
        if (query.isNotEmpty()) {
            Icon(
                Icons.Default.Cancel,
                contentDescription = "Clear",
                tint = Ent.colors.tertiary,
                modifier = Modifier.size(18.dp).clip(CircleShape).combinedClickable { onChange("") },
            )
        }
    }
}

/** SwiftUI's ContentUnavailableView: an icon, a title, a message and an optional action, centered. */
@Composable
fun EmptyState(
    icon: ImageVector,
    title: String,
    message: String? = null,
    modifier: Modifier = Modifier,
    action: (@Composable () -> Unit)? = null,
) {
    Column(
        modifier.fillMaxWidth().padding(horizontal = 32.dp, vertical = 48.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Icon(icon, contentDescription = null, tint = Ent.colors.secondary, modifier = Modifier.size(44.dp))
        Spacer(Modifier.height(14.dp))
        Text(title, style = MaterialTheme.typography.headlineSmall, color = Ent.colors.label, textAlign = TextAlign.Center)
        if (message != null) {
            Spacer(Modifier.height(6.dp))
            Text(message, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary, textAlign = TextAlign.Center)
        }
        if (action != null) {
            Spacer(Modifier.height(16.dp))
            action()
        }
    }
}

// ---------------------------------------------------------------------------------------------
// Alerts, confirmations and action sheets
// ---------------------------------------------------------------------------------------------

/** The iOS app's failureAlert: the message, and the server's link (such as Open billing) as a button when there is one. */
@Composable
fun FailureAlert(title: String, failure: ShownError?, onDismiss: () -> Unit) {
    if (failure == null) return
    val context = LocalContext.current
    val link = failure.link
    val url = link?.url
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = { Text(failure.message) },
        confirmButton = {
            if (url != null) {
                TextButton(onClick = {
                    onDismiss()
                    openInBrowser(context, url)
                }) { Text(link.title, fontWeight = FontWeight.SemiBold) }
            } else {
                TextButton(onClick = onDismiss) { Text("OK", fontWeight = FontWeight.SemiBold) }
            }
        },
        dismissButton = if (url != null) ({ TextButton(onClick = onDismiss) { Text("Not Now") } }) else null,
        containerColor = Ent.colors.card,
    )
}

@Composable
fun FailureText(failure: ShownError, modifier: Modifier = Modifier) {
    val context = LocalContext.current
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(failure.message, color = Ent.colors.danger, style = MaterialTheme.typography.bodyMedium)
        val link = failure.link
        val url = link?.url
        if (url != null) {
            Text(
                link.title,
                color = Ent.colors.accent,
                style = MaterialTheme.typography.bodyLarge,
                fontWeight = FontWeight.SemiBold,
                modifier = Modifier.combinedClickable { openInBrowser(context, url) },
            )
        }
    }
}

/** An alert asking to confirm something, with a red button when it can't be undone. */
@Composable
fun ConfirmDialog(
    title: String,
    message: String? = null,
    confirm: String,
    destructive: Boolean = true,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = message?.let { { Text(it) } },
        confirmButton = {
            TextButton(onClick = {
                onDismiss()
                onConfirm()
            }) { Text(confirm, color = if (destructive) Ent.colors.danger else Ent.colors.accent, fontWeight = FontWeight.SemiBold) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel", color = Ent.colors.accent) } },
        containerColor = Ent.colors.card,
    )
}

/** An alert with one text field, for Rename, Fork, Save as Template and the like. */
@Composable
fun TextPromptDialog(
    title: String,
    message: String? = null,
    initial: String = "",
    placeholder: String = "",
    confirm: String,
    allowEmpty: Boolean = false,
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    var text by remember { mutableStateOf(initial) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (message != null) Text(message)
                EntTextField(text, { text = it }, placeholder, singleLine = true)
            }
        },
        confirmButton = {
            TextButton(enabled = allowEmpty || text.isNotBlank(), onClick = {
                onDismiss()
                onConfirm(text)
            }) { Text(confirm, fontWeight = FontWeight.SemiBold) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
        containerColor = Ent.colors.card,
    )
}

/** A plain text field in the iOS style: no underline, grey placeholder. Put it in a GroupedSection or a dialog. */
@Composable
fun EntTextField(
    value: String,
    onChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
    singleLine: Boolean = false,
    minLines: Int = 1,
    maxLines: Int = if (singleLine) 1 else 8,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
    visualTransformation: androidx.compose.ui.text.input.VisualTransformation = androidx.compose.ui.text.input.VisualTransformation.None,
    enabled: Boolean = true,
    padded: Boolean = false,
) {
    Box(modifier.fillMaxWidth().then(if (padded) Modifier.padding(horizontal = 16.dp, vertical = 12.dp) else Modifier)) {
        if (value.isEmpty()) Text(placeholder, color = Ent.colors.tertiary, style = MaterialTheme.typography.bodyLarge, maxLines = if (singleLine) 1 else Int.MAX_VALUE)
        BasicTextField(
            value = value,
            onValueChange = onChange,
            singleLine = singleLine,
            minLines = minLines,
            maxLines = maxLines,
            enabled = enabled,
            textStyle = MaterialTheme.typography.bodyLarge.copy(color = Ent.colors.label),
            cursorBrush = androidx.compose.ui.graphics.SolidColor(Ent.colors.accent),
            keyboardOptions = keyboardOptions,
            visualTransformation = visualTransformation,
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

data class SheetAction(
    val title: String,
    val icon: ImageVector? = null,
    val destructive: Boolean = false,
    val enabled: Boolean = true,
    val onClick: () -> Unit,
)

/** An iOS action sheet or menu: a title and a list of actions, as a bottom sheet. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ActionSheet(title: String? = null, message: String? = null, actions: List<SheetAction>, onDismiss: () -> Unit) {
    val state = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = state, containerColor = Ent.colors.page, contentWindowInsets = { WindowInsets(0) }) {
        Column(Modifier.navigationBarsPadding().padding(bottom = 12.dp)) {
            if (title != null || message != null) {
                Column(Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 4.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    if (title != null) Text(title, style = MaterialTheme.typography.titleSmall, color = Ent.colors.secondary, textAlign = TextAlign.Center)
                    if (message != null) Text(message, style = MaterialTheme.typography.bodySmall, color = Ent.colors.secondary, textAlign = TextAlign.Center)
                }
            }
            GroupedSection {
                actions.forEachIndexed { index, action ->
                    if (index > 0) RowDivider(0.dp)
                    ListRow(
                        title = action.title,
                        icon = action.icon,
                        iconTint = if (action.destructive) Ent.colors.danger else Ent.colors.accent,
                        titleColor = if (action.destructive) Ent.colors.danger else Ent.colors.accent,
                        enabled = action.enabled,
                        onClick = {
                            onDismiss()
                            action.onClick()
                        },
                    )
                }
            }
            GroupedSection(modifier = Modifier.padding(bottom = 4.dp)) {
                ListRow(title = "Cancel", titleColor = Ent.colors.accent, onClick = onDismiss)
            }
        }
    }
}

/** A sheet presented over the screen, like SwiftUI's .sheet: full height, with its own navigation bar. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun EntSheet(onDismiss: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    val state = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = state,
        containerColor = Ent.colors.page,
        dragHandle = null,
        contentWindowInsets = { WindowInsets(0) },
    ) {
        Column(Modifier.fillMaxWidth().fillMaxSize(0.94f), content = content)
    }
}

// ---------------------------------------------------------------------------------------------
// Running actions
// ---------------------------------------------------------------------------------------------

/** Runs async actions from buttons, turning failures into a ShownError for [FailureAlert]. */
class ActionRunner(private val scope: CoroutineScope) {
    var failure by mutableStateOf<ShownError?>(null)
    var busy by mutableStateOf(false)
        private set

    fun run(block: suspend () -> Unit) {
        scope.launch {
            busy = true
            try {
                block()
            } catch (error: CancellationException) {
                throw error
            } catch (error: Throwable) {
                failure = ShownError(error)
            } finally {
                busy = false
            }
        }
    }
}

@Composable
fun rememberActionRunner(): ActionRunner {
    val scope = rememberCoroutineScope()
    return remember { ActionRunner(scope) }
}

// ---------------------------------------------------------------------------------------------
// Links, sharing and the clipboard
// ---------------------------------------------------------------------------------------------

/** Opens a page inside the app in a Custom Tab, the counterpart of Safari View Controller. */
fun openInApp(context: Context, url: String, dark: Boolean = false) {
    try {
        val colors = CustomTabColorSchemeParams.Builder().setToolbarColor(if (dark) 0xFF111113.toInt() else 0xFFF5F5F3.toInt()).build()
        CustomTabsIntent.Builder()
            .setShowTitle(true)
            .setDefaultColorSchemeParams(colors)
            .build()
            .launchUrl(context, Uri.parse(url))
    } catch (_: Exception) {
        openInBrowser(context, url)
    }
}

/** Opens a link in the person's browser (or the app that handles it). */
fun openInBrowser(context: Context, url: String) {
    try {
        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    } catch (_: Exception) {
        Toast.makeText(context, "No app can open that link.", Toast.LENGTH_SHORT).show()
    }
}

fun shareText(context: Context, text: String, title: String? = null) {
    val send = Intent(Intent.ACTION_SEND).apply {
        type = "text/plain"
        putExtra(Intent.EXTRA_TEXT, text)
        if (title != null) putExtra(Intent.EXTRA_TITLE, title)
    }
    context.startActivity(Intent.createChooser(send, null).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
}

fun copyText(context: Context, text: String, label: String = "ent") {
    val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
    clipboard.setPrimaryClip(ClipData.newPlainText(label, text))
}
