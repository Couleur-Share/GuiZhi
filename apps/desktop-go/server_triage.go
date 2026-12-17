package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 第 76 步：基于已有本地证据的整理建议（相同链接、同内容异标题、相似但版本不同、已有合集与标签建议）。
// 只读本地库，不启动新索引，不自动删改/覆盖/合并，批量采纳逐条记账并在并发编辑时拒绝覆盖。

func (l *Library) initTriage(ctx context.Context) error {
	_, err := l.db.Transaction(ctx, []sqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS server_triage_dismissals(
 kind TEXT NOT NULL,
 item_id TEXT NOT NULL,
 target_id TEXT NOT NULL,
 item_updated_at INTEGER NOT NULL,
 target_updated_at INTEGER NOT NULL,
 dismissed_at INTEGER NOT NULL,
 PRIMARY KEY(kind,item_id,target_id))`},
	})
	return err
}

type triageCandidate struct {
	Kind            string   `json:"kind"` // same_url | same_content_diff_title | similar_version_diff
	Approximate     bool     `json:"approximate"`
	ItemID          string   `json:"itemId"`
	ItemUpdatedAt   int64    `json:"itemUpdatedAt"`
	TargetID        string   `json:"targetId"`
	TargetTitle     string   `json:"targetTitle"`
	TargetUpdatedAt int64    `json:"targetUpdatedAt"`
	Score           float64  `json:"score"`
	Reason          string   `json:"reason"`
	Differences     []string `json:"differences,omitempty"`
	CompareIDs      []string `json:"compareIds"`
}

type triageTaxonomySuggestion struct {
	Kind       string `json:"kind"` // collection | tag
	TargetID   string `json:"targetId"`
	TargetName string `json:"targetName"`
	Confidence string `json:"confidence"` // high | low
	Reason     string `json:"reason"`
}

type triageItemReport struct {
	ItemID              string                     `json:"itemId"`
	Title               string                     `json:"title"`
	UpdatedAt           int64                      `json:"updatedAt"`
	CollectionID        string                     `json:"collectionId,omitempty"`
	Candidates          []triageCandidate          `json:"candidates"`
	SuggestedCollection *triageTaxonomySuggestion  `json:"suggestedCollection,omitempty"`
	SuggestedTags       []triageTaxonomySuggestion `json:"suggestedTags"`
}

type triageDoc struct {
	id, title, content, transcript, collectionID, normURI, rawURI, bodyHash string
	updatedAt                                                               int64
	tokens                                                                  map[string]bool
	versions                                                                []string
	fields                                                                  map[string]string
	tagIDs                                                                  map[string]bool
}

var (
	reTriageToken   = regexp.MustCompile(`[\p{Han}]{2,}|[A-Za-z0-9][A-Za-z0-9._-]{1,31}`)
	reTriageVersion = regexp.MustCompile(`(?i)\bv?\d+\.\d+(?:\.\d+)?(?:-[a-z0-9]+)?\b|\b20\d{2}[-/]\d{1,2}(?:[-/]\d{1,2})?\b`)
	reTriageField   = regexp.MustCompile(`^([^:：=]{1,40})\s*[:：=]\s*(.+)$`)
)

func extractTriageTokens(text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range reTriageToken.FindAllString(strings.ToLower(text), 400) {
		if len([]rune(m)) < 2 {
			continue
		}
		// 中文长串切二元组以便局部相似度匹配，不依赖额外分词库。
		rs := []rune(m)
		if rs[0] >= 0x4e00 && rs[0] <= 0x9fff && len(rs) > 2 {
			for i := 0; i+1 < len(rs); i++ {
				out[string(rs[i:i+2])] = true
			}
		} else {
			out[m] = true
		}
	}
	return out
}

func extractTriageVersions(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range reTriageVersion.FindAllString(text, 20) {
		k := strings.ToLower(m)
		if !seen[k] {
			seen[k] = true
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

func extractTriageFields(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if m := reTriageField.FindStringSubmatch(line); m != nil {
			k := strings.TrimSpace(m[1])
			v := strings.TrimRight(strings.TrimSpace(m[2]), "。；;")
			if k != "" && v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func jaccardSimilarity(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func normalizedBodyHash(content, transcript string) string {
	norm := strings.Join(strings.Fields(strings.TrimSpace(content)+"\n"+strings.TrimSpace(transcript)), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

func (l *Library) buildTriageSuggestions(ctx context.Context, filterItemID string) (map[string]any, error) {
	rows, err := l.rdb().Query(ctx, `SELECT i.id,i.title,i.content,COALESCE(i.transcript,''),COALESCE(i.collection_id,''),i.updated_at,
 COALESCE((SELECT COALESCE(NULLIF(s.normalized_uri,''),s.source_uri,'') FROM source_records s WHERE s.item_id=i.id ORDER BY s.captured_at DESC LIMIT 1),''),
 COALESCE((SELECT s.source_uri FROM source_records s WHERE s.item_id=i.id ORDER BY s.captured_at DESC LIMIT 1),'')
 FROM knowledge_items i WHERE i.deleted_at IS NULL AND i.status='active' ORDER BY i.updated_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	docs := make([]*triageDoc, 0, len(rows.Values))
	byID := map[string]*triageDoc{}
	for _, r := range rows.Values {
		content, transcript := str(r[2]), str(r[3])
		d := &triageDoc{
			id: str(r[0]), title: str(r[1]), content: content, transcript: transcript,
			collectionID: str(r[4]), updatedAt: asInt(r[5]), normURI: str(r[6]), rawURI: str(r[7]),
			bodyHash: normalizedBodyHash(content, transcript),
			tokens:   extractTriageTokens(str(r[1]) + "\n" + content + "\n" + transcript),
			versions: extractTriageVersions(str(r[1]) + "\n" + content + "\n" + transcript),
			fields:   extractTriageFields(content + "\n" + transcript),
			tagIDs:   map[string]bool{},
		}
		docs = append(docs, d)
		byID[d.id] = d
	}

	// 读取已有合集、标签与条目标签关联。
	colRows, err := l.rdb().Query(ctx, "SELECT id,name FROM collections ORDER BY name")
	if err != nil {
		return nil, err
	}
	collections := map[string]string{}
	for _, r := range colRows.Values {
		collections[str(r[0])] = str(r[1])
	}
	tagRows, err := l.rdb().Query(ctx, "SELECT id,name FROM tags ORDER BY name")
	if err != nil {
		return nil, err
	}
	tags := map[string]string{}
	for _, r := range tagRows.Values {
		tags[str(r[0])] = str(r[1])
	}
	ktRows, err := l.rdb().Query(ctx, "SELECT item_id,tag_id FROM knowledge_item_tags")
	if err != nil {
		return nil, err
	}
	for _, r := range ktRows.Values {
		if d := byID[str(r[0])]; d != nil {
			d.tagIDs[str(r[1])] = true
		}
	}

	// 读取当前仍然有效的已忽略记录（若任一方 updated_at 变化则不再抑制）。
	disRows, err := l.rdb().Query(ctx, "SELECT kind,item_id,target_id,item_updated_at,target_updated_at FROM server_triage_dismissals")
	if err != nil {
		return nil, err
	}
	dismissed := map[string][2]int64{}
	for _, r := range disRows.Values {
		key := str(r[0]) + "\x00" + str(r[1]) + "\x00" + str(r[2])
		dismissed[key] = [2]int64{asInt(r[3]), asInt(r[4])}
	}
	isDismissed := func(kind, aID, bID string, aUpd, bUpd int64) bool {
		if pair, ok := dismissed[kind+"\x00"+aID+"\x00"+bID]; ok && pair[0] == aUpd && pair[1] == bUpd {
			return true
		}
		return false
	}

	// 为已有合集构建本地词袋（合集名 + 已归类条目词项 + 域名）。
	colTokens := map[string]map[string]int{}
	colHosts := map[string]map[string]int{}
	for cid, cname := range collections {
		colTokens[cid] = map[string]int{}
		colHosts[cid] = map[string]int{}
		for tok := range extractTriageTokens(cname) {
			colTokens[cid][tok] += 3
		}
	}
	for _, d := range docs {
		if d.collectionID == "" || colTokens[d.collectionID] == nil {
			continue
		}
		for tok := range d.tokens {
			colTokens[d.collectionID][tok]++
		}
		if u, err := url.Parse(d.rawURI); err == nil && u.Host != "" {
			colHosts[d.collectionID][strings.ToLower(u.Host)]++
		}
	}

	targets := docs
	if filterItemID != "" {
		if d := byID[filterItemID]; d != nil {
			targets = []*triageDoc{d}
		} else {
			targets = nil
		}
	}

	reports := []triageItemReport{}
	totalCandidates, totalTax := 0, 0
	for _, d := range targets {
		rep := triageItemReport{
			ItemID:        d.id,
			Title:         d.title,
			UpdatedAt:     d.updatedAt,
			CollectionID:  d.collectionID,
			Candidates:    []triageCandidate{},
			SuggestedTags: []triageTaxonomySuggestion{},
		}
		// 1. 重复 / 版本近似候选
		for _, other := range docs {
			if other.id == d.id {
				continue
			}
			var cand *triageCandidate
			switch {
			case d.normURI != "" && d.normURI == other.normURI:
				cand = &triageCandidate{
					Kind: "same_url", Approximate: false, Score: 1.0,
					Reason: fmt.Sprintf("相同来源链接（%s）", d.normURI),
				}
			case d.bodyHash == other.bodyHash && strings.TrimSpace(d.content+d.transcript) != "":
				reason := "正文完全一致"
				if strings.TrimSpace(d.title) != strings.TrimSpace(other.title) {
					reason = "正文完全一致但标题不同，建议对比后决定保留哪篇"
				}
				cand = &triageCandidate{
					Kind: "same_content_diff_title", Approximate: false, Score: 1.0,
					Reason: reason,
				}
			default:
				sim := jaccardSimilarity(d.tokens, other.tokens)
				sameTitle := strings.TrimSpace(strings.ToLower(d.title)) != "" &&
					strings.TrimSpace(strings.ToLower(d.title)) == strings.TrimSpace(strings.ToLower(other.title))
				if sim >= 0.40 || (sameTitle && sim >= 0.20) {
					diffs := collectVersionDiffs(d, other)
					reason := fmt.Sprintf("内容高度相似（词项重叠 %.0f%%），但存在版本或细节差异（近似不等于重复，请先对比原文）", sim*100)
					if len(diffs) > 0 {
						reason = fmt.Sprintf("相似但版本或关键值不同（词项重叠 %.0f%%，近似不等于重复）", sim*100)
					}
					cand = &triageCandidate{
						Kind: "similar_version_diff", Approximate: true, Score: sim,
						Reason: reason, Differences: diffs,
					}
				}
			}
			if cand == nil || isDismissed(cand.Kind, d.id, other.id, d.updatedAt, other.updatedAt) {
				continue
			}
			cand.ItemID = d.id
			cand.ItemUpdatedAt = d.updatedAt
			cand.TargetID = other.id
			cand.TargetTitle = other.title
			cand.TargetUpdatedAt = other.updatedAt
			cand.CompareIDs = []string{d.id, other.id}
			rep.Candidates = append(rep.Candidates, *cand)
		}
		sort.SliceStable(rep.Candidates, func(i, j int) bool {
			if rep.Candidates[i].Approximate != rep.Candidates[j].Approximate {
				return !rep.Candidates[i].Approximate
			}
			return rep.Candidates[i].Score > rep.Candidates[j].Score
		})

		// 2. 已有合集建议（仅对未归类条目，绝不创建新合集）
		if d.collectionID == "" {
			bestCID, bestScore, bestMatched := "", 0, []string{}
			host := ""
			if u, err := url.Parse(d.rawURI); err == nil {
				host = strings.ToLower(u.Host)
			}
			for cid, bag := range colTokens {
				score := 0
				var matched []string
				for tok := range d.tokens {
					if w := bag[tok]; w > 0 {
						score += min(w, 3)
						if len(matched) < 4 {
							matched = append(matched, tok)
						}
					}
				}
				if host != "" && colHosts[cid][host] > 0 {
					score += 4
					matched = append([]string{host}, matched...)
				}
				if score > bestScore || (score == bestScore && cid < bestCID) {
					bestCID, bestScore, bestMatched = cid, score, matched
				}
			}
			if bestCID != "" && bestScore >= 2 && !isDismissed("collection", d.id, bestCID, d.updatedAt, 0) {
				conf := "low"
				if bestScore >= 5 {
					conf = "high"
				}
				sort.Strings(bestMatched)
				rep.SuggestedCollection = &triageTaxonomySuggestion{
					Kind: "collection", TargetID: bestCID, TargetName: collections[bestCID],
					Confidence: conf,
					Reason:     fmt.Sprintf("命中已有合集「%s」的本地证据（%s）", collections[bestCID], strings.Join(bestMatched, "、")),
				}
			}
		}

		// 3. 存量标签建议（仅复用已有标签）
		textLower := strings.ToLower(d.title + "\n" + d.content + "\n" + d.transcript)
		for tid, tname := range tags {
			if d.tagIDs[tid] || strings.TrimSpace(tname) == "" {
				continue
			}
			if isDismissed("tag", d.id, tid, d.updatedAt, 0) {
				continue
			}
			needle := strings.ToLower(strings.TrimSpace(tname))
			if strings.Contains(textLower, needle) {
				rep.SuggestedTags = append(rep.SuggestedTags, triageTaxonomySuggestion{
					Kind: "tag", TargetID: tid, TargetName: tname, Confidence: "high",
					Reason: fmt.Sprintf("原文中直接出现存量标签「%s」", tname),
				})
			}
		}
		sort.SliceStable(rep.SuggestedTags, func(i, j int) bool {
			return rep.SuggestedTags[i].TargetName < rep.SuggestedTags[j].TargetName
		})

		if len(rep.Candidates) > 0 || rep.SuggestedCollection != nil || len(rep.SuggestedTags) > 0 {
			totalCandidates += len(rep.Candidates)
			if rep.SuggestedCollection != nil {
				totalTax++
			}
			totalTax += len(rep.SuggestedTags)
			reports = append(reports, rep)
		}
	}

	return map[string]any{
		"items":                    reports,
		"totalCandidates":          totalCandidates,
		"totalTaxonomySuggestions": totalTax,
		"localEvidenceOnly":        true,
	}, nil
}

func collectVersionDiffs(a, b *triageDoc) []string {
	var diffs []string
	if !slices.Equal(a.versions, b.versions) && (len(a.versions) > 0 || len(b.versions) > 0) {
		diffs = append(diffs, fmt.Sprintf("版本/日期标识：%s ↔ %s",
			nonEmptyJoin(a.versions, "无"), nonEmptyJoin(b.versions, "无")))
	}
	keys := make([]string, 0, len(a.fields))
	for k := range a.fields {
		if bv, ok := b.fields[k]; ok && bv != a.fields[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		diffs = append(diffs, fmt.Sprintf("%s：%s ↔ %s", k, a.fields[k], b.fields[k]))
	}
	return diffs
}

func nonEmptyJoin(list []string, fallback string) string {
	if len(list) == 0 {
		return fallback
	}
	return strings.Join(list, " / ")
}

func (s *HTTPServer) handleTriageSuggestions(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		ItemID string `json:"itemId"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	out, err := s.opts.Lib.buildTriageSuggestions(r.Context(), strings.TrimSpace(req.ItemID))
	if err != nil {
		respondError(w, 500, "生成本地整理建议失败，请重试")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, out)
}

func (s *HTTPServer) handleTriageDismiss(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Kind            string `json:"kind"`
		ItemID          string `json:"itemId"`
		TargetID        string `json:"targetId"`
		ItemUpdatedAt   int64  `json:"itemUpdatedAt"`
		TargetUpdatedAt int64  `json:"targetUpdatedAt"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	if req.Kind == "" || req.ItemID == "" || req.TargetID == "" || req.ItemUpdatedAt <= 0 {
		respondError(w, 400, "缺少忽略建议所需的条目和版本信息")
		return
	}
	l := s.opts.Lib
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	rows, err := l.db.Query(r.Context(), "SELECT updated_at FROM knowledge_items WHERE id=? AND deleted_at IS NULL", req.ItemID)
	if err != nil || len(rows.Values) != 1 || asInt(rows.Values[0][0]) != req.ItemUpdatedAt {
		respondError(w, 409, "条目已被编辑或删除，请刷新后重新核对")
		return
	}
	if req.TargetUpdatedAt > 0 {
		tRows, err := l.db.Query(r.Context(), "SELECT updated_at FROM knowledge_items WHERE id=? AND deleted_at IS NULL", req.TargetID)
		if err != nil || len(tRows.Values) != 1 || asInt(tRows.Values[0][0]) != req.TargetUpdatedAt {
			respondError(w, 409, "对比条目已被编辑或删除，请刷新后重新核对")
			return
		}
	}
	_, err = l.db.Execute(r.Context(), `INSERT OR REPLACE INTO server_triage_dismissals(kind,item_id,target_id,item_updated_at,target_updated_at,dismissed_at)
 VALUES(?,?,?,?,?,?)`, req.Kind, req.ItemID, req.TargetID, req.ItemUpdatedAt, req.TargetUpdatedAt, nowMs())
	if err != nil {
		respondError(w, 500, "保存忽略记录失败")
		return
	}
	respondJSON(w, 200, map[string]any{"ok": true})
}

type triageApplyAction struct {
	ItemID            string   `json:"itemId"`
	ExpectedUpdatedAt int64    `json:"expectedUpdatedAt"`
	CollectionID      *string  `json:"collectionId,omitempty"`
	AddTagIDs         []string `json:"addTagIds,omitempty"`
}

type triageApplyResult struct {
	ItemID    string `json:"itemId"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

// handleTriageApply 人工明确采纳归类/标签建议：逐条记账、并发冲突单条报错不中断整批、
// 存在任意失败时整体 ok=false；绝不自动删改原文、覆盖或合并条目。
func (s *HTTPServer) handleTriageApply(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Actions []triageApplyAction `json:"actions"`
	}
	if !readJSONBody(w, r, 65536, &req) {
		return
	}
	if len(req.Actions) == 0 || len(req.Actions) > 50 {
		respondError(w, 400, "请提供 1 到 50 条待确认的整理操作")
		return
	}
	l := s.opts.Lib
	l.writeMu.Lock()
	defer l.writeMu.Unlock()

	results := make([]triageApplyResult, 0, len(req.Actions))
	succeeded, failed := 0, 0
	for _, act := range req.Actions {
		res := l.applyOneTriageAction(r.Context(), act)
		if res.OK {
			succeeded++
		} else {
			failed++
		}
		results = append(results, res)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, map[string]any{
		"ok":        failed == 0,
		"total":     len(req.Actions),
		"succeeded": succeeded,
		"failed":    failed,
		"results":   results,
	})
}

func (l *Library) applyOneTriageAction(ctx context.Context, act triageApplyAction) triageApplyResult {
	if act.ItemID == "" || act.ExpectedUpdatedAt <= 0 {
		return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "缺少条目 ID 或版本校验"}
	}
	if act.CollectionID == nil && len(act.AddTagIDs) == 0 {
		return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "未指定要采纳的合集或标签"}
	}
	rows, err := l.db.Query(ctx, "SELECT updated_at FROM knowledge_items WHERE id=? AND deleted_at IS NULL", act.ItemID)
	if err != nil {
		return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "读取条目状态失败"}
	}
	if len(rows.Values) != 1 {
		return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "条目不存在或已移入回收站"}
	}
	if asInt(rows.Values[0][0]) != act.ExpectedUpdatedAt {
		return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "条目已被并发编辑，请刷新后重新核对"}
	}
	var stmts []sqlite.Statement
	nextUpdated := nowMs()
	if nextUpdated <= act.ExpectedUpdatedAt {
		nextUpdated = act.ExpectedUpdatedAt + 1
	}
	if act.CollectionID != nil && *act.CollectionID != "" {
		cRows, err := l.db.Query(ctx, "SELECT 1 FROM collections WHERE id=?", *act.CollectionID)
		if err != nil || len(cRows.Values) != 1 {
			return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "目标合集不存在"}
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "UPDATE knowledge_items SET collection_id=?,updated_at=? WHERE id=? AND updated_at=? AND deleted_at IS NULL",
			Args: []any{*act.CollectionID, nextUpdated, act.ItemID, act.ExpectedUpdatedAt},
		})
	} else {
		stmts = append(stmts, sqlite.Statement{
			SQL:  "UPDATE knowledge_items SET updated_at=? WHERE id=? AND updated_at=? AND deleted_at IS NULL",
			Args: []any{nextUpdated, act.ItemID, act.ExpectedUpdatedAt},
		})
	}
	for _, tid := range act.AddTagIDs {
		tRows, err := l.db.Query(ctx, "SELECT 1 FROM tags WHERE id=?", tid)
		if err != nil || len(tRows.Values) != 1 {
			return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "存量标签不存在：" + tid}
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT OR IGNORE INTO knowledge_item_tags(item_id,tag_id) VALUES(?,?)",
			Args: []any{act.ItemID, tid},
		})
	}
	txRes, err := l.db.Transaction(ctx, stmts)
	if err != nil || len(txRes) == 0 || txRes[0].Changes != 1 {
		return triageApplyResult{ItemID: act.ItemID, OK: false, Error: "写入失败或版本冲突"}
	}
	return triageApplyResult{ItemID: act.ItemID, OK: true, UpdatedAt: nextUpdated}
}
