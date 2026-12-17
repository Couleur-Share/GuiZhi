package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

const screenPath = "/api/transcripts/screen"
const correctScreenPath = screenPath + "/correct"

func TestScreenCorrection(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	ctx := context.Background()
	id, _ := seedRepeatedPassages(t, l, "video", "screen.webm")
	version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
	for anchor, frame := range map[int64]screenText{
		250:  {StartMS: 550, Text: "原始菜单"},
		950:  {StartMS: 950, Text: "Dockcr"},
		1250: {StartMS: 1300, Text: ""},
	} {
		if err := l.saveScreenText(ctx, id, version, anchor, frame); err != nil {
			t.Fatal(err)
		}
	}
	check := func(term string, at int64) {
		t.Helper()
		res := f.postJSON(transcriptSearchPath, map[string]any{"search": term, "screenOnly": true}, 200)
		if at == 0 && asInt(res["total"]) == 0 {
			return
		}
		if at == 0 || asInt(res["total"]) != 1 || asInt(res["entries"].([]any)[0].(map[string]any)["startMs"]) != at {
			t.Fatalf("画面搜索错误 %s %v", term, res)
		}
	}
	req := map[string]any{"itemId": id, "updatedAt": version, "anchorMs": 950, "startMs": 950, "expectedText": "Dockcr", "text": " Docker Desktop "}
	f.postJSON(correctScreenPath, req, 200)
	check("Docker", 950)
	check("Dockcr", 0)
	req["text"] = "stale"
	f.postJSON(correctScreenPath, req, 409)
	check("stale", 0)
	check("Docker", 950)
	req["expectedText"], req["text"] = "Docker Desktop", "容器管理"
	f.postJSON(correctScreenPath, req, 200)
	if err := l.initTranscriptIndex(ctx); err != nil {
		t.Fatal(err)
	}
	chapters := f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["chapters"].([]any)
	screen := chapters[0].(map[string]any)["screen"].(map[string]any)
	scene := screen["scenes"].([]any)[0].(map[string]any)
	if screen["text"] != "原始菜单" || scene["text"] != "容器管理" || scene["originalText"] != "Dockcr" {
		t.Fatal(screen)
	}
	check("Docker", 0)
	check("容器管理", 950)
	req["expectedText"], req["text"] = "容器管理", "Dockcr"
	// 模拟恢复最后一步失败，已写入的校正与全文索引必须一起回滚。
	if _, err := l.db.Execute(ctx, `CREATE TRIGGER fail_restore BEFORE DELETE ON server_frame_correction
 WHEN OLD.body='Dockcr' BEGIN SELECT RAISE(ABORT,'test rollback'); END`); err != nil {
		t.Fatal(err)
	}
	f.postJSON(correctScreenPath, req, 500)
	check("容器管理", 950)
	check("Dockcr", 0)
	if _, err := l.db.Execute(ctx, "DROP TRIGGER fail_restore"); err != nil {
		t.Fatal(err)
	}
	f.postJSON(correctScreenPath, req, 200)
	check("Dockcr", 950)
	check("容器管理", 0)
	if v2Count(t, l, "SELECT count(*) FROM server_frame_correction") != 0 {
		t.Fatal("恢复后仍有校正稿")
	}
	req["anchorMs"], req["startMs"], req["expectedText"], req["text"] = 1250, 1300, "", "补录"
	f.postJSON(correctScreenPath, req, 200)
	check("补录", 1300)
	req["expectedText"], req["text"] = "补录", ""
	f.postJSON(correctScreenPath, req, 200)
	check("补录", 0)
	req["anchorMs"], req["startMs"], req["expectedText"], req["text"] = 250, 550, "原始菜单", "设置\x01面板\nBearer test-only-value"
	req["updatedAt"] = version - 1
	f.postJSON(correctScreenPath, req, 409)
	req["updatedAt"], req["startMs"] = version, 551
	f.postJSON(correctScreenPath, req, 409)
	req["startMs"] = 550
	f.postJSON(correctScreenPath, req, 200)
	cached := f.postJSON(screenPath, map[string]any{"itemId": id, "updatedAt": version, "startMs": 250}, 200)
	if cached["text"] != "设置 面板\nBearer [已隐藏]" || cached["originalText"] != "原始菜单" {
		t.Fatal("章首未校正或未脱敏")
	}
	check("设置", 550)
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{Transcript: optStr("替换转写稿")}); err != nil {
		t.Fatal(err)
	}
	if v2Count(t, l, "SELECT count(*) FROM server_frame_correction") != 0 {
		t.Fatal("时间轴失效后校正稿未清理")
	}
	check("设置", 0)
}

