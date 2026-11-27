//go:build server

package main

import "context"

// 服务端的 AI 代理（归知 2.0 / M1-A）：newAIProxy 与桌面共用（ai_proxy.go，已去掉对 mygo 的依赖）。
// 桌面端流式块经调用方窗口页面推送；服务端没有窗口页面，因此返回 nil，
// 由 HTTP 层每次请求用 withAIStreamSink 注入的 SSE 广播器接收（见 server_http.go / server_events.go）。
// Server build: no caller page; stream chunks flow through the per-request SSE sink.
func callerStreamEmitter(ctx context.Context) func(channel string, payload aiStreamPayload) error {
	return nil
}