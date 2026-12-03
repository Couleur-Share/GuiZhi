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
	"regexp"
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
	URL string `json:"url"`
	// OriginURL 是客户端跳转前的初始分享入口（如抖音 / 小红书短链），仅用于去重与平台识别。
	OriginURL    string   `json:"originUrl"`
	Platform     string   `json:"platform"`
	HTML         string   `json:"html"`
	SSRJSON      string   `json:"ssrJson"`
	Title        string   `json:"title"`
	UserNote     string   `json:"userNote"`
	CollectionID string   `json:"collectionId"`
	TagNames     []string `json:"tagNames"`

	// backfillItemID 非空表示这是对已有视频条目的「补文字稿」重采：成功时原地更新该条目而非新建（仅服务端内部设置，不接受客户端传入）。
	backfillItemID string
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

// payloadKeys 返回载荷的全部索引键：原始键与其 sourceIdentity 规范形态（二者不同才有第二个）。
func payloadKeys(key string) []string {
	keys := []string{key}
	if norm, ok := sourceIdentity(key); ok && norm != key {
		keys = append(keys, norm)
	}
	return keys
}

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
	for _, k := range payloadKeys(key) { // 规范形态也建索引：URL 规范化差异不致漏取
		s.m[k] = storedPayload{p: p, at: now}
	}
	return nil
}

// take 按任务的 sourceInput 或其规范形态取走载荷，并清理该载荷的全部索引。
func (s *clientPayloadStore) take(key string) (clientCapturePayload, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range payloadKeys(key) {
		if v, ok := s.m[k]; ok {
			for _, del := range append(payloadKeys(k), payloadKeys(jsTrim(v.p.URL))...) {
				delete(s.m, del)
			}
			return v.p, true
		}
	}
	return clientCapturePayload{}, false
}

func (s *clientPayloadStore) drop(key string) {
	s.mu.Lock()
	for _, k := range payloadKeys(key) {
		delete(s.m, k)
	}
	s.mu.Unlock()
}

// extractWithClientPayload 是导入队列的抽取入口（经 Library.extractOverride 接入）：
// 任务有客户端载荷时直接由载荷构造正文；否则走默认连接器。
func (l *Library) extractWithClientPayload(ctx context.Context, task map[string]any, onStage func(string)) (*extractedContent, error) {
	if kind, _ := task["sourceKind"].(string); kind == "url" {
		if in, _ := task["sourceInput"].(string); in != "" {
			if p, ok := clientPayloads.take(in); ok {
				return l.extractFromClientPayload(ctx, p, onStage)
			}
		}
	}
	ex, err := l.defaultExtract(ctx, task, onStage)
	if l.headlessServer && ex != nil && strings.Contains(ex.DegradedReason, "[structure_missing]") {
		ex.DegradedReason += headlessCaptureHint
	}
	return ex, err
}

// headlessCaptureHint 追加在服务端直抓失败原因后：无头服务端没有内置浏览器，抖音 / 小红书只能由客户端提供页面数据。
const headlessCaptureHint = "；当前服务端无内置浏览器，请在鸿蒙客户端使用「应用内抓取」采集"

// extractFromClientPayload 把客户端载荷变成可入库内容：抖音 / 小红书走既有视频 / 图文管线
// （下载 → 转写 / OCR → 总结），其余平台与普通网页沿用 buildClientExtract 清洗 HTML。
// 有效提取完成后自动清理同源遗留的 failed 任务（如用户先误触服务端直抓失败、后改用应用内抓取补救）。
func (l *Library) extractFromClientPayload(ctx context.Context, p clientCapturePayload, onStage func(string)) (*extractedContent, error) {
	var ex *extractedContent
	var err error
	switch clientPayloadPlatform(p) {
	case "douyin":
		ex, err = l.extractDouyinClientPayload(ctx, p, onStage)
	case "xiaohongshu":
		ex, err = l.extractXiaohongshuClientPayload(ctx, p, onStage)
	default:
		ex = buildClientExtract(p)
	}
	if err == nil && ex != nil && ex.DegradedReason == "" && p.backfillItemID != "" {
		if ex.ItemType == "video" && ex.Transcript != nil && strings.TrimSpace(*ex.Transcript) != "" {
			ex.BackfillItemID = p.backfillItemID
		} else {
			// 仍没有文字稿：任务按失败处理，原条目保持不变，绝不新建重复条目
			ex.DegradedReason = ex.WarningReason
			if ex.DegradedReason == "" {
				ex.DegradedReason = "未能生成文字稿，原条目保持不变"
			}
		}
	}
	if err == nil && ex != nil && ex.DegradedReason == "" {
		l.clearSupersededFailedTasks(ctx, p.URL, p.OriginURL)
	}
	return ex, err
}

