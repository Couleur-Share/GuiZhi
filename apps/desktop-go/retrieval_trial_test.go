package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
)

// 默认用例只做离线模拟。指纹不含密钥、标头、随机数据库 ID 或答案。
const trialCapMicros = 302779

type trialRequest struct {
	sample  string
	kind    string
	hash    [32]byte
	reserve int64
}

type retrievalTrial struct {
	library                                        *Library
	plan                                           []trialRequest
	next                                           int
	spent                                          int64
	stopped                                        bool
	images                                         map[string][]string
	visual, wrongImage, semantic, exact, negatives int
	related, wrongRelated                          int
}

func TestRetrievalTrial(t *testing.T) {
	runRetrievalVisual(t, &retrievalTrial{})
}

func TestRetrievalScoreEvidence(t *testing.T) {
	p := retrievalTrial{images: map[string][]string{"target": {"one.png", "two.png"}}}
	ids := map[string]string{"a": "target", "b": "other"}
	q := retrievalQuestion{ID: "V-control", Target: "target", Image: 2}
	hit := map[string]any{"id": "a", "matchKind": "document", "imageMatch": map[string]any{"asset": "two.png", "partNumber": 2}}
	other := map[string]any{"id": "b", "matchKind": "document"}
	rows := []map[string]any{other, other, other, other, hit}
	if p.score(t, "mock", q, ids, rows) != "item-only" || p.related != 1 || p.visual != 0 {
		t.Fatal("附图被当成主命中或遗漏第五名")
	}
	if p.score(t, "mock", q, ids, append([]map[string]any{other}, rows...)) != "miss" || p.related != 1 {
		t.Fatal("计入前五以外的图片")
	}
	hit["imageMatch"] = map[string]any{"asset": "one.png", "partNumber": 2}
	p.score(t, "mock", q, ids, rows)
	hit["imageMatch"] = map[string]any{"asset": "two.png", "partNumber": 1}
	p.score(t, "mock", q, ids, rows)
	if p.wrongRelated != 2 || p.wrongImage != 0 {
		t.Fatal("附图文件或序号判定有误")
	}
	if p.score(t, "mock", retrievalQuestion{ID: "N-control"}, ids, rows) != "false-positive" || p.negatives != 0 {
		t.Fatal("意外结果未计为误召回")
	}
}

func (p *retrievalTrial) add(t *testing.T, sample string, parts []embeddingPart) {
	url, body, err := googleBody(parts)
	if err != nil {
		t.Fatal(err)
	}
	cost := int64(len(parts)) * 1639
	if parts[0].kind == "image" {
		cost = 3687
	}
	p.plan = append(p.plan, trialRequest{sample, parts[0].kind, sha256.Sum256(append([]byte(url+"\n"), body...)), cost})
}

func (p *retrievalTrial) prepare(t *testing.T, l *Library, ids map[string]string, digest string) {
	if digest != "c3b99b9a99392ab0f6deb4d9068f184aa3f6db7d8d3768173d7c7052dc5894a3" {
		t.Fatal("合成语料或主试题已改变")
	}
	p.library = l
	p.images = map[string][]string{}
	ctx := context.Background()
	rows, err := l.db.Query(ctx, "SELECT id FROM knowledge_items ORDER BY created_at,id")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.Values {
		src, err := l.cloudSource(ctx, str(row[0]))
		if err != nil {
			t.Fatal(err)
		}
		p.add(t, ids[src.ID], documentParts(src, false))
		refs := extractLocalAssetRefs(src.Content, "image")
		p.images[ids[src.ID]] = refs
		for _, ref := range refs {
			part := embeddingPart{kind: "image", asset: ref}
			if err := l.readEmbeddingImage(ctx, &part); err != nil {
				t.Fatal(err)
			}
			p.add(t, ids[src.ID]+"/"+ref, []embeddingPart{part})
		}
	}
	if len(p.plan) != 105 || p.fingerprint() != "0dbaa8fe56ecf586400d45a01b2608d8ac947e7906da22af1571701c8c6d0993" {
		t.Fatal("索引提交范围已改变")
	}
}

