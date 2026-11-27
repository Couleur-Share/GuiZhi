//go:build server

package main

// 服务端构建没有 mygo 采集子进程；测试入口 TestMain 仍会调用，恒为 false。
func runCaptureChildIfRequested() bool { return false }
