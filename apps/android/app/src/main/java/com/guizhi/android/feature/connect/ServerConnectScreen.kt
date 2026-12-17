package com.guizhi.android.feature.connect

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
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.Icon
import androidx.compose.material.MaterialTheme
import androidx.compose.material.OutlinedTextField
import androidx.compose.material.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import com.guizhi.android.R
import com.guizhi.android.data.sync.SyncRepository
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.ui.components.SelectablePill
import com.guizhi.android.ui.components.SurfaceCard
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.Button
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.plus
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.SyncDomain
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import javax.inject.Inject

data class ServerConnectUiState(
    val connection: ServerConnection? = null,
    val lastSyncedAt: Long = 0L,
    val isConnecting: Boolean = false,
    val isSyncing: Boolean = false,
    val errorMessage: String? = null,
    val successMessage: String? = null,
)

@HiltViewModel
class ServerConnectViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
) : ViewModel() {
    private val busy = MutableStateFlow(false)
    private val error = MutableStateFlow<String?>(null)
    private val success = MutableStateFlow<String?>(null)

    val uiState: StateFlow<ServerConnectUiState> = combine(
        syncRepository.connectionFlow,
        syncRepository.syncMetaFlow,
        syncRepository.syncStatus,
        busy,
        combine(error, success) { e, s -> e to s },
    ) { conn, meta, syncStatus, connecting, (err, okMsg) ->
        ServerConnectUiState(
            connection = conn,
            lastSyncedAt = meta?.lastSyncedAt ?: 0L,
            isConnecting = connecting,
            isSyncing = syncStatus.isSyncing,
            errorMessage = err ?: syncStatus.lastError,
            successMessage = okMsg,
        )
    }.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000),
        initialValue = ServerConnectUiState(),
    )

    fun connectByPairingCode(raw: String, onConnected: () -> Unit) {
        if (busy.value) return
        viewModelScope.launch {
            busy.value = true
            error.value = null
            success.value = null
            try {
                val outcome = syncRepository.connectWithPairingCode(raw)
                val syncResult = syncRepository.syncNow()
                val summary = syncResult.fold(
                    onSuccess = { "已连接 ${outcome.connection.origin}，同步 ${it.fetchedItems} 条知识与 ${it.fetchedWikis} 篇 Wiki" },
                    onFailure = { "已保存凭据并验证通过，但首次同步失败：${it.message}" },
                )
                success.value = summary
                AppToast.post(summary)
                if (syncResult.isSuccess) onConnected()
            } catch (e: Exception) {
                val msg = e.message?.takeIf { it.isNotBlank() } ?: "连接失败，请检查地址与令牌"
                error.value = msg
                AppToast.post(msg)
            } finally {
                busy.value = false
            }
        }
    }

    fun connectManually(origin: String, token: String, deviceName: String, onConnected: () -> Unit) {
        if (busy.value) return
        viewModelScope.launch {
            busy.value = true
            error.value = null
            success.value = null
            try {
                val outcome = syncRepository.connect(origin, token, deviceName)
                val syncResult = syncRepository.syncNow()
                val summary = syncResult.fold(
                    onSuccess = { "已连接 ${outcome.connection.origin}，同步 ${it.fetchedItems} 条知识与 ${it.fetchedWikis} 篇 Wiki" },
                    onFailure = { "鉴权通过，但首次同步失败：${it.message}" },
                )
                success.value = summary
                AppToast.post(summary)
                if (syncResult.isSuccess) onConnected()
            } catch (e: Exception) {
                val msg = e.message?.takeIf { it.isNotBlank() } ?: "连接失败，请检查网络或配置"
                error.value = msg
                AppToast.post(msg)
            } finally {
                busy.value = false
            }
        }
    }

    fun syncNow(fullReset: Boolean = false) {
        viewModelScope.launch {
            error.value = null
            success.value = null
            syncRepository.syncNow(fullReset = fullReset).fold(
                onSuccess = {
                    val msg = "同步完成：更新 ${it.fetchedItems} 条知识，${it.fetchedWikis} 篇 Wiki"
                    success.value = msg
                    AppToast.post(msg)
                },
                onFailure = {
                    val msg = it.message ?: "同步失败"
                    error.value = msg
                    AppToast.post(msg)
                },
            )
        }
    }

    fun disconnect(clearCache: Boolean) {
        viewModelScope.launch {
            syncRepository.disconnect(clearOfflineCache = clearCache)
            error.value = null
            success.value = if (clearCache) "已断开服务端并清空离线缓存" else "已断开服务端（保留离线缓存）"
            AppToast.post(success.value.orEmpty())
        }
    }
}

private enum class ConnectInputMode(val label: String) {
    PairingCode("粘贴连接码"),
    Manual("手动填写"),
}

