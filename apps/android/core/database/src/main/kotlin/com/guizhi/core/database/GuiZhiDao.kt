package com.guizhi.core.database

import androidx.room.Dao
import androidx.room.Query
import androidx.room.Transaction
import androidx.room.Upsert
import com.guizhi.core.model.SyncItemsResponse
import com.guizhi.core.model.SyncWikiResponse
import kotlinx.coroutines.flow.Flow

@Dao
interface GuiZhiDao {
    @Query("SELECT * FROM knowledge_items WHERE deletedAt IS NULL ORDER BY isPinned DESC, updatedAt DESC")
    fun observeItems(): Flow<List<ItemEntity>>

    @Query(
        """
        SELECT id, title, previewExcerpt, itemType, status, collectionId, isFavorite, isPinned,
               reviewStatus, userNote, sourceOrigin, deletedAt, createdAt, updatedAt,
               sourceUri, platform, tagIdsJson
        FROM knowledge_items
        WHERE deletedAt IS NULL
        ORDER BY isPinned DESC, updatedAt DESC
        """,
    )
    fun observeItemSummaries(): Flow<List<ItemSummaryRow>>

    @Query("SELECT COUNT(*) FROM knowledge_items WHERE deletedAt IS NULL")
    fun observeItemCount(): Flow<Int>

    @Query("SELECT * FROM knowledge_items WHERE id = :id LIMIT 1")
    fun observeItemById(id: String): Flow<ItemEntity?>

    @Query("SELECT * FROM knowledge_items WHERE id = :id LIMIT 1")
    suspend fun getItemById(id: String): ItemEntity?

    @Query("SELECT id, title FROM knowledge_items WHERE deletedAt IS NULL AND id IN (:ids)")
    fun observeItemLinksByIds(ids: List<String>): Flow<List<EntityLinkRow>>

    @Query(
        """
        SELECT knowledge_items.id FROM knowledge_items
        JOIN knowledge_items_fts ON knowledge_items.rowid = knowledge_items_fts.rowid
        WHERE knowledge_items.deletedAt IS NULL AND knowledge_items_fts MATCH :ftsQuery
        """,
    )
    suspend fun searchItemIdsFts(ftsQuery: String): List<String>

    @Query(
        """
        SELECT id FROM knowledge_items
        WHERE deletedAt IS NULL
          AND (
            LOWER(title) LIKE :pattern ESCAPE '\'
            OR LOWER(userNote) LIKE :pattern ESCAPE '\'
            OR LOWER(COALESCE(summary, '')) LIKE :pattern ESCAPE '\'
            OR LOWER(content) LIKE :pattern ESCAPE '\'
          )
        """,
    )
    suspend fun searchItemIdsLike(pattern: String): List<String>

    @Query("SELECT * FROM collections ORDER BY sortOrder ASC, name ASC")
    fun observeCollections(): Flow<List<CollectionEntity>>

    @Query("SELECT * FROM tags ORDER BY name ASC")
    fun observeTags(): Flow<List<TagEntity>>

    @Query("SELECT * FROM wiki_pages ORDER BY updatedAt DESC")
    fun observeWikiPages(): Flow<List<WikiPageEntity>>

    @Query(
        """
        SELECT id, title, kind, previewExcerpt, aliasesJson, updatedAt, sourceItemCount, sourceItemIdsJson
        FROM wiki_pages
        ORDER BY updatedAt DESC
        """,
    )
    fun observeWikiSummaries(): Flow<List<WikiSummaryRow>>

    @Query("SELECT COUNT(*) FROM wiki_pages")
    fun observeWikiCount(): Flow<Int>

    @Query("SELECT * FROM wiki_pages WHERE id = :id LIMIT 1")
    fun observeWikiById(id: String): Flow<WikiPageEntity?>

    @Query(
        """
        SELECT id, title FROM wiki_pages
        WHERE id != :excludeId AND LOWER(body) LIKE :pattern ESCAPE '\'
        ORDER BY updatedAt DESC
        """,
    )
    fun observeWikiBacklinks(excludeId: String, pattern: String): Flow<List<EntityLinkRow>>

    @Query(
        """
        SELECT id FROM wiki_pages
        WHERE LOWER(title) LIKE :pattern ESCAPE '\'
           OR LOWER(COALESCE(summary, '')) LIKE :pattern ESCAPE '\'
           OR LOWER(COALESCE(aliasesJson, '')) LIKE :pattern ESCAPE '\'
           OR LOWER(body) LIKE :pattern ESCAPE '\'
        """,
    )
    suspend fun searchWikiIdsLike(pattern: String): List<String>

    @Query("SELECT * FROM sync_meta WHERE id = ${SyncMetaEntity.SINGLETON_ID} LIMIT 1")
    fun observeSyncMeta(): Flow<SyncMetaEntity?>

    @Query("SELECT * FROM sync_meta WHERE id = ${SyncMetaEntity.SINGLETON_ID} LIMIT 1")
    suspend fun getSyncMeta(): SyncMetaEntity?

