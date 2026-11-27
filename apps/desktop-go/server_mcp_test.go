package main

// Remote HTTP MCP 2.0：协议层、鉴权与 Token 存储。可见范围与写工具的安全铁律见 server_mcp_scope_test.go。
// 全部用内存 httptest 与临时目录，不碰用户数据目录。

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type remoteMCPEnv struct {
	t      *testing.T
	lib    *Library
	dir    string
	h      http.Handler
	tokens *mcpTokenStore
	ids    map[string]string // 种子数据的别名 → id
}

func newRemoteMCPEnv(t *testing.T) *remoteMCPEnv {
	t.Helper()
	dir := t.TempDir()
	lib := newV2Library(t)
	lib.configDir = dir
	return &remoteMCPEnv{t: t, lib: lib, dir: dir, h: newRemoteMCPHandler(lib, dir, nil), tokens: mcpTokensFor(dir), ids: map[string]string{}}
}

// token 签发一枚 Token 并返回明文。
func (e *remoteMCPEnv) token(scope mcpScope, write bool) string {
	e.t.Helper()
	_, plain, err := e.tokens.Create("测试 Token", scope, write)
	if err != nil {
		e.t.Fatal(err)
	}
	return plain
}

var (
	scopeAll      = mcpScope{Mode: "all", AllowedCollections: []string{}, AllowUncategorized: true}
	scopeNothing  = mcpScope{Mode: "selected", AllowedCollections: []string{}}
	scopeSelected = func(uncategorized bool, ids ...string) mcpScope {
		return mcpScope{Mode: "selected", AllowedCollections: ids, AllowUncategorized: uncategorized}
	}
)

func (e *remoteMCPEnv) post(token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *remoteMCPEnv) rpc(token, method string, params any) (int, map[string]any) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	rec := e.post(token, string(body))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// call 调用工具并返回 result；JSON-RPC 级错误直接让测试失败。
func (e *remoteMCPEnv) call(token, tool string, args any) map[string]any {
	e.t.Helper()
	code, resp := e.rpc(token, "tools/call", map[string]any{"name": tool, "arguments": args})
	res, _ := resp["result"].(map[string]any)
	if code != http.StatusOK || res == nil {
		e.t.Fatalf("tools/call %s 应返回 result，实际 %d %v", tool, code, resp)
	}
	return res
}

func resultText(res map[string]any) string {
	parts, _ := res["content"].([]any)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(str(p.(map[string]any)["text"]))
	}
	return b.String()
}

func isErrorResult(res map[string]any) bool { v, _ := res["isError"].(bool); return v }

// structured 取结构化结果（JSON 往返后的 map）。
func structured(t *testing.T, res map[string]any) map[string]any {
	t.Helper()
	if isErrorResult(res) {
		t.Fatalf("工具返回了错误：%s", resultText(res))
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(resultText(res)), &out); err != nil {
		t.Fatalf("结果不是 JSON：%v\n%s", err, resultText(res))
	}
	return out
}

func toolNames(t *testing.T, e *remoteMCPEnv, token string) []string {
	t.Helper()
	_, resp := e.rpc(token, "tools/list", nil)
	var names []string
	for _, tool := range resp["result"].(map[string]any)["tools"].([]any) {
		names = append(names, str(tool.(map[string]any)["name"]))
	}
	return names
}

func TestRemoteMCPRejectsUnauthenticated(t *testing.T) {
	e := newRemoteMCPEnv(t)
	good := e.token(scopeAll, false)
	if rec := e.post("", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("无 Token 应 401 并带 WWW-Authenticate，实际 %d", rec.Code)
	}
	if rec := e.post("gzmcp_wrong", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("错误 Token 应 401，实际 %d", rec.Code)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest(method, "/mcp", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("未鉴权的 %s 也应 401，实际 %d", method, rec.Code)
		}
	}
	if code, _ := e.rpc(good, "ping", nil); code != http.StatusOK {
		t.Fatalf("有效 Token 应通过，实际 %d", code)
	}
	recs, _ := e.tokens.List()
	if ok, err := e.tokens.Revoke(recs[0].ID); !ok || err != nil {
		t.Fatalf("吊销失败：%v %v", ok, err)
	}
	if code, _ := e.rpc(good, "ping", nil); code != http.StatusUnauthorized {
		t.Errorf("吊销后的 Token 应 401，实际 %d", code)
	}
}

