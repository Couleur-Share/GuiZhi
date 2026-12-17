package com.guizhi.core.database

import androidx.room.Room
import androidx.test.core.app.ApplicationProvider
import com.guizhi.core.model.SyncCollection
import com.guizhi.core.model.SyncItem
import com.guizhi.core.model.SyncItemsResponse
import com.guizhi.core.model.SyncTag
import com.guizhi.core.model.SyncTombstone
import com.guizhi.core.model.SyncWikiPage
import com.guizhi.core.model.SyncWikiResponse
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

@RunWith(RobolectricTestRunner::class)
class GuiZhiDatabaseTest {
    private lateinit var db: GuiZhiDatabase
    private lateinit var dao: GuiZhiDao

    @Before
    fun setUp() {
        db = Room.inMemoryDatabaseBuilder(
            ApplicationProvider.getApplicationContext(),
            GuiZhiDatabase::class.java,
        ).allowMainThreadQueries().build()
        dao = db.dao()
    }

    @After
    fun tearDown() {
        db.close()
    }

    @Test
    fun appliesIncrementalSyncTombstonesAndFtsSearch() = runTest {
        val origin = "https://guizhi.example.com"
        dao.applyItemsSyncPage(
            SyncItemsResponse(
                ok = true,
                serverTime = 1000L,
                hasMore = false,
                nextSince = 1000L,
                nextAfter = "item-2",
                items = listOf(
                    SyncItem(
                        id = "item-1",
                        title = "Compose Navigation3",
                        content = "Predictive back gesture tuning",
                        userNote = "verified on Pixel",
                        sourceOrigin = "manual",
                        updatedAt = 900L,
                        tagIds = listOf("tag-1"),
                    ),
                    SyncItem(
                        id = "item-2",
                        title = "Old Clip",
                        content = "To be removed by tombstone",
                        updatedAt = 950L,
                    ),
                ),
                collections = listOf(SyncCollection(id = "col-1", name = "Mobile")),
                tags = listOf(SyncTag(id = "tag-1", name = "Android")),
            ),
            serverOrigin = origin,
        )

        dao.applyWikiSyncPage(
            SyncWikiResponse(
                ok = true,
                serverTime = 1100L,
                hasMore = false,
                nextSince = 1100L,
                wikiPages = listOf(
                    SyncWikiPage(
                        id = "wiki-1",
                        title = "GuiZhi Sync",
                        kind = "concept",
                        body = "Incremental sync with tombstones",
                        sourceItemIds = listOf("item-1"),
                        updatedAt = 1100L,
                    ),
                ),
            ),
            serverOrigin = origin,
        )

        val ftsHits = dao.searchItemIdsFts("Navigation3*")
        assertEquals(listOf("item-1"), ftsHits)
        assertEquals(listOf("item-1"), dao.observeWikiPages().first().first().toModel().sourceItemIds)

        // Apply tombstone deletion for item-2 & wiki-1
        dao.applyItemsSyncPage(
            SyncItemsResponse(
                ok = true,
                serverTime = 2000L,
                hasMore = false,
                nextSince = 2000L,
                tombstones = listOf(
                    SyncTombstone(entityType = "knowledge_item", entityId = "item-2", deletedAt = 1900L),
                    SyncTombstone(entityType = "wiki_page", entityId = "wiki-1", deletedAt = 1950L),
                ),
            ),
            serverOrigin = origin,
        )

        val remainingItems = dao.observeItems().first()
        assertEquals(listOf("item-1"), remainingItems.map { it.id })
        assertTrue(dao.observeWikiPages().first().isEmpty())
        assertEquals(2000L, dao.getSyncMeta()?.itemsSince)
        assertEquals("", dao.getSyncMeta()?.itemsAfter)

        dao.clearAllData()
        assertTrue(dao.observeItems().first().isEmpty())
        assertNull(dao.getSyncMeta())

        // Offline capture drafts survive server sync cache clears
        dao.upsertCaptureDraft(
            CaptureDraftEntity(
                id = "draft-1",
                rawText = "离线记录 https://v2ex.com/t/1",
                collectionId = "",
                lastError = "无网络",
                createdAt = 100L,
                updatedAt = 200L,
            ),
        )
        assertEquals(listOf("draft-1"), dao.observeCaptureDrafts().first().map { it.id })
        dao.deleteCaptureDraft("draft-1")
        assertTrue(dao.observeCaptureDrafts().first().isEmpty())
    }

