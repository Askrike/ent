package com.askrike.ent.ui.session

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDownward
import androidx.compose.material.icons.filled.ArrowUpward
import androidx.compose.material.icons.filled.Bolt
import androidx.compose.material.icons.filled.CheckBox
import androidx.compose.material.icons.filled.CheckBoxOutlineBlank
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.CreditCard
import androidx.compose.material.icons.filled.Error
import androidx.compose.material.icons.filled.Extension
import androidx.compose.material.icons.filled.PanTool
import androidx.compose.material.icons.filled.QuestionAnswer
import androidx.compose.material.icons.filled.RadioButtonChecked
import androidx.compose.material.icons.filled.RadioButtonUnchecked
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material.icons.filled.VpnKey
import androidx.compose.material.icons.outlined.Bedtime
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.DesktopWindows
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.OpenInBrowser
import androidx.compose.material.icons.outlined.PauseCircle
import androidx.compose.material.icons.outlined.Schedule
import androidx.compose.material.icons.outlined.Badge
import androidx.compose.material.icons.outlined.WarningAmber
import androidx.compose.material.icons.outlined.WifiOff
import androidx.compose.material.icons.filled.Add
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.AppRequest
import com.askrike.ent.kit.AttachmentTray
import com.askrike.ent.kit.LoginField
import com.askrike.ent.kit.LoginSite
import com.askrike.ent.kit.LoginState
import com.askrike.ent.kit.Message
import com.askrike.ent.kit.MessageMode
import com.askrike.ent.kit.MessageStatus
import com.askrike.ent.kit.OutgoingMessage
import com.askrike.ent.kit.AnswerPlan
import com.askrike.ent.kit.FeedState
import com.askrike.ent.kit.Question
import com.askrike.ent.kit.QuestionAnswer
import com.askrike.ent.kit.QuestionOption
import com.askrike.ent.kit.RelativeTime
import com.askrike.ent.kit.Sandbox
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.kit.SessionModel
import com.askrike.ent.kit.SessionPrompt
import com.askrike.ent.kit.ShownError
import com.askrike.ent.kit.SiteLoginAnswer
import com.askrike.ent.kit.SiteLoginRequest
import com.askrike.ent.kit.ToolInput
import com.askrike.ent.kit.ToolLabel
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.BarText
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EntSheet
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.FailureText
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.InkButton
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.openInBrowser
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.time.Instant

/** Everything under the transcript: the jump button, what Claude needs from you, queued messages, status, and the composer. */
@Composable
fun SessionDock(model: SessionModel, showsJump: Boolean, onJump: () -> Unit) {
    val colors = Ent.colors
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
        AnimatedVisibility(showsJump, enter = slideInVertically { it } + fadeIn(), exit = slideOutVertically { it } + fadeOut()) {
            Row(
                Modifier
                    .padding(bottom = 10.dp)
                    .clip(CircleShape)
                    .background(SessionColors.bar)
                    .border(0.5.dp, colors.separator, CircleShape)
                    .clickable(onClick = onJump)
                    .padding(horizontal = 12.dp, vertical = 7.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Filled.ArrowDownward, contentDescription = "Jump to latest", tint = colors.label, modifier = Modifier.size(14.dp))
                Spacer(Modifier.width(5.dp))
                Text(
                    if (model.newEventsWhileAway > 0) "${model.newEventsWhileAway} new" else "Latest",
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.SemiBold,
                    color = colors.label,
                )
            }
        }
        Column(Modifier.fillMaxWidth().background(SessionColors.bar)) {
            HorizontalDivider(thickness = 0.5.dp, color = colors.separator)
            Column(
                Modifier
                    .fillMaxWidth()
                    .animateContentSize()
                    .imePadding()
                    .padding(start = 12.dp, end = 12.dp, top = 10.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Attention(model)
                QueueStrip(model)
                StatusLine(model)
                val sandbox = model.sandbox
                if (sandbox != null && sandbox.state != SandboxState.Running) {
                    StoppedSandboxBar(model, sandbox)
                } else {
                    Composer(model)
                }
            }
        }
    }
    val pendingApp = model.pendingAppEvent?.id
    LaunchedEffect(pendingApp) { model.loadAppRequests() }
}

