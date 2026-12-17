package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"guizhi-mygo-shell/aiflow"
)

// 问答和 Web 验收共用本机假模型。只允许访问这个临时上游。
func setupAskClipModel(t *testing.T, f *serverFixture, query string, agent bool) *atomic.Bool {
	t.Helper()
	var seen atomic.Bool
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(body), "接下来同步波形和画面") {
			seen.Store(true)
		}
		if strings.Contains(string(body), "private-clip") {
			t.Error("本地资料进入问答")
		}
		answer := "根据转写稿，请核对音轨和画面 [1]。"
		if query == "正文贡献" && strings.Contains(string(body), "准备步骤") {
			seen.Store(true)
		}
		if query == "普通指南" && strings.Contains(string(body), "关联页面（可继续 read）") {
			seen.Store(true)
		}
		if query == "仅引用讲解" && strings.Contains(string(body), "笔记补充") {
			seen.Store(true)
			answer = "请参考第一节的讲解 [2]。"
		}
		if query == "声卡设置" {
			srvMustNotContain(t, "正文追问", string(body), "已废弃的驱动", "旧驱动问题", "旧驱动答案")
			if strings.Contains(string(body), "当前驱动为新版") && strings.Contains(string(body), "有效问题") {
				seen.Store(true)
			}
			answer = "使用新版驱动 [1]。"
		}
		if query == "混音" {
			payload := string(body)
			srvMustNotContain(t, "设备追问", payload, "旧问题标记", "旧回答标记", "缺版本标记")
			if !strings.Contains(payload, "有效回答标记") {
				t.Error("设备追问丢失有效历史")
			}
			if strings.Contains(payload, "更新后的音量") {
				seen.Store(true)
			}
			answer = "根据最新混音笔记 [1]，音量设置为 75%。"
		}
		if query == "校准" {
			answer = "先核对讲解 [1]，再查看画面中的设置 [2]。"
			if strings.Contains(string(body), "画面文字") && strings.Contains(string(body), "校准面板") && strings.Contains(string(body), "校准延迟") {
				seen.Store(true)
			}
		}
		if query == "校准延迟" {
			answer = "试听第一段 [1]，比较第三段 [3]，再核对第五段 [5]。"
			if strings.Contains(string(body), "第 5 节，校准延迟") && strings.Contains(string(body), "第 3 节，校准延迟") {
				seen.Store(true)
			}
		}
		if query == "首次校正" {
			payload := string(body)
			if strings.Contains(payload, "最新人工补充：音量 80%") && strings.Contains(payload, "优先人工补充") {
				seen.Store(true)
			}
			srvMustNotContain(t, "问答模型请求", payload, "音量 70%", "音量 75%", "正文贡献", "准备步骤", "local-video://")
			answer = "按最新人工补充，音量为 80% [1]。"
		}
		if query == "播客" {
			answer = "按你的人工补充，录制播客前应把输入音量调到 75%。原回答中的 70% 有误 [1]。"
			payload := string(body)
			srvMustNotContain(t, "追问请求", payload, "过期问题标记", "过期答案标记", "窗口外标记", "已清除标记")
			if !strings.Contains(payload, "新鲜历史标记") {
				t.Error("有效历史未送达")
			}
			if strings.Contains(payload, "优先人工补充") && strings.Contains(payload, "人工补充：播客试音") && strings.Contains(payload, "70%") && strings.Contains(payload, "75%") && strings.Contains(payload, "原 AI 回答") {
				seen.Store(true)
			}
			if strings.Contains(payload, "cHJpdmF0ZS1jbGlw") || strings.Contains(payload, "local-video://") {
				t.Error("笔记问答发送了图片或附件引用")
			}
		}
		if agent {
			switch calls.Add(1) {
			case 1:
				answer = `{"action":"search","query":"` + query + `"}`
			case 2:
				answer = `{"action":"read","target":1}`
			default:
				answer = `{"action":"answer","text":"` + answer + `"}`
			}
		}
		if strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": answer}, "finish_reason": "stop"}}})
			io.WriteString(w, "data: "+string(b)+"\n\ndata: [DONE]\n\n")
			return
		}
		respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}, "finish_reason": "stop"}}})
	}))
	t.Cleanup(mock.Close)
	for _, ch := range []string{chAIHTTPRequest, chAIHTTPStream} {
		handler := f.rt.Bridge.handlers[ch]
		f.rt.Bridge.handlers[ch] = func(ctx context.Context, args []json.RawMessage) (any, error) {
			if !strings.HasPrefix(decodeAIRequest(args).URL, mock.URL+"/") {
				return nil, errAIRestricted
			}
			return handler(ctx, args)
		}
	}
	config := workerSettings(mock.URL+"/v1", false)
	config["backgroundTasksEnabled"] = false
	config["modelRouteDefaults"] = map[string]any{"mainText": "m1", "qa": "m1"}
	f.postJSON("/api/rpc/settings:set", []any{config}, 200)
	return &seen
}

