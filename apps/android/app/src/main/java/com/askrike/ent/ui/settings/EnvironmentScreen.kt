package com.askrike.ent.ui.settings

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.foundation.combinedClickable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import com.askrike.ent.kit.EnvVar
import com.askrike.ent.kit.SettingsModel
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.BarIcon
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.NavBar
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.Spinner
import kotlinx.coroutines.launch

@Composable
fun EnvironmentScreen(settings: SettingsModel, nav: Nav) {
    var adding by remember { mutableStateOf(false) }
    var key by remember { mutableStateOf("") }
    var value by remember { mutableStateOf("") }
    var deleting by remember { mutableStateOf<EnvVar?>(null) }
    var menu by remember { mutableStateOf<EnvVar?>(null) }

    EntScreen(
        title = "Environment",
        onBack = nav::pop,
        backLabel = "Settings",
        actions = {
            BarIcon(Icons.Default.Add, "Add Variable") {
                key = ""
                value = ""
                adding = true
            }
        },
    ) {
        item {
            GroupedSection(footer = "API keys and other secrets for your apps. They appear in the environment of every sandbox you own within seconds; restart a program to pick up a change. Values are never shown again.") {
                if (settings.environment.isEmpty()) {
                    Text("No variables yet.", color = Ent.colors.secondary, modifier = Modifier.padding(16.dp, 12.dp))
                }
                settings.environment.forEachIndexed { index, variable ->
                    if (index > 0) RowDivider()
                    SwipeActionsRow(trailing = listOf(SwipeAction("Delete", Icons.Default.Delete, Ent.colors.danger) { deleting = variable })) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .combinedClickable(onClick = {}, onLongClick = { menu = variable })
                                .heightIn(min = 44.dp)
                                .padding(horizontal = 16.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(variable.key, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
                            Spacer(Modifier.width(12.dp))
                            Spacer(Modifier.weight(1f))
                            Text(
                                if (variable.secret || variable.value.isEmpty()) "••••••" else variable.value,
                                color = Ent.colors.secondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                        }
                    }
                }
            }
        }
    }

    menu?.let { variable ->
        ActionSheet(
            title = variable.key,
            actions = listOf(
                SheetAction("Replace Value", Icons.Default.Edit) {
                    key = variable.key
                    value = ""
                    adding = true
                },
                SheetAction("Delete", Icons.Default.Delete, destructive = true) { deleting = variable },
            ),
            onDismiss = { menu = null },
        )
    }
    deleting?.let { variable ->
        val scope = rememberCoroutineScope()
        ConfirmDialog(
            title = "Delete ${variable.key}?",
            message = "Its value can't be shown again. Programs already running keep it until they restart.",
            confirm = "Delete Variable",
            onConfirm = { scope.launch { settings.deleteVariable(variable) } },
            onDismiss = { deleting = null },
        )
    }
    if (adding) {
        VariableSheet(settings, key, value, onKey = { key = it }, onValue = { value = it }, onDone = { adding = false })
    }
}

@Composable
private fun VariableSheet(
    settings: SettingsModel,
    key: String,
    value: String,
    onKey: (String) -> Unit,
    onValue: (String) -> Unit,
    onDone: () -> Unit,
) {
    var formError by remember { mutableStateOf<String?>(null) }
    var saving by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val state = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(onDismissRequest = onDone, sheetState = state, containerColor = Ent.colors.page, dragHandle = null) {
        Column(Modifier.navigationBarsPadding().imePadding().padding(bottom = 24.dp)) {
            NavBar(
                title = "Variable",
                leading = { BarText("Cancel", onClick = onDone) },
                actions = {
                    if (saving) {
                        Box(Modifier.padding(horizontal = 16.dp)) { Spinner(20.dp) }
                    } else {
                        BarText("Save", bold = true, enabled = key.isNotEmpty() && value.isNotEmpty()) {
                            saving = true
                            scope.launch {
                                formError = settings.setVariable(key, value)
                                saving = false
                                if (formError == null) onDone()
                            }
                        }
                    }
                },
            )
            GroupedSection {
                EntTextField(
                    key,
                    onKey,
                    "NAME",
                    singleLine = true,
                    padded = true,
                    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false, keyboardType = KeyboardType.Ascii),
                )
                RowDivider()
                EntTextField(
                    value,
                    onValue,
                    "Value",
                    singleLine = true,
                    padded = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                    visualTransformation = PasswordVisualTransformation(),
                )
                formError?.let {
                    RowDivider()
                    Text(it, color = Ent.colors.danger, modifier = Modifier.padding(16.dp, 12.dp))
                }
            }
        }
    }
}
