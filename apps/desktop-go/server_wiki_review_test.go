package main

import (
	"context"
	"testing"
)

func TestServerWikiSourceReview(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	v2Exec(t, l, `INSERT INTO wiki_pages(id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at)
 VALUES ('guide','归档','归档','topic','指南','原文',1,1,1)`)
	sources := []map[string]any{}
	for _, text := range []string{"保存期：7 天", "保存期：30 天"} {
		id := v2CreateItem(t, l, CreateInput{Title: optStr(text), Content: optStr(text)})
		v2Exec(t, l, "INSERT INTO wiki_page_sources(page_id,item_id,created_at) VALUES('guide',?,1)", id)
		sources = append(sources, map[string]any{"id": id, "updatedAt": v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", id)})
	}
	review := map[string]any{"pageId": "guide", "updatedAt": 1, "sources": sources}
	const body = "原文\n\n两篇适用版本不同"
	save := func(body string) {
		f.postJSON("/api/rpc/wiki:updatePage", []any{map[string]any{"pageId": "guide", "body": body, "review": review}}, 200)
	}
	save("丢弃原文")
	review["updatedAt"] = 2
	save(body)
	review["updatedAt"] = 1
	review["sources"] = []any{sources[0], sources[0]}
	save(body)
	review["sources"] = sources
	v2Exec(t, l, "UPDATE knowledge_items SET updated_at=updated_at+1 WHERE id=?", sources[0]["id"])
	save(body)
	if v2Count(t, l, "SELECT count(*) FROM wiki_page_revisions") != 0 {
		t.Fatal("过期来源或无效复核产生修订")
	}
	sources[0]["updatedAt"] = v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", sources[0]["id"])
	save(body)
	save(body)
	if v2Count(t, l, "SELECT count(*) FROM wiki_pages WHERE manual_edited_at IS NOT NULL AND body=?", body) != 1 || v2Count(t, l, "SELECT count(*) FROM wiki_page_revisions") != 1 {
		t.Fatal("未保留唯一修订")
	}
	ctx := context.Background()
	rows, err := l.db.Query(ctx, "SELECT id FROM wiki_page_revisions WHERE body='原文'")
	if err != nil || len(rows.Values) != 1 {
		t.Fatal("原文已丢失", err)
	}
	if ok, err := l.wikiRestoreRevision(ctx, rows.Values[0][0]); err != nil || !ok {
		t.Fatal("恢复失败", err)
	}
	if v2Count(t, l, "SELECT count(*) FROM wiki_pages WHERE body='原文'") != 1 || v2Count(t, l, "SELECT count(*) FROM wiki_page_sources s JOIN knowledge_items i ON s.item_id=i.id WHERE i.title=i.content") != 2 {
		t.Fatal("原文或来源有损")
	}
}
