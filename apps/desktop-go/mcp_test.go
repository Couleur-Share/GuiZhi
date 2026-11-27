package main

// MCP 差分测试：golden.mcp 由 TS 真实实现（tools.ts / ai-handoff.ts / mcp-scope.ts / mcp-install.ts）生成。

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"guizhi-mygo-shell/internal/mcpcore"
	"guizhi-mygo-shell/native/services"
)

type mcpGolden struct {
	MCP struct {
		Tools struct {
			Search []mcpToolCase `json:"search"`
			Read   []mcpToolCase `json:"read"`
		} `json:"tools"`
		Handoff []struct {
			Item            json.RawMessage `json:"item"`
			IncludeFullText bool            `json:"includeFullText"`
			Result          struct {
				Text         string `json:"text"`
				CharCount    int    `json:"charCount"`
				OmittedChars int    `json:"omittedChars"`
			} `json:"result"`
		} `json:"handoff"`
		Scopes []struct {
			Raw    json.RawMessage `json:"raw"`
			Parsed struct {
				Mode                 string   `json:"mode"`
				AllowedCollectionIDs []string `json:"allowedCollectionIds"`
				AllowUncategorized   bool     `json:"allowUncategorized"`
			} `json:"parsed"`
			Text string `json:"text"`
		} `json:"scopes"`
		Install []struct {
			Name   string          `json:"name"`
			Before *string         `json:"before"`
			Spec   json.RawMessage `json:"spec"`
			Result struct {
				Value json.RawMessage `json:"value"`
				Error *string         `json:"error"`
			} `json:"result"`
			After  *string `json:"after"`
			Backup *string `json:"backup"`
		} `json:"install"`
		Stdio struct {
			Requests []json.RawMessage `json:"requests"`
			Lines    []json.RawMessage `json:"lines"`
		} `json:"stdio"`
	} `json:"mcp"`
}

type mcpToolCase struct {
	Input map[string]any `json:"input"`
	Scope struct {
		Mode                 string   `json:"mode"`
		AllowedCollectionIDs []string `json:"allowedCollectionIds"`
		AllowUncategorized   bool     `json:"allowUncategorized"`
	} `json:"scope"`
	Result struct {
		Value json.RawMessage `json:"value"`
		Error *string         `json:"error"`
	} `json:"result"`
}

func (c mcpToolCase) scope() mcpScope {
	ids := c.Scope.AllowedCollectionIDs
	if ids == nil {
		ids = []string{}
	}
	return mcpScope{Mode: c.Scope.Mode, AllowedCollections: ids, AllowUncategorized: c.Scope.AllowUncategorized}
}

func loadMcpGolden(t *testing.T) (string, mcpGolden) {
	t.Helper()
	dir := os.Getenv("GUIZHI_GOLDEN_DIR")
	if dir == "" {
		t.Skip("未设置 GUIZHI_GOLDEN_DIR")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g mcpGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.MCP.Tools.Search) == 0 {
		t.Fatal("golden 里没有 mcp，请重新生成基准")
	}
	return dir, g
}

func TestMcpToolsParity(t *testing.T) {
	dir, g := loadMcpGolden(t)
	l := openWriteCopy(t, dir, "knowledge.db")
	ctx := context.Background()
	for i, c := range g.MCP.Tools.Search {
		var in mcpSearchInput
		if q, ok := c.Input["query"].(string); ok {
			in.Query = &q
		}
		if f, ok := c.Input["limit"].(float64); ok {
			in.Limit = &f
		}
		in.Platform, _ = c.Input["platform"].(string)
		in.Collection, _ = c.Input["collection"].(string)
		got, err := l.mcpSearch(ctx, in, c.scope())
		if err != nil {
			t.Errorf("search #%d %v: %v", i, c.Input, err)
			continue
		}
		var want string
		_ = json.Unmarshal(c.Result.Value, &want)
		if got != want {
			t.Errorf("search #%d %v scope=%+v 不一致\nTS: %q\nGo: %q", i, c.Input, c.Scope, want, got)
		}
	}
	for i, c := range g.MCP.Tools.Read {
		id, _ := c.Input["id"].(string)
		full := c.Input["includeFullText"] != false
		text, found, err := l.mcpReadItem(ctx, id, full, c.scope())
		if err != nil {
			t.Errorf("read #%d: %v", i, err)
			continue
		}
		var want struct {
			Text  string `json:"text"`
			Found bool   `json:"found"`
		}
		_ = json.Unmarshal(c.Result.Value, &want)
		if text != want.Text || found != want.Found {
			t.Errorf("read #%d %v scope=%+v 不一致\nTS: %q (%v)\nGo: %q (%v)", i, c.Input, c.Scope, want.Text, want.Found, text, found)
		}
	}
}

