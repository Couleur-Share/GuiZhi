package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"guizhi-mygo-shell/aiflow"
)

func wikiSkipWarning(notes bool) string {
	if notes {
		return "已跳过可能过时的 Wiki 页面，本次优先检索关联笔记的最新补充。"
	}
	return "本次未启用视频问答笔记，已跳过含笔记或可能过时的 Wiki 页面。"
}

// 笔记和正文可能合并生成同一页的标题、摘要和正文，不能只删掉时间链接。
// 手动编辑、回滚或切回自动编译后，旧正文仍可能保留笔记。切回自动时手动标记被清空，但会保存修订。
func (l *Library) askWikiVersions(ctx context.Context, ids []string) (map[string]askVersion, error) {
	changes, err := l.wikiNoteChanges(ctx, ids...)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := l.rdb().Query(ctx, `SELECT p.id,p.updated_at,
 CASE WHEN EXISTS (SELECT 1 FROM wiki_contributions c WHERE c.page_title=p.normalized_title AND c.block_key GLOB 'notes:*') THEN 1
      WHEN p.manual_edited_at IS NOT NULL OR EXISTS (SELECT 1 FROM wiki_page_suggestions a WHERE a.page_id=p.id)
        OR EXISTS (SELECT 1 FROM wiki_page_revisions r WHERE r.page_id=p.id AND r.created_at>=p.generated_at)
      THEN instr(p.body,'#frame-note=notes:')>0 ELSE 0 END
 FROM wiki_pages p
 WHERE p.id IN (SELECT value FROM json_each(?))
   AND p.id NOT IN (SELECT page_id FROM server_ai_retired_wiki)
   AND (COALESCE((SELECT guarded FROM server_ai_state WHERE id=1),0)=0 OR EXISTS (SELECT 1 FROM wiki_page_sources WHERE page_id=p.id))
   AND NOT EXISTS (
     SELECT 1 FROM wiki_page_sources s
     JOIN server_ai_sources a ON a.id=s.item_id
     WHERE s.page_id=p.id AND a.mode='local'
   )
   AND NOT EXISTS (SELECT 1 FROM wiki_page_suggestions sg WHERE sg.page_id=p.id)
   AND NOT EXISTS (
     SELECT 1 FROM wiki_page_sources s
     LEFT JOIN knowledge_items i ON i.id=s.item_id
     WHERE s.page_id=p.id AND (i.id IS NULL OR i.deleted_at IS NOT NULL OR (i.updated_at>p.updated_at AND i.updated_at>s.created_at))
   )`, string(raw))
	if err != nil {
		return nil, err
	}
	pages := make(map[string]askVersion, len(rows.Values))
	for _, row := range rows.Values {
		if id := str(row[0]); len(changes[id]) == 0 {
			pages[id] = askVersion{version: strconv.FormatInt(asInt(row[1]), 10), fromNotes: asInt(row[2]) != 0}
		}
	}
	return pages, nil
}

// 目录只用于解析出链。搜索摘要和阅读正文会进入模型上下文，需标记整轮。
func (s *serverQAStore) allowWiki(v askVersion, catalog bool) bool {
	if v.version == "" || v.fromNotes && !s.includeFrameNotes {
		if !catalog {
			s.skipped = true
		}
		return false
	}
	if !catalog && v.fromNotes {
		s.noteMatched = true
	}
	return true
}

