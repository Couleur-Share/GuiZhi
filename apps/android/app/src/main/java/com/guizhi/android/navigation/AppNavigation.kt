package com.guizhi.android.navigation

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.navigation3.rememberViewModelStoreNavEntryDecorator
import androidx.navigation3.runtime.NavBackStack
import androidx.navigation3.runtime.NavKey
import androidx.navigation3.runtime.entryProvider
import androidx.navigation3.runtime.rememberDecoratedNavEntries
import androidx.navigation3.runtime.rememberSaveableStateHolderNavEntryDecorator
import androidx.navigation3.scene.SceneStrategy
import com.guizhi.android.R
import com.guizhi.android.data.settings.SettingKeys
import com.guizhi.android.data.settings.rememberSettings
import com.guizhi.android.feature.ask.AskSheet
import com.guizhi.android.feature.capture.ClientCaptureScreen
import com.guizhi.android.feature.connect.ServerConnectScreen
import com.guizhi.android.feature.detail.ItemDetailScreen
import com.guizhi.android.feature.detail.WikiDetailScreen
import com.guizhi.android.feature.main.GuiZhiNavigationRail
import com.guizhi.android.feature.main.LocalMainTabs
import com.guizhi.android.feature.main.MainPage
import com.guizhi.android.feature.main.MainTabId
import com.guizhi.android.feature.main.MainTabs
import com.guizhi.android.feature.main.rememberMainTabItems
import com.guizhi.android.feature.photoview.PhotoLightboxScreen
import com.guizhi.android.feature.settings.AppearanceSettingsScreen
import com.guizhi.android.navigation.transition.FramedSinglePaneSceneStrategy
import com.guizhi.android.navigation.transition.LeadingChrome
import com.guizhi.android.navigation.transition.LocalIsPop
import com.guizhi.android.navigation.transition.LocalLeadingChrome
import com.guizhi.android.navigation.transition.LocalPageOrigins
import com.guizhi.android.navigation.transition.LocalPagePeek
import com.guizhi.android.navigation.transition.PageBackHandler
import com.guizhi.android.navigation.transition.PageDisplay
import com.guizhi.android.navigation.transition.PageMorphHost
import com.guizhi.android.navigation.transition.PagePeek
import com.guizhi.android.navigation.transition.PageTransitions
import com.guizhi.android.navigation.transition.rememberPageScenes
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.LocalNavigationRailShown
import com.guizhi.android.ui.designsystem.adaptive.LocalWindowSizeClass
import com.guizhi.android.ui.designsystem.adaptive.WindowHeightSizeClass
import com.guizhi.android.ui.designsystem.adaptive.WindowWidthSizeClass

val LocalIsTopEntry = compositionLocalOf { true }

@Composable
fun AppNavigation(
    sharedText: String? = null,
    onSharedTextConsumed: () -> Unit = {},
) {
    val backStack = rememberAppBackStack()
    val tabs = rememberSaveable(saver = MainTabs.Saver) { MainTabs() }
    val sharedReceivedToast = stringResource(R.string.toast_shared_received)

    LaunchedEffect(sharedText) {
        val text = sharedText?.takeIf { it.isNotBlank() } ?: return@LaunchedEffect
        tabs.sharedDraft = text
        tabs.selected = MainTabId.Capture
        while (backStack.size > 1) backStack.removeAt(backStack.lastIndex)
        AppToast.post(sharedReceivedToast)
        onSharedTextConsumed()
    }

    PageMorphHost {
        AppNavDisplay(
            backStack = backStack,
            tabs = tabs,
        )
    }
}

@Composable
private fun KeyContent(key: Key) {
    when (key) {
        MainKey -> MainPage()
        is ItemDetailKey -> ItemDetailScreen(key)
        is WikiDetailKey -> WikiDetailScreen(key)
        ServerConnectKey -> ServerConnectScreen()
        AppearanceKey -> AppearanceSettingsScreen()
        is AskSheetKey -> AskSheet(key)
        is PhotoViewerKey -> PhotoLightboxScreen(key)
        is ClientCaptureKey -> ClientCaptureScreen(key)
    }
}

private fun Key.metadata(): Map<String, Any> = when (presentation) {
    Presentation.Sheet -> BottomSheetSceneStrategy.bottomSheet()
    Presentation.Page -> paneRole(paneRole)
}

