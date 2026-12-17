package com.guizhi.android.feature.capture

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.Icon
import androidx.compose.material.MaterialTheme
import androidx.compose.material.OutlinedTextField
import androidx.compose.material.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.DeleteOutline
import androidx.compose.material.icons.rounded.OpenInBrowser
import androidx.compose.material.icons.rounded.Refresh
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
import com.guizhi.android.feature.main.LocalMainTabs
import com.guizhi.android.navigation.ClientCaptureKey
import com.guizhi.android.navigation.ItemDetailKey
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.ServerConnectKey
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
import com.guizhi.core.database.CaptureDraftEntity
import com.guizhi.core.model.CaptureRouter
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.ServerImportTask
import com.guizhi.core.model.SyncCollection
import com.guizhi.core.model.SyncDomain
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.collections.immutable.ImmutableList
import kotlinx.collections.immutable.persistentListOf
import kotlinx.collections.immutable.toImmutableList
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import javax.inject.Inject

@Immutable
data class CaptureUiState(
    val connection: ServerConnection? = null,
    val collections: ImmutableList<SyncCollection> = persistentListOf(),
    val drafts: ImmutableList<CaptureDraftEntity> = persistentListOf(),
    val imports: ImmutableList<ServerImportTask> = persistentListOf(),
    val isSubmitting: Boolean = false,
    val isRefreshingImports: Boolean = false,
    val refreshResultMessage: String? = null,
)

@HiltViewModel
class CaptureViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
) : ViewModel() {
    private val submitting = MutableStateFlow(false)
    private val refreshingImports = MutableStateFlow(false)
    private val refreshResult = MutableStateFlow<String?>(null)
    private val imports = MutableStateFlow<List<ServerImportTask>>(emptyList())

    val uiState: StateFlow<CaptureUiState> = combine(
        syncRepository.connectionFlow,
        syncRepository.collectionsFlow,
        syncRepository.captureDraftsFlow,
        imports,
        combine(submitting, refreshingImports, refreshResult) { s, r, msg -> Triple(s, r, msg) },
    ) { conn, cols, drafts, serverImports, (sub, ref, msg) ->
        CaptureUiState(
            connection = conn,
            collections = cols.toImmutableList(),
            drafts = drafts.toImmutableList(),
            imports = serverImports.toImmutableList(),
            isSubmitting = sub,
            isRefreshingImports = ref,
            refreshResultMessage = msg,
        )
    }
        .flowOn(Dispatchers.Default)
        .stateIn(
            scope = viewModelScope,
            started = SharingStarted.WhileSubscribed(5_000),
            initialValue = CaptureUiState(),
        )

    fun refreshImports(fromPull: Boolean = false) {
        if (refreshingImports.value || uiState.value.connection == null) return
        viewModelScope.launch {
            refreshingImports.value = true
            syncRepository.listImports(12).fold(
                onSuccess = { page ->
                    imports.value = page.entries
                    if (fromPull) {
                        refreshResult.value = "导入队列已刷新（${page.entries.size} 条）"
                    }
                },
                onFailure = { err ->
                    if (fromPull) {
                        refreshResult.value = err.message ?: "刷新失败"
                    }
                },
            )
            refreshingImports.value = false
        }
    }

    fun clearRefreshResult() {
        refreshResult.value = null
    }

    fun submitInput(
        rawText: String,
        asTextOnly: Boolean,
        collectionId: String,
        existingDraftId: String? = null,
        onNeedClientCapture: (url: String, userNote: String, label: String) -> Unit,
        onSubmitted: () -> Unit,
    ) {
        val text = rawText.trim()
        if (text.isEmpty() || submitting.value) return
        val mode = if (asTextOnly) "text" else "auto"

        if (!asTextOnly) {
            val mustClient = CaptureRouter.findMustClientCaptureTarget(text, mode)
            if (mustClient != null) {
                if (uiState.value.connection == null) {
                    saveOfflineDraft(text, collectionId, "未连接服务端，已存离线草稿", existingDraftId)
                    onSubmitted()
                    return
                }
                onNeedClientCapture(mustClient.url, mustClient.userNote, mustClient.label)
                return
            }
        }

        if (uiState.value.connection == null) {
            saveOfflineDraft(text, collectionId, "尚未连接服务端，已暂存离线草稿", existingDraftId)
            onSubmitted()
            return
        }

        viewModelScope.launch {
            submitting.value = true
            try {
                val split = CaptureRouter.splitMixedInput(text, mode)
                if (split.urls.isEmpty()) {
                    val title = CaptureRouter.deriveNoteTitle(split.textOnly)
                    syncRepository.createManualNote(title, split.textOnly, collectionId).fold(
                        onSuccess = {
                            existingDraftId?.let { syncRepository.deleteDraft(it) }
                            AppToast.post("已保存为 T1 个人笔记")
                            onSubmitted()
                        },
                        onFailure = { err ->
                            syncRepository.saveDraft(text, collectionId, err.message ?: "提交失败", existingDraftId)
                            AppToast.post("提交失败，已保留至离线草稿：${err.message}")
                        },
                    )
                } else {
                    syncRepository.enqueueLinks(split.urls, split.userNote, collectionId).fold(
                        onSuccess = { receipts ->
                            existingDraftId?.let { syncRepository.deleteDraft(it) }
                            val noteTip = if (split.userNote.isNotBlank()) "（已保留个人附言）" else ""
                            AppToast.post("已入队 ${receipts.size} 条链接$noteTip")
                            refreshImports()
                            onSubmitted()
                        },
                        onFailure = { err ->
                            syncRepository.saveDraft(text, collectionId, err.message ?: "提交失败", existingDraftId)
                            AppToast.post("网络异常，已转存离线草稿：${err.message}")
                        },
                    )
                }
            } finally {
                submitting.value = false
            }
        }
    }

    fun saveOfflineDraft(
        rawText: String,
        collectionId: String,
        reason: String = "",
        existingId: String? = null,
    ) {
        val text = rawText.trim()
        if (text.isEmpty()) return
        viewModelScope.launch {
            syncRepository.saveDraft(text, collectionId, reason, existingId)
            AppToast.post(reason.ifBlank { "已保存到离线草稿队列" })
        }
    }

    fun deleteDraft(id: String) {
        viewModelScope.launch {
            syncRepository.deleteDraft(id)
        }
    }

    fun retryImportTask(taskId: String) {
        viewModelScope.launch {
            syncRepository.retryImport(taskId).fold(
                onSuccess = {
                    AppToast.post("已触发重试")
                    refreshImports()
                },
                onFailure = { err ->
                    AppToast.post(err.message ?: "重试失败")
                },
            )
        }
    }
}

