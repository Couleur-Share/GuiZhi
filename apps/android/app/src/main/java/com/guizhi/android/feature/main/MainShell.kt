package com.guizhi.android.feature.main

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import com.guizhi.android.feature.capture.CaptureScreen
import com.guizhi.android.feature.detail.ReaderWebViewPool
import com.guizhi.android.feature.library.LibraryScreen
import com.guizhi.android.feature.settings.SettingsScreen
import com.guizhi.android.feature.wiki.WikiScreen
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.LocalChromePadding
import com.guizhi.android.ui.designsystem.LocalNavigationRailShown
import com.guizhi.android.ui.designsystem.rememberPageScrollState
import com.guizhi.core.designsystem.theme.Motion
import kotlinx.coroutines.launch
import kotlin.math.abs

/**
 * 归知安卓端四 Tab 主界面（知识库 / 采集 / Wiki / 设置）：
 * - 手机上采用底部悬浮毛玻璃胶囊栏（支持 Pager 实时跟手插值、液态玻璃透镜拖拽与重按回顶）；
 * - 平板/宽屏上切换为左侧 NavigationRail + 双栏 ListDetailScene，并自动关闭外层底栏模糊采样；
 * - 首帧空闲后自动预热离线阅读器 WebView 实例，确保点击卡片展开详情页零冷启动顿挫。
 */
@Composable
fun MainPage() {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val tabs = LocalMainTabs.current
    val items = rememberMainTabItems()
    val selectedIndex = items.indexOfFirst { it.id == tabs.selected }.coerceAtLeast(0)
    val pagerState = rememberPagerState(initialPage = selectedIndex) { items.size }

    val libraryScroll = rememberPageScrollState()
    val captureScroll = rememberPageScrollState()
    val wikiScroll = rememberPageScrollState()
    val settingsScroll = rememberPageScrollState()

    fun scrollStateOf(tabId: MainTabId) = when (tabId) {
        MainTabId.Library -> libraryScroll
        MainTabId.Capture -> captureScroll
        MainTabId.Wiki -> wikiScroll
        MainTabId.Settings -> settingsScroll
    }

    LaunchedEffect(Unit) {
        ReaderWebViewPool.scheduleIdleWarmUp(context)
    }

    var programmaticScroll by remember { mutableStateOf(false) }

    // 唯一的代码切页驱动源，避免点击回调与 LaunchedEffect 双协程抢占 Pager MutatorMutex
    LaunchedEffect(selectedIndex, items.size) {
        if (pagerState.currentPage != selectedIndex || pagerState.currentPageOffsetFraction != 0f) {
            programmaticScroll = true
            try {
                if (abs(selectedIndex - pagerState.currentPage) > 1) {
                    pagerState.scrollToPage(selectedIndex)
                } else {
                    pagerState.animateScrollToPage(selectedIndex, animationSpec = Motion.page())
                }
            } finally {
                programmaticScroll = false
            }
        }
    }

    val currentItems by rememberUpdatedState(items)
    LaunchedEffect(pagerState) {
        snapshotFlow { pagerState.settledPage }.collect { page ->
            if (!programmaticScroll) {
                currentItems.getOrNull(page)?.let { item ->
                    if (tabs.selected != item.id) {
                        tabs.selected = item.id
                    }
                }
            }
        }
    }

    val showBottomBar = !LocalNavigationRailShown.current

    GlassScaffold(
        bottomBar = {
            if (showBottomBar) {
                GuiZhiFloatingBottomBar(
                    items = items,
                    selectedIndex = selectedIndex,
                    pagerState = pagerState,
                    onSelect = { idx ->
                        val target = items.getOrNull(idx) ?: return@GuiZhiFloatingBottomBar
                        if (idx == pagerState.currentPage && tabs.selected == target.id && !pagerState.isScrollInProgress) {
                            scope.launch { scrollStateOf(target.id).scrollToTop() }
                        } else {
                            tabs.selected = target.id
                        }
                    },
                )
            }
        },
        sampleContent = showBottomBar,
    ) { scaffoldPadding ->
        val bottomChromePadding = if (showBottomBar) {
            PaddingValues(bottom = scaffoldPadding.calculateBottomPadding())
        } else {
            PaddingValues(0.dp)
        }
        CompositionLocalProvider(LocalChromePadding provides bottomChromePadding) {
            Box(modifier = Modifier.fillMaxSize()) {
                HorizontalPager(
                    state = pagerState,
                    modifier = Modifier.fillMaxSize(),
                    beyondViewportPageCount = 3,
                ) { page ->
                    when (items[page].id) {
                        MainTabId.Library -> LibraryScreen(pageScroll = libraryScroll)
                        MainTabId.Capture -> CaptureScreen(pageScroll = captureScroll)
                        MainTabId.Wiki -> WikiScreen(pageScroll = wikiScroll)
                        MainTabId.Settings -> SettingsScreen(pageScroll = settingsScroll)
                    }
                }
            }
        }
    }
}
