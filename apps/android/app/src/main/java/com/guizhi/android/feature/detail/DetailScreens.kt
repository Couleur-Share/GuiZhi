package com.guizhi.android.feature.detail

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.items
import androidx.compose.material.AlertDialog
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.DropdownMenu
import androidx.compose.material.DropdownMenuItem
import androidx.compose.material.Icon
import androidx.compose.material.MaterialTheme
import androidx.compose.material.OutlinedTextField
import androidx.compose.material.Text
import androidx.compose.material.TextButton
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.StarBorder
import androidx.compose.material.icons.rounded.AutoAwesome
import androidx.compose.material.icons.rounded.AutoStories
import androidx.compose.material.icons.rounded.Check
import androidx.compose.material.icons.rounded.MoreVert
import androidx.compose.material.icons.rounded.Star
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import com.guizhi.android.R
import com.guizhi.android.data.media.MediaCacheManager
import com.guizhi.android.data.sync.SyncRepository
import com.guizhi.android.navigation.AskSheetKey
import com.guizhi.android.navigation.ItemDetailKey
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.PhotoViewerKey
import com.guizhi.android.navigation.WikiDetailKey
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.designsystem.theme.SmoothCornerShape
import com.guizhi.core.model.ItemUpdatePatch
import com.guizhi.core.model.ReaderHtml
import com.guizhi.core.model.ReaderThemeOptions
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.SyncCollection
import com.guizhi.core.model.SyncEntityLink
import com.guizhi.core.model.SyncItem
import com.guizhi.core.model.SyncTag
import com.guizhi.core.model.SyncWikiPage
import com.guizhi.core.model.SyncWikiSummary
import com.guizhi.core.model.ThemedReadingResponse
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import javax.inject.Inject

@HiltViewModel
class DetailViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
    val mediaCacheManager: MediaCacheManager,
) : ViewModel() {
    val connection: StateFlow<ServerConnection?> = syncRepository.connectionFlow.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000),
        initialValue = null,
    )
    val collections: StateFlow<List<SyncCollection>> = syncRepository.collectionsFlow.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000),
        initialValue = emptyList(),
    )
    val tags: StateFlow<List<SyncTag>> = syncRepository.tagsFlow.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000),
        initialValue = emptyList(),
    )

    fun observeItem(id: String): Flow<SyncItem?> = syncRepository.observeItem(id)
    fun observeWiki(id: String): Flow<SyncWikiPage?> = syncRepository.observeWiki(id)
    fun observeItemLinks(ids: List<String>): Flow<List<SyncEntityLink>> = syncRepository.observeItemLinksByIds(ids)
    fun observeWikiBacklinks(excludeId: String, title: String): Flow<List<SyncEntityLink>> =
        syncRepository.observeWikiBacklinks(excludeId, title)

    suspend fun findWikiByTarget(target: String): SyncWikiSummary? =
        syncRepository.findWikiByTitleOrAlias(target)

    fun updateItem(
        id: String,
        patch: ItemUpdatePatch,
        clearCollection: Boolean = false,
        successToast: String,
        onDone: () -> Unit = {},
    ) {
        viewModelScope.launch {
            syncRepository.updateItem(id, patch, clearCollection).fold(
                onSuccess = {
                    AppToast.post(successToast)
                    onDone()
                },
                onFailure = { err ->
                    AppToast.post(err.message ?: "保存失败，请检查网络连接")
                },
            )
        }
    }

    fun moveToTrash(id: String, onTrashed: () -> Unit) {
        viewModelScope.launch {
            syncRepository.moveToTrash(id).fold(
                onSuccess = {
                    AppToast.post("已移入回收站")
                    onTrashed()
                },
                onFailure = { err ->
                    AppToast.post(err.message ?: "移入回收站失败")
                },
            )
        }
    }

    suspend fun fetchThemedReading(itemId: String): Result<ThemedReadingResponse> =
        syncRepository.getThemedReading(itemId)
}

