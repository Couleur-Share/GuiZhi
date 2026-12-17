package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"guizhi-mygo-shell/aiflow"
	sqlite "guizhi-mygo-shell/internal/sqldb"
)

const googleBase = "https://generativelanguage.googleapis.com"
const googleEmbedding = "gemini-embedding-2"
const googleSpace = "google/generativelanguage.googleapis.com/gemini-embedding-2/768/document-v2/query-v1"
const aiEmbeddingTable = `CREATE TABLE IF NOT EXISTS server_ai_embedding_cache(
 item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,space TEXT NOT NULL,kind TEXT NOT NULL,
 ordinal INTEGER NOT NULL,asset TEXT NOT NULL,vector BLOB,error TEXT NOT NULL,PRIMARY KEY(item_id,space,kind,ordinal))`

func googleEmbeddingRoute(m aiflow.AIConfig) bool {
	if m.APIProtocol != aiflow.ProtocolGemini || strings.TrimPrefix(m.Model, "models/") != googleEmbedding || m.APIKey == "" {
		return false
	}
	switch strings.TrimSuffix(m.APIURL, "/") {
	case googleBase, googleBase + "/v1beta", googleBase + "/v1beta/openai":
		return true
	}
	return false
}

type embeddingPart struct {
	kind, asset, text, mime string
	ordinal                 int
	data                    []byte
}

func (part embeddingPart) digest(space string) string {
	h := sha256.New()
	for _, s := range []string{space, part.kind, part.text, part.mime, part.asset} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	h.Write(part.data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// 查询词只在明确授权时提交。
func (w *serverAIWorker) googleQuery(ctx context.Context, cache *aiflow.QueryVectors, space, query string, allowCloud bool) ([]float64, error) {
	if !allowCloud || strings.TrimSpace(query) == "" {
		return nil, errAIRestricted
	}
	guard, err := w.l.aiContext(ctx, "", true)
	if err != nil {
		return nil, err
	}
	p, err := w.plan(guard)
	if err != nil {
		return nil, err
	}
	if !p.enabled(semanticJobID) {
		return nil, errAIRestricted
	}
	text := "task: search result | query: " + query
	key := googleSpace + "\x00" + space + "\x00query-v1\x00" + text
	return cache.GetWith(guard, p.embed, key, func(ctx context.Context) ([]float64, error) {
		var result []float64
		var vectors [][]float32
		var parseErr error
		err := w.l.runCloudTask(ctx, cloudTask{ManualQuery: true, Check: func(ctx context.Context) error {
			if check, ok := ctx.Value(queryPermissionKey{}).(func() error); ok {
				return check()
			}
			return nil
		}, Cost: aiCost{p.Project, googleEmbedding, 1639},
			Send: func(c context.Context, _ aiSource) aiReceipt {
				var receipt aiReceipt
				vectors, receipt, parseErr = w.l.googleVectors(c, p.embed, []embeddingPart{{kind: "query", text: text}})
				return receipt
			},
			Commit: func(context.Context, aiSource) error {
				if parseErr != nil {
					return parseErr
				}
				for _, v := range vectors[0] {
					result = append(result, float64(v))
				}
				return nil
			}})
		return result, err
	})
}

func embeddingTextPrefix(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "none"
	}
	return "title: " + title + " | text: "
}

func documentParts(s aiSource, notes bool) []embeddingPart {
	prefix := embeddingTextPrefix(s.Title)
	var parts []embeddingPart
	add := func(kind string, chunks []string) {
		for i, chunk := range chunks {
			parts = append(parts, embeddingPart{kind: kind, ordinal: i, text: prefix + chunk})
		}
	}
	chunks := aiflow.BuildEmbeddingChunks("", s.Content, nil)
	if len(chunks) == 0 && strings.TrimSpace(s.Title) != "" && s.Transcript == "" {
		chunks = []string{""}
	}
	add("document", chunks)
	add("transcript", aiflow.BuildEmbeddingChunks("", "", &s.Transcript))
	if notes {
		add("note", aiflow.BuildEmbeddingChunks("", s.Note, nil))
	}
	return parts
}

func googleBody(parts []embeddingPart) (string, []byte, error) {
	requests := make([]any, 0, len(parts))
	for _, p := range parts {
		var part any = map[string]string{"text": p.text}
		if p.kind == "image" {
			part = map[string]any{"inlineData": map[string]any{"mimeType": p.mime, "data": p.data}}
		} else if len(p.text) > 8192 || p.text == "" {
			return "", nil, errors.New("向量文本为空或过长")
		}
		requests = append(requests, map[string]any{"model": "models/" + googleEmbedding, "content": map[string]any{"parts": []any{part}}, "outputDimensionality": 768})
	}
	path := googleBase + "/v1beta/models/" + googleEmbedding
	if len(requests) == 1 {
		b, err := json.Marshal(requests[0])
		return path + ":embedContent", b, err
	}
	b, err := json.Marshal(map[string]any{"requests": requests})
	return path + ":batchEmbedContents", b, err
}

type googleVector struct{ Values []float64 }

func normalizedVectors(raw []googleVector, n int) ([][]float32, error) {
	bad := errors.New("向量数量、维度或数值无效")
	if len(raw) != n {
		return nil, bad
	}
	out := make([][]float32, n)
	for i, v := range raw {
		if len(v.Values) != 768 {
			return nil, bad
		}
		var sum float64
		for _, x := range v.Values {
			sum += x * x
		}
		if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
			return nil, bad
		}
		norm := math.Sqrt(sum)
		out[i] = make([]float32, 768)
		for k, x := range v.Values {
			out[i][k] = float32(x / norm)
		}
	}
	return out, nil
}

