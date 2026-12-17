package main

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// 只在临时库增加独立的第六列，沿用产品查询及 BM25 权重，保留原 rowid 映射。
// 不改正文，不让正文末尾和转写开头拼成一个短语。
func addTestTranscriptIndex(t *testing.T, l *Library) {
	t.Helper()
	v2Exec(t, l, "ALTER TABLE knowledge_fts RENAME TO original_fts")
	v2Exec(t, l, "CREATE VIRTUAL TABLE knowledge_fts USING fts5(item_id UNINDEXED, title, user_note, content, tags, transcript)")
	v2Exec(t, l, `INSERT INTO knowledge_fts(rowid,item_id,title,user_note,content,tags)
		SELECT rowid,item_id,title,user_note,content,tags FROM original_fts`)
	refreshTestTranscripts(t, l)
}

// 仅模拟旧的同表对照组。独立索引由服务端代码维护。
func refreshTestTranscripts(t *testing.T, l *Library) {
	t.Helper()
	rows, err := l.db.Query(context.Background(), `SELECT m.fts_rowid,i.transcript FROM knowledge_items i
 JOIN knowledge_fts_map m ON m.item_id=i.id WHERE coalesce(i.transcript,'')!=''`)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows.Values {
		v2Exec(t, l, "UPDATE knowledge_fts SET transcript=? WHERE rowid=?", SegmentTextForFts(str(r[1])), r[0])
	}
}

