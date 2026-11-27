package main

// Bridge 是渲染进程（Electron 的 ipcMain 对应物）与 Go 处理器之间唯一的分发层。
// 桌面壳（main.go）与服务端（server_http.go）共用，因此本文件不带 build tag。
// Bridge is the single dispatch point for IPC channels; shared by the desktop shell and the server.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type handler func(ctx context.Context, args []json.RawMessage) (any, error)

// Bridge 是渲染进程唯一的 Go 入口，对应 Electron 的 ipcMain.handle / ipcMain.on。
type Bridge struct {
	mu       sync.Mutex
	handlers map[string]handler
	sends    map[string]func([]json.RawMessage) // ipcRenderer.send 对应的单向频道
	seen     map[string]int                     // 渲染进程调用过的频道及次数
	missing  map[string]int                     // 其中尚未实现的
	db       *sqlite.DB
}

func (b *Bridge) Invoke(ctx context.Context, channel string, args string) (string, error) {
	var list []json.RawMessage
	if args != "" {
		if err := json.Unmarshal([]byte(args), &list); err != nil {
			return "", fmt.Errorf("参数不是 JSON 数组：%w", err)
		}
	}
	b.mu.Lock()
	b.seen[channel]++
	h := b.handlers[channel]
	if h == nil {
		b.missing[channel]++
	}
	b.mu.Unlock()
	if h == nil {
		return "", fmt.Errorf("频道未实现：%s", channel)
	}
	v, err := h(ctx, list)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(v)
	return string(out), err
}

// hasHandler 报告 invoke 频道是否已登记处理器（服务端据此区分「频道未实现」与处理器报错）。
func (b *Bridge) hasHandler(channel string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.handlers[channel] != nil
}

// Send 对应 ipcRenderer.send：单向，无返回值。
func (b *Bridge) Send(channel string, args string) {
	b.mu.Lock()
	b.seen["(send) "+channel]++
	h := b.sends[channel]
	b.mu.Unlock()
	if h == nil {
		return
	}
	var list []json.RawMessage
	_ = json.Unmarshal([]byte(args), &list)
	h(list)
}

func (b *Bridge) report() {
	b.mu.Lock()
	defer b.mu.Unlock()
	keys := func(m map[string]int) []string {
		s := make([]string, 0, len(m))
		for k := range m {
			s = append(s, k)
		}
		sort.Strings(s)
		return s
	}
	fmt.Printf("\n渲染进程启动期间调用了 %d 个不同频道，其中 %d 个未实现：\n", len(b.seen), len(b.missing))
	for _, k := range keys(b.seen) {
		mark := "  "
		if b.missing[k] > 0 {
			mark = "✗ "
		}
		fmt.Printf("  %s%-48s ×%d\n", mark, k, b.seen[k])
	}
}
