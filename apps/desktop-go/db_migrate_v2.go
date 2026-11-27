package main

// 迁移 0040-v2-user-note-and-sync-tombstones（归知 2.0 / M1-0），对应 packages/db/src/migrations.ts 的 migrateV2UserNoteAndTombstones：
//   - knowledge_items 增加 user_note（个人批注）与 source_origin（manual / agent / capture），存量行按「有无来源记录」回填；
//   - 新建 sync_tombstones（M2 增量同步用的删除墓碑）；
//   - knowledge_fts 升级为 (item_id UNINDEXED, title, user_note, content, tags) 五列。
// 全部幂等：迁移重放（崩溃续跑、清掉记录重跑）不会重复回填或重建索引。

import (
	"context"
)

func migrateV2UserNote(ctx context.Context, r sqlRunner) error {
	if err := addColumnIfMissing(ctx, r, "knowledge_items", "user_note", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumnIfMissing(ctx, r, "knowledge_items", "source_origin", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if ok, err := hasColumn(ctx, r, "knowledge_items", "source_origin"); err != nil {
		return err
	} else if ok {
		// 只回填尚未标记的行：有来源记录的是外部采集，其余视为用户原创。
		origin := "'manual'"
		if def, err := getTableDefinition(ctx, r, "source_records"); err != nil {
			return err
		} else if def != "" {
			origin = "CASE WHEN EXISTS(SELECT 1 FROM source_records sr WHERE sr.item_id = knowledge_items.id) THEN 'capture' ELSE 'manual' END"
		}
		if _, err := r.ExecContext(ctx, "UPDATE knowledge_items SET source_origin = "+origin+" WHERE source_origin = ''"); err != nil {
			return err
		}
	}
	if _, err := r.ExecContext(ctx, syncTombstonesSchema); err != nil {
		return err
	}
	return upgradeKnowledgeFtsWithUserNote(ctx, r)
}

// upgradeKnowledgeFtsWithUserNote：FTS5 不能 ALTER 加列，新建五列表 → 拷贝既有（已分词的）行 → 换名 → 重建 item_id→rowid 映射。
// 同一条目有重复索引行时只保留最新一行。库里还没有 knowledge_fts（全新安装，由 schemaIndexes 直接建五列表）则跳过；
// 缺失索引行的条目由启动时的 backfillMissingKnowledgeFts 补齐（该路径已按 SegmentTextForFts 写入 user_note 列）。
func upgradeKnowledgeFtsWithUserNote(ctx context.Context, r sqlRunner) error {
	def, err := getTableDefinition(ctx, r, "knowledge_fts")
	if err != nil || def == "" {
		return err
	}
	if ok, err := hasColumn(ctx, r, "knowledge_fts", "user_note"); err != nil || ok {
		return err
	}
	return execAll(ctx, r,
		`CREATE VIRTUAL TABLE knowledge_fts_v40 USING fts5(item_id UNINDEXED, title, user_note, content, tags)`,
		`INSERT INTO knowledge_fts_v40 (item_id, title, user_note, content, tags)
      SELECT item_id, title, '', content, tags FROM knowledge_fts
      WHERE rowid IN (SELECT MAX(rowid) FROM knowledge_fts WHERE item_id IS NOT NULL GROUP BY item_id)`,
		`DROP TABLE knowledge_fts`,
		`ALTER TABLE knowledge_fts_v40 RENAME TO knowledge_fts`,
		`CREATE TABLE IF NOT EXISTS knowledge_fts_map (item_id TEXT PRIMARY KEY, fts_rowid INTEGER NOT NULL)`,
		`DELETE FROM knowledge_fts_map`,
		`INSERT INTO knowledge_fts_map (item_id, fts_rowid) SELECT item_id, rowid FROM knowledge_fts WHERE item_id IS NOT NULL`,
	)
}
