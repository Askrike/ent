package com.askrike.ent.kit

import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import java.io.File
import java.time.Instant

@Serializable
data class CachedState(
    val sandboxes: List<Sandbox>,
    val sessions: List<ClaudeSession>,
    val user: User? = null,
    val savedAt: Date = Instant.now(),
)

/** The last session list and transcripts on disk, so the app opens instantly before the network answers. */
class DiskCache(val directory: File) {
    private val stateFile get() = File(directory, "state.json")

    private fun transcriptFile(key: SessionKey): File {
        val safe = (key.sandboxId + "_" + key.sessionId).filter { it.isLetterOrDigit() || it == '-' || it == '_' }
        return File(File(directory, "transcripts"), "$safe.json")
    }

    fun loadState(): CachedState? = try {
        EntJson.decodeFromString<CachedState>(stateFile.readText())
    } catch (_: Exception) {
        null
    }

    fun saveState(state: CachedState) = write(stateFile, EntJson.encodeToString(CachedState.serializer(), state))

    fun loadTranscript(key: SessionKey): List<SessionEvent>? = try {
        EntJson.decodeFromString(ListSerializer(SessionEvent.serializer()), transcriptFile(key).readText())
    } catch (_: Exception) {
        null
    }

    fun saveTranscript(key: SessionKey, events: List<SessionEvent>) =
        write(transcriptFile(key), EntJson.encodeToString(ListSerializer(SessionEvent.serializer()), events.takeLast(TRANSCRIPT_TAIL)))

    fun pruneTranscripts(keeping: Set<SessionKey>, limit: Int = 40) {
        val files = File(directory, "transcripts").listFiles() ?: return
        val keep = keeping.map { transcriptFile(it).name }.toSet()
        files.sortedByDescending { it.lastModified() }.forEachIndexed { index, file ->
            if (index >= limit || file.name !in keep) file.delete()
        }
    }

    fun clear() {
        directory.deleteRecursively()
    }

    private fun write(file: File, text: String) {
        try {
            file.parentFile?.mkdirs()
            val temp = File(file.parentFile, file.name + ".tmp")
            temp.writeText(text)
            temp.renameTo(file)
        } catch (_: Exception) {
        }
    }

    companion object {
        const val TRANSCRIPT_TAIL = 400

        fun standard(cacheDir: File, server: String): DiskCache {
            val name = ServerURL.host(server).ifEmpty { "server" }.replace(":", "_")
            return DiskCache(File(File(cacheDir, "ent"), name))
        }
    }
}
