package com.guizhi.core.model

import kotlinx.serialization.Serializable

/** knowledge:update RPC 请求补丁（仅传需要变更的字段）。 */
@Serializable
data class ItemUpdatePatch(
    val userNote: String? = null,
    val collectionId: String? = null,
    val isFavorite: Boolean? = null,
    val isPinned: Boolean? = null,
    val tagNames: List<String>? = null,
    val status: String? = null,
)

@Serializable
data class ThemedReadingQuery(
    val itemId: String,
    val sourceKind: String = "body",
)

@Serializable
data class ThemedReadingAsset(
    val id: String = "",
    val fileName: String = "",
    val status: String = "",
    val alt: String = "",
)

@Serializable
data class ThemedReadingDesign(
    val direction: String = "",
    val html: String = "",
    val css: String = "",
    val assets: List<ThemedReadingAsset> = emptyList(),
)

@Serializable
data class ThemedReadingPage(
    val id: String = "",
    val itemId: String = "",
    val sourceKind: String = "",
    val formatVersion: Int = 0,
    val design: ThemedReadingDesign? = null,
    val assets: List<ThemedReadingAsset> = emptyList(),
)

@Serializable
data class ThemedReadingResponse(
    val success: Boolean = false,
    val error: String = "",
    val document: String = "",
    val page: ThemedReadingPage? = null,
    val stale: Boolean = false,
) {
    fun hasContent(): Boolean =
        document.isNotBlank() || !page?.design?.html.isNullOrBlank()
}

data class MediaPathInfo(
    val kind: String,
    val name: String,
)

object MediaPaths {
    private val safeNameRegex = Regex("^[A-Za-z0-9][A-Za-z0-9._-]{0,160}$")

    /**
     * 解析同源或离线源 `/api/media/{images|videos}/{name}` 路径，拒绝跨站与路径穿越。
     */
    fun extractMediaPath(requestUrl: String, allowedOrigins: List<String>): MediaPathInfo? {
        if (requestUrl.isBlank()) return null
        val matchedPrefix = allowedOrigins
            .asSequence()
            .map { it.trim().trimEnd('/') }
            .filter { it.isNotEmpty() }
            .map { "$it/api/media/" }
            .firstOrNull { requestUrl.startsWith(it) }
            ?: return null

        val rest = requestUrl.substring(matchedPrefix.length).substringBefore('?').substringBefore('#')
        val slash = rest.indexOf('/')
        if (slash <= 0) return null
        val kind = rest.substring(0, slash)
        val name = rest.substring(slash + 1)
        if (kind != "images" && kind != "videos") return null
        if (name.isEmpty() || name.contains('/') || name.contains("..") || !safeNameRegex.matches(name)) {
            return null
        }
        return MediaPathInfo(kind = kind, name = name)
    }

    fun guessMimeType(name: String): String = when (name.lowercase().substringAfterLast('.', "")) {
        "png" -> "image/png"
        "jpg", "jpeg" -> "image/jpeg"
        "webp" -> "image/webp"
        "gif" -> "image/gif"
        "svg" -> "image/svg+xml"
        "avif" -> "image/avif"
        "mp4" -> "video/mp4"
        "webm" -> "video/webm"
        else -> "application/octet-stream"
    }
}
