package com.askrike.ent.ui.session

import android.graphics.BitmapFactory
import android.util.LruCache
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Send
import androidx.compose.material.icons.outlined.Build
import androidx.compose.material.icons.outlined.Checklist
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.Flag
import androidx.compose.material.icons.outlined.Group
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material.icons.outlined.PostAdd
import androidx.compose.material.icons.outlined.QuestionAnswer
import androidx.compose.material.icons.outlined.Screenshot
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.vector.ImageVector
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.kit.ToolKind
import com.askrike.ent.ui.Ent
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** iOS's system backgrounds, which the session screen uses instead of the grey page: white (black in dark mode) with grey cards. */
object SessionColors {
    val background: Color @Composable get() = if (Ent.colors.dark) Color.Black else Color.White
    val secondary: Color @Composable get() = if (Ent.colors.dark) Color(0xFF1C1C1E) else Color(0xFFF2F2F7)
    val tertiary: Color @Composable get() = if (Ent.colors.dark) Color(0xFF2C2C2E) else Color.White
    val bar: Color @Composable get() = if (Ent.colors.dark) Color(0xF2161618) else Color(0xF2F9F9F9)
}

val ToolKind.icon: ImageVector
    get() = when (this) {
        ToolKind.Bash -> Icons.Outlined.Terminal
        ToolKind.Screenshot -> Icons.Outlined.Screenshot
        ToolKind.Edit -> Icons.Outlined.Edit
        ToolKind.Write -> Icons.Outlined.PostAdd
        ToolKind.Read -> Icons.Outlined.Description
        ToolKind.Search -> Icons.Outlined.Search
        ToolKind.Todo -> Icons.Outlined.Checklist
        ToolKind.Question -> Icons.Outlined.QuestionAnswer
        ToolKind.Login -> Icons.Outlined.Key
        ToolKind.Report -> Icons.Outlined.Flag
        ToolKind.Agent -> Icons.Outlined.Group
        ToolKind.Web -> Icons.Outlined.Language
        ToolKind.Message -> Icons.AutoMirrored.Outlined.Send
        ToolKind.Other -> Icons.Outlined.Build
    }

/** Session images come from the server with the account's token; decoded off the main thread and kept in a small cache. */
object SessionImages {
    private val cache = object : LruCache<String, ImageBitmap>(24 * 1024 * 1024) {
        override fun sizeOf(key: String, value: ImageBitmap) = value.width * value.height * 4
    }

    fun cached(key: SessionKey, ref: String): ImageBitmap? = cache.get("${key.sandboxId}/${key.sessionId}/$ref")

    suspend fun load(account: Account, key: SessionKey, ref: String): ImageBitmap? {
        val id = "${key.sandboxId}/${key.sessionId}/$ref"
        cache.get(id)?.let { return it }
        val bytes = account.client.image(key, ref)
        val bitmap = withContext(Dispatchers.Default) { BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() } ?: return null
        cache.put(id, bitmap)
        return bitmap
    }
}
