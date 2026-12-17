package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestServerAskFrameNotes(t *testing.T) {
	f, id, version := newFrameQuestionFixture(t)
	save, read := askFramePath+"/notes", askFramePath+"/notes/read"
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "采集"}, 201)
	for _, path := range []string{save, read, save + "/correction"} {
		if srvStatus(f.do("POST", path, str(device["token"]), nil)) != 403 {
			t.Fatal("设备可以访问问答笔记")
		}
	}
	var calls atomic.Int32
	setupFrameModel(t, f, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respondJSON(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "回答 " + testAIKeyPlain}}}})
	})
	page := map[string]any{"itemId": id}
	var draft map[string]any
	for i := 0; i < 2; i++ {
		req := map[string]any{"itemId": id, "updatedAt": version, "atMs": 1234}
		if i == 1 {
			req["compareAtMs"] = 0
		}
		p := f.postJSON(previewFramePath, req, 200)
		req["preview"], req["question"] = p["preview"], "问题 "+testAIKeyPlain
		answer := f.postJSON(askFramePath, req, 200)
		if asInt(f.postJSON(read, page, 200)["total"]) != int64(i) {
			t.Fatal("问答未经确认就已入库")
		}
		first := map[string]any{"image": p["image"], "startMs": p["startMs"]}
		frames := []any{first}
		if i == 1 {
			frames = append(frames, p["second"])
		}
		draft = map[string]any{"itemId": id, "updatedAt": version, "model": p["model"], "frames": frames,
			"proof": answer["noteProof"], "question": answer["noteQuestion"], "answer": "伪造回答"}
		f.postJSON(save, draft, 409)
		draft["answer"] = answer["answer"]
		first["startMs"] = 100
		f.postJSON(save, draft, 409)
		first["startMs"] = p["startMs"]
		first["image"] = "YQ=="
		f.postJSON(save, draft, 409)
		first["image"] = p["image"]
		saved := f.postJSON(save, draft, 200)
		if saved["id"] == nil || f.postJSON(save, draft, 200)["id"] != saved["id"] {
			t.Fatal("重复保存未复用同一笔记")
		}
		note := f.postJSON(read, page, 200)
		search := f.postJSON(transcriptSearchPath, map[string]any{"search": "问题", "notesOnly": true}, 200)
		if asInt(search["total"]) != 1 || asInt(search["entries"].([]any)[0].(map[string]any)["passageCount"]) != int64(i+1) {
			t.Fatal("新保存的笔记未即时索引或重复索引")
		}
		if asInt(note["total"]) != int64(i+1) || note["question"] != "问题 ***" || note["answer"] != "回答 ***" || note["canSeek"] != true {
			t.Fatal("保存内容、脱敏或条数错误")
		}
		stored := note["frames"].([]any)
		if len(stored) != len(frames) {
			t.Fatal("保存的画面数量不符")
		}
		for j, frame := range frames {
			got, want := stored[j].(map[string]any), frame.(map[string]any)
			if got["image"] != want["image"] || got["startMs"] != want["startMs"] {
				t.Fatal("保存的图像或时间与预览不符")
			}
		}
	}
	update := func(sql string) {
		t.Helper()
		if _, err := f.rt.Lib.db.Execute(context.Background(), sql, id); err != nil {
			t.Fatal(err)
		}
	}
	update("UPDATE knowledge_items SET updated_at=updated_at+1, transcript='改稿' WHERE id=?")
	f.postJSON(save, draft, 409)
	page["offset"] = 1
	older := f.postJSON(read, page, 200)
	if len(older["frames"].([]any)) != 1 || older["canSeek"] != true {
		t.Fatal("修改文字稿后历史笔记错位")
	}
	update("UPDATE knowledge_items SET content='local-video://other.webm' WHERE id=?")
	if f.postJSON(read, page, 200)["canSeek"] != false {
		t.Fatal("附件已替换仍允许跳转")
	}
	update("UPDATE knowledge_items SET deleted_at=1 WHERE id=?")
	f.postJSON(read, page, 404)
	update("UPDATE knowledge_items SET deleted_at=NULL WHERE id=?")
	f.postJSON(read, page, 200)
	update("DELETE FROM knowledge_items WHERE id=?")
	if v2Count(t, f.rt.Lib, "SELECT count(*) FROM server_frame_note_fts") != 0 {
		t.Fatal("原视频删除后笔记索引未清理")
	}
	if v2Count(t, f.rt.Lib, "SELECT count(*) FROM server_frame_notes") != 0 || calls.Load() != 2 {
		t.Fatal("存在孤立笔记或额外模型调用")
	}
}