func TestServerAskBodyHistory(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	id := v2CreateItem(t, l, CreateInput{Title: optStr("录音 🎙️"), Content: optStr("混音 <A> & \"B\"\n音量为 75%"), UserNote: optStr("批注")})
	v2Exec(t, l, "UPDATE knowledge_items SET transcript=?,updated_at=42 WHERE id=?", "口播", id)
	const version = "body:687a60f8c20f3c9176f8cd3146d9fef17755a64003cde8ebeabae63c3e98f783"
	body := askHistoryCitation{Kind: "item", ID: id, SourceVersion: version}
	legacy := askHistoryCitation{Kind: "item", ID: id, SourceVersion: "42"}
	const path = "/api/ask/source-status"
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "mobile"}, 201)
	if got := srvStatus(f.do("POST", path, str(device["token"]), strings.NewReader("[]"), "Content-Type", "application/json")); got != 403 {
		t.Fatalf("设备访问历史状态接口 %d", got)
	}
	f.postJSON(path, []askHistoryCitation{{Kind: "web"}}, 400)
	f.postJSON(path, make([]askHistoryCitation, 101), 400)
	checkSources := func(want string) {
		t.Helper()
		resp := f.postJSONRaw(path, []askHistoryCitation{body, legacy, {Kind: "item", ID: id}, {Kind: "wiki", ID: id}})
		if got := strings.TrimSpace(srvBody(t, resp)); got != want || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatalf("来源状态 %s，期望 %s", got, want)
		}
	}
	zero := int64(0)
	timed := askHistoryCitation{Kind: "item", ID: id, StartMS: &zero, SourceVersion: "transcript:d1744a9035740431ecd9a3a6f634053cc6d8186aaa49acd813b075b2481043ff"}
	check := func(want string) {
		t.Helper()
		resp := f.postJSONRaw("/api/ask/history", []serverAskHistoryTurn{
			{Citations: []askHistoryCitation{body, timed}},
			{Citations: []askHistoryCitation{legacy}},
			{Citations: []askHistoryCitation{{Kind: "item", ID: id}}},
		})
		if got := strings.TrimSpace(srvBody(t, resp)); got != want {
			t.Fatalf("正文历史核对 %s，期望 %s", got, want)
		}
	}
	check("[false,false,true]")
	checkSources(`["current","current","unknown","unavailable"]`)
	v2Exec(t, l, "UPDATE knowledge_items SET is_favorite=1,is_pinned=1,status='archived',updated_at=43 WHERE id=?", id)
	check("[false,true,true]")
	checkSources(`["current","changed","unknown","unavailable"]`)
	for _, field := range []string{"title", "content", "transcript", "user_note"} {
		v2Exec(t, l, "UPDATE knowledge_items SET "+field+"="+field+"||'改' WHERE id=?", id)
		check("[true,true,true]")
		checkSources(`["changed","changed","unknown","unavailable"]`)
		v2Exec(t, l, "UPDATE knowledge_items SET "+field+"=substr("+field+",1,length("+field+")-1) WHERE id=?", id)
		check("[false,true,true]")
	}
	v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=44 WHERE id=?", id)
	check("[true,true,true]")
	checkSources(`["unavailable","unavailable","unavailable","unavailable"]`)
	v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=NULL WHERE id=?", id)
	if err := l.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	check("[true,true,true]")
	checkSources(`["unavailable","unavailable","unavailable","unavailable"]`)
}

