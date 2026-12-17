package com.guizhi.android.feature.photoview

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.CircularProgressIndicator
import androidx.compose.material.Icon
import androidx.compose.material.Text
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Close
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.hilt.lifecycle.viewmodel.compose.hiltViewModel
import androidx.lifecycle.ViewModel
import com.github.panpf.zoomimage.CoilZoomAsyncImage
import com.guizhi.android.data.auth.CredentialStore
import com.guizhi.android.data.media.MediaCacheManager
import com.guizhi.android.navigation.LocalNavigator
import com.guizhi.android.navigation.PhotoViewerKey
import com.guizhi.android.ui.designsystem.IconButton
import com.guizhi.android.ui.designsystem.mediaGlass
import com.guizhi.android.ui.designsystem.window.FullColorWindow
import com.guizhi.core.model.MediaPaths
import com.guizhi.core.model.ReaderHtml
import dagger.hilt.android.lifecycle.HiltViewModel
import java.io.File
import javax.inject.Inject

@HiltViewModel
class PhotoLightboxViewModel @Inject constructor(
    private val mediaCacheManager: MediaCacheManager,
    private val credentialStore: CredentialStore,
) : ViewModel() {
    suspend fun resolveLocalFile(imageUrl: String): File? {
        val origin = credentialStore.load()?.origin.orEmpty()
        val info = MediaPaths.extractMediaPath(imageUrl, listOf(origin, ReaderHtml.LOCAL_READER_ORIGIN))
            ?: return null
        return mediaCacheManager.getOrFetch(info.kind, info.name)
    }
}

@Composable
fun PhotoLightboxScreen(
    key: PhotoViewerKey,
    viewModel: PhotoLightboxViewModel = hiltViewModel(),
) {
    val navigator = LocalNavigator.current
    var localFile by remember(key.imageUrl) { mutableStateOf<File?>(null) }
    var loading by remember(key.imageUrl) { mutableStateOf(true) }

    LaunchedEffect(key.imageUrl) {
        loading = true
        localFile = viewModel.resolveLocalFile(key.imageUrl)
        loading = false
    }

    FullColorWindow()

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(Color.Black),
    ) {
        when {
            loading -> {
                CircularProgressIndicator(
                    modifier = Modifier.align(Alignment.Center),
                    color = Color.White,
                )
            }
            localFile != null -> {
                CoilZoomAsyncImage(
                    model = localFile,
                    contentDescription = "查看大图",
                    modifier = Modifier.fillMaxSize(),
                )
            }
            else -> {
                Text(
                    text = "图片加载失败或未缓存",
                    color = Color.White.copy(alpha = 0.78f),
                    modifier = Modifier.align(Alignment.Center),
                )
            }
        }

        Box(
            modifier = Modifier
                .align(Alignment.TopStart)
                .windowInsetsPadding(WindowInsets.statusBars.only(WindowInsetsSides.Top))
                .padding(16.dp)
                .size(42.dp)
                .clip(CircleShape)
                .mediaGlass(CircleShape, pressable = true),
            contentAlignment = Alignment.Center,
        ) {
            IconButton(onClick = { navigator.navigateUp() }) {
                Icon(
                    imageVector = Icons.Rounded.Close,
                    contentDescription = "关闭图片",
                    tint = Color.White,
                )
            }
        }
    }
}
