package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"guizhi-mygo-shell/aiflow"
)

const backgroundPath = "/api/ai/background"

func workerSettings(url string, native bool) map[string]any {
	raw := testAISettingsPayload()
	model := raw["aiModels"].([]any)[0].(map[string]any)
	provider := raw["aiProviders"].([]any)[0].(map[string]any)
	model["apiUrl"], provider["apiUrl"] = url, url
	raw["backgroundTasksEnabled"] = true
	if native {
		model["apiProtocol"], provider["apiProtocol"] = "gemini", "gemini"
		model["model"] = googleEmbedding
		model["capabilities"] = map[string]any{"embedding": true, "chat": false}
		raw["modelRouteDefaults"] = map[string]any{"embedding": "m1"}
	}
	return raw
}
func enableWorker(t *testing.T, f *serverFixture, options aiOptions) {
	t.Helper()
	info := f.postJSON(backgroundPath, map[string]any{"action": "list"}, 200)
	g, err := f.rt.Lib.aiState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	o := f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "fake", "daily": 1000000, "monthly": 2000000, "revision": g.revision}, 200)
	options.Project = "fake"
	got := f.postJSON(backgroundPath, map[string]any{"action": "save", "options": options, "routes": info["routes"], "revision": o["revision"]}, 200)
	if got["nativeReady"] != options.Native || got["wikiReady"] != options.Wiki {
		t.Fatal("排期没有生效")
	}
	time.Sleep(3 * time.Millisecond)
}
func workerItem(t *testing.T, l *Library, title, content string) string {
	t.Helper()
	id := v2CreateItem(t, l, CreateInput{Title: optStr(title), Content: optStr(content), UserNote: optStr("private-fake-note")})
	if err := l.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "cloud"}); err != nil {
		t.Fatal(err)
	}
	return id
}
func runWorker(t *testing.T, f *serverFixture, id, want string) {
	t.Helper()
	f.postJSON(backgroundPath, map[string]any{"action": "run", "id": id}, 200)
	waitAIJobState(t, f.rt.Lib, id, want)
}

