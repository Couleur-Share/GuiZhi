package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

const askHistoryWarning = "本次追问已跳过未获本轮授权、引用过期或不可用的历史问答，原记录仍保留。"

// 可直接回传 /api/ask 的 citations。老客户端只有问答文字时无法推断引用。
type askHistoryCitation struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Cleared       bool   `json:"cleared"`
	Screen        bool   `json:"screen"`
	ScreenScoped  bool   `json:"screenScoped"`
	NoteScoped    bool   `json:"noteScoped"`
	StartMS       *int64 `json:"startMs"`
	NoteID        int64  `json:"noteId"`
	NoteVersion   string `json:"noteVersion"`
	SourceVersion string `json:"sourceVersion"`
	Snippet       string `json:"snippet"`
}

func (c askHistoryCitation) matchesNote(note askNoteState) bool {
	if note.ItemID == "" || c.ID != note.ItemID || note.Local {
		return false
	}
	if c.NoteVersion != "" {
		return c.NoteVersion == note.Version
	}
	// 旧记录只有摘录。无法辨认或已截断的补充不作为追问依据。
	before, latest := strings.CutPrefix(c.Snippet, "最新人工补充：")
	if latest {
		var ok bool
		before, _, ok = strings.Cut(before, "\n问题：")
		if !ok {
			return false
		}
	} else {
		question, _, ok := strings.Cut(c.Snippet, "\n原 AI 回答：")
		if !ok || !strings.HasPrefix(question, "问题：") {
			return false
		}
		_, before, _ = strings.Cut(question, "\n人工补充：")
	}
	return !strings.HasSuffix(before, "…（已截断）") && before == note.Correction
}

// 本文问答使用完整阅读来源和原文补充的指纹。问题改变导致的选段、截断和时间点变化不影响版本。
func articleHistoryVersion(c *aiflow.ArticleContext) string {
	parts := []any{c.Target.ItemID, c.Target.View, c.Title, c.Fingerprint}
	for _, source := range c.Sources {
		if source.Position == nil && source.Kind == "article" && source.Fingerprint != nil {
			parts = append(parts, *source.Fingerprint)
		}
	}
	return "article:" + materialHash(jsonStr(parts...))
}

// 与 Web 的 qaBodyVersion 保持一致。收藏、置顶等元数据变更不影响正文引用。
func askBodyVersion(title, content, transcript, userNote string) string {
	if title == "" {
		title = "无标题"
	}
	return "body:" + materialHash(jsonStr(title, content, transcript, userNote))
}

// 同一条音视频的时间片共用转写全文指纹，独立于收藏状态、正文和批注。
func askTranscriptVersion(transcript string) string {
	return "transcript:" + materialHash(transcript)
}

// 同一轮可能引用多条资料，只要一条已失效，就不再把该轮问题和回答交给检索或模型。
func (l *Library) askHistoryExclusions(ctx context.Context, turns []serverAskHistoryTurn, includeFrameNotes bool) ([]bool, error) {
	skip := make([]bool, len(turns))
	var refs []askNoteRef
	var wikiIDs, itemIDs []string
	for i, turn := range turns {
		// 只有摘要或间接使用笔记的记录没有笔记版本，重新勾选也不能复用。
		if turn.usesNotes() && (!includeFrameNotes || !turn.citesNotes()) {
			skip[i] = true
			continue
		}
		for _, c := range turn.Citations {
			switch {
			case c.Cleared || c.Screen || c.ScreenScoped:
				skip[i] = true
			case c.NoteID != 0:
				refs = append(refs, askNoteRef{ItemID: c.ID, NoteID: c.NoteID})
			case c.Kind == "wiki":
				wikiIDs = append(wikiIDs, c.ID)
			case c.Kind == "item":
				itemIDs = append(itemIDs, c.ID)
			}
		}
	}
	var notes map[int64]askNoteState
	if len(refs) > 0 {
		var err error
		notes, err = l.askNoteStates(ctx, refs)
		if err != nil {
			return nil, err
		}
	}
	versions, err := l.askSourceVersions(ctx, itemIDs, wikiIDs)
	if err != nil {
		return nil, err
	}
	for i, turn := range turns {
		if skip[i] {
			continue
		}
		for _, c := range turn.Citations {
			if c.NoteID != 0 && !c.matchesNote(notes[c.NoteID]) {
				skip[i] = true
			}
			if c.Kind == "wiki" || c.Kind == "item" && c.NoteID == 0 {
				// Wiki 只有页面版本，无法核对原回答间接使用的每篇笔记。授权后重新检索。
				if versions.status(c) != "current" || versions[askRefKey{c.Kind, c.ID}].fromNotes {
					skip[i] = true
				}
			}
		}
	}
	return skip, nil
}

type askRefKey struct{ kind, id string }
type askVersion struct {
	version, updatedAt, transcript string
	fromNotes                      bool
}
type askVersions map[askRefKey]askVersion

func (versions askVersions) status(c askHistoryCitation) string {
	now, ok := versions[askRefKey{c.Kind, c.ID}]
	switch {
	case !ok:
		return "unavailable"
	case c.SourceVersion == "" || c.StartMS != nil && !strings.HasPrefix(c.SourceVersion, "transcript:"):
		return "unknown"
	case c.SourceVersion == now.version || c.SourceVersion == now.updatedAt || c.SourceVersion == now.transcript:
		return "current"
	default:
		return "changed"
	}
}

