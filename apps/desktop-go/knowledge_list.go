package main

// 对应 packages/db/src/knowledge.ts 的 KnowledgeItemDB.list 与 knowledge:list 频道：
// 范围/集合/标签/平台/可访问范围/排除/全文检索（bm25）、置顶优先的排序、基于游标的翻页、摘要。
// 与 TS 的差别（有意为之）：不做 5 秒总数缓存——那是 TS 侧为减少重复 COUNT 加的优化，不影响结果。

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// ListQuery 对应 KnowledgeItemQuery。可选字段用指针，以区分「未传」与「空串」（指纹要区分 null 与 ""）。
type ListQuery struct {
	onlyIDs         []string
	textOnly        bool
	transcriptOnly  bool
	screenOnly      bool
	notesOnly       bool
	noteEvidence    bool // 仅按次启用的全库问答需要匹配笔记的上下文
	passageOffset   int
	excludeLocal    bool     // 仅服务端问答与 Remote MCP 设置，不能由 JSON 提交
	ExcludedItemIDs []string `json:"excludedItemIds"`
	Scope           *string  `json:"scope"`
	CollectionID    *string  `json:"collectionId"`
	TagID           *string  `json:"tagId"`
	Platform        *string  `json:"platform"`
	CollectionScope *struct {
		IDs                  []string `json:"ids"`
		IncludeUncategorized bool     `json:"includeUncategorized"`
	} `json:"collectionScope"`
	Search          string   `json:"search"`
	SearchMode      *string  `json:"searchMode"`
	IncludeArchived bool     `json:"includeArchived"`
	SortBy          *string  `json:"sortBy"`
	SortOrder       *string  `json:"sortOrder"`
	Limit           *float64 `json:"limit"`
	Cursor          *string  `json:"cursor"`
	Offset          float64  `json:"offset"`

	// 归知 2.0 整理视角：按信源来源筛选；仅看未归合集；「待消化剪藏」
	// （source_origin=capture、无批注、未归合集、未收藏、超过 StaleDays 天未更新，默认 30 天）。
	SourceOrigin      *string  `json:"sourceOrigin"`
	UncategorizedOnly bool     `json:"uncategorizedOnly"`
	StaleUnreviewed   bool     `json:"staleUnreviewed"`
	StaleDays         *float64 `json:"staleDays"`
	// SourceTier 按三级信源筛选：personal = T1（manual/agent 或带个人批注）、external = T3（其余外部剪藏）；空或 all 不限制。
	SourceTier *string `json:"sourceTier"`
}

// defaultStaleDays 是「待消化剪藏」默认的未更新天数。
const defaultStaleDays = 30

// knowledgeFtsBM25 是 knowledge_fts 的 bm25 权重（按列序映射，UNINDEXED 的 item_id 也占一位）：
// item_id=0, title=10, user_note=10, content=1, tags=5。
const knowledgeFtsBM25 = `bm25(knowledge_fts, 0.0, 10.0, 10.0, 1.0, 5.0)`

// staleDays 返回「待消化」的未更新天数；未传或非正数取默认 30 天。
func (q ListQuery) staleDays() float64 {
	if q.StaleDays != nil && *q.StaleDays > 0 {
		return *q.StaleDays
	}
	return defaultStaleDays
}

func deref(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

// jsonString 与 JSON.stringify 对字符串的输出一致（不转义 <>& 与 U+2028/2029）。
func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	out := strings.TrimSuffix(buf.String(), "\n")
	out = strings.ReplaceAll(out, `\u2028`, "\u2028")
	return strings.ReplaceAll(out, `\u2029`, "\u2029")
}

func jsonNullable(p *string) string {
	if p == nil {
		return "null"
	}
	return jsonString(*p)
}

