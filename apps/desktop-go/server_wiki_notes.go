package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

// 独立任务和分块命名空间。普通全文编译既不读取笔记，也不替换已发布的笔记贡献。
const wikiNotesPrefix = "notes:"

func wikiNoteField(raw any, limit int) string {
	return aiflow.TruncateText(aiflow.EvidenceText(redactError(str(raw))), limit)
}

func (l *Library) loadWikiNotes(ctx context.Context, m *wikiMaterial) error {
	m.Notes = []wikiBlock{}
	ref, ok := extractLocalVideoRef(m.Content)
	if !ok || !l.headlessServer || m.Deleted {
		return nil
	}
	rows, err := l.db.Query(ctx, `SELECT n.id,n.start_ms,coalesce(n.second_ms,n.start_ms),n.question,n.answer,c.body
 FROM server_frame_notes n JOIN server_ai_sources s ON s.id=n.item_id
 LEFT JOIN server_frame_note_correction c ON c.note_id=n.id
 WHERE n.item_id=? AND n.video_ref=? AND s.mode!='local' ORDER BY n.start_ms,n.id`, m.ID, ref)
	if err != nil {
		return err
	}
	for _, r := range rows.Values {
		// 只提供三段文字，使用结构化字段隔离资料中的指令。帧时间由归知另行绑定。
		data := map[string]string{"问题": wikiNoteField(r[3], 400), "原 AI 回答": wikiNoteField(r[4], 1400)}
		if r[5] != nil {
			data["人工补充"] = wikiNoteField(r[5], 1100)
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		text := string(raw)
		hash := materialHash(jsonStr("frame-note-v1", m.Title, text))
		key := fmt.Sprintf("notes:%d:%d:%d:%s", r[0], r[1], r[2], hash)
		m.Notes = append(m.Notes, wikiBlock{Key: key, Hash: hash, Field: "content", Section: "视频问答笔记", End: utf16Len(text), Text: text})
	}
	return nil
}

func wikiNoteTimes(key string) []int64 {
	var id, first, last int64
	if _, err := fmt.Sscanf(key, "notes:%d:%d:%d:", &id, &first, &last); err != nil {
		return nil
	}
	if first == last {
		return []int64{first}
	}
	return []int64{first, last}
}

func wikiNoteFooter(key string) string {
	if !strings.HasPrefix(key, wikiNotesPrefix) {
		return ""
	}
	var links []string
	for _, ms := range wikiNoteTimes(key) {
		links = append(links, fmt.Sprintf("[%s.%03d](#frame-note=%s.%d)", formatVideoDuration(int(ms/1000)), ms%1000, key, ms))
	}
	return " · 问答笔记 " + strings.Join(links, " → ")
}

// 仅为本页实际发布的笔记贡献生成跳转目标。模型正文不能指定条目或任意播放位置。
func (l *Library) wikiNoteTargets(ctx context.Context, title string) (map[string]any, error) {
	rows, err := l.db.Query(ctx, `SELECT c.block_key,i.id,i.updated_at FROM wiki_contributions c
 JOIN knowledge_items i ON i.id=c.item_id WHERE c.page_title=? AND c.block_key GLOB 'notes:*'
 AND i.deleted_at IS NULL AND i.item_type='video'`, title)
	if err != nil {
		return nil, err
	}
	targets := map[string]any{}
	for _, r := range rows.Values {
		key := str(r[0])
		for _, ms := range wikiNoteTimes(key) {
			targets[fmt.Sprintf("%s.%d", key, ms)] = map[string]any{"itemId": r[1], "updatedAt": r[2], "startMs": ms}
		}
	}
	return targets, nil
}
