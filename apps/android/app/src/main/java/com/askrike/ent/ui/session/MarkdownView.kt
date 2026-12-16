package com.askrike.ent.ui.session

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.askrike.ent.kit.Markdown
import com.askrike.ent.kit.MarkdownBlock
import com.askrike.ent.ui.Ent
import com.askrike.ent.ui.EntColors

/** A Markdown block made ready to draw: styled text, or a code block / table drawn in monospace. */
@Immutable
sealed interface RenderedBlock {
    data class Text(val text: AnnotatedString, val kind: Kind, val depth: Int = 0, val marker: String = "") : RenderedBlock
    data class Code(val text: String) : RenderedBlock
    data object Rule : RenderedBlock

    enum class Kind { Heading1, Heading2, Heading3, Paragraph, Bullet, Quote, Table }
}

/**
 * Builds the rendered blocks for assistant text. Pure work with no Compose state, so the transcript runs it on a
 * background thread and only lays out text on the main thread, like the iOS app's TranscriptRenderer.
 */
object MarkdownRenderer {
    fun render(source: String, colors: EntColors, onLink: (String) -> Unit): List<RenderedBlock> =
        Markdown.blocks(source).map { block ->
            when (block) {
                is MarkdownBlock.Heading -> RenderedBlock.Text(
                    inline(block.text, colors, onLink),
                    when {
                        block.level <= 1 -> RenderedBlock.Kind.Heading1
                        block.level == 2 -> RenderedBlock.Kind.Heading2
                        else -> RenderedBlock.Kind.Heading3
                    },
                )
                is MarkdownBlock.Paragraph -> RenderedBlock.Text(inline(block.text, colors, onLink), RenderedBlock.Kind.Paragraph)
                is MarkdownBlock.Code -> RenderedBlock.Code(block.text.ifEmpty { " " })
                is MarkdownBlock.Bullet -> RenderedBlock.Text(inline(block.text, colors, onLink), RenderedBlock.Kind.Bullet, block.depth, block.marker)
                is MarkdownBlock.Quote -> RenderedBlock.Text(inline(block.text, colors, onLink, colors.secondary), RenderedBlock.Kind.Quote)
                MarkdownBlock.Rule -> RenderedBlock.Rule
                is MarkdownBlock.Table -> RenderedBlock.Text(AnnotatedString(block.rows.joinToString("\n") { it.joinToString("  │  ") }), RenderedBlock.Kind.Table)
            }
        }

    private val urlPattern = Regex("""https?://[^\s<>()\[\]"'`]+[^\s<>()\[\]"'`.,;:!?]""")