func TestRemoteMCPStreamableHTTPBasics(t *testing.T) {
	e := newRemoteMCPEnv(t)
	tok := e.token(scopeAll, false)

	code, resp := e.rpc(tok, "initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	res, _ := resp["result"].(map[string]any)
	if code != 200 || res["protocolVersion"] != "2025-11-25" || !strings.Contains(str(res["instructions"]), "T1") {
		t.Errorf("initialize 应协商 2025-11-25 并带信源说明，实际 %d %v", code, resp)
	}
	if _, resp := e.rpc(tok, "initialize", map[string]any{"protocolVersion": "2099-01-01"}); resp["result"].(map[string]any)["protocolVersion"] != "2025-11-25" {
		t.Errorf("未知版本应回落到最新版本：%v", resp)
	}
	if rec := e.post(tok, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Errorf("通知应 202 无正文，实际 %d %q", rec.Code, rec.Body.String())
	}
	if _, resp := e.rpc(tok, "no/such", nil); resp["error"].(map[string]any)["code"] != float64(-32601) {
		t.Errorf("未知方法应 -32601：%v", resp)
	}
	if code, resp := e.rpc(tok, "tools/call", map[string]any{"name": "delete_item", "arguments": map[string]any{}}); code != 200 || resp["error"] == nil {
		t.Errorf("不存在删除类工具，调用应报 JSON-RPC 错误：%v", resp)
	}

	get := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	get.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, get)
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "POST") {
		t.Errorf("GET 应 405 并声明 Allow，实际 %d", rec.Code)
	}
	del := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
	del.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, del)
	if rec.Code != http.StatusNoContent {
		t.Errorf("DELETE 应 204，实际 %d", rec.Code)
	}

	if rec := e.post(tok, "{不是 json"); rec.Code != http.StatusBadRequest {
		t.Errorf("坏 JSON 应 400，实际 %d", rec.Code)
	}
	if rec := e.post(tok, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`); rec.Code != http.StatusBadRequest {
		t.Errorf("批量请求应 400，实际 %d", rec.Code)
	}
	huge := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", remoteMCPMaxBody) + `"}}`
	if rec := e.post(tok, huge); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("超过 2 MiB 应 413，实际 %d", rec.Code)
	}

	cross := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	cross.Header.Set("Authorization", "Bearer "+tok)
	cross.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, cross)
	if rec.Code != http.StatusForbidden {
		t.Errorf("跨源（DNS 重绑定）请求应 403，实际 %d", rec.Code)
	}
}

func TestRemoteMCPToolsListHidesWriteToolsForReadOnlyToken(t *testing.T) {
	e := newRemoteMCPEnv(t)
	ro, rw := e.token(scopeAll, false), e.token(scopeAll, true)

	readOnly := strings.Join(toolNames(t, e, ro), ",")
	if readOnly != "list_taxonomy,search_knowledge,read_item,search_wiki,read_wiki" {
		t.Errorf("只读 Token 只应看到 5 个读工具，实际 %s", readOnly)
	}
	if got := toolNames(t, e, rw); len(got) != 7 || got[5] != "save_note" || got[6] != "organize_items" {
		t.Errorf("写 Token 应看到 7 个工具，实际 %v", got)
	}
	for _, tool := range []string{"save_note", "organize_items"} {
		res := e.call(ro, tool, map[string]any{"title": "x", "content": "y", "ids": []string{"a"}, "addTags": []string{"t"}})
		if !isErrorResult(res) || !strings.Contains(resultText(res), "拒绝") {
			t.Errorf("只读 Token 调用 %s 必须明确拒绝：%s", tool, resultText(res))
		}
	}
	if n := v2Count(t, e.lib, "SELECT COUNT(*) FROM knowledge_items"); n != 0 {
		t.Errorf("被拒绝的写调用不应写入任何条目，实际 %d 条", n)
	}
}

