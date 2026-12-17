package main

import (
	"context"
	"testing"
)

func TestServerAskFingerprintReuse(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	a := workerItem(t, l, "A", "原文")
	b := workerItem(t, l, "B", "另一篇")
	v2Exec(t, l, "UPDATE knowledge_items SET transcript='原转写',updated_at=42 WHERE id=?", a)
	read := func() askVersions {
		t.Helper()
		versions, err := l.askSourceVersions(ctx, []string{a, b, a}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return versions
	}
	count := func() int64 { return v2Count(t, l, "SELECT COUNT(*) FROM server_ask_fingerprints") }
	ka, kb := askRefKey{"item", a}, askRefKey{"item", b}
	before := read()
	if len(before) != 2 || count() != 2 || before[ka].transcript != askTranscriptVersion("原转写") {
		t.Fatal("首次核对未按条目建立正文与转写指纹")
	}
	v2Exec(t, l, "UPDATE knowledge_items SET is_favorite=1,updated_at=43 WHERE id=?", b)
	if count() != 2 || read()[kb].updatedAt != "43" {
		t.Fatal("元数据更新应保留内容指纹并读取最新时间")
	}
	state, err := l.aiState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 保持时间戳不变，在旧请求读出正文后、回填前修改来源。
	v2Exec(t, l, "UPDATE knowledge_items SET content='新正文' WHERE id=?", a)
	if err := l.cacheAskFingerprints(ctx, state.revision, [][3]string{{a, before[ka].version, before[ka].transcript}}); err != nil {
		t.Fatal(err)
	}
	if count() != 1 || v2Count(t, l, "SELECT COUNT(*) FROM server_ask_fingerprints WHERE item_id=?", b) != 1 {
		t.Fatal("旧请求写回了过期指纹，或误清了无关条目")
	}
	after := read()
	if after[ka].version == before[ka].version || after[ka].transcript != before[ka].transcript || after[ka].updatedAt != "42" {
		t.Fatal("同一时间戳的正文变化未正确识别")
	}
	v2Exec(t, l, "UPDATE knowledge_items SET transcript=NULL WHERE id=?", a)
	if read()[ka].transcript != "" || count() != 2 {
		t.Fatal("删除转写后仍保留旧时间引用")
	}
	v2Exec(t, l, "INSERT INTO collections(id,name,sort_order,created_at,updated_at) VALUES('private','仅本地',1,1,1)")
	if err := l.saveRule(ctx, policyRequest{Kind: "collection", ID: "private", Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	v2Exec(t, l, "UPDATE knowledge_items SET collection_id='private' WHERE id=?", a)
	if _, ok := read()[ka]; ok {
		t.Fatal("已缓存的来源移入仅本地合集后仍可使用")
	}
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: b, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	if len(read()) != 0 {
		t.Fatal("缓存绕过了撤权")
	}
	v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=44 WHERE id=?", a)
	v2Exec(t, l, "DELETE FROM knowledge_items WHERE id=?", b)
	if count() != 0 {
		t.Fatal("软删除或彻底删除后仍遗留指纹")
	}
}
