package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type chapterScreen struct {
	screenText
	Scenes  []screenText `json:"scenes,omitempty"`
	Scanned bool         `json:"scanned"`
	until   int64
}

func chapterEndMS(chapters []transcriptChapter, i int, lastEnd int64) int64 {
	if i+1 < len(chapters) {
		return chapters[i+1].StartMS
	}
	return lastEnd
}

// 同一索引中的额外时间点按章起点归组，原章首结果仍能直接使用。
func (l *Library) loadChapterScreens(ctx context.Context, id string, version int64, chapters []transcriptChapter, lastEnd int64) error {
	rows, err := l.rdb().Query(ctx, `SELECT t.chapter_ms,t.frame_ms,t.body,p.until_ms,c.body
 FROM server_frame_text t JOIN knowledge_items i ON i.id=t.item_id
 LEFT JOIN server_frame_correction c ON c.frame_id=t.id
 LEFT JOIN server_scene_progress p ON p.item_id=t.item_id AND p.chapter_ms=t.chapter_ms
 WHERE t.item_id=? AND i.updated_at=? AND i.deleted_at IS NULL AND t.chapter_ms>=? AND t.chapter_ms<? ORDER BY t.chapter_ms`, id, version, chapters[0].StartMS, lastEnd)
	if err != nil {
		return err
	}
	i := 0
	for _, row := range rows.Values {
		start := asInt(row[0])
		for i+1 < len(chapters) && chapters[i+1].StartMS <= start {
			i++
		}
		ch := &chapters[i]
		frame := indexedScreen(row[1], row[2], row[4])
		if start == ch.StartMS {
			until := asInt(row[3])
			ch.Screen = &chapterScreen{screenText: frame, until: until, Scanned: until >= chapterEndMS(chapters, i, lastEnd)}
		} else if ch.Screen != nil {
			ch.Screen.Scenes = append(ch.Screen.Scenes, frame)
		}
	}
	return nil
}

const scenePixels = 320 * 180
const sceneBlockMS = 15000

// 按变化像素数而非整屏平均亮度判断，让浅色课件换页和局部代码更新都能触发。
// 少量光标闪烁和压缩噪声不触发。要求新画面连续稳定出现两次。
func sceneChanged(a, b []byte) bool {
	changed := 0
	for i, p := range a {
		if d := int(p) - int(b[i]); d > 32 || d < -32 {
			changed++
			if changed >= 40 {
				return true
			}
		}
	}
	return false
}

func sceneCandidates(data []byte) []int {
	var indexes []int
	if len(data) < scenePixels*3 {
		return nil
	}
	base := data[:scenePixels]
	for i := 2; i < len(data)/scenePixels; i++ {
		prev, current := data[(i-1)*scenePixels:i*scenePixels], data[i*scenePixels:(i+1)*scenePixels]
		if sceneChanged(base, current) && !sceneChanged(prev, current) {
			indexes = append(indexes, i)
			base = current
		}
	}
	return indexes
}

func (s *HTTPServer) sceneTimes(ctx context.Context, file string, from, to int64) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// 低分辨率仅用于找变化。保留原始帧时间，不按采样序号估算跳转位置。
	filter := "select='isnan(prev_selected_t)+gte(t-prev_selected_t,0.49)'," + frameTimeFilter + "scale=320:180"
	cmd := s.chapterFrameCommand(ctx, file, from, to-from, filter, 36, true)
	var timestamps bytes.Buffer
	cmd.Stderr = &timestamps
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	matches := framePTS.FindAllSubmatch(timestamps.Bytes(), -1)
	if len(matches)*scenePixels != len(data) || len(matches) == 0 {
		return nil, fmt.Errorf("场景时间缺失")
	}
	var times []int64
	for _, index := range sceneCandidates(data) {
		seconds, err := strconv.ParseFloat(string(matches[index][1]), 64)
		if err != nil {
			return nil, err
		}
		at := from + int64(math.Floor(seconds*1000))
		if at < to {
			times = append(times, at)
		}
	}
	return times, nil
}

