package com.guizhi.android.feature.ask

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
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
import androidx.compose.material.icons.rounded.Send
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import com.guizhi.android.data.sync.SyncRepository
import com.guizhi.android.navigation.AskSheetKey
import com.guizhi.android.navigation.ItemDetailKey
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.ServerConnectKey
import com.guizhi.android.navigation.WikiDetailKey
import com.guizhi.android.ui.components.surfaceCardInteractive
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.designsystem.theme.SmoothCornerShape
import com.guizhi.core.model.AskCitation
import com.guizhi.core.model.AskHistoryCitation
import com.guizhi.core.model.AskHistoryEntry
import com.guizhi.core.model.AskMarkdownParser
import com.guizhi.core.model.AskRequestBody
import com.guizhi.core.model.InlineRun
import com.guizhi.core.model.InlineRunKind
import com.guizhi.core.model.RichBlock
import com.guizhi.core.model.RichBlockKind
import com.guizhi.core.model.ServerConnection
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.collections.immutable.ImmutableList
import kotlinx.collections.immutable.persistentListOf
import kotlinx.collections.immutable.toImmutableList
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import java.util.UUID
import javax.inject.Inject

@Immutable
data class AskTurnState(
    val id: String = UUID.randomUUID().toString(),
    val question: String,
    val answer: String = "",
    val model: String = "",
    val error: String = "",
    val pending: Boolean = true,
    val warnings: ImmutableList<String> = persistentListOf(),
    val citations: ImmutableList<AskCitation> = persistentListOf(),
)

// 两种问答都只使用最近三轮。核对版本无需回传来源标题或摘录。
internal fun List<AskTurnState>.askHistory(knowledge: Boolean): List<AskHistoryEntry> =
    filter { !it.pending && it.error.isEmpty() && it.answer.isNotBlank() }
        .takeLast(3)
        .map { turn ->
            val refs = turn.citations
                .filter {
                    if (knowledge) it.kind == "wiki" || it.kind == "item" else it.kind == "article"
                }
                .map {
                    // 旧时间片只有更新时间，不能当作正文版本或转写指纹。
                    val version = if (it.kind == "item" && it.startMs != null && !it.sourceVersion.startsWith("transcript:")) {
                        ""
                    } else {
                        it.sourceVersion
                    }
                    AskHistoryCitation(it.kind, it.id, version)
                }
            AskHistoryEntry(turn.question, turn.answer, refs)
        }

@HiltViewModel
class AskViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
) : ViewModel() {
    val connection: StateFlow<ServerConnection?> = syncRepository.connectionFlow.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000),
        initialValue = null,
    )

    private val _turns = MutableStateFlow<List<AskTurnState>>(emptyList())
    val turns: StateFlow<List<AskTurnState>> = _turns.asStateFlow()

    fun sendQuestion(question: String, itemId: String?) {
        val clean = question.trim()
        if (clean.isEmpty()) return
        if (_turns.value.any { it.pending }) return

        val knowledge = itemId.isNullOrBlank()
        val history = _turns.value.askHistory(knowledge)

        val turnId = UUID.randomUUID().toString()
        _turns.update { it + AskTurnState(id = turnId, question = clean, pending = true) }

        viewModelScope.launch {
            val req = AskRequestBody(
                mode = if (knowledge) "knowledge" else "article",
                question = clean,
                itemId = itemId.orEmpty(),
                view = "body",
                history = history,
            )
            syncRepository.ask(req).fold(
                onSuccess = { resp ->
                    _turns.update { list ->
                        list.map { turn ->
                            if (turn.id == turnId) {
                                turn.copy(
                                    answer = resp.answer.ifBlank { "服务端未返回有效回答" },
                                    model = resp.model,
                                    warnings = resp.warnings.toImmutableList(),
                                    citations = resp.citations.toImmutableList(),
                                    pending = false,
                                )
                            } else {
                                turn
                            }
                        }
                    }
                },
                onFailure = { err ->
                    _turns.update { list ->
                        list.map { turn ->
                            if (turn.id == turnId) {
                                turn.copy(
                                    error = err.message ?: "问答请求失败，请检查网络连接",
                                    pending = false,
                                )
                            } else {
                                turn
                            }
                        }
                    }
                },
            )
        }
    }

    fun retryTurn(turnId: String, itemId: String?) {
        val target = _turns.value.firstOrNull { it.id == turnId } ?: return
        _turns.update { it.filterNot { t -> t.id == turnId } }
        sendQuestion(target.question, itemId)
    }
}

