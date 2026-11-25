//go:build windows

package main

import (
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

// recordingQoS 返回一个把每次系统切换记下来的控制器。
func recordingQoS() (*bgQoSController, *[]bool) {
	var calls []bool
	c := &bgQoSController{apply: func(bg bool) { calls = append(calls, bg) }}
	return c, &calls
}

// 结构体布局必须与 Win32 ABI 一致：MEMORY_PRIORITY_INFORMATION 4 字节、PROCESS_POWER_THROTTLING_STATE 12 字节。
func TestBgQoSABILayout(t *testing.T) {
	if got := unsafe.Sizeof(memoryPriorityInfo{}); got != 4 {
		t.Errorf("memoryPriorityInfo 大小 = %d，期望 4", got)
	}
	if got := unsafe.Sizeof(processPowerThrottlingState{}); got != 12 {
		t.Errorf("processPowerThrottlingState 大小 = %d，期望 12", got)
	}
}

// 初始为前台态：设前台不触发；同一状态重复设置只触发一次。
func TestProcessBackgroundModeDedup(t *testing.T) {
	t.Setenv("GUIZHI_DISABLE_BG_QOS", "")
	c, calls := recordingQoS()
	if c.setProcessBackgroundMode(false) {
		t.Error("初始就是前台态，设前台不应触发系统切换")
	}
	if !c.setProcessBackgroundMode(true) {
		t.Error("前台 → 后台应触发系统切换")
	}
	if c.setProcessBackgroundMode(true) {
		t.Error("重复进入后台不应再触发")
	}
	if want := []bool{true}; len(*calls) != 1 || (*calls)[0] != want[0] {
		t.Errorf("系统调用记录 %v，期望 %v", *calls, want)
	}
}

// 前后台来回切换：每次真实变化都触发，顺序与参数正确。
func TestProcessBackgroundModeRoundTrip(t *testing.T) {
	t.Setenv("GUIZHI_DISABLE_BG_QOS", "")
	c, calls := recordingQoS()
	for i, bg := range []bool{true, false, true, false} {
		if !c.setProcessBackgroundMode(bg) {
			t.Errorf("第 %d 次切换（background=%v）应触发", i, bg)
		}
		if c.setProcessBackgroundMode(bg) {
			t.Errorf("第 %d 次重复切换（background=%v）不应触发", i, bg)
		}
	}
	want := []bool{true, false, true, false}
	if len(*calls) != len(want) {
		t.Fatalf("系统调用记录 %v，期望 %v", *calls, want)
	}
	for i := range want {
		if (*calls)[i] != want[i] {
			t.Fatalf("系统调用记录 %v，期望 %v", *calls, want)
		}
	}
}

// GUIZHI_DISABLE_BG_QOS=1：任何切换都跳过且不记状态；关掉开关后恢复正常。
func TestProcessBackgroundModeEnvDisable(t *testing.T) {
	t.Setenv("GUIZHI_DISABLE_BG_QOS", "1")
	c, calls := recordingQoS()
	if c.setProcessBackgroundMode(true) || len(*calls) != 0 {
		t.Fatalf("开关打开时不应触发：calls=%v", *calls)
	}
	t.Setenv("GUIZHI_DISABLE_BG_QOS", "")
	if !c.setProcessBackgroundMode(true) {
		t.Error("开关关闭后进入后台应触发（被跳过的调用不记状态）")
	}
}

// 并发切换：互斥锁保证状态与调用记录一致（-race 下无数据竞争，最终系统调用次数与状态翻转次数相符）。
func TestProcessBackgroundModeConcurrent(t *testing.T) {
	t.Setenv("GUIZHI_DISABLE_BG_QOS", "")
	var mu sync.Mutex
	n := 0
	c := &bgQoSController{apply: func(bool) { mu.Lock(); n++; mu.Unlock() }}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(bg bool) {
			defer wg.Done()
			c.setProcessBackgroundMode(bg)
		}(i%2 == 0)
	}
	wg.Wait()
	c.mu.Lock()
	final := c.background
	c.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	// 初始前台：翻转次数奇偶性决定终态。
	if (n%2 == 1) != final {
		t.Errorf("终态 background=%v 与系统调用次数 %d 不一致", final, n)
	}
}

// Windows 上真实调用一次：先设后台再恢复常态，两步系统调用都应成功（SetProcessInformation 需要 Windows 8+，EcoQoS 需要 Win10 1709+）。
func TestProcessBackgroundModeRealSystemCall(t *testing.T) {
	if procSetProcessInformation.Find() != nil {
		t.Skip("SetProcessInformation 不可用")
	}
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	defer applyProcessBackgroundMode(false) // 无论成败都回到常态，避免影响同进程的其他测试

	for _, bg := range []bool{true, false} {
		throttle := processPowerThrottlingState{
			Version:     powerThrottlingCurrentVersion,
			ControlMask: powerThrottlingExecutionSpeed | powerThrottlingIgnoreTimerRes,
		}
		prio := memoryPriorityInfo{MemoryPriority: memoryPriorityNormal}
		if bg {
			throttle.StateMask = powerThrottlingExecutionSpeed | powerThrottlingIgnoreTimerRes
			prio.MemoryPriority = memoryPriorityVeryLow
		}
		if err := setProcessInformation(h, processPowerThrottling, unsafe.Pointer(&throttle), unsafe.Sizeof(throttle)); err != nil {
			t.Errorf("EcoQoS（background=%v）失败：%v", bg, err)
		}
		if err := setProcessInformation(h, processMemoryPriority, unsafe.Pointer(&prio), unsafe.Sizeof(prio)); err != nil {
			t.Errorf("内存优先级（background=%v）失败：%v", bg, err)
		}
	}
}
