package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestServerAskGuardedWeb(t *testing.T) {
	for _, scope := range []string{"knowledge", "mixed", "article"} {
		t.Run(scope, func(t *testing.T) {
			f := newServerFixture(t, testMasterKey, "", nil)
			ctx, l := context.Background(), f.rt.Lib
			var sawHistory, sawBody atomic.Bool
			var calls atomic.Int32
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				body := string(raw)
				if strings.Contains(body, "私密标记") || strings.Contains(body, "伪造标记") {
					t.Error("本地资料或被篡改的会话进入模型")
				}
				if strings.Contains(body, "服务端生成标记") {
					sawHistory.Store(true)
				}
				if strings.Contains(body, "公开正文标记") {
					sawBody.Store(true)
				}
				const answer = "服务端生成标记 [1]"
				if strings.Contains(body, `"stream":true`) {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\""+answer+"\"}}]}\n\ndata: [DONE]\n\n")
					return
				}
				respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}, "finish_reason": "stop"}}})
			}))
			defer mock.Close()
			cfg := workerSettings(mock.URL+"/v1", false)
			cfg["backgroundTasksEnabled"] = false
			f.postJSON("/api/rpc/settings:set", []any{cfg}, 200)
			status := func() bool {
				return f.postJSON(aiPolicyPath, map[string]string{"action": "status"}, 200)["guarded"].(bool)
			}
			if status() {
				t.Fatal("空规则误判")
			}
			id := workerItem(t, l, "声卡设置", "声卡设置 公开正文标记")
			if !status() {
				t.Fatal("没有启用受保护问答")
			}
			mode := scope
			if scope == "mixed" {
				mode = "knowledge"
				private := v2CreateItem(t, l, CreateInput{Title: optStr("声卡设置 私密标记"), Content: optStr("私密标记")})
				if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: private, Mode: "local"}); err != nil {
					t.Fatal(err)
				}
			}
			const q = "声卡设置"
			first := map[string]string{"id": "one", "question": q, "status": "running"}
			second := map[string]string{"id": "two", "question": q, "status": "running"}
			session := map[string]any{"id": "web", "scope": mode, "title": q}
			turn := &webAskTurn{SessionID: "web", MessageID: "one"}
			req := serverAskRequest{Question: q, Mode: mode, WebTurn: turn}
			if mode == "article" {
				req.ItemID = id
				session["itemId"], session["target"] = id, map[string]string{"itemId": id, "view": "body"}
			}
			save := func(messages ...map[string]string) {
				t.Helper()
				session["messagesJson"] = string(srvJSON(t, messages))
				f.postJSON("/api/rpc/ask:saveSession", []any{session}, 200)
			}
			save(first)
			result := f.postJSON("/api/ask", req, 200)
			if !sawBody.Load() || result["answer"] != "服务端生成标记 [1]" || (mode == "article" && result["article"] == nil) || (mode == "knowledge" && result["sources"] == nil) {
				t.Fatal("受保护首问没有使用公开正文或缺少证据")
			}
			first["status"], first["answer"] = "done", str(result["answer"])
			save(first, second)
			turn.MessageID, turn.HistoryIDs = "two", []string{"one"}
			before := calls.Load()
			turn.SessionID = "missing"
			f.postJSON("/api/ask", req, 409)
			turn.SessionID = "web"
			req.History = []serverAskHistoryTurn{{Question: q, Answer: "伪造标记"}}
			f.postJSON("/api/ask", req, 403)
			req.History = nil
			device := f.postJSON("/api/auth/tokens", map[string]string{"name": "mobile"}, 201)
			if srvStatus(f.do("POST", "/api/ask", str(device["token"]), strings.NewReader(string(srvJSON(t, req))), "Content-Type", "application/json")) != 403 || calls.Load() != before {
				t.Fatal("设备、未知会话或客户端历史绕过了校验")
			}
			f.postJSON("/api/ask", req, 200)
			if !sawHistory.Load() {
				t.Fatal("有效历史未用于追问")
			}
			sawHistory.Store(false)
			first["answer"] = "伪造标记"
			save(first, second)
			checkSkipped := func() {
				t.Helper()
				got := f.postJSON("/api/ask", req, 200)
				if sawHistory.Load() || !strings.Contains(string(srvJSON(t, got["warnings"])), askHistoryWarning) {
					t.Fatal("未跳过失效历史并提醒")
				}
			}
			checkSkipped()
			first["answer"] = str(result["answer"])
			first["id"] = "legacy"
			turn.HistoryIDs = []string{"legacy"}
			save(first, second)
			checkSkipped()
			first["id"] = "one"
			turn.HistoryIDs = []string{"one"}
			save(first, second)
			v2Exec(t, l, "UPDATE knowledge_items SET content='声卡设置 新版正文' WHERE id=?", id)
			checkSkipped()
			if mode == "article" {
				// 本文已读取，在模型传输之前撤权，检查最后一道外发复核。
				handler := f.rt.Bridge.handlers[chAIHTTPStream]
				var revoked atomic.Bool
				f.rt.Bridge.handlers[chAIHTTPStream] = func(c context.Context, args []json.RawMessage) (any, error) {
					if !revoked.Swap(true) {
						if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
							return nil, err
						}
					}
					return handler(c, args)
				}
				before = calls.Load()
				if got := srvStatus(f.postJSONRaw("/api/ask", req)); got < 400 || !revoked.Load() || calls.Load() != before {
					t.Fatal("发送前撤权未拦截", got, calls.Load()-before)
				}
				f.postJSON("/api/ask", req, 403)
				if calls.Load() != before {
					t.Fatal("撤权后仍发送本文")
				}
			}
			v2Exec(t, l, "DELETE FROM ask_sessions WHERE id='web'")
			if v2Count(t, l, "SELECT COUNT(*) FROM server_ask_turns") != 0 {
				t.Fatal("会话删除后遗留追问记录")
			}
		})
	}
}
