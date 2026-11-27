package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServerHealthzNoAuth(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	out := f.decode(f.do("GET", "/healthz", "", nil), 200)
	if out["ok"] != true || out["version"] == "" {
		t.Fatalf("healthz = %v", out)
	}
}

func TestServerRequiresAdminToken(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	bad := f.opts
	bad.AdminToken = ""
	if _, err := NewHTTPServer(bad); err == nil {
		t.Fatal("缺少 AdminToken 必须拒绝启动")
	}
	bad = f.opts
	bad.MasterKey = "not-a-key"
	if _, err := NewHTTPServer(bad); err == nil {
		t.Fatal("非法主密钥必须拒绝启动")
	}
}

func TestServerAuthCookieAndBearer(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	if s := srvStatus(f.do("GET", "/api/auth/me", "", nil)); s != 401 {
		t.Fatalf("未登录 me = %d", s)
	}
	if s := srvStatus(f.do("GET", "/api/auth/me", "wrong-token", nil)); s != 401 {
		t.Fatalf("错误 Bearer = %d", s)
	}
	login := func(pw string) *http.Response {
		b, _ := json.Marshal(map[string]string{"password": pw})
		return f.do("POST", "/api/auth/login", "", bytes.NewReader(b))
	}
	if s := srvStatus(login("nope")); s != 401 {
		t.Fatalf("错误密码 = %d", s)
	}
	resp := login(testAdminToken)
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	_ = srvBody(t, resp)
	if resp.StatusCode != 200 || cookie == nil {
		t.Fatalf("登录失败：%d", resp.StatusCode)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("Cookie 必须 HttpOnly + SameSite=Lax：%+v", cookie)
	}
	withCookie := func(method, path string, hdr ...string) int {
		req, _ := http.NewRequest(method, f.ts.URL+path, strings.NewReader("[]"))
		req.AddCookie(cookie)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return srvStatus(r)
	}
	if s := withCookie("GET", "/api/auth/me"); s != 200 {
		t.Fatalf("Cookie me = %d", s)
	}
	if s := withCookie("POST", "/api/rpc/tag:list", "Origin", "http://evil.example"); s != 403 {
		t.Fatalf("跨站 Origin 的写请求 = %d，期望 403", s)
	}
	if s := withCookie("POST", "/api/rpc/tag:list", "Origin", f.ts.URL); s != 200 {
		t.Fatalf("同源写请求 = %d", s)
	}
	req, _ := http.NewRequest("POST", f.ts.URL+"/api/auth/logout", nil)
	req.AddCookie(cookie)
	r, _ := http.DefaultClient.Do(req)
	_ = srvStatus(r)
	if s := withCookie("GET", "/api/auth/me"); s != 401 {
		t.Fatalf("登出后 Cookie 仍有效：%d", s)
	}
	if s := srvStatus(f.do("GET", "/api/auth/me", testAdminToken, nil)); s != 200 {
		t.Fatalf("管理令牌 Bearer = %d", s)
	}
}

func TestServerDeviceTokens(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	issued := f.postJSON("/api/auth/tokens", map[string]string{"name": "pixel"}, 201)
	token, _ := issued["token"].(string)
	dev, _ := issued["device"].(map[string]any)
	id, _ := dev["id"].(string)
	if token == "" || id == "" {
		t.Fatalf("签发结果缺字段：%v", issued)
	}
	if s := srvStatus(f.do("GET", "/api/auth/me", token, nil)); s != 200 {
		t.Fatalf("设备令牌 me = %d", s)
	}
	if s := srvStatus(f.do("GET", "/api/auth/tokens", token, nil)); s != 403 {
		t.Fatalf("设备令牌不得管理令牌：%d", s)
	}
	list := f.getJSON("/api/auth/tokens", 200)
	if b, _ := json.Marshal(list); strings.Contains(string(b), token) {
		t.Error("设备列表不得回显令牌明文")
	}
	// 落盘只存哈希：配置目录下任何文件都不应含明文令牌或管理令牌
	_ = filepath.Walk(f.rt.Paths.ConfigDir(), func(p string, st os.FileInfo, err error) error {
		if err == nil && !st.IsDir() {
			b, _ := os.ReadFile(p)
			srvMustNotContain(t, p, string(b), token, testAdminToken)
		}
		return nil
	})
	if s := srvStatus(f.do("DELETE", "/api/auth/tokens/"+id, testAdminToken, nil)); s != 200 {
		t.Fatalf("吊销 = %d", s)
	}
	if s := srvStatus(f.do("GET", "/api/auth/me", token, nil)); s != 401 {
		t.Fatalf("吊销后令牌仍有效：%d", s)
	}
}