func (p *retrievalTrial) fingerprint() string {
	h := sha256.New()
	for _, r := range p.plan {
		fmt.Fprintf(h, "%x/%d\n", r.hash, r.reserve)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// 建库完成后才读留出题，只允许发送查询本身。
func (p *retrievalTrial) queries(t *testing.T, raw []byte, questions []retrievalQuestion) {
	if p.next != 105 || fmt.Sprintf("%x", sha256.Sum256(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")))) != "109e62ba91fe546d93e426acf251c99b92453e4d545ffeb03f24cf20f6151b52" {
		t.Fatal("索引未完成或留出题已改变")
	}
	for _, q := range questions {
		p.add(t, q.ID, []embeddingPart{{kind: "query", text: "task: search result | query: " + q.Query}})
	}
	if p.fingerprint() != "5eed4eb3c139493dc60320118ba07e6616fe713ae32378f8fd4e90c8ddbe5e4b" {
		t.Fatal("请求格式、模型或查询清单已改变")
	}
}

// 先核对方法、地址、内容、顺序及累计预留。任何偏差直接锁住本轮，不重试。
func (p *retrievalTrial) accept(method, url string, body []byte) error {
	if !p.stopped && method == http.MethodPost && p.next < len(p.plan) {
		r := p.plan[p.next]
		if p.spent+r.reserve <= trialCapMicros && r.hash == sha256.Sum256(append([]byte(url+"\n"), body...)) {
			p.next++
			p.spent += r.reserve
			return nil
		}
	}
	p.stopped = true
	return errors.New("试验请求与清单或费用上限不符，已停止")
}

// 仅在固定合成库中保留分块得分，以便区分低于门槛、同条竞争和合并排名。
// 只读本次试搜已有的查询向量。缓存失效时直接失败，不补发请求或导出向量。
func (p *retrievalTrial) partScores(t *testing.T, q retrievalQuestion, ids map[string]string) {
	ctx := context.Background()
	w := p.library.aiWorker
	plan, err := w.plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	space := plan.embeddingSpace()
	key := googleSpace + "\x00" + space + "\x00query-v1\x00task: search result | query: " + q.Query
	vector, err := w.queries.GetWith(ctx, plan.embed, key, func(context.Context) ([]float64, error) {
		return nil, errors.New("评分未找到本轮查询向量")
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := p.library.db.Query(ctx, "SELECT item_id,kind,ordinal,vector FROM knowledge_vector_parts WHERE space=? ORDER BY rowid", space)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.Values {
		blob := row[3].([]byte)
		var score float64
		for i, x := range vector {
			score += float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))) * x
		}
		t.Logf("分块行 %s,%s,%s,%d,%.17g", q.ID, ids[str(row[0])], str(row[1]), asInt(row[2])+1, score)
	}
}

func (p *retrievalTrial) score(t *testing.T, path string, q retrievalQuestion, ids map[string]string, entries []map[string]any) string {
	hybrid := path == "mock" || path == "gemini"
	rank, part, kind, asset := 0, 0, "-", "-"
	var related map[string]any
	var top []string
	for i, e := range entries[:min(5, len(entries))] {
		id := ids[str(e["id"])]
		top = append(top, id)
		if q.Target != "" && id == q.Target && rank == 0 {
			rank = i + 1
			kind = "keyword"
			if hybrid {
				kind = str(e["matchKind"])
				related, _ = e["imageMatch"].(map[string]any)
			}
			if kind == "image" {
				part = e["partNumber"].(int)
				asset = str(e["asset"])
			}
		}
	}
	result := "miss"
	expected := "-"
	if q.Image > 0 {
		expected = p.images[q.Target][q.Image-1]
	}
	switch {
	case q.Target == "":
		result = "false-positive"
		if len(entries) == 0 {
			result = "empty"
		}
	case len(entries) == 0:
		result = "no-results"
	case rank == 0:
	case q.Image == 0:
		result = "item"
	case kind != "image":
		result = "item-only"
	case part != q.Image || asset != expected:
		result = "wrong-image"
	default:
		result = "image"
	}
	t.Logf("逐题 %s,%s,%s,%d,%s,%d,%s,%d,%s,%s", path, q.ID, q.Target, q.Image, expected, rank, kind, part, asset, result)
	if !hybrid {
		return result
	}
	if p.library != nil {
		p.partScores(t, q, ids)
	}
	// 保留原主命中口径。只为前五中的目标收藏单列附图，留出题不并入主试题。
	side, sideAsset, sidePart := "-", "-", 0
	if q.Image > 0 && related != nil {
		sideAsset, sidePart = str(related["asset"]), related["partNumber"].(int)
		side = "wrong-image"
		if sidePart == q.Image && sideAsset == expected {
			side = "image"
		}
	}
	t.Logf("候选行 %s,%s,%s,%d,%s,%s", q.ID, strings.Join(top, "|"), result, sidePart, sideAsset, side)
	switch q.ID[0] {
	case 'V':
		if result == "image" {
			p.visual++
		} else if result == "wrong-image" {
			p.wrongImage++
		}
		if side == "image" {
			p.related++
		} else if side == "wrong-image" {
			p.wrongRelated++
		}
	case 'S':
		if result == "item" {
			p.semantic++
		}
	case 'E':
		if result == "item" && q.ID != "E09" {
			p.exact++
		}
	case 'N':
		if result == "empty" {
			p.negatives++
		}
	}
	return result
}

func (p *retrievalTrial) verify(t *testing.T, calls, reserved, failed int64) {
	if p.stopped || p.next != 140 || p.next != len(p.plan) || int64(p.next) != calls || failed != 0 || reserved != trialCapMicros || reserved != p.spent {
		t.Fatalf("预演与账本不一致，已接收 %d 次，账本 %d 次，预留 %d，异常 %d", p.next, calls, reserved, failed)
	}
	for i, r := range p.plan {
		t.Logf("清单行 %d,%s,%s,%x,%d", i+1, r.kind, r.sample, r.hash, r.reserve)
	}
	t.Logf("请求清单 SHA256=%s 预留=%d 微美元，零重试", p.fingerprint(), p.spent)
	t.Logf("模拟评分 目标图=%d/10 同收藏错图=%d 近义与跨语言=%d/10 原有精确词=%d/9 空题=%d/2", p.visual, p.wrongImage, p.semantic, p.exact, p.negatives)
	t.Logf("附图单列 正确=%d 错误=%d", p.related, p.wrongRelated)
	if p.visual != 2 || p.wrongImage != 1 || p.semantic != 4 || p.exact != 9 || p.negatives != 2 {
		t.Error("模拟校准结果有变化")
	}
}

func TestRetrievalTrialLimits(t *testing.T) {
	parts := []embeddingPart{{kind: "query", text: "合成问题"}}
	url, body, err := googleBody(parts)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"重复", "超额", "内容改变", "地址改变", "顺序改变", "清单耗尽", "方法改变"} {
		t.Run(name, func(t *testing.T) {
			var p retrievalTrial
			p.add(t, "A", parts)
			p.add(t, "B", []embeddingPart{{kind: "query", text: "另一题"}})
			method, endpoint, data := "POST", url, body
			switch name {
			case "方法改变":
				method = "GET"
			case "清单耗尽":
				p.next = len(p.plan)
			case "重复":
				if err := p.accept("POST", url, body); err != nil {
					t.Fatal(err)
				}
			case "超额":
				p.spent = trialCapMicros - 1638
			case "内容改变":
				data = []byte("包含标注")
			case "地址改变":
				endpoint += "/other"
			case "顺序改变":
				p.plan[0], p.plan[1] = p.plan[1], p.plan[0]
			}
			before, cost := p.next, p.spent
			if p.accept(method, endpoint, data) == nil || !p.stopped || p.accept("POST", url, body) == nil || p.next != before || p.spent != cost {
				t.Fatal("越界后仍继续或计费")
			}
		})
	}
}
