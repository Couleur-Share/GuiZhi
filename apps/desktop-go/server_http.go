package main

// 服务端 HTTP 入口（归知 2.0 / M1-A）：把 Bridge 处理器、SSE 事件、媒体、上传、移动端采集载荷与增量同步
// 统一挂在一个 http.Handler 上。无 build tag：Windows 单测与 Linux 服务端二进制共用；入口见 server_main.go。
// 路由与鉴权一览：
//   /healthz                         无需鉴权，只回 {ok, version}
//   /api/auth/login                  无需鉴权（带限流）；其余 /api/* 需要 Cookie 会话或 Bearer
//   /mcp                             交给 opts.MCPHandler，由其自行校验 MCP Token（M1-B）
//   其余路径                          静态托管内置 Web 端（SPA 回落 index.html）
// Server HTTP surface: RPC bridge, SSE, media, upload, capture payload, sync; auth middleware and static SPA.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"guizhi-mygo-shell/aiflow"
)

// serverVersion 可在构建时用 -ldflags "-X main.serverVersion=..." 覆盖。
var serverVersion = "2.0.0-dev"

const (
	sessionCookie = "guizhi_session"
	maxRPCBody    = 32 << 20
)

// ServerOptions 是 NewHTTPServer 的输入。
type ServerOptions struct {
	Lib        *Library
	Bridge     *Bridge
	DataDir    string       // 服务端数据根目录（桌面 userData 同构：data/knowledge.db、data/assets、config）
	WebDistDir string       // 内置 Web 端构建产物目录；空则不托管静态页
	MasterKey  string       // GUIZHI_MASTER_KEY；空表示未配置，机密写入将被拒绝
	AdminToken string       // GUIZHI_AUTH_TOKEN：管理密码，同时是管理员 Bearer
	MCPHandler http.Handler // /mcp 处理器（M1-B）；nil 时返回 501
	TrustProxy bool         // 为 true 时按 X-Real-IP / X-Forwarded-For 识别来源 IP（仅在受信反代之后开启）
}

// HTTPServer 实现 http.Handler。
type HTTPServer struct {
	opts       ServerOptions
	paths      Paths
	auth       *authStore
	box        *secretBox
	hub        *eventHub
	limiter    *loginLimiter
	askVectors *aiflow.QueryVectors
	frameSlots chan struct{}
	settingsMu sync.Mutex
	aiRevision uint64
	mux        *http.ServeMux
	stop       chan struct{}

	frameNoteKey string
}

// NewHTTPServer 校验配置并装配路由；AdminToken 缺失、主密钥格式错误或依赖为空都会失败（拒绝无鉴权启动）。
func NewHTTPServer(opts ServerOptions) (*HTTPServer, error) {
	if opts.Lib == nil || opts.Bridge == nil {
		return nil, errors.New("ServerOptions 缺少 Lib 或 Bridge")
	}
	if opts.DataDir == "" {
		return nil, errors.New("ServerOptions 缺少 DataDir")
	}
	paths := Paths{UserData: opts.DataDir}
	auth, err := newAuthStore(paths.ConfigDir(), opts.AdminToken)
	if err != nil {
		return nil, err
	}
	box, err := newSecretBox(opts.MasterKey)
	if err != nil {
		return nil, err
	}
	s := &HTTPServer{opts: opts, paths: paths, auth: auth, box: box, hub: newEventHub(), limiter: newLoginLimiter(), askVectors: &aiflow.QueryVectors{}, stop: make(chan struct{})}
	s.frameNoteKey, err = randomToken(32)
	if err != nil {
		return nil, err
	}
	s.frameSlots = make(chan struct{}, 2) // 限制同时运行的章节抽帧进程。
	opts.Lib.setPush(s.hub.publish)       // Library.push → SSE
	opts.Bridge.handlers["app:getRuntimePaths"] = serverRuntimePathsHandler()
	s.mux = http.NewServeMux()
	s.routes()
	go s.sweepUploads()
	return s, nil
}

// Close 断开 SSE 连接并停止后台清理；不关闭 Library。
func (s *HTTPServer) Close() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	s.hub.close()
	s.opts.Lib.setPush(nil)
}

// SecretBox 返回主密钥加解密器（未配置主密钥时为 nil）。
func (s *HTTPServer) SecretBox() *secretBox { return s.box }

