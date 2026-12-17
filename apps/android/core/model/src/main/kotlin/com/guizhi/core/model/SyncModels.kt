package com.guizhi.core.model

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlin.math.max

/** /api/auth/me 响应体，与 apps/desktop-go/server_http.go 对齐。 */
@Serializable
data class AuthMeResult(
    val ok: Boolean = false,
    val authenticated: Boolean = false,
    val kind: String = "",
    val version: String = "",
    val deviceId: String? = null,
    val masterKeyConfigured: Boolean? = null,
)

/** 增量同步条目，与 apps/desktop-go/server_sync.go 严格对齐。 */
@Serializable
data class SyncItem(
    val id: String,
    val title: String = "",
    val content: String = "",
    val summary: String? = null,
    val transcript: String? = null,
    val itemType: String = "article",
    val status: String = "active",
    val collectionId: String? = null,
    val isFavorite: Boolean = false,
    val isPinned: Boolean = false,
    val reviewStatus: String? = null,
    val userNote: String = "",
    val sourceOrigin: String = "capture",
    val deletedAt: Long? = null,
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
    val sourceUri: String? = null,
    val platform: String? = null,
    val tagIds: List<String> = emptyList(),
)

@Serializable
data class SyncCollection(
    val id: String,
    val name: String,
    val icon: String? = null,
    val sortOrder: Int = 0,
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
)

@Serializable
data class SyncTag(
    val id: String,
    val name: String,
    val colorKey: String? = null,
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
)

@Serializable
data class SyncTombstone(
    val entityType: String,
    val entityId: String,
    val deletedAt: Long = 0L,
)

@Serializable
data class SyncWikiPage(
    val id: String,
    val title: String = "",
    val kind: String = "",
    val summary: String? = null,
    val body: String = "",
    val aliasesJson: String? = null,
    val generatedAt: Long? = null,
    val manualEditedAt: Long? = null,
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
    val sourceItemIds: List<String> = emptyList(),
)

/** 知识库列表轻量投影模型（不含正文与转写大字段，避免列表滑动与筛选时主线程/内存抖动）。 */
@Serializable
data class SyncItemSummary(
    val id: String,
    val title: String = "",
    val previewExcerpt: String = "",
    val itemType: String = "article",
    val status: String = "active",
    val collectionId: String? = null,
    val isFavorite: Boolean = false,
    val isPinned: Boolean = false,
    val reviewStatus: String? = null,
    val userNote: String = "",
    val sourceOrigin: String = "capture",
    val deletedAt: Long? = null,
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
    val sourceUri: String? = null,
    val platform: String? = null,
    val tagIds: List<String> = emptyList(),
)

/** Wiki 列表轻量投影模型（不含完整词条正文）。 */
@Serializable
data class SyncWikiSummary(
    val id: String,
    val title: String = "",
    val kind: String = "",
    val previewExcerpt: String = "",
    val aliasesJson: String? = null,
    val updatedAt: Long = 0L,
    val sourceItemCount: Int = 0,
)

/** 详情页轻量引用链接（仅包含 ID 与标题，用于来源条目与双向链接）。 */
@Serializable
data class SyncEntityLink(
    val id: String,
    val title: String,
)

@Serializable
data class SyncItemsResponse(
    val ok: Boolean = false,
    val type: String = "items",
    val since: Long = 0L,
    val serverTime: Long = 0L,
    val hasMore: Boolean = false,
    val nextSince: Long = 0L,
    val nextAfter: String = "",
    val items: List<SyncItem> = emptyList(),
    val collections: List<SyncCollection>? = null,
    val tags: List<SyncTag>? = null,
    val tombstones: List<SyncTombstone>? = null,
    val catalogTruncated: Boolean = false,
)

@Serializable
data class SyncWikiResponse(
    val ok: Boolean = false,
    val type: String = "wiki",
    val since: Long = 0L,
    val serverTime: Long = 0L,
    val hasMore: Boolean = false,
    val nextSince: Long = 0L,
    val nextAfter: String = "",
    val wikiPages: List<SyncWikiPage> = emptyList(),
)

