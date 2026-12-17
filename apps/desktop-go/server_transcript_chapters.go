package main

import (
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

type transcriptChapter struct {
	Title       string         `json:"title"`
	StartMS     int64          `json:"startMs"`
	TextOffset  int            `json:"textOffset"`
	Screen      *chapterScreen `json:"screen,omitempty"`
	PlaybackURL string         `json:"playbackUrl,omitempty"`
}

var chapterHeading = regexp.MustCompile(`(?i)^[^\pL\pN]*(?:第\s*[0-9一二三四五六七八九十百零两]+\s*(?:[章节步讲篇课]|部分)|步骤\s*[0-9一二三四五六七八九十]+|(?:chapter|part|step)\s+\d+\b)`)

// 时间轴按去掉标点和说话人前缀的 UTF-8 字节计数，阅读器用原文的 UTF-16 位置。
// 扫描时同步计算两种偏移，不按字数推算播放时间。
func transcriptChapters(text string, timeline captionTimeline) ([]transcriptChapter, bool) {
	return chapterOutline(text, timeline, nil)
}

// 本地视频同时返回每条讲解的 [起始毫秒, 原文 UTF-16 偏移]，补扫后可直接按画面切分。
func chapterOutline(text string, timeline captionTimeline, offsets [][2]int64) ([]transcriptChapter, bool) {
	cues := timeline.Cues
	if len(cues) < 2 {
		return nil, false
	}
	var headings, checkpoints []transcriptChapter
	prefixes := reSpeakerPrefix.FindAllStringIndex(text, -1)
	var wordBytes, offset, startOffset, n int
	start := -1
	var lastEnd int64
	// 普通口播约两分钟一个阅读入口。较长录制按时长放宽间隔。
	interval := max(int64(120000), cues[len(cues)-1].EndMS/24)
	for i, r := range text {
		pos := offset
		offset++
		if r > 0xffff {
			offset++
		}
		for len(prefixes) > 0 && i >= prefixes[0][1] {
			prefixes = prefixes[1:]
		}
		word := transcriptWordRune(r)
		if word < 0 || len(prefixes) > 0 && i >= prefixes[0][0] {
			continue
		}
		if n == len(cues) {
			return nil, false
		}
		if start < 0 {
			start, startOffset = i, pos
		}
		wordBytes += utf8.RuneLen(word)
		cue := cues[n]
		if wordBytes < cue.Until {
			continue
		}
		if wordBytes != cue.Until {
			return nil, false
		}
		if offsets != nil {
			offsets[n] = [2]int64{cue.StartMS, int64(startOffset)}
		}
		n++
		line := text[start : i+utf8.RuneLen(r)]
		if stop := strings.IndexAny(line, "。！？\n\r"); stop >= 0 {
			line = line[:stop]
		}
		start = -1
		title := []rune(line)
		ch := transcriptChapter{
			Title:   strings.TrimSpace(string(title[:min(36, len(title))])),
			StartMS: cue.StartMS, TextOffset: startOffset,
		}
		if chapterHeading.MatchString(ch.Title) && (len(headings) == 0 || headings[len(headings)-1].StartMS != cue.StartMS) {
			headings = append(headings, ch)
		}
		if len(checkpoints) == 0 {
			checkpoints = append(checkpoints, ch)
		} else {
			elapsed := cue.StartMS - checkpoints[len(checkpoints)-1].StartMS
			if elapsed >= interval || elapsed >= interval/4 && cue.StartMS-lastEnd >= 6000 {
				checkpoints = append(checkpoints, ch)
			}
		}
		lastEnd = cue.EndMS
	}
	if n != len(cues) {
		return nil, false
	}
	if len(headings) >= 2 {
		if checkpoints[0].StartMS < headings[0].StartMS {
			headings = append([]transcriptChapter{checkpoints[0]}, headings...)
		}
		return headings, true
	}
	if len(checkpoints) < 2 {
		return nil, false
	}
	return checkpoints, false
}

func (s *HTTPServer) handleTranscriptChapters(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ItemID string `json:"itemId"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	rows, err := s.opts.Lib.rdb().Query(r.Context(), `SELECT i.transcript,i.updated_at,t.cues,i.item_type FROM knowledge_items i
		LEFT JOIN server_transcript_timeline t ON t.item_id=i.id
		WHERE i.id=? AND i.deleted_at IS NULL AND i.item_type IN ('video','audio')`, req.ItemID)
	if err != nil {
		respondError(w, 500, "读取章节目录失败，请重试")
		return
	}
	if len(rows.Values) == 0 {
		respondError(w, 404, "音视频不存在或已移入回收站")
		return
	}
	row := rows.Values[0]
	timeline, err := readTranscriptTimeline(str(row[2]))
	if err != nil {
		respondError(w, 500, "无法读取转写时间轴，请重新转写")
		return
	}
	var offsets [][2]int64
	if str(row[3]) == "video" && timeline.playbackURL(0) == "" {
		offsets = make([][2]int64, len(timeline.Cues))
	}
	chapters, explicit := chapterOutline(str(row[0]), timeline, offsets)
	result := map[string]any{"updatedAt": row[1], "chapters": chapters, "explicit": explicit}
	if len(chapters) != 0 && offsets != nil {
		result["cueOffsets"] = offsets
		if err := s.opts.Lib.loadChapterScreens(r.Context(), req.ItemID, asInt(row[1]), chapters, timeline.Cues[len(timeline.Cues)-1].EndMS); err != nil {
			respondError(w, 500, "读取画面文字失败")
			return
		}
	}
	for i := range chapters {
		chapters[i].PlaybackURL = timeline.playbackURL(chapters[i].StartMS)
	}
	w.Header().Set("Cache-Control", "no-store")
	respondJSON(w, 200, result)
}
