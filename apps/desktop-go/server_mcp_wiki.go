package main

// Remote MCP 2.0 的 Wiki 读工具：search_wiki / read_wiki（T2 编译知识）。
//
// 可见规则（plan §5.1）：页面的关联来源必须「全部」落在 Token 的可见范围内才返回；
// 启用来源规则后，无法核实来源的旧页面不可见。出链指向的页面同样按此规则过滤，避免经由链接泄露私有页面标题。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

const (
	remoteWikiDefaultLimit = 10
	remoteWikiMaxLimit     = 20
)

// wikiPageVisible 报告页面的全部来源条目是否都对 scope 可见。
func (m *remoteMCP) wikiPageVisible(ctx context.Context, pageID string, scope mcpScope) (bool, error) {
	if m.lib.headlessServer {
		rows, err := m.lib.rdb().Query(ctx, `SELECT 1 WHERE EXISTS(SELECT 1 FROM server_ai_retired_wiki WHERE page_id=?) OR ((SELECT guarded FROM server_ai_state)=1 AND NOT EXISTS(SELECT 1 FROM wiki_page_sources WHERE page_id=?))`, pageID, pageID)
		if err != nil || len(rows.Values) > 0 {
			return false, err
		}
	}
	if scope.Mode == "all" && !m.lib.headlessServer {
		return true, nil
	}
	vis, args := scope.sqlVisible("i.collection_id")
	vis = "(" + vis + m.privacySQL("i.id") + ")"
	rows, err := m.lib.rdb().Query(ctx, `SELECT 1 FROM wiki_page_sources s JOIN knowledge_items i ON i.id = s.item_id
		WHERE s.page_id = ? AND NOT `+vis+` LIMIT 1`, append([]any{pageID}, args...)...)
	if err != nil {
		return false, err
	}
	return len(rows.Values) == 0, nil
}

type searchWikiArgs struct {
	Query string   `json:"query"`
	Limit *float64 `json:"limit"`
}

func toolSearchWiki(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any {
	var in searchWikiArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return badArgs(err)
	}
	limit := remoteWikiDefaultLimit
	if in.Limit != nil {
		if *in.Limit != float64(int(*in.Limit)) || *in.Limit < 1 || *in.Limit > remoteWikiMaxLimit {
			return badArgs(fmt.Errorf("limit 必须是 1..%d 的整数", remoteWikiMaxLimit))
		}
		limit = int(*in.Limit)
	}
	match, ok := BuildFtsMatchQuery(jsTrim(in.Query), FtsRecall)
	if !ok {
		return mcpToolJSON(map[string]any{"total": 0, "pages": []any{}, "notice": "请给出检索关键词。"})
	}
	_ = m.lib.flushWikiInvalidations(ctx) // 尽力而为：来源条目变化后先重建受影响页面；失败时用现有页面检索
	sql := `SELECT p.id, p.title, p.kind, p.summary FROM (
		SELECT page_id, bm25(wiki_fts, 0.0, 10.0, 3.0, 1.0) AS rank FROM wiki_fts WHERE wiki_fts MATCH ?
	) f JOIN wiki_pages p ON p.id = f.page_id`
	args := []any{match}
	if rec.Scope.Mode != "all" || m.lib.headlessServer {
		vis, visArgs := rec.Scope.sqlVisible("i.collection_id")
		vis = "(" + vis + m.privacySQL("i.id") + ")"
		sql += ` WHERE NOT EXISTS (SELECT 1 FROM wiki_page_sources s JOIN knowledge_items i ON i.id = s.item_id
			WHERE s.page_id = p.id AND NOT ` + vis + `)`
		args = append(args, visArgs...)
		if m.lib.headlessServer {
			sql += " AND p.id NOT IN (SELECT page_id FROM server_ai_retired_wiki) AND ((SELECT guarded FROM server_ai_state)=0 OR EXISTS(SELECT 1 FROM wiki_page_sources WHERE page_id=p.id))"
		}
	}
	rows, err := m.lib.rdb().Query(ctx, sql+" ORDER BY f.rank ASC LIMIT ?", append(args, limit)...)
	if err != nil {
		return mcpToolErr("检索 Wiki 失败：%v", err)
	}
	pages := make([]map[string]any, 0, len(rows.Values))
	for _, r := range rows.Values {
		view := tierFields(aiflow.TierWiki)
		view["id"], view["title"], view["kind"] = r[0], r[1], r[2]
		view["summary"] = mcpCollapseSnippet(str(r[3]))
		pages = append(pages, view)
	}
	return mcpToolJSON(map[string]any{"total": len(pages), "pages": pages, "hint": "用 read_wiki 加页面 id 或标题读取正文。Wiki 是 AI 整理的 T2 资料，与 T1 个人记录冲突时以后者为准。"})
}

