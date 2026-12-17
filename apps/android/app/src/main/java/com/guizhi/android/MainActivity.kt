package com.guizhi.android

import android.content.Intent
import android.os.Bundle
import androidx.activity.compose.setContent
import androidx.appcompat.app.AppCompatActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.core.view.WindowCompat
import com.guizhi.android.navigation.AppNavigation
import com.guizhi.android.ui.designsystem.AppToast
import com.guizhi.android.ui.designsystem.adaptive.LocalWindowSizeClass
import com.guizhi.android.ui.designsystem.adaptive.calculateWindowSizeClass
import com.guizhi.android.ui.designsystem.theme.ExtendedTheme
import com.guizhi.android.ui.designsystem.theme.GuiZhiTheme
import com.guizhi.android.ui.designsystem.window.rememberSystemUiController
import dagger.hilt.android.AndroidEntryPoint

@AndroidEntryPoint
class MainActivity : AppCompatActivity() {
    private var incomingSharedText by mutableStateOf<String?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        WindowCompat.setDecorFitsSystemWindows(window, false)
        extractSharedText(intent)?.let { incomingSharedText = it }

        setContent {
            val windowSizeClass = calculateWindowSizeClass(this)
            GuiZhiTheme {
                val colors = ExtendedTheme.colors
                val systemUi = rememberSystemUiController()
                LaunchedEffect(colors.isNightMode) {
                    val darkIcons = !colors.isNightMode
                    systemUi.setStatusBarColor(
                        color = Color.Transparent,
                        darkIcons = darkIcons,
                    )
                    systemUi.setNavigationBarColor(
                        color = Color.Transparent,
                        darkIcons = darkIcons,
                        navigationBarContrastEnforced = false,
                    )
                }
                CompositionLocalProvider(
                    LocalWindowSizeClass provides windowSizeClass,
                ) {
                    Box(modifier = Modifier.fillMaxSize()) {
                        AppToast.Host {
                            AppNavigation(
                                sharedText = incomingSharedText,
                                onSharedTextConsumed = { incomingSharedText = null },
                            )
                        }
                    }
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        extractSharedText(intent)?.let { incomingSharedText = it }
    }

    private fun extractSharedText(intent: Intent?): String? {
        if (intent == null) return null
        return when (intent.action) {
            Intent.ACTION_SEND -> {
                if (intent.type?.startsWith("text/") != true) null
                else intent.getStringExtra(Intent.EXTRA_TEXT)?.takeIf { it.isNotBlank() }
            }
            Intent.ACTION_PROCESS_TEXT -> {
                intent.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString()?.takeIf { it.isNotBlank() }
            }
            else -> null
        }
    }
}
