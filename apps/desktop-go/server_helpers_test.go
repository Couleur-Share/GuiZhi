package main

// 服务端测试公共夹具：在临时目录拉起真实 Library + Bridge + HTTPServer，只用 httptest 内存端口。
// Shared fixtures for TestServer*; no fixed ports, no desktop shell.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testAdminToken = "test-admin-token-0123456789"
	testMasterKey  = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
)

type serverFixture struct {
	t    *testing.T
	rt   *serverRuntime
	hs   *HTTPServer
	ts   *httptest.Server
	dir  string
	opts ServerOptions
}

// newServerFixture 拉起服务；masterKey 为空表示不配置主密钥。mcp 为 nil 时 /mcp 返回 501。
func newServerFixture(t *testing.T, masterKey, webDist string, mcp http.Handler) *serverFixture {
	t.Helper()
	dir := t.TempDir()
	box, err := newSecretBox(masterKey)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := bootServerLibrary(context.Background(), dir, box)
	if err != nil {
		t.Fatal(err)
	}
	opts := ServerOptions{Lib: rt.Lib, Bridge: rt.Bridge, DataDir: dir, WebDistDir: webDist,
		MasterKey: masterKey, AdminToken: testAdminToken, MCPHandler: mcp}
	hs, err := NewHTTPServer(opts)
	if err != nil {
		rt.Shutdown()
		t.Fatal(err)
	}
	ts := httptest.NewServer(hs)
	t.Cleanup(func() { // LIFO：先断连接，再关内核，最后由 TempDir 清理目录
		ts.CloseClientConnections()
		hs.Close()
		ts.Close()
		rt.Shutdown()
		// Windows 实时杀毒偶发短时占用刚关闭的 SQLite / clean-shutdown 文件导致 DELETE_PENDING；
		// 有界重试仅吸收瞬时占用，真正句柄未释放仍会在后续 TempDir RemoveAll 暴露。
		dataDir := filepath.Join(dir, "data")
		for range 10 {
			if os.RemoveAll(dataDir) == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	return &serverFixture{t: t, rt: rt, hs: hs, ts: ts, dir: dir, opts: opts}
}

// do 发请求；token 非空时带 Bearer。
func (f *serverFixture) do(method, path, token string, body io.Reader, hdr ...string) *http.Response {
	f.t.Helper()
	req, err := http.NewRequest(method, f.ts.URL+path, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp
}

func srvBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *serverFixture) getJSON(path string, want int) map[string]any {
	f.t.Helper()
	resp := f.do("GET", path, testAdminToken, nil)
	return f.decode(resp, want)
}

func (f *serverFixture) postJSON(path string, v any, want int) map[string]any {
	f.t.Helper()
	b, _ := json.Marshal(v)
	resp := f.do("POST", path, testAdminToken, bytes.NewReader(b), "Content-Type", "application/json")
	return f.decode(resp, want)
}

func (f *serverFixture) decode(resp *http.Response, want int) map[string]any {
	f.t.Helper()
	body := srvBody(f.t, resp)
	if resp.StatusCode != want {
		f.t.Fatalf("状态码 = %d，期望 %d，响应：%s", resp.StatusCode, want, body)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(body), &out)
	return out
}

func srvStatus(resp *http.Response) int {
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func srvMustNotContain(t *testing.T, what, haystack string, needles ...string) {
	t.Helper()
	for _, n := range needles {
		if n != "" && strings.Contains(haystack, n) {
			t.Errorf("%s 不应包含机密 %q", what, n)
		}
	}
}
