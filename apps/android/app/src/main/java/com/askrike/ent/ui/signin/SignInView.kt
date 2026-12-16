package com.askrike.ent.ui.signin

import android.content.Context
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ErrorOutline
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Report
import androidx.compose.material3.Icon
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.askrike.ent.Launch
import com.askrike.ent.R
import com.askrike.ent.kit.SignInModel
import com.askrike.ent.ui.ControlSize
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.InkButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.copyText
import com.askrike.ent.ui.openInApp
import kotlinx.coroutines.launch

private fun lastServer(context: Context): String =
    context.getSharedPreferences("ent", Context.MODE_PRIVATE).getString("lastServer", "") ?: ""

private fun rememberServer(context: Context, server: String) =
    context.getSharedPreferences("ent", Context.MODE_PRIVATE).edit().putString("lastServer", server).apply()

@Composable
fun SignInView(model: SignInModel, notice: String?, onDismissNotice: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    val haptics = LocalHapticFeedback.current
    var showToken by remember { mutableStateOf(false) }
    val dark = Ent.colors.dark

    LaunchedEffect(Unit) {
        if (model.serverText.isEmpty()) model.serverText = lastServer(context)
    }
    val phase = model.phase
    LaunchedEffect(phase) {
        if (phase is SignInModel.Phase.Failed) haptics.performHapticFeedback(HapticFeedbackType.LongPress)
    }

    fun begin() {
        focus.clearFocus()
        rememberServer(context, model.serverText)
        scope.launch { model.begin() }
    }

    Box(
        Modifier
            .fillMaxSize()
            .background(Ent.colors.page)
            .statusBarsPadding()
            .imePadding()
            .verticalScroll(rememberScrollState())
            .navigationBarsPadding(),
        contentAlignment = Alignment.TopCenter,
    ) {
        Column(
            Modifier
                .widthIn(max = 520.dp)
                .fillMaxWidth()
                .padding(start = 24.dp, end = 24.dp, top = 64.dp, bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(28.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Box(
                    Modifier.size(64.dp).clip(RoundedCornerShape(14.dp)).background(Color(0xFF0A0A0A)),
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(painterResource(R.drawable.ent_mark), contentDescription = null, tint = Color(0xFFEDEDED), modifier = Modifier.size(38.dp))
                }
                Text("Sign in to ent", style = MaterialTheme.typography.displaySmall, color = Ent.colors.label)
                Text(
                    "Follow your Claude sessions, answer what they need and steer them from your phone.",
                    style = MaterialTheme.typography.bodyLarge,
                    color = Ent.colors.secondary,
                )
            }
            if (notice != null) {
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.clickable(onClick = onDismissNotice)) {
                    Icon(Icons.Default.ErrorOutline, contentDescription = null, tint = Ent.colors.warning, modifier = Modifier.size(18.dp))
                    Spacer(Modifier.size(8.dp))
                    Text(notice, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.warning)
                }
            }
            val code = model.userCode
            if (code != null) {
                Approval(model, code) {
                    copyText(context, code, "Sign-in code")
                    val url = (model.phase as? SignInModel.Phase.Approving)?.code?.verifyURL
                    if (url != null && url.isNotEmpty() && !Launch.isDemo) openInApp(context, url, dark)
                }
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text("Server", style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.SemiBold, color = Ent.colors.secondary)
                        FieldBox {
                            EntTextField(
                                model.serverText,
                                { model.serverText = it },
                                "ent.example.com",
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Go, autoCorrectEnabled = false),
                            )
                        }
                    }
                    InkButton(
                        "Continue",
                        onClick = { begin() },
                        enabled = model.serverText.isNotBlank() && !model.isBusy,
                        busy = model.isBusy,
                        size = ControlSize.Large,
                        fill = true,
                    )
                    Text(
                        "You'll sign in on your server's page, then approve this phone. The app keeps its token encrypted on this device.",
                        style = MaterialTheme.typography.bodySmall,
                        color = Ent.colors.secondary,
                    )
                    Column {
                        Row(
                            Modifier.fillMaxWidth().clickable { showToken = !showToken }.padding(vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text("Use an API token instead", style = MaterialTheme.typography.bodyMedium, color = Ent.colors.label, modifier = Modifier.weight(1f))
                            Icon(
                                if (showToken) Icons.Default.KeyboardArrowDown else Icons.Default.KeyboardArrowRight,
                                contentDescription = null,
                                tint = Ent.colors.accent,
                            )
                        }
                        AnimatedVisibility(showToken) {
                            Column(Modifier.padding(top = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                FieldBox {
                                    EntTextField(
                                        model.tokenText,
                                        { model.tokenText = it },
                                        "ent_…",
                                        singleLine = true,
                                        visualTransformation = PasswordVisualTransformation(),
                                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                                    )
                                }
                                val enabled = model.tokenText.isNotEmpty() && model.serverText.isNotEmpty() && !model.isBusy
                                Text(
                                    "Sign In with Token",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = Ent.colors.accent,
                                    modifier = Modifier
                                        .alpha(if (enabled) 1f else 0.4f)
                                        .clickable(enabled = enabled) {
                                            rememberServer(context, model.serverText)
                                            scope.launch { model.signIn(model.tokenText) }
                                        },
                                )
                            }
                        }
                    }
                }
            }
            if (phase is SignInModel.Phase.Failed) {
                Row(verticalAlignment = Alignment.Top) {
                    Icon(Icons.Default.Report, contentDescription = null, tint = Ent.colors.danger, modifier = Modifier.size(18.dp))
                    Spacer(Modifier.size(8.dp))
                    Text(phase.message, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.danger)
                }
            }
        }
    }
}

@Composable
private fun FieldBox(content: @Composable () -> Unit) {
    Box(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(Ent.colors.card)
            .padding(horizontal = 14.dp, vertical = 12.dp),
    ) { content() }
}

@Composable
private fun Approval(model: SignInModel, code: String, open: () -> Unit) {
    val finishing = model.phase == SignInModel.Phase.Finishing
    Column(verticalArrangement = Arrangement.spacedBy(18.dp)) {
        Text("Approve this phone", style = MaterialTheme.typography.headlineSmall, color = Ent.colors.label)
        Text(
            "Tap the button to copy this code and open your server's sign-in page. Sign in there, paste the code and approve.",
            style = MaterialTheme.typography.bodyLarge,
            color = Ent.colors.secondary,
        )
        Box(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Ent.colors.card).padding(vertical = 18.dp),
            contentAlignment = Alignment.Center,
        ) {
            SelectionContainer {
                Text(code, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold, fontSize = 28.sp, letterSpacing = 1.sp, color = Ent.colors.label, maxLines = 1)
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Spinner()
            Text(if (finishing) "Signing in…" else "Waiting for approval…", color = Ent.colors.secondary, style = MaterialTheme.typography.bodyLarge)
        }
        InkButton("Copy Code and Open Sign-In Page", onClick = open, enabled = !finishing, size = ControlSize.Large, fill = true)
        Text(
            "Cancel",
            color = Ent.colors.accent,
            style = MaterialTheme.typography.bodyLarge,
            modifier = Modifier.fillMaxWidth().clickable { model.reset() }.padding(vertical = 8.dp),
            textAlign = androidx.compose.ui.text.style.TextAlign.Center,
        )
    }
}