func TestAiHandoffParity(t *testing.T) {
	_, g := loadMcpGolden(t)
	for i, c := range g.MCP.Handoff {
		var raw struct {
			Title        string `json:"title"`
			Content      string `json:"content"`
			Transcript   string `json:"transcript"`
			Summary      string `json:"summary"`
			ItemType     string `json:"itemType"`
			SourceURI    string `json:"sourceUri"`
			CollectionNm string `json:"collectionName"`
			Tags         []struct {
				Name string `json:"name"`
			} `json:"tags"`
			CreatedAt int64 `json:"createdAt"`
		}
		if err := json.Unmarshal(c.Item, &raw); err != nil {
			t.Fatal(err)
		}
		item := aiHandoffItem{Title: raw.Title, Content: raw.Content, Transcript: raw.Transcript, Summary: raw.Summary,
			ItemType: raw.ItemType, SourceURI: raw.SourceURI, Collection: raw.CollectionNm, CreatedAtMs: raw.CreatedAt}
		for _, tag := range raw.Tags {
			item.Tags = append(item.Tags, tag.Name)
		}
		got := buildAiHandoff(item, c.IncludeFullText)
		if got.Text != c.Result.Text || got.CharCount != c.Result.CharCount || got.OmittedChars != c.Result.OmittedChars {
			t.Errorf("handoff #%d (full=%v) 不一致\nTS: %q (%d/%d)\nGo: %q (%d/%d)", i, c.IncludeFullText, c.Result.Text, c.Result.CharCount, c.Result.OmittedChars,
				got.Text, got.CharCount, got.OmittedChars)
		}
	}
}

func TestMcpScopeParity(t *testing.T) {
	_, g := loadMcpGolden(t)
	for i, c := range g.MCP.Scopes {
		var raw any = jsUndefined
		if string(c.Raw) != `"__undefined"` {
			v, err := jsParse(string(c.Raw))
			if err != nil {
				t.Fatal(err)
			}
			raw = v
		}
		got := parseMcpScope(raw)
		want := mcpScope{Mode: c.Parsed.Mode, AllowedCollections: c.Parsed.AllowedCollectionIDs, AllowUncategorized: c.Parsed.AllowUncategorized}
		if want.AllowedCollections == nil {
			want.AllowedCollections = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("scope #%d raw=%s 解析不一致\nTS: %+v\nGo: %+v", i, c.Raw, want, got)
		}
		if got.serialize() != c.Text {
			t.Errorf("scope #%d 序列化不一致\nTS: %q\nGo: %q", i, c.Text, got.serialize())
		}
	}
}