// 只写入本批缺失的指纹。读取和计算之间若有编辑、删除或授权变化，
// 放弃本批回填，避免旧快照覆盖刚失效的记录。
func (l *Library) cacheAskFingerprints(ctx context.Context, revision int64, missing [][3]string) error {
	raw, err := json.Marshal(missing)
	if err != nil {
		return err
	}
	_, err = l.db.Execute(ctx, `INSERT INTO server_ask_fingerprints(item_id,body_version,transcript_version)
 SELECT json_extract(value,'$[0]'),json_extract(value,'$[1]'),json_extract(value,'$[2]') FROM json_each(?)
 WHERE (SELECT revision FROM server_ai_state WHERE id=1)=?
 ON CONFLICT(item_id) DO NOTHING`, string(raw), revision)
	return err
}

// 历史会话提醒和追问发送共用版本及权限判断。
func (l *Library) askSourceVersions(ctx context.Context, itemIDs, wikiIDs []string) (askVersions, error) {
	// 旧版 Web 只记录了更新时间。新引用按实际内容核对，不依赖时间戳精度。
	versions := askVersions{}
	if len(itemIDs) > 0 {
		ids, err := json.Marshal(itemIDs)
		if err != nil {
			return nil, err
		}
		// 实时核对本批权限和更新时间，只为缺失指纹的条目读取正文。
		rows, err := l.rdb().Query(ctx, `SELECT i.id,i.updated_at,f.body_version,f.transcript_version,
 src.title,src.content,src.transcript,src.user_note,(SELECT revision FROM server_ai_state WHERE id=1)
 FROM knowledge_items i JOIN server_ai_sources s ON s.id=i.id
 LEFT JOIN server_ask_fingerprints f ON f.item_id=i.id
 LEFT JOIN knowledge_items src ON src.id=CASE WHEN f.item_id IS NULL THEN i.id END
 WHERE i.id IN (SELECT value FROM json_each(?)) AND s.mode!='local' AND i.deleted_at IS NULL`, string(ids))
		if err != nil {
			return nil, err
		}
		var missing [][3]string
		for _, row := range rows.Values {
			id := str(row[0])
			current := askVersion{
				version:    str(row[2]),
				transcript: str(row[3]),
				updatedAt:  strconv.FormatInt(asInt(row[1]), 10),
			}
			if row[2] == nil {
				current.version = askBodyVersion(str(row[4]), str(row[5]), str(row[6]), str(row[7]))
				if transcript := str(row[6]); transcript != "" {
					current.transcript = askTranscriptVersion(transcript)
				}
				missing = append(missing, [3]string{id, current.version, current.transcript})
			}
			versions[askRefKey{"item", id}] = current
		}
		if len(missing) > 0 {
			if err := l.cacheAskFingerprints(ctx, asInt(rows.Values[0][8]), missing); err != nil {
				return nil, err
			}
		}
	}
	if len(wikiIDs) > 0 {
		if err := l.flushWikiInvalidations(ctx); err != nil {
			return nil, err
		}
		pages, err := l.askWikiVersions(ctx, wikiIDs)
		if err != nil {
			return nil, err
		}
		for id, page := range pages {
			versions[askRefKey{"wiki", id}] = page
		}
	}
	return versions, nil
}

// 一批只核对来源标识和版本，不接收会话正文，也不回传资料内容。
func (s *HTTPServer) handleAskSourceStatus(w http.ResponseWriter, r *http.Request, _ principal) {
	var refs []askHistoryCitation
	if !readJSONBody(w, r, maxAskBodyBytes, &refs) {
		return
	}
	if len(refs) == 0 || len(refs) > 100 {
		respondError(w, 400, "每次可核对 1 至 100 个来源")
		return
	}
	var items, pages []string
	for _, c := range refs {
		switch c.Kind {
		case "item":
			items = append(items, c.ID)
		case "wiki":
			pages = append(pages, c.ID)
		default:
			respondError(w, 400, "不支持该引用类型")
			return
		}
	}
	versions, err := s.opts.Lib.askSourceVersions(r.Context(), items, pages)
	if err != nil {
		respondError(w, 500, "无法核对历史回答引用，请重试")
		return
	}
	status := make([]string, len(refs))
	for i, ref := range refs {
		status[i] = versions.status(ref)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, status)
}

// Web 只提交引用信息，不回传历史问题、回答或当前笔记内容。
func (s *HTTPServer) handleAskHistory(w http.ResponseWriter, r *http.Request, _ principal) {
	var turns []serverAskHistoryTurn
	if !readJSONBody(w, r, maxAskBodyBytes, &turns) {
		return
	}
	if len(turns) > aiflow.QAHistoryTurnLimit {
		respondError(w, 400, "超出追问历史范围")
		return
	}
	skip, err := s.opts.Lib.askHistoryExclusions(r.Context(), turns, r.URL.Query().Get("includeFrameNotes") == "true")
	if err != nil {
		respondError(w, 500, "无法核对追问引用，请重试")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	respondJSON(w, 200, skip)
}
