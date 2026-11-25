//go:build !windows

package main

// 非 Windows：没有工作集概念可裁剪，空操作（桌面外壳只面向 Windows，此文件仅保证其他平台能编译与跑通用测试）。

func trimWorkingSet() {}