@Composable
fun AskSheet(
    key: AskSheetKey,
    viewModel: AskViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val connection by viewModel.connection.collectAsStateWithLifecycle()
    val turns by viewModel.turns.collectAsStateWithLifecycle()
    var input by remember { mutableStateOf("") }
    val isPending = turns.any { it.pending }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 14.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(
                imageVector = Icons.Rounded.AutoAwesome,
                contentDescription = null,
                tint = colors.accent,
                modifier = Modifier.size(20.dp),
            )
            Spacer(modifier = Modifier.width(8.dp))
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = if (key.itemId != null) "本文问答" else "全库问答",
                    style = MaterialTheme.typography.subtitle1,
                    color = colors.text,
                    fontWeight = FontWeight.SemiBold,
                )
                if (key.title.isNotBlank()) {
                    Text(
                        text = key.title,
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }

        Spacer(modifier = Modifier.height(12.dp))

        if (connection == null) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(SmoothCornerShape(14.dp))
                    .background(colors.card)
                    .clickable { navigator.navigate(ServerConnectKey) }
                    .padding(14.dp),
            ) {
                Text(
                    text = "AI 问答需要连接归知服务端；点击此处前往配置连接",
                    style = MaterialTheme.typography.body2,
                    color = colors.accent,
                )
            }
            Spacer(modifier = Modifier.height(16.dp))
            return
        }

        if (turns.isEmpty()) {
            val presets = if (key.itemId != null) {
                listOf("总结这篇文章的核心结论", "有哪些可落地的实操步骤？", "文章里的关键风险或前提是什么？")
            } else {
                listOf("我近期记录过哪些排障或架构结论？", "帮我梳理个人真知（T1）里的核心要点")
            }
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    text = "快捷提问（遵循 T1 个人真知 > T2 Wiki > T3 剪藏 信源优先级）",
                    style = MaterialTheme.typography.caption,
                    color = colors.textSecondary,
                )
                presets.forEach { preset ->
                    val shape = remember { SmoothCornerShape(12.dp) }
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .surfaceCardInteractive(
                                shape = shape,
                                backgroundColor = colors.inset,
                                onClick = { viewModel.sendQuestion(preset, key.itemId) },
                            )
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                    ) {
                        Text(
                            text = preset,
                            style = MaterialTheme.typography.body2,
                            color = colors.text,
                        )
                    }
                }
            }
        } else {
            MyLazyColumn(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 420.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                items(turns, key = { it.id }, contentType = { "ask_turn" }) { turn ->
                    AskTurnCard(
                        turn = turn,
                        onRetry = { viewModel.retryTurn(turn.id, key.itemId) },
                        onCitationClick = { cite ->
                            when (cite.kind) {
                                "wiki" -> if (cite.id.isNotBlank()) navigator.navigate(WikiDetailKey(cite.id, cite.title))
                                "item", "article" -> if (cite.id.isNotBlank()) navigator.navigate(ItemDetailKey(cite.id, cite.title))
                            }
                        },
                    )
                }
            }
        }

        Spacer(modifier = Modifier.height(12.dp))
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            OutlinedTextField(
                value = input,
                onValueChange = { input = it },
                modifier = Modifier.weight(1f),
                maxLines = 3,
                placeholder = { Text(if (key.itemId != null) "针对本文继续提问…" else "向个人知识库提问…") },
            )
            Spacer(modifier = Modifier.width(8.dp))
            IconButton(
                enabled = input.isNotBlank() && !isPending,
                onClick = {
                    val q = input
                    input = ""
                    viewModel.sendQuestion(q, key.itemId)
                },
            ) {
                if (isPending) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(20.dp),
                        strokeWidth = 2.dp,
                        color = colors.accent,
                    )
                } else {
                    Icon(
                        imageVector = Icons.Rounded.Send,
                        contentDescription = "发送问题",
                        tint = if (input.isNotBlank()) colors.accent else colors.textDisabled,
                    )
                }
            }
        }
        Spacer(modifier = Modifier.height(8.dp))
    }
}

