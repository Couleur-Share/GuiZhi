// Package mcpcore 是归知 MCP server（stdio）的零 UI 内核：只依赖标准库与 modernc.org/sqlite，
// 供独立的 guizhi-mcp.exe 使用（见 cmd/guizhi-mcp）。它不能 import MyGo、Viva、goja 与 goleveldb——
// 这些会把整个 GUI 栈（WebView2、d3d11…）拉进每个 AI 客户端各自常驻的 MCP 进程。
// 协议、工具文案、检索与读取结果与 `GuiZhi.exe --mcp`（主包 mcp.go + mcp_server.go）逐字节一致，
// 由主包 mcp_test.go 的对拍测试保证。
//
// 硬约束：stdout 只能是 JSON-RPC；日志一律写 stderr。每个请求串行处理。
// Package mcpcore is the UI-free core of the GuiZhi stdio MCP server (stdlib + modernc sqlite only).
package mcpcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// readBufferSize 是 stdin 读缓冲的初始大小；ReadBytes 遇到超长行会自动扩容，不需要常驻 1 MB。
const readBufferSize = 64 << 10

// Options 配置 server。
type Options struct {
	// DataDir 是 userData 目录（含 data/knowledge.db 与 config/）；空则依次取 GUIZHI_DATA_DIR 与 %APPDATA%\GuiZhi。
	DataDir string
	// ServerVersion 写进 initialize 响应的 serverInfo.version；空则 "0.0.0-dev"。
	ServerVersion string
}

// defaultIdleShrinkDelay 是最后一次工具调用结束后，等多久没有新调用就收缩 SQLite 页缓存并归还堆内存。
const (
	defaultIdleShrinkDelay = 60 * time.Second
	// idleShrinkTimeout 是空闲收缩里 PRAGMA shrink_memory 的等待上限。
	idleShrinkTimeout = 2 * time.Second
)

type server struct {
	dataDir string
	version string

	// idleShrinkDelay 为 0 时取 defaultIdleShrinkDelay；测试可设成毫秒级。
	idleShrinkDelay time.Duration
	// onIdleShrink 仅供测试观察：每次空闲收缩执行完后调用（在不持锁的状态下）。
	onIdleShrink func(err error)

	mu        sync.Mutex // 保护下面全部字段；持锁期间不做任何 I/O 与收缩
	st        *store
	closed    bool        // close() 之后不再建定时器、不再触发收缩
	inFlight  int         // 正在处理的工具调用数；> 0 时空闲收缩让路
	idleTimer *time.Timer // 空闲收缩定时器；每次调用结束后重建
	idleGen   uint64      // 定时器代号：过期的回调（已被新调用取代）据此自行放弃
}

// beginCall 标记一次工具调用开始，并撤掉待触发的空闲收缩。
func (s *server) beginCall() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight++
	s.stopIdleTimerLocked()
}

// endCall 标记一次工具调用结束；库已打开（不论本次成功还是返回错误文本）就重新计时。
func (s *server) endCall() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight--
	if s.closed || s.st == nil || s.inFlight > 0 {
		return
	}
	delay := s.idleShrinkDelay
	if delay <= 0 {
		delay = defaultIdleShrinkDelay
	}
	s.idleGen++
	gen := s.idleGen
	s.idleTimer = time.AfterFunc(delay, func() { s.idleShrink(gen) })
}

// stopIdleTimerLocked 停掉定时器并让已经在排队的回调失效；调用方须持有 s.mu。
func (s *server) stopIdleTimerLocked() {
	s.idleGen++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

// idleShrink 是定时器回调：仍然空闲才收缩。持锁只做状态检查，收缩本身在锁外进行，
// 所以不会拖住 callTool / close；收缩期间若 close() 抢先关库，shrinkMemory 只会返回「已关闭」错误，无害。
func (s *server) idleShrink(gen uint64) {
	s.mu.Lock()
	if s.closed || s.inFlight > 0 || s.st == nil || s.idleGen != gen {
		s.mu.Unlock()
		return
	}
	st, hook := s.st, s.onIdleShrink
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), idleShrinkTimeout)
	err := st.shrinkMemory(ctx)
	cancel()
	debug.FreeOSMemory()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[guizhi-mcp] 空闲收缩 SQLite 缓存失败：%v\n", err)
	}
	if hook != nil {
		hook(err)
	}
}

