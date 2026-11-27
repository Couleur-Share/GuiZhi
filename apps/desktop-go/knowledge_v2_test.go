package main

// 归知 2.0 / M1-0 新增能力的单元测试：迁移 0040（user_note、source_origin、sync_tombstones、五列 FTS）、
// 条目批注与来源字段、整理视角筛选、删除墓碑。冻结的 TS 基准不含这些字段，所以这里不依赖基准结果，
// 只借用基准里的 0039 旧库（current.pre.db）验证真实存量数据的升级。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

func newV2Library(t *testing.T) *Library {
	t.Helper()
	work := filepath.Join(t.TempDir(), "knowledge.db")
	lease, err := initDatabaseFile(context.Background(), work, dbInitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	db, err := sqlite.Open(context.Background(), work, sqlite.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Library{db: db}
}

func v2Exec(t *testing.T, l *Library, sql string, args ...any) {
	t.Helper()
	if _, err := l.db.Execute(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s：%v", sql, err)
	}
}

func v2Count(t *testing.T, l *Library, sql string, args ...any) int64 {
	t.Helper()
	rows, err := l.db.Query(context.Background(), sql, args...)
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("%s：%v", sql, err)
	}
	return rows.Values[0][0].(int64)
}

func v2CreateItem(t *testing.T, l *Library, in CreateInput) string {
	t.Helper()
	v, err := l.knowledgeCreate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return toGeneric(t, v).(map[string]any)["id"].(string)
}

func v2ListIDs(t *testing.T, l *Library, q ListQuery) []string {
	t.Helper()
	res, err := l.knowledgeList(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range toGeneric(t, res).(map[string]any)["entries"].([]any) {
		ids = append(ids, e.(map[string]any)["id"].(string))
	}
	sort.Strings(ids)
	return ids
}

func v2Tombstones(t *testing.T, l *Library) []string {
	t.Helper()
	rows, err := l.db.Query(context.Background(), "SELECT entity_type, entity_id, deleted_at FROM sync_tombstones ORDER BY entity_type, entity_id")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows.Values {
		if r[2].(int64) <= 0 {
			t.Fatalf("deleted_at 应为正的毫秒时间戳：%v", r)
		}
		out = append(out, fmt.Sprintf("%s:%s", r[0], r[1]))
	}
	return out
}

// 真实 0039 旧库升级：回填 source_origin、五列 FTS 保留既有索引行与映射，迁移重放幂等。
func TestMigrationV2UpgradesRealPre0040Database(t *testing.T) {
	dir := os.Getenv("GUIZHI_GOLDEN_DIR")
	if dir == "" {
		t.Skip("未设置 GUIZHI_GOLDEN_DIR")
	}
	data, err := os.ReadFile(filepath.Join(dir, "schema-golden", "current.pre.db"))
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "knowledge.db")
	if err := os.WriteFile(work, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	open := func() *Library {
		db, err := sqlite.Open(ctx, work, sqlite.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return &Library{db: db}
	}
	pre := open()
	itemsBefore := v2Count(t, pre, "SELECT COUNT(*) FROM knowledge_items")
	if itemsBefore < 2 {
		t.Fatalf("基准旧库应带至少 2 条数据：%d", itemsBefore)
	}
	// 基准旧库没有索引行：手造 0039 形态的四列索引——前两条各一行，第一条再带一行重复（旧版本可能留下的脏数据）
	rows, err := pre.db.Query(ctx, "SELECT id FROM knowledge_items ORDER BY id LIMIT 2")
	if err != nil {
		t.Fatal(err)
	}
	var seeded []string
	for _, r := range rows.Values {
		id := r[0].(string)
		seeded = append(seeded, id)
		v2Exec(t, pre, "INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES (?, ?, ?, ?)", id, "t 旧标题"+id, "c 旧正文"+id, "g")
	}
	v2Exec(t, pre, "INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES (?, 'dup', 'dup', '')", seeded[0])
	pre.db.Close()
	upgrade := func() {
		lease, err := initDatabaseFile(ctx, work, dbInitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		lease.release()
	}
	check := func(l *Library) {
		t.Helper()
		if n := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_items"); n != itemsBefore {
			t.Fatalf("条目数 %d → %d", itemsBefore, n)
		}
		if n := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_items WHERE source_origin NOT IN ('manual','agent','capture')"); n != 0 {
			t.Errorf("%d 条条目没有合法的 source_origin", n)
		}
		if n := v2Count(t, l, `SELECT COUNT(*) FROM knowledge_items i WHERE i.source_origin !=
			CASE WHEN EXISTS(SELECT 1 FROM source_records sr WHERE sr.item_id = i.id) THEN 'capture' ELSE 'manual' END`); n != 0 {
			t.Errorf("%d 条条目的 source_origin 与来源记录不符", n)
		}
		if n := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_items WHERE user_note != ''"); n != 0 {
			t.Errorf("存量条目的批注应为空，实际 %d 条非空", n)
		}
		if n := v2Count(t, l, "SELECT COUNT(*) FROM pragma_table_info('knowledge_fts') WHERE name = 'user_note'"); n != 1 {
			t.Fatalf("knowledge_fts 应有 user_note 列")
		}
		distinct := v2Count(t, l, "SELECT COUNT(DISTINCT item_id) FROM knowledge_fts")
		if total := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_fts"); total != distinct {
			t.Errorf("FTS 应每个条目一行（重复行只留最新）：%d 行 / %d 条目", total, distinct)
		}
		if distinct < int64(len(seeded)) {
			t.Errorf("既有索引行丢失：%d < %d", distinct, len(seeded))
		}
		for _, id := range seeded {
			if n := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_fts WHERE item_id = ? AND content = ? AND user_note = ''", id, "c 旧正文"+id); id == seeded[0] && n != 0 {
				// 第一条有重复行，保留的是 rowid 更大的 dup 行
				t.Errorf("重复行应保留最新一行，旧行不应残留：%d", n)
			} else if id != seeded[0] && n != 1 {
				t.Errorf("既有索引行应原样保留（user_note 为空）：%s %d", id, n)
			}
		}
		if n := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_fts_map m JOIN knowledge_fts f ON f.rowid = m.fts_rowid AND f.item_id = m.item_id"); n != distinct {
			t.Errorf("knowledge_fts_map 与索引行不一致：%d / %d", n, distinct)
		}
		if n := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_fts_map"); n != distinct {
			t.Errorf("knowledge_fts_map 行数 %d，应为 %d", n, distinct)
		}
		if n := v2Count(t, l, "SELECT COUNT(*) FROM sqlite_master WHERE name = 'sync_tombstones'"); n != 1 {
			t.Errorf("缺少 sync_tombstones 表")
		}
	}
	upgrade()
	post := open()
	check(post)

	// 迁移重放（崩溃续跑 / 清记录重跑）：不报错、不重复建索引行
	v2Exec(t, post, "DELETE FROM schema_migrations WHERE name = '0040-v2-user-note-and-sync-tombstones'")
	post.db.Close()
	upgrade()
	check(open())
}

