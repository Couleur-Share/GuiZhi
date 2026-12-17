package main

import (
	"context"
	"strings"
	"testing"
)

const transcriptSearchPath = "/api/search/transcripts"

func TestServerTranscriptPagesAndExcerpt(t *testing.T) {
	f := newServerFixture(t, "", "", nil)
	l := f.rt.Lib
	query := "音轨对齐"
	phrase := "接下来用音轨对齐功能同步人声和画面。"
	for range 6 {
		v2CreateItem(t, l, CreateInput{Title: optStr("正文笔记"), Content: optStr("音轨对齐")})
		v2CreateItem(t, l, CreateInput{Title: optStr("剪辑课"), ItemType: optStr("video"), Content: optStr("课程介绍"),
			Transcript: optStr(strings.Repeat("这里是课程开场。", 1600) + phrase + "课后练习。")})
	}
	if len(v2ListIDs(t, l, ListQuery{Search: query})) != 6 {
		t.Fatal("正文搜索不应混入转写结果")
	}
	seen := map[string]bool{}
	cursor := ""
	for _, size := range []int{5, 1} {
		page := f.postJSON(transcriptSearchPath, map[string]string{"search": query, "cursor": cursor}, 200)
		entries := page["entries"].([]any)
		if asInt(page["total"]) != 6 || len(entries) != size {
			t.Fatalf("翻页数量异常 %v", page["total"])
		}
		for _, entry := range entries {
			e := entry.(map[string]any)
			id := str(e["id"])
			if seen[id] || e["matchKind"] != "transcript" || e["matchText"] != query || e["snippet"] != phrase {
				t.Fatalf("转写分页重复或未截取原句 %v", e["snippet"])
			}
			seen[id] = true
		}
		cursor = str(page["nextCursor"])
		if (cursor != "") != (size == 5) {
			t.Fatal("转写翻页游标异常")
		}
	}
	f.postJSON(transcriptSearchPath, map[string]string{"search": query, "scope": "trash"}, 400)
	f.postJSON(transcriptSearchPath, map[string]string{"search": " "}, 400)
	f.postJSON(transcriptSearchPath, map[string]string{"search": "..."}, 200)
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "capture"}, 201)
	resp := f.do("POST", transcriptSearchPath, str(device["token"]), nil)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("设备令牌访问转写状态码 %d", resp.StatusCode)
	}
	if v2Count(t, l, "SELECT COUNT(*) FROM server_ai_attempts") != 0 {
		t.Fatal("本地转写检索不应调用模型")
	}
}

func TestServerTranscriptBackfillAndRemoval(t *testing.T) {
	l := newV2Library(t)
	ctx := context.Background()
	var id string
	for range 19 {
		id = v2CreateItem(t, l, CreateInput{Title: optStr("录音"), Transcript: optStr("😀\x01开头。用 GetDpiForWindow 读取缩放。")})
	}
	l.headlessServer = true
	for range 2 {
		if err := l.initTranscriptIndex(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if v2Count(t, l, "SELECT COUNT(*) FROM server_transcript_fts") != 19 {
		t.Fatal("跨批补建丢失或重复")
	}
	page, err := l.knowledgeList(ctx, ListQuery{Search: "getdpifor", transcriptOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	hit := page.(map[string]any)["entries"].([]map[string]any)[0]
	if hit["snippet"] != "用 GetDpiForWindow 读取缩放。" || hit["matchText"] != "GetDpiForWindow" {
		t.Fatalf("英文前缀定位错误 %v", hit)
	}
	if _, err := l.knowledgeUpdate(ctx, id, UpdateInput{Transcript: optStr("这是一段替换后的讲座。")}); err != nil {
		t.Fatal(err)
	}
	if v2Count(t, l, "SELECT COUNT(*) FROM server_transcript_fts WHERE server_transcript_fts MATCH 'GetDpiForWindow'") != 18 {
		t.Fatal("旧命中残留")
	}
	v2Exec(t, l, "DELETE FROM knowledge_items WHERE id=?", id)
	for _, table := range []string{"server_transcript_map", "server_transcript_fts"} {
		if v2Count(t, l, "SELECT COUNT(*) FROM "+table) != 18 {
			t.Fatal("删除后索引残留", table)
		}
	}
}
