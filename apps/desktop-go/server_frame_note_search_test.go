package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestServerTranscriptFrameNoteCorrection(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	id := v2CreateItem(t, l, CreateInput{ItemType: optStr("video"), Title: optStr("录音"), Content: optStr("[演示](local-video://test.webm)")})
	exec := func(sql string, args ...any) int64 {
		t.Helper()
		result, err := l.db.Execute(ctx, sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result.LastInsertID
	}
	// 模拟升级前的三列索引和已保存的笔记。
	exec("DROP TABLE server_frame_note_fts")
	exec("CREATE VIRTUAL TABLE server_frame_note_fts USING fts5(item_id UNINDEXED,question,answer)")
	n := exec(`INSERT INTO server_frame_notes(item_id,fingerprint,video_ref,question,answer,model,start_ms,image)
 VALUES(?,randomblob(32),'test.webm','选择哪个设备','内置麦克风','m',1250,?)`, id, []byte{1, 2})
	restart := func() {
		if err := l.initTranscriptIndex(ctx); err != nil {
			t.Fatal(err)
		}
	}
	restart()
	const write = askFramePath + "/notes/correction"
	read := func() map[string]any {
		return f.postJSON(askFramePath+"/notes/read", map[string]any{"itemId": id, "noteId": n}, 200)
	}
	search := func(query string) []any {
		return f.postJSON(transcriptSearchPath, map[string]any{"notesOnly": true, "search": query}, 200)["entries"].([]any)
	}
	before := read()
	if before["correction"] != "" || len(search("内置")) != 1 {
		t.Fatal("旧笔记迁移失败")
	}
	req := map[string]any{"itemId": id, "noteId": n, "updatedAt": before["updatedAt"], "text": " 🎤 外接声卡 Bearer dummy-secret "}
	f.postJSON(write, req, 400)
	req["expectedText"] = ""
	req["itemId"] = "other"
	f.postJSON(write, req, 409)
	req["itemId"] = id
	saved := f.postJSON(write, req, 200)["text"]
	if saved != "🎤 外接声卡 Bearer [已隐藏]" || read()["correction"] != saved {
		t.Fatal("补充未保存或脱敏失败")
	}
	req["text"] = "切换耳机"
	f.postJSON(write, req, 409)
	exec("DELETE FROM server_frame_note_fts")
	restart()
	hits := search("声卡")
	if len(hits) != 1 || len(search("内置 声卡")) != 1 {
		t.Fatal("补建后无法检索补充或跨字段查询")
	}
	hit := hits[0].(map[string]any)
	if hit["question"] != nil || hit["answer"] != nil || hit["correction"].(map[string]any)["matchText"] != "声卡" {
		t.Fatal("补充命中字段错位")
	}
	req["expectedText"] = saved
	exec("UPDATE knowledge_items SET deleted_at=1 WHERE id=?", id)
	f.postJSON(write, req, 409)
	exec("UPDATE knowledge_items SET deleted_at=NULL WHERE id=?", id)
	f.postJSON(write, req, 200)
	if len(search("耳机")) != 1 || len(search("声卡")) != 0 {
		t.Fatal("修改后索引没有同步")
	}
	req["expectedText"], req["text"] = "切换耳机", ""
	f.postJSON(write, req, 200)
	after := read()
	if after["correction"] != "" || len(search("耳机")) != 0 || len(search("内置")) != 1 ||
		after["answer"] != before["answer"] || after["question"] != before["question"] ||
		after["frames"].([]any)[0].(map[string]any)["image"] != "AQI=" {
		t.Fatal("清空补充影响原文、截图或索引")
	}
	req["expectedText"], req["text"] = "", "个人意见"
	f.postJSON(write, req, 200)
	exec("DELETE FROM knowledge_items WHERE id=?", id)
	if v2Count(t, l, "SELECT count(*) FROM server_frame_note_correction") != 0 {
		t.Fatal("删除视频后存在孤立补充")
	}
}

func TestServerTranscriptFrameNoteSearch(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib
	makeVideo := func() string {
		return v2CreateItem(t, l, CreateInput{ItemType: optStr("video"), Title: optStr("演示"), Content: optStr("[录像](local-video://test.webm)")})
	}
	id, other := makeVideo(), makeVideo()
	insert := func(item, question, answer string) int64 {
		res, err := l.db.Execute(ctx, `INSERT INTO server_frame_notes(item_id,fingerprint,video_ref,question,answer,model,start_ms,image,second_ms,second_image)
 VALUES(?,randomblob(32),'test.webm',?,?,'model',0,?,4321,?)`, item, question, answer, []byte{1}, []byte{2})
		if err != nil {
			t.Fatal(err)
		}
		return res.LastInsertID
	}
	first := insert(id, "🎧 如何调整麦克风增益？", "查看 USB_Mic 输入音量。麦克风已启用。")
	for range 34 {
		insert(id, "麦克风", "设备已连接")
	}
	for range 2 {
		if err := l.initTranscriptIndex(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if v2Count(t, l, "SELECT count(*) FROM server_frame_note_fts") != 35 {
		t.Fatal("分批补索引不完整或重复")
	}
	q := map[string]any{"search": "麦克风", "notesOnly": true}
	search := func() map[string]any { return f.postJSON(transcriptSearchPath, q, 200) }
	hit := search()["entries"].([]any)[0].(map[string]any)
	if hit["matchKind"] != "frameNote" || asInt(hit["passageCount"]) != 35 || len(hit["passages"].([]any)) != 5 {
		t.Fatal("分组错误")
	}
	p := hit["passages"].([]any)[0].(map[string]any)
	if asInt(p["noteId"]) != first || p["question"] == nil || p["answer"] == nil || asInt(p["secondStartMs"]) != 4321 {
		t.Fatal("双字段或时间缺失")
	}
	raw, err := json.Marshal(hit)
	if err != nil || strings.Contains(string(raw), "image") || strings.Contains(string(raw), "test.webm") {
		t.Fatal("搜索响应泄露图片或附件")
	}
	q["transcriptItemId"], q["passageOffset"] = id, 30
	last := search()["entries"].([]any)[0].(map[string]any)
	if len(last["passages"].([]any)) != 5 || asInt(last["noteId"]) == first {
		t.Fatal("同一时间的不同笔记翻页错误")
	}
	q = map[string]any{"search": "usb_mi", "notesOnly": true}
	answer := search()["entries"].([]any)[0].(map[string]any)
	if answer["answer"] == nil || answer["question"] != nil {
		t.Fatal("英文前缀匹配错误")
	}
	q["search"] = "增益 设备"
	if asInt(search()["total"]) != 0 {
		t.Fatal("跨笔记拼接命中")
	}
	q["search"] = "增益"
	q["scope"] = "favorites"
	if asInt(search()["total"]) != 0 {
		t.Fatal("未应用筛选")
	}
	delete(q, "scope")
	delete(q, "notesOnly")
	if asInt(search()["total"]) != 0 {
		t.Fatal("混入转写结果")
	}
	q["screenOnly"] = true
	if asInt(search()["total"]) != 0 {
		t.Fatal("混入画面文字")
	}
	q["notesOnly"] = true
	f.postJSON(transcriptSearchPath, q, 400)
	const read = askFramePath + "/notes/read"
	insert(id, "更新的笔记", "新的回答")
	note := f.postJSON(read, map[string]any{"itemId": id, "noteId": first}, 200)
	if asInt(note["offset"]) != 35 || asInt(note["noteId"]) != first || !strings.Contains(str(note["question"]), "增益") {
		t.Fatal("新笔记插入导致错位")
	}
	f.postJSON(read, map[string]any{"itemId": other, "noteId": first}, 404)
	if _, err := l.db.Execute(ctx, "UPDATE knowledge_items SET deleted_at=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	delete(q, "screenOnly")
	if asInt(search()["total"]) != 0 {
		t.Fatal("回收站命中")
	}
	for range 7 {
		insert(makeVideo(), "增益", "设置")
	}
	if err := l.initTranscriptIndex(ctx); err != nil {
		t.Fatal(err)
	}
	page := search()
	if asInt(page["total"]) != 7 || len(page["entries"].([]any)) != 5 || page["nextCursor"] == nil {
		t.Fatal("视频分组数量或游标错误")
	}
	q["cursor"] = page["nextCursor"]
	next := search()
	if len(next["entries"].([]any)) != 2 || next["nextCursor"] != nil {
		t.Fatal("第二页视频数量错误")
	}
	seen := map[string]bool{}
	for _, entry := range append(page["entries"].([]any), next["entries"].([]any)...) {
		seen[str(entry.(map[string]any)["id"])] = true
	}
	if len(seen) != 7 || seen[id] {
		t.Fatal("翻页有重复或包含已删除视频")
	}
}