func TestKnowledgeUserNoteAndSourceOrigin(t *testing.T) {
	l := newV2Library(t)
	ctx := context.Background()

	// 外部入口默认 manual；批注可被全文检索（user_note 与 title 同权重）
	id := v2CreateItem(t, l, CreateInput{Title: optStr("普通标题"), Content: optStr("正文"), UserNote: optStr("noteprobexyz 我的看法")})
	got := toGeneric(t, mustGet(t, l, id)).(map[string]any)
	if got["userNote"] != "noteprobexyz 我的看法" || got["sourceOrigin"] != "manual" {
		t.Fatalf("get 应返回批注与默认来源：%v", got)
	}
	if ids := v2ListIDs(t, l, ListQuery{Search: "noteprobexyz"}); len(ids) != 1 || ids[0] != id {
		t.Fatalf("批注应能被检索到：%v", ids)
	}
	// 采集管线显式写 capture；agent 来源合法；非法值报错且不入库
	cap := v2CreateItem(t, l, CreateInput{Title: optStr("剪藏"), SourceOrigin: optStr(sourceOriginCapture)})
	if o := toGeneric(t, mustGet(t, l, cap)).(map[string]any)["sourceOrigin"]; o != "capture" {
		t.Errorf("来源 = %v", o)
	}
	v2CreateItem(t, l, CreateInput{Title: optStr("agent 写的"), SourceOrigin: optStr(sourceOriginAgent)})
	before := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_items")
	if _, err := l.knowledgeCreate(ctx, CreateInput{Title: optStr("x"), SourceOrigin: optStr("robot")}); err == nil {
		t.Error("非法 sourceOrigin 应报错")
	}
	if after := v2Count(t, l, "SELECT COUNT(*) FROM knowledge_items"); after != before {
		t.Errorf("非法来源不应入库：%d → %d", before, after)
	}

	// 更新批注：索引随之刷新（旧词查不到，新词查得到）
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{UserNote: optStr("freshnoteabc")}); err != nil {
		t.Fatal(err)
	}
	if ids := v2ListIDs(t, l, ListQuery{Search: "noteprobexyz"}); len(ids) != 0 {
		t.Errorf("旧批注不应再命中：%v", ids)
	}
	if ids := v2ListIDs(t, l, ListQuery{Search: "freshnoteabc"}); len(ids) != 1 {
		t.Errorf("新批注应命中：%v", ids)
	}
	// 更新来源：合法值生效，非法值报错
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{SourceOrigin: optStr("agent")}); err != nil {
		t.Fatal(err)
	}
	if o := toGeneric(t, mustGet(t, l, id)).(map[string]any)["sourceOrigin"]; o != "agent" {
		t.Errorf("更新后来源 = %v", o)
	}
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{SourceOrigin: optStr("robot")}); err == nil {
		t.Error("更新为非法来源应报错")
	}
}

