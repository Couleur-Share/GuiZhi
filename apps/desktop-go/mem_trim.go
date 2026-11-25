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
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

const (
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

// TrimMemory 在托盘收起等空闲时机回收可重建的缓存并归还内存：
// 空闲的 goja 引擎与内置库 → 语义向量缓存（强制清空）→ 进程级 GC / 工作集裁剪。
// l 可为 nil（只做引擎回收与进程裁剪）。
func (l *Library) TrimMemory(reason string) {
	evictIdleJSEngines()
	if l != nil {
		l.sem.evictIdle(true)
	}
	trimProcessMemory(reason)
}
