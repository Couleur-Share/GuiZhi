package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

const chapterPath = "/api/transcripts/chapters"

func TestServerTranscriptChapters(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	id, offsets := seedRepeatedPassages(t, l, "video", "sample.webm")
	req := map[string]string{"itemId": id}
	res := f.postJSON(chapterPath, req, 200)
	entries := res["chapters"].([]any)
	if len(entries) != 7 || res["explicit"] != true || asInt(res["updatedAt"]) == 0 {
		t.Fatal("章节缺失", res)
	}
	ch := entries[5].(map[string]any)
	if ch["title"] != "🎧 第 6 节，校准延迟" || asInt(ch["startMs"]) != 5250 ||
		asInt(ch["textOffset"]) != int64(offsets[5]-utf16Len("🎧 第 6 节，")) || ch["playbackUrl"] != nil {
		t.Fatal("章节错位", ch)
	}
	cue := res["cueOffsets"].([]any)[5].([]any)
	if asInt(cue[0]) != 5250 || asInt(cue[1]) != asInt(ch["textOffset"]) {
		t.Fatal("讲解时间与原文位置错位", cue)
	}
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
	if status := srvStatus(f.do("POST", chapterPath, str(device["token"]), nil)); status != http.StatusForbidden {
		t.Fatal("设备令牌不应读取章节", status)
	}
	if _, err := l.db.Execute(context.Background(), "UPDATE server_transcript_timeline SET cues='{' WHERE item_id=?", id); err != nil {
		t.Fatal(err)
	}
	f.postJSON(chapterPath, req, 500)
	if _, err := l.knowledgeUpdate(context.Background(), id, UpdateInput{Transcript: optStr("更新后的转写稿")}); err != nil {
		t.Fatal(err)
	}
	if next := f.postJSON(chapterPath, req, 200); next["chapters"] != nil {
		t.Fatal("修改后仍使用旧时间轴", next)
	}
	f.postJSON(chapterPath, map[string]string{"itemId": "absent"}, 404)
}

func TestServerTranscriptChapterBreaks(t *testing.T) {
	segments := []transcriptSegment{
		{"准备素材", 0, 3000}, {"选择音轨", 4000, 31000}, {"校准延迟", 38500, 42000},
		{"校准延迟", 158500, 160000},
	}
	text := "说话人 1：准备素材。选择音轨。\n说话人 2：校准延迟。校准延迟。"
	cues := alignTranscript(text, segments)
	chapters, explicit := transcriptChapters(text, captionTimeline{Cues: cues})
	if explicit || len(chapters) != 3 || chapters[1].Title != "校准延迟" || chapters[1].StartMS != 38500 || chapters[2].StartMS != 158500 ||
		chapters[2].TextOffset != utf16Len(strings.TrimSuffix(text, "校准延迟。")) {
		t.Fatal("停顿或重复原句定位错误", chapters)
	}
	if c, _ := transcriptChapters("准备素材。选择音轨。", captionTimeline{Cues: cues[:2]}); len(c) != 0 {
		t.Fatal("短片不应强行分章", c)
	}
	if c, _ := transcriptChapters(text, captionTimeline{}); len(c) != 0 {
		t.Fatal("旧稿不应猜测时间")
	}
}

func TestServerTranscriptChapterLabels(t *testing.T) {
	segments := []transcriptSegment{
		{"课程简介", 0, 1000}, {"步骤一 安装面板", 1250, 3000},
		{"检查版本", 3000, 38000}, {"Step 2: 导入配置", 45000, 48000},
	}
	text := "课程简介。步骤一 安装面板。检查版本。Step 2: 导入配置。"
	chapters, explicit := transcriptChapters(text, captionTimeline{Cues: alignTranscript(text, segments)})
	if !explicit || len(chapters) != 3 || chapters[0].Title != "课程简介" ||
		chapters[1].Title != "步骤一 安装面板" || chapters[2].Title != "Step 2: 导入配置" {
		t.Fatal("应保留开场并优先使用原文标题", chapters)
	}
}

func TestServerTranscriptChaptersPlatform(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	id := importCaptionFixture(t, f.rt.Lib, "视频教程", "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&share=private", "", "caption.zh.srt", biliCaptionFixture, false)
	res := f.postJSON(chapterPath, map[string]string{"itemId": id}, 200)
	chapters := res["chapters"].([]any)
	if len(chapters) != 2 || chapters[1].(map[string]any)["playbackUrl"] != "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&t=3723" {
		t.Fatal("平台章节链接错误", res)
	}
}