// fingerprint 复刻 queryFingerprint 的 JSON.stringify（键序固定，undefined 省略）。
func (q ListQuery) fingerprint() string {
	var b strings.Builder
	b.WriteString("{")
	first := true
	add := func(k, v string) {
		if !first {
			b.WriteString(",")
		}
		first = false
		b.WriteString(jsonString(k) + ":" + v)
	}
	if q.Scope != nil {
		add("scope", jsonString(*q.Scope))
	}
	add("collectionId", jsonNullable(q.CollectionID))
	add("tagId", jsonNullable(q.TagID))
	add("platform", jsonNullable(q.Platform))
	if q.ExcludedItemIDs != nil {
		parts := make([]string, len(q.ExcludedItemIDs))
		for i, id := range q.ExcludedItemIDs {
			parts[i] = jsonString(id)
		}
		add("excludedItemIds", "["+strings.Join(parts, ",")+"]")
	}
	if q.CollectionScope == nil {
		add("collectionScope", "null")
	} else {
		ids := append([]string{}, q.CollectionScope.IDs...)
		sort.Strings(ids) // JS 默认按 UTF-16 码元排序；uuid 都是 ASCII，与字节序一致
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = jsonString(id)
		}
		add("collectionScope", fmt.Sprintf(`{"ids":[%s],"includeUncategorized":%t}`, strings.Join(parts, ","), q.CollectionScope.IncludeUncategorized))
	}
	add("search", jsonString(strings.TrimFunc(q.Search, jsSpace)))
	add("searchMode", jsonString(deref(q.SearchMode, "phrase")))
	add("includeArchived", fmt.Sprintf("%t", q.IncludeArchived))
	add("sortBy", jsonString(deref(q.SortBy, "updatedAt")))
	add("sortOrder", jsonString(deref(q.SortOrder, "desc")))
	// 2.0 的筛选键只在设置时才进指纹，旧调用方的游标保持有效。
	if so := deref(q.SourceOrigin, ""); so != "" {
		add("sourceOrigin", jsonString(so))
	}
	if q.UncategorizedOnly {
		add("uncategorizedOnly", "true")
	}
	if q.StaleUnreviewed {
		add("staleUnreviewed", strconv.FormatFloat(q.staleDays(), 'f', -1, 64))
	}
	if st := deref(q.SourceTier, ""); st != "" && st != "all" {
		add("sourceTier", jsonString(st))
	}
	b.WriteString("}")
	return b.String()
}

type listCursor struct {
	Fingerprint string   `json:"fingerprint"`
	Pinned      *int64   `json:"pinned,omitempty"`
	SortValue   any      `json:"sortValue,omitempty"`
	Rank        *float64 `json:"rank,omitempty"`
	UpdatedAt   int64    `json:"updatedAt"`
	ID          string   `json:"id"`
}

// encodeCursor 的键序与 TS 一致：搜索态 {fingerprint, rank, updatedAt, id}，其余 {fingerprint, pinned, sortValue, updatedAt, id}。
func encodeCursor(c listCursor, search bool) string {
	var b strings.Builder
	b.WriteString(`{"fingerprint":` + jsonString(c.Fingerprint))
	if search {
		rank, _ := json.Marshal(*c.Rank)
		b.WriteString(`,"rank":` + string(rank))
	} else {
		sv, _ := json.Marshal(c.SortValue)
		if s, ok := c.SortValue.(string); ok {
			sv = []byte(jsonString(s))
		}
		b.WriteString(fmt.Sprintf(`,"pinned":%d,"sortValue":%s`, *c.Pinned, sv))
	}
	b.WriteString(fmt.Sprintf(`,"updatedAt":%d,"id":%s}`, c.UpdatedAt, jsonString(c.ID)))
	return base64.RawURLEncoding.EncodeToString([]byte(b.String()))
}

var errBadCursor = errors.New("知识列表游标无效或已过期")

func decodeCursor(value, fingerprint string) (listCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return listCursor{}, errBadCursor
	}
	var c listCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Fingerprint != fingerprint || c.ID == "" {
		return listCursor{}, errBadCursor
	}
	return c, nil
}

var sortColumns = map[string]string{
	"updatedAt": "i.updated_at",
	"createdAt": "i.created_at",
	"title":     "i.title COLLATE NOCASE",
}

func placeholders(n int, sep string) string {
	return strings.TrimSuffix(strings.Repeat("?"+sep, n), sep)
}