func (s *HTTPServer) routes() {
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, map[string]any{"ok": true, "version": serverVersion})
	})
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.Handle("GET /api/auth/me", s.authed(s.handleMe))
	m.Handle("POST /api/auth/tokens", s.adminOnly(s.handleIssueToken))
	m.Handle("GET /api/auth/tokens", s.adminOnly(s.handleListTokens))
	m.Handle("DELETE /api/auth/tokens/{id}", s.adminOnly(s.handleRevokeToken))
	m.Handle("POST /api/rpc/{channel}", s.authed(s.handleRPC))
	m.Handle("POST /api/send/{channel}", s.authed(s.handleSend))
	m.Handle("GET /api/events", s.authed(func(w http.ResponseWriter, r *http.Request, p principal) { s.hub.serveSSE(w, r, p) }))
	m.Handle("GET /api/media/{kind}/{name}", s.authed(s.handleMedia))
	m.Handle("POST /api/files/upload", s.authed(s.handleUpload))
	m.Handle("POST /api/capture/client-payload", s.authed(s.handleCapturePayload))
	m.Handle("GET /api/sync/changes", s.authed(s.handleSyncChanges))
	m.Handle("POST /api/ai/index", s.adminOnly(s.handleAIIndex))
	m.Handle("POST /api/search/transcripts", s.adminOnly(s.handleTranscriptSearch))
	m.Handle("POST /api/transcripts/chapters", s.adminOnly(s.handleTranscriptChapters))
	m.Handle("POST /api/transcripts/frame", s.adminOnly(s.handleTranscriptFrame))
	m.Handle("POST /api/transcripts/screen", s.adminOnly(s.handleScreenOCR))
	m.Handle("POST /api/transcripts/screen/correct", s.adminOnly(s.handleScreenCorrection))
	m.Handle("POST /api/ai/search", s.adminOnly(s.handleHybridPreview))
	m.Handle("POST /api/ai/background", s.adminOnly(s.handleAIBackground))
	m.Handle("POST /api/ai/policy", s.adminOnly(s.handleAIPolicy))
	m.Handle("POST /api/ask/source-status", s.adminOnly(s.handleAskSourceStatus))
	m.Handle("POST /api/ask/history", s.adminOnly(s.handleAskHistory))
	m.Handle("POST /api/ask/note-status", s.adminOnly(s.handleAskNoteStatus))
	m.Handle("POST /api/ask/wiki", s.adminOnly(s.handleAskWiki))
	m.Handle("POST /api/ask/transcripts", s.adminOnly(s.handleAskPassages))
	m.Handle("POST /api/ask/frame/preview", s.adminOnly(s.handleAskFrame))
	m.Handle("POST /api/ask/frame", s.adminOnly(s.handleAskFrame))
	m.Handle("POST /api/ask/frame/notes", s.adminOnly(s.handleSaveFrameNote))
	m.Handle("POST /api/ask/frame/notes/read", s.adminOnly(s.handleReadFrameNote))
	m.Handle("POST /api/ask/frame/notes/index", s.adminOnly(s.handleFrameIndex))
	m.Handle("POST /api/ask/frame/notes/correction", s.adminOnly(s.handleFrameNoteCorrection))
	m.Handle("POST /api/pdf/pages", s.adminOnly(s.handlePDFPages))
	m.Handle("POST /api/pdf/search", s.adminOnly(s.handlePDFSearch))
	m.Handle("POST /api/post/images", s.adminOnly(s.handlePostImages))
	m.Handle("POST /api/post/images/correct", s.adminOnly(s.handlePostImageCorrection))
	m.Handle("POST /api/post/images/bundle", s.adminOnly(s.handlePostImageBundle))
	m.Handle("POST /api/triage/suggestions", s.adminOnly(s.handleTriageSuggestions))
	m.Handle("POST /api/triage/dismiss", s.adminOnly(s.handleTriageDismiss))
	m.Handle("POST /api/triage/apply", s.adminOnly(s.handleTriageApply))
	m.Handle("POST /api/review/queue", s.adminOnly(s.handleReviewQueue))
	m.Handle("POST /api/review/handle", s.adminOnly(s.handleReviewHandle))
	m.Handle("GET /api/wiki/note-changes", s.adminOnly(s.handleWikiNoteChanges))
	m.Handle("POST /api/wiki/conflict-brief", s.adminOnly(s.handleWikiConflictBrief))
	m.Handle("POST /api/ask", s.authed(s.handleAsk))
	m.HandleFunc("/mcp", s.handleMCP)
	m.HandleFunc("/mcp/", s.handleMCP)
	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { respondError(w, http.StatusNotFound, "接口不存在") })
	m.HandleFunc("/", s.handleStatic)
}

