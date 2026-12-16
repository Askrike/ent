package com.askrike.ent.ui.settings

import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import coil3.compose.SubcomposeAsyncImage
import com.askrike.ent.Alerts
import com.askrike.ent.BuildConfig
import com.askrike.ent.EntApplication
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.AppModel
import com.askrike.ent.kit.ClaudeAccount
import com.askrike.ent.kit.ClaudeUsageWindow
import com.askrike.ent.kit.Connection
import com.askrike.ent.kit.Integrations
import com.askrike.ent.kit.ServerURL
import com.askrike.ent.kit.SettingsModel
import com.askrike.ent.kit.displayTitle
import com.askrike.ent.ui.Appearance
import com.askrike.ent.ui.ButtonRow
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.ListRow
import com.askrike.ent.ui.Route
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.Router
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.openInBrowser
import kotlinx.coroutines.launch
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

@Composable
fun SettingsView(app: AppModel, account: Account, router: Router) {
    val settings = remember(account) { SettingsModel(account) }
    val prefs = EntApplication.instance.preferences
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var confirmSignOut by remember { mutableStateOf(false) }
    var signingOut by remember { mutableStateOf(false) }
    var denied by remember { mutableStateOf(false) }
    val host = ServerURL.host(account.credentials.server).ifEmpty { account.credentials.server }

    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        prefs.alertsEnabled = granted
        denied = !granted
        if (granted) {
            Alerts.remember(context, account.sessions)
            Alerts.schedule(context)
        }
    }

    fun setAlerts(on: Boolean) {
        if (!on) {
            prefs.alertsEnabled = false
            Alerts.schedule(context)
            return
        }
        if (Build.VERSION.SDK_INT >= 33 && !Alerts.permitted(context)) {
            permission.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else {
            prefs.alertsEnabled = true
            denied = false
            Alerts.remember(context, account.sessions)
            Alerts.schedule(context)
        }
    }

    LaunchedEffect(settings) {
        settings.load()
        if (prefs.alertsEnabled && !Alerts.permitted(context)) {
            denied = true
            prefs.alertsEnabled = false
        }
    }

    EntScreen(title = "Settings", onRefresh = { settings.load() }) {
        item(key = "profile") {
            GroupedSection {
                Row(Modifier.padding(horizontal = 16.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Avatar(account.user?.login ?: account.credentials.login, account.user?.avatarUrl)
                    Spacer(Modifier.width(14.dp))
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(account.user?.displayName ?: account.credentials.login, style = MaterialTheme.typography.titleMedium, color = Ent.colors.label)
                        Text(host, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary)
                    }
                }
            }
        }
        if (settings.pages.isNotEmpty() || settings.links.isNotEmpty()) {
            item(key = "pages") {
                GroupedSection {
                    var first = true
                    settings.pages.forEach { page ->
                        if (!first) RowDivider()
                        first = false
                        ListRow(page.displayTitle, chevron = true, onClick = {
                            router.push(Route.Screen("page/${page.id}") { nav -> ExtensionPageScreen(account, page, nav) })
                        })
                    }
                    settings.links.forEach { link ->
                        val url = link.url ?: return@forEach
                        if (!first) RowDivider()
                        first = false
                        ListRow(link.title, subtitle = link.detail.ifEmpty { null }, titleColor = Ent.colors.accent, onClick = { openInBrowser(context, url) })
                    }
                }
            }
        }
        item(key = "claude") { ClaudeAccountsSection(settings) }
        item(key = "sandboxes") {
            GroupedSection(
                header = "Sandboxes",
                footer = "New sessions use the default model. Environment variables reach every sandbox you own within seconds.",
            ) {
                PickerRow("Default model", modelChoices, settings.defaultModel, { value -> scope.launch { settings.saveDefaultModel(value) } })
                RowDivider()
                ListRow(
                    "Environment variables",
                    value = if (settings.environment.isEmpty()) "None" else settings.environment.size.toString(),
                    chevron = true,
                    onClick = { router.push(Route.Screen("settings/environment") { nav -> EnvironmentScreen(settings, nav) }) },
                )
                RowDivider()
                ListRow(
                    "Git identity",
                    value = settings.gitName.ifEmpty { settings.gitEmail.ifEmpty { "Not set" } },
                    chevron = true,
                    onClick = { router.push(Route.Screen("settings/git") { nav -> GitIdentityScreen(settings, nav) }) },
                )
                settings.integrations?.github?.let { github ->
                    RowDivider()
                    LabeledRow("GitHub", githubText(github))
                    if (github.installURL.isNotEmpty()) {
                        RowDivider()
                        ListRow("Manage GitHub Repositories", titleColor = Ent.colors.accent, onClick = { openInBrowser(context, github.installURL) })
                    }
                }
            }
        }
        item(key = "notifications") {
            GroupedSection(
                header = "Notifications",
                footer = "The app checks your sessions in the background a few times an hour and tells you when one needs you or finishes. Instant alerts need push support on the server, which is coming.",
            ) {
                ToggleRow("Alert Me When Claude Needs Me", prefs.alertsEnabled, ::setAlerts)
                if (denied) {
                    RowDivider()
                    ButtonRow("Allow Notifications in Settings") {
                        val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                            .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        runCatching { context.startActivity(intent) }
                    }
                }
            }
        }
        item(key = "appearance") {
            GroupedSection(header = "Appearance") {
                SegmentedControl(
                    Appearance.entries.map { it to it.label },
                    prefs.appearance,
                    { prefs.appearance = it },
                    Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                )
            }
        }
        item(key = "connection") {
            GroupedSection(header = "Connection") {
                LabeledRow(
                    "Live updates",
                    when (account.connection) {
                        Connection.Live -> "Connected"
                        Connection.Connecting -> "Connecting…"
                        is Connection.Offline -> "Offline, retrying"
                    },
                )
                account.lastRefresh?.let {
                    RowDivider()
                    LabeledRow("Last refreshed", DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withZone(ZoneId.systemDefault()).format(it))
                }
            }
        }
        item(key = "account") {
            GroupedSection(footer = "Signing out revokes this phone's sign-in on the server. API tokens and server administration are in the web dashboard.") {
                ButtonRow("Open Dashboard Settings", icon = Icons.Default.OpenInBrowser) {
                    openInBrowser(context, account.client.dashboardURL("/settings"))
                }
                RowDivider()
                ButtonRow("Sign Out", destructive = true, busy = signingOut) { confirmSignOut = true }
            }
        }
        item(key = "version") {
            GroupedSection {
                LabeledRow("Version", "${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})")
            }
        }
    }

    if (confirmSignOut) {
        AlertDialog(
            onDismissRequest = { confirmSignOut = false },
            title = { Text("Sign out of $host?") },
            confirmButton = {
                TextButton(onClick = {
                    confirmSignOut = false
                    signingOut = true
                    Alerts.forget(context)
                    prefs.alertsEnabled = false
                    scope.launch { app.signOut() }
                }) { Text("Sign Out", color = Ent.colors.danger, fontWeight = FontWeight.SemiBold) }
            },
            dismissButton = { TextButton(onClick = { confirmSignOut = false }) { Text("Cancel", color = Ent.colors.accent) } },
            containerColor = Ent.colors.card,
        )
    }

    settings.error?.let { message ->
        AlertDialog(
            onDismissRequest = settings::clearError,
            title = { Text("Something Went Wrong") },
            text = { Text(message) },
            confirmButton = { TextButton(onClick = settings::clearError) { Text("OK", fontWeight = FontWeight.SemiBold) } },
            containerColor = Ent.colors.card,
        )
    }
}

