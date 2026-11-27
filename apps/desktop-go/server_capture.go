package main

// 移动端 / 浏览器的客户端采集载荷入口（归知 2.0 / M1-A，为 M2 鸿蒙混合采集铺路）：
// POST /api/capture/client-payload 接收客户端在「住宅网络 / 登录态」下抓到的页面 HTML 与平台 SSR JSON，
// 服务端不再出网抓取，直接走既有导入队列的去重、正文清洗与入库，并把 userNote 写进新条目的批注。
// 立即返回 taskId；条目 ID 在任务完成后经 import:list / SSE import:changed 取得（重复来源则当场返回已有 itemId）。
// Client-fetched page payload → existing import queue (dedupe + cleaning), returns taskId immediately.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxCaptureBody    = 14 << 20
	maxCaptureHTML    = 8 << 20
	maxCaptureSSR     = 4 << 20
	maxCaptureTitle   = 500
	maxCaptureNote    = 20000
	maxCaptureTags    = 20
	maxCaptureTagLen  = 64
	maxPendingPayload = 256
	payloadTTL        = 15 * time.Minute
)

type clientCapturePayload struct {
	URL          string   `json:"url"`
	Platform     string   `json:"platform"`
	HTML         string   `json:"html"`
	SSRJSON      string   `json:"ssrJson"`
	Title        string   `json:"title"`
	UserNote     string   `json:"userNote"`
	CollectionID string   `json:"collectionId"`
	TagNames     []string `json:"tagNames"`
}

type storedPayload struct {
	p  clientCapturePayload
	at time.Time
}

// clientPayloadStore 暂存「已入队、尚未被抽取阶段取走」的载荷，键为任务的 sourceInput。
// 单进程服务端用包级单例即可；条目过期（15 分钟）或被取走后移除。
type clientPayloadStore struct {
	mu sync.Mutex
	m  map[string]storedPayload
}

var clientPayloads = &clientPayloadStore{m: map[string]storedPayload{}}

var errTooManyPayloads = errors.New("待处理的采集载荷过多，请稍后重试")

func (s *clientPayloadStore) put(key string, p clientCapturePayload) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.m {
		if now.Sub(v.at) > payloadTTL {
			delete(s.m, k)
		}
	}
	if len(s.m) >= maxPendingPayload {
		return errTooManyPayloads
	}
	s.m[key] = storedPayload{p: p, at: now}
	return nil
}

func (s *clientPayloadStore) take(key string) (clientCapturePayload, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	delete(s.m, key)
	return v.p, ok
}

func (s *clientPayloadStore) drop(key string) {
	s.mu.Lock()
	delete(s.m, key)
	s.mu.Unlock()
}

// extractWithClientPayload 是导入队列的抽取入口（经 Library.extractOverride 接入）：
// 任务有客户端载荷时直接由载荷构造正文；否则走默认连接器。
func (l *Library) extractWithClientPayload(ctx context.Context, task map[string]any, onStage func(string)) (*extractedContent, error) {
	if kind, _ := task["sourceKind"].(string); kind == "url" {
		if in, _ := task["sourceInput"].(string); in != "" {
			if p, ok := clientPayloads.take(in); ok {
				return buildClientExtract(p), nil
			}
		}
	}
	return l.defaultExtract(ctx, task, onStage)
}

// buildClientExtract 把客户端载荷变成可入库的内容：优先清洗 HTML；HTML 为空或没有正文时退回 SSR JSON 原文并标记待复核。
func buildClientExtract(p clientCapturePayload) *extractedContent {
	var ex *extractedContent
	if strings.TrimSpace(p.HTML) != "" {
		res := extractWebPage(p.HTML, p.URL, 200)
		res.FinalURL = p.URL
		ex = webCaptureToExtracted(res)
	}
	if ex == nil || (ex.DegradedReason != "" || strings.TrimSpace(ex.Content) == "") && strings.TrimSpace(p.SSRJSON) != "" {
		src := p.URL
		ex = &extractedContent{
			Title: p.Title, ItemType: "webpage", SourceURI: &src,
			Content:       "```json\n" + strings.TrimSpace(p.SSRJSON) + "\n```",
			WarningReason: "仅收到平台 SSR 数据，未能解析出正文，请人工复核",
		}
	}
	if strings.TrimSpace(ex.Title) == "" {
		ex.Title = strings.TrimSpace(p.Title)
	}
	if ex.Title == "" {
		ex.Title = p.URL
	}
	ex.UserNote = strings.TrimSpace(p.UserNote)
	return ex
}

