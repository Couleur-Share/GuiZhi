package app

// Root 的外壳接线：跨线程任务队列、关闭对话框、界面命令与网页岛的收拢。
// 窗口 API（显隐、托盘）在 Host（shell.go）里，这里是界面线程一侧。

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"guizhi-mygo-shell/native/services"
	"guizhi-mygo-shell/native/settings"
	"guizhi-mygo-shell/viva/island"
	"guizhi-mygo-shell/viva/kit"
	"guizhi-mygo-shell/viva/locales"
	"guizhi-mygo-shell/viva/screens/shell"
)

// shellState 是 Root 里和外壳接线有关的状态。
type shellState struct {
	// invalidate 请求重绘（任意 goroutine；可为空）。窗口隐藏时 Viva 仍会在重绘之前调用 OnWake，所以任务不会卡在隐藏的窗口里。
	invalidate func()

	// islands 登记当前开着的网页岛：窗口收到托盘时先销毁它们（WebView 子进程只在窗口可见时存在）。
	islands island.Group

	// pendingCloseDialog 是外壳（任意 goroutine）要求弹出关闭对话框的请求；界面线程在下一次排空时消费。
	pendingCloseDialog atomic.Bool

	tasksMu sync.Mutex
	tasks   []func()

	// 最小化延时释放（OnMinimize）：minMu 保护以下字段。窗口线程写、定时器 goroutine 读，所以带锁。
	minMu        sync.Mutex
	minimized    bool        // 窗口此刻是否最小化
	minGen       uint64      // 每次最小化状态变化或关根时递增：过期的定时器据此作废
	minTimer     *time.Timer // 等待中的释放定时器；nil 表示没有
	minRootClose bool        // 根已关闭：不再启动定时器

	// bgTrimmed 表示已进入后台裁剪态（notifyHiddenTrim 置位）：窗口回到前台时只有它为真才通知 OnForegroundRestore，
	// 平时切窗、点击触发的 OnActivate 不会重复调用恢复回调。
	bgTrimmed atomic.Bool
}

// minimizeDelay 是最小化多久后释放只读岛与壁纸缓存；负数表示不释放。
func (r *Root) minimizeDelay() time.Duration {
	if d := r.opts.MinimizeIdleDelay; d != 0 {
		return d
	}
	return defaultMinimizeIdleDelay
}

// OnMinimize 是 Config.OnMinimize（窗口线程）：窗口最小化超过 MinimizeIdleDelay 仍没恢复，就在界面线程上
// 挂起只读阅读岛（含图片查看岛，编辑态的阅读岛不动）、释放壁纸缓存并通知 OnHiddenTrim；恢复窗口时取消等待并请求重绘，
// 让下一帧按需重新读取壁纸与重开阅读岛。
func (r *Root) OnMinimize(minimized bool) {
	r.minMu.Lock()
	r.stopMinimizeTimerLocked()
	r.minimized = minimized
	delay := r.minimizeDelay()
	if minimized && delay >= 0 && !r.minRootClose {
		gen := r.minGen
		r.minTimer = time.AfterFunc(delay, func() { r.minimizeIdle(gen) })
	}
	r.minMu.Unlock()
	if !minimized {
		r.notifyForegroundRestore()
		r.wake()
	}
}

// OnActivate 是 Config.OnActivate（窗口线程）：窗口成为活动窗口时，若此前进入过后台裁剪态就通知外壳恢复常态；
// 否则什么也不做（用户平时切窗不会反复触发）。
func (r *Root) OnActivate() { r.notifyForegroundRestore() }

// stopMinimizeTimerLocked 取消等待中的定时器并让已经触发、尚未执行的回调作废（minMu 已持有）。
func (r *Root) stopMinimizeTimerLocked() {
	r.minGen++
	if r.minTimer != nil {
		r.minTimer.Stop()
		r.minTimer = nil
	}
}