// resolveKnowledgeDbPath 对应 TS 的 resolveKnowledgeDbPath：显式目录 > GUIZHI_DATA_DIR > %APPDATA%\GuiZhi。
func (s *server) resolveKnowledgeDbPath() string {
	dir := strings.TrimSpace(s.dataDir)
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv(dataDirEnvVar))
	}
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err == nil {
			dir = abs
		}
		return filepath.Join(dir, "data", "knowledge.db")
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "GuiZhi", "data", "knowledge.db")
}

// openStore 延迟到首次工具调用才开库：错误原文要原样回给模型，而不是表现为 server 启动失败。
func (s *server) openStore(ctx context.Context) (*store, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dbPath := s.resolveKnowledgeDbPath()
	if s.st != nil {
		return s.st, dbPath, nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil, dbPath, fmt.Errorf("找不到归知的知识库文件：%s\n若归知把数据目录改到了别处，请给 MCP server 设置 GUIZHI_DATA_DIR 环境变量指向该目录（含 data 子目录的那一层）。", dbPath)
	}
	st, err := openStore(ctx, dbPath)
	if err != nil {
		return nil, dbPath, err
	}
	s.st = st
	return st, dbPath, nil
}

func (s *server) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true // 先标记再停定时器：已经在排队的回调看到 closed 就放弃
	s.stopIdleTimerLocked()
	if s.st != nil {
		_ = s.st.close()
		s.st = nil
	}
}

func textResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isError}
}

func (s *server) callTool(ctx context.Context, name string, rawArgs any, hasArgs bool) (any, *rpcError) {
	if name != "search_knowledge" && name != "read_item" {
		return nil, &rpcError{Code: -32602, Message: "Tool " + name + " not found"}
	}
	s.beginCall()
	defer s.endCall()
	issues, args := validateToolArgs(name, rawArgs, hasArgs)
	if len(issues) > 0 {
		return textResult("Input validation error: Invalid arguments for tool "+name+": "+strings.Join(issues, ", "), true), nil
	}
	fail := func(prefix string, err error) any { return textResult(prefix+err.Error(), true) }
	st, dbPath, err := s.openStore(ctx)
	if name == "search_knowledge" {
		if err != nil {
			return fail("检索归知知识库失败：", err), nil
		}
		sc := readScope(filepath.Join(filepath.Dir(filepath.Dir(dbPath)), "config"))
		in := searchInput{}
		if q, ok := args["query"].(string); ok {
			in.query = &q
		}
		if n, ok := args["limit"].(float64); ok {
			in.limit = &n
		}
		in.platform, _ = args["platform"].(string)
		in.collection, _ = args["collection"].(string)
		text, err := st.mcpSearch(ctx, in, sc)
		if err != nil {
			return fail("检索归知知识库失败：", err), nil
		}
		return textResult(text, false), nil
	}
	if err != nil {
		return fail("读取归知条目失败：", err), nil
	}
	sc := readScope(filepath.Join(filepath.Dir(filepath.Dir(dbPath)), "config"))
	include := true
	if b, ok := args["includeFullText"].(bool); ok {
		include = b
	}
	text, found, err := st.mcpReadItem(ctx, args["id"].(string), include, sc)
	if err != nil {
		return fail("读取归知条目失败：", err), nil
	}
	return textResult(text, !found), nil
}

