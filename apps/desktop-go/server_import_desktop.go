package main

// 旧桌面库一次性迁入服务端（归知 2.0 / M1-A）：guizhi-server import-desktop --src <桌面 userData 目录 | .guizhi-backup>
// --dest <服务端数据目录> [--password <口令>]。
//   目录来源：对桌面库做一致性 VACUUM INTO（桌面正在运行也安全，WAL 内容一并带上），再复制 assets 图片/视频，最后跑完迁移；
//   便携备份：用口令解开 .guizhi-backup，经仓库恢复流程落到目标目录，最后跑完迁移。
// 不迁入 AI 配置（ai-models.json 等）：服务端要求在配置主密钥后重新录入密钥。
// 红线：目标目录已有库 / 媒体时拒绝覆盖；媒体只复制安全文件名的普通文件；不跟随符号链接。
// One-shot desktop → server migration; never overwrites existing data; AI config is intentionally not imported.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type importDesktopResult struct {
	Kind         string `json:"kind"` // userdata | portable
	DatabasePath string `json:"databasePath"`
	ImagesCopied int    `json:"imagesCopied"`
	VideosCopied int    `json:"videosCopied"`
}

func importDesktop(ctx context.Context, src, dest, password string) (res importDesktopResult, err error) {
	src, dest = filepath.Clean(src), filepath.Clean(dest)
	if src == "" || dest == "" || src == "." || dest == "." {
		return res, errors.New("--src 与 --dest 都必须指定")
	}
	if absSrc, e1 := filepath.Abs(src); e1 == nil {
		if absDest, e2 := filepath.Abs(dest); e2 == nil && absSrc == absDest {
			return res, errors.New("--src 与 --dest 不能相同")
		}
	}
	st, err := os.Stat(src)
	if err != nil {
		return res, fmt.Errorf("无法读取 --src：%w", err)
	}
	paths := Paths{UserData: dest}
	if err = checkImportTargetEmpty(paths); err != nil {
		return res, err
	}
	if err = os.MkdirAll(paths.DataDir(), 0o700); err != nil {
		return res, err
	}
	switch {
	case st.IsDir():
		res, err = importDesktopDir(src, paths)
	case strings.HasSuffix(strings.ToLower(src), ".guizhi-backup"):
		res, err = importDesktopPortable(src, paths, password)
	default:
		return res, errors.New("--src 必须是桌面 userData 目录或 .guizhi-backup 文件")
	}
	if err != nil {
		cleanupFailedImport(paths)
		return res, err
	}
	// 跑完迁移：旧库升级到当前结构（升级前备份写在 dest/backups）。
	lease, err := initDatabaseFile(ctx, paths.DatabasePath(), dbInitOptions{BackupsDir: paths.BackupsDir()})
	if err != nil {
		cleanupFailedImport(paths)
		return res, fmt.Errorf("迁移数据库失败：%w", err)
	}
	// 清除桌面端本机网络代理配置（如 Windows 本地 Clash 127.0.0.1:7897），避免迁到无头服务端后所有出站请求被拒。
	if err := clearDesktopLocalSettings(ctx, paths.DatabasePath()); err != nil {
		lease.release()
		cleanupFailedImport(paths)
		return res, fmt.Errorf("清理桌面本机设置失败：%w", err)
	}
	lease.release()
	res.DatabasePath = paths.DatabasePath()
	return res, nil
}

// clearDesktopLocalSettings 迁入服务端后移除依赖桌面本机环境的设置项（如本地代理）。
func clearDesktopLocalSettings(ctx context.Context, dbPath string) error {
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{BusyTimeout: dbWriteBusyTimeout})
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Transaction(ctx, []sqlite.Statement{{SQL: "DELETE FROM settings WHERE key = 'networkProxy'"}})
	return err
}

// checkImportTargetEmpty 目标已有库或媒体文件时拒绝，绝不覆盖现有数据。
func checkImportTargetEmpty(p Paths) error {
	if _, err := os.Stat(p.DatabasePath()); err == nil {
		return fmt.Errorf("目标目录已存在数据库（%s），拒绝覆盖；请换一个空目录", p.DatabasePath())
	}
	for _, d := range []string{p.ImagesDir(), p.VideosDir()} {
		if entries, err := os.ReadDir(d); err == nil && len(entries) > 0 {
			return fmt.Errorf("目标媒体目录非空（%s），拒绝覆盖", d)
		}
	}
	return nil
}

