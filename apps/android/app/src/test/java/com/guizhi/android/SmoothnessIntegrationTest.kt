package com.guizhi.android

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.material.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeUp
import androidx.compose.ui.unit.dp
import com.guizhi.android.feature.main.GuiZhiFloatingBottomBar
import com.guizhi.android.feature.main.rememberMainTabItems
import com.guizhi.android.navigation.transition.PageMorphHost
import com.guizhi.android.navigation.transition.rememberPageOrigin
import com.guizhi.android.ui.components.SelectablePill
import com.guizhi.android.ui.components.SurfaceCard
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.MyLazyColumn
import com.guizhi.android.ui.designsystem.PullRefresh
import com.guizhi.android.ui.designsystem.plus
import com.guizhi.android.ui.designsystem.rememberPageScrollState
import com.guizhi.android.ui.designsystem.theme.GuiZhiTheme
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertTrue

@RunWith(RobolectricTestRunner::class)
class SmoothnessIntegrationTest {
    @get:Rule
    val composeRule = createComposeRule()

    @Test
    fun myLazyColumnReportsScrollToGlassScaffoldAndTriggersCardOriginClick() {
        var clickedId: String? = null
        lateinit var capturedScroll: com.guizhi.android.ui.designsystem.PageScrollState
        val rows = (1..30).map { "条目卡片-$it" }

        composeRule.setContent {
            GuiZhiTheme {
                PageMorphHost {
                    val pageScroll = rememberPageScrollState()
                    capturedScroll = pageScroll
                    GlassScaffold(
                        largeTitle = true,
                        pageScroll = pageScroll,
                        topBar = { GlassTopBar(title = { Text("知识库") }) },
                    ) { contentPadding ->
                        PullRefresh(
                            refreshing = false,
                            onRefresh = {},
                            indicatorPadding = contentPadding,
                        ) {
                            MyLazyColumn(
                                modifier = Modifier
                                    .fillMaxSize()
                                    .testTag("library_list"),
                                contentPadding = contentPadding.plus(PaddingValues(16.dp)),
                            ) {
                                item(key = "pill") {
                                    SelectablePill(
                                        label = "个人真知",
                                        selected = true,
                                        onClick = {},
                                    )
                                }
                                items(rows, key = { it }) { label ->
                                    val origin = rememberPageOrigin()
                                    SurfaceCard(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .height(72.dp),
                                        origin = origin,
                                        onClick = { clickedId = label },
                                    ) {
                                        Text(label)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        composeRule.onNodeWithText("个人真知").assertIsDisplayed()
        composeRule.onNodeWithText("条目卡片-1").performClick()
        assertEquals("条目卡片-1", clickedId)

        // 向上滑动列表后，MyLazyColumn 必须向 PageScrollState 报告正的滚动像素偏移以驱动大标题折叠与顶栏渐进模糊
        composeRule.onNodeWithTag("library_list").performTouchInput { swipeUp() }
        composeRule.waitForIdle()
        val scrolledAfterSwipe = composeRule.runOnIdle { capturedScroll.scrolled }
        assertNotNull(scrolledAfterSwipe)
        assertTrue(scrolledAfterSwipe > 0, "Expected MyLazyColumn to report positive scroll offset, got $scrolledAfterSwipe")
    }

    @Test
    fun floatingBottomBarSyncsWithPagerAndReselectScrollsToTop() {
        var selectedIdx by mutableIntStateOf(0)
        var reselectCount = 0
        val observedSelections = mutableListOf<Int>()

        composeRule.setContent {
            GuiZhiTheme {
                val tabItems = rememberMainTabItems()
                val pagerState = rememberPagerState(initialPage = 0) { tabItems.size }
                var programmaticScroll by androidx.compose.runtime.remember { androidx.compose.runtime.mutableStateOf(false) }

                if (observedSelections.lastOrNull() != selectedIdx) {
                    observedSelections.add(selectedIdx)
                }

                androidx.compose.runtime.LaunchedEffect(selectedIdx) {
                    if (pagerState.currentPage != selectedIdx || pagerState.currentPageOffsetFraction != 0f) {
                        programmaticScroll = true
                        try {
                            pagerState.animateScrollToPage(selectedIdx)
                        } finally {
                            programmaticScroll = false
                        }
                    }
                }

                androidx.compose.runtime.LaunchedEffect(pagerState) {
                    androidx.compose.runtime.snapshotFlow { pagerState.settledPage }.collect { page ->
                        if (!programmaticScroll && selectedIdx != page) {
                            selectedIdx = page
                        }
                    }
                }

                GlassScaffold(
                    bottomBar = {
                        GuiZhiFloatingBottomBar(
                            items = tabItems,
                            selectedIndex = selectedIdx,
                            pagerState = pagerState,
                            onSelect = { idx ->
                                if (idx == pagerState.currentPage && idx == selectedIdx && !pagerState.isScrollInProgress) {
                                    reselectCount++
                                } else {
                                    selectedIdx = idx
                                }
                            },
                        )
                    },
                ) { padding ->
                    HorizontalPager(
                        state = pagerState,
                        modifier = Modifier.fillMaxSize(),
                        beyondViewportPageCount = 0,
                    ) { page ->
                        Text(
                            text = "TabPage-$page-${padding.calculateBottomPadding().value.toInt()}",
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
            }
        }

        composeRule.onNodeWithText("采集").performClick()
        composeRule.onNodeWithText("Wiki").performClick()
        composeRule.waitForIdle()
        assertEquals(2, selectedIdx)
        // 验证切换序列严格单调演进，不发生 settledPage 反向回写造成的 0 -> 1 -> 0 闪烁跳变
        assertEquals(listOf(0, 1, 2), observedSelections)
        composeRule.onNodeWithText("TabPage-2", substring = true).assertIsDisplayed()

        // 再次点击当前已选中的底栏 Tab 应触发回顶回调
        composeRule.onNodeWithText("Wiki").performClick()
        composeRule.waitForIdle()
        assertEquals(1, reselectCount)
    }

    @Test
    fun pageMorphHostDrivesCardToPageTransitionInsidePageDisplay() {
        var morphMatchedOnOpen = false

        composeRule.setContent {
            GuiZhiTheme {
                PageMorphHost {
                    val backStack = com.guizhi.android.navigation.rememberAppBackStack()
                    val origins = com.guizhi.android.navigation.transition.LocalPageOrigins.current
                    val entries = androidx.navigation3.runtime.rememberDecoratedNavEntries(
                        backStack = backStack,
                        entryDecorators = listOf(
                            androidx.navigation3.runtime.rememberSaveableStateHolderNavEntryDecorator(),
                        ),
                        entryProvider = androidx.navigation3.runtime.entryProvider {
                            entry<com.guizhi.android.navigation.Page>(
                                clazzContentKey = { it.id },
                            ) { page ->
                                when (page.key) {
                                    com.guizhi.android.navigation.MainKey -> {
                                        val origin = rememberPageOrigin()
                                        SurfaceCard(
                                            origin = origin,
                                            onClick = {
                                                backStack.add(
                                                    com.guizhi.android.navigation.Page(
                                                        com.guizhi.android.navigation.AppearanceKey,
                                                    ),
                                                )
                                            },
                                        ) {
                                            Text("打开外观页卡片")
                                        }
                                    }
                                    else -> {
                                        if (origins?.morph != null) {
                                            morphMatchedOnOpen = true
                                        }
                                        Text("目标详情页已展开")
                                    }
                                }
                            }
                        },
                    )
                    val strategies = listOf(
                        com.guizhi.android.navigation.transition.FramedSinglePaneSceneStrategy<androidx.navigation3.runtime.NavKey>(),
                    )
                    val scenes = com.guizhi.android.navigation.transition.rememberPageScenes(entries, strategies)
                    val overlap = com.guizhi.android.navigation.transition.PageTransitions.rememberOverlap()
                    com.guizhi.android.navigation.transition.PageDisplay(
                        scenes = scenes,
                        peek = null,
                        modifier = Modifier.fillMaxSize(),
                    ) { from, to, peek ->
                        com.guizhi.android.navigation.transition.PageTransitions.between(
                            from = from,
                            to = to,
                            overlap = overlap,
                            relayout = false,
                            peek = peek,
                            origins = origins,
                        )
                    }
                }
            }
        }

        composeRule.onNodeWithText("打开外观页卡片").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithText("目标详情页已展开").assertIsDisplayed()
        assertTrue(morphMatchedOnOpen, "Expected PageOrigins morph transition to activate when opening page from SurfaceCard")
    }
}
