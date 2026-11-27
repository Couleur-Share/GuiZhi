package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServerSecretBox(t *testing.T) {
	box, err := newSecretBox(testMasterKey)
	if err != nil || box == nil {
		t.Fatalf("newSecretBox：%v", err)
	}
	sealed, err := box.Seal([]byte("sk-live-abc"), "settings")
	if err != nil || !strings.HasPrefix(sealed, sealedPrefix) || strings.Contains(sealed, "sk-live-abc") {
		t.Fatalf("Seal = %q %v", sealed, err)
	}
	if got, err := box.Open(sealed, "settings"); err != nil || string(got) != "sk-live-abc" {
		t.Fatalf("Open = %q %v", got, err)
	}
	if _, err := box.Open(sealed, "other-purpose"); err == nil {
		t.Error("用途（aad）不同必须解密失败")
	}
	tampered := sealed[:len(sealed)-2] + "AA"
	if _, err := box.Open(tampered, "settings"); err == nil {
		t.Error("密文被篡改必须解密失败")
	}
	other, _ := newSecretBox(strings.Repeat("ab", 32))
	if _, err := other.Open(sealed, "settings"); err == nil {
		t.Error("换主密钥必须解密失败")
	}
	var nilBox *secretBox
	if _, err := nilBox.Seal([]byte("x"), "a"); err == nil {
		t.Error("未配置主密钥时 Seal 必须失败（拒绝明文落盘）")
	}
	for _, bad := range []string{"short", strings.Repeat("zz", 32), strings.Repeat("ab", 31)} {
		if _, err := parseMasterKey(bad); err == nil {
			t.Errorf("非法主密钥 %q 应被拒绝", bad)
		}
	}
	if _, err := parseMasterKey("ABEiM0RVZneImaq7zN3u/wARIjNEVWZ3iJmqu8zd7v8="); err != nil {
		t.Errorf("32 字节 base64 应被接受：%v", err)
	}
	if _, err := newSecretBox("not-a-key"); err != nil && strings.Contains(err.Error(), "not-a-key") {
		t.Error("错误信息不得回显密钥原文")
	}
	p := newServerKeyProtector(box)
	key := bytes.Repeat([]byte{7}, keyBytes)
	w, err := p.Wrap(key)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := p.Unwrap(w); err != nil || !bytes.Equal(u, key) {
		t.Fatalf("Wrap/Unwrap 往返失败：%v", err)
	}
	if newServerKeyProtector(nil) != nil {
		t.Error("无主密钥时 keyProtector 必须为 nil")
	}
}

func TestServerMediaServing(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	img := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(f.rt.Paths.ImagesDir(), "a1.png"), img, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(f.rt.Paths.VideosDir(), "v1.mp4"), img, 0o600)
	secret := filepath.Join(f.rt.Paths.ConfigDir(), "secret.json")
	_ = os.WriteFile(secret, []byte("TOPSECRET"), 0o600)

	resp := f.do("GET", "/api/media/images/a1.png", testAdminToken, nil)
	etag := resp.Header.Get("ETag")
	if body := srvBody(t, resp); resp.StatusCode != 200 || body != string(img) || etag == "" {
		t.Fatalf("读取图片失败：%d %q etag=%q", resp.StatusCode, body, etag)
	}
	resp = f.do("GET", "/api/media/images/a1.png", testAdminToken, nil, "Range", "bytes=2-5")
	if body := srvBody(t, resp); resp.StatusCode != 206 || body != "2345" {
		t.Fatalf("Range = %d %q", resp.StatusCode, body)
	}
	if s := srvStatus(f.do("GET", "/api/media/images/a1.png", testAdminToken, nil, "If-None-Match", etag)); s != 304 {
		t.Errorf("ETag 命中应 304：%d", s)
	}
	if s := srvStatus(f.do("GET", "/api/media/videos/v1.mp4", testAdminToken, nil)); s != 200 {
		t.Errorf("videos = %d", s)
	}
	if s := srvStatus(f.do("GET", "/api/media/images/a1.png", "", nil)); s != 401 {
		t.Errorf("媒体接口必须鉴权：%d", s)
	}
	for _, p := range []string{
		"/api/media/config/secret.json", "/api/media/images/..%2f..%2fconfig%2fsecret.json", "/api/media/images/%2e%2e%2fconfig%2fsecret.json",
		"/api/media/images/..%5cconfig%5csecret.json", "/api/media/images/.hidden", "/api/media/images/nope.png",
		"/api/media/..%2fconfig/secret.json", "/api/media/images/C:%5cWindows%5cwin.ini",
	} {
		resp := f.do("GET", p, testAdminToken, nil)
		body := srvBody(t, resp)
		if resp.StatusCode == 200 || strings.Contains(body, "TOPSECRET") {
			t.Errorf("路径穿越未被拦截：%s → %d", p, resp.StatusCode)
		}
	}
}

