package com.guizhi.core.model

import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import kotlin.math.min

/**
 * 归知 2.0 内嵌 WebView 安全 HTML 渲染器（对标鸿蒙 v2/ReaderHtml.ts）：
 * - 离线可用，CSP `default-src 'none'` 禁止任何脚本与外站资源；
 * - 所有正文与元数据严格 HTML 转义防 XSS；
 * - 交互全部走安全虚拟路由（`__wiki__` / `__item__` / `__action__` / `__image__`），零 JS Bridge 暴露面；
 * - 配色令牌与 Oolong 主题实时联动，无缝贴合浅色/深色/纯黑/莫奈动态取色。
 */
data class ReaderThemeOptions(
    val dark: Boolean = false,
    val bgHex: String = "",
    val cardHex: String = "",
    val fgHex: String = "",
    val mutedHex: String = "",
    val borderHex: String = "",
    val codeHex: String = "",
    val accentHex: String = "#245FCC",
    val serverOrigin: String = "",
    val safeTopPx: Int = 0,
    val safeBottomPx: Int = 24,
    val interactiveActions: Boolean = false,
)

object ReaderHtml {
    const val LOCAL_READER_ORIGIN = "https://guizhi.local"
    const val WIKI_LINK_PREFIX = "$LOCAL_READER_ORIGIN/__wiki__/"
    const val ITEM_LINK_PREFIX = "$LOCAL_READER_ORIGIN/__item__/"
    const val ACTION_LINK_PREFIX = "$LOCAL_READER_ORIGIN/__action__/"
    const val IMAGE_LINK_PREFIX = "$LOCAL_READER_ORIGIN/__image__/"

    private val hexColorRegex = Regex("^#[0-9A-Fa-f]{6}$")
    private val httpsOriginRegex = Regex("^https://", RegexOption.IGNORE_CASE)
    private val safeHrefRegex = Regex("^https?://[^\\s\"'<>]+$", RegexOption.IGNORE_CASE)
    private val imageMdRegex = Regex("!\\[([^\\]]*)\\]\\(([^)\\s]+)\\)")
    private val inlineCodeRegex = Regex("`([^`]+)`")
    private val linkMdRegex = Regex("\\[([^\\]]+)\\]\\(([^)\\s]+)\\)")
    private val wikiLinkRegex = Regex("\\[\\[([^\\]\\n]+)\\]\\]")
    private val boldRegex = Regex("\\*\\*([^*]+)\\*\\*")
    private val italicRegex = Regex("\\*([^*]+)\\*")
    private val hrRegex = Regex("^[-*_]{3,}$")
    private val headingRegex = Regex("^(#{1,6})\\s+(.+)$")
    private val ulRegex = Regex("^[-*+]\\s+(.+)$")
    private val olRegex = Regex("^(\\d+)\\.\\s+(.+)$")
    private val tableAlignRegex = Regex("^:?-{3,}:?$")
    private val localImageRegex = Regex("local-image://([A-Za-z0-9._-]+)")
    private val scriptBlockRegex = Regex("<script[\\s\\S]*?</script>", RegexOption.IGNORE_CASE)
    private val inlineEventRegex = Regex("\\son[a-z]+\\s*=\\s*(?:\"[^\"]*\"|'[^']*'|[^\\s>]+)", RegexOption.IGNORE_CASE)
    private val hiddenAttrRegex = Regex("(<[a-z][^>]*?)\\s+hidden(?:\\s*=\\s*(?:\"[^\"]*\"|'[^']*'|[^\\s>]+))?(?=[\\s/>])", RegexOption.IGNORE_CASE)
    private val detailsTagRegex = Regex("<details(?=\\s|>)", RegexOption.IGNORE_CASE)
    private val imgTagRegex = Regex("<img\\b[^>]*>", RegexOption.IGNORE_CASE)
    private val dataThemeAssetRegex = Regex("data-theme-asset\\s*=\\s*(?:\"([^\"]+)\"|'([^']+)')", RegexOption.IGNORE_CASE)
    private val imgSrcAttrRegex = Regex("\\bsrc\\s*=\\s*(?:\"[^\"]*\"|'[^']*')", RegexOption.IGNORE_CASE)
    private val safeFileNameRegex = Regex("^[A-Za-z0-9._-]+$")
    private val sourceMetaLabelRegex = Regex("^(平台|站点|作者|时长|发布|简介|原标题|文字稿来源|相关链接)\\s*[：:]\\s*(.*)$")
    private val trailingEllipsisRegex = Regex("(…|\\.{3})$")
    private val parenSuffixRegex = Regex("\\s*[（(][^）)]*[）)]\\s*$")
    private val bareHttpTokenRegex = Regex("^https?://[^\\s\\[\\]()<>]+$", RegexOption.IGNORE_CASE)
    private val sourceMetaHeadKeys = listOf("平台", "站点", "作者", "时长", "发布")
    private val sourceMetaTriggerKeys = setOf("平台", "站点", "作者", "时长", "简介", "原标题", "文字稿来源", "发布")

