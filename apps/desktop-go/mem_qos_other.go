//go:build !windows

package main

// 非 Windows：没有 EcoQoS 与进程内存优先级，空操作（桌面外壳只面向 Windows，此文件仅保证其他平台能编译与跑通用测试）。

// bgQoSController 与 Windows 实现同名同签名，不做任何事。
type bgQoSController struct{}

var processBGQoS = &bgQoSController{}

// setProcessBackgroundMode 永远返回 false：没有触发系统切换。
func setProcessBackgroundMode(background bool) bool { return false }

func (c *bgQoSController) setProcessBackgroundMode(background bool) bool { return false }