func TestServerAskDeviceBodyHistory(t *testing.T) {
	for _, agent := range []bool{false, true} {
		f := newServerFixture(t, testMasterKey, "", nil)
		device := f.postJSON("/api/auth/tokens", map[string]string{"name": "mobile"}, 201)
		id := v2CreateItem(t, f.rt.Lib, CreateInput{Title: optStr("声卡设置"), Content: optStr("已废弃的驱动")})
		old := askHistoryCitation{Kind: "item", ID: id, SourceVersion: askBodyVersion("声卡设置", "已废弃的驱动", "", "")}
		if _, err := f.rt.Lib.knowledgeUpdate(context.Background(), id, UpdateInput{Content: optStr("当前驱动为新版")}); err != nil {
			t.Fatal(err)
		}
		seen := setupAskClipModel(t, f, "声卡设置", agent)
		req, err := json.Marshal(serverAskRequest{Question: "声卡设置", History: []serverAskHistoryTurn{
			{Question: "有效问题", Answer: "继续"},
			{Question: "旧驱动问题", Answer: "旧驱动答案", Citations: []askHistoryCitation{old}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		resp := f.decode(f.do("POST", "/api/ask", str(device["token"]), strings.NewReader(string(req)), "Content-Type", "application/json"), 200)
		if warnings, ok := resp["warnings"].([]any); !ok || len(warnings) != 1 || warnings[0] != askHistoryWarning || !seen.Load() || resp["usedFallback"] != !agent {
			t.Fatal("追问未替换旧正文或未保留有效历史", resp)
		}
		cite := resp["citations"].([]any)[0].(map[string]any)
		if cite["id"] != id || cite["sourceVersion"] != askBodyVersion("声卡设置", "当前驱动为新版", "", "") {
			t.Fatal("新引用缺少实际阅读的正文版本", cite)
		}
	}
}

func TestServerAskDeviceWikiHistory(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "mobile"}, 201)
	v2Exec(t, f.rt.Lib, `INSERT INTO wiki_pages (id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at)
 VALUES ('w1','混音','混音','concept','混音参数','更新后的音量为 75%',1,1,43)`)
	for _, stmt := range wikiFtsStmts("w1", "混音", "混音参数", "更新后的音量为 75%") {
		v2Exec(t, f.rt.Lib, stmt.SQL, stmt.Args...)
	}
	seen := setupAskClipModel(t, f, "混音", true)
	// 与移动端相同，仅回传 Wiki 标识与版本。旧版本和缺失版本都应在首个模型请求前排除。
	body := strings.NewReader(`{"question":"继续核对混音","history":[
		{"question":"旧问题标记","answer":"旧回答标记","citations":[{"kind":"wiki","id":"w1","sourceVersion":"42"}]},
		{"question":"上次核对","answer":"有效回答标记","citations":[{"kind":"wiki","id":"w1","sourceVersion":"43"}]},
		{"question":"旧版记录","answer":"缺版本标记","citations":[{"kind":"wiki","id":"w1"}]}
	]}`)
	resp := f.decode(f.do("POST", "/api/ask", str(device["token"]), body, "Content-Type", "application/json"), 200)
	if warnings, ok := resp["warnings"].([]any); !ok || len(warnings) != 1 || warnings[0] != askHistoryWarning {
		t.Fatal("设备追问未提示排除旧记录", resp)
	}
	cites := resp["citations"].([]any)
	if !seen.Load() || len(cites) != 1 {
		t.Fatal("设备未引用最新 Wiki", resp)
	}
	c := cites[0].(map[string]any)
	if c["kind"] != "wiki" || c["id"] != "w1" || c["sourceVersion"] != "43" {
		t.Fatal("缺少下轮追问所需的 Wiki 版本", c)
	}
}

func TestServerAskLegacyHistory(t *testing.T) {
	raw, err := os.ReadFile("testdata/ask-note-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Text, Version, Correction, Status string
		ItemID                                  *string
		Local                                   bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		note := askNoteState{ItemID: "video", Version: "new", Correction: tc.Correction, Local: tc.Local}
		if tc.ItemID != nil {
			note.ItemID = *tc.ItemID
		}
		c := askHistoryCitation{ID: "video", Snippet: tc.Text, NoteVersion: tc.Version}
		if c.matchesNote(note) != (tc.Status == "current") {
			t.Errorf("%s 与 Web 预期 %s 不符", tc.Name, tc.Status)
		}
	}
}

func TestServerAskVideoNotes(t *testing.T) {
	for _, agent := range []bool{false, true} {
		f := newServerFixture(t, testMasterKey, "", nil)
		ctx, l := context.Background(), f.rt.Lib
		id := v2CreateItem(t, l, CreateInput{ItemType: optStr("video"), Title: optStr("演示"), Content: optStr("private-clip [录像](local-video://test.webm)")})
		version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
		n := frameNote{ItemID: id, UpdatedAt: version, Model: "mock", Question: "录音设置变化？", Answer: "音量调到 70%。",
			Frames: []noteFrame{{StartMS: 1250, Image: []byte("private-clip")}, {StartMS: 4050, Image: []byte("private-clip")}}}
		noteID := f.postJSON(askFramePath+"/notes", map[string]any{"itemId": id, "updatedAt": version, "model": n.Model,
			"question": n.Question, "answer": n.Answer, "frames": n.Frames, "proof": f.hs.frameNoteProof(n.fingerprint())}, 200)["id"]
		edit := map[string]any{"itemId": id, "noteId": noteID, "updatedAt": version, "expectedText": "", "text": "播客试音，音量是 75%。"}
		f.postJSON(askFramePath+"/notes/correction", edit, 200)
		seen := setupAskClipModel(t, f, "播客", agent)
		for _, opts := range []askSources{{}, {IncludeScreen: true}} {
			if clips, err := l.askPassages(ctx, "播客", "", opts); err != nil || len(clips) != 0 {
				t.Fatal("默认或只选画面时发送了笔记", err)
			}
		}
		req := map[string]any{"question": "播客", "includeFrameNotes": true, "history": []any{
			map[string]any{"question": "窗口外标记", "answer": "不回填"},
			map[string]any{"question": "播客", "answer": "新鲜历史标记", "citations": []any{map[string]any{"kind": "item", "id": id, "noteId": noteID, "noteVersion": materialHash(str(edit["text"]))}}},
			map[string]any{"question": "已清除标记", "answer": "不应回传", "citations": []any{map[string]any{"cleared": true}}},
			map[string]any{"question": "过期问题标记", "answer": "过期答案标记", "citations": []any{map[string]any{"kind": "item", "id": id, "noteId": noteID, "noteVersion": "old"}}},
		}}
		device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
		if srvStatus(f.do("POST", "/api/ask", str(device["token"]), strings.NewReader(`{"question":"播客","includeFrameNotes":true}`), "Content-Type", "application/json")) != 403 {
			t.Fatal("设备可请求笔记")
		}
		res := f.postJSON("/api/ask", req, 200)
		if warnings, ok := res["warnings"].([]any); !ok || len(warnings) != 1 || warnings[0] != askHistoryWarning {
			t.Fatal("缺少追问排除提示", res)
		}
		cites := res["citations"].([]any)
		if !seen.Load() || len(cites) != 1 || res["usedFallback"] != !agent {
			t.Fatalf("缺少人工补充或引用 agent=%v %v", agent, res)
		}
		c := cites[0].(map[string]any)
		if c["noteId"] != noteID || c["noteScoped"] != true || c["id"] != id || c["startMs"] != 1250.0 || c["endMs"] != 4050.0 || c["screen"] != nil || !strings.Contains(str(c["snippet"]), "人工补充") {
			t.Fatal("笔记引用错误", c)
		}
		const historyPath = "/api/ask/history?includeFrameNotes=true"
		for path, body := range map[string]string{
			historyPath: "[]",
			"/api/ask":  `{"question":"播客","history":[{"citations":[{"noteId":1}]}]}`,
		} {
			if srvStatus(f.do("POST", path, str(device["token"]), strings.NewReader(body), "Content-Type", "application/json")) != 403 {
				t.Fatal("设备可核对历史笔记", path)
			}
		}
		f.postJSON(historyPath, []any{nil, nil, nil, nil}, 400)
		checkHistory := func(want string) {
			t.Helper()
			resp := f.postJSONRaw(historyPath, []any{
				map[string]any{"citations": cites},
				map[string]any{"citations": []any{c, map[string]any{"cleared": true}}},
				map[string]any{},
			})
			if got := strings.TrimSpace(srvBody(t, resp)); got != want || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
				t.Fatal("追问核对结果不符", got, want)
			}
		}
		checkHistory("[false,true,false]")
		const statusPath = "/api/ask/note-status"
		if srvStatus(f.do("POST", statusPath, str(device["token"]), strings.NewReader("{}"), "Content-Type", "application/json")) != 403 {
			t.Fatal("设备可核对历史笔记")
		}
		refs := []map[string]any{{"itemId": id, "noteId": noteID}}
		status := func() map[string]any {
			t.Helper()
			payload := f.postJSON(statusPath, map[string]any{"refs": refs}, 200)
			if len(payload) == 0 {
				return nil
			}
			return payload[fmt.Sprint(noteID)].(map[string]any)
		}
		old := status()
		if old["version"] != c["noteVersion"] || str(c["noteVersion"]) == "" || old["correction"] != edit["text"] || old["local"] != false || len(old) != 4 {
			t.Fatal("回答未绑定补充版本", old, c)
		}
		if out := f.postJSON(statusPath, map[string]any{"refs": []map[string]any{{"itemId": "another", "noteId": noteID}}}, 200); len(out) != 0 {
			t.Fatal("引用跨条目")
		}
		review := map[string]any{"refs": refs, "expectedVersion": old["version"]}
		itemNow := f.postJSON(statusPath, review, 200)
		clip := itemNow["clips"].([]any)[0].(map[string]any)
		if clip["position"].(map[string]any)["noteVersion"] != old["version"] || !strings.Contains(str(clip["snippet"]), "75%") || itemNow["content"] != "" {
			t.Fatal("复核材料不符", itemNow)
		}
		srvMustNotContain(t, "复核", fmt.Sprint(itemNow), "private-clip", "local-video://", "cHJpdmF0ZS1jbGlw")
		deps := aiflow.QADeps{
			SearchItems: func(context.Context, string, int) ([]aiflow.SearchHit, error) { return nil, nil },
			ReadItem: func(context.Context, string) (*aiflow.QAItemContent, error) {
				return &aiflow.QAItemContent{UpdatedAt: &version, Content: "private-clip"}, nil
			},
		}
		opts := askSources{IncludeFrameNotes: true}
		(&serverQAStore{lib: l}).withAskPassages(&deps, opts)
		if hits, err := deps.SearchItems(ctx, "播客", 5); err != nil || len(hits) != 1 {
			t.Fatal("笔记未命中", err)
		}
		edit["expectedText"], edit["text"] = edit["text"], "播客复核"
		f.postJSON(askFramePath+"/notes/correction", edit, 200)
		checkHistory("[true,true,false]")
		if now := status(); now["version"] == old["version"] || now["correction"] != edit["text"] {
			t.Fatal("未识别补充变化", now)
		}
		f.postJSON(statusPath, review, 409)
		review["expectedVersion"] = status()["version"]
		if item, err := deps.ReadItem(ctx, id); err != nil || item == nil || len(item.Clips) != 1 || !strings.Contains(item.Clips[0].Snippet, "播客复核") || item.Content != "" {
			t.Fatal("未复核纠错或包含其他正文", err)
		}
		if _, err := l.db.Execute(ctx, "UPDATE knowledge_items SET content='[录像](local-video://new.webm)' WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		c["noteVersion"] = review["expectedVersion"]
		checkHistory("[true,true,false]")
		if status() != nil {
			t.Fatal("换附件后仍有可用引用")
		}
		f.postJSON(statusPath, review, 409)
		if item, err := deps.ReadItem(ctx, id); err != nil || item != nil {
			t.Fatal("已换附件，仍引用旧画面", err)
		}
		if _, err := l.db.Execute(ctx, "UPDATE knowledge_items SET content='[录像](local-video://test.webm)' WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
			t.Fatal(err)
		}
		checkHistory("[true,true,false]")
		if status()["local"] != true {
			t.Fatal("仅本地状态不符")
		}
		f.postJSON(statusPath, review, 403)
		if clips, err := l.askPassages(ctx, "播客", id, opts); err != nil || len(clips) != 0 {
			t.Fatal("仅本地笔记越界", err)
		}
		if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "inherit"}); err != nil {
			t.Fatal(err)
		}
		checkHistory("[false,true,false]")
		f.postJSON(statusPath, review, 200)
	}
}

