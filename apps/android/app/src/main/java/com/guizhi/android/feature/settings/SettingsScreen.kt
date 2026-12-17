package com.guizhi.android.feature.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material.Icon
import androidx.compose.material.MaterialTheme
import androidx.compose.material.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.ChevronRight
import androidx.compose.material.icons.rounded.Link
import androidx.compose.material.icons.rounded.Palette
import androidx.compose.material.icons.rounded.Storage
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import com.guizhi.android.BuildConfig
import com.guizhi.android.R
import com.guizhi.android.data.media.MediaCacheManager
import com.guizhi.android.data.settings.Appearance
import com.guizhi.android.data.settings.ColorStyle
import com.guizhi.android.data.settings.SettingKeys
import com.guizhi.android.data.settings.ThemeSettings
import com.guizhi.android.data.settings.settingAsMutableState
import com.guizhi.android.data.sync.SyncRepository
import com.guizhi.android.navigation.AppearanceKey
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.ServerConnectKey
import com.guizhi.android.navigation.transition.rememberPageOrigin
import com.guizhi.android.ui.components.SelectablePill
import com.guizhi.android.ui.components.SurfaceCard
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.PageScrollState
import com.guizhi.android.ui.designsystem.Switch
import com.guizhi.android.ui.designsystem.plus
import com.guizhi.android.ui.designsystem.rememberPageScrollState
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.android.ui.designsystem.theme.ThemeUtil
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.SyncDomain
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import javax.inject.Inject

data class SettingsSummaryState(
    val connection: ServerConnection? = null,
    val itemCount: Int = 0,
    val wikiCount: Int = 0,
    val lastSyncedAt: Long = 0L,
    val mediaCacheBytes: Long = 0L,
)

@HiltViewModel
class SettingsViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
    private val mediaCacheManager: MediaCacheManager,
) : ViewModel() {
    private val mediaBytesFlow = kotlinx.coroutines.flow.MutableStateFlow(0L)

    val uiState: StateFlow<SettingsSummaryState> = combine(
        syncRepository.connectionFlow,
        syncRepository.itemCountFlow,
        syncRepository.wikiCountFlow,
        syncRepository.syncMetaFlow,
        mediaBytesFlow,
    ) { conn, itemCount, wikiCount, meta, mediaBytes ->
        SettingsSummaryState(
            connection = conn,
            itemCount = itemCount,
            wikiCount = wikiCount,
            lastSyncedAt = meta?.lastSyncedAt ?: 0L,
            mediaCacheBytes = mediaBytes,
        )
    }.stateIn(
        scope = viewModelScope,
        started = SharingStarted.WhileSubscribed(5_000),
        initialValue = SettingsSummaryState(),
    )

    init {
        refreshMediaCacheSize()
    }

    fun refreshMediaCacheSize() {
        viewModelScope.launch {
            mediaBytesFlow.value = mediaCacheManager.totalSizeBytes()
        }
    }

    fun clearOfflineCache() {
        viewModelScope.launch {
            syncRepository.clearOfflineCache()
            mediaCacheManager.clearAll()
            mediaBytesFlow.value = 0L
            AppToast.post("已清空离线知识库与媒体缓存")
        }
    }
}

