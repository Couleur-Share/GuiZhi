package main

// 服务端 AI 问答统一入口（归知 2.0 / M3）：POST /api/ask
// 支持全库问答（mode="knowledge"）与围绕本文提问（mode="article"，需 itemId），
// 直接复用 aiflow.QAEngine / aiflow.ArticleAsker 与服务端 Bridge（同一套检索、三级信源与 SSRF 守卫）；
// 全部 AI API Key 仅留在服务端，绝不下发到移动端客户端，错误文本在返回前逐一抹除密钥。
// Server-side AI Q&A endpoint reusing aiflow engines without exposing AI keys to clients.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"guizhi-mygo-shell/aiflow"
)

const (
	maxAskBodyBytes     = 1 << 20
	maxAskQuestionRunes = 4000
	maxAskHistoryTurns  = 12
	askRequestTimeout   = 120 * time.Second
)

type serverAskHistoryTurn struct {
	Citations []askHistoryCitation `json:"citations,omitempty"`
	Question  string               `json:"question"`
	Answer    string               `json:"answer"`
}

func (h serverAskHistoryTurn) usesNotes() bool {
	return slices.ContainsFunc(h.Citations, func(c askHistoryCitation) bool { return c.NoteScoped || c.NoteID != 0 })
}

func (h serverAskHistoryTurn) citesNotes() bool {
	return slices.ContainsFunc(h.Citations, func(c askHistoryCitation) bool { return c.NoteID != 0 })
}

type serverAskRequest struct {
	askSources
	WebTurn       *webAskTurn            `json:"webTurn"`
	HybridPreview bool                   `json:"hybridPreview"`
	Mode          string                 `json:"mode"` // knowledge | article
	Question      string                 `json:"question"`
	ItemID        string                 `json:"itemId"`
	View          string                 `json:"view"`
	History       []serverAskHistoryTurn `json:"history"`
}

type serverAskCitation struct {
	*aiflow.TranscriptPosition
	ScreenScoped  bool    `json:"screenScoped,omitempty"`
	NoteScoped    bool    `json:"noteScoped,omitempty"`
	Ordinal       int     `json:"ordinal"`
	Kind          string  `json:"kind"` // item | wiki | article | web
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	Snippet       string  `json:"snippet,omitempty"`
	SourceVersion *string `json:"sourceVersion,omitempty"`
	FilePage      *int    `json:"filePage,omitempty"`
	PrintedPage   string  `json:"printedPage,omitempty"`
	PDFRef        string  `json:"pdfRef,omitempty"`
	JumpURL       string  `json:"jumpUrl,omitempty"`
}

type serverAskResponse struct {
	ScreenScoped bool                   `json:"screenScoped,omitempty"`
	NoteScoped   bool                   `json:"noteScoped,omitempty"`
	Sources      []aiflow.QASourceRef   `json:"sources,omitempty"`
	Article      *aiflow.ArticleContext `json:"article,omitempty"`
	OK           bool                   `json:"ok"`
	Answer       string                 `json:"answer"`
	Model        string                 `json:"model"`
	UsedFallback bool                   `json:"usedFallback"`
	Truncated    bool                   `json:"truncated"`
	Warnings     []string               `json:"warnings,omitempty"`
	Citations    []serverAskCitation    `json:"citations"`
}