// shouldBackfillClientVideoTranscript 判断「同源已入库」的客户端载荷是否应改为补文字稿：
// 抖音 / 小红书 + 已配置转写路由 + 已有条目是未删除的视频且文字稿为空。
func (l *Library) shouldBackfillClientVideoTranscript(ctx context.Context, itemID string, p clientCapturePayload) bool {
	if clientPayloadPlatform(p) == "" || l.resolveTranscriptionConfig() == nil {
		return false
	}
	rows, err := l.rdb().Query(ctx, "SELECT item_type, transcript FROM knowledge_items WHERE id = ? AND deleted_at IS NULL", itemID)
	if err != nil || len(rows.Values) == 0 {
		return false
	}
	if t, _ := rows.Values[0][0].(string); t != "video" {
		return false
	}
	switch tr := rows.Values[0][1].(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(tr) == ""
	}
	return false
}

// clearSupersededFailedTasks 清理与本次成功端侧抓取同源的历史失败任务，避免「处理中心 → 采集问题」残留已补救的旧报错。
func (l *Library) clearSupersededFailedTasks(ctx context.Context, urls ...string) {
	targets := map[string]bool{}
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		targets[u] = true
		if canon, err := canonicalWebURL(u); err == nil && canon != "" {
			targets[canon] = true
		}
		if norm, ok := sourceIdentity(u); ok && norm != "" {
			targets[norm] = true
		}
	}
	if len(targets) == 0 {
		return
	}
	failed, err := l.importTaskListByStatus(ctx, "failed")
	if err != nil {
		return
	}
	removed := false
	for _, t := range failed {
		in, _ := t["sourceInput"].(string)
		in = strings.TrimSpace(in)
		if in == "" {
			continue
		}
		match := targets[in]
		if !match {
			if canon, cerr := canonicalWebURL(in); cerr == nil && targets[canon] {
				match = true
			}
		}
		if !match {
			if norm, ok := sourceIdentity(in); ok && targets[norm] {
				match = true
			}
		}
		if match {
			if ok, _ := l.importTaskRemove(ctx, t["id"]); ok {
				removed = true
			}
		}
	}
	if removed {
		l.pushMain(chImportChanged, map[string]any{})
	}
}

// clientPayloadPlatform 判定载荷所属的抖音 / 小红书：先看最终地址，再看跳转前的入口，最后信任客户端声明；其余返回 ""。
func clientPayloadPlatform(p clientCapturePayload) string {
	vp := detectVideoPlatform(p.URL)
	if vp == "" && p.OriginURL != "" {
		vp = detectVideoPlatform(p.OriginURL)
	}
	if vp == "" && (p.Platform == "douyin" || p.Platform == "xiaohongshu") {
		vp = p.Platform
	}
	if vp == "douyin" || vp == "xiaohongshu" {
		return vp
	}
	return ""
}

// clientPayloadJSON 把 ssrJson 解成载荷列表：顶层数组（端侧被动捕获池）展开，否则视为单个响应。
func clientPayloadJSON(raw string) []any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	v, err := jsParse(raw)
	if err != nil {
		return nil
	}
	if arr, ok := v.(jsArr); ok {
		return []any(arr)
	}
	return []any{v}
}

