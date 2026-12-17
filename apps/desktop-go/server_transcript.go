package main

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 独立维护服务端转写索引，避免长转写改变知识正文的 BM25 排名。
// 条目删除时由外键级联清映射；转写变化时旧索引与原文在同一事务内失效。
func (l *Library) initTranscriptIndex(ctx context.Context) error {
	// FTS5 不支持添加列。仅旧版的三列派生索引需要重建，原始笔记和截图不变。
	columns, err := l.db.Query(ctx, "PRAGMA table_info(server_frame_note_fts)")
	if err != nil {
		return err
	}
	var schema []sqlite.Statement
	if len(columns.Values) == 3 {
		schema = append(schema, sqlite.Statement{SQL: "DROP TABLE server_frame_note_fts"})
	}
	schema = append(schema, []sqlite.Statement{
		{SQL: `CREATE VIRTUAL TABLE IF NOT EXISTS server_transcript_fts USING fts5(item_id UNINDEXED, transcript)`},
		{SQL: `CREATE TABLE IF NOT EXISTS server_transcript_map (
 item_id TEXT PRIMARY KEY REFERENCES knowledge_items(id) ON DELETE CASCADE, fts_rowid INTEGER NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS server_transcript_timeline (
 item_id TEXT PRIMARY KEY REFERENCES server_transcript_map(item_id) ON DELETE CASCADE, cues TEXT NOT NULL)`},
		// 用户主动保存的截图独立于转写和 OCR，修改文字稿不会删除问答笔记。
		{SQL: `CREATE TABLE IF NOT EXISTS server_frame_notes (
 id INTEGER PRIMARY KEY, item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
 fingerprint BLOB NOT NULL, video_ref TEXT NOT NULL, question TEXT NOT NULL, answer TEXT NOT NULL, model TEXT NOT NULL,
 start_ms INTEGER NOT NULL, image BLOB NOT NULL, second_ms INTEGER, second_image BLOB,
 UNIQUE(item_id,fingerprint))`},
		{SQL: "CREATE INDEX IF NOT EXISTS server_frame_notes_order ON server_frame_notes(item_id,id)"},
		{SQL: `CREATE TABLE IF NOT EXISTS server_frame_note_correction (
 note_id INTEGER PRIMARY KEY REFERENCES server_frame_notes(id) ON DELETE CASCADE, body TEXT NOT NULL)`},
		{SQL: `CREATE VIRTUAL TABLE IF NOT EXISTS server_frame_note_fts USING fts5(item_id UNINDEXED,question,answer,correction)`},
		{SQL: `CREATE TRIGGER IF NOT EXISTS server_frame_note_remove AFTER DELETE ON server_frame_notes BEGIN
 DELETE FROM server_frame_note_fts WHERE rowid=OLD.id; END`},
		{SQL: `CREATE TABLE IF NOT EXISTS server_frame_text (
 id INTEGER PRIMARY KEY, item_id TEXT NOT NULL REFERENCES server_transcript_timeline(item_id) ON DELETE CASCADE,
 chapter_ms INTEGER NOT NULL, frame_ms INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE(item_id,chapter_ms))`},
		{SQL: `CREATE TABLE IF NOT EXISTS server_frame_correction (
 frame_id INTEGER PRIMARY KEY REFERENCES server_frame_text(id) ON DELETE CASCADE, body TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS server_scene_progress (
 item_id TEXT NOT NULL, chapter_ms INTEGER NOT NULL, until_ms INTEGER NOT NULL,
 PRIMARY KEY(item_id,chapter_ms), FOREIGN KEY(item_id,chapter_ms) REFERENCES server_frame_text(item_id,chapter_ms) ON DELETE CASCADE)`},
		{SQL: `CREATE VIRTUAL TABLE IF NOT EXISTS server_frame_fts USING fts5(item_id UNINDEXED,body)`},
		{SQL: `CREATE TRIGGER IF NOT EXISTS server_frame_remove AFTER DELETE ON server_frame_text BEGIN
 DELETE FROM server_frame_fts WHERE rowid=OLD.id; END`},
		{SQL: `CREATE TRIGGER IF NOT EXISTS server_transcript_change AFTER UPDATE OF transcript ON knowledge_items
 WHEN OLD.transcript IS NOT NEW.transcript BEGIN
 DELETE FROM server_transcript_map WHERE item_id=OLD.id; END`},
		{SQL: `CREATE TRIGGER IF NOT EXISTS server_transcript_remove AFTER DELETE ON server_transcript_map BEGIN
 DELETE FROM server_transcript_fts WHERE rowid=OLD.fts_rowid; END`},
	}...)
	if _, err := l.db.Transaction(ctx, schema); err != nil {
		return err
	}
	if err := l.backfillFrameNotes(ctx); err != nil {
		return err
	}
	// 启动期间尚未接收写入。分批补齐存量，重启后跳过已完成的条目。
	last := ""
	for {
		rows, err := l.db.Query(ctx, `SELECT i.id,i.transcript FROM knowledge_items i
 LEFT JOIN server_transcript_map m ON m.item_id=i.id
 WHERE i.id>? AND m.item_id IS NULL AND i.transcript IS NOT NULL AND i.transcript!=''
 ORDER BY i.id LIMIT 16`, last)
		if err != nil {
			return err
		}
		if len(rows.Values) == 0 {
			return nil
		}
		var stmts []sqlite.Statement
		for _, r := range rows.Values {
			last = str(r[0])
			stmts = append(stmts, transcriptIndexStmts(last, str(r[1]))...)
		}
		if _, err = l.db.Transaction(ctx, stmts); err != nil {
			return err
		}
	}
}

