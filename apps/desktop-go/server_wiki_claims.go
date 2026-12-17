package main

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

// 第 77 步：Wiki 结论可追溯、可纠偏（纯本地证据简报）。
// 按结论列原句、版本/日期、适用条件与来源层级（人工校正 T1 > 较新原资料 > 较早原资料）；
// 先识别数字、时效与明确字段冲突，标题或表述不同绝不自动裁决。

type wikiBriefSource struct {
	ItemID          string `json:"itemId"`
	Title           string `json:"title"`
	UpdatedAt       int64  `json:"updatedAt"`
	SourceTier      string `json:"sourceTier"`
	SourceTierLabel string `json:"sourceTierLabel"`
	AuthorityRank   int    `json:"authorityRank"`
	Version         string `json:"version,omitempty"`
	Date            string `json:"date,omitempty"`
	Condition       string `json:"condition,omitempty"`
	PrivacyMode     string `json:"privacyMode"`
	StaleAfterPage  bool   `json:"staleAfterPage"`
	HasHumanNote    bool   `json:"hasHumanNote"`
	UserNote        string `json:"userNote,omitempty"`
	Excerpt         string `json:"excerpt"`
}

type wikiClaimEntry struct {
	ItemID        string `json:"itemId"`
	Title         string `json:"title"`
	Authority     string `json:"authority"` // human_correction | source
	AuthorityRank int    `json:"authorityRank"`
	SourceTier    string `json:"sourceTier"`
	Value         string `json:"value"`
	Quote         string `json:"quote"`
	Version       string `json:"version,omitempty"`
	Date          string `json:"date,omitempty"`
	Condition     string `json:"condition,omitempty"`
	UpdatedAt     int64  `json:"updatedAt"`
}

type wikiClaimComparison struct {
	Field        string           `json:"field"`
	ConflictKind string           `json:"conflictKind"` // numeric_or_value_conflict | freshness_or_version_diff
	AutoDecided  bool             `json:"autoDecided"`
	Guidance     string           `json:"guidance"`
	Entries      []wikiClaimEntry `json:"entries"`
}

type wikiWordingNote struct {
	ItemID  string   `json:"itemId"`
	Title   string   `json:"title"`
	Quotes  []string `json:"quotes"`
	Message string   `json:"message"`
}

var (
	reWikiDate       = regexp.MustCompile(`\b20\d{2}[-/.]\d{1,2}(?:[-/.]\d{1,2})?\b`)
	reWikiVer        = regexp.MustCompile(`(?i)\bv\d+\.\d+(?:\.\d+)?(?:-[a-z0-9]+)?\b`)
	reWikiDigit      = regexp.MustCompile(`\d`)
	reWikiConditionK = regexp.MustCompile(`^(适用条件|适用范围|适用环境|适用版本|前提|前提条件|环境|场景|condition|scope|applies to)$`)
	reWikiVersionK   = regexp.MustCompile(`^(版本|日期|更新时间|发布日期|时效|version|date)$`)
)

