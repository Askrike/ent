package com.askrike.ent.ui.sandboxes

import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreHoriz
import androidx.compose.material.icons.outlined.Cancel
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.DesktopWindows
import androidx.compose.material.icons.outlined.EditNote
import androidx.compose.material.icons.outlined.Explore
import androidx.compose.material.icons.outlined.FileCopy
import androidx.compose.material.icons.outlined.Inventory2
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.MoreHoriz
import androidx.compose.material.icons.outlined.OpenInBrowser
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.APIClient
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.ListeningPort
import com.askrike.ent.kit.Port
import com.askrike.ent.kit.Sandbox
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.kit.Usage
import com.askrike.ent.kit.sizeLabel
import com.askrike.ent.kit.sortDate
import com.askrike.ent.kit.specs
import com.askrike.ent.kit.stopNote
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.BarIcon
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.ControlSize
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.InkButton
import com.askrike.ent.ui.ListRow
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.Route
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.TextPromptDialog
import com.askrike.ent.ui.copyText
import com.askrike.ent.ui.newsession.NewSessionSheet
import com.askrike.ent.ui.openInApp
import com.askrike.ent.ui.openInBrowser
import com.askrike.ent.ui.rememberActionRunner
import com.askrike.ent.ui.sessions.SessionRow
import com.askrike.ent.ui.shareText
import kotlinx.coroutines.delay
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale

private enum class SandboxPrompt(val title: String, val message: String, val action: String) {
    Rename("Rename Sandbox", "Sessions and previews keep working under the new name.", "Rename"),
    Fork("Fork Sandbox", "Copies this sandbox's disk into a new sandbox. Leave the name empty for a random one.", "Fork"),
    Template("Save as Template", "Saves this sandbox's disk so new sandboxes can start from it.", "Save"),
}

private data class PreviewPort(val port: Int, val process: String, val hosted: Port?)

private const val SESSIONS_SHOWN = 8

@Composable
fun SandboxDetailScreen(account: Account, sandboxId: String, nav: Nav) {
    val sandbox = account.sandbox(sandboxId)
    if (sandbox == null) {
        EntScreen(title = "", largeTitle = false, onBack = nav::pop) {
            item { EmptyState(Icons.Outlined.Inventory2, "Sandbox Not Found", "It may have been deleted.") }
        }
        return
    }
    SandboxDetail(account, sandbox, nav)
}

