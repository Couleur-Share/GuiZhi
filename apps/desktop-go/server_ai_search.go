package main

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"guizhi-mygo-shell/aiflow"
)

type queryPermissionKey struct{}

var errQueryUnavailable = errors.New("向量查询不可用")

type vectorMatch struct {
	id, kind, asset, digest string
	ordinal                 int
	score                   float64
	image                   *vectorMatch
}
type hybridPreview struct {
	Entries    []map[string]any `json:"entries"`
	ImageOrder []int            `json:"imageOrder,omitempty"` // 仅本页已核验原图在 entries 中的下标，按图片分数降序。
	Total      int              `json:"total"`
	Mode       string           `json:"mode"`
	Notice     string           `json:"notice,omitempty"`
}

// 不能沿用请求开始时的 Token 快照。授权收窄或撤销后，旧候选和计数一起作废。
func (w *serverAIWorker) checkToken(rec *MCPTokenRecord) error {
	if rec == nil {
		return nil
	}
	records, err := mcpTokensFor(w.l.configDir).List()
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.ID == rec.ID && r.TokenHash == rec.TokenHash && r.AllowCloudQuery == rec.AllowCloudQuery &&
			r.Scope.Mode == rec.Scope.Mode && r.Scope.AllowUncategorized == rec.Scope.AllowUncategorized &&
			slices.Equal(r.Scope.AllowedCollections, rec.Scope.AllowedCollections) {
			return nil
		}
	}
	return errAIRestricted
}

// 每次只读 128 个向量。每条收藏按最高分排名，Web 试搜另保留最佳原图的位置。
func (w *serverAIWorker) nearest(ctx context.Context, p aiPlan, q ListQuery, k int, rec *MCPTokenRecord) ([]vectorMatch, error) {
	cond, args, err := q.filters()
	if err != nil {
		return nil, err
	}
	space := p.embeddingSpace()
	// 选帧仅供管理员 Web 试搜，不扩展问答或 MCP 的资料范围。
	webImages := rec == nil && !q.excludeLocal && p.Images
	if webImages && isSearchIdentifier(q.Search) {
		// 无法从画面核实编号。让转写等文字分块独立参与排名。
		cond = append(cond, "v.kind NOT IN ('image','frame')")
	} else if !webImages {
		cond = append(cond, "v.kind!='frame'")
	}
	// 全库按 rowid 续读，避免每 128 块重排剩余向量。限定范围时让 SQLite 先筛条目。
	join := " JOIN "
	if deref(q.Scope, "all") == "all" && q.onlyIDs == nil && q.CollectionScope == nil &&
		deref(q.CollectionID, "") == "" && deref(q.TagID, "") == "" && deref(q.Platform, "") == "" &&
		!q.UncategorizedOnly && !q.StaleUnreviewed && deref(q.SourceOrigin, "") == "" && deref(q.SourceTier, "all") == "all" {
		join = " NOT INDEXED CROSS JOIN "
	}
	sql := ` FROM knowledge_vector_parts v` + join + `knowledge_items i ON i.id=v.item_id
 JOIN server_ai_sources s ON s.id=i.id AND s.mode='cloud'
 JOIN server_ai_embedding_cache c ON c.item_id=i.id AND c.space=v.space AND c.kind='complete'
 WHERE v.space=? AND v.dimensions=768 AND ` + nativeEligible + " AND " + strings.Join(cond, " AND ")
	args = append([]any{space, p.embedSince, space, p.embedSince}, args...)
	guard, err := w.l.aiContext(ctx, "", true)
	if err != nil {
		return nil, err
	}
	exists, err := w.l.rdb().Query(ctx, "SELECT 1"+sql+" LIMIT 1", args...)
	if err != nil {
		return nil, err
	}
	if len(exists.Values) == 0 {
		return nil, errAIRestricted
	}
	if err = w.checkToken(rec); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	queryCtx = context.WithValue(queryCtx, queryPermissionKey{}, func() error {
		if err := w.l.verifyAIContext(guard); err != nil {
			return err
		}
		return w.checkToken(rec)
	})
	vector, err := w.googleQuery(queryCtx, &w.queries, space, q.Search, true)
	if err != nil {
		return nil, errors.Join(errQueryUnavailable, err)
	}
	best := make([]vectorMatch, 0, k)
	images := make(map[string]vectorMatch)
	var cursor int64
	for {
		rows, err := w.l.rdb().Query(ctx, "SELECT v.rowid,v.item_id,v.kind,v.ordinal,v.asset,v.digest,v.vector"+sql+" AND v.rowid>? ORDER BY v.rowid LIMIT 128", append(args, cursor)...)
		if err != nil {
			return nil, err
		}
		for _, v := range rows.Values {
			cursor = asInt(v[0])
			blob, _ := v[6].([]byte)
			if len(blob) != 4*len(vector) {
				return nil, errors.New("候选索引维度异常")
			}
			var score float64
			for i, x := range vector {
				score += float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))) * x
			}
			if math.IsNaN(score) || math.IsInf(score, 0) {
				return nil, errors.New("候选向量异常")
			}
			if score < 0.25 {
				continue
			}
			hit := vectorMatch{id: str(v[1]), kind: str(v[2]), ordinal: int(asInt(v[3])), asset: str(v[4]), digest: str(v[5]), score: score}
			// 图片可能先于正文入库，也可能低于当前第 K 名。只留位置和摘要，不留向量。
			if webImages && hit.kind == "image" && score > images[hit.id].score {
				images[hit.id] = hit
			}
			if len(best) == k && score <= best[k-1].score {
				continue
			}
			at := slices.IndexFunc(best, func(h vectorMatch) bool { return h.id == hit.id })
			if at >= 0 && best[at].score >= score {
				continue
			}
			if at >= 0 {
				best = slices.Delete(best, at, at+1)
			}
			pos := sort.Search(len(best), func(i int) bool { return best[i].score < score })
			best = slices.Insert(best, pos, hit)
			if len(best) > k {
				best = best[:k]
			}
		}
		if len(rows.Values) < 128 {
			break
		}
	}
	for i, hit := range best {
		if image, ok := images[hit.id]; ok && hit.kind != "image" && hit.kind != "frame" {
			best[i].image = &image
		}
	}
	return best, nil
}