@Composable
fun ItemDetailScreen(
    key: ItemDetailKey,
    viewModel: DetailViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val scope = rememberCoroutineScope()

    val itemFlow = remember(key.itemId) { viewModel.observeItem(key.itemId) }
    val item by itemFlow.collectAsStateWithLifecycle(initialValue = null)
    var itemResolved by remember(key.itemId) { mutableStateOf(false) }
    androidx.compose.runtime.LaunchedEffect(itemFlow) {
        itemFlow.collect {
            itemResolved = true
        }
    }
    val connection by viewModel.connection.collectAsStateWithLifecycle()
    val collections by viewModel.collections.collectAsStateWithLifecycle()
    val tags by viewModel.tags.collectAsStateWithLifecycle()

    var showThemedReading by remember(key.itemId) { mutableStateOf(false) }
    var loadingThemed by remember(key.itemId) { mutableStateOf(false) }
    var themedResponse by remember(key.itemId) { mutableStateOf<ThemedReadingResponse?>(null) }

    var showMoreMenu by remember { mutableStateOf(false) }
    var showNoteDialog by remember { mutableStateOf(false) }
    var showCollectionDialog by remember { mutableStateOf(false) }
    var showTrashConfirm by remember { mutableStateOf(false) }

    val loaded = item
    val serverOrigin = connection?.origin.orEmpty()
    val canMutate = connection != null

    GlassScaffold(
        sampleContent = false,
        topBar = {
            GlassTopBar(
                title = {
                    Text(
                        text = loaded?.title ?: key.title.ifEmpty { "条目详情" },
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                navigationIcon = {
                    IconButton(onClick = { navigator.navigateUp() }) {
                        Icon(
                            painter = painterResource(R.drawable.ic_round_arrow_back),
                            contentDescription = stringResource(R.string.button_back),
                            tint = colors.topBarContent,
                        )
                    }
                },
                actions = {
                    if (loaded != null) {
                        IconButton(
                            onClick = {
                                if (showThemedReading) {
                                    showThemedReading = false
                                    return@IconButton
                                }
                                val cached = themedResponse
                                if (cached != null && cached.hasContent()) {
                                    showThemedReading = true
                                    return@IconButton
                                }
                                scope.launch {
                                    loadingThemed = true
                                    viewModel.fetchThemedReading(loaded.id).fold(
                                        onSuccess = { res ->
                                            if (res.hasContent()) {
                                                themedResponse = res
                                                showThemedReading = true
                                            } else {
                                                AppToast.post(res.error.ifBlank { "该条目暂未生成 AI 重构阅读页" })
                                            }
                                        },
                                        onFailure = { err ->
                                            AppToast.post(err.message ?: "加载 AI 重构阅读页失败")
                                        },
                                    )
                                    loadingThemed = false
                                }
                            },
                            enabled = !loadingThemed,
                        ) {
                            if (loadingThemed) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(18.dp),
                                    strokeWidth = 2.dp,
                                    color = colors.accent,
                                )
                            } else {
                                Icon(
                                    imageVector = Icons.Rounded.AutoStories,
                                    contentDescription = if (showThemedReading) "切回原文" else "AI 重构阅读",
                                    tint = if (showThemedReading) colors.accent else colors.topBarContent,
                                )
                            }
                        }

                        if (canMutate) {
                            IconButton(
                                onClick = {
                                    val nextFav = !loaded.isFavorite
                                    viewModel.updateItem(
                                        id = loaded.id,
                                        patch = ItemUpdatePatch(isFavorite = nextFav),
                                        successToast = if (nextFav) "已加入收藏" else "已取消收藏",
                                    )
                                },
                            ) {
                                Icon(
                                    imageVector = if (loaded.isFavorite) Icons.Rounded.Star else Icons.Outlined.StarBorder,
                                    contentDescription = if (loaded.isFavorite) "取消收藏" else "收藏",
                                    tint = if (loaded.isFavorite) colors.accent else colors.topBarContent,
                                )
                            }
                        }

                        IconButton(
                            onClick = {
                                navigator.navigate(AskSheetKey(itemId = loaded.id, title = loaded.title))
                            },
                        ) {
                            Icon(
                                imageVector = Icons.Rounded.AutoAwesome,
                                contentDescription = "本文问答",
                                tint = colors.topBarContent,
                            )
                        }

                        if (canMutate) {
                            Box {
                                IconButton(onClick = { showMoreMenu = true }) {
                                    Icon(
                                        imageVector = Icons.Rounded.MoreVert,
                                        contentDescription = stringResource(R.string.btn_more),
                                        tint = colors.topBarContent,
                                    )
                                }
                                DropdownMenu(
                                    expanded = showMoreMenu,
                                    onDismissRequest = { showMoreMenu = false },
                                ) {
                                    DropdownMenuItem(onClick = {
                                        showMoreMenu = false
                                        showNoteDialog = true
                                    }) {
                                        Text("编辑个人批注")
                                    }
                                    DropdownMenuItem(onClick = {
                                        showMoreMenu = false
                                        showCollectionDialog = true
                                    }) {
                                        Text("切换合集")
                                    }
                                    DropdownMenuItem(onClick = {
                                        showMoreMenu = false
                                        val nextPin = !loaded.isPinned
                                        viewModel.updateItem(
                                            id = loaded.id,
                                            patch = ItemUpdatePatch(isPinned = nextPin),
                                            successToast = if (nextPin) "已置顶" else "已取消置顶",
                                        )
                                    }) {
                                        Text(if (loaded.isPinned) "取消置顶" else "置顶条目")
                                    }
                                    DropdownMenuItem(onClick = {
                                        showMoreMenu = false
                                        val nextStatus = if (loaded.status == "archived") "active" else "archived"
                                        viewModel.updateItem(
                                            id = loaded.id,
                                            patch = ItemUpdatePatch(status = nextStatus),
                                            successToast = if (nextStatus == "archived") "已归档" else "已移出归档",
                                        )
                                    }) {
                                        Text(if (loaded.status == "archived") "移出归档" else "归档条目")
                                    }
                                    DropdownMenuItem(onClick = {
                                        showMoreMenu = false
                                        showTrashConfirm = true
                                    }) {
                                        Text("移入回收站", color = MaterialTheme.colors.error)
                                    }
                                }
                            }
                        }
                    }
                },
            )
        },
    ) { contentPadding ->
        if (loaded == null) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(contentPadding),
                contentAlignment = Alignment.Center,
            ) {
                if (itemResolved) {
                    Text(
                        text = "未在本地离线库找到该条目",
                        style = MaterialTheme.typography.body2,
                        color = colors.textSecondary,
                    )
                }
            }
        } else {
            val density = LocalDensity.current
            val topDp = contentPadding.calculateTopPadding().value.toInt()
            val bottomDp = contentPadding.calculateBottomPadding().value.toInt()
            val collectionName = remember(loaded.collectionId, collections) {
                loaded.collectionId?.let { id -> collections.firstOrNull { it.id == id }?.name } ?: "未归合集"
            }
            val tagNames = remember(loaded.tagIds, tags) {
                val map = tags.associate { it.id to it.name }
                loaded.tagIds.mapNotNull { map[it] }
            }
            val readerTheme = remember(colors, serverOrigin, topDp, bottomDp, canMutate, density) {
                ReaderThemeOptions(
                    dark = colors.isNightMode,
                    bgHex = colors.background.toCssHex(),
                    cardHex = colors.card.toCssHex(),
                    fgHex = colors.text.toCssHex(),
                    mutedHex = colors.textSecondary.toCssHex(),
                    borderHex = colors.divider.toCssHex(),
                    codeHex = colors.inset.toCssHex(),
                    accentHex = colors.accent.toCssHex(),
                    serverOrigin = serverOrigin,
                    safeTopPx = topDp,
                    safeBottomPx = bottomDp,
                    interactiveActions = canMutate,
                )
            }
            val html by produceState<String?>(
                initialValue = null,
                loaded,
                collectionName,
                tagNames,
                readerTheme,
                showThemedReading,
                themedResponse,
            ) {
                value = withContext(Dispatchers.Default) {
                    if (showThemedReading && themedResponse?.hasContent() == true) {
                        ReaderHtml.renderThemedReadingDocument(themedResponse!!, readerTheme)
                    } else {
                        ReaderHtml.renderItemReaderHtml(loaded, collectionName, tagNames, readerTheme)
                    }
                }
            }

            GuiZhiWebViewReader(
                html = html,
                serverOrigin = serverOrigin,
                backgroundColor = colors.background,
                mediaCacheManager = viewModel.mediaCacheManager,
                modifier = Modifier.fillMaxSize(),
                onWikiLink = { target ->
                    scope.launch {
                        val wiki = viewModel.findWikiByTarget(target)
                        if (wiki != null) {
                            navigator.navigate(WikiDetailKey(wiki.id, wiki.title))
                        } else {
                            AppToast.post("本地尚未同步词条：$target")
                        }
                    }
                },
                onItemLink = { itemId ->
                    navigator.navigate(ItemDetailKey(itemId))
                },
                onAction = { action ->
                    when (action) {
                        "edit-note" -> if (canMutate) showNoteDialog = true else AppToast.post("请先连接服务端")
                        "collection" -> if (canMutate) showCollectionDialog = true else AppToast.post("请先连接服务端")
                    }
                },
                onImageClick = { imageUrl ->
                    navigator.navigate(PhotoViewerKey(imageUrl))
                },
            )
        }
    }

    if (showNoteDialog && loaded != null) {
        EditUserNoteDialog(
            initialNote = loaded.userNote,
            onDismiss = { showNoteDialog = false },
            onSave = { nextNote ->
                showNoteDialog = false
                viewModel.updateItem(
                    id = loaded.id,
                    patch = ItemUpdatePatch(userNote = nextNote),
                    successToast = "个人批注已保存",
                )
            },
        )
    }

    if (showCollectionDialog && loaded != null) {
        CollectionPickerDialog(
            collections = collections,
            currentCollectionId = loaded.collectionId,
            onDismiss = { showCollectionDialog = false },
            onSelect = { selectedId ->
                showCollectionDialog = false
                if (selectedId == null) {
                    viewModel.updateItem(
                        id = loaded.id,
                        patch = ItemUpdatePatch(),
                        clearCollection = true,
                        successToast = "已移至未归合集",
                    )
                } else {
                    val colName = collections.firstOrNull { it.id == selectedId }?.name.orEmpty()
                    viewModel.updateItem(
                        id = loaded.id,
                        patch = ItemUpdatePatch(collectionId = selectedId),
                        successToast = "已归入「$colName」",
                    )
                }
            },
        )
    }

    if (showTrashConfirm && loaded != null) {
        AlertDialog(
            onDismissRequest = { showTrashConfirm = false },
            title = { Text("移入回收站") },
            text = { Text("确认将「${loaded.title.ifBlank { "此条目" }}」移入服务端回收站？") },
            confirmButton = {
                TextButton(onClick = {
                    showTrashConfirm = false
                    viewModel.moveToTrash(loaded.id) { navigator.navigateUp() }
                }) {
                    Text("移入回收站", color = MaterialTheme.colors.error)
                }
            },
            dismissButton = {
                TextButton(onClick = { showTrashConfirm = false }) {
                    Text(stringResource(R.string.button_cancel))
                }
            },
        )
    }
}

