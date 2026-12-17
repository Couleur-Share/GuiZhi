package main

import (
	"context"
	"encoding/json"
	"net/http"
)

type wikiNoteChange struct {
	noteID  int64
	ItemID  string `json:"itemId"`
	Title   string `json:"title"`
	StartMS int64  `json:"startMs"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Review  bool   `json:"review"`
	Local   bool   `json:"local"`
}

// 当前贡献对应最新编译结果。手动编辑页有待审建议时，正文仍引用旧分块，
// 需同时核对旧版本。只取实际参与发布的分块，不按编辑时间猜测。
func (l *Library) wikiNoteChanges(ctx context.Context, pageIDs ...string) (map[string][]wikiNoteChange, error) {
	// 只有全量提醒需要遍历所有页面。先限定引用页和来源，再解析对应的笔记分块。
	filter := ""
	var args []any
	if len(pageIDs) > 0 {
		ids, err := json.Marshal(pageIDs)
		if err != nil {
			return nil, err
		}
		filter = " WHERE id IN (SELECT value FROM json_each(?))"
		args = append(args, string(ids))
	}
	rows, err := l.db.Query(ctx, `WITH pages AS (
 SELECT id,normalized_title FROM wiki_pages`+filter+`
 ), blocks AS NOT MATERIALIZED (
 SELECT b.item_id,b.block_key,
 json_extract(json_extract(b.block_json,'$.text'),'$.人工补充') AS previous
 FROM wiki_compile_blocks b
 JOIN wiki_compile_items j ON j.job_id=b.job_id AND j.item_id=b.item_id
 WHERE b.job_id GLOB 'notes:*' AND j.published=1
 ), refs AS (
 SELECT p.id AS page_id,b.*,0 AS review FROM pages p
 JOIN wiki_contributions c ON c.page_title=p.normalized_title AND c.block_key GLOB 'notes:*'
 JOIN blocks b ON b.item_id=c.item_id AND b.block_key=c.block_key
 UNION
 SELECT p.id,b.*,1 FROM pages p JOIN wiki_page_suggestions a ON a.page_id=p.id
 JOIN wiki_pages w ON w.id=p.id JOIN wiki_page_sources s ON s.page_id=p.id
 JOIN blocks b ON b.item_id=s.item_id
 WHERE instr(w.body,'#frame-note='||b.block_key||'.')>0
 )
 SELECT r.page_id,n.id,i.id,i.title,n.start_ms,r.previous,c.body,r.review,s.mode
 -- 从命中的引用按主键查笔记和视频，避免 SQLite 从全部未删除条目开始扫描。
 FROM refs r CROSS JOIN server_frame_notes n ON n.id=cast(substr(r.block_key,7) AS INTEGER) AND n.item_id=r.item_id
 CROSS JOIN knowledge_items i ON i.id=n.item_id AND i.deleted_at IS NULL AND i.item_type='video'
 JOIN server_ai_sources s ON s.id=i.id
 LEFT JOIN server_frame_note_correction c ON c.note_id=n.id
 WHERE coalesce(r.previous,'')!=coalesce(c.body,'')
 ORDER BY r.review,i.title,n.start_ms,n.id`, args...)
	if err != nil {
		return nil, err
	}
	changes := map[string][]wikiNoteChange{}
	// 同篇笔记在正文和建议中都已过期时，以需要重编的建议为准。
	seen := map[string]map[int64]bool{}
	for _, r := range rows.Values {
		page, note := str(r[0]), asInt(r[1])
		before, after := str(r[5]), wikiNoteField(r[6], 1100)
		if before == after || seen[page][note] {
			continue
		}
		if seen[page] == nil {
			seen[page] = map[int64]bool{}
		}
		seen[page][note] = true
		changes[page] = append(changes[page], wikiNoteChange{
			noteID: note, ItemID: str(r[2]), Title: str(r[3]), StartMS: asInt(r[4]), Before: before, After: after,
			Review: asInt(r[7]) == 1, Local: str(r[8]) == "local",
		})
	}
	return changes, nil
}

// 纠错文本只供管理端核对，不进入通用 Wiki、设备或 MCP 返回值。
func (s *HTTPServer) handleWikiNoteChanges(w http.ResponseWriter, r *http.Request, _ principal) {
	w.Header().Set("Cache-Control", "private, no-store")
	changes, err := s.opts.Lib.wikiNoteChanges(r.Context())
	if err != nil {
		respondError(w, 500, "无法核对 Wiki 笔记来源，请重试")
		return
	}
	respondJSON(w, 200, changes)
}
