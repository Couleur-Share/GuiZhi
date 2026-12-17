package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"guizhi-mygo-shell/aiflow"
	sqlite "guizhi-mygo-shell/internal/sqldb"
)

const aiScheduleTable = `CREATE TABLE IF NOT EXISTS server_ai_schedule(id INTEGER PRIMARY KEY CHECK(id=1),options TEXT NOT NULL,embed_since INTEGER NOT NULL,wiki_since INTEGER NOT NULL,embed_route TEXT NOT NULL,wiki_route TEXT NOT NULL)`
const semanticJobID = "renderer-semantic-index"
const wikiJobID = "renderer-wiki-compile"

func isAIJob(id string) bool { return id == semanticJobID || id == wikiJobID }

type aiOptions struct {
	Project    string  `json:"project"`
	Native     bool    `json:"native"`
	Images     bool    `json:"images"`
	Notes      bool    `json:"notes"`
	Wiki       bool    `json:"wiki"`
	InputRate  float64 `json:"inputRate"`
	OutputRate float64 `json:"outputRate"`
}

type aiPlan struct {
	aiOptions
	embedSince, wikiSince int64
	embedRoute, wikiRoute string
	cfg                   aiflow.AISettings
	embed, wiki           aiflow.AIConfig
	budget                bool
}

func routeDigest(m aiflow.AIConfig) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{m.ID, m.Provider, m.APIProtocol, m.APIURL, m.Model}, "\x00"))))
}

// 处理格式升级也必须重新确认，不能用旧许可自动重建整个向量空间。
func (p aiPlan) nativeRoute() string { return googleSpace + "/" + routeDigest(p.embed) }

func (p aiPlan) enabled(id string) bool {
	if !p.budget {
		return false
	}
	if id == semanticJobID {
		return p.Native && p.embedRoute != "" && p.embedRoute == p.nativeRoute()
	}
	return id == wikiJobID && p.Wiki && p.wikiRoute != "" && p.wikiRoute == routeDigest(p.wiki)
}

type serverAIWorker struct {
	l           *Library
	b           *Bridge
	mu          sync.Mutex
	client      *aiflow.BackgroundClient
	queries     aiflow.QueryVectors
	imageCursor string // 只由串行的语义任务推进
}

func newServerAIWorker(l *Library, b *Bridge) *serverAIWorker {
	w := &serverAIWorker{l: l, b: b}
	w.client = &aiflow.BackgroundClient{Scheduler: w, Wiki: w, Semantic: w}
	l.jobs.sendJob = func(j map[string]any) { w.client.Handle(aiflow.BackgroundJob{ID: str(j["id"]), Kind: str(j["kind"])}) }
	return w
}

func (w *serverAIWorker) plan(ctx context.Context) (aiPlan, error) {
	var p aiPlan
	rows, err := w.l.db.Query(ctx, "SELECT options,embed_since,wiki_since,embed_route,wiki_route FROM server_ai_schedule")
	if err != nil {
		return p, err
	}
	if len(rows.Values) > 0 {
		v := rows.Values[0]
		if err = json.Unmarshal([]byte(str(v[0])), &p.aiOptions); err != nil {
			return p, err
		}
		p.embedSince, p.wikiSince, p.embedRoute, p.wikiRoute = asInt(v[1]), asInt(v[2]), str(v[3]), str(v[4])
	}
	raw, err := serverCallAs[map[string]any](ctx, w.b, "settings:get")
	if err != nil {
		return p, err
	}
	p.cfg = aiflow.NormalizeAISettings(raw)
	if m, ok := p.cfg.ResolveEmbeddingConfig(); ok && p.cfg.RouteDefaults[aiflow.RouteEmbedding] == m.ID && googleEmbeddingRoute(m) {
		p.embed = m
	}
	if m, ok := (&aiflow.Runner{Config: serverStaticAIConfig{settings: p.cfg}}).ResolveConfig(aiflow.ScenarioWiki); ok {
		p.wiki = m
	}
	p.budget, err = w.hasBudget(ctx, p.Project)
	return p, err
}
func (w *serverAIWorker) hasBudget(ctx context.Context, project string) (bool, error) {
	rows, err := w.l.db.Query(ctx, "SELECT 1 FROM server_ai_budget WHERE project=? AND daily>0 AND monthly>0", project)
	if err != nil {
		return false, err
	}
	return len(rows.Values) > 0, nil
}

