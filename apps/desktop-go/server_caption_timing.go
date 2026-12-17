package main

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// 与字幕一起保存视频标识，避免稍后更新分享入口时把时间码指到别的分 P。
// 不保留分享参数、登录信息或重定向地址。
type captionTimeline struct {
	YouTube  string `json:",omitempty"`
	Bilibili string `json:",omitempty"`
	Page     int    `json:",omitempty"`
	Cues     []transcriptCue
}

var biliVideoPath = regexp.MustCompile(`^/video/(BV[0-9a-zA-Z]{10}|av[0-9]+)/?$`)

func newCaptionTimeline(input, webpage, text string, segments []transcriptSegment) *captionTimeline {
	// 下载时的原链接优先（包含分 P）。短分享链接由 yt-dlp 的网页地址补全。
	for _, raw := range []string{input, webpage} {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
			continue
		}
		host := strings.ToLower(u.Hostname())
		var t captionTimeline
		switch {
		case bilibiliHostRe.MatchString(host):
			m := biliVideoPath.FindStringSubmatch(u.Path)
			if m == nil {
				continue
			}
			t.Bilibili = m[1]
			if q := u.Query(); q.Has("p") {
				t.Page, err = strconv.Atoi(q.Get("p"))
				if err != nil || t.Page < 1 {
					return nil
				}
			}
		case host == "youtu.be":
			t.YouTube = strings.TrimPrefix(u.Path, "/")
		case youtubeHostRe.MatchString(host):
			if u.Path == "/watch" {
				t.YouTube = u.Query().Get("v")
			} else if m := youtubePathRe.FindStringSubmatch(u.Path); m != nil {
				t.YouTube = m[1]
			}
		}
		if t.Bilibili == "" && !youtubeIDRe.MatchString(t.YouTube) {
			continue
		}
		t.Cues = alignTranscript(text, segments)
		if len(t.Cues) == 0 {
			return nil
		}
		return &t
	}
	return nil
}

func (t captionTimeline) playbackURL(startMS int64) string {
	// 原站按整秒跳转，向下取整以免错过句首。
	seconds := strconv.FormatInt(startMS/1000, 10)
	if t.YouTube != "" {
		return "https://www.youtube.com/watch?v=" + url.QueryEscape(t.YouTube) + "&t=" + seconds + "s"
	}
	if t.Bilibili != "" {
		q := url.Values{"t": {seconds}}
		if t.Page > 0 {
			q.Set("p", strconv.Itoa(t.Page))
		}
		return "https://www.bilibili.com/video/" + url.PathEscape(t.Bilibili) + "/?" + q.Encode()
	}
	return ""
}