@Composable
private fun Attention(model: SessionModel) {
    val pending = model.pendingQuestion
    val prompt = model.shownPrompt
    val appRequest = model.appRequest
    val appEvent = model.pendingAppEvent
    when {
        pending != null -> androidx.compose.runtime.key(pending.first.id) { QuestionCard(model, pending.second) }
        prompt != null -> androidx.compose.runtime.key(prompt.signature) { PromptCard(model, prompt) }
        model.pendingLoginEvent != null || model.loginRequest != null -> LoginCard(model)
        appRequest != null -> androidx.compose.runtime.key(appRequest.id) { AppRequestCard(model, appRequest) }
        appEvent != null -> CardContainer(ToolLabel.phrase(appEvent.tool, appEvent.input, true), Icons.Filled.Extension) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Spinner(16.dp)
                Spacer(Modifier.width(8.dp))
                Text("Getting the Connect card ready…", style = MaterialTheme.typography.bodySmall, color = Ent.colors.secondary)
            }
        }
    }
}

/** A card for something Claude needs from you: an amber title with an icon, then its content; scrolls when tall. */
@Composable
fun CardContainer(title: String, icon: ImageVector, content: @Composable ColumnScope.() -> Unit) {
    val colors = Ent.colors
    Column(
        Modifier
            .fillMaxWidth()
            .heightIn(max = minOf(380.dp, androidx.compose.ui.platform.LocalConfiguration.current.screenHeightDp.dp * 0.42f))
            .clip(RoundedCornerShape(16.dp))
            .background(SessionColors.secondary)
            .verticalScroll(rememberScrollState())
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Icon(icon, contentDescription = null, tint = colors.warning, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(8.dp))
            Text(title, style = MaterialTheme.typography.titleSmall, color = colors.warning)
        }
        content()
    }
}

@Composable
private fun AppRequestCard(model: SessionModel, request: AppRequest) {
    val colors = Ent.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    CardContainer(
        if (request.isPayment) "Claude needs you to pay" else "Claude wants to connect ${request.appLabel}",
        if (request.isPayment) Icons.Filled.CreditCard else Icons.Filled.Extension,
    ) {
        val detail = if (request.isPayment) request.payReason else request.reason
        if (detail.isNotEmpty()) Text(detail, style = MaterialTheme.typography.bodyMedium, color = colors.label)
        if (request.error.isNotEmpty()) Text(request.error, style = MaterialTheme.typography.bodySmall, color = colors.danger)
        request.url?.let { url ->
            InkButton(request.actionTitle, onClick = { openInBrowser(context, url) }, enabled = !model.answering, fill = true)
        }
        Text(request.hint, style = MaterialTheme.typography.bodySmall, color = colors.secondary)
        Row(verticalAlignment = Alignment.CenterVertically) {
            if (request.isPayment) {
                SoftButton("I've Paid", onClick = { scope.launch { model.markPaid(request) } }, enabled = !model.answering)
            }
            Spacer(Modifier.weight(1f))
            TextAction(if (request.isPayment) "Decline" else "Not Now", if (request.isPayment) colors.danger else colors.secondary, enabled = !model.answering) { scope.launch { model.decline(request) } }
        }
    }
}

@Composable
private fun TextAction(text: String, color: Color, enabled: Boolean = true, bold: Boolean = false, onClick: () -> Unit) {
    Text(
        text,
        color = color.copy(alpha = if (enabled) 1f else 0.4f),
        style = MaterialTheme.typography.bodyLarge,
        fontWeight = if (bold) FontWeight.SemiBold else FontWeight.Normal,
        modifier = Modifier.clip(RoundedCornerShape(6.dp)).clickable(enabled = enabled, onClick = onClick).padding(horizontal = 6.dp, vertical = 6.dp),
    )
}

