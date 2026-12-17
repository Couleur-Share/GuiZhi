package com.guizhi.core.model

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive

/** 归知 2.0 混合采集模型与端侧抓取路由契约（与鸿蒙 ClientCaptureRouter.ts & server_capture.go 严格对齐）。 */

data class MixedInputSplit(
    val urls: List<String> = emptyList(),
    val userNote: String = "",
    val textOnly: String = "",
)

data class HighRiskRoute(
    val highRisk: Boolean = false,
    val platform: String = "",
    val label: String = "",
    val mustClientCapture: Boolean = false,
    val desktopUa: Boolean = false,
)

data class HighRiskCaptureTarget(
    val url: String,
    val platform: String,
    val label: String,
    val userNote: String,
)

@Serializable
data class ClientPayloadRequest(
    val url: String,
    val originUrl: String = "",
    val platform: String = "",
    val html: String = "",
    val ssrJson: String = "",
    val title: String = "",
    val userNote: String = "",
    val collectionId: String = "",
    val tagNames: List<String> = emptyList(),
)

@Serializable
data class ClientPayloadResponse(
    val ok: Boolean = false,
    val duplicate: Boolean = false,
    val taskId: String? = null,
    val itemId: String? = null,
    val status: String? = null,
)

data class RawWebExtract(
    val url: String = "",
    val title: String = "",
    val html: String = "",
    val ssrJson: String = "",
)

@Serializable
data class ImportEnqueueInput(
    val kind: String = "url",
    val input: String,
    val userNote: String? = null,
    val collectionId: String? = null,
)

@Serializable
data class ImportTaskReceipt(
    val id: String = "",
    val status: String = "",
)

@Serializable
data class ManualNoteInput(
    val title: String,
    val content: String,
    val userNote: String? = null,
    val collectionId: String? = null,
    val sourceOrigin: String = "manual",
)

@Serializable
data class ServerImportTask(
    val id: String = "",
    val sourceKind: String = "",
    val sourceInput: String = "",
    val displayName: String = "",
    val status: String = "",
    val stage: String = "",
    val error: String = "",
    val warning: String = "",
    val resultItemId: String = "",
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
)

@Serializable
data class ServerImportPage(
    val entries: List<ServerImportTask> = emptyList(),
    val active: List<ServerImportTask> = emptyList(),
    val total: Int = 0,
)

object CaptureRouter {
    const val MAX_CLIENT_HTML_CHARS = 4 * 1024 * 1024
    const val MAX_CLIENT_SSR_CHARS = 2 * 1024 * 1024
    const val MAX_CLIENT_TITLE_CHARS = 500
    const val MAX_CLIENT_NOTE_CHARS = 20_000

    const val CLIENT_DESKTOP_USER_AGENT: String =
        "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

    /**
     * 注入应用内 WebView 的只读载荷抽取脚本（不绕过验证码、不自动化点击，仅读取当前已加载 DOM 与 SSR 数据）。
     */
    const val CLIENT_EXTRACT_SCRIPT: String = """(function(){
  try {
    var ssr = '';
    var candidates = [
      window.__INITIAL_STATE__,
      window._ROUTER_DATA,
      window.__NEXT_DATA__,
      window.__INITIAL_SSR_STATE__
    ];
    for (var i = 0; i < candidates.length; i++) {
      if (candidates[i] && typeof candidates[i] === 'object') {
        try {
          var serialized = JSON.stringify(candidates[i]);
          if (serialized && serialized.length > 2) { ssr = serialized; break; }
        } catch (e) {}
      }
    }
    var html = document.documentElement ? document.documentElement.outerHTML : '';
    return JSON.stringify({
      url: String(location.href || ''),
      title: String(document.title || ''),
      html: html,
      ssrJson: ssr
    });
  } catch (err) {
    return JSON.stringify({ error: String(err && err.message ? err.message : err) });
  }
})();"""

    private data class HighRiskRule(
        val suffix: String,
        val platform: String,
        val label: String,
        val mustClientCapture: Boolean,
        val desktopUa: Boolean,
    )

    private val highRiskRules = listOf(
        HighRiskRule("xiaohongshu.com", "xiaohongshu", "小红书", mustClientCapture = true, desktopUa = true),
        HighRiskRule("xhslink.com", "xiaohongshu", "小红书", mustClientCapture = true, desktopUa = true),
        HighRiskRule("xhslink.cn", "xiaohongshu", "小红书", mustClientCapture = true, desktopUa = true),
        HighRiskRule("douyin.com", "douyin", "抖音", mustClientCapture = true, desktopUa = true),
        HighRiskRule("iesdouyin.com", "douyin", "抖音", mustClientCapture = true, desktopUa = true),
        HighRiskRule("mp.weixin.qq.com", "wechat", "微信公众号", mustClientCapture = false, desktopUa = false),
        HighRiskRule("bilibili.com", "bilibili", "B 站", mustClientCapture = false, desktopUa = false),
        HighRiskRule("b23.tv", "bilibili", "B 站", mustClientCapture = false, desktopUa = false),
        HighRiskRule("v2ex.com", "v2ex", "V2EX", mustClientCapture = false, desktopUa = false),
        HighRiskRule("linux.do", "linuxdo", "LINUX DO", mustClientCapture = false, desktopUa = false),
        HighRiskRule("zhihu.com", "zhihu", "知乎", mustClientCapture = false, desktopUa = false),
    )

