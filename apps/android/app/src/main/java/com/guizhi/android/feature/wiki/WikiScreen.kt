package com.guizhi.android.feature.wiki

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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.Icon
import androidx.compose.material.MaterialTheme
import androidx.compose.material.OutlinedTextField
import androidx.compose.material.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material.icons.rounded.Search
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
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
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.WikiDetailKey
import com.guizhi.android.navigation.transition.PageOrigin
import com.guizhi.android.navigation.transition.rememberPageOrigin
import com.guizhi.android.ui.components.SurfaceCard
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.PageScrollState
import com.guizhi.android.ui.designsystem.PullRefresh
import com.guizhi.android.ui.designsystem.plus
import com.guizhi.android.ui.designsystem.rememberPageScrollState
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.model.SourceTier
import com.guizhi.core.model.SyncDomain
import com.guizhi.core.model.SyncWikiSummary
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
import kotlinx.coroutines.launch
import javax.inject.Inject

@Immutable
data class WikiCardUiModel(
    val id: String,
    val title: String,
    val badgeText: String,
    val sourceCountText: String,
    val relativeTime: String,
    val description: String,
)

@Immutable
data class WikiListUiState(
    val isConnected: Boolean = false,
    val isSyncing: Boolean = false,
    val totalCount: Int = 0,
    val pages: ImmutableList<WikiCardUiModel> = persistentListOf(),
    val pullRefreshResult: String? = null,
)

@OptIn(FlowPreview::class, ExperimentalCoroutinesApi::class)
@HiltViewModel
class WikiListViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
) : ViewModel() {
    private val _queryInput = MutableStateFlow("")
    val queryInput: StateFlow<String> = _queryInput.asStateFlow()
    private val pullRefreshResult = MutableStateFlow<String?>(null)

    private val matchedIdsFlow = _queryInput
        .debounce { q -> if (q.isBlank()) 0L else 120L }
        .mapLatest { q ->
            val trimmed = q.trim()
            trimmed to syncRepository.searchMatchingWikiIds(trimmed)
        }
        .distinctUntilChanged()

    val uiState: StateFlow<WikiListUiState> = combine(
        syncRepository.connectionFlow,
        syncRepository.syncStatus,
        syncRepository.wikiSummariesFlow,
        matchedIdsFlow,
        pullRefreshResult,
    ) { conn, status, allPages, (debouncedQuery, matchedIds), resultMsg ->
        val nowMs = System.currentTimeMillis()
        val filtered = SyncDomain.filterWikiSummaries(allPages, debouncedQuery, matchedIds)
        val cards = filtered.map { it.toCardUiModel(nowMs) }.toImmutableList()
        WikiListUiState(
            isConnected = conn != null,
            isSyncing = status.isSyncing,
            totalCount = allPages.size,
            pages = cards,
            pullRefreshResult = resultMsg,
        )
    }
        .flowOn(Dispatchers.Default)
        .stateIn(
            scope = viewModelScope,
            started = SharingStarted.WhileSubscribed(5_000),
            initialValue = WikiListUiState(),
        )

    fun updateQuery(query: String) {
        _queryInput.value = query
    }

    fun clearPullRefreshResult() {
        pullRefreshResult.value = null
    }

    fun refreshFromPull() {
        viewModelScope.launch {
            syncRepository.syncNow().fold(
                onSuccess = { done ->
                    pullRefreshResult.value = if (done.fetchedWikis > 0 || done.fetchedItems > 0) {
                        "同步完成 · 更新 ${done.fetchedWikis} 篇 Wiki"
                    } else {
                        "Wiki 已是最新"
                    }
                },
                onFailure = { err ->
                    pullRefreshResult.value = err.message ?: "同步失败，展示离线 Wiki"
                },
            )
        }
    }
}