// dispatch 处理一条请求；返回 nil 表示无需响应（通知）。
func (s *server) dispatch(ctx context.Context, req rpcRequest) *rpcResponse {
	isRequest := len(req.ID) > 0 && string(req.ID) != "null"
	if !isRequest {
		return nil // 通知：notifications/initialized、cancelled 等一律静默
	}
	reply := func(result any) *rpcResponse {
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	}
	fail := func(code int, msg string) *rpcResponse {
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: code, Message: msg}}
	}
	var params any
	hasParams := len(req.Params) > 0
	if hasParams {
		_ = json.Unmarshal(req.Params, &params)
	}
	pm, _ := params.(map[string]any)

	switch req.Method {
	case "ping":
		return reply(map[string]any{})
	case "initialize":
		var issues []zodTypeIssue
		if !hasParams || pm == nil {
			issues = append(issues, zodTypeIssue{"object", "invalid_type", []any{"params"}, zodExpected("object", params, hasParams)})
		} else {
			if v, ok := pm["protocolVersion"]; !ok || !isString(v) {
				issues = append(issues, zodTypeIssue{"string", "invalid_type", []any{"params", "protocolVersion"}, zodExpected("string", v, ok)})
			}
			for _, k := range []string{"capabilities", "clientInfo"} {
				if v, ok := pm[k]; !ok || !isObject(v) {
					issues = append(issues, zodTypeIssue{"object", "invalid_type", []any{"params", k}, zodExpected("object", v, ok)})
				}
			}
		}
		if len(issues) > 0 {
			return fail(-32603, zodIssuesJSON(issues))
		}
		version := latestVersion
		for _, v := range supportedVersions {
			if v == pm["protocolVersion"] {
				version = v
			}
		}
		return reply(map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
			"serverInfo":      map[string]any{"name": "guizhi", "version": s.version},
		})
	case "tools/list":
		return reply(map[string]any{"tools": toolList()})
	case "tools/call":
		var issues []zodTypeIssue
		if !hasParams || pm == nil {
			issues = append(issues, zodTypeIssue{"object", "invalid_type", []any{"params"}, zodExpected("object", params, hasParams)})
		} else {
			if v, ok := pm["name"]; !ok || !isString(v) {
				issues = append(issues, zodTypeIssue{"string", "invalid_type", []any{"params", "name"}, zodExpected("string", v, ok)})
			}
			// arguments 在协议层是 record：出现但不是对象（含 null）时由 SDK 直接拒绝
			if v, ok := pm["arguments"]; ok && !isObject(v) {
				issues = append(issues, zodTypeIssue{"record", "invalid_type", []any{"params", "arguments"}, zodExpected("record", v, true)})
			}
		}
		if len(issues) > 0 {
			return fail(-32602, "Invalid tools/call request: "+zodIssuesJSON(issues))
		}
		args, hasArgs := pm["arguments"]
		result, rpcErr := s.callTool(ctx, pm["name"].(string), args, hasArgs)
		if rpcErr != nil {
			return fail(rpcErr.Code, rpcErr.Message)
		}
		return reply(result)
	}
	return fail(-32601, "Method not found")
}

// RunStdio 读 in 的逐行 JSON-RPC，把响应逐行写到 out；in 关闭时返回。
// 诊断信息只写 os.Stderr，out 里只会有 JSON-RPC 行。
func RunStdio(ctx context.Context, in io.Reader, out io.Writer, opts Options) {
	version := opts.ServerVersion
	if version == "" {
		version = "0.0.0-dev"
	}
	srv := &server{dataDir: opts.DataDir, version: version}
	defer srv.close()
	reader := bufio.NewReaderSize(in, readBufferSize)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var req rpcRequest
			if jerr := json.Unmarshal(trimmed, &req); jerr == nil && req.Method != "" {
				if resp := srv.dispatch(ctx, req); resp != nil {
					if data, merr := marshalNoEscape(resp); merr == nil {
						_, _ = out.Write(append(data, '\n'))
					}
				}
			} else if jerr != nil {
				fmt.Fprintf(os.Stderr, "[guizhi-mcp] 忽略无法解析的输入行：%v\n", jerr)
			}
		}
		if err != nil {
			return
		}
	}
}
