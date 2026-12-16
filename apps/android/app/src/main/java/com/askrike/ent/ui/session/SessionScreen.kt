package com.askrike.ent.ui.session

import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBackIos
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.BrokenImage
import androidx.compose.material.icons.outlined.Cancel
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.HourglassEmpty
import androidx.compose.material.icons.outlined.Memory
import androidx.compose.material.icons.outlined.MoreHoriz
import androidx.compose.material.icons.outlined.OpenInBrowser
import androidx.compose.material.icons.outlined.People
import androidx.compose.material.icons.outlined.Public
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.RemoveCircleOutline
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material.icons.outlined.StopCircle
import androidx.compose.material.icons.outlined.Unarchive
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.SubdirectoryArrowRight
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.ClaudeSession
import com.askrike.ent.kit.FeedState
import com.askrike.ent.kit.Inbox
import com.askrike.ent.kit.SessionActivity
import com.askrike.ent.kit.SessionImage
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.kit.SessionModel
import com.askrike.ent.kit.ServerURL
import com.askrike.ent.kit.ToolCall
import com.askrike.ent.kit.ToolInput
import com.askrike.ent.kit.ToolStatus
import com.askrike.ent.kit.activity
import com.askrike.ent.kit.displayTitle
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EntSheet
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.Router
import com.askrike.ent.ui.SessionLink
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.StatusDot
import com.askrike.ent.ui.copyText
import com.askrike.ent.ui.openInBrowser
import com.askrike.ent.ui.shareText
import kotlinx.coroutines.launch

/** The model families a session can switch to, as the iOS app's ModelChoice lists them. */
private data class SessionModelChoice(val value: String, val label: String) {
    companion object {
        val all = listOf(
            SessionModelChoice("", "Default"),
            SessionModelChoice("opus", "Opus"),
            SessionModelChoice("sonnet", "Sonnet"),
            SessionModelChoice("haiku", "Haiku"),
        )

        fun family(model: String): String {
            val lower = model.lowercase()
            return all.firstOrNull { it.value.isNotEmpty() && lower.contains(it.value) }?.value ?: ""
        }
    }
}

private enum class Sheet { Menu, Model, Share, SubSessions }

