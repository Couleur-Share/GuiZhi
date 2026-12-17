package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestServerHybridImageOrder(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), "second.png"), []byte("\x89PNG\r\n\x1a\nsecond"), 0600); err != nil {
		t.Fatal(err)
	}
	first := workerItem(t, l, "A", "local-image://card.png")
	second := workerItem(t, l, "B", "local-image://second.png")
	third := workerItem(t, l, "C", "纯文字")
	runWorker(t, f, semanticJobID, "scheduled")
	set := func(id, kind string, x float32) {
		v := make([]float32, 768)
		v[0] = x
		v2Exec(t, l, "UPDATE knowledge_vector_parts SET vector=? WHERE item_id=? AND kind=?", float32Blob(v), id, kind)
	}
	set(first, "document", .95)
	set(first, "image", .5)
	set(second, "image", .875)
	set(third, "document", .375)
	before := calls.Load()
	check := func(limit int, want ...int) {
		t.Helper()
		out, err := l.aiWorker.preview(context.Background(), ListQuery{Search: "abstract"}, limit, nil)
		if err != nil || len(out.Entries) != limit || out.Entries[0]["id"] != first || !slices.Equal(out.ImageOrder, want) {
			t.Fatalf("原图顺序 %v，期望 %v，错误 %v", out.ImageOrder, want, err)
		}
	}
	check(3, 1, 0)
	check(1, 0)
	set(second, "image", .5)
	check(2, 0, 1)
	set(first, "image", .249)
	check(2, 1)
	set(first, "document", .375)
	for _, q := range []ListQuery{{Search: "abstract", excludeLocal: true}, {Search: "abstract", textOnly: true}} {
		out, err := l.aiWorker.preview(context.Background(), q, 3, nil)
		if err != nil || len(out.ImageOrder) != 0 {
			t.Fatal("问答或纯文字不应返回图片顺序", err)
		}
	}
	if calls.Load() != before+1 {
		t.Fatal("原图排序不应多发查询")
	}
}

// 同一收藏正文第一，第二张图片优于第一张。模拟查询方向为第 0 维。
func TestServerHybridRelatedImage(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	file := filepath.Join(l.paths.ImagesDir(), "other.png")
	if err := os.WriteFile(file, []byte("\x89PNG\r\n\x1a\nsecond"), 0600); err != nil {
		t.Fatal(err)
	}
	id := workerItem(t, l, "panel", "正文示例 local-image://card.png local-image://other.png")
	runWorker(t, f, semanticJobID, "scheduled")
	score := func(kind string, ordinal int, x float32) {
		v := make([]float32, 768)
		v[0] = x
		v2Exec(t, l, "UPDATE knowledge_vector_parts SET vector=? WHERE item_id=? AND kind=? AND ordinal=?", float32Blob(v), id, kind, ordinal)
	}
	score("document", 0, .875)
	score("image", 0, .5)
	score("image", 1, .75)
	before := calls.Load()
	search := func() map[string]any {
		t.Helper()
		m := f.postJSON(hybridPath, map[string]any{"query": map[string]any{"search": "panel"}, "allowCloud": true}, 200)
		rows := m["entries"].([]any)
		if m["mode"] != "hybrid" || len(rows) != 1 || m["total"] != float64(1) {
			t.Fatalf("结果重复或丢失 %v", m)
		}
		e := rows[0].(map[string]any)
		if e["id"] != id || e["matchKind"] != "document" || e["partNumber"] != float64(1) || !strings.Contains(str(e["matchText"]), "正文示例") {
			t.Fatal("主命中或摘要被替换")
		}
		if !strings.HasPrefix(str(e["snippet"]), "正文示例") {
			t.Fatal("摘要泄露了嵌入任务前缀")
		}
		return e
	}
	check := func(asset string, n int) {
		t.Helper()
		e := search()
		image, ok := e["imageMatch"].(map[string]any)
		if !ok || image["asset"] != asset || image["partNumber"] != float64(n) {
			t.Fatalf("缺少匹配原图 %s #%d，得到 %v", asset, n, image)
		}
	}
	check("other.png", 2)
	if calls.Load() != before+1 {
		t.Fatal("附加原图不应多发查询")
	}
	ctx := context.Background()
	out, err := l.aiWorker.preview(ctx, ListQuery{Search: "panel", excludeLocal: true}, 20, nil)
	if err != nil || len(out.Entries) != 1 || out.Entries[0]["imageMatch"] != nil {
		t.Fatal("问答不应返回附加原图", err)
	}
	store := mcpTokensFor(l.configDir)
	rec, _, err := store.Create("scope", scopeSelected(true, "c1"), false)
	if err != nil {
		t.Fatal(err)
	}
	allow := true
	rec, err = store.Update(rec.ID, nil, nil, &allow)
	if err != nil {
		t.Fatal(err)
	}
	out, err = l.aiWorker.preview(ctx, ListQuery{Search: "panel"}, 20, rec)
	if err != nil || out.Mode != "hybrid" || len(out.Entries) != 1 || out.Entries[0]["imageMatch"] != nil {
		t.Fatal("MCP 不应返回附加原图", err)
	}
	score("image", 1, .5)
	check("card.png", 1)
	score("image", 0, .249)
	score("image", 1, .25)
	check("other.png", 2)
	score("image", 1, .249)
	if search()["imageMatch"] != nil {
		t.Fatal("低于阈值的图片不应出现")
	}
	score("image", 1, .75)
	other := v2CreateItem(t, l, CreateInput{Title: optStr("私有"), Content: optStr("local-image://other.png")})
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: other, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	if search()["imageMatch"] != nil {
		t.Fatal("与仅本地资料共用的图片仍然可见")
	}
	v2Exec(t, l, "UPDATE knowledge_items SET content='unrelated' WHERE id=?", other)
	check("other.png", 2)
	if err := os.WriteFile(file, []byte("\x89PNG\r\n\x1a\nchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if search()["imageMatch"] != nil {
		t.Fatal("图片替换后旧命中仍然可见")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if search()["imageMatch"] != nil {
		t.Fatal("缺失图片仍然可见")
	}
}