private fun SyncWikiSummary.toCardUiModel(nowMs: Long): WikiCardUiModel {
    val kindLabel = SyncDomain.wikiKindLabel(kind).ifEmpty { "词条" }
    return WikiCardUiModel(
        id = id,
        title = title,
        badgeText = "${SourceTier.T2.code} $kindLabel",
        sourceCountText = "$sourceItemCount 篇来源",
        relativeTime = SyncDomain.formatRelativeTime(updatedAt, nowMs),
        description = previewExcerpt,
    )
}

@Composable
fun WikiScreen(
    pageScroll: PageScrollState = rememberPageScrollState(),
    viewModel: WikiListViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val state by viewModel.uiState.collectAsStateWithLifecycle()
    val queryText by viewModel.queryInput.collectAsStateWithLifecycle()
    var searchExpanded by rememberSaveable { mutableStateOf(false) }

    GlassScaffold(
        largeTitle = true,
        pageScroll = pageScroll,
        topBar = {
            GlassTopBar(
                title = { Text(stringResource(R.string.tab_wiki)) },
                actions = {
                    IconButton(onClick = {
                        searchExpanded = !searchExpanded
                        if (!searchExpanded) viewModel.updateQuery("")
                    }) {
                        Icon(
                            imageVector = if (searchExpanded) Icons.Rounded.Close else Icons.Rounded.Search,
                            contentDescription = "搜索 Wiki",
                            tint = colors.topBarContent,
                        )
                    }
                },
            )
        },
    ) { contentPadding ->
        PullRefresh(
            refreshing = state.isSyncing,
            onRefresh = viewModel::refreshFromPull,
            enabled = state.isConnected,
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
                    item(key = "wiki_search", contentType = "search") {
                        OutlinedTextField(
                            value = queryText,
                            onValueChange = viewModel::updateQuery,
                            modifier = Modifier.fillMaxWidth(),
                            singleLine = true,
                            placeholder = { Text("搜索 Wiki 词条、别名或正文…") },
                        )
                    }
                }

                if (state.pages.isEmpty()) {
                    item(key = "wiki_empty", contentType = "empty") {
                        SurfaceCard(contentPadding = PaddingValues(24.dp)) {
                            Column(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalAlignment = Alignment.CenterHorizontally,
                            ) {
                                Text(
                                    text = if (state.totalCount == 0) "暂无已同步的 Wiki 词条" else "没有匹配的 Wiki 词条",
                                    style = MaterialTheme.typography.subtitle1,
                                    color = colors.text,
                                    fontWeight = FontWeight.Medium,
                                )
                                Spacer(modifier = Modifier.height(6.dp))
                                Text(
                                    text = "连接归知服务端并同步后，编译好的 Wiki 词条将离线保存在本机",
                                    style = MaterialTheme.typography.caption,
                                    color = colors.textSecondary,
                                )
                            }
                        }
                    }
                } else {
                    items(
                        items = state.pages,
                        key = { it.id },
                        contentType = { "wiki_card" },
                    ) { card ->
                        val origin = rememberPageOrigin()
                        WikiItemCard(
                            card = card,
                            origin = origin,
                            onClick = { navigator.navigate(WikiDetailKey(card.id, card.title)) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun WikiItemCard(
    card: WikiCardUiModel,
    origin: PageOrigin,
    onClick: () -> Unit,
) {
    val colors = ExtendedTheme.colors
    SurfaceCard(
        origin = origin,
        onClick = onClick,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(
                modifier = Modifier
                    .clip(CircleShape)
                    .background(colors.chip)
                    .padding(horizontal = 8.dp, vertical = 3.dp),
            ) {
                Text(
                    text = card.badgeText,
                    style = MaterialTheme.typography.overline,
                    color = colors.onChip,
                )
            }
            Spacer(modifier = Modifier.width(8.dp))
            Text(
                text = card.sourceCountText,
                style = MaterialTheme.typography.caption,
                color = colors.textSecondary,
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
        if (card.description.isNotEmpty()) {
            Spacer(modifier = Modifier.height(6.dp))
            Text(
                text = card.description,
                style = MaterialTheme.typography.body2,
                color = colors.textSecondary,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