func (s *HTTPServer) handleAsk(w http.ResponseWriter, r *http.Request, p principal) {
	var req serverAskRequest
	if !readJSONBody(w, r, maxAskBodyBytes, &req) {
		return
	}
	if req.WebTurn != nil && (!p.isAdmin() || len(req.History) != 0) {
		respondError(w, 403, "受保护的 Web 追问仅允许管理员引用已保存的消息")
		return
	}
	if req.IncludeFrameNotes && !p.isAdmin() {
		respondError(w, 403, "视频问答笔记仅限管理员")
		return
	}
	if !p.isAdmin() {
		for _, turn := range req.History {
			if turn.usesNotes() {
				respondError(w, 403, "视频问答笔记仅限管理员")
				return
			}
		}
	}
	if req.IncludeScreen && !p.isAdmin() {
		respondError(w, 403, "画面问答仅限管理员")
		return
	}
	if req.HybridPreview && !p.isAdmin() {
		respondError(w, 403, "混合检索预览仅限管理员")
		return
	}
	req.Question = strings.TrimSpace(req.Question)
	if req.Question == "" {
		respondError(w, http.StatusBadRequest, "请输入提问内容")
		return
	}
	if len([]rune(req.Question)) > maxAskQuestionRunes {
		respondError(w, http.StatusBadRequest, "提问内容过长（上限 4000 字）")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "knowledge"
	}
	if mode != "knowledge" && mode != "article" {
		respondError(w, http.StatusBadRequest, "不支持的问答模式（仅支持 knowledge 或 article）")
		return
	}
	if mode == "article" && strings.TrimSpace(req.ItemID) == "" {
		respondError(w, http.StatusBadRequest, "围绕本文提问必须提供 itemId")
		return
	}
	if len(req.History) > maxAskHistoryTurns {
		req.History = req.History[len(req.History)-maxAskHistoryTurns:]
	}

	ctx, cancel := context.WithTimeout(r.Context(), askRequestTimeout)
	defer cancel()

	id := ""
	if mode == "article" {
		id = strings.TrimSpace(req.ItemID)
	}
	ctx, err := s.opts.Lib.aiContext(ctx, id, true)
	if err != nil {
		respondError(w, 500, "无法核实资料授权")
		return
	}
	g := ctx.Value(aiGuardKey{}).(aiGuard)
	if g.local || g.guarded && (len(req.History) > 0 || mode == "article" && req.View != "" && req.View != "body") {
		respondError(w, 403, "该资料仅限本地或无法验证历史及衍生内容，请使用允许的原文重新提问")
		return
	}
	if req.WebTurn != nil {
		w.Header().Set("Cache-Control", "no-store")
		req.Mode, req.ItemID = mode, id
		if !g.guarded {
			respondError(w, 409, "隐私规则已变化，请重新提问")
			return
		}
		req.History, err = s.opts.Lib.webAskHistory(ctx, req, g.revision)
		if err != nil {
			respondError(w, 409, "无法核对会话，请刷新后重试")
			return
		}
	}
	runner, keys, err := newServerAIRunner(ctx, s.opts.Bridge)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "读取 AI 模型配置失败："+err.Error())
		return
	}
	if _, ok := runner.ResolveConfig(aiflow.ScenarioQA); !ok {
		respondError(w, http.StatusServiceUnavailable, "服务端尚未配置问答模型，请先在 Web 端「模型服务」中配置并启用路由")
		return
	}

	if mode == "article" {
		s.handleAskArticle(w, ctx, runner, keys, req)
		return
	}
	s.handleAskKnowledge(w, ctx, runner, keys, req)
}