func uploadForm(t *testing.T, parts map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, content := range parts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
		pw, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = pw.Write([]byte(content))
	}
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestServerUpload(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	body, ct := uploadForm(t, map[string]string{"..\\..\\evil/../笔记 one.md": "# 标题\n\n正文"})
	resp := f.do("POST", "/api/files/upload", testAdminToken, body, "Content-Type", ct)
	out := f.decode(resp, 201)
	files, _ := out["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("上传结果：%v", out)
	}
	file := files[0].(map[string]any)
	stored, _ := file["storedName"].(string)
	if !uploadNameRe.MatchString(stored) || file["name"] != uploadRefPrefix+stored {
		t.Fatalf("返回名不安全：%v", file)
	}
	if _, err := os.Stat(filepath.Join(f.hs.uploadsDir(), stored)); err != nil {
		t.Fatalf("文件应写入暂存目录：%v", err)
	}
	if entries, _ := os.ReadDir(f.dir); len(entries) > 0 {
		for _, e := range entries {
			if e.Name() == "evil" || strings.Contains(e.Name(), "evil") {
				t.Fatal("文件名穿越写出了数据目录")
			}
		}
	}
	for _, name := range []string{"run.exe", "x.html", "noext", "a.php"} {
		b, c := uploadForm(t, map[string]string{name: "x"})
		if s := srvStatus(f.do("POST", "/api/files/upload", testAdminToken, b, "Content-Type", c)); s != http.StatusUnsupportedMediaType {
			t.Errorf("%s 应 415，实际 %d", name, s)
		}
	}
	if s := srvStatus(f.do("POST", "/api/files/upload", testAdminToken, strings.NewReader("raw"), "Content-Type", "text/plain")); s != 400 {
		t.Errorf("非 multipart 应 400：%d", s)
	}
	if s := srvStatus(f.do("POST", "/api/files/upload", "", strings.NewReader("raw"))); s != 401 {
		t.Errorf("上传必须鉴权：%d", s)
	}
	// 导入只接受上传引用；任意本机路径一律拒绝
	for _, in := range []string{`C:\Windows\win.ini`, "/etc/passwd", "upload:../../config/ai-models.json", "upload:abc"} {
		if s := srvStatus(f.do("POST", "/api/rpc/import:enqueue", testAdminToken,
			strings.NewReader(`[[{"kind":"file","input":`+jsonQuote(in)+`}]]`))); s != 400 {
			t.Errorf("import:enqueue 不应接受 %q：%d", in, s)
		}
	}
	if s := srvStatus(f.do("POST", "/api/rpc/import:enqueue", testAdminToken,
		strings.NewReader(`[[{"kind":"file","input":"upload:`+stored+`"}]]`))); s != 200 {
		t.Errorf("上传引用应可入队：%d", s)
	}
}

func jsonQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