// stopMinimizeTimer 关根时取消定时器，之后不再启动新的。
func (r *Root) stopMinimizeTimer() {
	r.minMu.Lock()
	r.minRootClose = true
	r.stopMinimizeTimerLocked()
	r.minMu.Unlock()
}

// minimizeStill 报告 gen 代的最小化等待是否仍然有效（窗口仍最小化、期间没有恢复或关根）。
func (r *Root) minimizeStill(gen uint64) bool {
	r.minMu.Lock()
	defer r.minMu.Unlock()
	return r.minimized && r.minGen == gen && !r.minRootClose
}

// minimizeIdle 在定时器 goroutine 里到期：窗口状态只能在界面线程上动，所以排到界面线程，执行前再确认一次仍在最小化。
func (r *Root) minimizeIdle(gen uint64) {
	if !r.minimizeStill(gen) {
		return
	}
	r.runOnUI(func() {
		if !r.minimizeStill(gen) {
			return
		}
		if r.library != nil {
			r.library.SuspendReadOnlyReader()
		}
		r.releaseWallpaper()
		r.notifyHiddenTrim()
	})
}

// notifyHiddenTrim 在后台 goroutine 里调用 OnHiddenTrim（外壳裁剪内存可能较慢，不能卡住窗口线程）。
// 同时标记进入后台裁剪态（bgTrimmed），窗口回到前台时据此通知 OnForegroundRestore。
func (r *Root) notifyHiddenTrim() {
	r.bgTrimmed.Store(true)
	if fn := r.opts.OnHiddenTrim; fn != nil {
		log := r.opts.Services.Log
		go func() {
			defer func() {
				if rec := recover(); rec != nil && log != nil {
					log.AppError("native", "memory-trim", fmt.Sprintf("panic: %v", rec))
				}
			}()
			fn()
			// 裁剪较慢：若它还没跑完窗口就回到了前台，恢复回调可能抢在 fn 里「进入后台」之前执行，
			// 导致进程停在后台模式。这里补发一次恢复（外壳的切换按状态去重，重复调用无副作用）。
			if !r.bgTrimmed.Load() {
				r.runForegroundRestore()
			}
		}()
	}
}

// notifyForegroundRestore 在窗口回到前台（显示、取消最小化、被激活）时调用：仅当此前进入过后台裁剪态才在后台 goroutine 里
// 调用 OnForegroundRestore，避免普通切窗反复触发；回调不阻塞窗口线程，panic 被接住并留痕。
func (r *Root) notifyForegroundRestore() {
	if !r.bgTrimmed.CompareAndSwap(true, false) {
		return
	}
	if r.opts.OnForegroundRestore != nil {
		go r.runForegroundRestore()
	}
}

// runForegroundRestore 同步调用 OnForegroundRestore，并接住 panic（日志动作名是诊断用的英文标识）。
func (r *Root) runForegroundRestore() {
	fn := r.opts.OnForegroundRestore
	if fn == nil {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			if log := r.opts.Services.Log; log != nil {
				log.AppError("native", "memory-qos", fmt.Sprintf("panic: %v", rec))
			}
		}
	}()
	fn()
}

// wake 请求重绘（也就是请求一次 OnWake）。
func (r *Root) wake() {
	if r.invalidate != nil {
		r.invalidate()
	}
}

// runOnUI 把 fn 排到界面线程上执行：窗口线程在下一次 OnWake 或下一帧开头排空队列。任意 goroutine。
func (r *Root) runOnUI(fn func()) {
	r.tasksMu.Lock()
	r.tasks = append(r.tasks, fn)
	r.tasksMu.Unlock()
	r.wake()
}

