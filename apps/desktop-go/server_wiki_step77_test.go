package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestStep77WikiClaimsReviewRestoreStaleFollowupAndMixedLocalIsolation(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	// 启用本地 127.0.0.1 模拟问答服务端（走真实 aiGuardTransport，零外网调用）。
	var mu sync.Mutex
	var capturedPrompts []string
	var roundCall int
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		capturedPrompts = append(capturedPrompts, string(raw))
		roundCall++
		step := roundCall
		mu.Unlock()
		var answer string
		switch step {
		case 1:
			answer = `{"action":"search","query":"网关超时"}`
		case 2:
			answer = `{"action":"read","target":1}`
		default:
			answer = `{"action":"answer","text":"当前建议：旧结论-STALE-MARKER-77，参考网关超时配置 [1]。"}`
		}
		if strings.Contains(string(raw), `"stream":true`) || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": answer}, "finish_reason": "stop"}}})
			io.WriteString(w, "data: "+string(b)+"\n\ndata: [DONE]\n\n")
			return
		}
		respondJSON(w, 200, map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": answer}, "finish_reason": "stop"}}},
		)
	}))
	defer mockLLM.Close()
	f.postJSON("/api/rpc/settings:set", []any{map[string]any{
		"aiProvider":    "OpenAI",
		"aiApiProtocol": "openai",
		"aiApiUrl":      mockLLM.URL + "/v1",
		"aiApiKey":      testAIKeyPlain,
		"aiModel":       "mock-step77",
	}}, 200)

	// 1. 准备两篇不同日期/版本的合成指南 + 一条人工校正（user_note）
	guideOld := v2CreateItem(t, l, CreateInput{
		Title:   optStr("网关超时指南 v1.2"),
		Content: optStr("版本：v1.2\n日期：2025-06-01\n适用条件：单节点测试环境\n超时：30s\n重试次数：2\nSECRET_LOCAL_ONLY_TOKEN_77"),
	})
	guideNew := v2CreateItem(t, l, CreateInput{
		Title:   optStr("网关超时指南 v2.4"),
		Content: optStr("版本：v2.4\n日期：2026-03-15\n适用条件：集群生产环境\n超时：90s\n重试次数：5"),
	})
	if _, err := l.knowledgeUpdate(ctx, guideNew, UpdateInput{
		UserNote: optStr("适用条件：内网代理生产实测\n超时：60s"),
	}); err != nil {
		t.Fatal(err)
	}
	pageNow := nowMs() + 50
	const origBody = "网关超时默认配置汇总（详见两篇指南对照）。"
	v2Exec(t, l, `INSERT INTO wiki_pages(id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at)
 VALUES('w-timeout','网关超时配置','网关超时配置','topic','网关超时汇总',?,?,?,?)`, origBody, pageNow, pageNow, pageNow)
	for _, stmt := range wikiFtsStmts("w-timeout", "网关超时配置", "网关超时汇总", origBody) {
		v2Exec(t, l, stmt.SQL, stmt.Args...)
	}
	v2Exec(t, l, "INSERT INTO wiki_page_sources(page_id,item_id,created_at) VALUES('w-timeout',?,?),('w-timeout',?,?)",
		guideOld, pageNow, guideNew, pageNow)

	// 2. 另准备两篇仅标题或表述不同、无数值/字段冲突的指南 -> 确认不自动裁决
	wordA := v2CreateItem(t, l, CreateInput{Title: optStr("部署准备清单"), Content: optStr("安装前检查磁盘剩余空间是否充足。")})
	wordB := v2CreateItem(t, l, CreateInput{Title: optStr("上线前核对步骤"), Content: optStr("发布前确认监控面板与告警通道正常。")})
	v2Exec(t, l, `INSERT INTO wiki_pages(id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at)
 VALUES('w-wording','发布核对','发布核对','topic','表述对照','两篇不同表述',?,?,?)`, pageNow, pageNow, pageNow)
	v2Exec(t, l, "INSERT INTO wiki_page_sources(page_id,item_id,created_at) VALUES('w-wording',?,?),('w-wording',?,?)",
		wordA, pageNow, wordB, pageNow)

	wordBrief := f.postJSON("/api/wiki/conflict-brief", map[string]any{"pageId": "w-wording"}, 200)
	if len(wordBrief["claims"].([]any)) != 0 || len(wordBrief["wordingOnly"].([]any)) != 2 ||
		wordBrief["page"].(map[string]any)["autoDecided"] != false {
		t.Fatalf("标题或词句不同不应制造冲突或自动裁决: %v", wordBrief)
	}

	// 3. 查看差异：核对原句、版本/日期、适用条件与来源层级（人工校正 T1 居首 > 较新指南 > 较早指南）
	brief := f.postJSON("/api/wiki/conflict-brief", map[string]any{"pageId": "w-timeout"}, 200)
	claims := brief["claims"].([]any)
	var timeoutClaim map[string]any
	for _, raw := range claims {
		m := raw.(map[string]any)
		if m["field"] == "超时" {
			timeoutClaim = m
			break
		}
	}
	if timeoutClaim == nil || timeoutClaim["autoDecided"] != false || timeoutClaim["conflictKind"] != "numeric_or_value_conflict" {
		t.Fatalf("未检出超时数值冲突或误标自动裁决: %v", claims)
	}
	entries := timeoutClaim["entries"].([]any)
	if len(entries) != 3 {
		t.Fatalf("期望 3 条来源（人工校正 + 两篇指南），实得 %d: %v", len(entries), entries)
	}
	e0 := entries[0].(map[string]any)
	e1 := entries[1].(map[string]any)
	e2 := entries[2].(map[string]any)
	if e0["authority"] != "human_correction" || e0["sourceTier"] != "T1" || e0["quote"] != "超时：60s" || e0["condition"] != "内网代理生产实测" {
		t.Fatalf("人工校正未排第一或缺少原句/适用条件: %v", e0)
	}
	if e1["version"] != "v2.4" || e1["date"] != "2026-03-15" || e1["quote"] != "超时：90s" || e1["condition"] != "集群生产环境" {
		t.Fatalf("较新指南信息不完整: %v", e1)
	}
	if e2["version"] != "v1.2" || e2["date"] != "2025-06-01" || e2["quote"] != "超时：30s" || e2["condition"] != "单节点测试环境" {
		t.Fatalf("较早指南信息不完整: %v", e2)
	}

	// 4. 确认追加人工复核结论（带并发版本校验）
	oldUpd := v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", guideOld)
	newUpd := v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", guideNew)
	reviewedBody := origBody + "\n\n### 来源复核\n\n内网生产环境以人工校正 60s 为准（单节点 30s，集群默认 90s）。"
	updatedRaw := strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/rpc/wiki:updatePage", []any{map[string]any{
		"pageId": "w-timeout",
		"body":   reviewedBody,
		"review": map[string]any{
			"pageId":    "w-timeout",
			"updatedAt": pageNow,
			"sources": []any{
				map[string]any{"id": guideOld, "updatedAt": oldUpd},
				map[string]any{"id": guideNew, "updatedAt": newUpd},
			},
		},
	}})))
	if updatedRaw != "true" {
		t.Fatalf("人工确认追加复核失败: %s", updatedRaw)
	}
	pageAfterReview := v2Count(t, l, "SELECT updated_at FROM wiki_pages WHERE id='w-timeout'")

	// 5. 模拟产生一轮引用该 Wiki 的旧问答（并保存可读旧答案）
	oldAsk := f.postJSON("/api/ask", map[string]any{"question": "网关超时配置是多少"}, 200)
	oldAnswer := str(oldAsk["answer"])
	if !strings.Contains(oldAnswer, "旧结论-STALE-MARKER-77") {
		t.Fatalf("首轮问答结果异常: %v", oldAsk)
	}
	oldWikiCite := askHistoryCitation{
		Kind:          "wiki",
		ID:            "w-timeout",
		SourceVersion: str(pageAfterReview),
	}

	// 6. 恢复上一版修订 -> 原正文恢复，来源关系不丢失
	revsBody := srvBody(t, f.postJSONRaw("/api/rpc/wiki:listRevisions", []any{"w-timeout"}))
	var revs []map[string]any
	if err := json.Unmarshal([]byte(revsBody), &revs); err != nil || len(revs) == 0 {
		t.Fatalf("追加复核后缺少修订历史: %s %v", revsBody, err)
	}
	revID := str(revs[0]["id"])
	restoredRaw := strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/rpc/wiki:restoreRevision", []any{revID})))
	if restoredRaw != "true" {
		t.Fatalf("恢复上一版修订失败: %s", restoredRaw)
	}
	if v2Count(t, l, "SELECT count(*) FROM wiki_pages WHERE id='w-timeout' AND body=?", origBody) != 1 ||
		v2Count(t, l, "SELECT count(*) FROM wiki_page_sources WHERE page_id='w-timeout'") != 2 {
		t.Fatal("恢复后正文或来源异常")
	}

	// 7. 来源再次变更 -> 提醒复核重现，旧答案仍可读，追问自动跳过失效证据
	if _, err := l.knowledgeUpdate(ctx, guideNew, UpdateInput{
		Content: optStr("版本：v2.5\n日期：2026-04-20\n适用条件：集群生产环境\n超时：120s\n重试次数：6"),
	}); err != nil {
		t.Fatal(err)
	}
	// 确保条目更新时间严格大于页面更新时间，模拟稍后的来源编辑
	v2Exec(t, l, "UPDATE knowledge_items SET updated_at=(SELECT updated_at FROM wiki_pages WHERE id='w-timeout')+500 WHERE id=?", guideNew)

	afterChangeBrief := f.postJSON("/api/wiki/conflict-brief", map[string]any{"pageId": "w-timeout"}, 200)
	pageInfo := afterChangeBrief["page"].(map[string]any)
	if pageInfo["needsReview"] != true || !strings.Contains(strings.Join(toStringSlice(pageInfo["reviewReasons"]), ";"), "网关超时指南 v2.4") {
		t.Fatalf("来源再变更后未重新提醒复核: %v", pageInfo)
	}

	// 旧问答引用状态应为不可用/已过期，且追问携带历史时不得再把旧结论送给模型
	statusRaw := srvBody(t, f.postJSONRaw("/api/ask/source-status", []askHistoryCitation{oldWikiCite}))
	if strings.Contains(statusRaw, `"current"`) {
		t.Fatalf("来源已变更的 Wiki 引用仍被判为 current: %s", statusRaw)
	}
	mu.Lock()
	capturedPrompts = nil
	roundCall = 0
	mu.Unlock()
	followUp := f.postJSON("/api/ask", map[string]any{
		"question": "再确认一次现在的超时配置",
		"history": []any{
			map[string]any{
				"question":  "网关超时配置是多少",
				"answer":    oldAnswer,
				"citations": []any{oldWikiCite},
			},
		},
	}, 200)
	joinedWarnings := strings.Join(toStringSlice(followUp["warnings"]), ";")
	if !strings.Contains(joinedWarnings, "本次追问已跳过") || !strings.Contains(joinedWarnings, "可能过时的 Wiki 页面") {
		t.Fatalf("追问跳过失效历史或过时 Wiki 时未提示: %v", followUp)
	}
	mu.Lock()
	joinedFollowUp := strings.Join(capturedPrompts, "\n")
	mu.Unlock()
	if strings.Contains(joinedFollowUp, "旧结论-STALE-MARKER-77") {
		t.Fatal("追问仍将失效历史答案发送给了模型")
	}

	// 8. 公开 + 仅本地混合 Wiki 隔离：管理端可见警告，设备端 403，问答/Wiki 问答/MCP 零泄露正文与派生内容
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: guideOld, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	// 把页面时间拨到最新，确保即使不因过期拦截，也会因包含 local 来源被严格拦截
	v2Exec(t, l, "UPDATE wiki_pages SET updated_at=updated_at+10000 WHERE id='w-timeout'")

	mixedBrief := f.postJSON("/api/wiki/conflict-brief", map[string]any{"pageId": "w-timeout"}, 200)
	if mixedBrief["page"].(map[string]any)["mixedLocal"] != true {
		t.Fatalf("混合本地 Wiki 未标示 mixedLocal: %v", mixedBrief["page"])
	}
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "mobile-77"}, 201)
	if st := srvStatus(f.do("POST", "/api/wiki/conflict-brief", str(device["token"]), strings.NewReader(`{"pageId":"w-timeout"}`), "Content-Type", "application/json")); st != 403 {
		t.Fatalf("设备令牌访问 Wiki 冲突简报应返回 403，实得 %d", st)
	}
	for _, action := range []map[string]any{
		{"action": "catalog"},
		{"action": "search", "query": "网关超时配置"},
		{"action": "read", "id": "w-timeout"},
	} {
		wRes := f.postJSON("/api/ask/wiki", action, 200)
		raw, _ := json.Marshal(wRes)
		if strings.Contains(string(raw), "w-timeout") || strings.Contains(string(raw), "网关超时默认配置汇总") || strings.Contains(string(raw), "SECRET_LOCAL_ONLY_TOKEN_77") {
			t.Fatalf("问答 Wiki 接口泄露了混合本地页面 (%v): %s", action, string(raw))
		}
	}

	// 追问/新问模型报文也不得泄露混合 Wiki 或仅本地条目内容
	mu.Lock()
	capturedPrompts = nil
	roundCall = 0
	mu.Unlock()
	f.postJSON("/api/ask", map[string]any{"question": "网关超时配置"}, 200)
	mu.Lock()
	mixedPrompt := strings.Join(capturedPrompts, "\n")
	mu.Unlock()
	if strings.Contains(mixedPrompt, "网关超时默认配置汇总") || strings.Contains(mixedPrompt, "SECRET_LOCAL_ONLY_TOKEN_77") {
		t.Fatal("全库问答泄露了混合本地 Wiki 正文或本地来源")
	}

	// Remote HTTP MCP（即便是全库 Scope Token）也不得搜到或读到混合本地 Wiki
	f.hs.opts.MCPHandler = newRemoteMCPHandler(l, f.rt.Paths.ConfigDir(), nil)
	_, mcpToken, err := mcpTokensFor(f.rt.Paths.ConfigDir()).Create("mcp-all-77", mcpScope{Mode: "all"}, false)
	if err != nil {
		t.Fatal(err)
	}
	mcpCall := func(tool string, args map[string]any) string {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": tool, "arguments": args},
		})
		req, _ := http.NewRequest("POST", f.ts.URL+"/mcp", strings.NewReader(string(payload)))
		req.Header.Set("Authorization", "Bearer "+mcpToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("MCP %s 状态码=%d", tool, resp.StatusCode)
		}
		return srvBody(t, resp)
	}
	mcpSearch := mcpCall("search_wiki", map[string]any{"query": "网关超时配置"})
	mcpRead := mcpCall("read_wiki", map[string]any{"id": "w-timeout"})
	for label, body := range map[string]string{"search_wiki": mcpSearch, "read_wiki": mcpRead} {
		if strings.Contains(body, "w-timeout") || strings.Contains(body, "网关超时默认配置汇总") || strings.Contains(body, "SECRET_LOCAL_ONLY_TOKEN_77") {
			t.Fatalf("MCP %s 泄露了混合本地 Wiki: %s", label, body)
		}
	}
}
