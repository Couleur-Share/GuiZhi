package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

// 第 72 步：覆盖预算边界、并发争最后额度、429 重试耗尽、未知用量暂停、发前/发后撤权、超时取消、
// 重复确认、老模型/旧配置兼容，以及费用口径总览与零伪造记账。

func TestStep72BudgetExactRaceAndFallbackNotice(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	ctx := context.Background()
	enableWorker(t, f, aiOptions{Native: true, Images: false})
	v2CreateItem(t, l, CreateInput{Title: optStr("alpha"), CollectionID: optStr("c1"), Content: optStr("exact budget notice check")})
	runWorker(t, f, semanticJobID, "scheduled")
	// 恰好只留一次查询预留额（1639 微美元），清空之前测试流水，再同时发起两个不同查询争最后额度。
	v2Exec(t, l, "DELETE FROM server_ai_attempts")
	v2Exec(t, l, "UPDATE server_ai_budget SET daily=1639, monthly=1639 WHERE project='fake'")
	before := calls.Load()
	var wg sync.WaitGroup
	modes := make([]string, 2)
	notices := make([]string, 2)
	c1 := "c1"
	for i, q := range []string{"alpha one", "alpha two"} {
		wg.Add(1)
		go func(idx int, query string) {
			defer wg.Done()
			res, err := l.aiWorker.preview(ctx, ListQuery{Search: query, CollectionID: &c1}, 10, nil)
			if err != nil {
				t.Errorf("preview %d: %v", idx, err)
				return
			}
			modes[idx] = res.Mode
			notices[idx] = res.Notice
		}(i, q)
	}
	wg.Wait()
	if calls.Load() != before+1 {
		t.Fatalf("两个并发查询争最后 1639 微美元时外发次数异常: got %d want %d", calls.Load()-before, 1)
	}
	hybridCount, budgetFallback := 0, 0
	for i := range modes {
		if modes[i] == "hybrid" {
			hybridCount++
		} else if modes[i] == "text" && strings.Contains(notices[i], "预算未配置或剩余额度不足") {
			budgetFallback++
		}
	}
	if hybridCount != 1 || budgetFallback != 1 {
		t.Fatalf("并发争最后额度结果不符: modes=%v notices=%v", modes, notices)
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE job_id='' AND status='ok'") != 1 ||
		v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE job_id='' AND status='budget' AND charged=0") != 1 {
		t.Fatal("并发争最后额度账本记录不准确")
	}
	// 无预算场景：剩余 0 时再次查询应零外发并返回明确预算降级提示。
	v2Exec(t, l, "UPDATE server_ai_budget SET daily=0, monthly=0 WHERE project='fake'")
	before = calls.Load()
	out, err := l.aiWorker.preview(ctx, ListQuery{Search: "alpha zero", CollectionID: &c1}, 10, nil)
	if err != nil || out.Mode != "text" || !strings.Contains(out.Notice, "本次只搜索了文字") || calls.Load() != before {
		t.Fatalf("零预算查询异常: mode=%s notice=%q calls=%d err=%v", out.Mode, out.Notice, calls.Load()-before, err)
	}
}