func extractWikiLines(text string) []string {
	var out []string
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func extractWikiMeta(text string) (version, date, condition string) {
	if m := reWikiVer.FindString(text); m != "" {
		version = m
	}
	if m := reWikiDate.FindString(text); m != "" {
		date = m
	}
	for _, line := range extractWikiLines(text) {
		m := reTriageField.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		k := strings.TrimSpace(m[1])
		v := strings.TrimRight(strings.TrimSpace(m[2]), "。；;")
		kl := strings.ToLower(k)
		switch {
		case reWikiConditionK.MatchString(kl) && condition == "":
			condition = v
		case (kl == "版本" || kl == "version") && version == "":
			version = v
		case (kl == "日期" || kl == "发布日期" || kl == "更新时间" || kl == "date") && date == "":
			date = v
		}
	}
	return version, date, condition
}

func (l *Library) buildWikiConflictBrief(ctx context.Context, pageID string) (map[string]any, error) {
	if err := l.flushWikiInvalidations(ctx); err != nil {
		return nil, err
	}
	pRows, err := l.rdb().Query(ctx, `SELECT id,title,updated_at,generated_at,manual_edited_at,summary,body FROM wiki_pages WHERE id=?`, pageID)
	if err != nil {
		return nil, err
	}
	if len(pRows.Values) != 1 {
		return nil, nil
	}
	p := pRows.Values[0]
	pageUpdatedAt := asInt(p[2])
	pageGeneratedAt := asInt(p[3])
	manualEdited := p[4] != nil

	sRows, err := l.rdb().Query(ctx, `SELECT s.item_id,s.created_at,
 COALESCE(i.title,''),COALESCE(i.content,''),COALESCE(i.transcript,''),COALESCE(i.user_note,''),
 COALESCE(i.source_origin,''),COALESCE(i.review_status,''),COALESCE(i.updated_at,0),i.deleted_at,
 COALESCE(a.mode,'ask')
 FROM wiki_page_sources s
 LEFT JOIN knowledge_items i ON i.id=s.item_id
 LEFT JOIN server_ai_sources a ON a.id=s.item_id
 WHERE s.page_id=? ORDER BY COALESCE(i.updated_at,0) DESC, s.item_id ASC`, pageID)
	if err != nil {
		return nil, err
	}

	// 读取人工对视频帧笔记的校正（若有）
	fcRows, err := l.rdb().Query(ctx, `SELECT n.item_id,n.start_ms,c.body,n.id
 FROM server_frame_notes n
 JOIN server_frame_note_correction c ON c.note_id=n.id
 JOIN wiki_page_sources s ON s.item_id=n.item_id
 WHERE s.page_id=? ORDER BY n.id DESC`, pageID)
	if err != nil {
		return nil, err
	}
	frameCorrections := map[string][]struct {
		body      string
		updatedAt int64
	}{}
	for _, r := range fcRows.Values {
		id := str(r[0])
		frameCorrections[id] = append(frameCorrections[id], struct {
			body      string
			updatedAt int64
		}{body: str(r[2]), updatedAt: asInt(r[3])})
	}

	sugRows, err := l.rdb().Query(ctx, "SELECT reason FROM wiki_page_suggestions WHERE page_id=?", pageID)
	if err != nil {
		return nil, err
	}
	noteChanges, err := l.wikiNoteChanges(ctx, pageID)
	if err != nil {
		return nil, err
	}

	mixedLocal := false
	needsReview := false
	var reviewReasons []string
	if len(sugRows.Values) > 0 {
		needsReview = true
		reviewReasons = append(reviewReasons, "存在待审更新建议："+str(sugRows.Values[0][0]))
	}
	if len(noteChanges[pageID]) > 0 {
		needsReview = true
		reviewReasons = append(reviewReasons, fmt.Sprintf("关联的 %d 条视频人工校正已更新", len(noteChanges[pageID])))
	}

	type fieldBucket struct {
		entries []wikiClaimEntry
		values  map[string]bool
	}
	buckets := map[string]*fieldBucket{}
	addEntry := func(field string, e wikiClaimEntry) {
		b := buckets[field]
		if b == nil {
			b = &fieldBucket{values: map[string]bool{}}
			buckets[field] = b
		}
		b.entries = append(b.entries, e)
		b.values[strings.ToLower(strings.TrimSpace(e.Value))] = true
	}

	sources := make([]wikiBriefSource, 0, len(sRows.Values))
	lineSets := make([]map[string]bool, 0, len(sRows.Values))
	sourceLines := make([][]string, 0, len(sRows.Values))

	for _, r := range sRows.Values {
		itemID := str(r[0])
		linkedAt := asInt(r[1])
		title := str(r[2])
		if title == "" {
			title = "无标题"
		}
		content, transcript, userNote := str(r[3]), str(r[4]), strings.TrimSpace(str(r[5]))
		origin, reviewStatus := str(r[6]), str(r[7])
		itemUpdatedAt := asInt(r[8])
		deleted := r[9] != nil
		privacyMode := str(r[10])
		if privacyMode == "local" {
			mixedLocal = true
		}
		staleAfterPage := !deleted && itemUpdatedAt > pageUpdatedAt && itemUpdatedAt > linkedAt
		if deleted {
			needsReview = true
			reviewReasons = append(reviewReasons, fmt.Sprintf("来源《%s》已被删除，请复核相关结论", title))
		} else if staleAfterPage {
			needsReview = true
			reviewReasons = append(reviewReasons, fmt.Sprintf("来源《%s》在页面更新后发生变更，建议重新复核", title))
		}
		if reviewStatus == "needs_review" {
			needsReview = true
			reviewReasons = append(reviewReasons, fmt.Sprintf("来源《%s》标记为待复核", title))
		}

		tier := aiflow.ClassifySourceTier(origin, userNote)
		authRank := 2
		if tier == aiflow.TierPersonal || userNote != "" || len(frameCorrections[itemID]) > 0 {
			authRank = 1
		}
		bodyText := strings.TrimSpace(content + "\n" + transcript)
		ver, dt, cond := extractWikiMeta(title + "\n" + bodyText)
		excerpt := bodyText
		if rs := []rune(excerpt); len(rs) > 160 {
			excerpt = string(rs[:160]) + "…"
		}

		sources = append(sources, wikiBriefSource{
			ItemID:          itemID,
			Title:           title,
			UpdatedAt:       itemUpdatedAt,
			SourceTier:      tier.Level(),
			SourceTierLabel: tier.Label(),
			AuthorityRank:   authRank,
			Version:         ver,
			Date:            dt,
			Condition:       cond,
			PrivacyMode:     privacyMode,
			StaleAfterPage:  staleAfterPage,
			HasHumanNote:    userNote != "" || len(frameCorrections[itemID]) > 0,
			UserNote:        userNote,
			Excerpt:         excerpt,
		})

		lines := extractWikiLines(bodyText)
		set := map[string]bool{}
		for _, ln := range lines {
			set[ln] = true
			if m := reTriageField.FindStringSubmatch(ln); m != nil {
				k := strings.TrimSpace(m[1])
				v := strings.TrimRight(strings.TrimSpace(m[2]), "。；;")
				if k != "" && v != "" && !reWikiConditionK.MatchString(strings.ToLower(k)) {
					addEntry(k, wikiClaimEntry{
						ItemID: itemID, Title: title, Authority: "source", AuthorityRank: 2,
						SourceTier: tier.Level(), Value: v, Quote: ln,
						Version: ver, Date: dt, Condition: cond, UpdatedAt: itemUpdatedAt,
					})
				}
			}
		}
		lineSets = append(lineSets, set)
		sourceLines = append(sourceLines, lines)

		// 人工校正（user_note）按最高来源层级（T1 人工校正）并入同一结论字段对照。
		if userNote != "" {
			nVer, nDate, nCond := extractWikiMeta(userNote)
			if nCond == "" {
				nCond = cond
			}
			for _, ln := range extractWikiLines(userNote) {
				if m := reTriageField.FindStringSubmatch(ln); m != nil {
					k := strings.TrimSpace(m[1])
					v := strings.TrimRight(strings.TrimSpace(m[2]), "。；;")
					if k != "" && v != "" && !reWikiConditionK.MatchString(strings.ToLower(k)) {
						addEntry(k, wikiClaimEntry{
							ItemID: itemID, Title: title + "（人工校正）", Authority: "human_correction", AuthorityRank: 1,
							SourceTier: aiflow.TierPersonal.Level(), Value: v, Quote: ln,
							Version: nVer, Date: nDate, Condition: nCond, UpdatedAt: itemUpdatedAt,
						})
					}
				}
			}
		}
		for _, fc := range frameCorrections[itemID] {
			nVer, nDate, nCond := extractWikiMeta(fc.body)
			for _, ln := range extractWikiLines(fc.body) {
				if m := reTriageField.FindStringSubmatch(ln); m != nil {
					k := strings.TrimSpace(m[1])
					v := strings.TrimRight(strings.TrimSpace(m[2]), "。；;")
					if k != "" && v != "" && !reWikiConditionK.MatchString(strings.ToLower(k)) {
						addEntry(k, wikiClaimEntry{
							ItemID: itemID, Title: title + "（视频帧人工校正）", Authority: "human_correction", AuthorityRank: 1,
							SourceTier: aiflow.TierPersonal.Level(), Value: v, Quote: ln,
							Version: nVer, Date: nDate, Condition: nCond, UpdatedAt: fc.updatedAt,
						})
					}
				}
			}
		}
	}

	// 来源层级排序：人工校正/个人记录优先，其次日期/更新时间更近的来源。
	sort.SliceStable(sources, func(i, j int) bool {
		if sources[i].AuthorityRank != sources[j].AuthorityRank {
			return sources[i].AuthorityRank < sources[j].AuthorityRank
		}
		if sources[i].Date != sources[j].Date {
			return sources[i].Date > sources[j].Date
		}
		return sources[i].UpdatedAt > sources[j].UpdatedAt
	})

	// 构建字段级冲突列表：先数字/明确值冲突，再版本/时效差异；永不自动裁决。
	claims := []wikiClaimComparison{}
	for field, b := range buckets {
		if len(b.entries) < 2 || len(b.values) < 2 {
			continue
		}
		sort.SliceStable(b.entries, func(i, j int) bool {
			if b.entries[i].AuthorityRank != b.entries[j].AuthorityRank {
				return b.entries[i].AuthorityRank < b.entries[j].AuthorityRank
			}
			if b.entries[i].Date != b.entries[j].Date {
				return b.entries[i].Date > b.entries[j].Date
			}
			return b.entries[i].UpdatedAt > b.entries[j].UpdatedAt
		})
		kind := "numeric_or_value_conflict"
		guidance := "存在明确数值或参数冲突，请对照原句、适用条件与来源层级人工复核（不自动裁决）"
		if reWikiVersionK.MatchString(strings.ToLower(field)) {
			kind = "freshness_or_version_diff"
			guidance = "来源版本或日期不同，请结合时效与适用环境确认是否需要更新结论（不自动裁决）"
		} else {
			hasDigit := false
			for _, e := range b.entries {
				if reWikiDigit.MatchString(e.Value) {
					hasDigit = true
					break
				}
			}
			if !hasDigit {
				guidance = "存在同字段不同取值，请对照适用条件与原文确认（不自动裁决）"
			}
		}
		claims = append(claims, wikiClaimComparison{
			Field:        field,
			ConflictKind: kind,
			AutoDecided:  false,
			Guidance:     guidance,
			Entries:      b.entries,
		})
	}
	sort.SliceStable(claims, func(i, j int) bool {
		if claims[i].ConflictKind != claims[j].ConflictKind {
			return claims[i].ConflictKind == "numeric_or_value_conflict"
		}
		return claims[i].Field < claims[j].Field
	})

	// 标题或表述不同但无共享字段冲突时，只展示各自原句，明确不自动裁决。
	wordingOnly := []wikiWordingNote{}
	if len(claims) == 0 && len(sRows.Values) >= 2 {
		for idx, r := range sRows.Values {
			var unique []string
			for _, ln := range sourceLines[idx] {
				shared := false
				for otherIdx, otherSet := range lineSets {
					if otherIdx != idx && otherSet[ln] {
						shared = true
						break
					}
				}
				if !shared && len(unique) < 3 {
					unique = append(unique, ln)
				}
			}
			if len(unique) > 0 {
				wordingOnly = append(wordingOnly, wikiWordingNote{
					ItemID:  str(r[0]),
					Title:   str(r[2]),
					Quotes:  unique,
					Message: "仅标题或表述不同，未检测到同字段数值/时效冲突，系统不自动裁决。",
				})
			}
		}
	}

	return map[string]any{
		"page": map[string]any{
			"id":             str(p[0]),
			"title":          str(p[1]),
			"updatedAt":      pageUpdatedAt,
			"generatedAt":    pageGeneratedAt,
			"manualEdited":   manualEdited,
			"mixedLocal":     mixedLocal,
			"needsReview":    needsReview,
			"reviewReasons":  reviewReasons,
			"autoDecided":    false,
			"localOnlyCheck": true,
		},
		"sources":     sources,
		"claims":      claims,
		"wordingOnly": wordingOnly,
	}, nil
}

func (s *HTTPServer) handleWikiConflictBrief(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		PageID string `json:"pageId"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	if strings.TrimSpace(req.PageID) == "" {
		respondError(w, 400, "缺少 Wiki 页面 ID")
		return
	}
	out, err := s.opts.Lib.buildWikiConflictBrief(r.Context(), strings.TrimSpace(req.PageID))
	if err != nil {
		respondError(w, 500, "核对 Wiki 结论来源失败，请重试")
		return
	}
	if out == nil {
		respondError(w, 404, "Wiki 页面不存在")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, out)
}