@Composable
fun WikiDetailScreen(
    key: WikiDetailKey,
    viewModel: DetailViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val scope = rememberCoroutineScope()

    val wikiFlow = remember(key.wikiId) { viewModel.observeWiki(key.wikiId) }
    val wiki by wikiFlow.collectAsStateWithLifecycle(initialValue = null)
    var wikiResolved by remember(key.wikiId) { mutableStateOf(false) }
    androidx.compose.runtime.LaunchedEffect(wikiFlow) {
        wikiFlow.collect {
            wikiResolved = true
        }
    }
    val connection by viewModel.connection.collectAsStateWithLifecycle()

    val loaded = wiki
    val serverOrigin = connection?.origin.orEmpty()

    GlassScaffold(
        sampleContent = false,
        topBar = {
            GlassTopBar(
                title = {
                    Text(
                        text = loaded?.title ?: key.title.ifEmpty { "Wiki 词条" },
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                navigationIcon = {
                    IconButton(onClick = { navigator.navigateUp() }) {
                        Icon(
                            painter = painterResource(R.drawable.ic_round_arrow_back),
                            contentDescription = stringResource(R.string.button_back),
                            tint = colors.topBarContent,
                        )
                    }
                },
            )
        },
    ) { contentPadding ->
        if (loaded == null) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(contentPadding),
                contentAlignment = Alignment.Center,
            ) {
                if (wikiResolved) {
                    Text(
                        text = "未在本地离线库找到该 Wiki 词条",
                        style = MaterialTheme.typography.body2,
                        color = colors.textSecondary,
                    )
                }
            }
        } else {
            val topDp = contentPadding.calculateTopPadding().value.toInt()
            val bottomDp = contentPadding.calculateBottomPadding().value.toInt()
            val sourceItemsFlow = remember(loaded.sourceItemIds) {
                viewModel.observeItemLinks(loaded.sourceItemIds)
            }
            val backlinksFlow = remember(loaded.id, loaded.title) {
                viewModel.observeWikiBacklinks(loaded.id, loaded.title)
            }
            val sourceItems by sourceItemsFlow.collectAsStateWithLifecycle(initialValue = emptyList())
            val backlinks by backlinksFlow.collectAsStateWithLifecycle(initialValue = emptyList())
            val readerTheme = remember(colors, serverOrigin, topDp, bottomDp) {
                ReaderThemeOptions(
                    dark = colors.isNightMode,
                    bgHex = colors.background.toCssHex(),
                    cardHex = colors.card.toCssHex(),
                    fgHex = colors.text.toCssHex(),
                    mutedHex = colors.textSecondary.toCssHex(),
                    borderHex = colors.divider.toCssHex(),
                    codeHex = colors.inset.toCssHex(),
                    accentHex = colors.accent.toCssHex(),
                    serverOrigin = serverOrigin,
                    safeTopPx = topDp,
                    safeBottomPx = bottomDp,
                )
            }
            val html by produceState<String?>(
                initialValue = null,
                loaded,
                readerTheme,
                backlinks,
                sourceItems,
            ) {
                value = withContext(Dispatchers.Default) {
                    ReaderHtml.renderWikiReaderHtmlWithLinks(
                        page = loaded,
                        theme = readerTheme,
                        backlinks = backlinks,
                        sourceItems = sourceItems,
                    )
                }
            }

            GuiZhiWebViewReader(
                html = html,
                serverOrigin = serverOrigin,
                backgroundColor = colors.background,
                mediaCacheManager = viewModel.mediaCacheManager,
                modifier = Modifier.fillMaxSize(),
                onWikiLink = { target ->
                    scope.launch {
                        val next = viewModel.findWikiByTarget(target)
                        if (next != null) {
                            navigator.navigate(WikiDetailKey(next.id, next.title))
                        } else {
                            AppToast.post("本地尚未同步词条：$target")
                        }
                    }
                },
                onItemLink = { itemId ->
                    navigator.navigate(ItemDetailKey(itemId))
                },
                onImageClick = { imageUrl ->
                    navigator.navigate(PhotoViewerKey(imageUrl))
                },
            )
        }
    }
}