/** 知识库列表筛选条件，与鸿蒙 LibraryFilter 同口径。 */
enum class LibraryQuickFilter(val label: String) {
    All("全部"),
    Tier1("个人真知"),
    StaleUnreviewed("待整理"),
    Favorites("收藏"),
    Uncategorized("未归合集"),
    Archived("已归档"),
}

data class LibraryFilter(
    val query: String = "",
    val quick: LibraryQuickFilter = LibraryQuickFilter.All,
    val collectionId: String = "",
    val tagId: String = "",
)

object SyncDomain {
    private const val PREVIEW_SCAN_CHARS = 4000
    private const val DAY_MS = 24L * 60L * 60L * 1000L
    private val json = Json { ignoreUnknownKeys = true }

    private val fencedCodeRegex = Regex("```[\\s\\S]*?(```|$)")
    private val imageMarkdownRegex = Regex("!\\[[^\\]]*\\]\\([^)]*\\)")
    private val linkMarkdownRegex = Regex("\\[([^\\]]*)\\]\\([^)]*\\)")
    private val bareUrlRegex = Regex("https?://\\S+", RegexOption.IGNORE_CASE)
    private val hrLineRegex = Regex("^\\s*---+\\s*$")
    private val mdPrefixRegex = Regex("^\\s*(#{1,6}|>+|-|\\*)\\s*")
    private val mdInlineRegex = Regex("(\\*\\*|`)")
    private val metaHeaderRegex = Regex("^(平台|站点|来源|原文链接|原文|发布时间|时长)\\s*[：:]")
    private val bodyLabelRegex = Regex("^(简介|主帖|正文)\\s*[：:]\\s*")
    private val multiSpaceRegex = Regex("\\s+")

    fun sourceTierOf(item: SyncItem): SourceTier =
        sourceTierOf(item.sourceOrigin, item.userNote)

    fun sourceTierOf(item: SyncItemSummary): SourceTier =
        sourceTierOf(item.sourceOrigin, item.userNote)

    fun sourceTierOf(sourceOrigin: String, userNote: String): SourceTier {
        if (sourceOrigin == "manual" || sourceOrigin == "agent") return SourceTier.T1
        if (userNote.isNotBlank()) return SourceTier.T1
        return SourceTier.T3
    }

    fun sourceTierLabel(item: SyncItem): String =
        sourceTierLabel(item.sourceOrigin, item.userNote)

    fun sourceTierLabel(item: SyncItemSummary): String =
        sourceTierLabel(item.sourceOrigin, item.userNote)

    fun sourceTierLabel(sourceOrigin: String, userNote: String): String = when {
        sourceOrigin == "manual" -> "个人笔记"
        sourceOrigin == "agent" -> "AI 笔记"
        userNote.isNotBlank() -> "已批注"
        else -> "剪藏"
    }

    fun platformLabel(platform: String?, itemType: String = ""): String {
        val key = platform.orEmpty().trim().lowercase()
        return when (key) {
            "douyin" -> "抖音"
            "bilibili" -> "B站"
            "wechat" -> "公众号"
            "xiaohongshu" -> "小红书"
            "youtube" -> "YouTube"
            "linuxdo" -> "Linux.do"
            "v2ex" -> "V2EX"
            "nodeseek" -> "NodeSeek"
            "twolibra" -> "2Libra"
            "appinn" -> "小众软件"
            "nga" -> "NGA"
            "github" -> "GitHub"
            "zhihu" -> "知乎"
            "twitter", "x" -> "X"
            "jike" -> "即刻"
            "podcast" -> "播客"
            "web" -> "网页"
            "" -> when (itemType.trim().lowercase()) {
                "note", "text" -> "笔记"
                "video" -> "视频"
                "audio" -> "音频"
                else -> ""
            }
            else -> platform.orEmpty().trim()
        }
    }

    fun wikiKindLabel(kind: String): String = when (kind.trim().lowercase()) {
        "concept" -> "概念"
        "topic" -> "主题"
        "entity" -> "实体"
        "comparison" -> "对比"
        "index" -> "索引"
        "log" -> "日志"
        "guide" -> "指南"
        "person" -> "人物"
        "project" -> "项目"
        else -> kind.trim()
    }

