package com.askrike.ent.ui.signin

import androidx.compose.runtime.Composable
import com.askrike.ent.kit.SignInModel
import com.askrike.ent.ui.EntScreen

@Composable
fun SignInView(model: SignInModel, notice: String?, onDismissNotice: () -> Unit) {
    EntScreen(title = "ent") {}
}
