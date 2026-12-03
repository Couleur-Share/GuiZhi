package main

// GET /api/sync/changes?type=wiki：词条携带 sourceItemIds（来源条目），分页游标不受影响。
// Wiki sync feed carries sourceItemIds per page; cursor paging is unchanged.

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

func syncWikiIDs(t *testing.T, out map[string]any) []string {
	t.Helper()
	pages, _ := out["wikiPages"].([]any)
	ids := make([]string, 0, len(pages))
	for _, p := range pages {
		ids = append(ids, p.(map[string]any)["id"].(string))
	}
	return ids
}

func syncWikiSourceIDs(t *testing.T, out map[string]any, id string) []string {
	t.Helper()
	for _, p := range out["wikiPages"].([]any) {
		m := p.(map[string]any)
		if m["id"] != id {
			continue
		}
		raw, ok := m["sourceItemIds"].([]any)
		if !ok {
			t.Fatalf("%s 的 sourceItemIds 必须是数组（而非 null / 缺省）：%v", id, m["sourceItemIds"])
		}
		ids := make([]string, 0, len(raw))
		for _, v := range raw {
			ids = append(ids, v.(string))
		}
		return ids
	}
	t.Fatalf("响应缺少词条 %s", id)
	return nil
}

func TestServerSyncWikiSourceItemIds(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	lib := f.rt.Lib
	itemA := v2CreateItem(t, lib, CreateInput{Title: optString{Set: true, Val: "来源甲"}, Content: optString{Set: true, Val: "甲"}})
	itemB := v2CreateItem(t, lib, CreateInput{Title: optString{Set: true, Val: "来源乙"}, Content: optString{Set: true, Val: "乙"}})

	var stmts []sqlite.Statement
	for i, id := range []string{"w1", "w2", "w3"} {
		ts := int64(1000 * (i + 1))
		stmts = append(stmts, sqlite.Statement{SQL: `INSERT INTO wiki_pages (id, title, normalized_title, kind, summary, body, generated_at, created_at, updated_at)
			VALUES (?, ?, ?, 'topic', '摘要', '正文', 1, 1, ?)`, Args: []any{id, "词条" + id, "词条" + id, ts}})
	}
	// w1：两个来源（乙更新，应排在前）；w2：无来源；w3：只有甲。
	for _, s := range []struct {
		page, item string
		at         int64
	}{{"w1", itemA, 10}, {"w1", itemB, 20}, {"w3", itemA, 30}} {
		stmts = append(stmts, sqlite.Statement{SQL: "INSERT INTO wiki_page_sources (page_id, item_id, created_at) VALUES (?, ?, ?)", Args: []any{s.page, s.item, s.at}})
	}
	if _, err := lib.db.Transaction(context.Background(), stmts); err != nil {
		t.Fatal(err)
	}

	// 整页：三个词条，来源顺序 created_at DESC，无来源为空数组。
	all := f.getJSON("/api/sync/changes?type=wiki&since=0&limit=10", 200)
	if got := syncWikiIDs(t, all); !reflect.DeepEqual(got, []string{"w1", "w2", "w3"}) {
		t.Fatalf("词条顺序 = %v", got)
	}
	if got := syncWikiSourceIDs(t, all, "w1"); !reflect.DeepEqual(got, []string{itemB, itemA}) {
		t.Errorf("w1 来源 = %v，期望 [%s %s]", got, itemB, itemA)
	}
	if got := syncWikiSourceIDs(t, all, "w2"); len(got) != 0 {
		t.Errorf("w2 无来源应为空数组：%v", got)
	}
	if got := syncWikiSourceIDs(t, all, "w3"); !reflect.DeepEqual(got, []string{itemA}) {
		t.Errorf("w3 来源 = %v", got)
	}
	// 空来源必须序列化为 [] 而不是 null。
	rawResp := srvBody(t, f.do("GET", "/api/sync/changes?type=wiki&since=2000&limit=1", testAdminToken, nil))
	var probe struct {
		WikiPages []struct {
			ID            string          `json:"id"`
			SourceItemIDs json.RawMessage `json:"sourceItemIds"`
		} `json:"wikiPages"`
	}
	if err := json.Unmarshal([]byte(rawResp), &probe); err != nil || len(probe.WikiPages) != 1 || probe.WikiPages[0].ID != "w2" {
		t.Fatalf("探测响应异常：%v %s", err, rawResp)
	}
	if string(probe.WikiPages[0].SourceItemIDs) != "[]" {
		t.Errorf("w2 的 sourceItemIds 原始 JSON = %s，期望 []", probe.WikiPages[0].SourceItemIDs)
	}

	// 分页：limit=2 → w1,w2 + hasMore；游标继续取到 w3，来源随页返回。
	p1 := f.getJSON("/api/sync/changes?type=wiki&since=0&limit=2", 200)
	if got := syncWikiIDs(t, p1); !reflect.DeepEqual(got, []string{"w1", "w2"}) || p1["hasMore"] != true {
		t.Fatalf("第一页 = %v hasMore=%v", got, p1["hasMore"])
	}
	if got := syncWikiSourceIDs(t, p1, "w1"); !reflect.DeepEqual(got, []string{itemB, itemA}) {
		t.Errorf("第一页 w1 来源 = %v", got)
	}
	since := strconv.FormatInt(int64(p1["nextSince"].(float64)), 10)
	p2 := f.getJSON("/api/sync/changes?type=wiki&since="+since+"&after="+p1["nextAfter"].(string)+"&limit=2", 200)
	if got := syncWikiIDs(t, p2); !reflect.DeepEqual(got, []string{"w3"}) || p2["hasMore"] != false {
		t.Fatalf("第二页 = %v hasMore=%v", got, p2["hasMore"])
	}
	if got := syncWikiSourceIDs(t, p2, "w3"); !reflect.DeepEqual(got, []string{itemA}) {
		t.Errorf("第二页 w3 来源 = %v", got)
	}

	// 空页不触发来源查询，仍返回空数组。
	empty := f.getJSON("/api/sync/changes?type=wiki&since=999999", 200)
	if pages, ok := empty["wikiPages"].([]any); !ok || len(pages) != 0 {
		t.Errorf("空页 wikiPages = %v", empty["wikiPages"])
	}
}