@Composable
fun SessionScreen(account: Account, key: SessionKey, nav: Nav) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val model = remember(key) { SessionModel(key, account) }
    val listState = rememberLazyListState()
    var stuck by remember { mutableStateOf(true) }
    var inspected by remember { mutableStateOf<ToolCall?>(null) }
    var viewedImage by remember { mutableStateOf<SessionImage?>(null) }
    var sheet by remember { mutableStateOf<Sheet?>(null) }
    var confirmArchive by remember { mutableStateOf(false) }
    var confirmDelete by remember { mutableStateOf(false) }
    var deleteError by remember { mutableStateOf<String?>(null) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle

    DisposableEffect(model, lifecycle) {
        model.isVisible = true
        model.start()
        var resumeWhenActive = false
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_START -> if (resumeWhenActive) {
                    resumeWhenActive = false
                    model.isVisible = true
                    model.reconnect()
                }
                Lifecycle.Event.ON_STOP -> if (model.isVisible) {
                    resumeWhenActive = true
                    model.isVisible = false
                    model.stop()
                }
                else -> {}
            }
        }
        lifecycle.addObserver(observer)
        onDispose {
            lifecycle.removeObserver(observer)
            model.isVisible = false
            model.dispose()
        }
    }
    LaunchedEffect(model) {
        snapshotFlow { model.session }.collect { model.sessionDidChange() }
    }
    LaunchedEffect(model) {
        snapshotFlow { account.messages.toMap() }.collect { model.messagesDidChange() }
    }

    fun open(url: String) {
        val uri = Uri.parse(url)
        if (SessionLink.parse(uri) != null && (uri.host == ServerURL.host(account.client.baseURL) || uri.scheme == "ent")) {
            Router.shared.open(uri)
            return
        }
        openInBrowser(context, url)
    }

    val session = model.session
    Column(Modifier.fillMaxSize().background(SessionColors.background)) {
        SessionBar(session, model.feed, onBack = nav::pop, onMore = { sheet = Sheet.Menu })
        Box(Modifier.weight(1f).fillMaxWidth()) {
            TranscriptList(
                model = model,
                state = listState,
                onStuckChange = { stuck = it },
                onInspect = { inspected = it },
                onImage = { viewedImage = it },
                onOpenURL = ::open,
            )
        }
        SessionDock(model, showsJump = !stuck, onJump = { scope.launch { listState.animateScrollToItem(0) } })
    }

    when (sheet) {
        Sheet.Menu -> ActionSheet(actions = menuActions(account, model, session, nav, onSheet = { sheet = it }, onArchive = { confirmArchive = true }, onDelete = { confirmDelete = true }, onRestore = {
            val current = session ?: return@menuActions
            scope.launch {
                try {
                    account.restore(current)
                } catch (error: Exception) {
                    deleteError = "Couldn't restore it. " + Account.describe(error)
                }
            }
        }, onShare = { shareText(context, it) }, onOpen = { openInBrowser(context, it) }, onInterrupt = { scope.launch { model.interrupt() } }), onDismiss = { if (sheet == Sheet.Menu) sheet = null })
        Sheet.SubSessions -> ActionSheet(
            title = "Sub-sessions",
            actions = session?.let { Inbox.children(it, account.sessions) }.orEmpty().map { child -> SheetAction(child.displayTitle) { nav.show(child.key) } },
            onDismiss = { if (sheet == Sheet.SubSessions) sheet = null },
        )
        Sheet.Model -> {
            val current = SessionModelChoice.family(session?.model ?: "")
            ActionSheet(
                title = "Model",
                actions = SessionModelChoice.all.map { choice ->
                    SheetAction(choice.label, icon = if (choice.value == current) Icons.Outlined.Check else null) { scope.launch { model.setModel(choice.value) } }
                },
                onDismiss = { if (sheet == Sheet.Model) sheet = null },
            )
        }
        Sheet.Share -> ActionSheet(
            title = "Share Read-Only",
            actions = listOf(
                SheetAction("Anyone with the Link", Icons.Outlined.Public) { scope.launch { model.shareURL(true)?.let { shareText(context, it) } } },
                SheetAction("Signed-In Members", Icons.Outlined.People) { scope.launch { model.shareURL(false)?.let { shareText(context, it) } } },
                SheetAction("Stop Sharing", Icons.Outlined.Cancel, destructive = true) { scope.launch { model.stopSharing() } },
            ),
            onDismiss = { if (sheet == Sheet.Share) sheet = null },
        )
        null -> {}
    }

    if (confirmArchive) {
        ConfirmDialog(
            title = "Archive this session?",
            message = "Claude stops working in it. You can restore it from the archive.",
            confirm = "Archive",
            onConfirm = {
                val current = session ?: return@ConfirmDialog
                scope.launch {
                    try {
                        account.archive(current)
                    } catch (error: Exception) {
                        deleteError = "Couldn't archive it. " + Account.describe(error)
                    }
                }
            },
            onDismiss = { confirmArchive = false },
        )
    }
    if (confirmDelete) {
        ConfirmDialog(
            title = "Delete this session?",
            message = "Its transcript is removed from the sandbox for good.",
            confirm = "Delete Session",
            onConfirm = {
                val current = session ?: return@ConfirmDialog
                scope.launch {
                    try {
                        account.delete(current)
                        nav.pop()
                    } catch (error: Exception) {
                        deleteError = "Couldn't delete it. " + Account.describe(error)
                    }
                }
            },
            onDismiss = { confirmDelete = false },
        )
    }
    deleteError?.let { message ->
        AlertDialog(
            onDismissRequest = { deleteError = null },
            title = { Text("Something Went Wrong") },
            text = { Text(message) },
            confirmButton = { TextButton(onClick = { deleteError = null }) { Text("OK") } },
            containerColor = Ent.colors.card,
        )
    }
    FailureAlert("Something Went Wrong", model.lastFailure) { model.clearError() }

    inspected?.let { call -> ToolDetailSheet(call) { inspected = null } }
    viewedImage?.let { image -> ImageViewer(account, key, image) { viewedImage = null } }
}

