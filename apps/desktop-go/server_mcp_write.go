package main

// Remote MCP 2.0 的写工具：save_note / organize_items（仅 allowWrite=true 的 Token 可见且可调用）。
//
// 红线（plan §5.1「只整不毁」）：不提供删除与移入回收站；organize_items 只改合集、标签、归档状态与个人批注，
// 绝不触碰条目的 content / transcript；所有写入走 Library 现有的 knowledgeCreate / knowledgeUpdate / knowledgeBulkUpdate，
// 它们自带 writeMu 串行化与 FTS、标签的同步维护。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

const (
	remoteMaxTitleRunes = 200
	remoteMaxNoteRunes  = 4000
	remoteMaxTags       = 20
	remoteMaxTagRunes   = 50
	remoteMaxOrganize   = 100
)

// resolveWriteCollection 解析写入目标合集：只在可见合集里按 id / 名称匹配；
// 找不到且允许创建时新建，并在 selected 模式下把新合集并入 Token 的可见范围（否则新建后自己都看不见）。
func (m *remoteMCP) resolveWriteCollection(ctx context.Context, rec *MCPTokenRecord, ref string, create bool) (id string, created bool, err error) {
	cols, err := m.visibleCollections(ctx, rec.Scope)
	if err != nil {
		return "", false, err
	}
	if c, ok := findCollection(cols, ref); ok {
		return c.ID, false, nil
	}
	if !create {
		return "", false, fmt.Errorf("没有名为「%s」的可见合集（现有：%s）。需要新建请设置 createCollectionIfMissing=true", ref, collectionNames(cols))
	}
	v, err := m.lib.collectionCreate(ctx, CollectionCreateInput{Name: reqString{Valid: true, Val: ref}})
	if err != nil {
		return "", false, err
	}
	id = str(v.(map[string]any)["id"])
	if rec.Scope.Mode == "selected" {
		if err := m.tokens.AddAllowedCollection(rec.ID, id); err != nil {
			return "", false, fmt.Errorf("合集「%s」已创建（id=%s），但写回 Token 可见范围失败：%v", ref, id, err)
		}
		rec.Scope.AllowedCollections = append(rec.Scope.AllowedCollections, id)
	}
	return id, true, nil
}

func cleanTags(tags []string) ([]string, error) {
	out := normalizeTagNames(tags)
	if len(out) > remoteMaxTags {
		return nil, fmt.Errorf("标签最多 %d 个", remoteMaxTags)
	}
	for _, t := range out {
		if len([]rune(t)) > remoteMaxTagRunes {
			return nil, fmt.Errorf("标签「%s」超过 %d 个字符", mcpTruncate(t, 10), remoteMaxTagRunes)
		}
	}
	return out, nil
}

// ── save_note ──

type saveNoteArgs struct {
	Title                     string   `json:"title"`
	Content                   string   `json:"content"`
	UserNote                  string   `json:"userNote"`
	Collection                string   `json:"collection"`
	CreateCollectionIfMissing bool     `json:"createCollectionIfMissing"`
	Tags                      []string `json:"tags"`
}

