package main

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

const aiBudgetTable = `CREATE TABLE IF NOT EXISTS server_ai_budget(project TEXT PRIMARY KEY, daily INTEGER NOT NULL, monthly INTEGER NOT NULL)`
const aiAttemptsTable = `CREATE TABLE IF NOT EXISTS server_ai_attempts(
 id INTEGER PRIMARY KEY,project TEXT NOT NULL,model TEXT NOT NULL,started INTEGER NOT NULL,attempt INTEGER NOT NULL,
 reserved INTEGER NOT NULL,charged INTEGER NOT NULL,units INTEGER NOT NULL DEFAULT 0,status TEXT NOT NULL)`

var errAIBudget = errors.New("未配置预算或剩余额度不足，已暂停")

// 金额统一用百万分之一美元，窗口按 UTC。客户端用量面板不参与结算。
func aiWindow(t time.Time) (int64, int64) {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix(), time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).Unix()
}

type aiCost struct {
	Project, Model string
	MaxMicros      int64
}

func (l *Library) reserveAI(ctx context.Context, task cloudTask, attempt int, t time.Time) (int64, error) {
	c := task.Cost
	if c.MaxMicros <= 0 {
		return 0, errAIBudget
	}
	day, month := aiWindow(t)
	// 一条写语句在同一 SQLite 事务内检查两个窗口并预留，避免并发超支。
	rows, err := l.db.Query(ctx, `INSERT INTO server_ai_attempts(project,model,started,attempt,reserved,charged,status,job_id,input_hash)
 SELECT project,?,?,?,?,?,'pending',?,? FROM server_ai_budget b WHERE project=?
 AND daily-? >= (SELECT COALESCE(SUM(charged),0) FROM server_ai_attempts WHERE project=b.project AND started>=?)
 AND monthly-? >= (SELECT COALESCE(SUM(charged),0) FROM server_ai_attempts WHERE project=b.project AND started>=?) RETURNING id`,
		c.Model, t.Unix(), attempt, c.MaxMicros, c.MaxMicros, task.JobID, task.InputHash, c.Project, c.MaxMicros, day, c.MaxMicros, month)
	if err != nil {
		return 0, err
	}
	if len(rows.Values) == 0 {
		return 0, errAIBudget
	}
	return asInt(rows.Values[0][0]), nil
}

type aiReceipt struct {
	HTTPStatus    int
	RetryAfter    string
	Known         bool
	Micros, Units int64
}
type cloudTask struct {
	JobID       string
	InputHash   string
	Source      aiSource
	ManualQuery bool
	Check       func(context.Context) error
	Cost        aiCost
	// 仅接收服务端构造的输入和适配器，HTTP 客户端不能指定金额、请求体或写入操作。
	Send   func(context.Context, aiSource) aiReceipt
	Commit func(context.Context, aiSource) error
}

func retryWait(header string, attempt int, now time.Time) time.Duration {
	if secs, err := strconv.ParseUint(header, 10, 32); err == nil {
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(header); err == nil {
		return max(0, when.Sub(now))
	}
	return (time.Second << (attempt - 1)) + time.Duration(rand.IntN(500))*time.Millisecond
}
func (l *Library) finishAI(ctx context.Context, id int64, status string, charged, units int64) error {
	_, err := l.db.Execute(context.WithoutCancel(ctx), "UPDATE server_ai_attempts SET status=?,charged=?,units=? WHERE id=? AND status='pending'", status, charged, units, id)
	return err
}

// 长 Retry-After 期间也要响应撤销，避免失效任务一直占用唯一的并发名额。
func (l *Library) waitForAIRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return l.verifyAIContext(ctx)
		case <-tick.C:
			if err := l.verifyAIContext(ctx); err != nil {
				return err
			}
		}
	}
}

// 调度器只提交一次。每次尝试分别预留，只有明确未成功且用量已知的限流才重试。
// Commit 在 writeMu 内执行，只能直接写库，不可再次获取 writeMu。
func (l *Library) runCloudTask(ctx context.Context, task cloudTask) error {
	select {
	case l.cloudSlot <- struct{}{}:
		defer func() { <-l.cloudSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	var source aiSource
	check := func() error {
		if task.Check != nil {
			if err := task.Check(ctx); err != nil {
				return err
			}
		}
		if task.ManualQuery {
			return l.verifyAIContext(ctx)
		}
		fresh, err := l.cloudSource(ctx, task.Source.ID)
		if err != nil {
			return err
		}
		source = fresh
		if fresh.Version != task.Source.Version || fresh.Digest != task.Source.Digest {
			return errAIRestricted
		}
		return nil
	}
	guarded := ctx
	if !task.ManualQuery {
		state, err := l.aiState(ctx)
		if err != nil {
			return err
		}
		guarded = state.backgroundContext(ctx, &task.Source)
	}
	for attempt := 1; ; attempt++ {
		if err := check(); err != nil {
			return err
		}
		id, err := l.reserveAI(ctx, task, attempt, time.Now())
		if errors.Is(err, errAIBudget) {
			_, saveErr := l.db.Execute(ctx, "INSERT INTO server_ai_attempts(project,model,started,attempt,reserved,charged,status,job_id) VALUES(?,?,?,0,0,0,'budget',?)", task.Cost.Project, task.Cost.Model, time.Now().Unix(), task.JobID)
			return errors.Join(err, saveErr)
		}
		if err != nil {
			return err
		}
		if err = l.verifyAIContext(guarded); err != nil {
			return errors.Join(err, l.finishAI(ctx, id, "cancelled", 0, 0))
		}
		r := task.Send(guarded, source)
		if !r.Known || r.Micros < 0 || r.Units < 0 {
			return errors.Join(errors.New("用量未知，保留预留额待核对"), l.finishAI(ctx, id, "unknown", task.Cost.MaxMicros, 0))
		}
		status := "rejected"
		switch {
		case r.Micros > task.Cost.MaxMicros:
			status = "overrun"
		case r.HTTPStatus >= 200 && r.HTTPStatus < 300:
			status = "ok"
		case r.HTTPStatus == 429:
			status = "limited"
		case r.HTTPStatus == 401 || r.HTTPStatus == 403:
			status = "permission"
		case r.HTTPStatus == 402:
			status = "balance"
		case r.HTTPStatus >= 500:
			status = "upstream"
		}
		if status == "ok" {
			l.writeMu.Lock()
			defer l.writeMu.Unlock()
			if err = check(); err == nil {
				err = l.verifyAIContext(guarded)
			}
			if err != nil {
				status = "cancelled"
			} else if err = task.Commit(ctx, source); err != nil {
				status = "write_failed"
			} else if task.JobID == wikiJobID {
				// Wiki 在解析并保存分块后才完成。此时只收到了模型响应。
				status = "received"
			}
			return errors.Join(err, l.finishAI(ctx, id, status, r.Micros, r.Units))
		}
		if err = l.finishAI(ctx, id, status, r.Micros, r.Units); err != nil {
			return err
		}
		if status != "limited" || attempt == 3 {
			return errors.New("模型任务失败：" + status)
		}
		if err := l.waitForAIRetry(guarded, retryWait(r.RetryAfter, attempt, time.Now())); err != nil {
			return err
		}
	}
}
