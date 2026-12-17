package com.guizhi.android.feature.main

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AutoStories
import androidx.compose.material.icons.outlined.BookmarkBorder
import androidx.compose.material.icons.outlined.Create
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.rounded.AutoStories
import androidx.compose.material.icons.rounded.Bookmark
import androidx.compose.material.icons.rounded.Create
import androidx.compose.material.icons.rounded.Settings
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import com.guizhi.android.R
import kotlinx.collections.immutable.ImmutableList
import kotlinx.collections.immutable.persistentListOf

enum class MainTabId(val id: String) {
    Library("library"),
    Capture("capture"),
    Wiki("wiki"),
    Settings("settings"),
    ;

    companion object {
        fun of(id: String): MainTabId = entries.firstOrNull { it.id == id } ?: Library
    }
}

@Immutable
data class MainTabItem(
    val id: MainTabId,
    val label: String,
    val icon: ImageVector,
    val selectedIcon: ImageVector,
)

@Stable
class MainTabs(initial: MainTabId = MainTabId.Library) {
    var selected by mutableStateOf(initial)
    var sharedDraft by mutableStateOf("")

    companion object {
        val Saver: Saver<MainTabs, String> = Saver(
            save = { it.selected.id },
            restore = { MainTabs(MainTabId.of(it)) },
        )
    }
}

val LocalMainTabs = compositionLocalOf { MainTabs() }

@Composable
fun rememberMainTabItems(): ImmutableList<MainTabItem> = persistentListOf(
    MainTabItem(
        id = MainTabId.Library,
        label = stringResource(R.string.tab_library),
        icon = Icons.Outlined.BookmarkBorder,
        selectedIcon = Icons.Rounded.Bookmark,
    ),
    MainTabItem(
        id = MainTabId.Capture,
        label = stringResource(R.string.tab_capture),
        icon = Icons.Outlined.Create,
        selectedIcon = Icons.Rounded.Create,
    ),
    MainTabItem(
        id = MainTabId.Wiki,
        label = stringResource(R.string.tab_wiki),
        icon = Icons.Outlined.AutoStories,
        selectedIcon = Icons.Rounded.AutoStories,
    ),
    MainTabItem(
        id = MainTabId.Settings,
        label = stringResource(R.string.tab_settings),
        icon = Icons.Outlined.Settings,
        selectedIcon = Icons.Rounded.Settings,
    ),
)