    fun escapeHtml(raw: String): String = buildString(raw.length + 16) {
        for (ch in raw) {
            when (ch) {
                '&' -> append("&amp;")
                '<' -> append("&lt;")
                '>' -> append("&gt;")
                '"' -> append("&quot;")
                '\'' -> append("&#39;")
                else -> append(ch)
            }
        }
    }

    private fun unescapeHtml(escaped: String): String = escaped
        .replace("&#39;", "'")
        .replace("&quot;", "\"")
        .replace("&gt;", ">")
        .replace("&lt;", "<")
        .replace("&amp;", "&")

    private fun urlEncode(value: String): String =
        URLEncoder.encode(value, StandardCharsets.UTF_8.name()).replace("+", "%20")

    private fun decodePrefixTarget(url: String, prefix: String): String {
        if (!url.startsWith(prefix)) return ""
        val encoded = url.substring(prefix.length).substringBefore('?').substringBefore('#').trimEnd('/')
        if (encoded.isEmpty()) return ""
        return runCatching { URLDecoder.decode(encoded, StandardCharsets.UTF_8.name()).trim() }
            .getOrDefault(encoded.trim())
    }

    fun extractWikiLinkTarget(url: String): String = decodePrefixTarget(url, WIKI_LINK_PREFIX)

    fun extractItemLinkTarget(url: String): String = decodePrefixTarget(url, ITEM_LINK_PREFIX)

    fun extractActionLinkTarget(url: String): String = decodePrefixTarget(url, ACTION_LINK_PREFIX)

    fun extractImageLinkTarget(url: String): String = decodePrefixTarget(url, IMAGE_LINK_PREFIX)

    private fun mediaOriginOf(serverOrigin: String): String {
        val clean = serverOrigin.trim().trimEnd('/')
        return if (clean.isNotEmpty() && httpsOriginRegex.containsMatchIn(clean)) clean else LOCAL_READER_ORIGIN
    }

    private fun renderInline(raw: String, serverOrigin: String): String {
        var out = escapeHtml(raw)
        val mediaBase = mediaOriginOf(serverOrigin)

        out = imageMdRegex.replace(out) { m ->
            val alt = m.groupValues[1].ifEmpty { "图片" }
            val src = m.groupValues[2]
            if (src.startsWith("local-image://")) {
                val name = src.substring("local-image://".length).replace(Regex("[^A-Za-z0-9._-]"), "")
                if (name.isNotEmpty()) {
                    val imgUrl = "${escapeHtml(mediaBase)}/api/media/images/$name"
                    val lightboxHref = "$IMAGE_LINK_PREFIX${urlEncode(imgUrl)}"
                    return@replace """<figure class="gz-img"><a href="$lightboxHref"><img src="$imgUrl" alt="$alt" loading="lazy" /></a><figcaption>$alt</figcaption></figure>"""
                }
            }
            """<span class="gz-img-placeholder">[图片：$alt]</span>"""
        }

        out = inlineCodeRegex.replace(out) { m -> "<code>${m.groupValues[1]}</code>" }

        out = linkMdRegex.replace(out) { m ->
            val label = m.groupValues[1]
            val candidate = m.groupValues[2].replace("&amp;", "&").trim()
            if (safeHrefRegex.matches(candidate)) {
                """<a href="${escapeHtml(candidate)}">$label</a>"""
            } else {
                label
            }
        }

        out = wikiLinkRegex.replace(out) { m ->
            val inner = m.groupValues[1]
            val pipeIdx = inner.indexOf('|')
            val rawTarget = (if (pipeIdx >= 0) inner.substring(0, pipeIdx) else inner).trim()
            val label = (if (pipeIdx >= 0) inner.substring(pipeIdx + 1) else inner).trim().ifEmpty { rawTarget }
            val plainTarget = unescapeHtml(rawTarget).substringBefore('#').trim()
            if (plainTarget.isEmpty()) {
                """<span class="gz-wikilink">$label</span>"""
            } else {
                """<a class="gz-wikilink" href="$WIKI_LINK_PREFIX${urlEncode(plainTarget)}">$label</a>"""
            }
        }

        out = boldRegex.replace(out, "<strong>$1</strong>")
        out = italicRegex.replace(out, "<em>$1</em>")
        return out
    }

