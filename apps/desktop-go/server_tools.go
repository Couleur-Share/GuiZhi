package main

// 服务端只读的托管工具与平台状态频道：ytdlp:status / ffmpeg:status / platformCapture:status / platformCapture:listComments。
// 服务端镜像把 yt-dlp 与 ffmpeg 作为系统级二进制内置（容器根文件系统只读），因此只探测 PATH 上的版本，
// 不登记 install / remove / checkUpdate / pickBinary，也不登记 platformCapture 的登录、退出、清除与刷新评论。
// Read-only managed-tool and platform status channels for the headless server.

import (
	"context"
	"encoding/json"
)

// serverToolStatus 探测 PATH 上的系统级可执行文件；服务端不支持安装，也没有托管目录。
func serverToolStatus(ctx context.Context, name string, probe func(context.Context, string) (string, bool)) toolStatus {
	if v, ok := probe(ctx, name); ok {
		return toolStatus{Installed: true, Source: strp("path"), Version: v, Path: name, ManagedPath: "", InstallSupported: false}
	}
	return toolStatus{Installed: false, ManagedPath: "", InstallSupported: false}
}

// serverPlatformStatuses 返回各平台的采集状态：服务端没有内置浏览器与登录会话，平台采集改走客户端载荷。
func serverPlatformStatuses() []any {
	out := make([]any, 0, len(platformIDs))
	for _, p := range platformIDs {
		out = append(out, map[string]any{
			"platform": p, "browser": "embedded", "available": false, "loggedIn": false, "busy": false,
		})
	}
	return out
}

func (l *Library) registerServerToolsAndPlatform(b *Bridge) {
	ytCache, ffCache := newStatusCache[toolStatus](), newStatusCache[toolStatus]()
	force := func(a []json.RawMessage) bool { return jsArg(a, 0) == true }

	b.handlers["ytdlp:status"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		return ytCache.read("server", func() (toolStatus, error) {
			return serverToolStatus(ctx, "yt-dlp", probeYtDlpVersion), nil
		}, force(a))
	}
	b.handlers["ffmpeg:status"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		return ffCache.read("server", func() (toolStatus, error) {
			return serverToolStatus(ctx, "ffmpeg", probeFfmpegVersion), nil
		}, force(a))
	}
	b.handlers["platformCapture:status"] = func(context.Context, []json.RawMessage) (any, error) {
		return serverPlatformStatuses(), nil
	}
	// 只读已入库的来源评论，不联网。
	b.handlers["platformCapture:listComments"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		return l.sourceCommentsList(ctx, nullishToEmpty(jsArg(a, 0)))
	}
}
