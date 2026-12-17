package main

import (
	"context"
	"strings"
	"testing"
)

func TestStep76LocalTriageCandidatesTaxonomyDismissAndBatchAccounting(t *testing.T) {
	f := newServerFixture(t, testMasterKey, "", nil)
	ctx, l := context.Background(), f.rt.Lib

	// 准备已有合集与存量标签，以及已有已归类样本（作为本地分类证据，不启动任何索引或模型调用）。
	v2Exec(t, l, "INSERT INTO collections(id,name,sort_order,created_at,updated_at) VALUES('col-docker','Docker 容器',1,1,1)")
	v2Exec(t, l, "INSERT INTO tags(id,name,color_key,created_at,updated_at) VALUES('tag-nginx','Nginx','blue',1,1),('tag-podman','Podman','green',1,1)")
	v2CreateItem(t, l, CreateInput{
		Title:        optStr("Docker Compose 基础"),
		Content:      optStr("docker compose nginx reverse proxy container networking"),
		CollectionID: optStr("col-docker"),
	})

	// 1. 相同链接的两条资料
	urlA := v2CreateItem(t, l, CreateInput{Title: optStr("指南链接 A"), Content: optStr("链接指南首版内容")})
	urlB := v2CreateItem(t, l, CreateInput{Title: optStr("指南链接 B"), Content: optStr("链接指南补充说明")})
	v2Exec(t, l, "INSERT INTO source_records(id,item_id,source_type,source_uri,normalized_uri,captured_at) VALUES('sr1',?,'url','https://docs.example.test/guide','https://docs.example.test/guide',10),('sr2',?,'url','https://docs.example.test/guide?ref=1','https://docs.example.test/guide',20)", urlA, urlB)

	// 2. 同内容异标题
	sameA := v2CreateItem(t, l, CreateInput{Title: optStr("备份脚本清单"), Content: optStr("sqlite3 backup.db vacuum into snapshot.db 校验完成")})
	sameB := v2CreateItem(t, l, CreateInput{Title: optStr("数据库快照步骤（转载）"), Content: optStr("sqlite3 backup.db vacuum into snapshot.db 校验完成")})

	// 3. 相似但版本不同（近似不等于重复），同时应命中已有合集 Docker 与存量标签 Nginx
	ver1 := v2CreateItem(t, l, CreateInput{
		Title:   optStr("Docker Nginx 反代配置指南"),
		Content: optStr("版本：v1.4\n超时：30s\ndocker compose nginx proxy upstream keepalive config guide"),
	})
	ver2 := v2CreateItem(t, l, CreateInput{
		Title:   optStr("Docker Nginx 反代配置指南"),
		Content: optStr("版本：v2.1\n超时：120s\ndocker compose nginx proxy upstream keepalive config guide"),
	})

	// 确认纯本地证据，零 AI 账本流水、零新建向量。
	res := f.postJSON("/api/triage/suggestions", map[string]any{}, 200)
	if res["localEvidenceOnly"] != true || v2Count(t, l, "SELECT count(*) FROM server_ai_attempts") != 0 ||
		v2Count(t, l, "SELECT count(*) FROM knowledge_vector_parts") != 0 {
		t.Fatalf("整理建议不应触发 AI 或新索引: %v", res)
	}
	items := res["items"].([]any)
	findItem := func(id string) map[string]any {
		for _, raw := range items {
			m := raw.(map[string]any)
			if m["itemId"] == id {
				return m
			}
		}
		return nil
	}

	// 核对三类候选：same_url / same_content_diff_title / similar_version_diff (approximate=true!)
	rURL := findItem(urlA)
	if rURL == nil || rURL["candidates"].([]any)[0].(map[string]any)["kind"] != "same_url" {
		t.Fatalf("未检出相同链接候选: %v", rURL)
	}
	rSame := findItem(sameA)
	if rSame == nil || rSame["candidates"].([]any)[0].(map[string]any)["kind"] != "same_content_diff_title" {
		t.Fatalf("未检出同内容异标题候选: %v", rSame)
	}
	rVer := findItem(ver1)
	if rVer == nil {
		t.Fatalf("未检出版本近似候选与分类建议")
	}
	verCand := rVer["candidates"].([]any)[0].(map[string]any)
	if verCand["kind"] != "similar_version_diff" || verCand["approximate"] != true ||
		!strings.Contains(strings.Join(toStringSlice(verCand["differences"]), ";"), "v1.4") {
		t.Fatalf("相似但版本不同候选未标近似或缺少差异证据: %v", verCand)
	}
	sugCol, _ := rVer["suggestedCollection"].(map[string]any)
	if sugCol == nil || sugCol["targetId"] != "col-docker" {
		t.Fatalf("未复用已有合集建议: %v", rVer)
	}
	sugTags := rVer["suggestedTags"].([]any)
	if len(sugTags) != 1 || sugTags[0].(map[string]any)["targetId"] != "tag-nginx" {
		t.Fatalf("未复用存量标签建议: %v", sugTags)
	}

	// 忽略候选后不再出现；若条目后续被编辑，则自动重现。
	f.postJSON("/api/triage/dismiss", map[string]any{
		"kind": "same_content_diff_title", "itemId": sameA, "targetId": sameB,
		"itemUpdatedAt": rSame["updatedAt"], "targetUpdatedAt": verTargetUpdated(rSame, sameB),
	}, 200)
	afterDismiss := f.postJSON("/api/triage/suggestions", map[string]any{"itemId": sameA}, 200)
	if asInt(afterDismiss["totalCandidates"]) != 0 {
		t.Fatalf("忽略后仍展示同一候选: %v", afterDismiss)
	}
	if _, err := l.knowledgeUpdate(ctx, sameA, UpdateInput{Title: optStr("备份脚本清单（改名后）")}); err != nil {
		t.Fatal(err)
	}
	afterEdit := f.postJSON("/api/triage/suggestions", map[string]any{"itemId": sameA}, 200)
	if asInt(afterEdit["totalCandidates"]) != 1 {
		t.Fatalf("条目编辑后应重新核对候选: %v", afterEdit)
	}

	// 批量采纳逐条记账：1 条成功 + 1 条并发冲突 + 1 条目标合集不存在 -> ok=false，成功项落库，失败项不吞且不中断循环。
	ver1Upd := asInt(rVer["updatedAt"])
	ver2Upd := v2Count(t, l, "SELECT updated_at FROM knowledge_items WHERE id=?", ver2)
	// 制造 ver2 并发编辑
	if _, err := l.knowledgeUpdate(ctx, ver2, UpdateInput{Title: optStr("并发修改后的指南")}); err != nil {
		t.Fatal(err)
	}
	badCol := "col-nonexistent"
	goodCol := "col-docker"
	batch := f.postJSON("/api/triage/apply", map[string]any{
		"actions": []any{
			map[string]any{"itemId": ver1, "expectedUpdatedAt": ver1Upd, "collectionId": goodCol, "addTagIds": []string{"tag-nginx"}},
			map[string]any{"itemId": ver2, "expectedUpdatedAt": ver2Upd, "collectionId": goodCol},
			map[string]any{"itemId": urlA, "expectedUpdatedAt": asInt(rURL["updatedAt"]), "collectionId": badCol},
		},
	}, 200)
	if batch["ok"] != false || asInt(batch["succeeded"]) != 1 || asInt(batch["failed"]) != 2 {
		t.Fatalf("部分失败批次记账错误: %v", batch)
	}
	resList := batch["results"].([]any)
	if resList[0].(map[string]any)["ok"] != true ||
		resList[1].(map[string]any)["ok"] != false || !strings.Contains(str(resList[1].(map[string]any)["error"]), "并发编辑") ||
		resList[2].(map[string]any)["ok"] != false || !strings.Contains(str(resList[2].(map[string]any)["error"]), "合集不存在") {
		t.Fatalf("逐条结果明细不准确: %v", resList)
	}
	// 验证 ver1 已成功归入 col-docker 并加上 tag-nginx，且未删除或合并 ver2/urlA/sameB。
	if v2Count(t, l, "SELECT count(*) FROM knowledge_items WHERE id=? AND collection_id='col-docker'", ver1) != 1 ||
		v2Count(t, l, "SELECT count(*) FROM knowledge_item_tags WHERE item_id=? AND tag_id='tag-nginx'", ver1) != 1 ||
		v2Count(t, l, "SELECT count(*) FROM knowledge_items WHERE deleted_at IS NULL") != 7 {
		t.Fatal("采纳结果异常或发生了未授权删除/合并")
	}
}

func toStringSlice(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, str(x))
	}
	return out
}

func verTargetUpdated(report map[string]any, targetID string) any {
	for _, c := range report["candidates"].([]any) {
		m := c.(map[string]any)
		if m["targetId"] == targetID {
			return m["targetUpdatedAt"]
		}
	}
	return 0
}