private fun menuActions(
    account: Account,
    model: SessionModel,
    session: ClaudeSession?,
    nav: Nav,
    onSheet: (Sheet) -> Unit,
    onArchive: () -> Unit,
    onDelete: () -> Unit,
    onRestore: () -> Unit,
    onShare: (String) -> Unit,
    onOpen: (String) -> Unit,
    onInterrupt: () -> Unit,
): List<SheetAction> {
    val actions = mutableListOf<SheetAction>()
    if (session != null) {
        val children = Inbox.children(session, account.sessions)
        if (children.isNotEmpty()) actions += SheetAction("Sub-sessions (${children.size})", Icons.Outlined.SubdirectoryArrowRight) { onSheet(Sheet.SubSessions) }
        if (!session.archived && (session.running || model.working)) {
            val current = SessionModelChoice.all.firstOrNull { it.value == SessionModelChoice.family(session.model) }?.label ?: "Default"
            actions += SheetAction("Model: $current", Icons.Outlined.Memory) { onSheet(Sheet.Model) }
        }
        actions += SheetAction("Share Read-Only", Icons.Outlined.Visibility) { onSheet(Sheet.Share) }
        actions += SheetAction("Send Link", Icons.Outlined.Share) { onShare(account.sessionURL(session)) }
        actions += SheetAction("Open in Browser", Icons.Outlined.OpenInBrowser) { onOpen(account.sessionURL(session)) }
        if (model.working) actions += SheetAction("Interrupt Claude", Icons.Outlined.StopCircle) { onInterrupt() }
        if (session.archived) {
            actions += SheetAction("Restore", Icons.Outlined.Unarchive, onClick = onRestore)
        } else {
            actions += SheetAction("Archive", Icons.Outlined.Archive, onClick = onArchive)
        }
        actions += SheetAction("Delete", Icons.Outlined.Delete, destructive = true, onClick = onDelete)
    }
    actions += SheetAction("Reconnect", Icons.Outlined.Refresh) { model.reconnect() }
    return actions
}

