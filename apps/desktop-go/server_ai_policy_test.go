package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const aiPolicyPath = "/api/ai/policy"

func TestAIPolicyMCP(t *testing.T) {
	e := newRemoteMCPEnv(t)
	ctx := context.Background()
	l := e.lib
	l.headlessServer = true
	if err := l.initAIPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	e.seed()
	tok := e.token(scopeAll, true)
	set := func(kind, id, mode string) {
		t.Helper()
		if err := l.saveRule(ctx, policyRequest{Kind: kind, ID: e.ids[id], Mode: mode}); err != nil {
			t.Fatal(err)
		}
	}
	set("item", "privNote", "cloud")
	set("collection", "priv", "local")
	if _, err := l.cloudSource(ctx, e.ids["privNote"]); !errors.Is(err, errAIRestricted) {
		t.Fatal(err)
	}
	if len(entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "topsecretalpha"}))) != 0 {
		t.Fatal("私密命中")
	}
	if len(entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "publicalpha"}))) != 2 {
		t.Fatal("公开命中缺失")
	}
	if !isErrorResult(e.call(tok, "read_item", map[string]any{"id": e.ids["privNote"]})) {
		t.Fatal("读到私密条目")
	}
	if !isErrorResult(e.call(tok, "read_wiki", map[string]any{"id": e.ids["wMixed"]})) {
		t.Fatal("读到混合 Wiki")
	}
	if len(pageIDs(t, e.call(tok, "search_wiki", map[string]any{"query": "mixedalpha"}))) != 0 {
		t.Fatal("混合 Wiki 泄露")
	}
	if isErrorResult(e.call(tok, "read_wiki", map[string]any{"id": e.ids["wPub"]})) {
		t.Fatal("公开 Wiki 被阻止")
	}
	taxonomy := e.call(tok, "list_taxonomy", map[string]any{})
	if isErrorResult(taxonomy) {
		t.Fatal(resultText(taxonomy))
	}
	srvMustNotContain(t, "分类", resultText(taxonomy), "privonly", "私密合集")
	preview, err := l.previewRule(ctx, policyRequest{Kind: "item", ID: e.ids["privNote"]}, 0)
	if err != nil || preview["blocked"] != int64(1) || len(preview["tokens"].([]string)) != 1 {
		t.Fatalf("预览 %v %v", preview, err)
	}
	local, err := l.knowledgeList(ctx, ListQuery{})
	if err != nil || asInt(local.(map[string]any)["total"]) != 4 {
		t.Fatalf("本地可见性 %v", err)
	}
	v2Exec(t, l, "INSERT INTO knowledge_embeddings VALUES(?,0,'text','hash','demo',1,?,1)", e.ids["pubNote"], []byte{0, 0, 0, 0})
	v2Exec(t, l, "UPDATE knowledge_items SET collection_id=? WHERE id=?", e.ids["priv"], e.ids["pubNote"])
	rows, err := l.db.Query(ctx, "SELECT * FROM knowledge_embeddings")
	if err != nil || len(rows.Values) != 0 {
		t.Fatal("移动未清理向量", err)
	}
	if _, err := l.collectionDelete(ctx, e.ids["priv"]); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.aiItemAllowed(ctx, e.ids["privNote"]); ok || err != nil {
		t.Fatal("删除合集不应解除隐私限制", err)
	}
	v2Exec(t, l, "DELETE FROM knowledge_items WHERE id=?", e.ids["privNote"])
	if !isErrorResult(e.call(tok, "read_wiki", map[string]any{"id": e.ids["wPriv"]})) {
		t.Fatal("已删除的来源仍可读")
	}
	if !isErrorResult(e.call(tok, "read_wiki", map[string]any{"id": e.ids["wMixed"]})) {
		t.Fatal("删除来源后泄露旧页面")
	}
}

