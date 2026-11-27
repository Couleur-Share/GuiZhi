package mcpcore

// 测试夹具：用 modernc 建一个最小但结构与生产一致的知识库（含 FTS5），再喂给 RunStdio。

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSchema = `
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
`

// legacyFtsSchema 是迁移 0040 之前的四列索引结构，用来验证旧库的权重回退。
const legacyFtsSchema = `CREATE VIRTUAL TABLE knowledge_fts USING fts5(item_id UNINDEXED, title, content, tags);`

// segmentForTest 与生产的 SegmentTextForFts 等价（CJK 逐字、其余按空白分词），只在测试里造索引用。
func segmentForTest(text string) string {
	var b strings.Builder
	for _, r := range text {
		if isCjkChar(r) {
			b.WriteString(" " + string(r) + " ")
		} else {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

type fixtureItem struct {
	id, title, content, summary, transcript, itemType string
	userNote                                          string // 只进 FTS 的 user_note 列（测试夹具的条目表没有该列，读路径也不读它）
	collectionID                                      string
	platform, sourceURI                               string
	tags                                              []string
	updatedAt                                         int64
	deleted, archived                                 bool
}

// newFixtureDir 建 <dir>/data/knowledge.db 并返回 userData 目录。
func newFixtureDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	db := openRW(t, filepath.Join(dir, "data", "knowledge.db"))
	defer db.Close()
	if _, err := db.Exec(testSchema); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openRW(t *testing.T, path string) *sql.DB {
	t.Helper()
	// 路径经 URL 转义，数据目录里含 #、% 时也能建库
	db, err := sql.Open("sqlite", fileURI(path, "_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func insertCollection(t *testing.T, db *sql.DB, id, name string, order int) {
	t.Helper()
	exec(t, db, "INSERT INTO collections (id, name, sort_order, created_at, updated_at) VALUES (?, ?, ?, 1, 1)", id, name, order)
}

func insertItem(t *testing.T, db *sql.DB, it fixtureItem) {
	t.Helper()
	if it.itemType == "" {
		it.itemType = "note"
	}
	if it.updatedAt == 0 {
		it.updatedAt = 1_700_000_000_000
	}
	status := "active"
	if it.archived {
		status = "archived"
	}
	var deleted any
	if it.deleted {
		deleted = int64(5)
	}
	var coll, summary, transcript any
	if it.collectionID != "" {
		coll = it.collectionID
	}
	if it.summary != "" {
		summary = it.summary
	}
	if it.transcript != "" {
		transcript = it.transcript
	}
	exec(t, db, `INSERT INTO knowledge_items (id, title, content, summary, transcript, item_type, status, collection_id, deleted_at, created_at, updated_at)
	  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, it.id, it.title, it.content, summary, transcript, it.itemType, status, coll, deleted, it.updatedAt-1000, it.updatedAt)
	for _, name := range it.tags {
		exec(t, db, "INSERT OR IGNORE INTO tags (id, name, created_at, updated_at) VALUES (?, ?, 1, 1)", "tag-"+name, name)
		exec(t, db, "INSERT INTO knowledge_item_tags (item_id, tag_id) VALUES (?, ?)", it.id, "tag-"+name)
	}
	if it.platform != "" || it.sourceURI != "" {
		exec(t, db, `INSERT INTO source_records (id, item_id, source_type, source_uri, platform, captured_at) VALUES (?, ?, 'url', ?, ?, ?)`,
			"src-"+it.id, it.id, nullable(it.sourceURI), nullable(it.platform), it.updatedAt)
	}
	exec(t, db, "INSERT INTO knowledge_fts (item_id, title, user_note, content, tags) VALUES (?, ?, ?, ?, ?)",
		it.id, segmentForTest(it.title), segmentForTest(it.userNote), segmentForTest(it.content), segmentForTest(strings.Join(it.tags, " ")))
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// seedStandardFixture 写入一组覆盖常见分支的条目，返回 userData 目录。
func seedStandardFixture(t *testing.T) string {
	t.Helper()
	dir := newFixtureDir(t)
	db := openRW(t, filepath.Join(dir, "data", "knowledge.db"))
	defer db.Close()
	insertCollection(t, db, "c-dev", "开发笔记", 1)
	insertCollection(t, db, "c-life", "生活", 2)
	insertCollection(t, db, "c-empty", "Empty", 3)
	long := strings.Repeat("无关内容。", 30) + "归知的全文检索使用 FTS5，中文按字分词。" + strings.Repeat("后续补充。", 40)
	for _, it := range []fixtureItem{
		{id: "a1", title: "归知检索设计", content: "# 检索\n\n归知使用 SQLite FTS5 做全文检索，**中文**按字分词。\n\n```go\nfmt.Println(1)\n```", collectionID: "c-dev",
			platform: "web", sourceURI: "https://example.com/a1", tags: []string{"检索", "sqlite"}, updatedAt: 1_700_000_300_000},
		{id: "a2", title: "视频：Go 并发", itemType: "video", collectionID: "c-dev", platform: "bilibili", sourceURI: "https://b23.tv/x",
			content:    "> 平台：bilibili · 作者：老王 · 时长：10:00\n> 原标题：Go 并发入门\n\n正文：goroutine 与 channel 的全文介绍。\n\n![图](local-image://abc.png)",
			transcript: "大家好今天讲 us state 与 goroutine。" + strings.Repeat("这是口播文字稿内容。", 40), summary: "讲解 Go 并发", updatedAt: 1_700_000_200_000},
		{id: "a3", title: "买菜清单", content: "鸡蛋 牛奶 面包，检索不到技术内容", collectionID: "c-life", updatedAt: 1_700_000_100_000},
		{id: "a4", title: "无合集笔记 inbox", content: "inbox 里的零散想法：全文检索也许有用", updatedAt: 1_700_000_050_000},
		{id: "a5", title: "已归档的检索", content: "归档条目也要能被检索到", archived: true, collectionID: "c-dev", updatedAt: 1_700_000_040_000},
		{id: "a6", title: "回收站里的检索", content: "回收站条目不应出现在检索里", deleted: true, collectionID: "c-dev", updatedAt: 1_700_000_030_000},
		{id: "a7", title: "长文", content: long, updatedAt: 1_700_000_020_000},
		{id: "a8", title: "", content: "没有标题的条目 untitled-marker", updatedAt: 1_700_000_010_000},
	} {
		insertItem(t, db, it)
	}
	return dir
}

// rpcLines 把 jsonl 响应按 id 解析成 map。
func parseResponses(t *testing.T, out string) []map[string]any {
	t.Helper()
	var res []map[string]any
	for _, ln := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if ln == "" {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(ln), &v); err != nil {
			t.Fatalf("stdout 出现了非 JSON 行：%q", ln)
		}
		res = append(res, v)
	}
	return res
}

func runLines(t *testing.T, dir string, lines ...string) string {
	t.Helper()
	var out strings.Builder
	RunStdio(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, Options{DataDir: dir, ServerVersion: "9.9.9-test"})
	return out.String()
}

func callTool(t *testing.T, dir, name string, args map[string]any) (text string, isError bool) {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
	out := runLines(t, dir, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+string(params)+`}`)
	rs := parseResponses(t, out)
	if len(rs) != 1 {
		t.Fatalf("应有 1 条响应：%s", out)
	}
	result, _ := rs[0]["result"].(map[string]any)
	if result == nil {
		t.Fatalf("没有 result：%s", out)
	}
	content := result["content"].([]any)[0].(map[string]any)
	return content["text"].(string), result["isError"] == true
}
