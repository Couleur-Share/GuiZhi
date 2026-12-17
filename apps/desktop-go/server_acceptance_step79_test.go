package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 第 79 步：全新合成资料跨入口端到端验收。
// 覆盖：采集 → 检索 → 本文/全库问答 → 原页/原图回看与人工校正 → 整理建议与并发批次 →
// Wiki 复核与恢复 → 本机回顾 → Markdown 导出 → 四角色权限矩阵 → 撤权/故障恢复 →
// 旧库 40→41 升级与离线重启持久化 → 日志与导出脱敏。

func TestStep79CrossEntryEndToEndRolesConcurrencyRevocationAndRecovery(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib

	// 1. 准备本地 127.0.0.1 模拟问答服务端（带可控故障注入，零外网调用）。
	var failUpstream atomic.Bool
	var mockCalls atomic.Int32
	var mu sync.Mutex
	var prompts []string
	var round int
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mockCalls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		prompts = append(prompts, string(raw))
		round++
		step := round
		mu.Unlock()
		if failUpstream.Load() {
			respondError(w, 500, "simulated upstream 500 error")
			return
		}
		var text string
		if strings.Contains(string(raw), "probe-grace-period") {
			text = "根据原文，优雅终止宽限期为 35 秒（见 probe-grace-period 参数说明）[1]。"
		} else {
			switch step {
			case 1:
				text = `{"action":"search","query":"Kubernetes"}`
			case 2:
				text = `{"action":"read","target":1}`
			default:
				text = `{"action":"answer","text":"生产集群建议探测间隔参考人工校正 [1]。"}`
			}
		}
		if strings.Contains(string(raw), `"stream":true`) || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			b, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"delta": map[string]string{"content": text}, "finish_reason": "stop"}},
				"usage":   map[string]any{"prompt_tokens": 18, "completion_tokens": 12},
			})
			io.WriteString(w, "data: "+string(b)+"\n\ndata: [DONE]\n\n")
			return
		}
		respondJSON(w, 200, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": text}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 18, "completion_tokens": 12},
		})
	}))
	defer mockLLM.Close()

	f.postJSON("/api/rpc/settings:set", []any{map[string]any{
		"aiProvider":    "OpenAI",
		"aiApiProtocol": "openai",
		"aiApiUrl":      mockLLM.URL + "/v1",
		"aiApiKey":      testAIKeyPlain,
		"aiModel":       "mock-step79",
	}}, 200)

	// 2. 准备合集、标签与受限设备令牌、Scoped MCP 令牌（挂载真实 Remote MCP 2.0 处理器）。
	f.hs.opts.MCPHandler = newRemoteMCPHandler(l, f.rt.Paths.ConfigDir(), nil)
	v2Exec(t, l, "INSERT INTO collections(id,name,sort_order,created_at,updated_at) VALUES('col-ops-79','运维手册',1,1,1),('col-priv-79','机密空间',2,1,1)")
	v2Exec(t, l, "INSERT INTO tags(id,name,color_key,created_at,updated_at) VALUES('tag-k8s-79','Kubernetes','blue',1,1)")
	devTok := str(f.postJSON("/api/auth/tokens", map[string]string{"name": "phone-79"}, 201)["token"])
	_, mcpPublicTok, err := mcpTokensFor(f.rt.Paths.ConfigDir()).Create("mcp-ops-79", mcpScope{
		Mode: "selected", AllowedCollections: []string{"col-ops-79"},
	}, false)
	if err != nil {
		t.Fatal(err)
	}

	// 3. 受限设备通过 /api/capture/client-payload 采集一份全新合成文章（HTML 载荷）。
	capBody, _ := json.Marshal(map[string]any{
		"url":          "https://ops.example.test/k8s-probe-v1",
		"title":        "K8s 探针指南 v1",
		"html":         "<html><head><title>K8s 探针指南 v1</title></head><body><article><h1>K8s 探针指南 v1</h1><p>版本：v1.0</p><p>日期：2025-11-01</p><p>适用条件：测试集群</p><p>探测间隔：15s</p><p>Kubernetes liveness probe timeout guide</p></article></body></html>",
		"collectionId": "col-ops-79",
	})
	capResp := f.do("POST", "/api/capture/client-payload", devTok, bytes.NewReader(capBody), "Content-Type", "application/json")
	if capResp.StatusCode != 200 && capResp.StatusCode != 201 && capResp.StatusCode != 202 {
		t.Fatalf("设备采集失败 status=%d body=%s", capResp.StatusCode, srvBody(t, capResp))
	}
	_ = srvBody(t, capResp)
	// 等待后台导入队列处理完该采集载荷，避免 Windows 下 TempDir 清理与后台导入竞态。
	for deadline := time.Now().Add(5 * time.Second); !l.imports.Idle() && time.Now().Before(deadline); {
		time.Sleep(15 * time.Millisecond)
	}

	// 准备两篇带版本差异的指南、PDF、多图帖子和仅本地私密条目。
	guideV1 := v2CreateItem(t, l, CreateInput{
		Title:        optStr("K8s 探针指南 v1"),
		Content:      optStr("版本：v1.0\n日期：2025-11-01\n适用条件：测试集群\n探测间隔：15s\nKubernetes liveness probe"),
		CollectionID: optStr("col-ops-79"),
	})
	guideV2 := v2CreateItem(t, l, CreateInput{
		Title:   optStr("K8s 探针指南 v2"),
		Content: optStr("版本：v2.0\n日期：2026-04-01\n适用条件：生产集群\n探测间隔：45s\nKubernetes liveness probe"),
	})
	if _, err := l.knowledgeUpdate(ctx, guideV2, UpdateInput{
		UserNote: optStr("适用条件：高并发集群实测\n探测间隔：30s"),
	}); err != nil {
		t.Fatal(err)
	}
	privItem := v2CreateItem(t, l, CreateInput{
		Title:        optStr("机密凭据草稿"),
		Content:      optStr("STEP79_PRIVATE_SECRET_999 仅允许本机留存"),
		CollectionID: optStr("col-priv-79"),
	})
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: privItem, Mode: "local"}); err != nil {
		t.Fatal(err)
	}

	// 4. 上传合成 4 页 PDF（罗马 i + 阿拉伯 1..3，第 1 页和第 4 页同词）并导入为文档条目。
	pdfBytes := buildSyntheticPDF([]synthPDFPageSpec{
		{Lines: []string{"Intro probe-grace-period summary"}},
		{Lines: []string{"Section one setup"}},
		{Lines: []string{"Section two checks"}},
		{Lines: []string{"Appendix probe-grace-period default 35s"}},
	}, "0 << /S /r >> 1 << /S /D /St 1 >>", false)
	_ = uploadStep79File(t, f, "k8s-grace.pdf", pdfBytes)
	tmpPDF := filepath.Join(t.TempDir(), "k8s-grace.pdf")
	if err := os.WriteFile(tmpPDF, pdfBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	pdfEx, err := l.extractFile(tmpPDF)
	if err != nil {
		t.Fatal(err)
	}
	pdfItem := v2CreateItem(t, l, CreateInput{
		Title:        optStr("K8s 优雅停机手册"),
		Content:      optStr(pdfEx.Content),
		ItemType:     optStr(pdfEx.ItemType),
		CollectionID: optStr("col-ops-79"),
	})

	// 核对 PDF 页序、多页同词检索、跳回原页与本文问答页级引用。
	pdfSearch := f.postJSON("/api/pdf/search", map[string]any{"itemId": pdfItem, "query": "probe-grace-period"}, 200)
	hits := pdfSearch["hits"].([]any)
	if len(hits) != 2 || asInt(hits[0].(map[string]any)["filePage"]) != 1 || str(hits[0].(map[string]any)["printedPage"]) != "i" ||
		asInt(hits[1].(map[string]any)["filePage"]) != 4 || str(hits[1].(map[string]any)["printedPage"]) != "3" {
		t.Fatalf("PDF 跨页检索或页码区分异常: %v", hits)
	}
	artAsk := f.postJSON("/api/ask", map[string]any{
		"mode": "article", "itemId": pdfItem, "question": "probe-grace-period 默认是多少秒？",
	}, 200)
	if !strings.Contains(str(artAsk["answer"]), "35 秒") {
		t.Fatalf("PDF 本文问答异常: %v", artAsk)
	}
	cites := artAsk["citations"].([]any)
	if len(cites) == 0 || asInt(cites[0].(map[string]any)["filePage"]) == 0 || !strings.Contains(str(cites[0].(map[string]any)["jumpUrl"]), "#page=") {
		t.Fatalf("PDF 本文问答缺少页级跳回引用: %v", cites)
	}
	srvMustNotContain(t, "PDF 本文问答响应", string(srvJSON(t, artAsk)), testAIKeyPlain, devTok, mcpPublicTok)

	// 5. 多图整帖（含 1 张长截图 + 1 张缺图）顺序稳定、逐项报错、人工校正落库。
	longPNG := makeStep79PNG(t, 400, 1400)
	if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), "step79-long.png"), longPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	postItem := v2CreateItem(t, l, CreateInput{
		Title:        optStr("K8s 面板排查帖"),
		Content:      optStr("步骤一查看总览\n![长图](local-image://step79-long.png)\n步骤二查看缺图\n![缺失](local-image://step79-missing.png)"),
		CollectionID: optStr("col-ops-79"),
	})
	postRes := f.postJSON("/api/post/images", map[string]any{"itemId": postItem}, 200)
	imgs := postRes["slots"].([]any)
	if len(imgs) != 2 || imgs[0].(map[string]any)["isLongScreenshot"] != true ||
		asInt(imgs[1].(map[string]any)["ordinal"]) != 2 || len(postRes["failures"].([]any)) != 1 {
		t.Fatalf("多图帖子顺序/长图/局部缺图报告异常: %v", postRes)
	}
	f.postJSON("/api/post/images/correct", map[string]any{
		"itemId": postItem, "updatedAt": postRes["updatedAt"], "ordinal": 1,
		"expectedText": "", "text": "人工核对：livenessProbe.periodSeconds=30",
	}, 200)

	// 6. 全库问答（本地模拟 LLM）不得泄露仅本地条目或密钥。
	mu.Lock()
	prompts = nil
	round = 0
	mu.Unlock()
	kbAsk := f.postJSON("/api/ask", map[string]any{"question": "Kubernetes 探针间隔怎么配"}, 200)
	if !strings.Contains(str(kbAsk["answer"]), "人工校正") {
		t.Fatalf("全库问答异常: %v", kbAsk)
	}
	mu.Lock()
	allPrompts := strings.Join(prompts, "\n")
	mu.Unlock()
	srvMustNotContain(t, "问答模型请求", allPrompts, "STEP79_PRIVATE_SECRET_999", testAIKeyPlain)

	// 7. 整理建议 + 并发批量采纳（两个并发请求争改同一未归类条目 -> 恰好 1 成功 + 1 并发冲突）。
	triage := f.postJSON("/api/triage/suggestions", map[string]any{"itemId": guideV2}, 200)
	tItems := triage["items"].([]any)
	if len(tItems) != 1 {
		t.Fatalf("整理建议未命中 guideV2: %v", triage)
	}
	guideV2Upd := asInt(tItems[0].(map[string]any)["updatedAt"])
	var wg sync.WaitGroup
	applyOKs := make([]bool, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := f.postJSON("/api/triage/apply", map[string]any{
				"actions": []any{map[string]any{
					"itemId": guideV2, "expectedUpdatedAt": guideV2Upd,
					"collectionId": "col-ops-79", "addTagIds": []string{"tag-k8s-79"},
				}},
			}, 200)
			applyOKs[idx] = r["ok"] == true
		}(i)
	}
	wg.Wait()
	if applyOKs[0] == applyOKs[1] {
		t.Fatalf("并发批量采纳应恰好 1 成功 1 并发冲突，实得: %v", applyOKs)
	}

	// 8. Wiki 冲突简报 → 确认追加 → 恢复 → 来源变更 → 本机回顾队列 → 处理 → 来源再变重现。
	wNow := nowMs() + 100
	v2Exec(t, l, `INSERT INTO wiki_pages(id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at)
 VALUES('w-k8s-79','K8s 探针汇总','K8s 探针汇总','topic','探针配置','原始探针汇总正文',?,?,?)`, wNow, wNow, wNow)
	v2Exec(t, l, "INSERT INTO wiki_page_sources(page_id,item_id,created_at) VALUES('w-k8s-79',?,?),('w-k8s-79',?,?)",
		guideV1, wNow, guideV2, wNow)
	wBrief := f.postJSON("/api/wiki/conflict-brief", map[string]any{"pageId": "w-k8s-79"}, 200)
	if len(wBrief["claims"].([]any)) == 0 {
		t.Fatalf("Wiki 冲突简报未检出探测间隔冲突: %v", wBrief)
	}
	v1Upd := v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", guideV1)
	v2Upd := v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", guideV2)
	if strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/rpc/wiki:updatePage", []any{map[string]any{
		"pageId": "w-k8s-79",
		"body":   "原始探针汇总正文\n\n### 来源复核\n\n生产集群采用 30s。",
		"review": map[string]any{
			"pageId": "w-k8s-79", "updatedAt": wNow,
			"sources": []any{
				map[string]any{"id": guideV1, "updatedAt": v1Upd},
				map[string]any{"id": guideV2, "updatedAt": v2Upd},
			},
		},
	}}))) != "true" {
		t.Fatal("Wiki 确认追加失败")
	}
	var revs []map[string]any
	_ = json.Unmarshal([]byte(srvBody(t, f.postJSONRaw("/api/rpc/wiki:listRevisions", []any{"w-k8s-79"}))), &revs)
	if len(revs) == 0 || strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/rpc/wiki:restoreRevision", []any{revs[0]["id"]}))) != "true" {
		t.Fatal("Wiki 恢复上一版失败")
	}
	// 来源编辑触发本机回顾队列 -> 标记已处理 -> 二次编辑重现。
	v2Exec(t, l, "UPDATE knowledge_items SET content='探测间隔：60s', updated_at=(SELECT updated_at FROM wiki_pages WHERE id='w-k8s-79')+200 WHERE id=?", guideV2)
	rq := f.postJSON("/api/review/queue", map[string]any{}, 200)
	var wikiEntry map[string]any
	for _, raw := range rq["items"].([]any) {
		m := raw.(map[string]any)
		if m["kind"] == "wiki_review" && m["targetId"] == "w-k8s-79" {
			wikiEntry = m
		}
	}
	if wikiEntry == nil {
		t.Fatalf("来源编辑后回顾队列未出现 w-k8s-79: %v", rq)
	}
	f.postJSON("/api/review/handle", map[string]any{
		"kind": "wiki_review", "targetId": "w-k8s-79", "versionStamp": wikiEntry["versionStamp"],
	}, 200)
	rqAfter := f.postJSON("/api/review/queue", map[string]any{}, 200)
	if strings.Contains(string(srvJSON(t, rqAfter)), "w-k8s-79") {
		t.Fatalf("已处理回顾项仍反复出现: %v", rqAfter)
	}
	v2Exec(t, l, "UPDATE knowledge_items SET content='探测间隔：90s', updated_at=updated_at+300 WHERE id=?", guideV2)
	rqAgain := f.postJSON("/api/review/queue", map[string]any{}, 200)
	if !strings.Contains(string(srvJSON(t, rqAgain)), "w-k8s-79") {
		t.Fatalf("来源再次变更后回顾项未重现: %v", rqAgain)
	}

	// 9. Markdown 导出到临时目录：核验文件产出与绝对无密钥泄露。
	exportDir := t.TempDir()
	expCount, expAssets, err := l.exportKnowledgeToMarkdown(ctx, exportDir)
	if err != nil || expCount < 4 || expAssets < 1 {
		t.Fatalf("Markdown 导出异常 count=%d assets=%d err=%v", expCount, expAssets, err)
	}
	err = filepath.WalkDir(exportDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return walkErr
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		srvMustNotContain(t, "导出文件 "+filepath.Base(path), string(raw), testAIKeyPlain, devTok, mcpPublicTok)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// 10. 四角色权限对照（无权限 401 / 受限设备 403 / Scoped MCP 越界隔离 / Web 管理员 200）。
	adminPaths := []string{
		"/api/triage/suggestions", "/api/review/queue", "/api/wiki/conflict-brief",
		"/api/pdf/pages", "/api/post/images", "/api/ai/policy",
	}
	for _, p := range adminPaths {
		if st := srvStatus(f.do("POST", p, "", strings.NewReader("{}"), "Content-Type", "application/json")); st != 401 {
			t.Fatalf("无权限访问 %s 期望 401，实得 %d", p, st)
		}
		if st := srvStatus(f.do("POST", p, devTok, strings.NewReader("{}"), "Content-Type", "application/json")); st != 403 {
			t.Fatalf("受限设备访问 %s 期望 403，实得 %d", p, st)
		}
	}
	// 无权限访问 /mcp 返回 401；Scoped MCP 仅见 col-ops-79，不可见 col-priv-79。
	if st := srvStatus(f.do("POST", "/mcp", "", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), "Content-Type", "application/json")); st != 401 {
		t.Fatalf("无权限访问 /mcp 期望 401，实得 %d", st)
	}
	mcpReq := func(tool string, args map[string]any) string {
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		resp := f.do("POST", "/mcp", mcpPublicTok, bytes.NewReader(payload), "Content-Type", "application/json")
		return srvBody(t, resp)
	}
	if !strings.Contains(mcpReq("search_knowledge", map[string]any{"query": "Kubernetes"}), guideV1) {
		t.Fatal("Scoped MCP 无法检索已授权公开合集")
	}
	if strings.Contains(mcpReq("search_knowledge", map[string]any{"query": "STEP79_PRIVATE_SECRET_999"}), privItem) {
		t.Fatal("Scoped MCP 越权泄露了私密合集条目")
	}

	// 11. 撤权零外发 + 故障注入与恢复（不泄露密钥）。
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: pdfItem, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	callsBeforeRevoke := mockCalls.Load()
	usageBeforeRevoke := v2Count(t, l, "SELECT COALESCE(SUM(calls),0) FROM ai_usage_daily")
	revResp := f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": pdfItem, "question": "再查一次"}, 403)
	if mockCalls.Load() != callsBeforeRevoke || v2Count(t, l, "SELECT COALESCE(SUM(calls),0) FROM ai_usage_daily") != usageBeforeRevoke {
		t.Fatalf("撤权后仍发生外发或记入虚假用量: resp=%v", revResp)
	}

	// 故障注入（上游 500）-> 报错脱敏且可恢复。
	failUpstream.Store(true)
	errResp := f.postJSONRaw("/api/ask", map[string]any{"mode": "article", "itemId": guideV1, "question": "故障测试"})
	errBody := srvBody(t, errResp)
	if errResp.StatusCode == 200 {
		t.Fatalf("上游 500 时不应返回 200: %s", errBody)
	}
	srvMustNotContain(t, "故障报错", errBody, testAIKeyPlain)
	failUpstream.Store(false)
	recResp := f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": guideV1, "question": "恢复测试"}, 200)
	if str(recResp["answer"]) == "" {
		t.Fatalf("上游恢复后问答未恢复: %v", recResp)
	}
}

