package com.askrike.ent.kit

import java.io.ByteArrayOutputStream

data class SSEMessage(val event: String = "message", val data: String, val id: String = "")

/** Incremental server-sent events parser, fed raw bytes as they arrive. */
class SSEParser {
    private val buffer = ByteArrayOutputStream()
    private var event = ""
    private val data = mutableListOf<String>()
    private var id = ""
    private var sawCarriageReturn = false

    fun feed(chunk: ByteArray): List<SSEMessage> {
        val messages = mutableListOf<SSEMessage>()
        for (byte in chunk) {
            if (sawCarriageReturn) {
                sawCarriageReturn = false
                if (byte == 0x0A.toByte()) continue
            }
            if (byte == 0x0A.toByte() || byte == 0x0D.toByte()) {
                sawCarriageReturn = byte == 0x0D.toByte()
                takeLine()?.let { messages.add(it) }
            } else {
                buffer.write(byte.toInt())
            }
        }
        return messages
    }

    private fun takeLine(): SSEMessage? {
        val line = buffer.toString(Charsets.UTF_8.name())
        buffer.reset()
        if (line.isEmpty()) return dispatch()
        if (line.startsWith(":")) return null
        val colon = line.indexOf(':')
        val field: String
        var value: String
        if (colon >= 0) {
            field = line.substring(0, colon)
            value = line.substring(colon + 1)
            if (value.startsWith(" ")) value = value.substring(1)
        } else {
            field = line
            value = ""
        }
        when (field) {
            "event" -> event = value
            "data" -> data.add(value)
            "id" -> id = value
        }
        return null
    }

    private fun dispatch(): SSEMessage? {
        val message = if (data.isEmpty()) null else SSEMessage(event.ifEmpty { "message" }, data.joinToString("\n"), id)
        event = ""
        data.clear()
        return message
    }
}
