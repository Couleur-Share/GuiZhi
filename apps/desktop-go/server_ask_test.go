package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerAskValidationAndAuth(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	srv := f.hs

	// 1. 未鉴权 401
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/ask", strings.NewReader(`{"question":"测试"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未鉴权应返回 401，实际 %d", rec.Code)
	}

	// 2. 空问题 400
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ask", strings.NewReader(`{"question":"   "}`))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空问题应返回 400，实际 %d", rec.Code)
	}

	// 3. article 模式缺少 itemId 返回 400
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ask", strings.NewReader(`{"mode":"article","question":"总结本文"}`))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺少 itemId 应返回 400，实际 %d", rec.Code)
	}

	// 4. 未配置 AI 模型返回 503
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ask", strings.NewReader(`{"mode":"knowledge","question":"归知是什么"}`))
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未配置 AI 应返回 503，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestServerAskArticleEndToEndWithMockLLM(t *testing.T) {
	// 搭建本地 OpenAI 兼容假上游（支持流式 SSE 响应）
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"根据正文 [1]，归知 2.0 架构采用纯 Go 服务端核心。\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer mockAI.Close()

	f := newServerFixture(t, testMasterKey, "", nil)
	srv, rt := f.hs, f.rt
	item := v2CreateItem(t, rt.Lib, CreateInput{
		Title:   optStr("归知 2.0 架构记录"),
		Content: optStr("归知 2.0 架构采用纯 Go 服务端核心，配合鸿蒙 NEXT 主力客户端。"),
	})

	// 通过 settings:set 配置本地假模型端点
	cfgPayload := []any{map[string]any{
		"aiProviders": []map[string]any{{
			"id":          "prov-test",
			"provider":    "Mock OpenAI",
			"apiProtocol": "openai",
			"apiUrl":      mockAI.URL + "/v1",
			"apiKey":      "sk-test-secret-123456",
			"enabled":     true,
		}},
		"aiModels": []map[string]any{{
			"id":          "model-test",
			"providerId":  "prov-test",
			"provider":    "Mock OpenAI",
			"apiProtocol": "openai",
			"apiUrl":      mockAI.URL + "/v1",
			"apiKey":      "sk-test-secret-123456",
			"name":        "mock-gpt",
			"model":       "mock-gpt",
			"enabled":     true,
			"capabilities": []string{"text"},
		}},
		"modelRouteDefaults": map[string]any{
			"qa": "model-test",
		},
	}}
	body, _ := json.Marshal(cfgPayload)
	setRec := httptest.NewRecorder()
	setReq := httptest.NewRequest(http.MethodPost, "/api/rpc/settings:set", bytes.NewReader(body))
	setReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	srv.ServeHTTP(setRec, setReq)
	if setRec.Code != http.StatusOK {
		t.Fatalf("settings:set 失败：%d %s", setRec.Code, setRec.Body.String())
	}

	// 发起围绕本文提问
	askBody, _ := json.Marshal(map[string]any{
		"mode":     "article",
		"itemId":   item,
		"question": "这篇文章的核心架构是什么？",
	})
	askRec := httptest.NewRecorder()
	askReq := httptest.NewRequest(http.MethodPost, "/api/ask", bytes.NewReader(askBody))
	askReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	srv.ServeHTTP(askRec, askReq)
	if askRec.Code != http.StatusOK {
		t.Fatalf("POST /api/ask 失败：%d %s", askRec.Code, askRec.Body.String())
	}
	var out serverAskResponse
	if err := json.Unmarshal(askRec.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if !out.OK || !strings.Contains(out.Answer, "纯 Go 服务端核心") {
		t.Fatalf("回答内容不符预期：%+v", out)
	}
	if len(out.Citations) == 0 {
		t.Fatalf("应返回本文引用来源：%+v", out)
	}
}