    private fun splitTableCells(row: String): List<String> {
        var clean = row.trim()
        if (clean.startsWith('|')) clean = clean.substring(1)
        if (clean.endsWith('|')) clean = clean.substring(0, clean.length - 1)
        return clean.split('|').map { it.trim() }
    }

    private fun parseTableAlignments(sepLine: String, expectedCols: Int): List<String>? {
        val trimmed = sepLine.trim()
        if (!trimmed.contains('|') || !trimmed.contains('-')) return null
        val cells = splitTableCells(trimmed)
        if (cells.isEmpty() || (expectedCols > 0 && cells.size != expectedCols)) return null
        val aligns = ArrayList<String>(cells.size)
        for (c in cells) {
            if (!tableAlignRegex.matches(c)) return null
            aligns.add(
                when {
                    c.startsWith(':') && c.endsWith(':') -> "center"
                    c.endsWith(':') -> "right"
                    else -> "left"
                },
            )
        }
        return aligns
    }

    fun markdownToSafeHtml(markdown: String, serverOrigin: String = ""): String {
        val lines = markdown.replace("\r\n", "\n").split('\n')
        val html = ArrayList<String>()
        var inCode = false
        val codeLines = ArrayList<String>()
        var listTag = ""
        var inQuote = false

        fun closeList() {
            if (listTag.isNotEmpty()) {
                html.add("</$listTag>")
                listTag = ""
            }
        }

        fun closeBlocks() {
            closeList()
            if (inQuote) {
                html.add("</blockquote>")
                inQuote = false
            }
        }

        var i = 0
        while (i < lines.size) {
            val line = lines[i]
            val trimmed = line.trim()
            if (trimmed.startsWith("```")) {
                closeBlocks()
                if (!inCode) {
                    inCode = true
                    codeLines.clear()
                } else {
                    html.add("<pre><code>${escapeHtml(codeLines.joinToString("\n"))}</code></pre>")
                    inCode = false
                    codeLines.clear()
                }
                i++
                continue
            }
            if (inCode) {
                codeLines.add(line)
                i++
                continue
            }
            if (trimmed.isEmpty()) {
                closeBlocks()
                i++
                continue
            }
            if (hrRegex.matches(trimmed)) {
                closeBlocks()
                html.add("<hr />")
                i++
                continue
            }
            headingRegex.matchEntire(trimmed)?.let { hm ->
                closeBlocks()
                val level = min(hm.groupValues[1].length + 1, 6)
                html.add("<h$level>${renderInline(hm.groupValues[2], serverOrigin)}</h$level>")
                i++
                continue
            }
            if (trimmed.startsWith('>')) {
                val quoteBody = if (trimmed.startsWith("> ")) trimmed.substring(2) else trimmed.substring(1).trim()
                closeList()
                if (!inQuote) {
                    html.add("<blockquote>")
                    inQuote = true
                }
                html.add("<p>${renderInline(quoteBody, serverOrigin)}</p>")
                i++
                continue
            }
            if (trimmed.contains('|') && i + 1 < lines.size) {
                val headers = splitTableCells(trimmed)
                val aligns = if (headers.isNotEmpty()) parseTableAlignments(lines[i + 1], headers.size) else null
                if (aligns != null) {
                    closeBlocks()
                    val ths = headers.indices.joinToString("") { c ->
                        """<th style="text-align:${aligns[c]}">${renderInline(headers[c], serverOrigin)}</th>"""
                    }
                    val trs = ArrayList<String>()
                    i += 2
                    while (i < lines.size) {
                        val rowLine = lines[i].trim()
                        if (rowLine.isEmpty() || !rowLine.contains('|') || rowLine.startsWith("```")) {
                            i--
                            break
                        }
                        val cells = splitTableCells(rowLine)
                        val tds = headers.indices.joinToString("") { c ->
                            val value = if (c < cells.size) cells[c] else ""
                            """<td style="text-align:${aligns[c]}">${renderInline(value, serverOrigin)}</td>"""
                        }
                        trs.add("<tr>$tds</tr>")
                        i++
                    }
                    html.add("""<div class="gz-table-wrap"><table><thead><tr>$ths</tr></thead><tbody>${trs.joinToString("")}</tbody></table></div>""")
                    i++
                    continue
                }
            }
            ulRegex.matchEntire(trimmed)?.let { ul ->
                if (inQuote) {
                    html.add("</blockquote>")
                    inQuote = false
                }
                if (listTag != "ul") {
                    closeList()
                    html.add("<ul>")
                    listTag = "ul"
                }
                html.add("<li>${renderInline(ul.groupValues[1], serverOrigin)}</li>")
                i++
                continue
            }
            olRegex.matchEntire(trimmed)?.let { ol ->
                if (inQuote) {
                    html.add("</blockquote>")
                    inQuote = false
                }
                if (listTag != "ol") {
                    closeList()
                    val startNum = ol.groupValues[1].toIntOrNull() ?: 1
                    html.add(if (startNum > 1) """<ol start="$startNum">""" else "<ol>")
                    listTag = "ol"
                }
                html.add("<li>${renderInline(ol.groupValues[2], serverOrigin)}</li>")
                i++
                continue
            }
            closeBlocks()
            html.add("<p>${renderInline(trimmed, serverOrigin)}</p>")
            i++
        }

        if (inCode) {
            html.add("<pre><code>${escapeHtml(codeLines.joinToString("\n"))}</code></pre>")
        }
        closeBlocks()
        return html.joinToString("\n")
    }