func (s *HTTPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	s.mux.ServeHTTP(w, r)
}

func (s *HTTPServer) handleMCP(w http.ResponseWriter, r *http.Request) {
	if s.opts.MCPHandler == nil {
		respondError(w, http.StatusNotImplemented, "MCP 服务未启用")
		return
	}
	s.opts.MCPHandler.ServeHTTP(w, r)
}

// ---- JSON 辅助 ----

func respondJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func respondError(w http.ResponseWriter, status int, msg string) {
	respondJSON(w, status, map[string]any{"ok": false, "error": redactError(msg)})
}

func readJSONBody(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			respondError(w, http.StatusRequestEntityTooLarge, "请求体过大")
		} else {
			respondError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		}
		return false
	}
	return true
}

// ---- 鉴权中间件与登录 ----

type authedHandler func(w http.ResponseWriter, r *http.Request, p principal)

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:]), true
	}
	return "", false
}

func (s *HTTPServer) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// sameOrigin 对 Cookie 会话的写请求做来源校验：Origin 存在时其 host 必须等于请求 Host；
// 没有 Origin 时拒绝明确标注为跨站的请求。SameSite=Lax 之外的第二道防线。
func sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
	return r.Header.Get("Sec-Fetch-Site") != "cross-site"
}

// authenticate 解析请求主体：Bearer 优先（无效则直接失败，不回落到 Cookie）；其次会话 Cookie。
func (s *HTTPServer) authenticate(r *http.Request) (principal, int) {
	if tok, ok := bearerToken(r); ok {
		if p, ok := s.auth.bearer(tok); ok {
			return p, 0
		}
		return principal{}, http.StatusUnauthorized
	}
	if c, err := r.Cookie(sessionCookie); err == nil && s.auth.sessionValid(c.Value) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			return principal{}, http.StatusForbidden
		}
		return principal{Kind: principalSession, sessionHash: sha256.Sum256([]byte(c.Value))}, 0
	}
	return principal{}, http.StatusUnauthorized
}

func (s *HTTPServer) authed(h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, status := s.authenticate(r)
		if status != 0 {
			if status == http.StatusUnauthorized {
				w.Header().Set("WWW-Authenticate", `Bearer realm="guizhi"`)
				respondError(w, status, "未登录或凭证无效")
			} else {
				respondError(w, status, "来源校验失败")
			}
			return
		}
		h(w, r, p)
	})
}

func (s *HTTPServer) adminOnly(h authedHandler) http.Handler {
	return s.authed(func(w http.ResponseWriter, r *http.Request, p principal) {
		if !p.isAdmin() {
			respondError(w, http.StatusForbidden, "需要管理员身份（Web 会话或管理令牌）")
			return
		}
		h(w, r, p)
	})
}

func (s *HTTPServer) clientKey(r *http.Request) string {
	if s.opts.TrustProxy {
		if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
			return ip
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1]) // 最右一项由受信反代追加，客户端无法伪造
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *HTTPServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
		Token    string `json:"token"`
	}
	if !readJSONBody(w, r, 4<<10, &in) {
		return
	}
	key := s.clientKey(r)
	if ok, wait := s.limiter.allow(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		respondError(w, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
		return
	}
	secret := in.Password
	if secret == "" {
		secret = in.Token
	}
	if !s.auth.adminMatches(secret) {
		s.limiter.fail(key)
		respondError(w, http.StatusUnauthorized, "密码不正确")
		return
	}
	s.limiter.success(key)
	val, exp, err := s.auth.newSession()
	if err != nil {
		respondError(w, http.StatusInternalServerError, "无法创建会话")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: val, Path: "/", Expires: exp, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.isHTTPS(r)})
	respondJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *HTTPServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.auth.endSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.isHTTPS(r)})
	respondJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *HTTPServer) handleMe(w http.ResponseWriter, _ *http.Request, p principal) {
	out := map[string]any{"ok": true, "authenticated": true, "kind": p.Kind, "version": serverVersion, "masterKeyConfigured": s.box != nil}
	if p.DeviceID != "" {
		out["deviceId"] = p.DeviceID
	}
	respondJSON(w, http.StatusOK, out)
}

func (s *HTTPServer) handleIssueToken(w http.ResponseWriter, r *http.Request, _ principal) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSONBody(w, r, 4<<10, &in) {
		return
	}
	info, token, err := s.auth.issueDevice(in.Name)
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	respondJSON(w, http.StatusCreated, map[string]any{"ok": true, "device": info, "token": token})
}

