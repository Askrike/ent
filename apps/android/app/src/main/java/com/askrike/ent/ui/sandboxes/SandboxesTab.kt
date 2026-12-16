package com.askrike.ent.ui.sandboxes

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material.icons.filled.WifiOff
import androidx.compose.material.icons.outlined.Inventory2
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.LoadState
import com.askrike.ent.kit.Sandbox
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.kit.SandboxTemplate
import com.askrike.ent.kit.ShownError
import com.askrike.ent.kit.TemplateState
import com.askrike.ent.kit.Usage
import com.askrike.ent.kit.sizeLabel
import com.askrike.ent.kit.summary
import com.askrike.ent.ui.BarIcon
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.ControlSize
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EntSheet
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.FailureText
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.InkButton
import com.askrike.ent.ui.ListRow
import com.askrike.ent.ui.NavBar
import com.askrike.ent.ui.Route
import com.askrike.ent.ui.Router
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.newsession.PickerRow
import com.askrike.ent.ui.rememberActionRunner
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.SheetAction
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.util.Locale

private data class NewSandboxRequest(val template: String?)

@Composable
fun SandboxesTab(account: Account, router: Router) {
    val fleet = remember(account) { FleetStatsModel(account) }
    var creating by remember { mutableStateOf<NewSandboxRequest?>(null) }
    var deletingTemplate by remember { mutableStateOf<SandboxTemplate?>(null) }
    val actions = rememberActionRunner()

    DisposableEffect(fleet) {
        fleet.start()
        onDispose { fleet.stop() }
    }

    val sorted = account.sandboxes.sortedWith { lhs, rhs ->
        val l = lhs.state == SandboxState.Running
        val r = rhs.state == SandboxState.Running
        if (l != r) (if (l) -1 else 1) else String.CASE_INSENSITIVE_ORDER.compare(lhs.name, rhs.name)
    }

    EntScreen(
        title = "Sandboxes",
        actions = { BarIcon(Icons.Default.Add, "New Sandbox") { creating = NewSandboxRequest(null) } },
        onRefresh = {
            account.reload()
            fleet.poll()
        },
    ) {
        if (sorted.isNotEmpty()) {
            item(key = "sandboxes") {
                GroupedSection(header = Usage.summary(account.sandboxes)) {
                    sorted.forEachIndexed { index, sandbox ->
                        if (index > 0) RowDivider(36.dp)
                        SwipeActionRow(
                            action = when (sandbox.state) {
                                SandboxState.Running -> SwipeAction("Stop", Icons.Default.Stop, Ent.colors.warning) { actions.run { account.stop(sandbox) } }
                                SandboxState.Stopped, SandboxState.Error -> SwipeAction("Start", Icons.Default.PlayArrow, Ent.colors.success) { actions.run { account.start(sandbox) } }
                                else -> null
                            },
                        ) {
                            SandboxRow(
                                sandbox = sandbox,
                                sessions = account.sessions.count { it.sandboxId == sandbox.id && !it.archived },
                                busy = sandbox.id in account.busySandboxes,
                                live = fleet.live[sandbox.id],
                                start = { actions.run { account.start(sandbox) } },
                                onClick = { router.push(Route.Sandbox(sandbox.id)) },
                            )
                        }
                    }
                }
            }
        }
        if (account.templates.isNotEmpty()) {
            item(key = "templates") {
                GroupedSection(header = "Templates", footer = "Start a new sandbox from a saved template. Save one from a sandbox's menu.") {
                    account.templates.sortedWith { a, b -> String.CASE_INSENSITIVE_ORDER.compare(a.name, b.name) }.forEachIndexed { index, template ->
                        if (index > 0) RowDivider(50.dp)
                        SwipeActionRow(SwipeAction("Delete", Icons.Default.Delete, Ent.colors.danger) { deletingTemplate = template }) {
                            TemplateRow(template) { creating = NewSandboxRequest(template.name) }
                        }
                    }
                }
            }
        }
        if (account.sandboxes.isEmpty()) {
            item(key = "empty") {
                when (val state = account.loadState) {
                    LoadState.Idle, LoadState.Loading -> Column(Modifier.fillMaxWidth().padding(top = 80.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                        Spinner(28.dp)
                        Spacer(Modifier.height(10.dp))
                        Text("Loading sandboxes…", color = Ent.colors.secondary, style = MaterialTheme.typography.bodyMedium)
                    }
                    is LoadState.Failed -> EmptyState(Icons.Default.WifiOff, "Can't Load Sandboxes", state.message) {
                        SoftButton("Try Again", onClick = { account.refresh() })
                    }
                    LoadState.Loaded -> EmptyState(Icons.Outlined.Inventory2, "No Sandboxes", "A sandbox is a computer in the cloud where Claude works.") {
                        InkButton("New Sandbox", onClick = { creating = NewSandboxRequest(null) })
                    }
                }
            }
        }
    }

    creating?.let { request ->
        NewSandboxSheet(account, request.template, onDismiss = { creating = null }) { sandbox ->
            creating = null
            router.push(Route.Sandbox(sandbox.id))
        }
    }
    deletingTemplate?.let { template ->
        ConfirmDialog(
            title = "Delete the template ${template.name}?",
            message = "Sandboxes already made from it keep working. New sandboxes can't start from it any more.",
            confirm = "Delete Template",
            onConfirm = { actions.run { account.deleteTemplate(template) } },
            onDismiss = { deletingTemplate = null },
        )
    }
    FailureAlert("Couldn't Do That", actions.failure) { actions.failure = null }
}

data class SwipeAction(val title: String, val icon: ImageVector, val color: Color, val onClick: () -> Unit)

/** A row with one trailing swipe action, like SwiftUI's swipeActions: swipe left past the threshold to run it. */
@Composable
fun SwipeActionRow(action: SwipeAction?, content: @Composable () -> Unit) {
    if (action == null) {
        content()
        return
    }
    val state = rememberSwipeToDismissBoxState(
        confirmValueChange = { value ->
            if (value == SwipeToDismissBoxValue.EndToStart) action.onClick()
            false
        },
        positionalThreshold = { it * 0.35f },
    )
    SwipeToDismissBox(
        state = state,
        enableDismissFromStartToEnd = false,
        backgroundContent = {
            Box(Modifier.fillMaxSize().background(action.color).padding(horizontal = 24.dp), contentAlignment = Alignment.CenterEnd) {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Icon(action.icon, contentDescription = null, tint = Color.White)
                    Text(action.title, color = Color.White, style = MaterialTheme.typography.labelMedium)
                }
            }
        },
    ) {
        Box(Modifier.background(Ent.colors.card)) { content() }
    }
}