    private data class SourceMetaField(val key: String, var value: String)
    private data class SourceMetaSplit(val matched: Boolean, val html: String, val rest: String)

    private fun parseSourceMetaLabel(text: String): SourceMetaField? {
        val m = sourceMetaLabelRegex.matchEntire(text.trim()) ?: return null
        return SourceMetaField(m.groupValues[1], m.groupValues[2].trim())
    }

    private fun normalizeMetaText(raw: String): String {
        var out = raw.replace(Regex("\\s+"), " ").trim()
        while (trailingEllipsisRegex.containsMatchIn(out)) {
            out = out.replace(trailingEllipsisRegex, "").trim()
        }
        return out
    }

    private fun isDuplicateMetaText(a: String, b: String): Boolean {
        if (a.isEmpty() || b.isEmpty()) return false
        if (a == b) return true
        val longer = if (a.length >= b.length) a else b
        val shorter = if (a.length >= b.length) b else a
        return shorter.length >= 10 && longer.startsWith(shorter)
    }

    private fun renderMetaLinks(value: String, serverOrigin: String): String {
        val joined = value.split(Regex("\\s+")).joinToString(" ") { tok ->
            if (bareHttpTokenRegex.matches(tok)) "[$tok]($tok)" else tok
        }
        return renderInline(joined, serverOrigin)
    }

    private fun splitLeadingSourceMeta(content: String, itemTitle: String, serverOrigin: String): SourceMetaSplit {
        val lines = content.replace("\r\n", "\n").split('\n')
        var start = 0
        while (start < lines.size && lines[start].isBlank()) start++
        var end = start
        val quoteLines = ArrayList<String>()
        while (end < lines.size && lines[end].trim().startsWith('>')) {
            val body = lines[end].trim().removePrefix(">").trim()
            if (body.isNotEmpty()) quoteLines.add(body)
            end++
        }
        if (quoteLines.isEmpty() || parseSourceMetaLabel(quoteLines[0]) == null) {
            return SourceMetaSplit(false, "", content)
        }

        val fields = ArrayList<SourceMetaField>()
        val extras = ArrayList<String>()
        for (line in quoteLines) {
            val first = parseSourceMetaLabel(line)
            if (first == null) {
                extras.add(line)
                continue
            }
            if (first.key in sourceMetaHeadKeys && line.contains(" · ")) {
                var last: SourceMetaField? = null
                for (seg in line.split(" · ")) {
                    val f = parseSourceMetaLabel(seg)
                    if (f != null) {
                        fields.add(f)
                        last = f
                    } else if (last != null) {
                        last.value = "${last.value} · ${seg.trim()}"
                    }
                }
            } else {
                fields.add(first)
            }
        }
        if (fields.none { it.key in sourceMetaTriggerKeys }) {
            return SourceMetaSplit(false, "", content)
        }

        fun fieldVal(k: String) = fields.firstOrNull { it.key == k && it.value.isNotEmpty() }?.value.orEmpty()
        val intro = fieldVal("简介")
        val origTitle = fieldVal("原标题")
        val normOrig = normalizeMetaText(origTitle)
        val hideOrigTitle = normOrig.isNotEmpty() && (
            isDuplicateMetaText(normOrig, normalizeMetaText(intro)) ||
                normOrig == normalizeMetaText(itemTitle)
            )

        val headParts = ArrayList<String>()
        for (k in sourceMetaHeadKeys) {
            val v = fieldVal(k)
            if (v.isNotEmpty()) headParts.add(v)
        }
        val source = fieldVal("文字稿来源").replace(parenSuffixRegex, "").trim()
        if (source.isNotEmpty()) headParts.add(source)
        val summaryText = if (headParts.isNotEmpty()) headParts.joinToString(" · ") else "来源信息"

        val rows = ArrayList<String>()
        if (intro.isNotEmpty()) {
            rows.add("""<p class="gz-source-row"><span class="gz-source-key">简介</span>${renderInline(intro, serverOrigin)}</p>""")
        }
        if (origTitle.isNotEmpty() && !hideOrigTitle) {
            rows.add("""<p class="gz-source-row"><span class="gz-source-key">原标题</span>${renderInline(origTitle, serverOrigin)}</p>""")
        }
        val links = fieldVal("相关链接")
        if (links.isNotEmpty()) {
            rows.add("""<p class="gz-source-row"><span class="gz-source-key">相关链接</span>${renderMetaLinks(links, serverOrigin)}</p>""")
        }
        for (extra in extras) {
            rows.add("""<p class="gz-source-row">${renderInline(extra, serverOrigin)}</p>""")
        }
        val head = """<span class="gz-source-head">${escapeHtml(summaryText)}</span>"""
        val block = if (rows.isNotEmpty()) {
            """<details class="gz-source-meta"><summary>$head<span class="gz-source-more">原简介 ▾</span></summary><div class="gz-source-body">${rows.joinToString("")}</div></details>"""
        } else {
            """<div class="gz-source-meta">$head</div>"""
        }
        return SourceMetaSplit(true, block, lines.drop(end).joinToString("\n"))
    }

