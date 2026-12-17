package com.guizhi.core.database

import androidx.room.ColumnInfo
import androidx.room.Entity
import androidx.room.Fts4
import androidx.room.PrimaryKey
import com.guizhi.core.model.SyncCollection
import com.guizhi.core.model.SyncDomain
import com.guizhi.core.model.SyncEntityLink
import com.guizhi.core.model.SyncItem
import com.guizhi.core.model.SyncItemSummary
import com.guizhi.core.model.SyncTag
import com.guizhi.core.model.SyncWikiPage
import com.guizhi.core.model.SyncWikiSummary
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

private val dbJson = Json { ignoreUnknownKeys = true }

@Entity(tableName = "knowledge_items")
data class ItemEntity(
    @PrimaryKey val id: String,
    val title: String,
    val content: String,
    val summary: String?,
    val transcript: String?,
    val itemType: String,
    val status: String,
    val collectionId: String?,
    val isFavorite: Boolean,
    val isPinned: Boolean,
    val reviewStatus: String?,
    val userNote: String,
    val sourceOrigin: String,
    val deletedAt: Long?,
    val createdAt: Long,
    val updatedAt: Long,
    val sourceUri: String?,
    val platform: String?,
    val tagIdsJson: String,
    @ColumnInfo(defaultValue = "") val previewExcerpt: String = "",
) {
    fun toModel(): SyncItem = SyncItem(
        id = id,
        title = title,
        content = content,
        summary = summary,
        transcript = transcript,
        itemType = itemType,
        status = status,
        collectionId = collectionId,
        isFavorite = isFavorite,
        isPinned = isPinned,
        reviewStatus = reviewStatus,
        userNote = userNote,
        sourceOrigin = sourceOrigin,
        deletedAt = deletedAt,
        createdAt = createdAt,
        updatedAt = updatedAt,
        sourceUri = sourceUri,
        platform = platform,
        tagIds = decodeStringList(tagIdsJson),
    )

    companion object {
        fun fromModel(item: SyncItem): ItemEntity = ItemEntity(
            id = item.id,
            title = item.title,
            content = item.content,
            summary = item.summary,
            transcript = item.transcript,
            itemType = item.itemType,
            status = item.status,
            collectionId = item.collectionId,
            isFavorite = item.isFavorite,
            isPinned = item.isPinned,
            reviewStatus = item.reviewStatus,
            userNote = item.userNote,
            sourceOrigin = item.sourceOrigin,
            deletedAt = item.deletedAt,
            createdAt = item.createdAt,
            updatedAt = item.updatedAt,
            sourceUri = item.sourceUri,
            platform = item.platform,
            tagIdsJson = encodeStringList(item.tagIds),
            previewExcerpt = SyncDomain.itemPreviewExcerpt(item),
        )
    }
}

/** 知识库列表轻量 SQL 投影行，不读取 content / summary / transcript 等大文本列。 */
data class ItemSummaryRow(
    val id: String,
    val title: String,
    val previewExcerpt: String,
    val itemType: String,
    val status: String,
    val collectionId: String?,
    val isFavorite: Boolean,
    val isPinned: Boolean,
    val reviewStatus: String?,
    val userNote: String,
    val sourceOrigin: String,
    val deletedAt: Long?,
    val createdAt: Long,
    val updatedAt: Long,
    val sourceUri: String?,
    val platform: String?,
    val tagIdsJson: String,
) {
    fun toSummary(): SyncItemSummary = SyncItemSummary(
        id = id,
        title = title,
        previewExcerpt = previewExcerpt,
        itemType = itemType,
        status = status,
        collectionId = collectionId,
        isFavorite = isFavorite,
        isPinned = isPinned,
        reviewStatus = reviewStatus,
        userNote = userNote,
        sourceOrigin = sourceOrigin,
        deletedAt = deletedAt,
        createdAt = createdAt,
        updatedAt = updatedAt,
        sourceUri = sourceUri,
        platform = platform,
        tagIds = decodeStringList(tagIdsJson),
    )
}

@Fts4(contentEntity = ItemEntity::class)
@Entity(tableName = "knowledge_items_fts")
data class ItemFtsEntity(
    val title: String,
    val userNote: String,
    val summary: String?,
    val content: String,
    val transcript: String?,
)

@Entity(tableName = "collections")
data class CollectionEntity(
    @PrimaryKey val id: String,
    val name: String,
    val icon: String?,
    val sortOrder: Int,
    val createdAt: Long,
    val updatedAt: Long,
) {
    fun toModel(): SyncCollection = SyncCollection(
        id = id,
        name = name,
        icon = icon,
        sortOrder = sortOrder,
        createdAt = createdAt,
        updatedAt = updatedAt,
    )

    companion object {
        fun fromModel(c: SyncCollection): CollectionEntity = CollectionEntity(
            id = c.id,
            name = c.name,
            icon = c.icon,
            sortOrder = c.sortOrder,
            createdAt = c.createdAt,
            updatedAt = c.updatedAt,
        )
    }
}

