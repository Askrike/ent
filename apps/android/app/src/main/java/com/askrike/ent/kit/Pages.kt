package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonEncoder

// Pages that server extensions add to the app (such as Billing in Settings), drawn natively from their sections.

@Serializable
enum class PageTone {
    @SerialName("") None,
    @SerialName("info") Info,
    @SerialName("success") Success,
    @SerialName("warning") Warning,
    @SerialName("error") Error,
}

/** Decodes a list, dropping elements that don't decode instead of failing the whole page. */
class LossyListSerializer<T>(private val element: KSerializer<T>) : KSerializer<List<T>> {
    private val delegate = ListSerializer(element)
    override val descriptor = delegate.descriptor

    override fun deserialize(decoder: kotlinx.serialization.encoding.Decoder): List<T> {
        val json = decoder as? JsonDecoder ?: return delegate.deserialize(decoder)
        val array = json.decodeJsonElement() as? JsonArray ?: return emptyList()
        return array.mapNotNull { item ->
            try {
                json.json.decodeFromJsonElement(element, item)
            } catch (_: Exception) {
                null
            }
        }
    }

    override fun serialize(encoder: kotlinx.serialization.encoding.Encoder, value: List<T>) {
        if (encoder is JsonEncoder) {
            encoder.encodeJsonElement(JsonArray(value.map { encoder.json.encodeToJsonElement(element, it) as JsonElement }))
        } else {
            delegate.serialize(encoder, value)
        }
    }
}

val PageRef.isSettings: Boolean get() = place == PageRef.SETTINGS && extensionName.isNotEmpty() && page.isNotEmpty()
val PageRef.displayTitle: String get() = title.ifEmpty { page }

object PageLink {
    fun url(href: String): String? {
        if (href.isEmpty()) return null
        return try {
            val uri = java.net.URI(href)
            if ((uri.scheme == "https" || uri.scheme == "http") && uri.host != null) href else null
        } catch (_: Exception) {
            null
        }
    }
}

@Serializable
data class PageStat(
    val label: String = "",
    val value: String = "",
    val note: String = "",
    val tone: PageTone = PageTone.None,
)

@Serializable
data class PageColumn(val label: String = "", val numeric: Boolean = false)

@Serializable
data class PageTableRow(
    val cells: List<String> = emptyList(),
    val href: String = "",
    val strong: Boolean = false,
) {
    val url: String? get() = PageLink.url(href)
}

@Serializable
data class PageTable(
    @Serializable(with = LossyListSerializer::class) val columns: List<PageColumn> = emptyList(),
    @Serializable(with = LossyListSerializer::class) val rows: List<PageTableRow> = emptyList(),
    val empty: String = "",
) {
    data class Cell(val label: String, val value: String)

    fun title(row: PageTableRow): String = row.cells.firstOrNull() ?: ""
    fun details(row: PageTableRow): List<Cell> = cells(row, numeric = false)
    fun figures(row: PageTableRow): List<Cell> = cells(row, numeric = true)

    private fun cells(row: PageTableRow, numeric: Boolean): List<Cell> =
        row.cells.mapIndexedNotNull { index, value ->
            if (index == 0 || value.isEmpty()) return@mapIndexedNotNull null
            val column = columns.getOrNull(index) ?: PageColumn("")
            if (column.numeric != numeric) null else Cell(column.label, value)
        }
}

@Serializable
data class PageAction(
    val id: String,
    val label: String = "",
    val primary: Boolean = false,
    val danger: Boolean = false,
    val disabled: Boolean = false,
    val confirm: String = "",
    val values: Map<String, String> = emptyMap(),
) {
    val title: String get() = label.ifEmpty { id }
}

@Serializable
data class PageChoice(
    val title: String = "",
    val detail: String = "",
    val points: List<String> = emptyList(),
    val current: Boolean = false,
    val action: PageAction? = null,
)

@Serializable
enum class PageFieldKind {
    @SerialName("text") Text,
    @SerialName("email") Email,
    @SerialName("number") Number,
}

@Serializable
data class PageField(
    val name: String,
    val label: String = "",
    val kind: PageFieldKind = PageFieldKind.Text,
    val value: String = "",
    val placeholder: String = "",
    val required: Boolean = false,
) {
    val title: String get() = label.ifEmpty { name }

    fun problem(raw: String): String? {
        val value = raw.trim()
        val name = label.trim().ifEmpty { "This field" }
        if (value.isEmpty()) return if (required) "$name is required." else null
        return when (kind) {
            PageFieldKind.Email -> {
                val ok = value.contains("@") && !value.startsWith("@") && !value.endsWith("@") && value.none { it.isWhitespace() }
                if (ok) null else "$name needs an email address."
            }
            PageFieldKind.Number -> {
                val number = value.toDoubleOrNull()
                if (number == null || !number.isFinite()) "$name needs a number." else null
            }
            PageFieldKind.Text -> null
        }
    }
}