// 单个内容对应一个向量。批量接口按标准单价计费，图片与文本分开发送。
func (l *Library) googleVectors(ctx context.Context, m aiflow.AIConfig, parts []embeddingPart) ([][]float32, aiReceipt, error) {
	if !googleEmbeddingRoute(m) || len(parts) == 0 {
		return nil, aiReceipt{}, errAIRestricted
	}
	url, body, err := googleBody(parts)
	if err != nil {
		return nil, aiReceipt{Known: true}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, aiReceipt{}, err
	}
	req.Header.Set("x-goog-api-key", m.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.chatHTTP().Do(req)
	if errors.Is(err, errAIRestricted) {
		// 传输层在发送前拒绝，未产生上游用量。
		return nil, aiReceipt{Known: true, HTTPStatus: http.StatusForbidden}, errAIRestricted
	}
	if err != nil {
		return nil, aiReceipt{}, errors.New("向量请求未完成")
	}
	defer resp.Body.Close()
	r := aiReceipt{HTTPStatus: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		r.Known = resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408
		return nil, r, errors.New("向量请求失败")
	}
	var data struct {
		Embedding     googleVector
		Embeddings    []googleVector
		UsageMetadata struct{ PromptTokenCount int64 }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
		return nil, r, errors.New("无法解析向量响应")
	}
	r.Units = data.UsageMetadata.PromptTokenCount
	r.Known = r.Units > 0 && r.Units <= int64(len(parts))*8192
	if r.Known {
		price := int64(20)
		if parts[0].kind == "image" {
			price = 45
		}
		r.Micros = (price*r.Units + 99) / 100
	}
	if len(parts) == 1 {
		data.Embeddings = []googleVector{data.Embedding}
	}
	vectors, err := normalizedVectors(data.Embeddings, len(parts))
	return vectors, r, err
}

func (l *Library) readEmbeddingImage(ctx context.Context, part *embeddingPart) error {
	// 不从 URL 回源；共享同一资产的资料也必须允许外发。
	rows, err := l.db.Query(ctx, `SELECT 1 FROM knowledge_items i JOIN server_ai_sources s ON s.id=i.id WHERE s.mode!='cloud' AND instr(i.content,?)>0 LIMIT 1`, "local-image://"+part.asset)
	if err != nil {
		return err
	}
	if len(rows.Values) > 0 {
		return errAIRestricted
	}
	root, err := os.OpenRoot(l.paths.ImagesDir())
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(part.asset)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errAIImageMissing
	}
	file, err := root.Open(part.asset)
	if err != nil {
		return err
	}
	defer file.Close()
	const limit = 12 << 20
	part.data, err = io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return err
	}
	part.mime = http.DetectContentType(part.data)
	if len(part.data) > limit || (part.mime != "image/png" && part.mime != "image/jpeg") {
		return errors.New("图片过大或格式不支持")
	}
	return nil
}