func TestServerAskNoteConsent(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", "clip.webm")
	version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
	n := frameNote{ItemID: id, UpdatedAt: version, Model: "mock", Question: "校准延迟", Answer: "笔记补充", Frames: []noteFrame{{StartMS: 250, Image: []byte{1}}}}
	noteID := f.postJSON(askFramePath+"/notes", map[string]any{"itemId": id, "updatedAt": version, "model": n.Model, "question": n.Question, "answer": n.Answer, "frames": n.Frames, "proof": f.hs.frameNoteProof(n.fingerprint())}, 200)["id"]
	seen := setupAskClipModel(t, f, "仅引用讲解", false)
	note := map[string]any{"kind": "item", "id": id, "noteId": noteID, "noteVersion": materialHash("")}
	history := []any{map[string]any{"question": "private-clip旧问题", "answer": "private-clip旧答案", "citations": []any{note}}}
	if got := strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/ask/history", history))); got != "[true]" {
		t.Fatal("未授权时仍允许复用笔记", got)
	}
	next := f.postJSON("/api/ask", map[string]any{"question": "校准延迟", "history": history}, 200)
	if warnings, ok := next["warnings"].([]any); !ok || len(warnings) != 1 || warnings[0] != askHistoryWarning {
		t.Fatal("未勾选时未跳过仍有效的旧笔记")
	}
	if seen.Load() || next["citations"].([]any)[0].(map[string]any)["noteScoped"] != nil {
		t.Fatal("被跳过的笔记不应限制新回答")
	}
	// 只有历史里有笔记，当前检索仅匹配转写。不能借新回答把笔记带入未授权的下一轮。
	history = []any{map[string]any{"question": "之前", "answer": "已核对", "citations": []any{note}}}
	again := f.postJSON("/api/ask", map[string]any{"question": "第 5 节", "includeFrameNotes": true, "history": history}, 200)
	cites := again["citations"].([]any)
	if seen.Load() || len(cites) == 0 || again["warnings"] != nil {
		t.Fatal("应只复用核对通过的笔记历史并检索讲解")
	}
	for _, raw := range cites {
		c := raw.(map[string]any)
		if c["noteScoped"] != true || c["noteId"] != nil {
			t.Fatal("间接使用笔记时应保留原定位并标记整轮", c)
		}
	}
	indirect := []any{map[string]any{"question": "private-clip间接问题", "answer": "private-clip间接结论", "citations": cites}}
	for _, path := range []string{"/api/ask/history", "/api/ask/history?includeFrameNotes=true"} {
		if got := strings.TrimSpace(srvBody(t, f.postJSONRaw(path, indirect))); got != "[true]" {
			t.Fatal("间接使用笔记的旧回答无法核对", got)
		}
	}
	// 新检索确实读到笔记，但模型只引用了第二条讲解。
	mixed := f.postJSON("/api/ask", map[string]any{"question": "校准延迟", "includeFrameNotes": true, "history": indirect}, 200)
	voice := mixed["citations"].([]any)[0].(map[string]any)
	if !seen.Load() || voice["noteScoped"] != true || voice["noteId"] != nil || voice["ordinal"] != 2.0 {
		t.Fatal("未引用的笔记也应限制整轮", voice)
	}
}

