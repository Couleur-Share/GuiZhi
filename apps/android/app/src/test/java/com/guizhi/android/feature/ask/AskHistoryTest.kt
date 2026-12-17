package com.guizhi.android.feature.ask

import com.guizhi.core.model.AskCitation
import com.guizhi.core.model.AskHistoryCitation
import kotlinx.collections.immutable.persistentListOf
import kotlin.test.Test
import kotlin.test.assertEquals

class AskHistoryTest {
    @Test
    fun keepsRecentCompletedTurnsAndTranscriptBodyAndWikiVersionsForKnowledge() {
        val refs = persistentListOf(
            AskCitation(kind = "item", id = "video", title = "标题", snippet = "不应回传", startMs = 0, sourceVersion = "transcript:abc"),
            AskCitation(kind = "item", id = "old", startMs = 4250, sourceVersion = "42"),
            AskCitation(kind = "item", id = "article", sourceVersion = "body:123"),
            AskCitation(kind = "wiki", id = "w1", sourceVersion = "42"),
            AskCitation(kind = "wiki", id = "w2"),
            AskCitation(kind = "article", id = "a", sourceVersion = "article:42", snippet = "旧摘录"),
        )
        val turns = (1..7).map {
            AskTurnState(question = "问题$it", answer = "回答$it", pending = false, citations = refs)
        } + listOf(
            AskTurnState(question = "进行中", answer = "部分回答"),
            AskTurnState(question = "失败", answer = "失败回答", pending = false, error = "失败"),
            AskTurnState(question = "空白", answer = " ", pending = false),
        )

        val knowledge = turns.askHistory(knowledge = true)
        assertEquals(listOf("问题5", "问题6", "问题7"), knowledge.map { it.question })
        assertEquals(
            listOf(
                AskHistoryCitation("item", "video", "transcript:abc"),
                AskHistoryCitation("item", "old"),
                AskHistoryCitation("item", "article", "body:123"),
                AskHistoryCitation("wiki", "w1", "42"),
                AskHistoryCitation("wiki", "w2"),
            ),
            knowledge.last().citations,
        )
        assertEquals("不应回传", turns[6].citations.first().snippet)
        val article = turns.askHistory(knowledge = false)
        assertEquals(listOf("问题5", "问题6", "问题7"), article.map { it.question })
        assertEquals(listOf(AskHistoryCitation("article", "a", "article:42")), article.last().citations)
    }
}
