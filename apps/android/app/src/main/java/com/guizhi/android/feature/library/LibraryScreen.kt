package com.guizhi.android.feature.library

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.Icon
import androidx.compose.material.MaterialTheme
import androidx.compose.material.OutlinedTextField
import androidx.compose.material.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material.icons.rounded.ChevronRight
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.CloudOff
import androidx.compose.material.icons.rounded.PushPin
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Search
import androidx.compose.material.icons.rounded.Star
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import com.guizhi.android.R
import com.guizhi.android.data.sync.SyncRepository
import com.guizhi.android.data.sync.SyncStatus
import com.guizhi.android.navigation.AskSheetKey
import com.guizhi.android.navigation.ItemDetailKey
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.ServerConnectKey
import com.guizhi.android.navigation.transition.PageOrigin
import com.guizhi.android.navigation.transition.rememberPageOrigin
import com.guizhi.android.ui.components.SelectablePill
import com.guizhi.android.ui.components.SurfaceCard
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.Button
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.PageScrollState
import com.guizhi.android.ui.designsystem.PullRefresh
import com.guizhi.android.ui.designsystem.plus
import com.guizhi.android.ui.designsystem.rememberPageScrollState
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.designsystem.theme.SmoothCornerShape
import com.guizhi.core.model.LibraryFilter
import com.guizhi.core.model.LibraryQuickFilter
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.SourceTier
import com.guizhi.core.model.SyncCollection
import com.guizhi.core.model.SyncDomain
import com.guizhi.core.model.SyncItemSummary
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.collections.immutable.ImmutableList
import kotlinx.collections.immutable.persistentListOf
import kotlinx.collections.immutable.toImmutableList
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.FlowPreview
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.debounce
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.mapLatest
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import javax.inject.Inject

/**
 * 后台线程预先组装的不可变知识卡片展示模型：
 * 列表滑动时 Composable 内零正则、零字符串拼接、零集合分配，确保 100% Skippable。
 */
@Immutable
data class LibraryCardUiModel(
    val id: String,
    val title: String,
    val rawTitle: String,
    val isTier1: Boolean,
    val tierBadgeText: String,
    val isPinned: Boolean,
    val isFavorite: Boolean,
    val metaLine: String,
    val relativeTime: String,
    val userNote: String,
    val excerpt: String,
    val tagNames: ImmutableList<String>,
)

@Immutable
data class LibraryUiState(
    val connection: ServerConnection? = null,
    val syncStatus: SyncStatus = SyncStatus(),
    val lastSyncedAt: Long = 0L,
    val filter: LibraryFilter = LibraryFilter(),
    val totalItemCount: Int = 0,
    val items: ImmutableList<LibraryCardUiModel> = persistentListOf(),
    val collections: ImmutableList<SyncCollection> = persistentListOf(),
    val pullRefreshResult: String? = null,
)