@Serializable
data class PageSection(
    val title: String = "",
    val note: String = "",
    val tone: PageTone = PageTone.None,
    val text: String = "",
    @Serializable(with = LossyListSerializer::class) val stats: List<PageStat> = emptyList(),
    val table: PageTable? = null,
    @Serializable(with = LossyListSerializer::class) val choices: List<PageChoice> = emptyList(),
    @Serializable(with = LossyListSerializer::class) val fields: List<PageField> = emptyList(),
    @Serializable(with = LossyListSerializer::class) val actions: List<PageAction> = emptyList(),
    val footnote: String = "",
)

@Serializable
data class Page(
    @SerialName("extension") val extensionName: String = "",
    @SerialName("id") val page: String = "",
    val title: String = "",
    @Serializable(with = LossyListSerializer::class) val sections: List<PageSection> = emptyList(),
)

@Serializable
data class PageActionResult(
    val message: String = "",
    val tone: PageTone = PageTone.None,
    val open: String = "",
) {
    val openURL: String? get() = PageLink.url(open)
}

@Serializable
private data class PageActionBody(val values: Map<String, String>)

private fun pagePath(ref: PageRef) = "/api/v1/pages/${APIClient.segment(ref.extensionName)}/${APIClient.segment(ref.page)}"

suspend fun APIClient.page(ref: PageRef): Page = get(pagePath(ref))

suspend fun APIClient.runPageAction(ref: PageRef, action: String, values: Map<String, String>): PageActionResult {
    val data = call("POST", pagePath(ref) + "/actions/${APIClient.segment(action)}", body = APIClient.body(PageActionBody(values)))
    val text = data.toString(Charsets.UTF_8).trim()
    if (text.isEmpty()) return PageActionResult()
    return EntJson.decodeFromString(PageActionResult.serializer(), text)
}

data class PageNotice(val message: String, val tone: PageTone = PageTone.None)

/** One extension page: loads it, keeps typed field values across reloads, and runs its actions. */
class PageModel(val account: Account, val ref: PageRef) {
    var page by mutableStateOf<Page?>(null); private set
    var loading by mutableStateOf(false); private set
    var loadError by mutableStateOf<ShownError?>(null); private set
    var running by mutableStateOf<String?>(null); private set
    var notice by mutableStateOf<PageNotice?>(null); private set
    var failure by mutableStateOf<ShownError?>(null)
    var waitingForReturn by mutableStateOf(false); private set
    private val values = mutableStateMapOf<String, String>()
    private var edited = setOf<String>()

    val title: String get() = page?.title?.takeIf { it.isNotEmpty() } ?: ref.displayTitle

    suspend fun load() {
        loading = true
        try {
            val fresh = account.client.page(ref)
            apply(fresh)
            loadError = null
        } catch (error: CancellationException) {
            throw error
        } catch (error: Throwable) {
            if (page == null) loadError = ShownError(error) else failure = ShownError(error)
        } finally {
            loading = false
        }
    }

    private fun apply(fresh: Page) {
        val next = mutableMapOf<String, String>()
        val kept = mutableSetOf<String>()
        fresh.sections.forEachIndexed { index, section ->
            for (field in section.fields) {
                val key = key(index, field.name)
                val typed = values[key]
                if (key in edited && typed != null) {
                    next[key] = typed
                    kept.add(key)
                } else {
                    next[key] = field.value
                }
            }
        }
        values.clear()
        values.putAll(next)
        edited = kept
        page = fresh
    }

    private fun key(section: Int, name: String) = "$section\u001F$name"

    fun value(section: Int, field: String): String = values[key(section, field)] ?: ""

    fun setValue(value: String, section: Int, field: String) {
        val key = key(section, field)
        values[key] = value
        edited = edited + key
    }

    fun values(action: PageAction, section: Int): Map<String, String> {
        val out = mutableMapOf<String, String>()
        page?.sections?.getOrNull(section)?.fields?.forEach { out[it.name] = value(section, it.name).trim() }
        out.putAll(action.values)
        return out
    }

    fun problem(section: Int): String? {
        val fields = page?.sections?.getOrNull(section)?.fields ?: return null
        for (field in fields) field.problem(value(section, field.name))?.let { return it }
        return null
    }

    /** Runs an action; returns a link to open when the action hands off to a page in the browser (such as checkout). */
    suspend fun run(action: PageAction, section: Int): String? {
        if (running != null || action.disabled) return null
        problem(section)?.let {
            notice = PageNotice(it, PageTone.Error)
            return null
        }
        running = action.id
        notice = null
        try {
            val result = account.client.runPageAction(ref, action.id, values(action, section))
            if (result.message.isNotEmpty()) notice = PageNotice(result.message, result.tone)
            val url = result.openURL
            if (url != null) {
                waitingForReturn = true
                return url
            }
            val prefix = "$section\u001F"
            edited = edited.filterNot { it.startsWith(prefix) }.toSet()
            running = null
            load()
            return null
        } catch (error: CancellationException) {
            throw error
        } catch (error: Throwable) {
            failure = ShownError(error)
            return null
        } finally {
            running = null
        }
    }

    suspend fun returned() {
        if (!waitingForReturn) return
        waitingForReturn = false
        load()
    }

    fun dismissNotice() {
        notice = null
    }
}
