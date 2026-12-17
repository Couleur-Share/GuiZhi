package main

import (
	"context"
	"encoding/json"
	"net/http"

	"guizhi-mygo-shell/aiflow"
)

type askNoteRef struct {
	ItemID string `json:"itemId"`
	NoteID int64  `json:"noteId"`
}

type askNoteState struct {
	ItemID                                string `json:"itemId"`
	Version                               string `json:"version"`
	Correction                            string `json:"correction"`
	Local                                 bool   `json:"local"`
	title, question, answer, reviewStatus string
	position                              aiflow.TranscriptPosition
}

// 历史提醒与发送前核对共用相同的附件、权限和补充版本。
func (l *Library) askNoteStates(ctx context.Context, requested []askNoteRef) (map[int64]askNoteState, error) {
	refs, err := json.Marshal(requested)
	if err != nil {
		return nil, err
	}
	rows, err := l.rdb().Query(ctx, `SELECT n.item_id,n.id,c.body,s.mode,i.content,n.video_ref,
 i.title,i.updated_at,n.start_ms,coalesce(n.second_ms,n.start_ms),n.question,n.answer,i.review_status
 FROM (SELECT DISTINCT value FROM json_each(?)) j JOIN server_frame_notes n ON n.id=json_extract(j.value,'$.noteId') AND n.item_id=json_extract(j.value,'$.itemId')
 JOIN knowledge_items i ON i.id=n.item_id AND i.item_type='video' AND i.deleted_at IS NULL
 JOIN server_ai_sources s ON s.id=i.id LEFT JOIN server_frame_note_correction c ON c.note_id=n.id`, string(refs))
	if err != nil {
		return nil, err
	}
	notes := map[int64]askNoteState{}
	for _, row := range rows.Values {
		ref, ok := extractLocalVideoRef(str(row[4]))
		if !ok || ref != str(row[5]) {
			continue
		}
		id, version := asInt(row[1]), materialHash(str(row[2]))
		notes[id] = askNoteState{
			ItemID: str(row[0]), Version: version, Correction: wikiNoteField(row[2], 1100), Local: row[3] == "local",
			title: str(row[6]), question: str(row[10]), answer: str(row[11]), reviewStatus: str(row[12]),
			position: aiflow.TranscriptPosition{NoteID: id, NoteVersion: version, UpdatedAt: asInt(row[7]), StartMS: asInt(row[8]), EndMS: asInt(row[9])},
		}
	}
	return notes, nil
}

// 按会话中的笔记引用批量核对，不取截图，不改写历史证据。
// 只有用户确认复核一篇笔记后，才返回可发给问答模型的文字片段。
func (s *HTTPServer) handleAskNoteStatus(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Refs            []askNoteRef `json:"refs"`
		ExpectedVersion string       `json:"expectedVersion"`
	}
	if !readJSONBody(w, r, 128<<10, &req) {
		return
	}
	review := req.ExpectedVersion != ""
	if len(req.Refs) == 0 || len(req.Refs) > 500 || review && len(req.Refs) != 1 {
		respondError(w, 400, "请选择要核对的笔记")
		return
	}
	notes, err := s.opts.Lib.askNoteStates(r.Context(), req.Refs)
	if err != nil {
		respondError(w, 500, "无法核对历史回答的笔记来源")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if !review {
		respondJSON(w, 200, notes)
		return
	}
	note, ok := notes[req.Refs[0].NoteID]
	if !ok {
		respondError(w, 409, "原笔记或视频已不可用，请重新核对")
		return
	}
	if note.Local {
		respondError(w, 403, "这篇笔记仅限本地，无法发送给模型")
		return
	}
	if note.Version != req.ExpectedVersion {
		respondError(w, 409, "笔记再次变化，请重新核对后再发送")
		return
	}
	text := "问题：" + wikiNoteField(note.question, 90)
	if note.Correction != "" {
		text += "\n人工补充：" + note.Correction
	}
	text += "\n原 AI 回答：" + wikiNoteField(note.answer, 180)
	respondJSON(w, 200, map[string]any{"title": note.title, "updatedAt": note.position.UpdatedAt, "content": "", "reviewStatus": note.reviewStatus,
		"clips": []aiflow.QAClip{{Snippet: text, Position: note.position}}})
}
