package com.askrike.ent.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Forum
import androidx.compose.material.icons.filled.Inventory2
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Update
import androidx.compose.material.icons.outlined.Forum
import androidx.compose.material.icons.outlined.Inventory2
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.Update
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.AppModel
import com.askrike.ent.ui.routines.RoutineDetailScreen
import com.askrike.ent.ui.routines.RoutinesTab
import com.askrike.ent.ui.sandboxes.SandboxDetailScreen
import com.askrike.ent.ui.sandboxes.SandboxesTab
import com.askrike.ent.ui.session.SessionScreen
import com.askrike.ent.ui.sessions.SessionsTab
import com.askrike.ent.ui.settings.SettingsView
import com.askrike.ent.ui.signin.SignInView

@Composable
fun RootView(app: AppModel, router: Router) {
    val account = app.account
    val signIn = app.signIn
    Box(Modifier.fillMaxSize().background(Ent.colors.page)) {
        Crossfade(targetState = account ?: signIn, animationSpec = tween(250), label = "root") { state ->
            when (state) {
                is Account -> key(state) { MainView(app, state, router) }
                is com.askrike.ent.kit.SignInModel -> SignInView(state, app.notice, onDismissNotice = app::dismissNotice)
                else -> {}
            }
        }
    }
}

@Composable
fun MainView(app: AppModel, account: Account, router: Router) {
    LaunchedEffect(account) {
        account.restoreCache()
        account.activate()
    }
    val holder = rememberSaveableStateHolder()
    Column(Modifier.fillMaxSize()) {
        Box(Modifier.weight(1f).fillMaxWidth()) {
            val tab = router.tab
            holder.SaveableStateProvider(tab.name) {
                TabStack(app, account, router, tab)
            }
        }
        // The keyboard covers the tab bar, as on iOS, so the composer sits right on top of the keyboard.
        if (!WindowInsets.isImeVisible) TabBar(router, account.sessionsNeedingYou)
    }
}

/** One tab's root screen with its pushed screens on top, sliding in from the right as on iOS. Back pops. */
@Composable
private fun TabStack(app: AppModel, account: Account, router: Router, tab: AppTab) {
    val stack = router.stack(tab)
    BackHandler(enabled = stack.isNotEmpty()) { router.pop() }
    val top = stack.lastOrNull()
    val depth = stack.size
    val holder = rememberSaveableStateHolder()
    AnimatedContent(
        targetState = top to depth,
        transitionSpec = {
            val forward = targetState.second >= initialState.second
            if (forward) {
                slideInHorizontally(tween(300)) { it } togetherWith slideOutHorizontally(tween(300)) { -it / 3 } + fadeOut(tween(300))
            } else {
                slideInHorizontally(tween(300)) { -it / 3 } + fadeIn(tween(300)) togetherWith slideOutHorizontally(tween(300)) { it }
            }
        },
        contentKey = { it.first?.id ?: "root" },
        label = "stack",
    ) { (route, _) ->
        holder.SaveableStateProvider(route?.id ?: "root") {
            Box(Modifier.fillMaxSize().background(Ent.colors.page)) {
                if (route == null) {
                    when (tab) {
                        AppTab.Sessions -> SessionsTab(account, router)
                        AppTab.Sandboxes -> SandboxesTab(account, router)
                        AppTab.Routines -> RoutinesTab(account, router)
                        AppTab.Settings -> SettingsView(app, account, router)
                    }
                } else {
                    RouteView(account, route, router)
                }
            }
        }
    }
}

@Composable
fun RouteView(account: Account, route: Route, nav: Nav) {
    when (route) {
        is Route.Session -> key(route.key) { SessionScreen(account, route.key, nav) }
        is Route.Sandbox -> key(route.sandboxId) { SandboxDetailScreen(account, route.sandboxId, nav) }
        is Route.Routine -> key(route.routineId) { RoutineDetailScreen(account, route.routineId, nav) }
        is Route.Screen -> route.content(nav)
    }
}

private data class TabItem(val tab: AppTab, val icon: ImageVector, val selected: ImageVector)

private val tabs = listOf(
    TabItem(AppTab.Sessions, Icons.Outlined.Forum, Icons.Filled.Forum),
    TabItem(AppTab.Sandboxes, Icons.Outlined.Inventory2, Icons.Filled.Inventory2),
    TabItem(AppTab.Routines, Icons.Outlined.Update, Icons.Filled.Update),
    TabItem(AppTab.Settings, Icons.Outlined.Settings, Icons.Filled.Settings),
)

/** The iOS tab bar: icon over a small label, the selected tab in the accent color, a red badge for sessions that need you. */
@Composable
private fun TabBar(router: Router, badge: Int) {
    Column(Modifier.fillMaxWidth().background(Ent.colors.card.copy(alpha = 0.97f))) {
        HorizontalDivider(thickness = 0.5.dp, color = Ent.colors.separator)
        Row(Modifier.fillMaxWidth().navigationBarsPadding().height(54.dp), verticalAlignment = Alignment.CenterVertically) {
            for (item in tabs) {
                val selected = router.tab == item.tab
                val color = if (selected) Ent.colors.accent else Ent.colors.neutral
                Column(
                    Modifier
                        .weight(1f)
                        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null) { router.show(item.tab) }
                        .padding(top = 6.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Box {
                        Icon(if (selected) item.selected else item.icon, contentDescription = null, tint = color, modifier = Modifier.size(26.dp))
                        if (item.tab == AppTab.Sessions && badge > 0) {
                            Box(
                                Modifier
                                    .align(Alignment.TopEnd)
                                    .offset(x = 10.dp, y = (-4).dp)
                                    .widthIn(min = 18.dp)
                                    .height(18.dp)
                                    .clip(CircleShape)
                                    .background(Ent.colors.danger)
                                    .padding(horizontal = 5.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(if (badge > 99) "99+" else badge.toString(), color = androidx.compose.ui.graphics.Color.White, fontSize = 12.sp, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    }
                    Spacer(Modifier.height(2.dp))
                    Text(item.tab.title, color = color, fontSize = 10.sp, fontWeight = FontWeight.Medium)
                }
            }
        }
    }
}
