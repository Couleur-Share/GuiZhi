package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

func TestWebCredentialSettingsRoundTrip(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	f.postJSON("/api/rpc/settings:set", []any{testAISettingsPayload()}, 200)
	pub := f.postJSON("/api/rpc/settings:get", []any{}, 200)
	p := pub["aiProviders"].([]any)[0].(map[string]any)
	m := pub["aiModels"].([]any)[0].(map[string]any)
	if m["hasKey"] != true || m["credentialRef"] != "guizhi-ref:m:m1" {
		t.Fatal("模型凭据状态错误")
	}
	p["name"] = "改名"
	p["apiKey"] = p["credentialRef"]
	m["apiKey"] = ""
	save := func(want int) {
		t.Helper()
		f.postJSON("/api/rpc/settings:set", []any{map[string]any{"aiProviders": []any{p}, "aiModels": []any{m}}}, want)
	}
	check := func(want string) {
		t.Helper()
		cfg, err := f.rt.Lib.readAIConfig()
		if err != nil || apiKeyOf(cfg.Models[0]) != want || apiKeyOf(cfg.Providers[0]) != want {
			t.Fatal("服务端凭据与预期不符")
		}
	}
	save(200)
	check(testAIKeyPlain)
	for _, field := range []string{"apiUrl", "provider", "apiProtocol", "providerId"} {
		old := m[field]
		m[field] = "https://other.invalid"
		if field == "apiProtocol" {
			m[field] = "anthropic"
		}
		save(500)
		check(testAIKeyPlain)
		m[field] = old
	}
	p["apiKey"] = "replacement-example"
	m["apiKey"] = "replacement-example"
	save(200)
	check("replacement-example")
	p["apiKey"] = "guizhi-ref:clear"
	m["apiKey"] = "guizhi-ref:clear"
	save(200)
	check("")
}

func TestWebCredentialTransport(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	for _, tc := range []struct{ proto, method, path, header, prefix string }{
		{"openai", "POST", "/v1/chat/completions", "Authorization", "Bearer "},
		{"openai", "POST", "/v1/embeddings", "Authorization", "Bearer "},
		{"gemini", "GET", "/v1beta/models", "x-goog-api-key", ""},
		{"gemini", "POST", "/v1beta/openai/chat/completions", "Authorization", "Bearer "},
		{"gemini", "POST", "/v1beta/openai/embeddings", "Authorization", "Bearer "},
		{"anthropic", "POST", "/v1/messages", "x-api-key", ""},
	} {
		t.Run(tc.proto+tc.path, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Method != tc.method || r.Header.Get(tc.header) != tc.prefix+testAIKeyPlain || r.Header.Get("X-Not-Allowed") != "" {
					t.Error("上游收到错误的端点或鉴权头")
				}
				w.Write([]byte(`{"ok":true}`))
			}))
			defer upstream.Close()
			setup := testAISettingsPayload()
			model := setup["aiModels"].([]any)[0].(map[string]any)
			model["apiUrl"] = upstream.URL
			model["apiProtocol"] = tc.proto
			f.postJSON("/api/rpc/settings:set", []any{setup}, 200)
			arg := map[string]any{"credentialRef": "guizhi-ref:m:m1", "method": tc.method, "url": upstream.URL + tc.path, "headers": map[string]string{"X-Not-Allowed": "untrusted"}}
			result := f.postJSON("/api/rpc/ai:httpRequest", []any{arg}, 200)
			if result["ok"] != true {
				t.Fatal("本地假上游请求失败")
			}
			for _, path := range []string{upstream.URL + "/other", "https://other.invalid" + tc.path, upstream.URL + tc.path + "?key=x"} {
				arg["url"] = path
				f.postJSON("/api/rpc/ai:httpRequest", []any{arg}, 400)
			}
		})
	}
}

func TestWebCredentialRedirectAndEcho(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("不得跟随重定向") }))
	defer other.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			http.Redirect(w, r, other.URL, 307)
			return
		}
		http.Error(w, testAIKeyPlain, 401)
	}))
	defer upstream.Close()
	setup := testAISettingsPayload()
	model := setup["aiModels"].([]any)[0].(map[string]any)
	model["apiUrl"] = upstream.URL
	f.postJSON("/api/rpc/settings:set", []any{setup}, 200)
	arg := map[string]any{"credentialRef": "guizhi-ref:m:m1", "method": "GET", "url": upstream.URL + "/v1/models"}
	out := f.postJSON("/api/rpc/ai:httpRequest", []any{arg}, 200)
	if out["status"] != float64(307) {
		t.Fatal("应保留重定向状态")
	}
	arg["method"] = "POST"
	arg["url"] = upstream.URL + "/v1/chat/completions"
	out = f.postJSON("/api/rpc/ai:httpRequest", []any{arg}, 502)
	srvMustNotContain(t, "上游错误", string(srvJSON(t, out)), testAIKeyPlain)
}

