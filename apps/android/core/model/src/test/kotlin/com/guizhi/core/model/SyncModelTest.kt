package com.guizhi.core.model

import kotlinx.serialization.json.Json
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class SyncModelTest {
    private val json = Json { ignoreUnknownKeys = true }

    @Test
    fun deserializesServerSyncItemsPayload() {
        val raw = """
            {
              "ok": true,
              "type": "items",
              "since": 0,
              "serverTime": 1733500000000,
              "hasMore": false,
              "nextSince": 1733500000000,
              "nextAfter": "item-2",
              "items": [
                {
                  "id": "item-1",
                  "title": "排障记录",
                  "content": "平台：V2EX\n正文：实际内容在这里",
                  "summary": null,
                  "transcript": null,
                  "itemType": "article",
                  "status": "active",
                  "collectionId": "col-1",
                  "isFavorite": true,
                  "isPinned": false,
                  "reviewStatus": null,
                  "userNote": "已经验证通过",
                  "sourceOrigin": "capture",
                  "deletedAt": null,
                  "createdAt": 1733400000000,
                  "updatedAt": 1733450000000,
                  "sourceUri": "https://v2ex.com/t/1",
                  "platform": "v2ex",
                  "tagIds": ["tag-1"]
                }
              ],
              "collections": [
                {"id": "col-1", "name": "研发", "icon": null, "sortOrder": 1, "createdAt": 1, "updatedAt": 2}
              ],
              "tags": [
                {"id": "tag-1", "name": "Android", "colorKey": "blue", "createdAt": 1, "updatedAt": 2}
              ],
              "tombstones": [
                {"entityType": "knowledge_item", "entityId": "deleted-1", "deletedAt": 1733490000000}
              ]
            }
        """.trimIndent()

        val resp = json.decodeFromString<SyncItemsResponse>(raw)
        assertTrue(resp.ok)
        assertEquals(1, resp.items.size)
        assertEquals(SourceTier.T1, SyncDomain.sourceTierOf(resp.items[0]))
        assertEquals("已批注", SyncDomain.sourceTierLabel(resp.items[0]))
        assertEquals("V2EX", SyncDomain.platformLabel(resp.items[0].platform))
        assertEquals(1, resp.collections?.size)
        assertEquals(1, resp.tags?.size)
        assertEquals("deleted-1", resp.tombstones?.first()?.entityId)
    }

    @Test
    fun cleansMarkdownAndMetadataHeaderForPreviewExcerpt() {
        val item = SyncItem(
            id = "raw-1",
            title = "测试剪藏",
            content = "平台：V2EX · 作者：alice\n站点：v2ex.com\n---\n# 简介：真正的 **核心结论** 在这里 ![图](local-image://a.png) https://example.com",
            sourceOrigin = "capture",
            userNote = "",
        )
        assertEquals("真正的 核心结论 在这里", SyncDomain.itemPreviewExcerpt(item))
        assertTrue(SyncDomain.isStaleUnreviewed(item))
    }

    @Test
    fun filtersByQuickModeCollectionTagAndQuery() {
        val pinned = SyncItem(id = "a", title = "置顶笔记", sourceOrigin = "manual", isPinned = true, updatedAt = 100L)
        val stale = SyncItem(id = "b", title = "待整理剪藏", sourceOrigin = "capture", updatedAt = 200L)
        val archived = SyncItem(id = "c", title = "归档项", sourceOrigin = "capture", status = "archived", updatedAt = 300L)
        val all = listOf(stale, archived, pinned)

        val defaultList = SyncDomain.filterItems(all, LibraryFilter())
        assertEquals(listOf("a", "b"), defaultList.map { it.id })

        val staleList = SyncDomain.filterItems(all, LibraryFilter(quick = LibraryQuickFilter.StaleUnreviewed))
        assertEquals(listOf("b"), staleList.map { it.id })

        val archivedList = SyncDomain.filterItems(all, LibraryFilter(quick = LibraryQuickFilter.Archived))
        assertEquals(listOf("c"), archivedList.map { it.id })
        assertFalse(SyncDomain.isStaleUnreviewed(archived))
    }

    @Test
    fun parsesWikiAliasesSafely() {
        assertEquals(listOf("SSE", "流式事件"), SyncDomain.parseWikiAliases("""["SSE", "流式事件", ""]"""))
        assertEquals(emptyList(), SyncDomain.parseWikiAliases("not-json"))
    }
}
