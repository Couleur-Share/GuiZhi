package main

// 无头服务端的平台采集：不拉起桌面浏览器、直抓失败给出「应用内抓取」提示，
// 以及客户端载荷（抖音 aweme_detail / 小红书 noteDetailMap）接入既有视频 / 图文管线。
// Headless server platform capture: no desktop browser, client payloads feed the video / image-note pipeline.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testAwemeID = "7512345678901234567"
	testXhsID   = "65f1a2b3c4d5e6f7a8b9c0d1"
)

// jpegStub 是最小的 JPEG 文件头：下载端只看扩展名 / 文件头，不解码。
var jpegStub = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xd9")

// waitImportTask 轮询导入任务到终态（completed / failed），返回状态与错误文案。
func waitImportTask(t *testing.T, f *serverFixture) (status, errText string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := f.rt.Lib.db.Query(context.Background(), "SELECT status, COALESCE(error, '') FROM import_tasks ORDER BY rowid DESC LIMIT 1")
		if err == nil && len(rows.Values) == 1 {
			s, _ := rows.Values[0][0].(string)
			e, _ := rows.Values[0][1].(string)
			if s == "completed" || s == "failed" {
				return s, e
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("导入任务未在 20 秒内到达终态")
	return "", ""
}

type capturedItem struct{ id, itemType, title, content, userNote string }

func queryOnlyItem(t *testing.T, f *serverFixture) capturedItem {
	t.Helper()
	rows, err := f.rt.Lib.db.Query(context.Background(), "SELECT id, item_type, title, content, COALESCE(user_note, '') FROM knowledge_items")
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("应恰好入库 1 条：%v %+v", err, rows)
	}
	v := rows.Values[0]
	s := func(i int) string { x, _ := v[i].(string); return x }
	return capturedItem{id: s(0), itemType: s(1), title: s(2), content: s(3), userNote: s(4)}
}

func querySource(t *testing.T, f *serverFixture, itemID string) (platform, normalized string) {
	t.Helper()
	rows, err := f.rt.Lib.db.Query(context.Background(), "SELECT COALESCE(platform, ''), COALESCE(normalized_uri, '') FROM source_records WHERE item_id = ?", itemID)
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("应有 1 条来源记录：%v %+v", err, rows)
	}
	platform, _ = rows.Values[0][0].(string)
	normalized, _ = rows.Values[0][1].(string)
	return
}

func countItems(t *testing.T, f *serverFixture) int {
	t.Helper()
	rows, err := f.rt.Lib.db.Query(context.Background(), "SELECT COUNT(*) FROM knowledge_items")
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("统计条目失败：%v", err)
	}
	n, _ := rows.Values[0][0].(int64)
	return int(n)
}

func imageSiteFixture(t *testing.T, f *serverFixture) string {
	t.Helper()
	fx := newFetchFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpegStub)
	}))
	f.rt.Lib.webFetcher = fx.f
	return "http://site.test:" + fx.port()
}

// 无头服务端不创建桌面浏览器会话；Shutdown 不 panic；直抓缺数据时给出「应用内抓取」提示，且不碰 browser-capture。
func TestServerHeadlessNoPlatformCap(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	lib := f.rt.Lib
	if lib.platformCap != nil || !lib.headlessServer {
		t.Fatalf("无头服务端 platformCap 必须为 nil：%v headless=%v", lib.platformCap, lib.headlessServer)
	}
	lib.videoTestDeps = &videoDeps{douyin: douyinDeps{
		fetchPage: func(context.Context, string) (string, string, error) {
			return "<html><body>空壳分享页</body></html>", "", nil
		},
	}}
	body := `[[{"kind":"url","input":"https://www.douyin.com/video/` + testAwemeID + `"}]]`
	if s := srvStatus(f.do("POST", "/api/rpc/import:enqueue", testAdminToken, strings.NewReader(body), "Content-Type", "application/json")); s != 200 {
		t.Fatalf("import:enqueue = %d", s)
	}
	status, errText := waitImportTask(t, f)
	if status != "failed" || !strings.Contains(errText, "应用内抓取") || strings.Contains(errText, "browser_unavailable") {
		t.Fatalf("直抓应快速失败并提示应用内抓取：%s %q", status, errText)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "browser-capture")); !os.IsNotExist(err) {
		t.Errorf("不应创建 browser-capture 目录：%v", err)
	}
	f.rt.Shutdown() // 首次关闭；cleanup 会再调一次，必须幂等且不 panic
}

