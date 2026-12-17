package com.guizhi.core.network

import com.guizhi.core.model.AskRequestBody
import com.guizhi.core.model.AskResponse
import com.guizhi.core.model.AuthMeResult
import com.guizhi.core.model.ClientPayloadRequest
import com.guizhi.core.model.ClientPayloadResponse
import com.guizhi.core.model.ImportEnqueueInput
import com.guizhi.core.model.ImportTaskReceipt
import com.guizhi.core.model.ItemUpdatePatch
import com.guizhi.core.model.ManualNoteInput
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.ServerErrorKind
import com.guizhi.core.model.ServerImportPage
import com.guizhi.core.model.ServerProtocol
import com.guizhi.core.model.ServerRequestException
import com.guizhi.core.model.SyncItem
import com.guizhi.core.model.SyncItemsResponse
import com.guizhi.core.model.SyncWikiResponse
import com.guizhi.core.model.ThemedReadingQuery
import com.guizhi.core.model.ThemedReadingResponse
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.concurrent.TimeUnit
import kotlin.math.max

@Serializable
private data class ServerErrorBody(
    val error: String? = null,
)

/**
 * 归知 2.0 服务端 HTTP 客户端（与鸿蒙端 ServerClient.ets 严格同口径）。
 * - 生产环境强制 HTTPS；
 * - 禁用自动重定向，避免 Bearer Token 随 3xx 跳转到第三方域名；
 * - 错误提示脱敏，绝不回显 Token。
 */