@Composable
private fun QuestionCard(model: SessionModel, questions: List<Question>) {
    val colors = Ent.colors
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    val answers = remember(questions) { mutableStateListOf(*Array(questions.size) { QuestionAnswer() }) }
    var sent by remember { mutableStateOf(false) }
    val isLone = questions.size == 1 && !questions[0].multiSelect
    val ready = answers.size == questions.size && questions.indices.all { answers[it].isComplete(questions[it]) }

    fun submit() {
        if (!ready || sent) return
        sent = true
        haptics.performHapticFeedback(HapticFeedbackType.LongPress)
        scope.launch {
            if (!model.answer(questions, answers.toList())) sent = false
        }
    }

    CardContainer("Claude needs your input", Icons.Filled.QuestionAnswer) {
        if (sent) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                for ((question, answer) in AnswerPlan.summary(questions, answers.toList())) {
                    Text(question, style = MaterialTheme.typography.bodySmall, color = colors.secondary)
                    Text(answer, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = colors.label)
                }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Spinner(16.dp)
                    Spacer(Modifier.width(8.dp))
                    Text("Sending your answer…", style = MaterialTheme.typography.bodySmall, color = colors.secondary)
                }
            }
        } else {
            questions.forEachIndexed { index, question ->
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (question.header.isNotEmpty()) {
                        Text(question.header.uppercase(), style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.SemiBold, color = colors.secondary)
                    }
                    Text(question.question, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = colors.label)
                    if (question.multiSelect) Text("Select all that apply", style = MaterialTheme.typography.labelMedium, color = colors.secondary)
                    question.shownOptions.forEachIndexed { optionIndex, option ->
                        val selected = optionIndex in answers[index].selected
                        OptionButton(question.multiSelect, selected, option, enabled = !model.answering) {
                            val current = answers[index]
                            answers[index] = if (question.multiSelect) {
                                current.copy(selected = if (selected) current.selected - optionIndex else current.selected + optionIndex)
                            } else {
                                QuestionAnswer(listOf(optionIndex), "")
                            }
                            if (isLone) submit()
                        }
                    }
                    if (!question.multiSelect) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            FieldBox(Modifier.weight(1f)) {
                                EntTextField(
                                    answers[index].other,
                                    { value ->
                                        answers[index] = answers[index].copy(other = value, selected = if (value.isNotBlank()) emptyList() else answers[index].selected)
                                    },
                                    "Something else…",
                                    maxLines = 4,
                                )
                            }
                            if (isLone && answers[index].other.isNotBlank()) {
                                SendCircle(enabled = true, description = "Send answer") { submit() }
                            }
                        }
                    }
                }
            }
            if (!isLone) {
                InkButton("Send Answers", onClick = { submit() }, enabled = ready && !model.answering, fill = true)
            }
        }
    }
}

@Composable
private fun FieldBox(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Box(
        modifier
            .clip(RoundedCornerShape(10.dp))
            .background(SessionColors.tertiary)
            .padding(horizontal = 12.dp, vertical = 9.dp),
    ) { content() }
}

