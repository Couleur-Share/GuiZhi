package com.guizhi.android.data.media

import android.content.Context
import com.guizhi.android.data.auth.CredentialStore
import com.guizhi.core.network.GuiZhiServerClient
import dagger.hilt.android.qualifiers.ApplicationContext
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import java.io.File
import javax.inject.Inject
import javax.inject.Singleton

/**
 * 离线媒体磁盘缓存（供 WebView 阅读岛 shouldInterceptRequest 与灯箱共享）：
 * - 优先读本机缓存，飞行模式/断网也能完整加载图片；
 * - 未命中时经带 Bearer Token 的 OkHttp 回源并原子落盘，不向 WebView 暴露凭据；
 * - 超过 300 MB 自动按最后修改时间 LRU 淘汰旧缓存。
 */
@Singleton
class MediaCacheManager @Inject constructor(
    @ApplicationContext context: Context,
    private val credentialStore: CredentialStore,
    private val okHttpClient: OkHttpClient,
) {
    private val rootDir = File(context.filesDir, "media_cache")
    private val trimMutex = Mutex()
    private val safeNameRegex = Regex("^[A-Za-z0-9][A-Za-z0-9._-]{0,160}$")

    fun cachedFile(kind: String, name: String): File? {
        if ((kind != "images" && kind != "videos") || !safeNameRegex.matches(name)) return null
        val file = File(File(rootDir, kind), name)
        return if (file.isFile && file.length() > 0L) {
            file.setLastModified(System.currentTimeMillis())
            file
        } else {
            null
        }
    }

    suspend fun getOrFetch(kind: String, name: String): File? = withContext(Dispatchers.IO) {
        if ((kind != "images" && kind != "videos") || !safeNameRegex.matches(name)) return@withContext null
        cachedFile(kind, name)?.let { return@withContext it }

        val conn = credentialStore.load() ?: return@withContext null
        val bytes = runCatching {
            GuiZhiServerClient(conn, okHttpClient).downloadMedia(kind, name)
        }.getOrNull() ?: return@withContext null
        if (bytes.isEmpty()) return@withContext null

        val dir = File(rootDir, kind).apply { mkdirs() }
        val target = File(dir, name)
        val tmp = File(dir, "$name.tmp.${System.nanoTime()}")
        return@withContext try {
            tmp.writeBytes(bytes)
            if (target.exists()) target.delete()
            if (tmp.renameTo(target)) {
                trimIfNeeded()
                target
            } else {
                tmp.delete()
                null
            }
        } catch (_: Exception) {
            tmp.delete()
            null
        }
    }

    suspend fun totalSizeBytes(): Long = withContext(Dispatchers.IO) {
        if (!rootDir.exists()) return@withContext 0L
        rootDir.walkTopDown().filter { it.isFile }.sumOf { it.length() }
    }

    suspend fun clearAll() = withContext(Dispatchers.IO) {
        trimMutex.withLock {
            if (rootDir.exists()) rootDir.deleteRecursively()
        }
    }

    private suspend fun trimIfNeeded() {
        trimMutex.withLock {
            val files = rootDir.walkTopDown().filter { it.isFile && !it.name.contains(".tmp.") }.toList()
            var total = files.sumOf { it.length() }
            if (total <= MAX_CACHE_BYTES) return
            val sorted = files.sortedBy { it.lastModified() }
            for (f in sorted) {
                if (total <= TARGET_CACHE_BYTES) break
                val len = f.length()
                if (f.delete()) total -= len
            }
        }
    }

    companion object {
        private const val MAX_CACHE_BYTES = 300L * 1024L * 1024L
        private const val TARGET_CACHE_BYTES = 240L * 1024L * 1024L
    }
}
