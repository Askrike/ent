package com.askrike.ent.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.OpenInBrowser
import androidx.compose.material.icons.filled.WifiOff
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.PageAction
import com.askrike.ent.kit.PageChoice
import com.askrike.ent.kit.PageField
import com.askrike.ent.kit.PageFieldKind
import com.askrike.ent.kit.PageModel
import com.askrike.ent.kit.PageRef
import com.askrike.ent.kit.PageSection
import com.askrike.ent.kit.PageStat
import com.askrike.ent.kit.PageTable
import com.askrike.ent.kit.PageTone
import com.askrike.ent.ui.BarIcon
import com.askrike.ent.ui.ConfirmDialog
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntScreen
import com.askrike.ent.ui.EmptyState
import com.askrike.ent.ui.EntTextField
import com.askrike.ent.ui.FailureAlert
import com.askrike.ent.ui.GroupedSection
import com.askrike.ent.ui.InkButton
import com.askrike.ent.ui.Nav
import com.askrike.ent.ui.RowDivider
import com.askrike.ent.ui.SoftButton
import com.askrike.ent.ui.Spinner
import com.askrike.ent.ui.openInBrowser
import kotlinx.coroutines.launch

@Composable
private fun PageTone.color(): Color? = when (this) {
    PageTone.None -> null
    PageTone.Info -> Ent.colors.accent
    PageTone.Success -> Ent.colors.success
    PageTone.Warning -> Ent.colors.warning
    PageTone.Error -> Ent.colors.danger
}

private data class PendingAction(val action: PageAction, val section: Int)

/** A page a server extension adds to Settings (such as Billing), drawn natively from its sections. */
@Composable
fun ExtensionPageScreen(account: Account, ref: PageRef, nav: Nav) {
    val model = remember(ref.id) { PageModel(account, ref) }
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var confirming by remember { mutableStateOf<PendingAction?>(null) }

    LaunchedEffect(model) { if (model.page == null) model.load() }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { scope.launch { model.returned() } }

    fun perform(action: PageAction, section: Int) {
        scope.launch {
            model.run(action, section)?.let { openInBrowser(context, it) }
        }
    }

    fun tap(action: PageAction, section: Int) {
        if (action.confirm.isEmpty()) perform(action, section) else confirming = PendingAction(action, section)
    }

    val page = model.page
    EntScreen(
        title = model.title,
        onBack = nav::pop,
        backLabel = "Settings",
        onRefresh = if (page != null) ({ model.load() }) else null,
        actions = {
            if (ref.path.isNotEmpty()) {
                BarIcon(Icons.Default.OpenInBrowser, "Open in Browser") { openInBrowser(context, account.client.dashboardURL(ref.path)) }
            }
        },
    ) {
        when {
            page != null -> {
                model.notice?.let { notice ->
                    item(key = "notice") {
                        GroupedSection {
                            ToneBackground(notice.tone) {
                                Text(notice.message, color = notice.tone.color() ?: Ent.colors.label, modifier = Modifier.padding(16.dp, 12.dp))
                            }
                        }
                    }
                }
                page.sections.forEachIndexed { index, section ->
                    item(key = "section-$index") {
                        PageSectionView(model, section, index, ::tap)
                    }
                }
                if (page.sections.isEmpty()) {
                    item {
                        GroupedSection {
                            Text("Nothing here yet.", color = Ent.colors.secondary, modifier = Modifier.padding(16.dp, 12.dp))
                        }
                    }
                }
            }
            model.loadError != null -> {
                val problem = model.loadError!!
                item {
                    EmptyState(Icons.Default.WifiOff, "Couldn't Load ${model.title}", problem.message) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            SoftButton("Try Again", { scope.launch { model.load() } })
                            val link = problem.link
                            val url = link?.url
                            if (url != null) {
                                Text(link.title, color = Ent.colors.accent, fontWeight = FontWeight.SemiBold, modifier = Modifier.clickable { openInBrowser(context, url) })
                            }
                        }
                    }
                }
            }
            else -> item {
                Box(Modifier.fillMaxWidth().padding(64.dp), contentAlignment = Alignment.Center) { Spinner(28.dp) }
            }
        }
    }

    confirming?.let { pending ->
        ConfirmDialog(
            title = pending.action.confirm,
            confirm = pending.action.title,
            destructive = pending.action.danger,
            onConfirm = { perform(pending.action, pending.section) },
            onDismiss = { confirming = null },
        )
    }
    FailureAlert("Couldn't Do That", model.failure) { model.failure = null }
}

