package main

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestScreenSceneChanges(t *testing.T) {
	base := bytes.Repeat([]byte{50}, scenePixels)
	change := func(size int, value byte) []byte {
		b := bytes.Clone(base)
		for i := 0; i < size; i++ {
			b[i] = value
		}
		return b
	}
	cursor, flash, code, noise := change(12, 220), change(scenePixels, 240), change(97, 210), change(scenePixels, 62)
	data := bytes.Join([][]byte{base, noise, cursor, flash, base, code, code, code, flash, code, base, base}, nil)
	if got := sceneCandidates(data); !slices.Equal(got, []int{6, 11}) {
		t.Fatal("闪屏、光标或局部变化过滤有误", got)
	}
}

func TestScreenTutorialFractionalFrame(t *testing.T) {
	font := screenTestFont(t)
	f := newServerFixture(t, testMasterKey, "", nil)
	file := "single-frame.mp4"
	// 第 13 帧位于 541.667 毫秒，向上取整到 542 毫秒会取到下一张白屏。
	filter := "drawtext=fontfile='" + font + "':text='Docker':fontsize=80:fontcolor=black:x=90:y=180:enable='eq(n,13)'"
	cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=white:size=1024x576:rate=24:duration=1", "-vf", filter, "-c:v", "mpeg4", "-threads", "1", filepath.Join(f.rt.Paths.VideosDir(), file))
	hideChildWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("合成视频失败 %v %s", err, out)
	}
	id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", file)
	req := map[string]any{"itemId": id, "startMs": 250}
	req["updatedAt"] = f.postJSON(chapterPath, req, 200)["updatedAt"]
	got := f.postJSON(screenPath, req, 200)
	if asInt(got["startMs"]) != 541 || str(got["text"]) == "" {
		t.Fatal("识别帧时间错误", got)
	}
	req["screenFrame"], req["startMs"] = true, got["startMs"]
	resp := f.postJSONRaw(framePath, req)
	text, err := recognizeScreen(context.Background(), []byte(srvBody(t, resp)))
	if err != nil || resp.StatusCode != 200 || text != str(got["text"]) {
		t.Fatal("按识别时间取图未还原文字", err, text)
	}
}