func anySlice(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func (q ListQuery) filters() ([]string, []any, error) {
	var cond []string
	var params []any
	if q.onlyIDs != nil {
		if len(q.onlyIDs) == 0 {
			cond = append(cond, "0")
		} else {
			cond = append(cond, "i.id IN ("+placeholders(len(q.onlyIDs), ",")+")")
			params = append(params, anySlice(q.onlyIDs)...)
		}
	}
	if q.excludeLocal {
		cond = append(cond, "i.id IN (SELECT id FROM server_ai_sources WHERE mode!='local')")
	}

	switch deref(q.Scope, "all") {
	case "uncategorized":
		cond = append(cond, "i.deleted_at IS NULL", "i.collection_id IS NULL", "i.status != 'archived'")
	case "favorites":
		cond = append(cond, "i.deleted_at IS NULL", "i.is_favorite = 1")
	case "archived":
		cond = append(cond, "i.deleted_at IS NULL", "i.status = 'archived'")
	case "trash":
		cond = append(cond, "i.deleted_at IS NOT NULL")
	default:
		cond = append(cond, "i.deleted_at IS NULL")
		if !q.IncludeArchived {
			cond = append(cond, "i.status != 'archived'")
		}
	}
	if len(q.ExcludedItemIDs) > 0 {
		cond = append(cond, "i.id NOT IN ("+placeholders(len(q.ExcludedItemIDs), ",")+")")
		params = append(params, anySlice(q.ExcludedItemIDs)...)
	}
	if deref(q.CollectionID, "") != "" {
		cond = append(cond, "i.collection_id = ?")
		params = append(params, *q.CollectionID)
	}
	if q.CollectionScope != nil {
		var branches []string
		if len(q.CollectionScope.IDs) > 0 {
			branches = append(branches, "i.collection_id IN ("+placeholders(len(q.CollectionScope.IDs), ", ")+")")
			params = append(params, anySlice(q.CollectionScope.IDs)...)
		}
		if q.CollectionScope.IncludeUncategorized {
			branches = append(branches, "i.collection_id IS NULL")
		}
		if len(branches) > 0 {
			cond = append(cond, "("+strings.Join(branches, " OR ")+")")
		} else {
			cond = append(cond, "0") // 一个都没选就是「一条都不给看」
		}
	}
	if deref(q.TagID, "") != "" {
		cond = append(cond, "EXISTS (SELECT 1 FROM knowledge_item_tags kit WHERE kit.item_id = i.id AND kit.tag_id = ?)")
		params = append(params, *q.TagID)
	}
	platform := deref(q.Platform, "")
	if platform != "" {
		cond = append(cond, "EXISTS (SELECT 1 FROM source_records sr WHERE sr.item_id = i.id AND sr.platform = ?)")
		params = append(params, platform)
	}

	if so := deref(q.SourceOrigin, ""); so != "" {
		if so != sourceOriginManual && so != sourceOriginAgent && so != sourceOriginCapture {
			return nil, nil, fmt.Errorf("sourceOrigin 无效：%q（可选 manual / agent / capture）", so)
		}
		cond = append(cond, "i.source_origin = ?")
		params = append(params, so)
	}
	switch st := deref(q.SourceTier, ""); st {
	case "", "all":
	case "personal":
		cond = append(cond, "(i.source_origin IN ('manual', 'agent') OR i.user_note != '')")
	case "external":
		cond = append(cond, "(i.source_origin NOT IN ('manual', 'agent') AND i.user_note = '')")
	default:
		return nil, nil, fmt.Errorf("sourceTier 无效：%q（可选 personal / external / all）", st)
	}
	if q.UncategorizedOnly {
		cond = append(cond, "i.collection_id IS NULL")
	}
	if q.StaleUnreviewed {
		cutoff := nowMs() - int64(q.staleDays()*24*60*60*1000)
		cond = append(cond, "i.source_origin = 'capture'", "i.user_note = ''", "i.collection_id IS NULL", "i.is_favorite = 0", "i.updated_at < ?")
		params = append(params, cutoff)
	}

	return cond, params, nil
}

func (l *Library) knowledgeList(ctx context.Context, q ListQuery) (any, error) {
	cond, params, err := q.filters()
	if err != nil {
		return nil, err
	}
	platform := deref(q.Platform, "")
	searchTerm := strings.TrimFunc(q.Search, jsSpace)
	var match string
	var hasMatch bool
	if searchTerm != "" || q.transcriptOnly {
		mode := FtsMatchMode(deref(q.SearchMode, "phrase"))
		if mode != FtsRecall {
			mode = FtsPhrase
		}
		match, hasMatch = BuildFtsMatchQuery(searchTerm, mode)
		if !hasMatch {
			// 编译不出可检索内容是「没有命中」，不是「没有搜索」
			return map[string]any{"entries": []map[string]any{}, "total": 0, "nextCursor": nil}, nil
		}
	}

	sortBy := deref(q.SortBy, "updatedAt")
	sortColumn, ok := sortColumns[sortBy]
	if !ok {
		sortColumn = sortColumns["updatedAt"]
	}
	direction := "DESC"
	comparator := "<"
	if deref(q.SortOrder, "desc") == "asc" {
		direction, comparator = "ASC", ">"
	}
	join := ""
	order := fmt.Sprintf("ORDER BY i.is_pinned DESC, %s %s, i.id %s", sortColumn, direction, direction)
	if hasMatch {
		join = `JOIN (
        SELECT item_id, ` + knowledgeFtsBM25 + ` AS fts_rank
        FROM knowledge_fts
        WHERE knowledge_fts MATCH ?
      ) f ON f.item_id = i.id`
		if q.notesOnly {
			join = `JOIN (SELECT item_id,min(rank) AS fts_rank,count(*) AS frames FROM server_frame_note_fts
				WHERE server_frame_note_fts MATCH ? GROUP BY item_id) f ON f.item_id=i.id`
			cond = append(cond, "i.item_type='video'")
		} else if q.screenOnly {
			join = `JOIN (SELECT item_id,min(rank) AS fts_rank,count(*) AS frames FROM server_frame_fts
				WHERE server_frame_fts MATCH ? GROUP BY item_id) f ON f.item_id=i.id`
		} else if q.transcriptOnly {
			join = `JOIN (SELECT item_id, bm25(server_transcript_fts) AS fts_rank,
				highlight(server_transcript_fts,1,char(1),char(2)) AS marked
				FROM server_transcript_fts WHERE server_transcript_fts MATCH ?) f ON f.item_id=i.id`
		}
		order = "ORDER BY f.fts_rank ASC, i.updated_at DESC, i.id DESC"
		params = append([]any{match}, params...)
	}
	where := "WHERE " + strings.Join(cond, " AND ")

	limit := 200.0
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit > 500 {
		limit = 500
	}
	if limit < 1 {
		limit = 1
	}
	offset := 0.0
	if q.Cursor == nil || *q.Cursor == "" {
		offset = q.Offset
		if offset < 0 {
			offset = 0
		}
	}
	fp := q.fingerprint()
	if q.notesOnly {
		fp = "frame-note:" + fp
	} else if q.screenOnly {
		fp = "screen:" + fp
	} else if q.transcriptOnly {
		fp = "transcript:" + fp
	}

	totalRows, err := l.rdb().Query(ctx, "SELECT COUNT(*) AS count FROM knowledge_items i "+join+" "+where, params...)
	if err != nil {
		return nil, err
	}
	total := asInt(totalRows.Values[0][0])

	projection := `(SELECT s.platform FROM source_records s
          WHERE s.item_id = i.id
          ORDER BY s.captured_at DESC LIMIT 1)`
	var projectionParams []any
	if platform != "" {
		projection = `(SELECT s.platform FROM source_records s
          WHERE s.item_id = i.id AND s.platform = ?
          ORDER BY s.captured_at DESC LIMIT 1)`
		projectionParams = []any{platform}
	}

	pageWhere := where
	pageParams := append([]any{}, params...)
	if q.Cursor != nil && *q.Cursor != "" {
		cur, err := decodeCursor(*q.Cursor, fp)
		if err != nil {
			return nil, err
		}
		if hasMatch {
			if cur.Rank == nil {
				return nil, errors.New("知识列表搜索游标无效")
			}
			pageWhere += ` AND (
          f.fts_rank > ? OR (f.fts_rank = ? AND (
            i.updated_at < ? OR (i.updated_at = ? AND i.id < ?)
          ))
        )`
			pageParams = append(pageParams, *cur.Rank, *cur.Rank, cur.UpdatedAt, cur.UpdatedAt, cur.ID)
		} else {
			if cur.Pinned == nil || cur.SortValue == nil {
				return nil, errors.New("知识列表排序游标无效")
			}
			pageWhere += fmt.Sprintf(` AND (
          i.is_pinned < ? OR (i.is_pinned = ? AND (
            %s %s ? OR (%s = ? AND i.id %s ?)
          ))
        )`, sortColumn, comparator, sortColumn, comparator)
			pageParams = append(pageParams, *cur.Pinned, *cur.Pinned, cur.SortValue, cur.SortValue, cur.ID)
		}
	}

	sourceLen := snippetSourceLength
	rankCol := "NULL"
	if hasMatch {
		sourceLen = searchSourceLength
		rankCol = "f.fts_rank"
	}
	source := fmt.Sprintf("substr(i.content, 1, %d)", sourceLen)
	extra := ""
	if q.screenOnly || q.notesOnly {
		source, extra = "NULL", ", f.frames"
		if q.noteEvidence {
			source = "i.content"
		}
	} else if q.transcriptOnly {
		source = "i.transcript"
		extra = ", f.marked, (SELECT cues FROM server_transcript_timeline WHERE item_id=i.id)"
	}
	sql := fmt.Sprintf(`SELECT i.id, i.title, i.item_type, i.status, i.collection_id,
              i.is_favorite, i.is_pinned, i.deleted_at, i.created_at, i.updated_at, i.review_status, i.review_reasons,
              %s AS content,
              %s AS platform,
              %s AS fts_rank,
              %s AS sort_value,
              i.user_note, i.source_origin%s
       FROM knowledge_items i %s %s %s LIMIT ? OFFSET ?`, source, projection, rankCol, sortColumn, extra, join, pageWhere, order)
	args := append(append(append([]any{}, projectionParams...), pageParams...), int64(limit)+1, int64(offset))
	rows, err := l.rdb().Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}

	values := rows.Values
	hasMore := len(values) > int(limit)
	if hasMore {
		values = values[:len(values)-1]
	}
	ids := make([]string, len(values))
	for i, r := range values {
		ids[i], _ = r[0].(string)
	}
	tagsByItem, err := l.loadTagsOn(ctx, l.rdb(), ids) // 列表本身是只读连接上的慢读，标签随它走同一条连接
	if err != nil {
		return nil, err
	}

	entries := make([]map[string]any, 0, len(values))
	for _, r := range values {
		id, _ := r[0].(string)
		content, _ := r[12].(string)
		var snippet string
		var passages []map[string]any
		var passageCount int
		if q.screenOnly || q.notesOnly {
			passageCount = int(asInt(r[18]))
			if q.notesOnly {
				var ref string
				if q.noteEvidence {
					var ok bool
					if ref, ok = extractLocalVideoRef(content); !ok {
						continue
					}
				}
				passages, err = l.frameNotePassages(ctx, id, match, q.passageOffset, ref)
			} else {
				passages, err = l.screenPassages(ctx, id, match, q.passageOffset)
			}
			if err != nil {
				return nil, err
			}
			if len(passages) == 0 {
				continue
			}
		} else if q.transcriptOnly {
			timeline, err := readTranscriptTimeline(str(r[19]))
			if err != nil {
				return nil, err
			}
			passages, passageCount = transcriptPassages(content, str(r[18]), timeline, q.passageOffset)
		} else if hasMatch {
			snippet = makeSearchSnippet(content, searchTerm)
		} else {
			snippet = makeSnippet(content)
		}
		reviewStatus := r[10]
		if reviewStatus == nil {
			reviewStatus = "clear"
		}
		tags := tagsByItem[id]
		if tags == nil {
			tags = []map[string]any{}
		}
		entries = append(entries, map[string]any{
			"id": id, "title": r[1], "snippet": snippet,
			"reviewStatus": reviewStatus, "reviewReasons": parseReviewReasons(r[11]),
			"itemType": r[2], "status": r[3], "collectionId": r[4],
			"isFavorite": asInt(r[5]) == 1, "isPinned": asInt(r[6]) == 1,
			"platform": r[13], "deletedAt": r[7], "createdAt": r[8], "updatedAt": r[9],
			"userNote": r[16], "sourceOrigin": r[17],
			"tags": tags,
		})
		if q.transcriptOnly {
			entry := entries[len(entries)-1]
			entry["matchKind"] = "transcript"
			if q.notesOnly {
				entry["matchKind"] = "frameNote"
			} else if q.screenOnly {
				entry["matchKind"] = "screen"
			}
			entry["passageCount"], entry["passages"] = passageCount, passages
			if len(passages) > 0 {
				// 旧客户端仍可从条目顶层读取本页首个命中。
				for key, value := range passages[0] {
					entry[key] = value
				}
			}
		}
	}

	var nextCursor any
	if hasMore && len(values) > 0 {
		last := values[len(values)-1]
		id, _ := last[0].(string)
		c := listCursor{Fingerprint: fp, UpdatedAt: asInt(last[9]), ID: id}
		if hasMatch {
			rank, _ := last[14].(float64)
			c.Rank = &rank
		} else {
			pinned := asInt(last[6])
			c.Pinned = &pinned
			c.SortValue = last[15]
		}
		nextCursor = encodeCursor(c, hasMatch)
	}
	return map[string]any{"entries": entries, "total": total, "nextCursor": nextCursor}, nil
}