func (w *serverAIWorker) matchPart(ctx context.Context, p aiPlan, s aiSource, h vectorMatch) (string, bool, error) {
	if h.kind == "frame" {
		part, err := w.l.savedSearchFrame(ctx, s, h.asset, h.ordinal)
		if err != nil {
			return "", false, err
		}
		return "", part.digest(p.embeddingSpace()) == h.digest, nil
	}
	if h.kind == "image" {
		refs := extractLocalAssetRefs(s.Content, "image")
		if h.ordinal < 0 || h.ordinal >= len(refs) || refs[h.ordinal] != h.asset {
			return "", false, nil
		}
		part := embeddingPart{kind: h.kind, asset: h.asset}
		if err := w.l.readEmbeddingImage(ctx, &part); err != nil {
			return "", false, err
		}
		return "", part.digest(p.embeddingSpace()) == h.digest, nil
	}
	for _, part := range documentParts(s, p.Notes) {
		if part.kind == h.kind && part.ordinal == h.ordinal && part.digest(p.embeddingSpace()) == h.digest {
			return part.text, true, nil
		}
	}
	return "", false, nil
}

func previewHit(e map[string]any) aiflow.SearchHit {
	reasons, _ := e["reviewReasons"].([]string)
	return aiflow.SearchHit{ReviewReasons: reasons, ID: str(e["id"]), Title: str(e["title"]), Snippet: str(e["snippet"]), MatchText: str(e["matchText"]),
		Tier: aiflow.ClassifySourceTier(str(e["sourceOrigin"]), str(e["userNote"])), ReviewStatus: str(e["reviewStatus"])}
}

// 长字母数字编号要求有字面依据，避免仅凭向量相似度返回无关资料。
// 短型号、自然语言和带标点的技术表达式仍按原规则检索。
func isSearchIdentifier(query string) bool {
	if len(query) < 12 {
		return false
	}
	digits := 0
	for _, c := range query {
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			return false
		}
	}
	return digits >= 2 && digits < len(query)
}

