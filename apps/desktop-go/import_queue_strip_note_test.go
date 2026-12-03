package main

import (
	"context"
	"path/filepath"
	"testing"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 采集入口的分享口令剥离：平台生成的样板不是用户的话，用户额外写的文字必须原样保留。
func TestStripShareBoilerplateNote(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"空串", "", ""},
		{"纯抖音分享串", "2.05 复制打开抖音，看看【马上淋雨的作品】DSH... 08/21 q@e.Ox :3pm https://v.douyin.com/abc/", ""},
		{"抖音口令后遗留短码行", "2.05 复制打开抖音，看看【马上淋雨的作品】DSH...\n08/21 q@e.Ox\n:3pm", ""},
		{"快手淘宝复制此链接", "复制此链接，打开Dou音搜索，直接观看视频！", ""},
		{"小红书口令", "63 发布了一篇小红书笔记，快来看吧！ 😆 aBcDeFgH 😆 http://xhslink.com/a/xyz，复制本条信息，打开【小红书】App查看精彩内容！", ""},
		{"B 站分享", "【某视频标题-哔哩哔哩】 https://b23.tv/abc123", ""},
		{"用户批注加抖音分享串", "这条转写思路值得借鉴\n2.05 复制打开抖音，看看【某作品】DSH... 08/21 q@e.Ox :3pm", "这条转写思路值得借鉴"},
		{"同一行用户前缀加口令尾段", "这条很有用 复制此链接，打开Dou音搜索", "这条很有用"},
		{"提到抖音的正常观点原样保留", "参考抖音的转写流程", "参考抖音的转写流程"},
		{"手写打开小红书正常句原样保留", "今天打开小红书看到一个架构图", "今天打开小红书看到一个架构图"},
		{"手写打开抖音正常句原样保留", "打开抖音看看这个设计", "打开抖音看看这个设计"},
		{"带链接的正常观点原样保留", "参考抖音的转写流程 https://example.com", "参考抖音的转写流程 https://example.com"},
		{"普通英文笔记不被当作残片", "TODO\n:3pm", "TODO\n:3pm"},
		{"多行批注保留换行", "第一行\n\n\n\n第二行", "第一行\n\n第二行"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripShareBoilerplateNote(tc.in); got != tc.want {
				t.Fatalf("stripShareBoilerplateNote(%q) = %q，期望 %q", tc.in, got, tc.want)
			}
		})
	}
}

// 客户端载荷的批注在抽取阶段同样被清洗；纯口令载荷不留批注。
func TestStripShareBoilerplateNoteInClientExtract(t *testing.T) {
	p := clientCapturePayload{
		URL:      "https://example.com/a",
		HTML:     "<html><body><article><p>正文内容足够长的一段话用于抽取。</p></article></body></html>",
		Title:    "T",
		UserNote: "复制打开抖音，看看【某作品】",
	}
	if ex := buildClientExtract(p); ex.UserNote != "" {
		t.Fatalf("纯口令批注应被清空，实际 %q", ex.UserNote)
	}
	p.UserNote = "我的看法\n2.05 复制打开抖音，看看【某作品】"
	if ex := buildClientExtract(p); ex.UserNote != "我的看法" {
		t.Fatalf("应只保留用户批注，实际 %q", ex.UserNote)
	}
}