@Composable
fun CaptureScreen(
    pageScroll: PageScrollState = rememberPageScrollState(),
    viewModel: CaptureViewModel = hiltViewModel(),
) {
    val tabs = LocalMainTabs.current
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val state by viewModel.uiState.collectAsStateWithLifecycle()

    var draft by remember(tabs.sharedDraft) { mutableStateOf(tabs.sharedDraft) }
    var textOnlyMode by rememberSaveable { mutableStateOf(false) }
    var selectedCollectionId by rememberSaveable { mutableStateOf("") }

    LaunchedEffect(state.connection?.origin) {
        if (state.connection != null) viewModel.refreshImports()
    }

    val splitPreview = remember(draft, textOnlyMode) {
        CaptureRouter.splitMixedInput(draft, if (textOnlyMode) "text" else "auto")
    }
    val highRiskTarget = remember(draft, textOnlyMode) {
        if (textOnlyMode) null else CaptureRouter.findMustClientCaptureTarget(draft, "auto")
    }
    val singleUrl = splitPreview.urls.singleOrNull()

    GlassScaffold(
        largeTitle = true,
        pageScroll = pageScroll,
        topBar = {
            GlassTopBar(
                title = { Text(stringResource(R.string.tab_capture)) },
                actions = {
                    if (state.connection != null) {
                        IconButton(
                            onClick = { viewModel.refreshImports() },
                            enabled = !state.isRefreshingImports,
                        ) {
                            Icon(
                                imageVector = Icons.Rounded.Refresh,
                                contentDescription = "刷新导入队列",
                                tint = colors.topBarContent,
                            )
                        }
                    }
                },
            )
        },
    ) { contentPadding ->
        PullRefresh(
            refreshing = state.isRefreshingImports,
            onRefresh = { viewModel.refreshImports(fromPull = true) },
            enabled = state.connection != null,
            indicatorPadding = contentPadding,
            result = state.refreshResultMessage,
            onResultShown = viewModel::clearRefreshResult,
        ) {
            MyLazyColumn(
                modifier = Modifier.fillMaxSize(),
                contentPadding = contentPadding.plus(
                    PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
                ),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                item(key = "composer", contentType = "composer") {
                    SurfaceCard {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            SelectablePill(
                                label = "智能识别",
                                selected = !textOnlyMode,
                                onClick = { textOnlyMode = false },
                            )
                            SelectablePill(
                                label = "纯个人笔记 (T1)",
                                selected = textOnlyMode,
                                onClick = { textOnlyMode = true },
                            )
                        }
                        Spacer(modifier = Modifier.height(10.dp))
                        OutlinedTextField(
                            value = draft,
                            onValueChange = {
                                draft = it
                                tabs.sharedDraft = it
                            },
                            modifier = Modifier.fillMaxWidth(),
                            minLines = 4,
                            maxLines = 8,
                            placeholder = { Text("粘贴链接、分享口令或直接记录笔记…（支持从微信/浏览器/小红书/抖音系统分享直达）") },
                        )

                        if (splitPreview.urls.isNotEmpty() && splitPreview.userNote.isNotBlank()) {
                            Spacer(modifier = Modifier.height(8.dp))
                            Text(
                                text = "已剥离平台口令，保留附言：${splitPreview.userNote}",
                                style = MaterialTheme.typography.caption,
                                color = colors.accent,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }

                        if (highRiskTarget != null) {
                            Spacer(modifier = Modifier.height(8.dp))
                            Text(
                                text = "检测到「${highRiskTarget.label}」高风控链接：将拉起应用内浏览器在手机住宅网下抓取载荷回传服务端",
                                style = MaterialTheme.typography.caption,
                                color = colors.accent,
                            )
                        }

                        if (state.collections.isNotEmpty()) {
                            Spacer(modifier = Modifier.height(10.dp))
                            LazyRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                item(key = "col_none") {
                                    SelectablePill(
                                        label = "未归合集",
                                        selected = selectedCollectionId.isEmpty(),
                                        onClick = { selectedCollectionId = "" },
                                    )
                                }
                                items(state.collections, key = { it.id }) { col ->
                                    SelectablePill(
                                        label = col.name,
                                        selected = selectedCollectionId == col.id,
                                        onClick = { selectedCollectionId = col.id },
                                    )
                                }
                            }
                        }

                        Spacer(modifier = Modifier.height(12.dp))
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Button(
                                enabled = draft.isNotBlank() && !state.isSubmitting,
                                onClick = {
                                    viewModel.submitInput(
                                        rawText = draft,
                                        asTextOnly = textOnlyMode,
                                        collectionId = selectedCollectionId,
                                        onNeedClientCapture = { url, note, label ->
                                            navigator.navigate(
                                                ClientCaptureKey(
                                                    url = url,
                                                    userNote = note,
                                                    collectionId = selectedCollectionId,
                                                    platformLabel = label,
                                                ),
                                            )
                                        },
                                        onSubmitted = {
                                            draft = ""
                                            tabs.sharedDraft = ""
                                        },
                                    )
                                },
                            ) {
                                if (state.isSubmitting) {
                                    CircularProgressIndicator(
                                        modifier = Modifier.size(16.dp),
                                        strokeWidth = 2.dp,
                                        color = colors.onAccent,
                                    )
                                    Spacer(modifier = Modifier.width(6.dp))
                                }
                                val btnText = when {
                                    state.isSubmitting -> "提交中…"
                                    state.connection == null -> "存为离线草稿"
                                    highRiskTarget != null -> "应用内抓取并入库"
                                    textOnlyMode || splitPreview.urls.isEmpty() -> "保存笔记"
                                    else -> "采集 ${splitPreview.urls.size} 条链接"
                                }
                                Text(btnText)
                            }

                            if (singleUrl != null && highRiskTarget == null && state.connection != null) {
                                IconButton(
                                    onClick = {
                                        val route = CaptureRouter.detectHighRiskRoute(singleUrl)
                                        navigator.navigate(
                                            ClientCaptureKey(
                                                url = singleUrl,
                                                userNote = splitPreview.userNote,
                                                collectionId = selectedCollectionId,
                                                platformLabel = route.label.ifEmpty { "应用内抓取" },
                                            ),
                                        )
                                    },
                                ) {
                                    Icon(
                                        imageVector = Icons.Rounded.OpenInBrowser,
                                        contentDescription = "改用应用内浏览器抓取",
                                        tint = colors.accent,
                                    )
                                }
                            }
                        }
                    }
                }

                if (state.drafts.isNotEmpty()) {
                    item(key = "drafts_header", contentType = "section_header") {
                        Text(
                            text = "离线待发草稿（${state.drafts.size}）",
                            style = MaterialTheme.typography.subtitle2,
                            color = colors.text,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                    items(state.drafts, key = { "draft_${it.id}" }, contentType = { "draft_card" }) { item ->
                        SurfaceCard {
                            Text(
                                text = item.rawText,
                                style = MaterialTheme.typography.body2,
                                color = colors.text,
                                maxLines = 3,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (item.lastError.isNotBlank()) {
                                Spacer(modifier = Modifier.height(4.dp))
                                Text(
                                    text = item.lastError,
                                    style = MaterialTheme.typography.caption,
                                    color = colors.textSecondary,
                                )
                            }
                            Spacer(modifier = Modifier.height(8.dp))
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Text(
                                    text = if (state.connection == null) "先连服务端" else "重新发送",
                                    style = MaterialTheme.typography.caption,
                                    color = colors.accent,
                                    fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier.clickable {
                                        if (state.connection == null) {
                                            navigator.navigate(ServerConnectKey)
                                        } else {
                                            viewModel.submitInput(
                                                rawText = item.rawText,
                                                asTextOnly = false,
                                                collectionId = item.collectionId,
                                                existingDraftId = item.id,
                                                onNeedClientCapture = { url, note, label ->
                                                    navigator.navigate(
                                                        ClientCaptureKey(
                                                            url = url,
                                                            userNote = note,
                                                            collectionId = item.collectionId,
                                                            platformLabel = label,
                                                        ),
                                                    )
                                                },
                                                onSubmitted = {},
                                            )
                                        }
                                    },
                                )
                                Spacer(modifier = Modifier.weight(1f))
                                IconButton(onClick = { viewModel.deleteDraft(item.id) }) {
                                    Icon(
                                        imageVector = Icons.Rounded.DeleteOutline,
                                        contentDescription = "删除草稿",
                                        tint = colors.textSecondary,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                            }
                        }
                    }
                }

                if (state.imports.isNotEmpty()) {
                    item(key = "imports_header", contentType = "section_header") {
                        Text(
                            text = "近期服务端导入任务",
                            style = MaterialTheme.typography.subtitle2,
                            color = colors.text,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                    items(state.imports, key = { "imp_${it.id}" }, contentType = { "import_card" }) { task ->
                        val origin = rememberPageOrigin()
                        val statusLabel = when (task.status) {
                            "completed" -> "已完成"
                            "processing" -> "处理中"
                            "pending" -> "排队中"
                            "failed" -> "失败"
                            "duplicate" -> "已去重"
                            else -> task.status
                        }
                        SurfaceCard(
                            origin = if (task.resultItemId.isNotBlank()) origin else null,
                            onClick = if (task.resultItemId.isNotBlank()) {
                                { navigator.navigate(ItemDetailKey(task.resultItemId, task.displayName)) }
                            } else {
                                null
                            },
                        ) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(
                                    text = statusLabel,
                                    style = MaterialTheme.typography.overline,
                                    color = if (task.status == "failed") MaterialTheme.colors.error else colors.accent,
                                    fontWeight = FontWeight.SemiBold,
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                                Text(
                                    text = task.displayName.ifBlank { task.sourceInput },
                                    style = MaterialTheme.typography.body2,
                                    color = colors.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    text = SyncDomain.formatRelativeTime(task.updatedAt),
                                    style = MaterialTheme.typography.overline,
                                    color = colors.textDisabled,
                                )
                            }
                            if (task.error.isNotBlank()) {
                                Spacer(modifier = Modifier.height(6.dp))
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    Text(
                                        text = task.error,
                                        style = MaterialTheme.typography.caption,
                                        color = MaterialTheme.colors.error,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    Spacer(modifier = Modifier.width(8.dp))
                                    Text(
                                        text = "重试",
                                        style = MaterialTheme.typography.caption,
                                        color = colors.accent,
                                        fontWeight = FontWeight.SemiBold,
                                        modifier = Modifier.clickable { viewModel.retryImportTask(task.id) },
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
