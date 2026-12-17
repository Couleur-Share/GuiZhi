package main

// 归知 2.0 / M1 终审修复回归：ai-models.json 的 apiKey 服务端落盘加密、MCP Token 管理频道仅限管理员。
// Regression tests: apiKey encrypted at rest on the server; mcp token channels are admin-only.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testAIKeyPlain = "sk-secret-test-9999"

func testAISettingsPayload() map[string]any {
	const apiURL = "https://api.example.com/v1"
	return map[string]any{
		"aiProviders": []any{map[string]any{"id": "p1", "provider": "OpenAI", "apiUrl": apiURL, "apiKey": testAIKeyPlain}},
		"aiModels": []any{map[string]any{"id": "m1", "providerId": "p1", "provider": "OpenAI", "apiUrl": apiURL,
			"apiKey": testAIKeyPlain, "model": "gpt-test", "isDefault": true, "capabilities": map[string]any{"chat": true}}},
	}
}

func TestServerAIConfigKeyEncryptedAtRest(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	f.postJSON("/api/rpc/settings:set", []any{testAISettingsPayload()}, 200)

	disk, err := os.ReadFile(filepath.Join(f.rt.Paths.ConfigDir(), "ai-models.json"))
	if err != nil {
		t.Fatal(err)
	}
	srvMustNotContain(t, "ai-models.json", string(disk), testAIKeyPlain, testMasterKey)
	if n := strings.Count(string(disk), sealedPrefix); n != 2 {
		t.Fatalf("providers 与 models 的 apiKey 都应加密，enc:v1: 出现 %d 次：\n%s", n, disk)
	}

	// 再保存一次（模拟改路由）：不得重复加密，读回仍是明文
	f.postJSON("/api/rpc/settings:set", []any{map[string]any{"modelRouteDefaults": map[string]any{"mainText": "m1"}}}, 200)
	disk2, _ := os.ReadFile(filepath.Join(f.rt.Paths.ConfigDir(), "ai-models.json"))
	srvMustNotContain(t, "二次保存后的 ai-models.json", string(disk2), testAIKeyPlain)
	if strings.Contains(string(disk2), sealedPrefix+sealedPrefix) {
		t.Error("不得重复加密")
	}

	// HTTP 只返回引用，进程内配置仍可正常解密。
	got := f.postJSON("/api/rpc/settings:get", []any{}, 200)
	provs, _ := got["aiProviders"].([]any)
	srvMustNotContain(t, "Web 设置", string(srvJSON(t, got)), testAIKeyPlain, "aiApiKey", "\"apiKey\"")
	if len(provs) != 1 || provs[0].(map[string]any)["credentialRef"] != "guizhi-ref:p:p1" {
		t.Fatal("缺少供应商引用")
	}
	cfg, err := f.rt.Lib.readAIConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].vals["apiKey"] != testAIKeyPlain ||
		len(cfg.Models) != 1 || cfg.Models[0].vals["apiKey"] != testAIKeyPlain {
		t.Fatalf("readAIConfig 应解出明文：%+v", cfg)
	}
}