    @Test
    fun lightweightSummariesLinksAndLikeSearchWorkWithoutFullBodyScan() = runTest {
        val origin = "https://guizhi.example.com"
        dao.applyItemsSyncPage(
            SyncItemsResponse(
                ok = true,
                serverTime = 1200L,
                items = listOf(
                    SyncItem(
                        id = "item-a",
                        title = "Oolong 弹簧动效笔记",
                        content = "# 标题\n这是一段非常长的 Markdown 正文，包含高刷 120Hz 与 Haze 采样优化结论。",
                        updatedAt = 1100L,
                        tagIds = listOf("tag-perf"),
                    ),
                    SyncItem(
                        id = "item-b",
                        title = "归档旧文",
                        content = "仅用于来源引用校验",
                        status = "archived",
                        updatedAt = 1050L,
                    ),
                ),
            ),
            serverOrigin = origin,
        )
        dao.applyWikiSyncPage(
            SyncWikiResponse(
                ok = true,
                serverTime = 1300L,
                wikiPages = listOf(
                    SyncWikiPage(
                        id = "wiki-target",
                        title = "帧率优化",
                        kind = "guide",
                        summary = "移动端 120Hz 渲染规范",
                        body = "正文内容",
                        sourceItemIds = listOf("item-a", "item-b"),
                        updatedAt = 1250L,
                    ),
                    SyncWikiPage(
                        id = "wiki-ref",
                        title = "客户端架构",
                        kind = "concept",
                        body = "参见 [[帧率优化|120Hz 方案]] 了解详情",
                        sourceItemIds = listOf("item-a"),
                        updatedAt = 1280L,
                    ),
                ),
            ),
            serverOrigin = origin,
        )

        assertEquals(2, dao.observeItemCount().first())
        assertEquals(2, dao.observeWikiCount().first())

        val itemSummaries = dao.observeItemSummaries().first().map { it.toSummary() }
        val firstSummary = itemSummaries.first { it.id == "item-a" }
        assertTrue(firstSummary.previewExcerpt.contains("120Hz"))
        assertEquals(listOf("tag-perf"), firstSummary.tagIds)

        val wikiSummaries = dao.observeWikiSummaries().first().map { it.toSummary() }
        val targetWiki = wikiSummaries.first { it.id == "wiki-target" }
        assertEquals(2, targetWiki.sourceItemCount)
        assertEquals("移动端 120Hz 渲染规范", targetWiki.previewExcerpt)

        // 中文子串 LIKE 检索与双向链接按需查询
        assertEquals(listOf("item-a"), dao.searchItemIdsLike("%haze 采样%"))
        assertEquals(listOf("wiki-ref"), dao.searchWikiIdsLike("%120hz 方案%"))

        val links = dao.observeItemLinksByIds(listOf("item-b", "item-a")).first()
        assertEquals(setOf("item-a", "item-b"), links.map { it.id }.toSet())

        val backlinks = dao.observeWikiBacklinks("wiki-target", "%[[帧率优化%").first()
        assertEquals(listOf("wiki-ref"), backlinks.map { it.id })
    }