@Composable
fun SettingsScreen(
    pageScroll: PageScrollState = rememberPageScrollState(),
    viewModel: SettingsViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val state by viewModel.uiState.collectAsStateWithLifecycle()

    GlassScaffold(
        largeTitle = true,
        pageScroll = pageScroll,
        topBar = {
            GlassTopBar(title = { Text(stringResource(R.string.tab_settings)) })
        },
    ) { contentPadding ->
        MyLazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = contentPadding.plus(
                PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            ),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            item(key = "server", contentType = "nav_card") {
                val origin = rememberPageOrigin()
                SurfaceCard(
                    origin = origin,
                    onClick = { navigator.navigate(ServerConnectKey) },
                ) {
                    val subtitle = state.connection?.let { conn ->
                        val syncText = if (state.lastSyncedAt > 0L) {
                            "上次同步 ${SyncDomain.formatRelativeTime(state.lastSyncedAt)}"
                        } else {
                            "尚未同步"
                        }
                        "${conn.origin} · $syncText"
                    } ?: "未连接 · 点击粘贴连接码或配置 HTTPS 地址与设备令牌"
                    SettingsNavRow(
                        icon = Icons.Rounded.Link,
                        title = "服务端连接",
                        subtitle = subtitle,
                    )
                }
            }
            item(key = "cache", contentType = "info_card") {
                SurfaceCard {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Icon(
                            imageVector = Icons.Rounded.Storage,
                            contentDescription = null,
                            tint = colors.accent,
                            modifier = Modifier.size(22.dp),
                        )
                        Spacer(modifier = Modifier.width(12.dp))
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                text = "本地离线缓存（Room + FTS4）",
                                style = MaterialTheme.typography.subtitle2,
                                color = colors.text,
                                fontWeight = FontWeight.Medium,
                            )
                            Spacer(modifier = Modifier.height(2.dp))
                            val mediaMb = String.format("%.1f MB", state.mediaCacheBytes / (1024.0 * 1024.0))
                            Text(
                                text = "已缓存 ${state.itemCount} 条知识、${state.wikiCount} 篇 Wiki、媒体 $mediaMb",
                                style = MaterialTheme.typography.caption,
                                color = colors.textSecondary,
                            )
                        }
                        if (state.itemCount > 0 || state.wikiCount > 0 || state.mediaCacheBytes > 0L) {
                            Text(
                                text = "清空",
                                style = MaterialTheme.typography.caption,
                                color = colors.accent,
                                fontWeight = FontWeight.SemiBold,
                                modifier = Modifier.clickable { viewModel.clearOfflineCache() },
                            )
                        }
                    }
                }
            }
            item(key = "appearance", contentType = "nav_card") {
                val origin = rememberPageOrigin()
                SurfaceCard(
                    origin = origin,
                    onClick = { navigator.navigate(AppearanceKey) },
                ) {
                    SettingsNavRow(
                        icon = Icons.Rounded.Palette,
                        title = "外观与动效",
                        subtitle = "浅色 / 深色 / 纯黑 / 莫奈动态取色、毛玻璃与减弱动效",
                    )
                }
            }
            item(key = "about", contentType = "info_card") {
                SurfaceCard {
                    Text(
                        text = "关于归知 Android",
                        style = MaterialTheme.typography.subtitle2,
                        color = colors.text,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Spacer(modifier = Modifier.height(6.dp))
                    Text(
                        text = "版本 ${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})\n" +
                            "许可协议：GPL-3.0（UI 设计系统、弹簧动效与 Navigation 3 转场骨架抽离自 HuanCheng65/Oolong）",
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                    )
                }
            }
        }
    }
}

