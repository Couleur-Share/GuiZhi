package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const retrievalDir = "testdata/retrieval-v1"

type retrievalQuestion struct {
	ID, Query, Target, Evidence string
	Image                       int // 视觉题从 1 起算，文字题为 0
}

type retrievalRanking struct {
	ID      string   `json:"id"`
	List    []string `json:"list"`
	Preview []string `json:"preview"`
}

type retrievalBaseline struct {
	SHA256   string             `json:"sha256"`
	Rankings []retrievalRanking `json:"rankings"`
}

// 只写入合成资料。题目、标准答案和判定依据绝不参与建库。
func seedRetrievalCorpus(t *testing.T, l *Library) ([]retrievalQuestion, map[string]string, string) {
	t.Helper()
	hash := sha256.New()
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(retrievalDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(name) == ".json" {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		hash.Write(data)
		return data
	}
	var docs []struct {
		ID, Title, Body, Note, Origin, Transcript string
		Tags, Images                              []string
	}
	if err := json.Unmarshal(read("corpus.json"), &docs); err != nil {
		t.Fatal(err)
	}
	var questions []retrievalQuestion
	if err := json.Unmarshal(read("questions.json"), &questions); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	imageCounts := map[string]int{}
	files := map[string]bool{}
	for i, d := range docs {
		kind, body := "note", d.Body
		if d.Transcript != "" {
			kind = "video"
		}
		for _, file := range d.Images {
			if filepath.Base(file) != file || files[file] {
				t.Fatalf("图片文件名重复或无效 %s", file)
			}
			data := read(filepath.Join("images", file))
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatalf("%s %v", file, err)
			}
			if err := os.WriteFile(filepath.Join(l.paths.ImagesDir(), file), data, 0600); err != nil {
				t.Fatal(err)
			}
			files[file] = true
			kind = "image"
			body += "\n\n![截图](local-image://" + file + ")"
		}
		if !slices.Equal(extractLocalAssetRefs(body, "image"), d.Images) {
			t.Fatalf("%s 图片顺序和索引解析结果不符", d.ID)
		}
		id := v2CreateItem(t, l, CreateInput{
			Title: optStr(d.Title), Content: optStr(body), Transcript: optStr(d.Transcript),
			ItemType: optStr(kind), UserNote: optStr(d.Note), SourceOrigin: optStr(d.Origin),
			TagNames: optStrings{Set: true, Val: d.Tags},
		})
		// 使用固定时间打破同分，随机数据库 ID 只用于映射。
		stamp := int64(1700000000000 + i)
		v2Exec(t, l, "UPDATE knowledge_items SET created_at=?,updated_at=? WHERE id=?", stamp, stamp, id)
		ids[id] = d.ID
		imageCounts[d.ID] = len(d.Images)
	}
	if len(imageCounts) != 70 || len(files) != 35 || len(questions) != 30 || v2Count(t, l, "SELECT COUNT(*) FROM knowledge_fts") != 70 {
		t.Fatal("合成语料、图片、问题或索引数量不符")
	}
	for i, q := range questions {
		n, ok := imageCounts[q.Target]
		if !ok || q.ID != fmt.Sprintf("%c%02d", "VSE"[i/10], i%10+1) || q.Query == "" || q.Evidence == "" || q.Image < 0 || q.Image > n || (i < 10) != (q.Image > 0) {
			t.Fatalf("第 %d 道题的标注有误", i+1)
		}
	}
	return questions, ids, fmt.Sprintf("%x", hash.Sum(nil))
}

func TestRetrievalBaseline(t *testing.T) {
	testRetrieval(t, "baseline")
}

func TestRetrievalTranscript(t *testing.T) {
	testRetrieval(t, "combined")
}

func TestRetrievalSeparateTranscript(t *testing.T) {
	testRetrieval(t, "separate")
}

