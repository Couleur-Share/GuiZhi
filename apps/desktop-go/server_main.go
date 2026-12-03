//go:build server

package main

// guizhi-server 入口（归知 2.0 / M1-A）：Linux 纯 Go 静态二进制，无窗口、无 WebView。
// 子命令：serve（默认）、import-desktop、backup、healthcheck、version。
// 环境变量见 apps/server/docker-compose.example.yml。机密（GUIZHI_AUTH_TOKEN、GUIZHI_MASTER_KEY）不进日志。
// Headless server entry; secrets are never logged.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// explainSQLiteOpenError 在服务端无需把错误翻成桌面端的用户提示。
func explainSQLiteOpenError(err error) error { return err }

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func main() {
	log.SetFlags(log.LstdFlags)
	cmd, args := "serve", os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = runServe()
	case "import-desktop":
		err = runImportDesktopCmd(args)
	case "backup":
		err = runBackupCmd(args)
	case "healthcheck":
		err = runHealthcheck()
	case "version":
		fmt.Println(serverVersion)
	default:
		err = fmt.Errorf("未知子命令 %q（可用：serve、import-desktop、backup、healthcheck、version）", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "guizhi-server:", err)
		os.Exit(1)
	}
}

func runServe() error {
	dataDir := envOr("GUIZHI_DATA_DIR", "/data")
	listen := envOr("GUIZHI_LISTEN", "0.0.0.0:8790")
	adminToken := os.Getenv("GUIZHI_AUTH_TOKEN")
	masterKey := os.Getenv(masterKeyEnv)
	if strings.TrimSpace(adminToken) == "" {
		return errors.New("必须设置 GUIZHI_AUTH_TOKEN（管理密码），拒绝无鉴权启动")
	}
	box, err := newSecretBox(masterKey)
	if err != nil {
		return err
	}
	if box == nil {
		log.Printf("[server] 未配置 %s：将拒绝保存外部服务密钥（API Key 等）", masterKeyEnv)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	prepareServerTempDir(dataDir)
	rt, err := bootServerLibrary(ctx, dataDir, box)
	if err != nil {
		return err
	}
	defer rt.Shutdown()
	hs, err := NewHTTPServer(ServerOptions{
		Lib: rt.Lib, Bridge: rt.Bridge, DataDir: dataDir,
		WebDistDir: envOr("GUIZHI_WEB_DIST", "/app/web"),
		MasterKey:  masterKey, AdminToken: adminToken,
		TrustProxy: envOr("GUIZHI_TRUST_PROXY", "") == "1",
		MCPHandler: newRemoteMCPHandler(rt.Lib, rt.Paths.ConfigDir(), nil),
	})
	if err != nil {
		return err
	}
	defer hs.Close()
	stopBackup := startBackupFromEnv(ctx, rt.Paths)
	defer stopBackup()

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败：%w", listen, err)
	}
	srv := &http.Server{
		Handler:           hs,
		ReadHeaderTimeout: 10 * time.Second, // 不设 Read/WriteTimeout：SSE、AI 流式与大文件上传都是长连接
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Printf("[server] guizhi-server %s 已监听 %s，数据目录 %s", serverVersion, ln.Addr(), dataDir)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Printf("[server] 收到退出信号，正在关闭")
	hs.Close() // 先断开 SSE，否则 Shutdown 会一直等这些长连接
	sctx, scancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer scancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
	}
	return nil
}

// prepareServerTempDir 把临时目录收进数据卷：容器常见「只读根 + 64 MiB /tmp tmpfs」，下载大音视频会撑爆。
// 清理上次异常退出遗留的 guizhi-* 临时项；用户已显式设置 TMPDIR 时尊重其选择。
func prepareServerTempDir(dataDir string) {
	tmpDir := filepath.Join(dataDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		log.Printf("[server] 无法创建临时目录 %s：%v", tmpDir, err)
		return
	}
	if entries, err := os.ReadDir(tmpDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "guizhi-") {
				_ = os.RemoveAll(filepath.Join(tmpDir, e.Name()))
			}
		}
	}
	if os.Getenv("TMPDIR") == "" {
		_ = os.Setenv("TMPDIR", tmpDir)
	}
}

// startBackupFromEnv 按 GUIZHI_BACKUP_* 启动定时备份；间隔为 0 表示关闭。
func startBackupFromEnv(ctx context.Context, paths Paths) func() {
	interval, err := time.ParseDuration(envOr("GUIZHI_BACKUP_INTERVAL", "24h"))
	if err != nil || interval < 0 {
		log.Printf("[backup] GUIZHI_BACKUP_INTERVAL 无效，定时备份关闭")
		return func() {}
	}
	if interval == 0 {
		return func() {}
	}
	keep, _ := strconv.Atoi(envOr("GUIZHI_BACKUP_KEEP", "14"))
	return startServerBackupLoop(ctx, paths, envOr("GUIZHI_BACKUP_DIR", filepath.Join(paths.UserData, "server-backups")), keep, interval)
}

func runBackupCmd(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	data := fs.String("data", envOr("GUIZHI_DATA_DIR", "/data"), "服务端数据目录")
	out := fs.String("out", "", "备份输出目录（默认 GUIZHI_BACKUP_DIR 或 <data>/server-backups）")
	keep := fs.Int("keep", 14, "保留的备份份数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths := Paths{UserData: *data}
	dir := *out
	if dir == "" {
		dir = envOr("GUIZHI_BACKUP_DIR", filepath.Join(paths.UserData, "server-backups"))
	}
	res, err := runServerBackup(paths, dir, *keep, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("备份完成：%s（新增媒体 %d 个，清理旧快照 %d 份）\n", res.DBFile, res.MediaCopied, res.Pruned)
	return nil
}

func runImportDesktopCmd(args []string) error {
	fs := flag.NewFlagSet("import-desktop", flag.ContinueOnError)
	src := fs.String("src", "", "桌面端 userData 目录或 .guizhi-backup 文件")
	dest := fs.String("dest", envOr("GUIZHI_DATA_DIR", "/data"), "服务端数据目录（须为空）")
	password := fs.String("password", os.Getenv("GUIZHI_IMPORT_PASSWORD"), ".guizhi-backup 的口令（也可用环境变量 GUIZHI_IMPORT_PASSWORD）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *src == "" {
		return errors.New("缺少 --src")
	}
	res, err := importDesktop(context.Background(), *src, *dest, *password)
	if err != nil {
		return err
	}
	fmt.Printf("导入完成（%s）：数据库 %s，图片 %d、视频 %d\n", res.Kind, res.DatabasePath, res.ImagesCopied, res.VideosCopied)
	return nil
}

// runHealthcheck 供 Docker HEALTHCHECK：访问本机 /healthz，非 200 即失败。
func runHealthcheck() error {
	_, port, err := net.SplitHostPort(envOr("GUIZHI_LISTEN", "0.0.0.0:8790"))
	if err != nil {
		return err
	}
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz 返回 %d", resp.StatusCode)
	}
	return nil
}