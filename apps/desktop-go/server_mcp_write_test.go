package main

// Remote MCP 2.0 写工具的安全铁律：越权移动被拒、只整不毁、新建合集自动可见、mergeTags 不伤私有条目。

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func (e *remoteMCPEnv) tagsOf(alias string) []string {
	e.t.Helper()
	names, err := e.lib.currentTagNames(context.Background(), e.ids[alias])
	if err != nil {
		e.t.Fatal(err)
	}
	return names
}

func (e *remoteMCPEnv) column(alias, col string) any {
	e.t.Helper()
	rows, err := e.lib.db.Query(context.Background(), "SELECT "+col+" FROM knowledge_items WHERE id = ?", e.ids[alias])
	if err != nil || len(rows.Values) != 1 {
		e.t.Fatalf("读取 %s.%s 失败：%v", alias, col, err)
	}
	return rows.Values[0][0]
}

func receiptsByID(t *testing.T, res map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, r := range structured(t, res)["results"].([]any) {
		m := r.(map[string]any)
		out[str(m["id"])] = m
	}
	return out
}

func TestRemoteMCPOrganizeCannotTouchPrivateItems(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	tok := e.token(scopeSelected(false, e.ids["pub"]), true)

	res := e.call(tok, "organize_items", map[string]any{
		"ids": []string{e.ids["privNote"], e.ids["pubClip"], "no-such-id"}, "addTags": []string{"整理过"}, "archive": true, "userNote": "Agent 看过"})
	if isErrorResult(res) {
		t.Fatalf("部分成功不应整体报错：%s", resultText(res))
	}
	got := receiptsByID(t, res)
	if got[e.ids["pubClip"]]["ok"] != true {
		t.Errorf("可见条目应整理成功：%v", got[e.ids["pubClip"]])
	}
	if got[e.ids["privNote"]]["ok"] != false || got[e.ids["privNote"]]["error"] != got["no-such-id"]["error"] {
		t.Errorf("越权条目的回执应与不存在一模一样：%v vs %v", got[e.ids["privNote"]], got["no-such-id"])
	}
	if e.column("privNote", "status") != "active" || e.column("privNote", "user_note") != "" || slices.Contains(e.tagsOf("privNote"), "整理过") {
		t.Error("私有条目不应被改动")
	}

	// 把可见条目移进私有合集：目标合集按「不存在」处理，不会落进私有合集
	res = e.call(tok, "organize_items", map[string]any{"ids": []string{e.ids["pubNote"]}, "targetCollection": "私密合集"})
	if !isErrorResult(res) || e.column("pubNote", "collection_id") != e.ids["pub"] {
		t.Errorf("不可见的目标合集应拒绝移动：%s", resultText(res))
	}
	// 移到未归合集：Token 未授权未归合集时拒绝（否则条目会移出自己的可见范围）
	res = e.call(tok, "organize_items", map[string]any{"ids": []string{e.ids["pubNote"]}, "targetCollection": ""})
	if !isErrorResult(res) || e.column("pubNote", "collection_id") != e.ids["pub"] {
		t.Errorf("无未归合集授权时不能移到未归合集：%s", resultText(res))
	}
	// 一条都没成功要如实报错，而不是表现成成功
	res = e.call(tok, "organize_items", map[string]any{"ids": []string{e.ids["privNote"]}, "addTags": []string{"x"}})
	if !isErrorResult(res) {
		t.Error("全部失败时 isError 应为 true")
	}
	if res := e.call(tok, "organize_items", map[string]any{"ids": []string{e.ids["pubNote"]}}); !isErrorResult(res) {
		t.Error("没有任何操作应报校验错误")
	}
}