func TestServerAskVideoNotesCombined(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l, ctx := f.rt.Lib, context.Background()
	id, _ := seedRepeatedPassages(t, l, "video", "clip.webm")
	version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
	if err := l.saveScreenText(ctx, id, version, 250, screenText{StartMS: 250, Text: "校准面板"}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		n := frameNote{ItemID: id, UpdatedAt: version, Model: "mock", Question: fmt.Sprintf("校准步骤 %d", i), Answer: "核对输入", Frames: []noteFrame{{StartMS: 250, Image: []byte{1}}}}
		noteID := f.postJSON(askFramePath+"/notes", map[string]any{"itemId": id, "updatedAt": version, "model": n.Model, "question": n.Question, "answer": n.Answer, "frames": n.Frames, "proof": f.hs.frameNoteProof(n.fingerprint())}, 200)["id"]
		if i == 1 {
			f.postJSON(askFramePath+"/notes/correction", map[string]any{"itemId": id, "noteId": noteID, "updatedAt": version, "expectedText": "", "text": "先校准设备"}, 200)
		}
	}
	hits, err := l.askPassages(ctx, "校准", id, askSources{IncludeScreen: true, IncludeFrameNotes: true})
	if err != nil || len(hits) != 1 {
		t.Fatal("未按视频聚合", err)
	}
	clips := hits[0].clips()
	if len(clips) != 5 || !strings.Contains(clips[0].Snippet, "先校准设备") || clips[0].Position.EndMS != 250 ||
		clips[1].Position.Label() != "转写原句" || !clips[2].Position.Screen || clips[3].Position.NoteID == 0 || clips[3].Position.NoteID == clips[0].Position.NoteID {
		t.Fatal("同一时刻的笔记、转写和画面证据应分别保留，人工补充优先", clips)
	}
}

func TestServerAskTimedCitation(t *testing.T) {
	for _, agent := range []bool{false, true} {
		f := timedASRFixture(t, "")
		id := seedTimedRecording(t, f, "audio", "课程", "clip.wav", silentWav(10))
		seen := setupAskClipModel(t, f, "同步波形", agent)
		res := f.postJSON("/api/ask", map[string]any{"question": "同步波形"}, 200)
		citations := res["citations"].([]any)
		if len(citations) != 1 || !seen.Load() || res["usedFallback"] != !agent {
			t.Fatalf("问答未读取原句 agent=%v %v", agent, res)
		}
		c := citations[0].(map[string]any)
		if c["id"] != id || c["startMs"] != 4250.0 || c["endMs"] != 6800.0 || c["snippet"] != "接下来同步波形和画面。" || c["matchText"] != "同步波形" || c["textOffset"] != float64(utf16Len("先导入素材。接下来")) {
			t.Fatal("引用位置错误", c)
		}
	}
}

