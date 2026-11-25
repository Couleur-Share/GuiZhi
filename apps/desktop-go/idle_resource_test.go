package main

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeIdleClock 是手动触发的假定时器：测试里不真等 TTL。
type fakeIdleClock struct {
	mu     sync.Mutex
	timers []*fakeIdleTimer
}

type fakeIdleTimer struct {
	d       time.Duration
	f       func()
	stopped bool
}

func (t *fakeIdleTimer) Stop() bool { t.stopped = true; return true }

func (c *fakeIdleClock) afterFunc(d time.Duration, f func()) idleTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeIdleTimer{d: d, f: f}
	c.timers = append(c.timers, t)
	return t
}

// fireAll 触发所有尚未停止的定时器（模拟 TTL 到期；已被 Stop 的不触发，但过期回调自身也有代次保护）。
func (c *fakeIdleClock) fireAll(includeStopped bool) {
	c.mu.Lock()
	ts := append([]*fakeIdleTimer(nil), c.timers...)
	c.mu.Unlock()
	for _, t := range ts {
		if includeStopped || !t.stopped {
			t.f()
		}
	}
}

type idleFixture struct {
	res       *idleResource[*int]
	clock     *fakeIdleClock
	created   atomic.Int32
	destroyed atomic.Int32
}

func newIdleFixture(createErr func() error) *idleFixture {
	f := &idleFixture{clock: &fakeIdleClock{}}
	f.res = newIdleResource(time.Minute, func() (*int, error) {
		if createErr != nil {
			if err := createErr(); err != nil {
				return nil, err
			}
		}
		n := int(f.created.Add(1))
		return &n, nil
	}, func(*int) { f.destroyed.Add(1) })
	f.res.afterFunc = f.clock.afterFunc
	return f
}

func TestIdleResourceReuseAndExpire(t *testing.T) {
	f := newIdleFixture(nil)
	v1, rel1, err := f.res.acquire()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.clock.timers) != 0 {
		t.Fatal("使用中不应有空闲定时器")
	}
	rel1()
	if len(f.clock.timers) != 1 || f.clock.timers[0].d != time.Minute {
		t.Fatal("释放后应启动 TTL 定时器")
	}
	v2, rel2, _ := f.res.acquire()
	if v1 != v2 || f.created.Load() != 1 {
		t.Fatal("TTL 内应复用同一实例")
	}
	if !f.clock.timers[0].stopped {
		t.Fatal("再次 acquire 应取消挂起的定时器")
	}
	// 被取消的旧定时器即使被触发（竞态），也因 inUse>0 / 代次变化而不能销毁。
	f.clock.fireAll(true)
	if f.destroyed.Load() != 0 || !f.res.loaded() {
		t.Fatal("使用中不得销毁")
	}
	rel2()
	f.clock.fireAll(false)
	if f.destroyed.Load() != 1 || f.res.loaded() {
		t.Fatal("空闲到期应销毁")
	}
	// 到期后再次 acquire 重新构造。
	v3, rel3, _ := f.res.acquire()
	defer rel3()
	if f.created.Load() != 2 || v3 == v1 {
		t.Fatal("销毁后应重建新实例")
	}
}

func TestIdleResourceStaleTimerGeneration(t *testing.T) {
	f := newIdleFixture(nil)
	_, rel, _ := f.res.acquire()
	rel()
	oldTimer := f.clock.timers[0]
	_, rel2, _ := f.res.acquire() // 代次推进
	rel2()                        // 新的定时器
	oldTimer.f()                  // 旧定时器迟到触发
	if f.destroyed.Load() != 0 || !f.res.loaded() {
		t.Fatal("旧代次的过期回调不得销毁")
	}
	f.clock.timers[1].f()
	if f.destroyed.Load() != 1 {
		t.Fatal("当前代次到期应销毁")
	}
}

func TestIdleResourceReleaseIdempotent(t *testing.T) {
	f := newIdleFixture(nil)
	_, relA, _ := f.res.acquire()
	_, relB, _ := f.res.acquire()
	relA()
	relA() // 重复释放不得多减一次
	if f.res.evictIfIdle() {
		t.Fatal("仍有一个使用者，不应被驱逐")
	}
	relB()
	if !f.res.evictIfIdle() || f.destroyed.Load() != 1 {
		t.Fatal("全部释放后应可驱逐")
	}
}

func TestIdleResourceEvictIfIdle(t *testing.T) {
	f := newIdleFixture(nil)
	if f.res.evictIfIdle() {
		t.Fatal("无实例应返回 false")
	}
	_, rel, _ := f.res.acquire()
	if f.res.evictIfIdle() {
		t.Fatal("使用中应返回 false")
	}
	rel()
	if !f.res.evictIfIdle() || f.res.loaded() || f.destroyed.Load() != 1 {
		t.Fatal("空闲时应立即销毁")
	}
	if !f.clock.timers[0].stopped {
		t.Fatal("驱逐应停掉定时器")
	}
}