var errAIImageMissing = errors.New("图片缺失、受限或格式不支持")

func (w *serverAIWorker) indexSource(ctx context.Context, p aiPlan, s aiSource, space string) error {
	lease := w.checkJob(p, semanticJobID)
	var approved map[string]string
	check := func(ctx context.Context) error {
		if err := lease(ctx); err != nil {
			return err
		}
		selection, err := w.l.db.Query(ctx, `SELECT i.created_at,a.assets FROM knowledge_items i LEFT JOIN server_ai_selection a ON a.item_id=i.id AND a.space=? AND a.since=? WHERE i.id=?`, space, p.embedSince, s.ID)
		if err != nil {
			return err
		}
		if len(selection.Values) == 0 {
			return errAIRestricted
		}
		row := selection.Values[0]
		if asInt(row[0]) <= p.embedSince {
			if row[1] == nil {
				return errAIRestricted
			}
			if approved == nil {
				return json.Unmarshal([]byte(str(row[1])), &approved)
			}
		}
		return nil
	}
	if err := check(ctx); err != nil {
		return err
	}
	rows, err := w.l.db.Query(ctx, "SELECT kind,ordinal,digest FROM knowledge_vector_parts WHERE item_id=? AND space=?", s.ID, space)
	if err != nil {
		return err
	}
	done := map[string]string{}
	for _, v := range rows.Values {
		done[fmt.Sprint(v[0], v[1])] = str(v[2])
	}
	counts := map[string]int{"document": 0, "transcript": 0, "note": 0, "image": 0}
	save := func(ctx context.Context, parts []embeddingPart, vectors [][]float32, msg string) error {
		stmts := make([]sqlite.Statement, 0, len(parts))
		for i, part := range parts {
			if vectors != nil {
				stmts = append(stmts, sqlite.Statement{SQL: "INSERT OR REPLACE INTO knowledge_vector_parts(space,item_id,kind,ordinal,asset,digest,dimensions,vector,updated_at) VALUES(?,?,?,?,?,?,?,?,?)", Args: []any{space, s.ID, part.kind, part.ordinal, part.asset, part.digest(space), len(vectors[i]), float32Blob(vectors[i]), nowMs()}})
				continue
			}
			// 整条完成标记与清理已消失的分块一并提交。中断时未完成的向量只能用于断点续跑。
			if part.kind == "complete" {
				for kind, n := range counts {
					stmts = append(stmts, sqlite.Statement{SQL: "DELETE FROM knowledge_vector_parts WHERE space=? AND item_id=? AND kind=? AND ordinal>=?", Args: []any{space, s.ID, kind, n}})
				}
				stmts = append(stmts, sqlite.Statement{SQL: "DELETE FROM server_ai_embedding_cache WHERE item_id=? AND space=?", Args: []any{s.ID, space}})
			}
			stmts = append(stmts, sqlite.Statement{SQL: "INSERT OR REPLACE INTO server_ai_embedding_cache VALUES(?,?,?,?,?,NULL,?)", Args: []any{s.ID, space, part.kind, part.ordinal, part.asset, msg}})
		}
		_, err := w.l.db.Transaction(ctx, stmts)
		return err
	}
	send := func(parts []embeddingPart) error {
		var vectors [][]float32
		var parseErr error
		maxCost := int64(len(parts)) * 1639
		if parts[0].kind == "image" {
			maxCost = 3687
		}
		validate := check
		if parts[0].kind == "image" {
			validate = func(ctx context.Context) error {
				if err := check(ctx); err != nil {
					return err
				}
				latest := embeddingPart{asset: parts[0].asset}
				if err := w.l.readEmbeddingImage(ctx, &latest); err != nil {
					return err
				}
				if !bytes.Equal(latest.data, parts[0].data) {
					return errAIRestricted
				}
				return nil
			}
		}
		// 只记录本批的输入指纹，不保存条目编号、文字或图片。
		input := []any{space, s.ID, s.Version}
		for _, part := range parts {
			input = append(input, part.kind, part.ordinal, part.digest(space))
		}
		return w.l.runCloudTask(ctx, cloudTask{JobID: semanticJobID, InputHash: materialHash(jsonStr(input...)),
			Source: s, Check: validate, Cost: aiCost{p.Project, googleEmbedding, maxCost},
			Send: func(ctx context.Context, _ aiSource) aiReceipt {
				var r aiReceipt
				vectors, r, parseErr = w.l.googleVectors(ctx, p.embed, parts)
				return r
			},
			Commit: func(ctx context.Context, _ aiSource) error {
				if parseErr != nil {
					return parseErr
				}
				return save(ctx, parts, vectors, "")
			}})
	}
	pending := []embeddingPart{}
	for _, part := range documentParts(s, p.Notes) {
		counts[part.kind]++
		if done[fmt.Sprint(part.kind, part.ordinal)] != part.digest(space) {
			pending = append(pending, part)
		}
	}
	for len(pending) > 0 {
		n := min(len(pending), 8)
		if err := send(pending[:n]); err != nil {
			return err
		}
		pending = pending[n:]
	}
	failed := 0
	if p.Images {
		for i, ref := range extractLocalAssetRefs(s.Content, "image") {
			counts["image"]++
			part := embeddingPart{kind: "image", ordinal: i, asset: ref}
			if err := w.l.readEmbeddingImage(ctx, &part); err != nil {
				if err := w.saveLocalResult(ctx, s, check, func() error { return save(ctx, []embeddingPart{part}, nil, errAIImageMissing.Error()) }); err != nil {
					return err
				}
				failed++
				continue
			}
			if approved != nil && approved[ref] != part.digest(space) {
				if err := w.saveLocalResult(ctx, s, check, func() error {
					_, err := w.l.db.Execute(ctx, "DELETE FROM server_ai_selection WHERE item_id=? AND space=?", s.ID, space)
					return err
				}); err != nil {
					return err
				}
				return errAIImageMissing
			}
			if done[fmt.Sprint("image", i)] == part.digest(space) {
				continue
			}
			if err := send([]embeddingPart{part}); err != nil {
				return err
			}
		}
	}
	if failed > 0 {
		return errAIImageMissing
	}
	return w.saveLocalResult(ctx, s, check, func() error { return save(ctx, []embeddingPart{{kind: "complete"}}, nil, "") })
}

