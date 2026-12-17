package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestStep78LocalReviewQueueEmptyHandleRetriggerAndZeroEgress(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib

	// 1. 仅有普通正常资料时 -> 干净空态，零后台付费/定时外发/默认推送
	normal := v2CreateItem(t, l, CreateInput{
		Title:   optStr("普通归档笔记"),
		Content: optStr("这是一条已整理完毕、无变化也无待复核的普通记录。"),
	})
	_ = normal
	empty := f.postJSON("/api/review/queue", map[string]any{}, 200)
	if asInt(empty["total"]) != 0 || len(empty["items"].([]any)) != 0 ||
		empty["localOnly"] != true || empty["backgroundPaidCalls"] != false ||
		empty["scheduledEgress"] != false || empty["defaultPush"] != false {
		t.Fatalf("无新增回顾任务时应为空态且无后台外发: %v", empty)
	}

	// 2. 构造四类真实回顾项：待复核条目、来源变化记录、过时 Wiki、引源变化的问答会话
	needRev := v2CreateItem(t, l, CreateInput{Title: optStr("采集缺页文章"), Content: optStr("正文片段不完整")})
	v2Exec(t, l, `UPDATE knowledge_items SET review_status='needs_review', review_reasons='["正文可能截断"]' WHERE id=?`, needRev)

	changedItem := v2CreateItem(t, l, CreateInput{Title: optStr("Nginx 配置记录"), Content: optStr("worker_connections 1024")})
	v2Exec(t, l, `INSERT INTO source_capture_revisions(id,item_id,title,content,review_json,captured_at)
 VALUES('cap-rev-1',?,'Nginx 配置记录','worker_connections 512','{}',?)`, changedItem, nowMs()+10)

	wikiSrc := v2CreateItem(t, l, CreateInput{Title: optStr("部署指南源稿"), Content: optStr("端口：8080")})
	wikiTime := nowMs() + 20
	v2Exec(t, l, `INSERT INTO wiki_pages(id,title,normalized_title,kind,summary,body,generated_at,created_at,updated_at)
 VALUES('w-rev-78','部署指南汇总','部署指南汇总','topic','汇总','端口 8080',?,?,?)`, wikiTime, wikiTime, wikiTime)
	v2Exec(t, l, `INSERT INTO wiki_page_sources(page_id,item_id,created_at) VALUES('w-rev-78',?,?)`, wikiSrc, wikiTime)
	// 让来源晚于 Wiki 更新
	v2Exec(t, l, `UPDATE knowledge_items SET content='端口：9090', updated_at=? WHERE id=?`, wikiTime+100, wikiSrc)

	askItem := v2CreateItem(t, l, CreateInput{Title: optStr("TLS 证书说明"), Content: optStr("有效期 90 天")})
	oldVer := askBodyVersion("TLS 证书说明", "有效期 90 天", "", "")
	sessMsgs, _ := json.Marshal([]map[string]any{{
		"id":       "m1",
		"question": "证书有效期多久",
		"answer":   "90 天",
		"status":   "done",
		"citations": []map[string]any{{
			"kind":          "item",
			"id":            askItem,
			"sourceVersion": oldVer,
		}},
	}})
	v2Exec(t, l, `INSERT INTO ask_sessions(id,title,messages_json,created_at,updated_at,scope,item_id)
 VALUES('sess-78','证书有效期问答',?,100,100,'knowledge',NULL)`, string(sessMsgs))
	// 编辑原条目，使旧问答引用失效
	if _, err := l.knowledgeUpdate(ctx, askItem, UpdateInput{Content: optStr("有效期缩短为 47 天")}); err != nil {
		t.Fatal(err)
	}

	// 3. 读取回顾队列：4 项全部出现，含出现原因、上次变化和可点回来源；设备令牌返回 403；零 AI 流水
	device := f.postJSON("/api/auth/tokens", map[string]string{"name": "mobile-78"}, 201)
	if st := srvStatus(f.do("POST", "/api/review/queue", str(device["token"]), strings.NewReader("{}"), "Content-Type", "application/json")); st != 403 {
		t.Fatalf("设备令牌访问回顾队列应返回 403，实得 %d", st)
	}

	q := f.postJSON("/api/review/queue", map[string]any{}, 200)
	if asInt(q["total"]) != 4 {
		t.Fatalf("期望 4 条待回顾项，实得 %v", q)
	}
	if v2Count(t, l, "SELECT count(*) FROM server_ai_attempts") != 0 ||
		v2Count(t, l, "SELECT count(*) FROM ai_usage_daily") != 0 {
		t.Fatal("本机回顾队列不应触发任何 AI 付费或调用流水")
	}

	byKind := map[string]map[string]any{}
	for _, raw := range q["items"].([]any) {
		m := raw.(map[string]any)
		byKind[str(m["kind"])] = m
		if str(m["whySurfaced"]) == "" || str(m["lastChangeSummary"]) == "" || asInt(m["lastChangeAt"]) <= 0 {
			t.Fatalf("回顾项缺少出现原因或上次变化说明: %v", m)
		}
		link := m["sourceLink"].(map[string]any)
		if str(link["id"]) == "" || str(link["kind"]) == "" {
			t.Fatalf("回顾项缺少可点回来源: %v", m)
		}
	}
	if len(byKind) != 4 {
		t.Fatalf("四类回顾项不齐: %v", byKind)
	}

	// 4. 并发版本不匹配时拒绝误标记（409）
	f.postJSON("/api/review/handle", map[string]any{
		"kind": "wiki_review", "targetId": "w-rev-78", "versionStamp": "wrong-stamp",
	}, 409)

	// 5. 标记两项已处理（source_change 与 wiki_review）-> 不再反复打扰
	for _, kind := range []string{"source_change", "wiki_review"} {
		it := byKind[kind]
		f.postJSON("/api/review/handle", map[string]any{
			"kind":         kind,
			"targetId":     it["targetId"],
			"versionStamp": it["versionStamp"],
		}, 200)
	}
	afterHandle := f.postJSON("/api/review/queue", map[string]any{}, 200)
	if asInt(afterHandle["total"]) != 2 {
		t.Fatalf("处理两项后应仅剩 2 项不反复打扰，实得: %v", afterHandle)
	}
	for _, raw := range afterHandle["items"].([]any) {
		k := str(raw.(map[string]any)["kind"])
		if k == "source_change" || k == "wiki_review" {
			t.Fatalf("已处理项反复打扰: %v", raw)
		}
	}

	// 6. 来源再次变化 -> 两项自动重新浮现（带新版本戳）
	v2Exec(t, l, `INSERT INTO source_capture_revisions(id,item_id,title,content,review_json,captured_at)
 VALUES('cap-rev-2',?,'Nginx 配置记录','worker_connections 2048','{}',?)`, changedItem, nowMs()+500)
	v2Exec(t, l, `UPDATE knowledge_items SET content='端口：9443', updated_at=? WHERE id=?`, wikiTime+900, wikiSrc)

	retriggered := f.postJSON("/api/review/queue", map[string]any{}, 200)
	if asInt(retriggered["total"]) != 4 {
		t.Fatalf("来源再次变化后已处理项应重新浮现为 4 项，实得: %v", retriggered)
	}
	for _, raw := range retriggered["items"].([]any) {
		m := raw.(map[string]any)
		k := str(m["kind"])
		if k == "source_change" && str(m["versionStamp"]) == str(byKind["source_change"]["versionStamp"]) {
			t.Fatal("来源新变化未更新 versionStamp")
		}
		if k == "wiki_review" && str(m["versionStamp"]) == str(byKind["wiki_review"]["versionStamp"]) {
			t.Fatal("Wiki 来源新变化未更新 versionStamp")
		}
	}
}