// 兼容迁移来的旧明文；换了主密钥解不开时返回脱敏错误，不回显密文与明文。
func TestServerAIConfigLegacyPlaintextAndWrongKey(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	legacy := `{"kind":"guizhi-ai-config","version":1,"updatedAt":"2026-01-01T00:00:00.000Z","providers":[` +
		`{"id":"p1","provider":"OpenAI","apiProtocol":"openai","apiKey":"` + testAIKeyPlain + `","apiUrl":"https://api.example.com/v1","enabled":true}],"models":[],"modelRouteDefaults":{}}`
	if err := os.WriteFile(f.rt.Lib.aiConfigPath(), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := f.rt.Lib.readAIConfig()
	if err != nil || cfg.Providers[0].vals["apiKey"] != testAIKeyPlain {
		t.Fatalf("旧明文应可读：%v", err)
	}
	// 下一次写入把旧明文升级为密文
	f.postJSON("/api/rpc/settings:set", []any{map[string]any{"modelRouteDefaults": map[string]any{}}}, 200)
	disk, _ := os.ReadFile(f.rt.Lib.aiConfigPath())
	srvMustNotContain(t, "升级后的 ai-models.json", string(disk), testAIKeyPlain)

	other, err := newSecretBox(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	saved := f.rt.Lib.secretBox
	f.rt.Lib.secretBox = other
	_, err = f.rt.Lib.readAIConfig()
	f.rt.Lib.secretBox = saved
	if err == nil {
		t.Fatal("主密钥不匹配应报错")
	}
	srvMustNotContain(t, "错误信息", err.Error(), testAIKeyPlain, testMasterKey, sealedPrefix)
}

func TestServerAIConfigPlaintextUnchangedWithoutBox(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	// 无主密钥：带 apiKey 的 settings:set 仍被守卫拒绝（409），且不落盘
	resp := f.do("POST", "/api/rpc/settings:set", testAdminToken, bytes.NewReader(srvJSON(t, []any{testAISettingsPayload()})))
	body := srvBody(t, resp)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("无主密钥写 AI 配置应 409，实际 %d：%s", resp.StatusCode, body)
	}
	srvMustNotContain(t, "错误响应", body, testAIKeyPlain)
	if _, err := os.Stat(f.rt.Lib.aiConfigPath()); err == nil {
		t.Error("被拒绝的写入不应落盘")
	}
	// secretBox 为 nil（桌面端）时落盘行为不变：明文
	parsed, err := parseOrdered(srvJSON(t, testAISettingsPayload()["aiProviders"]))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.rt.Lib.replaceAIConfig(parsed.([]any), nil, nil); err != nil {
		t.Fatal(err)
	}
	disk, _ := os.ReadFile(f.rt.Lib.aiConfigPath())
	if !strings.Contains(string(disk), testAIKeyPlain) || strings.Contains(string(disk), sealedPrefix) {
		t.Errorf("无 secretBox 时应保持明文：\n%s", disk)
	}
}

func srvJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// MCP Token 管理频道：设备令牌 403；管理令牌与 Web 会话 200。
func TestServerMCPTokenChannelsAdminOnly(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	issued := f.postJSON("/api/auth/tokens", map[string]string{"name": "pixel"}, 201)
	device, _ := issued["token"].(string)
	if !strings.HasPrefix(device, "gzt_") {
		t.Fatalf("设备令牌形态不对：%q", device)
	}
	args := map[string][]byte{
		"settings:get":               []byte("[]"),
		"settings:set":               []byte("[{}]"),
		"ai:httpRequest":             []byte("[{}]"),
		"ai:httpStream":              []byte("[{}]"),
		"ai:usageClear":              []byte("[]"),
		"themedReading:searchConfig": []byte("[]"),
		"mcp:createToken":            srvJSON(t, []any{map[string]any{"name": "Agent", "mode": "all"}}),
		"mcp:listTokens":             []byte("[]"),
		"mcp:revokeToken":            srvJSON(t, []any{map[string]any{"id": "nope"}}),
		"mcp:updateTokenScope":       srvJSON(t, []any{map[string]any{"id": "nope", "mode": "all"}}),
		// 空配置：管理员得到「转写模型配置不完整」的 200 业务失败，不发任何出站请求
		"media:testTranscription": srvJSON(t, []any{map[string]any{}}),
	}
	if len(args) != len(serverAdminOnlyChannels) {
		t.Fatalf("测试应覆盖全部 %d 个管理员专属频道", len(serverAdminOnlyChannels))
	}
	login := f.do("POST", "/api/auth/login", "", bytes.NewReader(srvJSON(t, map[string]string{"password": testAdminToken})))
	var cookie *http.Cookie
	for _, c := range login.Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	_ = srvBody(t, login)
	if cookie == nil {
		t.Fatal("登录未拿到会话 Cookie")
	}
	for ch, body := range args {
		if !serverAdminOnlyChannels[ch] {
			t.Errorf("%s 应在 serverAdminOnlyChannels", ch)
		}
		if s := srvStatus(f.do("POST", "/api/rpc/"+ch, device, bytes.NewReader(body))); s != http.StatusForbidden {
			t.Errorf("设备令牌调用 %s 应 403，实际 %d", ch, s)
		}
		want := http.StatusOK
		if ch == chAIHTTPStream {
			want = http.StatusConflict
		}
		if s := srvStatus(f.do("POST", "/api/rpc/"+ch, testAdminToken, bytes.NewReader(body))); s != want {
			t.Errorf("管理令牌调用 %s 期望 %d，实际 %d", ch, want, s)
		}
		req, _ := http.NewRequestWithContext(context.Background(), "POST", f.ts.URL+"/api/rpc/"+ch, bytes.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Origin", f.ts.URL)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if s := srvStatus(resp); s != want {
			t.Errorf("Web 会话调用 %s 期望 %d，实际 %d", ch, want, s)
		}
	}
	// 非管理员频道仍对设备令牌开放
	if s := srvStatus(f.do("POST", "/api/rpc/tag:list", device, strings.NewReader("[]"))); s != http.StatusOK {
		t.Errorf("设备令牌调用普通频道应 200，实际 %d", s)
	}
}
