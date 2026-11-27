package main

// Go 运行时内存治理：启动期的 GOGC / GOMEMLIMIT 默认值，以及收托盘等空闲时机的主动归还。
//
// 桌面端常驻进程的瓶颈不是吞吐而是驻留内存：默认 GOGC=100 会让堆涨到存活量的两倍，
// 且 Go 归还给系统的内存默认是惰性的。这里设置较紧的 GC 目标与 160 MiB 软上限，
// 并在托盘态时执行 GC → FreeOSMemory → （Windows）裁剪工作集。
// 用户显式设置的 GOGC / GOMEMLIMIT 环境变量优先，不被覆盖。
//
// Runtime memory tuning for the desktop shell: default GC target / soft limit and active trimming when idle.

import (
	"context"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

const (
	// sqliteRWCacheSizeKiB 是读写连接的页缓存上限（负数 = KiB，约 4 MiB）。
	sqliteRWCacheSizeKiB = -4000
	// sqliteROCacheSizeKiB 是只读连接的页缓存上限（约 2 MiB）。
	sqliteROCacheSizeKiB = -2000
	// sqliteShrinkTimeout 是单条 PRAGMA shrink_memory 的等待上限：连接正忙时放弃，不阻塞托盘裁剪。
	sqliteShrinkTimeout = 2 * time.Second

	// memDefaultGCPercent 是未设置 GOGC 时的 GC 目标百分比。
	memDefaultGCPercent = 60
	// memDefaultSoftLimit 是未设置 GOMEMLIMIT 时的软内存上限（160 MiB）。
	memDefaultSoftLimit int64 = 160 << 20
	// memTrimCooldown 是两次主动裁剪的最小间隔：避免托盘反复切换时连续触发整堆 GC。
	memTrimCooldown = 30 * time.Second
)

// runtimeMemoryTuner 把环境查询与运行时设置注入，便于单测验证「环境变量优先」。
type runtimeMemoryTuner struct {
	lookupEnv      func(string) (string, bool)
	setGCPercent   func(int) int
	setMemoryLimit func(int64) int64
}

// apply 只在对应环境变量未设置（不存在或空串）时写入默认值。
func (t runtimeMemoryTuner) apply() {
	if v, ok := t.lookupEnv("GOGC"); !ok || v == "" {
		t.setGCPercent(memDefaultGCPercent)
	}
	if v, ok := t.lookupEnv("GOMEMLIMIT"); !ok || v == "" {
		t.setMemoryLimit(memDefaultSoftLimit)
	}
}

// configureRuntimeMemory 配置桌面端的 GC 目标与软内存上限。
// 不放在 init()：由桌面模式的启动代码显式调用，测试与命令行子模式不受影响。
func configureRuntimeMemory() {
	runtimeMemoryTuner{lookupEnv: os.LookupEnv, setGCPercent: debug.SetGCPercent, setMemoryLimit: debug.SetMemoryLimit}.apply()
}

// trimThrottle 是并发安全的冷却节流：cooldown 内只放行第一次。
type trimThrottle struct {
	mu       sync.Mutex
	cooldown time.Duration
	now      func() time.Time // nil 用 time.Now
	last     time.Time
	started  bool
}

// allow 报告本次是否放行，并在放行时记录时间。
func (t *trimThrottle) allow() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now
	if t.now != nil {
		now = t.now
	}
	cur := now()
	if t.started && cur.Sub(t.last) < t.cooldown {
		return false
	}
	t.started, t.last = true, cur
	return true
}

// memTrimmer 把节流与各步骤注入，便于单测验证顺序与节流。
type memTrimmer struct {
	throttle    trimThrottle
	gc          func()
	freeOS      func()
	trimWorkSet func()
}

func (m *memTrimmer) trim() bool {
	if !m.throttle.allow() {
		return false
	}
	m.gc()
	m.freeOS()
	m.trimWorkSet()
	return true
}

var defaultMemTrimmer = &memTrimmer{
	throttle:    trimThrottle{cooldown: memTrimCooldown},
	gc:          runtime.GC,
	freeOS:      debug.FreeOSMemory,
	trimWorkSet: trimWorkingSet,
}

// trimProcessMemory 主动归还内存：runtime.GC → debug.FreeOSMemory →（Windows）裁剪工作集。
// 带 30 秒冷却，冷却期内跳过并返回 false；reason 仅用于调用方语义说明，不进日志。
func trimProcessMemory(reason string) bool {
	_ = reason
	return defaultMemTrimmer.trim()
}

// configureSQLiteMemory 给主进程的读写 / 只读连接设置页缓存上限，避免 FTS 检索与后台完整性检查后页缓存无限滞留。
// 任一连接为 nil 即跳过；失败只记日志，绝不阻断启动。日志只含 PRAGMA 与错误文本，不含库路径。
// Caps the SQLite page cache per connection; failures are logged and never block startup.
func configureSQLiteMemory(ctx context.Context, rw, ro *sqlite.DB) {
	for _, c := range []struct {
		db   *sqlite.DB
		kind string
		kib  int
	}{{rw, "读写", sqliteRWCacheSizeKiB}, {ro, "只读", sqliteROCacheSizeKiB}} {
		if c.db == nil {
			continue
		}
		if _, err := c.db.Execute(ctx, "PRAGMA cache_size = "+strconv.Itoa(c.kib)); err != nil {
			log.Printf("[db] 设置%s连接页缓存上限失败：%v", c.kind, err)
		}
	}
}

// shrinkSQLiteMemory 对读写 / 只读连接执行 PRAGMA shrink_memory，把空闲页缓存还给分配器。
// 连接正忙（超过 sqliteShrinkTimeout 拿不到）或失败时只记日志，不阻塞后续裁剪。l 为 nil 直接返回。
func (l *Library) shrinkSQLiteMemory() {
	if l == nil {
		return
	}
	shrink := func(db *sqlite.DB) {
		ctx, cancel := context.WithTimeout(context.Background(), sqliteShrinkTimeout)
		defer cancel()
		if _, err := db.Execute(ctx, "PRAGMA shrink_memory"); err != nil {
			log.Printf("[db] 收缩 SQLite 缓存失败：%v", err)
		}
	}
	if l.db != nil {
		shrink(l.db)
	}
	if l.ro != nil && l.ro != l.db {
		shrink(l.ro)
	}
}

// TrimMemory 在托盘收起等空闲时机回收可重建的缓存并归还内存：
// 空闲的 goja 引擎与内置库 → 语义向量缓存（强制清空）→ SQLite 页缓存 → 进程级 GC / 工作集裁剪。
// l 可为 nil（只做引擎回收与进程裁剪）。
func (l *Library) TrimMemory(reason string) {
	evictIdleJSEngines()
	if l != nil {
		l.sem.evictIdle(true)
		l.shrinkSQLiteMemory() // 必须先于进程级裁剪：先释放 SQLite 页，再 GC / 裁工作集才能带走
	}
	trimProcessMemory(reason)
}