func TestServerAskTranscriptHistory(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	id := v2CreateItem(t, l, CreateInput{Title: optStr("教程"), Content: optStr("原文")})
	const transcript = "讲解 🎙️\n校准"
	const version = "transcript:7f7af4cddd13a4f61c42a7c6b2282f20d09bdc1627a6228d29ae44ddd0502065"
	v2Exec(t, l, "UPDATE knowledge_items SET transcript=?,updated_at=42 WHERE id=?", transcript, id)
	zero := int64(0)
	timed := askHistoryCitation{Kind: "item", ID: id, StartMS: &zero, SourceVersion: version}
	ref := askHistoryCitation{Kind: "item", ID: id, SourceVersion: version}
	old := askHistoryCitation{Kind: "item", ID: id, StartMS: &zero, SourceVersion: "42"}
	body := askHistoryCitation{Kind: "item", ID: id, SourceVersion: askBodyVersion("教程", "原文", transcript, "")}
	check := func(status, skip string) {
		t.Helper()
		r := f.postJSONRaw("/api/ask/source-status", []askHistoryCitation{timed, ref, old, body})
		if got := strings.TrimSpace(srvBody(t, r)); got != status {
			t.Fatalf("时间引用状态 %s，期望 %s", got, status)
		}
		r = f.postJSONRaw("/api/ask/history", []serverAskHistoryTurn{
			{Citations: []askHistoryCitation{timed, ref}},
			{Citations: []askHistoryCitation{old}},
			{Citations: []askHistoryCitation{body, timed}},
		})
		if got := strings.TrimSpace(srvBody(t, r)); got != skip {
			t.Fatalf("时间引用追问 %s，期望 %s", got, skip)
		}
	}
	check(`["current","current","unknown","current"]`, "[false,true,false]")
	v2Exec(t, l, "UPDATE knowledge_items SET is_favorite=1,is_pinned=1,updated_at=43,user_note='批注' WHERE id=?", id)
	check(`["current","current","unknown","changed"]`, "[false,true,true]")
	v2Exec(t, l, "UPDATE knowledge_items SET transcript='校正' WHERE id=?", id)
	check(`["changed","changed","unknown","changed"]`, "[true,true,true]")
	v2Exec(t, l, "UPDATE knowledge_items SET transcript=?,user_note='' WHERE id=?", transcript, id)
	check(`["current","current","unknown","current"]`, "[false,true,false]")
	v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=44 WHERE id=?", id)
	check(`["unavailable","unavailable","unavailable","unavailable"]`, "[true,true,true]")
	v2Exec(t, l, "UPDATE knowledge_items SET deleted_at=NULL WHERE id=?", id)
	if err := l.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	check(`["unavailable","unavailable","unavailable","unavailable"]`, "[true,true,true]")
}

func TestServerAskCorrectedTranscript(t *testing.T) {
	for _, agent := range []bool{false, true} {
		f := timedASRFixture(t, "")
		id := seedTimedRecording(t, f, "audio", "课程", "clip.wav", silentWav(10))
		setupAskClipModel(t, f, "同步波形", agent)
		first := f.postJSON("/api/ask", map[string]any{"question": "同步波形"}, 200)
		cite := first["citations"].([]any)[0].(map[string]any)
		if cite["startMs"] != 4250.0 || !strings.HasPrefix(str(cite["sourceVersion"]), "transcript:") {
			t.Fatal("缺少读取时的转写版本或时间引用")
		}
		history := []any{map[string]any{"question": "private-clip旧问题", "answer": "private-clip旧答案", "citations": first["citations"]}}
		if got := strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/ask/history", history))); got != "[false]" {
			t.Fatal("未改动的时间引用被误排除")
		}
		if _, err := f.rt.Lib.knowledgeUpdate(context.Background(), id, UpdateInput{
			Title: optStr("同步波形课程"), Transcript: optStr("接下来同步波形的新版测试内容。"),
		}); err != nil {
			t.Fatal(err)
		}
		next := f.postJSON("/api/ask", map[string]any{"question": "同步波形课程", "history": history}, 200)
		if warnings, ok := next["warnings"].([]any); !ok || len(warnings) != 1 || warnings[0] != askHistoryWarning {
			t.Fatal("未提示跳过旧转写问答")
		}
		if !strings.Contains(str(next["citations"].([]any)[0].(map[string]any)["snippet"]), "新版测试内容") {
			t.Fatal("未使用当前转写")
		}
	}
}

func TestServerAskArticleTimedClip(t *testing.T) {
	f := timedASRFixture(t, "")
	id := seedTimedRecording(t, f, "audio", "课程", "clip.wav", silentWav(10))
	setupAskClipModel(t, f, "同步波形", false)
	res := f.postJSON("/api/ask", map[string]any{"question": "同步波形", "mode": "article", "view": "transcript", "itemId": id}, 200)
	citations := res["citations"].([]any)
	if len(citations) < 2 || !strings.Contains(str(citations[1].(map[string]any)["snippet"]), "导入素材") {
		t.Fatal("必须保留文字稿上下文", citations)
	}
	clip := citations[0].(map[string]any)
	if clip["snippet"] != "接下来同步波形和画面。" || clip["startMs"] != 4250.0 || clip["textOffset"] != float64(utf16Len("先导入素材。接下来")) {
		t.Fatal("文字稿提问缺少独立的时间引用", clip)
	}
}

