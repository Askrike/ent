package com.askrike.ent.ui

import android.net.Uri
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateList
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.SessionKey

/** A screen pushed onto a tab's stack, like a SwiftUI navigation destination. */
sealed interface Route {
    val id: String

    data class Session(val key: SessionKey) : Route {
        override val id get() = "session/${key.sandboxId}/${key.sessionId}"
    }

    data class Sandbox(val sandboxId: String) : Route {
        override val id get() = "sandbox/$sandboxId"
    }

    data class Routine(val routineId: String) : Route {
        override val id get() = "routine/$routineId"
    }

    /** Any other pushed screen (the iOS app's inline NavigationLinks): a stable id and what it draws. */
    class Screen(override val id: String, val content: @Composable (Nav) -> Unit) : Route
}

enum class AppTab(val title: String) { Sessions("Sessions"), Sandboxes("Sandboxes"), Routines("Routines"), Settings("Settings") }

/** What a screen uses to move around: push, pop, switch tabs. */
interface Nav {
    fun push(route: Route)
    fun pop()
    fun popToRoot()
    fun show(tab: AppTab)
    fun show(key: SessionKey)
}

/** Which tab is showing and each tab's own stack of screens, so switching tabs keeps your place as on iOS. */
class Router : Nav {
    sealed interface Target {
        data class Session(val key: SessionKey) : Target
        data class Named(val sandbox: String, val session: String) : Target
    }

    var tab by mutableStateOf(AppTab.Sessions)
    var target by mutableStateOf<Target?>(null)
    private val stacks: Map<AppTab, SnapshotStateList<Route>> = AppTab.entries.associateWith { mutableStateListOf() }

    fun stack(tab: AppTab): SnapshotStateList<Route> = stacks.getValue(tab)
    val current: SnapshotStateList<Route> get() = stack(tab)

    override fun push(route: Route) {
        val stack = current
        if (stack.lastOrNull()?.id == route.id) return
        stack.add(route)
    }

    override fun pop() {
        val stack = current
        if (stack.isNotEmpty()) stack.removeAt(stack.lastIndex)
    }

    override fun popToRoot() = current.clear()

    override fun show(tab: AppTab) {
        if (this.tab == tab) stack(tab).clear() else this.tab = tab
    }

    override fun show(key: SessionKey) {
        tab = AppTab.Sessions
        target = Target.Session(key)
    }

    fun open(uri: Uri) {
        val link = SessionLink.parse(uri) ?: return
        tab = AppTab.Sessions
        target = Target.Named(link.first, link.second)
    }

    fun resolve(account: Account): SessionKey? = when (val t = target) {
        is Target.Session -> t.key
        is Target.Named -> account.sandboxNamed(t.sandbox)?.id?.let { SessionKey(it, t.session) }
        null -> null
    }

    /** Follows a pending link once the session's sandbox is known: the stack becomes just that session. */
    fun follow(account: Account) {
        val key = resolve(account) ?: return
        target = null
        val stack = stack(AppTab.Sessions)
        val route = Route.Session(key)
        if (stack.lastOrNull()?.id != route.id) {
            stack.clear()
            stack.add(route)
        }
    }

    companion object {
        val shared = Router()
    }
}

object SessionLink {
    /** Reads dashboard links (https://host/sandboxes/<name>/sessions/<id>) and ent://sandboxes/<name>/sessions/<id>. */
    fun parse(uri: Uri): Pair<String, String>? {
        val parts = uri.pathSegments.toMutableList()
        if (uri.scheme == "ent") uri.host?.let { parts.add(0, it) }
        val index = parts.indexOf("sandboxes")
        if (index < 0 || parts.size <= index + 3 || parts[index + 2] != "sessions") return null
        return parts[index + 1] to parts[index + 3]
    }
}