@Composable
fun AppNavDisplay(
    backStack: NavBackStack<NavKey>,
    tabs: MainTabs,
    modifier: Modifier = Modifier,
    sceneStrategies: List<SceneStrategy<NavKey>> = emptyList(),
) {
    val windowSizeClass = LocalWindowSizeClass.current
    val twoPane = windowSizeClass.widthSizeClass == WindowWidthSizeClass.Expanded &&
        windowSizeClass.heightSizeClass != WindowHeightSizeClass.Compact
    val wide = windowSizeClass.widthSizeClass != WindowWidthSizeClass.Compact
    val showRail = wide && backStack.firstOrNull()?.key == MainKey
    val roomy = wide && windowSizeClass.heightSizeClass != WindowHeightSizeClass.Compact

    val listDetailState = rememberListDetailState()
    val onBack: () -> Unit = remember(backStack) {
        { if (backStack.size > 1) backStack.removeAt(backStack.lastIndex) }
    }
    val strategies = remember(twoPane, roomy, sceneStrategies, listDetailState, onBack) {
        listOf(
            DialogSceneStrategy<NavKey>(onBack),
            BottomSheetSceneStrategy<NavKey>(onBack),
            FormSheetSceneStrategy<NavKey>(roomy, onBack),
        ) +
            sceneStrategies +
            listOfNotNull(if (twoPane) listDetailState.strategy else null) +
            FramedSinglePaneSceneStrategy()
    }

    val navigator = remember(backStack) { BackStackNavigator(backStack) }
    SideEffect { navigator.twoPane = twoPane }
    val overlap = PageTransitions.rememberOverlap()
    val ids = backStack.map { (it as Page).id }
    val previousIds = remember { mutableStateOf(ids) }
    val railJump = remember { RailJump() }
    val change = remember(ids) {
        val previous = previousIds.value
        previousIds.value = ids
        BackStackChange(before = previous.toSet(), after = ids.toSet(), jump = railJump.pending)
            .also { railJump.pending = false }
    }
    val isPop = remember(ids) {
        change.before.size > ids.size && change.before.containsAll(ids)
    }
    val previousTwoPane = remember { mutableStateOf(twoPane) }
    val relayout = remember(ids, twoPane) {
        val changed = previousTwoPane.value != twoPane
        previousTwoPane.value = twoPane
        changed
    }

    CompositionLocalProvider(
        LocalMainTabs provides tabs,
        LocalNavigationRailShown provides showRail,
        LocalIsPop provides isPop,
        LocalBackStackChange provides change,
    ) {
        var railWidth by remember { mutableStateOf(0.dp) }
        val density = LocalDensity.current
        var coverShown by remember { mutableStateOf(false) }
        var sheetShown by remember { mutableStateOf(false) }
        val chrome = remember(railWidth, showRail) {
            LeadingChrome(if (showRail) railWidth else 0.dp) { it.paneRole == PaneRole.Full }
        }
        val tabItems = rememberMainTabItems()
        val selectedIndex = tabItems.indexOfFirst { it.id == tabs.selected }.coerceAtLeast(0)

        Box(modifier = modifier.fillMaxSize()) {
            if (showRail && (overlap.value || !coverShown)) {
                Box(modifier = Modifier.onSizeChanged { railWidth = with(density) { it.width.toDp() } }) {
                    GuiZhiNavigationRail(
                        items = tabItems,
                        selectedIndex = selectedIndex,
                        showLabels = windowSizeClass.heightSizeClass != WindowHeightSizeClass.Compact,
                        onSelect = { idx ->
                            val target = tabItems[idx].id
                            if (backStack.size > 1) {
                                railJump.pending = true
                                while (backStack.size > 1) backStack.removeAt(backStack.lastIndex)
                            }
                            tabs.selected = target
                        },
                    )
                }
            }
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .drawWithContent {
                        val left = if (coverShown || sheetShown || !showRail) 0f else railWidth.toPx()
                        clipRect(left = left, top = 0f, right = size.width, bottom = size.height) {
                            this@drawWithContent.drawContent()
                        }
                    },
            ) {
                val pagePeek = remember { PagePeek() }
                val pageOrigins = LocalPageOrigins.current
                val entries = rememberDecoratedNavEntries(
                    backStack = backStack,
                    entryDecorators = listOf(
                        rememberSaveableStateHolderNavEntryDecorator(),
                        rememberViewModelStoreNavEntryDecorator(),
                    ),
                    entryProvider = entryProvider {
                        entry<Page>(
                            clazzContentKey = { it.id },
                            metadata = { it.key.metadata() },
                        ) { page ->
                            val isTop = backStack.lastOrNull() == page
                            val pageNavigator = remember(navigator, page) { navigator.forPage(page) }
                            CompositionLocalProvider(
                                LocalIsTopEntry provides isTop,
                                LocalNavigator provides pageNavigator,
                            ) {
                                if (page.key.paneRole == PaneRole.Detail) {
                                    ReadingWidth { KeyContent(page.key) }
                                } else {
                                    KeyContent(page.key)
                                }
                            }
                        }
                    },
                )
                val scenes = rememberPageScenes(entries, strategies)
                PageBackHandler(scenes, pagePeek, onBack)
                CompositionLocalProvider(
                    LocalPagePeek provides pagePeek,
                    LocalLeadingChrome provides chrome,
                ) {
                    PageDisplay(
                        scenes = scenes,
                        peek = pagePeek,
                        modifier = Modifier.fillMaxSize(),
                        onShown = { shown ->
                            coverShown = shown.any { chrome.covers(it) }
                            sheetShown = shown.any { isFormSheet(it) }
                        },
                    ) { from, to, peek ->
                        PageTransitions.between(
                            from,
                            to,
                            overlap,
                            relayout,
                            peek,
                            pageOrigins,
                            chrome.takeIf { showRail },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun rememberListDetailState(): ListDetailStateHolder {
    val settings = rememberSettings()
    return remember(settings) {
        val state = ListDetailState()
        settings[SettingKeys.ListPaneWidth]?.let { state.listWidth = it.dp }
        ListDetailStateHolder(
            state = state,
            strategy = ListDetailSceneStrategy(state) { width -> settings[SettingKeys.ListPaneWidth] = width?.value },
        )
    }
}

private class ListDetailStateHolder(
    val state: ListDetailState,
    val strategy: ListDetailSceneStrategy<NavKey>,
)

private class RailJump {
    var pending = false
}
