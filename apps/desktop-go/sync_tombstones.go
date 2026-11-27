package main

// 同步删除墓碑（归知 2.0 / M1-0）：条目、合集、标签、Wiki 页被「物理删除」时，在同一事务里写入 sync_tombstones，
// 供 M2 移动端增量同步（/api/sync/changes）清理本地缓存。回收站里的软删条目不是墓碑，restore 后也不会有墓碑。
// 对应 TS：packages/db/src/sync-tombstones-schema.ts。

import (
	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 墓碑的实体类型。
const (
	tombstoneItem       = "item"
	tombstoneCollection = "collection"
	tombstoneTag        = "tag"
	tombstoneWikiPage   = "wiki_page"
)

// tombstoneTables 把实体类型映射到主表（固定白名单，表名不来自外部输入）。
var tombstoneTables = map[string]string{
	tombstoneItem:       "knowledge_items",
	tombstoneCollection: "collections",
	tombstoneTag:        "tags",
	tombstoneWikiPage:   "wiki_pages",
}

// tombstoneStmt 返回「若该实体存在，则记一条墓碑」的语句；必须排在对应 DELETE 之前、同一个事务里。
// 实体不存在时不写墓碑（删除一个本就不存在的 ID 不产生同步事件）；重复删除同一 ID 以最新时间为准。
func tombstoneStmt(entityType, id string, now int64) sqlite.Statement {
	table := tombstoneTables[entityType]
	return sqlite.Statement{
		SQL:  "INSERT OR REPLACE INTO sync_tombstones (entity_type, entity_id, deleted_at) SELECT ?, id, ? FROM " + table + " WHERE id = ?",
		Args: []any{entityType, now, id},
	}
}
