package mcpcore

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReadOnlyDSN(t *testing.T) {
	abs := func(p string) string { a, _ := filepath.Abs(p); return a }
	dsn := readOnlyDSN(filepath.Join("some dir", "我的 #库%1", "knowledge.db"))
	if !strings.HasPrefix(dsn, "file:///") && !strings.HasPrefix(dsn, "file://") {
		t.Errorf("应是 file: URI：%s", dsn)
	}
	for _, bad := range []string{" ", "#", "我"} {
		if strings.Contains(strings.SplitN(dsn, "?", 2)[0], bad) {
			t.Errorf("路径部分不应含未转义的 %q：%s", bad, dsn)
		}
	}
	if !strings.HasSuffix(dsn, "?mode=ro&_pragma=busy_timeout(8000)") {
		t.Errorf("缺少只读与 busy_timeout：%s", dsn)
	}
	if runtime.GOOS == "windows" {
		if got := readOnlyDSN(`C:\Users\a b\knowledge.db`); got != "file:///C:/Users/a%20b/knowledge.db?mode=ro&_pragma=busy_timeout(8000)" {
			t.Errorf("盘符路径：%s", got)
		}
		_ = abs
	}
}

// 数据目录里含空格、#、%、中文时仍能只读打开并查询。
func TestOpenStoreWithAwkwardPath(t *testing.T) {
	base := filepath.Join(t.TempDir(), "用户 数据 #1 100%")
	dir := filepath.Join(base, "x")
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "data", "knowledge.db")
	db := openRW(t, dbPath)
	exec(t, db, testSchema)
	insertCollection(t, db, "c1", "合集一", 1)
	db.Close()

	st, err := openStore(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("打开失败：%v", err)
	}
	defer st.close()
	cols, err := st.collections(context.Background())
	if err != nil || len(cols) != 1 || cols[0].name != "合集一" {
		t.Fatalf("查询结果不对：%v %v", cols, err)
	}
	// 只读：写入必须失败
	if _, err := st.db.Exec("DELETE FROM collections"); err == nil {
		t.Errorf("只读连接不应允许写入")
	}
}

// WAL 模式下，写连接仍然开着、最近的写入还在 -wal 里时，只读连接必须读到它们（用户的归知正在运行时的真实场景）。
func TestReadOnlyOpenSeesUncheckpointedWAL(t *testing.T) {
	dir := newFixtureDir(t)
	dbPath := filepath.Join(dir, "data", "knowledge.db")
	rw := openRW(t, dbPath)
	defer rw.Close()
	exec(t, rw, "PRAGMA journal_mode=WAL")
	exec(t, rw, "PRAGMA wal_autocheckpoint=0") // 不自动检查点：数据只存在于 -wal
	insertCollection(t, rw, "c-wal", "只在 WAL 里", 1)
	insertItem(t, rw, fixtureItem{id: "w1", title: "WAL 条目", content: "wal-only-marker 内容", collectionID: "c-wal"})
	if st, err := os.Stat(dbPath + "-wal"); err != nil || st.Size() == 0 {
		t.Fatalf("前置条件：-wal 应存在且非空：%v", err)
	}

	text, isErr := callTool(t, dir, "search_knowledge", map[string]any{"query": "wal-only-marker"})
	if isErr || !strings.Contains(text, "id=w1") || !strings.Contains(text, "collection=只在 WAL 里") {
		t.Errorf("应读到仅存在于 -wal 的写入：%q", text)
	}
	if text, isErr = callTool(t, dir, "read_item", map[string]any{"id": "w1"}); isErr || !strings.Contains(text, "# WAL 条目") {
		t.Errorf("read_item 应读到 -wal 里的条目：%q", text)
	}
}

// 写连接在两次工具调用之间继续写入：MCP 连接保持打开，仍能看到新提交的数据。
func TestOpenConnectionSeesLaterCommits(t *testing.T) {
	dir := seedStandardFixture(t)
	rw := openRW(t, filepath.Join(dir, "data", "knowledge.db"))
	defer rw.Close()
	exec(t, rw, "PRAGMA journal_mode=WAL")

	srv := &server{dataDir: dir, version: "t"}
	defer srv.close()
	ctx := context.Background()
	st, _, err := srv.openStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	q := func() string {
		text, err := st.mcpSearch(ctx, searchInput{query: ptr("zzlatemarker")}, defaultScope())
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	if !strings.HasPrefix(q(), "没有找到") {
		t.Fatalf("前置：不应命中")
	}
	insertItem(t, rw, fixtureItem{id: "late", title: "后加的条目", content: "zzlatemarker 内容"})
	if text := q(); !strings.Contains(text, "id=late") {
		t.Errorf("新提交的数据应可见：%q", text)
	}
}

func ptr[T any](v T) *T { return &v }
