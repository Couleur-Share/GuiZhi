package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"strings"
	"unicode"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type transcriptSegment struct {
	text           string
	startMS, endMS int64
}

type transcriptCue struct {
	Until          int // 忽略标点和空白后的累计 UTF-8 字节数
	StartMS, EndMS int64
}

type transcriptTiming struct {
	asset string
	cues  []transcriptCue
}

// 时间码是可选数据。时间倒序、缺字段等情况仍保留文字，绝不按字数估算时间。
func readTranscriptSegments(value any) []transcriptSegment {
	if value == nil {
		return nil
	}
	rows, ok := value.([]any)
	if !ok {
		log.Print("[media] 转写分段格式异常，仅保留文字")
		return nil
	}
	segments := make([]transcriptSegment, 0, len(rows))
	var previous int64
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		text, _ := row["text"].(string)
		start, hasStart := row["start"].(float64)
		end, hasEnd := row["end"].(float64)
		from, to := int64(math.Round(start*1000)), int64(math.Round(end*1000))
		if !hasStart || !hasEnd || start < 0 || from < previous || to <= from || strings.TrimSpace(text) == "" {
			log.Print("[media] 转写分段缺少有效时间或文本，仅保留文字")
			return nil
		}
		segments = append(segments, transcriptSegment{text, from, to})
		previous = from
	}
	return segments
}

func transcriptWordRune(r rune) rune {
	if unicode.IsSpace(r) || unicode.IsPunct(r) {
		return -1
	}
	return unicode.ToLower(r)
}

func transcriptWords(s string) string {
	return strings.Map(transcriptWordRune, reSpeakerPrefix.ReplaceAllString(s, ""))
}

// 按原始顺序逐句核对，避免重复台词跳回第一次出现的位置。
func alignTranscript(text string, segments []transcriptSegment) []transcriptCue {
	if len(segments) == 0 {
		return nil
	}
	words := transcriptWords(text)
	cues := make([]transcriptCue, 0, len(segments))
	offset := 0
	for _, seg := range segments {
		part := transcriptWords(seg.text)
		if part == "" {
			continue
		}
		if !strings.HasPrefix(words[offset:], part) {
			return nil
		}
		offset += len(part)
		cues = append(cues, transcriptCue{offset, seg.startMS, seg.endMS})
	}
	if offset != len(words) {
		return nil
	}
	return cues
}

func (l *Library) transcriptTimingStmts(ctx context.Context, id string, in UpdateInput, content, oldText string) ([]sqlite.Statement, error) {
	asset, _ := extractLocalVideoRef(content)
	next, _ := extractLocalVideoRef(in.Content.orDefault(content))
	remove := sqlite.Statement{SQL: "DELETE FROM server_transcript_timeline WHERE item_id=?", Args: []any{id}}
	if in.timing != nil && (asset != in.timing.asset || next != asset) {
		return nil, errors.New("转写期间媒体已更换，请重新转写")
	}
	if asset != next {
		return []sqlite.Statement{remove}, nil
	}
	var data string
	if in.timing != nil {
		if len(in.timing.cues) == 0 {
			return []sqlite.Statement{remove}, nil
		}
		raw, err := json.Marshal(in.timing.cues)
		if err != nil {
			return nil, err
		}
		data = string(raw)
	} else {
		// 文字稿变化时旧索引会级联清除时间轴。只在纯排版变化时复制原时间轴。
		text := in.Transcript.orDefault("")
		if text == "" || text == oldText || transcriptWords(text) != transcriptWords(oldText) {
			return nil, nil
		}
		rows, err := l.db.Query(ctx, "SELECT cues FROM server_transcript_timeline WHERE item_id=?", id)
		if err != nil {
			return nil, err
		}
		if len(rows.Values) == 0 {
			return nil, nil
		}
		data = str(rows.Values[0][0])
	}
	return []sqlite.Statement{{SQL: "INSERT OR REPLACE INTO server_transcript_timeline(item_id,cues) VALUES(?,?)", Args: []any{id, data}}}, nil
}

func readTranscriptTimeline(data string) (captionTimeline, error) {
	var timeline captionTimeline
	if data == "" {
		return timeline, nil
	}
	// 本地附件沿用分段数组，平台字幕额外携带采集时的视频标识。
	var target any = &timeline
	if strings.HasPrefix(data, "[") {
		target = &timeline.Cues
	}
	err := json.Unmarshal([]byte(data), target)
	return timeline, err
}
