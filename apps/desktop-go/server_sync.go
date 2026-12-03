package main

// 增量同步接口（归知 2.0 / M1-A，服务 M2 鸿蒙离线缓存）：GET /api/sync/changes
//   参数  since=<毫秒>（含，默认 0）  after=<上一页最后一条的 id>（可选）  limit=<1..500，默认 200>  type=items|wiki（默认 items）
//   返回  type=items：items[]（含 userNote / sourceOrigin / tagIds / 软删 deletedAt）；首页（after 为空）另带
//         collections[]、tags[]、tombstones[]（物理删除墓碑，供客户端清缓存）
//         type=wiki：wikiPages[]
//   分页  按 (updated_at, id) 升序；hasMore=true 时用 nextSince + nextAfter 取下一页。游标对「同毫秒多行」精确，
//         对「读取之后才提交的同毫秒写入」采用「since 含等号 + 客户端按 id 幂等 upsert」的口径，不会漏数据。
// Incremental sync feed for offline clients: paged by (updated_at, id), inclusive cursor, tombstones for hard deletes.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	syncDefaultLimit = 200
	syncMaxLimit     = 500
	syncCatalogCap   = 5000
)

type syncCursor struct {
	since int64
	after string
	limit int
}

func parseSyncCursor(r *http.Request) (syncCursor, string) {
	q := r.URL.Query()
	c := syncCursor{limit: syncDefaultLimit}
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return c, "since 必须是非负毫秒时间戳"
		}
		c.since = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > syncMaxLimit {
			return c, "limit 必须在 1 到 " + strconv.Itoa(syncMaxLimit) + " 之间"
		}
		c.limit = n
	}
	c.after = q.Get("after")
	if len(c.after) > 64 {
		return c, "after 不合法"
	}
	return c, ""
}

// where 生成 (updated_at, id) 游标条件；col 是时间列。
func (c syncCursor) where(tsCol, idCol string) (string, []any) {
	if c.after == "" {
		return tsCol + " >= ?", []any{c.since}
	}
	return "(" + tsCol + " > ? OR (" + tsCol + " = ? AND " + idCol + " > ?))", []any{c.since, c.since, c.after}
}

func (s *HTTPServer) handleSyncChanges(w http.ResponseWriter, r *http.Request, _ principal) {
	cur, bad := parseSyncCursor(r)
	if bad != "" {
		respondError(w, http.StatusBadRequest, bad)
		return
	}
	kind := r.URL.Query().Get("type")
	if kind == "" {
		kind = "items"
	}
	if kind != "items" && kind != "wiki" {
		respondError(w, http.StatusBadRequest, "type 只能是 items 或 wiki")
		return
	}
	var out map[string]any
	var err error
	if kind == "wiki" {
		out, err = s.syncWiki(r, cur)
	} else {
		out, err = s.syncItems(r, cur)
	}
	if err != nil {
		respondError(w, http.StatusInternalServerError, "读取变更失败："+err.Error())
		return
	}
	out["ok"], out["type"], out["since"], out["serverTime"] = true, kind, cur.since, time.Now().UnixMilli()
	respondJSON(w, http.StatusOK, out)
}

func syncPage(rows [][]any, limit int, tsIdx, idIdx int, since int64, after string) (page [][]any, hasMore bool, nextSince int64, nextAfter string) {
	nextSince, nextAfter = since, after
	if len(rows) > limit {
		rows, hasMore = rows[:limit], true
	}
	if n := len(rows); n > 0 {
		nextSince, nextAfter = asInt(rows[n-1][tsIdx]), str(rows[n-1][idIdx])
	}
	return rows, hasMore, nextSince, nextAfter
}

