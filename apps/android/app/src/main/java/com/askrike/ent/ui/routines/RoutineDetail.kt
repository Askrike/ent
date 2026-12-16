package com.askrike.ent.ui.routines

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material.icons.filled.PauseCircle
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.PlayCircle
import androidx.compose.material.icons.filled.Update
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.APIClient
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.RoutineRun
import com.askrike.ent.kit.RoutineStatus
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.ui.ButtonRow
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.InkButton
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.StatusDot
import com.askrike.ent.ui.openInBrowser
import com.askrike.ent.ui.rememberActionRunner
import com.askrike.ent.ui.settings.LabeledRow
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

internal fun dateTime(date: Instant): String =
    DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT).withZone(ZoneId.systemDefault()).format(date)

@Composable
fun RoutineDetailScreen(account: Account, routineId: String, nav: Nav) {
    val routine = account.routine(routineId)
    var runs by remember { mutableStateOf<List<RoutineRun>>(emptyList()) }
    var loadingRuns by remember { mutableStateOf(true) }
    var confirmDelete by remember { mutableStateOf(false) }
    var reloadTick by remember { mutableStateOf(0) }
    val actions = rememberActionRunner()
    val haptics = LocalHapticFeedback.current
    val context = LocalContext.current

    suspend fun loadRuns() {
        loadingRuns = true
        try {
            runCatching { account.client.runs(routineId, 30) }.getOrNull()?.let { runs = it }
        } finally {
            loadingRuns = false
        }
    }

    LaunchedEffect(routine?.lastRun?.id, reloadTick) { loadRuns() }

    fun act(block: suspend () -> Unit) = actions.run {
        block()
        reloadTick++
    }

    EntScreen(
        title = routine?.displayName ?: "Routine",
        largeTitle = false,
        onBack = nav::pop,
        backLabel = "Routines",
        onRefresh = {
            account.reloadRoutines()
            loadRuns()
        },
    ) {
        if (routine == null) {
            item { EmptyState(Icons.Default.Update, "Routine Not Found", "It may have been deleted.") }
            return@EntScreen
        }
        val busy = routine.id in account.busyRoutines
        item(key = "header") {
            GroupedSection {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(routine.displayName, style = MaterialTheme.typography.titleLarge, color = Ent.colors.label)
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        StatusDot(if (routine.status == RoutineStatus.Active) Ent.colors.success else Ent.colors.neutral, 7.dp)
                        Spacer(Modifier.width(6.dp))
                        val reason = if (routine.statusReason.isEmpty()) "" else " · ${routine.statusReason}"
                        Text(routine.status.label + reason, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                    Spacer(Modifier.size(4.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        InkButton(
                            "Run Now",
                            onClick = {
                                act {
                                    account.runNow(routine)
                                    haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                }
                            },
                            icon = Icons.Default.PlayArrow,
                            enabled = !busy,
                            modifier = Modifier.weight(1f),
                            fill = true,
                        )
                        SoftButton(
                            if (routine.isPaused) "Resume" else "Pause",
                            onClick = { act { account.setPaused(routine, !routine.isPaused) } },
                            icon = if (routine.isPaused) Icons.Default.PlayCircle else Icons.Default.PauseCircle,
                            enabled = !busy && routine.status != RoutineStatus.Done && routine.status != RoutineStatus.Expired,
                            modifier = Modifier.weight(1f),
                            fill = true,
                        )
                    }
                }
            }
        }
        item(key = "schedule") {
            GroupedSection(header = "Schedule") {
                var first = true
                if (routine.triggers.isEmpty()) {
                    Text(routine.describe.ifEmpty { "No schedule" }, color = Ent.colors.secondary, modifier = Modifier.padding(16.dp, 12.dp))
                    first = false
                }
                routine.triggers.forEach { trigger ->
                    if (!first) RowDivider()
                    first = false
                    Column(Modifier.fillMaxWidth().alpha(if (trigger.enabled) 1f else 0.5f).padding(horizontal = 16.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(trigger.describe.ifEmpty { trigger.kind.replaceFirstChar { it.uppercase() } }, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
                        trigger.nextFireAt?.let {
                            Text("Next ${dateTime(it)}", style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
                        }
                        if (trigger.url.isNotEmpty()) {
                            SelectionContainer {
                                Text(trigger.url, style = MaterialTheme.typography.labelMedium, fontFamily = FontFamily.Monospace, color = Ent.colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
                if (routine.whereText.isNotEmpty()) {
                    if (!first) RowDivider()
                    first = false
                    LabeledRow("Where", routine.whereText)
                }
                if (routine.timezone.isNotEmpty()) {
                    if (!first) RowDivider()
                    LabeledRow("Time zone", routine.timezone)
                }
            }
        }
        item(key = "prompt") {
            GroupedSection(header = "Prompt") {
                SelectionContainer {
                    Text(routine.prompt.ifEmpty { "—" }, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.label, modifier = Modifier.padding(16.dp, 12.dp))
                }
            }
        }
        item(key = "runs") {
            GroupedSection(header = "Runs") {
                if (loadingRuns && runs.isEmpty()) {
                    Row(Modifier.padding(16.dp, 12.dp), verticalAlignment = Alignment.CenterVertically) {
                        Spinner(18.dp)
                        Spacer(Modifier.width(10.dp))
                        Text("Loading runs…", color = Ent.colors.secondary)
                    }
                } else if (runs.isEmpty()) {
                    Text("It hasn't run yet.", color = Ent.colors.secondary, modifier = Modifier.padding(16.dp, 12.dp))
                }
                runs.forEachIndexed { index, run ->
                    if (index > 0) RowDivider()
                    RunRow(run) { key -> nav.show(key) }
                }
            }
        }
        item(key = "actions") {
            GroupedSection {
                ButtonRow("Edit in Dashboard", icon = Icons.Default.OpenInBrowser) {
                    openInBrowser(context, account.client.dashboardURL("/routines/${APIClient.segment(routine.id)}"))
                }
                RowDivider()
                ButtonRow("Delete Routine", destructive = true) { confirmDelete = true }
            }
        }
    }

    if (confirmDelete && routine != null) {
        ConfirmDialog(
            title = "Delete ${routine.displayName}?",
            message = "It stops running. Its past runs and sessions stay.",
            confirm = "Delete Routine",
            onConfirm = {
                actions.run {
                    account.delete(routine)
                    nav.pop()
                }
            },
            onDismiss = { confirmDelete = false },
        )
    }
    FailureAlert("Couldn't Do That", actions.failure) { actions.failure = null }
}

@Composable
private fun RunRow(run: RoutineRun, open: (SessionKey) -> Unit) {
    val key = run.session?.key
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(enabled = key != null) { key?.let(open) }
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(run.verdict, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = Ent.colors.label)
                if (run.manual) {
                    Spacer(Modifier.width(6.dp))
                    Text("Manual", style = MaterialTheme.typography.labelSmall, color = Ent.colors.secondary)
                }
                Spacer(Modifier.weight(1f))
                (run.startedAt ?: run.createdAt)?.let {
                    Text(dateTime(it), style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
                }
            }
            val detail = run.summary.ifEmpty { run.stateDetail.ifEmpty { run.reason } }
            if (detail.isNotEmpty()) {
                Text(detail, style = MaterialTheme.typography.bodySmall, color = Ent.colors.secondary, maxLines = 3, overflow = TextOverflow.Ellipsis)
            }
            val session = run.session
            if (session != null && session.sandboxName.isNotEmpty()) {
                Text(
                    if (session.title.isEmpty()) session.sandboxName else "${session.title} · ${session.sandboxName}",
                    style = MaterialTheme.typography.labelMedium,
                    color = Ent.colors.tertiary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (key != null) {
            Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, tint = Ent.colors.tertiary, modifier = Modifier.padding(start = 6.dp, top = 2.dp).size(20.dp))
        }
    }
}