func (l *Library) extractDouyinClientPayload(ctx context.Context, p clientCapturePayload, onStage func(string)) (*extractedContent, error) {
	awemeID := extractAwemeID(p.URL)
	if awemeID == "" && p.OriginURL != "" {
		awemeID = extractAwemeID(p.OriginURL)
	}
	payloads := clientPayloadJSON(p.SSRJSON)
	if awemeID == "" { // 短链落地页没有 ID：从详情响应里按「数字 aweme_id + video/images」找
		for _, pl := range payloads {
			rec := findJSRecord(pl, func(r *jsObj) bool {
				return reDouyinAwemeID.MatchString(douyinReadString(r.get("aweme_id"))) && (vTruthy(r.get("video")) || vTruthy(r.get("images")))
			}, 0)
			if rec != nil {
				awemeID = douyinReadString(rec.get("aweme_id"))
				break
			}
		}
	}
	var aweme *douyinAweme
	tryParse := func(html string) {
		if aweme != nil || html == "" {
			return
		}
		if a, err := l.parseDouyinRouterData(html, awemeID); err == nil {
			aweme = a
		}
	}
	if awemeID != "" {
		tryParse(douyinDetailResponseHTML(payloads, awemeID))
	} else {
		tryParse(douyinNetworkResponseHTML(payloads))
	}
	tryParse(p.HTML)
	if aweme == nil { // 验证码页 / 空壳：如实失败，绝不把空壳或原始 JSON 存成 webpage
		return &extractedContent{Title: p.URL, ItemType: "video",
			DegradedReason: "端侧页面未包含抖音作品详情（请确认已在页面内完成验证或登录后重新提取）"}, nil
	}
	deps := l.newVideoDeps(ctx, onStage)
	deps.douyin.fetch = func(context.Context, string) (*douyinAweme, error) { return aweme, nil }
	return l.finishClientVideoExtract(ctx, p, "douyin", deps)
}

func (l *Library) extractXiaohongshuClientPayload(ctx context.Context, p clientCapturePayload, onStage func(string)) (*extractedContent, error) {
	noteID := extractXhsNoteID(p.URL)
	if noteID == "" && p.OriginURL != "" {
		noteID = extractXhsNoteID(p.OriginURL)
	}
	var note *xiaohongshuNote
	tryParse := func(html string) {
		if note != nil || html == "" {
			return
		}
		if n, err := l.parseXiaohongshuNote(html, noteID); err == nil {
			note = n
		}
	}
	tryParse(xhsNetworkResponseHTML(clientPayloadJSON(p.SSRJSON)))
	tryParse(p.HTML)
	if note == nil {
		return &extractedContent{Title: p.URL, ItemType: "video",
			DegradedReason: "端侧页面未包含小红书笔记详情（请确认已在页面内完成登录/验证或使用完整分享链接）"}, nil
	}
	deps := l.newVideoDeps(ctx, onStage)
	deps.xiaohongshu.fetch = func(context.Context, string) (*xiaohongshuNote, error) { return note, nil }
	return l.finishClientVideoExtract(ctx, p, "xiaohongshu", deps)
}

// 平台自动生成的分享口令模板（抖音「复制打开抖音」、快手 / 淘宝「复制此链接」、小红书「😆 口令 😆」、B 站「【标题-哔哩哔哩】」）：
// 软件替用户写的，不是用户的批注；与鸿蒙端 ClientCaptureRouter.ts 的 stripShareBoilerplateNote 同口径。
var (
	shareBoilerTailRe     = regexp.MustCompile(`(?:\d+\.\d+\s+)?复制(?:打开|此链接|此消息|本条信息|这段内容|整段)`)
	shareBoilerResidueTok = regexp.MustCompile(`^[A-Za-z0-9:@./_-]+$`)
	shareBoilerResidueHas = regexp.MustCompile(`[@:/0-9]`)
	shareBoilerPatterns   = []*regexp.Regexp{
		regexp.MustCompile(`复制(?:打开|此链接|此消息|本条信息|这段内容|整段)`),
		regexp.MustCompile(`(?i)打开\s*【?(?:抖音|小红书|Dou音|快手|微博|哔哩哔哩|B站|bilibili)】?\s*(?:App\s*查看|搜索\s*[，,]?\s*直接观看|[，,]\s*看看\s*【)`),
		regexp.MustCompile(`😆\s*[A-Za-z0-9]{6,}\s*😆`),
		regexp.MustCompile(`(?i)【[^】]*[-|｜丨—]\s*(?:哔哩哔哩|小红书|bilibili)[^】]*】`),
	}
	shareBoilerBlankRuns = regexp.MustCompile(`[ \t\x{3000}]+`)
	shareBoilerNewlines  = regexp.MustCompile(`\n{3,}`)
)

