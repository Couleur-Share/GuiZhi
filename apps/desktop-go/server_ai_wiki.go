package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

// 每轮独立存储适配器。只把当前分块交给模型，不附带全库标题或个人批注。
type serverWikiRound struct {
	worker    *serverAIWorker
	plan      aiPlan
	source    aiSource
	inputHash string
	check     func(context.Context) error
}

func (w *serverAIWorker) CompileReady(ctx context.Context, progress func(string, int, int)) (aiflow.WikiCompileRoundResult, error) {
	var result aiflow.WikiCompileRoundResult
	if err := w.checkRecovery(ctx, wikiJobID); err != nil {
		return result, err
	}
	p, err := w.plan(ctx)
	if err != nil {
		return result, err
	}
	round := &serverWikiRound{worker: w, plan: p, check: w.checkJob(p, wikiJobID)}
	if err = round.check(ctx); err != nil {
		return result, err
	}
	state, err := w.l.aiState(ctx)
	if err != nil {
		return result, err
	}
	driver := aiflow.WikiDriver{Store: round, Runner: &aiflow.Runner{Client: &aiflow.Client{Transport: round}, Config: serverStaticAIConfig{settings: p.cfg}}}
	result, err = driver.CompileReady(state.backgroundContext(ctx, nil), progress)
	if err == nil && len(result.Failures) > 0 {
		err = errors.New("Wiki 分块编译未完成")
	}
	return result, err
}

func (r *serverWikiRound) call(ctx context.Context, input map[string]any) (aiflow.WikiResult, error) {
	return serverCallAs[aiflow.WikiResult](ctx, r.worker.b, chWikiCompiler, input)
}
func (r *serverWikiRound) Preview(ctx context.Context, model string, _ []string) (aiflow.WikiResult, error) {
	rows, err := r.worker.l.db.Query(ctx, `SELECT i.id FROM knowledge_items i JOIN server_ai_sources s ON i.id=s.id WHERE s.mode='cloud' AND i.created_at>? ORDER BY i.created_at,i.id`, r.plan.wikiSince)
	if err != nil {
		return aiflow.WikiResult{}, err
	}
	ids := make([]string, 0, len(rows.Values))
	for _, v := range rows.Values {
		ids = append(ids, str(v[0]))
	}
	return r.call(ctx, map[string]any{"action": "preview", "model": model, "ids": ids})
}
func (r *serverWikiRound) Start(ctx context.Context, model string, selected []aiflow.WikiCandidate) (aiflow.WikiResult, error) {
	return r.call(ctx, map[string]any{"action": "start", "model": model, "selected": selected})
}
func (r *serverWikiRound) Next(ctx context.Context, id string) (aiflow.WikiResult, error) {
	if err := r.check(ctx); err != nil {
		return aiflow.WikiResult{}, err
	}
	res, err := r.call(ctx, map[string]any{"action": "next", "id": id})
	if err != nil || res.Work == nil {
		return res, err
	}
	s, err := r.worker.l.cloudSource(ctx, res.Work.ItemID)
	if err != nil {
		return res, err
	}
	if res.Work.Title != s.Title || res.Work.Fingerprint != materialHash(jsonStr(s.Title, s.Content, s.Transcript)) {
		return res, errAIRestricted
	}
	r.source = s
	r.inputHash = materialHash(jsonStr(r.plan.wikiRoute, s.ID, res.Work.Fingerprint, res.Work.Block.Key, res.Work.Block.Hash))
	return res, nil
}
func (r *serverWikiRound) Finish(ctx context.Context, work aiflow.WikiCompileWork, pages []aiflow.WikiContribution, msg *string) (aiflow.WikiResult, error) {
	if msg != nil {
		return aiflow.WikiResult{}, errors.New("Wiki 请求或解析失败，已暂停")
	}
	if err := r.check(ctx); err != nil {
		return aiflow.WikiResult{}, err
	}
	if pages == nil {
		pages = []aiflow.WikiContribution{}
	}
	// 保留本轮开始时的策略版本，写锁内再核对实际编译的来源。
	guard := ctx.Value(aiGuardKey{}).(aiGuard)
	saved, err := r.call(guard.backgroundContext(ctx, &r.source), map[string]any{"action": "finish", "work": work, "contributions": pages})
	if err != nil || !saved.OK {
		return saved, err
	}
	_, err = r.worker.l.db.Execute(ctx, `UPDATE server_ai_attempts SET status='ok'
 WHERE `+aiUnresolved+` AND job_id=? AND input_hash=? AND status='received'`, wikiJobID, r.inputHash)
	return saved, err
}
func (r *serverWikiRound) Control(ctx context.Context, id, status string) (aiflow.WikiResult, error) {
	return r.call(ctx, map[string]any{"action": "control", "id": id, "status": status})
}
func (r *serverWikiRound) Catalog(context.Context) ([]aiflow.WikiCatalogEntry, error) {
	return nil, nil
}

