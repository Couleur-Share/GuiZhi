package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const ytCaptionFixture = "WEBVTT\r\nKind: captions\r\n\r\nintro\r\n00:00.000 --> 00:02.500\r\n准备素材\r\n\r\n01:05.750 --> 01:09.100 align:start position:0%\r\n准备素材\r\n<c>同步波形</c>和画面"
const biliCaptionFixture = "1\n00:00:00,000 --> 00:00:02,300\n准备素材\n\n2\n01:02:03,875 --> 01:02:07,000\n同步波形和画面"

// 只替换 yt-dlp 命令，串起真实的字幕选择、清洗、视频采集与入库。
func importCaptionFixture(t *testing.T, l *Library, title, input, webpage, file, raw string, automatic bool) string {
	t.Helper()
	ctx := context.Background()
	meta, err := json.Marshal(map[string]string{"title": title, "webpage_url": webpage})
	if err != nil {
		t.Fatal(err)
	}
	deps := videoTestDeps(string(meta))
	deps.getPlatformCaptions = nil
	deps.getTranscriptionConfig = func() *transcriptionModelConfig { return nil }
	deps.run = func(_ context.Context, _ string, args []string, _ time.Duration) (string, error) {
		if slices.Contains(args, "--dump-json") {
			return string(meta), nil
		}
		if !slices.Contains(args, "--write-subs") || vgDirOf(args) == "" {
			t.Fatal("不应下载音轨或执行其他命令")
		}
		if automatic && !slices.Contains(args, "--write-auto-subs") {
			return "", nil
		}
		return "", os.WriteFile(filepath.Join(vgDirOf(args), file), []byte(raw), 0600)
	}
	ex, err := l.extractVideoURL(ctx, input, detectVideoPlatform(input), deps)
	if err != nil || ex.Transcript == nil || *ex.Transcript != "准备素材\n同步波形和画面" {
		t.Fatalf("字幕清洗失败 %+v %v", ex, err)
	}
	id, err := l.importSaveItem(ctx, importSaveParams{extracted: ex, task: map[string]any{"sourceKind": "url", "sourceInput": input}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestServerTranscriptPlatformCaptions(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx := context.Background()
	yt := importCaptionFixture(t, l, "视频课程", "https://youtu.be/abcdefghijk?t=88&si=private", "https://www.youtube.com/watch?v=abcdefghijk", "caption.en-orig.vtt", ytCaptionFixture, true)
	bili := importCaptionFixture(t, l, "分集课程", "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&t=90&spm_id_from=private", "https://www.bilibili.com/video/BV1xx411c7mD", "caption.zh.srt", biliCaptionFixture, false)
	if err := l.initTranscriptIndex(ctx); err != nil {
		t.Fatal(err)
	}
	search := func(term string) map[string]map[string]any {
		t.Helper()
		result := f.postJSON(transcriptSearchPath, map[string]string{"search": term}, 200)
		hits := map[string]map[string]any{}
		for _, e := range result["entries"].([]any) {
			hit := e.(map[string]any)
			hits[str(hit["id"])] = hit
		}
		return hits
	}
	hits := search("同步波形")
	const ytURL = "https://www.youtube.com/watch?v=abcdefghijk&t=65s"
	const biliURL = "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&t=3723"
	if len(hits) != 2 || hits[yt]["playbackUrl"] != ytURL || hits[yt]["startMs"] != 65750.0 || hits[yt]["endMs"] != 69100.0 ||
		hits[bili]["playbackUrl"] != biliURL || hits[bili]["startMs"] != 3723875.0 || hits[bili]["endMs"] != 3727000.0 {
		t.Fatal("平台定位错误", hits)
	}
	untimed := importCaptionFixture(t, l, "异常字幕", "https://youtu.be/fghijklmnoP", "", "caption.zh.vtt", "00:70.000 --> 00:73.000\n准备素材\n同步波形和画面", false)
	hits = search("同步波形")
	if hit := hits[untimed]; hit == nil || hit["playbackUrl"] != nil || hit["startMs"] != nil {
		t.Fatal("异常字幕应能检索，且不提供跳转", hit)
	}
	passages := search("素材 波形")[bili]["passages"].([]any)
	if len(passages) != 2 || passages[0].(map[string]any)["playbackUrl"] != "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&t=0" || passages[1].(map[string]any)["playbackUrl"] != biliURL {
		t.Fatal("同一分 P 的两个片段需要独立的时间链接", passages)
	}
	if search("准备素材")[yt]["startMs"] != 0.0 {
		t.Fatal("滚动字幕应指向首次出现的位置")
	}
	dir := t.TempDir()
	mcp := &remoteMCPEnv{t: t, lib: l, dir: dir, h: newRemoteMCPHandler(l, dir, nil), tokens: mcpTokensFor(dir)}
	result := structured(t, mcp.call(mcp.token(scopeAll, false), "search_knowledge", map[string]any{"query": "同步波形", "mode": "transcript"}))
	entries := result["entries"].([]any)
	if len(entries) != 3 {
		t.Fatal("MCP 结果数量错误")
	}
	for _, raw := range entries {
		e := raw.(map[string]any)
		if e["playbackUrl"] != hits[str(e["id"])]["playbackUrl"] {
			t.Fatal("MCP 与 Web 链接不一致")
		}
	}
	for _, step := range []struct {
		text string
		link any
	}{{"准备素材。同步波形，和画面！", ytURL}, {"重新讲解同步波形", nil}} {
		if _, err := l.knowledgeUpdate(ctx, yt, UpdateInput{Transcript: optStr(step.text)}); err != nil {
			t.Fatal(err)
		}
		if hit := search("同步波形")[yt]; hit == nil || hit["playbackUrl"] != step.link || (step.link == nil && hit["startMs"] != nil) {
			t.Fatal("编辑后时间轴状态错误", hit)
		}
	}
}

func TestServerTranscriptCaptionBoundaries(t *testing.T) {
	text, segs := parseCaptionSegments(ytCaptionFixture)
	for _, tc := range []struct{ raw, webpage, want string }{
		{"https://www.youtube.com/shorts/abcdefghijk?si=private", "", "https://www.youtube.com/watch?v=abcdefghijk&t=0s"},
		{"https://m.youtube.com/watch?list=demo&v=abcdefghijk#t=9", "", "https://www.youtube.com/watch?v=abcdefghijk&t=0s"},
		{"https://b23.tv/abc", "https://www.bilibili.com/video/av12345?p=2", "https://www.bilibili.com/video/av12345/?p=2&t=0"},
		{"https://notyoutube.com/watch?v=abcdefghijk", "", ""},
		{"https://youtube.com.example/watch?v=abcdefghijk", "", ""},
		{"https://www.bilibili.com/video/BV1xx411c7mD?p=oops", "", ""},
		{"javascript:alert(1)", "", ""},
	} {
		got := ""
		if timeline := newCaptionTimeline(tc.raw, tc.webpage, text, segs); timeline != nil {
			got = timeline.playbackURL(0)
		}
		if got != tc.want {
			t.Errorf("%s 定位错误 %q", tc.raw, got)
		}
	}
	for _, raw := range []string{"只有文字", "00:03.000 --> 00:01.000\n只有文字", "00:77.000 --> 00:80.000\n只有文字", "坏时间 --> 00:03.000\n只有文字", ytCaptionFixture + "\n\n00:03.000 --> 00:04.000\n倒序"} {
		if text, segments := parseCaptionSegments(raw); text == "" || len(segments) != 0 {
			t.Errorf("异常字幕应只保留文字 %q", raw)
		}
	}
}