// cleanupFailedImport 失败后清掉本次写入的半成品，保持目标目录可重试。
func cleanupFailedImport(p Paths) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal", ".import-partial", ".clean"} {
		_ = os.Remove(p.DatabasePath() + suffix)
	}
	_ = os.RemoveAll(p.ImagesDir())
	_ = os.RemoveAll(p.VideosDir())
}

// locateDesktopData 在 --src 下找库：支持 userData 根（data/knowledge.db）或 data 目录本身（knowledge.db）。
func locateDesktopData(src string) (dbPath, assetsDir string, err error) {
	for _, base := range []string{filepath.Join(src, "data"), src} {
		db := filepath.Join(base, "knowledge.db")
		if st, e := os.Lstat(db); e == nil && st.Mode().IsRegular() {
			return db, filepath.Join(base, "assets"), nil
		}
	}
	return "", "", errors.New("在 --src 下找不到 knowledge.db（期望 <src>/data/knowledge.db）")
}

func importDesktopDir(src string, dest Paths) (importDesktopResult, error) {
	res := importDesktopResult{Kind: "userdata"}
	srcDB, srcAssets, err := locateDesktopData(src)
	if err != nil {
		return res, err
	}
	tmp := dest.DatabasePath() + ".import-partial"
	_ = os.Remove(tmp)
	if err := vacuumInto(srcDB, tmp); err != nil { // 一致性快照；不改动、不锁住源库
		_ = os.Remove(tmp)
		return res, fmt.Errorf("读取桌面数据库失败：%w", err)
	}
	if err := os.Rename(tmp, dest.DatabasePath()); err != nil {
		_ = os.Remove(tmp)
		return res, err
	}
	if res.ImagesCopied, err = mirrorMedia(filepath.Join(srcAssets, "images"), dest.ImagesDir()); err != nil {
		return res, fmt.Errorf("复制图片失败：%w", err)
	}
	if res.VideosCopied, err = mirrorMedia(filepath.Join(srcAssets, "videos"), dest.VideosDir()); err != nil {
		return res, fmt.Errorf("复制视频失败：%w", err)
	}
	return res, nil
}

func importDesktopPortable(archive string, dest Paths, password string) (res importDesktopResult, err error) {
	res.Kind = "portable"
	if password == "" {
		return res, errors.New("导入 .guizhi-backup 需要 --password（备份恢复口令）")
	}
	work, err := os.MkdirTemp(dest.UserData, ".import-work-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(work)
	repo := &backupRepository{
		paths:         repoPaths{RepositoryDir: filepath.Join(work, "repository"), ConfigDir: filepath.Join(work, "config-in")},
		schemaVersion: supportedSchemaVersion,
	}
	imp := repo.importPortable(archive, password)
	if !imp.Success || imp.Snapshot == nil {
		msg := imp.Error
		if msg == "" {
			msg = "未知原因"
		}
		return res, errors.New("无法解开便携备份：" + msg)
	}
	targets := restoreTargets{
		DatabasePath: dest.DatabasePath(), ImagesDir: dest.ImagesDir(), VideosDir: dest.VideosDir(),
		ConfigDir: filepath.Join(work, "config-out"), // 配置文件落到临时目录后随 work 一并丢弃：不迁入 AI 配置
	}
	noLive := func(string) (string, bool, error) { return "", false, nil } // 服务端没有「本机设置」可保留
	prepared, err := prepareRepositoryRestore(repo, imp.Snapshot.FileName, password, noLive, targets, nil)
	if err != nil {
		return res, fmt.Errorf("解开备份快照失败：%w", err)
	}
	if err := applyPreparedRepositoryRestore(prepared, targets); err != nil {
		return res, fmt.Errorf("写入服务端数据目录失败：%w", err)
	}
	res.ImagesCopied, res.VideosCopied = countFiles(dest.ImagesDir()), countFiles(dest.VideosDir())
	return res, nil
}

func countFiles(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.Type().IsRegular() {
			n++
		}
	}
	return n
}
