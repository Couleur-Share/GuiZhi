package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

// 同一时间可能有多条字幕。只向后看当前片段的前两秒，重叠时止于下一处不同的起点。
func chapterFrameWindow(cues []transcriptCue, start int64) int64 {
	var duration int64
	for _, cue := range cues {
		if cue.StartMS > start {
			return min(duration, cue.StartMS-start)
		}
		if cue.StartMS == start {
			duration = max(duration, min(cue.EndMS-start, 2000))
		}
	}
	return duration
}

// 用亮度边缘衡量细节，忽略轻微压缩噪声。黑场、白场和模糊画面的强边缘少，
// 但深色界面里的清晰文字仍可得分。
func chapterFrameDetail(img *image.YCbCr) float64 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var energy float64
	for y := 1; y < h; y++ {
		for x := 1; x < w; x++ {
			i := y*img.YStride + x
			p := float64(img.Y[i])
			edge := max(math.Abs(p-float64(img.Y[i-1])), math.Abs(p-float64(img.Y[i-img.YStride])))
			edge = max(0, min(edge, 96)-12)
			energy += edge * edge
		}
	}
	return energy / float64(w*h)
}

// 抽样比较相邻画面的亮度变化，降低仅闪现一次的转场得分。
func chapterFrameChange(a, b *image.YCbCr) float64 {
	if a.Rect != b.Rect {
		return 255
	}
	var delta, count float64
	for y := 0; y < a.Rect.Dy(); y += 4 {
		for x := 0; x < a.Rect.Dx(); x += 4 {
			delta += math.Abs(float64(a.Y[y*a.YStride+x]) - float64(b.Y[y*b.YStride+x]))
			count++
		}
	}
	return delta / count
}

func bestChapterFrame(data []byte) ([]byte, int, error) {
	type candidate struct {
		jpeg   []byte
		luma   *image.YCbCr
		change float64
	}
	var frames []candidate
	// FFmpeg 重新编码的 MJPEG 流，每张图片以 FF D9 结束。保留原始 JPEG 避免再次有损编码。
	for len(data) > 0 {
		end := bytes.Index(data, []byte{0xff, 0xd9})
		if end < 0 {
			return nil, 0, fmt.Errorf("章节图片不完整")
		}
		frame := data[:end+2]
		data = data[end+2:]
		img, err := jpeg.Decode(bytes.NewReader(frame))
		if err != nil {
			return nil, 0, err
		}
		luma, ok := img.(*image.YCbCr)
		if !ok {
			return nil, 0, fmt.Errorf("章节图片颜色格式异常")
		}
		current := candidate{jpeg: frame, luma: luma, change: 255}
		if len(frames) > 0 {
			prev := &frames[len(frames)-1]
			current.change = chapterFrameChange(prev.luma, luma)
			prev.change = min(prev.change, current.change)
		}
		frames = append(frames, current)
	}
	var best []byte
	var index int
	var bestScore float64
	for i, frame := range frames {
		// 与任一邻帧接近即可。差距不到一成时保留靠近章起点的画面。
		score := chapterFrameDetail(frame.luma) / (1 + frame.change/24)
		if best == nil || score > bestScore*1.1 {
			best, bestScore, index = frame.jpeg, score, i
		}
	}
	return best, index, nil
}

const frameTimeFilter = `metadata=add:key=gz:value=1,metadata=print:key=gz:file='pipe\:2',`

func (s *HTTPServer) chapterFrameCommand(ctx context.Context, file string, start, window int64, filter string, limit int, gray bool) *exec.Cmd {
	args := []string{
		"-nostdin", "-loglevel", "error", "-protocol_whitelist", "file",
		"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi",
		"-threads", "1", "-ss", fmt.Sprintf("%d.%03d", start/1000, start%1000), "-t", fmt.Sprintf("%.3f", float64(window)/1000), "-i", file,
		"-map", "0:V:0", "-map_metadata", "-1", "-frames:v", fmt.Sprint(limit), "-fps_mode", "passthrough", "-vf", filter,
		"-threads", "1",
	}
	if gray {
		args = append(args, "-pix_fmt", "gray", "-f", "rawvideo", "pipe:1")
	} else {
		args = append(args, "-q:v", "4", "-c:v", "mjpeg", "-f", "image2pipe", "pipe:1")
	}
	cmd := exec.CommandContext(ctx, s.opts.Lib.resolveFfmpegExecutable(""), args...)
	hideChildWindow(cmd)
	return cmd
}

// 文件名和播放位置由已保存的附件与时间轴决定。只解码本地视频，不跟随播放列表或外链。
func (s *HTTPServer) handleTranscriptFrame(w http.ResponseWriter, r *http.Request, _ principal) {
	s.serveChapterFrame(w, r, false)
}

func (s *HTTPServer) handleScreenOCR(w http.ResponseWriter, r *http.Request, _ principal) {
	s.serveChapterFrame(w, r, true)
}

