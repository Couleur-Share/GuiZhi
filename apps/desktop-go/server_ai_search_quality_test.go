package main

import (
	"context"
	"fmt"
	"testing"
)

// 故意让无关图片拿满分。缺少字面证据的长编号不应被它命中。
func TestServerHybridIdentifier(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	workerItem(t, l, "设置截图", "local-image://card.png")
	exact := workerItem(t, l, "收据", "归档流水号 Invoice58Serial849")
	transcript := v2CreateItem(t, l, CreateInput{Title: optStr("会议"), CollectionID: optStr("c1"), Content: optStr("录音"), Transcript: optStr("本次批号 Shipment24Part539")})
	runWorker(t, f, semanticJobID, "scheduled")
	v := make([]float32, 768)
	v[0] = 1
	v2Exec(t, l, "UPDATE knowledge_vector_parts SET vector=? WHERE kind='transcript'", float32Blob(v))
	for _, tc := range []struct {
		query, target string
		count         int
	}{
		{"Unknown76Parcel12", "", 0},
		{"invoice58serial849", exact, 1},
		{"Shipment24Part539", transcript, 1},
		{"IPv6", "", 2},
		{"device with 12 lights", "", 2},
		{"两台显示器如何切换", "", 2},
	} {
		t.Run(tc.query, func(t *testing.T) {
			before := calls.Load()
			out, err := l.aiWorker.preview(context.Background(), ListQuery{Search: tc.query}, 20, nil)
			if err != nil || calls.Load()-before > 1 {
				t.Fatal("查询失败或重复请求", err)
			}
			if (out.Notice != "") != (tc.count < 2) {
				t.Fatal("长编号检索提示错误")
			}
			if out.Total != tc.count || len(out.Entries) != tc.count || tc.target != "" && str(out.Entries[0]["id"]) != tc.target {
				t.Fatalf("命中 %d 条，预期 %d 条，或命中收藏错误", out.Total, tc.count)
			}
		})
	}
	out, err := l.aiWorker.preview(context.Background(), ListQuery{Search: "Unknown76Parcel12", excludeLocal: true}, 20, nil)
	if err != nil || len(out.Entries) != 2 || out.Notice != "" {
		t.Fatal("问答误用了 Web 编号过滤", err)
	}
}

func TestServerHybridKeywordBoundaries(t *testing.T) {
	for _, query := range []string{"a", "to be", "the day", "AT and T", "IT and finance", "a list of HTTP requests", "in C++ with cache", "a green 面板", "a for the", "in the end"} {
		if got := hybridEnglishKeywords(query); got != query {
			t.Errorf("不应截断 %q 得到 %q", query, got)
		}
	}
	if got := hybridEnglishKeywords("Where is the switch for silent mode?"); got != "switch silent mode" {
		t.Fatal(got)
	}
	for _, q := range []string{"IPv6", "Win11", "GetDpiForWindow", "123456789012", "查找编号 AB12345", "v1.21.1-beta1234", "API_VERSION_2025"} {
		if isSearchIdentifier(q) {
			t.Error("错误应用独立编号判定", q)
		}
	}
}

// 无关文档只匹配英文句子里的虚词或其前缀，不应借两路重复计分挤掉语义第一名。
func TestServerHybridEnglishRecall(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	target := workerItem(t, l, "调色面板", "local-image://card.png")
	for i := 0; i < 6; i++ {
		workerItem(t, l, fmt.Sprintf("Archive %d", i), "Install an app on the phone")
	}
	runWorker(t, f, semanticJobID, "scheduled")
	v := make([]float32, 768)
	v[0] = .375
	v2Exec(t, l, "UPDATE knowledge_vector_parts SET vector=? WHERE kind='document'", float32Blob(v))
	before := calls.Load()
	out, err := l.aiWorker.preview(context.Background(), ListQuery{Search: "where is the palette on a canvas"}, 20, nil)
	if err != nil || len(out.Entries) == 0 || calls.Load() != before+1 {
		t.Fatal("混合检索失败或重复请求", err)
	}
	for i, e := range out.Entries {
		if e["id"] == target {
			t.Logf("语义第一名合并后的名次 %d", i+1)
		}
	}
	if out.Entries[0]["id"] != target {
		t.Fatal("只匹配英文虚词的资料抢占首位")
	}
	for _, q := range []ListQuery{{Search: "where is the palette on a canvas", textOnly: true}, {Search: "badquery is the palette on a canvas"}} {
		text, err := l.aiWorker.preview(context.Background(), q, 20, nil)
		if err != nil || text.Mode != "text" || len(text.Entries) != 6 {
			t.Fatal("文字检索或错误降级结果发生变化", err)
		}
	}
}
