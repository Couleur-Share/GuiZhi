package com.guizhi.android.feature.detail

import android.content.Context
import android.net.Uri
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.browser.customtabs.CustomTabsIntent
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.viewinterop.AndroidView
import com.guizhi.android.data.media.MediaCacheManager
import com.guizhi.core.designsystem.theme.Motion
import com.guizhi.core.model.MediaPaths
import com.guizhi.core.model.ReaderHtml
import kotlinx.coroutines.runBlocking
import java.io.ByteArrayInputStream
import java.io.FileInputStream

/**
 * 归知 2.0 安全离线 WebView 阅读岛：
 * - 复用 [ReaderWebViewPool] 预热实例并在推入转场起跳帧之后错峰提交 HTML，消除点开卡片首帧卡顿与深色闪白；
 * - 禁用 JavaScript、文件与存储访问，彻底杜绝正文 XSS；
 * - 仅允许拦截同源/离线源 `/api/media/` 资源请求，走 MediaCacheManager（Bearer Token 鉴权 + 磁盘缓存）；
 * - 虚拟路由 `__wiki__` / `__item__` / `__action__` / `__image__` 回调原生 Navigation 3 与灯箱。
 */
@Composable
fun GuiZhiWebViewReader(
    html: String?,
    serverOrigin: String,
    backgroundColor: Color,
    mediaCacheManager: MediaCacheManager,
    modifier: Modifier = Modifier,
    onWikiLink: (String) -> Unit = {},
    onItemLink: (String) -> Unit = {},
    onAction: (String) -> Unit = {},
    onImageClick: (String) -> Unit = {},
) {
    val currentWikiLink by rememberUpdatedState(onWikiLink)
    val currentItemLink by rememberUpdatedState(onItemLink)
    val currentAction by rememberUpdatedState(onAction)
    val currentImageClick by rememberUpdatedState(onImageClick)
    val currentOrigin by rememberUpdatedState(serverOrigin)

    var webViewRef by remember { mutableStateOf<WebView?>(null) }
    var lastLoadedHtml by remember { mutableStateOf<String?>(null) }
    var readyToLoad by remember { mutableStateOf(false) }
    var pageVisible by remember { mutableStateOf(false) }

    // 让出页面推入/卡片生长转场的起跳帧，确保弹簧动画首帧 120Hz 满速启动后再喂入 HTML
    LaunchedEffect(Unit) {
        withFrameNanos { }
        readyToLoad = true
    }

    LaunchedEffect(readyToLoad, html, serverOrigin, webViewRef) {
        val wv = webViewRef ?: return@LaunchedEffect
        val content = html ?: return@LaunchedEffect
        if (!readyToLoad || lastLoadedHtml == content) return@LaunchedEffect
        lastLoadedHtml = content
        val baseUrl = serverOrigin.trim().trimEnd('/').ifEmpty { ReaderHtml.LOCAL_READER_ORIGIN } + "/"
        wv.loadDataWithBaseURL(baseUrl, content, "text/html", "UTF-8", null)
    }

    DisposableEffect(Unit) {
        onDispose {
            webViewRef?.let { ReaderWebViewPool.release(it) }
            webViewRef = null
        }
    }

    val contentAlpha by animateFloatAsState(
        targetValue = if (pageVisible) 1f else 0f,
        animationSpec = Motion.fadeIn(),
        label = "ReaderCommitFade",
    )

    Box(
        modifier = modifier.background(backgroundColor),
    ) {
        AndroidView(
            modifier = Modifier
                .fillMaxSize()
                .graphicsLayer { alpha = contentAlpha },
            factory = { ctx ->
                ReaderWebViewPool.acquire(ctx).apply {
                    setBackgroundColor(backgroundColor.toArgb())
                    webViewClient = object : WebViewClient() {
                        override fun onPageCommitVisible(view: WebView?, url: String?) {
                            if (url != "about:blank") {
                                pageVisible = true
                            }
                        }

                        override fun onPageFinished(view: WebView?, url: String?) {
                            if (url != "about:blank") {
                                pageVisible = true
                            }
                        }

                        override fun shouldInterceptRequest(
                            view: WebView?,
                            request: WebResourceRequest?,
                        ): WebResourceResponse? {
                            val url = request?.url?.toString().orEmpty()
                            if (url.isEmpty()) return emptyForbidden()
                            val allowedOrigins = listOf(currentOrigin, ReaderHtml.LOCAL_READER_ORIGIN)
                            val info = MediaPaths.extractMediaPath(url, allowedOrigins)
                                ?: return emptyForbidden()
                            val file = runBlocking { mediaCacheManager.getOrFetch(info.kind, info.name) }
                                ?: return emptyNotFound()
                            val mime = MediaPaths.guessMimeType(info.name)
                            return try {
                                WebResourceResponse(mime, null, FileInputStream(file))
                            } catch (_: Exception) {
                                emptyNotFound()
                            }
                        }

                        override fun shouldOverrideUrlLoading(
                            view: WebView?,
                            request: WebResourceRequest?,
                        ): Boolean {
                            val url = request?.url?.toString().orEmpty()
                            if (url.isEmpty()) return true
                            val wikiTarget = ReaderHtml.extractWikiLinkTarget(url)
                            if (wikiTarget.isNotEmpty()) {
                                currentWikiLink(wikiTarget)
                                return true
                            }
                            val itemTarget = ReaderHtml.extractItemLinkTarget(url)
                            if (itemTarget.isNotEmpty()) {
                                currentItemLink(itemTarget)
                                return true
                            }
                            val actionTarget = ReaderHtml.extractActionLinkTarget(url)
                            if (actionTarget.isNotEmpty()) {
                                currentAction(actionTarget)
                                return true
                            }
                            val imageTarget = ReaderHtml.extractImageLinkTarget(url)
                            if (imageTarget.isNotEmpty()) {
                                currentImageClick(imageTarget)
                                return true
                            }
                            if (url.startsWith("https://", ignoreCase = true) ||
                                url.startsWith("http://", ignoreCase = true)
                            ) {
                                openExternalCustomTab(ctx, url)
                            }
                            return true
                        }
                    }
                    webViewRef = this
                }
            },
            update = { webView ->
                webView.setBackgroundColor(backgroundColor.toArgb())
            },
        )
    }
}

private fun openExternalCustomTab(context: Context, url: String) {
    runCatching {
        CustomTabsIntent.Builder()
            .setShowTitle(true)
            .build()
            .launchUrl(context, Uri.parse(url))
    }
}

private fun emptyForbidden(): WebResourceResponse =
    WebResourceResponse("text/plain", "UTF-8", 403, "Forbidden", emptyMap(), ByteArrayInputStream(ByteArray(0)))

private fun emptyNotFound(): WebResourceResponse =
    WebResourceResponse("text/plain", "UTF-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)))

fun Color.toCssHex(): String {
    val argb = toArgb()
    val rgb = argb and 0xFFFFFF
    return String.format("#%06X", rgb)
}