func (r *serverWikiRound) Request(ctx context.Context, req aiflow.TransportRequest) (aiflow.TransportResponse, error) {
	var response aiflow.TransportResponse
	p := r.plan
	// 单价为美元/百万 token，乘用量即微美元。预留正文的 UTF-8 字节数及协议开销和输出上限。
	cost := func(input, output float64) int64 { return int64(math.Ceil(input*p.InputRate + output*p.OutputRate)) }
	maxCost := cost(float64(len(req.Body)+512), 8192)
	err := r.worker.l.runCloudTask(ctx, cloudTask{JobID: wikiJobID, InputHash: r.inputHash,
		Source: r.source, Cost: aiCost{p.Project, p.wiki.Model, maxCost},
		Check: func(c context.Context) error {
			if err := r.worker.l.verifyAIContext(c); err != nil {
				return err
			}
			return r.check(c)
		},
		Send: func(guard context.Context, _ aiSource) aiReceipt {
			var err error
			response, err = (serverBridgeTransport{b: r.worker.b}).Request(guard, req)
			if err != nil {
				return aiReceipt{}
			}
			receipt := aiReceipt{HTTPStatus: response.Status}
			if !response.OK {
				if response.Status == 0 && response.Error != nil && *response.Error == errAIRestricted.Error() {
					// 传输层在发送前拒绝，未产生上游用量，不冻结预留额度。
					receipt.Known = true
					receipt.HTTPStatus = http.StatusForbidden
					return receipt
				}
				receipt.Known = response.Status >= 400 && response.Status < 500 && response.Status != 408
				for k, v := range response.Headers {
					if strings.EqualFold(k, "retry-after") {
						receipt.RetryAfter = v
					}
				}
				return receipt
			}
			var payload map[string]any
			if json.Unmarshal([]byte(response.Body), &payload) != nil {
				return receipt
			}
			usage := aiflow.ExtractUsage(payload, p.wiki.APIProtocol)
			if usage == nil || usage.PromptTokens <= 0 || usage.CompletionTokens <= 0 {
				return receipt
			}
			if metadata, ok := payload["usageMetadata"].(map[string]any); ok {
				if total, ok := metadata["totalTokenCount"].(float64); ok {
					usage.CompletionTokens = max(usage.CompletionTokens, total-usage.PromptTokens)
				}
			}
			receipt.Known = true
			receipt.Units = int64(usage.PromptTokens + usage.CompletionTokens)
			receipt.Micros = cost(usage.PromptTokens, usage.CompletionTokens)
			return receipt
		},
		Commit: func(context.Context, aiSource) error { return nil },
	})
	if err != nil {
		return aiflow.TransportResponse{}, err
	}
	if strings.Contains(response.Body, p.wiki.APIKey) {
		return aiflow.TransportResponse{}, errors.New("响应包含凭据，已阻止写入")
	}
	return response, nil
}
func (r *serverWikiRound) RequestStream(context.Context, aiflow.TransportRequest, aiflow.StreamHandler) (aiflow.TransportResponse, error) {
	return aiflow.TransportResponse{}, errors.New("Wiki 后台编译不使用流式请求")
}