@Composable
private fun AskTurnCard(
    turn: AskTurnState,
    onRetry: () -> Unit,
    onCitationClick: (AskCitation) -> Unit,
) {
    val colors = ExtendedTheme.colors
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(SmoothCornerShape(16.dp))
            .background(colors.card)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            text = turn.question,
            style = MaterialTheme.typography.subtitle2,
            color = colors.accent,
            fontWeight = FontWeight.SemiBold,
        )
        when {
            turn.pending -> {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(16.dp),
                        strokeWidth = 2.dp,
                        color = colors.accent,
                    )
                    Spacer(modifier = Modifier.width(8.dp))
                    Text(
                        text = "正在检索知识库并生成回答…",
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                    )
                }
            }
            turn.error.isNotBlank() -> {
                Text(
                    text = turn.error,
                    style = MaterialTheme.typography.body2,
                    color = MaterialTheme.colors.error,
                )
                Text(
                    text = "点击重试",
                    style = MaterialTheme.typography.caption,
                    color = colors.accent,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.clickable(onClick = onRetry),
                )
            }
            else -> {
                val blocks = remember(turn.answer) { AskMarkdownParser.parseRichBlocks(turn.answer) }
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    blocks.forEach { block -> RichBlockView(block) }
                }
                if (turn.model.isNotBlank()) {
                    Text(
                        text = "模型：${turn.model}",
                        style = MaterialTheme.typography.overline,
                        color = colors.textDisabled,
                    )
                }
                if (turn.warnings.isNotEmpty()) {
                    Text(
                        text = turn.warnings.joinToString("；"),
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                    )
                }
                if (turn.citations.isNotEmpty()) {
                    Spacer(modifier = Modifier.height(2.dp))
                    Text(
                        text = "引用来源（${turn.citations.size}）",
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                        fontWeight = FontWeight.Medium,
                    )
                    turn.citations.forEach { cite ->
                        val shape = remember { SmoothCornerShape(10.dp) }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .surfaceCardInteractive(
                                    shape = shape,
                                    backgroundColor = colors.inset,
                                    onClick = if (cite.id.isNotBlank()) {
                                        { onCitationClick(cite) }
                                    } else {
                                        null
                                    },
                                )
                                .padding(horizontal = 10.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Box(
                                modifier = Modifier
                                    .clip(CircleShape)
                                    .background(colors.accent.copy(alpha = 0.14f))
                                    .padding(horizontal = 6.dp, vertical = 2.dp),
                            ) {
                                Text(
                                    text = "[${cite.ordinal}]",
                                    style = MaterialTheme.typography.overline,
                                    color = colors.accent,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                            Spacer(modifier = Modifier.width(8.dp))
                            Column(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = cite.title.ifBlank { cite.id },
                                    style = MaterialTheme.typography.caption,
                                    color = colors.text,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (cite.snippet.isNotBlank()) {
                                    Text(
                                        text = cite.snippet,
                                        style = MaterialTheme.typography.overline,
                                        color = colors.textSecondary,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            if (cite.id.isNotBlank()) {
                                Icon(
                                    imageVector = Icons.Rounded.ChevronRight,
                                    contentDescription = null,
                                    tint = colors.textSecondary,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun RichBlockView(block: RichBlock) {
    val colors = ExtendedTheme.colors
    when (block.kind) {
        RichBlockKind.Heading -> {
            InlineRunsText(
                runs = block.runs,
                style = MaterialTheme.typography.subtitle2.copy(fontWeight = FontWeight.Bold, color = colors.text),
            )
        }
        RichBlockKind.Quote -> {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(SmoothCornerShape(8.dp))
                    .background(colors.inset)
                    .padding(horizontal = 10.dp, vertical = 6.dp),
            ) {
                InlineRunsText(
                    runs = block.runs,
                    style = MaterialTheme.typography.caption.copy(color = colors.textSecondary),
                )
            }
        }
        RichBlockKind.Bullet -> {
            Row(modifier = Modifier.fillMaxWidth()) {
                Text(
                    text = block.prefix,
                    style = MaterialTheme.typography.body2,
                    color = colors.accent,
                )
                InlineRunsText(
                    runs = block.runs,
                    style = MaterialTheme.typography.body2.copy(color = colors.text),
                    modifier = Modifier.weight(1f),
                )
            }
        }
        RichBlockKind.CodeBlock -> {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(SmoothCornerShape(8.dp))
                    .background(colors.inset)
                    .padding(10.dp),
            ) {
                Text(
                    text = block.text,
                    style = MaterialTheme.typography.caption.copy(fontFamily = FontFamily.Monospace),
                    color = colors.text,
                )
            }
        }
        RichBlockKind.Paragraph -> {
            InlineRunsText(
                runs = block.runs,
                style = MaterialTheme.typography.body2.copy(color = colors.text),
            )
        }
    }
}

@Composable
private fun InlineRunsText(
    runs: List<InlineRun>,
    style: androidx.compose.ui.text.TextStyle,
    modifier: Modifier = Modifier,
) {
    val colors = ExtendedTheme.colors
    val annotated = remember(runs, colors.accent, colors.inset) {
        buildAnnotatedString {
            for (run in runs) {
                when (run.kind) {
                    InlineRunKind.Text -> append(run.text)
                    InlineRunKind.Bold -> withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append(run.text) }
                    InlineRunKind.Code -> withStyle(
                        SpanStyle(fontFamily = FontFamily.Monospace, background = colors.inset),
                    ) { append(" ${run.text} ") }
                    InlineRunKind.Cite -> withStyle(
                        SpanStyle(color = colors.accent, fontWeight = FontWeight.SemiBold),
                    ) { append(run.text) }
                }
            }
        }
    }
    Text(text = annotated, style = style, modifier = modifier)
}