func TestIdleResourceCreateErrorNotCached(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	f := newIdleFixture(func() error {
		if fail.Load() {
			return errors.New("读文件失败")
		}
		return nil
	})
	if _, rel, err := f.res.acquire(); err == nil {
		t.Fatal("应返回构造错误")
	} else {
		rel() // 失败时 release 也必须可安全调用
	}
	if f.res.loaded() {
		t.Fatal("失败不应驻留")
	}
	fail.Store(false)
	_, rel, err := f.res.acquire()
	if err != nil {
		t.Fatalf("失败后应可重试：%v", err)
	}
	rel()
}

func TestIdleResourceSingleFlightCreate(t *testing.T) {
	var creating atomic.Int32
	gate := make(chan struct{})
	res := newIdleResource(time.Minute, func() (*int, error) {
		creating.Add(1)
		<-gate
		n := 1
		return &n, nil
	}, nil)
	var wg sync.WaitGroup
	got := make([]*int, 8)
	for i := range got {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, rel, err := res.acquire()
			if err == nil {
				got[i] = v
				defer rel()
			}
		}(i)
	}
	time.Sleep(20 * time.Millisecond) // 让其余 goroutine 都进入等待
	// 构造期间 evictIfIdle 不应被阻塞（构造不持锁）。
	done := make(chan bool)
	go func() { done <- res.evictIfIdle() }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("构造中无实例，应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("evictIfIdle 被构造阻塞")
	}
	close(gate)
	wg.Wait()
	if creating.Load() != 1 {
		t.Fatalf("并发 acquire 应只构造一次，实际 %d", creating.Load())
	}
	for _, v := range got {
		if v != got[0] || v == nil {
			t.Fatal("所有调用应拿到同一实例")
		}
	}
}

func TestIdleResourceCreatePanicDoesNotDeadlock(t *testing.T) {
	var calls atomic.Int32
	res := newIdleResource(time.Minute, func() (*int, error) {
		if calls.Add(1) == 1 {
			panic("boom")
		}
		n := 1
		return &n, nil
	}, nil)
	func() {
		defer func() { _ = recover() }()
		_, _, _ = res.acquire()
	}()
	done := make(chan struct{})
	go func() {
		_, rel, _ := res.acquire()
		rel()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("构造 panic 后 acquire 永久阻塞")
	}
}

func TestIdleResourceRealTimerShortTTL(t *testing.T) {
	var destroyed atomic.Int32
	res := newIdleResource(30*time.Millisecond, func() (*int, error) { n := 1; return &n, nil }, func(*int) { destroyed.Add(1) })
	_, rel, _ := res.acquire()
	rel()
	deadline := time.Now().Add(2 * time.Second)
	for destroyed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if destroyed.Load() != 1 || res.loaded() {
		t.Fatal("短 TTL 后应由真实定时器销毁")
	}
}

// 管线运行时被回收后：事件循环 goroutine 退出、迟到的 post 不 panic；使用中不会被回收。
func TestIdleResourcePipelineRuntimeLifecycle(t *testing.T) {
	pipelineRes.evictIfIdle()
	rt, release, err := pipelineRes.acquire()
	if err != nil {
		t.Fatal(err)
	}
	if pipelineRes.evictIfIdle() {
		t.Fatal("使用中不得回收管线运行时")
	}
	release()
	if !pipelineRes.evictIfIdle() {
		t.Fatal("空闲后应可回收")
	}
	// 已关闭后迟到的 post 不得 panic、不得执行任务。
	rt.post(func() { t.Error("已关闭的运行时不应再执行任务") })
	// close 幂等。
	rt.close()
}

// 内置库与净化引擎：回收后再次使用会自动重建，结果不变。
func TestIdleResourceJSEnginesEvictAndRebuild(t *testing.T) {
	evictIdleJSEngines()
	first, err := snapshotEscapeText("<a & b>")
	if err != nil {
		t.Fatal(err)
	}
	if !websnapRes.loaded() {
		t.Fatal("调用后净化引擎应驻留")
	}
	evictIdleJSEngines()
	if websnapRes.loaded() {
		t.Fatal("evictIdleJSEngines 应回收空闲净化引擎")
	}
	second, err := snapshotEscapeText("<a & b>")
	if err != nil || second != first {
		t.Fatalf("重建后结果应一致：%q vs %q (%v)", second, first, err)
	}
	if fileExists(readingLibrariesPath()) {
		a, err := readingLibrary("components")
		if err != nil {
			t.Fatal(err)
		}
		evictIdleJSEngines()
		if themedLibsRes.loaded() {
			t.Fatal("内置库应被回收")
		}
		b, err := readingLibrary("components")
		if err != nil || a != b {
			t.Fatalf("重建后内置库应一致（%v）", err)
		}
		if _, err := readingLibrary("no-such-lib"); err == nil || err.Error() != "阅读组件资源读取失败：reading-libraries/no-such-lib" {
			t.Fatalf("缺失资源的错误文案应不变：%v", err)
		}
	}
}