@Composable
fun SandboxRow(
    sandbox: Sandbox,
    sessions: Int,
    busy: Boolean,
    live: FleetStatsModel.Live?,
    start: (() -> Unit)?,
    onClick: () -> Unit,
) {
    val detail = buildList {
        add(sandbox.sizeLabel)
        if (sandbox.cpus > 0) add("${sandbox.cpus} vCPU")
        if (sandbox.memoryMB > 0 && live == null) add(Usage.memory(sandbox.memoryMB))
        if (sessions > 0) add(if (sessions == 1) "1 session" else "$sessions sessions")
        if (sandbox.workerOffline) add("Its server is offline")
    }.joinToString(" · ")
    Row(
        Modifier.fillMaxWidth().combinedClickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        StateDot(sandbox.state)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(sandbox.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = Ent.colors.label, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                if (sandbox.state != SandboxState.Running) {
                    Text(sandbox.state.label, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary, maxLines = 1)
                }
            }
            Text(detail, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.width(8.dp))
        if (busy || sandbox.state.isTransitioning) {
            Spinner()
        } else if (live != null && sandbox.state == SandboxState.Running) {
            LiveUsage(live)
        }
        if (start != null && !busy && (sandbox.state == SandboxState.Stopped || sandbox.state == SandboxState.Error)) {
            Spacer(Modifier.width(8.dp))
            SoftButton("Start", onClick = start, size = ControlSize.Small)
        }
        Spacer(Modifier.width(4.dp))
        Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, contentDescription = null, tint = Ent.colors.tertiary, modifier = Modifier.size(22.dp))
    }
}

val FleetStatsModel.Live.cpuText: String get() = latest.cpu?.let { String.format(Locale.US, "CPU %.0f%%", it) } ?: "CPU —"
val FleetStatsModel.Live.memoryText: String get() = String.format(Locale.US, "%.1f/%.0f GB", latest.memUsedMB / 1024.0, latest.memTotalMB / 1024.0)

@Composable
fun LiveUsage(live: FleetStatsModel.Live) {
    Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            UsageGraph(live.usage.map { UsagePoint(it.t, it.cpu / 100) }, Modifier.width(36.dp).height(14.dp))
            Text(live.cpuText, style = MaterialTheme.typography.labelMedium, color = Ent.colors.label, maxLines = 1)
        }
        Text(live.memoryText, style = MaterialTheme.typography.labelSmall, color = Ent.colors.secondary, maxLines = 1)
    }
}

data class UsagePoint(val t: Double, val v: Double)