func marshalJSONString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func douyinDetailBody() map[string]any {
	return map[string]any{"status_code": 0, "aweme_detail": map[string]any{
		"aweme_id": testAwemeID, "desc": "抖音视频标题行\n端侧抓取的抖音简介", "author": map[string]any{"nickname": "测试作者"},
		"video": map[string]any{"duration": 12345, "play_addr": map[string]any{"url_list": []string{"https://v.test/playwm/a.mp4"}}},
	}}
}

func TestServerCapturePayloadDouyinVideo(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	// 先模拟一次服务端直抓短链失败，确认端侧抓取成功后会自动清除同源旧 failed 任务
	f.rt.Lib.videoTestDeps = &videoDeps{douyin: douyinDeps{
		fetchPage: func(context.Context, string) (string, string, error) {
			return "<html></html>", "https://www.iesdouyin.com/share/video/" + testAwemeID + "/", nil
		},
	}}
	enqueueBody := `[[{"kind":"url","input":"https://v.douyin.com/abcDEF1/"}]]`
	if s := srvStatus(f.do("POST", "/api/rpc/import:enqueue", testAdminToken, strings.NewReader(enqueueBody), "Content-Type", "application/json")); s != 200 {
		t.Fatalf("import:enqueue = %d", s)
	}
	if status, _ := waitImportTask(t, f); status != "failed" {
		t.Fatalf("直抓应先失败：%s", status)
	}
	f.rt.Lib.videoTestDeps = nil

	detail := marshalJSONString(t, douyinDetailBody())
	canonical := "https://www.douyin.com/video/" + testAwemeID
	f.postJSON("/api/capture/client-payload", map[string]any{
		"url": canonical, "originUrl": "https://v.douyin.com/abcDEF1/", "platform": "douyin",
		"ssrJson": detail, "userNote": "手机上的抖音批注",
	}, 202)
	if status, e := waitImportTask(t, f); status != "completed" {
		t.Fatalf("任务应完成：%s %q", status, e)
	}
	if failed, ferr := f.rt.Lib.importTaskListByStatus(context.Background(), "failed"); ferr != nil || len(failed) != 0 {
		t.Errorf("端侧补救成功后应清理同源旧 failed 任务：%v %+v", ferr, failed)
	}
	it := queryOnlyItem(t, f)
	if it.itemType != "video" || it.userNote != "手机上的抖音批注" {
		t.Fatalf("条目 = %+v", it)
	}
	for _, want := range []string{"测试作者", "时长", "端侧抓取的抖音简介"} {
		if !strings.Contains(it.content, want) {
			t.Errorf("正文缺 %q：%s", want, it.content)
		}
	}
	if platform, norm := querySource(t, f, it.id); platform != "douyin" || norm != canonical {
		t.Errorf("来源记录 = %q %q", platform, norm)
	}
	// 同一视频再次提交 / 仅给出短链入口都判重
	dup := f.postJSON("/api/capture/client-payload", map[string]any{"url": canonical, "ssrJson": detail}, 200)
	if dup["duplicate"] != true || dup["itemId"] != it.id {
		t.Errorf("同一视频应判重：%v", dup)
	}
	dup = f.postJSON("/api/capture/client-payload", map[string]any{
		"url": "https://v.douyin.com/abcDEF1/", "originUrl": canonical + "?from=share", "ssrJson": detail,
	}, 200)
	if dup["duplicate"] != true || dup["itemId"] != it.id {
		t.Errorf("originUrl 应参与判重：%v", dup)
	}
}

