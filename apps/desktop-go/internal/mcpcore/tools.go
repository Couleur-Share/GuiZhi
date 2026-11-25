package mcpcore

// search_knowledge / read_item 的业务实现：对应主包 mcp.go 的 mcpSearch / mcpReadItem。
// 返回给模型的文案逐字与 TS 版（tools.ts）一致。
// Business logic of the two MCP tools; output text is byte-identical to the TS and `--mcp` implementations.

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	defaultLimit = 10.0
	maxLimit     = 50.0
	snippetChars = 120
)

func formatDate(ms int64) string { return time.UnixMilli(ms).Local().Format("2006-01-02") }

func collapseSnippet(text string) string {
	flat := collapseWhitespace(text)
	if utf16Len(flat) > snippetChars {
		return utf16Slice(flat, snippetChars) + "…"
	}
	return flat
}

type searchInput struct {
	query      *string
	limit      *float64
	platform   string
	collection string
}

func (s *store) mcpSearch(ctx context.Context, in searchInput, sc scope) (string, error) {
	query := ""
	if in.query != nil {
		query = jsTrim(*in.query)
	}
	if query == "" {
		return "请给出检索关键词。", nil
	}
	if sc.empty() {
		return "归知当前没有向 MCP 开放任何合集。请在归知的「设置 → MCP 接入」里调整可访问范围。", nil
	}
	all, err := s.collections(ctx)
	if err != nil {
		return "", err
	}
	// 范围内可见的合集（selected 模式只保留勾选的；顺序沿用 sort_order）
	var cols []collection
	for _, c := range all {
		if sc.Mode == "all" {
			cols = append(cols, c)
			continue
		}
		for _, id := range sc.AllowedCollections {
			if c.id == id {
				cols = append(cols, c)
				break
			}
		}
	}
	collectionID := ""
	if wanted := jsTrim(in.collection); wanted != "" {
		lowered := jsLower(wanted)
		for _, c := range cols {
			if jsLower(c.name) == lowered {
				collectionID = c.id
				break
			}
		}
		if collectionID == "" {
			names := make([]string, 0, len(cols))
			for _, c := range cols {
				names = append(names, c.name)
			}
			joined := strings.Join(names, "、")
			if joined == "" {
				joined = "（还没有合集）"
			}
			return "没有名为「" + in.collection + "」的合集。现有：" + joined, nil
		}
	}
	names := map[string]string{}
	for _, c := range cols {
		names[c.id] = c.name
	}
	limit := defaultLimit
	if in.limit != nil {
		limit = *in.limit
	}
	limit = max(1, min(limit, maxLimit))

	match, ok := buildRecallMatchQuery(query)
	if !ok {
		// 编译不出可检索内容是「没有命中」，不是「没有搜索」
		return noHitText(query), nil
	}
	q := searchQuery{
		match: match, term: query, collectionID: collectionID, platform: jsTrim(in.platform),
		scoped: sc.Mode != "all", scopeIDs: sc.AllowedCollections, includeUncat: sc.AllowUncategorized,
		limit: int64(limit),
	}
	total, hits, err := s.search(ctx, q)
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return noHitText(query), nil
	}
	more := ""
	if total > int64(len(hits)) {
		more = fmt.Sprintf("，下面列出前 %d 条", len(hits))
	}
	lines := []string{fmt.Sprintf("找到 %d 条与「%s」相关的条目%s：", total, query, more), ""}
	for i, e := range hits {
		meta := []string{"id=" + e.id, "type=" + e.itemType}
		if e.platform != "" {
			meta = append(meta, "platform="+e.platform)
		}
		if e.collectionID != "" {
			name, ok := names[e.collectionID]
			if !ok {
				name = "?"
			}
			meta = append(meta, "collection="+name)
		}
		meta = append(meta, "updated="+formatDate(e.updatedAt))
		title := e.title
		if title == "" {
			title = "（无标题）"
		}
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, title), "   "+strings.Join(meta, "  "))
		if snippet := collapseSnippet(e.snippet); snippet != "" {
			lines = append(lines, "   "+snippet)
		}
		lines = append(lines, "")
	}
	lines = append(lines, "用 read_item 工具加上面某条的 id，可以读到该条目的完整记录（视频/音频会附完整口播文字稿）。")
	return strings.Join(lines, "\n"), nil
}

func noHitText(query string) string {
	return "没有找到与「" + query + "」相关的条目。可以换个说法，或者把关键词拆得更短一些。"
}

func (s *store) mcpReadItem(ctx context.Context, id string, includeFullText bool, sc scope) (text string, found bool, err error) {
	id = jsTrim(id)
	if id == "" {
		return "请给出条目 id。", false, nil
	}
	item, err := s.item(ctx, id)
	if err != nil {
		return "", false, err
	}
	if item == nil {
		return "找不到 id 为 " + id + " 的条目。它可能已被删除；用 search_knowledge 重新检索一次。", false, nil
	}
	if !sc.visible(item.collectionID) {
		return "条目 " + id + " 不在归知向 MCP 开放的范围内。可在归知的「设置 → MCP 接入」里调整可访问范围。", false, nil
	}
	h := aiHandoffItem{
		Title: item.title, Content: item.content, Transcript: item.transcript, Summary: item.summary,
		ItemType: item.itemType, SourceURI: item.sourceURI, Collection: item.collectionName, CreatedAtMs: item.createdAt,
		Tags: item.tags,
	}
	return buildAiHandoff(h, includeFullText).Text, true, nil
}
