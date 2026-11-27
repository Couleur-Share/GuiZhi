package main

// Remote MCP 2.0 的安全铁律：可见即边界（读/搜/移动/Wiki 穿透）、只整不毁、新建合集自动可见、mergeTags 不伤私有条目，
// 以及三级信源在检索结果与交接稿里的呈现。

import (
	"context"
	"slices"
	"strings"
	"testing"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

func (e *remoteMCPEnv) item(alias, title, content, origin, note, collection string, tags ...string) string {
	e.t.Helper()
	in := CreateInput{Title: optString{Set: true, Val: title}, Content: optString{Set: true, Val: content},
		SourceOrigin: optString{Set: true, Val: origin}, UserNote: optString{Set: true, Val: note}, TagNames: optStrings{Set: true, Val: tags}}
	if collection != "" {
		in.CollectionID = optString{Set: true, Val: e.ids[collection]}
	}
	e.ids[alias] = v2CreateItem(e.t, e.lib, in)
	return e.ids[alias]
}

func (e *remoteMCPEnv) collection(alias, name string) {
	e.t.Helper()
	v, err := e.lib.collectionCreate(context.Background(), CollectionCreateInput{Name: reqString{Valid: true, Val: name}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.ids[alias] = str(v.(map[string]any)["id"])
}

func (e *remoteMCPEnv) wikiPage(alias, title, body string, sources ...string) {
	e.t.Helper()
	id := "wiki-" + alias
	e.ids[alias] = id
	stmts := []sqlite.Statement{{SQL: `INSERT INTO wiki_pages (id, title, normalized_title, kind, summary, body, generated_at, created_at, updated_at)
		VALUES (?, ?, ?, 'topic', ?, ?, 1, 1, 1)`, Args: []any{id, title, strings.ToUpper(title), title + "摘要", body}}}
	stmts = append(stmts, wikiFtsStmts(id, title, title+"摘要", body)...)
	for _, s := range sources {
		stmts = append(stmts, sqlite.Statement{SQL: "INSERT INTO wiki_page_sources (page_id, item_id, created_at) VALUES (?, ?, 1)", Args: []any{id, e.ids[s]}})
	}
	if _, err := e.lib.db.Transaction(context.Background(), stmts); err != nil {
		e.t.Fatal(err)
	}
}

func (e *remoteMCPEnv) wikiLink(from, to string) {
	v2Exec(e.t, e.lib, "INSERT INTO wiki_page_links (from_page_id, to_page_id, created_at) VALUES (?, ?, 1)", e.ids[from], e.ids[to])
}

// seed 铺一份有公开合集、私密合集、未归合集与 Wiki 的小库。
func (e *remoteMCPEnv) seed() {
	e.collection("pub", "公开合集")
	e.collection("priv", "私密合集")
	e.item("pubNote", "公开笔记", "publicalpha 我自己的结论", sourceOriginManual, "", "pub", "common", "pubonly")
	e.item("pubClip", "公开剪藏", "publicalpha 外部文章", sourceOriginCapture, "", "pub", "common")
	e.item("privNote", "私密笔记", "topsecretalpha 绝密配方", sourceOriginManual, "", "priv", "common", "privonly")
	e.item("loose", "散落剪藏", "loosealpha 未归类", sourceOriginCapture, "", "")
	e.wikiPage("wPub", "公开主题", "publicalpha 编译正文", "pubNote")
	e.wikiPage("wPriv", "私密主题", "topsecretalpha 编译正文", "privNote")
	e.wikiPage("wMixed", "混合主题", "mixedalpha 同时引用公开与私密", "pubNote", "privNote")
	e.wikiPage("wFree", "无来源主题", "freealpha 没有任何来源条目")
	e.wikiLink("wPub", "wPriv")
	e.wikiLink("wPub", "wFree")
}

func entryIDs(t *testing.T, res map[string]any) []string {
	t.Helper()
	var ids []string
	for _, e := range structured(t, res)["entries"].([]any) {
		ids = append(ids, str(e.(map[string]any)["id"]))
	}
	return ids
}

func pageIDs(t *testing.T, res map[string]any) []string {
	t.Helper()
	var ids []string
	for _, p := range structured(t, res)["pages"].([]any) {
		ids = append(ids, str(p.(map[string]any)["id"]))
	}
	return ids
}

func TestRemoteMCPPrivateCollectionIsInvisible(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	tok := e.token(scopeSelected(false, e.ids["pub"]), false)

	// 搜：私密内容搜不到；公开内容正常
	if ids := entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "topsecretalpha"})); len(ids) != 0 {
		t.Errorf("私密条目不应被搜到：%v", ids)
	}
	if ids := entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "publicalpha"})); len(ids) != 2 {
		t.Errorf("公开条目应被搜到 2 条：%v", ids)
	}
	if ids := entryIDs(t, e.call(tok, "search_knowledge", map[string]any{"query": "loosealpha"})); len(ids) != 0 {
		t.Errorf("未授权未归合集时散落条目不可见：%v", ids)
	}
	notice := structured(t, e.call(tok, "search_knowledge", map[string]any{"collection": "私密合集"}))["notice"]
	if !strings.Contains(str(notice), "没有名为") || strings.Contains(str(notice), "私密合集（") {
		t.Errorf("指定私有合集应按不存在处理：%v", notice)
	}
	// 遍历：无关键词也只给可见条目
	if ids := entryIDs(t, e.call(tok, "search_knowledge", map[string]any{})); slices.Contains(ids, e.ids["privNote"]) || len(ids) != 2 {
		t.Errorf("遍历结果不应含私密条目：%v", ids)
	}

	// 读：不可见与不存在同一句话，且不含内容
	hidden := e.call(tok, "read_item", map[string]any{"id": e.ids["privNote"]})
	missing := e.call(tok, "read_item", map[string]any{"id": "no-such-id"})
	if !isErrorResult(hidden) || resultText(hidden) != resultText(missing) || strings.Contains(resultText(hidden), "绝密") {
		t.Errorf("越权读取应与不存在无法区分：%q vs %q", resultText(hidden), resultText(missing))
	}
	if res := e.call(tok, "read_item", map[string]any{"id": e.ids["loose"]}); !isErrorResult(res) {
		t.Error("未授权的未归合集条目不可读")
	}

	// 目录：看不到私有合集、私有标签，标签计数只算可见条目
	tax := structured(t, e.call(tok, "list_taxonomy", nil))
	raw := toJSON(tax)
	if strings.Contains(raw, "私密合集") || strings.Contains(raw, "privonly") || tax["uncategorized"] != nil {
		t.Errorf("目录泄露了私有信息：%s", raw)
	}
	for _, tag := range tax["tags"].([]any) {
		if m := tag.(map[string]any); m["name"] == "common" && m["visibleItemCount"] != float64(2) {
			t.Errorf("common 标签只应统计 2 个可见条目（实际库内 3 个），得 %v", m["visibleItemCount"])
		}
	}
	if raw := toJSON(structured(t, e.call(e.token(scopeAll, false), "list_taxonomy", nil))); !strings.Contains(raw, "privonly") || !strings.Contains(raw, "私密合集") {
		t.Errorf("全量 Token 应看得到所有分类：%s", raw)
	}

	// Wiki：来源含私有条目的页面（含混合来源）搜不到、读不到；出链里的私有页面也被过滤
	pages := pageIDs(t, e.call(tok, "search_wiki", map[string]any{"query": "publicalpha topsecretalpha mixedalpha freealpha"}))
	for _, hidden := range []string{"wPriv", "wMixed"} {
		if slices.Contains(pages, e.ids[hidden]) {
			t.Errorf("search_wiki 不应穿透返回 %s：%v", hidden, pages)
		}
	}
	if !slices.Contains(pages, e.ids["wPub"]) || !slices.Contains(pages, e.ids["wFree"]) {
		t.Errorf("公开来源与无来源的页面应可见：%v", pages)
	}
	for _, id := range []string{"wPriv", "wMixed"} {
		if res := e.call(tok, "read_wiki", map[string]any{"id": e.ids[id]}); !isErrorResult(res) || strings.Contains(resultText(res), "绝密") {
			t.Errorf("read_wiki 不应读到 %s：%s", id, resultText(res))
		}
	}
	if res := e.call(tok, "read_wiki", map[string]any{"title": "私密主题"}); !isErrorResult(res) {
		t.Error("按标题读私有页面同样应拒绝")
	}
	page := resultText(e.call(tok, "read_wiki", map[string]any{"title": "公开主题"}))
	if strings.Contains(page, "私密主题") || !strings.Contains(page, "无来源主题") || !strings.Contains(page, "公开笔记") || !strings.Contains(page, "T2") {
		t.Errorf("read_wiki 出链应只含可见页面、来源只含可见条目、并标注 T2：\n%s", page)
	}
	if all := resultText(e.call(e.token(scopeAll, false), "read_wiki", map[string]any{"title": "公开主题"})); !strings.Contains(all, "私密主题") {
		t.Errorf("全量 Token 应看到完整出链：\n%s", all)
	}
}