func TestScreenSceneIndex(t *testing.T) {
	font := screenTestFont(t)
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	file := "slides.webm"
	// 页面中途追加命令，短暂恢复原页又回到相同界面。最后一次换页横跨 15 秒分段点。
	filter := "drawtext=fontfile='" + font + "':text='Terminal':fontsize=56:fontcolor=black:x=90:y=110:enable='lt(t,14.5)'," +
		"drawtext=fontfile='" + font + "':text='ipconfig':fontsize=62:fontcolor=black:x=90:y=270:enable='between(t,3,6)+between(t,9,14.4)'," +
		"drawtext=fontfile='" + font + "':text='Docker Desktop':fontsize=64:fontcolor=black:x=90:y=180:enable='between(t,14.5,17.9)'," +
		"drawtext=fontfile='" + font + "':text='Browser':fontsize=68:fontcolor=black:x=90:y=160:enable='gte(t,18)'"
	cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=white:size=1024x576:rate=10:duration=20", "-vf", filter, "-c:v", "libvpx", "-deadline", "realtime", "-threads", "1", filepath.Join(f.rt.Paths.VideosDir(), file))
	hideChildWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("合成视频失败 %v %s", err, out)
	}
	ctx := context.Background()
	id := v2CreateItem(t, l, CreateInput{Title: optStr("操作课"), ItemType: optStr("video"), Content: optStr("[录像](local-video://" + file + ")")})
	a, b := "第一章 基础操作。", "第二章 查看结果。"
	segments := []transcriptSegment{{a, 0, 1900}, {b, 18000, 20000}}
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{Transcript: optStr(a + b), timing: &transcriptTiming{asset: file, cues: alignTranscript(a+b, segments)}}); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{"itemId": id, "startMs": 0, "scanScenes": true}
	req["updatedAt"] = f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"]
	f.postJSON(screenPath, req, 409)
	req["scanScenes"] = false
	primary := f.postJSON(screenPath, req, 200)
	f.postJSON(correctScreenPath, map[string]any{"itemId": id, "updatedAt": req["updatedAt"],
		"anchorMs": 0, "startMs": primary["startMs"], "expectedText": primary["text"], "text": "终端窗口"}, 200)
	req["scanScenes"] = true
	first := f.postJSON(screenPath, req, 200)
	if first["text"] != "终端窗口" || first["originalText"] != primary["text"] || first["scanned"] != false || len(first["scenes"].([]any)) != 1 {
		t.Fatal("首段去重或断点有误", first)
	}
	if err := l.initTranscriptIndex(ctx); err != nil {
		t.Fatal(err)
	}
	second := f.postJSON(screenPath, req, 200)
	if second["scanned"] != true || len(second["scenes"].([]any)) != 2 {
		t.Fatal("未捕获跨段场景", second)
	}
	imageReq := map[string]any{"itemId": id, "updatedAt": req["updatedAt"], "screenFrame": true, "startMs": 18000}
	f.postJSON(framePath, imageReq, 404) // 有转写但未识别的时间也不允许。
	imageReq["startMs"] = 3201
	f.postJSON(framePath, imageReq, 404)
	var last []byte
	for _, entry := range append([]any{second}, second["scenes"].([]any)...) {
		at := entry.(map[string]any)["startMs"]
		imageReq["startMs"] = at
		resp := f.postJSONRaw(framePath, imageReq)
		data := []byte(srvBody(t, resp))
		if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "private, no-store" ||
			!bytes.HasPrefix(data, []byte{0xff, 0xd8}) || bytes.Equal(data, last) {
			t.Fatal("教程取图失败或画面重复", at, resp.StatusCode)
		}
		last = data
	}
	f.postJSON(screenPath, imageReq, 400)
	imageReq["updatedAt"] = 0
	f.postJSON(framePath, imageReq, 404)
	for term, earliest := range map[string]int64{"ipconfig": 3000, "Docker": 14500} {
		page := f.postJSON(transcriptSearchPath, map[string]any{"search": term, "screenOnly": true}, 200)
		if asInt(page["total"]) != 1 {
			t.Fatal("未找到画面文字", term, second)
		}
		hit := page["entries"].([]any)[0].(map[string]any)
		at := asInt(hit["startMs"])
		if asInt(hit["passageCount"]) != 1 || at < earliest || at > earliest+1200 {
			t.Fatal("重复命中或时间不符", hit)
		}
	}
	// 模拟前面的帧处理失败、后面的帧已经保存。重新补扫后的结果仍应按时间排列。
	if _, err := l.db.Execute(ctx, "DELETE FROM server_scene_progress WHERE item_id=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.Execute(ctx, "DELETE FROM server_frame_text WHERE item_id=? AND chapter_ms BETWEEN 1 AND 14000", id); err != nil {
		t.Fatal(err)
	}
	retry := f.postJSON(screenPath, req, 200)["scenes"].([]any)
	if len(retry) != 2 || asInt(retry[0].(map[string]any)["startMs"]) >= asInt(retry[1].(map[string]any)["startMs"]) {
		t.Fatal("重试后场景顺序不正确", retry)
	}
	f.postJSON(screenPath, req, 200)
	f.postJSON(screenPath, req, 200)
	outline := f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["chapters"].([]any)
	screen := outline[0].(map[string]any)["screen"].(map[string]any)
	if screen["scanned"] != true || len(screen["scenes"].([]any)) != 2 || outline[1].(map[string]any)["screen"] != nil {
		t.Fatal("跨章或重载丢失", outline)
	}
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{Transcript: optStr("不同的转写稿")}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"server_scene_progress", "server_frame_text", "server_frame_fts"} {
		if v2Count(t, l, "SELECT COUNT(*) FROM "+table) != 0 {
			t.Fatal("旧索引未清除", table)
		}
	}
}