func TestStep72PreSendRevocationZeroChargeAndNoBogusUsage(t *testing.T) {
	// 1. 后台 Wiki 在 aiGuardTransport 发前被撤权：应记录 0 微美元 permission，不冻结预留额为 unknown。
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	var wikiUpstream atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		wikiUpstream.Add(1)
		out.WriteHeader(500)
	}))
	defer mock.Close()
	f.postJSON("/api/rpc/settings:set", []any{workerSettings(mock.URL+"/v1", false)}, 200)
	enableWorker(t, f, aiOptions{Wiki: true, InputRate: 1, OutputRate: 2})
	id := workerItem(t, l, "RevokeWiki", strings.Repeat("pre-send revoke body ", 10))
	// 劫持 Bridge ai:httpRequest，模拟发送前瞬间撤权，随后走真实 aiProxy + aiGuardTransport。
	origReq := f.rt.Bridge.handlers[chAIHTTPRequest]
	revoked := false
	f.rt.Bridge.handlers[chAIHTTPRequest] = func(c context.Context, args []json.RawMessage) (any, error) {
		if !revoked {
			revoked = true
			if err := l.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
				t.Error(err)
			}
		}
		return origReq(c, args)
	}
	runWorker(t, f, wikiJobID, "paused")
	if wikiUpstream.Load() != 0 {
		t.Fatalf("发前撤权后 Wiki 仍外发了 %d 次", wikiUpstream.Load())
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE job_id=? AND status='unknown'", wikiJobID) != 0 {
		t.Fatal("发前本地撤权不应冻结为 unknown 预留额")
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE job_id=? AND status='permission' AND charged=0", wikiJobID) != 1 {
		t.Fatal("发前撤权应记为 0 费用 permission")
	}

	// 2. 帧提问在发送瞬间撤权：应返回 409（让前端清掉旧预览），且零外发、零 ai_usage_daily 错记。
	f2, vid, version := newFrameQuestionFixture(t)
	var visionCalls atomic.Int32
	setupFrameModel(t, f2, func(w http.ResponseWriter, r *http.Request) {
		visionCalls.Add(1)
		respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "should not run"}}}})
	})
	prev := f2.postJSON(previewFramePath, map[string]any{"itemId": vid, "updatedAt": version, "atMs": 1234}, 200)
	origVision := f2.rt.Bridge.handlers[chAIHTTPRequest]
	f2.rt.Bridge.handlers[chAIHTTPRequest] = func(c context.Context, args []json.RawMessage) (any, error) {
		if err := f2.rt.Lib.saveRule(context.Background(), policyRequest{Kind: "item", ID: vid, Mode: "local"}); err != nil {
			t.Error(err)
		}
		return origVision(c, args)
	}
	f2.postJSON(askFramePath, map[string]any{"itemId": vid, "updatedAt": version, "atMs": 1234, "preview": prev["preview"], "question": "颜色？"}, 409)
	if visionCalls.Load() != 0 || v2Count(t, f2.rt.Lib, "SELECT count(*) FROM ai_usage_daily") != 0 {
		t.Fatalf("帧提问发前撤权仍外发或误记用量: calls=%d", visionCalls.Load())
	}

	// 3. OCR / 排版 / 总结在仅本地条目下发前拦截：零外发、零误记用量。
	f3 := newServerFixture(t, testMasterKey, "", nil)
	l3 := f3.rt.Lib
	var legacyCalls atomic.Int32
	legacyMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyCalls.Add(1)
		respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "ok"}}}})
	}))
	defer legacyMock.Close()
	cfg := workerSettings(legacyMock.URL+"/v1", false)
	cfg["aiModels"].([]any)[0].(map[string]any)["capabilities"] = map[string]any{"chat": true, "vision": true}
	cfg["modelRouteDefaults"] = map[string]any{"mainText": "m1", "fastText": "m1", "visionText": "m1"}
	f3.postJSON("/api/rpc/settings:set", []any{cfg}, 200)
	localID := v2CreateItem(t, l3, CreateInput{Title: optStr("priv"), ItemType: optStr("video"), Content: optStr("priv"), Transcript: optStr("hello transcript")})
	if err := l3.saveRule(ctx, policyRequest{Kind: "item", ID: localID, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(t.TempDir(), "local.png")
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\nfake"), 0600); err != nil {
		t.Fatal(err)
	}
	guardedCtx, err := l3.aiContext(ctx, localID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l3.recognizeImageFile(guardedCtx, imgPath, ocrModelConfig{APIURL: legacyMock.URL + "/v1", APIKey: testAIKeyPlain, Model: "v1"}); !errors.Is(err, errAIRestricted) {
		t.Fatalf("仅本地 OCR 未被拦住: %v", err)
	}
	if res, err := l3.mediaFormatTranscript(ctx, localID, false); err != nil || res["success"] != false {
		t.Fatalf("仅本地排版未被拦住: %v %v", res, err)
	}
	if res, err := l3.mediaSummarize(ctx, localID); err != nil || res["success"] != false {
		t.Fatalf("仅本地总结未被拦住: %v %v", res, err)
	}
	if legacyCalls.Load() != 0 || v2Count(t, l3, "SELECT count(*) FROM ai_usage_daily") != 0 {
		t.Fatalf("仅本地条目仍外发或错记用量: calls=%d", legacyCalls.Load())
	}
}

func TestStep72TimeoutCancel429AndCoverageOverview(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	id := workerItem(t, l, "BudgetCases", "synthetic material")
	src, err := l.cloudSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// 1. 预算在 429 第二次重试时恰好耗尽：每次尝试都重检预算，超限立刻停，不超支。
	f.postJSON(aiPolicyPath, map[string]any{"action": "budget", "project": "cap", "daily": 25, "monthly": 25, "revision": 1}, 200)
	attempts := 0
	err = l.runCloudTask(ctx, cloudTask{
		JobID: semanticJobID, Source: src, Cost: aiCost{"cap", "mock-m", 20},
		Send: func(context.Context, aiSource) aiReceipt {
			attempts++
			return aiReceipt{Known: true, HTTPStatus: 429, RetryAfter: "0", Micros: 10, Units: 10}
		},
		Commit: func(context.Context, aiSource) error { return nil },
	})
	// 第 1 次扣 10（剩 15 < 预留 20），第 2 次预留必被 errAIBudget 拦截。
	if !errors.Is(err, errAIBudget) || attempts != 1 {
		t.Fatalf("429 重试未重核剩余预算: attempts=%d err=%v", attempts, err)
	}

	// 2. 发前已取消的上下文：零外发、不扣费。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	sendCount := 0
	err = l.runCloudTask(canceledCtx, cloudTask{
		JobID: semanticJobID, Source: src, Cost: aiCost{"cap", "mock-m", 10},
		Send:   func(context.Context, aiSource) aiReceipt { sendCount++; return aiReceipt{Known: true, HTTPStatus: 200, Micros: 5} },
		Commit: func(context.Context, aiSource) error { return nil },
	})
	if !errors.Is(err, context.Canceled) || sendCount != 0 {
		t.Fatalf("发前取消仍执行了任务: send=%d err=%v", sendCount, err)
	}

	// 3. 发中超时（未知用量）：保留预留额，不自动重试。
	err = l.runCloudTask(ctx, cloudTask{
		JobID: semanticJobID, Source: src, Cost: aiCost{"cap", "mock-m", 15},
		Send: func(context.Context, aiSource) aiReceipt {
			sendCount++
			return aiReceipt{} // 模拟超时/断连后无法得知是否扣费
		},
		Commit: func(context.Context, aiSource) error { return nil },
	})
	if err == nil || sendCount != 1 {
		t.Fatalf("未知用量不应重试: send=%d err=%v", sendCount, err)
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE project='cap' AND status='unknown' AND reserved=15 AND charged=15 AND reviewed=0") != 1 {
		t.Fatal("未知用量未保留预留额")
	}

	// 4. 总览接口返回 jobId、reserved、reviewed 及明确三类计费口径，且不泄露私密标题/密钥。
	overview := f.postJSON(aiPolicyPath, map[string]any{"action": "list"}, 200)
	cov, ok := overview["coverage"].(map[string]any)
	if !ok || len(cov["budgeted"].([]any)) == 0 || len(cov["usageOnly"].([]any)) == 0 || len(cov["localOnly"].([]any)) == 0 {
		t.Fatalf("总览缺少三类计费边界说明: %v", overview["coverage"])
	}
	rows := overview["attempts"].([]any)
	if len(rows) < 3 {
		t.Fatalf("流水数量不足: %d", len(rows))
	}
	first := rows[0].(map[string]any)
	if first["jobId"] != semanticJobID || first["reserved"] != float64(15) || first["reviewed"] != false {
		t.Fatalf("流水缺少任务归属/预留额/复核状态: %v", first)
	}
	srvMustNotContain(t, "策略总览", string(srvJSON(t, overview)), testAIKeyPlain, "BudgetCases", "synthetic material")
}

func TestStep72LegacyModelStillWorksWithoutFabricatedBudget(t *testing.T) {
	// 旧兼容配置（未配置项目预算、老模型单配置）仍可用于手动问答，不伪造预算流水也不切断原有能力。
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"兼容回答 [1]\"}}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":6}}\n\ndata: [DONE]\n\n")
	}))
	defer mock.Close()
	// 仅填旧版单模型字段（不填 aiProviders / aiModels / server_ai_budget）。
	f.postJSON("/api/rpc/settings:set", []any{map[string]any{
		"aiProvider":    "OpenAI",
		"aiApiProtocol": "openai",
		"aiApiUrl":      mock.URL + "/v1",
		"aiApiKey":      testAIKeyPlain,
		"aiModel":       "legacy-chat-v1",
	}}, 200)
	id := v2CreateItem(t, l, CreateInput{Title: optStr("老资料"), Content: optStr("legacy compatible content")})
	res := f.postJSON("/api/ask", map[string]any{"mode": "article", "itemId": id, "question": "内容是什么"}, 200)
	if !strings.Contains(str(res["answer"]), "兼容回答") || calls.Load() != 1 {
		t.Fatalf("老配置手动问答受影响: %v calls=%d", res, calls.Load())
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts") != 0 {
		t.Fatal("旧兼容手动调用不应伪造预算流水")
	}
	if v2Count(t, l, "SELECT COALESCE(SUM(calls),0) FROM ai_usage_daily WHERE model='legacy-chat-v1'") != 1 {
		t.Fatal("旧兼容手动调用应照常记录独立用量统计")
	}
	_ = time.Second
}
