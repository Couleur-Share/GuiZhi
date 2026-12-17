package com.guizhi.android.navigation

import kotlinx.serialization.Serializable

/** 归知安卓端 Navigation 3 路由键定义（对应 BackStack.Page）。 */
@Serializable
sealed interface Key {
    val paneRole: PaneRole get() = PaneRole.Detail
}

/** 标记以底部弹层呈现的路由键。 */
@Serializable
sealed interface SheetKey : Key

@Serializable
data object MainKey : Key {
    override val paneRole: PaneRole get() = PaneRole.List
}

@Serializable
data class ItemDetailKey(
    val itemId: String,
    val title: String = "",
) : Key

@Serializable
data class WikiDetailKey(
    val wikiId: String,
    val title: String = "",
) : Key

@Serializable
data object ServerConnectKey : Key

@Serializable
data object AppearanceKey : Key

@Serializable
data class AskSheetKey(
    val itemId: String? = null,
    val title: String = "",
) : SheetKey

@Serializable
data class PhotoViewerKey(
    val imageUrl: String,
) : Key {
    override val paneRole: PaneRole get() = PaneRole.Full
}

@Serializable
data class ClientCaptureKey(
    val url: String,
    val userNote: String = "",
    val collectionId: String = "",
    val platformLabel: String = "",
) : Key {
    override val paneRole: PaneRole get() = PaneRole.Full
}