@Entity(tableName = "tags")
data class TagEntity(
    @PrimaryKey val id: String,
    val name: String,
    val colorKey: String?,
    val createdAt: Long,
    val updatedAt: Long,
) {
    fun toModel(): SyncTag = SyncTag(
        id = id,
        name = name,
        colorKey = colorKey,
        createdAt = createdAt,
        updatedAt = updatedAt,
    )

    companion object {
        fun fromModel(t: SyncTag): TagEntity = TagEntity(
            id = t.id,
            name = t.name,
            colorKey = t.colorKey,
            createdAt = t.createdAt,
            updatedAt = t.updatedAt,
        )
    }
}

@Entity(tableName = "wiki_pages")
data class WikiPageEntity(
    @PrimaryKey val id: String,
    val title: String,
    val kind: String,
    val summary: String?,
    val body: String,
    val aliasesJson: String?,
    val generatedAt: Long?,
    val manualEditedAt: Long?,
    val createdAt: Long,
    val updatedAt: Long,
    val sourceItemIdsJson: String,
    @ColumnInfo(defaultValue = "") val previewExcerpt: String = "",
    @ColumnInfo(defaultValue = "0") val sourceItemCount: Int = 0,
) {
    fun toModel(): SyncWikiPage = SyncWikiPage(
        id = id,
        title = title,
        kind = kind,
        summary = summary,
        body = body,
        aliasesJson = aliasesJson,
        generatedAt = generatedAt,
        manualEditedAt = manualEditedAt,
        createdAt = createdAt,
        updatedAt = updatedAt,
        sourceItemIds = decodeStringList(sourceItemIdsJson),
    )

    companion object {
        fun fromModel(w: SyncWikiPage): WikiPageEntity = WikiPageEntity(
            id = w.id,
            title = w.title,
            kind = w.kind,
            summary = w.summary,
            body = w.body,
            aliasesJson = w.aliasesJson,
            generatedAt = w.generatedAt,
            manualEditedAt = w.manualEditedAt,
            createdAt = w.createdAt,
            updatedAt = w.updatedAt,
            sourceItemIdsJson = encodeStringList(w.sourceItemIds),
            previewExcerpt = SyncDomain.wikiPreviewExcerpt(w.summary, w.body),
            sourceItemCount = w.sourceItemIds.size,
        )
    }
}

/** Wiki 列表轻量 SQL 投影行，不读取完整 body 大字段。 */
data class WikiSummaryRow(
    val id: String,
    val title: String,
    val kind: String,
    val previewExcerpt: String,
    val aliasesJson: String?,
    val updatedAt: Long,
    val sourceItemCount: Int,
    val sourceItemIdsJson: String,
) {
    fun toSummary(): SyncWikiSummary {
        val count = if (sourceItemCount > 0 || sourceItemIdsJson.length <= 2) {
            sourceItemCount
        } else {
            decodeStringList(sourceItemIdsJson).size
        }
        return SyncWikiSummary(
            id = id,
            title = title,
            kind = kind,
            previewExcerpt = previewExcerpt,
            aliasesJson = aliasesJson,
            updatedAt = updatedAt,
            sourceItemCount = count,
        )
    }
}

/** 轻量引用链接投影（仅查询 id 与 title）。 */
data class EntityLinkRow(
    val id: String,
    val title: String,
) {
    fun toLink(): SyncEntityLink = SyncEntityLink(id = id, title = title)
}

@Entity(tableName = "sync_meta")
data class SyncMetaEntity(
    @PrimaryKey val id: Int = SINGLETON_ID,
    val serverOrigin: String = "",
    val itemsSince: Long = 0L,
    val itemsAfter: String = "",
    val wikiSince: Long = 0L,
    val wikiAfter: String = "",
    val lastSyncedAt: Long = 0L,
) {
    companion object {
        const val SINGLETON_ID = 1
    }
}

@Entity(tableName = "capture_drafts")
data class CaptureDraftEntity(
    @PrimaryKey val id: String,
    val rawText: String,
    val collectionId: String,
    val lastError: String,
    val createdAt: Long,
    val updatedAt: Long,
)

private fun encodeStringList(values: List<String>): String =
    dbJson.encodeToString(values)

private fun decodeStringList(raw: String): List<String> =
    if (raw.isBlank()) {
        emptyList()
    } else {
        runCatching { dbJson.decodeFromString<List<String>>(raw) }.getOrDefault(emptyList())
    }
