package com.guizhi.android.feature.capture

import android.annotation.SuppressLint
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.Icon
import androidx.compose.material.LinearProgressIndicator
import androidx.compose.material.MaterialTheme
import androidx.compose.material.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.DesktopWindows
import androidx.compose.material.icons.rounded.PhoneAndroid
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import com.guizhi.android.R
import com.guizhi.android.data.sync.SyncRepository
import com.guizhi.android.navigation.ClientCaptureKey
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.Button
import com.guizhi.android.ui.designsystem.GlassScaffold
import com.guizhi.android.ui.designsystem.GlassTopBar
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.core.model.CaptureRouter
import com.guizhi.core.model.ClientPayloadRequest
import com.guizhi.core.model.ClientPayloadResponse
import dagger.hilt.android.lifecycle.HiltViewModel
import kotlinx.coroutines.launch
import javax.inject.Inject

@HiltViewModel
class ClientCaptureViewModel @Inject constructor(
    private val syncRepository: SyncRepository,
) : ViewModel() {
    suspend fun submitPayload(request: ClientPayloadRequest): Result<ClientPayloadResponse> {
        val res = syncRepository.submitClientPayload(request)
        if (res.isSuccess) {
            syncRepository.syncNow()
        }
        return res
    }
}

/**
 * 端侧住宅网/登录态 WebView 抓取页：
 * - 持久化 Cookie，用户如需登录或手动通过安全验证可直接在页面内完成；
 * - 仅在用户点击「提取并入库」时执行只读 DOM + SSR JSON 抽取，绝不做自动点击或验证码绕过。
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun ClientCaptureScreen(
    key: ClientCaptureKey,
    viewModel: ClientCaptureViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    val colors = ExtendedTheme.colors
    val scope = rememberCoroutineScope()

    val initialRoute = remember(key.url) { CaptureRouter.detectHighRiskRoute(key.url) }
    var desktopUa by remember(key.url) { mutableStateOf(initialRoute.desktopUa) }
    var currentUrl by remember(key.url) { mutableStateOf(key.url) }
    var progress by remember { mutableIntStateOf(0) }
    var submitting by remember { mutableStateOf(false) }
    var webViewRef by remember { mutableStateOf<WebView?>(null) }

    DisposableEffect(Unit) {
        onDispose {
            runCatching { CookieManager.getInstance().flush() }
            webViewRef?.apply {
                stopLoading()
                destroy()
            }
            webViewRef = null
        }
    }

    val titleLabel = key.platformLabel.ifBlank { initialRoute.label.ifBlank { "端侧抓取" } }

    GlassScaffold(
        sampleContent = false,
        topBar = {
            GlassTopBar(
                title = {
                    Column {
                        Text(
                            text = titleLabel,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = currentUrl,
                            style = MaterialTheme.typography.overline,
                            color = colors.textSecondary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                },
                navigationIcon = {
                    IconButton(onClick = { navigator.navigateUp() }) {
                        Icon(
                            painter = painterResource(R.drawable.ic_round_arrow_back),
                            contentDescription = stringResource(R.string.button_back),
                            tint = colors.topBarContent,
                        )
                    }
                },
                actions = {
                    IconButton(onClick = {
                        desktopUa = !desktopUa
                        webViewRef?.apply {
                            settings.userAgentString = if (desktopUa) CaptureRouter.CLIENT_DESKTOP_USER_AGENT else null
                            reload()
                        }
                        AppToast.post(if (desktopUa) "已切换为桌面版 UA" else "已切换为移动版 UA")
                    }) {
                        Icon(
                            imageVector = if (desktopUa) Icons.Rounded.DesktopWindows else Icons.Rounded.PhoneAndroid,
                            contentDescription = "切换桌面/移动 UA",
                            tint = colors.topBarContent,
                        )
                    }
                    IconButton(onClick = { webViewRef?.reload() }) {
                        Icon(
                            imageVector = Icons.Rounded.Refresh,
                            contentDescription = stringResource(R.string.btn_refresh),
                            tint = colors.topBarContent,
                        )
                    }
                },
            )
        },
        bottomBar = {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(colors.sheet)
                    .padding(horizontal = 16.dp, vertical = 12.dp),
            ) {
                if (key.userNote.isNotBlank()) {
                    Text(
                        text = "附言：${key.userNote}",
                        style = MaterialTheme.typography.caption,
                        color = colors.accent,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Spacer(modifier = Modifier.height(6.dp))
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = "页面加载完成后点击提取；若需登录请直接在上方完成",
                        style = MaterialTheme.typography.caption,
                        color = colors.textSecondary,
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(modifier = Modifier.width(12.dp))
                    Button(
                        enabled = !submitting,
                        onClick = {
                            val wv = webViewRef ?: return@Button
                            if (CaptureRouter.isShareRedirectHost(currentUrl)) {
                                AppToast.post("短链仍在跳转中，请等待进入正文页后再提取")
                                return@Button
                            }
                            submitting = true
                            wv.evaluateJavascript(CaptureRouter.CLIENT_EXTRACT_SCRIPT) { rawResult ->
                                scope.launch {
                                    try {
                                        val extract = CaptureRouter.parseWebExtractResult(rawResult.orEmpty())
                                        val req = CaptureRouter.buildClientPayloadRequest(
                                            fallbackUrl = key.url,
                                            extract = extract,
                                            userNote = key.userNote,
                                            collectionId = key.collectionId,
                                        )
                                        viewModel.submitPayload(req).fold(
                                            onSuccess = { resp ->
                                                runCatching { CookieManager.getInstance().flush() }
                                                val msg = if (resp.duplicate) {
                                                    "知识库已存在相同内容，已跳过重复入库"
                                                } else {
                                                    "已提交至归知服务端异步解析"
                                                }
                                                AppToast.post(msg)
                                                navigator.navigateUp()
                                            },
                                            onFailure = { err ->
                                                AppToast.post(err.message ?: "提交抓取载荷失败")
                                            },
                                        )
                                    } catch (e: Exception) {
                                        AppToast.post(e.message ?: "提取失败，请等待页面加载完成")
                                    } finally {
                                        submitting = false
                                    }
                                }
                            }
                        },
                    ) {
                        if (submitting) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(16.dp),
                                strokeWidth = 2.dp,
                                color = colors.onAccent,
                            )
                            Spacer(modifier = Modifier.width(6.dp))
                        }
                        Text(
                            text = if (submitting) "提交中…" else "提取并入库",
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
        },
    ) { contentPadding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(contentPadding),
        ) {
            AndroidView(
                modifier = Modifier.fillMaxSize(),
                factory = { ctx ->
                    WebView(ctx).apply {
                        layoutParams = ViewGroup.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.MATCH_PARENT,
                        )
                        val cm = CookieManager.getInstance()
                        cm.setAcceptCookie(true)
                        cm.setAcceptThirdPartyCookies(this, true)
                        settings.apply {
                            javaScriptEnabled = true
                            domStorageEnabled = true
                            useWideViewPort = true
                            loadWithOverviewMode = true
                            if (desktopUa) {
                                userAgentString = CaptureRouter.CLIENT_DESKTOP_USER_AGENT
                            }
                        }
                        webChromeClient = object : WebChromeClient() {
                            override fun onProgressChanged(view: WebView?, newProgress: Int) {
                                progress = newProgress
                            }
                        }
                        webViewClient = object : WebViewClient() {
                            override fun onPageFinished(view: WebView?, url: String?) {
                                if (!url.isNullOrBlank()) currentUrl = url
                                runCatching { CookieManager.getInstance().flush() }
                            }
                        }
                        loadUrl(key.url)
                        webViewRef = this
                    }
                },
            )
            if (progress in 1..99) {
                LinearProgressIndicator(
                    progress = progress / 100f,
                    modifier = Modifier
                        .fillMaxWidth()
                        .align(Alignment.TopCenter),
                    color = colors.accent,
                )
            }
        }
    }
}