func TestWebStreamSessionIsolation(t *testing.T) {
	hub := newEventHub()
	defer hub.close()
	first := principal{Kind: principalSession, sessionHash: [32]byte{1}}
	second := principal{Kind: principalSession, sessionHash: [32]byte{2}}
	a, _ := hub.subscribe(context.Background(), first)
	b, _ := hub.subscribe(context.Background(), second)
	if hub.streamTarget(a.id, second) != nil || hub.streamTarget(a.id, first) != a {
		t.Fatal("未校验会话归属")
	}
	send, flush := hub.publishStream(a.id, testAIKeyPlain)
	send(chAIHTTPStreamChunk, aiStreamPayload{Chunk: testAIKeyPlain[:8]})
	send(chAIHTTPStreamChunk, aiStreamPayload{Chunk: testAIKeyPlain[8:]})
	flush()
	if len(a.ch) != 1 || strings.Contains(string(<-a.ch), testAIKeyPlain) {
		t.Fatal("流未定向或未脱敏")
	}
	hub.unsubscribe(a.id)
	send(chAIHTTPStreamChunk, aiStreamPayload{Chunk: "私密内容"})
	if a.ctx.Err() == nil || len(b.ch) != 0 {
		t.Fatal("断线流不得广播")
	}
	hub.publish("import:changed", true)
	if len(b.ch) != 1 {
		t.Fatal("普通事件应保留广播")
	}
}

func TestWebProxyCredential(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	old := networkProxySettings{Protocol: "http", Host: "localhost", Port: 7878, Password: "proxy-test-only"}
	raw := json.RawMessage(`{"protocol":"http","host":"localhost","port":7878,"password":""}`)
	stored, _, err := l.prepareServerProxy(raw, old)
	if err != nil || strings.Contains(string(stored), old.Password) {
		t.Fatal("代理密码应保留且加密")
	}
	v, err := l.openServerProxy(string(stored))
	if err != nil || normalizeNetworkProxy(v).Password != old.Password {
		t.Fatal("代理密码恢复失败")
	}
	if _, _, err := l.prepareServerProxy(json.RawMessage(`{"host":"other"}`), old); err == nil {
		t.Fatal("换地址不能携带旧密码")
	}
	if _, err := l.db.Transaction(context.Background(), []sqlite.Statement{{SQL: "INSERT OR REPLACE INTO settings(key,value) VALUES('networkProxy',?)", Args: []any{string(stored)}}}); err != nil {
		t.Fatal(err)
	}
	pub := f.postJSON("/api/rpc/settings:get", []any{}, 200)
	srvMustNotContain(t, "设置", string(srvJSON(t, pub)), old.Password, sealedPrefix)
	if pub["hasProxyPassword"] != true {
		t.Fatal("应显示已保存密码")
	}
}

func TestWebSettingsRevision(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	login := f.do("POST", "/api/auth/login", "", strings.NewReader(string(srvJSON(t, map[string]string{"password": testAdminToken}))))
	cookie := login.Cookies()[0]
	srvBody(t, login)
	args := string(srvJSON(t, []any{testAISettingsPayload()}))
	save := func(rev string) int {
		return srvStatus(f.do("POST", "/api/rpc/settings:set", "", strings.NewReader(args), "Cookie", cookie.String(), "Origin", f.ts.URL, "X-Guizhi-AI-Revision", rev))
	}
	if save("") != 409 || save("0") != 200 || save("0") != 409 || save("1") != 200 {
		t.Fatal("必须拒绝旧标签页覆盖")
	}
	f.postJSON("/api/rpc/settings:set", []any{map[string]any{"aiModels": []any{}, "aiProviders": []any{}, "aiApiKey": "guizhi-ref:m:m1", "aiApiUrl": "https://example.invalid", "aiProvider": "OpenAI", "aiModel": "example", "aiApiProtocol": "openai"}}, 200)
	cfg, err := f.rt.Lib.readAIConfig()
	if err != nil || len(cfg.Models) != 0 {
		t.Fatal("删除最后一个模型后不能用旧引用重建")
	}
}

func TestWebRedactGoogleCredentials(t *testing.T) {
	key := "AI" + "za" + strings.Repeat("A", 35)
	msg := redactError("失败 " + key + " ?key=testing-only&x=1 x-goog-api-key: testing-only")
	if strings.Contains(msg, "testing-only") || strings.Contains(msg, key) {
		t.Fatal("Google 鉴权信息未脱敏")
	}
}