func validateCapturePayload(p *clientCapturePayload) error {
	canon, err := canonicalWebURL(strings.TrimSpace(p.URL))
	if err != nil {
		return err
	}
	p.URL = canon
	if strings.TrimSpace(p.HTML) == "" && strings.TrimSpace(p.SSRJSON) == "" {
		return errors.New("html 与 ssrJson 至少提供一项")
	}
	if len(p.HTML) > maxCaptureHTML || len(p.SSRJSON) > maxCaptureSSR {
		return errors.New("载荷过大")
	}
	if p.SSRJSON != "" && !json.Valid([]byte(p.SSRJSON)) {
		return errors.New("ssrJson 不是合法 JSON")
	}
	if utf8.RuneCountInString(p.Title) > maxCaptureTitle || utf8.RuneCountInString(p.UserNote) > maxCaptureNote ||
		utf8.RuneCountInString(p.Platform) > 32 {
		return errors.New("title / userNote / platform 超出长度限制")
	}
	p.TagNames = normalizeTagNames(p.TagNames)
	if len(p.TagNames) > maxCaptureTags {
		return errors.New("标签过多")
	}
	for _, t := range p.TagNames {
		if utf8.RuneCountInString(t) > maxCaptureTagLen {
			return errors.New("标签名过长")
		}
	}
	return nil
}

func (s *HTTPServer) handleCapturePayload(w http.ResponseWriter, r *http.Request, _ principal) {
	var p clientCapturePayload
	if !readJSONBody(w, r, maxCaptureBody, &p) {
		return
	}
	if err := validateCapturePayload(&p); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	lib, ctx := s.opts.Lib, r.Context()
	if p.CollectionID != "" {
		rows, err := lib.rdb().Query(ctx, "SELECT 1 FROM collections WHERE id = ?", p.CollectionID)
		if err != nil || len(rows.Values) == 0 {
			respondError(w, http.StatusBadRequest, "合集不存在")
			return
		}
	}
	// 去重：同一来源已入库则当场返回已有条目，并记下这次访问地址（与队列内判重口径一致）。
	if norm, ok := sourceIdentity(p.URL); ok {
		if dup := lib.importFindDuplicate(ctx, &norm, ""); dup != "" {
			_ = lib.importRememberSourceAccess(ctx, dup, norm, p.URL)
			respondJSON(w, http.StatusOK, map[string]any{"ok": true, "duplicate": true, "taskId": nil, "itemId": dup})
			return
		}
	}
	if lib.imports == nil {
		respondError(w, http.StatusServiceUnavailable, "导入队列未就绪")
		return
	}
	key := jsTrim(p.URL)
	if err := clientPayloads.put(key, p); err != nil {
		respondError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	in := map[string]any{"kind": "url", "input": key}
	if p.CollectionID != "" {
		in["collectionId"] = p.CollectionID
	}
	if len(p.TagNames) > 0 {
		in["tagNames"] = p.TagNames
	}
	raw, _ := json.Marshal(in)
	parsed, err := jsParse(string(raw))
	if err != nil {
		clientPayloads.drop(key)
		respondError(w, http.StatusInternalServerError, "无法创建采集任务")
		return
	}
	tasks, err := lib.imports.Enqueue(ctx, jsArr{parsed})
	if err != nil || len(tasks) == 0 {
		clientPayloads.drop(key)
		msg := "无法创建采集任务"
		if err != nil {
			msg += "：" + err.Error()
		}
		respondError(w, http.StatusInternalServerError, msg)
		return
	}
	id, _ := tasks[0]["id"].(string)
	respondJSON(w, http.StatusAccepted, map[string]any{"ok": true, "duplicate": false, "taskId": id, "itemId": nil, "status": tasks[0]["status"]})
}