func transcriptIndexStmts(id, text string) []sqlite.Statement {
	// 保留高亮分隔符给 FTS，用户原文中的同名控制字符只在索引中视为空白。
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\x01", " "), "\x02", " ")
	return []sqlite.Statement{
		{SQL: "INSERT INTO server_transcript_fts(item_id,transcript) VALUES(?,?)", Args: []any{id, SegmentTextForFts(text)}},
		{SQL: "INSERT INTO server_transcript_map(item_id,fts_rowid) VALUES(?,last_insert_rowid())", Args: []any{id}},
	}
}

const transcriptPassageSize = 5

// FTS 分词只改变空白。同步前进原文与标记文本，记录浏览器使用的 UTF-16 位置。
// 同一个时间段内只列首处，避免滚动字幕和多词查询反复跳到同一秒。
func transcriptPassages(source, marked string, timeline captionTimeline, offset int) ([]map[string]any, int) {
	passages := make([]map[string]any, 0, transcriptPassageSize)
	var prefixes [][]int
	if len(timeline.Cues) != 0 {
		prefixes = reSpeakerPrefix.FindAllStringIndex(source, -1)
	}
	var start, textOffset, chars, wordBytes, count int
	var cue *transcriptCue
	var previous *transcriptCue
	cues := timeline.Cues
	for i, r := range source {
		if len(cues) != 0 {
			for len(prefixes) > 0 && i >= prefixes[0][1] {
				prefixes = prefixes[1:]
			}
			for len(cues) > 0 && wordBytes >= cues[0].Until {
				cues = cues[1:]
			}
			if word := transcriptWordRune(r); word >= 0 && (len(prefixes) == 0 || i < prefixes[0][0]) {
				wordBytes += utf8.RuneLen(word)
			}
		}
		pos := chars
		chars++
		if r > 0xffff {
			chars++
		}
		if jsSpace(r) || r == '\x01' || r == '\x02' {
			continue
		}
		marked = strings.TrimLeft(marked, " ")
		if strings.HasPrefix(marked, "\x01") {
			start, textOffset = i, pos
			cue = nil
			if len(cues) > 0 {
				cue = &cues[0]
			}
			marked = marked[1:]
		}
		marked = marked[utf8.RuneLen(r):]
		if !strings.HasPrefix(marked, "\x02") {
			continue
		}
		marked = marked[1:]
		if cue != nil && previous != nil && previous.StartMS == cue.StartMS {
			continue
		}
		previous = cue
		count++
		if count <= offset || len(passages) == transcriptPassageSize {
			continue
		}
		end := i + utf8.RuneLen(r)
		if end-start > 256 {
			end = start + 256
			for !utf8.RuneStart(source[end]) {
				end--
			}
		}
		p := map[string]any{"snippet": transcriptSnippet(source, start, end), "matchText": source[start:end], "textOffset": textOffset}
		if cue != nil {
			p["startMs"], p["endMs"] = cue.StartMS, cue.EndMS
			if link := timeline.playbackURL(cue.StartMS); link != "" {
				p["playbackUrl"] = link
			}
		}
		passages = append(passages, p)
	}
	return passages, count
}

func transcriptSnippet(source string, start, end int) string {
	left := start
	for n := 0; left > 0 && n < 34; n++ {
		r, w := utf8.DecodeLastRuneInString(source[:left])
		if strings.ContainsRune("。！？\n", r) {
			break
		}
		left -= w
	}
	right := end
	for n := 0; right < len(source) && n < 80; n++ {
		r, w := utf8.DecodeRuneInString(source[right:])
		right += w
		if strings.ContainsRune("。！？\n", r) {
			break
		}
	}
	return strings.TrimSpace(source[left:right])
}

func (s *HTTPServer) handleTranscriptSearch(out http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ListQuery
		NotesOnly        bool   `json:"notesOnly"`
		ScreenOnly       bool   `json:"screenOnly"`
		TranscriptItemID string `json:"transcriptItemId"`
		PassageOffset    int    `json:"passageOffset"`
	}
	if !readJSONBody(out, r, 16384, &req) {
		return
	}
	if req.NotesOnly && req.ScreenOnly {
		respondError(out, 400, "请单独检索问答笔记或画面文字")
		return
	}
	q := req.ListQuery
	if req.PassageOffset < 0 || (req.PassageOffset != 0 && req.TranscriptItemID == "") {
		respondError(out, 400, "请提供有效的转写条目和片段位置")
		return
	}
	if req.TranscriptItemID != "" {
		q.onlyIDs = []string{req.TranscriptItemID}
		q.passageOffset = req.PassageOffset
	}
	if strings.TrimFunc(q.Search, jsSpace) == "" || deref(q.Scope, "") == "trash" {
		respondError(out, 400, "请提供有效的转写检索词和范围")
		return
	}
	limit := 5.0
	q.Limit = &limit
	q.transcriptOnly = true
	q.screenOnly = req.ScreenOnly
	q.notesOnly = req.NotesOnly
	page, err := s.opts.Lib.knowledgeList(r.Context(), q)
	if err != nil {
		respondError(out, 500, "转写检索失败，请重试")
		return
	}
	out.Header().Set("Cache-Control", "no-store")
	respondJSON(out, 200, page)
}