func (s *HTTPServer) handleListTokens(w http.ResponseWriter, _ *http.Request, _ principal) {
	respondJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": s.auth.listDevices()})
}

func (s *HTTPServer) handleRevokeToken(w http.ResponseWriter, r *http.Request, _ principal) {
	ok, err := s.auth.revokeDevice(r.PathValue("id"))
	switch {
	case err != nil:
		respondError(w, http.StatusInternalServerError, "保存失败："+err.Error())
	case !ok:
		respondError(w, http.StatusNotFound, "设备不存在")
	default:
		respondJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// ---- RPC / Send ----

// decodeArgs 读取请求体里的参数数组；空体视为无参数。
func decodeArgs(w http.ResponseWriter, r *http.Request) ([]json.RawMessage, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRPCBody))
	if err != nil {
		respondError(w, http.StatusRequestEntityTooLarge, "请求体过大")
		return nil, false
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, true
	}
	var args []json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil {
		respondError(w, http.StatusBadRequest, "请求体必须是 JSON 参数数组")
		return nil, false
	}
	return args, true
}

func (s *HTTPServer) handleRPC(w http.ResponseWriter, r *http.Request, p principal) {
	ch := r.PathValue("channel")
	if !channelNameRe.MatchString(ch) || !serverInvokeAllow[ch] {
		respondError(w, http.StatusForbidden, "该频道在服务端不可用")
		return
	}
	if serverAdminOnlyChannels[ch] && !p.isAdmin() {
		respondError(w, http.StatusForbidden, "需要管理员身份（Web 会话或管理令牌）")
		return
	}
	if !s.opts.Bridge.hasHandler(ch) {
		respondError(w, http.StatusNotFound, "频道未实现")
		return
	}
	args, ok := decodeArgs(w, r)
	if !ok {
		return
	}
	if ch == chWikiCompiler && !p.isAdmin() {
		input := jsArg(args, 0)
		if jsGet(input, "frameNotesOnly") == true || strings.HasPrefix(str(jsGet(input, "id")), wikiNotesPrefix) ||
			strings.HasPrefix(str(jsOptGet(jsGet(input, "work"), "jobId")), wikiNotesPrefix) {
			respondError(w, 403, "编译视频问答笔记仅限管理员")
			return
		}
	}
	if ch == chArticleAskContext && !p.isAdmin() && jsGet(jsArg(args, 0), "includeScreen") == true {
		respondError(w, 403, "画面问答仅限管理员")
		return
	}
	if (ch == "backgroundJob:pause" || ch == "backgroundJob:resume") && len(args) > 0 {
		var id string
		if json.Unmarshal(args[0], &id) != nil || isAIJob(strings.TrimSpace(id)) {
			respondError(w, 403, "请通过后台 AI 设置管理任务")
			return
		}
	}
	if err := guardSecretWrite(ch, args, s.box != nil); err != nil {
		respondError(w, http.StatusConflict, err.Error())
		return
	}
	// 旧标签页不能整包覆盖新版凭据。只对全量 AI 配置做版本检查，不阻塞普通偏好同步。
	aiWrite := ch == "settings:set" && writesModelSettings(args)
	if ch == "settings:get" || aiWrite {
		s.settingsMu.Lock()
		defer s.settingsMu.Unlock()
		revision := strconv.FormatUint(s.aiRevision, 10)
		if aiWrite && p.Kind == principalSession && r.Header.Get("X-Guizhi-AI-Revision") != revision {
			respondError(w, http.StatusConflict, "模型设置已更新，请刷新后再保存")
			return
		}
		w.Header().Set("X-Guizhi-AI-Revision", revision)
	}
	if ch == "settings:get" {
		settings, err := s.opts.Lib.webSettings(r.Context())
		if err != nil {
			respondError(w, http.StatusInternalServerError, err.Error())
			return
		}
		respondJSON(w, http.StatusOK, settings)
		return
	}
	ctx := r.Context()
	switch ch {
	case chAIHTTPStream, chAIHTTPRequest, chMediaTestTranscription, "articleAsk:search", "themedReading:generate", "themedReading:regenerateAsset", "themedReading:resume", "themedReading:continueOffline", "semantic:applyEmbeddings":
		var err error
		// 目录请求没有用户正文，地址和标头仍由 bindWebCredential 重建。
		catalog := false
		if ch == chAIHTTPRequest && len(args) > 0 {
			var input struct {
				Ref string `json:"credentialRef"`
			}
			req := decodeAIRequest(args)
			catalog = json.Unmarshal(args[0], &input) == nil && input.Ref != "" && req.Method == http.MethodGet && req.Body == nil
		}
		ctx, err = s.opts.Lib.aiContext(ctx, "", catalog)
		if err != nil {
			respondError(w, http.StatusForbidden, err.Error())
			return
		}
	}
	var key string
	var flushStream func()
	if ch == chAIHTTPStream || ch == chAIHTTPRequest || ch == chMediaTestTranscription {
		var err error
		key, err = s.opts.Lib.bindWebCredential(ch, args)
		if err != nil {
			respondError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if ch == chAIHTTPStream {
		sub := s.hub.streamTarget(r.Header.Get("X-Guizhi-Client"), p)
		if sub == nil {
			respondError(w, http.StatusConflict, "AI 流连接已失效，请重连后重试")
			return
		}
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(sub.ctx, cancel)
		defer stop()
		sink, flush := s.hub.publishStream(sub.id, key)
		flushStream = flush
		ctx = withAIStreamSink(streamCtx, sink)
	}
	if ch == "import:enqueue" {
		var err error
		if args, err = rewriteImportInputs(args, s.uploadsDir()); err != nil {
			respondError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	argJSON, _ := json.Marshal(args)
	if args == nil {
		argJSON = []byte("[]")
	}
	out, err := s.opts.Bridge.Invoke(ctx, ch, string(argJSON))
	if flushStream != nil && err == nil {
		flushStream()
	}
	if err != nil {
		msg := redactError(err.Error())
		if key != "" {
			msg = strings.ReplaceAll(msg, key, "[已隐藏]")
		}
		log.Printf("[rpc] %s 失败：%s", ch, msg)
		respondError(w, http.StatusInternalServerError, msg)
		return
	}
	if aiWrite {
		s.aiRevision++
		if _, err := s.opts.Lib.db.Execute(ctx, "UPDATE server_ai_state SET revision=revision+1"); err != nil {
			respondError(w, 500, "模型已保存，授权版本更新失败")
			return
		}
		if err := s.opts.Lib.aiWorker.sync(ctx); err != nil {
			respondError(w, 500, "模型已保存，后台任务同步失败")
			return
		}
		w.Header().Set("X-Guizhi-AI-Revision", strconv.FormatUint(s.aiRevision, 10))
	}
	if len(key) >= 6 {
		escaped, _ := json.Marshal(key)
		if strings.Contains(out, string(escaped[1:len(escaped)-1])) {
			respondError(w, http.StatusBadGateway, "上游响应含鉴权信息，已阻止回传")
			return
		}
	}
	if out == "" {
		out = "null"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, out)
}

func (s *HTTPServer) handleSend(w http.ResponseWriter, r *http.Request, p principal) {
	ch := r.PathValue("channel")
	if !channelNameRe.MatchString(ch) || !serverSendAllow[ch] || ch == chAIHTTPCancel && !p.isAdmin() {
		respondError(w, http.StatusForbidden, "该频道在服务端不可用")
		return
	}
	args, ok := decodeArgs(w, r)
	if !ok {
		return
	}
	argJSON, _ := json.Marshal(args)
	if args == nil {
		argJSON = []byte("[]")
	}
	s.opts.Bridge.Send(ch, string(argJSON))
	w.WriteHeader(http.StatusNoContent)
}

// ---- 静态托管 ----

func (s *HTTPServer) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		respondError(w, http.StatusMethodNotAllowed, "不支持的方法")
		return
	}
	root := s.opts.WebDistDir
	if root == "" {
		respondError(w, http.StatusNotFound, "Web 端未安装")
		return
	}
	rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+r.URL.Path)), "/")
	full := filepath.Join(root, filepath.FromSlash(rel))
	if st, err := os.Lstat(full); err == nil && st.Mode().IsRegular() && rel != "" {
		serveStaticFile(w, r, full, st.ModTime(), rel == "index.html")
		return
	}
	if filepath.Ext(rel) != "" { // 带扩展名的缺失资源不回落首页，避免把 HTML 当成 JS/CSS 缓存
		http.NotFound(w, r)
		return
	}
	index := filepath.Join(root, "index.html")
	st, err := os.Stat(index)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveStaticFile(w, r, index, st.ModTime(), true)
}

func serveStaticFile(w http.ResponseWriter, r *http.Request, full string, mod time.Time, noCache bool) {
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if noCache {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, filepath.Base(full), mod, f)
}
