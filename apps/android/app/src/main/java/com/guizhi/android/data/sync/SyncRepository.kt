package com.guizhi.android.data.sync

import com.guizhi.android.data.auth.CredentialStore
import com.guizhi.core.database.CaptureDraftEntity
import com.guizhi.core.database.GuiZhiDao
import com.guizhi.core.database.ItemEntity
import com.guizhi.core.database.SyncMetaEntity
import com.guizhi.core.model.AskRequestBody
import com.guizhi.core.model.AskResponse
import com.guizhi.core.model.AuthMeResult
import com.guizhi.core.model.ClientPayloadRequest
import com.guizhi.core.model.ClientPayloadResponse
import com.guizhi.core.model.ImportEnqueueInput
import com.guizhi.core.model.ImportTaskReceipt
import com.guizhi.core.model.ItemUpdatePatch
import com.guizhi.core.model.ManualNoteInput
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.ServerErrorKind
import com.guizhi.core.model.ServerImportPage
import com.guizhi.core.model.ServerProtocol
import com.guizhi.core.model.ServerRequestException
import com.guizhi.core.model.SyncCollection
import com.guizhi.core.model.SyncDomain
import com.guizhi.core.model.SyncEntityLink
import com.guizhi.core.model.SyncItem
import com.guizhi.core.model.SyncItemSummary
import com.guizhi.core.model.SyncTag
import com.guizhi.core.model.SyncWikiPage
import com.guizhi.core.model.SyncWikiSummary
import com.guizhi.core.model.ThemedReadingResponse
import com.guizhi.core.network.GuiZhiServerClient
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import java.util.UUID
import javax.inject.Inject
import javax.inject.Singleton

data class SyncStatus(
    val isSyncing: Boolean = false,
    val authExpired: Boolean = false,
    val lastError: String? = null,
    val serverVersion: String = "",
    val fetchedItems: Int = 0,
    val fetchedWikis: Int = 0,
)

data class ConnectOutcome(
    val connection: ServerConnection,
    val auth: AuthMeResult,
)

/**
 * 归知 2.0 离线优先同步引擎：
 * - Room 数据库作为本地单一真相源，UI 始终观察 Room Flow，断网秒开；
 * - 增量同步按 (updated_at, id) 游标翻页并每页原子落盘，支持断点续传与 tombstone 物理清理；
 * - 401/403 仅提示重新连接，绝不删除本地离线缓存。
 */
