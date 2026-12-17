package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net/http"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type noteFrame struct {
	StartMS int64  `json:"startMs"`
	Image   []byte `json:"image"`
}

type frameNote struct {
	ItemID    string      `json:"itemId"`
	UpdatedAt int64       `json:"updatedAt"`
	Question  string      `json:"question"`
	Answer    string      `json:"answer"`
	Model     string      `json:"model"`
	Frames    []noteFrame `json:"frames"`
}

// 不暂存未保存的问答。签名绑定已确认的 JPEG 和服务端脱敏后的问答，
// 保存时复用预览原图，无需再取帧、读取模型配置或重发问题。
func (n frameNote) fingerprint() []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%q %d %q %q %q ", n.ItemID, n.UpdatedAt, n.Question, n.Answer, n.Model)
	for _, f := range n.Frames {
		fmt.Fprintf(h, "%d %d ", f.StartMS, len(f.Image))
		h.Write(f.Image)
	}
	return h.Sum(nil)
}

func (s *HTTPServer) frameNoteProof(fingerprint []byte) []byte {
	mac := hmac.New(sha256.New, []byte(s.frameNoteKey))
	mac.Write(fingerprint)
	return mac.Sum(nil)
}

func (s *HTTPServer) handleSaveFrameNote(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		frameNote
		Proof []byte `json:"proof"`
	}
	if !readJSONBody(w, r, 8<<20, &req) {
		return
	}
	key := req.fingerprint()
	if !hmac.Equal(req.Proof, s.frameNoteProof(key)) {
		respondError(w, 409, "问答内容已变化或保存凭证已失效，未保存笔记")
		return
	}
	ctx, db := r.Context(), s.opts.Lib.db
	rows, err := db.Query(ctx, "SELECT content FROM knowledge_items WHERE id=? AND updated_at=? AND item_type='video' AND deleted_at IS NULL", req.ItemID, req.UpdatedAt)
	if err != nil {
		respondError(w, 500, "读取原视频失败")
		return
	}
	if len(rows.Values) == 0 {
		respondError(w, 409, "原视频已更改或移入回收站，未保存笔记")
		return
	}
	ref, _ := extractLocalVideoRef(str(rows.Values[0][0]))
	var secondMS, secondImage any
	if len(req.Frames) == 2 {
		secondMS, secondImage = req.Frames[1].StartMS, req.Frames[1].Image
	}
	// 在写入时再次核对版本。相同问答的重试返回同一条记录。
	saved, err := db.Transaction(ctx, []sqlite.Statement{
		{SQL: `INSERT INTO server_frame_notes
 (item_id,fingerprint,video_ref,question,answer,model,start_ms,image,second_ms,second_image)
 SELECT id,?,?,?,?,?,?,?,?,? FROM knowledge_items WHERE id=? AND updated_at=? AND deleted_at IS NULL
 ON CONFLICT(item_id,fingerprint) DO NOTHING`,
			Args: []any{key, ref, req.Question, req.Answer, req.Model, req.Frames[0].StartMS, req.Frames[0].Image, secondMS, secondImage, req.ItemID, req.UpdatedAt}},
		{SQL: `INSERT INTO server_frame_note_fts(rowid,item_id,question,answer)
 SELECT last_insert_rowid(),?,?,? WHERE changes()=1`,
			Args: []any{req.ItemID, frameNoteText(req.Question), frameNoteText(req.Answer)}},
	})
	if err != nil {
		respondError(w, 500, "保存问答笔记失败，请重试")
		return
	}
	if saved[0].Changes == 1 {
		respondJSON(w, 200, map[string]any{"id": saved[0].LastInsertID})
		return
	}
	existing, err := db.Query(ctx, `SELECT n.id FROM server_frame_notes n JOIN knowledge_items i ON i.id=n.item_id
 WHERE n.item_id=? AND n.fingerprint=? AND i.updated_at=? AND i.deleted_at IS NULL`, req.ItemID, key, req.UpdatedAt)
	if err != nil {
		respondError(w, 500, "读取已保存笔记失败")
		return
	}
	if len(existing.Values) == 0 {
		respondError(w, 409, "原视频已更改，未保存笔记")
		return
	}
	respondJSON(w, 200, map[string]any{"id": existing.Values[0][0]})
}