/** The last hour as a line with a soft fill under it. */
@Composable
fun UsageGraph(points: List<UsagePoint>, modifier: Modifier = Modifier, window: Double = Usage.WINDOW, color: Color = Ent.colors.accent) {
    Canvas(modifier) {
        val end = points.lastOrNull()?.t ?: return@Canvas
        if (window <= 0) return@Canvas
        val start = end - window
        val plotted = points.filter { it.t >= start }.map {
            Offset((size.width * ((it.t - start) / window)).toFloat(), (size.height * (1 - it.v.coerceIn(0.0, 1.0))).toFloat())
        }
        if (plotted.size < 2) return@Canvas
        val fill = Path().apply {
            moveTo(plotted[0].x, size.height)
            plotted.forEach { lineTo(it.x, it.y) }
            lineTo(plotted.last().x, size.height)
            close()
        }
        drawPath(fill, color.copy(alpha = 0.14f))
        val line = Path().apply {
            moveTo(plotted[0].x, plotted[0].y)
            plotted.drop(1).forEach { lineTo(it.x, it.y) }
        }
        drawPath(line, color, style = Stroke(width = 1.25.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round))
    }
}

@Composable
private fun TemplateRow(template: SandboxTemplate, onStart: () -> Unit) {
    val detail = when (template.state) {
        TemplateState.Saving -> "Saving · ${template.summary}"
        TemplateState.Failed -> if (template.error.isEmpty()) "Failed" else "Failed: ${template.error}"
        else -> template.summary
    }
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(Icons.Outlined.Layers, contentDescription = null, tint = Ent.colors.secondary, modifier = Modifier.size(22.dp))
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Text(template.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = Ent.colors.label, maxLines = 1)
            Text(detail, style = MaterialTheme.typography.bodyMedium, color = if (template.state == TemplateState.Failed) Ent.colors.danger else Ent.colors.secondary, maxLines = 2)
        }
        Spacer(Modifier.width(8.dp))
        when (template.state) {
            TemplateState.Ready -> SoftButton("New Sandbox", onClick = onStart, size = ControlSize.Small)
            TemplateState.Saving -> Spinner()
            else -> {}
        }
    }
}

@Composable
fun StateDot(state: SandboxState) {
    val color = when (state) {
        SandboxState.Running -> Ent.colors.success
        SandboxState.Stopped -> Ent.colors.neutral
        SandboxState.Error -> Ent.colors.danger
        else -> Ent.colors.warning
    }
    com.askrike.ent.ui.StatusDot(color)
}

/** The New Sandbox sheet: an optional name, a template or a size, and Create. */
@Composable
private fun NewSandboxSheet(account: Account, template: String?, onDismiss: () -> Unit, onCreated: (Sandbox) -> Unit) {
    var name by remember { mutableStateOf("") }
    var size by remember { mutableStateOf(if (account.sizes.any { it.name == "medium" }) "medium" else account.sizes.firstOrNull()?.name ?: "medium") }
    var chosenTemplate by remember { mutableStateOf(template ?: "") }
    var creating by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<ShownError?>(null) }
    var pickingTemplate by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    EntSheet(onDismiss = { if (!creating) onDismiss() }) {
        NavBar(
            title = "New Sandbox",
            leading = { BarText("Cancel", onClick = onDismiss) },
            actions = {
                if (creating) {
                    Box(Modifier.padding(horizontal = 16.dp)) { Spinner() }
                } else {
                    BarText("Create", bold = true) {
                        creating = true
                        error = null
                        scope.launch {
                            try {
                                onCreated(account.createSandbox(name, size, chosenTemplate.ifEmpty { null }))
                            } catch (e: CancellationException) {
                                throw e
                            } catch (e: Exception) {
                                error = ShownError(e)
                            } finally {
                                creating = false
                            }
                        }
                    }
                }
            },
        )
        LazyColumn(Modifier.fillMaxWidth().weight(1f)) {
            item {
                GroupedSection(footer = "Leave it empty for a random name.") {
                    EntTextField(name, { name = it }, "Name (optional)", singleLine = true, padded = true)
                }
            }
            if (account.templates.isNotEmpty()) {
                item {
                    GroupedSection(header = "Start from") {
                        PickerRow("Template", chosenTemplate.ifEmpty { "Clean Ubuntu" }) { pickingTemplate = true }
                    }
                }
            }
            if (chosenTemplate.isEmpty()) {
                item {
                    GroupedSection(header = "Size") {
                        account.sizes.forEachIndexed { index, option ->
                            if (index > 0) RowDivider()
                            ListRow(
                                title = option.name.replaceFirstChar { it.titlecase(Locale.getDefault()) },
                                subtitle = option.summary,
                                onClick = { size = option.name },
                                trailing = if (size == option.name) ({ Icon(Icons.Default.Check, contentDescription = "Selected", tint = Ent.colors.accent) }) else null,
                            )
                        }
                    }
                }
            }
            error?.let { failure -> item { GroupedSection { FailureText(failure, Modifier.padding(16.dp)) } } }
        }
    }
    if (pickingTemplate) {
        ActionSheet(
            title = "Template",
            actions = (listOf("") + account.templates.filter { it.state == TemplateState.Ready }.map { it.name }).map { item ->
                SheetAction((if (item == chosenTemplate) "✓ " else "") + item.ifEmpty { "Clean Ubuntu" }) { chosenTemplate = item }
            },
            onDismiss = { pickingTemplate = false },
        )
    }
}
