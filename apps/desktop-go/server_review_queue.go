package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 第 78 步：从待消化到可复用的本机回顾队列。
// 复用既有收藏/待复核条目、来源变化记录（source_capture_revisions）、待复核问答（ask_sessions）和 Wiki，
// 每项说明为什么出现、上次变化与可点回的来源；无后台付费、定时外发或默认推送。

func (l *Library) initReviewQueue(ctx context.Context) error {
	_, err := l.db.Transaction(ctx, []sqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS server_review_handled(
 kind TEXT NOT NULL,
 target_id TEXT NOT NULL,
 version_stamp TEXT NOT NULL,
 handled_at INTEGER NOT NULL,
 PRIMARY KEY(kind,target_id))`},
	})
	return err
}

type reviewSourceLink struct {
	Kind         string `json:"kind"` // item | wiki | ask
	ID           string `json:"id"`
	Title        string `json:"title"`
	SourceItemID string `json:"sourceItemId,omitempty"`
}

type reviewQueueItem struct {
	ID                string           `json:"id"`
	Kind              string           `json:"kind"` // source_review | source_change | wiki_review | ask_review
	TargetID          string           `json:"targetId"`
	Title             string           `json:"title"`
	WhySurfaced       string           `json:"whySurfaced"`
	LastChangeSummary string           `json:"lastChangeSummary"`
	LastChangeAt      int64            `json:"lastChangeAt"`
	VersionStamp      string           `json:"versionStamp"`
	SourceLink        reviewSourceLink `json:"sourceLink"`
}

func (l *Library) collectReviewCandidates(ctx context.Context, flush bool) ([]reviewQueueItem, error) {
	if flush {
		if err := l.flushWikiInvalidations(ctx); err != nil {
			return nil, err
		}
	}
	items := []reviewQueueItem{}

	// 1. 现有收藏/收件箱待复核资料
	revRows, err := l.rdb().Query(ctx, `SELECT id,title,COALESCE(review_reasons,'[]'),updated_at
 FROM knowledge_items
 WHERE deleted_at IS NULL AND status='active' AND review_status='needs_review'
 ORDER BY updated_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	for _, r := range revRows.Values {
		id, title, updated := str(r[0]), str(r[1]), asInt(r[3])
		if title == "" {
			title = "无标题"
		}
		reasons := parseReviewReasons(r[2])
		reasonText := "条目存在待复核标记"
		if len(reasons) > 0 {
			reasonText = "条目待复核：" + strings.Join(reasons, "、")
		}
		items = append(items, reviewQueueItem{
			ID:                "source_review:" + id,
			Kind:              "source_review",
			TargetID:          id,
			Title:             title,
			WhySurfaced:       reasonText,
			LastChangeSummary: "最近一次采集或编辑后仍需人工确认原文完整性",
			LastChangeAt:      updated,
			VersionStamp:      fmt.Sprintf("review:%d:%s", updated, materialHash(str(r[2]))),
			SourceLink:        reviewSourceLink{Kind: "item", ID: id, Title: title, SourceItemID: id},
		})
	}

	// 2. 来源变化记录（source_capture_revisions）
	chgRows, err := l.rdb().Query(ctx, `SELECT r.item_id,i.title,i.updated_at,
 (SELECT r2.id FROM source_capture_revisions r2 WHERE r2.item_id=r.item_id ORDER BY r2.captured_at DESC, r2.id DESC LIMIT 1),
 MAX(r.captured_at), COUNT(*)
 FROM source_capture_revisions r
 JOIN knowledge_items i ON i.id=r.item_id AND i.deleted_at IS NULL AND i.status='active'
 GROUP BY r.item_id
 ORDER BY MAX(r.captured_at) DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	for _, r := range chgRows.Values {
		id, title := str(r[0]), str(r[1])
		if title == "" {
			title = "无标题"
		}
		itemUpd, latestRev, capturedAt, revCount := asInt(r[2]), str(r[3]), asInt(r[4]), asInt(r[5])
		lastAt := max(itemUpd, capturedAt)
		items = append(items, reviewQueueItem{
			ID:                "source_change:" + id,
			Kind:              "source_change",
			TargetID:          id,
			Title:             title,
			WhySurfaced:       fmt.Sprintf("来源已保留 %d 条历史变化记录，内容可能已更新", revCount),
			LastChangeSummary: fmt.Sprintf("最近变化快照 #%s（共 %d 个版本）", latestRev, revCount),
			LastChangeAt:      lastAt,
			VersionStamp:      fmt.Sprintf("rev:%s:%d:%d", latestRev, revCount, itemUpd),
			SourceLink:        reviewSourceLink{Kind: "item", ID: id, Title: title, SourceItemID: id},
		})
	}

	// 3. Wiki 待复核页面（待审建议 / 视频笔记人工校正变更 / 来源条目晚于页面更新）
	noteChanges, err := l.wikiNoteChanges(ctx)
	if err != nil {
		return nil, err
	}
	wRows, err := l.rdb().Query(ctx, `SELECT p.id,p.title,p.updated_at,
 COALESCE(sg.reason,''),COALESCE(sg.created_at,0)
 FROM wiki_pages p
 LEFT JOIN wiki_page_suggestions sg ON sg.page_id=p.id
 ORDER BY p.updated_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	for _, r := range wRows.Values {
		pageID, title, pageUpd := str(r[0]), str(r[1]), asInt(r[2])
		sugReason, sugAt := str(r[3]), asInt(r[4])
		srcRows, err := l.rdb().Query(ctx, `SELECT s.item_id,COALESCE(i.title,''),COALESCE(i.updated_at,0),i.deleted_at,s.created_at
 FROM wiki_page_sources s LEFT JOIN knowledge_items i ON i.id=s.item_id WHERE s.page_id=?`, pageID)
		if err != nil {
			return nil, err
		}
		var reasons []string
		var lastAt int64 = sugAt
		var maxSrcUpd int64
		var changedItemID, changedTitle string
		if sugReason != "" {
			reasons = append(reasons, "存在待审更新建议："+sugReason)
		}
		if ncs := noteChanges[pageID]; len(ncs) > 0 {
			reasons = append(reasons, fmt.Sprintf("关联的 %d 条视频人工校正已更新", len(ncs)))
			changedItemID = ncs[0].ItemID
		}
		for _, sr := range srcRows.Values {
			sid, stitle, supd, deleted, linkedAt := str(sr[0]), str(sr[1]), asInt(sr[2]), sr[3] != nil, asInt(sr[4])
			if deleted {
				reasons = append(reasons, fmt.Sprintf("来源《%s》已被删除", stitle))
				if changedItemID == "" {
					changedItemID, changedTitle = sid, stitle
				}
			} else if supd > pageUpd && supd > linkedAt {
				reasons = append(reasons, fmt.Sprintf("来源《%s》在 Wiki 更新后发生变更", stitle))
				if supd > maxSrcUpd {
					maxSrcUpd = supd
					changedItemID, changedTitle = sid, stitle
				}
			}
		}
		if len(reasons) == 0 {
			continue
		}
		if maxSrcUpd > lastAt {
			lastAt = maxSrcUpd
		}
		if lastAt == 0 {
			lastAt = pageUpd
		}
		lastSummary := reasons[0]
		if changedTitle != "" {
			lastSummary = fmt.Sprintf("来源《%s》内容已变化，Wiki 结论需重新核对", changedTitle)
		}
		ncRaw, _ := json.Marshal(noteChanges[pageID])
		stamp := fmt.Sprintf("wiki:%d:%d:%d:%s", pageUpd, sugAt, maxSrcUpd, materialHash(string(ncRaw)))
		items = append(items, reviewQueueItem{
			ID:                "wiki_review:" + pageID,
			Kind:              "wiki_review",
			TargetID:          pageID,
			Title:             title,
			WhySurfaced:       strings.Join(reasons, "；"),
			LastChangeSummary: lastSummary,
			LastChangeAt:      lastAt,
			VersionStamp:      stamp,
			SourceLink:        reviewSourceLink{Kind: "wiki", ID: pageID, Title: title, SourceItemID: changedItemID},
		})
	}

	// 4. 待复核问答会话（ask_sessions 中引用的条目或 Wiki 已变更/过期）
	aRows, err := l.rdb().Query(ctx, `SELECT s.id,COALESCE(m.custom_title,s.title,s.article_title,'历史问答'),s.scope,COALESCE(s.item_id,''),s.messages_json,s.updated_at
 FROM ask_sessions s LEFT JOIN ask_session_meta m ON m.id=s.id
 ORDER BY s.updated_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	for _, r := range aRows.Values {
		sessID, title, scope, artItemID, msgJSON, sessUpd := str(r[0]), str(r[1]), str(r[2]), str(r[3]), str(r[4]), asInt(r[5])
		var msgs []struct {
			Citations []askHistoryCitation `json:"citations"`
		}
		_ = json.Unmarshal([]byte(msgJSON), &msgs)
		var citedItems, citedWikis []string
		var refs []askHistoryCitation
		for _, m := range msgs {
			for _, c := range m.Citations {
				if c.ID == "" {
					continue
				}
				refs = append(refs, c)
				if c.Kind == "wiki" {
					citedWikis = append(citedWikis, c.ID)
				} else if c.Kind == "item" {
					citedItems = append(citedItems, c.ID)
				}
			}
		}
		if scope == "article" && artItemID != "" && len(citedItems) == 0 {
			citedItems = append(citedItems, artItemID)
		}
		if len(citedItems) == 0 && len(citedWikis) == 0 {
			continue
		}
		versions, err := l.askSourceVersions(ctx, uniqueStrings(citedItems), nil)
		if err != nil {
			return nil, err
		}
		if uw := uniqueStrings(citedWikis); len(uw) > 0 {
			wvers, err := l.askWikiVersions(ctx, uw)
			if err != nil {
				return nil, err
			}
			for wid, wv := range wvers {
				versions[askRefKey{"wiki", wid}] = wv
			}
		}
		staleReasons := []string{}
		var maxSourceUpd int64
		primaryItemID := artItemID
		var statusParts []string
		for _, c := range refs {
			st := versions.status(c)
			if st != "current" {
				staleReasons = append(staleReasons, fmt.Sprintf("引用来源 %s 状态为 %s", c.ID, st))
				statusParts = append(statusParts, c.Kind+":"+c.ID+":"+st+":"+versions[askRefKey{c.Kind, c.ID}].updatedAt)
				if primaryItemID == "" && c.Kind == "item" {
					primaryItemID = c.ID
				}
				if u, err := strconv.ParseInt(versions[askRefKey{c.Kind, c.ID}].updatedAt, 10, 64); err == nil && u > maxSourceUpd {
					maxSourceUpd = u
				}
			}
		}
		if len(staleReasons) == 0 && scope == "article" && artItemID != "" {
			v, ok := versions[askRefKey{"item", artItemID}]
			if !ok {
				staleReasons = append(staleReasons, "本文问答对应的原文已删除或不可用")
				statusParts = append(statusParts, "article:"+artItemID+":missing")
			} else if u, err := strconv.ParseInt(v.updatedAt, 10, 64); err == nil && u > sessUpd {
				staleReasons = append(staleReasons, "本文问答对应的原文在回答后发生编辑")
				statusParts = append(statusParts, fmt.Sprintf("article:%s:%d", artItemID, u))
				maxSourceUpd = u
			}
		}
		if len(staleReasons) == 0 {
			continue
		}
		lastAt := max(sessUpd, maxSourceUpd)
		sort.Strings(statusParts)
		items = append(items, reviewQueueItem{
			ID:                "ask_review:" + sessID,
			Kind:              "ask_review",
			TargetID:          sessID,
			Title:             title,
			WhySurfaced:       "历史问答所引用的资料已变化或失效，旧结论仅供参考，建议复核",
			LastChangeSummary: staleReasons[0],
			LastChangeAt:      lastAt,
			VersionStamp:      fmt.Sprintf("ask:%d:%s", sessUpd, materialHash(strings.Join(statusParts, "|"))),
			SourceLink:        reviewSourceLink{Kind: "ask", ID: sessID, Title: title, SourceItemID: primaryItemID},
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].LastChangeAt != items[j].LastChangeAt {
			return items[i].LastChangeAt > items[j].LastChangeAt
		}
		return items[i].ID < items[j].ID
	})
	return items, nil
}

func (l *Library) buildReviewQueue(ctx context.Context) (map[string]any, error) {
	candidates, err := l.collectReviewCandidates(ctx, true)
	if err != nil {
		return nil, err
	}
	hRows, err := l.rdb().Query(ctx, "SELECT kind,target_id,version_stamp FROM server_review_handled")
	if err != nil {
		return nil, err
	}
	handled := map[string]string{}
	for _, r := range hRows.Values {
		handled[str(r[0])+"\x00"+str(r[1])] = str(r[2])
	}
	pending := make([]reviewQueueItem, 0, len(candidates))
	for _, item := range candidates {
		if stamp, ok := handled[item.Kind+"\x00"+item.TargetID]; ok && stamp == item.VersionStamp {
			continue
		}
		pending = append(pending, item)
	}
	return map[string]any{
		"items":               pending,
		"total":               len(pending),
		"localOnly":           true,
		"backgroundPaidCalls": false,
		"scheduledEgress":     false,
		"defaultPush":         false,
	}, nil
}

func (s *HTTPServer) handleReviewQueue(w http.ResponseWriter, r *http.Request, _ principal) {
	out, err := s.opts.Lib.buildReviewQueue(r.Context())
	if err != nil {
		respondError(w, 500, "读取本机回顾队列失败，请重试")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, out)
}

func (s *HTTPServer) handleReviewHandle(w http.ResponseWriter, r *http.Request, _ principal) {
	var req struct {
		Kind         string `json:"kind"`
		TargetID     string `json:"targetId"`
		VersionStamp string `json:"versionStamp"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	if req.Kind == "" || req.TargetID == "" || req.VersionStamp == "" {
		respondError(w, 400, "缺少待处理回顾项的类型、目标 ID 或版本戳")
		return
	}
	l := s.opts.Lib
	if err := l.flushWikiInvalidations(r.Context()); err != nil {
		respondError(w, 500, "核对回顾项状态失败，请重试")
		return
	}
	l.writeMu.Lock()
	defer l.writeMu.Unlock()

	candidates, err := l.collectReviewCandidates(r.Context(), false)
	if err != nil {
		respondError(w, 500, "核对回顾项状态失败，请重试")
		return
	}
	var matched *reviewQueueItem
	for i := range candidates {
		if candidates[i].Kind == req.Kind && candidates[i].TargetID == req.TargetID {
			matched = &candidates[i]
			break
		}
	}
	if matched == nil || matched.VersionStamp != req.VersionStamp {
		respondError(w, 409, "该回顾项的来源刚刚发生变更，请刷新后重新核对")
		return
	}
	_, err = l.db.Execute(r.Context(), `INSERT OR REPLACE INTO server_review_handled(kind,target_id,version_stamp,handled_at)
 VALUES(?,?,?,?)`, req.Kind, req.TargetID, req.VersionStamp, nowMs())
	if err != nil {
		respondError(w, 500, "保存回顾处理记录失败")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, map[string]any{"ok": true})
}