@Composable
private fun ToneBackground(tone: PageTone, content: @Composable ColumnScope.() -> Unit) {
    val color = tone.color()
    Column(Modifier.fillMaxWidth().background(color?.copy(alpha = 0.12f) ?: Color.Transparent), content = content)
}

@Composable
private fun PageSectionView(model: PageModel, section: PageSection, index: Int, tap: (PageAction, Int) -> Unit) {
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 18.dp)) {
        if (section.title.isNotEmpty() || section.note.isNotEmpty()) {
            Column(Modifier.padding(start = 16.dp, end = 16.dp, bottom = 6.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                if (section.title.isNotEmpty()) {
                    Text(section.title.uppercase(), style = MaterialTheme.typography.bodySmall, color = Ent.colors.secondary)
                }
                if (section.note.isNotEmpty()) {
                    Text(section.note, style = MaterialTheme.typography.bodySmall, color = Ent.colors.secondary)
                }
            }
        }
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp)).background(Ent.colors.card)) {
            ToneBackground(section.tone) {
                var first = true
                fun sep(): Boolean {
                    val show = !first
                    first = false
                    return show
                }
                if (section.text.isNotEmpty()) {
                    sep()
                    Box(Modifier.padding(16.dp, 12.dp)) { PageMarkdown(section.text) }
                }
                section.stats.forEach { stat ->
                    if (sep()) RowDivider()
                    PageStatRow(stat)
                }
                section.table?.let { table ->
                    if (sep()) RowDivider()
                    PageTableRows(table)
                }
                section.choices.forEach { choice ->
                    if (sep()) RowDivider()
                    PageChoiceRow(choice, model.running, model.running != null) { tap(it, index) }
                }
                section.fields.forEach { field ->
                    if (sep()) RowDivider()
                    PageFieldRow(field, model.value(index, field.name)) { model.setValue(it, index, field.name) }
                }
                section.actions.forEach { action ->
                    if (sep()) RowDivider()
                    PageActionButton(action, model.running == action.id, model.running != null, wide = true) { tap(action, index) }
                }
            }
        }
        if (section.footnote.isNotEmpty()) {
            Text(
                inline(section.footnote, Ent.colors.accent),
                style = MaterialTheme.typography.bodySmall,
                color = Ent.colors.secondary,
                modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 6.dp),
            )
        }
    }
}

@Composable
private fun PageStatRow(stat: PageStat) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(stat.label, style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label, modifier = Modifier.weight(1f))
        Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(stat.value, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.SemiBold, color = stat.tone.color() ?: Ent.colors.label)
            if (stat.note.isNotEmpty()) {
                Text(stat.note, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary, textAlign = TextAlign.End)
            }
        }
    }
}

@Composable
private fun PageTableRows(table: PageTable) {
    val context = LocalContext.current
    val numeric = table.columns.drop(1).filter { it.numeric }
    if (table.rows.isEmpty()) {
        Text(table.empty.ifEmpty { "Nothing yet." }, color = Ent.colors.secondary, modifier = Modifier.padding(16.dp, 12.dp))
        return
    }
    if (numeric.size == 1 && table.columns.isNotEmpty()) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
            Text(table.columns.first().label, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary, modifier = Modifier.weight(1f))
            Text(numeric[0].label, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
        }
        RowDivider()
    }
    table.rows.forEachIndexed { index, row ->
        if (index > 0) RowDivider()
        val url = row.url
        val details = table.details(row)
        val figures = table.figures(row)
        val weight = if (row.strong) FontWeight.SemiBold else FontWeight.Normal
        Row(
            Modifier
                .fillMaxWidth()
                .then(if (url != null) Modifier.clickable { openInBrowser(context, url) } else Modifier)
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.Top,
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(table.title(row), fontWeight = weight, color = if (url != null) Ent.colors.accent else Ent.colors.label, style = MaterialTheme.typography.bodyLarge)
                if (details.isNotEmpty()) {
                    Text(details.joinToString(" · ") { it.value }, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary)
                }
            }
            Spacer(Modifier.width(8.dp))
            Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                figures.forEach { cell ->
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        if (numeric.size > 1 && cell.label.isNotEmpty()) {
                            Text(cell.label, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
                            Spacer(Modifier.width(4.dp))
                        }
                        Text(cell.value, fontWeight = weight, color = Ent.colors.label, style = MaterialTheme.typography.bodyLarge)
                    }
                }
            }
        }
    }
}