func (s *HTTPServer) handleAskKnowledge(
	w http.ResponseWriter,
	ctx context.Context,
	runner *aiflow.Runner,
	keys []string,
	req serverAskRequest,
) {
	var warnings []string
	hybrid := &aiflow.Hybrid{
		Runner:  runner,
		Source:  serverHybridSource{b: s.opts.Bridge},
		Vectors: s.askVectors,
	}
	store := &serverQAStore{b: s.opts.Bridge, lib: s.opts.Lib, includeFrameNotes: req.IncludeFrameNotes}
	deps := aiflow.NewQADeps(
		runner,
		hybrid,
		store,
		func(msg string) {
			if msg != "" {
				warnings = append(warnings, scrubServerKeys(msg, keys))
			}
		},
		nil,
	)
	// 在读取时绑定版本，避免回答生成期间的修改被误记为本轮依据。
	read := deps.ReadItem
	deps.ReadItem = func(c context.Context, id string) (*aiflow.QAItemContent, error) {
		item, err := read(c, id)
		if err != nil || item == nil {
			return item, err
		}
		var transcript string
		if item.Transcript != nil {
			transcript = *item.Transcript
		}
		item.BodyVersion = askBodyVersion(item.Title, item.Content, transcript, item.UserNote)
		if req.HybridPreview {
			item.UserNote = ""
		}
		return item, nil
	}
	if req.HybridPreview {
		// 查询只代表用户当次提问，不能附带回答历史或模型自行拼出的检索词。
		deps.SearchItems = func(c context.Context, query string, limit int) ([]aiflow.SearchHit, error) {
			result, err := s.opts.Lib.aiWorker.preview(c, ListQuery{Search: query, IncludeArchived: true, excludeLocal: true, textOnly: query != req.Question}, limit, nil)
			if err != nil {
				return nil, err
			}
			if result.Notice != "" {
				warnings = append(warnings, result.Notice)
			}
			hits := make([]aiflow.SearchHit, 0, len(result.Entries))
			for _, e := range result.Entries {
				hits = append(hits, previewHit(e))
			}
			return hits, nil
		}
	}
	store.withAskPassages(&deps, req.askSources)
	deps.OnNoteLink = func() { store.noteMatched = true }
	// 先取本轮本来就会使用的窗口，不用更早的对话填补失效轮次。
	recent := req.History[max(0, len(req.History)-aiflow.QAHistoryTurnLimit):]
	skip, err := s.opts.Lib.askHistoryExclusions(ctx, recent, req.IncludeFrameNotes)
	if err != nil {
		respondError(w, 500, "无法核对追问引用，请重试")
		return
	}
	var history []aiflow.QaTurn
	for i, h := range recent {
		if !skip[i] {
			store.noteMatched = store.noteMatched || h.citesNotes()
			history = append(history, aiflow.QaTurn{Question: h.Question, Answer: h.Answer})
		}
	}
	if len(history) < len(recent) {
		warnings = append(warnings, askHistoryWarning)
	}
	ans, err := (&aiflow.QAEngine{Deps: deps}).Ask(ctx, req.Question, history, nil, nil)
	if errors.Is(err, aiflow.ErrQANoSource) && store.skipped {
		respondError(w, http.StatusNotFound, "没有其他可用资料。"+wikiSkipWarning(req.IncludeFrameNotes))
		return
	}
	if err != nil {
		writeServerAskError(w, err, keys)
		return
	}
	if store.skipped {
		warnings = append(warnings, wikiSkipWarning(req.IncludeFrameNotes))
	}
	cites := make([]serverAskCitation, 0, len(ans.Sources))
	for _, src := range ans.Sources {
		c := serverAskCitation{
			// 即使只引用讲解，搜索摘要、阅读片段和历史笔记也可能影响整轮回答。
			ScreenScoped: store.screenMatched,
			NoteScoped:   store.noteMatched,
			Ordinal:      src.Ordinal,
			Kind:         string(src.Kind),
			ID:           src.RefID,
			Title:        src.Title,
		}
		if src.Evidence != nil && src.Evidence.Text != "" {
			c.Snippet = src.Evidence.Text
			if src.Position == nil || !src.Position.Screen && src.Position.NoteID == 0 {
				c.SourceVersion = src.Evidence.SourceVersion
			}
		}
		c.TranscriptPosition = src.Position
		cites = append(cites, c)
	}
	result := serverAskResponse{
		OK:           true,
		Answer:       ans.Text,
		Model:        ans.Model,
		UsedFallback: ans.UsedFallback,
		Truncated:    ans.Truncated,
		Warnings:     warnings,
		Citations:    cites,
	}
	if req.WebTurn != nil {
		result.Sources = ans.Sources
		result.ScreenScoped = store.screenMatched
		result.NoteScoped = store.noteMatched
	}
	s.finishAsk(w, ctx, req, result)
}

