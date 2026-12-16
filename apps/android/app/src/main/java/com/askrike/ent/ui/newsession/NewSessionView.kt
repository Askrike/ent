package com.askrike.ent.ui.newsession

import android.app.Activity
import android.content.Intent
import android.speech.RecognizerIntent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.filled.UnfoldMore
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.ClaudeSession
import com.askrike.ent.kit.ModelChoice
import com.askrike.ent.kit.NewSessionModel
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntSheet
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.FailureText
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.ListRow
import com.askrike.ent.ui.NavBar
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.Spinner
import kotlinx.coroutines.launch

/** The New Session sheet: prompt, sandbox, folder and model, with Cancel and Start in its bar. */
@Composable
fun NewSessionSheet(
    account: Account,
    sandboxId: String? = null,
    onDismiss: () -> Unit,
    onStarted: (ClaudeSession) -> Unit,
) {
    val model = remember { NewSessionModel(account, sandboxId) }
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    val focus = remember { FocusRequester() }
    var pickingSandbox by remember { mutableStateOf(false) }
    var pickingFolder by remember { mutableStateOf(false) }

    LaunchedEffect(Unit) {
        model.loadFolders()
        runCatching { focus.requestFocus() }
    }

    EntSheet(onDismiss = { if (!model.starting) onDismiss() }) {
        NavBar(
            title = "New Session",
            leading = { BarText("Cancel", onClick = onDismiss) },
            actions = {
                if (model.starting) {
                    Box(Modifier.padding(horizontal = 16.dp)) { Spinner() }
                } else {
                    BarText("Start", bold = true, enabled = model.canStart) {
                        scope.launch {
                            val session = model.start()
                            if (session != null) {
                                haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                onStarted(session)
                            }
                        }
                    }
                }
            },
        )
        LazyColumn(Modifier.fillMaxWidth().weight(1f)) {
            item {
                GroupedSection {
                    Row(Modifier.padding(start = 16.dp, end = 4.dp, top = 12.dp, bottom = 12.dp), verticalAlignment = Alignment.Bottom) {
                        EntTextField(
                            model.prompt,
                            { model.prompt = it },
                            "What should Claude do?",
                            Modifier.weight(1f).focusRequester(focus),
                            minLines = 4,
                            maxLines = 12,
                        )
                        DictationButton { heard ->
                            model.prompt = if (model.prompt.isBlank()) heard else model.prompt.trimEnd() + " " + heard
                        }
                    }
                }
            }
            model.failure?.let { failure ->
                item { GroupedSection { FailureText(failure, Modifier.padding(16.dp)) } }
            }
            item {
                val sandbox = model.sandbox
                GroupedSection(header = "Sandbox") {
                    PickerRow("Sandbox", sandbox?.let { if (it.state != SandboxState.Running) "${it.name} · ${it.state.label}" else it.name } ?: "None") {
                        pickingSandbox = true
                    }
                    if (sandbox != null && sandbox.state != SandboxState.Running) {
                        val busy = model.startingSandbox || sandbox.state.isTransitioning
                        com.askrike.ent.ui.RowDivider()
                        ListRow(
                            title = if (busy) "Starting ${sandbox.name}…" else "Start ${sandbox.name}",
                            titleColor = Ent.colors.accent,
                            enabled = !busy,
                            onClick = { scope.launch { model.startSandbox() } },
                            trailing = if (busy) ({ Spinner(18.dp) }) else null,
                        )
                    }
                }
            }
            item {
                GroupedSection(header = "Folder") {
                    PickerRow("Folder", model.folderLabel(model.folder), enabled = !model.loadingFolders) { pickingFolder = true }
                }
            }
            item {
                GroupedSection(header = "Model") {
                    SegmentedControl(
                        options = ModelChoice.all.map { it.label },
                        selected = ModelChoice.all.indexOfFirst { it.value == model.model }.coerceAtLeast(0),
                        onSelect = { model.model = ModelChoice.all[it].value },
                        modifier = Modifier.padding(12.dp),
                    )
                }
            }
        }
    }

    if (pickingSandbox) {
        ActionSheet(
            title = "Sandbox",
            actions = model.choices.map { sandbox ->
                SheetAction(
                    title = (if (sandbox.id == model.sandboxId) "✓ " else "") + sandbox.name + if (sandbox.state != SandboxState.Running) " · ${sandbox.state.label}" else "",
                ) { model.selectSandbox(sandbox.id) }
            },
            onDismiss = { pickingSandbox = false },
        )
    }
    if (pickingFolder) {
        ActionSheet(
            title = "Folder",
            actions = (listOf("") + model.folders).map { folder ->
                SheetAction(title = (if (folder == model.folder) "✓ " else "") + model.folderLabel(folder)) { model.folder = folder }
            },
            onDismiss = { pickingFolder = false },
        )
    }
}

/** A menu-style picker row, like a SwiftUI Picker in a Form: label on the left, the current choice on the right. */
@Composable
fun PickerRow(label: String, value: String, enabled: Boolean = true, onClick: () -> Unit) {
    ListRow(
        title = label,
        value = value,
        enabled = enabled,
        onClick = onClick,
        trailing = { Icon(Icons.Default.UnfoldMore, contentDescription = null, tint = Ent.colors.secondary, modifier = Modifier.size(16.dp)) },
    )
}

/** iOS's segmented control. */
@Composable
fun SegmentedControl(options: List<String>, selected: Int, onSelect: (Int) -> Unit, modifier: Modifier = Modifier) {
    Row(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(9.dp))
            .background(Ent.colors.fill)
            .padding(2.dp),
        horizontalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        options.forEachIndexed { index, option ->
            val isSelected = index == selected
            Box(
                Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(7.dp))
                    .background(if (isSelected) (if (Ent.colors.dark) androidx.compose.ui.graphics.Color(0xFF636366) else Ent.colors.card) else androidx.compose.ui.graphics.Color.Transparent)
                    .clickable { onSelect(index) }
                    .padding(vertical = 6.dp),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    option,
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                    color = Ent.colors.label,
                    textAlign = TextAlign.Center,
                    maxLines = 1,
                )
            }
        }
    }
}

/** The mic: Android's speech recognizer turns what you say into text for the prompt. */
@Composable
fun DictationButton(onText: (String) -> Unit) {
    val context = LocalContext.current
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode != Activity.RESULT_OK) return@rememberLauncherForActivityResult
        val heard = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()
        if (!heard.isNullOrBlank()) onText(heard)
    }
    val available = remember { android.speech.SpeechRecognizer.isRecognitionAvailable(context) }
    IconButton(
        enabled = available,
        onClick = {
            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                putExtra(RecognizerIntent.EXTRA_PREFER_OFFLINE, true)
            }
            runCatching { launcher.launch(intent) }
        },
    ) {
        Icon(Icons.Default.Mic, contentDescription = "Dictate", tint = Ent.colors.accent, modifier = Modifier.alpha(if (available) 1f else 0.35f))
    }
}