    private fun safeHex(candidate: String, fallback: String): String =
        if (hexColorRegex.matches(candidate)) candidate else fallback

    private fun wrapReaderDocument(
        title: String,
        metaHtml: String,
        bodyHtml: String,
        theme: ReaderThemeOptions,
    ): String {
        val bg = safeHex(theme.bgHex, if (theme.dark) "#111417" else "#FAFBFC")
        val card = safeHex(theme.cardHex, if (theme.dark) "#1B2026" else "#FFFFFF")
        val fg = safeHex(theme.fgHex, if (theme.dark) "#E8ECEF" else "#181C20")
        val muted = safeHex(theme.mutedHex, if (theme.dark) "#9AA5B1" else "#5F6B7A")
        val border = safeHex(theme.borderHex, if (theme.dark) "#2B323B" else "#E3E8EE")
        val code = safeHex(theme.codeHex, if (theme.dark) "#161B22" else "#F2F5F8")
        val accent = safeHex(theme.accentHex, if (theme.dark) "#A8C7FF" else "#245FCC")

        val cleanOrigin = theme.serverOrigin.trim().trimEnd('/')
        val imgSrc = if (cleanOrigin.isNotEmpty()) {
            "'self' data: ${escapeHtml(cleanOrigin)} $LOCAL_READER_ORIGIN"
        } else {
            "'self' data: $LOCAL_READER_ORIGIN"
        }
        val colorScheme = if (theme.dark) "dark" else "light"
        val topPad = 12 + theme.safeTopPx.coerceAtLeast(0)
        val bottomPad = 40 + theme.safeBottomPx.coerceAtLeast(0)

        return """<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="color-scheme" content="$colorScheme" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2,viewport-fit=cover" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src $imgSrc;" />
<style>
  :root {
    --gz-bg: $bg; --gz-card: $card; --gz-fg: $fg;
    --gz-muted: $muted; --gz-border: $border; --gz-code: $code; --gz-accent: $accent;
  }
  * { box-sizing: border-box; }
  html, body { background: var(--gz-bg); }
  body { margin: 0; padding: ${topPad}px 16px ${bottomPad}px; color: var(--gz-fg);
    font-family: -apple-system, BlinkMacSystemFont, "Noto Sans SC", "Roboto", sans-serif;
    font-size: 16px; line-height: 1.75; word-break: break-word; }
  h1 { font-size: 22px; line-height: 1.35; margin: 0 0 10px; }
  h2 { font-size: 19px; margin: 22px 0 8px; }
  h3, h4 { font-size: 17px; margin: 18px 0 6px; }
  .meta { font-size: 12px; color: var(--gz-muted); margin-bottom: 14px; display: flex; flex-wrap: wrap; gap: 6px; }
  .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; background: var(--gz-card); border: 1px solid var(--gz-border); }
  .badge-t1, .badge-action { color: var(--gz-accent); border-color: var(--gz-accent); }
  .box { background: var(--gz-card); border: 1px solid var(--gz-border); border-radius: 14px; padding: 12px 14px; margin: 12px 0 16px; }
  .box-title { font-size: 12px; font-weight: 600; color: var(--gz-accent); margin-bottom: 6px; }
  .gz-note-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 6px; }
  .gz-note-head .box-title { margin-bottom: 0; }
  .gz-note-btn { display: inline-block; padding: 1px 10px; border-radius: 999px; border: 1px solid var(--gz-border); background: var(--gz-code); color: var(--gz-accent); font-size: 12px; line-height: 1.6; }
  .gz-note-empty { display: block; margin: 0 0 14px; padding: 8px 12px; border: 1px dashed var(--gz-border); border-radius: 10px; color: var(--gz-muted); font-size: 13px; }
  details.gz-source-meta, div.gz-source-meta { margin: 0 0 14px; padding: 8px 12px; background: var(--gz-card); border: 1px solid var(--gz-border); border-radius: 10px; font-size: 13px; line-height: 1.6; color: var(--gz-muted); }
  details.gz-source-meta summary { display: flex; align-items: center; justify-content: space-between; gap: 8px; cursor: pointer; list-style: none; }
  details.gz-source-meta summary::-webkit-details-marker { display: none; }
  .gz-source-head { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .gz-source-more { flex-shrink: 0; color: var(--gz-accent); font-size: 12px; }
  .gz-source-body { margin-top: 8px; padding-top: 8px; border-top: 1px solid var(--gz-border); }
  .gz-source-row { margin: 0 0 6px; font-size: 13px; }
  .gz-source-key { display: inline-block; margin-right: 8px; color: var(--gz-fg); font-weight: 600; }
  p { margin: 0 0 12px; }
  ul, ol { padding-left: 22px; margin: 0 0 12px; }
  li { margin: 4px 0; }
  blockquote { margin: 12px 0; padding: 8px 12px; border-left: 3px solid var(--gz-accent); background: var(--gz-card); color: var(--gz-muted); border-radius: 0 10px 10px 0; }
  pre { background: var(--gz-code); border: 1px solid var(--gz-border); border-radius: 10px; padding: 12px; overflow-x: auto; font-size: 13px; line-height: 1.55; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; background: var(--gz-code); padding: 1px 5px; border-radius: 5px; font-size: 13px; }
  pre code { background: transparent; padding: 0; }
  a { color: var(--gz-accent); text-decoration: none; }
  .gz-wikilink { display: inline-block; padding: 1px 8px; margin: 1px 2px; border-radius: 6px; background: var(--gz-code); color: var(--gz-accent); font-size: 14px; font-weight: 500; border: 1px solid var(--gz-border); }
  .gz-table-wrap { width: 100%; overflow-x: auto; margin: 12px 0 16px; border: 1px solid var(--gz-border); border-radius: 10px; }
  table { width: 100%; border-collapse: collapse; font-size: 14px; line-height: 1.55; }
  th, td { padding: 8px 10px; border-bottom: 1px solid var(--gz-border); vertical-align: top; }
  th { background: var(--gz-card); font-weight: 600; }
  tr:last-child td { border-bottom: none; }
  details.gz-transcript summary { cursor: pointer; margin-bottom: 0; }
  details.gz-transcript[open] summary { margin-bottom: 10px; padding-bottom: 8px; border-bottom: 1px solid var(--gz-border); }
  .gz-backlinks-list { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 6px; }
  hr { border: none; border-top: 1px solid var(--gz-border); margin: 18px 0; }
  .gz-img { margin: 12px 0; text-align: center; }
  .gz-img img { max-width: 100%; border-radius: 10px; display: block; margin: 0 auto; }
  .gz-img figcaption, .gz-img-placeholder { font-size: 12px; color: var(--gz-muted); margin-top: 4px; }
</style>
</head>
<body>
<h1>${escapeHtml(title.ifBlank { "无标题" })}</h1>
$metaHtml
$bodyHtml
</body>
</html>"""
    }

