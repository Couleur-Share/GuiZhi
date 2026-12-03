package main

// 服务端独立转写 Sidecar（guizhi-asr）接入回归：启动时自动登记且保护用户路由、settings:set 并发写安全、
// 转写频道的权限与 SSRF 拨号守卫、缺文字稿的抖音视频经客户端重采原地补齐。
// Server local-ASR sidecar wiring: auto-register, concurrent config writes, channel guards, transcript backfill.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const mockASRText = "本地转写测试文字稿"

// mockASR 是 OpenAI 兼容的假转写 Sidecar：/v1/models 200，/v1/audio/transcriptions 返回固定文字稿。
type mockASR struct {
	*httptest.Server
	calls       atomic.Int32
	lastDiarize atomic.Value // string
}

func newMockASR(t *testing.T) *mockASR {
	t.Helper()
	m := &mockASR{}
	m.lastDiarize.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"sensevoice"}]}`))
	})
	mux.HandleFunc("/v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		m.calls.Add(1)
		if err := r.ParseMultipartForm(32 << 20); err == nil {
			m.lastDiarize.Store(r.FormValue("diarize"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"` + mockASRText + `"}`))
	})
	m.Server = httptest.NewServer(mux)
	t.Cleanup(m.Close)
	return m
}

func TestServerASRNormalizeURL(t *testing.T) {
	ok := map[string]string{
		"":                             "",
		"   ":                          "",
		"http://guizhi-asr:8620":       "http://guizhi-asr:8620/v1",
		"http://guizhi-asr:8620/":      "http://guizhi-asr:8620/v1",
		"http://guizhi-asr:8620/v1/":   "http://guizhi-asr:8620/v1",
		" https://asr.internal/v1 ":    "https://asr.internal/v1",
		"http://127.0.0.1:8620/custom": "http://127.0.0.1:8620/custom",
	}
	for in, want := range ok {
		if got, err := normalizeLocalASRURL(in); err != nil || got != want {
			t.Errorf("normalizeLocalASRURL(%q) = %q, %v；期望 %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://x/v1", "http://", "http://169.254.169.254/v1", "http://0.0.0.0:8620", "http://[fe80::1]/v1", "not a url"} {
		if got, err := normalizeLocalASRURL(bad); err == nil {
			t.Errorf("normalizeLocalASRURL(%q) 应报错，得到 %q", bad, got)
		}
	}
}

func bootASRTestRuntime(t *testing.T, dir string) *serverRuntime {
	t.Helper()
	box, err := newSecretBox(testMasterKey)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := bootServerLibrary(context.Background(), dir, box)
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// 首次启动自动登记 provider / model 并接上空置的 audioText；用户改绑后重启不被覆盖；非法地址只忽略不阻断启动。
func TestServerASRAutoRegisterKeepsUserRoute(t *testing.T) {
	mock := newMockASR(t)
	t.Setenv(localASREnv, mock.URL) // 不带 /v1：归一化后补齐
	dir := t.TempDir()

	rt := bootASRTestRuntime(t, dir)
	if rt.Lib.localASRURL != mock.URL+"/v1" {
		t.Fatalf("localASRURL = %q", rt.Lib.localASRURL)
	}
	cfg, err := rt.Lib.readAIConfig()
	if err != nil {
		t.Fatal(err)
	}
	var prov, model *omap
	for _, p := range cfg.Providers {
		if p.vals["id"] == funasrProviderID {
			prov = p
		}
	}
	for _, m := range cfg.Models {
		if m.vals["id"] == funasrModelID {
			model = m
		}
	}
	if prov == nil || model == nil || prov.vals["apiUrl"] != mock.URL+"/v1" || model.vals["apiUrl"] != mock.URL+"/v1" || model.vals["model"] != funasrModelName {
		t.Fatalf("应自动登记 Sidecar：provider=%v model=%v", prov, model)
	}
	if got := cfg.Routes.vals["audioText"]; got != funasrModelID {
		t.Fatalf("空置的 audioText 应接到本地引擎：%v", got)
	}
	if c := rt.Lib.resolveTranscriptionConfig(); c == nil || !rt.Lib.isLocalASRURL(c.APIURL) {
		t.Fatalf("resolveTranscriptionConfig 应解析到本地 Sidecar：%+v", c)
	}

	// 用户把 audioText 改绑到其他模型
	other := newOmap().set("id", "model_other_asr").set("name", "云端转写").set("provider", "custom").set("apiProtocol", "openai").
		set("apiKey", "sk-other-asr-key").set("apiUrl", "https://asr.example.com/v1").set("model", "whisper-1").
		set("capabilities", newOmap().set("chat", false).set("audioTranscription", true))
	routes := newOmap().set("audioText", "model_other_asr")
	if err := rt.Lib.replaceAIConfig(omapList(cfg.Providers), append(omapList(cfg.Models), other), routes); err != nil {
		t.Fatal(err)
	}
	rt.Shutdown()

	rt2 := bootASRTestRuntime(t, dir)
	cfg2, err := rt2.Lib.readAIConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg2.Routes.vals["audioText"]; got != "model_other_asr" {
		t.Errorf("重启不得覆盖用户选择的 audioText：%v", got)
	}
	rt2.Shutdown()

	// 非法地址：忽略并继续启动
	t.Setenv(localASREnv, "http://169.254.169.254/v1")
	rt3 := bootASRTestRuntime(t, t.TempDir())
	defer rt3.Shutdown()
	if rt3.Lib.localASRURL != "" {
		t.Errorf("非法地址应被忽略：%q", rt3.Lib.localASRURL)
	}
	if _, err := os.Stat(rt3.Lib.aiConfigPath()); err == nil {
		t.Error("忽略非法地址时不应写入 AI 配置")
	}
}

// 8 个并发 settings:set 同时改 AI 配置：全部成功，磁盘文件始终可解析，且没有残留临时文件。
func TestServerASRConcurrentSettingsSet(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	const n = 8
	var wg sync.WaitGroup
	codes := make([]int, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("c%d", i)
			url := fmt.Sprintf("https://api%d.example.com/v1", i)
			body, _ := json.Marshal([]any{map[string]any{
				"aiProviders": []any{map[string]any{"id": "p" + id, "provider": "OpenAI", "apiUrl": url, "apiKey": "sk-conc-" + id + "-0000"}},
				"aiModels": []any{map[string]any{"id": "m" + id, "providerId": "p" + id, "provider": "OpenAI", "apiUrl": url,
					"apiKey": "sk-conc-" + id + "-0000", "model": "gpt-test", "isDefault": true, "capabilities": map[string]any{"chat": true}}},
			}})
			req, err := http.NewRequest("POST", f.ts.URL+"/api/rpc/settings:set", bytes.NewReader(body))
			if err != nil {
				errs[i] = err
				return
			}
			req.Header.Set("Authorization", "Bearer "+testAdminToken)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			codes[i] = srvStatus(resp)
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || codes[i] != 200 {
			t.Errorf("并发 settings:set #%d：status=%d err=%v", i, codes[i], errs[i])
		}
	}
	cfg, err := f.rt.Lib.readAIConfig()
	if err != nil {
		t.Fatalf("并发写之后 ai-models.json 必须仍可解析：%v", err)
	}
	if len(cfg.Providers) != 1 || len(cfg.Models) != 1 {
		t.Errorf("每次 settings:set 整体替换，最终应恰好 1 个 provider / model：%d / %d", len(cfg.Providers), len(cfg.Models))
	}
	if left, _ := filepath.Glob(filepath.Join(f.rt.Paths.ConfigDir(), "ai-models-*.tmp")); len(left) != 0 {
		t.Errorf("不应残留临时文件：%v", left)
	}
}

func rpcStatusWithToken(t *testing.T, f *serverFixture, channel, token, body string) (int, string) {
	t.Helper()
	resp := f.do("POST", "/api/rpc/"+channel, token, strings.NewReader(body), "Content-Type", "application/json")
	text := srvBody(t, resp)
	return resp.StatusCode, text
}

// 服务端转写频道：funasr:status / media:capabilities / media:testTranscription（管理员专属 + SSRF 拨号守卫）/ media:transcribe。
func TestServerASRChannelsAndGuards(t *testing.T) {
	mock := newMockASR(t)
	t.Setenv(localASREnv, mock.URL+"/v1")
	f := newServerFixture(t, testMasterKey, "", nil)
	lib := f.rt.Lib

	st := f.postJSON("/api/rpc/funasr:status", []any{}, 200)
	if st["installed"] != true || st["running"] != true || st["installSupported"] != false || st["updateSupported"] != false {
		t.Fatalf("funasr:status = %v", st)
	}
	for _, ch := range []string{"funasr:install", "funasr:update", "funasr:checkUpdate", "funasr:uninstall"} {
		if s, _ := rpcStatusWithToken(t, f, ch, testAdminToken, "[]"); s == 200 {
			t.Errorf("%s 在服务端必须默认拒绝", ch)
		}
	}
	if caps := f.postJSON("/api/rpc/media:capabilities", []any{}, 200); caps["diarization"] != true {
		t.Errorf("Sidecar 应支持说话人分离：%v", caps)
	}

	issued := f.postJSON("/api/auth/tokens", map[string]string{"name": "pixel"}, 201)
	device, _ := issued["token"].(string)
	okBody := string(srvJSON(t, []any{map[string]any{"apiUrl": mock.URL + "/v1", "apiKey": "local", "model": "sensevoice"}}))
	if s, body := rpcStatusWithToken(t, f, "media:testTranscription", device, okBody); s != http.StatusForbidden {
		t.Errorf("设备令牌调用 media:testTranscription 应 403，实际 %d：%s", s, body)
	}
	if res := f.postJSON("/api/rpc/media:testTranscription", []any{map[string]any{"apiUrl": mock.URL + "/v1", "apiKey": "local", "model": "sensevoice"}}, 200); res["success"] != true {
		t.Errorf("管理员测试 Sidecar 应成功：%v", res)
	}
	// 云元数据地址被传输层拨号守卫拦截，错误信息不带 apiKey
	meta := f.postJSON("/api/rpc/media:testTranscription", []any{map[string]any{"apiUrl": "http://169.254.169.254/v1", "apiKey": "sk-metadata-probe-key", "model": "x"}}, 200)
	if meta["success"] != false || !strings.Contains(fmt.Sprint(meta["error"]), "不允许访问该地址") {
		t.Errorf("169.254.169.254 应被拨号守卫拦截：%v", meta)
	}
	srvMustNotContain(t, "拦截错误", fmt.Sprint(meta["error"]), "sk-metadata-probe-key")

	// 上传的音频条目：media:transcribe 走 Sidecar 并写回文字稿
	if err := os.MkdirAll(lib.paths.VideosDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(lib.paths.VideosDir(), "a.wav"), silentWav(0.5), 0o600); err != nil {
		t.Fatal(err)
	}
	created := f.postJSON("/api/rpc/knowledge:create", []any{map[string]any{"title": "录音", "itemType": "audio", "content": "![x](local-video://a.wav)"}}, 200)
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("创建音频条目失败：%v", created)
	}
	res := f.postJSON("/api/rpc/media:transcribe", []any{id, map[string]any{}}, 200)
	if res["success"] != true {
		t.Fatalf("media:transcribe = %v", res)
	}
	if mock.calls.Load() < 1 || mock.lastDiarize.Load().(string) != "" {
		t.Errorf("应请求 Sidecar 且不带 diarize：calls=%d diarize=%q", mock.calls.Load(), mock.lastDiarize.Load())
	}
	got := f.postJSON("/api/rpc/knowledge:get", []any{id}, 200)
	if got["transcript"] != mockASRText {
		t.Errorf("文字稿应写回条目：%v", got["transcript"])
	}
	if res := f.postJSON("/api/rpc/media:transcribe", []any{id, map[string]any{"diarize": true}}, 200); res["success"] != true {
		t.Errorf("区分说话人转写 = %v", res)
	}
	if mock.lastDiarize.Load().(string) != "true" {
		t.Errorf("diarize=true 应送达 Sidecar：%q", mock.lastDiarize.Load())
	}
}

// 未配置 Sidecar：funasr:status 如实报告未安装且不可安装。
func TestServerASRStatusWithoutSidecar(t *testing.T) {
	t.Setenv(localASREnv, "")
	f := newServerFixture(t, "", "", nil)
	st := f.postJSON("/api/rpc/funasr:status", []any{}, 200)
	if st["installed"] != false || st["running"] != false || st["installSupported"] != false {
		t.Errorf("funasr:status = %v", st)
	}
}

// 缺文字稿的抖音视频：配置转写后重采同一作品，原条目原地补齐文字稿，库里仍只有 1 条；已有文字稿则照常判重。
func TestServerCaptureBackfillDouyinTranscript(t *testing.T) {
	mock := newMockASR(t)
	f := newServerFixture(t, testMasterKey, "", nil)
	lib := f.rt.Lib
	canonical := "https://www.douyin.com/video/" + testAwemeID
	payload := map[string]any{"url": canonical, "platform": "douyin", "ssrJson": marshalJSONString(t, douyinDetailBody())}

	// 1. 未配置转写：入库一条没有文字稿的视频
	f.postJSON("/api/capture/client-payload", payload, 202)
	if status, e := waitImportTask(t, f); status != "completed" {
		t.Fatalf("首次导入应完成：%s %q", status, e)
	}
	it := queryOnlyItem(t, f)
	id1 := it.id
	if rows, err := lib.db.Query(context.Background(), "SELECT transcript FROM knowledge_items WHERE id = ?", id1); err != nil || len(rows.Values) != 1 {
		t.Fatalf("查询文字稿失败：%v", err)
	} else if s, _ := rows.Values[0][0].(string); strings.TrimSpace(s) != "" {
		t.Fatalf("首次导入不应有文字稿：%q", s)
	}
	if again := f.postJSON("/api/capture/client-payload", payload, 200); again["duplicate"] != true || again["itemId"] != id1 {
		t.Fatalf("未配置转写时应照常判重：%v", again)
	}

	// 2. 配置转写后重采：202，原地补齐
	lib.localASRURL = mock.URL + "/v1"
	if err := lib.syncServerLocalASRConfig(); err != nil {
		t.Fatal(err)
	}
	lib.videoTestDeps = &videoDeps{
		resolveDouyin: func(context.Context, string, *videoDeps) (*mediaSource, error) {
			return &mediaSource{
				metadata: ytDlpMetadata{Title: "抖音视频标题行", Uploader: "测试作者", WebpageURL: canonical},
				downloadAudio: func(context.Context) (string, string, error) {
					dir, err := os.MkdirTemp("", "guizhi-asr-test-")
					if err != nil {
						return "", "", err
					}
					file := filepath.Join(dir, "audio.wav")
					return dir, file, os.WriteFile(file, silentWav(0.5), 0o600)
				},
			}, nil
		},
		prepareAudio: func(_ context.Context, filePath, _ string) (preparedAudio, error) {
			return preparedAudio{FilePath: filePath, Cleanup: func() {}}, nil
		},
	}
	payload["userNote"] = "补齐时的批注"
	resp := f.postJSON("/api/capture/client-payload", payload, 202)
	if resp["duplicate"] != false || resp["taskId"] == nil {
		t.Fatalf("应入队补齐任务：%v", resp)
	}
	if status, e := waitImportTask(t, f); status != "completed" {
		t.Fatalf("补齐任务应完成：%s %q", status, e)
	}
	if n := countItems(t, f); n != 1 {
		t.Fatalf("补齐不得新建条目，实际 %d 条", n)
	}
	rows, err := lib.db.Query(context.Background(), "SELECT id, transcript, COALESCE(user_note, '') FROM knowledge_items")
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("查询条目失败：%v", err)
	}
	if gotID, _ := rows.Values[0][0].(string); gotID != id1 {
		t.Errorf("应原地更新原条目：%s != %s", gotID, id1)
	}
	if tr, _ := rows.Values[0][1].(string); tr != mockASRText {
		t.Errorf("原条目应获得文字稿：%q", tr)
	}
	if note, _ := rows.Values[0][2].(string); note != "补齐时的批注" {
		t.Errorf("原批注为空时应写入本次附言：%q", note)
	}
	if mock.calls.Load() < 1 {
		t.Error("补齐应真正请求 Sidecar")
	}

	// 3. 已有文字稿：恢复为普通判重
	dup := f.postJSON("/api/capture/client-payload", payload, 200)
	if dup["duplicate"] != true || dup["itemId"] != id1 {
		t.Errorf("已有文字稿应判重：%v", dup)
	}
}

// 服务端只读工具 / 平台状态：写操作频道全部拒绝；迁入库里的桌面可执行文件路径不得影响服务端解析。
func TestServerManagedToolsAndPlatformReadOnly(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)

	for _, ch := range []string{"ytdlp:status", "ffmpeg:status"} {
		code, body := rpcStatusWithToken(t, f, ch, testAdminToken, "[]")
		if code != 200 {
			t.Fatalf("%s 状态码 = %d：%s", ch, code, body)
		}
		var st map[string]any
		if err := json.Unmarshal([]byte(body), &st); err != nil {
			t.Fatalf("%s 响应不是对象：%v %s", ch, err, body)
		}
		if st["installSupported"] != false || st["managedPath"] != "" {
			t.Errorf("%s 在服务端必须 installSupported=false 且 managedPath 为空：%v", ch, st)
		}
	}

	code, body := rpcStatusWithToken(t, f, "platformCapture:status", testAdminToken, "[]")
	if code != 200 {
		t.Fatalf("platformCapture:status 状态码 = %d：%s", code, body)
	}
	var platforms []map[string]any
	if err := json.Unmarshal([]byte(body), &platforms); err != nil || len(platforms) != len(platformIDs) {
		t.Fatalf("platformCapture:status 应返回 %d 个平台：%v %s", len(platformIDs), err, body)
	}
	for _, p := range platforms {
		if p["available"] != false || p["loggedIn"] != false || p["busy"] != false || p["browser"] != "embedded" {
			t.Errorf("平台状态应为不可用且未登录：%v", p)
		}
	}

	if code, body := rpcStatusWithToken(t, f, "platformCapture:listComments", testAdminToken, `["missing-item"]`); code != 200 {
		t.Errorf("platformCapture:listComments 状态码 = %d：%s", code, body)
	}

	for _, ch := range []string{"ytdlp:install", "ytdlp:remove", "ytdlp:pickBinary", "ffmpeg:install", "ffmpeg:pickBinary",
		"platformCapture:login", "platformCapture:clearAll"} {
		if s, _ := rpcStatusWithToken(t, f, ch, testAdminToken, "[]"); s == 200 {
			t.Errorf("%s 在服务端必须默认拒绝", ch)
		}
	}

	// 旧桌面库迁入的 Windows 可执行文件路径：服务端一律忽略
	ctx := context.Background()
	for k, v := range map[string]string{
		"ytDlpPath":  "\"C:\\\\fake\\\\yt-dlp.exe\"",
		"ffmpegPath": "\"C:\\\\fake\\\\ffmpeg.exe\"",
	} {
		if _, err := f.rt.Lib.db.Execute(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)", k, v); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.rt.Lib.resolveYtDlpExecutable(f.rt.Lib.readToolPathSetting(ctx, "ytDlpPath")); got != "yt-dlp" {
		t.Errorf("resolveYtDlpExecutable = %q，服务端应固定为 yt-dlp", got)
	}
	if got := f.rt.Lib.resolveFfmpegExecutable(f.rt.Lib.readToolPathSetting(ctx, "ffmpegPath")); got != "ffmpeg" {
		t.Errorf("resolveFfmpegExecutable = %q，服务端应固定为 ffmpeg", got)
	}
}