@Composable
private fun SendCircle(enabled: Boolean, description: String, onClick: () -> Unit) {
    val colors = Ent.colors
    Box(
        Modifier
            .padding(start = 8.dp)
            .size(30.dp)
            .alpha(if (enabled) 1f else 0.35f)
            .clip(CircleShape)
            .background(colors.accent)
            .clickable(enabled = enabled, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(Icons.Filled.ArrowUpward, contentDescription = description, tint = Color.White, modifier = Modifier.size(18.dp))
    }
}

@Composable
private fun OptionButton(multi: Boolean, selected: Boolean, option: QuestionOption, enabled: Boolean, onClick: () -> Unit) {
    val colors = Ent.colors
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(if (selected) colors.accent.copy(alpha = 0.12f) else SessionColors.tertiary)
            .clickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.Top,
    ) {
        val icon = if (multi) (if (selected) Icons.Filled.CheckBox else Icons.Filled.CheckBoxOutlineBlank) else (if (selected) Icons.Filled.RadioButtonChecked else Icons.Filled.RadioButtonUnchecked)
        Icon(icon, contentDescription = null, tint = if (selected) colors.accent else colors.secondary, modifier = Modifier.size(20.dp))
        Spacer(Modifier.width(10.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(option.label, style = MaterialTheme.typography.bodyLarge, color = colors.label)
            if (option.description.isNotEmpty()) Text(option.description, style = MaterialTheme.typography.bodySmall, color = colors.secondary)
        }
    }
}

@Composable
private fun PromptCard(model: SessionModel, prompt: SessionPrompt) {
    val colors = Ent.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var reply by remember { mutableStateOf("") }
    CardContainer(prompt.title.ifEmpty { "Claude is waiting for you" }, Icons.Filled.PanTool) {
        if (prompt.body.isNotEmpty()) {
            FieldBox(Modifier.fillMaxWidth()) {
                Text(
                    prompt.body.take(8).joinToString("\n"),
                    style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    color = colors.label,
                    maxLines = 8,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (prompt.question.isNotEmpty()) Text(prompt.question, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = colors.label)
        prompt.signInLink?.let { link ->
            SoftButton("Open Sign-In Page", onClick = { openInBrowser(context, link) }, icon = Icons.Outlined.OpenInBrowser)
        }
        prompt.options.forEachIndexed { index, option ->
            PromptOption(option.label, prominent = index == 0, enabled = !model.answering) {
                haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                scope.launch { model.choose(option) }
            }
        }
        if (prompt.input) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                FieldBox(Modifier.weight(1f)) { EntTextField(reply, { reply = it }, "Type your answer", maxLines = 4) }
                SendCircle(enabled = reply.isNotBlank() && !model.answering, description = "Send answer") {
                    val text = reply
                    haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                    scope.launch { if (model.replyToPrompt(text)) reply = "" }
                }
            }
        }
    }
}

/** A choice in a prompt or sign-in card: the first is filled with the accent color, the rest are plain. */
@Composable
private fun PromptOption(text: String, prominent: Boolean, enabled: Boolean = true, icon: ImageVector? = null, onClick: () -> Unit) {
    val colors = Ent.colors
    Row(
        Modifier
            .fillMaxWidth()
            .alpha(if (enabled) 1f else 0.5f)
            .clip(RoundedCornerShape(10.dp))
            .background(if (prominent) colors.accent else SessionColors.tertiary)
            .clickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) {
            Icon(icon, contentDescription = null, tint = if (prominent) Color.White else colors.accent, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(8.dp))
        }
        Text(
            text,
            style = MaterialTheme.typography.bodyLarge,
            fontWeight = if (prominent) FontWeight.SemiBold else FontWeight.Normal,
            color = if (prominent) Color.White else colors.label,
        )
    }
}

@Composable
private fun LoginCard(model: SessionModel) {
    val colors = Ent.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val request = model.loginRequest
    var showingForm by remember { mutableStateOf(false) }
    var choosingOther by remember { mutableStateOf(false) }
    val siteFromTool = ToolInput.string(model.pendingLoginEvent?.input ?: "", "site").let { if (it.isEmpty()) "a site" else LoginSite.name(it) }

    LaunchedEffect(model.pendingLoginEvent?.id) { model.loadLoginRequests() }
    LaunchedEffect(request?.id) { if (request == null) showingForm = false }

    CardContainer("Sign in to ${request?.siteName ?: siteFromTool}", Icons.Filled.VpnKey) {
        if (request == null) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Spinner(16.dp)
                Spacer(Modifier.width(8.dp))
                Text("Loading the sign-in request…", style = MaterialTheme.typography.bodySmall, color = colors.secondary)
            }
            return@CardContainer
        }
        if (request.reason.isNotEmpty()) Text(request.reason, style = MaterialTheme.typography.bodyMedium, color = colors.label)
        if (request.detail.isNotEmpty()) Text(request.detail, style = MaterialTheme.typography.bodySmall, color = colors.secondary)
        if (request.failure.isNotEmpty()) Text(request.failure, style = MaterialTheme.typography.bodySmall, color = colors.danger)
        val saved = model.savedLogins(request)
        for (login in saved) {
            PromptOption("Use ${login.account}", prominent = true, icon = Icons.Filled.VpnKey) {
                scope.launch { model.answer(request, SiteLoginAnswer.saved(login.id)) }
            }
        }
        val others = model.otherSavedLogins(request)
        if (others.isNotEmpty()) {
            PromptOption("Use a Login Saved for Another Site", prominent = false, icon = Icons.Outlined.Key) { choosingOther = true }
        }
        PromptOption("Enter ${request.formTitle}", prominent = saved.isEmpty(), icon = Icons.Outlined.Badge) { showingForm = true }
        if (request.state == LoginState.SigningIn) {
            PromptOption("I've Signed In", prominent = false, icon = Icons.Outlined.CheckCircle) {
                scope.launch { model.answer(request, SiteLoginAnswer.done) }
            }
        } else {
            PromptOption("Sign In on the Sandbox Desktop", prominent = false, icon = Icons.Outlined.DesktopWindows) {
                scope.launch {
                    if (model.answer(request, SiteLoginAnswer.here)) {
                        val name = request.sandboxName.ifEmpty { model.sandbox?.name ?: "" }
                        openInBrowser(context, model.account.desktopURL(name))
                    }
                }
            }
        }
        Box(Modifier.fillMaxWidth().padding(top = 2.dp), contentAlignment = Alignment.Center) {
            TextAction("Not Now", colors.secondary, enabled = !model.answering) { scope.launch { model.answer(request, SiteLoginAnswer.decline) } }
        }
        Text("Logins are saved encrypted in your ent password manager. Claude never sees them.", style = MaterialTheme.typography.labelMedium, color = colors.secondary)
    }

    if (choosingOther && request != null) {
        ActionSheet(
            actions = model.otherSavedLogins(request).map { login ->
                SheetAction("${LoginSite.name(login.site)} · ${login.account}") { scope.launch { model.answer(request, SiteLoginAnswer.saved(login.id)) } }
            },
            onDismiss = { choosingOther = false },
        )
    }
    if (showingForm && request != null) {
        LoginFormSheet(model, request) { showingForm = false }
    }
}

