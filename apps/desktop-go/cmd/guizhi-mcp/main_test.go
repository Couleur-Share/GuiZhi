package main

// 端到端：真实编译 -H=windowsgui 的独立二进制，经管道走完 initialize → tools/list → search_knowledge → read_item；
// 并校验依赖纯度（不得链入 mygo / viva / goja / goleveldb）。

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const e2eSchema = `
CREATE TABLE collections (id TEXT PRIMARY KEY, name TEXT NOT NULL, icon TEXT, sort_order INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE TABLE tags (id TEXT PRIMARY KEY, name TEXT NOT NULL, color_key TEXT NOT NULL DEFAULT 'gray', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE TABLE knowledge_items (
  id TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '', content TEXT NOT NULL DEFAULT '', summary TEXT, transcript TEXT,
  item_type TEXT NOT NULL DEFAULT 'note', status TEXT NOT NULL DEFAULT 'active', collection_id TEXT,
  is_favorite INTEGER NOT NULL DEFAULT 0, is_pinned INTEGER NOT NULL DEFAULT 0,
  review_status TEXT NOT NULL DEFAULT 'clear', review_reasons TEXT, deleted_at INTEGER,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE TABLE knowledge_item_tags (item_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY (item_id, tag_id));
CREATE TABLE source_records (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, source_type TEXT NOT NULL, source_uri TEXT, access_uri TEXT,
  normalized_uri TEXT, content_hash TEXT, platform TEXT, captured_at INTEGER NOT NULL);
CREATE VIRTUAL TABLE knowledge_fts USING fts5(item_id UNINDEXED, title, user_note, content, tags);
INSERT INTO knowledge_items (id, title, content, created_at, updated_at) VALUES ('e2e-1', 'standalone smoke', 'hello standalone mcp zebra', 1, 2);
INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES ('e2e-1', 'standalone smoke', 'hello standalone mcp zebra', '');
`

func TestStandaloneBinaryEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过真实编译")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("找不到 go 工具链")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "guizhi-mcp")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	// -H=windowsgui 仅 Windows 链接器认；其他平台忽略该标志会报错，所以按平台拼。
	ldflags := "-s -w"
	if runtime.GOOS == "windows" {
		ldflags += " -H=windowsgui"
	}
	build := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", exe, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编译失败：%v\n%s", err, out)
	}

	userData := filepath.Join(dir, "ud")
	for _, sub := range []string{"data", "config"} {
		if err := os.MkdirAll(filepath.Join(userData, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(userData, "data", "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(e2eSchema); err != nil {
		t.Fatal(err)
	}
	db.Close()

	cmd := exec.Command(exe, "-userdata", userData)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	reader := bufio.NewReader(stdout)

	ask := func(line string) map[string]any {
		t.Helper()
		if _, err := stdin.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
		type res struct {
			s   string
			err error
		}
		ch := make(chan res, 1)
		go func() { s, err := reader.ReadString('\n'); ch <- res{s, err} }()
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatalf("读响应失败：%v stderr=%s", r.err, stderr.String())
			}
			var v map[string]any
			if err := json.Unmarshal([]byte(r.s), &v); err != nil {
				t.Fatalf("stdout 出现非 JSON：%q", r.s)
			}
			return v
		case <-time.After(30 * time.Second):
			t.Fatalf("等待响应超时 stderr=%s", stderr.String())
			return nil
		}
	}
	text := func(v map[string]any) string {
		t.Helper()
		result, _ := v["result"].(map[string]any)
		if result == nil || result["isError"] == true {
			t.Fatalf("工具调用失败：%v", v)
		}
		return result["content"].([]any)[0].(map[string]any)["text"].(string)
	}

	initResp := ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if _, ok := initResp["result"].(map[string]any)["serverInfo"]; !ok {
		t.Fatalf("initialize 缺 serverInfo：%v", initResp)
	}
	if _, err := stdin.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	list := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if n := len(list["result"].(map[string]any)["tools"].([]any)); n != 2 {
		t.Fatalf("工具数应为 2，实际 %d", n)
	}
	if s := text(ask(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"zebra"}}}`)); !strings.Contains(s, "e2e-1") {
		t.Fatalf("检索结果缺少 e2e-1：%s", s)
	}
	if s := text(ask(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_item","arguments":{"id":"e2e-1"}}}`)); !strings.Contains(s, "hello standalone mcp zebra") {
		t.Fatalf("read_item 缺少正文：%s", s)
	}
	_ = stdin.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stdin 关闭后应干净退出：%v stderr=%s", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stdin 关闭后进程未退出")
	}
}

// 依赖纯度：独立版不得链入 GUI / JS 引擎 / LevelDB。
// 模块名 guizhi-mygo-shell 含 mygo，所以匹配的是具体的第三方包路径而不是裸词。
func TestStandaloneDependencyPurity(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("找不到 go 工具链")
	}
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", ".").Output()
	if err != nil {
		t.Fatalf("go list 失败：%v", err)
	}
	banned := regexp.MustCompile(`egoist/mygo|vivaui/viva|dop251/goja|goleveldb`)
	for _, pkg := range strings.Fields(string(out)) {
		if banned.MatchString(pkg) {
			t.Errorf("独立版不应依赖 %s", pkg)
		}
	}
}