func (w *serverAIWorker) checkJob(p aiPlan, id string) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		job, err := w.l.jobs.dbGet(ctx, id)
		if err != nil {
			return err
		}
		if job["state"] != "running" || job["leaseOwner"] != w.l.jobs.owner || asInt(job["leaseUntil"]) <= w.l.jobs.now() {
			return errAIRestricted
		}
		current, err := w.plan(ctx)
		if err != nil {
			return err
		}
		if !current.enabled(id) || current.aiOptions != p.aiOptions || current.embedSince != p.embedSince || current.wikiSince != p.wikiSince || current.embedRoute != p.embedRoute || current.wikiRoute != p.wikiRoute {
			return errAIRestricted
		}
		return nil
	}
}
func (w *serverAIWorker) sync(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, err := w.plan(ctx)
	if err != nil {
		return err
	}
	return w.Sync(ctx, p.enabled(wikiJobID), p.enabled(semanticJobID))
}
func (w *serverAIWorker) Sync(ctx context.Context, wiki, native bool) error {
	// 失败暂停跨重启保留。只有管理员明确发起才解除，避免未知用量再次扣费。
	jobs, err := w.l.jobs.List(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, j := range jobs {
		id := str(j["id"])
		if !isAIJob(id) {
			continue
		}
		found = true
		if j["state"] == "paused" && str(j["lastError"]) != "" {
			if id == semanticJobID {
				native = false
			} else {
				wiki = false
			}
		}
	}
	if !native {
		w.queries.Reset()
	}
	if !found && !wiki && !native {
		return nil
	}
	_, err = w.l.jobs.SyncRendererJobs(ctx, wiki, native)
	return err
}
func (w *serverAIWorker) Renew(ctx context.Context, id string) (bool, error) {
	return w.l.jobs.RenewRendererJob(ctx, id)
}
func (w *serverAIWorker) Complete(ctx context.Context, id string) (bool, error) {
	return w.l.jobs.CompleteRendererJob(ctx, id)
}
func (w *serverAIWorker) Fail(ctx context.Context, id, message string) (bool, error) {
	if id == semanticJobID && message == errAIImageMissing.Error() {
		// 只在仍有未处理的新条目时推进下一批。已失败的素材排在最后，费用异常始终暂停。
		p, err := w.plan(ctx)
		if err != nil {
			return false, err
		}
		rows, err := w.l.db.Query(ctx, `SELECT 1 FROM knowledge_items i JOIN server_ai_sources s ON i.id=s.id
 WHERE s.mode='cloud' AND `+nativeEligible+` AND NOT EXISTS(SELECT 1 FROM server_ai_embedding_cache c WHERE c.item_id=i.id AND c.space=?) LIMIT 1`, p.embedSince, p.embeddingSpace(), p.embedSince, p.embeddingSpace())
		if err != nil {
			return false, err
		}
		if len(rows.Values) > 0 {
			return w.l.jobs.FailRendererJob(ctx, id, "部分图片未处理，将继续下一批", false)
		}
	}
	return w.l.jobs.FailRendererJob(ctx, id, "任务已暂停，请核对预算、授权、素材和用量记录", true)
}

func (w *serverAIWorker) save(ctx context.Context, p aiPlan, o aiOptions, revision *int64) error {
	w.l.writeMu.Lock()
	defer w.l.writeMu.Unlock()
	state, err := w.l.aiState(ctx)
	if err != nil {
		return err
	}
	if revision == nil || *revision != state.revision {
		return errAIRestricted
	}
	if o.Wiki && (p.wiki.ID == "" || o.InputRate <= 0 || o.OutputRate <= 0 || o.InputRate > 10000 || o.OutputRate > 10000) {
		return errAIRestricted
	}
	if o.Native && p.embed.ID == "" {
		return errAIRestricted
	}
	if o.Native || o.Wiki {
		ok, err := w.hasBudget(ctx, o.Project)
		if err != nil {
			return err
		}
		if !ok {
			return errAIRestricted
		}
	}
	if !o.Native {
		o.Images = false
		o.Notes = false
	}
	// 首次开启或扩大范围只处理此后新建的资料。切换模型不触发历史回填。
	now := time.Now().UnixMilli()
	if !p.Native || p.embedRoute != p.nativeRoute() || (!p.Notes && o.Notes) || (!p.Images && o.Images) {
		p.embedSince = now
	}
	if !p.Wiki || p.wikiRoute != routeDigest(p.wiki) {
		p.wikiSince = now
	}
	data, err := json.Marshal(o)
	if err != nil {
		return err
	}
	_, err = w.l.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "INSERT OR REPLACE INTO server_ai_schedule VALUES(1,?,?,?,?,?)", Args: []any{string(data), p.embedSince, p.wikiSince, p.nativeRoute(), routeDigest(p.wiki)}},
		{SQL: "UPDATE server_ai_state SET revision=revision+1"},
	})
	return err
}