@Composable
private fun LoginFormSheet(model: SessionModel, request: SiteLoginRequest, onDismiss: () -> Unit) {
    val colors = Ent.colors
    val scope = rememberCoroutineScope()
    val fields = request.formFields
    val values = remember { mutableStateMapOf<String, String>() }
    val opened = remember { mutableStateListOf<String>() }
    var save by remember { mutableStateOf(true) }
    EntSheet(onDismiss = onDismiss) {
        EntScreen(
            title = "Sign In",
            largeTitle = false,
            leading = { BarText("Cancel", onClick = onDismiss) },
            actions = {
                BarText("Send", bold = true, enabled = LoginField.missing(fields, values) == null && !model.answering) {
                    val answer = SiteLoginAnswer.fields(LoginField.cleaned(fields, values), save)
                    scope.launch { if (model.answer(request, answer)) onDismiss() }
                }
            },
        ) {
            item {
                GroupedSection(
                    header = request.siteName,
                    footer = "Claude signs in with these in the sandbox's browser. They're stored encrypted on your server and never shown to Claude.",
                ) {
                    val shown = fields.filter { !it.startsCollapsed || it.name in opened }
                    val collapsed = fields.filter { it.startsCollapsed && it.name !in opened }
                    shown.forEachIndexed { index, field ->
                        if (index > 0) RowDivider()
                        LoginFieldRow(field, values[field.name] ?: "") { values[field.name] = it }
                    }
                    collapsed.forEach { field ->
                        if (shown.isNotEmpty()) RowDivider()
                        Row(
                            Modifier.fillMaxWidth().clickable { opened.add(field.name) }.padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Icon(Icons.Filled.Add, contentDescription = null, tint = colors.accent, modifier = Modifier.size(20.dp))
                            Spacer(Modifier.width(10.dp))
                            Text("Add a ${field.label}", color = colors.accent, style = MaterialTheme.typography.bodyLarge)
                        }
                    }
                }
            }
            item {
                GroupedSection {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text("Save for next time", style = MaterialTheme.typography.bodyLarge, color = colors.label, modifier = Modifier.weight(1f))
                        Switch(save, { save = it }, colors = SwitchDefaults.colors(checkedTrackColor = colors.success, checkedThumbColor = Color.White))
                    }
                }
            }
        }
    }
}

@Composable
private fun LoginFieldRow(field: LoginField, value: String, onChange: (String) -> Unit) {
    val colors = Ent.colors
    val placeholder = if (field.optional) "${field.label} (optional)" else field.label
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Box {
            when {
                field.isHidden -> EntTextField(
                    value, onChange, placeholder, singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false),
                    visualTransformation = PasswordVisualTransformation(),
                )
                field.isTOTP -> Box {
                    EntTextField(
                        value, onChange, placeholder, singleLine = true,
                        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, autoCorrectEnabled = false, keyboardType = KeyboardType.Ascii),
                    )
                }
                else -> EntTextField(
                    value, onChange, placeholder, singleLine = true,
                    keyboardOptions = KeyboardOptions(
                        capitalization = KeyboardCapitalization.None,
                        autoCorrectEnabled = false,
                        keyboardType = if (field.name == "email" || field.name == "username") KeyboardType.Email else KeyboardType.Text,
                    ),
                )
            }
        }
        if (field.helpText.isNotEmpty()) Text(field.helpText, style = MaterialTheme.typography.labelMedium, color = colors.secondary)
    }
}

@Composable
private fun QueueStrip(model: SessionModel) {
    val colors = Ent.colors
    val scope = rememberCoroutineScope()
    val failed = model.outgoing.filter { it.state is OutgoingMessage.State.Failed }
    val waiting = model.outgoing.filter { it.state !is OutgoingMessage.State.Failed }
    val remote = model.serverQueue.filter { message -> model.outgoing.none { it.messageId == message.id } }
    if (failed.isEmpty() && waiting.isEmpty() && remote.isEmpty()) return
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        for (message in remote) {
            QueueRow(
                text = message.text,
                label = when {
                    message.status == MessageStatus.Delivering -> "Sending"
                    message.mode == MessageMode.Interrupt -> "Next"
                    else -> "Queued"
                },
                icon = Icons.Outlined.Schedule,
                onSendNow = if (message.status == MessageStatus.Pending && message.mode == MessageMode.Queue) ({ scope.launch { model.sendNow(message) } }) else null,
                onCancel = { scope.launch { model.cancelQueued(message) } },
            )
        }
        for (message in waiting) {
            QueueRow(
                text = message.text,
                label = when {
                    message.state == OutgoingMessage.State.Sending -> "Sending"
                    message.mode == MessageMode.Interrupt -> "Next"
                    else -> "Queued"
                },
                icon = Icons.Outlined.Schedule,
                onSendNow = if (message.state == OutgoingMessage.State.Queued && message.mode == MessageMode.Queue && message.messageId != null) ({ scope.launch { model.sendOutgoingNow(message.id) } }) else null,
                onCancel = { model.discard(message.id) },
            )
        }
        for (message in failed) {
            QueueRow(
                text = message.text,
                label = "Not sent",
                icon = Icons.Outlined.ErrorOutline,
                tint = colors.danger,
                note = (message.state as? OutgoingMessage.State.Failed)?.reason?.ifEmpty { null },
                onRetry = { model.retry(message.id) },
                onCancel = { model.discard(message.id) },
            )
        }
    }
}

