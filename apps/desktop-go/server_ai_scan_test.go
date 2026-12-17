package main

import (
	"context"
	"fmt"
	"reflect"
	"testing"
)

// 预期顺序按原版的 rowid 顺序独立列出。分数均可用 float32 精确表示。
func TestServerHybridScan(t *testing.T) {
	ctx := context.Background()
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	w := l.aiWorker
	p, err := w.plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	space := p.embeddingSpace()
	col, tag := "c2", "tag"
	v2Exec(t, l, `WITH RECURSIVE seq(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM seq WHERE x<260)
 INSERT INTO knowledge_items(id,title,content,collection_id,created_at,updated_at)
 SELECT printf('p%03d',x),'合成','测试',CASE WHEN x IN (2,260) THEN 'c2' ELSE 'c1' END,?,? FROM seq`, p.embedSince+1, p.embedSince+1)
	v2Exec(t, l, "INSERT INTO tags(id,name,created_at,updated_at) VALUES('tag','测试',1,1)")
	v2Exec(t, l, "INSERT INTO knowledge_item_tags(item_id,tag_id) VALUES('p001','tag'),('p260','tag')")
	v2Exec(t, l, `INSERT INTO server_ai_embedding_cache(item_id,space,kind,ordinal,asset,error) SELECT id,?,'complete',0,'','' FROM knowledge_items`, space)
	blob := func(x float32) []byte { v := make([]float32, 768); v[0] = x; return float32Blob(v) }
	v2Exec(t, l, `INSERT INTO knowledge_vector_parts SELECT ?,id,'document',0,'','doc',768,CASE id WHEN 'p001' THEN ? WHEN 'p002' THEN ? WHEN 'p129' THEN ? WHEN 'p260' THEN ? ELSE ? END,1 FROM knowledge_items ORDER BY id`, space, blob(.5), blob(.75), blob(.25), blob(.75), blob(.249))
	v2Exec(t, l, `INSERT INTO knowledge_vector_parts VALUES(?, 'p001','image',1,'second.png','img',768,?,1),(?,'p002','image',0,'first.png','img',768,?,1),('other','p129','document',0,'','decoy',768,?,1)`, space, blob(.875), space, blob(.75), blob(1))
	v2Exec(t, l, "INSERT INTO server_ai_embedding_cache(item_id,space,kind,ordinal,asset,error) VALUES('p129','other','complete',0,'','')")
	a := vectorMatch{"p001", "image", "second.png", "img", 1, .875, nil}
	b := vectorMatch{"p002", "document", "", "doc", 0, .75, &vectorMatch{"p002", "image", "first.png", "img", 0, .75, nil}}
	c := vectorMatch{"p260", "document", "", "doc", 0, .75, nil}
	d := vectorMatch{"p129", "document", "", "doc", 0, .25, nil}
	for _, tc := range []struct {
		name string
		q    ListQuery
		want []vectorMatch
	}{
		{"全库", ListQuery{}, []vectorMatch{a, b, c, d}},
		{"窄合集", ListQuery{CollectionID: &col}, []vectorMatch{b, c}},
		{"标签", ListQuery{TagID: &tag}, []vectorMatch{a, c}},
		{"交集", ListQuery{CollectionID: &col, TagID: &tag}, []vectorMatch{c}},
		{"指定条目", ListQuery{onlyIDs: []string{"p129", "p260"}, excludeLocal: true}, []vectorMatch{c, d}},
	} {
		for _, k := range []int{1, 2, 4, 60} {
			t.Run(fmt.Sprintf("%s/K%d", tc.name, k), func(t *testing.T) {
				q := tc.q
				q.Search = "合成查询"
				got, err := w.nearest(ctx, p, q, k, nil)
				want := tc.want[:min(k, len(tc.want))]
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("结果 %v 预期 %v 错误 %v", got, want, err)
				}
			})
		}
	}
	v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=1 WHERE id='p260'")
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: "p002", Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	result, err := w.preview(ctx, ListQuery{Search: "forbidden", CollectionID: &col, excludeLocal: true}, 20, nil)
	if err != nil || result.Total != 0 || result.Mode != "text" || calls.Load() != before {
		t.Fatal("删除或仅本地后仍检索", err)
	}
}