// recall 会将各词按前缀做 OR 检索。英文长句的虚词会抢占有限的子句和融合排名。
// 仅精简本地文字分支，保留原始向量查询和包含代码、缩写或其他语言的查询。
func hybridEnglishKeywords(query string) string {
	words := strings.Fields(strings.TrimRight(query, "?!"))
	if len(words) < 3 {
		return query
	}
	kept := words[:0]
	for _, word := range words {
		for i, c := range word {
			if (c < 'a' || c > 'z') && !(i == 0 && c >= 'A' && c <= 'Z') {
				return query
			}
		}
		switch strings.ToLower(word) {
		case "a", "an", "the", "of", "on", "in", "to", "by", "at", "for", "with", "and", "or", "is", "are", "it", "has", "which", "where", "what", "how":
			continue
		}
		kept = append(kept, word)
	}
	if len(kept) < 2 || len(kept) == len(words) {
		return query
	}
	return strings.Join(kept, " ")
}

func (w *serverAIWorker) preview(ctx context.Context, q ListQuery, limit int, rec *MCPTokenRecord) (hybridPreview, error) {
	out := hybridPreview{Mode: "text", Entries: []map[string]any{}}
	q.Search = strings.TrimSpace(q.Search)
	if q.Search == "" || deref(q.Scope, "") == "trash" {
		return out, nil
	}
	if err := w.checkToken(rec); err != nil {
		return out, err
	}
	k := min(150, max(30, limit*3))
	count := float64(k)
	mode := "recall"
	q.Limit, q.Cursor, q.Offset, q.SearchMode = &count, nil, 0, &mode
	var hits []vectorMatch
	p, err := w.plan(ctx)
	if err != nil {
		return out, err
	}
	if !q.textOnly && p.enabled(semanticJobID) && (rec == nil || rec.AllowCloudQuery) {
		hits, err = w.nearest(ctx, p, q, k, rec)
		if err == nil {
			out.Mode = "hybrid"
		} else if errors.Is(err, errAIBudget) {
			out.Notice = "本次只搜索了文字，未使用云端向量（预算未配置或剩余额度不足）。"
		} else if errors.Is(err, errAIReview) {
			out.Notice = "本次只搜索了文字，未使用云端向量（存在待核对费用记录）。"
		} else if !errors.Is(err, errQueryUnavailable) && !errors.Is(err, errAIRestricted) {
			return out, err
		}
	}
	if out.Mode == "text" && out.Notice == "" {
		out.Notice = "本次只搜索了文字，未使用云端向量。"
	}
	// 磁盘读取不占用库写锁。若期间资料或策略变化，只展示重新读取的全文结果。
	state, err := w.l.aiState(ctx)
	if err != nil {
		return out, err
	}
	web := rec == nil && !q.excludeLocal
	identifier := ""
	if web && isSearchIdentifier(q.Search) {
		identifier = strings.ToLower(q.Search)
	}
	matches := map[string]string{}
	for i, h := range hits {
		s, err := w.l.cloudSource(ctx, h.id)
		if errors.Is(err, errAIRestricted) {
			out.Notice = "部分素材已变化或不可用，已跳过相关向量。"
			continue
		}
		if err != nil {
			return out, err
		}
		text, valid, err := w.matchPart(ctx, p, s, h)
		if err != nil || !valid {
			out.Notice = "部分素材已变化或不可用，已跳过相关向量。"
			continue
		}
		// 关键词分支仍可命中标题、正文、标签和批注。
		if identifier != "" && !strings.Contains(strings.ToLower(text), identifier) {
			continue
		}
		matches[h.id] = text
		if h.image != nil {
			if _, valid, err := w.matchPart(ctx, p, s, *h.image); err != nil || !valid {
				hits[i].image = nil
				out.Notice = "部分素材已变化或不可用，已跳过相关向量。"
			}
		}
	}
	// 网络等待之后重新读两路共有的可见范围，避免把旧片段和旧计数带出。
	w.l.writeMu.Lock()
	defer w.l.writeMu.Unlock()
	if len(hits) > 0 {
		current, err := w.l.aiState(ctx)
		if err != nil {
			return out, err
		}
		latest, err := w.plan(ctx)
		if err != nil {
			return out, err
		}
		if current.revision != state.revision || !latest.enabled(semanticJobID) || latest.embeddingSpace() != p.embeddingSpace() || latest.embedSince != p.embedSince {
			hits = nil
			out.Mode = "text"
			out.Notice = "资料或授权有变化，本次只搜索了文字。"
		}
	}
	if web && out.Mode == "hybrid" {
		if identifier != "" && out.Notice == "" {
			out.Notice = "按长编号查找，仅展示有文字匹配的资料。若要找图，可补充颜色、形状或布局。"
		}
		q.Search = hybridEnglishKeywords(q.Search)
	}
	page, err := w.l.knowledgeList(ctx, q)
	if err != nil {
		return out, err
	}
	fts := page.(map[string]any)["entries"].([]map[string]any)
	byID := map[string]map[string]any{}
	imageScores := map[string]float64{}
	var keywords, semantic []aiflow.SearchHit
	for _, e := range fts {
		byID[str(e["id"])] = e
		keywords = append(keywords, previewHit(e))
	}
	if len(hits) > 0 {
		q.Search = ""
		q.onlyIDs = make([]string, 0, len(hits))
		for _, h := range hits {
			q.onlyIDs = append(q.onlyIDs, h.id)
		}
		page, err = w.l.knowledgeList(ctx, q)
		if err != nil {
			return out, err
		}
		visible := map[string]map[string]any{}
		for _, e := range page.(map[string]any)["entries"].([]map[string]any) {
			visible[str(e["id"])] = e
		}
		for _, h := range hits {
			e := visible[h.id]
			if e == nil {
				continue
			}
			text, ok := matches[h.id]
			if !ok {
				continue
			}
			if byID[h.id] != nil {
				e = byID[h.id]
			} else {
				byID[h.id] = e
			}
			e["matchKind"] = h.kind
			if h.kind == "frame" {
				e["startMs"], e["frameNoteId"] = h.ordinal, h.asset
			} else {
				e["partNumber"] = h.ordinal + 1
			}
			if h.kind == "image" {
				e["asset"] = h.asset
				if web {
					imageScores[h.id] = h.score
				}
			} else if h.kind != "frame" {
				e["matchText"] = text
				if web {
					text = strings.TrimPrefix(text, embeddingTextPrefix(str(e["title"])))
				}
				e["snippet"] = makeSnippet(text)
				if h.image != nil {
					e["imageMatch"] = map[string]any{"asset": h.image.asset, "partNumber": h.image.ordinal + 1}
					imageScores[h.id] = h.image.score
				}
			}
			semantic = append(semantic, previewHit(e))
		}
	}
	merged := aiflow.MergeHybridResults(keywords, semantic, limit)
	for i, h := range merged {
		e := byID[h.ID]
		if e["matchKind"] == nil {
			e["matchKind"] = "keyword"
		}
		if _, ok := imageScores[h.ID]; ok {
			out.ImageOrder = append(out.ImageOrder, i)
		}
		out.Entries = append(out.Entries, e)
	}
	sort.SliceStable(out.ImageOrder, func(i, j int) bool {
		return imageScores[merged[out.ImageOrder[i]].ID] > imageScores[merged[out.ImageOrder[j]].ID]
	})
	if err = w.checkToken(rec); err != nil {
		return hybridPreview{}, err
	}
	out.Total = len(byID)
	return out, nil
}

func (s *HTTPServer) handleHybridPreview(out http.ResponseWriter, r *http.Request, _ principal) {
	var in struct {
		Query      ListQuery
		AllowCloud bool
	}
	if !readJSONBody(out, r, 16384, &in) {
		return
	}
	if !in.AllowCloud {
		respondError(out, 403, "请先确认向 Google 发送查询词")
		return
	}
	result, err := s.opts.Lib.aiWorker.preview(r.Context(), in.Query, 20, nil)
	if err != nil {
		respondError(out, 500, "检索失败，请刷新后重试")
		return
	}
	out.Header().Set("Cache-Control", "no-store")
	respondJSON(out, 200, result)
}
