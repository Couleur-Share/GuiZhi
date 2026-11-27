/**
 * 同步删除墓碑（归知 2.0 / M1-0）：只记录已「彻底删除」的实体 ID 与时间，
 * 供 M2 移动端增量同步清理本地缓存。回收站里的软删条目不是墓碑。
 *
 * entity_type 取值：item / collection / tag / wiki_page。
 * 表结构必须与 apps/desktop-go/schema_gen.go 的 syncTombstonesSchema 逐字一致。
 */
export const SYNC_TOMBSTONES_SCHEMA = `
CREATE TABLE IF NOT EXISTS sync_tombstones (
  entity_type TEXT NOT NULL,
  entity_id TEXT NOT NULL,
  deleted_at INTEGER NOT NULL,
  PRIMARY KEY (entity_type, entity_id)
);
CREATE INDEX IF NOT EXISTS idx_sync_tombstones_deleted ON sync_tombstones(deleted_at);
`;

/** 墓碑实体类型 */
export type SyncTombstoneEntity = "item" | "collection" | "tag" | "wiki_page";

/** 墓碑实体类型对应的主表（固定白名单，表名不来自外部输入）。 */
const TOMBSTONE_TABLES: Record<SyncTombstoneEntity, string> = {
  item: "knowledge_items",
  collection: "collections",
  tag: "tags",
  wiki_page: "wiki_pages",
};

/**
 * 若该实体存在则记一条墓碑；必须在同一事务里排在对应 DELETE 之前调用。
 * 实体不存在时不写（删除一个本就不存在的 ID 不产生同步事件）；重复删除同一 ID 以最新时间为准。
 * 与 apps/desktop-go/sync_tombstones.go 的 tombstoneStmt 语义一致。
 */
export function recordTombstone(
  db: { run(sql: string, ...params: unknown[]): unknown },
  entityType: SyncTombstoneEntity,
  id: string,
  now: number = Date.now(),
): void {
  db.run(
    `INSERT OR REPLACE INTO sync_tombstones (entity_type, entity_id, deleted_at)
     SELECT ?, id, ? FROM ${TOMBSTONE_TABLES[entityType]} WHERE id = ?`,
    entityType,
    now,
    id,
  );
}