func mustGet(t *testing.T, l *Library, id string) any {
	t.Helper()
	v, err := l.knowledgeGet(context.Background(), id)
	if err != nil || v == nil {
		t.Fatalf("knowledgeGet(%s)：%v %v", id, v, err)
	}
	return v
}

func TestKnowledgeListOrganizeFilters(t *testing.T) {
	l := newV2Library(t)
	const day = int64(24 * 3600 * 1000)
	old := nowMs() - 45*day
	v2Exec(t, l, "INSERT INTO collections (id, name, sort_order, created_at, updated_at) VALUES ('c1', '合集', 1, 1, 1)")
	mk := func(title, origin, note, collection string, favorite bool, updatedAt int64) string {
		in := CreateInput{Title: optStr(title), Content: optStr(title), SourceOrigin: optStr(origin), UserNote: optStr(note)}
		if collection != "" {
			in.CollectionID = optStr(collection)
		}
		id := v2CreateItem(t, l, in)
		fav := 0
		if favorite {
			fav = 1
		}
		v2Exec(t, l, "UPDATE knowledge_items SET is_favorite = ?, updated_at = ? WHERE id = ?", fav, updatedAt, id)
		return id
	}
	stale := mk("待消化", "capture", "", "", false, old)
	withNote := mk("有批注", "capture", "读过了", "", false, old)
	inColl := mk("已归类", "capture", "", "c1", false, old)
	fav := mk("已收藏", "capture", "", "", true, old)
	recent := mk("刚采集", "capture", "", "", false, nowMs())
	manual := mk("手写笔记", "manual", "", "", false, old)

	eq := func(what string, got []string, want ...string) {
		t.Helper()
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s：得到 %v，期望 %v", what, got, want)
		}
	}
	truth := true
	capture, manualOrigin := "capture", "manual"
	eq("staleUnreviewed 默认 30 天", v2ListIDs(t, l, ListQuery{StaleUnreviewed: true}), stale)
	days := 60.0
	eq("staleUnreviewed 60 天内没有", v2ListIDs(t, l, ListQuery{StaleUnreviewed: true, StaleDays: &days}))
	days = 40
	eq("staleUnreviewed 40 天阈值仍包含 45 天前的", v2ListIDs(t, l, ListQuery{StaleUnreviewed: truth, StaleDays: &days}), stale)
	eq("sourceOrigin=capture", v2ListIDs(t, l, ListQuery{SourceOrigin: &capture}), stale, withNote, inColl, fav, recent)
	eq("sourceOrigin=manual", v2ListIDs(t, l, ListQuery{SourceOrigin: &manualOrigin}), manual)
	eq("uncategorizedOnly", v2ListIDs(t, l, ListQuery{UncategorizedOnly: true}), stale, withNote, fav, recent, manual)
	eq("来源 + 未归合集组合", v2ListIDs(t, l, ListQuery{SourceOrigin: &capture, UncategorizedOnly: true}), stale, withNote, fav, recent)

	bad := "robot"
	if _, err := l.knowledgeList(context.Background(), ListQuery{SourceOrigin: &bad}); err == nil {
		t.Error("非法 sourceOrigin 筛选应报错")
	}
	// 新筛选进入游标指纹：换筛选后沿用旧游标会被识别为不匹配，而不是静默返回错位的页
	limit := 1.0
	res, err := l.knowledgeList(context.Background(), ListQuery{SourceOrigin: &capture, Limit: &limit})
	if err != nil {
		t.Fatal(err)
	}
	cursor, _ := toGeneric(t, res).(map[string]any)["nextCursor"].(string)
	if cursor == "" {
		t.Fatal("limit=1 应产生下一页游标")
	}
	if _, err := l.knowledgeList(context.Background(), ListQuery{SourceOrigin: &manualOrigin, Limit: &limit, Cursor: &cursor}); err == nil {
		t.Error("筛选条件变化后复用旧游标应报错")
	}
	// 条目列表项携带批注与来源
	for _, e := range toGeneric(t, mustList(t, l, ListQuery{SourceOrigin: &capture})).(map[string]any)["entries"].([]any) {
		m := e.(map[string]any)
		if m["sourceOrigin"] != "capture" {
			t.Errorf("列表项缺少 sourceOrigin：%v", m)
		}
		if _, ok := m["userNote"]; !ok {
			t.Errorf("列表项缺少 userNote：%v", m)
		}
	}
}

