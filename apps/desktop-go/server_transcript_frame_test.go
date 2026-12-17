package main

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const framePath = "/api/transcripts/frame"

func TestChapterFrameWindow(t *testing.T) {
	cues := []transcriptCue{
		{StartMS: 0, EndMS: 9000},
		{StartMS: 4000, EndMS: 4500},
		{StartMS: 4000, EndMS: 6000},
		{StartMS: 4900, EndMS: 5020},
	}
	for start, want := range map[int64]int64{0: 2000, 4000: 900, 4900: 120, 4901: 0, 9900: 0} {
		if got := chapterFrameWindow(cues, start); got != want {
			t.Errorf("起点 %d 的候选范围为 %d 毫秒，期望 %d", start, got, want)
		}
	}
}

func TestServerTranscriptFrameSelection(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("本机未安装 FFmpeg，跳过实际解码")
	}
	f := newServerFixture(t, testMasterKey, "", nil)
	path := filepath.Join(f.rt.Paths.VideosDir(), "screen.mp4")
	// 每秒的 250–950ms 是一个片段。用深色网格模拟界面，依次加入黑场、模糊、
	// 短暂反色、整段黑场、白场，最后一段仅余一帧。第 4 段结束时立刻恢复网格。
	filter := "drawgrid=w=32:h=32:t=4:c=white," +
		"drawbox=c=black:t=fill:enable='lt(t,0.50)+between(t,3,3.94)'," +
		"gblur=sigma=9:enable='between(t,1,1.50)'," +
		"negate=enable='between(t,2.25,2.35)'," +
		"drawbox=c=white:t=fill:enable='between(t,4.25,4.50)'"
	cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi",
		"-i", "color=black:size=384x216:rate=20:duration=5.30", "-vf", filter,
		"-c:v", "mpeg4", "-threads", "1", path)
	hideChildWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("合成视频失败：%v %s", err, out)
	}
	id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", "screen.mp4")
	req := map[string]any{"itemId": id}
	req["updatedAt"] = f.postJSON(chapterPath, req, 200)["updatedAt"]
	for i, name := range []string{"黑场", "模糊", "反色闪屏", "不跨段", "白场", "尾帧"} {
		t.Run(name, func(t *testing.T) {
			req["startMs"] = i*1000 + 250
			resp := f.postJSONRaw(framePath, req)
			data := []byte(srvBody(t, resp))
			if resp.StatusCode != 200 || bytes.Count(data, []byte{0xff, 0xd9}) != 1 {
				t.Fatalf("应仅返回一张 JPEG，状态码 %d", resp.StatusCode)
			}
			img, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			line, _, _, _ := img.At(1, 16).RGBA()
			bg, _, _, _ := img.At(16, 16).RGBA()
			if bg > 32*257 || (i == 3 && line > 32*257) || (i != 3 && line < 220*257) {
				t.Errorf("取帧不符，网格线 %d，背景 %d", line/257, bg/257)
			}
		})
	}
}

func TestServerTranscriptFrame(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("本机未安装 FFmpeg，跳过实际解码")
	}
	for _, media := range []struct{ name, codec string }{{"sample.webm", "libvpx"}, {"sample.mp4", "mpeg4"}} {
		t.Run(media.name, func(t *testing.T) {
			f := newServerFixture(t, testMasterKey, "", nil)
			path := filepath.Join(f.rt.Paths.VideosDir(), media.name)
			// 第 1 秒由红变蓝，检查返回的实际像素，避免所有章节复用同一个封面。
			cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi",
				"-i", "color=red:size=480x270:rate=12:duration=2", "-vf", "drawbox=color=blue:t=fill:enable='gte(t,1)'",
				"-c:v", media.codec, "-threads", "1", path)
			hideChildWindow(cmd)
			if err := cmd.Run(); err != nil {
				t.Fatal("生成合成视频失败", err)
			}
			id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", media.name)
			req := map[string]any{"itemId": id}
			req["updatedAt"] = f.postJSON(chapterPath, req, 200)["updatedAt"]
			for _, start := range []int{250, 1250} {
				req["startMs"] = start
				resp := f.postJSONRaw(framePath, req)
				body := srvBody(t, resp)
				if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
					t.Fatal("未取得私有章节预览", resp.StatusCode)
				}
				img, err := jpeg.Decode(strings.NewReader(body))
				if err != nil || img.Bounds().Dx() != 384 || img.Bounds().Dy() != 216 {
					t.Fatal("缩略图尺寸或编码错误", err)
				}
				r, _, b, _ := img.At(100, 100).RGBA()
				if start == 250 && r <= b || start == 1250 && b <= r {
					t.Fatal("章节画面未随时间切换", start, r, b)
				}
			}
			req["startMs"] = 5250
			f.postJSON(framePath, req, 422)
		})
	}
}

func TestServerTranscriptFrameAccess(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", "private.webm")
	req := map[string]any{"itemId": id}
	req["updatedAt"] = f.postJSON(chapterPath, req, 200)["updatedAt"]
	f.postJSON(framePath, req, 400)
	req["startMs"] = 250
	f.postJSON(framePath, req, 404)
	if err := os.WriteFile(filepath.Join(f.rt.Paths.VideosDir(), "private.webm"), []byte("无效视频"), 0600); err != nil {
		t.Fatal(err)
	}
	req["startMs"] = 251
	f.postJSON(framePath, req, 404)
	req["startMs"], req["updatedAt"] = 250, 1
	f.postJSON(framePath, req, 404)
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
	if status := srvStatus(f.do("POST", framePath, str(device["token"]), nil)); status != http.StatusForbidden {
		t.Fatal("设备令牌不能抽帧", status)
	}
}
