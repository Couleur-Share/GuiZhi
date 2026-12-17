package main

import (
	"context"
	"encoding/json"
	"net/http"

	"guizhi-mygo-shell/aiflow"
)

// 会话可由 Web 编辑，不能把保存过的文本直接当作可信历史。只登记服务端
// 实际生成的问答摘要和引用标识，不另存问答原文、摘录或画面。
const guardedAskTable = `CREATE TABLE IF NOT EXISTS server_ask_turns(
 session_id TEXT NOT NULL REFERENCES ask_sessions(id) ON DELETE CASCADE,
 message_id TEXT NOT NULL, revision INTEGER NOT NULL, digest TEXT NOT NULL, refs TEXT NOT NULL,
 PRIMARY KEY(session_id,message_id))`

type webAskTurn struct {
	SessionID  string   `json:"sessionId"`
	MessageID  string   `json:"messageId"`
	HistoryIDs []string `json:"historyIds"`
	Selection  *string  `json:"selection"`
}

func (req serverAskRequest) turnDigest(question, answer string) string {
	return materialHash(jsonStr(req.Mode, req.ItemID, question, answer))
}

func (l *Library) webAskHistory(ctx context.Context, req serverAskRequest, revision int64) ([]serverAskHistoryTurn, error) {
	turn := req.WebTurn
	if turn.SessionID == "" || turn.MessageID == "" || len(turn.HistoryIDs) > aiflow.QAHistoryTurnLimit {
		return nil, errAIRestricted
	}
	// 由同一条查询读取消息与校验记录，避免会话切换或并发保存造成错配。
	ids, err := json.Marshal(append(turn.HistoryIDs, turn.MessageID))
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Query(ctx, `SELECT m.value,t.digest,t.refs FROM ask_sessions s JOIN json_each(s.messages_json) m
 LEFT JOIN server_ask_turns t ON t.session_id=s.id AND t.message_id=json_extract(m.value,'$.id') AND t.revision=?
 WHERE s.id=? AND s.scope=? AND COALESCE(s.item_id,'')=?
 AND json_extract(m.value,'$.id') IN (SELECT value FROM json_each(?)) ORDER BY m.key`,
		revision, turn.SessionID, req.Mode, req.ItemID, string(ids))
	if err != nil {
		return nil, err
	}
	var history []serverAskHistoryTurn
	for i, row := range rows.Values {
		var m struct{ ID, Question, Answer, Status string }
		if err := json.Unmarshal([]byte(str(row[0])), &m); err != nil {
			return nil, err
		}
		if m.ID == turn.MessageID {
			if i != len(rows.Values)-1 || m.Status != "running" || m.Question != req.Question || i != len(turn.HistoryIDs) {
				return nil, errAIRestricted
			}
			return history, nil
		}
		if i >= len(turn.HistoryIDs) || m.ID != turn.HistoryIDs[i] || m.Status != "done" {
			return nil, errAIRestricted
		}
		// 无法验证的轮次留在原位，让现有引用校验跳过并提示，不向前补位。
		var h serverAskHistoryTurn
		if str(row[1]) != req.turnDigest(m.Question, m.Answer) {
			h.Citations = []askHistoryCitation{{Cleared: true}}
		} else {
			if err := json.Unmarshal([]byte(str(row[2])), &h.Citations); err != nil {
				return nil, err
			}
			h.Question, h.Answer = m.Question, m.Answer
		}
		history = append(history, h)
	}
	return nil, errAIRestricted
}

func (s *HTTPServer) finishAsk(w http.ResponseWriter, ctx context.Context, req serverAskRequest, result serverAskResponse) {
	if turn := req.WebTurn; turn != nil {
		// 检索摘要和未引用的资料也可能影响回答，全库版本变化后不复用旧轮。
		g := ctx.Value(aiGuardKey{}).(aiGuard)
		var refs []askHistoryCitation
		for _, c := range result.Citations {
			if c.SourceVersion == nil || *c.SourceVersion == "" || c.ScreenScoped || c.Kind != "item" && c.Kind != "article" {
				refs = nil
				break
			}
			refs = append(refs, askHistoryCitation{Kind: c.Kind, ID: c.ID, SourceVersion: *c.SourceVersion})
		}
		if len(refs) > 0 && !req.IncludeScreen && !req.IncludeFrameNotes {
			raw, err := json.Marshal(refs)
			if err == nil {
				_, err = s.opts.Lib.db.Execute(ctx, `INSERT OR REPLACE INTO server_ask_turns(session_id,message_id,revision,digest,refs)
 VALUES(?,?,?,?,?)`, turn.SessionID, turn.MessageID, g.revision, req.turnDigest(req.Question, result.Answer), string(raw))
			}
			if err != nil {
				result.Warnings = append(result.Warnings, "本轮回答已生成，但无法保存追问校验记录。")
			}
		}
	}
	respondJSON(w, http.StatusOK, result)
}
