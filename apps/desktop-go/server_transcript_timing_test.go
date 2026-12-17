package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// 只用本机假接口响应，经过真实的转写、入库和检索流程。
func timedASRFixture(t *testing.T, web string) *serverFixture {
	t.Helper()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.FormValue("response_format") != "verbose_json" {
			t.Error("本地转写没有请求分段")
		}
		respondJSON(w, 200, map[string]any{"text": "先导入素材。接下来同步波形和画面。检查时间码。", "segments": []any{
			map[string]any{"start": 0, "end": 3, "text": "先导入素材。"},
			map[string]any{"start": 4.25, "end": 6.8, "text": "接下来同步波形和画面。"},
			map[string]any{"start": 7.125, "end": 9.4, "text": "检查时间码。"},
		}})
	}))
	t.Cleanup(mock.Close)
	t.Setenv(localASREnv, mock.URL+"/v1")
	return newServerFixture(t, testMasterKey, web, nil)
}

func seedTimedRecording(t *testing.T, f *serverFixture, kind, title, file string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.rt.Paths.VideosDir(), file), data, 0600); err != nil {
		t.Fatal(err)
	}
	id := v2CreateItem(t, f.rt.Lib, CreateInput{Title: optStr(title), ItemType: optStr(kind), Content: optStr("![录制](local-video://" + file + ")")})
	if res := f.postJSON("/api/rpc/media:transcribe", []any{id, map[string]any{}}, 200); res["success"] != true {
		t.Fatal("合成素材转写失败", res["error"])
	}
	return id
}

func TestServerTranscriptTimedSearch(t *testing.T) {
	f := timedASRFixture(t, "")
	l := f.rt.Lib
	id := seedTimedRecording(t, f, "audio", "编辑课程", "clip.wav", silentWav(10))
	check := func(query string, start, end int64) {
		t.Helper()
		page := f.postJSON(transcriptSearchPath, map[string]string{"search": query}, 200)
		entries := page["entries"].([]any)
		if len(entries) != 1 {
			t.Fatalf("%s 命中 %d 条", query, len(entries))
		}
		e := entries[0].(map[string]any)
		if e["id"] != id {
			t.Fatal("错误条目")
		}
		if start < 0 {
			if e["startMs"] != nil || e["endMs"] != nil {
				t.Fatal("过期时间轴仍可用")
			}
		} else if e["startMs"] != float64(start) || e["endMs"] != float64(end) {
			t.Fatalf("%s 时间错误 %v/%v", query, e["startMs"], e["endMs"])
		}
	}
	update := func(in UpdateInput) {
		t.Helper()
		if _, err := l.knowledgeUpdate(context.Background(), id, in); err != nil {
			t.Fatal(err)
		}
	}
	check("导入素材", 0, 3000)
	check("同步波形", 4250, 6800)
	check("检查时间码", 7125, 9400)
	dir := t.TempDir()
	mcp := &remoteMCPEnv{t: t, lib: l, dir: dir, h: newRemoteMCPHandler(l, dir, nil), tokens: mcpTokensFor(dir)}
	result := structured(t, mcp.call(mcp.token(scopeAll, false), "search_knowledge", map[string]any{"query": "同步波形", "mode": "transcript"}))
	entries := result["entries"].([]any)
	if len(entries) != 1 || asInt(entries[0].(map[string]any)["startMs"]) != 4250 || asInt(entries[0].(map[string]any)["endMs"]) != 6800 {
		t.Fatal("MCP 转写命中未返回相同的起止时间")
	}
	if err := l.initTranscriptIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	update(UpdateInput{Title: optStr("新标题")})
	check("同步波形", 4250, 6800)
	update(UpdateInput{Transcript: optStr("先导入素材！\n接下来，同步波形和画面。检查时间码。")})
	check("同步波形", 4250, 6800)
	update(UpdateInput{Transcript: optStr("另一种方法同步波形")})
	check("同步波形", -1, -1)
	if res := f.postJSON("/api/rpc/media:transcribe", []any{id, map[string]any{}}, 200); res["success"] != true {
		t.Fatal(res["error"])
	}
	check("同步波形", 4250, 6800)
	update(UpdateInput{Content: optStr("![新录音](local-video://other.wav)")})
	check("同步波形", -1, -1)
	if _, err := l.knowledgeUpdate(context.Background(), id, UpdateInput{
		Transcript: optStr("上一份音频的过期回调"), timing: &transcriptTiming{asset: "clip.wav"},
	}); err == nil {
		t.Fatal("媒体替换后不应写入旧回调")
	}
	check("同步波形", -1, -1)
	if v2Count(t, l, "SELECT count(*) FROM server_transcript_timeline") != 0 {
		t.Fatal("媒体变化后时间轴应失效")
	}
}

func TestServerTranscriptTimingAlignment(t *testing.T) {
	text := "说话人 1：重复。\n说话人 2：重复，结束。"
	spans := alignTranscript(text, []transcriptSegment{{"重复", 0, 880}, {"重复结束", 2450, 4000}})
	if len(spans) != 2 {
		t.Fatal("分离稿无法对齐")
	}
	data, err := json.Marshal(spans)
	if err != nil {
		t.Fatal(err)
	}
	timeline, err := readTranscriptTimeline(string(data))
	passages, count := transcriptPassages(text, "说 话 人 1 ： \x01重 复\x02 。 说 话 人 2 ： \x01重 复\x02 ， 结 束 。", timeline, 0)
	if err != nil || count != 2 || passages[1]["startMs"] != int64(2450) {
		t.Fatal("重复句应保留真实顺序", err)
	}
	if alignTranscript("词句不同", []transcriptSegment{{"词句", 0, 1250}}) != nil {
		t.Fatal("改写后的内容不得推算时间")
	}
	for _, raw := range []any{nil, []any{map[string]any{"text": "缺起点", "end": 2.0}}, []any{map[string]any{"text": "无效", "start": 3.0, "end": 2.0}}} {
		if len(readTranscriptSegments(raw)) != 0 {
			t.Fatal("无有效时间时不应跳转")
		}
	}
}