    /** Inline Markdown: **bold**, *italic*, `code`, ~~strike~~, [links](url), and bare http(s) links. */
    fun inline(text: String, colors: EntColors, onLink: (String) -> Unit, color: Color = colors.label): AnnotatedString {
        val linkStyle = TextLinkStyles(SpanStyle(color = colors.accent))
        return buildAnnotatedString {
            pushStyle(SpanStyle(color = color))
            var i = 0
            val plain = StringBuilder()
            fun flushPlain() {
                if (plain.isEmpty()) return
                val chunk = plain.toString()
                plain.clear()
                var last = 0
                for (match in urlPattern.findAll(chunk)) {
                    append(chunk.substring(last, match.range.first))
                    val url = match.value
                    pushLink(LinkAnnotation.Clickable(url, linkStyle) { onLink(url) })
                    append(url)
                    pop()
                    last = match.range.last + 1
                }
                append(chunk.substring(last))
            }
            while (i < text.length) {
                val c = text[i]
                // Escapes
                if (c == '\\' && i + 1 < text.length && text[i + 1] in "\\`*_[]()#+-.!~|") {
                    plain.append(text[i + 1])
                    i += 2
                    continue
                }
                if (c == '`') {
                    val run = text.drop(i).takeWhile { it == '`' }.length
                    val fence = "`".repeat(run)
                    val end = text.indexOf(fence, i + run)
                    if (end > 0) {
                        flushPlain()
                        withStyle(SpanStyle(fontFamily = FontFamily.Monospace, fontSize = 0.88.em(), background = colors.fill)) {
                            append(text.substring(i + run, end).let { if (it.startsWith(" ") && it.endsWith(" ") && it.length > 2) it.substring(1, it.length - 1) else it })
                        }
                        i = end + run
                        continue
                    }
                }
                if ((c == '*' || c == '_') && i + 1 < text.length && text[i + 1] == c) {
                    val marker = "$c$c"
                    val end = text.indexOf(marker, i + 2)
                    if (end > i + 2) {
                        flushPlain()
                        withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append(inline(text.substring(i + 2, end), colors, onLink, color)) }
                        i = end + 2
                        continue
                    }
                }
                if (c == '~' && i + 1 < text.length && text[i + 1] == '~') {
                    val end = text.indexOf("~~", i + 2)
                    if (end > i + 2) {
                        flushPlain()
                        withStyle(SpanStyle(textDecoration = TextDecoration.LineThrough)) { append(inline(text.substring(i + 2, end), colors, onLink, color)) }
                        i = end + 2
                        continue
                    }
                }
                if ((c == '*' || c == '_') && i + 1 < text.length && !text[i + 1].isWhitespace()) {
                    val wordBoundary = c == '*' || i == 0 || !text[i - 1].isLetterOrDigit()
                    val end = text.indexOf(c, i + 1)
                    if (wordBoundary && end > i + 1 && !text[end - 1].isWhitespace() && (c == '*' || end + 1 >= text.length || !text[end + 1].isLetterOrDigit())) {
                        flushPlain()
                        withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { append(inline(text.substring(i + 1, end), colors, onLink, color)) }
                        i = end + 1
                        continue
                    }
                }
                if (c == '[') {
                    val close = text.indexOf(']', i + 1)
                    if (close > i && close + 1 < text.length && text[close + 1] == '(') {
                        val end = text.indexOf(')', close + 2)
                        if (end > close) {
                            val url = text.substring(close + 2, end).trim().substringBefore(' ')
                            flushPlain()
                            pushLink(LinkAnnotation.Clickable(url, linkStyle) { onLink(url) })
                            append(inline(text.substring(i + 1, close), colors, {}, colors.accent).text)
                            pop()
                            i = end + 1
                            continue
                        }
                    }
                }
                plain.append(c)
                i++
            }
            flushPlain()
            pop()
        }
    }

    private fun Double.em() = androidx.compose.ui.unit.TextUnit(this.toFloat(), androidx.compose.ui.unit.TextUnitType.Em)
}

@Composable
fun MarkdownBlocks(blocks: List<RenderedBlock>, modifier: Modifier = Modifier) {
    val colors = Ent.colors
    val body = MaterialTheme.typography.bodyLarge
    SelectionContainer(modifier) {
        Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
            for (block in blocks) {
                when (block) {
                    is RenderedBlock.Text -> when (block.kind) {
                        RenderedBlock.Kind.Heading1 -> Text(block.text, style = MaterialTheme.typography.headlineSmall, color = colors.label)
                        RenderedBlock.Kind.Heading2 -> Text(block.text, style = MaterialTheme.typography.titleLarge, color = colors.label)
                        RenderedBlock.Kind.Heading3 -> Text(block.text, style = MaterialTheme.typography.titleMedium, color = colors.label)
                        RenderedBlock.Kind.Paragraph -> Text(block.text, style = body, color = colors.label)
                        RenderedBlock.Kind.Bullet -> Row(Modifier.padding(start = (block.depth * 18).dp)) {
                            Text(block.marker, style = body, color = colors.secondary, modifier = Modifier.width(if (block.marker.length > 2) 30.dp else 20.dp))
                            Text(block.text, style = body, color = colors.label)
                        }
                        RenderedBlock.Kind.Quote -> Row(Modifier.height(IntrinsicSize.Min)) {
                            Box(Modifier.width(3.dp).fillMaxHeight().clip(RoundedCornerShape(2.dp)).background(colors.separator))
                            Text(block.text, style = body, color = colors.secondary, modifier = Modifier.padding(start = 9.dp))
                        }
                        RenderedBlock.Kind.Table -> Box(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())) {
                            Text(block.text, style = body.copy(fontFamily = FontFamily.Monospace, fontSize = (body.fontSize.value * 0.86f).sp), color = colors.label, softWrap = false)
                        }
                    }
                    is RenderedBlock.Code -> Box(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(8.dp))
                            .background(colors.fill.copy(alpha = if (colors.dark) 0.5f else 0.35f))
                            .horizontalScroll(rememberScrollState())
                            .padding(horizontal = 10.dp, vertical = 8.dp),
                    ) {
                        Text(block.text, style = body.copy(fontFamily = FontFamily.Monospace, fontSize = (body.fontSize.value * 0.86f).sp, lineHeight = (body.fontSize.value * 1.15f).sp), color = colors.label, softWrap = false)
                    }
                    RenderedBlock.Rule -> Text("─".repeat(16), style = body, color = colors.tertiary)
                }
            }
        }
    }
}

