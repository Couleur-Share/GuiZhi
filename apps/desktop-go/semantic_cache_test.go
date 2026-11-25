package main

import (
	"sync/atomic"
	"testing"
	"time"
)

// 用假时钟推进时间，不真等 TTL。
func newSemanticClockState() (*semanticState, *atomic.Int64) {
	var off atomic.Int64
	base := time.Unix(2000, 0)
	return &semanticState{now: func() time.Time { return base.Add(time.Duration(off.Load())) }}, &off
}

func TestSemanticCacheIdleTTLEvictsOnAccess(t *testing.T) {
	s, off := newSemanticClockState()
	s.putCache("a", &semanticCache{dims: 2})
	off.Store(int64(semanticCacheIdleTTL - time.Second))
	if s.getCache("a") == nil {
		t.Fatal("未超时应命中")
	}
	// 命中刷新访问时间：再过 TTL-1s 仍应命中。
	off.Store(int64(2*semanticCacheIdleTTL - 2*time.Second))
	if s.getCache("a") == nil {
		t.Fatal("命中应刷新访问时间")
	}
	off.Store(int64(4 * semanticCacheIdleTTL))
	if s.getCache("a") != nil {
		t.Fatal("超时后应视为未命中")
	}
}

func TestSemanticCacheEvictIdleNonForce(t *testing.T) {
	s, off := newSemanticClockState()
	s.putCache("old", &semanticCache{})
	off.Store(int64(semanticCacheIdleTTL))
	s.putCache("fresh", &semanticCache{})
	if n := s.evictIdle(false); n != 1 {
		t.Fatalf("应只清理超时条目，实际 %d", n)
	}
	if s.getCache("fresh") == nil || s.getCache("old") != nil {
		t.Fatal("fresh 应保留、old 应被清理")
	}
}

func TestSemanticCacheEvictIdleForce(t *testing.T) {
	s, _ := newSemanticClockState()
	s.putCache("a", &semanticCache{})
	s.putCache("b", &semanticCache{})
	if n := s.evictIdle(true); n != 2 {
		t.Fatalf("force 应清空全部，实际 %d", n)
	}
	if n := s.evictIdle(true); n != 0 {
		t.Fatalf("空缓存应返回 0，实际 %d", n)
	}
}

func TestSemanticCacheInvalidateStillWorks(t *testing.T) {
	s, _ := newSemanticClockState()
	s.putCache("a", &semanticCache{})
	s.putCache("b", &semanticCache{})
	s.invalidate("a", false)
	if s.getCache("a") != nil || s.getCache("b") == nil {
		t.Fatal("invalidate 只应失效指定模型")
	}
	s.invalidate("", true)
	if s.getCache("b") != nil {
		t.Fatal("invalidate(all) 应清空")
	}
}
