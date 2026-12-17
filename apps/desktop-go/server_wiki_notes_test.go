package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestWikiNoteFooterTime(t *testing.T) {
	const pair = "notes:7:3599999:3600000:x"
	want := " · 问答笔记 [59:59.999](#frame-note=" + pair + ".3599999) → [1:00:00.000](#frame-note=" + pair + ".3600000)"
	if got := wikiNoteFooter(pair); got != want {
		t.Errorf("跨小时双帧引用不符 %q", got)
	}
	const single = "notes:8:90061005:90061005:y"
	if got := wikiNoteFooter(single); got != " · 问答笔记 [25:01:01.005](#frame-note="+single+".90061005)" {
		t.Errorf("超过一天的单帧引用不符 %q", got)
	}
}

func TestServerAskWikiNoteLinks(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	l := f.rt.Lib
	// 回滚后的正文保留时间引用，最新贡献已经没有该笔记。
	const body = "普通资料 [[录音]]"
	v2Exec(t, l, `INSERT INTO wiki_pages(id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at,manual_edited_at)
 VALUES ('guide','普通指南','普通指南','topic','指南',?,1,1,1,NULL),
 ('note','录音','录音','topic','笔记摘要','旧版 [0:00](#frame-note=notes:7:0:0:x.0)',1,1,3,3)`, body)
	for _, stmt := range wikiFtsStmts("guide", "普通指南", "指南", body) {
		v2Exec(t, l, stmt.SQL, stmt.Args...)
	}
	read := func(id string) map[string]any {
		return f.postJSON("/api/ask/wiki", map[string]any{"action": "read", "id": id}, 200)
	}
	if read("note")["data"] != nil || read("guide")["data"] == nil {
		t.Fatal("应排除回滚笔记页并保留普通页")
	}
	// 解除手动编辑保护不会立刻替换已发布的正文。
	f.postJSON("/api/rpc/wiki:updatePage", []any{map[string]any{
		"pageId": "note", "body": "旧版 [0:00](#frame-note=notes:7:0:0:x.0)", "releaseToAuto": true,
	}}, 200)
	if read("note")["data"] != nil {
		t.Fatal("切回自动编译后仍有旧笔记引用，不能进入默认问答")
	}
	httpHandler, streamHandler := f.rt.Bridge.handlers[chAIHTTPRequest], f.rt.Bridge.handlers[chAIHTTPStream]
	for _, enabled := range []bool{false, true} {
		seen := setupAskClipModel(t, f, "普通指南", true)
		res := f.postJSON("/api/ask", map[string]any{"question": "普通指南", "includeFrameNotes": enabled}, 200)
		f.rt.Bridge.handlers[chAIHTTPRequest], f.rt.Bridge.handlers[chAIHTTPStream] = httpHandler, streamHandler
		c := res["citations"].([]any)[0].(map[string]any)
		if c["id"] != "guide" || seen.Load() != enabled || (c["noteScoped"] == true) != enabled {
			t.Fatal("出链授权与问答历史标记不符", enabled, seen.Load(), c)
		}
	}
}

