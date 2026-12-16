package com.askrike.ent.ui.sandboxes

import androidx.compose.runtime.Composable
import com.askrike.ent.kit.Account
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.Router

@Composable
fun SandboxesTab(account: Account, router: Router) {
    EntScreen(title = "Sandboxes") {}
}

@Composable
fun SandboxDetailScreen(account: Account, sandboxId: String, nav: Nav) {
    EntScreen(title = "Sandbox", onBack = nav::pop) {}
}