@Composable
private fun QueueRow(
    text: String,
    label: String,
    icon: ImageVector,
    tint: Color = Ent.colors.secondary,
    note: String? = null,
    onSendNow: (() -> Unit)? = null,
    onRetry: (() -> Unit)? = null,
    onCancel: () -> Unit,
) {
    val colors = Ent.colors
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 36.dp)
            .clip(RoundedCornerShape(10.dp))
            .background(SessionColors.secondary)
            .padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(icon, contentDescription = null, tint = tint, modifier = Modifier.size(15.dp))
        Spacer(Modifier.width(8.dp))
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(label, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Medium, color = tint)
                Spacer(Modifier.width(6.dp))
                Text(text, style = MaterialTheme.typography.bodySmall, color = colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (note != null) Text(note, style = MaterialTheme.typography.labelSmall, color = tint, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.width(4.dp))
        if (onSendNow != null) TextAction("Send Now", colors.accent, bold = true, onClick = onSendNow)
        if (onRetry != null) TextAction("Retry", colors.accent, bold = true, onClick = onRetry)
        Box(Modifier.size(28.dp).clip(CircleShape).clickable(onClick = onCancel), contentAlignment = Alignment.Center) {
            Icon(Icons.Filled.Close, contentDescription = "Cancel message", tint = colors.tertiary, modifier = Modifier.size(16.dp))
        }
    }
}

@Composable
private fun StatusLine(model: SessionModel) {
    val colors = Ent.colors
    when (val feed = model.feed) {
        is FeedState.Retrying -> StatusText(Icons.Outlined.WifiOff, "Reconnecting… ${feed.reason}", colors.warning)
        is FeedState.Unavailable -> Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) { StatusText(Icons.Outlined.WarningAmber, feed.reason, colors.danger) }
            TextAction("Retry", colors.accent, bold = true) { model.reconnect() }
        }
        FeedState.Connecting -> if (model.items.isEmpty()) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Spinner(14.dp)
                Spacer(Modifier.width(8.dp))
                Text("Loading transcript…", style = MaterialTheme.typography.bodySmall, color = colors.secondary)
            }
        } else {
            WorkingLine(model)
        }
        FeedState.Live -> WorkingLine(model)
    }
}

