package com.askrike.ent.ui.sessions

import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Archive
import androidx.compose.material.icons.filled.FilterList
import androidx.compose.material.icons.filled.MarkChatUnread
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Unarchive
import androidx.compose.material.icons.filled.WifiOff
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.EditNote
import androidx.compose.material.icons.outlined.Forum
import androidx.compose.material.icons.outlined.OpenInBrowser
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.ClaudeSession
import com.askrike.ent.kit.Connection
import com.askrike.ent.kit.Inbox
import com.askrike.ent.kit.LoadState
import com.askrike.ent.kit.RelativeTime
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.kit.SessionActivity
import com.askrike.ent.kit.ShownError
import com.askrike.ent.kit.activity
import com.askrike.ent.kit.displayTitle
import com.askrike.ent.kit.folderName
import com.askrike.ent.kit.preview
import com.askrike.ent.kit.sortDate
import com.askrike.ent.ui.ActionRunner
import com.askrike.ent.ui.ActionSheet
import com.askrike.ent.ui.AppTab
import com.askrike.ent.ui.BarIcon
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.PlainHeader
import com.askrike.ent.ui.Route
import com.askrike.ent.ui.Router
import com.askrike.ent.ui.SheetAction
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.newsession.NewSessionSheet
import com.askrike.ent.ui.openInBrowser
import com.askrike.ent.ui.rememberActionRunner
import com.askrike.ent.ui.shareText
import java.time.Instant

@Composable
fun SessionsTab(account: Account, router: Router) {
    val query = rememberSaveable { mutableStateOf("") }
    var composing by remember { mutableStateOf(false) }
    var showArchived by rememberSaveable { mutableStateOf(false) }
    var filtering by remember { mutableStateOf(false) }
    val actions = rememberActionRunner()

    // Follow links and notifications to a session, once its sandbox is known.
    LaunchedEffect(router.target, account.sandboxes.size, account.loadState) {
        router.follow(account)
        val target = router.target
        if (account.loadState == LoadState.Loaded && target is Router.Target.Named) {
            router.target = null
            actions.failure = ShownError("That link is for a session in ${target.sandbox}, which isn't one of your sandboxes on this server.")
        }
    }

    val sections = Inbox.sections(account.sessions, query.value, includeArchived = showArchived)
    val staleReason = when (val state = account.loadState) {
        is LoadState.Failed -> state.message
        else -> (account.connection as? Connection.Offline)?.takeIf { account.loadState == LoadState.Loaded }?.reason
    }

    EntScreen(
        title = "Sessions",
        leading = { BarIcon(Icons.Default.FilterList, "Filter") { filtering = true } },
        actions = {
            BarIcon(Icons.Outlined.EditNote, "New Session", enabled = account.sandboxes.isNotEmpty()) { composing = true }
        },
        search = query,
        searchPrompt = "Search sessions",
        onRefresh = { account.reload() },
    ) {
        if (sections.isNotEmpty() && staleReason != null) {
            item(key = "offline") { OfflineBanner(staleReason) }
        }
        for (section in sections) {
            item(key = "header-${section.id}") { PlainHeader(section.title) }
            items(section.sessions, key = { "${it.sandboxId}/${it.id}" }) { session ->
                val children = if (query.value.isEmpty()) Inbox.children(session, account.sessions).size else 0
                SwipeableSessionRow(account, session, children, actions, router)
            }
        }
        if (sections.isEmpty()) {
            item(key = "empty") { EmptySessions(account, query.value, router) }
        }
    }

    if (filtering) {
        ActionSheet(
            actions = listOf(
                SheetAction(if (showArchived) "✓ Show Archived" else "Show Archived", Icons.Outlined.Archive) { showArchived = !showArchived },
            ),
            onDismiss = { filtering = false },
        )
    }
    if (composing) {
        NewSessionSheet(account, onDismiss = { composing = false }) { session ->
            composing = false
            router.push(Route.Session(session.key))
        }
    }
    FailureAlert("Couldn't Do That", actions.failure) { actions.failure = null }
}

@Composable
private fun SwipeableSessionRow(account: Account, session: ClaudeSession, children: Int, actions: ActionRunner, nav: Nav) {
    val context = LocalContext.current
    var menu by remember { mutableStateOf(false) }
    val state = rememberSwipeToDismissBoxState(
        confirmValueChange = { value ->
            if (value == SwipeToDismissBoxValue.EndToStart) {
                if (session.archived) actions.run { account.restore(session) } else actions.run { account.archive(session) }
            }
            false
        },
        positionalThreshold = { it * 0.4f },
    )
    SwipeToDismissBox(
        state = state,
        enableDismissFromStartToEnd = false,
        backgroundContent = {
            val color = if (session.archived) Color(0xFF007AFF) else Color(0xFF5856D6)
            Box(Modifier.fillMaxSize().background(color).padding(horizontal = 24.dp), contentAlignment = Alignment.CenterEnd) {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Icon(if (session.archived) Icons.Default.Unarchive else Icons.Default.Archive, contentDescription = null, tint = Color.White)
                    Text(if (session.archived) "Restore" else "Archive", color = Color.White, style = MaterialTheme.typography.labelMedium)
                }
            }
        },
    ) {
        Column(Modifier.background(Ent.colors.page)) {
            SessionRow(
                session,
                children,
                onClick = { nav.push(Route.Session(session.key)) },
                onLongClick = { menu = true },
            )
            HorizontalDivider(Modifier.padding(start = 46.dp), thickness = 0.5.dp, color = Ent.colors.separator)
        }
    }
    if (menu) {
        val url = account.sessionURL(session)
        ActionSheet(
            title = session.displayTitle,
            actions = buildList {
                add(SheetAction("Share Link", Icons.Outlined.Share) { shareText(context, url, session.displayTitle) })
                add(SheetAction("Open in Browser", Icons.Outlined.OpenInBrowser) { openInBrowser(context, url) })
                if (!session.archived) add(SheetAction("Archive", Icons.Outlined.Archive) { actions.run { account.archive(session) } })
            },
            onDismiss = { menu = false },
        )
    }
}