@Composable
private fun SandboxDetail(account: Account, sandbox: Sandbox, nav: Nav) {
    val context = LocalContext.current
    val stats = remember(sandbox.id) { SandboxStatsModel(account, sandbox.id) }
    var listening by remember { mutableStateOf<List<ListeningPort>>(emptyList()) }
    var opening by remember { mutableStateOf<Int?>(null) }
    var notice by remember { mutableStateOf<String?>(null) }
    var composing by remember { mutableStateOf(false) }
    var prompt by remember { mutableStateOf<Pair<SandboxPrompt, String>?>(null) }
    var confirmDelete by remember { mutableStateOf(false) }
    var showAllSessions by remember { mutableStateOf(false) }
    var menu by remember { mutableStateOf(false) }
    var portMenu by remember { mutableStateOf<PreviewPort?>(null) }
    var confirmPublic by remember { mutableStateOf<Int?>(null) }
    val actions = rememberActionRunner()
    val scope = rememberCoroutineScope()
    val dark = Ent.colors.dark
    val running = sandbox.state == SandboxState.Running
    val busy = sandbox.id in account.busySandboxes

    suspend fun loadPorts() {
        if (account.sandbox(sandbox.id)?.state != SandboxState.Running) {
            listening = emptyList()
            return
        }
        runCatching { account.client.listeningPorts(sandbox.id) }.getOrNull()?.let { listening = it }
    }

    DisposableEffect(stats) {
        stats.start()
        onDispose { stats.stop() }
    }
    LaunchedEffect(sandbox.state) { loadPorts() }

    fun openPort(port: Int) {
        opening = port
        actions.run {
            try {
                openInApp(context, account.previewURL(sandbox.id, port), dark)
            } finally {
                opening = null
            }
        }
    }

    val memoryPoints = stats.stats?.memTotalMB?.takeIf { it > 0 }?.let { total ->
        stats.usage.map { UsagePoint(it.t, it.memUsedMB / total) }
    } ?: emptyList()

    EntScreen(
        title = sandbox.name,
        largeTitle = false,
        onBack = nav::pop,
        backLabel = "Sandboxes",
        actions = { BarIcon(Icons.Outlined.MoreHoriz, "More", enabled = !busy) { menu = true } },
        onRefresh = {
            account.reload()
            loadPorts()
            stats.poll()
        },
    ) {
        item(key = "state") {
            GroupedSection {
                Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    StateDot(sandbox.state)
                    Spacer(Modifier.width(12.dp))
                    Text(sandbox.state.label, style = MaterialTheme.typography.titleMedium, color = Ent.colors.label, modifier = Modifier.weight(1f))
                    when {
                        busy || sandbox.state.isTransitioning -> Spinner()
                        running -> SoftButton("Stop", onClick = { actions.run { account.stop(sandbox) } })
                        sandbox.state == SandboxState.Stopped || sandbox.state == SandboxState.Error ->
                            InkButton("Start", onClick = { actions.run { account.start(sandbox) } })
                    }
                }
                if (sandbox.error.isNotEmpty()) {
                    Text(sandbox.error, style = MaterialTheme.typography.bodySmall, color = Ent.colors.danger, modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 12.dp))
                }
                sandbox.stopNote?.let {
                    Text(it, style = MaterialTheme.typography.bodySmall, color = Ent.colors.secondary, modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 12.dp))
                }
            }
        }
        if (running) {
            item(key = "usage") {
                val current = stats.stats
                GroupedSection(header = "Usage", footer = "The last hour, updated every few seconds.") {
                    UsageMeter(
                        "CPU",
                        current?.cpu?.let { String.format(Locale.US, "%.0f%%", it) } ?: "—",
                        stats.usage.map { UsagePoint(it.t, it.cpu / 100) },
                        null,
                    )
                    RowDivider()
                    UsageMeter(
                        "Memory",
                        current?.let { "${Usage.memory(it.memUsedMB)} of ${Usage.memory(it.memTotalMB)}" } ?: "—",
                        memoryPoints,
                        if (memoryPoints.isEmpty()) current?.memoryFraction else null,
                    )
                    RowDivider()
                    UsageMeter(
                        "Disk",
                        current?.let { String.format(Locale.US, "%.1f of %.0f GB", it.diskUsedGB, it.diskTotalGB) } ?: "—",
                        emptyList(),
                        current?.diskFraction ?: 0.0,
                    )
                }
            }
        }
        item(key = "details") {
            GroupedSection(header = "Details") {
                val specs = sandbox.specs
                Labeled("Size", if (specs.isEmpty()) sandbox.sizeLabel else "${sandbox.sizeLabel} · $specs")
                val started = sandbox.startedAt
                if (started != null && running) {
                    RowDivider()
                    val formatted = DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT).format(started.atZone(ZoneId.systemDefault()))
                    Labeled("Started", "$formatted · up ${Usage.uptime(started)}")
                }
                val load = stats.stats?.load1
                if (load != null && running) {
                    RowDivider()
                    Labeled("Load", String.format(Locale.US, "%.2f", load))
                }
                if (sandbox.repos.isNotEmpty()) {
                    RowDivider()
                    Labeled("Repositories", sandbox.repos.joinToString(", "))
                }
                if (sandbox.template.isNotEmpty()) {
                    RowDivider()
                    Labeled("Template", sandbox.template)
                }
            }
        }
        item(key = "sessions") {
            val sessions = account.sessions.filter { it.sandboxId == sandbox.id && !it.archived }.sortedByDescending { it.sortDate }
            GroupedSection(header = "Sessions") {
                val shown = if (showAllSessions) sessions else sessions.take(SESSIONS_SHOWN)
                shown.forEach { session ->
                    SessionRow(session, 0, background = Ent.colors.card) { nav.push(Route.Session(session.key)) }
                    RowDivider(46.dp)
                }
                if (sessions.size > SESSIONS_SHOWN) {
                    ListRow(
                        title = if (showAllSessions) "Show Fewer" else "Show All ${sessions.size}",
                        titleColor = Ent.colors.accent,
                        onClick = { showAllSessions = !showAllSessions },
                    )
                    RowDivider()
                }
                ListRow(
                    title = "New Session",
                    icon = Icons.Outlined.EditNote,
                    titleColor = Ent.colors.accent,
                    enabled = running,
                    onClick = { composing = true },
                )
            }
        }
        item(key = "previews") {
            val ports = previewPorts(sandbox, listening)
            GroupedSection(header = "Previews", footer = "A private link works for 7 days on any device. A public link works for anyone until you stop sharing it.") {
                if (ports.isEmpty()) {
                    Text(
                        if (running) "Nothing is listening on a port yet." else "Start the sandbox to see its ports.",
                        color = Ent.colors.secondary,
                        style = MaterialTheme.typography.bodyLarge,
                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                    )
                }
                ports.forEachIndexed { index, port ->
                    if (index > 0) RowDivider()
                    PortRow(port, opening == port.port, running, open = { openPort(port.port) }, options = { portMenu = port })
                }
            }
        }
        item(key = "links") {
            GroupedSection(footer = "The terminal and desktop open in your browser.") {
                ListRow("Terminal", icon = Icons.Outlined.Terminal, titleColor = Ent.colors.accent, onClick = { openInBrowser(context, account.terminalURL(sandbox.name)) })
                RowDivider(52.dp)
                ListRow("Desktop", icon = Icons.Outlined.DesktopWindows, titleColor = Ent.colors.accent, onClick = { openInBrowser(context, account.desktopURL(sandbox.name)) })
                RowDivider(52.dp)
                ListRow(
                    "Open in Dashboard",
                    icon = Icons.Outlined.Explore,
                    titleColor = Ent.colors.accent,
                    onClick = { openInBrowser(context, account.client.dashboardURL("/sandboxes/${APIClient.segment(sandbox.name)}")) },
                )
            }
        }
    }

    if (menu) {
        ActionSheet(
            title = sandbox.name,
            actions = buildList {
                if (running) add(SheetAction("Restart", Icons.Outlined.Refresh) { actions.run { account.restart(sandbox) } })
                add(SheetAction("Rename", Icons.Outlined.Edit) { prompt = SandboxPrompt.Rename to sandbox.name })
                add(SheetAction("Fork", Icons.Outlined.FileCopy) { prompt = SandboxPrompt.Fork to "" })
                add(SheetAction("Save as Template", Icons.Outlined.Layers) { prompt = SandboxPrompt.Template to sandbox.name })
                add(SheetAction("Delete", Icons.Outlined.Delete, destructive = true) { confirmDelete = true })
            },
            onDismiss = { menu = false },
        )
    }
    prompt?.let { (kind, initial) ->
        TextPromptDialog(
            title = kind.title,
            message = kind.message,
            initial = initial,
            placeholder = "Name",
            confirm = kind.action,
            allowEmpty = kind == SandboxPrompt.Fork,
            onConfirm = { text ->
                when (kind) {
                    SandboxPrompt.Rename -> if (text.isNotBlank()) actions.run { account.rename(sandbox, text) }
                    SandboxPrompt.Fork -> actions.run {
                        val created = account.fork(sandbox, text)
                        delay(400)
                        notice = "Forking into ${created.name}. It shows under Sandboxes while it copies."
                    }
                    SandboxPrompt.Template -> if (text.isNotBlank()) actions.run {
                        val template = account.saveTemplate(sandbox, text)
                        delay(400)
                        notice = "Saving template ${template.name}. It shows under Templates when it's ready."
                    }
                }
            },
            onDismiss = { prompt = null },
        )
    }
    if (confirmDelete) {
        ConfirmDialog(
            title = "Delete ${sandbox.name}?",
            message = "Its disk, sessions and previews are gone for good.",
            confirm = "Delete Sandbox",
            onConfirm = {
                actions.run {
                    account.delete(sandbox)
                    nav.pop()
                }
            },
            onDismiss = { confirmDelete = false },
        )
    }
    portMenu?.let { port ->
        val hosted = port.hosted
        ActionSheet(
            title = "Port ${port.port}",
            actions = buildList {
                if (hosted != null && hosted.isPublic) {
                    if (hosted.url.isNotEmpty()) {
                        add(SheetAction("Share Public Link", Icons.Outlined.Share) { shareText(context, hosted.url) })
                        add(SheetAction("Copy Public Link", Icons.Outlined.ContentCopy) { copyText(context, hosted.url, "Public link") })
                    }
                    add(SheetAction("Make Private", Icons.Outlined.Lock) { actions.run { account.setPortPublic(sandbox, port.port, false) } })
                } else {
                    add(SheetAction("Make Public", Icons.Outlined.Language) { confirmPublic = port.port })
                }
                if (hosted != null) {
                    add(SheetAction("Stop Sharing", Icons.Outlined.Cancel, destructive = true) { actions.run { account.unhost(sandbox, port.port) } })
                }
            },
            onDismiss = { portMenu = null },
        )
    }
    confirmPublic?.let { port ->
        ConfirmDialog(
            title = "Make port $port public?",
            message = "Anyone with the link can open it, without signing in.",
            confirm = "Make Public",
            destructive = false,
            onConfirm = { actions.run { account.setPortPublic(sandbox, port, true) } },
            onDismiss = { confirmPublic = null },
        )
    }
    notice?.let { text ->
        AlertDialog(
            onDismissRequest = { notice = null },
            title = { Text(text) },
            confirmButton = { TextButton(onClick = { notice = null }) { Text("OK", fontWeight = FontWeight.SemiBold) } },
            containerColor = Ent.colors.card,
        )
    }
    if (composing) {
        NewSessionSheet(account, sandbox.id, onDismiss = { composing = false }) { session ->
            composing = false
            nav.show(session.key)
        }
    }
    FailureAlert("Couldn't Do That", actions.failure) { actions.failure = null }
}

