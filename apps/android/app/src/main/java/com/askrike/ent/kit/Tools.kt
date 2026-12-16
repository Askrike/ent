package com.askrike.ent.kit

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonObject

enum class ToolKind {
    Bash, Screenshot, Edit, Write, Read, Search, Todo, Question, Login, Report, Agent, Web, Message, Other;

    companion object {
        fun of(tool: String): ToolKind {
            if (tool.contains("screenshot", ignoreCase = true)) return Screenshot
            if (tool.endsWith("__request_login")) return Login
            if (tool.startsWith("mcp__") && tool.endsWith("__report_run")) return Report
            return when (tool) {
                "Bash", "BashOutput", "KillShell" -> Bash
                "Edit", "MultiEdit", "NotebookEdit" -> Edit
                "Write" -> Write
                "Read" -> Read
                "Grep", "Glob", "LS", "ToolSearch" -> Search
                "TodoWrite" -> Todo
                "AskUserQuestion" -> Question
                "Task", "Agent" -> Agent
                "WebFetch", "WebSearch" -> Web
                "SendMessage" -> Message
                else -> Other
            }
        }
    }
}

object ToolInput {
    private val summaryKeys = listOf("command", "file_path", "path", "notebook_path", "pattern", "url", "query", "description", "prompt", "skill", "subject", "content")
    private val pretty = Json { prettyPrint = true }

    fun obj(input: String): JsonObject? = try {
        Json.parseToJsonElement(input) as? JsonObject
    } catch (_: Exception) {
        null
    }

    private fun JsonElement?.str(): String? = (this as? JsonPrimitive)?.takeIf { it.isString }?.content

    fun string(input: String, key: String): String = obj(input)?.get(key).str() ?: ""

    fun shortenPath(path: String): String {
        if (!path.startsWith("/home/")) return path
        val rest = path.removePrefix("/home/")
        val slash = rest.indexOf('/')
        if (slash < 0) return "~"
        return "~" + rest.substring(slash)
    }

    fun oneLine(value: String, max: Int = 160): String {
        val line = value.split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")
        return if (line.length > max) line.take(max - 1) + "…" else line
    }

    fun summary(input: String): String {
        if (input.isEmpty()) return ""
        val record = obj(input) ?: return oneLine(input)
        for (key in summaryKeys) {
            val value = record[key].str()
            if (value != null && value.isNotBlank()) return oneLine(if (key.endsWith("path")) shortenPath(value) else value)
        }
        for (key in record.keys.sorted()) {
            val value = record[key].str()
            if (value != null && value.isNotBlank()) return oneLine(value)
        }
        return ""
    }

    fun path(input: String): String {
        val record = obj(input) ?: return ""
        for (key in listOf("file_path", "path", "notebook_path")) {
            record[key].str()?.let { return shortenPath(it) }
        }
        return ""
    }

    fun pretty(input: String): String = try {
        val element = Json.parseToJsonElement(input)
        if (element is JsonPrimitive) input else pretty.encodeToString(JsonElement.serializer(), sortKeys(element))
    } catch (_: Exception) {
        input
    }

    private fun sortKeys(element: JsonElement): JsonElement = when (element) {
        is JsonObject -> JsonObject(element.jsonObject.toSortedMap().mapValues { sortKeys(it.value) })
        is kotlinx.serialization.json.JsonArray -> kotlinx.serialization.json.JsonArray(element.map { sortKeys(it) })
        else -> element
    }
}

object ToolLabel {
    fun name(tool: String): String {
        if (!tool.startsWith("mcp__")) return tool.ifEmpty { "Tool" }
        val body = tool.removePrefix("mcp__")
        val separator = body.indexOf("__")
        if (separator < 0) return tool
        var server = body.substring(0, separator)
        var name = body.substring(separator + 2)
        if (server in setOf("ent", "plugin_ent_ent")) server = "ent"
        if (name.startsWith(server + "_")) name = name.drop(server.length + 1)
        return "$server ${name.replace("_", " ")}"
    }

    fun phrase(tool: String, input: String, running: Boolean): String {
        val path = ToolInput.path(input)
        val file = path.split("/").lastOrNull() ?: path
        fun verb(active: String, done: String) = if (running) active else done
        return when (ToolKind.of(tool)) {
            ToolKind.Screenshot -> verb("Taking screenshot", "Took screenshot")
            ToolKind.Bash -> ToolInput.string(input, "description").ifEmpty { verb("Running command", "Ran command") }
            ToolKind.Edit -> "${verb("Editing", "Edited")} ${file.ifEmpty { "file" }}"
            ToolKind.Write -> "${verb("Writing", "Wrote")} ${file.ifEmpty { "file" }}"
            ToolKind.Read -> "${verb("Reading", "Read")} ${file.ifEmpty { "file" }}"
            ToolKind.Search -> "${verb("Searching", "Searched")} ${ToolInput.summary(input)}".trim()
            ToolKind.Todo -> verb("Updating plan", "Updated plan")
            ToolKind.Question -> verb("Waiting for your answer", "Asked a question")
            ToolKind.Login -> {
                val site = ToolInput.string(input, "site").ifEmpty { "a site" }
                verb("Waiting for you to sign in to $site", "Asked you to sign in to $site")
            }
            ToolKind.Report -> verb("Reporting the run", "Reported the run")
            ToolKind.Agent -> ToolInput.string(input, "description").ifEmpty { verb("Running subagent", "Ran subagent") }
            ToolKind.Web -> "${verb("Fetching", "Fetched")} ${ToolInput.summary(input)}".trim()
            ToolKind.Message -> {
                val to = ToolInput.string(input, "to")
                if (to.isEmpty()) verb("Sending a message", "Sent a message") else "${verb("Sending", "Sent")} a message to $to"
            }
            ToolKind.Other -> {
                if (tool.startsWith("mcp__") && tool.endsWith("__connect_app")) {
                    val app = ToolInput.string(input, "app").ifEmpty { "an app" }
                    verb("Waiting for you to connect $app", "Asked you to connect $app")
                } else {
                    "${verb("Running", "Ran")} ${name(tool)}"
                }
            }
        }
    }
}
