package main

// Remote Streamable HTTP MCP 2.0（协议版本 2025-11-25；docs/agents/server-v2-plan.md §5）。
//
// 端点形态：newRemoteMCPHandler 返回的 http.Handler 由 M1-A 的 HTTP 层挂在 /mcp：
//   - POST：JSON-RPC 请求（initialize / ping / tools/list / tools/call）→ 200 application/json；
//     通知与客户端响应 → 202 无正文。无状态：不签发 Mcp-Session-Id，不主动推送 SSE。
//   - GET：不提供服务端主动 SSE 流，按规范回 405（Allow: POST, DELETE）。
//   - DELETE：无会话可终止，回 204。
//
// 未鉴权一律 401（含 GET/DELETE）；单请求体上限 2 MiB。与 stdio 版（mcp_server.go）共用 JSON-RPC 类型与文本结果形状，
// 但工具集与可见范围规则独立：Remote 版每个 Token 自带 mcpScope + allowWrite。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const remoteMCPMaxBody = 2 << 20

const remoteMCPInstructions = "这是用户的「归知」个人知识库。信源分三级：T1 个人真知（用户/Agent 自己写的笔记、带个人批注的资料）" +
	" > T2 编译 Wiki（AI 基于个人资料整理）> T3 外部平台剪藏（未经人工核实）。" +
	"回答时优先采信 T1，把 T3 当作待核实的线索；返回条目里的 sourceTier 与 userNote 即是依据。" +
	"只能看到并整理当前 Token 被授权的合集；写工具只增补、不删除，也不会改写已采集的原文。"

type remoteMCP struct {
	lib         *Library
	tokens      *mcpTokenStore
	resolveAuth func(r *http.Request) (*MCPTokenRecord, bool)
}

// newRemoteMCPHandler 构造 Remote MCP 处理器。resolveAuth 为 nil 时用 <configDir>/mcp-tokens.json 做 Bearer 鉴权；
// 由外部（如 Web 会话）注入时，返回的记录同样决定本次请求的可见范围与写权限。
func newRemoteMCPHandler(lib *Library, configDir string, resolveAuth func(r *http.Request) (*MCPTokenRecord, bool)) http.Handler {
	m := &remoteMCP{lib: lib, tokens: mcpTokensFor(configDir), resolveAuth: resolveAuth}
	if m.resolveAuth == nil {
		m.resolveAuth = func(r *http.Request) (*MCPTokenRecord, bool) {
			return m.tokens.Resolve(mcpBearerToken(r.Header.Get("Authorization")))
		}
	}
	return m
}

func writeRemoteJSON(w http.ResponseWriter, status int, v any) {
	data, err := marshalNoEscape(v)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeRemoteJSON(w, status, &mcpRPCResponse{JSONRPC: "2.0", ID: id, Error: &mcpRPCError{Code: code, Message: msg}})
}

// originAllowed 防 DNS 重绑定：带 Origin 的请求必须与 Host 同源。非浏览器客户端不发 Origin，直接放行。
func originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func (m *remoteMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !originAllowed(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	rec, ok := m.resolveAuth(r)
	if !ok || rec == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="guizhi-mcp"`)
		writeRPCError(w, http.StatusUnauthorized, nil, -32001, "未授权：请在 Authorization 头里带上有效的 MCP Token（Bearer）")
		return
	}
	switch r.Method {
	case http.MethodPost:
		m.servePost(w, r, rec)
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent) // 无状态：没有会话可终止
	default: // 含 GET：不提供服务端主动推送流
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed: this server does not offer a server-initiated SSE stream", http.StatusMethodNotAllowed)
	}
}

func versionSupported(v string) bool {
	for _, s := range mcpSupportedVersions {
		if s == v {
			return true
		}
	}
	return false
}

func (m *remoteMCP) servePost(w http.ResponseWriter, r *http.Request, rec *MCPTokenRecord) {
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !versionSupported(v) {
		writeRPCError(w, http.StatusBadRequest, nil, -32600, "不支持的 MCP-Protocol-Version："+v)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, remoteMCPMaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, nil, -32600, "请求体超过 2 MiB 上限")
			return
		}
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "读取请求体失败")
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		writeRPCError(w, http.StatusBadRequest, nil, -32600, "不支持 JSON-RPC 批量请求，请逐条发送")
		return
	}
	var req mcpRPCRequest
	if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "请求不是合法的 JSON")
		return
	}
	isRequest := req.Method != "" && len(req.ID) > 0 && string(req.ID) != "null"
	if !isRequest { // 通知（notifications/*）或客户端对服务端请求的响应：无需回复
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRemoteJSON(w, http.StatusOK, m.dispatch(r.Context(), rec, req))
}

func (m *remoteMCP) dispatch(ctx context.Context, rec *MCPTokenRecord, req mcpRPCRequest) *mcpRPCResponse {
	reply := func(result any) *mcpRPCResponse { return &mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result} }
	fail := func(code int, msg string) *mcpRPCResponse {
		return &mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpRPCError{Code: code, Message: msg}}
	}
	var params map[string]any
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	switch req.Method {
	case "ping":
		return reply(map[string]any{})
	case "initialize":
		requested, _ := params["protocolVersion"].(string)
		if requested == "" {
			return fail(-32602, "initialize 缺少 params.protocolVersion")
		}
		version := mcpLatestVersion
		if versionSupported(requested) {
			version = requested
		}
		return reply(map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "guizhi", "version": mcpServerVersion},
			"instructions":    remoteMCPInstructions,
		})
	case "tools/list":
		tools := []any{}
		for _, t := range remoteMCPTools() {
			if t.write && !rec.AllowWrite {
				continue // 只读 Token 看不到写工具
			}
			tools = append(tools, map[string]any{"name": t.name, "title": t.title, "description": t.desc, "inputSchema": t.schema})
		}
		return reply(map[string]any{"tools": tools})
	case "tools/call":
		name, _ := params["name"].(string)
		if name == "" {
			return fail(-32602, "tools/call 缺少 params.name")
		}
		var rawArgs json.RawMessage
		if v, ok := params["arguments"]; ok {
			if _, isObj := v.(map[string]any); !isObj && v != nil {
				return fail(-32602, "params.arguments 必须是对象")
			}
			rawArgs, _ = json.Marshal(v)
		}
		for _, t := range remoteMCPTools() {
			if t.name != name {
				continue
			}
			if t.write && !rec.AllowWrite {
				return reply(mcpTextResult("拒绝：当前 Token 没有写入权限（allowWrite=false），"+name+" 不可用。请在归知的 MCP 设置里为该 Token 开启写入。", true))
			}
			if m.lib.headlessServer && !t.write {
				// 查询可能跨多个 SQL 调用。期间有来源或权限变化就不再交付旧结果。
				before, err := m.lib.aiState(ctx)
				if err != nil {
					return reply(mcpToolErr("无法核实来源权限"))
				}
				result := t.run(ctx, m, rec, rawArgs)
				after, err := m.lib.aiState(ctx)
				if err != nil || after.revision != before.revision {
					return reply(mcpToolErr("来源或权限已变化，请重试"))
				}
				return reply(result)
			}
			return reply(t.run(ctx, m, rec, rawArgs))
		}
		return fail(-32602, "Tool "+name+" not found")
	}
	return fail(-32601, "Method not found")
}
