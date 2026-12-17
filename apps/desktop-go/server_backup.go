package main

// 服务端在线备份（归知 2.0 / M1-A）：对运行中的库执行 VACUUM INTO（WAL 下读写不中断），并把媒体增量镜像到备份目录，
// 数据库快照按保留份数滚动。由进程内定时器（GUIZHI_BACKUP_INTERVAL）或命令 `guizhi-server backup` 触发；
// 备份目录的异地加密与失败告警属于宿主机运维（见部署契约），这里只保证本机副本一致、可恢复。
// Online backup: VACUUM INTO + incremental media mirror + rolling retention.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

const defaultBackupKeep = 14

var serverBackupNameRe = regexp.MustCompile(`^knowledge-\d{8}-\d{6}(-\d+)?\.db$`)

type serverBackupResult struct {
	DBFile      string `json:"dbFile"`
	MediaCopied int    `json:"mediaCopied"`
	Pruned      int    `json:"pruned"`
}

// runServerBackup 生成一份数据库快照 + 增量媒体镜像，并清理超出保留份数的旧快照。
func runServerBackup(paths Paths, outDir string, keep int, now time.Time) (res serverBackupResult, err error) {
	if keep < 1 {
		keep = defaultBackupKeep
	}
	if outDir == "" {
		return res, errors.New("未指定备份目录")
	}
	if err = os.MkdirAll(outDir, 0o700); err != nil {
		return res, err
	}
	base := "knowledge-" + now.UTC().Format("20060102-150405")
	name, n := base+".db", 1
	for {
		if _, serr := os.Stat(filepath.Join(outDir, name)); serr != nil {
			break
		}
		name = fmt.Sprintf("%s-%d.db", base, n)
		n++
	}
	tmp := filepath.Join(outDir, name+".partial")
	_ = os.Remove(tmp)
	if err = vacuumInto(paths.DatabasePath(), tmp); err != nil {
		_ = os.Remove(tmp)
		return res, fmt.Errorf("数据库快照失败：%w", err)
	}
	if err = os.Rename(tmp, filepath.Join(outDir, name)); err != nil {
		_ = os.Remove(tmp)
		return res, err
	}
	res.DBFile = name
	for kind, src := range map[string]string{"images": paths.ImagesDir(), "videos": paths.VideosDir()} {
		c, merr := mirrorMedia(src, filepath.Join(outDir, "media", kind))
		res.MediaCopied += c
		if merr != nil {
			return res, fmt.Errorf("媒体备份失败（%s）：%w", kind, merr)
		}
	}
	res.Pruned = pruneServerBackups(outDir, keep)
	return res, nil
}

// mirrorMedia 把 src 里的普通文件复制到 dst（只补缺失或大小不同的）；返回复制数量。符号链接与子目录忽略。
func mirrorMedia(src, dst string) (int, error) {
	entries, err := os.ReadDir(src)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return 0, err
	}
	copied := 0
	for _, e := range entries {
		if !mediaNameRe.MatchString(e.Name()) {
			continue
		}
		si, err := e.Info()
		if err != nil || !si.Mode().IsRegular() {
			continue
		}
		target := filepath.Join(dst, e.Name())
		if di, err := os.Stat(target); err == nil && di.Size() == si.Size() {
			continue
		}
		if err := copyFileAtomic(filepath.Join(src, e.Name()), target); err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".partial"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// pruneServerBackups 只删除符合命名规范的快照文件，保留最新 keep 份；返回删除数量。
func pruneServerBackups(dir string, keep int) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && serverBackupNameRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	removed := 0
	for i := keep; i < len(names); i++ {
		if os.Remove(filepath.Join(dir, names[i])) == nil {
			removed++
		}
	}
	return removed
}

// startServerBackupLoop 按间隔定时备份；interval<=0 不启动。返回的函数幂等停止循环并等待在途备份结束。
func startServerBackupLoop(parent context.Context, paths Paths, outDir string, keep int, interval time.Duration) (stop func()) {
	if interval <= 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				res, err := runServerBackup(paths, outDir, keep, time.Now())
				if err != nil {
					log.Printf("[backup] 定时备份失败：%v", redactError(err.Error()))
					continue
				}
				log.Printf("[backup] 已生成 %s（新增媒体 %d，清理旧快照 %d）", res.DBFile, res.MediaCopied, res.Pruned)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