@Composable
private fun WorkingLine(model: SessionModel) {
    val colors = Ent.colors
    if (model.working && model.pendingQuestion == null) {
        var now by remember { mutableStateOf(Instant.now()) }
        LaunchedEffect(Unit) {
            while (true) {
                delay(1000)
                now = Instant.now()
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Spinner(14.dp)
            Spacer(Modifier.width(8.dp))
            Text(model.currentActivity?.phrase ?: "Working…", style = MaterialTheme.typography.bodySmall, color = colors.secondary, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            model.workingSince?.let { since ->
                Spacer(Modifier.width(4.dp))
                Text(RelativeTime.elapsed(since, now), style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"), color = colors.secondary)
            }
        }
    } else if (model.showsUnfinishedNotice) {
        StatusText(Icons.Outlined.PauseCircle, "Claude stopped before finishing. Send a message to pick it up again.", colors.secondary)
    }
}

@Composable
private fun StatusText(icon: ImageVector, text: String, tint: Color) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Icon(icon, contentDescription = null, tint = tint, modifier = Modifier.size(15.dp))
        Spacer(Modifier.width(6.dp))
        Text(text, style = MaterialTheme.typography.bodySmall, color = tint, maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
}

/** Why a stopped sandbox stopped, as the iOS app's Sandbox.stopNote says it. */
private fun stopNote(sandbox: Sandbox): String? {
    val reason = sandbox.stopReason.trim()
    if (sandbox.state != SandboxState.Stopped || reason.isEmpty() || sandbox.error.isNotEmpty()) return null
    val sentence = reason.take(1).uppercase() + reason.drop(1)
    return (if (sentence.endsWith(".")) sentence else "$sentence.") + " Start it to pick up where it left off."
}

@Composable
private fun StoppedSandboxBar(model: SessionModel, sandbox: Sandbox) {
    val colors = Ent.colors
    val scope = rememberCoroutineScope()
    var failure by remember { mutableStateOf<ShownError?>(null) }
    val sentence = when (sandbox.state) {
        SandboxState.Stopped -> stopNote(sandbox)?.let { "${sandbox.name}: $it" } ?: "${sandbox.name} is stopped. Start it to message Claude."
        SandboxState.Error -> "${sandbox.name} hit a problem. Try starting it again."
        SandboxState.Unknown -> "Checking ${sandbox.name}…"
        else -> "${sandbox.name} is ${sandbox.state.label.lowercase()}…"
    }
    Column(Modifier.padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Icon(if (sandbox.state == SandboxState.Error) Icons.Outlined.WarningAmber else Icons.Outlined.Bedtime, contentDescription = null, tint = colors.label, modifier = Modifier.size(18.dp))
            Spacer(Modifier.width(8.dp))
            Text(sentence, style = MaterialTheme.typography.bodyMedium, color = colors.label, modifier = Modifier.weight(1f))
            Spacer(Modifier.width(8.dp))
            if (sandbox.state == SandboxState.Stopped || sandbox.state == SandboxState.Error) {
                InkButton("Start", onClick = {
                    failure = null
                    scope.launch {
                        try {
                            model.account.start(sandbox)
                        } catch (error: kotlinx.coroutines.CancellationException) {
                            throw error
                        } catch (error: Exception) {
                            failure = ShownError(error)
                        }
                    }
                }, enabled = sandbox.id !in model.account.busySandboxes)
            } else if (sandbox.state.isTransitioning) {
                Spinner(20.dp)
            }
        }
        failure?.let { FailureText(it) }
    }
}

/** Unsent text per session, kept on the phone like the iOS app's Drafts. */
object Drafts {
    private fun prefs(context: Context) = context.getSharedPreferences("ent.drafts", Context.MODE_PRIVATE)
    private fun key(session: SessionKey) = "draft.${session.sandboxId}.${session.sessionId}"

    fun load(context: Context, session: SessionKey): String = prefs(context).getString(key(session), "") ?: ""

    fun save(context: Context, text: String, session: SessionKey) {
        val editor = prefs(context).edit()
        if (text.isEmpty()) editor.remove(key(session)) else editor.putString(key(session), text)
        editor.apply()
    }
}

@Composable
private fun Composer(model: SessionModel) {
    val colors = Ent.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val haptics = LocalHapticFeedback.current
    var draft by remember { mutableStateOf(Drafts.load(context, model.key)) }
    var sendMenu by remember { mutableStateOf(false) }
    val dictation = rememberDictation()
    val tray = model.attachments
    val canSend = draft.isNotBlank() || tray.paths.isNotEmpty()

    DisposableEffect(model.key) {
        onDispose { Drafts.save(context, draft, model.key) }
    }

    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(AttachmentTray.LIMIT)) { uris ->
        if (uris.isEmpty()) return@rememberLauncherForActivityResult
        val room = AttachmentTray.LIMIT - tray.items.size
        scope.launch {
            uris.take(room).forEachIndexed { index, uri ->
                val jpeg = withContext(Dispatchers.IO) { jpegData(context, uri) } ?: return@forEachIndexed
                tray.add(AttachmentTray.photoName(index), jpeg, "image/jpeg")
            }
        }
    }

    fun send(mode: MessageMode) {
        if (!canSend || tray.isUploading) return
        val text = tray.message(draft)
        dictation.cancel()
        model.send(text, mode)
        tray.clear()
        draft = ""
        Drafts.save(context, "", model.key)
        haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
    }

    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (tray.items.isNotEmpty()) AttachmentChips(tray)
        Row(verticalAlignment = Alignment.Bottom) {
            Row(
                Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(20.dp))
                    .background(SessionColors.secondary)
                    .padding(start = 14.dp, end = 6.dp),
                verticalAlignment = Alignment.Bottom,
            ) {
                Box(Modifier.weight(1f).padding(vertical = 9.dp)) {
                    if (draft.isEmpty()) {
                        Text(if (model.working) "Queue a message for Claude" else "Message Claude", style = MaterialTheme.typography.bodyLarge, color = colors.tertiary, maxLines = 1)
                    }
                    BasicTextField(
                        value = draft,
                        onValueChange = { draft = it },
                        maxLines = 6,
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = colors.label),
                        cursorBrush = SolidColor(colors.accent),
                        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
                Box(
                    Modifier
                        .padding(bottom = 5.dp)
                        .size(30.dp)
                        .alpha(if (tray.isFull) 0.35f else 1f)
                        .clip(CircleShape)
                        .clickable(enabled = !tray.isFull) { picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(Icons.Outlined.Image, contentDescription = "Attach Photos", tint = colors.secondary, modifier = Modifier.size(20.dp))
                }
                Box(Modifier.padding(bottom = 5.dp)) {
                    DictationButton(dictation, draft) { draft = it }
                }
            }
            Spacer(Modifier.width(8.dp))
            if (!canSend && model.working) {
                Box(
                    Modifier
                        .size(34.dp)
                        .clip(CircleShape)
                        .background(colors.accent.copy(alpha = 0.18f))
                        .clickable { scope.launch { model.interrupt() } },
                    contentAlignment = Alignment.Center,
                ) {
                    Icon(Icons.Filled.Stop, contentDescription = "Interrupt Claude", tint = colors.accent, modifier = Modifier.size(20.dp))
                }
            } else {
                val enabled = canSend && !tray.isUploading
                Box {
                    Box(
                        Modifier
                            .size(34.dp)
                            .alpha(if (enabled) 1f else 0.35f)
                            .clip(CircleShape)
                            .background(colors.accent)
                            .combinedClickable(
                                enabled = enabled,
                                onClick = { send(MessageMode.Queue) },
                                onLongClick = {
                                    haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                    sendMenu = true
                                },
                            ),
                        contentAlignment = Alignment.Center,
                    ) {
                        Icon(Icons.Filled.ArrowUpward, contentDescription = "Send", tint = Color.White, modifier = Modifier.size(20.dp))
                    }
                    DropdownMenu(expanded = sendMenu, onDismissRequest = { sendMenu = false }, containerColor = colors.card) {
                        DropdownMenuItem(
                            text = { Text("Send Now, Interrupting Claude") },
                            leadingIcon = { Icon(Icons.Filled.Bolt, contentDescription = null) },
                            onClick = {
                                sendMenu = false
                                send(MessageMode.Interrupt)
                            },
                        )
                    }
                }
            }
        }
    }
}

private fun jpegData(context: Context, uri: Uri): ByteArray? = try {
    val bitmap: Bitmap? = if (Build.VERSION.SDK_INT >= 28) {
        ImageDecoder.decodeBitmap(ImageDecoder.createSource(context.contentResolver, uri)) { decoder, _, _ ->
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        }
    } else {
        context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it) }
    }
    bitmap?.let {
        val out = ByteArrayOutputStream()
        it.compress(Bitmap.CompressFormat.JPEG, 85, out)
        out.toByteArray()
    } ?: context.contentResolver.openInputStream(uri)?.use { it.readBytes() }
} catch (_: Exception) {
    null
}