func TestServerAskMultipleClips(t *testing.T) {
	for _, mode := range []string{"agent", "fallback", "article"} {
		t.Run(mode, func(t *testing.T) {
			f := newServerFixture(t, testMasterKey, "", nil)
			id, offsets := seedRepeatedPassages(t, f.rt.Lib, "video", "sample.webm")
			seen := setupAskClipModel(t, f, "校准延迟", mode == "agent")
			req := map[string]any{"question": "校准延迟"}
			if mode == "article" {
				req["mode"], req["view"], req["itemId"] = "article", "transcript", id
			}
			res := f.postJSON("/api/ask", req, 200)
			citations := res["citations"].([]any)
			want := []int{1, 3, 5}
			if mode == "article" {
				want = []int{1, 2, 3, 4, 5}
				if len(citations) < 6 || citations[5].(map[string]any)["startMs"] != nil ||
					!strings.Contains(str(citations[5].(map[string]any)["snippet"]), "第 7 节") {
					t.Fatal("应保留无时间标记的文字稿上下文")
				}
			} else if len(citations) != len(want) || res["usedFallback"] != (mode == "fallback") {
				t.Fatal("全库问答应仅返回实际引用的三个片段", len(citations), res["usedFallback"])
			}
			if !seen.Load() {
				t.Fatal("模型未同时读到第三段和第五段")
			}
			for i, n := range want {
				c := citations[i].(map[string]any)
				if c["id"] != id || asInt(c["ordinal"]) != int64(n) ||
					c["snippet"] != fmt.Sprintf("🎧 第 %d 节，校准延迟。", n) ||
					asInt(c["startMs"]) != int64((n-1)*1000+250) || asInt(c["textOffset"]) != int64(offsets[n-1]) {
					t.Fatalf("第 %d 段引用错位 %v", n, c)
				}
			}
		})
	}
}

func TestScreenAskCombined(t *testing.T) {
	for _, mode := range []string{"agent", "fallback", "article"} {
		t.Run(mode, func(t *testing.T) {
			f := newServerFixture(t, testMasterKey, "", nil)
			id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", "clip.webm")
			version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
			if err := f.rt.Lib.saveScreenText(context.Background(), id, version, 250, screenText{StartMS: 250, Text: "校准 private-clip"}); err != nil {
				t.Fatal(err)
			}
			f.postJSON(correctScreenPath, map[string]any{"itemId": id, "updatedAt": version, "anchorMs": 250, "startMs": 250, "expectedText": "校准 private-clip", "text": "校准面板"}, 200)
			seen := setupAskClipModel(t, f, "校准", mode == "agent")
			req := map[string]any{"question": "校准", "includeScreen": true}
			if mode == "article" {
				req["mode"], req["view"], req["itemId"] = "article", "transcript", id
			}
			res := f.postJSON("/api/ask", req, 200)
			cites := res["citations"].([]any)
			if !seen.Load() || len(cites) < 2 {
				t.Fatal("缺少混合引用", res)
			}
			voice, frame := cites[0].(map[string]any), cites[1].(map[string]any)
			if voice["screen"] != nil || frame["screen"] != true || frame["snippet"] != "校准面板" || frame["startMs"] != 250.0 || voice["startMs"] != frame["startMs"] || frame["ordinal"] != 2.0 || frame["matchText"] != "" {
				t.Fatal("同一时间的画面与讲解应独立引用", voice, frame)
			}
		})
	}
}

func TestScreenAskHistory(t *testing.T) {
	for _, agent := range []bool{false, true} {
		f := newServerFixture(t, testMasterKey, "", nil)
		id, _ := seedRepeatedPassages(t, f.rt.Lib, "video", "clip.webm")
		version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
		if err := f.rt.Lib.saveScreenText(context.Background(), id, version, 250, screenText{StartMS: 250, Text: "校准延迟面板"}); err != nil {
			t.Fatal(err)
		}
		// 画面是第 2 条证据，模型只引用了第 1、3、5 条讲解。
		setupAskClipModel(t, f, "校准延迟", agent)
		res := f.postJSON("/api/ask", map[string]any{"question": "校准延迟", "includeScreen": true}, 200)
		cites := res["citations"].([]any)
		if len(cites) != 3 || res["usedFallback"] != !agent {
			t.Fatal("未返回预期的三个讲解引用")
		}
		for _, raw := range cites {
			c := raw.(map[string]any)
			if c["screen"] != nil || c["screenScoped"] != true {
				t.Fatal("应保留讲解定位并标记整轮使用了画面文字")
			}
		}
		// 旧客户端回传的零秒画面引用没有整轮标记，仍要排除。
		voice := map[string]any{"kind": "item", "id": id, "startMs": 0, "sourceVersion": cites[0].(map[string]any)["sourceVersion"]}
		screen := map[string]any{"kind": "item", "id": id, "startMs": 0, "screen": true}
		history := []any{
			map[string]any{"question": "有效", "answer": "讲解", "citations": []any{voice}},
			map[string]any{"question": "private-clip旧问题", "answer": "private-clip旧答案", "citations": []any{voice, screen}},
			map[string]any{"question": "private-clip新问题", "answer": "private-clip新答案", "citations": cites},
		}
		if got := strings.TrimSpace(srvBody(t, f.postJSONRaw("/api/ask/history", history))); got != "[false,true,true]" {
			t.Fatal("画面历史判定错误", got)
		}
		for _, enabled := range []bool{false, true} {
			next := f.postJSON("/api/ask", map[string]any{"question": "校准延迟", "history": history, "includeScreen": enabled}, 200)
			if warnings, ok := next["warnings"].([]any); !ok || len(warnings) != 1 || warnings[0] != askHistoryWarning {
				t.Fatal("未提示跳过画面历史", next["warnings"])
			}
			if !enabled && next["citations"].([]any)[0].(map[string]any)["screenScoped"] != nil {
				t.Fatal("普通追问不应继承画面授权")
			}
		}
	}
}