func TestMcpInstallParity(t *testing.T) {
	_, g := loadMcpGolden(t)
	for _, c := range g.MCP.Install {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "mcp.json")
			if c.Before != nil {
				if err := os.WriteFile(file, []byte(*c.Before), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			sv, err := jsParse(string(c.Spec))
			if err != nil {
				t.Fatal(err)
			}
			spec := mcpLaunchSpec{Command: jsGet(sv, "command").(string)}
			for _, a := range jsGet(sv, "args").(jsArr) {
				spec.Args = append(spec.Args, a.(string))
			}
			if env, ok := jsGet(sv, "env").(*jsObj); ok {
				for _, k := range env.keys() {
					spec.Env = append(spec.Env, [2]string{k, env.get(k).(string)})
				}
			}
			out, err := installIntoCursorAt(file, spec)
			if c.Result.Error != nil {
				if err == nil {
					t.Fatalf("TS 抛错 %q，Go 返回了 %v", *c.Result.Error, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("Go 抛错: %v", err)
			}
			gotJSON, _ := json.Marshal(out)
			got := map[string]any{}
			_ = json.Unmarshal([]byte(strings.ReplaceAll(string(gotJSON), strings.ReplaceAll(dir, `\`, `\\`), "<DIR>")), &got)
			var want map[string]any
			_ = json.Unmarshal(c.Result.Value, &want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("返回值不一致\nTS: %v\nGo: %v", want, got)
			}
			read := func(p string) *string {
				data, err := os.ReadFile(p)
				if err != nil {
					return nil
				}
				s := base64.StdEncoding.EncodeToString(data)
				return &s
			}
			if after := read(file); !reflect.DeepEqual(after, c.After) {
				var w, gt string
				if c.After != nil {
					b, _ := base64.StdEncoding.DecodeString(*c.After)
					w = string(b)
				}
				if after != nil {
					b, _ := base64.StdEncoding.DecodeString(*after)
					gt = string(b)
				}
				t.Errorf("写后文件不一致\nTS:\n%q\nGo:\n%q", w, gt)
			}
			if backup := read(file + ".guizhi-backup"); !reflect.DeepEqual(backup, c.Backup) {
				t.Errorf("备份文件不一致")
			}
		})
	}
}

// TestMcpStdioParity：同一批 JSON-RPC 请求喂给 Go server，响应（按 id 对应）必须与真实 TS server 一致。
func TestMcpStdioParity(t *testing.T) {
	checkMcpStdioGolden(t, true, func(in string, out *strings.Builder, dataDir string) {
		runMcpServer(context.Background(), strings.NewReader(in), out, dataDir)
	})
}

// TestStandaloneMcpGoldenStdio：独立版（mcpcore）对同一份 TS 基准也必须一致。
func TestStandaloneMcpGoldenStdio(t *testing.T) {
	checkMcpStdioGolden(t, false, func(in string, out *strings.Builder, dataDir string) {
		mcpcore.RunStdio(context.Background(), strings.NewReader(in), out, mcpcore.Options{DataDir: dataDir, ServerVersion: mcpServerVersion})
	})
}

// upgrade：主程序内置 server 读的是已迁移的库，拷贝先升到当前结构；独立版则直接读未迁移的基准库，验证对旧四列索引的兼容。
func checkMcpStdioGolden(t *testing.T, upgrade bool, run func(in string, out *strings.Builder, dataDir string)) {
	t.Helper()
	dir, g := loadMcpGolden(t)
	st := g.MCP.Stdio
	if len(st.Requests) == 0 {
		t.Skip("golden 无 stdio 数据")
	}
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "data", "knowledge.db"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if upgrade {
		upgradeGoldenCopy(t, filepath.Join(dataDir, "data", "knowledge.db"))
	}
	var in strings.Builder
	for _, r := range st.Requests {
		var s string
		if json.Unmarshal(r, &s) == nil {
			in.WriteString(s) // 字符串条目是原样发送的非法行
		} else {
			var cb bytes.Buffer
			if err := json.Compact(&cb, r); err != nil {
				t.Fatal(err)
			}
			in.Write(cb.Bytes())
		}
		in.WriteString("\n")
	}
	var out strings.Builder
	run(in.String(), &out, dataDir)

	byID := func(lines []string) map[string]any {
		m := map[string]any{}
		for _, ln := range lines {
			var v map[string]any
			if err := json.Unmarshal([]byte(ln), &v); err != nil {
				t.Fatalf("非 JSON 输出行：%q", ln)
			}
			idb, _ := json.Marshal(v["id"])
			m[string(idb)] = v
		}
		return m
	}
	var wantLines []string
	for _, l := range st.Lines {
		wantLines = append(wantLines, string(l))
	}
	want := byID(wantLines)
	got := byID(strings.Split(strings.TrimRight(out.String(), "\n"), "\n"))
	if len(got) != len(want) {
		t.Errorf("响应条数 Go=%d TS=%d", len(got), len(want))
	}
	bad := 0
	for id, w := range want {
		g := got[id]
		if !reflect.DeepEqual(g, w) {
			bad++
			if bad <= 8 {
				gb, _ := json.Marshal(g)
				wb, _ := json.Marshal(w)
				t.Errorf("id=%s\n  Go: %.700s\n  TS: %.700s", id, gb, wb)
			}
		}
	}
	if bad > 8 {
		t.Errorf("共 %d 条不一致（仅展示前 8）", bad)
	}
}

// ── 独立轻量 guizhi-mcp.exe（internal/mcpcore）──

// 启动命令选择：同目录有独立 guizhi-mcp 就用它（无参数），否则回退 `<GuiZhi.exe> --mcp`。
func TestResolveMcpLaunchSpec(t *testing.T) {
	exe := filepath.Join(`C:\Program Files\GuiZhi`, "GuiZhi.exe")
	want := filepath.Join(`C:\Program Files\GuiZhi`, mcpStandaloneExeName)

	got := resolveMcpLaunchSpec(exe, func(p string) bool { return p == want })
	if got.Command != want || got.Args == nil || len(got.Args) != 0 || len(got.Env) != 0 {
		t.Errorf("独立版存在时应直接启动它且无参数：%+v", got)
	}
	got = resolveMcpLaunchSpec(exe, func(string) bool { return false })
	if got.Command != exe || !reflect.DeepEqual(got.Args, []string{"--mcp"}) {
		t.Errorf("独立版缺失时应回退 GuiZhi.exe --mcp：%+v", got)
	}
	// 只认 exePath 同目录：别处有同名文件不算
	got = resolveMcpLaunchSpec(exe, func(p string) bool { return filepath.Dir(p) != filepath.Dir(exe) })
	if got.Command != exe {
		t.Errorf("其他目录的同名文件不应被选中：%+v", got)
	}
	if mcpStandaloneExeName != "guizhi-mcp.exe" && mcpStandaloneExeName != "guizhi-mcp" {
		t.Errorf("独立版文件名：%q", mcpStandaloneExeName)
	}
}

// 真实文件系统：普通文件算存在；同名目录、不存在都不算。
func TestResolveMcpLaunchSpecUsesRealFiles(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "GuiZhi.exe")
	if got := resolveMcpLaunchSpec(exe, regularFileExists); got.Command != exe {
		t.Fatalf("没有独立版时应回退：%+v", got)
	}
	standalone := filepath.Join(dir, mcpStandaloneExeName)
	if err := os.Mkdir(standalone, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveMcpLaunchSpec(exe, regularFileExists); got.Command != exe {
		t.Fatalf("同名目录不应被当成可执行文件：%+v", got)
	}
	if err := os.Remove(standalone); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standalone, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveMcpLaunchSpec(exe, regularFileExists); got.Command != standalone || len(got.Args) != 0 {
		t.Fatalf("独立版存在时应选它：%+v", got)
	}
}

// Args 为空时，mcp:config 与各客户端接入片段（Cursor JSON、Codex TOML、codex mcp add 命令行）都要正确：
// args 是 []（不是 null），命令行末尾没有多余空格。
func TestStandaloneMcpLaunchSpecSnippets(t *testing.T) {
	spec := resolveMcpLaunchSpec(`C:\Program Files\GuiZhi\GuiZhi.exe`, func(string) bool { return true })
	cfg := services.MCPConfig{Available: true, ServerPath: spec.Command, Command: spec.Command, Args: spec.Args, Env: map[string]string{}}

	raw, err := json.Marshal(map[string]any{"available": true, "serverPath": spec.Command, "command": spec.Command, "args": spec.Args, "env": map[string]string{}})
	if err != nil || !strings.Contains(string(raw), `"args":[]`) {
		t.Errorf("mcp:config 的 args 应序列化为 []：%s %v", raw, err)
	}
	if got := services.BuildCursorConfig(cfg); !strings.Contains(got, `"args": []`) || strings.Contains(got, "--mcp") || !strings.Contains(got, `"command": "C:\\Program Files\\GuiZhi\\guizhi-mcp.exe"`) {
		t.Errorf("Cursor 片段：\n%s", got)
	}
	toml := services.BuildCodexToml(cfg)
	if !strings.Contains(toml, "args = []\n") || !strings.Contains(toml, `command = 'C:\Program Files\GuiZhi\guizhi-mcp.exe'`) {
		t.Errorf("Codex TOML：\n%s", toml)
	}
	if got, want := services.BuildCodexAddCommand(cfg), `codex mcp add guizhi -- "C:\Program Files\GuiZhi\guizhi-mcp.exe"`; got != want {
		t.Errorf("codex mcp add 命令行：\n got  %q\n want %q", got, want)
	}
	// 一键安装写进 Cursor 的条目同样是 "args": []
	if got := spec.entryJSON(); !strings.Contains(got, `"args":[]`) && !strings.Contains(got, `"args": []`) {
		t.Errorf("entryJSON：%s", got)
	}
}

type parityItem struct {
	id, title, content, summary, transcript, itemType, collection string
	sources                                                       [][2]any // {platform, captured_at}，每条 source_uri 自动生成
	tags                                                          []string
	updatedAt                                                     int64
	archived, deleted                                             bool
}

func seedParityDatabase(t *testing.T, db *sql.DB) {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for i, c := range [][2]string{{"c-dev", "开发笔记"}, {"c-life", "生活 Life"}, {"c-empty", "Empty"}, {"c-İ", "İstanbul"}} {
		exec("INSERT INTO collections (id, name, sort_order, created_at, updated_at) VALUES (?, ?, ?, 1, 1)", c[0], c[1], i)
	}
	long := strings.Repeat("无关内容。", 30) + "归知的全文检索使用 FTS5，中文按字分词。" + strings.Repeat("后续补充。", 40)
	items := []parityItem{
		{id: "a1", title: "归知检索设计 <b>&amp;</b>", itemType: "webpage", collection: "c-dev", tags: []string{"检索", "sqlite", "Zeta"}, updatedAt: 1_700_000_300_000,
			content: "# 检索\n\n归知使用 SQLite FTS5 做全文检索，**中文**按字分词。\n\n```go\nfmt.Println(1)\n```\n\n[链接](http://x) ![图](local-image://a.png)",
			sources: [][2]any{{"web", int64(1_700_000_300_000)}}},
		{id: "a2", title: "视频：Go 并发", itemType: "video", collection: "c-dev", updatedAt: 1_700_000_200_000, summary: "讲解 Go 并发",
			content:    "> 平台：bilibili · 作者：老王 · 时长：10:00\n> 原标题：Go 并发入门\n> 简介：一个简介\n\n正文：goroutine 与 channel 的全文介绍。\n\n![图](local-image://abc.png)",
			transcript: "大家好今天讲 us state 与 goroutine。" + strings.Repeat("这是口播文字稿内容。", 40),
			sources:    [][2]any{{"bilibili", int64(1_700_000_100_000)}, {"web", int64(1_700_000_200_000)}}},
		{id: "a3", title: "买菜清单", content: "鸡蛋 牛奶 面包，检索不到技术内容", collection: "c-life", updatedAt: 1_700_000_100_000},
		{id: "a4", title: "无合集笔记 inbox", content: "inbox 里的零散想法：全文检索也许有用\u00a0（含 NBSP）", updatedAt: 1_700_000_050_000},
		{id: "a5", title: "已归档的检索", content: "归档条目也要能被检索到", archived: true, collection: "c-dev", updatedAt: 1_700_000_040_000},
		{id: "a6", title: "回收站里的检索", content: "回收站条目不应出现在检索里", deleted: true, collection: "c-dev", updatedAt: 1_700_000_030_000},
		{id: "a7", title: "长文", content: long, updatedAt: 1_700_000_020_000},
		{id: "a8", title: "", content: "没有标题的条目 untitled-marker", updatedAt: 1_700_000_010_000},
		{id: "a9", title: "论坛帖 forumpost", itemType: "forum", collection: "c-life", updatedAt: 1_700_000_005_000, sources: [][2]any{{"v2ex", int64(1_700_000_005_000)}},
			content: "楼主正文 forumpost\n\n## 讨论总结\n总结：大家意见不一\n\n## 讨论\n第一楼：我觉得好\n第二楼：我觉得不好\n"},
		{id: "a10", title: "Istanbul 大写 İ", content: "İSTANBUL σΑΣ 笔记", collection: "c-İ", updatedAt: 1_700_000_004_000},
		{id: "a11", title: "表情😀与 emoji 检索", content: strings.Repeat("😀", 100) + "emoji 检索 命中", updatedAt: 1_700_000_003_000},
	}
	for i := 0; i < 15; i++ { // 超过默认 limit=10，覆盖「下面列出前 N 条」
		items = append(items, parityItem{id: fmt.Sprintf("m%02d", i), title: fmt.Sprintf("并发笔记 %d", i), content: fmt.Sprintf("并发编程要点 第 %d 篇 manyhits", i),
			collection: "c-dev", updatedAt: 1_700_001_000_000 + int64(i)*1000})
	}
	for _, it := range items {
		if it.itemType == "" {
			it.itemType = "note"
		}
		status := "active"
		if it.archived {
			status = "archived"
		}
		var deleted, coll, summary, transcript any
		if it.deleted {
			deleted = int64(5)
		}
		if it.collection != "" {
			coll = it.collection
		}
		if it.summary != "" {
			summary = it.summary
		}
		if it.transcript != "" {
			transcript = it.transcript
		}
		exec(`INSERT INTO knowledge_items (id, title, content, summary, transcript, item_type, status, collection_id, deleted_at, created_at, updated_at)
		  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, it.id, it.title, it.content, summary, transcript, it.itemType, status, coll, deleted, it.updatedAt-1000, it.updatedAt)
		for _, name := range it.tags {
			exec("INSERT OR IGNORE INTO tags (id, name, created_at, updated_at) VALUES (?, ?, 1, 1)", "tag-"+name, name)
			exec("INSERT INTO knowledge_item_tags (item_id, tag_id) VALUES (?, ?)", it.id, "tag-"+name)
		}
		for n, s := range it.sources {
			exec(`INSERT INTO source_records (id, item_id, source_type, source_uri, platform, captured_at) VALUES (?, ?, 'url', ?, ?, ?)`,
				fmt.Sprintf("src-%s-%d", it.id, n), it.id, fmt.Sprintf("https://example.com/%s/%d", it.id, n), s[0], s[1])
		}
		res, err := db.Exec("INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES (?, ?, ?, ?)",
			it.id, SegmentTextForFts(it.title), SegmentTextForFts(it.content), SegmentTextForFts(strings.Join(it.tags, " ")))
		if err != nil {
			t.Fatal(err)
		}
		rowid, _ := res.LastInsertId()
		exec("INSERT OR REPLACE INTO knowledge_fts_map (item_id, fts_rowid) VALUES (?, ?)", it.id, rowid)
	}
}

// parityRequests 构造一批覆盖协议、校验、检索与读取各分支的 JSON-RPC 行（含非法行与通知）。
func parityRequests() []string {
	id := 0
	call := func(name string, args any) string {
		id++
		params, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`, id, params)
	}
	raw := func(method, params string) string {
		id++
		if params == "" {
			return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q}`, id, method)
		}
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
	}
	m := func(kv ...any) map[string]any {
		out := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	reqs := []string{
		raw("initialize", `{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`),
		raw("initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{}}`),
		raw("initialize", `{"protocolVersion":"2099-01-01","capabilities":{},"clientInfo":{}}`),
		raw("initialize", `{"protocolVersion":1}`),
		raw("initialize", ""),
		raw("initialize", `[]`),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`这不是 JSON`,
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
		raw("tools/list", ""),
		raw("ping", ""),
		raw("resources/list", ""),
		raw("tools/call", ""),
		raw("tools/call", `{"name":5}`),
		raw("tools/call", `{"name":"search_knowledge","arguments":null}`),
		raw("tools/call", `{"name":"search_knowledge","arguments":[1]}`),
		call("nope", m()),
		call("search_knowledge", m()),
		call("search_knowledge", m("query", 5)),
		call("search_knowledge", m("query", "x", "limit", 0)),
		call("search_knowledge", m("query", "x", "limit", 51)),
		call("search_knowledge", m("query", "x", "limit", 1.5)),
		call("search_knowledge", m("query", "x", "limit", "3")),
		call("search_knowledge", m("query", "x", "platform", "weibo")),
		call("search_knowledge", m("query", 1, "limit", -1, "platform", 3, "collection", false)),
		call("read_item", m()),
		call("read_item", m("id", "a1", "includeFullText", "yes")),
		call("search_knowledge", m("query", "   ")),
		call("search_knowledge", m("query", "!!!")),
		call("search_knowledge", m("query", "检索")),
		call("search_knowledge", m("query", "检索", "limit", 2)),
		call("search_knowledge", m("query", "为什么检索很慢")),
		call("search_knowledge", m("query", "FTS5")),
		call("search_knowledge", m("query", "fts")),
		call("search_knowledge", m("query", "goroutine channel")),
		call("search_knowledge", m("query", "emoji 检索")),
		call("search_knowledge", m("query", "untitled-marker")),
		call("search_knowledge", m("query", "forumpost")),
		call("search_knowledge", m("query", "istanbul")),
		call("search_knowledge", m("query", "并发")),
		call("search_knowledge", m("query", "manyhits")),
		call("search_knowledge", m("query", "manyhits", "limit", 50)),
		call("search_knowledge", m("query", "manyhits", "limit", 1)),
		call("search_knowledge", m("query", "并发", "platform", "bilibili")),
		call("search_knowledge", m("query", "并发", "platform", "web")),
		call("search_knowledge", m("query", "检索", "platform", "web")),
		call("search_knowledge", m("query", "检索", "platform", "youtube")),
		call("search_knowledge", m("query", "检索", "collection", "开发笔记")),
		call("search_knowledge", m("query", "检索", "collection", " 生活 life ")),
		call("search_knowledge", m("query", "笔记", "collection", "İSTANBUL")),
		call("search_knowledge", m("query", "笔记", "collection", "istanbul")),
		call("search_knowledge", m("query", "检索", "collection", "Empty")),
		call("search_knowledge", m("query", "检索", "collection", "不存在")),
		call("search_knowledge", m("query", "并发", "collection", "开发笔记", "platform", "bilibili", "limit", 3)),
		call("search_knowledge", m("query", "zzzz不存在的词")),
		call("search_knowledge", m("query", "  检索  ")),
		call("search_knowledge", m("query", `say "hi" OR NEAR(`)),
	}
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "a10", "a11", "m00", "  a1  ", "nope", "", "   "} {
		reqs = append(reqs, call("read_item", m("id", id)), call("read_item", m("id", id, "includeFullText", false)))
	}
	return reqs
}

// parityScopes 是 config/mcp.json 的各种形状；nil 表示没有该文件。
func parityScopes() map[string]*string {
	s := func(v string) *string { return &v }
	return map[string]*string{
		"无文件":     nil,
		"全部可见":    s(`{"version":1,"mode":"all","allowedCollectionIds":[],"allowUncategorized":true}`),
		"仅开发笔记":   s(`{"version":1,"mode":"selected","allowedCollectionIds":["c-dev"],"allowUncategorized":false}`),
		"生活加未归":   s(`{"mode":"selected","allowedCollectionIds":["c-life","c-life","",3],"allowUncategorized":true}`),
		"仅未归":     s(`{"mode":"selected","allowedCollectionIds":[],"allowUncategorized":true}`),
		"空范围":     s(`{"mode":"selected","allowedCollectionIds":[],"allowUncategorized":false}`),
		"含不存在合集":  s(`{"mode":"selected","allowedCollectionIds":["ghost","c-İ"],"allowUncategorized":false}`),
		"坏 JSON":  s(`{"mode":"selected","allowedCollectionIds":["c-dev"`),
		"数组":      s(`[]`),
		"尾随垃圾":    s(`{"mode":"selected"} x`),
		"非法 mode": s(`{"mode":"weird","allowUncategorized":"no"}`),
		"带 BOM":   s("\ufeff" + `{"mode":"selected","allowedCollectionIds":[],"allowUncategorized":false}`),
		"非布尔未归合集": s(`{"mode":"selected","allowedCollectionIds":["c-dev"],"allowUncategorized":"false"}`),
		"超大数字":    s(`{"mode":"selected","allowedCollectionIds":["c-dev"],"allowUncategorized":false,"n":1e999}`),
	}
}

// TestStandaloneMcpParity：同一份真实 SQLite（FTS5、WAL、写连接仍开着）与同一批请求，
// `GuiZhi.exe --mcp`（runMcpServer）与独立版（mcpcore.RunStdio）的 stdout 必须逐字节一致。
func TestStandaloneMcpParity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data", "knowledge.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	lease, err := initDatabaseFile(ctx, dbPath, dbInitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	rw, err := openReadWrite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()
	seedParityDatabase(t, rw)
	// 模拟归知正在运行：写连接保持打开，且最近一批写入只在 -wal 里（两边的只读连接都必须读到）。
	if _, err := rw.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Exec("INSERT INTO knowledge_items (id, title, content, item_type, status, created_at, updated_at) VALUES ('wal1', 'WAL 里的条目', 'walonlymarker 检索 内容', 'note', 'active', 1, 1700002000000)"); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Exec("INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES ('wal1', ?, ?, '')", SegmentTextForFts("WAL 里的条目"), SegmentTextForFts("walonlymarker 检索 内容")); err != nil {
		t.Fatal(err)
	}

	reqs := parityRequests()
	reqs = append(reqs,
		`{"jsonrpc":"2.0","id":9001,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"walonlymarker"}}}`,
		`{"jsonrpc":"2.0","id":9002,"method":"tools/call","params":{"name":"read_item","arguments":{"id":"wal1"}}}`)
	input := strings.Join(reqs, "\n") + "\n"

	configPath := filepath.Join(dir, "config", "mcp.json")
	for name, body := range parityScopes() {
		t.Run(name, func(t *testing.T) {
			if body == nil {
				_ = os.Remove(configPath)
			} else if err := os.WriteFile(configPath, []byte(*body), 0o644); err != nil {
				t.Fatal(err)
			}
			var legacy, standalone strings.Builder
			runMcpServer(ctx, strings.NewReader(input), &legacy, dir)
			mcpcore.RunStdio(ctx, strings.NewReader(input), &standalone, mcpcore.Options{DataDir: dir, ServerVersion: mcpServerVersion})
			if legacy.String() != standalone.String() {
				la, sa := strings.Split(legacy.String(), "\n"), strings.Split(standalone.String(), "\n")
				for i := 0; i < len(la) || i < len(sa); i++ {
					var l, s string
					if i < len(la) {
						l = la[i]
					}
					if i < len(sa) {
						s = sa[i]
					}
					if l != s {
						t.Fatalf("第 %d 行响应不一致（共 legacy=%d / standalone=%d 行）\n--mcp:       %.1500s\nguizhi-mcp: %.1500s", i+1, len(la), len(sa), l, s)
					}
				}
			}
			if lines, want := strings.Count(legacy.String(), "\n"), len(reqs)-3; lines != want { // 通知、非法行、id:null 的请求没有响应
				t.Fatalf("响应条数 %d，应为 %d：对拍可能没有真正执行\n%.600s", lines, want, legacy.String())
			}
			if body == nil || *body == *parityScopes()["全部可见"] {
				// 默认范围：抽查关键文案真的出现过，避免两边同时返回错误文本也算「一致」
				for _, want := range []string{"找到 ", "下面列出前 10 条", "id=wal1", "没有名为「不存在」的合集", "# 视频：Go 并发", "逐楼回复原文共", "【阅读须知】"} {
					if !strings.Contains(legacy.String(), want) {
						t.Errorf("对拍样本没有覆盖到 %q", want)
					}
				}
			}
		})
	}
}

// 数据库不存在 / 不是 SQLite 时，两个实现都把原因交给模型而不是崩溃（缺库文案逐字一致）。
func TestStandaloneMcpMissingDatabaseParity(t *testing.T) {
	dir := t.TempDir()
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"x"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_item","arguments":{"id":"x"}}}` + "\n"
	var legacy, standalone strings.Builder
	runMcpServer(context.Background(), strings.NewReader(input), &legacy, dir)
	mcpcore.RunStdio(context.Background(), strings.NewReader(input), &standalone, mcpcore.Options{DataDir: dir, ServerVersion: mcpServerVersion})
	if legacy.String() != standalone.String() || !strings.Contains(legacy.String(), "找不到归知的知识库文件") {
		t.Errorf("缺库响应不一致：\n--mcp:       %s\nguizhi-mcp: %s", legacy.String(), standalone.String())
	}
}

// 全文检索查询构造（含虚词切分、子句上限）与主包的 BuildFtsMatchQuery(recall) 一致，通过两边对同一批输入给出相同的检索结果间接验证，
// 这里直接对比各种输入下的整段响应。
func TestStandaloneMcpSearchQueryParity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data", "knowledge.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lease, err := initDatabaseFile(ctx, dbPath, dbInitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	rw, err := openReadWrite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	seedParityDatabase(t, rw)
	rw.Close()

	queries := []string{
		"检索", "为什么检索很慢", "怎么办", "的", "是不是", "我们可以怎样做并发", "并发编程 要点", "a b c d e f g h i j manyhits", "manyhits*", "\"manyhits\"", "manyhits OR 并发",
		"NEAR(a b)", "col:val", "ａｂｃ", "日本語のテスト", "한국어", "go-并发", "C++", "a.b", "😀", "emoji😀检索", "\u3000检索\u00a0", "归知 FTS5 全文", "全文检索使用",
	}
	var lines []string
	for i, q := range queries {
		params, _ := json.Marshal(map[string]any{"name": "search_knowledge", "arguments": map[string]any{"query": q}})
		lines = append(lines, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`, i+1, params))
	}
	input := strings.Join(lines, "\n") + "\n"
	var legacy, standalone strings.Builder
	runMcpServer(ctx, strings.NewReader(input), &legacy, dir)
	mcpcore.RunStdio(ctx, strings.NewReader(input), &standalone, mcpcore.Options{DataDir: dir, ServerVersion: mcpServerVersion})
	if legacy.String() != standalone.String() {
		t.Errorf("检索响应不一致：\n--mcp:\n%.3000s\nguizhi-mcp:\n%.3000s", legacy.String(), standalone.String())
	}
}
