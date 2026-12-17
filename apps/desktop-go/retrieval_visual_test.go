package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// 只有传输层使用预设方向。索引只读实际请求内容，不能从题目和答案生成分块。
func TestRetrievalVisual(t *testing.T) {
	runRetrievalVisual(t, nil)
}

func runRetrievalVisual(t *testing.T, trial *retrievalTrial) {
	f, _ := vectorFixture(t)
	l := f.rt.Lib
	ctx := context.Background()
	questions, ids, digest := seedRetrievalCorpus(t, l)
	v2Exec(t, l, "UPDATE knowledge_items SET collection_id='c1'")
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	if trial != nil {
		trial.prepare(t, l, ids, digest)
	}
	pictures := map[string]int{}
	for i, name := range []string{"p10.png", "p15.png", "p22.png"} {
		data, err := os.ReadFile(filepath.Join(retrievalDir, "images", name))
		if err != nil {
			t.Fatal(err)
		}
		pictures[string(data)] = i + 1
	}
	var texts, images, queries, retries atomic.Int32
	type request struct {
		Content struct {
			Parts []struct {
				Text       string
				InlineData struct{ Data []byte }
			}
		}
	}
	l.aiChatHTTP.Transport = aiGuardTransport{l, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var in struct {
			request
			Requests []request
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if trial != nil {
			if err := trial.accept(r.Method, r.URL.String(), raw); err != nil {
				t.Error(err)
				return nil, err
			}
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		items := in.Requests
		if len(items) == 0 {
			items = []request{in.request}
		}
		var vectors []googleVector
		for _, item := range items {
			part := item.Content.Parts[0]
			v := make([]float64, 768)
			axis := 0
			switch {
			case len(part.InlineData.Data) > 0:
				images.Add(1)
				axis = pictures[string(part.InlineData.Data)]
			case strings.HasPrefix(part.Text, "task: search result | query: "):
				queries.Add(1)
				axis = 100
				// 第二题故意返回同一收藏第一张，最后一个空题故意给无关图片满分。
				for i, key := range []string{"绿色圆环", "橙色柱状图", "紫色菱形", "make scanned pages", "距离不对"} {
					if strings.Contains(part.Text, key) {
						axis = i + 1
					}
				}
				if strings.Contains(part.Text, "XY97pulsarPrism") {
					axis = 1
				}
				if trial == nil && strings.Contains(part.Text, "ZQ91quasarRainbow") && retries.Add(1) == 1 {
					return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"0"}}, Body: http.NoBody}, nil
				}
			default:
				texts.Add(1)
				if strings.Contains(part.Text, "不可见的文字层") {
					axis = 4
				}
				if strings.Contains(part.Text, "pixel density") {
					axis = 5
				}
			}
			v[axis] = 1
			vectors = append(vectors, googleVector{v})
		}
		reply := map[string]any{"usageMetadata": map[string]int{"promptTokenCount": 10}}
		if len(items) > 1 {
			reply["embeddings"] = vectors
		} else {
			reply["embedding"] = vectors[0]
		}
		raw, err = json.Marshal(reply)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw))}, err
	})}
	for _, size := range []float64{50, 20} {
		preview := f.postJSON(indexPath, map[string]any{"action": "preview", "collection": "c1"}, 200)
		if preview["items"] != size {
			t.Fatal("预览数量错误")
		}
		f.postJSON(indexPath, map[string]any{"action": "queue", "collection": "c1", "stamp": preview["stamp"]}, 200)
	}
	for i := 0; i < 7; i++ {
		runWorker(t, f, semanticJobID, "scheduled")
	}
	if images.Load() != 35 || queries.Load() != 0 || v2Count(t, l, "SELECT count(*) FROM server_ai_embedding_cache WHERE kind='complete'") != 70 {
		t.Fatal("索引数量不符")
	}
	raw, err := os.ReadFile(filepath.Join(retrievalDir, "holdout.json"))
	if err != nil {
		t.Fatal(err)
	}
	var extra []retrievalQuestion
	if err = json.Unmarshal(raw, &extra); err != nil {
		t.Fatal(err)
	}
	questions = append(questions, extra...)
	if trial != nil {
		trial.queries(t, raw, questions)
	}
	for path, name := range []string{"普通", "试搜文字", "混合模拟"} {
		var first, hit, visual, correct, wrong, cross, empty, unexpected, holdout, holdoutImage, exact, miss int
		for _, q := range questions {
			query := ListQuery{Search: q.Query, textOnly: path == 1}
			var entries []map[string]any
			if path == 0 {
				page, err := l.knowledgeList(ctx, query)
				if err != nil {
					t.Fatal(err)
				}
				entries = page.(map[string]any)["entries"].([]map[string]any)
			} else {
				out, err := l.aiWorker.preview(ctx, query, 20, nil)
				if err != nil || out.Mode != []string{"", "text", "hybrid"}[path] {
					t.Fatalf("%s %s %v", q.ID, out.Mode, err)
				}
				entries = out.Entries
			}
			if trial != nil {
				trial.score(t, []string{"list", "text", "mock"}[path], q, ids, entries)
				continue
			}
			if q.Target == "" {
				if len(entries) == 0 {
					empty++
				} else {
					unexpected++
				}
				continue
			}
			found := false
			for rank, e := range entries[:min(5, len(entries))] {
				if ids[str(e["id"])] != q.Target {
					continue
				}
				found = true
				imageOK := q.Image > 0 && e["matchKind"] == "image" && e["partNumber"] == q.Image
				if q.ID[0] == 'H' {
					holdout++
					if imageOK {
						holdoutImage++
					}
					break
				}
				hit++
				if rank == 0 {
					first++
				}
				if q.ID[0] == 'E' {
					exact++
				}
				if q.ID[0] == 'V' {
					visual++
					if imageOK {
						correct++
					} else if e["matchKind"] == "image" {
						wrong++
						t.Logf("%s %s 错图 第%v张，预期第%d张", name, q.ID, e["partNumber"], q.Image)
					}
				}
				if q.ID >= "S01" && q.ID <= "S05" {
					cross++
				}
				break
			}
			if !found && len(entries) > 0 && q.ID[0] != 'H' {
				miss++
			}
		}
		if trial != nil {
			continue
		}
		t.Logf("%s 首位=%d 前五=%d/30 有结果未中=%d 视觉收藏=%d/10 正确图=%d 错图=%d 跨语言=%d/5 精确=%d/10 留出收藏=%d/3 留出图=%d/2 正确空=%d/2 误召回=%d", name, first, hit, miss, visual, correct, wrong, cross, exact, holdout, holdoutImage, empty, unexpected)
		if path == 2 && (correct != 2 || wrong != 1 || unexpected != 0 || empty != 2 || cross < 2) {
			t.Error("评分未识别预设结果")
		}
	}
	count := func(sql string) int64 { return v2Count(t, l, "SELECT "+sql+" FROM server_ai_attempts") }
	t.Logf("模拟提交 文本块=%d 图=%d 查询含重试=%d 账本尝试=%d 累计预留=%d 模拟结算=%d 微美元", texts.Load(), images.Load(), queries.Load(), count("count(*)"), count("sum(reserved)"), count("sum(charged)"))
	if trial != nil {
		trial.verify(t, count("count(*)"), count("sum(reserved)"), count("sum(status!='ok' OR attempt!=1)"))
	} else if queries.Load() != int32(len(questions)+1) || retries.Load() != 2 || count("sum(status='limited')") != 1 || count("sum(attempt=2)") != 1 {
		t.Error("重试统计不符")
	}
}