    private val shareRedirectHosts = setOf("v.douyin.com", "xhslink.com", "xhslink.cn")
    private val hostRegex = Regex("^https?://([^/?#]+)", RegexOption.IGNORE_CASE)
    private val httpUrlRegex = Regex("https?://[^\\s<>\"'`\\u3000-\\u303F\\uFF00-\\uFFEF]+", RegexOption.IGNORE_CASE)
    private val trailingPunctRegex = Regex("[.,;:!?)\\]}]+$")
    private val shareBoilerplatePatterns = listOf(
        Regex("复制(打开|此链接|此消息|本条信息|这段内容|整段)"),
        Regex("打开\\s*【?(抖音|小红书|Dou音|快手|微博|哔哩哔哩|B站|bilibili)】?\\s*(App\\s*查看|搜索\\s*[，,]?\\s*直接观看|[，,]\\s*看看\\s*【)", RegexOption.IGNORE_CASE),
        Regex("😆\\s*[A-Za-z0-9]{6,}\\s*😆"),
        Regex("【[^】]*[-|｜丨—]\\s*(哔哩哔哩|小红书|bilibili)[^】]*】", RegexOption.IGNORE_CASE),
    )
    private val shareBoilerplateTail = Regex("(?:\\d+\\.\\d+\\s+)?复制(?:打开|此链接|此消息|本条信息|这段内容|整段)")
    private val cjkRegex = Regex("[\\u4e00-\\u9fff]")
    private val residueHintRegex = Regex("[@:/0-9]")
    private val residueTokenRegex = Regex("^[A-Za-z0-9:@./_-]+$")
    private val inlineSpaceRegex = Regex("[ \\t\\u3000]+")
    private val multiNewlineRegex = Regex("\\n{3,}")
    private val httpPrefixRegex = Regex("^https?://", RegexOption.IGNORE_CASE)
    private val json = Json { ignoreUnknownKeys = true }

    fun extractHost(rawUrl: String): String {
        val m = hostRegex.find(rawUrl.trim()) ?: return ""
        var host = m.groupValues[1].lowercase()
        val at = host.lastIndexOf('@')
        if (at >= 0) host = host.substring(at + 1)
        val colon = host.lastIndexOf(':')
        if (colon >= 0) host = host.substring(0, colon)
        return host
    }

    fun isShareRedirectHost(rawUrl: String): Boolean =
        extractHost(rawUrl) in shareRedirectHosts

    fun detectHighRiskRoute(rawUrl: String): HighRiskRoute {
        val host = extractHost(rawUrl)
        if (host.isEmpty()) return HighRiskRoute()
        for (rule in highRiskRules) {
            if (host == rule.suffix || host.endsWith(".${rule.suffix}")) {
                return HighRiskRoute(
                    highRisk = true,
                    platform = rule.platform,
                    label = rule.label,
                    mustClientCapture = rule.mustClientCapture,
                    desktopUa = rule.desktopUa,
                )
            }
        }
        return HighRiskRoute()
    }

    private fun matchesShareBoilerplate(line: String): Boolean =
        shareBoilerplatePatterns.any { it.containsMatchIn(line) }

    private fun isShareResidue(line: String): Boolean {
        if (line.isEmpty() || line.length > 40 || cjkRegex.containsMatchIn(line)) return false
        if (!residueHintRegex.containsMatchIn(line)) return false
        return line.split(' ').all { it.isEmpty() || residueTokenRegex.matches(it) }
    }

    /** 逐行剥离平台分享口令模板，仅保留用户自己写的文字；与 server_capture.go 同口径。 */
    fun stripShareBoilerplateNote(rawNote: String): String {
        val lines = rawNote.split('\n', '\r')
        val kept = ArrayList<String>()
        var afterTemplate = false
        for (rawLine in lines) {
            var line = rawLine.replace(inlineSpaceRegex, " ").trim()
            if (line.isEmpty()) {
                kept.add("")
                afterTemplate = false
                continue
            }
            var hit = false
            val tail = shareBoilerplateTail.find(line)
            if (tail != null) {
                line = line.substring(0, tail.range.first).trim()
                hit = true
            } else if (matchesShareBoilerplate(line)) {
                line = ""
                hit = true
            }
            if (hit) {
                if (line.isNotEmpty() && (matchesShareBoilerplate(line) || isShareResidue(line))) {
                    line = ""
                }
                afterTemplate = true
            } else if (afterTemplate && isShareResidue(line)) {
                line = ""
            } else {
                afterTemplate = false
            }
            if (line.isNotEmpty()) kept.add(line)
        }
        return kept.joinToString("\n").replace(multiNewlineRegex, "\n\n").trim()
    }