func matchesShareBoilerplate(line string) bool {
	for _, re := range shareBoilerPatterns {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

// isShareResidue 判断口令行后遗留的短码残片（如 `08/21 q@e.Ox`、`:3pm`）：无中文、很短、全是口令字符且带 @ : / 或数字；单独的英文词（TODO）不算。
func isShareResidue(line string) bool {
	if line == "" || utf8.RuneCountInString(line) > 40 || containsHan(line) || !shareBoilerResidueHas.MatchString(line) {
		return false
	}
	for _, tok := range strings.Split(line, " ") {
		if tok != "" && !shareBoilerResidueTok.MatchString(tok) {
			return false
		}
	}
	return true
}

func containsHan(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

// stripShareBoilerplateNote 逐行剥离平台分享口令模板，只保留用户自己写的文字：
// 整行是口令则剔除；用户前缀后接口令则截去口令尾段；口令行之后紧跟的短码残片一并剔除；未命中模板的行原样保留（含链接）。
// 仅用于采集入口；详情页手动编辑批注（knowledge_write.go）不经此函数，用户可保存任意文字。
func stripShareBoilerplateNote(note string) string {
	lines := strings.Split(strings.ReplaceAll(note, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	afterTemplate := false
	for _, raw := range lines {
		line := strings.TrimSpace(shareBoilerBlankRuns.ReplaceAllString(raw, " "))
		if line == "" {
			kept = append(kept, "")
			afterTemplate = false
			continue
		}
		hit := false
		if loc := shareBoilerTailRe.FindStringIndex(line); loc != nil {
			line = strings.TrimSpace(line[:loc[0]])
			hit = true
		} else if matchesShareBoilerplate(line) {
			line = ""
			hit = true
		}
		switch {
		case hit:
			// 截断后的前缀仍含其他口令特征，或只剩口令残片，则不是用户的话
			if line != "" && (matchesShareBoilerplate(line) || isShareResidue(line)) {
				line = ""
			}
			afterTemplate = true
		case afterTemplate && isShareResidue(line):
			line = ""
		default:
			afterTemplate = false
		}
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(shareBoilerNewlines.ReplaceAllString(strings.Join(kept, "\n"), "\n\n"))
}

// finishClientVideoExtract 以注入的已解析作品跑既有视频 / 图文采集主流程，并写入采集附言。
func (l *Library) finishClientVideoExtract(ctx context.Context, p clientCapturePayload, platform string, deps videoDeps) (*extractedContent, error) {
	ex, err := l.extractVideoURL(ctx, p.URL, platform, deps)
	if err != nil {
		return nil, err
	}
	ex.UserNote = stripShareBoilerplateNote(p.UserNote)
	return ex, nil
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
	ex.UserNote = stripShareBoilerplateNote(p.UserNote)
	return ex
}

func validateCapturePayload(p *clientCapturePayload) error {
	canon, err := canonicalWebURL(strings.TrimSpace(p.URL))
	if err != nil {
		return err
	}
	p.URL = canon
	if strings.TrimSpace(p.OriginURL) != "" {
		origin, err := canonicalWebURL(strings.TrimSpace(p.OriginURL))
		if err != nil {
			return err
		}
		p.OriginURL = origin
	}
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
	// 先按最终地址判重，未命中再按跳转前的入口（短链）判重。
	// 例外：已入库的抖音 / 小红书视频缺文字稿、而服务端已配置转写时，按重采原地补齐（不新建条目）。
	backfill := false
dedupe:
	for _, raw := range []string{p.URL, p.OriginURL} {
		if raw == "" {
			continue
		}
		if norm, ok := sourceIdentity(raw); ok {
			if dup := lib.importFindDuplicate(ctx, &norm, ""); dup != "" {
				_ = lib.importRememberSourceAccess(ctx, dup, norm, raw)
				if lib.shouldBackfillClientVideoTranscript(ctx, dup, p) {
					p.backfillItemID = dup
					backfill = true
					break dedupe
				}
				respondJSON(w, http.StatusOK, map[string]any{"ok": true, "duplicate": true, "taskId": nil, "itemId": dup})
				return
			}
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
	if backfill {
		in["forceDuplicate"] = true // 绕过队列前置判重，进入 extractFromClientPayload；入库阶段改为原地更新
	}
	if p.CollectionID != "" {
		in["collectionId"] = p.CollectionID
	}
	if len(p.TagNames) > 0 {
		in["tagNames"] = p.TagNames
	}
	if note := stripShareBoilerplateNote(p.UserNote); note != "" {
		in["userNote"] = note // 与队列合并同源任务时保留附言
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