func TestServerLoginRateLimit(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	got429 := false
	for i := 0; i < 12; i++ {
		b, _ := json.Marshal(map[string]string{"password": "bad"})
		s := srvStatus(f.do("POST", "/api/auth/login", "", bytes.NewReader(b)))
		if s == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("连续失败登录应触发 429")
	}
	b, _ := json.Marshal(map[string]string{"password": testAdminToken})
	if s := srvStatus(f.do("POST", "/api/auth/login", "", bytes.NewReader(b))); s != 429 {
		t.Fatalf("被限流后即使密码正确也应 429：%d", s)
	}
}

func TestServerRPCAllowlist(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	for _, ch := range []string{"dialog:openFiles", "funasr:start", "app:relaunch", "window:minimize", "shell:openPath",
		"updater:check", "config:export", "backup:restore", "ytdlp:install", "nonexistent:channel", "..%2fx"} {
		if s := srvStatus(f.do("POST", "/api/rpc/"+ch, testAdminToken, strings.NewReader("[]"))); s != 403 && s != 404 {
			t.Errorf("%s 应被拒绝，实际 %d", ch, s)
		}
	}
	if s := srvStatus(f.do("POST", "/api/send/window:close", testAdminToken, strings.NewReader("[]"))); s != 403 {
		t.Errorf("send 白名单外应 403：%d", s)
	}
	if s := srvStatus(f.do("POST", "/api/rpc/tag:list", "", strings.NewReader("[]"))); s != 401 {
		t.Errorf("RPC 无凭证应 401：%d", s)
	}
	if s := srvStatus(f.do("POST", "/api/rpc/tag:list", testAdminToken, strings.NewReader("[]"))); s != 200 {
		t.Errorf("白名单频道应放行：%d", s)
	}
	if s := srvStatus(f.do("POST", "/api/rpc/tag:list", testAdminToken, strings.NewReader("{bad"))); s != 400 {
		t.Errorf("非法 JSON 应 400：%d", s)
	}
}

// 没有主密钥时拒绝落盘机密；配置后放行，且读取接口与错误信息不得回显密钥。
func TestServerRefusesPlaintextSecretsWithoutMasterKey(t *testing.T) {
	args := []any{"aiConfigTest", map[string]any{"apiKey": "sk-secret-value-123"}}
	f := newServerFixture(t, "", "", nil)
	body, _ := json.Marshal(args)
	resp := f.do("POST", "/api/rpc/settings:set", testAdminToken, bytes.NewReader(body))
	text := srvBody(t, resp)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("无主密钥写机密应 409，实际 %d：%s", resp.StatusCode, text)
	}
	srvMustNotContain(t, "错误响应", text, "sk-secret-value-123")
	f2 := newServerFixture(t, testMasterKey, "", nil)
	resp = f2.do("POST", "/api/rpc/settings:set", testAdminToken, bytes.NewReader(body))
	if resp.StatusCode == http.StatusConflict {
		t.Fatal("配置主密钥后不应再被守卫拦截")
	}
	srvMustNotContain(t, "响应", srvBody(t, resp), testMasterKey)
}