@Composable
private fun AttachmentChips(tray: AttachmentTray) {
    val colors = Ent.colors
    val scope = rememberCoroutineScope()
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            for (item in tray.items) {
                Row(
                    Modifier.clip(CircleShape).background(SessionColors.secondary).padding(start = 10.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    when (item.state) {
                        AttachmentTray.State.Uploading -> Spinner(12.dp)
                        is AttachmentTray.State.Ready -> Icon(Icons.Filled.CheckCircle, contentDescription = null, tint = colors.success, modifier = Modifier.size(14.dp))
                        is AttachmentTray.State.Failed -> Icon(Icons.Filled.Error, contentDescription = null, tint = colors.danger, modifier = Modifier.size(14.dp))
                    }
                    Spacer(Modifier.width(5.dp))
                    Text(item.name, style = MaterialTheme.typography.labelMedium, color = colors.label, maxLines = 1)
                    if (item.state is AttachmentTray.State.Failed) {
                        Spacer(Modifier.width(5.dp))
                        Text(
                            "Retry",
                            style = MaterialTheme.typography.labelMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = colors.accent,
                            modifier = Modifier.clickable { scope.launch { tray.retry(item.id) } },
                        )
                    }
                    Box(Modifier.size(22.dp).clip(CircleShape).clickable { tray.remove(item.id) }, contentAlignment = Alignment.Center) {
                        Icon(Icons.Filled.Close, contentDescription = "Remove ${item.name}", tint = colors.label, modifier = Modifier.size(12.dp))
                    }
                }
            }
        }
        val problem = tray.items.firstNotNullOfOrNull { item -> (item.state as? AttachmentTray.State.Failed)?.let { "${item.name} didn't upload: ${it.message}" } }
        if (problem != null) Text(problem, style = MaterialTheme.typography.labelMedium, color = colors.danger)
    }
}