func TestServerWikiFrameNotes(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	id := v2CreateItem(t, l, CreateInput{Title: optStr("录音"), ItemType: optStr("video"), Content: optStr("private-content [录像](local-video://test.webm)")})
	ver := asInt(f.postJSON(chapterPath, map[string]any{"itemId": id}, 200)["updatedAt"])
	add := func(q string, frames ...noteFrame) any {
		n := frameNote{ItemID: id, UpdatedAt: ver, Model: "mock", Question: q, Answer: "音量 70%", Frames: frames}
		return f.postJSON(askFramePath+"/notes", map[string]any{"itemId": id, "updatedAt": ver, "model": n.Model, "question": q, "answer": n.Answer, "frames": frames, "proof": f.hs.frameNoteProof(n.fingerprint())}, 200)["id"]
	}
	first := add("准备", noteFrame{0, []byte("private-clip")})
	pair := add("播客", noteFrame{1250, []byte("private-clip")}, noteFrame{4050, []byte("private-clip")})
	correct := func(before, after string) {
		f.postJSON(askFramePath+"/notes/correction", map[string]any{"itemId": id, "noteId": pair, "updatedAt": ver, "expectedText": before, "text": after}, 200)
	}
	correct("", "音量 75%")
	const path = "/api/rpc/wiki:compiler"
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "device"}, 201)
	denied := func(args string) {
		if srvStatus(f.do("POST", path, str(device["token"]), strings.NewReader(args), "Content-Type", "application/json")) != 403 {
			t.Fatal("采集设备可操作笔记编译")
		}
	}
	denied(`[{"action":"preview","frameNotesOnly":true}]`)
	call := func(input map[string]any) map[string]any {
		t.Helper()
		result := f.postJSON(path, []any{input}, 200)
		if result["ok"] != true {
			t.Fatal(result["error"])
		}
		return result
	}
	preview := func(notes bool) []any {
		return call(map[string]any{"action": "preview", "model": "mock", "frameNotesOnly": notes})["preview"].(map[string]any)["entries"].([]any)
	}
	start := func(notes bool, entries []any) string {
		return str(call(map[string]any{"action": "start", "model": "mock", "selected": entries, "frameNotesOnly": notes})["job"].(map[string]any)["id"])
	}
	next := func(job string) map[string]any { return call(map[string]any{"action": "next", "id": job}) }
	finish := func(work any, body string) {
		contribution := func(title string) map[string]any {
			return map[string]any{"title": title, "normalizedTitle": title, "kind": "topic", "summary": "音量", "body": body, "linkTargets": []string{}}
		}
		pages := []any{contribution("录音")}
		if body == "准备步骤" {
			pages = append(pages, contribution("设备"))
		}
		call(map[string]any{"action": "finish", "work": work, "contributions": pages})
	}
	if asInt(preview(false)[0].(map[string]any)["blocks"]) != 1 {
		t.Fatal("普通预览混入笔记")
	}
	entries := preview(true)
	if len(entries) != 1 || asInt(entries[0].(map[string]any)["blocks"]) != 2 {
		t.Fatal("笔记预览不符")
	}
	job := start(true, entries)
	denied(`[{"action":"next","id":"` + job + `"}]`)
	denied(`[{"action":"finish","work":{"jobId":"` + job + `"}}]`)
	for i := 0; i < 2; i++ {
		work := next(job)["work"].(map[string]any)
		text := str(work["block"].(map[string]any)["text"])
		if strings.Contains(text, "private-") || strings.Contains(text, "local-video:") || strings.Contains(text, "cHJpdmF0ZS1jbGlw") {
			t.Fatal("夹带正文、截图或附件")
		}
		if i == 1 && (!strings.Contains(text, "75%") || !strings.Contains(text, "70%") || !strings.Contains(text, "人工补充")) {
			t.Fatal("缺少原文或补充")
		}
		finish(work, []string{"准备步骤", "首次校正"}[i])
	}
	if next(job)["job"].(map[string]any)["status"] != "completed" || preview(true)[0].(map[string]any)["state"] != "current" {
		t.Fatal("笔记未完成")
	}
	getPage := func() map[string]any {
		rows, err := l.db.Query(ctx, "SELECT id FROM wiki_pages WHERE title='录音'")
		if err != nil || len(rows.Values) != 1 {
			t.Fatal("未建页", err)
		}
		return f.postJSON("/api/rpc/wiki:getPage", []any{rows.Values[0][0]}, 200)["page"].(map[string]any)
	}
	page := getPage()
	if len(page["frameNoteTargets"].(map[string]any)) != 3 || !strings.Contains(str(page["body"]), "0:04.050") || !strings.Contains(str(page["body"]), "0:00.000") {
		t.Fatal("时间引用不完整")
	}
	job = start(false, preview(false))
	work := next(job)["work"].(map[string]any)
	if strings.Contains(str(work["block"].(map[string]any)["text"]), "75%") {
		t.Fatal("全文任务泄露笔记")
	}
	finish(work, "正文贡献")
	next(job)
	if len(getPage()["frameNoteTargets"].(map[string]any)) != 3 {
		t.Fatal("全文编译抹掉笔记贡献")
	}
	const askWikiPath = "/api/ask/wiki"
	pageID := str(page["id"])
	httpHandler, streamHandler := f.rt.Bridge.handlers[chAIHTTPRequest], f.rt.Bridge.handlers[chAIHTTPStream]
	t.Run("笔记页和混合页按本轮授权进入问答", func(t *testing.T) {
		for _, enabled := range []bool{false, true} {
			for _, action := range []string{"catalog", "search", "read"} {
				resp := f.postJSON(askWikiPath, map[string]any{"action": action, "id": pageID, "query": "正文贡献", "includeFrameNotes": enabled}, 200)
				switch action {
				case "catalog":
					if n := len(resp["data"].([]any)); !enabled && n != 0 || enabled && n != 2 {
						t.Errorf("授权 %v 时目录返回 %d 页", enabled, n)
					}
				case "search":
					if (len(resp["data"].([]any)) > 0) != enabled {
						t.Errorf("授权 %v 时搜索返回不符", enabled)
					}
				case "read":
					if (resp["data"] != nil) != enabled {
						t.Errorf("授权 %v 时正文返回不符", enabled)
					}
				}
				if action != "catalog" && (resp["noteScoped"] == true) != enabled {
					t.Errorf("%s 未按实际使用标记笔记来源", action)
				}
			}
			seen := setupAskClipModel(t, f, "正文贡献", true)
			resp := f.postJSONRaw("/api/ask", map[string]any{"question": "正文贡献", "includeFrameNotes": enabled})
			result := f.decode(resp, resp.StatusCode)
			f.rt.Bridge.handlers[chAIHTTPRequest], f.rt.Bridge.handlers[chAIHTTPStream] = httpHandler, streamHandler
			if seen.Load() != enabled || !enabled && resp.StatusCode != 404 || enabled && resp.StatusCode != 200 {
				t.Errorf("授权 %v 时模拟模型收到笔记正文 %v，HTTP %d", enabled, seen.Load(), resp.StatusCode)
			} else if enabled && result["citations"].([]any)[0].(map[string]any)["noteScoped"] != true {
				t.Error("服务端未标记本轮使用的笔记 Wiki")
			}
		}
	})
	const changesPath = "/api/wiki/note-changes"
	if srvStatus(f.do("GET", changesPath, str(device["token"]), nil)) != 403 {
		t.Fatal("设备可读取纠错内容")
	}
	check := func(before, after string, review, local bool) {
		t.Helper()
		resp := f.do("GET", changesPath, testAdminToken, nil)
		if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("纠错可缓存")
		}
		all := f.decode(resp, 200)
		if before == after {
			if len(all) != 0 {
				t.Fatal("误报过期", all)
			}
			return
		}
		list, ok := all[str(page["id"])].([]any)
		if !ok || len(list) != 1 || len(all) != 1 {
			t.Fatal("双帧笔记应只提醒一次", all)
		}
		change := list[0].(map[string]any)
		if change["before"] != before || change["after"] != after || change["review"] != review || change["local"] != local || change["itemId"] != id || asInt(change["startMs"]) != 1250 {
			t.Fatal("笔记对照错误", change)
		}
	}
	check("", "", false, false)
	// 第一篇笔记供两页引用，第二篇与它同属一个视频，但只供一页引用。
	correctFirst := func(before, after string) {
		f.postJSON(askFramePath+"/notes/correction", map[string]any{"itemId": id, "noteId": first, "updatedAt": ver, "expectedText": before, "text": after}, 200)
	}
	correctFirst("", "选择 USB 设备")
	if all := f.getJSON(changesPath, 200); len(all) != 2 {
		t.Fatal("新增补充未覆盖所有引用页", all)
	}
	if scoped, err := l.wikiNoteChanges(ctx, pageID, "missing", pageID); err != nil || len(scoped) != 1 || len(scoped[pageID]) != 1 {
		t.Fatal("批量核对包含无关 Wiki 页或遗漏目标页", err, scoped)
	}
	correctFirst("选择 USB 设备", "")
	check("", "", false, false)
	correct("音量 75%", "")
	check("音量 75%", "", false, false)
	if clips, err := l.askPassages(ctx, "首次校正", "", askSources{IncludeFrameNotes: true}); err != nil || len(clips) != 0 {
		t.Fatal("清空人工补充后仍使用旧结论", clips, err)
	}
	correct("", "音量 75%")
	check("", "", false, false)
	oldPage := getPage()
	ref := askHistoryCitation{Kind: "wiki", ID: str(oldPage["id"]), SourceVersion: strconv.FormatInt(asInt(oldPage["updatedAt"]), 10)}
	checkHistory := func(stale bool) {
		t.Helper()
		versions, err := l.askSourceVersions(ctx, nil, []string{ref.ID})
		if err != nil || (versions.status(ref) != "current") != stale {
			t.Fatal("Wiki 来源版本核对不符", ref, versions.status(ref), err)
		}
		for _, enabled := range []bool{false, true} {
			skip, err := l.askHistoryExclusions(ctx, []serverAskHistoryTurn{{Citations: []askHistoryCitation{ref}}}, enabled)
			if err != nil || len(skip) != 1 || !skip[0] {
				t.Fatal("未标记的旧笔记 Wiki 回答被当成普通历史复用", ref, skip, err)
			}
		}
	}
	checkHistory(false)
	ref.SourceVersion = ""
	checkHistory(true)
	ref.SourceVersion = strconv.FormatInt(asInt(oldPage["updatedAt"]), 10)
	correct("音量 75%", "音量 80%")
	checkHistory(true)
	check("音量 75%", "音量 80%", false, false)
	if srvStatus(f.do("POST", askWikiPath, str(device["token"]), strings.NewReader(`{"action":"read"}`), "Content-Type", "application/json")) != 403 {
		t.Fatal("设备可调用 Web 问答资料接口")
	}
	readWiki := func(enabled bool) map[string]any {
		return f.postJSON(askWikiPath, map[string]any{"action": "read", "id": page["id"], "includeFrameNotes": enabled}, 200)
	}
	if res := readWiki(false); res["data"] != nil || !strings.Contains(str(res["warning"]), "未启用") {
		t.Fatal("过期正文进入问答", res)
	}
	if catalog := f.postJSON(askWikiPath, map[string]any{"action": "catalog", "includeFrameNotes": true}, 200)["data"].([]any); len(catalog) != 1 || catalog[0].(map[string]any)["title"] != "设备" || catalog[0].(map[string]any)["noteScoped"] != true {
		t.Fatal("过期页仍可通过目录出链访问，或未过期页被排除", catalog)
	}
	res := f.postJSON(askWikiPath, map[string]any{"action": "search", "query": "首次校正"}, 200)
	if len(res["data"].([]any)) != 0 || !strings.Contains(str(res["warning"]), "未启用") {
		t.Fatal("过期摘要进入候选", res)
	}
	for _, enabled := range []bool{false, true} {
		clips, err := l.askPassages(ctx, "首次校正", "", askSources{IncludeFrameNotes: enabled})
		if err != nil || !enabled && len(clips) > 0 || enabled && (len(clips) != 1 || clips[0].Position.NoteID != asInt(pair) || !strings.Contains(clips[0].Snippet, "音量 80%")) {
			t.Fatal("仅按旧页命中时未遵守本轮笔记选项", clips, err)
		}
	}
	clips, err := l.askPassages(ctx, "音量", "", askSources{IncludeFrameNotes: true})
	if err != nil || len(clips) != 1 || len(clips[0].clips()) != 2 || clips[0].Position.NoteID != asInt(pair) || strings.Contains(clips[0].Snippet, "70%") {
		t.Fatal("笔记合并未优先纠错或出现重复", clips, err)
	}
	withoutNotes := setupAskClipModel(t, f, "首次校正", true)
	noSource := f.postJSON("/api/ask", map[string]any{"question": "首次校正"}, 404)
	if withoutNotes.Load() || !strings.Contains(str(noSource["error"]), "未启用") {
		t.Fatal("未选择笔记时应提示跳过旧页", noSource)
	}
	f.rt.Bridge.handlers[chAIHTTPRequest], f.rt.Bridge.handlers[chAIHTTPStream] = httpHandler, streamHandler
	for _, agent := range []bool{true, false} {
		seen := setupAskClipModel(t, f, "首次校正", agent)
		answer := f.postJSON("/api/ask", map[string]any{"question": "首次校正", "includeFrameNotes": true}, 200)
		citations := answer["citations"].([]any)
		if !seen.Load() || len(citations) != 1 || answer["usedFallback"] != !agent || len(answer["warnings"].([]any)) != 1 {
			t.Fatal("未核对最新补充", answer)
		}
		cite := citations[0].(map[string]any)
		if cite["kind"] != "item" || cite["id"] != id || cite["noteId"] != pair || cite["startMs"] != 1250.0 || cite["endMs"] != 4050.0 {
			t.Fatal("未保留双帧原始引用", cite)
		}
		f.rt.Bridge.handlers[chAIHTTPRequest], f.rt.Bridge.handlers[chAIHTTPStream] = httpHandler, streamHandler
	}
	entries = preview(true)
	if asInt(entries[0].(map[string]any)["reusable"]) != 1 {
		t.Fatal("应只重编修改的一篇")
	}
	job = start(true, entries)
	work = next(job)["work"].(map[string]any)
	correct("音量 80%", "音量 85%")
	finish(work, "过期结果")
	if next(job)["job"].(map[string]any)["status"] != "failed" || strings.Contains(str(getPage()["body"]), "过期结果") {
		t.Fatal("过期结果被发布")
	}
	check("音量 75%", "音量 85%", false, false)
	job = start(true, preview(true))
	finish(next(job)["work"], "最新校正")
	next(job)
	checkHistory(true)
	ref.SourceVersion = strconv.FormatInt(asInt(getPage()["updatedAt"]), 10)
	checkHistory(false)
	body := str(getPage()["body"])
	if !strings.Contains(body, "正文贡献") || !strings.Contains(body, "最新校正") || strings.Contains(body, "首次校正") || !strings.Contains(body, "准备步骤") {
		t.Fatal("未独立替换笔记贡献")
	}
	if preview(false)[0].(map[string]any)["state"] != "current" {
		t.Fatal("笔记影响正文状态")
	}
	check("", "", false, false)
	if res := readWiki(true); res["data"] == nil || res["warning"] != nil {
		t.Fatal("重编后未恢复问答", res)
	}
	f.postJSON("/api/rpc/wiki:updatePage", []any{map[string]any{"pageId": page["id"], "body": body + "\n手写内容"}}, 200)
	correct("音量 85%", "音量 86%")
	job = start(true, preview(true))
	finish(next(job)["work"], "新建议")
	next(job)
	check("音量 85%", "音量 86%", true, false)
	if readWiki(true)["data"] != nil {
		t.Fatal("把待审更新误当成已发布")
	}
	suggestion := call(map[string]any{"action": "suggestion", "pageId": page["id"]})["suggestion"].(map[string]any)
	accept := map[string]any{"action": "suggestion", "pageId": page["id"], "accept": true, "token": suggestion["token"]}
	correct("音量 86%", "音量 87%")
	check("音量 86%", "音量 87%", false, false)
	if f.postJSON(path, []any{accept}, 200)["ok"] != false || !strings.Contains(str(getPage()["body"]), "手写内容") {
		t.Fatal("采用了过时建议")
	}
	correct("音量 87%", "音量 86%")
	call(accept)
	check("", "", false, false)
	correct("音量 86%", "音量 90%")
	job = start(true, preview(true))
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	check("音量 86%", "音量 90%", false, true)
	if clips, err := l.askPassages(ctx, "新建议", "", askSources{IncludeFrameNotes: true}); err != nil || len(clips) != 0 || readWiki(true)["data"] != nil {
		t.Fatal("撤销授权后仍通过 Wiki 取得笔记", clips, err)
	}
	if len(preview(true)) != 0 || next(job)["work"] != nil {
		t.Fatal("本地笔记越界")
	}
}