func testRetrieval(t *testing.T, mode string) {
	t.Helper()
	l := newServerFixture(t, "", "", nil).rt.Lib
	questions, ids, digest := seedRetrievalCorpus(t, l)
	raw, err := os.ReadFile(filepath.Join(retrievalDir, "baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want retrievalBaseline
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if want.SHA256 != digest || len(want.Rankings) != len(questions) {
		t.Fatal("评测样本或基线版本不符")
	}
	if v2Count(t, l, "SELECT COUNT(*) FROM knowledge_items WHERE instr(transcript,'GetDpiForWindow')>0") != 1 {
		t.Fatal("E09 的转写稿未正确入库")
	}
	switch mode {
	case "combined":
		addTestTranscriptIndex(t, l)
	}
	if mode != "baseline" {
		// 仅调整本次实验的预期，保留原始快照。
		for i, q := range questions {
			switch {
			case q.ID == "E09":
				want.Rankings[i].List = []string{q.Target}
				want.Rankings[i].Preview = []string{q.Target}
			case mode == "combined" && q.ID == "S04": // 同表索引使两个干扰项交换位置
				want.Rankings[i].Preview = []string{"d029", "d006", "d019", "d027", "d066"}
			}
		}
	}
	ctx := context.Background()
	for path, name := range []string{"普通搜索", "试搜文字分支"} {
		var times []time.Duration
		var total time.Duration
		var byGroup [3]int
		var first, hit, empty int
		var reciprocal float64
		// 首轮预热并计分。重复五轮检查排序，计时不包含建库和评分。
		for pass := 0; pass <= 5; pass++ {
			for j := range questions {
				i := (j + pass) % len(questions)
				q := questions[i]
				row := want.Rankings[i]
				if row.ID != q.ID {
					t.Fatalf("基线题号不符 %s / %s", row.ID, q.ID)
				}
				query := ListQuery{Search: q.Query}
				var entries []map[string]any
				expected := row.List
				start := time.Now()
				if path == 0 {
					page, err := l.knowledgeList(ctx, query)
					if err != nil {
						t.Fatalf("%s %s %v", q.ID, name, err)
					}
					entries = page.(map[string]any)["entries"].([]map[string]any)
				} else {
					expected = row.Preview
					query.textOnly = true
					out, err := l.aiWorker.preview(ctx, query, 20, nil)
					if err != nil || out.Mode != "text" {
						t.Fatalf("%s %s mode=%s err=%v", q.ID, name, out.Mode, err)
					}
					entries = out.Entries
				}
				if mode == "separate" {
					entries = fillTranscriptHits(t, l, query, entries)
				}
				elapsed := time.Since(start)
				top := make([]string, min(5, len(entries)))
				for k := range top {
					top[k] = ids[str(entries[k]["id"])]
				}
				if !slices.Equal(expected, top) {
					t.Errorf("%s %s 第 %d 轮前五变化 %v → %v", q.ID, name, pass+1, expected, top)
				}
				if pass > 0 {
					times = append(times, elapsed)
					total += elapsed
					continue
				}
				if len(top) == 0 {
					empty++
				}
				if k := slices.Index(top, q.Target); k >= 0 {
					if k == 0 {
						first++
					}
					hit++
					byGroup[i/10]++
					reciprocal += 1 / float64(k+1)
				}
			}
		}
		slices.Sort(times)
		t.Logf("%s Top1=%d/30 Hit@5=%d/30 MRR@5=%.3f 空结果=%d 视觉/语义/精确=%v 样本=%d 均值=%s p95=%s",
			name, first, hit, reciprocal/float64(len(questions)), empty, byGroup, len(times), total/time.Duration(len(times)), times[(95*len(times)+99)/100-1])
	}
	for _, table := range []string{"server_ai_attempts", "knowledge_embeddings", "knowledge_vector_parts"} {
		if v2Count(t, l, "SELECT COUNT(*) FROM "+table) != 0 {
			t.Fatalf("离线评测意外写入 %s", table)
		}
	}
}
