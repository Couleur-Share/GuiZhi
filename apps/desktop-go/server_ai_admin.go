package main

import (
	"context"
	"net/http"
	"regexp"
	"time"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type policyRequest struct {
	Action, Kind, ID, Mode, Search, Project string
	Revision                                *int64
	Daily, Monthly                          int64
}

var projectName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

func (s *HTTPServer) handleAIPolicy(w http.ResponseWriter, r *http.Request, _ principal) {
	var in policyRequest
	if !readJSONBody(w, r, 8192, &in) {
		return
	}
	l, ctx := s.opts.Lib, r.Context()
	w.Header().Set("Cache-Control", "no-store")
	l.writeMu.Lock()
	locked := true
	defer func() {
		if locked {
			l.writeMu.Unlock()
		}
	}()
	g, err := l.aiState(ctx)
	if err != nil {
		respondError(w, 500, "读取隐私设置失败")
		return
	}
	if in.Action == "save" || in.Action == "budget" {
		if in.Revision == nil || *in.Revision != g.revision {
			respondError(w, 409, "资料或设置已变化，请重新预览")
			return
		}
	}
	switch in.Action {
	case "status":
		respondJSON(w, 200, map[string]bool{"guarded": g.guarded})
		return
	case "save", "preview":
		if (in.Kind != "item" && in.Kind != "collection") || (in.Mode != "inherit" && in.Mode != "local" && in.Mode != "cloud") {
			respondError(w, 400, "规则无效")
			return
		}
		table := "collections"
		if in.Kind == "item" {
			table = "knowledge_items"
		}
		rows, e := l.db.Query(ctx, "SELECT id FROM "+table+" WHERE id=?", in.ID)
		if e != nil {
			respondError(w, 500, "核对来源失败")
			return
		}
		if len(rows.Values) != 1 {
			respondError(w, 404, "来源不存在")
			return
		}
		if in.Action == "preview" {
			result, e := l.previewRule(ctx, in, g.revision)
			if e != nil {
				respondError(w, 500, "无法预览受影响的授权")
				return
			}
			respondJSON(w, 200, result)
			return
		}
		err = l.saveRule(ctx, in)
		if err == nil {
			s.askVectors.Reset()
		}
	case "budget":
		if !projectName.MatchString(in.Project) || in.Daily < 0 || in.Monthly < 0 || in.Monthly > 1000000000000 || in.Daily > in.Monthly {
			respondError(w, 400, "请检查项目标识和预算，日预算不能高于月预算")
			return
		}
		_, err = l.db.Transaction(ctx, []sqlite.Statement{
			{SQL: "INSERT OR REPLACE INTO server_ai_budget VALUES(?,?,?)", Args: []any{in.Project, in.Daily, in.Monthly}},
			{SQL: "UPDATE server_ai_state SET revision=revision+1"}})
	case "list":
	default:
		respondError(w, 400, "操作无效")
		return
	}
	if err != nil {
		respondError(w, 500, "更新 AI 隐私或预算失败")
		return
	}
	out, err := l.policyOverview(ctx, in)
	if err != nil {
		respondError(w, 500, "读取 AI 隐私或预算失败")
		return
	}
	l.writeMu.Unlock()
	locked = false
	if in.Action != "list" {
		if err := l.aiWorker.sync(ctx); err != nil {
			respondError(w, 500, "规则已保存，后台任务同步失败")
			return
		}
	}
	respondJSON(w, 200, out)
}

func (l *Library) saveRule(ctx context.Context, in policyRequest) error {
	stmt := sqlite.Statement{SQL: "DELETE FROM server_ai_rules WHERE kind=? AND id=?", Args: []any{in.Kind, in.ID}}
	if in.Mode != "inherit" {
		stmt = sqlite.Statement{SQL: "INSERT OR REPLACE INTO server_ai_rules VALUES(?,?,?)", Args: []any{in.Kind, in.ID, in.Mode}}
	}
	col := "id"
	if in.Kind == "collection" {
		col = "collection_id"
	}
	_, err := l.db.Transaction(ctx, []sqlite.Statement{stmt,
		{SQL: "UPDATE server_ai_state SET guarded=EXISTS(SELECT 1 FROM server_ai_rules),revision=revision+1"},
		{SQL: "DELETE FROM knowledge_vector_parts WHERE item_id IN (SELECT id FROM server_ai_sources WHERE " + col + "=? AND mode!='cloud')", Args: []any{in.ID}},
		{SQL: "DELETE FROM server_ai_selection WHERE item_id IN (SELECT id FROM server_ai_sources WHERE " + col + "=? AND mode!='cloud')", Args: []any{in.ID}},
		{SQL: "DELETE FROM server_ai_embedding_cache WHERE item_id IN (SELECT id FROM server_ai_sources WHERE " + col + "=? AND mode!='cloud')", Args: []any{in.ID}},
		{SQL: "DELETE FROM knowledge_embeddings WHERE item_id IN (SELECT id FROM server_ai_sources WHERE " + col + "=? AND mode!='cloud')", Args: []any{in.ID}}})
	if err == nil {
		l.sem.invalidate("", true)
	}
	return err
}
func (l *Library) previewRule(ctx context.Context, in policyRequest, revision int64) (map[string]any, error) {
	col := "i.id"
	if in.Kind == "collection" {
		col = "i.collection_id"
	}
	rows, err := l.db.Query(ctx, `SELECT i.collection_id,COUNT(*),SUM(CASE WHEN a.mode='local' THEN 1 ELSE 0 END)
 FROM knowledge_items i LEFT JOIN server_ai_rules a ON
 ((?='item' AND a.kind='collection' AND a.id=i.collection_id) OR (?='collection' AND a.kind='item' AND a.id=i.id))
 WHERE i.deleted_at IS NULL AND `+col+"=? GROUP BY i.collection_id", in.Kind, in.Kind, in.ID)
	if err != nil {
		return nil, err
	}
	var count, blocked int64
	var cid any = in.ID
	for _, v := range rows.Values {
		cid = v[0]
		count += asInt(v[1])
		blocked += asInt(v[2])
	}
	tokens, err := mcpTokensFor(l.configDir).List()
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, t := range tokens {
		if t.Scope.visible(cid) {
			names = append(names, t.Name)
		}
	}
	return map[string]any{"revision": revision, "items": count, "blocked": blocked, "tokens": names}, nil
}
func (l *Library) policyOverview(ctx context.Context, in policyRequest) (map[string]any, error) {
	g, err := l.aiState(ctx)
	if err != nil {
		return nil, err
	}
	query := `SELECT 'collection',c.id,c.name,COALESCE(a.mode,'inherit'),COALESCE(a.mode,'inherit') FROM collections c LEFT JOIN server_ai_rules a ON a.kind='collection' AND a.id=c.id WHERE instr(lower(c.name),lower(?))>0 ORDER BY a.mode IS NULL,c.name LIMIT 100`
	if in.Kind == "item" {
		query = `SELECT 'item',i.id,i.title,COALESCE(a.mode,'inherit'),s.mode FROM knowledge_items i JOIN server_ai_sources s ON i.id=s.id LEFT JOIN server_ai_rules a ON a.kind='item' AND a.id=i.id WHERE i.deleted_at IS NULL AND (instr(lower(i.title),lower(?))>0 OR i.id=?) ORDER BY a.mode IS NULL,i.updated_at DESC LIMIT 100`
	}
	args := []any{in.Search}
	if in.Kind == "item" {
		args = append(args, in.Search)
	}
	rows, err := l.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	targets := []any{}
	for _, r := range rows.Values {
		targets = append(targets, map[string]any{"kind": r[0], "id": r[1], "name": r[2], "mode": r[3], "effective": r[4]})
	}
	day, month := aiWindow(time.Now())
	rows, err = l.db.Query(ctx, `SELECT b.project,b.daily,b.monthly,COALESCE(SUM(CASE WHEN a.started>=? THEN a.charged ELSE 0 END),0),COALESCE(SUM(a.charged),0)
 FROM server_ai_budget b LEFT JOIN server_ai_attempts a ON b.project=a.project AND a.started>=? GROUP BY b.project ORDER BY b.project`, day, month)
	if err != nil {
		return nil, err
	}
	budgets := []any{}
	for _, r := range rows.Values {
		budgets = append(budgets, map[string]any{"project": r[0], "daily": r[1], "monthly": r[2], "today": r[3], "month": r[4]})
	}
	rows, err = l.db.Query(ctx, `SELECT id,project,model,started,attempt,reserved,charged,units,status,COALESCE(job_id,''),reviewed FROM server_ai_attempts ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	attempts := []any{}
	for _, r := range rows.Values {
		attempts = append(attempts, map[string]any{"id": r[0], "project": r[1], "model": r[2], "started": r[3], "attempt": r[4], "reserved": r[5], "charged": r[6], "units": r[7], "status": r[8], "jobId": r[9], "reviewed": asInt(r[10]) == 1})
	}
	coverage := map[string]any{
		"budgeted":  []string{"background_semantic_index", "background_wiki_compile", "hybrid_query_embedding", "video_frame_index"},
		"usageOnly": []string{"server_ask", "video_frame_question", "image_ocr", "cloud_transcription", "media_format_and_summary", "themed_reading", "legacy_web_proxy"},
		"localOnly": []string{"fulltext_search", "transcript_search", "video_frame_extract", "local_screen_ocr", "registered_local_asr", "local_export_and_compare"},
	}
	return map[string]any{"guarded": g.guarded, "revision": g.revision, "targets": targets, "budgets": budgets, "attempts": attempts, "coverage": coverage}, nil
}