func (s *HTTPServer) handleAskArticle(
	w http.ResponseWriter,
	ctx context.Context,
	runner *aiflow.Runner,
	keys []string,
	req serverAskRequest,
) {
	view := strings.TrimSpace(req.View)
	if view == "" {
		view = "body"
	}
	target := aiflow.ArticleTarget{ItemID: strings.TrimSpace(req.ItemID), View: view}
	if req.WebTurn != nil {
		target.Selection = req.WebTurn.Selection
	}
	store := serverArticleStore{b: s.opts.Bridge, includeScreen: req.IncludeScreen}
	// 用同一份本文快照核对历史和生成回答，避免两次读取之间正文发生变化。
	current, err := store.Context(ctx, target, req.Question)
	if err != nil {
		writeServerAskError(w, err, keys)
		return
	}
	if !current.Success || current.Context == nil {
		respondError(w, http.StatusBadGateway, scrubServerKeys(current.Error, keys))
		return
	}
	version := articleHistoryVersion(current.Context)
	recent := req.History[max(0, len(req.History)-aiflow.QAHistoryTurnLimit):]
	var history []aiflow.ArticleMessage
	for i, h := range recent {
		if len(h.Citations) == 0 || h.usesNotes() || slices.ContainsFunc(h.Citations, func(c askHistoryCitation) bool {
			return c.Cleared || c.Screen || c.ScreenScoped || c.SourceVersion == "" || c.Kind != "article" || c.ID != target.ItemID || c.SourceVersion != version
		}) {
			continue
		}
		history = append(history, aiflow.ArticleMessage{
			ID: fmt.Sprintf("hist-%d", i+1), Question: h.Question, Answer: h.Answer, Status: "done",
		})
	}
	var (
		answerText string
		modelName  string
		truncated  bool
		warnings   []string
		sources    []aiflow.ArticleSource
	)
	asker := &aiflow.ArticleAsker{Runner: runner, Store: store}
	err = asker.Ask(ctx, aiflow.AskArticleInput{
		Target:     target,
		Context:    current.Context,
		Question:   req.Question,
		History:    history,
		WebEnabled: false,
		RequestID:  "server-article-" + strconv.FormatUint(serverAskSeq.Add(1), 10),
	}, func(p aiflow.ArticlePatch) {
		if p.Answer != nil {
			answerText = *p.Answer
		}
		if p.Model != nil {
			modelName = *p.Model
		}
		if p.Truncated != nil {
			truncated = *p.Truncated
		}
		if len(p.Warnings) > 0 {
			warnings = p.Warnings
		}
		if len(p.Sources) > 0 {
			sources = p.Sources
		}
	})
	if err != nil {
		writeServerAskError(w, err, keys)
		return
	}
	if len(history) < len(recent) {
		warnings = append(warnings, askHistoryWarning)
	}
	// 画面授权只限当前轮，不能把这轮回答作为后续追问的依据。
	if slices.ContainsFunc(sources, func(src aiflow.ArticleSource) bool {
		return src.Position != nil && src.Position.Screen
	}) {
		version = ""
	}
	cites := make([]serverAskCitation, 0, len(sources))
	pdfHits, _ := s.opts.Lib.searchPDFPages(ctx, req.Question, target.ItemID, true, 3, true)
	for i, src := range sources {
		id := ""
		if src.Target != nil {
			id = src.Target.ItemID
		}
		cite := serverAskCitation{
			TranscriptPosition: src.Position,
			SourceVersion:      &version,
			Ordinal:            src.Ordinal,
			Kind:               src.Kind,
			ID:                 id,
			Title:              src.Title,
			Snippet:            src.Text,
		}
		if len(pdfHits) > 0 && id == target.ItemID {
			hit := pdfHits[min(i, len(pdfHits)-1)]
			fp := hit.FilePage
			cite.FilePage = &fp
			cite.PrintedPage = hit.PrintedPage
			cite.PDFRef = hit.PDFRef
			cite.JumpURL = hit.JumpURL
		}
		cites = append(cites, cite)
	}
	result := serverAskResponse{
		OK:        true,
		Answer:    answerText,
		Model:     modelName,
		Truncated: truncated,
		Warnings:  warnings,
		Citations: cites,
	}
	if req.WebTurn != nil {
		result.Article = current.Context
		result.Article.Sources = sources
	}
	s.finishAsk(w, ctx, req, result)
}