private fun githubText(github: Integrations.GitHub): String {
    if (!github.configured) return "Not set up"
    if (!github.installed) return "Not installed"
    val accounts = github.accounts.ifEmpty { listOf(github.account).filter { it.isNotEmpty() } }
    return if (accounts.isEmpty()) "Connected" else accounts.joinToString(", ")
}

@Composable
private fun ClaudeAccountsSection(settings: SettingsModel) {
    val scope = rememberCoroutineScope()
    GroupedSection(
        header = "Claude",
        footer = if (settings.claudeAccounts.size > 1) "Tap an account to use it in your sandboxes." else null,
        headerTrailing = {
            if (settings.refreshingUsage) {
                Spinner(12.dp)
            } else if (settings.claudeAccounts.isNotEmpty()) {
                Text(
                    "Refresh",
                    style = MaterialTheme.typography.bodySmall,
                    color = Ent.colors.accent,
                    modifier = Modifier.clickable { scope.launch { settings.refreshUsage() } },
                )
            }
        },
    ) {
        if (settings.claudeAccounts.isEmpty()) {
            Text(
                if (settings.loading) "Loading…" else "No Claude account is connected. Add one in the dashboard.",
                color = Ent.colors.secondary,
                style = MaterialTheme.typography.bodyLarge,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
            )
        }
        settings.claudeAccounts.forEachIndexed { index, claude ->
            if (index > 0) RowDivider()
            ClaudeAccountRow(claude) {
                if (!claude.active) scope.launch { settings.activate(claude) }
            }
        }
    }
}

