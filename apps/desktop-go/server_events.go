package main

// 服务端事件广播（归知 2.0 / M1-A）：替代桌面端 window.mygo.on("ipc") 的单窗口推送。
// Library.push（导入队列进度、Wiki 编译进度、条目变更等）与 ai:httpStream 的流式块都经 eventHub 扇出到
// GET /api/events 的 SSE 连接。载荷与桌面垫片一致：{"channel":..., "args":[payload]}，事件名固定为 ipc。
// SSE hub: fan-out of Library.push and AI stream chunks to /api/events subscribers, with heartbeat and slow-client eviction.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	sseHeartbeat      = 20 * time.Second
	sseBuffer         = 128
	maxSSESubscribers = 64
)

type sseSubscriber struct {
	id     string
	ch     chan []byte
	owner  principal
	ctx    context.Context
	cancel context.CancelFunc
}

type eventHub struct {
	mu     sync.Mutex
	subs   map[string]*sseSubscriber
	closed bool
	// heartbeat 可在测试里调小。
	heartbeat time.Duration
}

func newEventHub() *eventHub {
	return &eventHub{subs: map[string]*sseSubscriber{}, heartbeat: sseHeartbeat}
}

func (h *eventHub) subscribe(parent context.Context, owner principal) (*sseSubscriber, bool) {
	id, err := randomToken(12)
	if err != nil {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.subs) >= maxSSESubscribers {
		return nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	s := &sseSubscriber{id: id, ch: make(chan []byte, sseBuffer), owner: owner, ctx: ctx, cancel: cancel}
	h.subs[id] = s
	return s, true
}

func (h *eventHub) unsubscribe(id string) {
	h.mu.Lock()
	if s, ok := h.subs[id]; ok {
		delete(h.subs, id)
		s.cancel()
		close(s.ch)
	}
	h.mu.Unlock()
}

// close 断开所有订阅者（服务关闭时调用）。
func (h *eventHub) close() {
	h.mu.Lock()
	h.closed = true
	for id, s := range h.subs {
		delete(h.subs, id)
		s.cancel()
		close(s.ch)
	}
	h.mu.Unlock()
}

func (h *eventHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func sseFrame(event string, data []byte) []byte {
	return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, data))
}

// publish 向所有订阅者广播一条 IPC 推送；消费过慢（缓冲写满）的连接被主动断开，由客户端重连补齐状态。
func (h *eventHub) publish(channel string, payload any) {
	h.publishTo("", channel, payload)
}

// publishTo 定向给某个订阅者；只有普通事件用空 clientID 广播。
func (h *eventHub) publishTo(clientID, channel string, payload any) {
	data, err := json.Marshal(ipcPush{Channel: channel, Args: []any{payload}})
	if err != nil {
		log.Printf("[sse] 序列化 %s 失败：%v", channel, err)
		return
	}
	frame := sseFrame("ipc", data)
	h.mu.Lock()
	defer h.mu.Unlock()
	targets := h.subs
	if clientID != "" {
		s, ok := h.subs[clientID]
		if !ok {
			return
		}
		targets = map[string]*sseSubscriber{clientID: s}
	}
	for id, s := range targets {
		select {
		case s.ch <- frame:
		default:
			delete(h.subs, id)
			s.cancel()
			close(s.ch)
		}
	}
}

func (h *eventHub) streamTarget(id string, owner principal) *sseSubscriber {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub := h.subs[id]
	if sub == nil || sub.owner != owner {
		return nil
	}
	return sub
}

// HTTP 的读取边界可能把一个密钥切成两段。仅保留可能匹配的末尾，正常流无需等下一帧。
func (h *eventHub) publishStream(clientID, key string) (func(channel string, payload aiStreamPayload), func()) {
	var tail aiStreamPayload
	flush := func() {
		if tail.Chunk != "" {
			h.publishTo(clientID, chAIHTTPStreamChunk, tail)
		}
	}
	return func(channel string, payload aiStreamPayload) {
		if clientID == "" {
			return
		}
		if len(key) >= 6 {
			if channel == chAIHTTPStreamChunk {
				chunk := strings.ReplaceAll(tail.Chunk+payload.Chunk, key, "[已隐藏]")
				tail = aiStreamPayload{RequestID: payload.RequestID}
				for n := min(len(chunk), len(key)-1); n > 0; n-- {
					if strings.HasSuffix(chunk, key[:n]) {
						tail.Chunk = key[:n]
						chunk = chunk[:len(chunk)-n]
						break
					}
				}
				if chunk == "" {
					return
				}
				payload.Chunk = chunk
			}
			payload.Error = strings.ReplaceAll(payload.Error, key, "[已隐藏]")
		}
		payload.Error = redactError(payload.Error)
		h.publishTo(clientID, channel, payload)
	}, flush
}

// serveSSE 处理 GET /api/events：首帧 ready 携带 clientId（RPC 请求可用 X-Guizhi-Client 头定向接收流式块），
// 之后转发事件，空闲时发送注释心跳；客户端断开或服务关闭即清理订阅。
func (h *eventHub) serveSSE(w http.ResponseWriter, r *http.Request, owner principal) {
	rc := http.NewResponseController(w)
	sub, ok := h.subscribe(r.Context(), owner)
	if !ok {
		respondError(w, http.StatusServiceUnavailable, "事件连接数已达上限")
		return
	}
	defer h.unsubscribe(sub.id)
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no") // 反代（OpenResty）不缓冲
	w.WriteHeader(http.StatusOK)
	write := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second)) // 逐次写超时：卡死的客户端不会长期占住 goroutine
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	ready, _ := json.Marshal(map[string]string{"clientId": sub.id})
	if !write([]byte("retry: 3000\n\n")) || !write(sseFrame("ready", ready)) {
		return
	}
	tick := time.NewTicker(h.heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame, open := <-sub.ch:
			if !open || !write(frame) {
				return
			}
		case <-tick.C:
			if !write([]byte(": ping\n\n")) {
				return
			}
		}
	}
}