// DrainShell 在窗口线程上执行排队的任务，并把外壳「弹关闭对话框」的请求落到窗口状态上。
// Run 把它挂在 Config.OnWake（窗口隐藏时也会跑）上，View 每帧开头再调一次（无头测试没有 OnWake）。
func (r *Root) DrainShell() {
	r.tasksMu.Lock()
	tasks := r.tasks
	r.tasks = nil
	r.tasksMu.Unlock()
	for _, fn := range tasks {
		fn()
	}
	if r.pendingCloseDialog.Swap(false) {
		r.win.CloseDialogOpen = true
	}
}

// closeIslands 销毁全部网页岛（窗口收到托盘之前）。
func (r *Root) closeIslands() { r.islands.CloseAll() }

// showCloseDialog 让界面弹出关闭对话框（渲染层 window:showCloseDialog → setShowCloseDialog(true)）。任意 goroutine。
func (r *Root) showCloseDialog() {
	r.pendingCloseDialog.Store(true)
	r.wake()
}

// dispatch 把外壳命令排到界面线程上执行。任意 goroutine。
func (r *Root) dispatch(cmd Command) {
	r.runOnUI(func() { r.applyCommand(cmd) })
}

// applyCommand 在界面线程上执行外壳命令。
func (r *Root) applyCommand(cmd Command) {
	switch cmd {
	case CommandOpenSettings:
		r.win.Page = shell.PageSettings
		return
	case CommandNewItem:
		r.win.Page = shell.PageHome // 渲染层先回到主页，再请求快速采集
		if r.openCapture() {
			return
		}
	case CommandShortcutNewItem:
		// 快捷键只发事件、不切页面：停在设置页时它不会把人带回主页，对话框直接盖在当前页上。
		if r.openCapture() {
			return
		}
	case CommandOpenUpdater:
		r.overlay.update.Open() // 托盘「检查更新」：打开更新对话框并检查（渲染层 open-update-dialog）
		return
	case CommandFocusSearch:
		// search 快捷键（全局或局部）：打开全局命令面板（渲染层 shortcut:search）。
		r.overlay.shortcuts.Trigger(services.ShortcutSearch)
		return
	}
	// 没有装配采集时快速采集没有去处：命令先留痕，不假装执行了。
	if log := r.opts.Services.Log; log != nil {
		log.AppError("native", locales.NativeShellCommandAction(), locales.NativeShellCommandNotMigrated(string(cmd)))
	}
}

// closeGate 是 Config.OnCloseRequest：外壳接管了这次关闭（隐藏到托盘、弹关闭对话框）就不关；没接管照常关闭。
// 没有外壳（截图、对照与无头测试）时返回 nil：不拦，关窗口就是关闭。
func closeGate(sh Shell) func(allow func()) {
	if sh == nil {
		return nil
	}
	return func(allow func()) {
		if sh.OnCloseRequest() {
			return
		}
		allow()
	}
}

// onCloseDialog 收关闭对话框的结果（界面线程；渲染层 CloseDialog 的 handleMinimize / handleExit / handleCancel）。
//
// 选了最小化或退出：勾了「记住我的选择」就先把关闭行为写进设置（渲染层 setCloseAction），再交外壳执行；
// 写入失败只提示、不拦着这次操作（外壳在内存里记住了本次的选择）。只关对话框则通知外壳复位等待标记，否则下次点关闭不会再弹。
func (r *Root) onCloseDialog(res kit.CloseDialogResult) {
	sh := r.opts.Shell
	switch res.Choice {
	case kit.CloseDialogMinimize, kit.CloseDialogExit:
		action := "minimize"
		next := settings.CloseMinimize
		if res.Choice == kit.CloseDialogExit {
			action, next = "exit", settings.CloseExit
		}
		if res.Remember {
			r.guard.Run(locales.NativeSettingsSaveAction(), func() error {
				return r.store.Update(func(v *settings.Values) { v.UI.CloseAction = next })
			})
		}
		if sh != nil {
			sh.CloseDialogResult(action, res.Remember)
		}
	case kit.CloseDialogCancel:
		if sh != nil {
			sh.CloseDialogCancel()
		}
	}
}
