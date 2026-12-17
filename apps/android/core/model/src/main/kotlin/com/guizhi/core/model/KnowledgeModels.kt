package com.guizhi.core.model

import kotlinx.serialization.Serializable

/** 三级信源分层（T1 个人真知 > T2 编译 Wiki > T3 未批注外部剪藏）。 */
enum class SourceTier(val code: String, val label: String) {
    T1("T1", "个人真知"),
    T2("T2", "编译 Wiki"),
    T3("T3", "外部剪藏"),
}

@Serializable
data class KnowledgePreview(
    val id: String,
    val title: String,
    val summary: String,
    val platform: String,
    val sourceOrigin: String,
    val userNote: String = "",
    val collectionName: String = "",
    val tags: List<String> = emptyList(),
    val updatedLabel: String = "",
) {
    val tier: SourceTier
        get() = if (sourceOrigin == "manual" || sourceOrigin == "agent" || userNote.isNotBlank()) {
            SourceTier.T1
        } else {
            SourceTier.T3
        }
}

@Serializable
data class WikiPreview(
    val id: String,
    val title: String,
    val kind: String,
    val summary: String,
    val sourceCount: Int = 0,
    val updatedLabel: String = "",
)