func waitAIJobState(t *testing.T, l *Library, id, want string) {
	t.Helper()
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
		j, err := l.jobs.dbGet(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j["state"] == "paused" || (j["state"] == "scheduled" && asInt(j["nextRunAt"]) > time.Now().UnixMilli()+5000) {
			if j["state"] != want {
				t.Fatalf("任务状态 %v, 期望 %s", j["state"], want)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("执行器未回报任务")
}

func TestServerAIWorkerNative(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(googleBase+"/v1beta/openai", true)}, 200)
	f.postJSON(backgroundPath, map[string]any{"action": "run", "id": semanticJobID}, 403)
	workerItem(t, l, "old-fake-item", "old-fake-item")
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	unrelated := v2CreateItem(t, l, CreateInput{Title: optStr("not-authorized"), Content: optStr("not-authorized")})
	var calls atomic.Int32
	l.aiChatHTTP = &http.Client{Transport: aiGuardTransport{l, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			if _, err := l.knowledgeUpdate(req.Context(), unrelated, UpdateInput{Title: optStr("not-authorized edited")}); err != nil {
				return nil, err
			}
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if req.Header.Get("x-goog-api-key") != testAIKeyPlain || req.URL.RawQuery != "" || req.URL.Host != "generativelanguage.googleapis.com" {
			t.Error("原生鉴权错误")
		}
		for _, s := range []string{"private-fake-note", "old-fake-item", "not-authorized", "taskType", testAIKeyPlain} {
			if strings.Contains(string(body), s) {
				t.Error("发送了禁止的内容")
			}
		}
		v := make([]float64, 768)
		v[0], v[1] = 3, 4
		response := map[string]any{"usageMetadata": map[string]int{"promptTokenCount": 100}}
		vector := map[string]any{"values": v}
		if strings.HasSuffix(req.URL.Path, ":batchEmbedContents") {
			var batch struct{ Requests []json.RawMessage }
			if json.Unmarshal(body, &batch) != nil || len(batch.Requests) < 2 {
				t.Error("没有逐块提交")
			}
			vectors := []any{}
			for _, r := range batch.Requests {
				if strings.Count(string(r), "title: fake-title | text: ") != 1 || !strings.Contains(string(r), `"outputDimensionality":768`) {
					t.Error("分块格式异常")
				}
				vectors = append(vectors, vector)
			}
			response["embeddings"] = vectors
		} else {
			if !strings.HasSuffix(req.URL.Path, ":embedContent") || !strings.Contains(string(body), "image/png") {
				t.Error("图片不是独立请求")
			}
			response["embedding"] = vector
		}
		raw, _ := json.Marshal(response)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})}}
	id := workerItem(t, l, "fake-title", strings.Repeat("abc", 315)+" local-image://missing.png local-image://valid.png")
	time.Sleep(3 * time.Millisecond)
	other := workerItem(t, l, "fake-title", strings.Repeat("xyz", 315))
	if err := os.MkdirAll(l.paths.ImagesDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), "valid.png"), []byte("\x89PNG\r\n\x1a\nsynthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	runWorker(t, f, semanticJobID, "paused")
	if calls.Load() != 3 {
		t.Fatalf("原生请求数 %d", calls.Load())
	}
	ctx := context.Background()
	rows, err := l.db.Query(ctx, "SELECT ordinal,asset,length(vector),error FROM server_ai_embedding_cache WHERE kind='image' UNION ALL SELECT ordinal,asset,length(vector),'' FROM knowledge_vector_parts WHERE kind='image' ORDER BY ordinal")
	if err != nil || len(rows.Values) != 2 || str(rows.Values[0][3]) == "" || asInt(rows.Values[1][2]) != 3072 || str(rows.Values[1][1]) != "valid.png" {
		t.Fatal("缺图逐项结果或缓存异常", err)
	}
	if err := l.aiWorker.sync(ctx); err != nil {
		t.Fatal(err)
	}
	job, err := l.jobs.dbGet(ctx, semanticJobID)
	if err != nil || job["state"] != "paused" {
		t.Fatal("同步不应自动重试失败任务")
	}
	if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), "missing.png"), []byte("\x89PNG\r\n\x1a\nsynthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	runWorker(t, f, semanticJobID, "scheduled")
	runWorker(t, f, semanticJobID, "scheduled")
	if calls.Load() != 4 {
		t.Fatal("重复提交了成功分块")
	}
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: other, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	rows, err = l.db.Query(ctx, "SELECT item_id FROM server_ai_embedding_cache UNION ALL SELECT item_id FROM knowledge_vector_parts")
	if err != nil || len(rows.Values) != 0 {
		t.Fatal("撤权未清理")
	}
	f.postJSON("/api/rpc/settings:set", []any{workerSettings("https://proxy.invalid/v1", true)}, 200)
	f.postJSON(backgroundPath, map[string]any{"action": "run", "id": semanticJobID}, 403)
}

