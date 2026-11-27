package main

import "errors"

// 以下三个是 Library 上系统外壳打开能力的统一入口（data_path.go 的 shell:openPath、updater_native.go 的更新器经它们调用）。
// 没有注入实现（单元测试）时给安全兜底：打开类返回错误，定位类什么都不做，绝不触发真实的系统窗口。
var errShellUnavailable = errors.New("系统外壳尚未接入")

func (l *Library) shellOpenExternal(url string) error {
	if l.openExternal == nil {
		return errShellUnavailable
	}
	return l.openExternal(url)
}

func (l *Library) shellOpenPath(path string) error {
	if l.openPath == nil {
		return errShellUnavailable
	}
	return l.openPath(path)
}

func (l *Library) shellShowItemInFolder(path string) {
	if l.showItemInFolder != nil {
		l.showItemInFolder(path)
	}
}
