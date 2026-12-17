package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// 只读取笔记中已保存的 JPEG。外部请求不能指定文件、图片内容或模型。
func (l *Library) savedSearchFrame(ctx context.Context, src aiSource, note string, ms int) (embeddingPart, error) {
	ref, ok := extractLocalVideoRef(src.Content)
	if !ok {
		return embeddingPart{}, errAIRestricted
	}
	rows, err := l.rdb().Query(ctx, `SELECT CASE WHEN start_ms=? THEN image ELSE second_image END
 FROM server_frame_notes WHERE id=? AND item_id=? AND video_ref=? AND (start_ms=? OR second_ms=?)
 AND NOT EXISTS(SELECT 1 FROM knowledge_items i JOIN server_ai_sources s ON s.id=i.id
 WHERE s.mode='local' AND instr(lower(i.content),lower(?))>0)`, ms, note, src.ID, ref, ms, ms, "local-video://"+ref)
	if err != nil {
		return embeddingPart{}, err
	}
	if len(rows.Values) != 1 {
		return embeddingPart{}, errAIRestricted
	}
	return embeddingPart{kind: "image", mime: "image/jpeg", asset: note, ordinal: ms, data: rows.Values[0][0].([]byte)}, nil
}

type frameIndexRequest struct {
	ItemID            string
	UpdatedAt, NoteID int64
	StartMS           *int
	Action, Stamp     string
}

func (s *HTTPServer) handleFrameIndex(out http.ResponseWriter, r *http.Request, _ principal) {
	var in frameIndexRequest
	if !readJSONBody(out, r, 4096, &in) {
		return
	}
	if in.NoteID <= 0 || in.StartMS == nil || *in.StartMS < 0 || (in.Action != "preview" && in.Action != "index" && in.Action != "remove") {
		respondError(out, 400, "请选择已保存的笔记画面")
		return
	}
	out.Header().Set("Cache-Control", "no-store")
	result, err := s.opts.Lib.aiWorker.frameIndex(r.Context(), in)
	switch {
	case errors.Is(err, errAIRestricted):
		respondError(out, 409, "请核对视频版本、云端授权及图片索引是否已完成，再重新预览")
	case errors.Is(err, errAIBudget), errors.Is(err, errAIReview):
		respondError(out, 409, err.Error())
	case err != nil:
		respondError(out, 500, "画面索引处理失败，请核对用量和索引状态")
	default:
		respondJSON(out, 200, result)
	}
}

func (w *serverAIWorker) frameIndex(ctx context.Context, in frameIndexRequest) (map[string]any, error) {
	l := w.l
	state, err := l.aiState(ctx)
	if err != nil {
		return nil, err
	}
	p, err := w.plan(ctx)
	if err != nil {
		return nil, err
	}
	src, err := l.cloudSource(ctx, in.ItemID)
	if err != nil {
		return nil, err
	}
	if src.Version != in.UpdatedAt || !p.Images || !p.enabled(semanticJobID) {
		return nil, errAIRestricted
	}
	space, note, ms := p.embeddingSpace(), strconv.FormatInt(in.NoteID, 10), *in.StartMS
	part, err := l.savedSearchFrame(ctx, src, note, ms)
	if err != nil {
		return nil, err
	}
	digest := part.digest(space)
	rows, err := l.rdb().Query(ctx, `SELECT EXISTS(SELECT 1 FROM knowledge_vector_parts WHERE item_id=i.id AND space=? AND kind='frame' AND ordinal=?)
 FROM knowledge_items i JOIN server_ai_embedding_cache c ON c.item_id=i.id AND c.space=? AND c.kind='complete'
 WHERE i.id=? AND `+nativeEligible, space, ms, space, src.ID, p.embedSince, space, p.embedSince)
	if err != nil {
		return nil, err
	}
	if len(rows.Values) == 0 {
		return nil, errAIRestricted
	}
	indexed := asInt(rows.Values[0][0]) == 1
	stamp := materialHash(fmt.Sprintf("%q/%d/%d/%s/%d/%s/%t/%q", src.ID, src.Version, state.revision, note, ms, digest, indexed, p.Project))
	if in.Action == "preview" {
		return map[string]any{"stamp": stamp, "project": p.Project, "indexed": indexed}, nil
	}
	if in.Stamp != stamp || indexed != (in.Action == "remove") {
		return nil, errAIRestricted
	}
	check := func(ctx context.Context) error {
		current, err := l.aiState(ctx)
		if err != nil {
			return err
		}
		if current.revision != state.revision {
			return errAIRestricted
		}
		return nil
	}
	if indexed {
		l.writeMu.Lock()
		defer l.writeMu.Unlock()
		if err := check(ctx); err != nil {
			return nil, err
		}
		_, err = l.db.Execute(ctx, "DELETE FROM knowledge_vector_parts WHERE space=? AND item_id=? AND kind='frame' AND ordinal=?", space, src.ID, ms)
		return map[string]any{"indexed": false}, err
	}
	// 与其它云任务共用串行槽和费用账本。排队期间同一帧可能已入库。
	var vectors [][]float32
	var parseErr error
	err = l.runCloudTask(ctx, cloudTask{JobID: semanticJobID, InputHash: stamp, Source: src, Cost: aiCost{p.Project, googleEmbedding, 3687},
		Check: func(ctx context.Context) error {
			if err := check(ctx); err != nil {
				return err
			}
			if vectors == nil && parseErr == nil {
				if err := w.checkRecovery(ctx, semanticJobID); err != nil {
					return err
				}
				existing, err := l.db.Query(ctx, "SELECT 1 FROM knowledge_vector_parts WHERE space=? AND item_id=? AND kind='frame' AND ordinal=?", space, src.ID, ms)
				if err != nil {
					return err
				}
				if len(existing.Values) > 0 {
					return errAIRestricted
				}
			}
			return nil
		},
		Send: func(ctx context.Context, _ aiSource) aiReceipt {
			var receipt aiReceipt
			vectors, receipt, parseErr = l.googleVectors(ctx, p.embed, []embeddingPart{part})
			return receipt
		},
		Commit: func(ctx context.Context, _ aiSource) error {
			if parseErr != nil {
				return parseErr
			}
			_, err := l.db.Execute(ctx, `INSERT INTO knowledge_vector_parts(space,item_id,kind,ordinal,asset,digest,dimensions,vector,updated_at)
 VALUES(?,?,'frame',?,?,?,768,?,?)`, space, src.ID, ms, note, digest, float32Blob(vectors[0]), nowMs())
			return err
		}})
	return map[string]any{"indexed": true}, err
}
