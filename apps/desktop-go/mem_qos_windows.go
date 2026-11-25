//go:build windows

package main

// Windows 11：托盘态 / 最小化挂起时把本进程切到后台模式——EcoQoS 效率模式（任务管理器亮绿叶）加极低内存优先级，
// 系统内存紧张时优先压缩 / 换出归知的冷页；窗口回到前台立即恢复常态。GUIZHI_DISABLE_BG_QOS=1 可关闭（排查后台卡顿时用）。
// 常量与结构体对齐 Win32 ABI（PROCESS_INFORMATION_CLASS、PROCESS_POWER_THROTTLING_STATE、MEMORY_PRIORITY_INFORMATION）。

import (
	"log"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

const (
	processMemoryPriority                = 0
	processPowerThrottling               = 4
	memoryPriorityVeryLow         uint32 = 1
	memoryPriorityNormal          uint32 = 5
	powerThrottlingCurrentVersion uint32 = 1
	powerThrottlingExecutionSpeed uint32 = 0x1
	powerThrottlingIgnoreTimerRes uint32 = 0x2
)

// memoryPriorityInfo 对应 MEMORY_PRIORITY_INFORMATION。
type memoryPriorityInfo struct {
	MemoryPriority uint32
}

// processPowerThrottlingState 对应 PROCESS_POWER_THROTTLING_STATE。
type processPowerThrottlingState struct {
	Version     uint32
	ControlMask uint32
	StateMask   uint32
}

var procSetProcessInformation = memKernel32.NewProc("SetProcessInformation")

// bgQoSController 记录进程当前处于前台还是后台态，只在状态真正变化时才调用系统 API（互斥锁保证并发调用按序生效）。
// apply 是实际切换系统状态的函数，测试里可换成记录器。
type bgQoSController struct {
	mu         sync.Mutex
	background bool // 初始为前台态
	apply      func(background bool)
}

// processBGQoS 是进程级单例，真实调用系统 API。
var processBGQoS = &bgQoSController{apply: applyProcessBackgroundMode}

// setProcessBackgroundMode 切换当前进程的后台模式；返回本次是否真正触发了系统切换（状态未变化或被 GUIZHI_DISABLE_BG_QOS=1 关闭时为 false）。
func setProcessBackgroundMode(background bool) bool {
	return processBGQoS.setProcessBackgroundMode(background)
}

func (c *bgQoSController) setProcessBackgroundMode(background bool) bool {
	if bgQoSDisabled() {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.background == background {
		return false
	}
	c.background = background
	if c.apply != nil {
		c.apply(background)
	}
	return true
}

// applyProcessBackgroundMode 是 bgQoSController 的系统实现：依次设置 EcoQoS 与内存优先级。
// 两个调用互相独立（旧版 Windows 可能只支持其中一个）；失败只记系统错误码，不含敏感信息，也不影响调用方。
func applyProcessBackgroundMode(background bool) {
	if procSetProcessInformation.Find() != nil {
		log.Printf("[mem] SetProcessInformation 不可用，跳过后台降级")
		return
	}
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		log.Printf("[mem] 获取当前进程句柄失败：%v", err)
		return
	}
	throttle := processPowerThrottlingState{
		Version:     powerThrottlingCurrentVersion,
		ControlMask: powerThrottlingExecutionSpeed | powerThrottlingIgnoreTimerRes,
	}
	prio := memoryPriorityInfo{MemoryPriority: memoryPriorityNormal}
	if background {
		throttle.StateMask = powerThrottlingExecutionSpeed | powerThrottlingIgnoreTimerRes
		prio.MemoryPriority = memoryPriorityVeryLow
	}
	if err := setProcessInformation(h, processPowerThrottling, unsafe.Pointer(&throttle), unsafe.Sizeof(throttle)); err != nil {
		log.Printf("[mem] 设置 EcoQoS 失败（background=%v）：%v", background, err)
	}
	if err := setProcessInformation(h, processMemoryPriority, unsafe.Pointer(&prio), unsafe.Sizeof(prio)); err != nil {
		log.Printf("[mem] 设置内存优先级失败（background=%v）：%v", background, err)
	}
}

// setProcessInformation 调用 kernel32!SetProcessInformation；失败返回系统错误。
func setProcessInformation(h syscall.Handle, class int, info unsafe.Pointer, size uintptr) error {
	r1, _, callErr := procSetProcessInformation.Call(uintptr(h), uintptr(class), uintptr(info), size)
	if r1 == 0 {
		return callErr
	}
	return nil
}

// bgQoSDisabled 报告逃生开关是否打开。
func bgQoSDisabled() bool { return os.Getenv("GUIZHI_DISABLE_BG_QOS") == "1" }