func TestAIPolicyOutbound(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx := context.Background()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), "sensitive-fixture") {
			t.Error("禁止内容外发")
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK [1]\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	setup := testAISettingsPayload()
	setup["aiModels"].([]any)[0].(map[string]any)["apiUrl"] = upstream.URL + "/v1"
	f.postJSON("/api/rpc/settings:set", []any{setup}, 200)
	priv := v2CreateItem(t, l, CreateInput{Title: optStr("private"), Content: optStr("sensitive-fixture")})
	pub := v2CreateItem(t, l, CreateInput{Title: optStr("public"), Content: optStr("public test article fixture")})
	if _, err := l.cloudSource(ctx, pub); !errors.Is(err, errAIRestricted) {
		t.Fatal("旧资料不应自动获准")
	}
	old, err := l.aiContext(ctx, priv, true)
	if err != nil {
		t.Fatal(err)
	}
	token := f.postJSON("/api/auth/tokens", map[string]string{"name": "device"}, 201)["token"].(string)
	if srvStatus(f.do("POST", aiPolicyPath, token, strings.NewReader("{}"))) != 403 {
		t.Fatal("设备权限")
	}
	in := map[string]any{"action": "preview", "kind": "item", "id": priv, "mode": "local"}
	preview := f.postJSON(aiPolicyPath, in, 200)
	in["revision"] = preview["revision"]
	in["action"] = "save"
	f.postJSON(aiPolicyPath, in, 200)
	f.postJSON(aiPolicyPath, in, 409)
	f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": priv, "question": "test"}, 403)
	f.postJSON("/api/ask", map[string]any{"question": "test", "history": []any{map[string]string{"answer": "sensitive-fixture"}}}, 403)
	f.postJSON("/api/rpc/ai:httpRequest", []any{map[string]string{"credentialRef": "guizhi-ref:m:m1", "method": "POST", "url": upstream.URL + "/v1/chat/completions", "body": "sensitive-fixture"}}, 403)
	for _, c := range []context.Context{old, ctx} {
		req, _ := http.NewRequestWithContext(c, "POST", upstream.URL, strings.NewReader("sensitive-fixture"))
		if _, err := l.chatHTTP().Do(req); !errors.Is(err, errAIRestricted) {
			t.Fatal(err)
		}
	}
	guarded, err := l.aiContext(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := (serverHybridSource{b: f.rt.Bridge}).SearchRecall(guarded, "fixture", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != pub {
		t.Fatalf("问答候选应仅含公开资料 %d %v", len(hits), err)
	}
	if calls.Load() != 0 {
		t.Fatal("不应发请求")
	}
	f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": pub, "question": "test"}, 200)
	if calls.Load() != 1 {
		t.Fatal("公开资料问答失败")
	}
}

func TestAIPolicyLocalTranscription(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx := context.Background()
	id := v2CreateItem(t, l, CreateInput{Title: optStr("private audio")})
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	ctx, err := l.aiContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	sample := filepath.Join(t.TempDir(), "sample.wav")
	if err := os.WriteFile(sample, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	mock := newMockASR(t)
	cfg := transcriptionModelConfig{APIURL: mock.URL + "/v1", APIKey: "fake", Model: "mock"}
	if _, err := l.requestTranscription(ctx, sample, cfg, false); err == nil || mock.calls.Load() != 0 {
		t.Fatal("未登记处理器收到请求")
	}
	l.localASRURL = cfg.APIURL
	if _, err := l.requestTranscription(ctx, sample, cfg, false); err != nil || mock.calls.Load() != 1 {
		t.Fatal("已登记转写失败", err)
	}
}

func TestAIBudget(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx := context.Background()
	cost := cloudTask{Cost: aiCost{"example", "test-model", 10}}
	now := time.Date(2026, 11, 29, 4, 0, 0, 0, time.UTC)
	if _, err := l.reserveAI(ctx, cost, 1, now); !errors.Is(err, errAIBudget) {
		t.Fatal(err)
	}
	f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "example", "daily": 10, "monthly": 20, "revision": 0}, 200)
	ch := make(chan error, 2)
	for range 2 {
		go func() { _, err := l.reserveAI(ctx, cost, 1, now); ch <- err }()
	}
	a, b := <-ch, <-ch
	if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), errAIBudget) {
		t.Fatal(a, b)
	}
	f.postJSON("/api/rpc/ai:usageClear", []any{}, 200)
	if _, err := l.reserveAI(ctx, cost, 1, now); !errors.Is(err, errAIBudget) {
		t.Fatal(err)
	}
	if _, err := l.reserveAI(ctx, cost, 1, now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.reserveAI(ctx, cost, 1, now.AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.reserveAI(ctx, cost, 1, now.AddDate(0, 0, 3)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.reserveAI(ctx, cost, 1, now.AddDate(0, 0, 4)); !errors.Is(err, errAIBudget) {
		t.Fatal(err)
	}
}

func TestCloudTaskSourceChanges(t *testing.T) {
	for _, change := range []string{"other", "source", "move", "delete", "revoke", "regrant", "budget", "model"} {
		t.Run(change, func(t *testing.T) {
			f := newServerFixture(t, testMasterKey, "", nil)
			ctx, l := context.Background(), f.rt.Lib
			id := workerItem(t, l, "A", "synthetic input")
			other := v2CreateItem(t, l, CreateInput{Title: optStr("B")})
			f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "fake", "daily": 200, "monthly": 200, "revision": 1}, 200)
			src, err := l.cloudSource(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			mixed, err := l.aiContext(ctx, "", true)
			if err != nil {
				t.Fatal(err)
			}
			commits := 0
			err = l.runCloudTask(ctx, cloudTask{Source: src, JobID: semanticJobID, Cost: aiCost{"fake", "mock", 20},
				Send: func(guard context.Context, _ aiSource) aiReceipt {
					switch change {
					case "other":
						if _, err := l.knowledgeUpdate(ctx, other, UpdateInput{Title: optStr("B edited")}); err != nil {
							t.Fatal(err)
						}
					case "source":
						// 同一毫秒内写入也要核对正文摘要。
						v2Exec(t, l, "UPDATE knowledge_items SET content='edited' WHERE id=?", id)
					case "move":
						v2Exec(t, l, "INSERT INTO collections(id,name,sort_order,created_at,updated_at) VALUES('c1','synthetic',1,1,1)")
						v2Exec(t, l, "UPDATE knowledge_items SET collection_id='c1' WHERE id=?", id)
					case "delete":
						v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=1 WHERE id=?", id)
					case "revoke", "regrant":
						if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
							t.Fatal(err)
						}
						if change == "regrant" {
							if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "cloud"}); err != nil {
								t.Fatal(err)
							}
						}
					case "budget":
						f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "fake", "daily": 0, "monthly": 0, "revision": 2}, 200)
					case "model":
						f.postJSON("/api/rpc/settings:set", []any{workerSettings(googleBase, true)}, 200)
					}
					if err := l.verifyAIContext(guard); (change == "other" && err != nil) || (change != "other" && !errors.Is(err, errAIRestricted)) {
						t.Errorf("传输层复核不符合预期: %v", err)
					}
					return aiReceipt{Known: true, HTTPStatus: 200, Micros: 10, Units: 50}
				},
				Commit: func(context.Context, aiSource) error { commits++; return nil },
			})
			if err := l.verifyAIContext(mixed); !errors.Is(err, errAIRestricted) {
				t.Fatal("混合来源仍须按全库版本校验", err)
			}
			status := "cancelled"
			if change == "other" {
				status = "ok"
				if err != nil || commits != 1 {
					t.Fatal("无关编辑导致有效结果丢失", commits, err)
				}
			} else if !errors.Is(err, errAIRestricted) || commits != 0 {
				t.Fatal("失效结果被提交", commits, err)
			}
			if v2Count(t, l, "SELECT COUNT(*) FROM server_ai_attempts WHERE status=? AND charged=10", status) != 1 {
				t.Fatal("没有按已知用量结算")
			}
		})
	}
}

