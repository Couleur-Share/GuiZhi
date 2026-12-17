package com.guizhi.android.feature.detail

import android.annotation.SuppressLint
import android.content.Context
import android.content.MutableContextWrapper
import android.os.Looper
import android.view.ViewGroup
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.annotation.MainThread

/**
 * 归知离线阅读岛单实例 WebView 预热复用池：
 * - 主界面首帧空闲时通过 [scheduleIdleWarmUp] 预先在 ApplicationContext 下完成 Chromium 首次冷初始化，
 *   避免点击卡片推入详情页的第一帧在主线程阻塞 40~150ms；
 * - 借出时将 [MutableContextWrapper] 切换至当前 Activity Context，归还时解绑回调、清空内容并切回
 *   ApplicationContext，池上限严格为 1（嵌套打开多层详情页时超额实例按需创建并在退出时销毁），零内存泄漏。
 */
object ReaderWebViewPool {
    private var idleInstance: WebView? = null
    private var warmUpScheduled = false

    @MainThread
    fun scheduleIdleWarmUp(context: Context) {
        if (idleInstance != null || warmUpScheduled) return
        warmUpScheduled = true
        val appContext = context.applicationContext
        Looper.myQueue().addIdleHandler {
            warmUpScheduled = false
            if (idleInstance == null) {
                runCatching {
                    idleInstance = createConfiguredWebView(MutableContextWrapper(appContext))
                }
            }
            false
        }
    }

    @MainThread
    fun acquire(context: Context): WebView {
        val pooled = idleInstance
        if (pooled != null) {
            idleInstance = null
            (pooled.parent as? ViewGroup)?.removeView(pooled)
            (pooled.context as? MutableContextWrapper)?.baseContext = context
            return pooled
        }
        return createConfiguredWebView(MutableContextWrapper(context))
    }

    @MainThread
    fun release(webView: WebView) {
        runCatching {
            (webView.parent as? ViewGroup)?.removeView(webView)
            webView.stopLoading()
            webView.webViewClient = WebViewClient()
            if (idleInstance == null) {
                val appContext = webView.context.applicationContext
                (webView.context as? MutableContextWrapper)?.baseContext = appContext
                webView.loadUrl("about:blank")
                webView.clearHistory()
                idleInstance = webView
            } else {
                webView.loadUrl("about:blank")
                webView.destroy()
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun createConfiguredWebView(wrapper: MutableContextWrapper): WebView =
        WebView(wrapper).apply {
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT,
            )
            isVerticalScrollBarEnabled = true
            isHorizontalScrollBarEnabled = false
            settings.apply {
                javaScriptEnabled = false
                allowFileAccess = false
                allowContentAccess = false
                domStorageEnabled = false
                databaseEnabled = false
                cacheMode = WebSettings.LOAD_NO_CACHE
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                builtInZoomControls = false
                displayZoomControls = false
                setSupportZoom(false)
            }
        }
}
