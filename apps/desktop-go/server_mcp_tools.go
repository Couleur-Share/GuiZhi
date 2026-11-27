package main

// Remote MCP 2.0 的共用辅助与三个条目读工具：list_taxonomy / search_knowledge / read_item。
// Wiki 读工具见 server_mcp_wiki.go，写工具见 server_mcp_write.go，工具清单与 schema 见 server_mcp_schema.go。
//
// 可见即边界：所有读写都先过 Token 的 mcpScope；不可见的条目与「不存在」返回同一句话，不泄露私有内容的存在。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

const (
	remoteSearchMaxLimit = 50
	remoteSearchOverscan = 3 // 加权重排前多取的倍数
	remoteSearchFetchCap = 150
	remoteNoteSnippet    = 300
	remoteItemNotFound   = "找不到该条目：它不存在，或不在当前 Token 被授权的范围内。"
)

type remoteTool struct {
	name, title, desc string
	write             bool
	schema            map[string]any
	run               func(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any
}

// mcpToolJSON 把结构化结果同时放进 text（供只认文本的客户端）与 structuredContent。
func mcpToolJSON(v any) map[string]any {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	res := mcpTextResult(strings.TrimRight(buf.String(), "\n"), false)
	res["structuredContent"] = v
	return res
}

func mcpToolErr(format string, a ...any) map[string]any {
	return mcpTextResult(fmt.Sprintf(format, a...), true)
}

// decodeToolArgs 解码工具入参；缺省或 null 视为空对象，未知字段忽略。
func decodeToolArgs(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func badArgs(err error) map[string]any {
	return mcpToolErr("Input validation error: %v", err)
}

// sqlVisible 返回「该合集列对本 Token 可见」的 SQL 条件，结果永不为 NULL（供 NOT 取反时安全）。
func (s mcpScope) sqlVisible(col string) (string, []any) {
	if s.Mode == "all" {
		return "1=1", nil
	}
	var parts []string
	var args []any
	if len(s.AllowedCollections) > 0 {
		parts = append(parts, "("+col+" IS NOT NULL AND "+col+" IN ("+placeholders(len(s.AllowedCollections), ",")+"))")
		args = append(args, anySlice(s.AllowedCollections)...)
	}
	if s.AllowUncategorized {
		parts = append(parts, col+" IS NULL")
	}
	if len(parts) == 0 {
		return "0", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

type mcpCollection struct {
	ID, Name string
	Count    int64
}

// visibleCollections 列出本 Token 可见的合集（按界面顺序），Count 为未删除条目数。
func (m *remoteMCP) visibleCollections(ctx context.Context, scope mcpScope) ([]mcpCollection, error) {
	rows, err := m.lib.rdb().Query(ctx, `SELECT c.id, c.name, (
		SELECT COUNT(*) FROM knowledge_items i WHERE i.collection_id = c.id AND i.deleted_at IS NULL
	) FROM collections c ORDER BY c.sort_order, c.created_at`)
	if err != nil {
		return nil, err
	}
	var out []mcpCollection
	for _, r := range rows.Values {
		id, _ := r[0].(string)
		if !scope.visible(id) {
			continue
		}
		name, _ := r[1].(string)
		out = append(out, mcpCollection{ID: id, Name: name, Count: asInt(r[2])})
	}
	return out, nil
}

// findCollection 先按 id 精确匹配，再按名称（不区分大小写）匹配。
func findCollection(cols []mcpCollection, ref string) (mcpCollection, bool) {
	ref = jsTrim(ref)
	for _, c := range cols {
		if c.ID == ref {
			return c, true
		}
	}
	for _, c := range cols {
		if strings.EqualFold(c.Name, ref) {
			return c, true
		}
	}
	return mcpCollection{}, false
}

func collectionNames(cols []mcpCollection) string {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.Name
	}
	if len(names) == 0 {
		return "（没有可见合集）"
	}
	return strings.Join(names, "、")
}

// itemTier 判定条目层级；来源未标记且无批注的历史数据按 T3 对待（保守：未经核实）。
func itemTier(origin, note string) aiflow.SourceTier {
	if t := aiflow.ClassifySourceTier(origin, note); t != aiflow.TierUnknown {
		return t
	}
	return aiflow.TierExternal
}

func tierFields(t aiflow.SourceTier) map[string]any {
	return map[string]any{"sourceTier": t.Level(), "sourceLabel": t.Label()}
}

func mcpTagNames(v any) []string {
	out := []string{}
	if tags, ok := v.([]map[string]any); ok {
		for _, t := range tags {
			out = append(out, str(t["name"]))
		}
	}
	return out
}

// ── list_taxonomy ──

func toolListTaxonomy(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, _ json.RawMessage) map[string]any {
	scope := rec.Scope
	cols, err := m.visibleCollections(ctx, scope)
	if err != nil {
		return mcpToolErr("读取合集失败：%v", err)
	}
	colViews := make([]map[string]any, 0, len(cols))
	for _, c := range cols {
		colViews = append(colViews, map[string]any{"id": c.ID, "name": c.Name, "itemCount": c.Count})
	}
	var uncategorized any
	if scope.visible(nil) {
		rows, err := m.lib.rdb().Query(ctx, "SELECT COUNT(*) FROM knowledge_items WHERE collection_id IS NULL AND deleted_at IS NULL")
		if err != nil {
			return mcpToolErr("读取未归合集计数失败：%v", err)
		}
		uncategorized = map[string]any{"itemCount": asInt(rows.Values[0][0])}
	}
	vis, visArgs := scope.sqlVisible("i.collection_id")
	rows, err := m.lib.rdb().Query(ctx, `SELECT t.id, t.name, t.color_key, (
		SELECT COUNT(*) FROM knowledge_item_tags kit JOIN knowledge_items i ON i.id = kit.item_id
		WHERE kit.tag_id = t.id AND i.deleted_at IS NULL AND `+vis+`
	) FROM tags t ORDER BY t.name`, visArgs...)
	if err != nil {
		return mcpToolErr("读取标签失败：%v", err)
	}
	tags := []map[string]any{}
	for _, r := range rows.Values {
		n := asInt(r[3])
		if n == 0 && scope.Mode != "all" {
			continue // 只存在于不可见条目上的标签，名字本身也不外露
		}
		tags = append(tags, map[string]any{"id": r[0], "name": r[1], "colorKey": r[2], "visibleItemCount": n})
	}
	return mcpToolJSON(map[string]any{"collections": colViews, "uncategorized": uncategorized, "tags": tags})
}

// ── search_knowledge ──

type searchArgs struct {
	Query             string   `json:"query"`
	Limit             *float64 `json:"limit"`
	Platform          string   `json:"platform"`
	Collection        string   `json:"collection"`
	Tag               string   `json:"tag"`
	UncategorizedOnly bool     `json:"uncategorizedOnly"`
	StaleOnly         bool     `json:"staleOnly"`
	SourceTier        string   `json:"sourceTier"`
}

func searchNotice(msg string) map[string]any {
	return mcpToolJSON(map[string]any{"total": 0, "returned": 0, "entries": []any{}, "notice": msg})
}

func toolSearchKnowledge(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any {
	var in searchArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return badArgs(err)
	}
	limit := 10
	if in.Limit != nil {
		if *in.Limit != float64(int(*in.Limit)) || *in.Limit < 1 || *in.Limit > remoteSearchMaxLimit {
			return badArgs(fmt.Errorf("limit 必须是 1..%d 的整数", remoteSearchMaxLimit))
		}
		limit = int(*in.Limit)
	}
	if in.Platform != "" && !mcpContains(mcpPlatforms, in.Platform) {
		return badArgs(fmt.Errorf("platform 必须是 %s 之一", strings.Join(mcpPlatforms, "/")))
	}
	if !mcpContains([]string{"", "all", "personal", "external"}, in.SourceTier) {
		return badArgs(fmt.Errorf("sourceTier 必须是 personal / external / all"))
	}
	scope := rec.Scope
	if scope.empty() {
		return searchNotice("当前 Token 没有被授权任何合集。")
	}
	cols, err := m.visibleCollections(ctx, scope)
	if err != nil {
		return mcpToolErr("检索失败：%v", err)
	}
	names := map[string]string{}
	for _, c := range cols {
		names[c.ID] = c.Name
	}
	q := map[string]any{"scope": "all", "includeArchived": true}
	query := jsTrim(in.Query)
	fetch := limit
	if query != "" {
		q["search"], q["searchMode"] = query, "recall"
		fetch = min(limit*remoteSearchOverscan, remoteSearchFetchCap)
	}
	q["limit"] = fetch
	if in.Collection != "" {
		c, ok := findCollection(cols, in.Collection)
		if !ok {
			return searchNotice("没有名为「" + in.Collection + "」的可见合集。现有：" + collectionNames(cols))
		}
		q["collectionId"] = c.ID
	}
	if in.Tag != "" {
		rows, err := m.lib.rdb().Query(ctx, "SELECT id FROM tags WHERE id = ? OR LOWER(name) = LOWER(?) LIMIT 1", jsTrim(in.Tag), jsTrim(in.Tag))
		if err != nil {
			return mcpToolErr("检索失败：%v", err)
		}
		if len(rows.Values) == 0 {
			return searchNotice("没有标签「" + in.Tag + "」的条目。")
		}
		q["tagId"] = rows.Values[0][0]
	}
	if in.Platform != "" {
		q["platform"] = in.Platform
	}
	if in.SourceTier != "" {
		q["sourceTier"] = in.SourceTier
	}
	q["uncategorizedOnly"], q["staleUnreviewed"] = in.UncategorizedOnly, in.StaleOnly
	if scope.Mode != "all" {
		q["collectionScope"] = map[string]any{"ids": scope.AllowedCollections, "includeUncategorized": scope.AllowUncategorized}
	}
	data, _ := json.Marshal(q)
	var lq ListQuery
	if err := json.Unmarshal(data, &lq); err != nil {
		return mcpToolErr("检索失败：%v", err)
	}
	res, err := m.lib.knowledgeList(ctx, lq)
	if err != nil {
		return mcpToolErr("检索失败：%v", err)
	}
	out, _ := res.(map[string]any)
	entries, _ := out["entries"].([]map[string]any)
	if query != "" {
		entries = rerankEntriesByTier(entries)
	}
	if len(entries) > limit {
		entries = entries[:limit]
	}
	views := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		note := str(e["userNote"])
		view := tierFields(itemTier(str(e["sourceOrigin"]), note))
		view["id"], view["title"], view["itemType"] = e["id"], e["title"], e["itemType"]
		view["sourceOrigin"], view["platform"] = e["sourceOrigin"], e["platform"]
		view["collection"] = nil
		if name, ok := names[str(e["collectionId"])]; ok {
			view["collection"] = name
		}
		view["tags"], view["userNote"] = mcpTagNames(e["tags"]), mcpTruncate(note, remoteNoteSnippet)
		view["snippet"], view["updatedAt"] = mcpCollapseSnippet(str(e["snippet"])), mcpFormatDate(asInt(e["updatedAt"]))
		views = append(views, view)
	}
	return mcpToolJSON(map[string]any{"total": asInt(out["total"]), "returned": len(views), "entries": views,
		"hint": "用 read_item 加条目 id 读取完整交接稿；sourceTier 为 T1 的条目是个人真知，应优先采信。"})
}

// rerankEntriesByTier 对已按相关度排好的命中做信源温和加权（T1 略微上浮，见 aiflow.TierBoost）。
func rerankEntriesByTier(entries []map[string]any) []map[string]any {
	hits := make([]aiflow.SearchHit, len(entries))
	byID := map[string]map[string]any{}
	for i, e := range entries {
		id := str(e["id"])
		byID[id] = e
		hits[i] = aiflow.SearchHit{ID: id, Tier: aiflow.ClassifySourceTier(str(e["sourceOrigin"]), str(e["userNote"]))}
	}
	reranked := aiflow.RerankByTier(hits)
	out := make([]map[string]any, len(reranked))
	for i, h := range reranked {
		out[i] = byID[h.ID]
	}
	return out
}

func mcpContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func mcpTruncate(s string, n int) string {
	if r := []rune(jsTrim(s)); len(r) > n {
		return string(r[:n]) + "…"
	}
	return jsTrim(s)
}

// ── read_item ──

type readItemArgs struct {
	ID              string `json:"id"`
	IncludeFullText *bool  `json:"includeFullText"`
}

func toolReadItem(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any {
	var in readItemArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return badArgs(err)
	}
	id := jsTrim(in.ID)
	if id == "" {
		return badArgs(fmt.Errorf("id: 必填"))
	}
	got, err := m.lib.knowledgeGet(ctx, id)
	if err != nil {
		return mcpToolErr("读取条目失败：%v", err)
	}
	item, _ := got.(map[string]any)
	if item == nil || item["deletedAt"] != nil || !rec.Scope.visible(item["collectionId"]) {
		return mcpToolErr("%s", remoteItemNotFound) // 不存在与不可见同一句话
	}
	collection := ""
	if cid := str(item["collectionId"]); cid != "" {
		rows, err := m.lib.rdb().Query(ctx, "SELECT name FROM collections WHERE id = ?", cid)
		if err != nil {
			return mcpToolErr("读取条目失败：%v", err)
		}
		if len(rows.Values) > 0 {
			collection = str(rows.Values[0][0])
		}
	}
	h := aiHandoffItem{
		Title: str(item["title"]), Content: str(item["content"]), Transcript: str(item["transcript"]), Summary: str(item["summary"]),
		ItemType: str(item["itemType"]), SourceURI: str(item["sourceUri"]), Collection: collection, CreatedAtMs: asInt(item["createdAt"]),
		Tags: mcpTagNames(item["tags"]), UserNote: str(item["userNote"]), SourceOrigin: str(item["sourceOrigin"]),
	}
	if h.SourceOrigin == "" && h.UserNote == "" {
		h.SourceOrigin = sourceOriginCapture // 历史数据未标记来源：按未经核实的外部剪藏标注，不留空白
	}
	include := in.IncludeFullText == nil || *in.IncludeFullText
	return mcpTextResult(buildAiHandoff(h, include).Text, false)
}
