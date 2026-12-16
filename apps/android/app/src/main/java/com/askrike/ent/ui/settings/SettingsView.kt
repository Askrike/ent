package com.askrike.ent.ui.settings

import androidx.compose.runtime.Composable
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.AppModel
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.Router

@Composable
fun SettingsView(app: AppModel, account: Account, router: Router) {
    EntScreen(title = "Settings") {}
}