func TestServerCapturePayloadDouyinImageNote(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	base := imageSiteFixture(t, f)
	body := map[string]any{"status_code": 0, "aweme_detail": map[string]any{
		"aweme_id": testAwemeID, "desc": "抖音图文文案", "author": map[string]any{"nickname": "图文作者"},
		"images": []any{
			map[string]any{"url_list": []string{base + "/1.jpg"}},
			map[string]any{"url_list": []string{base + "/2.jpg"}},
		},
	}}
	detail := marshalJSONString(t, body)
	f.postJSON("/api/capture/client-payload", map[string]any{
		"url": "https://www.douyin.com/note/" + testAwemeID, "platform": "douyin", "ssrJson": detail, "userNote": "图文批注",
	}, 202)
	if status, e := waitImportTask(t, f); status != "completed" {
		t.Fatalf("任务应完成：%s %q", status, e)
	}
	it := queryOnlyItem(t, f)
	if it.itemType != "image" || it.userNote != "图文批注" || !strings.Contains(it.content, "![图 1](") || strings.Contains(it.content, "下载失败") {
		t.Fatalf("图文条目 = %+v", it)
	}
	if entries, err := os.ReadDir(f.rt.Paths.mediaAssetDir("image")); err != nil || len(entries) == 0 {
		t.Errorf("配图应落盘：%v %d", err, len(entries))
	}
}

func TestServerCapturePayloadXiaohongshuNote(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	base := imageSiteFixture(t, f)
	body := map[string]any{"note": map[string]any{"noteDetailMap": map[string]any{testXhsID: map[string]any{"note": map[string]any{
		"type": "normal", "title": "小红书作者标题", "desc": "小红书笔记正文", "user": map[string]any{"nickname": "红薯作者"},
		"imageList": []any{map[string]any{"urlDefault": base + "/x1.jpg"}},
	}}}}}
	state := marshalJSONString(t, body)
	f.postJSON("/api/capture/client-payload", map[string]any{
		"url": "https://www.xiaohongshu.com/explore/" + testXhsID + "?xsec_token=abc", "originUrl": "http://xhslink.com/a/xyz",
		"platform": "xiaohongshu", "ssrJson": state, "userNote": "小红书批注",
	}, 202)
	if status, e := waitImportTask(t, f); status != "completed" {
		t.Fatalf("任务应完成：%s %q", status, e)
	}
	it := queryOnlyItem(t, f)
	if it.itemType != "image" || it.title != "小红书作者标题" || it.userNote != "小红书批注" || !strings.Contains(it.content, "红薯作者") {
		t.Fatalf("小红书条目 = %+v", it)
	}
	if platform, norm := querySource(t, f, it.id); platform != "xiaohongshu" || norm != "https://www.xiaohongshu.com/explore/"+testXhsID {
		t.Errorf("来源记录 = %q %q", platform, norm)
	}
}

// 端侧只拿到验证码页 / 空壳：任务失败并给出可操作的原因，绝不把空壳存成网页条目。
func TestServerCapturePayloadMissingDetailFails(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	f.postJSON("/api/capture/client-payload", map[string]any{
		"url": "https://www.douyin.com/video/" + testAwemeID, "platform": "douyin", "ssrJson": `{"status_code":0}`,
		"html": "<html><body>请完成下方验证</body></html>",
	}, 202)
	status, errText := waitImportTask(t, f)
	if status != "failed" || !strings.Contains(errText, "端侧页面未包含抖音作品详情") {
		t.Fatalf("应失败并提示：%s %q", status, errText)
	}
	if n := countItems(t, f); n != 0 {
		t.Errorf("失败不得写入条目：%d", n)
	}
}
