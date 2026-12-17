package com.guizhi.core.model

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class CaptureRouterTest {
    @Test
    fun stripsDouyinAndXhsShareBoilerplateWhilePreservingUserNote() {
        val shared = """
            这条实测数据很有用
            2.05 复制打开抖音，看看【作者的作品】 https://v.douyin.com/iABC1234/
            08/21 q@e.Ox :3pm
        """.trimIndent()

        val split = CaptureRouter.splitMixedInput(shared)
        assertEquals(listOf("https://v.douyin.com/iABC1234/"), split.urls)
        assertEquals("这条实测数据很有用", split.userNote)

        val target = CaptureRouter.findMustClientCaptureTarget(shared)
        assertNotNull(target)
        assertEquals("douyin", target.platform)
        assertEquals("这条实测数据很有用", target.userNote)
        assertTrue(CaptureRouter.isShareRedirectHost(target.url))
    }

    @Test
    fun distinguishesMustClientCaptureFromServerFetchableSites() {
        val xhs = CaptureRouter.detectHighRiskRoute("https://xhslink.com/a/12345")
        assertTrue(xhs.highRisk)
        assertTrue(xhs.mustClientCapture)
        assertTrue(xhs.desktopUa)

        val v2ex = CaptureRouter.detectHighRiskRoute("https://v2ex.com/t/10000")
        assertTrue(v2ex.highRisk)
        assertFalse(v2ex.mustClientCapture)
        assertNull(CaptureRouter.findMustClientCaptureTarget("https://v2ex.com/t/10000"))
    }

    @Test
    fun parsesDoubleEncodedWebViewJsResultAndBuildsPayload() {
        val jsEncoded = """"{\"url\":\"https://www.xiaohongshu.com/explore/123\",\"title\":\"图文笔记\",\"html\":\"<html><body>正文</body></html>\",\"ssrJson\":\"{\\\"note\\\":{}}\"}""""
        val extract = CaptureRouter.parseWebExtractResult(jsEncoded)
        assertEquals("https://www.xiaohongshu.com/explore/123", extract.url)
        assertEquals("图文笔记", extract.title)

        val req = CaptureRouter.buildClientPayloadRequest(
            fallbackUrl = "https://xhslink.com/abc",
            extract = extract,
            userNote = "很有启发\n😆 aBc123Xy 😆",
            collectionId = "col-1",
            tagNames = listOf("设计", "设计", "Compose"),
        )
        assertEquals("xiaohongshu", req.platform)
        assertEquals("https://xhslink.com/abc", req.originUrl)
        assertEquals("很有启发", req.userNote)
        assertEquals(listOf("设计", "Compose"), req.tagNames)
    }

    @Test
    fun treatsTextModeAsManualNoteEvenWithUrls() {
        val split = CaptureRouter.splitMixedInput("参考 https://example.com 写总结", mode = "text")
        assertTrue(split.urls.isEmpty())
        assertEquals("参考 https://example.com 写总结", split.textOnly)
    }
}
