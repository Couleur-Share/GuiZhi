package com.guizhi.core.model

import kotlinx.serialization.Serializable

/** 归知 2.0 移动端本文/全库 AI 问答契约（与鸿蒙 v2/AskModel.ts & server_ask.go 严格对齐）。 */

@Serializable
data class AskHistoryCitation(
    val kind: String,
    val id: String,
    val sourceVersion: String = "",
)

@Serializable
data class AskHistoryEntry(
    val question: String,
    val answer: String,
    val citations: List<AskHistoryCitation> = emptyList(),
)

@Serializable
data class AskRequestBody(
    val mode: String = "knowledge", // "knowledge" | "article"
    val question: String,
    val itemId: String = "",
    val view: String = "body",
    val history: List<AskHistoryEntry> = emptyList(),
)

@Serializable
data class AskCitation(
    val ordinal: Int = 0,
    val kind: String = "", // item | wiki | article | web
    val id: String = "",
    val title: String = "",
    val snippet: String = "",
    val startMs: Long? = null,
    val sourceVersion: String = "",
)

@Serializable
data class AskResponse(
    val ok: Boolean = false,
    val answer: String = "",
    val model: String = "",
    val usedFallback: Boolean = false,
    val truncated: Boolean = false,
    val warnings: List<String> = emptyList(),
    val citations: List<AskCitation> = emptyList(),
)

enum class InlineRunKind {
    Text,
    Bold,
    Code,
    Cite,
}

data class InlineRun(
    val kind: InlineRunKind,
    val text: String,
)

enum class RichBlockKind {
    Heading,
    Bullet,
    Quote,
    CodeBlock,
    Paragraph,
}

data class RichBlock(
    val kind: RichBlockKind,
    val prefix: String = "",
    val text: String = "",
    val runs: List<InlineRun> = emptyList(),
)

object AskMarkdownParser {
    private val inlineRegex = Regex("""(\*\*([^*\n]+)\*\*|`([^`\n]+)`|\[(\d{1,2})\])""")
    private val hrRegex = Regex("""^[-*_]{3,}$""")
    private val headingRegex = Regex("""^#{1,6}\s+(.+)$""")
    private val ulRegex = Regex("""^[-*+]\s+(.+)$""")
    private val olRegex = Regex("""^(\d+\.)\s+(.+)$""")

    fun parseInlineRuns(raw: String): List<InlineRun> {
        if (raw.isEmpty()) return emptyList()
        val out = ArrayList<InlineRun>()
        var last = 0
        for (m in inlineRegex.findAll(raw)) {
            if (m.range.first > last) {
                out.add(InlineRun(InlineRunKind.Text, raw.substring(last, m.range.first)))
            }
            val bold = m.groups[2]?.value
            val code = m.groups[3]?.value
            val cite = m.groups[4]?.value
            when {
                bold != null -> out.add(InlineRun(InlineRunKind.Bold, bold))
                code != null -> out.add(InlineRun(InlineRunKind.Code, code))
                cite != null -> out.add(InlineRun(InlineRunKind.Cite, "[$cite]"))
            }
            last = m.range.last + 1
        }
        if (last < raw.length) {
            out.add(InlineRun(InlineRunKind.Text, raw.substring(last)))
        }
        return out
    }

    fun parseRichBlocks(markdown: String): List<RichBlock> {
        val lines = markdown.replace("\r\n", "\n").split('\n')
        val blocks = ArrayList<RichBlock>()
        var inCode = false
        var codeLang = ""
        val codeLines = ArrayList<String>()

        for (rawLine in lines) {
            val trimmed = rawLine.trim()
            if (trimmed.startsWith("```")) {
                if (!inCode) {
                    inCode = true
                    codeLang = trimmed.removePrefix("```").trim()
                    codeLines.clear()
                } else {
                    blocks.add(
                        RichBlock(
                            kind = RichBlockKind.CodeBlock,
                            prefix = codeLang,
                            text = codeLines.joinToString("\n"),
                        ),
                    )
                    inCode = false
                    codeLang = ""
                    codeLines.clear()
                }
                continue
            }
            if (inCode) {
                codeLines.add(rawLine)
                continue
            }
            if (trimmed.isEmpty() || hrRegex.matches(trimmed)) continue

            headingRegex.matchEntire(trimmed)?.let { hm ->
                blocks.add(RichBlock(kind = RichBlockKind.Heading, runs = parseInlineRuns(hm.groupValues[1])))
                continue
            }
            if (trimmed.startsWith('>')) {
                val body = if (trimmed.startsWith("> ")) trimmed.substring(2) else trimmed.substring(1).trim()
                if (body.isNotEmpty()) {
                    blocks.add(RichBlock(kind = RichBlockKind.Quote, runs = parseInlineRuns(body)))
                }
                continue
            }
            ulRegex.matchEntire(trimmed)?.let { ul ->
                blocks.add(RichBlock(kind = RichBlockKind.Bullet, prefix = "• ", runs = parseInlineRuns(ul.groupValues[1])))
                continue
            }
            olRegex.matchEntire(trimmed)?.let { ol ->
                blocks.add(
                    RichBlock(
                        kind = RichBlockKind.Bullet,
                        prefix = "${ol.groupValues[1]} ",
                        runs = parseInlineRuns(ol.groupValues[2]),
                    ),
                )
                continue
            }
            blocks.add(RichBlock(kind = RichBlockKind.Paragraph, runs = parseInlineRuns(trimmed)))
        }

        if (inCode && codeLines.isNotEmpty()) {
            blocks.add(RichBlock(kind = RichBlockKind.CodeBlock, prefix = codeLang, text = codeLines.joinToString("\n")))
        }
        return blocks
    }
}