func (s *HTTPServer) syncItems(r *http.Request, c syncCursor) (map[string]any, error) {
	ctx, lib := r.Context(), s.opts.Lib
	cond, args := c.where("i.updated_at", "i.id")
	args = append(args, c.limit+1)
	rows, err := lib.rdb().Query(ctx, `SELECT i.id, i.title, i.content, i.summary, i.transcript, i.item_type, i.status, i.collection_id,
	  i.is_favorite, i.is_pinned, i.review_status, i.user_note, i.source_origin, i.deleted_at, i.created_at, i.updated_at,
	  (SELECT s.source_uri FROM source_records s WHERE s.item_id = i.id ORDER BY s.captured_at DESC LIMIT 1),
	  (SELECT s.platform FROM source_records s WHERE s.item_id = i.id ORDER BY s.captured_at DESC LIMIT 1)
	  FROM knowledge_items i WHERE `+cond+` ORDER BY i.updated_at, i.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	page, hasMore, nextSince, nextAfter := syncPage(rows.Values, c.limit, 15, 0, c.since, c.after)
	tagIDs, err := s.syncItemTags(r, page)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(page))
	for _, v := range page {
		id := str(v[0])
		ids := tagIDs[id]
		if ids == nil {
			ids = []string{}
		}
		items = append(items, map[string]any{
			"id": id, "title": v[1], "content": v[2], "summary": v[3], "transcript": v[4], "itemType": v[5], "status": v[6],
			"collectionId": v[7], "isFavorite": asInt(v[8]) == 1, "isPinned": asInt(v[9]) == 1, "reviewStatus": v[10],
			"userNote": v[11], "sourceOrigin": v[12], "deletedAt": v[13], "createdAt": v[14], "updatedAt": v[15],
			"sourceUri": v[16], "platform": v[17], "tagIds": ids,
		})
	}
	out := map[string]any{"items": items, "hasMore": hasMore, "nextSince": nextSince, "nextAfter": nextAfter}
	if c.after == "" { // 首页附带目录类实体与墓碑
		if err := s.syncCatalog(r, c, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// syncItemTags 批量取一页条目的标签 ID。
func (s *HTTPServer) syncItemTags(r *http.Request, page [][]any) (map[string][]string, error) {
	out := map[string][]string{}
	if len(page) == 0 {
		return out, nil
	}
	marks, args := make([]string, len(page)), make([]any, len(page))
	for i, v := range page {
		marks[i], args[i] = "?", v[0]
	}
	rows, err := s.opts.Lib.rdb().Query(r.Context(),
		"SELECT item_id, tag_id FROM knowledge_item_tags WHERE item_id IN ("+strings.Join(marks, ",")+") ORDER BY tag_id", args...)
	if err != nil {
		return nil, err
	}
	for _, v := range rows.Values {
		out[str(v[0])] = append(out[str(v[0])], str(v[1]))
	}
	return out, nil
}

func (s *HTTPServer) syncCatalog(r *http.Request, c syncCursor, out map[string]any) error {
	ctx, lib := r.Context(), s.opts.Lib
	cols, err := lib.rdb().Query(ctx, "SELECT id, name, icon, sort_order, created_at, updated_at FROM collections WHERE updated_at >= ? ORDER BY updated_at, id LIMIT ?", c.since, syncCatalogCap)
	if err != nil {
		return err
	}
	collections := make([]map[string]any, 0, len(cols.Values))
	for _, v := range cols.Values {
		collections = append(collections, map[string]any{"id": v[0], "name": v[1], "icon": v[2], "sortOrder": v[3], "createdAt": v[4], "updatedAt": v[5]})
	}
	tg, err := lib.rdb().Query(ctx, "SELECT id, name, color_key, created_at, updated_at FROM tags WHERE updated_at >= ? ORDER BY updated_at, id LIMIT ?", c.since, syncCatalogCap)
	if err != nil {
		return err
	}
	tags := make([]map[string]any, 0, len(tg.Values))
	for _, v := range tg.Values {
		tags = append(tags, map[string]any{"id": v[0], "name": v[1], "colorKey": v[2], "createdAt": v[3], "updatedAt": v[4]})
	}
	tb, err := lib.rdb().Query(ctx, "SELECT entity_type, entity_id, deleted_at FROM sync_tombstones WHERE deleted_at >= ? ORDER BY deleted_at, entity_type, entity_id LIMIT ?", c.since, syncCatalogCap)
	if err != nil {
		return err
	}
	tombs := make([]map[string]any, 0, len(tb.Values))
	for _, v := range tb.Values {
		tombs = append(tombs, map[string]any{"entityType": v[0], "entityId": v[1], "deletedAt": v[2]})
	}
	out["collections"], out["tags"], out["tombstones"] = collections, tags, tombs
	out["catalogTruncated"] = len(collections) >= syncCatalogCap || len(tags) >= syncCatalogCap || len(tombs) >= syncCatalogCap
	return nil
}

func (s *HTTPServer) syncWiki(r *http.Request, c syncCursor) (map[string]any, error) {
	cond, args := c.where("w.updated_at", "w.id")
	args = append(args, c.limit+1)
	rows, err := s.opts.Lib.rdb().Query(r.Context(), `SELECT w.id, w.title, w.kind, w.summary, w.body, w.aliases_json, w.generated_at,
	  w.manual_edited_at, w.created_at, w.updated_at FROM wiki_pages w WHERE `+cond+` ORDER BY w.updated_at, w.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	page, hasMore, nextSince, nextAfter := syncPage(rows.Values, c.limit, 9, 0, c.since, c.after)
	sources, err := s.syncWikiSources(r, page)
	if err != nil {
		return nil, err
	}
	pages := make([]map[string]any, 0, len(page))
	for _, v := range page {
		ids := sources[str(v[0])]
		if ids == nil {
			ids = []string{} // 序列化为 [] 而非 null
		}
		pages = append(pages, map[string]any{"id": v[0], "title": v[1], "kind": v[2], "summary": v[3], "body": v[4], "aliasesJson": v[5],
			"generatedAt": v[6], "manualEditedAt": v[7], "createdAt": v[8], "updatedAt": v[9], "sourceItemIds": ids})
	}
	return map[string]any{"wikiPages": pages, "hasMore": hasMore, "nextSince": nextSince, "nextAfter": nextAfter}, nil
}

// syncWikiSources 批量取一页词条的来源条目 ID（wiki_page_sources），供客户端按来源合集筛选与回溯原条目。
func (s *HTTPServer) syncWikiSources(r *http.Request, page [][]any) (map[string][]string, error) {
	out := map[string][]string{}
	if len(page) == 0 {
		return out, nil
	}
	marks, args := make([]string, len(page)), make([]any, len(page))
	for i, v := range page {
		marks[i], args[i] = "?", v[0]
	}
	rows, err := s.opts.Lib.rdb().Query(r.Context(),
		"SELECT page_id, item_id FROM wiki_page_sources WHERE page_id IN ("+strings.Join(marks, ",")+") ORDER BY created_at DESC, item_id ASC", args...)
	if err != nil {
		return nil, err
	}
	for _, v := range rows.Values {
		out[str(v[0])] = append(out[str(v[0])], str(v[1]))
	}
	return out, nil
}