@Composable
fun ServerConnectScreen(
    viewModel: ServerConnectViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val state by viewModel.uiState.collectAsStateWithLifecycle()

    var mode by rememberSaveable { mutableStateOf(ConnectInputMode.PairingCode) }
    var pairingCode by rememberSaveable { mutableStateOf("") }
    var originInput by rememberSaveable { mutableStateOf(state.connection?.origin.orEmpty()) }
    var tokenInput by rememberSaveable { mutableStateOf("") }
    var deviceNameInput by rememberSaveable { mutableStateOf(state.connection?.deviceName.orEmpty()) }

    GlassScaffold(
        topBar = {
            GlassTopBar(
                title = { Text("连接归知服务端") },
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
        MyLazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = contentPadding.plus(
                PaddingValues(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 24.dp),
            ),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            state.connection?.let { conn ->
                item(key = "current", contentType = "current_conn") {
                    SurfaceCard {
                        Text(
                            text = "当前已连接服务端",
                            style = MaterialTheme.typography.subtitle2,
                            color = colors.accent,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Spacer(modifier = Modifier.height(6.dp))
                        Text(
                            text = conn.origin,
                            style = MaterialTheme.typography.subtitle1,
                            color = colors.text,
                            fontWeight = FontWeight.Medium,
                        )
                        val syncText = if (state.lastSyncedAt > 0L) {
                            "上次同步：${SyncDomain.formatRelativeTime(state.lastSyncedAt)}"
                        } else {
                            "尚未完成首次同步"
                        }
                        val deviceText = conn.deviceName.ifBlank { conn.deviceId.ifBlank { "Android 设备" } }
                        Text(
                            text = "设备：$deviceText · $syncText（凭据已由 Android Keystore AES-256-GCM 加密）",
                            style = MaterialTheme.typography.caption,
                            color = colors.textSecondary,
                        )
                        Spacer(modifier = Modifier.height(12.dp))
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(
                                onClick = { viewModel.syncNow(fullReset = false) },
                                enabled = !state.isSyncing && !state.isConnecting,
                            ) {
                                Text(if (state.isSyncing) "同步中…" else "增量同步")
                            }
                            Button(
                                onClick = { viewModel.syncNow(fullReset = true) },
                                enabled = !state.isSyncing && !state.isConnecting,
                            ) {
                                Text("全量重拉")
                            }
                        }
                        Spacer(modifier = Modifier.height(8.dp))
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            Text(
                                text = "断开（保留离线库）",
                                style = MaterialTheme.typography.caption,
                                color = colors.textSecondary,
                                modifier = Modifier.clickable { viewModel.disconnect(clearCache = false) },
                            )
                            Text(
                                text = "断开并清空缓存",
                                style = MaterialTheme.typography.caption,
                                color = colors.accent,
                                modifier = Modifier.clickable { viewModel.disconnect(clearCache = true) },
                            )
                        }
                    }
                }
            }

            item(key = "form", contentType = "connect_form") {
                SurfaceCard {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        ConnectInputMode.entries.forEach { tab ->
                            SelectablePill(
                                label = tab.label,
                                selected = tab == mode,
                                onClick = { mode = tab },
                                verticalPadding = 7.dp,
                            )
                        }
                    }
                    Spacer(modifier = Modifier.height(12.dp))

                    if (mode == ConnectInputMode.PairingCode) {
                        Text(
                            text = "在归知 Web 设置页签发设备令牌后，复制连接码粘贴至下方（支持 guizhi://connect?...、https://...#connect&token=... 与 JSON）。",
                            style = MaterialTheme.typography.caption,
                            color = colors.textSecondary,
                        )
                        Spacer(modifier = Modifier.height(10.dp))
                        OutlinedTextField(
                            value = pairingCode,
                            onValueChange = { pairingCode = it },
                            modifier = Modifier.fillMaxWidth(),
                            minLines = 3,
                            placeholder = { Text("guizhi://connect?url=https://...&token=gzt_...") },
                        )
                        Spacer(modifier = Modifier.height(12.dp))
                        Button(
                            onClick = {
                                viewModel.connectByPairingCode(pairingCode) { navigator.navigateUp() }
                            },
                            enabled = !state.isConnecting && !state.isSyncing,
                        ) {
                            if (state.isConnecting) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(16.dp),
                                    strokeWidth = 2.dp,
                                    color = colors.onAccent,
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                            }
                            Text(if (state.isConnecting) "验证并同步中…" else "解析并连接")
                        }
                    } else {
                        OutlinedTextField(
                            value = originInput,
                            onValueChange = { originInput = it },
                            modifier = Modifier.fillMaxWidth(),
                            singleLine = true,
                            label = { Text("服务端地址（HTTPS）") },
                            placeholder = { Text("https://guizhi.example.com") },
                        )
                        Spacer(modifier = Modifier.height(10.dp))
                        OutlinedTextField(
                            value = tokenInput,
                            onValueChange = { tokenInput = it },
                            modifier = Modifier.fillMaxWidth(),
                            singleLine = true,
                            visualTransformation = PasswordVisualTransformation(),
                            label = { Text("设备 Bearer Token") },
                            placeholder = { Text("gzt_...") },
                        )
                        Spacer(modifier = Modifier.height(10.dp))
                        OutlinedTextField(
                            value = deviceNameInput,
                            onValueChange = { deviceNameInput = it },
                            modifier = Modifier.fillMaxWidth(),
                            singleLine = true,
                            label = { Text("设备备注名（可选）") },
                            placeholder = { Text("例如：Android 主力机") },
                        )
                        Spacer(modifier = Modifier.height(12.dp))
                        Button(
                            onClick = {
                                viewModel.connectManually(originInput, tokenInput, deviceNameInput) {
                                    navigator.navigateUp()
                                }
                            },
                            enabled = !state.isConnecting && !state.isSyncing,
                        ) {
                            if (state.isConnecting) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(16.dp),
                                    strokeWidth = 2.dp,
                                    color = colors.onAccent,
                                )
                                Spacer(modifier = Modifier.width(8.dp))
                            }
                            Text(if (state.isConnecting) "验证并同步中…" else "验证并连接")
                        }
                    }

                    state.errorMessage?.let { err ->
                        Spacer(modifier = Modifier.height(10.dp))
                        Text(
                            text = err,
                            style = MaterialTheme.typography.caption,
                            color = MaterialTheme.colors.error,
                        )
                    }
                    state.successMessage?.let { ok ->
                        Spacer(modifier = Modifier.height(10.dp))
                        Text(
                            text = ok,
                            style = MaterialTheme.typography.caption,
                            color = colors.accent,
                        )
                    }
                }
            }
        }
    }
}