@Composable
private fun ClaudeAccountRow(claude: ClaudeAccount, onClick: () -> Unit) {
    Column(
        Modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(claude.displayName, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
                if (claude.account.isNotEmpty() && claude.account != claude.displayName) {
                    Text(claude.account, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
                }
            }
            if (claude.active) Icon(Icons.Default.Check, contentDescription = "In use", tint = Ent.colors.accent)
        }
        val usage = claude.usage
        if (usage != null) {
            usage.windows.filter { it.known }.forEach { window ->
                Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                    Row {
                        Text(window.label.ifEmpty { window.name }, style = MaterialTheme.typography.labelMedium, color = Ent.colors.label, modifier = Modifier.weight(1f))
                        Text(usageText(window), style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
                    }
                    LinearProgressIndicator(
                        progress = { window.fraction.toFloat() },
                        modifier = Modifier.fillMaxWidth().height(4.dp).clip(CircleShape),
                        color = when {
                            window.fraction >= 1 -> Ent.colors.danger
                            window.fraction >= 0.8 -> Ent.colors.warning
                            else -> Ent.colors.accent
                        },
                        trackColor = Ent.colors.fill,
                        drawStopIndicator = {},
                        gapSize = 0.dp,
                    )
                }
            }
            if (usage.error.isNotEmpty()) {
                Text(usage.error, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
            }
        }
    }
}

private fun usageText(window: ClaudeUsageWindow): String {
    val percent = "${Math.round(window.utilization)}%"
    val resets = window.resetsAt ?: return percent
    val relative = android.text.format.DateUtils.getRelativeTimeSpanString(
        resets.toEpochMilli(),
        System.currentTimeMillis(),
        android.text.format.DateUtils.MINUTE_IN_MILLIS,
    ).toString()
    return "$percent · resets ${relative.toString().replaceFirstChar { it.lowercase() }}"
}

@Composable
private fun Avatar(login: String, url: String?) {
    val fallback: @Composable () -> Unit = {
        Box(Modifier.size(48.dp).clip(CircleShape).background(Ent.colors.accent.copy(alpha = 0.2f)), contentAlignment = Alignment.Center) {
            Text(login.take(1).uppercase(), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold, color = Ent.colors.accent)
        }
    }
    if (url.isNullOrEmpty()) {
        fallback()
    } else {
        SubcomposeAsyncImage(
            model = url,
            contentDescription = null,
            contentScale = ContentScale.Crop,
            modifier = Modifier.size(48.dp).clip(CircleShape),
            loading = { fallback() },
            error = { fallback() },
        )
    }
}