/** The navigation bar: back, the session's title with a status dot and line, and the More menu. */
@Composable
private fun SessionBar(session: ClaudeSession?, feed: FeedState, onBack: () -> Unit, onMore: () -> Unit) {
    val colors = Ent.colors
    Column(Modifier.fillMaxWidth().background(SessionColors.bar)) {
        Box(Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.statusBars).height(52.dp)) {
            Row(
                Modifier.align(Alignment.CenterStart).padding(start = 4.dp).clip(RoundedCornerShape(8.dp)).clickable(onClick = onBack).padding(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.AutoMirrored.Filled.ArrowBackIos, contentDescription = "Back", tint = colors.accent, modifier = Modifier.size(18.dp))
            }
            Column(Modifier.align(Alignment.Center).padding(horizontal = 56.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(session?.displayTitle ?: "Session", style = MaterialTheme.typography.titleMedium, color = colors.label, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    StatusDot(dotColor(session, feed), 6.dp)
                    Spacer(Modifier.width(4.dp))
                    Text(subtitle(session, feed), style = MaterialTheme.typography.labelMedium, color = colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
            IconButton(onClick = onMore, modifier = Modifier.align(Alignment.CenterEnd).padding(end = 4.dp)) {
                Icon(Icons.Outlined.MoreHoriz, contentDescription = "More", tint = colors.accent)
            }
        }
        androidx.compose.material3.HorizontalDivider(thickness = 0.5.dp, color = colors.separator)
    }
}

private fun subtitle(session: ClaudeSession?, feed: FeedState): String {
    val sandbox = session?.sandboxName ?: ""
    return when (feed) {
        FeedState.Connecting -> if (sandbox.isEmpty()) "Connecting…" else "$sandbox · Connecting…"
        is FeedState.Retrying -> "Reconnecting…"
        is FeedState.Unavailable -> "$sandbox · Offline"
        FeedState.Live -> if (session == null) sandbox else "$sandbox · ${session.activity.label}"
    }
}

@Composable
private fun dotColor(session: ClaudeSession?, feed: FeedState): Color {
    val colors = Ent.colors
    return when (feed) {
        FeedState.Live -> when (session?.activity) {
            SessionActivity.NeedsYou -> colors.warning
            SessionActivity.Working, SessionActivity.Starting -> colors.accent
            else -> colors.success
        }
        FeedState.Connecting, is FeedState.Retrying -> colors.warning
        is FeedState.Unavailable -> colors.danger
    }
}

/** A tool step's input and result, in monospace, with Copy. */
@Composable
private fun ToolDetailSheet(call: ToolCall, onDismiss: () -> Unit) {
    val colors = Ent.colors
    val context = LocalContext.current
    EntSheet(onDismiss = onDismiss) {
        EntScreen(title = call.phrase, largeTitle = false, background = colors.page, actions = { BarText("Done", bold = true, onClick = onDismiss) }) {
            item {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
                    DetailSection("Input", ToolInput.pretty(call.input)) { copyText(context, it) }
                    val result = call.result
                    if (result != null) {
                        DetailSection(if (call.status == ToolStatus.Error) "Error" else "Result", result + if (call.resultTruncated) "\n…" else "") { copyText(context, it) }
                    } else {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Icon(if (call.status == ToolStatus.Running) Icons.Outlined.HourglassEmpty else Icons.Outlined.RemoveCircleOutline, contentDescription = null, tint = colors.secondary, modifier = Modifier.size(18.dp))
                            Spacer(Modifier.width(6.dp))
                            Text(if (call.status == ToolStatus.Running) "Still running" else "No result", color = colors.secondary, style = MaterialTheme.typography.bodyLarge)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DetailSection(title: String, text: String, onCopy: (String) -> Unit) {
    val colors = Ent.colors
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(title, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.SemiBold, color = colors.secondary, modifier = Modifier.weight(1f))
            IconButton(onClick = { onCopy(text) }, modifier = Modifier.size(32.dp)) {
                Icon(Icons.Outlined.ContentCopy, contentDescription = "Copy $title", tint = colors.accent, modifier = Modifier.size(18.dp))
            }
        }
        SelectionContainer {
            Text(
                text.ifEmpty { "—" },
                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                color = colors.label,
                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp)).background(SessionColors.secondary).padding(12.dp),
            )
        }
    }
}

/** A screenshot or attached image, full screen, pinch to zoom. */
@Composable
private fun ImageViewer(account: Account, key: SessionKey, image: SessionImage, onDismiss: () -> Unit) {
    var loaded by remember { mutableStateOf<ImageBitmap?>(SessionImages.cached(key, image.ref)) }
    var failed by remember { mutableStateOf(false) }
    LaunchedEffect(image.ref) {
        if (loaded != null) return@LaunchedEffect
        try {
            loaded = SessionImages.load(account, key, image.ref)
            failed = loaded == null
        } catch (error: kotlinx.coroutines.CancellationException) {
            throw error
        } catch (_: Exception) {
            failed = true
        }
    }
    EntSheet(onDismiss = onDismiss) {
        EntScreen(title = "", largeTitle = false, actions = { BarText("Done", bold = true, onClick = onDismiss) }) {
            item {
                Box(Modifier.fillMaxWidth().height(640.dp), contentAlignment = Alignment.Center) {
                    val bitmap = loaded
                    when {
                        bitmap != null -> {
                            var scale by remember { mutableFloatStateOf(1f) }
                            var offset by remember { mutableStateOf(androidx.compose.ui.geometry.Offset.Zero) }
                            val state = rememberTransformableState { zoom, pan, _ ->
                                scale = (scale * zoom).coerceIn(1f, 6f)
                                offset = if (scale == 1f) androidx.compose.ui.geometry.Offset.Zero else offset + pan
                            }
                            androidx.compose.foundation.Image(
                                bitmap,
                                contentDescription = null,
                                contentScale = ContentScale.Fit,
                                modifier = Modifier
                                    .fillMaxSize()
                                    .transformable(state)
                                    .graphicsLayer {
                                        scaleX = scale
                                        scaleY = scale
                                        translationX = offset.x
                                        translationY = offset.y
                                    },
                            )
                        }
                        failed -> EmptyState(Icons.Outlined.BrokenImage, "Can't Load Image")
                        else -> Spinner(28.dp)
                    }
                }
            }
        }
    }
}

