package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type indexPreview struct {
	Items    int    `json:"items"`
	Texts    int    `json:"texts"`
	Images   int    `json:"images"`
	Stamp    string `json:"stamp"`
	ids      []string
	assets   []string
	revision int64
}

// 预览和确认使用同一个范围。历史回填一次只授权一个合集中的一小批，不能用空 ID 代表全库。
func (w *serverAIWorker) indexPreview(ctx context.Context, p aiPlan, collection string) (indexPreview, error) {
	var out indexPreview
	state, err := w.l.aiState(ctx)
	if err != nil {
		return out, err
	}
	out.revision = state.revision
	hash := sha256.New()
	fmt.Fprintf(hash, "%q/%d/%d/%s/%s/%s", collection, state.revision, p.embedSince, p.embeddingSpace(), p.embedRoute, p.Project)
	rows, err := w.l.db.Query(ctx, `SELECT i.id FROM knowledge_items i JOIN server_ai_sources s ON s.id=i.id
 WHERE i.collection_id=? AND s.mode='cloud' AND NOT `+nativeEligible+` ORDER BY i.created_at,i.id LIMIT 50`, collection, p.embedSince, p.embeddingSpace(), p.embedSince)
	if err != nil {
		return out, err
	}
	for _, v := range rows.Values {
		src, err := w.l.cloudSource(ctx, str(v[0]))
		if err != nil {
			return out, err
		}
		fmt.Fprintf(hash, "/%q/%x", src.ID, src.Digest)
		out.ids = append(out.ids, src.ID)
		out.Texts += len(documentParts(src, p.Notes))
		assets := map[string]string{}
		if p.Images {
			for _, ref := range extractLocalAssetRefs(src.Content, "image") {
				part := embeddingPart{kind: "image", asset: ref}
				if err := w.l.readEmbeddingImage(ctx, &part); err != nil {
					assets[ref] = "unavailable"
				} else {
					assets[ref] = part.digest(p.embeddingSpace())
				}
				out.Images++
			}
		}
		raw, err := json.Marshal(assets)
		if err != nil {
			return out, err
		}
		hash.Write(raw)
		out.assets = append(out.assets, string(raw))
	}
	out.Items = len(out.ids)
	out.Stamp = fmt.Sprintf("%x", hash.Sum(nil))
	return out, nil
}

func (w *serverAIWorker) queueSelection(ctx context.Context, p aiPlan, collection, stamp string) (indexPreview, error) {
	batch, err := w.indexPreview(ctx, p, collection)
	if err != nil || stamp == "" {
		return batch, err
	}
	w.l.writeMu.Lock()
	defer w.l.writeMu.Unlock()
	state, err := w.l.aiState(ctx)
	if err != nil {
		return batch, err
	}
	if state.revision != batch.revision || !p.enabled(semanticJobID) || stamp != batch.Stamp || batch.Items == 0 {
		return batch, errAIRestricted
	}
	var statements []sqlite.Statement
	for i, id := range batch.ids {
		statements = append(statements, sqlite.Statement{SQL: "INSERT OR REPLACE INTO server_ai_selection VALUES(?,?,?,?)", Args: []any{id, p.embeddingSpace(), p.embedSince, batch.assets[i]}})
	}
	_, err = w.l.db.Transaction(ctx, statements)
	return batch, err
}

func (w *serverAIWorker) candidateCounts(ctx context.Context, p aiPlan) (int64, int64, error) {
	if !p.Native {
		return 0, 0, nil
	}
	rows, err := w.l.db.Query(ctx, `SELECT COUNT(*),COUNT(c.item_id) FROM knowledge_items i JOIN server_ai_sources s ON s.id=i.id
 LEFT JOIN server_ai_embedding_cache c ON c.item_id=i.id AND c.space=? AND c.kind='complete'
 WHERE s.mode='cloud' AND `+nativeEligible, p.embeddingSpace(), p.embedSince, p.embeddingSpace(), p.embedSince)
	if err != nil {
		return 0, 0, err
	}
	return asInt(rows.Values[0][0]), asInt(rows.Values[0][1]), nil
}

func (s *HTTPServer) handleAIIndex(out http.ResponseWriter, r *http.Request, _ principal) {
	var in struct{ Action, Collection, Stamp string }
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
		respondError(out, 500, "读取索引设置失败")
		return
	}
	switch in.Action {
	case "preview", "queue":
		if in.Collection == "" || (in.Action == "queue") != (in.Stamp != "") {
			respondError(out, 400, "请先预览指定合集")
			return
		}
		batch, err := w.queueSelection(ctx, p, in.Collection, in.Stamp)
		if errors.Is(err, errAIRestricted) {
			respondError(out, 409, "资料、授权或模型已变化，请重新预览")
			return
		}
		if err != nil {
			respondError(out, 500, "处理索引范围失败")
			return
		}
		respondJSON(out, 200, batch)
	case "list":
		rows, err := w.l.db.Query(ctx, `SELECT DISTINCT c.id,c.name FROM collections c JOIN server_ai_sources s ON c.id=s.collection_id WHERE s.mode='cloud' ORDER BY c.name,c.id`)
		if err != nil {
			respondError(out, 500, "读取合集失败")
			return
		}
		cols := []map[string]any{}
		for _, row := range rows.Values {
			cols = append(cols, map[string]any{"id": row[0], "name": row[1]})
		}
		records, err := mcpTokensFor(w.l.configDir).List()
		if err != nil {
			respondError(out, 500, "读取 MCP 授权失败")
			return
		}
		tokens := []map[string]any{}
		for _, rec := range records {
			tokens = append(tokens, map[string]any{"id": rec.ID, "name": rec.Name, "allowed": rec.AllowCloudQuery})
		}
		eligible, ready, err := w.candidateCounts(ctx, p)
		if err != nil {
			respondError(out, 500, "读取候选索引进度失败")
			return
		}
		respondJSON(out, 200, map[string]any{"eligible": eligible, "ready": ready, "collections": cols, "tokens": tokens, "enabled": p.enabled(semanticJobID), "project": p.Project, "notes": p.Notes, "images": p.Images})
	default:
		respondError(out, 400, "无效操作")
	}
}