@OptIn(FlowPreview::class, ExperimentalCoroutinesApi::class)
@HiltViewModel
class LibraryViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
) : ViewModel() {
    private val _queryInput = MutableStateFlow("")
    val queryInput: StateFlow<String> = _queryInput.asStateFlow()

    private val quickAndCollection = MutableStateFlow(LibraryFilter())
    private val pullRefreshResult = MutableStateFlow<String?>(null)
    private var initialSyncTriggered = false

    private val matchedIdsFlow = _queryInput
        .debounce { q -> if (q.isBlank()) 0L else 120L }
        .mapLatest { q ->
            val trimmed = q.trim()
            trimmed to syncRepository.searchMatchingItemIds(trimmed)
        }
        .distinctUntilChanged()

    val uiState: StateFlow<LibraryUiState> = combine(
        syncRepository.connectionFlow,
        syncRepository.syncStatus,
        syncRepository.syncMetaFlow,
        combine(quickAndCollection, matchedIdsFlow, pullRefreshResult) { baseFilter, (debouncedQuery, ids), resultMsg ->
            Triple(baseFilter.copy(query = debouncedQuery), ids, resultMsg)
        },
        combine(
            syncRepository.itemSummariesFlow,
            syncRepository.collectionsFlow,
            syncRepository.tagsFlow,
        ) { items, cols, tags -> Triple(items, cols, tags) },
    ) { conn, status, meta, (activeFilter, matchedIds, resultMsg), (allItems, cols, tags) ->
        val nowMs = System.currentTimeMillis()
        val colNameById = cols.associate { it.id to it.name }
        val tagNameById = tags.associate { it.id to it.name }
        val filtered = SyncDomain.filterItemSummaries(
            items = allItems,
            filter = activeFilter,
            matchedQueryIds = matchedIds,
            nowMs = nowMs,
        )
        val cards = filtered.map { item ->
            item.toCardUiModel(
                colNameById = colNameById,
                tagNameById = tagNameById,
                nowMs = nowMs,
            )
        }.toImmutableList()

        LibraryUiState(
            connection = conn,
            syncStatus = status,
            lastSyncedAt = meta?.lastSyncedAt ?: 0L,
            filter = activeFilter,
            totalItemCount = allItems.size,
            items = cards,
            collections = cols.toImmutableList(),
            pullRefreshResult = resultMsg,
        )
    }
        .flowOn(Dispatchers.Default)
        .stateIn(
            scope = viewModelScope,
            started = SharingStarted.WhileSubscribed(5_000),
            initialValue = LibraryUiState(),
        )

    fun triggerInitialSyncIfConnected() {
        if (initialSyncTriggered) return
        if (uiState.value.connection == null) return
        initialSyncTriggered = true
        refresh(silent = true)
    }

    fun updateQuery(query: String) {
        _queryInput.value = query
    }

    fun selectQuickFilter(quick: LibraryQuickFilter) {
        quickAndCollection.update { it.copy(quick = quick) }
    }

    fun toggleCollection(collectionId: String) {
        quickAndCollection.update { cur ->
            cur.copy(collectionId = if (cur.collectionId == collectionId) "" else collectionId)
        }
    }

    fun clearPullRefreshResult() {
        pullRefreshResult.value = null
    }

    fun refresh(silent: Boolean = false, fromPull: Boolean = false) {
        viewModelScope.launch {
            syncRepository.syncNow().fold(
                onSuccess = { done ->
                    val summary = if (done.fetchedItems > 0 || done.fetchedWikis > 0) {
                        "同步完成 · 更新 ${done.fetchedItems} 条知识"
                    } else {
                        "已是最新知识库"
                    }
                    if (fromPull) {
                        pullRefreshResult.value = summary
                    } else if (!silent) {
                        AppToast.post("同步完成：更新 ${done.fetchedItems} 条知识")
                    }
                },
                onFailure = { err ->
                    val msg = err.message ?: "同步失败，当前显示离线缓存"
                    if (fromPull) {
                        pullRefreshResult.value = msg
                    } else if (!silent) {
                        AppToast.post(msg)
                    }
                },
            )
        }
    }
}

private fun SyncItemSummary.toCardUiModel(
    colNameById: Map<String, String>,
    tagNameById: Map<String, String>,
    nowMs: Long,
): LibraryCardUiModel {
    val tier = SyncDomain.sourceTierOf(this)
    val tierLabel = SyncDomain.sourceTierLabel(this)
    val collectionName = collectionId?.let { colNameById[it] } ?: "未归合集"
    val platform = SyncDomain.platformLabel(this.platform, itemType)
    val metaLine = if (platform.isNotEmpty()) "$platform · $collectionName" else collectionName
    val trimmedNote = userNote.trim()
    val tags = if (tagIds.isEmpty()) {
        persistentListOf()
    } else {
        tagIds.mapNotNull { tagNameById[it] }.take(3).toImmutableList()
    }
    return LibraryCardUiModel(
        id = id,
        title = title.ifBlank { "无标题条目" },
        rawTitle = title,
        isTier1 = tier == SourceTier.T1,
        tierBadgeText = "${tier.code} $tierLabel",
        isPinned = isPinned,
        isFavorite = isFavorite,
        metaLine = metaLine,
        relativeTime = SyncDomain.formatRelativeTime(updatedAt, nowMs),
        userNote = trimmedNote,
        excerpt = if (trimmedNote.isEmpty()) previewExcerpt else "",
        tagNames = tags,
    )
}