    /** 拆分「文字 + 链接」混合输入：mode == "text" 按纯笔记保存；否则抽取去重链接并保留剥离口令后的 userNote。 */
    fun splitMixedInput(raw: String, mode: String = "auto"): MixedInputSplit {
        val text = raw.trim()
        if (text.isEmpty()) return MixedInputSplit()
        if (mode == "text") return MixedInputSplit(textOnly = text)

        val urls = LinkedHashSet<String>()
        for (match in httpUrlRegex.findAll(text)) {
            val clean = match.value.replace(trailingPunctRegex, "")
            if (clean.isNotEmpty()) urls.add(clean)
        }
        if (urls.isEmpty()) return MixedInputSplit(textOnly = text)

        var remainder = text
        for (u in urls) {
            remainder = remainder.replace(u, " ")
        }
        return MixedInputSplit(
            urls = urls.toList(),
            userNote = stripShareBoilerplateNote(remainder),
        )
    }

    fun findMustClientCaptureTarget(raw: String, mode: String = "auto"): HighRiskCaptureTarget? {
        val split = splitMixedInput(raw, mode)
        if (split.urls.size != 1) return null
        val url = split.urls[0]
        val route = detectHighRiskRoute(url)
        if (!route.mustClientCapture) return null
        return HighRiskCaptureTarget(
            url = url,
            platform = route.platform,
            label = route.label,
            userNote = split.userNote,
        )
    }

    /** 解析 WebView evaluateJavascript 返回的 JSON 字符串（处理外层双引号转义）。 */
    fun parseWebExtractResult(jsReturnValue: String): RawWebExtract {
        var raw = jsReturnValue.trim()
        if (raw.startsWith("\"") && raw.endsWith("\"")) {
            runCatching { json.decodeFromString<String>(raw) }.getOrNull()?.let { raw = it }
        }
        val obj = runCatching { json.parseToJsonElement(raw) as? JsonObject }.getOrNull()
            ?: throw IllegalArgumentException("未能解析页面提取结果，请等待页面加载完成后重试")
        val err = obj["error"]?.jsonPrimitive?.contentOrNull
        if (!err.isNullOrBlank()) {
            throw IllegalArgumentException("页面提取失败：$err")
        }
        return RawWebExtract(
            url = obj["url"]?.jsonPrimitive?.contentOrNull.orEmpty(),
            title = obj["title"]?.jsonPrimitive?.contentOrNull.orEmpty(),
            html = obj["html"]?.jsonPrimitive?.contentOrNull.orEmpty(),
            ssrJson = obj["ssrJson"]?.jsonPrimitive?.contentOrNull.orEmpty(),
        )
    }

    fun buildClientPayloadRequest(
        fallbackUrl: String,
        extract: RawWebExtract,
        userNote: String = "",
        collectionId: String = "",
        tagNames: List<String> = emptyList(),
    ): ClientPayloadRequest {
        val finalUrl = extract.url.ifBlank { fallbackUrl }.trim()
        if (!httpPrefixRegex.containsMatchIn(finalUrl)) {
            throw IllegalArgumentException("提取的页面地址无效，请确认已打开目标网页")
        }
        val html = extract.html.take(MAX_CLIENT_HTML_CHARS)
        var ssrJson = extract.ssrJson.trim()
        if (ssrJson.length > MAX_CLIENT_SSR_CHARS) {
            ssrJson = ""
        } else if (ssrJson.isNotEmpty()) {
            val valid = runCatching { json.parseToJsonElement(ssrJson) }.isSuccess
            if (!valid) ssrJson = ""
        }
        if (html.isBlank() && ssrJson.isEmpty()) {
            throw IllegalArgumentException("页面正文与数据均为空，请确认页面已加载完成")
        }
        val route = detectHighRiskRoute(finalUrl)
        val cleanTags = tagNames.asSequence()
            .map { it.trim().take(64) }
            .filter { it.isNotEmpty() }
            .distinct()
            .take(20)
            .toList()
        val origin = fallbackUrl.trim()
        return ClientPayloadRequest(
            url = finalUrl,
            originUrl = if (httpPrefixRegex.containsMatchIn(origin)) origin else "",
            platform = route.platform,
            html = html,
            ssrJson = ssrJson,
            title = extract.title.trim().take(MAX_CLIENT_TITLE_CHARS),
            userNote = stripShareBoilerplateNote(userNote).take(MAX_CLIENT_NOTE_CHARS),
            collectionId = collectionId.trim(),
            tagNames = cleanTags,
        )
    }

    fun deriveNoteTitle(text: String): String {
        val firstLine = text.lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() }.orEmpty()
        return firstLine.removePrefix("#").trim().take(60).ifEmpty { "随手笔记" }
    }
}
