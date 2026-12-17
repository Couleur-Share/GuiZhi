package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"math"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type screenText struct {
	StartMS      int64   `json:"startMs"`
	Text         string  `json:"text"`
	OriginalText *string `json:"originalText,omitempty"`
}

func indexedScreen(ms, original, correction any) screenText {
	frame := screenText{StartMS: asInt(ms), Text: str(original)}
	if correction != nil {
		source := frame.Text
		frame.OriginalText = &source
		frame.Text = str(correction)
	}
	return frame
}

//go:embed screen_ocr.ps1
var windowsScreenOCR string

// 仅使用本机引擎。图片经标准输入传输，识别失败不回退到云端。
func recognizeScreen(ctx context.Context, frame []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windowsScreenOCR)
	} else {
		cmd = exec.CommandContext(ctx, "tesseract", "stdin", "stdout", "-l", "eng+chi_sim", "--psm", "11")
	}
	hideChildWindow(cmd)
	cmd.Stdin = bytes.NewReader(frame)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return cleanScreenText(string(output)), nil
}

func cleanScreenText(text string) string {
	// 与转写索引一致，预留高亮分隔符，避免把常见凭据作为检索词保存。
	return redactError(strings.NewReplacer("\x00", " ", "\x01", " ", "\x02", " ").Replace(strings.TrimSpace(text)))
}

var errScreenStale = errors.New("视频或画面索引已更新，请重新打开")

var framePTS = regexp.MustCompile(`(?m)^frame:\s*\d+\s+pts:\s*\d+\s+pts_time:([0-9.eE+-]+)`)

func (s *HTTPServer) indexScreenFrame(w http.ResponseWriter, r *http.Request, id string, version, start, window int64, frame, timestamps []byte, index int) {
	times := framePTS.FindAllSubmatch(timestamps, -1)
	if index >= len(times) {
		respondError(w, 422, "无法读取识别画面的时间")
		return
	}
	seconds, err := strconv.ParseFloat(string(times[index][1]), 64)
	// 按毫秒向下取整。向上取整会让 FFmpeg 在教程重新取图时跳到下一帧。
	offset := int64(math.Floor(seconds * 1000))
	if err != nil || offset < 0 || offset >= window {
		respondError(w, 422, "识别画面超出当前片段")
		return
	}
	text, err := recognizeScreen(r.Context(), frame)
	if err != nil {
		respondError(w, 422, "本地文字识别失败，请检查系统 OCR 引擎和语言包")
		return
	}
	result := screenText{StartMS: start + offset, Text: text}
	if err := s.opts.Lib.saveScreenText(r.Context(), id, version, start, result); err != nil {
		if errors.Is(err, errScreenStale) {
			respondError(w, 409, errScreenStale.Error())
		} else {
			respondError(w, 500, "保存画面文字失败")
		}
		return
	}
	respondJSON(w, 200, result)
}

// chapter_ms 是索引锚点，章首保留原始起点，章内场景用各自的采样时间。
func (l *Library) saveScreenText(ctx context.Context, id string, version, start int64, result screenText) error {
	// 识别期间条目可能已变更。原文和分词索引在同一事务提交，空画面也记为已处理。
	rows, err := l.db.Transaction(ctx, []sqlite.Statement{
		{SQL: `INSERT INTO server_frame_text(item_id,chapter_ms,frame_ms,body)
 SELECT i.id,?,?,? FROM knowledge_items i JOIN server_transcript_timeline t ON t.item_id=i.id
 WHERE i.id=? AND i.updated_at=? AND i.deleted_at IS NULL ON CONFLICT(item_id,chapter_ms) DO NOTHING`,
			Args: []any{start, result.StartMS, result.Text, id, version}},
		{SQL: `INSERT INTO server_frame_fts(rowid,item_id,body) SELECT last_insert_rowid(),?,? WHERE changes()=1`,
			Args: []any{id, SegmentTextForFts(result.Text)}},
	})
	if err != nil {
		return err
	}
	if rows[0].Changes == 0 {
		return errScreenStale
	}
	return nil
}