@Composable
fun LibraryScreen(
    pageScroll: PageScrollState = rememberPageScrollState(),
    viewModel: LibraryViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val state by viewModel.uiState.collectAsStateWithLifecycle()
    val queryText by viewModel.queryInput.collectAsStateWithLifecycle()
    var searchExpanded by rememberSaveable { mutableStateOf(false) }

    LaunchedEffect(state.connection?.origin) {
        if (state.connection != null) {
            viewModel.triggerInitialSyncIfConnected()
        }
    }

    GlassScaffold(
        largeTitle = true,
        pageScroll = pageScroll,
        topBar = {
            GlassTopBar(
                title = { Text(stringResource(R.string.tab_library)) },
                actions = {
                    IconButton(onClick = {
                        searchExpanded = !searchExpanded
                        if (!searchExpanded) viewModel.updateQuery("")
                    }) {
                        Icon(
                            imageVector = if (searchExpanded) Icons.Rounded.Close else Icons.Rounded.Search,
                            contentDescription = "搜索",
                            tint = colors.topBarContent,
                        )
                    }
                    if (state.connection != null) {
                        IconButton(
                            onClick = { viewModel.refresh(silent = false) },
                            enabled = !state.syncStatus.isSyncing,
                        ) {
                            if (state.syncStatus.isSyncing) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(18.dp),
                                    strokeWidth = 2.dp,
                                    color = colors.accent,
                                )
                            } else {
                                Icon(
                                    imageVector = Icons.Rounded.Refresh,
                                    contentDescription = "同步",
                                    tint = colors.topBarContent,
                                )
                            }
                        }
                    }
                    IconButton(onClick = { navigator.navigate(AskSheetKey(title = "全库问答")) }) {
                        Icon(
                            imageVector = Icons.Rounded.AutoAwesome,
                            contentDescription = "全库问答",
                            tint = colors.topBarContent,
                        )
                    }
                },
            )
        },
    ) { contentPadding ->
        PullRefresh(
            refreshing = state.syncStatus.isSyncing,
            onRefresh = { viewModel.refresh(silent = true, fromPull = true) },
            enabled = state.connection != null,
            indicatorPadding = contentPadding,
            result = state.pullRefreshResult,
            onResultShown = viewModel::clearPullRefreshResult,
        ) {
            MyLazyColumn(
                modifier = Modifier.fillMaxSize(),
                contentPadding = contentPadding.plus(
                    PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
                ),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                if (searchExpanded || queryText.isNotEmpty()) {
                    item(key = "search_bar", contentType = "search") {
                        OutlinedTextField(
                            value = queryText,
                            onValueChange = viewModel::updateQuery,
                            modifier = Modifier.fillMaxWidth(),
                            singleLine = true,
                            placeholder = { Text("离线检索标题、批注、摘要或正文…") },
                            trailingIcon = {
                                if (queryText.isNotEmpty()) {
                                    IconButton(onClick = { viewModel.updateQuery("") }) {
                                        Icon(
                                            imageVector = Icons.Rounded.Close,
                                            contentDescription = "清空",
                                            tint = colors.textSecondary,
                                        )
                                    }
                                }
                            },
                        )
                    }
                }

                if (state.connection == null) {
                    item(key = "connect_prompt", contentType = "banner") {
                        val origin = rememberPageOrigin()
                        StatusBannerCard(
                            title = "连接归知 2.0 服务端",
                            subtitle = if (state.totalItemCount > 0) {
                                "当前离线缓存 ${state.totalItemCount} 条知识；重新连接后可继续增量同步"
                            } else {
                                "粘贴连接码或填写 HTTPS 地址与设备令牌，即可拉取知识库并支持离线阅读"
                            },
                            actionLabel = "去连接",
                            origin = origin,
                            onClick = { navigator.navigate(ServerConnectKey) },
                        )
                    }
                } else if (state.syncStatus.authExpired) {
                    item(key = "auth_expired", contentType = "banner") {
                        val origin = rememberPageOrigin()
                        StatusBannerCard(
                            title = "设备令牌已失效（401）",
                            subtitle = state.syncStatus.lastError ?: "离线缓存仍可正常阅读，请重新签发并更新设备令牌",
                            actionLabel = "重新连接",
                            origin = origin,
                            onClick = { navigator.navigate(ServerConnectKey) },
                        )
                    }
                } else if (state.syncStatus.lastError != null) {
                    item(key = "sync_error", contentType = "banner") {
                        StatusBannerCard(
                            title = "同步暂未成功（当前展示离线缓存）",
                            subtitle = state.syncStatus.lastError.orEmpty(),
                            actionLabel = "重试",
                            onClick = { viewModel.refresh(silent = false) },
                        )
                    }
                }

                item(key = "quick_filters", contentType = "filters") {
                    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        items(LibraryQuickFilter.entries, key = { it.name }) { quick ->
                            SelectablePill(
                                label = quick.label,
                                selected = state.filter.quick == quick,
                                onClick = { viewModel.selectQuickFilter(quick) },
                            )
                        }
                    }
                }

                if (state.collections.isNotEmpty()) {
                    item(key = "collections_row", contentType = "collections") {
                        LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            items(state.collections, key = { it.id }) { col ->
                                SelectablePill(
                                    label = col.name,
                                    selected = state.filter.collectionId == col.id,
                                    onClick = { viewModel.toggleCollection(col.id) },
                                )
                            }
                        }
                    }
                }

                if (state.items.isEmpty()) {
                    item(key = "empty_state", contentType = "empty") {
                        SurfaceCard(contentPadding = PaddingValues(24.dp)) {
                            Column(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalAlignment = Alignment.CenterHorizontally,
                            ) {
                                Icon(
                                    imageVector = Icons.Rounded.CloudOff,
                                    contentDescription = null,
                                    tint = colors.textDisabled,
                                    modifier = Modifier.size(32.dp),
                                )
                                Spacer(modifier = Modifier.height(10.dp))
                                Text(
                                    text = if (state.totalItemCount == 0) "本地知识库为空" else "当前筛选条件下没有匹配条目",
                                    style = MaterialTheme.typography.subtitle1,
                                    color = colors.text,
                                    fontWeight = FontWeight.Medium,
                                )
                                Spacer(modifier = Modifier.height(6.dp))
                                Text(
                                    text = if (state.connection == null) {
                                        "连接归知 2.0 服务端后会自动增量同步全部条目与 Wiki"
                                    } else {
                                        "可下拉刷新同步，或切换筛选条件"
                                    },
                                    style = MaterialTheme.typography.caption,
                                    color = colors.textSecondary,
                                )
                                if (state.connection == null) {
                                    Spacer(modifier = Modifier.height(14.dp))
                                    Button(onClick = { navigator.navigate(ServerConnectKey) }) {
                                        Text("立即连接服务端")
                                    }
                                }
                            }
                        }
                    }
                } else {
                    items(
                        items = state.items,
                        key = { it.id },
                        contentType = { "library_card" },
                    ) { card ->
                        val origin = rememberPageOrigin()
                        LibraryItemCard(
                            card = card,
                            origin = origin,
                            onClick = { navigator.navigate(ItemDetailKey(card.id, card.rawTitle)) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun LibraryItemCard(
    card: LibraryCardUiModel,
    origin: PageOrigin,
    onClick: () -> Unit,
) {
    val colors = ExtendedTheme.colors
    val noteShape = remember { SmoothCornerShape(12.dp) }

    SurfaceCard(
        origin = origin,
        onClick = onClick,
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Box(
                modifier = Modifier
                    .clip(CircleShape)
                    .background(if (card.isTier1) colors.accent.copy(alpha = 0.14f) else colors.chip)
                    .padding(horizontal = 8.dp, vertical = 3.dp),
            ) {
                Text(
                    text = card.tierBadgeText,
                    style = MaterialTheme.typography.overline,
                    color = if (card.isTier1) colors.accent else colors.onChip,
                    fontWeight = FontWeight.Medium,
                )
            }
            if (card.isPinned) {
                Icon(
                    imageVector = Icons.Rounded.PushPin,
                    contentDescription = "已置顶",
                    tint = colors.accent,
                    modifier = Modifier.size(14.dp),
                )
            }
            if (card.isFavorite) {
                Icon(
                    imageVector = Icons.Rounded.Star,
                    contentDescription = "已收藏",
                    tint = colors.accent,
                    modifier = Modifier.size(14.dp),
                )
            }
            Text(
                text = card.metaLine,
                style = MaterialTheme.typography.caption,
                color = colors.textSecondary,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Text(
                text = card.relativeTime,
                style = MaterialTheme.typography.overline,
                color = colors.textDisabled,
            )
        }
        Spacer(modifier = Modifier.height(8.dp))
        Text(
            text = card.title,
            style = MaterialTheme.typography.subtitle1,
            color = colors.text,
            fontWeight = FontWeight.SemiBold,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        if (card.userNote.isNotEmpty()) {
            Spacer(modifier = Modifier.height(8.dp))
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(noteShape)
                    .background(colors.inset)
                    .padding(horizontal = 12.dp, vertical = 8.dp),
            ) {
                Text(
                    text = card.userNote,
                    style = MaterialTheme.typography.caption,
                    color = colors.text,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        } else if (card.excerpt.isNotEmpty()) {
            Spacer(modifier = Modifier.height(6.dp))
            Text(
                text = card.excerpt,
                style = MaterialTheme.typography.body2,
                color = colors.textSecondary,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (card.tagNames.isNotEmpty()) {
            Spacer(modifier = Modifier.height(8.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                card.tagNames.forEach { tag ->
                    Box(
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(colors.chip)
                            .padding(horizontal = 8.dp, vertical = 2.dp),
                    ) {
                        Text(
                            text = "#$tag",
                            style = MaterialTheme.typography.overline,
                            color = colors.onChip,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun StatusBannerCard(
    title: String,
    subtitle: String,
    actionLabel: String,
    onClick: () -> Unit,
    origin: PageOrigin? = null,
) {
    val colors = ExtendedTheme.colors
    SurfaceCard(
        origin = origin,
        onClick = onClick,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = title,
                    style = MaterialTheme.typography.subtitle2,
                    color = colors.text,
                    fontWeight = FontWeight.SemiBold,
                )
                Spacer(modifier = Modifier.height(2.dp))
                Text(
                    text = subtitle,
                    style = MaterialTheme.typography.caption,
                    color = colors.textSecondary,
                )
            }
            Spacer(modifier = Modifier.width(8.dp))
            Text(
                text = actionLabel,
                style = MaterialTheme.typography.caption,
                color = colors.accent,
                fontWeight = FontWeight.SemiBold,
            )
            Icon(
                imageVector = Icons.Rounded.ChevronRight,
                contentDescription = null,
                tint = colors.accent,
                modifier = Modifier.size(18.dp),
            )
        }
    }
}