/** One session in a list: what it's doing, its title, the latest from Claude, and where it runs. */
@Composable
fun SessionRow(
    session: ClaudeSession,
    children: Int,
    modifier: Modifier = Modifier,
    background: Color = Ent.colors.page,
    onLongClick: (() -> Unit)? = null,
    onClick: () -> Unit,
) {
    val activity = session.activity
    val emphasized = session.unread || activity == SessionActivity.NeedsYou
    Row(
        modifier
            .fillMaxWidth()
            .background(background)
            .combinedClickable(onClick = onClick, onLongClick = onLongClick)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.Top,
    ) {
        Box(Modifier.width(18.dp).height(22.dp), contentAlignment = Alignment.Center) {
            ActivityGlyph(activity, session.unread)
        }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    session.displayTitle,
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = if (emphasized) FontWeight.SemiBold else FontWeight.Normal,
                    color = Ent.colors.label,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Spacer(Modifier.width(8.dp))
                val date = session.sortDate.takeIf { it != Instant.MIN }
                Text(RelativeTime.short(date), style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary)
            }
            val preview = session.preview
            if (preview.isNotEmpty()) {
                Text(
                    preview,
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (activity == SessionActivity.NeedsYou) Ent.colors.warning else Ent.colors.secondary,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            val place = buildString {
                append(session.sandboxName)
                if (session.folderName.isNotEmpty()) append(" · ").append(session.folderName)
                if (children > 0) append(" · +").append(children)
            }
            Text(place, style = MaterialTheme.typography.labelMedium, color = Ent.colors.tertiary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
fun ActivityGlyph(activity: SessionActivity, unread: Boolean) {
    when (activity) {
        SessionActivity.NeedsYou -> Icon(Icons.Default.MarkChatUnread, contentDescription = "Needs you", tint = Ent.colors.warning, modifier = Modifier.size(17.dp))
        SessionActivity.Working, SessionActivity.Starting -> WorkingDots()
        else -> Box(
            Modifier
                .padding(top = 0.dp)
                .size(9.dp)
                .background(if (unread) Ent.colors.accent else Color.Transparent, shape = androidx.compose.foundation.shape.CircleShape),
        )
    }
}

/** Three dots that light up in turn, like the iOS ellipsis with a variable-color effect. */
@Composable
private fun WorkingDots() {
    val transition = rememberInfiniteTransition(label = "working")
    val phase by transition.animateFloat(0f, 3f, infiniteRepeatable(tween(1200), RepeatMode.Restart), label = "phase")
    Row(horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.CenterVertically) {
        for (index in 0 until 3) {
            val lit = phase.toInt() == index
            Box(
                Modifier
                    .size(4.dp)
                    .alpha(if (lit) 1f else 0.35f)
                    .background(Ent.colors.accent, androidx.compose.foundation.shape.CircleShape),
            )
        }
    }
}

@Composable
fun OfflineBanner(reason: String) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(Icons.Default.WifiOff, contentDescription = null, tint = Ent.colors.warning, modifier = Modifier.size(20.dp))
        Spacer(Modifier.width(12.dp))
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text("Reconnecting…", style = MaterialTheme.typography.titleSmall, color = Ent.colors.label)
            Text(reason, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary, maxLines = 2)
        }
    }
}

@Composable
private fun EmptySessions(account: Account, query: String, router: Router) {
    if (query.isNotEmpty()) {
        EmptyState(Icons.Default.Search, "No Results for “$query”", "Check the spelling or try a new search.")
        return
    }
    when (val state = account.loadState) {
        LoadState.Idle, LoadState.Loading -> Column(Modifier.fillMaxWidth().padding(top = 80.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            Spinner(28.dp)
            Spacer(Modifier.height(10.dp))
            Text("Loading sessions…", color = Ent.colors.secondary, style = MaterialTheme.typography.bodyMedium)
        }
        is LoadState.Failed -> EmptyState(Icons.Default.WifiOff, "Can't Load Sessions", state.message) {
            SoftButton("Try Again", onClick = { account.refresh() })
        }
        LoadState.Loaded -> {
            val anyRunning = account.sandboxes.any { it.state == SandboxState.Running }
            val message = when {
                anyRunning -> "Start a Claude session in one of your sandboxes."
                account.sandboxes.isEmpty() -> "Claude works in a sandbox, your own computer in the cloud. Make one first."
                else -> "Start a sandbox, then start a Claude session in it."
            }
            EmptyState(Icons.Outlined.Forum, "No Sessions Yet", message) {
                if (!anyRunning) {
                    SoftButton(if (account.sandboxes.isEmpty()) "Make a Sandbox" else "Go to Sandboxes", onClick = { router.show(AppTab.Sandboxes) })
                }
            }
        }
    }
}