func TestRemoteMCPTokenStoreKeepsOnlyHashes(t *testing.T) {
	dir := t.TempDir()
	store := mcpTokensFor(dir)
	rec, plain, err := store.Create("Cursor", scopeSelected(false, "c1"), false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, mcpTokensFileName))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(plain)) || !bytes.Contains(data, []byte(hashMCPToken(plain))) || rec.TokenHash != hashMCPToken(plain) {
		t.Errorf("磁盘上只能有哈希，不能有明文：%s", data)
	}
	if got, ok := store.Resolve(plain); !ok || got.ID != rec.ID || got.Scope.Mode != "selected" || got.Scope.AllowedCollections[0] != "c1" {
		t.Errorf("按明文应解析出原记录：%+v %v", got, ok)
	}
	if _, ok := store.Resolve(plain + "x"); ok {
		t.Error("近似的 Token 不应通过")
	}
	if _, _, err := store.Create("  ", scopeAll, false); err == nil {
		t.Error("空名称应拒绝")
	}
	if err := os.WriteFile(filepath.Join(dir, mcpTokensFileName), []byte("{坏"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Create("另一个", scopeAll, false); err == nil {
		t.Error("文件损坏时不应静默覆盖")
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, mcpTokensFileName)); string(raw) != "{坏" {
		t.Error("损坏的文件应原样保留，交给用户处理")
	}
}

func TestRemoteMCPBridgeTokenHandlers(t *testing.T) {
	lib := newV2Library(t)
	lib.configDir = t.TempDir()
	b := &Bridge{handlers: map[string]handler{}}
	lib.registerMcpTokens(b)
	call := func(name string, arg any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(arg)
		out, err := b.handlers[name](context.Background(), []json.RawMessage{raw})
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)
	}

	if r := call("mcp:createToken", map[string]any{"name": "缺 mode"}); r["success"] != false {
		t.Errorf("没有明确 mode 应拒绝：%v", r)
	}
	created := call("mcp:createToken", map[string]any{"name": "Agent", "mode": "selected", "allowedCollectionIds": []string{"c1", "c1"}, "allowWrite": true})
	token, _ := created["token"].(string)
	record := created["record"].(map[string]any)
	if created["success"] != true || !strings.HasPrefix(token, mcpTokenPrefix) || record["allowWrite"] != true || len(record["allowedCollectionIds"].([]string)) != 1 {
		t.Fatalf("签发结果不对：%v", created)
	}
	list := call("mcp:listTokens", nil)["tokens"].([]map[string]any)
	if len(list) != 1 || strings.Contains(toJSON(list), token) || strings.Contains(toJSON(list), "tokenHash") {
		t.Errorf("列表不能含明文或哈希：%s", toJSON(list))
	}
	id := record["id"].(string)
	updated := call("mcp:updateTokenScope", map[string]any{"id": id, "mode": "all", "allowWrite": false})
	if r := updated["record"].(map[string]any); updated["success"] != true || r["mode"] != "all" || r["allowWrite"] != false {
		t.Errorf("更新结果不对：%v", updated)
	}
	if r := call("mcp:revokeToken", map[string]any{"id": id}); r["success"] != true {
		t.Errorf("吊销失败：%v", r)
	}
	if r := call("mcp:revokeToken", map[string]any{"id": id}); r["success"] != false {
		t.Errorf("重复吊销应报找不到：%v", r)
	}
	if _, ok := mcpTokensFor(lib.configDir).Resolve(token); ok {
		t.Error("吊销后 Token 不应再可用")
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