func TestCloudTaskRetryRevocation(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := v2CreateItem(t, l, CreateInput{Title: optStr("retry")})
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "cloud"}); err != nil {
		t.Fatal(err)
	}
	f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "example", "daily": 10, "monthly": 10, "revision": 1}, 200)
	src, err := l.cloudSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	task := cloudTask{Source: src, Cost: aiCost{"example", "mock", 10}}
	calls := 0
	task.Send = func(context.Context, aiSource) aiReceipt {
		calls++
		return aiReceipt{Known: true, HTTPStatus: 429, RetryAfter: "0"}
	}
	if l.runCloudTask(ctx, task) == nil || calls != 3 {
		t.Fatal("重试上限", calls)
	}
	task.Send = func(context.Context, aiSource) aiReceipt { calls++; return aiReceipt{Known: true, HTTPStatus: 403} }
	if l.runCloudTask(ctx, task) == nil || calls != 4 {
		t.Fatal("拒绝后重试")
	}
	task.Send = func(context.Context, aiSource) aiReceipt {
		calls++
		if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
			t.Fatal(err)
		}
		return aiReceipt{Known: true, HTTPStatus: 429, RetryAfter: "3600"}
	}
	if err := l.runCloudTask(ctx, task); !errors.Is(err, errAIRestricted) || calls != 5 {
		t.Fatal("撤销后未停止等待", err)
	}
}