@Composable
private fun PageChoiceRow(choice: PageChoice, running: String?, busy: Boolean, tap: (PageAction) -> Unit) {
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(verticalAlignment = Alignment.Top) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(choice.title, style = MaterialTheme.typography.titleMedium, color = Ent.colors.label)
                if (choice.detail.isNotEmpty()) Text(choice.detail, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.secondary)
            }
            if (choice.current) Icon(Icons.Default.Check, contentDescription = "Current", tint = Ent.colors.accent)
        }
        if (choice.points.isNotEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                choice.points.forEach { point ->
                    Row {
                        Text("•", color = Ent.colors.secondary, style = MaterialTheme.typography.bodyMedium)
                        Spacer(Modifier.width(8.dp))
                        Text(point, style = MaterialTheme.typography.bodyMedium, color = Ent.colors.label)
                    }
                }
            }
        }
        choice.action?.let { action ->
            PageActionButton(action, running == action.id, busy, wide = false) { tap(action) }
        }
    }
}

@Composable
private fun PageFieldRow(field: PageField, text: String, onChange: (String) -> Unit) {
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(if (field.required) "${field.title} (required)" else field.title, style = MaterialTheme.typography.labelMedium, color = Ent.colors.secondary)
        EntTextField(
            text,
            onChange,
            field.placeholder.ifEmpty { field.title },
            singleLine = true,
            keyboardOptions = when (field.kind) {
                PageFieldKind.Email -> KeyboardOptions(keyboardType = androidx.compose.ui.text.input.KeyboardType.Email, autoCorrectEnabled = false)
                PageFieldKind.Number -> KeyboardOptions(keyboardType = androidx.compose.ui.text.input.KeyboardType.Decimal, autoCorrectEnabled = false)
                PageFieldKind.Text -> KeyboardOptions.Default
            },
        )
    }
}

@Composable
private fun PageActionButton(action: PageAction, running: Boolean, busy: Boolean, wide: Boolean, tap: () -> Unit) {
    val enabled = !action.disabled && !busy
    when {
        action.primary -> Box(Modifier.then(if (wide) Modifier.fillMaxWidth().padding(16.dp, 10.dp) else Modifier)) {
            InkButton(action.title, tap, enabled = enabled, busy = running, fill = wide)
        }
        wide -> com.askrike.ent.ui.ButtonRow(action.title, destructive = action.danger, enabled = enabled, busy = running, onClick = tap)
        else -> Row(verticalAlignment = Alignment.CenterVertically) {
            SoftButton(action.title, tap, enabled = enabled, color = if (action.danger) Ent.colors.danger else Ent.colors.accent)
            if (running) {
                Spacer(Modifier.width(8.dp))
                Spinner(16.dp)
            }
        }
    }
}

// ---- A small Markdown renderer for page text: headings, paragraphs, lists, quotes, code, rules, tables.

private sealed interface Block {
    data class Heading(val text: String) : Block
    data class Paragraph(val text: String) : Block
    data class Bullet(val depth: Int, val marker: String, val text: String) : Block
    data class Quote(val text: String) : Block
    data class Code(val text: String) : Block
    data object Rule : Block
    data class Table(val rows: List<List<String>>) : Block
}