func (w *serverAIWorker) saveLocalResult(ctx context.Context, s aiSource, check func(context.Context) error, save func() error) error {
	w.l.writeMu.Lock()
	defer w.l.writeMu.Unlock()
	if err := check(ctx); err != nil {
		return err
	}
	fresh, err := w.l.cloudSource(ctx, s.ID)
	if err != nil {
		return err
	}
	if s.Digest != fresh.Digest || s.Version != fresh.Version {
		return errAIRestricted
	}
	return save()
}

func (p aiPlan) embeddingSpace() string {
	return fmt.Sprintf("%s/notes=%t/images=%t", googleSpace, p.Notes, p.Images)
}

const nativeEligible = `(i.created_at>? OR EXISTS(SELECT 1 FROM server_ai_selection a WHERE a.item_id=i.id AND a.space=? AND a.since=?))`

// 文件可能原位替换，单看条目更新时间不足以失效。每轮复查十个已完成条目，
// 历史资料的图片变化后撤销这一批对该条的授权，需重新预览。
func (w *serverAIWorker) auditImages(ctx context.Context, p aiPlan) error {
	space := p.embeddingSpace()
	rows, err := w.l.db.Query(ctx, `SELECT i.id FROM knowledge_items i JOIN server_ai_sources s ON i.id=s.id
 JOIN server_ai_embedding_cache c ON c.item_id=i.id AND c.kind='complete' AND c.space=?
 WHERE s.mode='cloud' AND `+nativeEligible+` AND i.id>? AND EXISTS(SELECT 1 FROM knowledge_vector_parts v WHERE v.item_id=i.id AND v.space=c.space AND v.kind='image') ORDER BY i.id LIMIT 10`, space, p.embedSince, space, p.embedSince, w.imageCursor)
	if err != nil {
		return err
	}
	for _, v := range rows.Values {
		id := str(v[0])
		src, err := w.l.cloudSource(ctx, id)
		if err != nil {
			return err
		}
		images, err := w.l.db.Query(ctx, "SELECT asset,digest FROM knowledge_vector_parts WHERE space=? AND item_id=? AND kind='image'", space, id)
		if err != nil {
			return err
		}
		for _, r := range images.Values {
			img := embeddingPart{kind: "image", asset: str(r[0])}
			if err := w.l.readEmbeddingImage(ctx, &img); err == nil && img.digest(space) == str(r[1]) {
				continue
			}
			if err := w.saveLocalResult(ctx, src, w.checkJob(p, semanticJobID), func() error {
				_, err := w.l.db.Transaction(ctx, []sqlite.Statement{
					{SQL: "DELETE FROM server_ai_embedding_cache WHERE item_id=? AND space=?", Args: []any{id, space}},
					{SQL: "DELETE FROM server_ai_selection WHERE item_id=? AND space=?", Args: []any{id, space}},
				})
				return err
			}); err != nil {
				return err
			}
			break
		}
		w.imageCursor = id
	}
	if len(rows.Values) < 10 {
		w.imageCursor = ""
	}
	return nil
}