@Singleton
class SyncRepository @Inject constructor(
    private val credentialStore: CredentialStore,
    private val dao: GuiZhiDao,
    private val okHttpClient: OkHttpClient,
) {
    private val syncMutex = Mutex()
    private val _syncStatus = MutableStateFlow(SyncStatus())
    val syncStatus: StateFlow<SyncStatus> = _syncStatus.asStateFlow()

    val connectionFlow: Flow<ServerConnection?> = credentialStore.connectionFlow
    val itemsFlow: Flow<List<SyncItem>> = dao.observeItems().map { list -> list.map { it.toModel() } }.flowOn(Dispatchers.Default)
    val itemSummariesFlow: Flow<List<SyncItemSummary>> = dao.observeItemSummaries().map { list -> list.map { it.toSummary() } }.flowOn(Dispatchers.Default)
    val itemCountFlow: Flow<Int> = dao.observeItemCount()
    val collectionsFlow: Flow<List<SyncCollection>> = dao.observeCollections().map { list -> list.map { it.toModel() } }.flowOn(Dispatchers.Default)
    val tagsFlow: Flow<List<SyncTag>> = dao.observeTags().map { list -> list.map { it.toModel() } }.flowOn(Dispatchers.Default)
    val wikiPagesFlow: Flow<List<SyncWikiPage>> = dao.observeWikiPages().map { list -> list.map { it.toModel() } }.flowOn(Dispatchers.Default)
    val wikiSummariesFlow: Flow<List<SyncWikiSummary>> = dao.observeWikiSummaries().map { list -> list.map { it.toSummary() } }.flowOn(Dispatchers.Default)
    val wikiCountFlow: Flow<Int> = dao.observeWikiCount()
    val syncMetaFlow: Flow<SyncMetaEntity?> = dao.observeSyncMeta()
    val captureDraftsFlow: Flow<List<CaptureDraftEntity>> = dao.observeCaptureDrafts()

    fun observeItem(id: String): Flow<SyncItem?> = dao.observeItemById(id).map { it?.toModel() }.flowOn(Dispatchers.Default)

    fun observeWiki(id: String): Flow<SyncWikiPage?> = dao.observeWikiById(id).map { it?.toModel() }.flowOn(Dispatchers.Default)

    fun observeItemLinksByIds(ids: List<String>): Flow<List<SyncEntityLink>> {
        if (ids.isEmpty()) return flowOf(emptyList())
        return dao.observeItemLinksByIds(ids)
            .map { rows ->
                val byId = rows.associateBy { it.id }
                ids.mapNotNull { id -> byId[id]?.toLink() }
            }
            .flowOn(Dispatchers.Default)
    }

    fun observeWikiBacklinks(excludeId: String, wikiTitle: String): Flow<List<SyncEntityLink>> {
        val cleanTitle = wikiTitle.trim()
        if (cleanTitle.isEmpty()) return flowOf(emptyList())
        val pattern = "%${escapeLike("[[${cleanTitle.lowercase()}")}%"
        return dao.observeWikiBacklinks(excludeId, pattern)
            .map { rows -> rows.map { it.toLink() } }
            .flowOn(Dispatchers.Default)
    }

    suspend fun searchMatchingItemIds(rawQuery: String): Set<String>? = withContext(Dispatchers.IO) {
        val needle = rawQuery.trim().lowercase()
        if (needle.isEmpty()) return@withContext null
        val hits = LinkedHashSet<String>()
        buildFtsPrefixQuery(needle)?.let { fts ->
            runCatching { dao.searchItemIdsFts(fts) }.getOrNull()?.let(hits::addAll)
        }
        hits.addAll(dao.searchItemIdsLike("%${escapeLike(needle)}%"))
        hits
    }

    suspend fun searchMatchingWikiIds(rawQuery: String): Set<String>? = withContext(Dispatchers.IO) {
        val needle = rawQuery.trim().lowercase()
        if (needle.isEmpty()) return@withContext null
        dao.searchWikiIdsLike("%${escapeLike(needle)}%").toSet()
    }

    suspend fun connect(
        originRaw: String,
        tokenRaw: String,
        deviceName: String = "",
    ): ConnectOutcome {
        val normalized = ServerConnection(
            origin = ServerProtocol.normalizeServerOrigin(originRaw),
            token = ServerProtocol.validateBearerToken(tokenRaw),
            deviceName = deviceName.trim().take(60),
        )
        return verifyAndPersist(normalized)
    }

    suspend fun connectWithPairingCode(rawCode: String): ConnectOutcome {
        val parsed = ServerProtocol.parseServerPairingCode(rawCode)
        return verifyAndPersist(parsed)
    }

    private suspend fun verifyAndPersist(candidate: ServerConnection): ConnectOutcome {
        val client = GuiZhiServerClient(candidate, okHttpClient)
        val auth = client.checkAuth()
        if (!auth.ok || !auth.authenticated) {
            throw ServerRequestException(ServerErrorKind.Auth, 401, "服务端未通过鉴权校验，请检查访问令牌")
        }
        val persisted = candidate.copy(deviceId = auth.deviceId.orEmpty())
        val existingMeta = dao.getSyncMeta()
        if (existingMeta != null && existingMeta.serverOrigin.isNotEmpty() && existingMeta.serverOrigin != persisted.origin) {
            dao.clearAllData()
        }
        credentialStore.save(persisted)
        _syncStatus.update {
            it.copy(
                authExpired = false,
                lastError = null,
                serverVersion = auth.version,
            )
        }
        return ConnectOutcome(persisted, auth)
    }

    suspend fun syncNow(fullReset: Boolean = false): Result<SyncStatus> = syncMutex.withLock {
        val conn = credentialStore.load()
            ?: return@withLock Result.failure(IllegalStateException("尚未连接归知服务端"))

        _syncStatus.update {
            it.copy(
                isSyncing = true,
                lastError = null,
                fetchedItems = 0,
                fetchedWikis = 0,
            )
        }

        val client = GuiZhiServerClient(conn, okHttpClient)
        try {
            if (fullReset) {
                dao.clearAllData()
            }
            val meta = dao.getSyncMeta()
            var itemsSince = meta?.itemsSince ?: 0L
            var itemsAfter = meta?.itemsAfter.orEmpty()
            var wikiSince = meta?.wikiSince ?: 0L
            var wikiAfter = meta?.wikiAfter.orEmpty()

            var totalItems = 0
            var pages = 0
            while (pages < MAX_SYNC_PAGES) {
                val page = client.syncItemsPage(since = itemsSince, after = itemsAfter)
                dao.applyItemsSyncPage(page, conn.origin)
                totalItems += page.items.size
                itemsSince = page.nextSince
                itemsAfter = if (page.hasMore) page.nextAfter else ""
                pages++
                if (!page.hasMore) break
            }

            var totalWikis = 0
            pages = 0
            while (pages < MAX_SYNC_PAGES) {
                val page = client.syncWikiPage(since = wikiSince, after = wikiAfter)
                dao.applyWikiSyncPage(page, conn.origin)
                totalWikis += page.wikiPages.size
                wikiSince = page.nextSince
                wikiAfter = if (page.hasMore) page.nextAfter else ""
                pages++
                if (!page.hasMore) break
            }

            val done = _syncStatus.value.copy(
                isSyncing = false,
                authExpired = false,
                lastError = null,
                fetchedItems = totalItems,
                fetchedWikis = totalWikis,
            )
            _syncStatus.value = done
            Result.success(done)
        } catch (e: ServerRequestException) {
            val failed = _syncStatus.value.copy(
                isSyncing = false,
                authExpired = e.kind == ServerErrorKind.Auth,
                lastError = e.message,
            )
            _syncStatus.value = failed
            Result.failure(e)
        } catch (e: Exception) {
            val msg = e.message?.takeIf { it.isNotBlank() } ?: "同步失败，请稍后重试"
            val failed = _syncStatus.value.copy(
                isSyncing = false,
                lastError = msg,
            )
            _syncStatus.value = failed
            Result.failure(e)
        }
    }

    suspend fun disconnect(clearOfflineCache: Boolean) = syncMutex.withLock {
        credentialStore.clear()
        if (clearOfflineCache) {
            dao.clearAllData()
        }
        _syncStatus.value = SyncStatus()
    }

    suspend fun clearOfflineCache() = syncMutex.withLock {
        dao.clearAllData()
    }

    suspend fun updateItem(
        id: String,
        patch: ItemUpdatePatch,
        clearCollection: Boolean = false,
    ): Result<SyncItem> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端，无法保存修改")
        val updated = GuiZhiServerClient(conn, okHttpClient).updateItem(id, patch, clearCollection)
        val merged = dao.getItemById(id)?.toModel()?.let { existing ->
            existing.copy(
                userNote = patch.userNote ?: updated.userNote,
                collectionId = if (clearCollection) null else (patch.collectionId ?: updated.collectionId),
                isFavorite = patch.isFavorite ?: updated.isFavorite,
                isPinned = patch.isPinned ?: updated.isPinned,
                status = patch.status ?: updated.status,
                updatedAt = maxOf(existing.updatedAt, updated.updatedAt, System.currentTimeMillis()),
            )
        } ?: updated
        dao.upsertItems(listOf(ItemEntity.fromModel(merged)))
        merged
    }

    suspend fun moveToTrash(id: String): Result<Unit> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端，无法移入回收站")
        GuiZhiServerClient(conn, okHttpClient).moveToTrash(id)
        dao.deleteItemsByIds(listOf(id))
    }

    suspend fun getThemedReading(itemId: String): Result<ThemedReadingResponse> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("请先连接服务端以查看 AI 重构阅读页")
        GuiZhiServerClient(conn, okHttpClient).getThemedReading(itemId)
    }

    suspend fun findWikiByTitleOrAlias(target: String): SyncWikiSummary? {
        val needle = target.trim().lowercase()
        if (needle.isEmpty()) return null
        val all = wikiSummariesFlow.first()
        return all.firstOrNull { it.title.trim().lowercase() == needle }
            ?: all.firstOrNull { page ->
                SyncDomain.parseWikiAliases(page.aliasesJson).any { it.trim().lowercase() == needle }
            }
    }

    suspend fun saveDraft(
        rawText: String,
        collectionId: String = "",
        lastError: String = "",
        existingId: String? = null,
    ): CaptureDraftEntity {
        val now = System.currentTimeMillis()
        val entity = CaptureDraftEntity(
            id = existingId ?: UUID.randomUUID().toString(),
            rawText = rawText.trim(),
            collectionId = collectionId.trim(),
            lastError = lastError.trim(),
            createdAt = now,
            updatedAt = now,
        )
        dao.upsertCaptureDraft(entity)
        return entity
    }

    suspend fun deleteDraft(id: String) {
        dao.deleteCaptureDraft(id)
    }

    suspend fun enqueueLinks(
        urls: List<String>,
        userNote: String = "",
        collectionId: String = "",
    ): Result<List<ImportTaskReceipt>> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端")
        val inputs = urls.map { url ->
            ImportEnqueueInput(
                kind = "url",
                input = url,
                userNote = userNote.takeIf { it.isNotBlank() },
                collectionId = collectionId.takeIf { it.isNotBlank() },
            )
        }
        GuiZhiServerClient(conn, okHttpClient).enqueueImport(inputs)
    }

    suspend fun createManualNote(
        title: String,
        content: String,
        collectionId: String = "",
    ): Result<SyncItem> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端")
        val created = GuiZhiServerClient(conn, okHttpClient).createManualNote(
            ManualNoteInput(
                title = title,
                content = content,
                collectionId = collectionId.takeIf { it.isNotBlank() },
                sourceOrigin = "manual",
            ),
        )
        dao.upsertItems(listOf(ItemEntity.fromModel(created)))
        created
    }

    suspend fun submitClientPayload(payload: ClientPayloadRequest): Result<ClientPayloadResponse> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端")
        GuiZhiServerClient(conn, okHttpClient).submitClientPayload(payload)
    }

    suspend fun listImports(pageSize: Int = 12): Result<ServerImportPage> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端")
        GuiZhiServerClient(conn, okHttpClient).listImports(pageSize)
    }

    suspend fun retryImport(taskId: String): Result<Unit> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端")
        GuiZhiServerClient(conn, okHttpClient).retryImport(taskId)
    }

    suspend fun ask(body: AskRequestBody): Result<AskResponse> = runCatching {
        val conn = credentialStore.load() ?: throw IllegalStateException("尚未连接归知服务端，无法使用 AI 问答")
        GuiZhiServerClient(conn, okHttpClient).ask(body)
    }

    companion object {
        private const val MAX_SYNC_PAGES = 500
        private val ftsAsciiWordRegex = Regex("^[a-z0-9_]{2,}(?:\\s+[a-z0-9_]{2,})*$")

        private fun escapeLike(raw: String): String = buildString(raw.length + 4) {
            for (ch in raw) {
                if (ch == '\\' || ch == '%' || ch == '_') append('\\')
                append(ch)
            }
        }

        private fun buildFtsPrefixQuery(needle: String): String? {
            if (!ftsAsciiWordRegex.matches(needle)) return null
            return needle.split(Regex("\\s+")).joinToString(" ") { "$it*" }
        }
    }
}