func TestRemoteMCPOrganizeNeverRewritesOriginalContent(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	id := e.item("clip", "带文字稿的剪藏", "原始采集正文 originalalpha", sourceOriginCapture, "我原来的批注", "pub", "旧标签")
	v2Exec(t, e.lib, "UPDATE knowledge_items SET transcript = ? WHERE id = ?", "原始口播文字稿", id)
	tok := e.token(scopeAll, true)

	res := e.call(tok, "organize_items", map[string]any{"ids": []string{id}, "targetCollection": "公开合集",
		"addTags": []string{"新标签"}, "removeTags": []string{"旧标签"}, "archive": true, "userNote": "Agent 的补充",
		"content": "试图覆盖正文", "transcript": "试图覆盖文字稿"}) // 多余字段必须被忽略
	if isErrorResult(res) {
		t.Fatal(resultText(res))
	}
	if e.column("clip", "content") != "原始采集正文 originalalpha" || e.column("clip", "transcript") != "原始口播文字稿" {
		t.Error("organize_items 绝不能改写 content / transcript")
	}
	if note := str(e.column("clip", "user_note")); note != "我原来的批注\n\n— Agent 补充：Agent 的补充" {
		t.Errorf("已有批注应保留并追加，而不是覆盖：%q", note)
	}
	if tags := e.tagsOf("clip"); !slices.Equal(tags, []string{"新标签"}) || e.column("clip", "status") != "archived" {
		t.Errorf("标签与归档应按请求更新：%v %v", tags, e.column("clip", "status"))
	}
	if n := v2Count(t, e.lib, "SELECT COUNT(*) FROM knowledge_items WHERE deleted_at IS NOT NULL"); n != 0 {
		t.Errorf("不得有任何条目进回收站：%d", n)
	}
	// 追加批注后检索（FTS 的 user_note 列）能命中，取消归档可逆
	if got := entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "补充"})); !slices.Contains(got, id) {
		t.Errorf("新批注应可被检索：%v", got)
	}
	e.call(tok, "organize_items", map[string]any{"ids": []string{id}, "archive": false, "targetCollection": ""})
	if e.column("clip", "status") != "active" || e.column("clip", "collection_id") != nil {
		t.Error("取消归档与移到未归合集应生效")
	}
	if res := e.call(tok, "organize_items", map[string]any{"ids": []string{id}, "userNote": "   "}); !isErrorResult(res) {
		t.Error("不提供清空批注的能力")
	}
}

func TestRemoteMCPSaveNoteAutoGrantsNewCollection(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	tok := e.token(scopeSelected(false, e.ids["pub"]), true)

	res := e.call(tok, "save_note", map[string]any{"title": "Agent 复盘", "content": "# 复盘\nagentalpha 的结论", "userNote": "来自 Agent",
		"collection": "Agent 笔记", "createCollectionIfMissing": true, "tags": []string{"复盘", "复盘", "agent"}})
	saved := structured(t, res)
	id, newCol := str(saved["id"]), str(saved["createdCollectionId"])
	if id == "" || newCol == "" || saved["sourceTier"] != "T1" {
		t.Fatalf("保存结果不对：%v", saved)
	}
	recs, _ := e.tokens.List()
	if !slices.Contains(recs[0].Scope.AllowedCollections, newCol) {
		t.Errorf("selected 模式下新建合集应自动写回 Token 的可见范围：%v", recs[0].Scope.AllowedCollections)
	}
	e.ids["saved"] = id
	if e.column("saved", "source_origin") != "agent" || e.column("saved", "item_type") != "note" || e.column("saved", "collection_id") != newCol {
		t.Error("应标记 source_origin=agent、类型 note、落在新合集")
	}
	found := structured(t, e.call(tok, "search_knowledge", map[string]any{"query": "agentalpha"}))["entries"].([]any)
	if len(found) != 1 {
		t.Fatalf("新建后自己必须看得到：%v", found)
	}
	hit := found[0].(map[string]any)
	if hit["sourceOrigin"] != "agent" || hit["collection"] != "Agent 笔记" || hit["userNote"] != "来自 Agent" || len(hit["tags"].([]any)) != 2 {
		t.Errorf("检索结果应带 agent 来源、合集、批注与去重后的标签：%v", hit)
	}
	if read := resultText(e.call(tok, "read_item", map[string]any{"id": id})); !strings.Contains(read, "[信源：用户/Agent 个人实测记录]") {
		t.Errorf("read_item 应读得到并标 T1：\n%s", read)
	}

	// 再次保存到同名合集：复用而不是重复创建
	again := structured(t, e.call(tok, "save_note", map[string]any{"title": "第二条", "content": "x", "collection": "agent 笔记"}))
	if again["createdCollectionId"] != nil || v2Count(t, e.lib, "SELECT COUNT(*) FROM collections WHERE name = 'Agent 笔记'") != 1 {
		t.Errorf("同名可见合集应复用：%v", again)
	}
}

