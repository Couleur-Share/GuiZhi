package com.guizhi.core.model

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith

class ServerProtocolTest {
    @Test
    fun parsesSchemePairingCode() {
        val conn = ServerProtocol.parseServerPairingCode(
            "guizhi://connect?url=https%3A%2F%2Fguizhi.example.com%2F&token=gz_tok_1234567890&name=Pixel",
        )
        assertEquals("https://guizhi.example.com", conn.origin)
        assertEquals("gz_tok_1234567890", conn.token)
        assertEquals("Pixel", conn.deviceName)
    }

    @Test
    fun parsesHashPairingCode() {
        val conn = ServerProtocol.parseServerPairingCode(
            "https://guizhi.example.com:8443/#connect&token=gz_tok_abcdefghij&deviceName=Xiaomi",
        )
        assertEquals("https://guizhi.example.com:8443", conn.origin)
        assertEquals("gz_tok_abcdefghij", conn.token)
        assertEquals("Xiaomi", conn.deviceName)
    }

    @Test
    fun parsesJsonPairingCode() {
        val conn = ServerProtocol.parseServerPairingCode(
            """{"origin":"https://kb.example.com/","token":"gz_tok_json_123456","deviceName":"OnePlus"}""",
        )
        assertEquals("https://kb.example.com", conn.origin)
        assertEquals("gz_tok_json_123456", conn.token)
        assertEquals("OnePlus", conn.deviceName)
    }

    @Test
    fun rejectsNonHttpsOriginAndShortToken() {
        assertFailsWith<IllegalArgumentException> {
            ServerProtocol.normalizeServerOrigin("http://insecure.example.com")
        }
        assertFailsWith<IllegalArgumentException> {
            ServerProtocol.validateBearerToken("short")
        }
    }

    @Test
    fun computesSourceTierConsistentlyWithV2Rules() {
        val manual = KnowledgePreview(
            id = "1",
            title = "排障记录",
            summary = "已解决",
            platform = "manual",
            sourceOrigin = "manual",
        )
        val annotated = KnowledgePreview(
            id = "2",
            title = "外部文章",
            summary = "原文",
            platform = "wechat",
            sourceOrigin = "capture",
            userNote = "关键结论验证有效",
        )
        val rawClip = KnowledgePreview(
            id = "3",
            title = "未批注剪藏",
            summary = "原文",
            platform = "xiaohongshu",
            sourceOrigin = "capture",
        )
        assertEquals(SourceTier.T1, manual.tier)
        assertEquals(SourceTier.T1, annotated.tier)
        assertEquals(SourceTier.T3, rawClip.tier)
    }
}