    fun isStaleUnreviewed(item: SyncItem, nowMs: Long = System.currentTimeMillis(), days: Int = 0): Boolean {
        if (item.deletedAt != null || item.status == "archived") return false
        if (item.sourceOrigin != "capture") return false
        if (item.userNote.isNotBlank()) return false
        if (!item.collectionId.isNullOrBlank()) return false
        if (item.isFavorite) return false
        if (days <= 0) return true
        return item.updatedAt > 0L && nowMs - item.updatedAt >= days * DAY_MS
    }

    fun isStaleUnreviewed(item: SyncItemSummary, nowMs: Long = System.currentTimeMillis(), days: Int = 0): Boolean {
        if (item.deletedAt != null || item.status == "archived") return false
        if (item.sourceOrigin != "capture") return false
        if (item.userNote.isNotBlank()) return false
        if (!item.collectionId.isNullOrBlank()) return false
        if (item.isFavorite) return false
        if (days <= 0) return true
        return item.updatedAt > 0L && nowMs - item.updatedAt >= days * DAY_MS
    }

    fun wikiPreviewExcerpt(summary: String?, body: String, maxChars: Int = 140): String {
        val raw = summary?.takeIf { it.isNotBlank() } ?: body
        val cleaned = cleanPreviewText(raw)
        if (cleaned.isEmpty()) return ""
        return if (cleaned.length > maxChars) "${cleaned.take(maxChars).trimEnd()}…" else cleaned
    }

    fun itemPreviewExcerpt(item: SyncItem, maxChars: Int = 120): String {
        if (item.userNote.isNotBlank()) return ""
        val sources = listOf(item.summary.orEmpty(), item.content, item.transcript.orEmpty())
        for (raw in sources) {
            val cleaned = cleanPreviewText(raw)
            if (cleaned.isEmpty()) continue
            return if (cleaned.length > maxChars) "${cleaned.take(maxChars).trimEnd()}…" else cleaned
        }
        return ""
    }

    private fun cleanPreviewText(raw: String): String {
        if (raw.isBlank()) return ""
        val lines = raw
            .take(PREVIEW_SCAN_CHARS)
            .replace(fencedCodeRegex, " ")
            .replace(imageMarkdownRegex, " ")
            .replace(linkMarkdownRegex, "$1")
            .replace(bareUrlRegex, " ")
            .split('\n', '\r')
        val body = ArrayList<String>()
        for (line in lines) {
            if (hrLineRegex.matches(line)) continue
            val trimmed = line.replace(mdPrefixRegex, "").replace(mdInlineRegex, "").trim()
            if (trimmed.isEmpty()) continue
            if (body.isEmpty() && metaHeaderRegex.containsMatchIn(trimmed)) continue
            body.add(trimmed.replace(bodyLabelRegex, ""))
        }
        return body.joinToString(" ").replace(multiSpaceRegex, " ").trim()
    }

    fun parseWikiAliases(aliasesJson: String?): List<String> {
        if (aliasesJson.isNullOrBlank()) return emptyList()
        return runCatching {
            val arr = json.parseToJsonElement(aliasesJson) as? JsonArray ?: return emptyList()
            arr.mapNotNull { it.jsonPrimitive.contentOrNull?.trim()?.takeIf(String::isNotEmpty) }
        }.getOrDefault(emptyList())
    }

    fun filterItems(
        items: List<SyncItem>,
        filter: LibraryFilter,
        nowMs: Long = System.currentTimeMillis(),
    ): List<SyncItem> {
        val needle = filter.query.trim().lowercase()
        return items.asSequence()
            .filter { it.deletedAt == null }
            .filter { item ->
                when (filter.quick) {
                    LibraryQuickFilter.All -> item.status != "archived"
                    LibraryQuickFilter.Tier1 -> item.status != "archived" && sourceTierOf(item) == SourceTier.T1
                    LibraryQuickFilter.StaleUnreviewed -> isStaleUnreviewed(item, nowMs)
                    LibraryQuickFilter.Favorites -> item.status != "archived" && item.isFavorite
                    LibraryQuickFilter.Uncategorized -> item.status != "archived" && item.collectionId.isNullOrBlank()
                    LibraryQuickFilter.Archived -> item.status == "archived"
                }
            }
            .filter { item ->
                filter.collectionId.isEmpty() || item.collectionId == filter.collectionId
            }
            .filter { item ->
                filter.tagId.isEmpty() || filter.tagId in item.tagIds
            }
            .filter { item ->
                needle.isEmpty() ||
                    item.title.lowercase().contains(needle) ||
                    item.userNote.lowercase().contains(needle) ||
                    item.summary.orEmpty().lowercase().contains(needle) ||
                    item.content.lowercase().contains(needle)
            }
            .sortedWith(compareByDescending<SyncItem> { it.isPinned }.thenByDescending { it.updatedAt })
            .toList()
    }

