package com.askrike.ent.ui.routines

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.DatePicker
import androidx.compose.material3.DatePickerDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SelectableDates
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TimePicker
import androidx.compose.material3.rememberDatePickerState
import androidx.compose.material3.rememberTimePickerState
import androidx.compose.material3.AlertDialog
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.RoutineDraft
import com.askrike.ent.kit.Routine
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.kit.SessionRef
import com.askrike.ent.kit.TemplateState
import com.askrike.ent.kit.create
import com.askrike.ent.kit.displayTitle
import com.askrike.ent.kit.sortDate
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntSheet
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.NavBar
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.settings.PickerRow
import com.askrike.ent.ui.settings.StepperRow
import com.askrike.ent.ui.settings.ToggleRow
import com.askrike.ent.ui.settings.ValueButtonRow
import com.askrike.ent.ui.settings.modelChoices
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.LocalTime
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.format.TextStyle
import java.util.Locale

@Composable
fun NewRoutineSheet(account: Account, onDismiss: () -> Unit, onCreated: (Routine) -> Unit) {
    var draft by remember {
        mutableStateOf(RoutineDraft(sandboxId = account.sandboxes.firstOrNull { it.state == SandboxState.Running }?.id ?: ""))
    }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var pickingDate by remember { mutableStateOf(false) }
    var pickingTime by remember { mutableStateOf(false) }
    var pickingOnceTime by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val focus = remember { FocusRequester() }
    val zone = ZoneId.systemDefault()
    val timeFormat = DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT)
    val dateFormat = DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM)

    fun create() {
        saving = true
        error = null
        scope.launch {
            try {
                onCreated(account.create(draft))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                error = Account.describe(e)
            } finally {
                saving = false
            }
        }
    }

    EntSheet(onDismiss = { if (!saving) onDismiss() }) {
        NavBar(
            title = "New Routine",
            leading = { BarText("Cancel", enabled = !saving, onClick = onDismiss) },
            actions = {
                if (saving) {
                    Box(Modifier.padding(horizontal = 16.dp)) { Spinner(20.dp) }
                } else {
                    BarText("Create", bold = true, enabled = draft.problem() == null, onClick = ::create)
                }
            },
            background = Ent.colors.page,
        )
        LazyColumn(Modifier.fillMaxWidth().weight(1f)) {
            item {
                GroupedSection {
                    EntTextField(
                        draft.prompt,
                        { draft = draft.copy(prompt = it) },
                        "What should Claude do?",
                        minLines = 3,
                        maxLines = 10,
                        padded = true,
                        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
                        modifier = Modifier.focusRequester(focus),
                    )
                    RowDivider()
                    EntTextField(draft.title, { draft = draft.copy(title = it) }, "Name (optional)", singleLine = true, padded = true)
                }
            }
            item {
                GroupedSection(header = "When") {
                    PickerRow("Repeat", RoutineDraft.Repeat.entries.map { it to it.label }, draft.repeatRule, { draft = draft.copy(repeatRule = it) })
                    RowDivider()
                    val time = LocalTime.of(draft.hour, draft.minute)
                    when (draft.repeatRule) {
                        RoutineDraft.Repeat.Once -> {
                            val at = draft.onceAt.atZone(zone)
                            ValueButtonRow(
                                "Run at",
                                listOf(
                                    dateFormat.format(at) to { pickingDate = true },
                                    timeFormat.format(at) to { pickingOnceTime = true },
                                ),
                            )
                        }
                        RoutineDraft.Repeat.Interval ->
                            StepperRow(
                                "Every ${draft.everyHours} hour${if (draft.everyHours == 1) "" else "s"}",
                                draft.everyHours,
                                1..168,
                            ) { draft = draft.copy(everyHours = it) }
                        RoutineDraft.Repeat.Weekly -> {
                            // RoutineDraft counts weekdays 1 = Sunday … 7 = Saturday, like iOS.
                            val days = (1..7).map { day ->
                                val dow = if (day == 1) DayOfWeek.SUNDAY else DayOfWeek.of(day - 1)
                                day to dow.getDisplayName(TextStyle.FULL, Locale.getDefault())
                            }
                            PickerRow("Day", days, draft.weekday, { draft = draft.copy(weekday = it) })
                            RowDivider()
                            ValueButtonRow("Time", listOf(timeFormat.format(time) to { pickingTime = true }))
                        }
                        else -> ValueButtonRow("Time", listOf(timeFormat.format(time) to { pickingTime = true }))
                    }
                }
            }
            item {
                GroupedSection(header = "Where") {
                    PickerRow("Runs", RoutineDraft.Target.entries.map { it to it.label }, draft.target, { draft = draft.copy(target = it) })
                    RowDivider()
                    when (draft.target) {
                        RoutineDraft.Target.Sandbox, RoutineDraft.Target.Fork ->
                            PickerRow(
                                "Sandbox",
                                listOf("" to "Choose…") + account.sandboxes.sortedBy { it.name }.map { it.id to it.name },
                                draft.sandboxId,
                                { draft = draft.copy(sandboxId = it) },
                            )
                        RoutineDraft.Target.Template ->
                            PickerRow(
                                "Template",
                                listOf("" to "Choose…") + account.templates.filter { it.state == TemplateState.Ready }.map { it.name to it.name },
                                draft.templateName,
                                { draft = draft.copy(templateName = it) },
                            )
                        RoutineDraft.Target.Session -> {
                            val sessions = account.sessions.filter { !it.archived }.sortedByDescending { it.sortDate }.take(40)
                            PickerRow(
                                "Session",
                                listOf("" to "Choose…") + sessions.map { (it.sandboxId + "/" + it.id) to "${it.displayTitle} · ${it.sandboxName}" },
                                draft.session?.let { it.sandboxId + "/" + it.claudeId } ?: "",
                                { value ->
                                    val session = sessions.firstOrNull { it.sandboxId + "/" + it.id == value }
                                    draft = draft.copy(session = session?.let { SessionRef(it.sandboxId, it.sandboxName, it.id, it.displayTitle) })
                                },
                            )
                        }
                    }
                    if (draft.target != RoutineDraft.Target.Session) {
                        RowDivider()
                        PickerRow("Model", modelChoices, draft.model, { draft = draft.copy(model = it) })
                    }
                }
            }
            item {
                val problem = draft.problem()
                val footer = when {
                    error != null -> null
                    problem != null && draft.prompt.isNotBlank() -> null
                    else -> "Times use ${zone.id}. Advanced options such as webhooks, retries and several triggers are in the dashboard."
                }
                GroupedSection(footer = footer) {
                    ToggleRow("Start active", draft.active, { draft = draft.copy(active = it) })
                }
                val colored = error ?: problem?.takeIf { draft.prompt.isNotBlank() }
                if (colored != null) {
                    Text(
                        colored,
                        style = MaterialTheme.typography.bodySmall,
                        color = if (error != null) Ent.colors.danger else Ent.colors.warning,
                        modifier = Modifier.padding(start = 32.dp, end = 32.dp, top = 6.dp, bottom = 24.dp),
                    )
                }
            }
        }
    }

    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }

    if (pickingDate) {
        val today = LocalDate.now(zone)
        val state = rememberDatePickerState(
            initialSelectedDateMillis = draft.onceAt.atZone(zone).toLocalDate().atStartOfDay(ZoneOffset.UTC).toInstant().toEpochMilli(),
            selectableDates = object : SelectableDates {
                override fun isSelectableDate(utcTimeMillis: Long): Boolean =
                    !Instant.ofEpochMilli(utcTimeMillis).atZone(ZoneOffset.UTC).toLocalDate().isBefore(today)
            },
        )
        DatePickerDialog(
            onDismissRequest = { pickingDate = false },
            confirmButton = {
                TextButton(onClick = {
                    state.selectedDateMillis?.let { millis ->
                        val day = Instant.ofEpochMilli(millis).atZone(ZoneOffset.UTC).toLocalDate()
                        val current = draft.onceAt.atZone(zone)
                        draft = draft.copy(onceAt = day.atTime(current.toLocalTime()).atZone(zone).toInstant())
                    }
                    pickingDate = false
                }) { Text("Done") }
            },
            dismissButton = { TextButton(onClick = { pickingDate = false }) { Text("Cancel") } },
        ) { DatePicker(state) }
    }

    if (pickingTime || pickingOnceTime) {
        val initial = if (pickingOnceTime) draft.onceAt.atZone(zone).toLocalTime() else LocalTime.of(draft.hour, draft.minute)
        val state = rememberTimePickerState(initial.hour, initial.minute, android.text.format.DateFormat.is24HourFormat(LocalContext.current))
        AlertDialog(
            onDismissRequest = { pickingTime = false; pickingOnceTime = false },
            confirmButton = {
                TextButton(onClick = {
                    if (pickingOnceTime) {
                        val current = draft.onceAt.atZone(zone)
                        draft = draft.copy(onceAt = current.toLocalDate().atTime(state.hour, state.minute).atZone(zone).toInstant())
                    } else {
                        draft = draft.copy(hour = state.hour, minute = state.minute)
                    }
                    pickingTime = false
                    pickingOnceTime = false
                }) { Text("Done") }
            },
            dismissButton = { TextButton(onClick = { pickingTime = false; pickingOnceTime = false }) { Text("Cancel") } },
            text = { TimePicker(state) },
            containerColor = Ent.colors.card,
        )
    }
}