    @Query("SELECT * FROM capture_drafts ORDER BY updatedAt DESC")
    fun observeCaptureDrafts(): Flow<List<CaptureDraftEntity>>

    @Upsert
    suspend fun upsertCaptureDraft(draft: CaptureDraftEntity)

    @Query("DELETE FROM capture_drafts WHERE id = :id")
    suspend fun deleteCaptureDraft(id: String)

    @Upsert
    suspend fun upsertItems(items: List<ItemEntity>)

    @Query("DELETE FROM knowledge_items WHERE id IN (:ids)")
    suspend fun deleteItemsByIds(ids: List<String>)

    @Upsert
    suspend fun upsertCollections(collections: List<CollectionEntity>)

    @Query("DELETE FROM collections WHERE id IN (:ids)")
    suspend fun deleteCollectionsByIds(ids: List<String>)

    @Upsert
    suspend fun upsertTags(tags: List<TagEntity>)

    @Query("DELETE FROM tags WHERE id IN (:ids)")
    suspend fun deleteTagsByIds(ids: List<String>)

    @Upsert
    suspend fun upsertWikiPages(pages: List<WikiPageEntity>)

    @Query("DELETE FROM wiki_pages WHERE id IN (:ids)")
    suspend fun deleteWikiPagesByIds(ids: List<String>)

    @Upsert
    suspend fun upsertSyncMeta(meta: SyncMetaEntity)

    @Query("DELETE FROM knowledge_items")
    suspend fun deleteAllItems()

    @Query("DELETE FROM collections")
    suspend fun deleteAllCollections()

    @Query("DELETE FROM tags")
    suspend fun deleteAllTags()

    @Query("DELETE FROM wiki_pages")
    suspend fun deleteAllWikiPages()

    @Query("DELETE FROM sync_meta")
    suspend fun deleteSyncMeta()

    /**
     * 原子落盘一页条目增量同步结果（含软删、目录与墓碑清理），避免半同步状态破坏离线库。
     */
    @Transaction
    suspend fun applyItemsSyncPage(page: SyncItemsResponse, serverOrigin: String) {
        val toUpsert = ArrayList<ItemEntity>()
        val toDelete = ArrayList<String>()
        for (item in page.items) {
            if (item.deletedAt != null) {
                toDelete.add(item.id)
            } else {
                toUpsert.add(ItemEntity.fromModel(item))
            }
        }
        if (toUpsert.isNotEmpty()) upsertItems(toUpsert)
        if (toDelete.isNotEmpty()) deleteItemsByIds(toDelete)

        page.collections?.takeIf { it.isNotEmpty() }?.let { cols ->
            upsertCollections(cols.map(CollectionEntity::fromModel))
        }
        page.tags?.takeIf { it.isNotEmpty() }?.let { tags ->
            upsertTags(tags.map(TagEntity::fromModel))
        }

        val tombItems = ArrayList<String>()
        val tombCols = ArrayList<String>()
        val tombTags = ArrayList<String>()
        val tombWikis = ArrayList<String>()
        for (tb in page.tombstones.orEmpty()) {
            when (tb.entityType) {
                "knowledge_item", "item" -> tombItems.add(tb.entityId)
                "collection" -> tombCols.add(tb.entityId)
                "tag" -> tombTags.add(tb.entityId)
                "wiki_page", "wiki" -> tombWikis.add(tb.entityId)
            }
        }
        if (tombItems.isNotEmpty()) deleteItemsByIds(tombItems)
        if (tombCols.isNotEmpty()) deleteCollectionsByIds(tombCols)
        if (tombTags.isNotEmpty()) deleteTagsByIds(tombTags)
        if (tombWikis.isNotEmpty()) deleteWikiPagesByIds(tombWikis)

        val current = getSyncMeta() ?: SyncMetaEntity(serverOrigin = serverOrigin)
        upsertSyncMeta(
            current.copy(
                serverOrigin = serverOrigin,
                itemsSince = page.nextSince,
                itemsAfter = if (page.hasMore) page.nextAfter else "",
                lastSyncedAt = if (page.serverTime > 0L) page.serverTime else current.lastSyncedAt,
            ),
        )
    }

    @Transaction
    suspend fun applyWikiSyncPage(page: SyncWikiResponse, serverOrigin: String) {
        if (page.wikiPages.isNotEmpty()) {
            upsertWikiPages(page.wikiPages.map(WikiPageEntity::fromModel))
        }
        val current = getSyncMeta() ?: SyncMetaEntity(serverOrigin = serverOrigin)
        upsertSyncMeta(
            current.copy(
                serverOrigin = serverOrigin,
                wikiSince = page.nextSince,
                wikiAfter = if (page.hasMore) page.nextAfter else "",
                lastSyncedAt = if (page.serverTime > 0L) page.serverTime else current.lastSyncedAt,
            ),
        )
    }

    @Transaction
    suspend fun clearAllData() {
        deleteAllItems()
        deleteAllCollections()
        deleteAllTags()
        deleteAllWikiPages()
        deleteSyncMeta()
    }
}
