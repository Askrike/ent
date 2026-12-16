package com.askrike.ent.ui.settings

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Remove
import androidx.compose.material.icons.filled.UnfoldMore
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import com.askrike.ent.ui.Ent
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

// Form controls in the iOS style, shared by Settings and Routines.

/** A picker row: the label, the chosen value in grey, and a menu of options, like SwiftUI's menu Picker in a Form. */
@Composable
internal fun <T> PickerRow(
    label: String,
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    enabled: Boolean = true,
) {
    var open by remember { mutableStateOf(false) }
    val shown = options.firstOrNull { it.first == selected }?.second ?: ""
    Box {
        Row(
            Modifier
                .fillMaxWidth()
                .clickable(enabled = enabled) { open = true }
                .heightIn(min = 44.dp)
                .padding(horizontal = 16.dp, vertical = 10.dp)
                .alpha(if (enabled) 1f else 0.4f),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
            Spacer(Modifier.width(12.dp))
            Spacer(Modifier.weight(1f))
            Text(shown, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
            Icon(Icons.Default.UnfoldMore, contentDescription = null, tint = Ent.colors.secondary, modifier = Modifier.size(16.dp))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }, modifier = Modifier.background(Ent.colors.card), offset = androidx.compose.ui.unit.DpOffset(200.dp, 0.dp)) {
            options.forEach { (value, text) ->
                DropdownMenuItem(
                    text = { Text(text, color = Ent.colors.label) },
                    leadingIcon = { if (value == selected) Icon(Icons.Default.Check, null, tint = Ent.colors.accent) else Spacer(Modifier.size(24.dp)) },
                    onClick = {
                        open = false
                        onSelect(value)
                    },
                )
            }
        }
    }
}

/** A row with a label and an iOS-style switch. */
@Composable
internal fun ToggleRow(label: String, checked: Boolean, onChange: (Boolean) -> Unit, enabled: Boolean = true) {
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(enabled = enabled) { onChange(!checked) }
            .heightIn(min = 44.dp)
            .padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label, modifier = Modifier.weight(1f))
        Switch(
            checked = checked,
            onCheckedChange = onChange,
            enabled = enabled,
            colors = SwitchDefaults.colors(
                checkedTrackColor = Ent.colors.success,
                checkedThumbColor = Color.White,
                uncheckedTrackColor = Ent.colors.fill,
                uncheckedThumbColor = Color.White,
                uncheckedBorderColor = Color.Transparent,
                checkedBorderColor = Color.Transparent,
            ),
        )
    }
}

/** SwiftUI's Stepper: a label and − / + buttons. */
@Composable
internal fun StepperRow(label: String, value: Int, range: IntRange, onChange: (Int) -> Unit) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label, modifier = Modifier.weight(1f))
        Row(Modifier.clip(RoundedCornerShape(8.dp)).background(Ent.colors.fill)) {
            StepButton(Icons.Default.Remove, value > range.first) { onChange(value - 1) }
            Box(Modifier.width(0.5.dp).height(32.dp).background(Ent.colors.separator).align(Alignment.CenterVertically))
            StepButton(Icons.Default.Add, value < range.last) { onChange(value + 1) }
        }
    }
}

@Composable
private fun StepButton(icon: ImageVector, enabled: Boolean, onClick: () -> Unit) {
    Box(
        Modifier.size(width = 46.dp, height = 32.dp).clickable(enabled = enabled, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(icon, contentDescription = null, tint = Ent.colors.label.copy(alpha = if (enabled) 1f else 0.3f), modifier = Modifier.size(18.dp))
    }
}

/** A tappable value row, used for date and time pickers: label on the left, the value in a grey capsule on the right. */
@Composable
internal fun ValueButtonRow(label: String, values: List<Pair<String, () -> Unit>>) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label, modifier = Modifier.weight(1f))
        values.forEachIndexed { index, (text, onClick) ->
            if (index > 0) Spacer(Modifier.width(6.dp))
            Text(
                text,
                style = MaterialTheme.typography.bodyLarge,
                color = Ent.colors.label,
                modifier = Modifier.clip(RoundedCornerShape(6.dp)).background(Ent.colors.fill).clickable(onClick = onClick).padding(horizontal = 10.dp, vertical = 5.dp),
            )
        }
    }
}

