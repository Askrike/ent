package com.askrike.ent.ui.session

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Cancel
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.SessionImage
import com.askrike.ent.kit.SessionModel
import com.askrike.ent.kit.ToolCall
import com.askrike.ent.kit.ToolStatus
import com.askrike.ent.kit.TranscriptItem
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.copyText
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.withContext

/**
 * The transcript, newest at the bottom. Drawn as a reversed lazy list so it stays pinned to the bottom as rows
 * arrive, and older history added above never moves what you are reading. Markdown renders off the main thread.
 */
@Composable
fun TranscriptList(
    model: SessionModel,
    state: LazyListState,
    onStuckChange: (Boolean) -> Unit,
    onInspect: (ToolCall) -> Unit,
    onImage: (SessionImage) -> Unit,
    onOpenURL: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = Ent.colors
    val items = model.items
    val earlier = model.log.earlierAvailable
    val loadingEarlier = model.loadingEarlier
    val openURL by rememberUpdatedState(onOpenURL)
    val renderings = remember { mutableStateMapOf<String, Pair<String, List<RenderedBlock>>>() }
    val expanded = remember { mutableStateMapOf<String, Boolean>() }
    var copying by remember { mutableStateOf<String?>(null) }
    val haptics = LocalHapticFeedback.current
    val context = LocalContext.current

    LaunchedEffect(items, colors) {
        val needed = items.mapNotNull { item ->
            val text = (item.content as? TranscriptItem.Content.Assistant)?.text ?: return@mapNotNull null
            if (renderings[item.id]?.first == text) null else item.id to text
        }
        if (needed.isNotEmpty()) {
            val rendered = withContext(Dispatchers.Default) {
                needed.map { (id, text) -> Triple(id, text, MarkdownRenderer.render(text, colors) { openURL(it) }) }
            }
            for ((id, text, blocks) in rendered) renderings[id] = text to blocks
        }
        val live = items.map { it.id }.toSet()
        renderings.keys.retainAll(live)
        expanded.keys.retainAll(live)
    }

    val reversed = remember(items) { items.asReversed() }
    val stuck by remember { derivedStateOf { state.firstVisibleItemIndex == 0 && state.firstVisibleItemScrollOffset < 80 } }
    LaunchedEffect(Unit) {
        snapshotFlow { stuck }.distinctUntilChanged().collect { onStuckChange(it) }
    }
    // A row added below the newest keeps the old one anchored, so follow it down while pinned to the bottom.
    // Only the person scrolling decides whether we follow: new rows arriving must not count as scrolling away.
    var follow by remember { mutableStateOf(true) }
    LaunchedEffect(Unit) {
        snapshotFlow { state.isScrollInProgress to stuck }.collect { (scrolling, atBottom) ->
            if (scrolling || atBottom) follow = atBottom
        }
    }
    LaunchedEffect(reversed) {
        if (!follow || reversed.isEmpty()) return@LaunchedEffect
        if (state.firstVisibleItemIndex in 1..3) state.animateScrollToItem(0)
        else if (state.firstVisibleItemIndex != 0 || state.firstVisibleItemScrollOffset != 0) state.scrollToItem(0)
    }
    LaunchedEffect(earlier, loadingEarlier) {
        snapshotFlow { state.layoutInfo.visibleItemsInfo.lastOrNull()?.index to state.layoutInfo.totalItemsCount }
            .collect { (last, total) ->
                if (earlier && !loadingEarlier && last != null && total > 0 && last >= total - 3 && state.isScrollInProgress) model.loadEarlier()
            }
    }

    LazyColumn(
        state = state,
        reverseLayout = true,
        modifier = modifier.fillMaxSize().background(SessionColors.background),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(top = 8.dp, bottom = 8.dp),
    ) {
        items(reversed, key = { it.id }, contentType = { it.content::class }) { item ->
            Box(Modifier.animateItem(fadeInSpec = null, fadeOutSpec = null)) {
                when (val content = item.content) {
                    is TranscriptItem.Content.User -> UserRow(content, onImage = onImage, onLongPress = { if (content.text.isNotEmpty()) copying = content.text })
                    is TranscriptItem.Content.Assistant -> {
                        val blocks = renderings[item.id]?.takeIf { it.first == content.text }?.second
                        Box(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 6.dp, bottom = 10.dp)) {
                            if (blocks != null) {
                                MarkdownBlocks(blocks)
                            } else {
                                Text(content.text, style = MaterialTheme.typography.bodyLarge, color = colors.label)
                            }
                        }
                    }
                    is TranscriptItem.Content.Notice -> Text(
                        content.text,
                        style = MaterialTheme.typography.bodySmall,
                        color = colors.secondary,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
                    )
                    is TranscriptItem.Content.Tools -> ToolGroup(
                        calls = content.calls,
                        expanded = expanded[item.id] == true,
                        onToggle = {
                            expanded[item.id] = expanded[item.id] != true
                            haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        },
                        onInspect = onInspect,
                        onLongPress = {
                            copying = content.calls.joinToString("\n") { call -> call.detail.ifEmpty { call.phrase } }
                        },
                    )
                }
            }
        }
        if (earlier) {
            item(key = "__earlier") {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clickable(enabled = !loadingEarlier) { model.loadEarlier() }
                        .padding(vertical = 12.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (loadingEarlier) {
                        Spinner(16.dp)
                        Spacer(Modifier.width(8.dp))
                    }
                    Text(
                        if (loadingEarlier) "Loading earlier messages…" else "Show earlier messages",
                        style = MaterialTheme.typography.bodyMedium,
                        color = colors.accent,
                    )
                }
            }
        }
    }

    copying?.let { text ->
        ActionSheet(actions = listOf(SheetAction("Copy", icon = Icons.Outlined.ContentCopy) { copyText(context, text) }), onDismiss = { copying = null })
    }
}