    fun filterWikiPages(pages: List<SyncWikiPage>, query: String): List<SyncWikiPage> {
        val needle = query.trim().lowercase()
        return pages.asSequence()
            .filter { page ->
                needle.isEmpty() ||
                    page.title.lowercase().contains(needle) ||
                    page.summary.orEmpty().lowercase().contains(needle) ||
                    parseWikiAliases(page.aliasesJson).any { it.lowercase().contains(needle) } ||
                    page.body.lowercase().contains(needle)
            }
            .sortedByDescending { it.updatedAt }
            .toList()
    }

    fun filterItemSummaries(
        items: List<SyncItemSummary>,
        filter: LibraryFilter,
        matchedQueryIds: Set<String>? = null,
        nowMs: Long = System.currentTimeMillis(),
    ): List<SyncItemSummary> {
        val needle = filter.query.trim().lowercase()
        return items.asSequence()
            .filter { it.deletedAt == null }
            .filter { item ->
                when (filter.quick) {
                    LibraryQuickFilter.All -> item.status != "archived"
                    LibraryQuickFilter.Tier1 -> item.status != "archived" && sourceTierOf(item) == SourceTier.T1
                    LibraryQuickFilter.StaleUnreviewed -> isStaleUnreviewed(item, nowMs)
                    LibraryQuickFilter.Favorites -> item.status != "archived" && item.isFavorite
                    LibraryQuickFilter.Uncategorized -> item.status != "archived" && item.collectionId.isNullOrBlank()
                    LibraryQuickFilter.Archived -> item.status == "archived"
                }
            }
            .filter { item ->
                filter.collectionId.isEmpty() || item.collectionId == filter.collectionId
            }
            .filter { item ->
                filter.tagId.isEmpty() || filter.tagId in item.tagIds
            }
            .filter { item ->
                when {
                    needle.isEmpty() -> true
                    matchedQueryIds != null -> item.id in matchedQueryIds
                    else ->
                        item.title.lowercase().contains(needle) ||
                            item.userNote.lowercase().contains(needle) ||
                            item.previewExcerpt.lowercase().contains(needle)
                }
            }
            .toList()
    }

    fun filterWikiSummaries(
        pages: List<SyncWikiSummary>,
        query: String,
        matchedQueryIds: Set<String>? = null,
    ): List<SyncWikiSummary> {
        val needle = query.trim().lowercase()
        if (needle.isEmpty()) return pages
        return pages.filter { page ->
            if (matchedQueryIds != null) {
                page.id in matchedQueryIds
            } else {
                page.title.lowercase().contains(needle) ||
                    page.previewExcerpt.lowercase().contains(needle) ||
                    parseWikiAliases(page.aliasesJson).any { it.lowercase().contains(needle) }
            }
        }
    }

    fun formatRelativeTime(timestampMs: Long, nowMs: Long = System.currentTimeMillis()): String {
        if (timestampMs <= 0L) return ""
        val diffSec = max(0L, (nowMs - timestampMs) / 1000L)
        return when {
            diffSec < 60L -> "刚刚"
            diffSec < 3600L -> "${diffSec / 60L} 分钟前"
            diffSec < 86400L -> "${diffSec / 3600L} 小时前"
            diffSec < 30L * 86400L -> "${diffSec / 86400L} 天前"
            else -> "${diffSec / (30L * 86400L)} 个月前"
        }
    }
}