func TestScreenAskCorrectionBeforeRead(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l, ctx := f.rt.Lib, context.Background()
	id, _ := seedRepeatedPassages(t, l, "video", "clip.webm")
	version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
	if err := l.saveScreenText(ctx, id, version, 950, screenText{StartMS: 950, Text: "Docker old"}); err != nil {
		t.Fatal(err)
	}
	transcript := "其他讲解"
	deps := aiflow.QADeps{
		SearchItems: func(context.Context, string, int) ([]aiflow.SearchHit, error) { return nil, nil },
		ReadItem: func(context.Context, string) (*aiflow.QAItemContent, error) {
			return &aiflow.QAItemContent{UpdatedAt: &version, Content: "其他正文", Transcript: &transcript}, nil
		},
	}
	store := &serverQAStore{lib: l}
	store.withAskPassages(&deps, askSources{IncludeScreen: true})
	if _, err := deps.SearchItems(ctx, "校准延迟", 5); err != nil || store.screenMatched {
		t.Fatal("仅勾选但未命中画面时应保留普通历史", err)
	}
	hits, err := deps.SearchItems(ctx, "Docker", 5)
	if err != nil || len(hits) != 1 || hits[0].Snippet != "Docker old" || !store.screenMatched {
		t.Fatal("画面未召回", err, hits)
	}
	req := map[string]any{"itemId": id, "updatedAt": version, "anchorMs": 950, "startMs": 950, "expectedText": "Docker old", "text": "Docker new"}
	f.postJSON(correctScreenPath, req, 200)
	item, err := deps.ReadItem(ctx, id)
	if err != nil || item == nil || len(item.Clips) != 1 || item.Clips[0].Snippet != "Docker new" || item.Transcript != nil || item.Content != "" {
		t.Fatal("未复核校正结果或多读了正文", err, item)
	}
	req["expectedText"], req["text"] = "Docker new", "无关内容"
	f.postJSON(correctScreenPath, req, 200)
	if item, err = deps.ReadItem(ctx, id); err != nil || item != nil {
		t.Fatal("命中失效后不应读取整篇", err, item)
	}
}

func TestScreenAskScope(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l, ctx := f.rt.Lib, context.Background()
	id, _ := seedRepeatedPassages(t, l, "video", "clip.webm")
	version := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
	if err := l.saveScreenText(ctx, id, version, 950, screenText{StartMS: 950, Text: "Docker Desktop"}); err != nil {
		t.Fatal(err)
	}
	clips, err := l.askPassages(ctx, "Docker", "", askSources{})
	if err != nil || len(clips) != 0 {
		t.Fatal("默认不应读取画面", err, clips)
	}
	clips, err = l.askPassages(ctx, "Docker", "", askSources{IncludeScreen: true})
	if err != nil || len(clips) != 1 || !clips[0].Position.Screen || clips[0].Position.StartMS != 950 {
		t.Fatal("未命中补扫画面", err, clips)
	}
	target := map[string]any{"itemId": id, "view": "transcript", "selection": "校准延迟"}
	input := map[string]any{"target": target, "question": "Docker", "includeScreen": true}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.articleContext(ctx, jsArg([]json.RawMessage{raw}, 0))
	if err != nil || out.Sources[0].Position != nil {
		t.Fatal("选段提问越界", err)
	}
	delete(target, "selection")
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
	for path, body := range map[string]any{"/api/ask": input, "/api/rpc/articleAsk:context": []any{input}, "/api/ask/transcripts": input} {
		data, _ := json.Marshal(body)
		if status := srvStatus(f.do("POST", path, str(device["token"]), strings.NewReader(string(data)), "Content-Type", "application/json")); status != 403 {
			t.Fatal("设备越权", path, status)
		}
	}
	if err = l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	clips, err = l.askPassages(ctx, "Docker", "", askSources{IncludeScreen: true})
	if err != nil || len(clips) != 0 {
		t.Fatal("仅本地资料进入画面问答", err, clips)
	}
}

func TestServerAskClipPrivacy(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	id := importCaptionFixture(t, l, "private-clip", "https://www.bilibili.com/video/BV1xx411c7mD/?p=3", "", "caption.zh.srt", biliCaptionFixture, false)
	clips, err := l.askPassages(context.Background(), "准备素材 同步波形", "", askSources{})
	if err != nil || len(clips) != 1 || len(clips[0].More) != 1 ||
		clips[0].Position.PlaybackURL != "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&t=0" ||
		clips[0].More[0].Position.PlaybackURL != "https://www.bilibili.com/video/BV1xx411c7mD/?p=3&t=3723" {
		t.Fatal("平台字幕定位错误", err, clips)
	}
	if err = l.saveRule(context.Background(), policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	clips, err = l.askPassages(context.Background(), "准备素材 同步波形", id, askSources{})
	if err != nil || len(clips) != 0 {
		t.Fatal("仅本地资料不应进入问答来源", err)
	}
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
	resp := f.do("POST", "/api/ask/transcripts", str(device["token"]), nil)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("设备令牌读取了问答候选")
	}
}
