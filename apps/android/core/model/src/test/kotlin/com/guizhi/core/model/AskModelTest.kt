package com.guizhi.core.model

import kotlin.test.Test
import kotlin.test.assertEquals

class AskModelTest {
    @Test
    fun parsesInlineBoldCodeAndCitationTokens() {
        val runs = AskMarkdownParser.parseInlineRuns("结论：**已验证**，调用 `POST /api/ask` [1]。")
        assertEquals(
            listOf(
                InlineRun(InlineRunKind.Text, "结论："),
                InlineRun(InlineRunKind.Bold, "已验证"),
                InlineRun(InlineRunKind.Text, "，调用 "),
                InlineRun(InlineRunKind.Code, "POST /api/ask"),
                InlineRun(InlineRunKind.Text, " "),
                InlineRun(InlineRunKind.Cite, "[1]"),
                InlineRun(InlineRunKind.Text, "。"),
            ),
            runs,
        )
    }

    @Test
    fun parsesHeadingsBulletsQuotesAndCodeBlocks() {
        val md = """
            ## 总结
            > 来源 T1 个人实测 [1]
            - 第一点 **重点**
            ```kotlin
            val x = 1
            ```
        """.trimIndent()
        val blocks = AskMarkdownParser.parseRichBlocks(md)
        assertEquals(
            listOf(
                RichBlockKind.Heading,
                RichBlockKind.Quote,
                RichBlockKind.Bullet,
                RichBlockKind.CodeBlock,
            ),
            blocks.map { it.kind },
        )
        assertEquals("kotlin", blocks[3].prefix)
        assertEquals("val x = 1", blocks[3].text)
    }
}