func parseReviewReasons(v any) []string {
	raw, _ := v.(string)
	if raw == "" {
		return []string{}
	}
	var arr []any
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return []string{}
	}
	out := []string{}
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// loadTagsFor 在主连接上取标签：写入路径与 knowledge:get 等轻量调用用它。
// 不能放到只读连接上——它会排在列表、计数等慢读后面，让轻量调用跟着变慢。
func (l *Library) loadTagsFor(ctx context.Context, ids []string) (map[string][]map[string]any, error) {
	return l.loadTagsOn(ctx, l.db, ids)
}

// loadTagsOn 在指定连接上取标签；列表这类本身就走只读连接的慢读，随自己的连接取标签。
func (l *Library) loadTagsOn(ctx context.Context, conn *sqlite.DB, ids []string) (map[string][]map[string]any, error) {
	result := map[string][]map[string]any{}
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := conn.Query(ctx, `SELECT kit.item_id AS item_id, t.id, t.name, t.color_key, t.created_at, t.updated_at
       FROM knowledge_item_tags kit
       JOIN tags t ON t.id = kit.tag_id
       WHERE kit.item_id IN (`+placeholders(len(ids), ", ")+`)
       ORDER BY t.name`, anySlice(ids)...)
	if err != nil {
		return nil, err
	}
	for _, r := range rows.Values {
		itemID, _ := r[0].(string)
		result[itemID] = append(result[itemID], map[string]any{
			"id": r[1], "name": r[2], "colorKey": r[3], "createdAt": r[4], "updatedAt": r[5],
		})
	}
	return result, nil
}

func (l *Library) registerList(b *Bridge) {
	b.handlers["knowledge:list"] = func(ctx context.Context, args []json.RawMessage) (any, error) {
		var q ListQuery
		if len(args) > 0 {
			if err := json.Unmarshal(args[0], &q); err != nil {
				return nil, err
			}
		}
		if g, ok := ctx.Value(aiGuardKey{}).(aiGuard); ok {
			q.excludeLocal = g.guarded
		}
		return l.knowledgeList(ctx, q)
	}
}