func (s *HTTPServer) handleAIBackground(out http.ResponseWriter, r *http.Request, _ principal) {
	var in struct {
		Action, ID  string
		ReviewToken string
		Options     aiOptions
		Revision    *int64
		Routes      string
	}
	if !readJSONBody(out, r, 8192, &in) {
		return
	}
	out.Header().Set("Cache-Control", "no-store")
	w, ctx := s.opts.Lib.aiWorker, r.Context()
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	p, err := w.plan(ctx)
	if err != nil {
		respondError(out, 500, "读取后台任务失败")
		return
	}
	routes := p.nativeRoute() + routeDigest(p.wiki)
	switch in.Action {
	case "list":
	case "save":
		if routes != in.Routes {
			respondError(out, 409, "模型已变更，请刷新并确认")
			return
		}
		err = w.save(ctx, p, in.Options, in.Revision)
		if errors.Is(err, errAIRestricted) {
			respondError(out, 409, "请刷新并检查模型、预算及单价")
			return
		}
		if err == nil {
			p, err = w.plan(ctx)
		}
		if err == nil {
			err = w.Sync(ctx, p.enabled(wikiJobID), p.enabled(semanticJobID))
		}
	case "run":
		if !p.enabled(in.ID) {
			respondError(out, 403, "请先确认模型并启用任务和预算")
			return
		}
		// 只提前已排期或失败暂停的任务，不清除在途租约。
		var ok bool
		ok, err = w.scheduleNow(ctx, p, in.ID, in.ReviewToken)
		if errors.Is(err, errAIReview) {
			respondError(out, 409, errAIReview.Error())
			return
		}
		if err == nil && !ok {
			respondError(out, 409, "任务已在运行或尚未排期")
			return
		}
		if err == nil {
			w.l.jobs.tick()
		}
	default:
		respondError(out, 400, "操作无效")
		return
	}
	if err != nil {
		respondError(out, 500, "后台任务同步失败，请刷新核对")
		return
	}
	jobs, err := w.l.jobs.List(ctx)
	if err != nil {
		respondError(out, 500, "读取任务状态失败")
		return
	}
	status := map[string]any{}
	for _, j := range jobs {
		id := str(j["id"])
		if isAIJob(id) {
			info := map[string]any{"state": j["state"], "failed": j["state"] == "paused" && str(j["lastError"]) != "", "lastSuccessAt": j["lastSuccessAt"], "nextRunAt": j["nextRunAt"]}
			if j["state"] != "running" {
				entries, err := w.unresolved(ctx, id)
				if err != nil {
					respondError(out, 500, "读取待核对请求失败")
					return
				}
				if len(entries) > 0 {
					token, err := reviewToken(p, id, entries)
					if err != nil {
						respondError(out, 500, "生成核对信息失败")
						return
					}
					info["review"], info["reviewToken"] = entries, token
				}
			}
			status[id] = info
		}
	}
	missing, err := w.l.db.Query(ctx, "SELECT i.title,c.ordinal,c.asset FROM server_ai_embedding_cache c JOIN knowledge_items i ON i.id=c.item_id WHERE c.error!='' AND c.space=? AND "+nativeEligible+" ORDER BY i.id,c.ordinal", p.embeddingSpace(), p.embedSince, p.embeddingSpace(), p.embedSince)
	if err != nil {
		respondError(out, 500, "读取图片状态失败")
		return
	}
	failures := []string{}
	for _, v := range missing.Values {
		failures = append(failures, fmt.Sprintf("%s · #%d · %s", str(v[0]), asInt(v[1])+1, str(v[2])))
	}
	var host string
	if u, e := url.Parse(p.wiki.APIURL); e == nil {
		host = u.Host
	}
	respondJSON(out, 200, map[string]any{"wikiHost": host, "missing": failures, "options": p.aiOptions, "routes": routes, "embedding": p.embed.Model, "wiki": p.wiki.Model, "jobs": status, "nativeReady": p.enabled(semanticJobID), "wikiReady": p.enabled(wikiJobID)})
}
