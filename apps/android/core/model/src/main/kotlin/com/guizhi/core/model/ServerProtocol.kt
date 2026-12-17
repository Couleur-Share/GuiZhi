package com.guizhi.core.model

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive
import java.net.URLDecoder
import java.nio.charset.StandardCharsets

/** 归知 2.0 服务端直连凭据（与鸿蒙端 v2/ServerProtocol.ts 1:1 对齐）。 */
@Serializable
data class ServerConnection(
    val origin: String = "",
    val token: String = "",
    val deviceName: String = "",
    val deviceId: String = "",
)

enum class ServerErrorKind {
    Auth,
    Network,
    RateLimit,
    Client,
    Server,
}

class ServerRequestException(
    val kind: ServerErrorKind,
    val status: Int,
    override val message: String,
) : Exception(message)

object ServerProtocol {
    private val originPattern = Regex("^(https)://([a-z0-9.-]+(?::[0-9]{1,5})?)$", RegexOption.IGNORE_CASE)
    private val whitespacePattern = Regex("[\\s\\r\\n]")
    private val pairingSchemePattern = Regex("^guizhi://connect\\?", RegexOption.IGNORE_CASE)
    private val httpsPrefixPattern = Regex("^https://", RegexOption.IGNORE_CASE)
    private val json = Json { ignoreUnknownKeys = true }

    fun normalizeServerOrigin(raw: String): String {
        val trimmed = raw.trim().trimEnd('/')
        val match = originPattern.matchEntire(trimmed)
            ?: throw IllegalArgumentException("服务地址必须是有效的 HTTPS 域名（如 https://guizhi.example.com）")
        val hostPort = match.groupValues[2].lowercase()
        val colon = hostPort.lastIndexOf(':')
        val host = if (colon >= 0) hostPort.substring(0, colon) else hostPort
        if (host.isEmpty() || host.startsWith('.') || host.endsWith('.') || host.contains("..")) {
            throw IllegalArgumentException("服务地址的主机名格式无效")
        }
        if (colon >= 0) {
            val port = hostPort.substring(colon + 1).toIntOrNull()
            if (port == null || port !in 1..65535) {
                throw IllegalArgumentException("服务地址的端口号无效")
            }
        }
        return "https://$hostPort"
    }

    fun validateBearerToken(raw: String): String {
        val token = raw.trim()
        if (token.length !in 12..512) {
            throw IllegalArgumentException("访问令牌长度无效，请检查是否完整复制")
        }
        if (whitespacePattern.containsMatchIn(token)) {
            throw IllegalArgumentException("访问令牌不能包含空格或换行")
        }
        return token
    }

    /**
     * 解析扫码或粘贴的连接凭据，支持三种格式：
     * 1. guizhi://connect?url=https://...&token=...&name=...
     * 2. https://guizhi.example.com/#connect&token=...&name=...
     * 3. {"origin":"https://...","token":"...","deviceName":"..."}
     */
    fun parseServerPairingCode(raw: String): ServerConnection {
        val text = raw.trim()
        if (text.isEmpty()) {
            throw IllegalArgumentException("请扫描归知 Web 设置页的连接二维码或粘贴连接链接")
        }

        if (text.startsWith("{")) {
            val parsed = try {
                json.parseToJsonElement(text) as? JsonObject
            } catch (_: Exception) {
                null
            } ?: throw IllegalArgumentException("连接配置 JSON 格式不正确")
            val rawOrigin = parsed["origin"]?.jsonPrimitive?.contentOrNull
                ?: parsed["url"]?.jsonPrimitive?.contentOrNull
                ?: ""
            val rawToken = parsed["token"]?.jsonPrimitive?.contentOrNull ?: ""
            val rawName = parsed["deviceName"]?.jsonPrimitive?.contentOrNull
                ?: parsed["name"]?.jsonPrimitive?.contentOrNull
                ?: ""
            return ServerConnection(
                origin = normalizeServerOrigin(rawOrigin),
                token = validateBearerToken(rawToken),
                deviceName = rawName.trim().take(60),
            )
        }

        if (pairingSchemePattern.containsMatchIn(text)) {
            val query = text.substring(text.indexOf('?') + 1)
            val params = parseQueryPairs(query)
            val rawOrigin = params["url"] ?: params["origin"] ?: ""
            val rawToken = params["token"] ?: ""
            val rawName = params["name"] ?: params["deviceName"] ?: ""
            return ServerConnection(
                origin = normalizeServerOrigin(rawOrigin),
                token = validateBearerToken(rawToken),
                deviceName = rawName.trim().take(60),
            )
        }

        val hashIndex = text.indexOf('#')
        if (hashIndex > 0 && httpsPrefixPattern.containsMatchIn(text)) {
            val base = text.substring(0, hashIndex)
            val params = parseQueryPairs(text.substring(hashIndex + 1))
            val rawToken = params["token"] ?: ""
            val rawName = params["name"] ?: params["deviceName"] ?: ""
            return ServerConnection(
                origin = normalizeServerOrigin(base),
                token = validateBearerToken(rawToken),
                deviceName = rawName.trim().take(60),
            )
        }

        throw IllegalArgumentException("无法识别的连接码；请扫描归知 2.0 连接二维码，或手动填写服务地址与令牌")
    }

    fun classifyServerHttpError(status: Int, serverMessage: String): ServerRequestException {
        val detail = serverMessage.trim()
        return when {
            status == 401 -> ServerRequestException(
                ServerErrorKind.Auth,
                status,
                detail.ifEmpty { "访问令牌无效或已被吊销，请重新连接服务端" },
            )
            status == 403 -> ServerRequestException(
                ServerErrorKind.Auth,
                status,
                detail.ifEmpty { "当前设备令牌无权执行此操作" },
            )
            status == 429 -> ServerRequestException(
                ServerErrorKind.RateLimit,
                status,
                detail.ifEmpty { "请求过于频繁，请稍后重试" },
            )
            status == 413 -> ServerRequestException(
                ServerErrorKind.Client,
                status,
                detail.ifEmpty { "提交内容超出服务端大小上限" },
            )
            status in 400..499 -> ServerRequestException(
                ServerErrorKind.Client,
                status,
                detail.ifEmpty { "服务端拒绝请求（HTTP $status）" },
            )
            else -> ServerRequestException(
                ServerErrorKind.Server,
                status,
                detail.ifEmpty { "服务端暂时异常（HTTP $status），请稍后重试" },
            )
        }
    }

    private fun parseQueryPairs(query: String): Map<String, String> {
        val map = LinkedHashMap<String, String>()
        for (part in query.split('&')) {
            if (part.isEmpty()) continue
            val eq = part.indexOf('=')
            if (eq <= 0) continue
            val key = decodeQueryValue(part.substring(0, eq)).trim()
            val value = decodeQueryValue(part.substring(eq + 1)).trim()
            if (key.isNotEmpty()) map[key] = value
        }
        return map
    }

    private fun decodeQueryValue(value: String): String = try {
        URLDecoder.decode(value, StandardCharsets.UTF_8.name())
    } catch (_: Exception) {
        throw IllegalArgumentException("连接二维码编码损坏，请重新生成")
    }
}
