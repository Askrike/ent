package com.askrike.ent.kit

import android.content.Context
import android.content.SharedPreferences
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import kotlinx.serialization.Serializable

@Serializable
data class Credentials(val server: String, val token: String, val login: String)

interface CredentialStore {
    fun load(): Credentials?
    fun save(credentials: Credentials)
    fun clear()
}

class MemoryCredentialStore(private var stored: Credentials? = null) : CredentialStore {
    override fun load() = stored
    override fun save(credentials: Credentials) {
        stored = credentials
    }
    override fun clear() {
        stored = null
    }
}

/** Keeps the API token in EncryptedSharedPreferences, backed by the Android Keystore: the counterpart of the iOS Keychain item. */
class KeystoreCredentialStore(context: Context) : CredentialStore {
    private val prefs: SharedPreferences = run {
        val key = MasterKey.Builder(context).setKeyScheme(MasterKey.KeyScheme.AES256_GCM).build()
        EncryptedSharedPreferences.create(
            context,
            "ent.credentials",
            key,
            EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
            EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
        )
    }

    override fun load(): Credentials? {
        val text = prefs.getString("credentials", null) ?: return null
        return try {
            EntJson.decodeFromString<Credentials>(text)
        } catch (_: Exception) {
            null
        }
    }

    override fun save(credentials: Credentials) {
        if (!prefs.edit().putString("credentials", EntJson.encodeToString(Credentials.serializer(), credentials)).commit()) {
            throw IllegalStateException("Couldn't save your sign-in.")
        }
    }

    override fun clear() {
        prefs.edit().remove("credentials").commit()
    }
}