// 原始 OCR 永远留在 server_frame_text。用用户打开编辑框时看到的文字做并发检查，
// 因为校正不修改知识条目版本。画面锚点和展示时间分别验证。
func (s *HTTPServer) handleScreenCorrection(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ItemID    string  `json:"itemId"`
		UpdatedAt int64   `json:"updatedAt"`
		AnchorMS  *int64  `json:"anchorMs"`
		StartMS   *int64  `json:"startMs"`
		Expected  *string `json:"expectedText"`
		Text      *string `json:"text"`
	}
	if !readJSONBody(w, r, 512<<10, &req) {
		return
	}
	if req.ItemID == "" || req.AnchorMS == nil || req.StartMS == nil || req.Expected == nil || req.Text == nil {
		respondError(w, 400, "请提供识别画面和校正文字")
		return
	}
	text := cleanScreenText(*req.Text)
	rows, err := s.opts.Lib.db.Transaction(r.Context(), []sqlite.Statement{
		{SQL: `INSERT OR REPLACE INTO server_frame_correction(frame_id,body)
 SELECT t.id,? FROM server_frame_text t JOIN knowledge_items i ON i.id=t.item_id
 LEFT JOIN server_frame_correction c ON c.frame_id=t.id
 WHERE t.item_id=? AND t.chapter_ms=? AND t.frame_ms=? AND coalesce(c.body,t.body)=?
 AND i.updated_at=? AND i.deleted_at IS NULL AND i.item_type='video'`,
			Args: []any{text, req.ItemID, *req.AnchorMS, *req.StartMS, *req.Expected, req.UpdatedAt}},
		{SQL: `INSERT OR REPLACE INTO server_frame_fts(rowid,item_id,body)
 SELECT id,item_id,? FROM server_frame_text WHERE changes()=1 AND item_id=? AND chapter_ms=?`,
			Args: []any{SegmentTextForFts(text), req.ItemID, *req.AnchorMS}},
		// 保存原文即恢复，包括原本没有识别到文字的画面。
		{SQL: `DELETE FROM server_frame_correction WHERE changes()=1 AND frame_id=(
 SELECT id FROM server_frame_text WHERE item_id=? AND chapter_ms=? AND body=?)`,
			Args: []any{req.ItemID, *req.AnchorMS, text}},
	})
	if err != nil {
		respondError(w, 500, "保存画面校正失败，请重试")
		return
	}
	if rows[0].Changes == 0 {
		respondError(w, 409, "画面文字或视频已更新，请复制草稿后刷新页面")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, map[string]string{"text": text})
}

// 每张画面单独匹配，避免把不同章节的命令拼成一次命中。每个时间点只展示一条片段。
func (l *Library) screenPassages(ctx context.Context, id, match string, offset int) ([]map[string]any, error) {
	rows, err := l.rdb().Query(ctx, `SELECT t.frame_ms,coalesce(c.body,t.body),highlight(server_frame_fts,1,char(1),char(2))
 FROM server_frame_text t LEFT JOIN server_frame_correction c ON c.frame_id=t.id
 JOIN server_frame_fts ON server_frame_fts.rowid=t.id
 WHERE t.item_id=? AND server_frame_fts MATCH ? ORDER BY t.chapter_ms LIMIT ? OFFSET ?`, id, match, transcriptPassageSize, offset)
	if err != nil {
		return nil, err
	}
	passages := make([]map[string]any, 0, len(rows.Values))
	for _, v := range rows.Values {
		hits, _ := transcriptPassages(str(v[1]), str(v[2]), captionTimeline{}, 0)
		p := hits[0]
		p["startMs"] = asInt(v[0])
		passages = append(passages, p)
	}
	return passages, nil
}
