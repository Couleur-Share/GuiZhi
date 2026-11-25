package main

// Windows：把进程工作集裁剪到最小（SetProcessWorkingSetSize(-1, -1)），让任务管理器里的「内存」
// 在托盘态立刻回落；被换出的页下次访问时按需换入。GUIZHI_DISABLE_WS_TRIM=1 可关闭（排查换入抖动时用）。

import (
	"log"
	"os"
	"syscall"
)

var (
	memKernel32                  = syscall.NewLazyDLL("kernel32.dll")
	memProcSetProcessWorkingSize = memKernel32.NewProc("SetProcessWorkingSetSize")
)

// trimWorkingSet 裁剪当前进程工作集；失败只记日志（系统错误码，不含敏感信息），不影响调用方。
func trimWorkingSet() {
	if os.Getenv("GUIZHI_DISABLE_WS_TRIM") == "1" {
		return
	}
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		log.Printf("[mem] 获取当前进程句柄失败：%v", err)
		return
	}
	// 两个 -1（全 1 位）表示「清空工作集」。
	r1, _, callErr := memProcSetProcessWorkingSize.Call(uintptr(h), ^uintptr(0), ^uintptr(0))
	if r1 == 0 {
		log.Printf("[mem] 裁剪工作集失败：%v", callErr)
	}
}