private fun blocks(source: String): List<Block> {
    val out = mutableListOf<Block>()
    val lines = source.replace("\r\n", "\n").split("\n")
    var i = 0
    val paragraph = mutableListOf<String>()
    fun flush() {
        if (paragraph.isNotEmpty()) out.add(Block.Paragraph(paragraph.joinToString("\n")))
        paragraph.clear()
    }
    val bullet = Regex("^(\\s*)([-*+]|\\d+[.)])\\s+(.*)$")
    while (i < lines.size) {
        val line = lines[i]
        val trimmed = line.trim()
        when {
            trimmed.startsWith("```") -> {
                flush()
                val code = mutableListOf<String>()
                i++
                while (i < lines.size && !lines[i].trim().startsWith("```")) code.add(lines[i++])
                out.add(Block.Code(code.joinToString("\n")))
            }
            trimmed.isEmpty() -> flush()
            trimmed.startsWith("#") -> {
                flush()
                out.add(Block.Heading(trimmed.trimStart('#').trim()))
            }
            trimmed == "---" || trimmed == "***" || trimmed == "___" -> {
                flush()
                out.add(Block.Rule)
            }
            trimmed.startsWith(">") -> {
                flush()
                out.add(Block.Quote(trimmed.removePrefix(">").trim()))
            }
            trimmed.startsWith("|") -> {
                flush()
                val rows = mutableListOf<List<String>>()
                while (i < lines.size && lines[i].trim().startsWith("|")) {
                    val cells = lines[i].trim().trim('|').split("|").map { it.trim() }
                    if (!cells.all { it.matches(Regex(":?-+:?")) }) rows.add(cells)
                    i++
                }
                out.add(Block.Table(rows))
                continue
            }
            bullet.matches(line) -> {
                flush()
                val match = bullet.find(line)!!
                val marker = match.groupValues[2].let { if (it.first().isDigit()) it else "•" }
                out.add(Block.Bullet(match.groupValues[1].length / 2, marker, match.groupValues[3]))
            }
            else -> paragraph.add(trimmed)
        }
        i++
    }
    flush()
    return out
}

/** Inline Markdown: **bold**, *italic*, `code` and [links](https://…). */
internal fun inline(text: String, linkColor: Color): AnnotatedString = buildAnnotatedString {
    var index = 0
    while (index < text.length) {
        val rest = text.substring(index)
        when {
            rest.startsWith("**") && rest.indexOf("**", 2) > 2 -> {
                val end = rest.indexOf("**", 2)
                withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append(rest.substring(2, end)) }
                index += end + 2
            }
            rest.startsWith("`") && rest.indexOf('`', 1) > 1 -> {
                val end = rest.indexOf('`', 1)
                withStyle(SpanStyle(fontFamily = FontFamily.Monospace)) { append(rest.substring(1, end)) }
                index += end + 1
            }
            (rest.startsWith("*") || rest.startsWith("_")) && rest.length > 2 && rest.indexOf(rest[0], 1) > 1 -> {
                val end = rest.indexOf(rest[0], 1)
                withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { append(rest.substring(1, end)) }
                index += end + 1
            }
            rest.startsWith("[") && Regex("^\\[([^\\]]+)]\\(([^)\\s]+)\\)").containsMatchIn(rest) -> {
                val match = Regex("^\\[([^\\]]+)]\\(([^)\\s]+)\\)").find(rest)!!
                withLink(LinkAnnotation.Url(match.groupValues[2], TextLinkStyles(SpanStyle(color = linkColor)))) { append(match.groupValues[1]) }
                index += match.value.length
            }
            else -> {
                append(text[index])
                index++
            }
        }
    }
}

@Composable
private fun PageMarkdown(source: String) {
    val link = Ent.colors.accent
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (block in blocks(source)) {
            when (block) {
                is Block.Heading -> Text(inline(block.text, link), style = MaterialTheme.typography.titleMedium, color = Ent.colors.label)
                is Block.Paragraph -> Text(inline(block.text, link), style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
                is Block.Bullet -> Row(Modifier.padding(start = (block.depth * 16).dp)) {
                    Text(block.marker, color = Ent.colors.secondary, style = MaterialTheme.typography.bodyLarge)
                    Spacer(Modifier.width(8.dp))
                    Text(inline(block.text, link), style = MaterialTheme.typography.bodyLarge, color = Ent.colors.label)
                }
                is Block.Quote -> Text(inline(block.text, link), style = MaterialTheme.typography.bodyLarge, color = Ent.colors.secondary, modifier = Modifier.padding(start = 12.dp))
                is Block.Code -> Text(block.text, style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace, color = Ent.colors.label)
                Block.Rule -> HorizontalDivider(color = Ent.colors.separator)
                is Block.Table -> Text(block.rows.joinToString("\n") { it.joinToString("  │  ") }, style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace, color = Ent.colors.label)
            }
        }
    }
}
