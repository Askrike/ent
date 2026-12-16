package com.askrike.ent.kit

sealed interface MarkdownBlock {
    data class Heading(val level: Int, val text: String) : MarkdownBlock
    data class Paragraph(val text: String) : MarkdownBlock
    data class Code(val language: String, val text: String) : MarkdownBlock
    data class Bullet(val depth: Int, val marker: String, val text: String) : MarkdownBlock
    data class Quote(val text: String) : MarkdownBlock
    data object Rule : MarkdownBlock
    data class Table(val rows: List<List<String>>) : MarkdownBlock
}

/** Splits Markdown into blocks, the same way the iOS app does; inline styles are applied when rendering. */
object Markdown {
    private class OpenCode(val language: String, val fence: String, val lines: MutableList<String> = mutableListOf())

    fun blocks(source: String): List<MarkdownBlock> {
        val blocks = mutableListOf<MarkdownBlock>()
        val paragraph = mutableListOf<String>()
        val quote = mutableListOf<String>()
        var code: OpenCode? = null
        val table = mutableListOf<List<String>>()

        fun flushParagraph() {
            if (paragraph.isNotEmpty()) {
                blocks.add(MarkdownBlock.Paragraph(paragraph.joinToString("\n")))
                paragraph.clear()
            }
        }
        fun flushQuote() {
            if (quote.isNotEmpty()) {
                blocks.add(MarkdownBlock.Quote(quote.joinToString("\n")))
                quote.clear()
            }
        }
        fun flushTable() {
            if (table.isNotEmpty()) {
                blocks.add(MarkdownBlock.Table(table.toList()))
                table.clear()
            }
        }
        fun flushAll() {
            flushParagraph()
            flushQuote()
            flushTable()
        }

        for (rawLine in source.split("\n")) {
            val line = rawLine.replace("\r", "")
            val trimmed = line.trim(' ', '\t')
            val open = code
            if (open != null) {
                if (trimmed.startsWith(open.fence) && trimmed.trimStart(open.fence.first()).isBlank()) {
                    blocks.add(MarkdownBlock.Code(open.language, open.lines.joinToString("\n")))
                    code = null
                } else {
                    open.lines.add(line)
                }
                continue
            }
            val fence = fenceOpening(trimmed)
            if (fence != null) {
                flushAll()
                code = OpenCode(trimmed.drop(fence.length).trim(), fence)
                continue
            }
            if (trimmed.isEmpty()) {
                flushAll()
                continue
            }
            if (trimmed.startsWith("|") && trimmed.endsWith("|") && trimmed.length > 1) {
                flushParagraph()
                flushQuote()
                val cells = trimmed.drop(1).dropLast(1).split("|").map { it.trim() }
                if (!cells.all { cell -> cell.isNotEmpty() && cell.all { it in "-: " } }) table.add(cells)
                continue
            }
            flushTable()
            if (trimmed.startsWith(">")) {
                flushParagraph()
                var body = trimmed.drop(1)
                if (body.startsWith(" ")) body = body.drop(1)
                quote.add(body)
                continue
            }
            flushQuote()
            val heading = heading(trimmed)
            if (heading != null) {
                flushParagraph()
                blocks.add(heading)
                continue
            }
            if (isRule(trimmed)) {
                flushParagraph()
                blocks.add(MarkdownBlock.Rule)
                continue
            }
            val item = listItem(line)
            if (item != null) {
                flushParagraph()
                blocks.add(item)
                continue
            }
            val last = blocks.lastOrNull()
            if (last is MarkdownBlock.Bullet && paragraph.isEmpty() && line.startsWith("  ")) {
                blocks[blocks.lastIndex] = last.copy(text = last.text + "\n" + trimmed)
                continue
            }
            paragraph.add(line)
        }
        code?.let { blocks.add(MarkdownBlock.Code(it.language, it.lines.joinToString("\n"))) }
        flushAll()
        return blocks
    }

    private fun fenceOpening(line: String): String? = listOf("````", "```", "~~~").firstOrNull { line.startsWith(it) }

    private fun heading(line: String): MarkdownBlock? {
        val hashes = line.takeWhile { it == '#' }.length
        if (hashes !in 1..6) return null
        val rest = line.drop(hashes)
        if (!rest.startsWith(" ")) return null
        return MarkdownBlock.Heading(hashes, rest.trim())
    }

    private fun isRule(line: String): Boolean {
        val compact = line.replace(" ", "")
        if (compact.length < 3) return false
        val first = compact.first()
        if (first !in "-*_") return false
        return compact.all { it == first }
    }

    private fun listItem(line: String): MarkdownBlock? {
        val indent = line.takeWhile { it == ' ' || it == '\t' }.fold(0) { total, c -> total + if (c == '\t') 4 else 1 }
        val body = line.dropWhile { it == ' ' || it == '\t' }
        val depth = minOf(indent / 2, 4)
        if (body.isNotEmpty() && body[0] in "-*+" && body.getOrNull(1) == ' ') {
            var text = body.drop(2)
            var marker = "•"
            if (text.startsWith("[ ] ")) {
                marker = "☐"
                text = text.drop(4)
            } else if (text.lowercase().startsWith("[x] ")) {
                marker = "☑"
                text = text.drop(4)
            }
            return MarkdownBlock.Bullet(depth, marker, text)
        }
        val digits = body.takeWhile { it.isDigit() }
        if (digits.isEmpty() || digits.length > 3) return null
        val after = body.drop(digits.length)
        val punctuation = after.firstOrNull() ?: return null
        if ((punctuation != '.' && punctuation != ')') || after.getOrNull(1) != ' ') return null
        return MarkdownBlock.Bullet(depth, "$digits.", after.drop(2))
    }
}
