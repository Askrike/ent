package com.askrike.ent

import android.app.Application
import android.content.Context
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.askrike.ent.kit.AppModel
import com.askrike.ent.kit.DemoTransport
import com.askrike.ent.kit.DiskCache
import com.askrike.ent.kit.KeystoreCredentialStore
import com.askrike.ent.kit.MemoryCredentialStore
import com.askrike.ent.kit.OkHttpTransport
import com.askrike.ent.ui.Appearance
import java.io.File
import java.util.UUID

class EntApplication : Application() {
    lateinit var preferences: Preferences
        private set

    /** The app's model, made when the first activity starts so demo mode can be chosen from its launch extras. */
    var model: AppModel? = null
        private set

    override fun onCreate() {
        super.onCreate()
        instance = this
        preferences = Preferences(this)
        Alerts.createChannel(this)
    }

    fun model(demo: Launch.Mode): AppModel {
        model?.let { return it }
        val created = Launch.makeModel(this, demo)
        model = created
        return created
    }

    companion object {
        lateinit var instance: EntApplication
            private set
    }
}

/** Settings kept on this phone (not the server's): appearance and alerts, like the iOS app's @AppStorage. */
class Preferences(context: Context) {
    private val prefs = context.getSharedPreferences("ent", Context.MODE_PRIVATE)

    private var appearanceState by mutableStateOf(Appearance.entries.firstOrNull { it.name == prefs.getString("appearance", null) } ?: Appearance.System)
    var appearance: Appearance
        get() = appearanceState
        set(value) {
            appearanceState = value
            prefs.edit().putString("appearance", value.name).apply()
        }

    private var alertsState by mutableStateOf(prefs.getBoolean("alerts.enabled", false))
    var alertsEnabled: Boolean
        get() = alertsState
        set(value) {
            alertsState = value
            prefs.edit().putBoolean("alerts.enabled", value).apply()
        }

    var alertWatch: String?
        get() = prefs.getString("alerts.watch", null)
        set(value) {
            prefs.edit().putString("alerts.watch", value).apply()
        }
}

object Launch {
    enum class Mode { Live, Demo, DemoSignedOut }

    var mode: Mode = Mode.Live
        private set

    val isDemo: Boolean get() = mode != Mode.Live

    val deviceName: String
        get() = "ent for Android" + (Build.MODEL?.let { " ($it)" } ?: "")

    fun makeModel(app: Application, mode: Mode): AppModel {
        this.mode = mode
        return when (mode) {
            Mode.DemoSignedOut -> AppModel(MemoryCredentialStore(), DemoTransport(), deviceName) { demoCache(app) }
            Mode.Demo -> AppModel(MemoryCredentialStore(DemoTransport.credentials), DemoTransport(), deviceName) { demoCache(app) }
            Mode.Live -> AppModel(KeystoreCredentialStore(app), OkHttpTransport(), deviceName) { DiskCache.standard(app.cacheDir, it) }
        }
    }

    private fun demoCache(app: Application) = DiskCache(File(app.cacheDir, "ent-demo-${UUID.randomUUID()}"))
}