func TestScreenSearch(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	id, _ := seedRepeatedPassages(t, l, "video", "screen.webm")
	ctx := context.Background()
	for i := range 7 {
		row, err := l.db.Execute(ctx, "INSERT INTO server_frame_text(item_id,chapter_ms,frame_ms,body) VALUES(?,?,?,?)", id, i*1000+250, i*1000+550, "连接超时 Docker ERR_TIMEOUT")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = l.db.Execute(ctx, "INSERT INTO server_frame_fts(rowid,item_id,body) VALUES(?,?,?)", row.LastInsertID, id, SegmentTextForFts("连接超时 Docker ERR_TIMEOUT")); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.initTranscriptIndex(ctx); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"连接超时", "docker", "ERR_TIMEOUT"} {
		req := map[string]any{"search": term, "screenOnly": true}
		page := f.postJSON(transcriptSearchPath, req, 200)
		if asInt(page["total"]) != 1 {
			t.Fatal("画面命中缺失", page)
		}
		e := page["entries"].([]any)[0].(map[string]any)
		if e["matchKind"] != "screen" || asInt(e["passageCount"]) != 7 || len(e["passages"].([]any)) != 5 || asInt(e["startMs"]) != 550 {
			t.Fatal("画面分组错误", e)
		}
		req["transcriptItemId"], req["passageOffset"] = id, 5
		next := f.postJSON(transcriptSearchPath, req, 200)["entries"].([]any)[0].(map[string]any)
		if len(next["passages"].([]any)) != 2 || asInt(next["startMs"]) != 5550 {
			t.Fatal("画面翻页错误", next)
		}
	}
	for _, q := range []map[string]any{{"search": "docker"}, {"search": "docker", "screenOnly": true, "scope": "favorites"}} {
		if res := f.postJSON(transcriptSearchPath, q, 200); asInt(res["total"]) != 0 {
			t.Fatal("画面检索越界", res)
		}
	}
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
	for _, path := range []string{screenPath, correctScreenPath, transcriptSearchPath} {
		if status := srvStatus(f.do("POST", path, str(device["token"]), nil)); status != http.StatusForbidden {
			t.Fatal("设备越权", status)
		}
	}
	f.postJSON(screenPath, map[string]any{"itemId": id, "updatedAt": 1, "startMs": 250}, 404)
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{Content: optStr("[新视频](local-video://other.webm)")}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"server_frame_text", "server_frame_fts"} {
		if v2Count(t, l, "SELECT COUNT(*) FROM "+table) != 0 {
			t.Fatal("更换附件后仍保留画面", table)
		}
	}
}

func screenTestFont(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("未安装 FFmpeg")
	}
	font := "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
	if runtime.GOOS == "windows" {
		font = "C:/Windows/Fonts/arial.ttf"
	} else if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("未安装本地 OCR")
	}
	if _, err := os.Stat(font); err != nil {
		t.Skip("未安装测试字体")
	}
	if runtime.GOOS == "windows" {
		font = `C\:/Windows/Fonts/arial.ttf`
	}
	return font
}

func TestScreenOCRLocal(t *testing.T) {
	font := screenTestFont(t)
	f := newServerFixture(t, testMasterKey, "", nil)
	path := filepath.Join(f.rt.Paths.VideosDir(), "screen.webm")
	cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=white:size=1024x576:rate=20:duration=1", "-vf", "drawtext=fontfile='"+font+"':text='Docker Desktop':fontsize=80:fontcolor=black:x=90:y=180:enable='gte(t,0.5)'", "-c:v", "libvpx", "-threads", "1", path)
	hideChildWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成视频失败 %v %s", err, out)
	}
	id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", "screen.webm")
	req := map[string]any{"itemId": id, "startMs": 250}
	req["updatedAt"] = f.postJSON(chapterPath, req, 200)["updatedAt"]
	got := f.postJSON(screenPath, req, 200)
	if asInt(got["startMs"]) < 500 || asInt(got["startMs"]) >= 950 {
		t.Fatal("识别帧时间超出范围", got)
	}
	if page := f.postJSON(transcriptSearchPath, map[string]any{"search": "Docker", "screenOnly": true}, 200); asInt(page["total"]) != 1 {
		t.Fatal("未搜到画面文字", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if saved := f.postJSON(screenPath, req, 200); saved["text"] != got["text"] {
		t.Fatal("未复用结果")
	}
	if _, err := f.rt.Lib.knowledgeUpdate(context.Background(), id, UpdateInput{Transcript: optStr("新转写")}); err != nil {
		t.Fatal(err)
	}
	if v2Count(t, f.rt.Lib, "SELECT COUNT(*) FROM server_frame_fts") != 0 {
		t.Fatal("未清除旧识别结果")
	}
}
