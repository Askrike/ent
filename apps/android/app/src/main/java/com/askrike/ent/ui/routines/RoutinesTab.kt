package com.askrike.ent.ui.routines

import androidx.compose.runtime.Composable
import com.askrike.ent.kit.Account
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.Router

@Composable
fun RoutinesTab(account: Account, router: Router) {
    EntScreen(title = "Routines") {}
}

@Composable
fun RoutineDetailScreen(account: Account, routineId: String, nav: Nav) {
    EntScreen(title = "Routine", onBack = nav::pop) {}
}