func writeServerAskError(w http.ResponseWriter, err error, keys []string) {
	switch {
	case errors.Is(err, errAIRestricted) || strings.Contains(err.Error(), errAIRestricted.Error()):
		respondError(w, http.StatusConflict, errAIRestricted.Error())
	case aiflow.IsNotConfigured(err):
		respondError(w, http.StatusServiceUnavailable, "服务端尚未配置问答模型，请先在 Web 端「模型服务」中配置")
	case errors.Is(err, aiflow.ErrQANoSource):
		respondError(w, http.StatusNotFound, "知识库中未检索到与该问题相关的资料")
	case aiflow.IsAborted(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		respondError(w, http.StatusGatewayTimeout, "AI 问答超时或已取消，请稍后重试")
	default:
		respondError(w, http.StatusBadGateway, scrubServerKeys(err.Error(), keys))
	}
}

// ---- Bridge 适配器（无 build tag，服务端与单测共用） ----

var serverAskSeq atomic.Uint64

func serverCallAs[T any](ctx context.Context, b *Bridge, channel string, args ...any) (T, error) {
	var zero T
	rawArgs := "[]"
	if len(args) > 0 {
		enc, err := json.Marshal(args)
		if err != nil {
			return zero, err
		}
		rawArgs = string(enc)
	}
	out, err := b.Invoke(ctx, channel, rawArgs)
	if err != nil {
		return zero, err
	}
	if out == "" || out == "null" {
		return zero, nil
	}
	var val T
	if err := json.Unmarshal([]byte(out), &val); err != nil {
		return zero, fmt.Errorf("解码 %s 返回失败：%w", channel, err)
	}
	return val, nil
}

type serverStaticAIConfig struct{ settings aiflow.AISettings }

func (s serverStaticAIConfig) AISettings() aiflow.AISettings { return s.settings }

type serverBridgeTransport struct{ b *Bridge }

func (t serverBridgeTransport) payload(requestID string, req aiflow.TransportRequest) map[string]any {
	m := map[string]any{
		"requestId": requestID,
		"method":    req.Method,
		"url":       req.URL,
		"headers":   req.Headers,
	}
	if req.Body != "" {
		m["body"] = req.Body
	}
	if req.TimeoutMs > 0 {
		m["timeoutMs"] = req.TimeoutMs
	}
	return m
}

func (t serverBridgeTransport) Request(ctx context.Context, req aiflow.TransportRequest) (aiflow.TransportResponse, error) {
	return serverCallAs[aiflow.TransportResponse](ctx, t.b, chAIHTTPRequest, t.payload("", req))
}

func (t serverBridgeTransport) RequestStream(ctx context.Context, req aiflow.TransportRequest, h aiflow.StreamHandler) (aiflow.TransportResponse, error) {
	sctx := withAIStreamSink(ctx, func(channel string, payload aiStreamPayload) {
		switch channel {
		case chAIHTTPStreamChunk:
			if h.OnChunk != nil {
				h.OnChunk(payload.Chunk)
			}
		case chAIHTTPStreamError:
			if h.OnError != nil {
				h.OnError(payload.Error)
			}
		}
	})
	id := "srv-ask-" + strconv.FormatUint(serverAskSeq.Add(1), 10)
	return serverCallAs[aiflow.TransportResponse](sctx, t.b, chAIHTTPStream, t.payload(id, req))
}

type serverUsageSink struct {
	b   *Bridge
	ctx context.Context
}

func (u serverUsageSink) RecordUsage(entry aiflow.UsageEntry) {
	_, _ = serverCallAs[any](context.WithoutCancel(u.ctx), u.b, "ai:usageRecord", map[string]any{
		"scenario":         entry.Scenario,
		"model":            entry.Model,
		"promptTokens":     entry.PromptTokens,
		"completionTokens": entry.CompletionTokens,
		"failed":           entry.Failed,
	})
}

func collectServerKeys(s aiflow.AISettings) []string {
	var keys []string
	add := func(k string) {
		if len(k) >= 6 {
			keys = append(keys, k)
		}
	}
	for _, p := range s.Providers {
		add(p.APIKey)
	}
	for _, m := range s.Models {
		add(m.APIKey)
	}
	add(s.Legacy.APIKey)
	return keys
}

func scrubServerKeys(msg string, keys []string) string {
	for _, k := range keys {
		if len(k) >= 6 {
			msg = strings.ReplaceAll(msg, k, "***")
		}
	}
	return redactError(msg)
}

func newServerAIRunner(ctx context.Context, b *Bridge) (*aiflow.Runner, []string, error) {
	raw, err := serverCallAs[map[string]any](ctx, b, "settings:get")
	if err != nil {
		return nil, nil, err
	}
	cfg := aiflow.NormalizeAISettings(raw)
	if g, _ := ctx.Value(aiGuardKey{}).(aiGuard); g.guarded {
		for i := range cfg.Models {
			cfg.Models[i].Capabilities.Embedding = false
		}
	}
	runner := &aiflow.Runner{
		Client: &aiflow.Client{Transport: serverBridgeTransport{b: b}},
		Config: serverStaticAIConfig{settings: cfg},
		Usage:  serverUsageSink{b: b, ctx: ctx},
	}
	return runner, collectServerKeys(cfg), nil
}

type serverAskItem struct {
	DeletedAt     *int64   `json:"deletedAt"`
	ReviewStatus  string   `json:"reviewStatus"`
	ReviewReasons []string `json:"reviewReasons"`
	UpdatedAt     *int64   `json:"updatedAt"`
	Title         string   `json:"title"`
	Content       string   `json:"content"`
	Transcript    *string  `json:"transcript"`
	UserNote      string   `json:"userNote"`
	SourceOrigin  string   `json:"sourceOrigin"`
}

type serverQAStore struct {
	b                 *Bridge
	lib               *Library
	skipped           bool
	screenMatched     bool
	noteMatched       bool
	includeFrameNotes bool
}

func (s serverQAStore) GetItem(ctx context.Context, id string) (*aiflow.QAKnowledgeItem, error) {
	ok, err := s.lib.aiItemAllowed(ctx, id)
	if !ok || err != nil {
		return nil, err
	}
	item, err := serverCallAs[*serverAskItem](ctx, s.b, "knowledge:get", id)
	if err != nil || item == nil {
		return nil, err
	}
	return &aiflow.QAKnowledgeItem{
		DeletedAt: item.DeletedAt, ReviewStatus: item.ReviewStatus, ReviewReasons: item.ReviewReasons,
		UpdatedAt: item.UpdatedAt, Title: item.Title, Content: item.Content, Transcript: item.Transcript,
		SourceOrigin: item.SourceOrigin, UserNote: item.UserNote,
	}, nil
}

func (s *serverQAStore) WikiCatalog(ctx context.Context) ([]aiflow.WikiCatalogEntry, error) {
	if g, _ := ctx.Value(aiGuardKey{}).(aiGuard); g.guarded {
		return []aiflow.WikiCatalogEntry{}, nil
	}
	entries, err := serverCallAs[[]aiflow.WikiCatalogEntry](ctx, s.b, "wiki:catalog")
	if err != nil || len(entries) == 0 {
		return entries, err
	}
	ids := make([]string, len(entries))
	for i, entry := range entries {
		ids[i] = entry.ID
	}
	pages, err := s.lib.askWikiVersions(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].NoteScoped = pages[entries[i].ID].fromNotes
	}
	return slices.DeleteFunc(entries, func(e aiflow.WikiCatalogEntry) bool {
		v := pages[e.ID]
		return !s.allowWiki(v, true) || v.version != strconv.FormatInt(e.UpdatedAt, 10)
	}), nil
}