type readWikiArgs struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

const remoteWikiNotFound = "找不到该 Wiki 页面：它不存在，或其来源不在当前 Token 被授权的范围内。"

func toolReadWiki(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any {
	var in readWikiArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return badArgs(err)
	}
	id, title := jsTrim(in.ID), jsTrim(in.Title)
	if id == "" && title == "" {
		return badArgs(fmt.Errorf("id 与 title 至少给一个"))
	}
	_ = m.lib.flushWikiInvalidations(ctx)
	rows, err := m.lib.rdb().Query(ctx, `SELECT id, title, kind, summary, body FROM wiki_pages
		WHERE id = ? OR normalized_title = ? ORDER BY (id = ?) DESC LIMIT 1`, id, aiflow.NormalizeWikiTitle(title), id)
	if err != nil {
		return mcpToolErr("读取 Wiki 失败：%v", err)
	}
	if len(rows.Values) == 0 {
		return mcpToolErr("%s", remoteWikiNotFound)
	}
	page := rows.Values[0]
	pageID := str(page[0])
	if ok, err := m.wikiPageVisible(ctx, pageID, rec.Scope); err != nil {
		return mcpToolErr("读取 Wiki 失败：%v", err)
	} else if !ok {
		return mcpToolErr("%s", remoteWikiNotFound)
	}
	links, err := m.lib.rdb().Query(ctx, `SELECT p.id, p.title FROM wiki_page_links l JOIN wiki_pages p ON p.id = l.to_page_id
		WHERE l.from_page_id = ? ORDER BY p.title`, pageID)
	if err != nil {
		return mcpToolErr("读取 Wiki 失败：%v", err)
	}
	var out []string
	for _, r := range links.Values {
		if ok, err := m.wikiPageVisible(ctx, str(r[0]), rec.Scope); err == nil && ok {
			out = append(out, fmt.Sprintf("- [[%s]]（id=%s）", str(r[1]), str(r[0])))
		}
	}
	srcs, err := m.lib.rdb().Query(ctx, `SELECT i.id, i.title, i.source_origin, i.user_note FROM wiki_page_sources s
		JOIN knowledge_items i ON i.id = s.item_id WHERE s.page_id = ? AND i.deleted_at IS NULL ORDER BY s.created_at`, pageID)
	if err != nil {
		return mcpToolErr("读取 Wiki 失败：%v", err)
	}
	var sources []string
	for _, r := range srcs.Values {
		t := itemTier(str(r[2]), str(r[3]))
		sources = append(sources, fmt.Sprintf("- 《%s》（id=%s，%s）", str(r[1]), str(r[0]), t.Level()))
	}
	var b strings.Builder
	b.WriteString(aiflow.TierWiki.Label() + " T2 级资料：AI 编译整理而成，不是原始资料；与 T1 个人记录冲突时以后者为准。\n\n")
	b.WriteString("# " + str(page[1]) + "\n\n类型：" + str(page[2]) + "\n")
	if s := jsTrim(str(page[3])); s != "" {
		b.WriteString("\n> " + s + "\n")
	}
	b.WriteString("\n" + str(page[4]) + "\n")
	if len(out) > 0 {
		b.WriteString("\n## 出链\n" + strings.Join(out, "\n") + "\n")
	}
	if len(sources) > 0 {
		b.WriteString("\n## 来源条目（可用 read_item 读取）\n" + strings.Join(sources, "\n") + "\n")
	}
	return mcpTextResult(b.String(), false)
}