class GuiZhiServerClient(
    connection: ServerConnection,
    baseClient: OkHttpClient = defaultOkHttpClient(),
    allowCleartextForTests: Boolean = false,
) {
    private val origin: String = if (allowCleartextForTests) {
        connection.origin.trim().trimEnd('/')
    } else {
        ServerProtocol.normalizeServerOrigin(connection.origin)
    }
    private val token: String = ServerProtocol.validateBearerToken(connection.token)
    private val httpClient: OkHttpClient = baseClient.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .build()

    private val json = Json {
        ignoreUnknownKeys = true
        isLenient = false
        explicitNulls = false
    }

    suspend fun checkAuth(): AuthMeResult =
        decodeJson(executeJson("/api/auth/me", method = "GET", readTimeoutSec = 10))

    suspend fun syncItemsPage(
        since: Long,
        after: String = "",
        limit: Int = 200,
    ): SyncItemsResponse {
        val safeSince = max(0L, since)
        val safeLimit = limit.coerceIn(1, 500)
        val afterParam = if (after.isNotEmpty()) "&after=${urlEncode(after)}" else ""
        val path = "/api/sync/changes?type=items&since=$safeSince&limit=$safeLimit$afterParam"
        return decodeJson(executeJson(path, method = "GET", readTimeoutSec = 30))
    }

    suspend fun syncWikiPage(
        since: Long,
        after: String = "",
        limit: Int = 200,
    ): SyncWikiResponse {
        val safeSince = max(0L, since)
        val safeLimit = limit.coerceIn(1, 500)
        val afterParam = if (after.isNotEmpty()) "&after=${urlEncode(after)}" else ""
        val path = "/api/sync/changes?type=wiki&since=$safeSince&limit=$safeLimit$afterParam"
        return decodeJson(executeJson(path, method = "GET", readTimeoutSec = 30))
    }

    suspend fun rpcRaw(channel: String, argsJson: String, readTimeoutSec: Long = 30): String {
        if (!channelPattern.matches(channel)) {
            throw ServerRequestException(ServerErrorKind.Client, 400, "无效的服务端频道名")
        }
        return executeJson(
            path = "/api/rpc/${urlEncode(channel)}",
            method = "POST",
            bodyJson = argsJson,
            readTimeoutSec = readTimeoutSec,
        )
    }

    suspend fun updateItem(
        id: String,
        patch: ItemUpdatePatch,
        clearCollection: Boolean = false,
    ): SyncItem {
        val patchObj = buildJsonObject {
            patch.userNote?.let { put("userNote", it) }
            if (clearCollection) {
                put("collectionId", JsonNull)
            } else {
                patch.collectionId?.let { put("collectionId", it) }
            }
            patch.isFavorite?.let { put("isFavorite", it) }
            patch.isPinned?.let { put("isPinned", it) }
            patch.status?.let { put("status", it) }
            patch.tagNames?.let { tags ->
                put("tagNames", JsonArray(tags.map(::JsonPrimitive)))
            }
        }
        val args = buildJsonArray {
            add(JsonPrimitive(id))
            add(patchObj)
        }
        return decodeJson(rpcRaw("knowledge:update", json.encodeToString(args)))
    }

    suspend fun moveToTrash(id: String) {
        val args = buildJsonArray {
            add(buildJsonArray { add(JsonPrimitive(id)) })
        }
        rpcRaw("knowledge:moveToTrash", json.encodeToString(args))
    }

    suspend fun getThemedReading(
        itemId: String,
        sourceKind: String = "body",
    ): ThemedReadingResponse {
        val args = json.encodeToString(listOf(ThemedReadingQuery(itemId = itemId, sourceKind = sourceKind)))
        return decodeJson(rpcRaw("themedReading:get", args, readTimeoutSec = 45))
    }

    suspend fun enqueueImport(inputs: List<ImportEnqueueInput>): List<ImportTaskReceipt> {
        val args = json.encodeToString(listOf(inputs))
        return decodeJson(rpcRaw("import:enqueue", args, readTimeoutSec = 30))
    }

    suspend fun createManualNote(note: ManualNoteInput): SyncItem {
        val args = json.encodeToString(listOf(note))
        return decodeJson(rpcRaw("knowledge:create", args, readTimeoutSec = 30))
    }

    suspend fun submitClientPayload(payload: ClientPayloadRequest): ClientPayloadResponse {
        val body = json.encodeToString(payload)
        return decodeJson(
            executeJson(
                path = "/api/capture/client-payload",
                method = "POST",
                bodyJson = body,
                readTimeoutSec = 45,
            ),
        )
    }

    suspend fun listImports(pageSize: Int = 12): ServerImportPage {
        val query = buildJsonObject {
            put("origin", "all")
            put("status", "all")
            put("pageSize", pageSize.coerceIn(1, 50))
        }
        val args = buildJsonArray { add(query) }
        return decodeJson(rpcRaw("import:list", json.encodeToString(args), readTimeoutSec = 20))
    }

    suspend fun retryImport(taskId: String) {
        val args = buildJsonArray { add(JsonPrimitive(taskId)) }
        rpcRaw("import:retry", json.encodeToString(args), readTimeoutSec = 20)
    }

    suspend fun ask(body: AskRequestBody): AskResponse {
        val payload = json.encodeToString(body)
        return decodeJson(
            executeJson(
                path = "/api/ask",
                method = "POST",
                bodyJson = payload,
                readTimeoutSec = 120,
            ),
        )
    }

    suspend fun downloadMedia(kind: String, name: String): ByteArray {
        if (kind !in allowedMediaKinds || !safeMediaNamePattern.matches(name)) {
            throw ServerRequestException(ServerErrorKind.Client, 400, "无效的媒体资源路径")
        }
        return withContext(Dispatchers.IO) {
            val request = Request.Builder()
                .url("$origin/api/media/$kind/$name")
                .header("Authorization", "Bearer $token")
                .get()
                .build()
            val callClient = httpClient.newBuilder()
                .readTimeout(30, TimeUnit.SECONDS)
                .build()
            try {
                callClient.newCall(request).execute().use { resp ->
                    val status = resp.code
                    if (status !in 200..299) {
                        throw ServerProtocol.classifyServerHttpError(status, "")
                    }
                    resp.body.bytes()
                }
            } catch (e: ServerRequestException) {
                throw e
            } catch (_: IOException) {
                throw ServerRequestException(
                    ServerErrorKind.Network,
                    0,
                    "无法下载媒体资源，请检查网络连接",
                )
            }
        }
    }

    private suspend fun executeJson(
        path: String,
        method: String,
        bodyJson: String? = null,
        readTimeoutSec: Long = 25,
    ): String = withContext(Dispatchers.IO) {
        val builder = Request.Builder()
            .url("$origin$path")
            .header("Authorization", "Bearer $token")
            .header("Accept", "application/json")

        if (method == "POST") {
            val payload = (bodyJson ?: "{}").toRequestBody(JSON_MEDIA_TYPE)
            builder.post(payload)
        } else {
            builder.get()
        }

        val callClient = httpClient.newBuilder()
            .readTimeout(readTimeoutSec, TimeUnit.SECONDS)
            .build()

        val response = try {
            callClient.newCall(builder.build()).execute()
        } catch (_: IOException) {
            throw ServerRequestException(
                ServerErrorKind.Network,
                0,
                "无法连接归知服务端，请检查网络或服务地址；离线内容不受影响",
            )
        }

        response.use { resp ->
            val status = resp.code
            val raw = resp.body.string()
            if (status !in 200..299) {
                val serverMsg = runCatching {
                    if (raw.isNotBlank()) json.decodeFromString<ServerErrorBody>(raw).error.orEmpty() else ""
                }.getOrDefault("")
                throw ServerProtocol.classifyServerHttpError(status, serverMsg)
            }
            raw
        }
    }

    private inline fun <reified T> decodeJson(raw: String): T = try {
        json.decodeFromString<T>(raw)
    } catch (_: Exception) {
        throw ServerRequestException(ServerErrorKind.Server, 200, "服务端返回了无法解析的响应格式")
    }

    private fun urlEncode(value: String): String =
        URLEncoder.encode(value, StandardCharsets.UTF_8.name())

    companion object {
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
        private val channelPattern = Regex("^[A-Za-z][A-Za-z0-9]*:[A-Za-z][A-Za-z0-9]*$")
        private val safeMediaNamePattern = Regex("^[A-Za-z0-9._-]{1,160}$")
        private val allowedMediaKinds = setOf("images", "videos")

        fun defaultOkHttpClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(8, TimeUnit.SECONDS)
            .readTimeout(25, TimeUnit.SECONDS)
            .writeTimeout(25, TimeUnit.SECONDS)
            .followRedirects(false)
            .followSslRedirects(false)
            .build()
    }
}