func toolSaveNote(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any {
	var in saveNoteArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return badArgs(err)
	}
	title := jsTrim(in.Title)
	switch {
	case title == "":
		return badArgs(errors.New("title: 必填"))
	case len([]rune(title)) > remoteMaxTitleRunes:
		return badArgs(fmt.Errorf("title: 不能超过 %d 个字符", remoteMaxTitleRunes))
	case jsTrim(in.Content) == "":
		return badArgs(errors.New("content: 必填（Markdown 正文）"))
	case len([]rune(in.UserNote)) > remoteMaxNoteRunes:
		return badArgs(fmt.Errorf("userNote: 不能超过 %d 个字符", remoteMaxNoteRunes))
	}
	tags, err := cleanTags(in.Tags)
	if err != nil {
		return badArgs(err)
	}
	create := CreateInput{
		Title: optString{Set: true, Val: title}, Content: optString{Set: true, Val: in.Content},
		ItemType: optString{Set: true, Val: "note"}, SourceOrigin: optString{Set: true, Val: sourceOriginAgent},
		UserNote: optString{Set: true, Val: jsTrim(in.UserNote)}, TagNames: optStrings{Set: true, Val: tags},
	}
	var createdCollection string
	collectionName := ""
	if ref := jsTrim(in.Collection); ref != "" {
		id, created, err := m.resolveWriteCollection(ctx, rec, ref, in.CreateCollectionIfMissing)
		if err != nil {
			return mcpToolErr("保存失败：%v", err)
		}
		create.CollectionID = optString{Set: true, Val: id}
		if c, _ := m.lib.collectionGet(ctx, id); c != nil {
			collectionName = str(c.(map[string]any)["name"])
		}
		if created {
			createdCollection = id
		}
	} else if !rec.Scope.visible(nil) {
		return mcpToolErr("保存失败：当前 Token 不允许写入未归合集，请用 collection 指定一个可见合集。")
	}
	v, err := m.lib.knowledgeCreate(ctx, create)
	if err != nil {
		return mcpToolErr("保存失败：%v", err)
	}
	item, _ := v.(map[string]any)
	res := tierFields(itemTier(sourceOriginAgent, ""))
	res["id"], res["title"], res["collection"], res["tags"] = item["id"], title, nilIfEmpty(collectionName), tags
	if createdCollection != "" {
		res["createdCollectionId"] = createdCollection
	}
	return mcpToolJSON(res)
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ── organize_items ──

type organizeArgs struct {
	IDs                       []string `json:"ids"`
	TargetCollection          *string  `json:"targetCollection"`
	CreateCollectionIfMissing bool     `json:"createCollectionIfMissing"`
	AddTags                   []string `json:"addTags"`
	RemoveTags                []string `json:"removeTags"`
	Archive                   *bool    `json:"archive"`
	UserNote                  *string  `json:"userNote"`
	MergeTags                 *struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"mergeTags"`
}

type organizeItem struct {
	id, note string
	tags     []string
}

// appendAgentNote 把 Agent 的批注并入已有批注而不是覆盖：用户亲笔的批注不能被一次整理抹掉。
func appendAgentNote(existing, add string) string {
	existing, add = jsTrim(existing), jsTrim(add)
	switch {
	case existing == "":
		return add
	case strings.Contains(existing, add):
		return existing
	}
	return existing + "\n\n— Agent 补充：" + add
}

func receipt(id string, err string, changes []string) map[string]any {
	if err != "" {
		return map[string]any{"id": id, "ok": false, "error": err}
	}
	return map[string]any{"id": id, "ok": true, "changes": changes}
}

func toolOrganizeItems(ctx context.Context, m *remoteMCP, rec *MCPTokenRecord, raw json.RawMessage) map[string]any {
	var in organizeArgs
	if err := decodeToolArgs(raw, &in); err != nil {
		return badArgs(err)
	}
	ids := uniqueStrings(in.IDs)
	hasOps := in.TargetCollection != nil || len(in.AddTags) > 0 || len(in.RemoveTags) > 0 || in.Archive != nil || in.UserNote != nil
	switch {
	case len(ids) > remoteMaxOrganize:
		return badArgs(fmt.Errorf("ids 一次最多 %d 条", remoteMaxOrganize))
	case len(ids) == 0 && in.MergeTags == nil:
		return badArgs(errors.New("ids 不能为空（或改用 mergeTags）"))
	case len(ids) > 0 && !hasOps:
		return badArgs(errors.New("没有要执行的操作：请给 targetCollection / addTags / removeTags / archive / userNote 之一"))
	case in.UserNote != nil && jsTrim(*in.UserNote) == "":
		return badArgs(errors.New("userNote 不能为空（不提供清除批注的能力）"))
	case in.UserNote != nil && len([]rune(*in.UserNote)) > remoteMaxNoteRunes:
		return badArgs(fmt.Errorf("userNote: 不能超过 %d 个字符", remoteMaxNoteRunes))
	}
	addTags, err1 := cleanTags(in.AddTags)
	removeTags, err2 := cleanTags(in.RemoveTags)
	if err := errors.Join(err1, err2); err != nil {
		return badArgs(err)
	}

	results := []map[string]any{}
	var valid []organizeItem
	for _, id := range ids { // 先逐条校验可见性：不存在与不可见同一句话
		allowed, err := m.lib.aiItemAllowed(ctx, id)
		if err != nil {
			return mcpToolErr("检查来源权限失败")
		}
		if !allowed {
			results = append(results, receipt(id, remoteItemNotFound, nil))
			continue
		}
		got, err := m.lib.knowledgeGet(ctx, id)
		item, _ := got.(map[string]any)
		switch {
		case err != nil:
			results = append(results, receipt(id, "读取失败："+err.Error(), nil))
		case item == nil || item["deletedAt"] != nil || !rec.Scope.visible(item["collectionId"]):
			results = append(results, receipt(id, remoteItemNotFound, nil))
		default:
			valid = append(valid, organizeItem{id: id, note: str(item["userNote"]), tags: mcpTagNames(item["tags"])})
		}
	}

	resp := map[string]any{}
	var update UpdateInput
	if len(valid) > 0 {
		if in.TargetCollection != nil {
			ref := jsTrim(*in.TargetCollection)
			switch {
			case ref == "" && !rec.Scope.visible(nil):
				return mcpToolErr("整理失败：当前 Token 不允许把条目移到未归合集。")
			case ref == "":
				update.CollectionID = optString{Set: true, Null: true}
			default:
				id, created, err := m.resolveWriteCollection(ctx, rec, ref, in.CreateCollectionIfMissing)
				if err != nil {
					return mcpToolErr("整理失败：%v", err)
				}
				update.CollectionID = optString{Set: true, Val: id}
				if created {
					resp["createdCollectionId"] = id
				}
			}
		}
		if in.Archive != nil {
			update.Status = optString{Set: true, Val: map[bool]string{true: "archived", false: "active"}[*in.Archive]}
		}
		for _, it := range valid {
			results = append(results, m.organizeOne(ctx, it, update, addTags, removeTags, in.UserNote))
		}
	}
	ok := 0
	for _, r := range results {
		if r["ok"] == true {
			ok++
		}
	}
	resp["results"], resp["okCount"], resp["failedCount"] = results, ok, len(results)-ok
	if in.MergeTags != nil {
		merged, err := m.mergeTags(ctx, rec, in.MergeTags.From, in.MergeTags.To)
		if err != nil {
			resp["mergeTags"] = map[string]any{"ok": false, "error": err.Error()}
		} else {
			resp["mergeTags"] = merged
		}
	}
	out := mcpToolJSON(resp)
	if ok == 0 && len(results) > 0 {
		out["isError"] = true // 一条都没成功：不能表现成成功
	}
	return out
}

// organizeOne 对一条条目应用整理：只设置变化的字段，content / transcript 永远不进 UpdateInput。
func (m *remoteMCP) organizeOne(ctx context.Context, it organizeItem, base UpdateInput, add, remove []string, note *string) map[string]any {
	upd := base
	var changes []string
	if upd.CollectionID.Set {
		changes = append(changes, "移动合集")
	}
	if upd.Status.Set {
		changes = append(changes, "归档状态："+upd.Status.Val)
	}
	if len(add) > 0 || len(remove) > 0 {
		drop := map[string]bool{}
		for _, t := range remove {
			drop[strings.ToLower(t)] = true
		}
		var kept []string
		for _, t := range it.tags {
			if !drop[strings.ToLower(t)] {
				kept = append(kept, t)
			}
		}
		upd.TagNames = optStrings{Set: true, Val: append(kept, add...)}
		changes = append(changes, "标签")
	}
	if note != nil {
		upd.UserNote = optString{Set: true, Val: appendAgentNote(it.note, *note)}
		changes = append(changes, "个人批注")
	}
	if v, err := m.lib.knowledgeUpdate(ctx, it.id, upd); err != nil {
		return receipt(it.id, "写入失败："+err.Error(), nil)
	} else if v == nil {
		return receipt(it.id, remoteItemNotFound, nil)
	}
	return receipt(it.id, "", changes)
}

// mergeTags 把可见条目上的标签 from 迁移成 to。from 标签只有在没有任何条目（含私有、回收站里的）再引用时才删除全局记录。
func (m *remoteMCP) mergeTags(ctx context.Context, rec *MCPTokenRecord, from, to string) (map[string]any, error) {
	from, to = jsTrim(from), jsTrim(to)
	if from == "" || to == "" {
		return nil, errors.New("mergeTags 需要 from 与 to")
	}
	if strings.EqualFold(from, to) {
		return nil, errors.New("mergeTags 的 from 与 to 不能相同")
	}
	if _, err := cleanTags([]string{to}); err != nil {
		return nil, err
	}
	rows, err := m.lib.db.Query(ctx, "SELECT id FROM tags WHERE LOWER(name) = LOWER(?)", from)
	if err != nil {
		return nil, err
	}
	if len(rows.Values) == 0 {
		return map[string]any{"ok": true, "migrated": 0, "fromTagRemoved": false}, nil
	}
	fromID := str(rows.Values[0][0])
	vis, args := rec.Scope.sqlVisible("i.collection_id")
	vis += m.privacySQL("i.id")
	items, err := m.lib.db.Query(ctx, `SELECT i.id FROM knowledge_items i JOIN knowledge_item_tags kit ON kit.item_id = i.id
		WHERE kit.tag_id = ? AND i.deleted_at IS NULL AND `+vis, append([]any{fromID}, args...)...)
	if err != nil {
		return nil, err
	}
	migrated := make([]string, 0, len(items.Values))
	for _, r := range items.Values {
		migrated = append(migrated, str(r[0]))
	}
	if len(migrated) > 0 {
		if _, err := m.lib.knowledgeBulkUpdate(ctx, migrated, BulkUpdateInput{
			AddTagNames: optStrings{Set: true, Val: []string{to}}, RemoveTagNames: optStrings{Set: true, Val: []string{from}},
		}); err != nil {
			return nil, err
		}
	}
	removed, err := m.removeTagIfUnused(ctx, fromID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "migrated": len(migrated), "fromTagRemoved": removed}, nil
}

func (m *remoteMCP) removeTagIfUnused(ctx context.Context, tagID string) (bool, error) {
	m.lib.writeMu.Lock()
	defer m.lib.writeMu.Unlock()
	rows, err := m.lib.db.Query(ctx, "SELECT COUNT(*) FROM knowledge_item_tags WHERE tag_id = ?", tagID)
	if err != nil {
		return false, err
	}
	if asInt(rows.Values[0][0]) > 0 {
		return false, nil
	}
	res, err := m.lib.db.Transaction(ctx, []sqlite.Statement{
		tombstoneStmt(tombstoneTag, tagID, nowMs()),
		{SQL: "DELETE FROM tags WHERE id = ?", Args: []any{tagID}},
	})
	if err != nil {
		return false, err
	}
	return res[1].Changes > 0, nil
}
