package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"testing"
)

func TestServerVectorFrame(t *testing.T) {
	f, calls := vectorFixture(t)
	l := f.rt.Lib
	ctx := context.Background()
	enableWorker(t, f, aiOptions{Native: true, Images: true})
	id := v2CreateItem(t, l, CreateInput{Title: optStr("合成视频"), Content: optStr("local-video://steps.webm"), ItemType: optStr("video"), CollectionID: optStr("c1")})
	first, second := []byte("first-picture"), []byte("second-picture")
	v2Exec(t, l, `INSERT INTO server_frame_notes(id,item_id,fingerprint,video_ref,question,answer,model,start_ms,image,second_ms,second_image)
 VALUES(1,?,X'01','steps.webm','private-question','private-answer','fake',0,?,1000,?)`, id, first, second)
	path := askFramePath + "/notes/index"
	req := map[string]any{"itemId": id, "updatedAt": v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", id), "noteId": 1, "startMs": 1000, "action": "preview"}
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "采集"}, 201)
	if srvStatus(f.do("POST", path, str(device["token"]), nil)) != 403 {
		t.Fatal("设备越权")
	}
	f.postJSON(path, req, 409)
	runWorker(t, f, semanticJobID, "scheduled")
	before := calls.Load()
	req["stamp"] = f.postJSON(path, req, 200)["stamp"]
	req["action"] = "index"
	req["startMs"] = 0
	f.postJSON(path, req, 409)
	req["startMs"] = 1000
	if calls.Load() != before {
		t.Fatal("预览或错帧已外发")
	}
	v2Exec(t, l, "UPDATE server_ai_budget SET daily=1")
	f.postJSON(path, req, 409)
	v2Exec(t, l, "UPDATE server_ai_budget SET daily=1000000")
	if calls.Load() != before {
		t.Fatal("画面预算不足仍外发")
	}
	transport := l.aiChatHTTP.Transport
	l.aiChatHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(second))) || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(first))) || bytes.Contains(data, []byte("private-")) {
			t.Error("外发范围不符")
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		return transport.RoundTrip(r)
	})
	f.postJSON(path, req, 200)
	f.postJSON(path, req, 409)
	if calls.Load() != before+1 || v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE reserved=3687 AND status='ok'") != 1 {
		t.Fatal("重复外发或账本错误")
	}
	l.aiChatHTTP.Transport = transport
	search := func() map[string]any {
		return f.postJSON(hybridPath, map[string]any{"query": map[string]any{"search": "blue"}, "allowCloud": true}, 200)
	}
	hit := search()["entries"].([]any)[0].(map[string]any)
	if hit["matchKind"] != "frame" || hit["startMs"] != float64(1000) || hit["frameNoteId"] != "1" || hit["updatedAt"] == nil || hit["partNumber"] != nil {
		t.Fatal("命中画面定位错误")
	}
	out, err := l.aiWorker.preview(ctx, ListQuery{Search: "blue", excludeLocal: true}, 10, nil)
	if err != nil || out.Total != 0 {
		t.Fatal("问答不应自动使用帧向量", err)
	}
	req["action"] = "preview"
	req["stamp"] = f.postJSON(path, req, 200)["stamp"]
	req["action"] = "remove"
	f.postJSON(path, req, 200)
	if search()["total"] != float64(0) || v2Count(t, l, "SELECT count(*) FROM server_frame_notes") != 1 {
		t.Fatal("取消选帧影响原笔记或仍命中")
	}
	req["action"] = "preview"
	req["stamp"] = f.postJSON(path, req, 200)["stamp"]
	req["action"] = "index"
	before = calls.Load()
	other := v2CreateItem(t, l, CreateInput{Title: optStr("私有"), Content: optStr("local-video://steps.webm")})
	if err := l.saveRule(ctx, policyRequest{Kind: "item", ID: other, Mode: "local"}); err != nil {
		t.Fatal(err)
	}
	f.postJSON(path, req, 409)
	req["action"] = "preview"
	f.postJSON(path, req, 409)
	v2Exec(t, l, "UPDATE server_frame_notes SET video_ref='old.webm' WHERE id=1")
	v2Exec(t, l, "UPDATE knowledge_items SET content='local-video://other.webm' WHERE id=?", other)
	f.postJSON(path, req, 409)
	if calls.Load() != before {
		t.Fatal("受限画面仍外发")
	}
	v2Exec(t, l, "UPDATE server_frame_notes SET video_ref='steps.webm' WHERE id=1")
	req["stamp"] = f.postJSON(path, req, 200)["stamp"]
	req["action"] = "index"
	l.aiChatHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(r)
		if e := l.saveRule(ctx, policyRequest{Kind: "item", ID: id, Mode: "local"}); e != nil {
			t.Error(e)
		}
		return resp, err
	})
	f.postJSON(path, req, 409)
	if calls.Load() != before+1 || v2Count(t, l, "SELECT count(*) FROM knowledge_vector_parts WHERE kind='frame'") != 0 ||
		v2Count(t, l, "SELECT count(*) FROM server_ai_attempts WHERE status='cancelled' AND charged>0") != 1 {
		t.Fatal("发送后撤权必须丢弃画面结果并保留已用费用")
	}
}