    fun renderItemReaderHtml(
        item: SyncItem,
        collectionName: String,
        tagNames: List<String>,
        theme: ReaderThemeOptions,
    ): String {
        val tier = SyncDomain.sourceTierOf(item)
        val badges = ArrayList<String>()
        badges.add("""<span class="badge ${if (tier == SourceTier.T1) "badge-t1" else ""}">${escapeHtml(SyncDomain.sourceTierLabel(item))}</span>""")
        val plat = SyncDomain.platformLabel(item.platform, item.itemType)
        if (plat.isNotEmpty()) badges.add("""<span class="badge">${escapeHtml(plat)}</span>""")
        if (item.isPinned) badges.add("""<span class="badge badge-t1">已置顶</span>""")
        if (item.status == "archived") badges.add("""<span class="badge">已归档</span>""")
        if (collectionName.isNotEmpty()) {
            badges.add(
                if (theme.interactiveActions) {
                    """<a class="badge badge-action" href="${ACTION_LINK_PREFIX}collection">${escapeHtml(collectionName)} ▾</a>"""
                } else {
                    """<span class="badge">${escapeHtml(collectionName)}</span>"""
                },
            )
        }
        for (tag in tagNames) {
            badges.add("""<span class="badge">#${escapeHtml(tag)}</span>""")
        }
        val metaHtml = """<div class="meta">${badges.joinToString("")}</div>"""

        val parts = ArrayList<String>()
        if (item.userNote.isNotBlank()) {
            val actionHtml = if (theme.interactiveActions) {
                """<a class="gz-note-btn" href="${ACTION_LINK_PREFIX}edit-note">编辑</a>"""
            } else {
                ""
            }
            parts.add(
                """<div class="box"><div class="gz-note-head"><span class="box-title">个人批注</span>$actionHtml</div>${markdownToSafeHtml(item.userNote, theme.serverOrigin)}</div>""",
            )
        } else if (theme.interactiveActions) {
            parts.add("""<a class="gz-note-empty" href="${ACTION_LINK_PREFIX}edit-note">+ 写点个人批注</a>""")
        }

        if (!item.summary.isNullOrBlank()) {
            parts.add("""<div class="box"><div class="box-title">AI 摘要</div>${markdownToSafeHtml(item.summary, theme.serverOrigin)}</div>""")
        }

        val hasContent = item.content.isNotBlank()
        val hasTranscript = !item.transcript.isNullOrBlank()
        val mainBody = when {
            hasContent -> item.content
            hasTranscript -> item.transcript.orEmpty()
            else -> "暂无正文内容"
        }
        if (hasContent) {
            val split = splitLeadingSourceMeta(mainBody, item.title, theme.serverOrigin)
            if (split.matched) {
                parts.add(split.html)
                if (split.rest.isNotBlank()) parts.add(markdownToSafeHtml(split.rest, theme.serverOrigin))
            } else {
                parts.add(markdownToSafeHtml(mainBody, theme.serverOrigin))
            }
        } else {
            parts.add(markdownToSafeHtml(mainBody, theme.serverOrigin))
        }

        if (hasContent && hasTranscript && item.transcript.orEmpty().trim() != item.content.trim()) {
            val rawTr = item.transcript.orEmpty().trim()
            parts.add(
                """<details class="box gz-transcript"><summary class="box-title">原始文字稿 / 音视频转写（${rawTr.length} 字 · 点击展开）</summary>${markdownToSafeHtml(rawTr, theme.serverOrigin)}</details>""",
            )
        }

        return wrapReaderDocument(item.title.ifBlank { "无标题" }, metaHtml, parts.joinToString("\n"), theme)
    }