/** A label and a grey value, like LabeledContent. */
@Composable
internal fun LabeledRow(label: String, value: String) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
        Spacer(Modifier.width(12.dp))
        Text(
            value,
            style = MaterialTheme.typography.bodyLarge,
            color = Ent.colors.secondary,
            modifier = Modifier.weight(1f),
            textAlign = androidx.compose.ui.text.style.TextAlign.End,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/** iOS's segmented control. */
@Composable
internal fun <T> SegmentedControl(options: List<Pair<T, String>>, selected: T, onSelect: (T) -> Unit, modifier: Modifier = Modifier) {
    Row(
        modifier.fillMaxWidth().clip(RoundedCornerShape(9.dp)).background(Ent.colors.fill).padding(2.dp),
        horizontalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        options.forEach { (value, text) ->
            val on = value == selected
            Box(
                Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(7.dp))
                    .background(if (on) (if (Ent.colors.dark) Color(0xFF636366) else Color.White) else Color.Transparent)
                    .clickable { onSelect(value) }
                    .padding(vertical = 6.dp),
                contentAlignment = Alignment.Center,
            ) {
                Text(text, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.label, fontWeight = if (on) androidx.compose.ui.text.font.FontWeight.SemiBold else null)
            }
        }
    }
}

data class SwipeAction(val title: String, val icon: ImageVector, val color: Color, val onClick: () -> Unit)

/** A row with iOS swipe actions: drag right for [leading], left for [trailing]; tapping an action closes the row. */
@Composable
internal fun SwipeActionsRow(
    leading: List<SwipeAction> = emptyList(),
    trailing: List<SwipeAction> = emptyList(),
    content: @Composable () -> Unit,
) {
    val density = LocalDensity.current
    val actionWidth = with(density) { 76.dp.toPx() }
    val offset = remember { Animatable(0f) }
    val scope = rememberCoroutineScope()
    val maxRight = leading.size * actionWidth
    val maxLeft = trailing.size * actionWidth
    fun close() = scope.launch { offset.animateTo(0f, tween(200)) }
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        Box(Modifier.matchParentSize()) {
            if (offset.value > 0) {
                Row(Modifier.fillMaxHeight().align(Alignment.CenterStart)) {
                    leading.forEach { action -> SwipeButton(action, with(density) { (offset.value / leading.size).toDp() }) { close(); action.onClick() } }
                }
            } else if (offset.value < 0) {
                Row(Modifier.fillMaxHeight().align(Alignment.CenterEnd)) {
                    trailing.forEach { action -> SwipeButton(action, with(density) { (-offset.value / trailing.size).toDp() }) { close(); action.onClick() } }
                }
            }
        }
        Box(
            Modifier
                .offset { IntOffset(offset.value.roundToInt(), 0) }
                .background(Ent.colors.card)
                .pointerInput(leading.size, trailing.size) {
                    detectHorizontalDragGestures(
                        onDragEnd = {
                            scope.launch {
                                val target = when {
                                    offset.value > maxRight / 2 -> maxRight
                                    offset.value < -maxLeft / 2 -> -maxLeft
                                    else -> 0f
                                }
                                offset.animateTo(target, tween(200))
                            }
                        },
                        onDragCancel = { close() },
                    ) { change, amount ->
                        change.consume()
                        scope.launch { offset.snapTo((offset.value + amount).coerceIn(-maxLeft, maxRight)) }
                    }
                },
        ) { content() }
    }
}

@Composable
private fun SwipeButton(action: SwipeAction, width: androidx.compose.ui.unit.Dp, onClick: () -> Unit) {
    Column(
        Modifier.width(width).fillMaxHeight().background(action.color).clickable(onClick = onClick),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        if (width > 40.dp) {
            Icon(action.icon, contentDescription = action.title, tint = Color.White, modifier = Modifier.size(20.dp))
            Text(action.title, color = Color.White, style = MaterialTheme.typography.labelSmall, maxLines = 1)
        }
    }
}

internal val modelChoices = listOf("" to "Default", "opus" to "Opus", "sonnet" to "Sonnet", "haiku" to "Haiku")