func TestRemoteMCPSearchTiersFiltersAndStale(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	all := e.token(scopeAll, false)
	ids := func(args map[string]any) []string {
		got := entryIDs(t, e.call(all, "search_knowledge", args))
		slices.Sort(got)
		return got
	}
	want := func(aliases ...string) []string {
		var out []string
		for _, a := range aliases {
			out = append(out, e.ids[a])
		}
		slices.Sort(out)
		return out
	}
	if got := ids(map[string]any{"sourceTier": "personal"}); !slices.Equal(got, want("pubNote", "privNote")) {
		t.Errorf("personal 应只含 T1：%v", got)
	}
	if got := ids(map[string]any{"sourceTier": "external"}); !slices.Equal(got, want("pubClip", "loose")) {
		t.Errorf("external 应只含 T3：%v", got)
	}
	v2Exec(t, e.lib, "UPDATE knowledge_items SET updated_at = 1000 WHERE id = ?", e.ids["loose"])
	if got := ids(map[string]any{"staleOnly": true}); !slices.Equal(got, want("loose")) {
		t.Errorf("staleOnly 应只含待消化剪藏：%v", got)
	}
	if got := ids(map[string]any{"uncategorizedOnly": true}); !slices.Equal(got, want("loose")) {
		t.Errorf("uncategorizedOnly：%v", got)
	}
	if got := entryIDs(t, e.call(e.token(scopeSelected(false, e.ids["pub"]), false), "search_knowledge", map[string]any{"staleOnly": true})); len(got) != 0 {
		t.Errorf("无未归合集授权时 staleOnly 不应返回任何条目：%v", got)
	}
	if res := e.call(all, "search_knowledge", map[string]any{"sourceTier": "bogus"}); !isErrorResult(res) {
		t.Error("非法 sourceTier 应报校验错误")
	}
	if res := e.call(all, "search_knowledge", map[string]any{"limit": 51}); !isErrorResult(res) {
		t.Error("limit 超过 50 应报校验错误")
	}
	byTag := entryIDs(t, e.call(all, "search_knowledge", map[string]any{"tag": "PubOnly"}))
	if len(byTag) != 1 || byTag[0] != e.ids["pubNote"] {
		t.Errorf("tag 按名称（不区分大小写）过滤：%v", byTag)
	}

	// 信源标注与批注随结果返回
	e.item("annotated", "带批注的剪藏", "annotatedalpha 外部原文", sourceOriginCapture, "我认为第三点不对", "")
	entries := structured(t, e.call(all, "search_knowledge", map[string]any{"query": "annotatedalpha"}))["entries"].([]any)
	first := entries[0].(map[string]any)
	if first["sourceTier"] != "T1" || !strings.Contains(str(first["sourceLabel"]), "含个人批注") || first["userNote"] != "我认为第三点不对" {
		t.Errorf("带批注的外部资料应是 T1 并随结果返回批注：%v", first)
	}

	// 温和加权：同样的相关度下，T1 排在更新的 T3 前面
	e.item("tiePersonal", "tiebreakzeta 对照", "tiebreakzeta 同样的正文", sourceOriginManual, "", "")
	e.item("tieExternal", "tiebreakzeta 对照", "tiebreakzeta 同样的正文", sourceOriginCapture, "", "")
	if got := entryIDs(t, e.call(all, "search_knowledge", map[string]any{"query": "tiebreakzeta"})); len(got) != 2 || got[0] != e.ids["tiePersonal"] {
		t.Errorf("T1 应排在同等相关的 T3 之前：%v", got)
	}
}