// Web 与 /api/ask 共用问答专用的 Wiki 读取规则。普通浏览和手动审阅仍保留旧页。
func (s *HTTPServer) handleAskWiki(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Action            string `json:"action"`
		Query             string `json:"query"`
		ID                string `json:"id"`
		IncludeFrameNotes bool   `json:"includeFrameNotes"`
	}
	if !readJSONBody(w, r, 16384, &req) {
		return
	}
	ctx, err := s.opts.Lib.aiContext(r.Context(), "", true)
	if err != nil {
		respondError(w, 500, "无法核实资料授权")
		return
	}
	store := serverQAStore{b: s.opts.Bridge, lib: s.opts.Lib, includeFrameNotes: req.IncludeFrameNotes}
	var data any
	switch req.Action {
	case "catalog":
		data, err = store.WikiCatalog(ctx)
	case "search":
		data, err = store.WikiSearch(ctx, req.Query, 4)
	case "read":
		data, err = store.WikiPage(ctx, req.ID)
	default:
		respondError(w, 400, "未知的 Wiki 问答操作")
		return
	}
	if err != nil {
		respondError(w, 500, "无法核对 Wiki 来源，请重试")
		return
	}
	result := map[string]any{"data": data}
	if store.noteMatched {
		result["noteScoped"] = true
	}
	if store.skipped {
		result["warning"] = wikiSkipWarning(req.IncludeFrameNotes)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, result)
}

// 只在本轮已允许笔记时沿命中的过期页面找到具体纠错。按原笔记 ID 校验附件，
// 不发送过期摘要、旧补充、原回答或同视频其他未命中的笔记。
func (l *Library) correctedWikiClips(ctx context.Context, query, itemID string) ([]askPassage, error) {
	match, ok := BuildFtsMatchQuery(query, FtsRecall)
	if !ok {
		return nil, nil
	}
	g, err := l.aiState(ctx)
	if err != nil || g.guarded {
		return nil, err
	}
	pages, err := l.rdb().Query(ctx, wikiSearchSQL, match, 4)
	if err != nil || len(pages.Values) == 0 {
		return nil, err
	}
	pageIDs := make([]string, len(pages.Values))
	for i, page := range pages.Values {
		pageIDs[i] = str(page[0])
	}
	changes, err := l.wikiNoteChanges(ctx, pageIDs...)
	if err != nil {
		return nil, err
	}
	var ids []any
	seen := map[int64]bool{}
	for _, page := range pages.Values {
		for _, c := range changes[str(page[0])] {
			if c.Local || c.After == "" || seen[c.noteID] || itemID != "" && itemID != c.ItemID {
				continue
			}
			seen[c.noteID] = true
			ids = append(ids, c.noteID)
			if len(ids) == transcriptPassageSize {
				break
			}
		}
		if len(ids) == transcriptPassageSize {
			break
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := l.rdb().Query(ctx, `SELECT n.id,n.item_id,i.title,i.updated_at,i.content,n.video_ref,n.start_ms,coalesce(n.second_ms,n.start_ms),n.question,c.body
 FROM server_frame_notes n JOIN server_frame_note_correction c ON c.note_id=n.id
 JOIN knowledge_items i ON i.id=n.item_id JOIN server_ai_sources s ON s.id=i.id
 WHERE s.mode!='local' AND n.id IN (`+wikiPlaceholders(len(ids))+`) ORDER BY n.start_ms,n.id`, ids...)
	if err != nil {
		return nil, err
	}
	var out []askPassage
	byItem := map[string]int{}
	for _, r := range rows.Values {
		ref, ok := extractLocalVideoRef(str(r[4]))
		if !ok || ref != str(r[5]) {
			continue
		}
		clip := aiflow.QAClip{
			Snippet:  "最新人工补充：" + wikiNoteField(r[9], 1100) + "\n问题：" + wikiNoteField(r[8], 90),
			Position: aiflow.TranscriptPosition{NoteID: asInt(r[0]), NoteVersion: materialHash(str(r[9])), UpdatedAt: asInt(r[3]), StartMS: asInt(r[6]), EndMS: asInt(r[7])},
		}
		id := str(r[1])
		if idx, exists := byItem[id]; exists {
			out[idx].More = append(out[idx].More, clip)
		} else {
			byItem[id] = len(out)
			out = append(out, askPassage{ID: id, Title: str(r[2]), query: query, QAClip: clip, Warning: wikiSkipWarning(true)})
		}
	}
	return out, nil
}
