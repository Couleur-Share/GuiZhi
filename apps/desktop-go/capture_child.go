//go:build !server

package main

// 采集子进程：只托管隐藏的 MyGo 窗口并打开 WebView2 远程调试端口（仅桌面壳，服务端不含）。
// Capture child process hosting hidden MyGo windows; desktop only (excluded by -tags server).

import (
	"bufio"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
)

// runCaptureChildIfRequested 在 main / TestMain 最开头调用：是采集子进程则运行到结束并返回 true。
func runCaptureChildIfRequested() bool {
	userData := os.Getenv(captureChildEnv)
	if userData == "" {
		return false
	}
	runCaptureChild(userData)
	return true
}

func newHiddenCaptureWindow(title string) {
	w := mygo.NewWindow(mygo.WindowOptions{
		Title: title, Width: 1024, Height: 768, URL: "about:blank", Hidden: true,
		Page: mygo.PageOptions{BackgroundThrottling: mygo.ThrottlingOff},
	})
	// 必须显式拒绝：不设处理器时，MyGo 会把 window.open 的 http(s) 地址交给系统默认浏览器。
	w.Page().SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
}

// newCaptureChildWindow 创建子进程的首个窗口：隐藏模式与历史行为完全一致，平台采集按环境变量显示。
func newCaptureChildWindow() {
	mode := os.Getenv(captureWindowEnv)
	if mode != "visible" && mode != "offscreen" {
		newHiddenCaptureWindow("capture-child")
		return
	}
	title := os.Getenv(captureTitleEnv)
	if title == "" {
		title = "归知平台登录"
	}
	opt := mygo.WindowOptions{
		Title: title, Width: captureWindowAfter, Height: 760, MinWidth: 760, MinHeight: 560, URL: "about:blank",
		Page: mygo.PageOptions{BackgroundThrottling: mygo.ThrottlingOff},
	}
	if mode == "offscreen" {
		opt.X, opt.Y = -32000, -32000
	}
	w := mygo.NewWindow(opt)
	w.Page().SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
}

func runCaptureChild(userData string) {
	// 持久会话目录会复用：先清掉上次运行遗留的端口文件，否则会读到已失效的端口。
	// A reused profile dir keeps the previous run's port file; remove it before launching.
	removeStaleDevToolsPort(userData)
	mygo.App.WhenReady(func() {
		newCaptureChildWindow()
		go func() {
			port, wsPath := readDevToolsPort(userData, 15*time.Second)
			if port == "" {
				fmt.Println("ERR no-port")
				mygo.App.Quit()
				return
			}
			fmt.Printf("READY %s %s\n", port, wsPath)
			// 控制通道：主进程发 NEW 就新建一个隐藏窗口（页池里的一个），主进程退出或关闭管道即结束。
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				if sc.Text() == "NEW" {
					newHiddenCaptureWindow("capture-page")
					fmt.Println("WIN")
				}
			}
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Println("ERR", err)
	}
}
