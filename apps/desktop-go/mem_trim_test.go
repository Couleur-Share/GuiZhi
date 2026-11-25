package main

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func tunerWith(env map[string]string, gc *[]int, limit *[]int64) runtimeMemoryTuner {
	return runtimeMemoryTuner{
		lookupEnv:      func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		setGCPercent:   func(p int) int { *gc = append(*gc, p); return 100 },
		setMemoryLimit: func(n int64) int64 { *limit = append(*limit, n); return 0 },
	}
}

func TestConfigureRuntimeMemoryDefaults(t *testing.T) {
	var gc []int
	var limit []int64
	tunerWith(map[string]string{}, &gc, &limit).apply()
	if len(gc) != 1 || gc[0] != 60 {
		t.Fatalf("GOGC 默认值应为 60，实际 %v", gc)
	}
	if len(limit) != 1 || limit[0] != 160<<20 {
		t.Fatalf("GOMEMLIMIT 默认值应为 160MiB，实际 %v", limit)
	}
}

func TestConfigureRuntimeMemoryEmptyEnvCountsAsUnset(t *testing.T) {
	var gc []int
	var limit []int64
	tunerWith(map[string]string{"GOGC": "", "GOMEMLIMIT": ""}, &gc, &limit).apply()
	if len(gc) != 1 || len(limit) != 1 {
		t.Fatalf("空串应视为未设置：gc=%v limit=%v", gc, limit)
	}
}

func TestConfigureRuntimeMemoryEnvWins(t *testing.T) {
	var gc []int
	var limit []int64
	tunerWith(map[string]string{"GOGC": "200", "GOMEMLIMIT": "1GiB"}, &gc, &limit).apply()
	if len(gc) != 0 || len(limit) != 0 {
		t.Fatalf("环境变量已设置时不应覆盖：gc=%v limit=%v", gc, limit)
	}
	// 只设一个：另一个仍取默认值。
	gc, limit = nil, nil
	tunerWith(map[string]string{"GOGC": "off"}, &gc, &limit).apply()
	if len(gc) != 0 || len(limit) != 1 {
		t.Fatalf("仅 GOGC 已设置：gc=%v limit=%v", gc, limit)
	}
}

func TestMemTrimThrottle(t *testing.T) {
	var cur atomic.Int64
	base := time.Unix(1000, 0)
	th := &trimThrottle{cooldown: 30 * time.Second, now: func() time.Time { return base.Add(time.Duration(cur.Load())) }}
	if !th.allow() {
		t.Fatal("首次应放行")
	}
	cur.Store(int64(29 * time.Second))
	if th.allow() {
		t.Fatal("冷却期内应跳过")
	}
	cur.Store(int64(30 * time.Second))
	if !th.allow() {
		t.Fatal("冷却期满应放行")
	}
}

func TestMemTrimStepsAndOrder(t *testing.T) {
	var steps []string
	now := time.Unix(1000, 0)
	m := &memTrimmer{
		throttle:    trimThrottle{cooldown: 30 * time.Second, now: func() time.Time { return now }},
		gc:          func() { steps = append(steps, "gc") },
		freeOS:      func() { steps = append(steps, "free") },
		trimWorkSet: func() { steps = append(steps, "ws") },
	}
	if !m.trim() {
		t.Fatal("首次应执行")
	}
	if m.trim() {
		t.Fatal("冷却期内不应再次执行")
	}
	want := []string{"gc", "free", "ws"}
	if len(steps) != len(want) {
		t.Fatalf("步骤 %v，期望 %v", steps, want)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Fatalf("步骤 %v，期望 %v", steps, want)
		}
	}
}

func TestMemTrimThrottleConcurrent(t *testing.T) {
	var runs atomic.Int32
	m := &memTrimmer{
		throttle:    trimThrottle{cooldown: time.Hour},
		gc:          func() { runs.Add(1) },
		freeOS:      func() {},
		trimWorkSet: func() {},
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); m.trim() }()
	}
	wg.Wait()
	if runs.Load() != 1 {
		t.Fatalf("并发下冷却期内只应执行一次，实际 %d", runs.Load())
	}
}

func TestMemTrimLibraryTrimMemory(t *testing.T) {
	// nil Library 不应 panic；非 nil 时强制清空语义缓存。
	(*Library)(nil).TrimMemory("test")
	l := &Library{}
	l.sem.putCache("m", &semanticCache{})
	l.TrimMemory("test")
	if got := l.sem.getCache("m"); got != nil {
		t.Fatal("TrimMemory 应清空语义缓存")
	}
}
