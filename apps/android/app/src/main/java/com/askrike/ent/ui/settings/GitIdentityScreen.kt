package com.askrike.ent.ui.settings

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.SettingsModel
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.Spinner
import kotlinx.coroutines.launch

@Composable
fun GitIdentityScreen(settings: SettingsModel, nav: Nav) {
    var saving by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    DisposableEffect(Unit) {
        onDispose { if (!saving && settings.gitChanged) settings.revertGit() }
    }
    EntScreen(
        title = "Git Identity",
        onBack = nav::pop,
        backLabel = "Settings",
        actions = {
            if (saving) {
                Box(Modifier.padding(horizontal = 16.dp)) { Spinner(20.dp) }
            } else {
                BarText("Save", bold = true, enabled = settings.gitChanged) {
                    saving = true
                    scope.launch {
                        settings.saveGit()
                        saving = false
                        if (settings.error == null) nav.pop()
                    }
                }
            }
        },
    ) {
        item {
            GroupedSection(footer = "Commits made in your sandboxes use this name and email.") {
                EntTextField(settings.gitName, { settings.gitName = it }, "Name", singleLine = true, padded = true, keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Words))
                RowDivider()
                EntTextField(
                    settings.gitEmail,
                    { settings.gitEmail = it },
                    "Email",
                    singleLine = true,
                    padded = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email, autoCorrectEnabled = false),
                )
            }
        }
    }
}
