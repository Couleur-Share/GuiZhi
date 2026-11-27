package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// countItemsIn 以只读方式打开 dbPath 并统计条目数。
func countItemsIn(t *testing.T, dbPath string) int64 {
	t.Helper()
	db, err := sqlite.Open(context.Background(), dbPath, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("打开 %s：%v", dbPath, err)
	}
	defer db.Close()
	rows, err := db.Query(context.Background(), "SELECT COUNT(*) FROM knowledge_items")
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("统计条目：%v", err)
	}
	return rows.Values[0][0].(int64)
}

func listDBBackups(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "knowledge-*.db"))
	return m
}

func TestServerBackupSnapshotMirrorAndPrune(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	v2CreateItem(t, f.rt.Lib, CreateInput{Title: optStr("备份条目")})
	if err := os.WriteFile(filepath.Join(f.rt.Paths.ImagesDir(), "p1.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(f.rt.Paths.ImagesDir(), ".hidden.png"), []byte("x"), 0o600)
	out := filepath.Join(t.TempDir(), "bk")
	base := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	var last serverBackupResult
	for i := 0; i < 4; i++ { // 在线备份：服务仍在运行、库仍打开
		res, err := runServerBackup(f.rt.Paths, out, 2, base.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		last = res
	}
	files := listDBBackups(t, out)
	if len(files) != 2 {
		t.Fatalf("保留 2 份，实际 %d：%v", len(files), files)
	}
	if last.Pruned != 1 {
		t.Errorf("最后一次应清理 1 份旧快照：%+v", last)
	}
	if n := countItemsIn(t, filepath.Join(out, last.DBFile)); n != 1 {
		t.Errorf("快照应含 1 个条目：%d", n)
	}
	if _, err := os.Stat(filepath.Join(out, "media", "images", "p1.png")); err != nil {
		t.Errorf("媒体应被镜像：%v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "media", "images", ".hidden.png")); err == nil {
		t.Error("非法文件名不应被镜像")
	}
	if entries, _ := filepath.Glob(filepath.Join(out, "*.partial")); len(entries) != 0 {
		t.Errorf("不应残留 .partial：%v", entries)
	}
	if _, err := runServerBackup(f.rt.Paths, "", 2, base); err == nil {
		t.Error("空备份目录应报错")
	}
}

func TestServerBackupLoop(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	out := filepath.Join(t.TempDir(), "loop")
	stop := startServerBackupLoop(context.Background(), f.rt.Paths, out, 3, 50*time.Millisecond)
	deadline := time.Now().Add(10 * time.Second)
	for len(listDBBackups(t, out)) == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	if len(listDBBackups(t, out)) == 0 {
		t.Fatal("定时备份未产出快照")
	}
	stop() // 幂等
}

func TestServerImportDesktopUserData(t *testing.T) {
	l := newV2Library(t)
	v2CreateItem(t, l, CreateInput{Title: optStr("桌面条目")})
	if _, err := l.db.Transaction(context.Background(), []sqlite.Statement{{
		SQL:  "INSERT OR REPLACE INTO settings (key, value) VALUES ('networkProxy', ?)",
		Args: []any{`{"mode":"manual","protocol":"http","host":"127.0.0.1","port":7897}`},
	}}); err != nil {
		t.Fatalf("写入测试代理设置失败：%v", err)
	}
	rows, err := l.db.Query(context.Background(), "PRAGMA database_list")
	if err != nil || len(rows.Values) == 0 {
		t.Fatalf("无法定位测试库：%v", err)
	}
	src := filepath.Dir(rows.Values[0][2].(string))
	images := filepath.Join(src, "assets", "images")
	if err := os.MkdirAll(images, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(images, "keep.png"), []byte("png"), 0o600)
	_ = os.WriteFile(filepath.Join(images, ".skip.png"), []byte("x"), 0o600)

	dest := filepath.Join(t.TempDir(), "server-data")
	res, err := importDesktop(context.Background(), src, dest, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "userdata" || res.ImagesCopied != 1 {
		t.Errorf("结果 = %+v", res)
	}
	if n := countItemsIn(t, Paths{UserData: dest}.DatabasePath()); n != 1 {
		t.Errorf("导入后条目数 = %d", n)
	}
	if db, err := sqlite.Open(context.Background(), Paths{UserData: dest}.DatabasePath(), sqlite.OpenOptions{ReadOnly: true}); err == nil {
		defer db.Close()
		r, qErr := db.Query(context.Background(), "SELECT value FROM settings WHERE key = 'networkProxy'")
		if qErr != nil {
			t.Fatalf("查询 networkProxy 失败：%v", qErr)
		}
		if len(r.Values) != 0 {
			t.Errorf("导入后应清除桌面端本地 networkProxy，实际仍存在：%v", r.Values)
		}
	} else {
		t.Fatalf("打开导入后库失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(Paths{UserData: dest}.ImagesDir(), "keep.png")); err != nil {
		t.Errorf("图片未复制：%v", err)
	}
	if _, err := os.Stat(filepath.Join(Paths{UserData: dest}.ImagesDir(), ".skip.png")); err == nil {
		t.Error("非法文件名不得复制")
	}
	if _, err := importDesktop(context.Background(), src, dest, ""); err == nil || !strings.Contains(err.Error(), "拒绝覆盖") {
		t.Errorf("目标已有数据必须拒绝覆盖：%v", err)
	}
	if _, err := importDesktop(context.Background(), filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "d"), ""); err == nil {
		t.Error("src 不存在应报错")
	}
	empty := t.TempDir()
	if _, err := importDesktop(context.Background(), empty, filepath.Join(t.TempDir(), "d2"), ""); err == nil {
		t.Error("src 里没有数据库应报错")
	}
	if _, err := importDesktop(context.Background(), src, src, ""); err == nil {
		t.Error("src 与 dest 相同应拒绝")
	}
	plain := filepath.Join(t.TempDir(), "x.zip")
	_ = os.WriteFile(plain, []byte("x"), 0o600)
	if _, err := importDesktop(context.Background(), plain, filepath.Join(t.TempDir(), "d3"), ""); err == nil {
		t.Error("非 .guizhi-backup 文件应拒绝")
	}
}

func TestServerImportDesktopPortable(t *testing.T) {
	l, _ := newBackupTestLibrary(t)
	archive, _ := exportPortableForTest(t, l, "desk")
	dest := filepath.Join(t.TempDir(), "portable-data")
	if _, err := importDesktop(context.Background(), archive, dest, ""); err == nil {
		t.Fatal("缺少口令应报错")
	}
	if _, err := importDesktop(context.Background(), archive, dest, "wrong-password"); err == nil {
		t.Fatal("口令错误应报错")
	}
	if _, err := os.Stat(Paths{UserData: dest}.DatabasePath()); err == nil {
		t.Fatal("失败后不应留下半成品数据库")
	}
	res, err := importDesktop(context.Background(), archive, dest, importTestPassword)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "portable" {
		t.Errorf("结果 = %+v", res)
	}
	paths := Paths{UserData: dest}
	if _, err := os.Stat(paths.DatabasePath()); err != nil {
		t.Fatalf("数据库应已写入：%v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.ConfigDir(), "ai-models.json")); err == nil {
		t.Error("导入不得携带 AI 配置")
	}
	if entries, _ := os.ReadDir(dest); len(entries) > 0 {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".import-work-") {
				t.Errorf("残留临时目录：%s", e.Name())
			}
		}
	}
}

func TestAIProxyErrorClassifyAndSanitize(t *testing.T) {
	p := newAIProxy(nil)
	call, release := p.begin(context.Background(), "req-proxy-err")
	defer release()

	raw := &url.Error{
		Op:  "Get",
		URL: "https://example.invalid/v1/models?key=super-secret-value",
		Err: errors.New("proxyconnect tcp: dial tcp 127.0.0.1:7897: connect: connection refused"),
	}
	sanitized := safeTransportErr(raw)
	if strings.Contains(sanitized, "super-secret-value") {
		t.Fatalf("脱敏错误不得泄露 URL 查询参数：%s", sanitized)
	}
	classified := p.classify(call, raw, "fetch failed")
	if !strings.Contains(classified.Error(), "代理连接失败") {
		t.Fatalf("代理失败应返回可读提示，实际：%s", classified.Error())
	}
}