func TestCloudTask(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx := context.Background()
	id := v2CreateItem(t, l, CreateInput{Title: optStr("synthetic-only"), Content: optStr("never-log-fixture")})
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "cloud"}); err != nil {
		t.Fatal(err)
	}
	src, err := l.cloudSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "example", "daily": 100, "monthly": 200, "revision": 1}, 200)
	count, commits := 0, 0
	task := cloudTask{Source: src, Cost: aiCost{"example", "mock", 20}, Send: func(context.Context, aiSource) aiReceipt {
		count++
		if count < 3 {
			return aiReceipt{Known: true, HTTPStatus: 429, RetryAfter: "0"}
		}
		return aiReceipt{Known: true, HTTPStatus: 200, Micros: 2, Units: 4}
	}, Commit: func(context.Context, aiSource) error { commits++; return nil }}
	if err := l.runCloudTask(ctx, task); err != nil || count != 3 || commits != 1 {
		t.Fatal(count, commits, err)
	}
	task.Send = func(context.Context, aiSource) aiReceipt { count++; return aiReceipt{} }
	if err := l.runCloudTask(ctx, task); err == nil || count != 4 {
		t.Fatal("未知用量不应重试")
	}
	res := f.postJSON(aiPolicyPath, map[string]any{"action": "list"}, 200)
	if res["budgets"].([]any)[0].(map[string]any)["today"] != float64(22) {
		t.Fatal("结算或待核对预留错误")
	}
	srvMustNotContain(t, "账本", string(srvJSON(t, res["attempts"])), "never-log-fixture", "synthetic-only", id)
	task.Send = func(context.Context, aiSource) aiReceipt {
		count++
		v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=2 WHERE id=?", id)
		return aiReceipt{Known: true, HTTPStatus: 200, Micros: 5}
	}
	if err := l.runCloudTask(ctx, task); !errors.Is(err, errAIRestricted) || commits != 1 {
		t.Fatal(err)
	}
	if err := l.runCloudTask(ctx, task); !errors.Is(err, errAIRestricted) || count != 5 {
		t.Fatal("删除后仍派发")
	}
	res = f.postJSON(aiPolicyPath, map[string]any{"action": "list"}, 200)
	last := res["attempts"].([]any)[0].(map[string]any)
	if last["status"] != "cancelled" || last["charged"] != float64(5) {
		t.Fatal("删除中仍须结算实际成本")
	}
}