func (s *serverQAStore) WikiSearch(ctx context.Context, query string, limit int) ([]aiflow.WikiSearchHit, error) {
	if g, _ := ctx.Value(aiGuardKey{}).(aiGuard); g.guarded {
		return []aiflow.WikiSearchHit{}, nil
	}
	hits, err := serverCallAs[[]aiflow.WikiSearchHit](ctx, s.b, "wiki:search", query, limit)
	if err != nil || len(hits) == 0 {
		return hits, err
	}
	ids := make([]string, len(hits))
	for i, hit := range hits {
		ids[i] = hit.ID
	}
	pages, err := s.lib.askWikiVersions(ctx, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(hits, func(h aiflow.WikiSearchHit) bool {
		return !s.allowWiki(pages[h.ID], false)
	}), nil
}

func (s *serverQAStore) WikiPage(ctx context.Context, id string) (*aiflow.WikiPageDetail, error) {
	if g, _ := ctx.Value(aiGuardKey{}).(aiGuard); g.guarded {
		return nil, nil
	}
	page, err := serverCallAs[*aiflow.WikiPageDetail](ctx, s.b, "wiki:getPage", id)
	if err != nil || page == nil {
		return page, err
	}
	// 检索与模型请求阅读之间，用户仍可能纠错。
	pages, err := s.lib.askWikiVersions(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	if !s.allowWiki(pages[id], false) || pages[id].version != strconv.FormatInt(page.Page.UpdatedAt, 10) {
		s.skipped = true
		return nil, nil
	}
	return page, nil
}

type serverHybridSource struct{ b *Bridge }

func (s serverHybridSource) SearchRecall(ctx context.Context, query string, limit int) ([]aiflow.KnowledgeListEntry, error) {
	page, err := serverCallAs[struct {
		Entries []struct {
			ID            string   `json:"id"`
			Title         string   `json:"title"`
			Snippet       *string  `json:"snippet"`
			ReviewStatus  string   `json:"reviewStatus"`
			ReviewReasons []string `json:"reviewReasons"`
			UserNote      string   `json:"userNote"`
			SourceOrigin  string   `json:"sourceOrigin"`
		} `json:"entries"`
	}](ctx, s.b, "knowledge:list", map[string]any{
		"scope": "all", "search": query, "searchMode": "recall", "includeArchived": true, "limit": limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]aiflow.KnowledgeListEntry, len(page.Entries))
	for i, e := range page.Entries {
		out[i] = aiflow.KnowledgeListEntry{
			ID: e.ID, Title: e.Title, Snippet: e.Snippet,
			ReviewStatus: e.ReviewStatus, ReviewReasons: e.ReviewReasons,
			SourceOrigin: e.SourceOrigin, UserNote: e.UserNote,
		}
	}
	return out, nil
}

func (s serverHybridSource) SemanticSearch(ctx context.Context, model string, vector []float64, limit int) ([]aiflow.SemanticSearchHit, error) {
	// 旧向量片段没有来源版本，受保护模式只从当前正文重新召回。
	if g, _ := ctx.Value(aiGuardKey{}).(aiGuard); g.guarded {
		return nil, nil
	}
	hits, err := serverCallAs[[]struct {
		ItemID        string   `json:"itemId"`
		Title         string   `json:"title"`
		Snippet       string   `json:"snippet"`
		Score         float64  `json:"score"`
		ReviewStatus  string   `json:"reviewStatus"`
		ReviewReasons []string `json:"reviewReasons"`
	}](ctx, s.b, "semantic:search", map[string]any{"model": model, "vector": vector, "limit": limit})
	if err != nil {
		return nil, err
	}
	out := make([]aiflow.SemanticSearchHit, len(hits))
	for i, h := range hits {
		out[i] = aiflow.SemanticSearchHit{
			ItemID: h.ItemID, Title: h.Title, Snippet: h.Snippet, Score: h.Score,
			ReviewStatus: h.ReviewStatus, ReviewReasons: h.ReviewReasons,
		}
	}
	return out, nil
}

type serverArticleStore struct {
	b             *Bridge
	includeScreen bool
}

func (s serverArticleStore) GetItem(ctx context.Context, itemID string) (*aiflow.ArticleItem, error) {
	item, err := serverCallAs[*serverAskItem](ctx, s.b, "knowledge:get", itemID)
	if err != nil || item == nil {
		return nil, err
	}
	return &aiflow.ArticleItem{
		DeletedAt: item.DeletedAt, ReviewStatus: item.ReviewStatus, ReviewReasons: item.ReviewReasons,
	}, nil
}

func (s serverArticleStore) Context(ctx context.Context, target aiflow.ArticleTarget, question string) (aiflow.ArticleContextResult, error) {
	out, err := serverCallAs[struct {
		Success bool                   `json:"success"`
		Context *aiflow.ArticleContext `json:"context"`
		Error   string                 `json:"error"`
	}](ctx, s.b, chArticleAskContext, map[string]any{"target": target, "question": question, "includeScreen": s.includeScreen})
	return aiflow.ArticleContextResult{Success: out.Success, Context: out.Context, Error: out.Error}, err
}

func (s serverArticleStore) Search(ctx context.Context, requestID string, queries []string) (aiflow.ArticleSearchResult, error) {
	out, err := serverCallAs[struct {
		Success  bool                   `json:"success"`
		Sources  []aiflow.ArticleSource `json:"sources"`
		Warnings []string               `json:"warnings"`
		Error    string                 `json:"error"`
	}](ctx, s.b, chArticleAskSearch, map[string]any{"requestId": requestID, "queries": queries})
	return aiflow.ArticleSearchResult{Success: out.Success, Sources: out.Sources, Warnings: out.Warnings, Error: out.Error}, err
}

func (s serverArticleStore) CancelSearch(requestID string) {
	_, _ = serverCallAs[any](context.Background(), s.b, chArticleAskCancel, requestID)
}
