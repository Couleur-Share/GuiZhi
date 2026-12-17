package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const hybridPath = "/api/ai/search"
const indexPath = "/api/ai/index"

func vectorFixture(t *testing.T) (*serverFixture, *atomic.Int32) {
	t.Helper()
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	var calls atomic.Int32
	l.aiChatHTTP = &http.Client{Transport: aiGuardTransport{l, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(raw), "forbidden") {
			t.Error("越权外发")
		}
		if strings.Contains(string(raw), "badquery") {
			return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("not-authorized"))}, nil
		}
		vector := func(body string) googleVector {
			v := make([]float64, 768)
			if strings.Contains(body, "inlineData") || strings.Contains(body, "task: search result") {
				v[0] = 1
			} else {
				v[1] = 1
			}
			return googleVector{v}
		}
		reply := map[string]any{"usageMetadata": map[string]any{"promptTokenCount": 10}}
		if strings.HasSuffix(req.URL.Path, ":batchEmbedContents") {
			var batch struct{ Requests []json.RawMessage }
			if err := json.Unmarshal(raw, &batch); err != nil {
				return nil, err
			}
			var vectors []googleVector
			for _, r := range batch.Requests {
				vectors = append(vectors, vector(string(r)))
			}
			reply["embeddings"] = vectors
		} else {
			reply["embedding"] = vector(string(raw))
		}
		data, err := json.Marshal(reply)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(data)))}, nil
	})}}
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(googleBase, true)}, 200)
	v2Exec(t, l, "INSERT INTO collections (id,name,sort_order,created_at,updated_at) VALUES ('c1','Visible',1,1,1),('c2','Hidden',2,1,1)")
	for _, id := range []string{"c1", "c2"} {
		if err := l.saveRule(context.Background(), policyRequest{Kind: "collection", ID: id, Mode: "cloud"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(l.paths.ImagesDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), "card.png"), []byte("\x89PNG\r\n\x1a\nfake"), 0600); err != nil {
		t.Fatal(err)
	}
	return f, &calls
}
func TestServerVectorMigrationKeepsLegacy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fixture.db")
	init := func() {
		lease, err := initDatabaseFile(ctx, path, dbInitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		lease.release()
	}
	init()
	db, err := openReadWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DROP TABLE knowledge_vector_parts;
 DELETE FROM schema_migrations WHERE name='0041-knowledge-vector-parts';
 PRAGMA user_version=40;
 INSERT INTO knowledge_items(id,title,content,created_at,updated_at) VALUES('sample','original','untouched',1,1);
 INSERT INTO knowledge_embeddings VALUES('sample',0,'original','legacyhash','legacy',1,X'0000803F',1);`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	init()
	init()
	db, err = openReadWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	err = db.QueryRow(`SELECT count(*) FROM knowledge_items i JOIN knowledge_embeddings e ON e.item_id=i.id WHERE i.content='untouched' AND e.model='legacy' AND hex(e.vector)='0000803F' AND (SELECT count(*) FROM knowledge_vector_parts)=0 AND (SELECT count(*) FROM schema_migrations WHERE name='0041-knowledge-vector-parts')=1`).Scan(&n)
	if err != nil || n != 1 {
		t.Fatal("迁移改动了旧索引或正文", err)
	}
}

func TestServerVectorImageChange(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	workerItem(t, l, "panel", "local-image://card.png")
	runWorker(t, f, semanticJobID, "scheduled")
	before := calls.Load()
	if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), "card.png"), []byte("\x89PNG\r\n\x1a\nreplacement"), 0600); err != nil {
		t.Fatal(err)
	}
	runWorker(t, f, semanticJobID, "scheduled")
	runWorker(t, f, semanticJobID, "scheduled")
	if calls.Load() != before+1 {
		t.Fatal("替换原图后应只重新计算该图一次")
	}
}

func TestServerHybridRevocation(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	v2CreateItem(t, l, CreateInput{Title: optStr("panel"), Content: optStr("local-image://card.png"), CollectionID: optStr("c1")})
	runWorker(t, f, semanticJobID, "scheduled")
	store := mcpTokensFor(l.configDir)
	rec, _, err := store.Create("scope", scopeSelected(false, "c1"), false)
	if err != nil {
		t.Fatal(err)
	}
	allow := true
	rec, err = store.Update(rec.ID, nil, nil, &allow)
	if err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	transport := l.aiChatHTTP.Transport
	l.aiChatHTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if ok, err := store.Revoke(rec.ID); !ok || err != nil {
			t.Error("撤销失败", err)
		}
		return transport.RoundTrip(req)
	})
	result, err := l.aiWorker.preview(context.Background(), ListQuery{Search: "panel", excludeLocal: true}, 10, rec)
	if err == nil || result.Total != 0 || len(result.Entries) != 0 {
		t.Fatal("撤权后仍返回命中")
	}
	if calls.Load() != before || v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE job_id='' AND charged>0") != 0 {
		t.Fatal("传输前已撤销的令牌仍外发了查询词或产生费用")
	}
}

func TestServerHybridAsk(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	var promptSeen atomic.Bool
	var qaCalls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		qaCalls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(raw), "synthetic evidence") {
			promptSeen.Store(true)
		}
		if strings.Contains(string(raw), "private-fake-note") {
			t.Error("批注不应送往问答模型")
		}
		out.Header().Set("Content-Type", "application/json")
		json.NewEncoder(out).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "根据资料 [1]，这是测试界面。"}}}, "usage": map[string]any{"prompt_tokens": 42, "completion_tokens": 11}})
	}))
	defer mock.Close()
	for _, ch := range []string{chAIHTTPRequest, chAIHTTPStream} {
		handler := f.rt.Bridge.handlers[ch]
		f.rt.Bridge.handlers[ch] = func(ctx context.Context, args []json.RawMessage) (any, error) {
			if !strings.HasPrefix(decodeAIRequest(args).URL, mock.URL+"/") {
				return nil, errAIRestricted
			}
			return handler(ctx, args)
		}
	}
	raw := workerSettings(googleBase, true)
	raw["aiProviders"] = append(raw["aiProviders"].([]any), map[string]any{"id": "p2", "provider": "OpenAI", "apiProtocol": "openai", "apiUrl": mock.URL + "/v1", "apiKey": "fake-qa-key"})
	raw["aiModels"] = append(raw["aiModels"].([]any), map[string]any{"id": "qa", "providerId": "p2", "provider": "OpenAI", "apiProtocol": "openai", "apiUrl": mock.URL + "/v1", "apiKey": "fake-qa-key", "model": "synthetic-qa", "capabilities": map[string]any{"chat": true}})
	raw["modelRouteDefaults"].(map[string]any)["mainText"] = "qa"
	f.postJSON("/api/rpc/settings:set", []any{raw}, 200)
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	id := workerItem(t, l, "panel", "synthetic evidence local-image://card.png")
	runWorker(t, f, semanticJobID, "scheduled")
	before := calls.Load()
	result := f.postJSON("/api/ask", map[string]any{"mode": "knowledge", "hybridPreview": true, "question": "blue"}, 200)
	citations, _ := result["citations"].([]any)
	if len(citations) != 1 || citations[0].(map[string]any)["id"] != id || !promptSeen.Load() || calls.Load() != before+1 || qaCalls.Load() < 1 {
		t.Fatalf("问答未读到向量命中的条目或调用次数异常 embed=%d qa=%d", calls.Load()-before, qaCalls.Load())
	}
	// 核对混合问答的预算账本与独立用量分工：查询向量进 server_ai_attempts，回答模型仅记 ai_usage_daily。
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE job_id='' AND model=? AND status='ok' AND charged>0", googleEmbedding) != 1 {
		t.Fatal("混合问答应记录 1 条查询向量预算流水")
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE model='synthetic-qa'") != 0 {
		t.Fatal("未配置费率的问答模型不应伪造预算流水")
	}
	if got := v2Count(t, l, "SELECT COALESCE(SUM(calls),0) FROM ai_usage_daily WHERE scenario='qa' AND model='synthetic-qa' AND failed_calls=0"); got != int64(qaCalls.Load()) {
		t.Fatalf("回答生成独立用量与实际调用次数不符: usage=%d qa=%d", got, qaCalls.Load())
	}
}

func TestServerHybridScopeAndImages(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	add := func(col, title string) string {
		return v2CreateItem(t, l, CreateInput{Title: optStr(title), CollectionID: optStr(col), Content: optStr("local-image://card.png"), Transcript: optStr("voice")})
	}
	id := add("c1", "panel")
	add("c2", "restricted")
	runWorker(t, f, semanticJobID, "scheduled")
	before := calls.Load()
	query := func(q string, allow bool, status int) map[string]any {
		return f.postJSON(hybridPath, map[string]any{"query": map[string]any{"search": q, "collectionId": "c1"}, "allowCloud": allow}, status)
	}
	query("forbidden", false, 403)
	if m := query("", true, 200); m["total"] != float64(0) || calls.Load() != before {
		t.Fatal("空查询或拒绝外发仍计费")
	}
	m := query("blue", true, 200)
	if m["mode"] != "hybrid" || m["total"] != float64(1) {
		t.Fatalf("候选数量错误 %v", m)
	}
	e := m["entries"].([]any)[0].(map[string]any)
	if e["id"] != id || e["matchKind"] != "image" || e["asset"] != "card.png" || e["partNumber"] != float64(1) {
		t.Fatal("原图定位错误")
	}
	if fallback := query("badquery panel", true, 200); fallback["mode"] != "text" || fallback["notice"] == "" {
		t.Fatal("未标识降级")
	}
	env := remoteMCPEnv{t: t, lib: l, h: newRemoteMCPHandler(l, l.configDir, nil), tokens: mcpTokensFor(l.configDir)}
	tok := env.token(scopeSelected(false, "c1"), true)
	rec, ok := env.tokens.Resolve(tok)
	if !ok {
		t.Fatal("测试授权不存在")
	}
	before = calls.Load()
	search := func(args map[string]any) map[string]any { return env.call(tok, "search_knowledge", args) }
	blocked := search(map[string]any{"query": "forbidden", "mode": "hybrid"})
	if calls.Load() != before || len(entryIDs(t, blocked)) != 0 || !strings.Contains(resultText(blocked), "本次只搜索了文字") {
		t.Fatal("写权限不能授权外发")
	}
	f.postJSON("/api/rpc/mcp:updateTokenScope", []any{map[string]any{"id": rec.ID, "allowCloudQuery": true}}, 200)
	for _, filter := range []map[string]any{{"tag": "absent"}, {"collection": "c2"}, {"uncategorizedOnly": true}, {"sourceTier": "external"}, {"staleOnly": true}, {"platform": "youtube"}} {
		filter["mode"] = "hybrid"
		filter["query"] = "forbidden"
		if result := search(filter); len(entryIDs(t, result)) != 0 || calls.Load() != before {
			t.Fatal("过滤失效")
		}
	}
	result := search(map[string]any{"mode": "hybrid", "query": "blue"})
	ids := entryIDs(t, result)
	if len(ids) != 1 || ids[0] != id || strings.Contains(resultText(result), "restricted") || !strings.Contains(resultText(result), "partNumber") {
		t.Fatal("MCP 命中不一致")
	}
	if err := os.Remove(filepath.Join(l.paths.ImagesDir(), "card.png")); err != nil {
		t.Fatal(err)
	}
	if got := query("blue", true, 200); got["total"] != float64(0) || got["notice"] == nil {
		t.Fatal("失效图片仍在候选中")
	}
}
func TestServerVectorSelectionAndIncremental(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	id := v2CreateItem(t, l, CreateInput{CollectionID: optStr("c1"), Title: optStr("legacy"), Content: optStr("example"), Transcript: optStr("unchanged")})
	enableWorker(t, f, aiOptions{Native: true})
	preview := f.postJSON(indexPath, map[string]any{"action": "preview", "collection": "c1"}, 200)
	if preview["items"] != float64(1) || preview["texts"] != float64(2) || calls.Load() != 0 {
		t.Fatal("预览错误")
	}
	queue := map[string]any{"action": "queue", "collection": "c1", "stamp": preview["stamp"]}
	v2Exec(t, l, "UPDATE knowledge_items SET content='new text' WHERE id=?", id)
	f.postJSON(indexPath, queue, 409)
	queue["stamp"] = f.postJSON(indexPath, map[string]any{"action": "preview", "collection": "c1"}, 200)["stamp"]
	f.postJSON(indexPath, queue, 200)
	f.postJSON(indexPath, queue, 409)
	runWorker(t, f, semanticJobID, "scheduled")
	if calls.Load() != 1 || v2Count(t, l, "SELECT COUNT(*) FROM knowledge_vector_parts") != 2 {
		t.Fatal("历史条目建库失败")
	}
	v2Exec(t, l, "UPDATE knowledge_items SET content='changed again' WHERE id=?", id)
	runWorker(t, f, semanticJobID, "scheduled")
	if calls.Load() != 1 {
		t.Fatal("授权不应延伸到变更后的历史内容")
	}
	queue["stamp"] = f.postJSON(indexPath, map[string]any{"action": "preview", "collection": "c1"}, 200)["stamp"]
	f.postJSON(indexPath, queue, 200)
	runWorker(t, f, semanticJobID, "scheduled")
	if calls.Load() != 2 || v2Count(t, l, "SELECT COUNT(*) FROM knowledge_vector_parts WHERE kind='transcript'") != 1 {
		t.Fatal("变化项未增量处理")
	}
	if err := l.saveRule(context.Background(), policyRequest{Kind: "collection", ID: "c1", Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	if v2Count(t, l, "SELECT COUNT(*) FROM knowledge_vector_parts") != 0 {
		t.Fatal("撤销未清理")
	}
}