    @Test
    fun migration2To3BackfillsPreviewExcerptAndPreservesData() {
        val sqlite = db.openHelper.writableDatabase
        sqlite.execSQL("DROP TABLE IF EXISTS `v2_items_check`")
        // 在隔离内存库中模拟 v2 表结构验证 MIGRATION_2_3 SQL 语法与存量摘要回填逻辑
        val helperDb = androidx.sqlite.db.framework.FrameworkSQLiteOpenHelperFactory().create(
            androidx.sqlite.db.SupportSQLiteOpenHelper.Configuration.builder(ApplicationProvider.getApplicationContext())
                .name(null)
                .callback(
                    object : androidx.sqlite.db.SupportSQLiteOpenHelper.Callback(2) {
                        override fun onCreate(d: androidx.sqlite.db.SupportSQLiteDatabase) {
                            d.execSQL(
                                """
                                CREATE TABLE `knowledge_items` (
                                    `id` TEXT NOT NULL PRIMARY KEY,
                                    `title` TEXT NOT NULL,
                                    `content` TEXT NOT NULL,
                                    `summary` TEXT,
                                    `transcript` TEXT,
                                    `itemType` TEXT NOT NULL,
                                    `status` TEXT NOT NULL,
                                    `collectionId` TEXT,
                                    `isFavorite` INTEGER NOT NULL,
                                    `isPinned` INTEGER NOT NULL,
                                    `reviewStatus` TEXT,
                                    `userNote` TEXT NOT NULL,
                                    `sourceOrigin` TEXT NOT NULL,
                                    `deletedAt` INTEGER,
                                    `createdAt` INTEGER NOT NULL,
                                    `updatedAt` INTEGER NOT NULL,
                                    `sourceUri` TEXT,
                                    `platform` TEXT,
                                    `tagIdsJson` TEXT NOT NULL
                                )
                                """.trimIndent(),
                            )
                            d.execSQL(
                                """
                                CREATE TABLE `wiki_pages` (
                                    `id` TEXT NOT NULL PRIMARY KEY,
                                    `title` TEXT NOT NULL,
                                    `kind` TEXT NOT NULL,
                                    `summary` TEXT,
                                    `body` TEXT NOT NULL,
                                    `aliasesJson` TEXT,
                                    `generatedAt` INTEGER,
                                    `manualEditedAt` INTEGER,
                                    `createdAt` INTEGER NOT NULL,
                                    `updatedAt` INTEGER NOT NULL,
                                    `sourceItemIdsJson` TEXT NOT NULL
                                )
                                """.trimIndent(),
                            )
                        }

                        override fun onUpgrade(d: androidx.sqlite.db.SupportSQLiteDatabase, oldVersion: Int, newVersion: Int) = Unit
                    },
                )
                .build(),
        )
        try {
            val v2Db = helperDb.writableDatabase
            v2Db.execSQL(
                """
                INSERT INTO `knowledge_items` VALUES (
                    'legacy-1', '历史条目', '存量正文内容回填验证', NULL, NULL,
                    'article', 'active', NULL, 0, 0, NULL, '', 'capture', NULL, 100, 200, NULL, 'web', '[]'
                )
                """.trimIndent(),
            )
            v2Db.execSQL(
                """
                INSERT INTO `wiki_pages` VALUES (
                    'legacy-wiki', '历史词条', 'concept', '存量词条摘要', '词条正文', NULL, NULL, NULL, 100, 200, '["legacy-1"]'
                )
                """.trimIndent(),
            )

            GuiZhiDatabase.MIGRATION_2_3.migrate(v2Db)

            v2Db.query("SELECT `previewExcerpt` FROM `knowledge_items` WHERE `id` = 'legacy-1'").use { c ->
                assertTrue(c.moveToFirst())
                assertEquals("存量正文内容回填验证", c.getString(0))
            }
            v2Db.query("SELECT `previewExcerpt`, `sourceItemCount` FROM `wiki_pages` WHERE `id` = 'legacy-wiki'").use { c ->
                assertTrue(c.moveToFirst())
                assertEquals("存量词条摘要", c.getString(0))
                assertEquals(0, c.getInt(1))
            }
        } finally {
            helperDb.close()
        }
    }
}