func mustList(t *testing.T, l *Library, q ListQuery) any {
	t.Helper()
	v, err := l.knowledgeList(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSyncTombstonesOnPermanentDeletes(t *testing.T) {
	l := newV2Library(t)
	ctx := context.Background()
	a := v2CreateItem(t, l, CreateInput{Title: optStr("A")})
	b := v2CreateItem(t, l, CreateInput{Title: optStr("B")})
	v2Exec(t, l, "INSERT INTO collections (id, name, sort_order, created_at, updated_at) VALUES ('c1', '合集', 1, 1, 1)")
	v2Exec(t, l, "INSERT INTO tags (id, name, color_key, created_at, updated_at) VALUES ('t1', '标签', 'gray', 1, 1)")
	v2Exec(t, l, `INSERT INTO wiki_pages (id, title, normalized_title, generated_at, created_at, updated_at) VALUES ('w1', '页面', '页面', 1, 1, 1)`)

	// 回收站、还原、改字段都不写墓碑：只有永久删除才算「删除」
	if _, err := l.moveToTrash(ctx, []string{a}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.restore(ctx, []string{a}); err != nil {
		t.Fatal(err)
	}
	if ts := v2Tombstones(t, l); len(ts) != 0 {
		t.Fatalf("回收站/还原不应写墓碑：%v", ts)
	}

	if _, err := l.deleteForeverWithCleanup(ctx, []string{a, "no-such-item"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := l.collectionDelete(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.tagDelete(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	br := &Bridge{handlers: map[string]handler{}}
	l.registerWiki(br)
	id, _ := json.Marshal("w1")
	if v, err := br.handlers["wiki:deletePage"](ctx, []json.RawMessage{id}); err != nil || v != true {
		t.Fatalf("wiki:deletePage：%v %v", v, err)
	}
	want := []string{"collection:c1", "item:" + a, "tag:t1", "wiki_page:w1"}
	if got := v2Tombstones(t, l); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("墓碑 = %v，期望 %v（不存在的实体不写墓碑，未删的 %s 也不写）", got, want, b)
	}
	// 删除不存在的实体：不写墓碑，行为与原来一致
	if v, err := l.collectionDelete(ctx, "c1"); err != nil {
		t.Fatal(err)
	} else if toGeneric(t, v) != false {
		t.Errorf("重复删除应返回 false：%v", v)
	}
	if n := len(v2Tombstones(t, l)); n != len(want) {
		t.Errorf("重复删除后墓碑数 = %d", n)
	}
	// 同一实体再次被删（ID 复用）只保留一条，时间取最新
	v2Exec(t, l, "INSERT INTO collections (id, name, sort_order, created_at, updated_at) VALUES ('c1', '合集', 1, 1, 1)")
	if _, err := l.collectionDelete(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if n := v2Count(t, l, "SELECT COUNT(*) FROM sync_tombstones WHERE entity_type = 'collection' AND entity_id = 'c1'"); n != 1 {
		t.Errorf("同一实体的墓碑应只有一条，实际 %d", n)
	}
}

func TestResolveSourceOrigin(t *testing.T) {
	for _, c := range []struct {
		in      optString
		def     string
		want    string
		wantErr bool
	}{
		{optString{}, sourceOriginManual, "manual", false},
		{optString{}, sourceOriginCapture, "capture", false},
		{optStr("agent"), sourceOriginManual, "agent", false},
		{optStr("capture"), sourceOriginManual, "capture", false},
		{optStr(""), sourceOriginManual, "", true},
		{optStr("Capture"), sourceOriginManual, "", true},
		{optString{Set: true, Null: true}, sourceOriginAgent, "agent", false}, // JSON null 等同未传
	} {
		got, err := resolveSourceOrigin(c.in, c.def)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("%+v def=%s：得到 %q err=%v", c.in, c.def, got, err)
		}
	}
}