// 保留第六步的合并计分口径。产品独立展示，不受前五名额限制。
func fillTranscriptHits(t *testing.T, l *Library, q ListQuery, entries []map[string]any) []map[string]any {
	t.Helper()
	if len(entries) >= 5 {
		return entries
	}
	if q.textOnly {
		mode := "recall"
		q.SearchMode = &mode
	}
	for _, e := range entries {
		q.ExcludedItemIDs = append(q.ExcludedItemIDs, str(e["id"]))
	}
	q.transcriptOnly = true
	limit := float64(5 - len(entries))
	q.Limit = &limit
	page, err := l.knowledgeList(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return append(entries, page.(map[string]any)["entries"].([]map[string]any)...)
}

// 单独的补充样本，不计入冻结的 30 题。
func TestRetrievalTranscriptScopeAndEdits(t *testing.T) {
	e := newRemoteMCPEnv(t)
	ctx := context.Background()
	e.collection("pub", "课程")
	e.collection("priv", "会议")
	audio := v2CreateItem(t, e.lib, CreateInput{Title: optStr("课程录音"), ItemType: optStr("audio"),
		Content: optStr("采样"), Transcript: optStr("频率设置，声纹聚类需要分段。"), CollectionID: optStr(e.ids["pub"])})
	private := v2CreateItem(t, e.lib, CreateInput{Title: optStr("会议录屏"), ItemType: optStr("video"),
		Transcript: optStr("声纹聚类 私密议程"), CollectionID: optStr(e.ids["priv"])})
	e.lib.headlessServer = true
	if err := e.lib.initAIPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.lib.initTranscriptIndex(ctx); err != nil {
		t.Fatal(err)
	}
	pub := e.ids["pub"]
	q := ListQuery{Search: "声纹聚类", CollectionID: &pub}
	hits := fillTranscriptHits(t, e.lib, q, nil)
	if len(hits) != 1 || hits[0]["id"] != audio || len(fillTranscriptHits(t, e.lib, q, hits)) != 1 {
		t.Fatal("独立索引未按合集过滤或重复返回了同一条目")
	}
	addTestTranscriptIndex(t, e.lib)
	token := e.token(scopeSelected(false, e.ids["pub"]), false)
	check := func(query string, want ...string) {
		t.Helper()
		got := entryIDs(t, e.call(token, "search_knowledge", map[string]any{"query": query, "mode": "transcript"}))
		if !slices.Equal(got, want) {
			t.Fatalf("%s 返回 %v，应为 %v", query, got, want)
		}
		entries := fillTranscriptHits(t, e.lib, ListQuery{Search: query, CollectionID: &pub}, nil)
		if len(entries) != len(want) || (len(entries) > 0 && entries[0]["id"] != want[0]) {
			t.Fatalf("独立转写索引 %s 返回 %v，应为 %v", query, entries, want)
		}
	}
	if !slices.Equal(v2ListIDs(t, e.lib, ListQuery{Search: "私密议程", transcriptOnly: true}), []string{private}) {
		t.Fatal("私密条目必须已被索引才能验证权限过滤")
	}
	check("私密议程")
	check("声纹聚类", audio)
	if err := e.lib.saveRule(ctx, policyRequest{Kind: "item", ID: private, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	all := e.token(scopeAll, false)
	if got := entryIDs(t, e.call(all, "search_knowledge", map[string]any{"query": "声纹聚类", "mode": "transcript"})); !slices.Equal(got, []string{audio}) {
		t.Fatal("全库 MCP 授权也应排除仅本地资料")
	}
	check("采样频率") // 正文和转写不能拼接出不存在的短语
	if _, err := e.lib.moveToTrash(ctx, []string{audio}); err != nil {
		t.Fatal(err)
	}
	check("声纹聚类")
	if _, err := e.lib.restore(ctx, []string{audio}); err != nil {
		t.Fatal(err)
	}
	check("声纹聚类", audio)

	update := func(in UpdateInput) {
		t.Helper()
		if _, err := e.lib.knowledgeUpdate(ctx, audio, in); err != nil {
			t.Fatal(err)
		}
		refreshTestTranscripts(t, e.lib)
	}
	update(UpdateInput{Transcript: optStr("降噪参数")})
	check("声纹聚类")
	check("降噪参数", audio)
	update(UpdateInput{Title: optStr("课程录音修订")})
	check("降噪参数", audio)
	update(UpdateInput{Transcript: optStr("")})
	check("降噪参数")
	if !slices.Equal(v2ListIDs(t, e.lib, ListQuery{Search: "采样"}), []string{audio}) {
		t.Fatal("清空转写后仍应能搜到正文")
	}
}

// 对照观察 BM25 对长转写的长度惩罚。只记录名次，不把名次下降设为成功条件。
func TestRetrievalTranscriptLength(t *testing.T) {
	l := newServerFixture(t, "", "", nil).rt.Lib
	seedRetrievalCorpus(t, l)
	video := v2CreateItem(t, l, CreateInput{Title: optStr("音轨对齐"), ItemType: optStr("video"),
		Content: optStr("课程笔记"), Transcript: optStr(strings.Repeat("这是一段课程讲解", 1500) + "尾部校验标记")})
	for range 5 {
		v2CreateItem(t, l, CreateInput{Title: optStr("编辑笔记"), Content: optStr("顺带提及音轨对齐")})
	}
	search := func(term string) []map[string]any {
		t.Helper()
		page, err := l.knowledgeList(context.Background(), ListQuery{Search: term})
		if err != nil {
			t.Fatal(err)
		}
		return page.(map[string]any)["entries"].([]map[string]any)
	}
	rank := func(separate bool) int {
		entries := search("音轨对齐")
		if separate {
			entries = fillTranscriptHits(t, l, ListQuery{Search: "音轨对齐"}, entries)
		}
		i := slices.IndexFunc(entries, func(row map[string]any) bool { return row["id"] == video })
		if len(entries) != 6 || i < 0 {
			t.Fatal("标题和五条正文均应命中")
		}
		return i + 1
	}
	before := rank(false)
	separate := rank(true)
	hits := fillTranscriptHits(t, l, ListQuery{Search: "尾部校验标记"}, search("尾部校验标记"))
	if before != 1 || separate != before || len(hits) != 1 || hits[0]["id"] != video {
		t.Fatal("独立索引应保留标题首位，并找回转写末尾")
	}
	addTestTranscriptIndex(t, l)
	after := rank(false)
	tail := search("尾部校验标记")
	if len(tail) != 1 || tail[0]["id"] != video {
		t.Fatal("长转写末尾的中文短语未命中")
	}
	t.Logf("标题命中名次 基线=%d 同表=%d 独立=%d，同表末尾命中词在结果摘要中可见=%t", before, after, separate,
		strings.Contains(str(tail[0]["snippet"]), "尾部校验标记"))
}
