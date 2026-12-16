package com.askrike.ent.ui.session

import androidx.compose.runtime.Composable
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.Nav

@Composable
fun SessionScreen(account: Account, key: SessionKey, nav: Nav) {
    EntScreen(title = "Session", largeTitle = false, onBack = nav::pop) {}
}
