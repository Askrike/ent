package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Instant
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.util.Locale

/** Photos attached to the next message: each is uploaded to the sandbox at once and its path added to the message. */
class AttachmentTray(private val client: APIClient, private val sandboxId: String) {
    sealed interface State {
        data object Uploading : State
        data class Ready(val path: String) : State
        data class Failed(val message: String) : State
    }

    data class Item(val id: Int, val name: String, val state: State)

    var items by mutableStateOf<List<Item>>(emptyList())
        private set
    private var nextId = 0
    private val payloads = mutableMapOf<Int, Pair<ByteArray, String>>()

    val isFull: Boolean get() = items.size >= LIMIT
    val isUploading: Boolean get() = items.any { it.state == State.Uploading }
    val paths: List<String> get() = items.mapNotNull { (it.state as? State.Ready)?.path }

    suspend fun add(name: String, data: ByteArray, contentType: String) {
        if (isFull) return
        nextId += 1
        val id = nextId
        items = items + Item(id, name, State.Uploading)
        payloads[id] = data to contentType
        upload(id)
    }

    suspend fun retry(id: Int) {
        val item = items.firstOrNull { it.id == id } ?: return
        if (item.state !is State.Failed) return
        set(id, State.Uploading)
        upload(id)
    }

    fun remove(id: Int) {
        items = items.filter { it.id != id }
        payloads.remove(id)
    }

    fun clear() {
        items = emptyList()
        payloads.clear()
    }

    fun message(text: String): String = message(text, paths)

    private fun set(id: Int, state: State) {
        items = items.map { if (it.id == id) it.copy(state = state) else it }
    }

    private suspend fun upload(id: Int) {
        val (data, contentType) = payloads[id] ?: return
        val name = items.firstOrNull { it.id == id }?.name ?: return
        val state = try {
            State.Ready(client.upload(sandboxId, name, data, contentType))
        } catch (error: kotlinx.coroutines.CancellationException) {
            throw error
        } catch (error: Exception) {
            State.Failed(Account.describe(error))
        }
        if (items.none { it.id == id }) return
        set(id, state)
        if (state is State.Ready) payloads.remove(id)
    }

    companion object {
        const val LIMIT = 6

        fun message(text: String, paths: List<String>): String =
            listOf(text.trim(), paths.joinToString("\n")).filter { it.isNotEmpty() }.joinToString("\n\n")

        fun photoName(index: Int, now: Instant = Instant.now()): String {
            val stamp = DateTimeFormatter.ofPattern("yyyyMMdd-HHmmss", Locale.US).withZone(ZoneOffset.UTC).format(now)
            return "photo-$stamp${if (index > 0) "-${index + 1}" else ""}.jpg"
        }
    }
}
