package com.guizhi.core.network

import com.guizhi.core.model.AskHistoryCitation
import com.guizhi.core.model.AskHistoryEntry
import com.guizhi.core.model.AskRequestBody
import com.guizhi.core.model.ClientPayloadRequest
import com.guizhi.core.model.ImportEnqueueInput
import com.guizhi.core.model.ItemUpdatePatch
import com.guizhi.core.model.ManualNoteInput
import com.guizhi.core.model.ServerConnection
import com.guizhi.core.model.ServerErrorKind
import com.guizhi.core.model.ServerRequestException
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import kotlin.test.AfterTest
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class GuiZhiServerClientTest {
    private lateinit var server: MockWebServer

    @BeforeTest
    fun setUp() {
        server = MockWebServer()
        server.start()
    }

    @AfterTest
    fun tearDown() {
        server.close()
    }

    private fun client(token: String = "gzt_secret_token_123456"): GuiZhiServerClient {
        val origin = server.url("/").toString().trimEnd('/')
        return GuiZhiServerClient(
            connection = ServerConnection(origin = origin, token = token),
            allowCleartextForTests = true,
        )
    }

    @Test
    fun checkAuthSendsBearerTokenAndParsesResponse() = runTest {
        server.enqueue(
            MockResponse(
                code = 200,
                body = """{"ok":true,"authenticated":true,"kind":"device","version":"2.0.0","deviceId":"dev-1"}""",
            ),
        )

        val result = client().checkAuth()
        val req = server.takeRequest()

        assertEquals("/api/auth/me", req.target)
        assertEquals("Bearer gzt_secret_token_123456", req.headers["Authorization"])
        assertTrue(result.ok)
        assertTrue(result.authenticated)
        assertEquals("device", result.kind)
        assertEquals("dev-1", result.deviceId)
    }

    @Test
    fun syncItemsAndWikiBuildCursorQueryAndParsePayload() = runTest {
        server.enqueue(
            MockResponse(
                code = 200,
                body = """
                    {
                      "ok": true,
                      "type": "items",
                      "since": 100,
                      "serverTime": 200,
                      "hasMore": true,
                      "nextSince": 150,
                      "nextAfter": "item-9",
                      "items": [{"id": "item-9", "title": "Kotlin Compose", "updatedAt": 150}],
                      "collections": [{"id": "c1", "name": "移动研发"}],
                      "tags": [{"id": "t1", "name": "Android"}],
                      "tombstones": [{"entityType": "knowledge_item", "entityId": "old-1", "deletedAt": 140}]
                    }
                """.trimIndent(),
            ),
        )
        server.enqueue(
            MockResponse(
                code = 200,
                body = """
                    {
                      "ok": true,
                      "type": "wiki",
                      "since": 0,
                      "serverTime": 200,
                      "hasMore": false,
                      "nextSince": 200,
                      "nextAfter": "",
                      "wikiPages": [{"id": "w1", "title": "归知 2.0", "kind": "concept", "sourceItemIds": ["item-9"]}]
                    }
                """.trimIndent(),
            ),
        )

        val c = client()
        val itemsResp = c.syncItemsPage(since = 100, after = "item-1", limit = 50)
        val wikiResp = c.syncWikiPage(since = 0)

        val r1 = server.takeRequest()
        val r2 = server.takeRequest()
        assertEquals("/api/sync/changes?type=items&since=100&limit=50&after=item-1", r1.target)
        assertEquals("/api/sync/changes?type=wiki&since=0&limit=200", r2.target)
        assertTrue(itemsResp.hasMore)
        assertEquals("item-9", itemsResp.nextAfter)
        assertEquals("old-1", itemsResp.tombstones?.first()?.entityId)
        assertEquals(listOf("item-9"), wikiResp.wikiPages.first().sourceItemIds)
    }

    @Test
    fun maps401And429ErrorsWithoutLeakingToken() = runTest {
        server.enqueue(MockResponse(code = 401, body = """{"error":"令牌已吊销"}"""))
        server.enqueue(MockResponse(code = 429, body = """{"error":"请求过快"}"""))

        val c = client("gzt_super_secret_token_999")
        val authErr = assertFailsWith<ServerRequestException> { c.checkAuth() }
        assertEquals(ServerErrorKind.Auth, authErr.kind)
        assertEquals(401, authErr.status)
        assertEquals("令牌已吊销", authErr.message)
        assertFalse(authErr.message.contains("gzt_super_secret"))

        val rateErr = assertFailsWith<ServerRequestException> { c.checkAuth() }
        assertEquals(ServerErrorKind.RateLimit, rateErr.kind)
        assertEquals(429, rateErr.status)
    }

    @Test
    fun rejectsUnsafeRpcChannelAndPathTraversalMedia() = runTest {
        val c = client()
        assertFailsWith<ServerRequestException> { c.rpcRaw("../evil", "[]") }
        assertFailsWith<ServerRequestException> { c.downloadMedia("images", "../secret.db") }
        assertEquals(0, server.requestCount)
    }

    @Test
    fun updatesItemClearsCollectionAndFetchesThemedReading() = runTest {
        server.enqueue(
            MockResponse(
                code = 200,
                body = """{"id":"item-1","title":"笔记","userNote":"新批注","collectionId":null,"isFavorite":true}""",
            ),
        )
        server.enqueue(MockResponse(code = 200, body = """{"ok":true}"""))
        server.enqueue(
            MockResponse(
                code = 200,
                body = """{"success":true,"page":{"id":"p1","itemId":"item-1","formatVersion":3,"design":{"html":"<main>hi</main>","css":""}}}""",
            ),
        )

        val c = client()
        val updated = c.updateItem(
            id = "item-1",
            patch = ItemUpdatePatch(userNote = "新批注", isFavorite = true),
            clearCollection = true,
        )
        c.moveToTrash("item-1")
        val themed = c.getThemedReading("item-1")

        val r1 = server.takeRequest()
        val r2 = server.takeRequest()
        val r3 = server.takeRequest()
        assertEquals("/api/rpc/knowledge%3Aupdate", r1.target)
        assertTrue(r1.body?.utf8().orEmpty().contains(""""collectionId":null"""))
        assertEquals("新批注", updated.userNote)
        assertEquals("/api/rpc/knowledge%3AmoveToTrash", r2.target)
        assertEquals("""[["item-1"]]""", r2.body?.utf8())
        assertEquals("/api/rpc/themedReading%3Aget", r3.target)
        assertTrue(themed.hasContent())
    }

    @Test
    fun supportsEnqueueManualNoteClientPayloadAndImportQueue() = runTest {
        server.enqueue(MockResponse(code = 200, body = """[{"id":"t1","status":"pending"}]"""))
        server.enqueue(MockResponse(code = 200, body = """{"id":"n1","title":"灵感","sourceOrigin":"manual"}"""))
        server.enqueue(MockResponse(code = 200, body = """{"ok":true,"duplicate":false,"taskId":"ct1","itemId":"i9"}"""))
        server.enqueue(MockResponse(code = 200, body = """{"entries":[{"id":"t1","status":"completed","displayName":"文章"}],"active":[],"total":1}"""))
        server.enqueue(MockResponse(code = 200, body = """{"ok":true}"""))

        val c = client()
        val receipts = c.enqueueImport(listOf(ImportEnqueueInput(input = "https://v2ex.com/t/1", userNote = "备注")))
        val note = c.createManualNote(ManualNoteInput(title = "灵感", content = "正文"))
        val payloadResp = c.submitClientPayload(ClientPayloadRequest(url = "https://www.xiaohongshu.com/explore/1", html = "<html/>"))
        val page = c.listImports(10)
        c.retryImport("t1")

        assertEquals("t1", receipts.first().id)
        assertEquals("n1", note.id)
        assertTrue(payloadResp.ok)
        assertEquals(1, page.entries.size)
        assertEquals("/api/rpc/import%3Aenqueue", server.takeRequest().target)
        assertEquals("/api/rpc/knowledge%3Acreate", server.takeRequest().target)
        assertEquals("/api/capture/client-payload", server.takeRequest().target)
        assertEquals("/api/rpc/import%3Alist", server.takeRequest().target)
        assertEquals("/api/rpc/import%3Aretry", server.takeRequest().target)
    }

    @Test
    fun sendsBodyAndWikiVersionsAndReceivesHistoryWarning() = runTest {
        val api = client()
        server.enqueue(
            MockResponse(
                code = 200,
                body = """{"ok":true,"answer":"回答","citations":[{"kind":"wiki","id":"w1","title":"标题","snippet":"摘录","sourceVersion":"42"},{"kind":"item","id":"a","sourceVersion":"body:123","snippet":"正文"}]}""",
            ),
        )
        val first = api.ask(AskRequestBody(question = "原问题"))
        server.takeRequest()
        val refs = first.citations.map { AskHistoryCitation(it.kind, it.id, it.sourceVersion) }
        val entry = AskHistoryEntry("原问题", first.answer, refs)
        server.enqueue(MockResponse(code = 200, body = """{"ok":true,"answer":"新答案","warnings":["已排除过期问答"]}"""))
        val next = api.ask(AskRequestBody(question = "追问", history = listOf(entry)))
        val request = server.takeRequest()
        assertEquals("/api/ask", request.target)
        val history = Json.parseToJsonElement(request.body!!.utf8()).jsonObject.getValue("history").jsonArray
        assertEquals(
            Json.parseToJsonElement("""{"question":"原问题","answer":"回答","citations":[{"kind":"wiki","id":"w1","sourceVersion":"42"},{"kind":"item","id":"a","sourceVersion":"body:123"}]}"""),
            history.single(),
        )
        assertEquals(listOf("已排除过期问答"), next.warnings)
    }

    @Test
    fun postsAskAndParsesCitations() = runTest {
        server.enqueue(
            MockResponse(
                code = 200,
                body = """
                    {
                      "ok": true,
                      "answer": "依据实测记录 [1]，Compose Nav3 支持预测返回。",
                      "model": "gpt-4.1",
                      "citations": [
                        {"ordinal": 1, "kind": "item", "id": "item-1", "title": "架构设计", "snippet": "Nav3 实测"}
                      ]
                    }
                """.trimIndent(),
            ),
        )

        val resp = client().ask(AskRequestBody(mode = "knowledge", question = "Nav3 支持预测返回吗？"))
        val req = server.takeRequest()
        assertEquals("/api/ask", req.target)
        assertTrue(resp.ok)
        assertEquals("gpt-4.1", resp.model)
        assertEquals(1, resp.citations.size)
        assertEquals("item-1", resp.citations.first().id)
    }
}