private fun previewPorts(sandbox: Sandbox, listening: List<ListeningPort>): List<PreviewPort> {
    val byPort = mutableMapOf<Int, PreviewPort>()
    for (port in listening) if (port.port >= 1024) byPort[port.port] = PreviewPort(port.port, port.process, null)
    for (port in sandbox.ports) {
        val entry = byPort[port.port] ?: PreviewPort(port.port, "", null)
        byPort[port.port] = entry.copy(hosted = port)
    }
    return byPort.values.sortedBy { it.port }
}

/** LabeledContent: the label on the left, the value on the right, wrapping when long. */
@Composable
private fun Labeled(label: String, value: String) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 11.dp), verticalAlignment = Alignment.Top) {
        Text(label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
        Spacer(Modifier.width(16.dp))
        Text(value, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.secondary, textAlign = TextAlign.End, modifier = Modifier.weight(1f))
    }
}

@Composable
private fun PortRow(port: PreviewPort, opening: Boolean, running: Boolean, open: () -> Unit, options: () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(start = 0.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Row(
            Modifier
                .weight(1f)
                .combinedClickable(enabled = running && !opening, onClick = open)
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(":${port.port}", style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
                    if (port.hosted?.isPublic == true) {
                        Text("Public", style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.SemiBold, color = Ent.colors.warning)
                    }
                }
                if (port.process.isNotEmpty()) Text(port.process, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
            }
            if (opening) Spinner() else Icon(Icons.Outlined.Explore, contentDescription = "Open preview of port ${port.port}", tint = Ent.colors.accent)
        }
        IconButton(onClick = options, enabled = running) {
            Icon(Icons.Default.MoreHoriz, contentDescription = "Options for port ${port.port}", tint = if (running) Ent.colors.accent else Ent.colors.tertiary)
        }
    }
}

@Composable
private fun UsageMeter(title: String, value: String, points: List<UsagePoint>, fraction: Double?) {
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.Bottom) {
            Text(title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = Ent.colors.label, modifier = Modifier.weight(1f))
            Text(value, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary)
        }
        if (points.size > 1) {
            UsageGraph(points, Modifier.fillMaxWidth().height(44.dp))
        } else if (fraction != null) {
            LinearProgressIndicator(
                progress = { fraction.toFloat() },
                modifier = Modifier.fillMaxWidth().height(4.dp).clip(RoundedCornerShape(2.dp)),
                color = if (fraction > 0.85) Ent.colors.warning else Ent.colors.accent,
                trackColor = Ent.colors.fill,
                drawStopIndicator = {},
                gapSize = 0.dp,
            )
        }
    }
}