    fun renderWikiReaderHtml(
        page: SyncWikiPage,
        theme: ReaderThemeOptions,
        backlinks: List<SyncWikiPage> = emptyList(),
        sourceItems: List<SyncItem> = emptyList(),
    ): String = renderWikiReaderHtmlWithLinks(
        page = page,
        theme = theme,
        backlinks = backlinks.map { SyncEntityLink(id = it.id, title = it.title.ifBlank { it.id }) },
        sourceItems = sourceItems.map { SyncEntityLink(id = it.id, title = it.title) },
    )

    fun renderWikiReaderHtmlWithLinks(
        page: SyncWikiPage,
        theme: ReaderThemeOptions,
        backlinks: List<SyncEntityLink> = emptyList(),
        sourceItems: List<SyncEntityLink> = emptyList(),
    ): String {
        val aliases = SyncDomain.parseWikiAliases(page.aliasesJson)
        val badges = ArrayList<String>()
        badges.add("""<span class="badge badge-t1">知识 Wiki</span>""")
        val kind = SyncDomain.wikiKindLabel(page.kind)
        if (kind.isNotEmpty()) badges.add("""<span class="badge">${escapeHtml(kind)}</span>""")
        if (aliases.isNotEmpty()) badges.add("""<span class="badge">别名：${escapeHtml(aliases.joinToString(" / "))}</span>""")
        val metaHtml = """<div class="meta">${badges.joinToString("")}</div>"""

        val parts = ArrayList<String>()
        if (!page.summary.isNullOrBlank()) {
            parts.add("""<div class="box"><div class="box-title">词条摘要</div>${markdownToSafeHtml(page.summary, theme.serverOrigin)}</div>""")
        }
        parts.add(markdownToSafeHtml(page.body.ifBlank { "暂无词条正文" }, theme.serverOrigin))

        if (sourceItems.isNotEmpty()) {
            val links = sourceItems.joinToString("") { si ->
                """<a class="gz-wikilink" href="$ITEM_LINK_PREFIX${urlEncode(si.id)}">${escapeHtml(si.title.ifBlank { "无标题" })}</a>"""
            }
            parts.add("""<div class="box"><div class="box-title">来源条目 · 编译自以下记录（${sourceItems.size}）</div><div class="gz-backlinks-list">$links</div></div>""")
        }
        if (backlinks.isNotEmpty()) {
            val links = backlinks.joinToString("") { bp ->
                val t = bp.title.ifBlank { bp.id }
                """<a class="gz-wikilink" href="$WIKI_LINK_PREFIX${urlEncode(t)}">${escapeHtml(t)}</a>"""
            }
            parts.add("""<div class="box"><div class="box-title">双向链接 · 引用本词条的 Wiki（${backlinks.size}）</div><div class="gz-backlinks-list">$links</div></div>""")
        }

        return wrapReaderDocument(page.title.ifBlank { "Wiki 词条" }, metaHtml, parts.joinToString("\n"), theme)
    }

