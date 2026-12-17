package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const askFramePath = "/api/ask/frame"
const previewFramePath = askFramePath + "/preview"

// 本机模拟视觉模型。请求只能进入本测试的临时上游。
func setupFrameModel(t *testing.T, f *serverFixture, handle http.HandlerFunc) map[string]any {
	mock := httptest.NewServer(handle)
	t.Cleanup(mock.Close)
	handler := f.rt.Bridge.handlers[chAIHTTPRequest]
	f.rt.Bridge.handlers[chAIHTTPRequest] = func(ctx context.Context, args []json.RawMessage) (any, error) {
		switch decodeAIRequest(args).URL {
		case mock.URL + "/v1/chat/completions", mock.URL + "/v1beta/openai/chat/completions", mock.URL + "/v1/messages":
			return handler(ctx, args)
		default:
			return nil, errAIRestricted
		}
	}
	config := workerSettings(mock.URL, false)
	config["backgroundTasksEnabled"] = false
	model := config["aiModels"].([]any)[0].(map[string]any)
	model["capabilities"] = map[string]any{"vision": true, "chat": true}
	model["model"] = "vision-test"
	config["modelRouteDefaults"] = map[string]any{"visionText": "m1"}
	f.postJSON("/api/rpc/settings:set", []any{config}, 200)
	return config
}

func newFrameQuestionFixture(t *testing.T) (*serverFixture, string, any) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("未安装 FFmpeg")
	}
	f := newServerFixture(t, testMasterKey, "", nil)
	file := "local-test.webm"
	cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=red:size=480x270:rate=20:duration=2", "-vf", "drawbox=color=blue:t=fill:enable='gte(t,1)'", "-c:v", "libvpx", "-threads", "1", filepath.Join(f.rt.Paths.VideosDir(), file))
	hideChildWindow(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	content := optStr("private-note [视频](local-video://" + file + ")")
	id := v2CreateItem(t, f.rt.Lib, CreateInput{Title: optStr("private-title"), Content: content, ItemType: optStr("video")})
	version := f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"]
	return f, id, version
}