func TestStep79LegacyDBUpgradeAndOfflineRestartPersistence(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	paths := Paths{UserData: dataDir}
	if err := os.MkdirAll(paths.DataDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// 1. 先构造 schema 40 旧库（含历史条目与旧向量）。
	lease, err := initDatabaseFile(ctx, paths.DatabasePath(), dbInitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	rawDB, err := openReadWrite(paths.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`DROP TABLE knowledge_vector_parts;
 DELETE FROM schema_migrations WHERE name='0041-knowledge-vector-parts';
 PRAGMA user_version=40;
 INSERT INTO knowledge_items(id,title,content,created_at,updated_at) VALUES('legacy-79','旧库条目','legacy untouched body',10,10);
 INSERT INTO knowledge_embeddings VALUES('legacy-79',0,'legacy','h79','legacy-model',1,X'0000803F',10);`); err != nil {
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. 首次启动服务端：自动从 40 升级到 41 并初始化第 74–78 步附加表，同时写入多类持久化状态。
	rt1, err := bootServerLibrary(ctx, dataDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rt1.Shutdown()
	l1 := rt1.Lib
	if v2Count(t, l1, "SELECT count(*) FROM knowledge_items WHERE id='legacy-79' AND content='legacy untouched body'") != 1 ||
		v2Count(t, l1, "SELECT count(*) FROM knowledge_embeddings WHERE item_id='legacy-79' AND model='legacy-model'") != 1 {
		t.Fatal("旧库 40→41 升级破坏了原有正文或向量")
	}
	v2Exec(t, l1, "INSERT INTO server_image_notes(item_id,ordinal,asset,ocr_text,correction,updated_at) VALUES('legacy-79',1,'shot.png','','离线校正保留',100)")
	v2Exec(t, l1, "INSERT INTO server_triage_dismissals(kind,item_id,target_id,item_updated_at,target_updated_at,dismissed_at) VALUES('same_url','legacy-79','other',10,20,100)")
	v2Exec(t, l1, "INSERT INTO server_review_handled(kind,target_id,version_stamp,handled_at) VALUES('source_review','legacy-79','v1',100)")
	rt1.Shutdown()

	// 3. 在同一数据目录离线重启服务端 -> 所有旧数据与新状态完好无损。
	rt2, err := bootServerLibrary(ctx, dataDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rt2.Shutdown()
	l2 := rt2.Lib
	if v2Count(t, l2, "SELECT count(*) FROM knowledge_items WHERE id='legacy-79'") != 1 ||
		v2Count(t, l2, "SELECT count(*) FROM server_image_notes WHERE item_id='legacy-79' AND correction='离线校正保留'") != 1 ||
		v2Count(t, l2, "SELECT count(*) FROM server_triage_dismissals WHERE item_id='legacy-79'") != 1 ||
		v2Count(t, l2, "SELECT count(*) FROM server_review_handled WHERE target_id='legacy-79' AND version_stamp='v1'") != 1 {
		t.Fatal("离线重启后旧数据或第 74–78 步状态丢失")
	}
}

func uploadStep79File(t *testing.T, f *serverFixture, name string, data []byte) string {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp := f.do("POST", "/api/files/upload", testAdminToken, &buf, "Content-Type", mw.FormDataContentType())
	body := srvBody(t, resp)
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		t.Fatalf("上传 PDF 失败 status=%d body=%s", resp.StatusCode, body)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(body), &out)
	return str(out["fileName"])
}

func makeStep79PNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		img.Set(0, y, color.RGBA{R: 30, G: 90, B: 180, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