    fun prepareThemedReadingHtml(rawHtml: String, serverOrigin: String): String {
        val trimmed = rawHtml.trim()
        if (trimmed.isEmpty()) return ""
        val mediaBase = mediaOriginOf(serverOrigin)
        return localImageRegex.replace(trimmed, "$mediaBase/api/media/images/$1")
    }

    /** 将服务端 themedReading:get 响应拼装为无脚本安全 HTML（兼容 v1/v2 整页与 v3 page.design）。 */
    fun renderThemedReadingDocument(res: ThemedReadingResponse, theme: ReaderThemeOptions): String {
        if (res.document.isNotBlank()) {
            return prepareThemedReadingHtml(res.document, theme.serverOrigin)
        }
        val design = res.page?.design ?: return ""
        if (design.html.isBlank()) return ""

        val cleanOrigin = theme.serverOrigin.trim().trimEnd('/')
        val mediaBase = mediaOriginOf(cleanOrigin)
        val assetMap = LinkedHashMap<String, String>()
        for (asset in res.page.assets + design.assets) {
            if (asset.id.isNotEmpty() && asset.status == "ready" && safeFileNameRegex.matches(asset.fileName)) {
                assetMap[asset.id] = "$mediaBase/api/media/images/${asset.fileName}"
            }
        }

        var body = design.html
            .replace(scriptBlockRegex, "")
            .replace(inlineEventRegex, "")
            .replace(hiddenAttrRegex, "$1")
            .replace(detailsTagRegex, "<details open")

        body = imgTagRegex.replace(body) { match ->
            val tag = match.value
            val assetMatch = dataThemeAssetRegex.find(tag) ?: return@replace tag
            val assetId = assetMatch.groupValues[1].ifEmpty { assetMatch.groupValues[2] }
            val url = assetMap[assetId] ?: return@replace tag
            if (imgSrcAttrRegex.containsMatchIn(tag)) {
                imgSrcAttrRegex.replaceFirst(tag, """src="${escapeHtml(url)}"""")
            } else {
                tag.replaceFirst(Regex("^<img\\b", RegexOption.IGNORE_CASE), """<img src="${escapeHtml(url)}"""")
            }
        }
        body = prepareThemedReadingHtml(body, cleanOrigin)

        val safeCss = design.css.replace("</style", "<\\/style", ignoreCase = true)
        val colorScheme = if (theme.dark) "dark" else "light"
        val bg = safeHex(theme.bgHex, if (theme.dark) "#11151b" else "#fafafa")
        val fg = safeHex(theme.fgHex, if (theme.dark) "#e7eaf0" else "#20242b")
        val imgSrc = if (cleanOrigin.isNotEmpty()) {
            "'self' data: ${escapeHtml(cleanOrigin)} $LOCAL_READER_ORIGIN"
        } else {
            "'self' data: $LOCAL_READER_ORIGIN"
        }
        val topPad = 12 + theme.safeTopPx.coerceAtLeast(0)
        val bottomPad = 40 + theme.safeBottomPx.coerceAtLeast(0)

        return """<!DOCTYPE html>
<html lang="zh-CN"${if (theme.dark) """ data-theme="dark"""" else ""}>
<head>
<meta charset="utf-8" />
<meta name="color-scheme" content="$colorScheme" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2,viewport-fit=cover" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src $imgSrc;" />
<style>
*{box-sizing:border-box}
:root,html{color-scheme:$colorScheme;--theme-surface:$bg;--theme-text:$fg}
html,body{background:var(--theme-surface)}
body{margin:0;color:var(--theme-text);font:16px/1.75 -apple-system,BlinkMacSystemFont,"Noto Sans SC","Roboto",sans-serif;overflow-wrap:anywhere}
main{max-width:980px;margin:auto;padding:${topPad}px 14px ${bottomPad}px}
img,svg,canvas{max-width:100%}
img{height:auto;border-radius:10px}
table{display:block;overflow-x:auto}
pre{overflow:auto}
a{color:inherit;text-underline-offset:4px}
$safeCss
</style>
</head>
<body class="gz-reading-components">
$body
</body>
</html>"""
    }
}