func (s *HTTPServer) sceneJPEG(ctx context.Context, file string, at, end int64) ([]byte, error) {
	decode, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := s.chapterFrameCommand(decode, file, at, end-at, "scale=1280:720:force_original_aspect_ratio=decrease:force_divisible_by=2", 1, false)
	frame, err := cmd.Output()
	if err != nil || len(frame) == 0 {
		return nil, fmt.Errorf("场景取帧失败")
	}
	return frame, nil
}

func (s *HTTPServer) sceneOCR(ctx context.Context, file string, at, end int64) (string, error) {
	frame, err := s.sceneJPEG(ctx, file, at, end)
	if err != nil {
		return "", err
	}
	return recognizeScreen(ctx, frame)
}

// 每次只处理一小段；下一段多读开头前的 1.5 秒，避免漏掉跨边界的换页。
// 逐帧写入，失败时保留成功项，但不推进进度。再次扫描跳过已入库的时间点。
func (s *HTTPServer) scanChapterScenes(w http.ResponseWriter, r *http.Request, id string, version int64, file string, start, end int64) {
	ctx := r.Context()
	l := s.opts.Lib
	ch := []transcriptChapter{{StartMS: start}}
	if err := l.loadChapterScreens(ctx, id, version, ch, end); err != nil {
		respondError(w, 500, "读取场景索引失败")
		return
	}
	saved := ch[0].Screen
	if saved == nil {
		respondError(w, 409, "请先识别章节画面")
		return
	}
	if saved.Scanned {
		respondJSON(w, 200, saved)
		return
	}
	from := max(saved.StartMS, saved.until-1500)
	to := min(end, max(saved.until, saved.StartMS)+sceneBlockMS)
	times, err := s.sceneTimes(ctx, file, from, to)
	if err != nil {
		respondError(w, 422, "检测场景变化失败，请检查视频与 FFmpeg")
		return
	}
	seen := make(map[string]bool)
	done := make(map[int64]bool)
	for _, f := range append(saved.Scenes, saved.screenText) {
		// 补扫比较原始识别结果，避免校正后把同一张课件再次入库。
		original := f.Text
		if f.OriginalText != nil {
			original = *f.OriginalText
		}
		seen[strings.Join(strings.Fields(original), " ")] = true
		done[f.StartMS] = true
	}
	var failures []string
	for _, at := range times {
		if ctx.Err() != nil {
			return
		}
		if at < saved.until || done[at] {
			continue
		}
		text, err := s.sceneOCR(ctx, file, at, end)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%.3f 秒：画面文字识别失败", float64(at)/1000))
			continue
		}
		key := strings.Join(strings.Fields(text), " ")
		if key == "" || seen[key] {
			continue
		}
		frame := screenText{StartMS: at, Text: text}
		if err := l.saveScreenText(ctx, id, version, at, frame); err != nil {
			failures = append(failures, fmt.Sprintf("%.3f 秒：保存场景失败，请重新打开视频", float64(at)/1000))
			continue
		}
		seen[key] = true
		saved.Scenes = append(saved.Scenes, frame)
	}
	if len(failures) != 0 {
		respondError(w, 422, strings.Join(failures, "\n"))
		return
	}
	result, err := l.db.Execute(ctx, `INSERT INTO server_scene_progress(item_id,chapter_ms,until_ms)
 SELECT id,?,? FROM knowledge_items WHERE id=? AND updated_at=? AND deleted_at IS NULL
 ON CONFLICT(item_id,chapter_ms) DO UPDATE SET until_ms=max(until_ms,excluded.until_ms)`, start, to, id, version)
	if err != nil || result.Changes == 0 {
		respondError(w, 409, "保存场景进度失败，请重新打开视频")
		return
	}
	// 重试时较晚的画面可能已经先入库，响应顺序应与重新打开时一致。
	slices.SortFunc(saved.Scenes, func(a, b screenText) int { return cmp.Compare(a.StartMS, b.StartMS) })
	saved.Scanned = to >= end
	respondJSON(w, 200, saved)
}