func TestServerAIWorkerWiki(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	other := v2CreateItem(t, l, CreateInput{Title: optStr("secret-local"), Content: optStr(strings.Repeat("secret-local ", 22))})
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), "Source Alpha") || strings.Contains(string(body), "private-fake-note") || strings.Contains(string(body), "secret-local") {
			t.Error("Wiki 输入范围错误")
		}
		if _, err := l.knowledgeUpdate(r.Context(), other, UpdateInput{Title: optStr("secret-local edited")}); err != nil {
			t.Error(err)
		}
		out.Header().Set("Content-Type", "application/json")
		json.NewEncoder(out).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"pages":[{"title":"Synthetic Topic","kind":"topic","summary":"Example","body":"A synthetic contribution.","aliases":[]}]}`}}}, "usage": map[string]int{"prompt_tokens": 100, "completion_tokens": 30}})
	}))
	defer mock.Close()
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(mock.URL+"/v1", false)}, 200)
	enableWorker(t, f, aiOptions{Wiki: true, InputRate: 1, OutputRate: 2})
	workerItem(t, l, "Source Alpha", strings.Repeat("synthetic wiki material ", 12))
	runWorker(t, f, wikiJobID, "scheduled")
	rows, err := l.db.Query(context.Background(), "SELECT charged FROM server_ai_attempts WHERE status='ok'")
	if err != nil || len(rows.Values) != 1 || asInt(rows.Values[0][0]) != 160 || calls.Load() != 1 {
		t.Fatal("Wiki 编译或用量不符合预期", err, calls.Load())
	}
	rows, err = l.db.Query(context.Background(), "SELECT title FROM wiki_pages WHERE title='Synthetic Topic'")
	if err != nil || len(rows.Values) != 1 {
		t.Fatal("Wiki 未写入", err)
	}
	runWorker(t, f, wikiJobID, "scheduled")
	if calls.Load() != 1 {
		t.Fatal("重复编译")
	}
}

func TestServerAIWorkerWikiSourceEditedBeforeFinish(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	id := workerItem(t, l, "Source Alpha", strings.Repeat("synthetic wiki material ", 12))
	state, err := l.aiState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx = state.backgroundContext(ctx, nil)
	round := serverWikiRound{worker: l.aiWorker, check: func(context.Context) error { return nil }}
	preview, err := round.Preview(ctx, "mock", nil)
	if err != nil || !preview.OK || len(preview.Preview.Entries) != 1 {
		t.Fatal("预览失败", err, preview.Error)
	}
	start, err := round.Start(ctx, "mock", preview.Preview.Entries)
	if err != nil || !start.OK {
		t.Fatal("启动失败", err, start.Error)
	}
	next, err := round.Next(ctx, start.Job.ID)
	if err != nil || next.Work == nil {
		t.Fatal("未领取到分块", err, next.Error)
	}
	// 模拟模型已返回，但解析期间来源发生变化。不得写入旧分块或缓存。
	v2Exec(t, l, "UPDATE knowledge_items SET content='edited' WHERE id=?", id)
	saved, err := round.Finish(ctx, *next.Work, nil, nil)
	if err != nil || saved.OK || saved.Error != errAIRestricted.Error() ||
		v2Count(t, l, "SELECT COUNT(*) FROM wiki_block_cache") != 0 ||
		v2Count(t, l, "SELECT COUNT(*) FROM wiki_compile_blocks WHERE status='done'") != 0 {
		t.Fatal("保存前未复核当前分块来源", err, saved.Error)
	}
}

func TestServerAIWorkerQueryCache(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	var calls atomic.Int32
	l.aiChatHTTP = &http.Client{Transport: aiGuardTransport{l, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		body, err := io.ReadAll(req.Body)
		if err != nil || !strings.HasSuffix(req.URL.Path, ":embedContent") || !strings.Contains(string(body), "task: search result | query: sample") {
			t.Error("查询输入错误")
		}
		v := make([]float64, 768)
		v[0] = 3
		v[1] = 4
		raw, _ := json.Marshal(map[string]any{"embedding": googleVector{v}, "usageMetadata": map[string]int{"promptTokenCount": 5}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})}}
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(googleBase+"/v1beta", true)}, 200)
	enableWorker(t, f, aiOptions{Native: true})
	var cache aiflow.QueryVectors
	query := func(space string, allow bool) ([]float64, error) {
		return l.aiWorker.googleQuery(context.Background(), &cache, space, "sample", allow)
	}
	if _, err := query("a", false); err == nil || calls.Load() != 0 {
		t.Fatal("未授权查询外发")
	}
	for _, space := range []string{"a", "a", "b"} {
		values, err := query(space, true)
		if err != nil || len(values) != 768 || math.Abs(values[0]-0.6) > 1e-6 {
			t.Fatal("查询向量或归一化错误", err)
		}
	}
	if _, err := query("a", false); err == nil || calls.Load() != 2 {
		t.Fatal("查询授权或空间隔离异常")
	}
}

func TestServerAIWorkerLegacyLedger(t *testing.T) {
	ctx, l := context.Background(), newV2Library(t)
	v2Exec(t, l, aiAttemptsTable)
	v2Exec(t, l, "INSERT INTO server_ai_attempts(project,model,started,attempt,reserved,charged,status) VALUES('old',?,1,1,1639,1639,'pending'),('old','chat',2,1,88,12,'ok')", googleEmbedding)
	for range 2 {
		if err := l.initAIPolicy(ctx); err != nil {
			t.Fatal(err)
		}
	}
	w := &serverAIWorker{l: l}
	entries, err := w.unresolved(ctx, semanticJobID)
	if err != nil || len(entries) != 1 || entries[0].Charged != 1639 || entries[0].Project != "old" {
		t.Fatal("跨预算窗口升级后丢失待核对记录", err)
	}
	if err := w.checkRecovery(ctx, wikiJobID); err != nil || v2Count(t, l, "SELECT SUM(charged) FROM server_ai_attempts") != 1651 {
		t.Fatal("迁移改变已结算记录或阻断无关任务", err)
	}
}

func TestServerAIWorkerWikiRecovery(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		out.WriteHeader(500)
	}))
	defer mock.Close()
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(mock.URL+"/v1", false)}, 200)
	enableWorker(t, f, aiOptions{Wiki: true, InputRate: 1, OutputRate: 2})
	id := workerItem(t, l, "Source Alpha", strings.Repeat("synthetic wiki material ", 12))
	source, err := l.cloudSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// 已收到回执，但还未调用 Finish 就中断。后来的手动查询不参与后台恢复。
	err = l.runCloudTask(ctx, cloudTask{
		JobID: wikiJobID, InputHash: materialHash("synthetic block"), Source: source, Cost: aiCost{"fake", "chat", 100},
		Send: func(context.Context, aiSource) aiReceipt {
			return aiReceipt{Known: true, HTTPStatus: 200, Micros: 12, Units: 50}
		},
		Commit: func(context.Context, aiSource) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	v2Exec(t, l, "INSERT INTO server_ai_attempts(project,model,started,attempt,reserved,charged,status,job_id) VALUES('fake',?,?,1,8,8,'unknown','')", googleEmbedding, time.Now().Unix())
	v2Exec(t, l, "UPDATE background_jobs SET state='running',lease_until=1,lease_owner='old-test' WHERE id=?", wikiJobID)
	l.jobs.tick()
	waitAIJobState(t, l, wikiJobID, "paused")
	entries, err := l.aiWorker.unresolved(ctx, wikiJobID)
	if err != nil || len(entries) != 1 || entries[0].Status != "received" || entries[0].Charged != 12 || calls.Load() != 0 {
		t.Fatal("未保存的 Wiki 回执被丢弃或重发", err, calls.Load())
	}
	if err := l.aiWorker.checkRecovery(ctx, semanticJobID); err != nil {
		t.Fatal("Wiki 或手动查询误停向量任务", err)
	}
}

func TestServerAIWorkerInterruptedDispatch(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	var calls atomic.Int32
	l.aiChatHTTP = &http.Client{Transport: aiGuardTransport{l, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		vector := make([]float64, 768)
		vector[0] = 1
		raw, err := json.Marshal(map[string]any{"embedding": map[string]any{"values": vector}, "usageMetadata": map[string]int{"promptTokenCount": 100}})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})}}
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(googleBase, true)}, 200)
	enableWorker(t, f, aiOptions{Native: true})
	workerItem(t, l, "synthetic", "private-test-body")
	// 旧版账本只有预留记录，没有任务或输入标识。模拟进程中断后租约失效。
	v2Exec(t, l, "INSERT INTO server_ai_attempts(project,model,started,attempt,reserved,charged,status) VALUES('fake',?,?,1,1639,1639,'pending')", googleEmbedding, time.Now().Unix())
	v2Exec(t, l, "UPDATE background_jobs SET state='running',lease_until=1,lease_owner='old-test' WHERE id=?", semanticJobID)
	l.jobs.tick()
	waitAIJobState(t, l, semanticJobID, "paused")
	if calls.Load() != 0 {
		t.Fatal("租约过期后重复发送")
	}
	if err := l.aiWorker.sync(ctx); err != nil {
		t.Fatal(err)
	}
	run := map[string]any{"action": "run", "id": semanticJobID}
	f.postJSON(backgroundPath, run, 409)
	res := f.postJSON(backgroundPath, map[string]any{"action": "list"}, 200)
	job := res["jobs"].(map[string]any)[semanticJobID].(map[string]any)
	if job["state"] != "paused" || len(job["review"].([]any)) != 1 || str(job["reviewToken"]) == "" {
		t.Fatal("没有返回需要核对的请求")
	}
	srvMustNotContain(t, "任务状态", string(srvJSON(t, job)), "private-test-body", "private-fake-note", testAIKeyPlain)
	run["reviewToken"] = "stale"
	f.postJSON(backgroundPath, run, 409)
	if calls.Load() != 0 {
		t.Fatal("未经核对即发送")
	}
	run["reviewToken"] = job["reviewToken"]
	l.cloudSlot <- struct{}{}
	f.postJSON(backgroundPath, run, 409)
	<-l.cloudSlot
	// 新版在发送前已经预留。若此时中断，旧确认不能覆盖这笔新记录。
	task := cloudTask{JobID: semanticJobID, InputHash: materialHash("synthetic input"), Cost: aiCost{"fake", googleEmbedding, 88}}
	if _, err := l.reserveAI(ctx, task, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.postJSON(backgroundPath, run, 409)
	res = f.postJSON(backgroundPath, map[string]any{"action": "list"}, 200)
	job = res["jobs"].(map[string]any)[semanticJobID].(map[string]any)
	if len(job["review"].([]any)) != 2 || calls.Load() != 0 {
		t.Fatal("新旧两笔金额未完整展示或确认失效后仍发送")
	}
	run["reviewToken"] = job["reviewToken"]
	f.postJSON(backgroundPath, run, 200)
	waitAIJobState(t, l, semanticJobID, "scheduled")
	f.postJSON(backgroundPath, run, 409)
	if calls.Load() != 1 || v2Count(t, l, "SELECT SUM(charged) FROM server_ai_attempts WHERE status='unknown' AND reviewed=1") != 1639+88 {
		t.Fatal("核对后应仅执行一次并保留旧预留额")
	}
}

func TestServerAIWorkerShutdown(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	started := make(chan struct{})
	stopped := make(chan struct{})
	l.aiChatHTTP = &http.Client{Transport: aiGuardTransport{l, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		close(started)
		<-req.Context().Done()
		close(stopped)
		return nil, req.Context().Err()
	})}}
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(googleBase, true)}, 200)
	enableWorker(t, f, aiOptions{Native: true})
	id := workerItem(t, l, "synthetic", "test shutdown")
	run := map[string]any{"action": "run", "id": semanticJobID}
	f.postJSON(backgroundPath, run, 200)
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("没有领取任务")
	}
	f.postJSON(backgroundPath, run, 409)
	if err := l.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	f.rt.Shutdown()
	select {
	case <-stopped:
	default:
		t.Fatal("关库前未等待请求退出")
	}
	box, err := newSecretBox(testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	recovered, err := bootServerLibrary(ctx, f.dir, box)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Shutdown()
	job, err := recovered.Lib.jobs.dbGet(ctx, semanticJobID)
	if err != nil || job["state"] != "running" || asInt(job["leaseUntil"]) <= time.Now().UnixMilli() {
		t.Fatal("重启后租约丢失", err)
	}
	p, err := recovered.Lib.aiWorker.plan(ctx)
	if err != nil || !p.enabled(semanticJobID) {
		t.Fatal("后台配置未持久化", err)
	}
	l = recovered.Lib
	if v2Count(t, l, "SELECT COUNT(*) FROM server_ai_attempts WHERE job_id=? AND length(input_hash)=64 AND status='unknown' AND charged=reserved AND charged>0", semanticJobID) != 1 {
		t.Fatal("重启后缺少未确认用量或预留金额")
	}
	var calls atomic.Int32
	l.aiChatHTTP = &http.Client{Transport: aiGuardTransport{l, roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, context.Canceled
	})}}
	v2Exec(t, l, "UPDATE background_jobs SET lease_until=1 WHERE id=?", semanticJobID)
	l.jobs.tick()
	waitAIJobState(t, l, semanticJobID, "paused")
	if calls.Load() != 0 {
		t.Fatal("重启后重复发送")
	}
}

func TestServerAIWorkerBoundaries(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	for _, method := range []string{"syncRenderer", "complete", "fail", "renew", "pause", "resume"} {
		code := srvStatus(f.postJSONRaw("/api/rpc/backgroundJob:"+method, []any{semanticJobID}))
		if code != 403 && code != 404 {
			t.Errorf("任务控制 %s 状态 %d", method, code)
		}
	}
	if googleEmbeddingRoute(aiflow.AIConfig{APIProtocol: "openai", APIURL: googleBase, Model: googleEmbedding, APIKey: "synthetic"}) {
		t.Fatal("兼容协议被替换")
	}
	parts := documentParts(aiSource{Title: "t", Content: "c", Transcript: "speech", Note: "private"}, true)
	if len(parts) != 3 || parts[2].kind != "note" || strings.Contains(parts[0].text, "private") || parts[1].kind != "transcript" || !strings.Contains(parts[1].text, "speech") {
		t.Fatal("批注未单独分块")
	}
	for _, bad := range []float64{0, math.Inf(1), math.NaN()} {
		values := make([]float64, 768)
		values[0] = bad
		if _, err := normalizedVectors([]googleVector{{values}}, 1); err == nil {
			t.Fatal("接受了无效向量")
		}
	}
	if _, err := normalizedVectors([]googleVector{{[]float64{1}}}, 1); err == nil {
		t.Fatal("维度错误")
	}
	if _, err := normalizedVectors(nil, 1); err == nil {
		t.Fatal("数量错误")
	}
}
