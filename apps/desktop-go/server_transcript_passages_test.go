package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// 同一句在首段出现两次，展开后第六个片段对应文字稿的第七处标记。
func seedRepeatedPassages(t *testing.T, l *Library, kind, file string) (string, []int) {
	t.Helper()
	id := v2CreateItem(t, l, CreateInput{Title: optStr("剪辑课 · 音轨处理"), ItemType: optStr(kind), Content: optStr("![录制](local-video://" + file + ")")})
	var segments []transcriptSegment
	var offsets []int
	var text string
	for i := range 7 {
		prefix := fmt.Sprintf("🎧 第 %d 节，", i+1)
		offsets = append(offsets, utf16Len(text+prefix))
		line := prefix + "校准延迟。"
		if i == 0 {
			line += "再次校准延迟。"
		}
		line += strings.Repeat("先选择音轨，核对输入设备。\n", 16)
		text += line
		start := int64(i*1000 + 250)
		segments = append(segments, transcriptSegment{line, start, start + 700})
	}
	_, err := l.knowledgeUpdate(context.Background(), id, UpdateInput{
		Transcript: optStr(text), timing: &transcriptTiming{asset: file, cues: alignTranscript(text, segments)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return id, offsets
}

func TestServerTranscriptPassagePages(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	id, positions := seedRepeatedPassages(t, l, "video", "sample.webm")
	other := v2CreateItem(t, l, CreateInput{Title: optStr("旧稿"), ItemType: optStr("audio"), Transcript: optStr("开场校准延迟。\n🎧 再校准延迟。")})
	first := f.postJSON(transcriptSearchPath, map[string]any{"search": "校准延迟"}, 200)
	if asInt(first["total"]) != 2 {
		t.Fatalf("片段不能改变条目总数 %v", first["total"])
	}
	for _, raw := range first["entries"].([]any) {
		e := raw.(map[string]any)
		ps := e["passages"].([]any)
		switch str(e["id"]) {
		case id:
			if asInt(e["passageCount"]) != 7 || len(ps) != 5 || e["startMs"] != 250.0 || e["snippet"] != ps[0].(map[string]any)["snippet"] {
				t.Fatal("同段重复词未合并或首处信息丢失", e)
			}
			for i, passage := range ps {
				p := passage.(map[string]any)
				if asInt(p["textOffset"]) != int64(positions[i]) || asInt(p["startMs"]) != int64(i*1000+250) {
					t.Fatal("首屏位置错误", p)
				}
			}
		case other:
			if len(ps) != 2 || ps[1].(map[string]any)["startMs"] != nil || asInt(ps[1].(map[string]any)["textOffset"]) != int64(utf16Len("开场校准延迟。\n🎧 再")) {
				t.Fatal("未带时间的旧稿应只定位文字", ps)
			}
		}
	}
	req := map[string]any{"search": "校准延迟", "transcriptItemId": id, "passageOffset": 5}
	second := f.postJSON(transcriptSearchPath, req, 200)
	entries := second["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["id"] != id {
		t.Fatal("片段翻页混入其他条目")
	}
	checkLast := func(e map[string]any) {
		t.Helper()
		ps := e["passages"].([]any)
		if asInt(e["passageCount"]) != 7 || len(ps) != 2 || ps[0].(map[string]any)["startMs"] != 5250.0 ||
			asInt(ps[0].(map[string]any)["textOffset"]) != int64(positions[5]) || ps[1].(map[string]any)["endMs"] != 6950.0 {
			t.Fatal("末页定位错误", e)
		}
	}
	checkLast(entries[0].(map[string]any))
	req["scope"] = "favorites"
	if asInt(f.postJSON(transcriptSearchPath, req, 200)["total"]) != 0 {
		t.Fatal("指定条目不得绕过收藏过滤")
	}
	f.postJSON(transcriptSearchPath, map[string]any{"search": "延迟", "passageOffset": 5}, 400)
	f.postJSON(transcriptSearchPath, map[string]any{"search": "延迟", "transcriptItemId": id, "passageOffset": -1}, 400)
	dir := t.TempDir()
	mcp := &remoteMCPEnv{t: t, lib: l, dir: dir, h: newRemoteMCPHandler(l, dir, nil), tokens: mcpTokensFor(dir)}
	args := map[string]any{"mode": "transcript", "query": "校准延迟", "transcriptItemId": id, "passageOffset": 5}
	allowed := structured(t, mcp.call(mcp.token(scopeAll, false), "search_knowledge", args))
	checkLast(allowed["entries"].([]any)[0].(map[string]any))
	denied := structured(t, mcp.call(mcp.token(scopeSelected(false, "other"), false), "search_knowledge", args))
	if asInt(denied["total"]) != 0 || len(denied["entries"].([]any)) != 0 {
		t.Fatal("片段翻页绕过合集权限")
	}
	if v2Count(t, l, "SELECT COUNT(*) FROM server_ai_attempts") != 0 {
		t.Fatal("读取转写片段不应调用模型")
	}
}

// 向量命中的 matchKind 也可能是 transcript，但它只能定位索引分块。
func TestServerTranscriptHybridKeepsVectorPart(t *testing.T) {
	f, _ := vectorFixture(t)
	l := f.rt.Lib
	enableWorker(t, f, aiOptions{Native: true})
	// vectorFixture 会让这一段文字与查询向量相同，全程不发起外部请求。
	id := v2CreateItem(t, l, CreateInput{
		CollectionID: optStr("c1"), Title: optStr("课程"), Transcript: optStr("task: search result"),
	})
	runWorker(t, f, semanticJobID, "scheduled")
	mcp := remoteMCPEnv{t: t, lib: l, h: newRemoteMCPHandler(l, l.configDir, nil), tokens: mcpTokensFor(l.configDir)}
	tok := mcp.token(scopeSelected(false, "c1"), false)
	rec, ok := mcp.tokens.Resolve(tok)
	if !ok {
		t.Fatal("测试授权不存在")
	}
	f.postJSON("/api/rpc/mcp:updateTokenScope", []any{map[string]any{"id": rec.ID, "allowCloudQuery": true}}, 200)
	result := structured(t, mcp.call(tok, "search_knowledge", map[string]any{"mode": "hybrid", "query": "blue"}))
	entries := result["entries"].([]any)
	if len(entries) != 1 {
		t.Fatal("应命中测试转写向量", result)
	}
	e := entries[0].(map[string]any)
	if e["id"] != id || e["matchKind"] != "transcript" || asInt(e["partNumber"]) != 1 || e["passages"] != nil {
		t.Fatal("向量片段被当作全文命中", e)
	}
}