func (s *HTTPServer) serveChapterFrame(w http.ResponseWriter, r *http.Request, recognize bool) {
	var req struct {
		ItemID      string `json:"itemId"`
		UpdatedAt   int64  `json:"updatedAt"`
		StartMS     *int64 `json:"startMs"`
		ScanScenes  bool   `json:"scanScenes"`
		ScreenFrame bool   `json:"screenFrame"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	if req.ItemID == "" || req.StartMS == nil || *req.StartMS < 0 || req.ScreenFrame && recognize {
		respondError(w, 400, "请提供视频和章节时间")
		return
	}
	select {
	case s.frameSlots <- struct{}{}:
		defer func() { <-s.frameSlots }()
	case <-r.Context().Done():
		return
	}
	rows, err := s.opts.Lib.rdb().Query(r.Context(), `SELECT i.content,t.cues,CASE WHEN ? THEN i.transcript END FROM knowledge_items i
		JOIN server_transcript_timeline t ON t.item_id=i.id
		WHERE i.id=? AND i.updated_at=? AND i.deleted_at IS NULL AND i.item_type='video'
		AND (NOT ? OR EXISTS (SELECT 1 FROM server_frame_text f WHERE f.item_id=i.id AND f.frame_ms=?))`, recognize, req.ItemID, req.UpdatedAt, req.ScreenFrame, *req.StartMS)
	if err != nil {
		respondError(w, 500, "读取视频信息失败")
		return
	}
	if len(rows.Values) == 0 {
		respondError(w, 404, "视频已更改或不可用，请重新打开")
		return
	}
	row := rows.Values[0]
	timeline, err := readTranscriptTimeline(str(row[1]))
	if err != nil {
		respondError(w, 500, "无法读取转写时间轴")
		return
	}
	start := *req.StartMS
	window := chapterFrameWindow(timeline.Cues, start)
	if timeline.playbackURL(start) != "" || !req.ScreenFrame && window == 0 {
		respondError(w, 404, "没有对应的本地转写片段")
		return
	}
	var sceneEnd int64
	if recognize {
		chapters, _ := transcriptChapters(str(row[2]), timeline)
		i := slices.IndexFunc(chapters, func(ch transcriptChapter) bool { return ch.StartMS == start })
		if i < 0 {
			respondError(w, 404, "没有对应的本地章节")
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		if req.ScanScenes {
			sceneEnd = chapterEndMS(chapters, i, timeline.Cues[len(timeline.Cues)-1].EndMS)
		} else {
			saved, err := s.opts.Lib.rdb().Query(r.Context(), `SELECT t.frame_ms,t.body,c.body FROM server_frame_text t
 LEFT JOIN server_frame_correction c ON c.frame_id=t.id WHERE t.item_id=? AND t.chapter_ms=?`, req.ItemID, start)
			if err != nil {
				respondError(w, 500, "读取画面文字失败")
				return
			}
			if len(saved.Values) != 0 {
				v := saved.Values[0]
				respondJSON(w, 200, indexedScreen(v[0], v[1], v[2]))
				return
			}
		}
	}
	name, _ := extractLocalVideoRef(str(row[0]))
	file, _, err := safeJoinFile(s.paths.VideosDir(), name)
	if err != nil || classifyMediaFile(filepath.Ext(name)) != "video" {
		respondError(w, 404, "找不到本地视频文件")
		return
	}
	// 教程只从本条目的已识别时间取一帧，不能重新选图或任意寻址。
	if req.ScreenFrame {
		frame, err := s.sceneJPEG(r.Context(), file, start, start+1000)
		if err != nil {
			respondError(w, 422, "无法提取识别画面，请检查视频与 FFmpeg")
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(frame)
		return
	}
	if sceneEnd > start {
		s.scanChapterScenes(w, r, req.ItemID, req.UpdatedAt, file, start, sceneEnd)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	// 单次定位解码最多五张，按时间而非帧率抽样，低帧率视频不重复补帧。
	seconds := float64(window) / 1000
	filter := fmt.Sprintf("select='lt(t,%.3f)*gte(t,selected_n*%.4f)',", seconds, seconds/5)
	if recognize {
		// 在缩放前保留被选帧的实际展示时间。仅在手动识别时解码大图。
		filter += frameTimeFilter + "scale=1280:720"
	} else {
		filter += "scale=384:216"
	}
	filter += ":force_original_aspect_ratio=decrease:force_divisible_by=2"
	cmd := s.chapterFrameCommand(ctx, file, start, window, filter, 5, false)
	var timestamps bytes.Buffer
	if recognize {
		cmd.Stderr = &timestamps
	}
	data, err := cmd.Output()
	if err != nil || len(data) == 0 {
		respondError(w, 422, "无法提取此处画面，请检查视频与 FFmpeg")
		return
	}
	frame, index, err := bestChapterFrame(data)
	if err != nil {
		respondError(w, 422, "无法解析章节画面，请检查视频与 FFmpeg")
		return
	}
	if recognize {
		s.indexScreenFrame(w, r, req.ItemID, req.UpdatedAt, start, window, frame, timestamps.Bytes(), index)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(frame)
}
