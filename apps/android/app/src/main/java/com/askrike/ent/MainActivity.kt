package com.askrike.ent

import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.DisposableEffect
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import com.askrike.ent.kit.AppModel
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.ui.Appearance
import com.askrike.ent.ui.EntTheme
import com.askrike.ent.ui.RootView
import com.askrike.ent.ui.Router

class MainActivity : ComponentActivity() {
    private lateinit var model: AppModel

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val app = application as EntApplication
        val mode = when {
            intent.getBooleanExtra("demo-signed-out", false) -> Launch.Mode.DemoSignedOut
            intent.getBooleanExtra("demo", false) -> Launch.Mode.Demo
            else -> Launch.Mode.Live
        }
        if (BuildConfig.DEBUG && mode == Launch.Mode.Live && app.model == null) adoptTestCredentials()
        model = app.model(mode)
        handle(intent)

        ProcessLifecycleOwner.get().lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) {
                model.account?.activate()
            }

            override fun onStop(owner: LifecycleOwner) {
                val account = model.account ?: return
                account.deactivate()
                Alerts.remember(app, account.sessions)
                Alerts.schedule(app)
            }
        })

        setContent {
            val appearance = app.preferences.appearance
            val dark = when (appearance) {
                Appearance.System -> (resources.configuration.uiMode and android.content.res.Configuration.UI_MODE_NIGHT_MASK) == android.content.res.Configuration.UI_MODE_NIGHT_YES
                Appearance.Light -> false
                Appearance.Dark -> true
            }
            DisposableEffect(dark) {
                val bars = if (dark) SystemBarStyle.dark(Color.TRANSPARENT) else SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT)
                enableEdgeToEdge(statusBarStyle = bars, navigationBarStyle = bars)
                onDispose {}
            }
            EntTheme(appearance) {
                RootView(model, Router.shared)
            }
        }
    }

    /**
     * Debug builds only: `--es server <url> --es token <ent_...>` signs in without the device flow or /me,
     * so a sandbox-scoped token can drive the app in tests. Release builds never read these extras.
     */
    private fun adoptTestCredentials() {
        val server = intent.getStringExtra("server")?.let(com.askrike.ent.kit.ServerURL::normalize) ?: return
        val token = intent.getStringExtra("token")?.takeIf { it.startsWith("ent_") } ?: return
        com.askrike.ent.kit.KeystoreCredentialStore(this).save(com.askrike.ent.kit.Credentials(server, token, "test"))
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        intent ?: return
        val sandboxId = intent.getStringExtra(Alerts.EXTRA_SANDBOX)
        val sessionId = intent.getStringExtra(Alerts.EXTRA_SESSION)
        if (sandboxId != null && sessionId != null) {
            Router.shared.show(SessionKey(sandboxId, sessionId))
            return
        }
        intent.data?.let { Router.shared.open(it) }
    }
}