func TestServerSSEDeliversAndCleansUp(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	req, _ := http.NewRequest("GET", f.ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	deadline := time.Now().Add(3 * time.Second)
	for f.hs.hub.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if f.hs.hub.count() != 1 {
		t.Fatalf("订阅数 = %d", f.hs.hub.count())
	}
	f.rt.Lib.push("import:changed", map[string]any{"hello": "world"})
	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data:") && strings.Contains(sc.Text(), "import:changed") {
				got <- sc.Text()
				return
			}
		}
	}()
	select {
	case line := <-got:
		if !strings.Contains(line, `"hello":"world"`) {
			t.Errorf("载荷不符：%s", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("未收到 SSE 推送")
	}
	resp.Body.Close()
	deadline = time.Now().Add(5 * time.Second)
	for f.hs.hub.count() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := f.hs.hub.count(); n != 0 {
		t.Fatalf("断开后订阅应清理，剩余 %d", n)
	}
	if s := srvStatus(f.do("GET", "/api/events", "", nil)); s != 401 {
		t.Fatalf("SSE 无凭证应 401：%d", s)
	}
}

func TestServerMCPAndStatic(t *testing.T) {
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<html>SPA</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(filepath.Dir(web), "outside-secret.txt")
	_ = os.WriteFile(secret, []byte("TOPSECRET"), 0o600)
	f := newServerFixture(t, "", web, nil)
	if s := srvStatus(f.do("POST", "/mcp", "", strings.NewReader("{}"))); s != 501 {
		t.Errorf("/mcp 未接入应 501：%d", s)
	}
	if body := srvBody(t, f.do("GET", "/some/spa/route", "", nil)); !strings.Contains(body, "SPA") {
		t.Errorf("SPA 回退失败：%s", body)
	}
	if s := srvStatus(f.do("GET", "/api/unknown", testAdminToken, nil)); s != 404 {
		t.Errorf("未知 API 应 404：%d", s)
	}
	for _, p := range []string{"/../outside-secret.txt", "/%2e%2e/outside-secret.txt", "/..%2foutside-secret.txt"} {
		if body := srvBody(t, f.do("GET", p, "", nil)); strings.Contains(body, "TOPSECRET") {
			t.Errorf("静态托管发生路径穿越：%s", p)
		}
	}
	mcp := httptest.NewRecorder()
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	opts := f.opts
	opts.MCPHandler = h
	hs, err := NewHTTPServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer hs.Close()
	hs.ServeHTTP(mcp, httptest.NewRequest("POST", "/mcp", nil))
	if mcp.Code != http.StatusTeapot {
		t.Errorf("/mcp 应转交 MCPHandler：%d", mcp.Code)
	}
}

// ai:httpStream 的流式块经请求头 X-Guizhi-Client 定向给发起者的 SSE 连接；心跳保持连接。
func TestServerAIStreamSinkAndHeartbeat(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	f.hs.hub.heartbeat = 30 * time.Millisecond
	f.rt.Bridge.handlers["ai:httpStream"] = func(ctx context.Context, _ []json.RawMessage) (any, error) {
		sink := aiStreamSinkFrom(ctx)
		if sink == nil {
			return nil, errors.New("缺少流式出口")
		}
		sink("ai:streamChunk", aiStreamPayload{RequestID: "r1", Chunk: "你好"})
		return map[string]any{"ok": true}, nil
	}
	req, _ := http.NewRequest("GET", f.ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+testAdminToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	wait := func(match func(string) bool) string {
		timeout := time.After(5 * time.Second)
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatal("SSE 连接被意外关闭")
				}
				if match(l) {
					return l
				}
			case <-timeout:
				t.Fatal("等待 SSE 帧超时")
			}
		}
	}
	ready := wait(func(l string) bool { return strings.Contains(l, "clientId") })
	var rd struct {
		ClientID string `json:"clientId"`
	}
	_ = json.Unmarshal([]byte(strings.TrimPrefix(ready, "data: ")), &rd)
	if rd.ClientID == "" {
		t.Fatalf("ready 帧缺 clientId：%s", ready)
	}
	wait(func(l string) bool { return strings.HasPrefix(l, ": ping") })
	r := f.do("POST", "/api/rpc/ai:httpStream", testAdminToken, strings.NewReader("[]"), "X-Guizhi-Client", rd.ClientID)
	if s := srvStatus(r); s != 200 {
		t.Fatalf("ai:httpStream = %d", s)
	}
	frame := wait(func(l string) bool { return strings.Contains(l, "ai:streamChunk") })
	if !strings.Contains(frame, `"chunk":"你好"`) || !strings.Contains(frame, `"requestId":"r1"`) {
		t.Errorf("流式块载荷不符：%s", frame)
	}
}
