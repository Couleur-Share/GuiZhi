package main

// 通用「空闲回收」资源：按需构造、使用期间常驻、空闲超过 TTL 后自动销毁。
//
// 用途：goja 引擎（各约十几 MB）与 4.8 MB 的 reading_libraries.json 只在用户用到主题阅读 / 快照净化时才需要，
// 过去用 sync.Once 永久常驻；改由 idleResource 管理后，空闲几分钟即还给 GC，托盘态内存随之下降。
//
// 并发约定：
//   - 构造不持锁（单飞：同时 acquire 的多个调用只构造一次，其余等待结果），所以耗时构造不会阻塞 evictIfIdle；
//   - destroy 只在 inUse == 0 时、且在锁外调用，调用方持有的实例不会被销毁；
//   - 构造失败不缓存：下一次 acquire 会重试，避免一次偶发读文件失败锁死整个会话。
//
// Generic idle-evicting resource: lazily created, kept while in use, destroyed after the idle TTL.

import (
	"sync"
	"time"
)

// idleEngineTTL 是 goja 引擎与内置库资源的默认空闲 TTL。
const idleEngineTTL = 3 * time.Minute

// idleTimer 是可被停止的一次性定时器（time.Timer 满足）；测试可注入假实现。
type idleTimer interface{ Stop() bool }

type idleResource[T any] struct {
	ttl     time.Duration
	create  func() (T, error)
	destroy func(T) // 可为 nil
	// afterFunc 注入定时器实现；nil 时使用 time.AfterFunc。
	afterFunc func(d time.Duration, f func()) idleTimer

	mu       sync.Mutex
	val      T
	has      bool
	inUse    int
	gen      uint64 // 每次 acquire / 驱逐自增，使已挂起的过期回调失效
	timer    idleTimer
	creating chan struct{} // 非 nil 表示正在构造，构造完成后关闭
}

func newIdleResource[T any](ttl time.Duration, create func() (T, error), destroy func(T)) *idleResource[T] {
	return &idleResource[T]{ttl: ttl, create: create, destroy: destroy}
}

// acquire 取得实例并把 inUse 加一；调用方必须调用返回的 release（幂等）。
func (r *idleResource[T]) acquire() (val T, release func(), err error) {
	r.mu.Lock()
	for {
		if r.has {
			r.inUse++
			r.gen++
			r.stopTimerLocked()
			val = r.val
			r.mu.Unlock()
			var once sync.Once
			return val, func() { once.Do(r.release) }, nil
		}
		if wait := r.creating; wait != nil {
			r.mu.Unlock()
			<-wait
			r.mu.Lock()
			continue
		}
		done := make(chan struct{})
		r.creating = done
		r.mu.Unlock()
		v, cerr := r.createGuarded(done) // 锁外构造
		r.mu.Lock()
		r.creating = nil
		close(done)
		if cerr != nil {
			r.mu.Unlock()
			var zero T
			return zero, func() {}, cerr
		}
		r.val, r.has = v, true
	}
}

// createGuarded 调用 create；create panic 时先放行等待者再继续抛出，避免其余 acquire 永久阻塞。
func (r *idleResource[T]) createGuarded(done chan struct{}) (v T, err error) {
	ok := false
	defer func() {
		if !ok {
			r.mu.Lock()
			r.creating = nil
			close(done)
			r.mu.Unlock()
		}
	}()
	v, err = r.create()
	ok = true
	return v, err
}

func (r *idleResource[T]) release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inUse > 0 {
		r.inUse--
	}
	if r.inUse != 0 || !r.has || r.ttl <= 0 {
		return
	}
	r.stopTimerLocked()
	gen := r.gen
	after := r.afterFunc
	if after == nil {
		after = func(d time.Duration, f func()) idleTimer { return time.AfterFunc(d, f) }
	}
	r.timer = after(r.ttl, func() { r.expire(gen) })
}

// expire 是定时器回调：仍空闲且代次未变才销毁。
func (r *idleResource[T]) expire(gen uint64) {
	r.mu.Lock()
	if r.gen != gen || r.inUse != 0 || !r.has {
		r.mu.Unlock()
		return
	}
	v := r.takeLocked()
	r.mu.Unlock()
	r.destroyValue(v)
}

// evictIfIdle 立即销毁空闲实例；使用中或无实例返回 false。
func (r *idleResource[T]) evictIfIdle() bool {
	r.mu.Lock()
	if !r.has || r.inUse != 0 {
		r.mu.Unlock()
		return false
	}
	v := r.takeLocked()
	r.mu.Unlock()
	r.destroyValue(v)
	return true
}

// loaded 报告实例当前是否驻留（测试与诊断用）。
func (r *idleResource[T]) loaded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.has
}

func (r *idleResource[T]) takeLocked() T {
	v := r.val
	var zero T
	r.val, r.has = zero, false
	r.gen++
	r.stopTimerLocked()
	return v
}

func (r *idleResource[T]) stopTimerLocked() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
}

func (r *idleResource[T]) destroyValue(v T) {
	if r.destroy != nil {
		r.destroy(v)
	}
}

// evictIdleJSEngines 回收所有空闲的 goja 引擎与内置库资源；正在使用的不动。
// 托盘收起 / 内存压力时由 Library.TrimMemory 调用。
func evictIdleJSEngines() {
	themedEngineRes.evictIfIdle()
	themedLibsRes.evictIfIdle()
	pipelineRes.evictIfIdle()
	websnapRes.evictIfIdle()
}