func TestServerAskFrame(t *testing.T) {
	f, id, version := newFrameQuestionFixture(t)
	req := map[string]any{"itemId": id, "updatedAt": version, "atMs": 1234}
	f.postJSON(previewFramePath, req, 503)
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "采集"}, 201)
	for _, path := range []string{previewFramePath, askFramePath} {
		if srvStatus(f.do("POST", path, str(device["token"]), nil)) != 403 {
			t.Fatal("设备越权")
		}
	}
	var calls atomic.Int32
	captured := make(chan string, 1)
	config := setupFrameModel(t, f, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			http.Error(w, "private-error "+testAIKeyPlain, 500)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		captured <- r.URL.Path + " " + string(data)
		if r.URL.Path == "/v1/messages" {
			respondJSON(w, 200, map[string]any{"content": []any{map[string]string{"type": "text", "text": "蓝色"}}})
			return
		}
		respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "蓝色 " + testAIKeyPlain}}}, "usage": map[string]any{"prompt_tokens": 87, "completion_tokens": 3}})
	})
	preview := f.postJSON(previewFramePath, req, 200)
	b, err := base64.StdEncoding.DecodeString(str(preview["image"]))
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	red, _, blue, _ := img.At(100, 100).RGBA()
	if red >= blue || asInt(preview["startMs"]) != 1250 || preview["model"] != "vision-test" || !strings.HasPrefix(str(preview["host"]), "127.0.0.1:") || preview["billingMode"] != "usage_only" {
		t.Fatal("选帧、模型或计费口径错误", preview["startMs"], preview["billingMode"])
	}
	req["question"] = "是什么颜色？"
	f.postJSON(askFramePath, req, 400)
	req["preview"] = preview["preview"]
	req["atMs"] = 500
	f.postJSON(askFramePath, req, 409)
	req["atMs"] = 1234
	req["updatedAt"] = 1
	f.postJSON(askFramePath, req, 409)
	req["updatedAt"] = version
	if calls.Load() != 0 {
		t.Fatal("预览或校验失败时不应调用模型")
	}
	result := f.postJSON(askFramePath, req, 200)
	if result["answer"] != "蓝色 ***" || result["startMs"] != preview["startMs"] || calls.Load() != 1 {
		t.Fatal("回答、时间或计数不符")
	}
	body := <-captured
	if strings.Count(body, "data:image/jpeg;base64,") != 1 || !strings.Contains(body, str(preview["image"])) || !strings.Contains(body, "是什么颜色") || strings.Contains(body, "private-") || strings.Contains(body, "local-test.webm") {
		t.Fatal("发送范围错误")
	}
	failure := f.postJSON(askFramePath, req, 502)
	srvMustNotContain(t, "模型错误", str(failure["error"]), testAIKeyPlain, "private-error")
	// 改协议后旧预览必须失效。重新确认后才允许向同一个本机模拟服务发图。
	for protocol, path := range map[string]string{"gemini": "/v1beta/openai/chat/completions", "anthropic": "/v1/messages"} {
		for _, field := range []string{"aiModels", "aiProviders"} {
			config[field].([]any)[0].(map[string]any)["apiProtocol"] = protocol
		}
		f.postJSON("/api/rpc/settings:set", []any{config}, 200)
		f.postJSON(askFramePath, req, 409)
		next := f.postJSON(previewFramePath, req, 200)
		req["preview"] = next["preview"]
		answer := f.postJSON(askFramePath, req, 200)
		raw := <-captured
		if !strings.HasPrefix(raw, path+" ") || !strings.Contains(raw, str(next["image"])) || !strings.Contains(raw, "是什么颜色") || !strings.HasPrefix(str(answer["answer"]), "蓝色") {
			t.Fatal(protocol, "视觉问答请求或响应错误")
		}
		if protocol == "anthropic" && !strings.Contains(raw, `"media_type":"image/jpeg"`) || protocol == "gemini" && !strings.Contains(raw, "data:image/jpeg;base64,") {
			t.Fatal(protocol, "错误的图片格式")
		}
	}
	req["compareAtMs"] = 0
	other := v2CreateItem(t, f.rt.Lib, CreateInput{Title: optStr("共享附件"), Content: optStr("[视频](local-video://local-test.webm)"), ItemType: optStr("video")})
	if err := f.rt.Lib.saveRule(context.Background(), policyRequest{Kind: "item", ID: other, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	f.postJSON(askFramePath, req, 403)
	if err := f.rt.Lib.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	f.postJSON(previewFramePath, req, 403)
	delete(req, "compareAtMs")
	f.postJSON(previewFramePath, req, 403)
	if calls.Load() != 4 {
		t.Fatal("隐私限制后仍有请求或发生自动重试", calls.Load())
	}
	// 区分帧提问与帧索引：帧提问不进预算账本，只按实际发出次数记入独立用量统计（3 成功 + 1 失败 = 4）。
	if v2Count(t, f.rt.Lib, "SELECT count(*) FROM server_ai_attempts") != 0 {
		t.Fatal("帧提问不应写入项目预算账本")
	}
	if v2Count(t, f.rt.Lib, "SELECT COALESCE(SUM(calls),0) FROM ai_usage_daily WHERE scenario='qa' AND model='vision-test'") != 4 ||
		v2Count(t, f.rt.Lib, "SELECT COALESCE(SUM(failed_calls),0) FROM ai_usage_daily WHERE scenario='qa' AND model='vision-test'") != 1 {
		t.Fatal("帧提问独立用量统计与实际外发次数不符")
	}
}

func TestServerAskFramePair(t *testing.T) {
	f, id, version := newFrameQuestionFixture(t)
	var calls atomic.Int32
	var captured atomic.Value
	config := setupFrameModel(t, f, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		captured.Store(string(body))
		if r.URL.Path == "/v1/messages" {
			respondJSON(w, 200, map[string]any{"content": []any{map[string]string{"type": "text", "text": "红变蓝"}}})
			return
		}
		respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "红变蓝"}}}})
	})
	req := map[string]any{"itemId": id, "updatedAt": version, "atMs": 1234, "question": "哪里变了？"}
	single := f.postJSON(previewFramePath, req, 200)
	for _, ms := range []int{-1, 1234} {
		req["compareAtMs"] = ms
		f.postJSON(previewFramePath, req, 400)
	}
	req["compareAtMs"] = 1240
	f.postJSON(previewFramePath, req, 422)
	req["compareAtMs"] = 0
	req["preview"] = single["preview"]
	f.postJSON(askFramePath, req, 409)
	pair := f.postJSON(previewFramePath, req, 200)
	req["preview"] = pair["preview"]
	req["atMs"] = 1450
	f.postJSON(askFramePath, req, 409)
	req["atMs"], req["compareAtMs"] = 1234, 500
	f.postJSON(askFramePath, req, 409)
	delete(req, "compareAtMs")
	f.postJSON(askFramePath, req, 409)
	if calls.Load() != 0 {
		t.Fatal("无效预览触发了模型调用")
	}
	req["compareAtMs"] = 0
	for i, protocol := range []string{"openai", "gemini", "anthropic"} {
		for _, field := range []string{"aiModels", "aiProviders"} {
			config[field].([]any)[0].(map[string]any)["apiProtocol"] = protocol
		}
		f.postJSON("/api/rpc/settings:set", []any{config}, 200)
		p := f.postJSON(previewFramePath, req, 200)
		second := p["second"].(map[string]any)
		if asInt(p["startMs"]) != 0 || asInt(second["startMs"]) != 1250 || second["image"] != single["image"] || second["image"] == p["image"] {
			t.Fatal("逆序选帧的预览有误")
		}
		req["preview"] = p["preview"]
		res := f.postJSON(askFramePath, req, 200)
		if res["answer"] != "红变蓝" || res["startMs"] != p["startMs"] || res["secondStartMs"] != second["startMs"] || calls.Load() != int32(i+1) {
			t.Fatal(protocol, "双帧问答响应或请求次数有误")
		}
		raw := captured.Load().(string)
		first, last := strings.Index(raw, str(p["image"])), strings.Index(raw, str(second["image"]))
		if first < 0 || last <= first || strings.Count(raw, "image/jpeg") != 2 || !strings.Contains(raw, "哪里变了？") || strings.Contains(raw, "private-") || strings.Contains(raw, "local-test.webm") {
			t.Fatal(protocol, "双帧顺序或发送范围错误")
		}
	}
}