const captureHTML = `<html><head><title>客户端抓取的文章</title></head><body><article><h1>客户端抓取的文章</h1>
<p>这是一段足够长的正文，用来验证服务端不出网也能把客户端上传的页面入库，并保留用户批注与标签。归知服务端会走与桌面端相同的清洗与去重流程。</p>
<p>第二段继续补充内容，保证正文抽取不会因为过短而判定为空页面。第二段继续补充内容，保证正文抽取不会因为过短而判定为空页面。</p>
<p>第三段：移动端在住宅网络下抓取页面，再把 HTML 与 SSR 数据一并交给服务端。第三段：移动端在住宅网络下抓取页面。</p></article></body></html>`

func TestServerCapturePayloadAndSync(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	url := "https://example.com/post/42"
	for _, bad := range []map[string]any{
		{"url": "file:///etc/passwd", "html": captureHTML},
		{"url": url},
		{"url": url, "ssrJson": "{bad"},
		{"url": url, "html": captureHTML, "collectionId": "no-such-collection"},
	} {
		if s := srvStatus(f.postJSONRaw("/api/capture/client-payload", bad)); s != 400 {
			t.Errorf("非法载荷 %v 应 400：%d", bad, s)
		}
	}
	if s := srvStatus(f.do("POST", "/api/capture/client-payload", "", strings.NewReader("{}"))); s != 401 {
		t.Errorf("采集接口必须鉴权：%d", s)
	}
	out := f.postJSON("/api/capture/client-payload", map[string]any{
		"url": url, "platform": "web", "html": captureHTML, "title": "回退标题",
		"userNote": "手机上的批注", "tagNames": []string{"移动采集"},
	}, 202)
	if out["taskId"] == nil || out["taskId"] == "" || out["duplicate"] != false {
		t.Fatalf("应立即返回 taskId：%v", out)
	}
	var itemID, note string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		rows, err := f.rt.Lib.db.Query(context.Background(), "SELECT id, user_note FROM knowledge_items LIMIT 1")
		if err == nil && len(rows.Values) == 1 {
			itemID, _ = rows.Values[0][0].(string)
			note, _ = rows.Values[0][1].(string)
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if itemID == "" {
		t.Fatal("采集任务未在 20 秒内入库")
	}
	if note != "手机上的批注" {
		t.Errorf("userNote = %q", note)
	}
	dup := f.postJSON("/api/capture/client-payload", map[string]any{"url": url, "html": captureHTML}, 200)
	if dup["duplicate"] != true || dup["itemId"] != itemID {
		t.Errorf("重复来源应返回已有条目：%v", dup)
	}

	sync := f.getJSON("/api/sync/changes?since=0&limit=10", 200)
	items, _ := sync["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != itemID {
		t.Fatalf("同步应含新条目：%v", sync)
	}
	if items[0].(map[string]any)["userNote"] != "手机上的批注" {
		t.Errorf("同步条目缺 userNote：%v", items[0])
	}
	for _, k := range []string{"collections", "tags", "tombstones"} {
		if _, ok := sync[k]; !ok {
			t.Errorf("首页应携带 %s", k)
		}
	}
	if _, err := f.rt.Lib.deleteForeverWithCleanup(context.Background(), []string{itemID}, false); err != nil {
		t.Fatal(err)
	}
	after := f.getJSON("/api/sync/changes?since=0", 200)
	tombs, _ := json.Marshal(after["tombstones"])
	if !strings.Contains(string(tombs), itemID) {
		t.Errorf("永久删除后同步应带墓碑：%s", tombs)
	}
	for _, q := range []string{"since=-1", "since=abc", "limit=0", "limit=100000"} {
		if s := srvStatus(f.do("GET", "/api/sync/changes?"+q, testAdminToken, nil)); s != 400 {
			t.Errorf("%s 应 400：%d", q, s)
		}
	}
}

func (f *serverFixture) postJSONRaw(path string, v any) *http.Response {
	b, _ := json.Marshal(v)
	return f.do("POST", path, testAdminToken, bytes.NewReader(b), "Content-Type", "application/json")
}
