package main

import (
	"context"
	"encoding/json"
	"errors"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 请求可能已计费，但没有确认保存结果。即使跨过预算窗口也不自动重发。
const aiUnresolved = `reviewed=0 AND (status IN ('pending','unknown','received','write_failed','overrun')
 OR (status='cancelled' AND charged>0))`

var errAIReview = errors.New("存在可能已计费的未完成请求，请刷新并核对后再执行")

type aiReviewEntry struct {
	ID      int64  `json:"id"`
	Project string `json:"project"`
	Model   string `json:"model"`
	Started int64  `json:"started"`
	Charged int64  `json:"charged"`
	Status  string `json:"status"`
}

// 旧版没有任务标识，按当时的向量模型区分，其余归入 Wiki。新手动查询的 job_id 为空串。
func (w *serverAIWorker) unresolved(ctx context.Context, job string) ([]aiReviewEntry, error) {
	rows, err := w.l.db.Query(ctx, `SELECT id,project,model,started,charged,status FROM server_ai_attempts WHERE `+aiUnresolved+`
 AND COALESCE(job_id,CASE WHEN model=? THEN ? ELSE ? END)=? ORDER BY id`, googleEmbedding, semanticJobID, wikiJobID, job)
	if err != nil {
		return nil, err
	}
	var entries []aiReviewEntry
	for _, v := range rows.Values {
		entries = append(entries, aiReviewEntry{asInt(v[0]), str(v[1]), str(v[2]), asInt(v[3]), asInt(v[4]), str(v[5])})
	}
	return entries, nil
}

func (w *serverAIWorker) checkRecovery(ctx context.Context, job string) error {
	entries, err := w.unresolved(ctx, job)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errAIReview
	}
	return nil
}

// 确认只对用户看到的账本记录、任务和当前模型排期有效。
func reviewToken(p aiPlan, job string, entries []aiReviewEntry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	raw, err := json.Marshal([]any{job, p.aiOptions, p.embedRoute, p.wikiRoute, p.embedSince, p.wikiSince, entries})
	if err != nil {
		return "", err
	}
	return materialHash(string(raw)), nil
}

func (w *serverAIWorker) scheduleNow(ctx context.Context, p aiPlan, job, token string) (bool, error) {
	// 不在有请求执行时核销旧记录，也不等待正在调用的模型。
	if token != "" {
		select {
		case w.l.cloudSlot <- struct{}{}:
			defer func() { <-w.l.cloudSlot }()
		default:
			return false, errAIReview
		}
	}
	w.l.writeMu.Lock()
	defer w.l.writeMu.Unlock()
	entries, err := w.unresolved(ctx, job)
	if err != nil {
		return false, err
	}
	want, err := reviewToken(p, job, entries)
	if err != nil {
		return false, err
	}
	if token != want {
		return false, errAIReview
	}
	stmts := []sqlite.Statement{{
		SQL:  "UPDATE background_jobs SET state='scheduled',next_run_at=?,last_error=NULL WHERE id=? AND state!='running'",
		Args: []any{w.l.jobs.now(), job},
	}}
	if len(entries) > 0 {
		ids := make([]int64, len(entries))
		for i, entry := range entries {
			ids[i] = entry.ID
		}
		raw, err := json.Marshal(ids)
		if err != nil {
			return false, err
		}
		// 只有成功排期才登记确认。保留所有历史金额和用量，未收到回执的按未知处理。
		stmts = append(stmts, sqlite.Statement{
			SQL: `UPDATE server_ai_attempts SET reviewed=1,status=CASE WHEN status='pending' THEN 'unknown' ELSE status END
 WHERE changes()=1 AND id IN (SELECT value FROM json_each(?))`,
			Args: []any{string(raw)},
		})
	}
	results, err := w.l.db.Transaction(ctx, stmts)
	return err == nil && results[0].Changes == 1, err
}
