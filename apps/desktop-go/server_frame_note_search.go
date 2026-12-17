package main

import (
	"context"
	"strings"

	"guizhi-mygo-shell/aiflow"
	sqlite "guizhi-mygo-shell/internal/sqldb"
)

func frameNoteText(text string) string {
	// 为 FTS 高亮保留分隔符，原始笔记不变。
	return SegmentTextForFts(strings.ReplaceAll(strings.ReplaceAll(text, "\x01", " "), "\x02", " "))
}

// 分批补齐旧笔记，只读文字，不加载 JPEG。中途退出后跳过已经提交的批次。
func (l *Library) backfillFrameNotes(ctx context.Context) error {
	var last int64
	for {
		rows, err := l.db.Query(ctx, `SELECT n.id,n.item_id,n.question,n.answer,c.body FROM server_frame_notes n
 LEFT JOIN server_frame_note_correction c ON c.note_id=n.id
 WHERE n.id>? AND NOT EXISTS(SELECT 1 FROM server_frame_note_fts WHERE rowid=n.id)
 ORDER BY n.id LIMIT 32`, last)
		if err != nil || len(rows.Values) == 0 {
			return err
		}
		var batch []sqlite.Statement
		for _, row := range rows.Values {
			last = asInt(row[0])
			batch = append(batch, sqlite.Statement{
				SQL:  "INSERT INTO server_frame_note_fts(rowid,item_id,question,answer,correction) VALUES(?,?,?,?,?)",
				Args: []any{last, row[1], frameNoteText(str(row[2])), frameNoteText(str(row[3])), frameNoteText(str(row[4]))},
			})
		}
		if _, err := l.db.Transaction(ctx, batch); err != nil {
			return err
		}
	}
}

// 每篇只列一次。问题、回答和个人补充分别高亮，避免把两篇笔记拼成一次命中。
func (l *Library) frameNotePassages(ctx context.Context, id, match string, offset int, videoRef string) ([]map[string]any, error) {
	rows, err := l.rdb().Query(ctx, `SELECT n.id,n.start_ms,n.second_ms,n.question,n.answer,c.body,
 highlight(server_frame_note_fts,1,char(1),char(2)),highlight(server_frame_note_fts,2,char(1),char(2)),highlight(server_frame_note_fts,3,char(1),char(2))
 FROM server_frame_note_fts JOIN server_frame_notes n ON n.id=server_frame_note_fts.rowid
 LEFT JOIN server_frame_note_correction c ON c.note_id=n.id
 WHERE n.item_id=? AND server_frame_note_fts MATCH ? AND (?='' OR n.video_ref=?)
 ORDER BY CASE WHEN ?!='' AND c.body IS NOT NULL THEN 0 ELSE 1 END,n.start_ms,n.id LIMIT ? OFFSET ?`,
		id, match, videoRef, videoRef, videoRef, transcriptPassageSize, offset)
	if err != nil {
		return nil, err
	}
	passages := make([]map[string]any, 0, len(rows.Values))
	for _, row := range rows.Values {
		p := map[string]any{"noteId": row[0], "startMs": row[1]}
		if row[2] != nil {
			p["secondStartMs"] = row[2]
		}
		for i, field := range []string{"question", "answer", "correction"} {
			marked := str(row[6+i])
			if !strings.Contains(marked, "\x01") {
				continue
			}
			hits, _ := transcriptPassages(str(row[3+i]), marked, captionTimeline{}, 0)
			p[field] = hits[0]
		}
		if videoRef != "" {
			// 普通搜索仍只返回命中字段。问答保留同篇的提问、纠错和原答，长文本围绕命中位置截取。
			field := func(name string, raw any, limit int) string {
				text := str(raw)
				if hit, ok := p[name].(map[string]any); ok && aiflow.TruncatePlain(text, limit) != text {
					text = str(hit["snippet"])
				}
				return aiflow.TruncateText(aiflow.EvidenceText(redactError(text)), limit)
			}
			p["noteVersion"] = materialHash(str(row[5]))
			quote := "问题：" + field("question", row[3], 90)
			if row[5] != nil {
				quote += "\n人工补充：" + field("correction", row[5], 240)
			}
			p["snippet"] = quote + "\n原 AI 回答：" + field("answer", row[4], 180)
		}
		passages = append(passages, p)
	}
	return passages, nil
}