// 存量分享口令批注一次性清洗：只动 capture 来源、同步推进 updated_at 与 FTS，完成标记后二次启动不再误删手写内容。
func TestCleanupLegacyShareBoilerplateNotes(t *testing.T) {
	ctx := context.Background()
	work := filepath.Join(t.TempDir(), "knowledge.db")
	lease, err := initDatabaseFile(ctx, work, dbInitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	db, err := sqlite.Open(ctx, work, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	l := &Library{db: db}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Execute(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const share = "2.05 复制打开抖音，看看【某作品】DSH... 08/21 q@e.Ox :3pm https://v.douyin.com/abc/"
	type seed struct{ id, origin, note string }
	seeds := []seed{
		{"pure", "capture", share},
		{"mixed", "capture", "很有启发\n" + share},
		{"plain", "capture", "纯手写的采集批注"},
		{"manual", "manual", share},
	}
	exec("INSERT INTO tags (id, name, created_at, updated_at) VALUES ('t1', '标签甲', 1, 1)")
	for _, s := range seeds {
		exec("INSERT INTO knowledge_items (id, title, content, user_note, source_origin, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, 1000)",
			s.id, "标题"+s.id, "正文 "+s.id, s.note, s.origin)
		exec("INSERT INTO knowledge_item_tags (item_id, tag_id) VALUES (?, 't1')", s.id)
		stmts, err := l.writeFtsStmts(ctx, s.id, "标题"+s.id, s.note, "正文 "+s.id, []string{"标签甲"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Transaction(ctx, stmts); err != nil {
			t.Fatal(err)
		}
	}
	note := func(id string) (string, int64) {
		t.Helper()
		r, err := db.Query(ctx, "SELECT user_note, updated_at FROM knowledge_items WHERE id = ?", id)
		if err != nil || len(r.Values) != 1 {
			t.Fatalf("读取 %s 失败：%v", id, err)
		}
		return str(r.Values[0][0]), asInt(r.Values[0][1])
	}
	ftsHits := func(q string) int {
		t.Helper()
		r, err := db.Query(ctx, "SELECT item_id FROM knowledge_fts WHERE knowledge_fts MATCH ?", `"`+SegmentTextForFts(q)+`"`)
		if err != nil {
			t.Fatal(err)
		}
		return len(r.Values)
	}
	if ftsHits("复制打开抖音") != 3 {
		t.Fatalf("清洗前三条含口令的索引行应命中口令词，实际 %d", ftsHits("复制打开抖音"))
	}

	n, err := l.cleanupLegacyShareBoilerplateNotesOnce(ctx)
	if err != nil || n != 2 {
		t.Fatalf("应清洗 2 条（pure、mixed），实际 %d err=%v", n, err)
	}
	if got, up := note("pure"); got != "" || up <= 1000 {
		t.Fatalf("纯口令应清空且 updated_at 推进，实际 %q / %d", got, up)
	}
	if got, up := note("mixed"); got != "很有启发" || up <= 1000 {
		t.Fatalf("混合批注应只保留用户原话，实际 %q / %d", got, up)
	}
	if got, up := note("plain"); got != "纯手写的采集批注" || up != 1000 {
		t.Fatalf("未变化的条目不应改动，实际 %q / %d", got, up)
	}
	if got, up := note("manual"); got != share || up != 1000 {
		t.Fatalf("manual 来源不应被清洗，实际 %q / %d", got, up)
	}
	if hits := ftsHits("复制打开抖音"); hits != 1 {
		t.Fatalf("清洗后仅 manual 条目仍命中口令词，实际 %d", hits)
	}
	if ftsHits("很有启发") != 1 {
		t.Fatal("保留的用户原话应仍可检索")
	}
	if r, _ := db.Query(ctx, "SELECT COUNT(*) FROM knowledge_fts"); asInt(r.Values[0][0]) != 4 {
		t.Fatalf("FTS 行数应保持 4（重写而非重复），实际 %v", r.Values[0][0])
	}
	if r, _ := db.Query(ctx, "SELECT tags FROM knowledge_fts WHERE item_id = 'pure'"); len(r.Values) != 1 || str(r.Values[0][0]) != SegmentTextForFts("标签甲") {
		t.Fatalf("重写索引应保留标签：%v", r.Values)
	}

	// 二次启动：用户在详情页故意把口令写回批注，不应再被清洗。
	exec("UPDATE knowledge_items SET user_note = ? WHERE id = 'pure'", share)
	if n, err := l.cleanupLegacyShareBoilerplateNotesOnce(ctx); err != nil || n != 0 {
		t.Fatalf("完成标记写入后应幂等，实际 %d err=%v", n, err)
	}
	if got, _ := note("pure"); got != share {
		t.Fatalf("二次调用不应误删手动写回的内容，实际 %q", got)
	}
}