@Composable
fun AppearanceSettingsScreen() {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val themeSettings by remember { ThemeUtil.settingsState }
    var reduceMotion by settingAsMutableState(SettingKeys.ReduceMotion)
    var reduceTransparency by settingAsMutableState(SettingKeys.ReduceTransparency)
    var predictiveBack by settingAsMutableState(SettingKeys.PredictiveBack)

    GlassScaffold(
        topBar = {
            GlassTopBar(
                title = { Text("外观与动效") },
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
            item(key = "theme_mode") {
                SurfaceCard {
                    Text(
                        text = "明暗模式（支持 ThemeChangeFade 交叉渐变）",
                        style = MaterialTheme.typography.subtitle2,
                        color = colors.text,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Spacer(modifier = Modifier.height(10.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(
                            Appearance.System to "跟随系统",
                            Appearance.Light to "浅色",
                            Appearance.Dark to "深色",
                        ).forEach { (mode, label) ->
                            SelectablePill(
                                label = label,
                                selected = themeSettings.appearance == mode,
                                onClick = { ThemeUtil.updateSettings { it.copy(appearance = mode) } },
                                verticalPadding = 7.dp,
                            )
                        }
                    }
                }
            }
            item(key = "color_style") {
                SurfaceCard {
                    Text(
                        text = "色彩风格（Oolong Plain / Bright / Monet）",
                        style = MaterialTheme.typography.subtitle2,
                        color = colors.text,
                        fontWeight = FontWeight.SemiBold,
                    )
                    Spacer(modifier = Modifier.height(10.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(
                            ColorStyle.Plain to "素雅",
                            ColorStyle.Bright to "亮彩",
                            ColorStyle.Monet to "莫奈取色",
                        ).forEach { (style, label) ->
                            SelectablePill(
                                label = label,
                                selected = themeSettings.style == style,
                                onClick = { ThemeUtil.updateSettings { it.copy(style = style) } },
                                verticalPadding = 7.dp,
                            )
                        }
                    }
                    Spacer(modifier = Modifier.height(12.dp))
                    Text(
                        text = "强调色",
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                    )
                    Spacer(modifier = Modifier.height(8.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf(
                            ThemeSettings.ACCENT_DYNAMIC to "系统动态",
                            ThemeUtil.THEME_BLUE to "知海蓝",
                            ThemeUtil.THEME_GREEN to "青竹绿",
                            ThemeUtil.THEME_PURPLE to "暮山紫",
                        ).forEach { (accent, label) ->
                            SelectablePill(
                                label = label,
                                selected = themeSettings.accent == accent,
                                onClick = { ThemeUtil.updateSettings { it.copy(accent = accent) } },
                                verticalPadding = 7.dp,
                            )
                        }
                    }
                }
            }
            item(key = "motion_toggles") {
                SurfaceCard {
                    ToggleRow(
                        title = "预测返回手势（PagePeek）",
                        subtitle = "侧滑返回时实时预览下方页面",
                        checked = predictiveBack,
                        onCheckedChange = { predictiveBack = it },
                    )
                    Spacer(modifier = Modifier.height(12.dp))
                    ToggleRow(
                        title = "减弱动效（ReduceMotion）",
                        subtitle = "所有弹簧收敛为无回弹阻尼",
                        checked = reduceMotion,
                        onCheckedChange = { reduceMotion = it },
                    )
                    Spacer(modifier = Modifier.height(12.dp))
                    ToggleRow(
                        title = "降低透明度",
                        subtitle = "关闭 Haze 实时毛玻璃，改用实色表面",
                        checked = reduceTransparency,
                        onCheckedChange = { reduceTransparency = it },
                    )
                }
            }
        }
    }
}

@Composable
private fun SettingsNavRow(
    icon: ImageVector,
    title: String,
    subtitle: String,
) {
    val colors = ExtendedTheme.colors
    Row(verticalAlignment = Alignment.CenterVertically) {
        Icon(
            imageVector = icon,
            contentDescription = null,
            tint = colors.accent,
            modifier = Modifier.size(22.dp),
        )
        Spacer(modifier = Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = title,
                style = MaterialTheme.typography.subtitle2,
                color = colors.text,
                fontWeight = FontWeight.Medium,
            )
            Spacer(modifier = Modifier.height(2.dp))
            Text(
                text = subtitle,
                style = MaterialTheme.typography.caption,
                color = colors.textSecondary,
            )
        }
        Icon(
            imageVector = Icons.Rounded.ChevronRight,
            contentDescription = null,
            tint = colors.textSecondary,
        )
    }
}

@Composable
private fun ToggleRow(
    title: String,
    subtitle: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
) {
    val colors = ExtendedTheme.colors
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = title,
                style = MaterialTheme.typography.subtitle2,
                color = colors.text,
                fontWeight = FontWeight.Medium,
            )
            Text(
                text = subtitle,
                style = MaterialTheme.typography.caption,
                color = colors.textSecondary,
            )
        }
        Spacer(modifier = Modifier.width(12.dp))
        Switch(checked = checked, onCheckedChange = onCheckedChange)
    }
}