@Composable
private fun UserRow(content: TranscriptItem.Content.User, onImage: (SessionImage) -> Unit, onLongPress: () -> Unit) {
    val colors = Ent.colors
    Column(
        Modifier.fillMaxWidth().padding(start = 60.dp, end = 16.dp, top = 10.dp, bottom = 10.dp),
        horizontalAlignment = Alignment.End,
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (content.from.isNotEmpty()) {
            Text(content.from, style = MaterialTheme.typography.labelMedium.copy(fontSize = MaterialTheme.typography.labelSmall.fontSize * 1.1f), color = colors.secondary)
        }
        if (content.text.isNotEmpty()) {
            Box(
                Modifier
                    .clip(RoundedCornerShape(18.dp))
                    .background(colors.accent.copy(alpha = 0.14f))
                    .combinedClickable(onClick = {}, onLongClick = onLongPress)
                    .padding(horizontal = 14.dp, vertical = 9.dp),
            ) {
                Text(content.text, style = MaterialTheme.typography.bodyLarge, color = colors.label)
            }
        }
        if (content.images.isNotEmpty()) {
            Row(
                Modifier
                    .clip(CircleShape)
                    .background(colors.fill)
                    .clickable { onImage(content.images.first()) }
                    .padding(horizontal = 12.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Outlined.Image, contentDescription = null, tint = colors.accent, modifier = Modifier.size(16.dp))
                Spacer(Modifier.width(6.dp))
                Text(if (content.images.size == 1) "1 image" else "${content.images.size} images", style = MaterialTheme.typography.bodySmall, color = colors.accent)
            }
        }
    }
}

@Composable
private fun ToolGroup(
    calls: List<ToolCall>,
    expanded: Boolean,
    onToggle: () -> Unit,
    onInspect: (ToolCall) -> Unit,
    onLongPress: () -> Unit,
) {
    val colors = Ent.colors
    val running = calls.any { it.status == ToolStatus.Running }
    val failed = calls.any { it.status == ToolStatus.Error }
    val last = calls.lastOrNull()
    val phrase = last?.phrase ?: ""
    Column(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 4.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(SessionColors.secondary)
            .animateContentSize()
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            Modifier.fillMaxWidth().combinedClickable(onClick = onToggle, onLongClick = onLongPress),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (running) {
                Spinner(15.dp)
            } else {
                Icon(
                    if (failed) Icons.Filled.Warning else (last?.kind?.icon ?: Icons.Filled.Warning),
                    contentDescription = null,
                    tint = if (failed) colors.danger else colors.secondary,
                    modifier = Modifier.size(15.dp),
                )
            }
            Spacer(Modifier.width(8.dp))
            Text(
                if (calls.size == 1) phrase else "${calls.size} steps · $phrase",
                style = MaterialTheme.typography.bodySmall,
                color = colors.secondary,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Spacer(Modifier.width(8.dp))
            Icon(if (expanded) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown, contentDescription = if (expanded) "Collapse steps" else "Show each step", tint = colors.tertiary, modifier = Modifier.size(16.dp))
        }
        if (expanded) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                for (call in calls) ToolRow(call) { onInspect(call) }
            }
        }
    }
}

@Composable
private fun ToolRow(call: ToolCall, onClick: () -> Unit) {
    val colors = Ent.colors
    val error = call.status == ToolStatus.Error
    Row(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(
            if (error) Icons.Filled.Cancel else call.kind.icon,
            contentDescription = null,
            tint = if (error) colors.danger else colors.secondary,
            modifier = Modifier.width(20.dp).size(14.dp),
        )
        Spacer(Modifier.width(8.dp))
        Column(Modifier.weight(1f)) {
            Text(call.phrase, style = MaterialTheme.typography.bodySmall, color = colors.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val detail = call.detail
            if (detail.isNotEmpty() && detail != call.phrase) {
                Text(detail, style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace), color = colors.secondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
        Spacer(Modifier.width(8.dp))
        Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, contentDescription = null, tint = colors.tertiary, modifier = Modifier.size(14.dp))
    }
}

