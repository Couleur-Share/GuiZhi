package com.guizhi.core.model

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class ReaderHtmlTest {
    @Test
    fun escapesXssAndBlocksJavascriptLinks() {
        val html = ReaderHtml.markdownToSafeHtml(
            """<script>alert(1)</script> [点我](javascript:alert(2)) [官网](https://example.com)""",
        )
        assertFalse(html.contains("<script>"))
        assertTrue(html.contains("&lt;script&gt;alert(1)&lt;/script&gt;"))
        assertFalse(html.contains("javascript:"))
        assertTrue(html.contains("""href="https://example.com""""))
    }

    @Test
    fun rewritesLocalImageAndWrapsLightboxHref() {
        val html = ReaderHtml.markdownToSafeHtml(
            "![架构图](local-image://diagram_01.png)",
            serverOrigin = "https://guizhi.example.com",
        )
        assertTrue(html.contains("""src="https://guizhi.example.com/api/media/images/diagram_01.png""""))
        assertTrue(html.contains(ReaderHtml.IMAGE_LINK_PREFIX))
        val target = ReaderHtml.extractImageLinkTarget(
            "${ReaderHtml.IMAGE_LINK_PREFIX}https%3A%2F%2Fguizhi.example.com%2Fapi%2Fmedia%2Fimages%2Fdiagram_01.png",
        )
        assertEquals("https://guizhi.example.com/api/media/images/diagram_01.png", target)
    }

    @Test
    fun rendersWikiLinksGfmTablesAndActionLinks() {
        val item = SyncItem(
            id = "i1",
            title = "技术笔记",
            content = """
                > 平台：V2EX · 作者：alice
                > 简介：这是一段来源简介

                | 列A | 列B |
                | --- | ---: |
                | [[归知 2.0|架构总览]] | 42 |
            """.trimIndent(),
            userNote = "已复核",
            sourceOrigin = "capture",
        )
        val doc = ReaderHtml.renderItemReaderHtml(
            item = item,
            collectionName = "研发",
            tagNames = listOf("Android"),
            theme = ReaderThemeOptions(
                dark = true,
                serverOrigin = "https://guizhi.example.com",
                interactiveActions = true,
            ),
        )
        assertTrue(doc.contains("Content-Security-Policy"))
        assertTrue(doc.contains("""class="gz-source-meta""""))
        assertTrue(doc.contains("<table>"))
        assertTrue(doc.contains("""${ReaderHtml.ACTION_LINK_PREFIX}edit-note"""))
        assertTrue(doc.contains("""${ReaderHtml.ACTION_LINK_PREFIX}collection"""))
        assertEquals("归知 2.0", ReaderHtml.extractWikiLinkTarget("${ReaderHtml.WIKI_LINK_PREFIX}%E5%BD%92%E7%9F%A5%202.0"))
        assertEquals("edit-note", ReaderHtml.extractActionLinkTarget("${ReaderHtml.ACTION_LINK_PREFIX}edit-note"))
    }

    @Test
    fun stripsScriptsAndBindsAssetsInThemedReadingV3() {
        val res = ThemedReadingResponse(
            success = true,
            page = ThemedReadingPage(
                id = "p1",
                itemId = "i1",
                formatVersion = 3,
                design = ThemedReadingDesign(
                    html = """<main onclick="evil()"><script>alert(1)</script><img data-theme-asset="a1" alt="图" /></main>""",
                    css = "main{padding:10px}",
                    assets = listOf(ThemedReadingAsset(id = "a1", fileName = "hero.webp", status = "ready")),
                ),
            ),
        )
        assertTrue(res.hasContent())
        val html = ReaderHtml.renderThemedReadingDocument(
            res,
            ReaderThemeOptions(dark = false, serverOrigin = "https://guizhi.example.com"),
        )
        assertFalse(html.contains("<script"))
        assertFalse(html.contains("onclick="))
        assertTrue(html.contains("""src="https://guizhi.example.com/api/media/images/hero.webp""""))
    }

    @Test
    fun validatesAllowedMediaPathsAndBlocksTraversal() {
        val origins = listOf("https://guizhi.example.com", ReaderHtml.LOCAL_READER_ORIGIN)
        val ok = MediaPaths.extractMediaPath("https://guizhi.example.com/api/media/images/pic_1.webp", origins)
        assertNotNull(ok)
        assertEquals("images", ok.kind)
        assertEquals("pic_1.webp", ok.name)
        assertEquals("image/webp", MediaPaths.guessMimeType(ok.name))

        assertNull(MediaPaths.extractMediaPath("https://evil.com/api/media/images/pic_1.webp", origins))
        assertNull(MediaPaths.extractMediaPath("https://guizhi.example.com/api/media/images/../secret.db", origins))
    }
}