func TestRemoteMCPReadItemCarriesTierAndPinsNote(t *testing.T) {
	e := newRemoteMCPEnv(t)
	e.seed()
	e.item("annotated", "带批注的剪藏", "外部原文第一段", sourceOriginCapture, "我的独立判断", "pub")
	tok := e.token(scopeAll, false)

	clip := resultText(e.call(tok, "read_item", map[string]any{"id": e.ids["pubClip"]}))
	if !strings.Contains(clip, "[信源：外部平台剪藏，未经人工核实]") || strings.Contains(clip, "## 个人批注") {
		t.Errorf("未批注的剪藏应显式标 T3 且没有批注段：\n%s", clip)
	}
	own := resultText(e.call(tok, "read_item", map[string]any{"id": e.ids["pubNote"]}))
	if !strings.Contains(own, "[信源：用户/Agent 个人实测记录]") || !strings.Contains(own, `source_tier: "T1"`) {
		t.Errorf("个人笔记应显式标 T1：\n%s", own)
	}
	note := resultText(e.call(tok, "read_item", map[string]any{"id": e.ids["annotated"]}))
	if !strings.Contains(note, "[信源：含个人批注的外部资料]") || strings.Index(note, "## 个人批注") > strings.Index(note, "外部原文第一段") ||
		strings.Index(note, "## 个人批注") < 0 || !strings.Contains(note, "我的独立判断") {
		t.Errorf("批注应独立置顶在原文之前：\n%s", note)
	}
	v2Exec(t, e.lib, "UPDATE knowledge_items SET deleted_at = 1 WHERE id = ?", e.ids["pubClip"])
	if res := e.call(tok, "read_item", map[string]any{"id": e.ids["pubClip"]}); !isErrorResult(res) {
		t.Error("回收站里的条目不可读")
	}
}