func (w *serverAIWorker) RunSemanticIndexing(ctx context.Context, _ aiflow.SemanticIndexStore, progress func(int)) (aiflow.SemanticIndexRunResult, error) {
	var result aiflow.SemanticIndexRunResult
	if err := w.checkRecovery(ctx, semanticJobID); err != nil {
		return result, err
	}
	p, err := w.plan(ctx)
	if err != nil {
		return result, err
	}
	if !p.enabled(semanticJobID) {
		return result, errAIRestricted
	}
	if p.Images {
		if err := w.auditImages(ctx, p); err != nil {
			return result, err
		}
	}
	space := p.embeddingSpace()
	rows, err := w.l.db.Query(ctx, `SELECT i.id FROM knowledge_items i JOIN server_ai_sources s ON i.id=s.id WHERE s.mode='cloud' AND `+nativeEligible+`
 AND NOT EXISTS(SELECT 1 FROM server_ai_embedding_cache c WHERE c.space=? AND c.item_id=i.id AND c.kind='complete')
 ORDER BY EXISTS(SELECT 1 FROM server_ai_embedding_cache e WHERE e.item_id=i.id AND e.space=? AND e.error!=''),i.created_at,i.id LIMIT 10`, p.embedSince, space, p.embedSince, space, space)
	if err != nil {
		return result, err
	}
	for _, v := range rows.Values {
		s, err := w.l.cloudSource(ctx, str(v[0]))
		if err != nil {
			return result, err
		}
		if err = w.indexSource(ctx, p, s, space); err != nil {
			if errors.Is(err, errAIImageMissing) {
				result.Failed++
				result.LastError = err.Error()
				continue
			}
			return result, err
		}
		result.Indexed++
		if progress != nil {
			progress(result.Indexed)
		}
	}
	return result, nil
}