// 按需一次读取一篇，避免一次加载整段视频的所有原图。
func (s *HTTPServer) handleReadFrameNote(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ItemID string `json:"itemId"`
		Offset int    `json:"offset"`
		NoteID int64  `json:"noteId"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	if req.ItemID == "" || req.Offset < 0 || req.NoteID < 0 || (req.NoteID != 0 && req.Offset != 0) {
		respondError(w, 400, "请选择视频和有效的笔记位置")
		return
	}
	rows, err := s.opts.Lib.rdb().Query(r.Context(), `SELECT i.content,
 (SELECT count(*) FROM server_frame_notes WHERE item_id=i.id),
 n.video_ref,n.question,n.answer,n.model,n.start_ms,n.image,n.second_ms,n.second_image,
 (SELECT count(*) FROM server_frame_notes WHERE item_id=i.id AND id>n.id),i.updated_at,n.id,coalesce(c.body,'')
 FROM knowledge_items i LEFT JOIN server_frame_notes n ON n.item_id=i.id AND n.id=coalesce(nullif(?,0),(
 SELECT id FROM server_frame_notes WHERE item_id=i.id ORDER BY id DESC LIMIT 1 OFFSET ?))
 LEFT JOIN server_frame_note_correction c ON c.note_id=n.id
 WHERE i.id=? AND i.item_type='video' AND i.deleted_at IS NULL`, req.NoteID, req.Offset, req.ItemID)
	if err != nil {
		respondError(w, 500, "读取问答笔记失败")
		return
	}
	if len(rows.Values) == 0 {
		respondError(w, 404, "原视频不存在或已移入回收站")
		return
	}
	row := rows.Values[0]
	if row[1].(int64) == 0 && req.NoteID == 0 {
		respondJSON(w, 200, map[string]int{"total": 0})
		return
	}
	if row[2] == nil {
		respondError(w, 404, "找不到这篇问答笔记")
		return
	}
	ref, ok := extractLocalVideoRef(str(row[0]))
	frames := []noteFrame{{StartMS: row[6].(int64), Image: row[7].([]byte)}}
	if row[8] != nil {
		frames = append(frames, noteFrame{StartMS: row[8].(int64), Image: row[9].([]byte)})
	}
	respondJSON(w, 200, map[string]any{"total": row[1], "offset": row[10], "updatedAt": row[11], "noteId": row[12], "canSeek": ok && ref == row[2],
		"question": row[3], "answer": row[4], "model": row[5], "frames": frames, "correction": row[13]})
}

// 个人补充独立于已签名的原问答。比较打开时的原文，避免多标签页静默覆盖。
func (s *HTTPServer) handleFrameNoteCorrection(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ItemID    string  `json:"itemId"`
		NoteID    int64   `json:"noteId"`
		UpdatedAt int64   `json:"updatedAt"`
		Expected  *string `json:"expectedText"`
		Text      *string `json:"text"`
	}
	if !readJSONBody(w, r, 512<<10, &req) {
		return
	}
	if req.ItemID == "" || req.NoteID <= 0 || req.UpdatedAt <= 0 || req.Expected == nil || req.Text == nil {
		respondError(w, 400, "请选择笔记并提供补充内容和原文")
		return
	}
	text := cleanScreenText(*req.Text)
	// 与接受 Wiki 建议时的来源核对互斥。
	s.opts.Lib.writeMu.Lock()
	defer s.opts.Lib.writeMu.Unlock()
	result, err := s.opts.Lib.db.Transaction(r.Context(), []sqlite.Statement{
		{SQL: `INSERT OR REPLACE INTO server_frame_note_correction(note_id,body)
 SELECT n.id,? FROM server_frame_notes n JOIN knowledge_items i ON i.id=n.item_id
 LEFT JOIN server_frame_note_correction c ON c.note_id=n.id
 WHERE n.id=? AND n.item_id=? AND coalesce(c.body,'')=?
 AND i.updated_at=? AND i.deleted_at IS NULL AND i.item_type='video'`,
			Args: []any{text, req.NoteID, req.ItemID, *req.Expected, req.UpdatedAt}},
		{SQL: "UPDATE server_frame_note_fts SET correction=? WHERE rowid=? AND changes()=1",
			Args: []any{frameNoteText(text), req.NoteID}},
		{SQL: "DELETE FROM server_frame_note_correction WHERE note_id=? AND body='' AND changes()=1",
			Args: []any{req.NoteID}},
	})
	if err != nil {
		respondError(w, 500, "保存个人补充失败，请重试")
		return
	}
	if result[0].Changes == 0 {
		respondError(w, 409, "笔记或视频已变化，请复制草稿后重新打开笔记")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, map[string]string{"text": text})
}