func TestRemoteMCPSaveNoteRespectsScope(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	tok := e.token(scopeSelected(false, e.ids["pub"]), true)
	before := v2Count(t, e.lib, "SELECT COUNT(*) FROM knowledge_items")

	cases := map[string]map[string]any{
		"未授权未归合集时不带 collection": {"title": "t", "content": "c"},
		"写进私有合集（不允许新建）":         {"title": "t", "content": "c", "collection": "私密合集"},
		"缺标题": {"content": "c"},
		"缺正文": {"title": "t"},
	}
	for name, args := range cases {
		if res := e.call(tok, "save_note", args); !isErrorResult(res) {
			t.Errorf("%s：应拒绝：%s", name, resultText(res))
		}
	}
	if n := v2Count(t, e.lib, "SELECT COUNT(*) FROM knowledge_items"); n != before {
		t.Errorf("被拒绝的保存不应落库：%d → %d", before, n)
	}
	// 与私有合集同名的「新建」是另一个合集：私有合集不会因此被写入或暴露
	res := e.call(tok, "save_note", map[string]any{"title": "t", "content": "c", "collection": "私密合集", "createCollectionIfMissing": true})
	newCol := str(structured(t, res)["createdCollectionId"])
	if newCol == "" || newCol == e.ids["priv"] || v2Count(t, e.lib, "SELECT COUNT(*) FROM knowledge_items WHERE collection_id = ?", e.ids["priv"]) != 1 {
		t.Errorf("同名新建应得到全新合集，私有合集保持原样：%v", newCol)
	}
	// 授权了未归合集的 Token 可以不带 collection
	open := e.token(scopeSelected(true, e.ids["pub"]), true)
	if res := e.call(open, "save_note", map[string]any{"title": "散", "content": "c"}); isErrorResult(res) {
		t.Errorf("授权未归合集后应允许：%s", resultText(res))
	}
}

func TestRemoteMCPMergeTagsLeavesPrivateItemsAlone(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	tok := e.token(scopeSelected(false, e.ids["pub"]), true)

	res := e.call(tok, "organize_items", map[string]any{"mergeTags": map[string]any{"from": "common", "to": "shared"}})
	merge := structured(t, res)["mergeTags"].(map[string]any)
	if merge["ok"] != true || merge["migrated"] != float64(2) || merge["fromTagRemoved"] != false {
		t.Fatalf("应迁移 2 个可见条目且保留仍被私有条目使用的旧标签：%v", merge)
	}
	for _, alias := range []string{"pubNote", "pubClip"} {
		if tags := e.tagsOf(alias); !slices.Contains(tags, "shared") || slices.Contains(tags, "common") {
			t.Errorf("%s 的标签应由 common 换成 shared：%v", alias, tags)
		}
	}
	if tags := e.tagsOf("privNote"); !slices.Equal(slices.Sorted(slices.Values(tags)), []string{"common", "privonly"}) {
		t.Errorf("私有条目的标签不应被改动：%v", tags)
	}
	if v2Count(t, e.lib, "SELECT COUNT(*) FROM tags WHERE name = 'common'") != 1 {
		t.Error("仍被私有条目使用的全局标签不能删除")
	}
	if got := entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "shared"})); len(got) != 2 {
		t.Errorf("迁移后 FTS 的标签列应同步：%v", got)
	}

	// 只在可见条目上使用的旧标签：迁移完成后清理全局记录
	res = e.call(tok, "organize_items", map[string]any{"mergeTags": map[string]any{"from": "pubonly", "to": "solo"}})
	if merge := structured(t, res)["mergeTags"].(map[string]any); merge["migrated"] != float64(1) || merge["fromTagRemoved"] != true {
		t.Errorf("无人再用的旧标签应被清理：%v", merge)
	}
	if v2Count(t, e.lib, "SELECT COUNT(*) FROM sync_tombstones WHERE entity_type = 'tag'") != 1 {
		t.Error("清理标签应留下同步墓碑")
	}
	for _, bad := range []map[string]any{{"from": "a", "to": "A"}, {"from": "", "to": "b"}} {
		res := e.call(tok, "organize_items", map[string]any{"mergeTags": bad})
		if structured(t, res)["mergeTags"].(map[string]any)["ok"] != false {
			t.Errorf("非法 mergeTags 应报错：%v", bad)
		}
	}
}