@Composable
private fun EditUserNoteDialog(
    initialNote: String,
    onDismiss: () -> Unit,
    onSave: (String) -> Unit,
) {
    var draft by remember(initialNote) { mutableStateOf(initialNote) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("编辑个人批注（T1 个人真知）") },
        text = {
            OutlinedTextField(
                value = draft,
                onValueChange = { draft = it },
                modifier = Modifier.fillMaxWidth(),
                minLines = 4,
                maxLines = 8,
                placeholder = { Text("记录你的结论、实测结果或摘录原因…") },
            )
        },
        confirmButton = {
            TextButton(onClick = { onSave(draft.trim()) }) {
                Text("保存")
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) {
                Text(stringResource(R.string.button_cancel))
            }
        },
    )
}

@Composable
private fun CollectionPickerDialog(
    collections: List<SyncCollection>,
    currentCollectionId: String?,
    onDismiss: () -> Unit,
    onSelect: (String?) -> Unit,
) {
    val colors = ExtendedTheme.colors
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("选择合集") },
        text = {
            MyLazyColumn(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 320.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                item(key = "uncategorized") {
                    CollectionOptionRow(
                        name = "未归合集",
                        selected = currentCollectionId.isNullOrBlank(),
                        onClick = { onSelect(null) },
                    )
                }
                items(collections, key = { it.id }) { col ->
                    CollectionOptionRow(
                        name = col.name,
                        selected = col.id == currentCollectionId,
                        onClick = { onSelect(col.id) },
                    )
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onDismiss) {
                Text(stringResource(R.string.button_cancel), color = colors.textSecondary)
            }
        },
    )
}

@Composable
private fun CollectionOptionRow(
    name: String,
    selected: Boolean,
    onClick: () -> Unit,
) {
    val colors = ExtendedTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(SmoothCornerShape(12.dp))
            .background(if (selected) colors.accent.copy(alpha = 0.12f) else colors.background.copy(alpha = 0f))
            .clickable(onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = name,
            style = MaterialTheme.typography.body2,
            color = if (selected) colors.accent else colors.text,
            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
            modifier = Modifier.weight(1f),
        )
        if (selected) {
            Icon(
                imageVector = Icons.Rounded.Check,
                contentDescription = stringResource(R.string.desc_checked),
                tint = colors.accent,
                modifier = Modifier.size(18.dp),
            )
        }
    }
}
