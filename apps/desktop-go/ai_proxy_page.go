//go:build !server

package main

// 桌面壳的流式块投递：把 ai:httpStream 的增量推给发起调用的窗口页面（MyGo 事件 "ipc"）。
// 服务端没有窗口页面，对应实现见 server_ai_proxy.go（经 SSE 广播）。

import (
	"context"

	"github.com/egoist/mygo"
)

var ipcEvent = mygo.NewEvent[ipcPush]("ipc")

// callerStreamEmitter 返回向调用方页面推送流式块的函数；调用不带页面（进程内调用）时返回 nil。
func callerStreamEmitter(ctx context.Context) func(channel string, payload aiStreamPayload) error {
	page := mygo.CallerPage(ctx)
	if page == nil {
		return nil
	}
	return func(channel string, payload aiStreamPayload) error {
		return ipcEvent.EmitPage(page, ipcPush{Channel: channel, Args: []any{payload}})
	}
}
