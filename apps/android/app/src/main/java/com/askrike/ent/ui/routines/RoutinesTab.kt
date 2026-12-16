package com.askrike.ent.ui.routines

import android.text.format.DateUtils
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.clickable
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.PauseCircle
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.PlayCircle
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Update
import androidx.compose.material.icons.filled.WifiOff
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.layout.size
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.Routine
import com.askrike.ent.kit.RoutineGroups
import com.askrike.ent.kit.RoutineRun
import com.askrike.ent.kit.RoutineStatus
import com.askrike.ent.kit.RelativeTime
import com.askrike.ent.kit.ToolInput
import com.askrike.ent.ui.BarIcon
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.Route
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.Router
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.StatusDot
import com.askrike.ent.ui.rememberActionRunner
import com.askrike.ent.ui.settings.SwipeAction
import com.askrike.ent.ui.settings.SwipeActionsRow
import kotlinx.coroutines.launch
import java.time.Instant

@Composable
fun RoutinesTab(account: Account, router: Router) {
    val query = remember { mutableStateOf("") }
    var creating by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<Routine?>(null) }
    val actions = rememberActionRunner()
    val scope = rememberCoroutineScope()

    val needle = query.value.trim().lowercase()
    val visible = account.sortedRoutines.filter { routine ->
        needle.isEmpty() || listOf(routine.displayName, routine.prompt, routine.describe, routine.whereText).any { it.lowercase().contains(needle) }
    }
    val sections = RoutineGroups.group(visible, trimFinishedReminders = needle.isEmpty())

    EntScreen(
        title = "Routines",
        search = query,
        searchPrompt = "Search routines",
        onRefresh = { account.reloadRoutines() },
        actions = { BarIcon(Icons.Default.Add, "New Routine") { creating = true } },
    ) {
        for (section in sections) {
            item(key = "section-" + section.title) {
                GroupedSection(header = section.title) {
                    section.routines.forEachIndexed { index, routine ->
                        if (index > 0) RowDivider()
                        val trailing = buildList {
                            add(SwipeAction("Delete", Icons.Default.Delete, Ent.colors.danger) { deleting = routine })
                            if (routine.status != RoutineStatus.Done && routine.status != RoutineStatus.Expired) {
                                add(
                                    SwipeAction(
                                        if (routine.isPaused) "Resume" else "Pause",
                                        if (routine.isPaused) Icons.Default.PlayCircle else Icons.Default.PauseCircle,
                                        Ent.colors.warning,
                                    ) { actions.run { account.setPaused(routine, !routine.isPaused) } },
                                )
                            }
                        }
                        SwipeActionsRow(
                            leading = listOf(SwipeAction("Run Now", Icons.Default.PlayArrow, Ent.colors.accent) { actions.run { account.runNow(routine) } }),
                            trailing = trailing,
                        ) {
                            Row(
                                Modifier.fillMaxWidth().clickable { router.push(Route.Routine(routine.id)) }.padding(start = 16.dp, end = 10.dp, top = 10.dp, bottom = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Box(Modifier.weight(1f)) { RoutineRow(routine, routine.id in account.busyRoutines) }
                                Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, tint = Ent.colors.tertiary, modifier = Modifier.size(22.dp))
                            }
                        }
                    }
                }
            }
        }
        item(key = "empty") {
            when {
                account.routines.isEmpty() && !account.routinesLoaded && account.routinesError != null ->
                    EmptyState(Icons.Default.WifiOff, "Couldn't Load Routines", account.routinesError) {
                        SoftButton("Try Again", { scope.launch { account.reloadRoutines() } })
                    }
                account.routines.isEmpty() && !account.routinesLoaded ->
                    Column(Modifier.fillMaxWidth().padding(48.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Spinner(28.dp)
                        Text("Loading routines…", color = Ent.colors.secondary)
                    }
                account.routines.isEmpty() ->
                    EmptyState(Icons.Default.Update, "No Routines", "Routines run Claude on a schedule. Make one here, or ask Claude in a session to do something later.") {
                        SoftButton("New Routine", { creating = true })
                    }
                sections.isEmpty() ->
                    EmptyState(Icons.Default.Search, "No Results for “${query.value}”", "Check the spelling or try a new search.")
            }
        }
    }

    deleting?.let { routine ->
        ConfirmDialog(
            title = "Delete ${routine.displayName}?",
            message = "It stops running. Its past runs and sessions stay.",
            confirm = "Delete Routine",
            onConfirm = { actions.run { account.delete(routine) } },
            onDismiss = { deleting = null },
        )
    }
    if (creating) {
        NewRoutineSheet(account, onDismiss = { creating = false }) { routine ->
            creating = false
            router.push(Route.Routine(routine.id))
        }
    }
    FailureAlert("Couldn't Do That", actions.failure) { actions.failure = null }
}

/** "in 2 hr", like SwiftUI's relative date with numeric presentation. */
internal fun relative(date: Instant, now: Instant = Instant.now()): String =
    DateUtils.getRelativeTimeSpanString(date.toEpochMilli(), now.toEpochMilli(), DateUtils.MINUTE_IN_MILLIS, DateUtils.FORMAT_ABBREV_RELATIVE).toString()

@Composable
internal fun RoutineRow(routine: Routine, busy: Boolean) {
    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(routine.displayName, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = Ent.colors.label, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = routine.status == RoutineStatus.Active))
            if (routine.status != RoutineStatus.Active) {
                Spacer(Modifier.width(6.dp))
                Text(routine.status.label, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
                Spacer(Modifier.weight(1f))
            }
            Spacer(Modifier.width(8.dp))
            val next = routine.nextFireAt
            if (busy) {
                Spinner(16.dp)
            } else if (next != null && routine.status == RoutineStatus.Active) {
                Text(relative(next), style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary)
            }
        }
        if (routine.describe.isNotEmpty()) {
            Text(routine.describe, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        val run = routine.lastRun
        if (run != null) {
            RunStatusLine(run)
        } else if (routine.whereText.isNotEmpty()) {
            Text(routine.whereText, style = MaterialTheme.typography.labelMedium, color = Ent.colors.tertiary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
internal fun RunStatusLine(run: RoutineRun) {
    val color: Color = when {
        run.status.active -> Ent.colors.accent
        run.passed == true -> Ent.colors.success
        run.passed == false -> Ent.colors.danger
        else -> Ent.colors.neutral
    }
    val parts = mutableListOf(run.verdict)
    (run.finishedAt ?: run.startedAt ?: run.createdAt)?.let { parts.add(RelativeTime.short(it)) }
    val summary = ToolInput.oneLine(run.summary.ifEmpty { run.reason }, 80)
    if (summary.isNotEmpty()) parts.add(summary)
    Row(verticalAlignment = Alignment.CenterVertically) {
        StatusDot(color, 6.dp)
        Spacer(Modifier.width(5.dp))
        Text(parts.joinToString(" · "), style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}
