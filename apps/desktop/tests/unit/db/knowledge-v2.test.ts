import { describe, expect, it } from "vitest";
import DatabaseAdapter from "@guizhi/db/adapter";
import { SCHEMA_INDEXES, SCHEMA_TABLES } from "@guizhi/db/schema";
import { MIGRATIONS, runMigrations } from "@guizhi/db/migrations";
import { KnowledgeItemDB } from "@guizhi/db/knowledge";
import { CollectionDB } from "@guizhi/db/collection";
import { TagDB } from "@guizhi/db/tag";
import { WikiDB } from "@guizhi/db/wiki";

/**
 * 归知 2.0 / M1-0：条目批注与来源、整理视角筛选、删除墓碑、迁移 0040。
 * Go 侧同名行为见 apps/desktop-go/knowledge_v2_test.go，两边契约必须一致。
 */

const MIGRATION_0040 = "0040-v2-user-note-and-sync-tombstones";
const DAY_MS = 24 * 60 * 60 * 1000;

function createDb(): DatabaseAdapter.Database {
  const db = new DatabaseAdapter(":memory:");
  db.pragma("foreign_keys = ON");
  db.exec(SCHEMA_TABLES);
  db.exec(SCHEMA_INDEXES);
  return db;
}

function tombstones(db: DatabaseAdapter.Database): string[] {
  return (
    db.all(
      "SELECT entity_type, entity_id FROM sync_tombstones ORDER BY entity_type, entity_id",
    ) as Array<{ entity_type: string; entity_id: string }>
  ).map((r) => `${r.entity_type}:${r.entity_id}`);
}

describe("条目批注与信源来源", () => {
  it("默认 manual；批注可检索，更新后索引同步刷新", () => {
    const items = new KnowledgeItemDB(createDb());
    const created = items.create({ title: "普通标题", content: "正文", userNote: "noteprobexyz 我的看法" });
    expect(created.userNote).toBe("noteprobexyz 我的看法");
    expect(created.sourceOrigin).toBe("manual");
    expect(items.list({ scope: "all", search: "noteprobexyz" }).entries.map((e) => e.id)).toEqual([created.id]);

    items.update(created.id, { userNote: "freshnoteabc" });
    expect(items.list({ scope: "all", search: "noteprobexyz" }).entries).toHaveLength(0);
    const hit = items.list({ scope: "all", search: "freshnoteabc" }).entries;
    expect(hit.map((e) => e.id)).toEqual([created.id]);
    expect(hit[0].userNote).toBe("freshnoteabc");
    expect(hit[0].sourceOrigin).toBe("manual");
  });

  it("批注命中与标题同权重，排在只有正文命中的条目之前（即便更旧）", () => {
    const db = createDb();
    const items = new KnowledgeItemDB(db);
    const body = items.create({ title: "普通标题", content: "含 noteprobe 的正文" });
    const note = items.create({ title: "另一个标题", content: "没有关键词", userNote: "我的批注 noteprobe" });
    db.run("UPDATE knowledge_items SET updated_at = 1000 WHERE id = ?", note.id);
    const ids = items.list({ scope: "all", search: "noteprobe" }).entries.map((e) => e.id);
    expect(ids).toEqual([note.id, body.id]);
  });

  it("来源取值受校验：非法值报错且不入库；agent / capture 合法", () => {
    const db = createDb();
    const items = new KnowledgeItemDB(db);
    expect(items.create({ title: "剪藏", sourceOrigin: "capture" }).sourceOrigin).toBe("capture");
    const agent = items.create({ title: "agent 写的", sourceOrigin: "agent" });
    expect(agent.sourceOrigin).toBe("agent");
    const before = (db.get("SELECT COUNT(*) AS c FROM knowledge_items") as { c: number }).c;
    // @ts-expect-error 故意传入非法来源
    expect(() => items.create({ title: "x", sourceOrigin: "robot" })).toThrow(/sourceOrigin/);
    expect((db.get("SELECT COUNT(*) AS c FROM knowledge_items") as { c: number }).c).toBe(before);
    // @ts-expect-error 故意传入非法来源
    expect(() => items.update(agent.id, { sourceOrigin: "robot" })).toThrow(/sourceOrigin/);
    expect(items.update(agent.id, { sourceOrigin: "manual" })?.sourceOrigin).toBe("manual");
  });
});

describe("整理视角筛选", () => {
  function seed() {
    const db = createDb();
    const items = new KnowledgeItemDB(db);
    const collection = new CollectionDB(db).create({ name: "合集" });
    const old = Date.now() - 45 * DAY_MS;
    const mk = (
      title: string,
      origin: "manual" | "agent" | "capture",
      opts: { note?: string; collectionId?: string; favorite?: boolean; updatedAt?: number } = {},
    ) => {
      const item = items.create({
        title,
        content: title,
        sourceOrigin: origin,
        userNote: opts.note,
        collectionId: opts.collectionId,
      });
      db.run("UPDATE knowledge_items SET is_favorite = ?, updated_at = ? WHERE id = ?", opts.favorite ? 1 : 0, opts.updatedAt ?? old, item.id);
      return item.id;
    };
    const ids = {
      stale: mk("待消化", "capture"),
      withNote: mk("有批注", "capture", { note: "读过了" }),
      inColl: mk("已归类", "capture", { collectionId: collection.id }),
      fav: mk("已收藏", "capture", { favorite: true }),
      recent: mk("刚采集", "capture", { updatedAt: Date.now() }),
      manual: mk("手写笔记", "manual"),
    };
    return { items, ids };
  }
  const idsOf = (items: KnowledgeItemDB, q: Parameters<KnowledgeItemDB["list"]>[0]) =>
    items.list(q).entries.map((e) => e.id).sort();

  it("staleUnreviewed：capture + 无批注 + 未归合集 + 未收藏 + 超期（默认 30 天）", () => {
    const { items, ids } = seed();
    expect(idsOf(items, { scope: "all", staleUnreviewed: true })).toEqual([ids.stale]);
    expect(idsOf(items, { scope: "all", staleUnreviewed: true, staleDays: 60 })).toEqual([]);
    expect(idsOf(items, { scope: "all", staleUnreviewed: true, staleDays: 40 })).toEqual([ids.stale]);
    // 非正数回落到默认 30 天
    expect(idsOf(items, { scope: "all", staleUnreviewed: true, staleDays: 0 })).toEqual([ids.stale]);
  });

  it("sourceOrigin 与 uncategorizedOnly 可单用也可组合", () => {
    const { items, ids } = seed();
    expect(idsOf(items, { scope: "all", sourceOrigin: "manual" })).toEqual([ids.manual]);
    expect(idsOf(items, { scope: "all", sourceOrigin: "capture" })).toEqual(
      [ids.stale, ids.withNote, ids.inColl, ids.fav, ids.recent].sort(),
    );
    expect(idsOf(items, { scope: "all", uncategorizedOnly: true })).toEqual(
      [ids.stale, ids.withNote, ids.fav, ids.recent, ids.manual].sort(),
    );
    expect(idsOf(items, { scope: "all", sourceOrigin: "capture", uncategorizedOnly: true })).toEqual(
      [ids.stale, ids.withNote, ids.fav, ids.recent].sort(),
    );
    // @ts-expect-error 故意传入非法来源
    expect(() => items.list({ scope: "all", sourceOrigin: "robot" })).toThrow(/sourceOrigin/);
  });

  it("新筛选进入游标指纹：换筛选后复用旧游标会报错", () => {
    const { items } = seed();
    const page = items.list({ scope: "all", sourceOrigin: "capture", limit: 1 });
    expect(page.nextCursor).toBeTruthy();
    expect(() =>
      items.list({ scope: "all", sourceOrigin: "manual", limit: 1, cursor: page.nextCursor }),
    ).toThrow();
    // 同一筛选沿用游标正常翻页
    expect(items.list({ scope: "all", sourceOrigin: "capture", limit: 1, cursor: page.nextCursor }).entries).toHaveLength(1);
  });
});

describe("删除墓碑", () => {
  it("只有永久删除写墓碑；回收站、还原不写；不存在的实体不写；重复删除只留一条", () => {
    const db = createDb();
    const items = new KnowledgeItemDB(db);
    const a = items.create({ title: "A" });
    const b = items.create({ title: "B" });
    const collections = new CollectionDB(db);
    const tags = new TagDB(db);
    const collection = collections.create({ name: "合集" });
    const tag = tags.create({ name: "标签" });
    db.run(
      "INSERT INTO wiki_pages (id, title, normalized_title, generated_at, created_at, updated_at) VALUES ('w1', '页面', '页面', 1, 1, 1)",
    );

    items.moveToTrash([a.id]);
    items.restore([a.id]);
    expect(tombstones(db)).toEqual([]);

    expect(items.deleteForever([a.id, "no-such-item"])).toBe(1);
    expect(collections.delete(collection.id)).toBe(true);
    expect(tags.delete(tag.id)).toBe(true);
    expect(new WikiDB(db).deletePage("w1")).toBe(true);
    expect(tombstones(db)).toEqual([
      `collection:${collection.id}`,
      `item:${a.id}`,
      `tag:${tag.id}`,
      "wiki_page:w1",
    ]);
    expect(tombstones(db)).not.toContain(`item:${b.id}`);

    expect(collections.delete(collection.id)).toBe(false);
    expect(tombstones(db)).toHaveLength(4);

    // ID 复用后再次删除：仍只有一条，时间取最新
    db.run(
      "INSERT INTO collections (id, name, sort_order, created_at, updated_at) VALUES (?, '合集', 1, 1, 1)",
      collection.id,
    );
    collections.delete(collection.id);
    expect(
      (db.get("SELECT COUNT(*) AS c FROM sync_tombstones WHERE entity_type = 'collection' AND entity_id = ?", collection.id) as { c: number }).c,
    ).toBe(1);
  });
});

describe("迁移 0040", () => {
  /** 造 0039 形态的库：去掉新列与墓碑表，FTS 换回四列。 */
  function createPre0040Db(): DatabaseAdapter.Database {
    const db = createDb();
    db.exec("DROP TABLE knowledge_fts");
    db.exec("DROP TABLE IF EXISTS knowledge_fts_map");
    db.exec("DROP TABLE sync_tombstones");
    db.exec("ALTER TABLE knowledge_items DROP COLUMN user_note");
    db.exec("ALTER TABLE knowledge_items DROP COLUMN source_origin");
    db.exec("CREATE VIRTUAL TABLE knowledge_fts USING fts5(item_id UNINDEXED, title, content, tags)");
    db.exec("CREATE TABLE knowledge_fts_map (item_id TEXT PRIMARY KEY, fts_rowid INTEGER NOT NULL)");
    db.exec("CREATE TABLE schema_migrations(name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)");
    for (const m of MIGRATIONS.filter((x) => x.name !== MIGRATION_0040)) {
      db.run("INSERT INTO schema_migrations VALUES (?, ?)", m.name, 1);
    }
    const now = Date.now();
    for (const [id, title] of [["clip", "剪藏条目"], ["own", "自己写的"], ["dup", "有重复索引行"]]) {
      db.run(
        "INSERT INTO knowledge_items (id, title, content, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
        id, title, `${title}的正文`, now, now,
      );
    }
    db.run(
      "INSERT INTO source_records (id, item_id, source_type, captured_at) VALUES ('s1', 'clip', 'url', ?)",
      now,
    );
    const fts = (id: string, title: string, content: string) => {
      const r = db.run("INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES (?, ?, ?, '')", id, title, content);
      db.run("INSERT OR REPLACE INTO knowledge_fts_map (item_id, fts_rowid) VALUES (?, ?)", id, Number(r.lastInsertRowid));
    };
    fts("clip", "剪 藏 条 目", "剪藏正文");
    fts("own", "自 己 写 的", "自己写的正文");
    db.run("INSERT INTO knowledge_fts (item_id, title, content, tags) VALUES ('dup', 'old', 'old', '')");
    fts("dup", "new", "new");
    return db;
  }

  function check(db: DatabaseAdapter.Database): void {
    const origins = Object.fromEntries(
      (db.all("SELECT id, source_origin, user_note FROM knowledge_items") as Array<{ id: string; source_origin: string; user_note: string }>).map(
        (r) => [r.id, `${r.source_origin}|${r.user_note}`],
      ),
    );
    expect(origins).toEqual({ clip: "capture|", own: "manual|", dup: "manual|" });
    const cols = (db.all("SELECT name FROM pragma_table_info('knowledge_fts')") as Array<{ name: string }>).map((c) => c.name);
    expect(cols).toEqual(["item_id", "title", "user_note", "content", "tags"]);
    const rows = db.all("SELECT item_id, title, user_note, content FROM knowledge_fts ORDER BY item_id") as Array<Record<string, string>>;
    expect(rows).toEqual([
      { item_id: "clip", title: "剪 藏 条 目", user_note: "", content: "剪藏正文" },
      { item_id: "dup", title: "new", user_note: "", content: "new" }, // 重复行只留最新
      { item_id: "own", title: "自 己 写 的", user_note: "", content: "自己写的正文" },
    ]);
    expect(
      (db.get("SELECT COUNT(*) AS c FROM knowledge_fts_map m JOIN knowledge_fts f ON f.rowid = m.fts_rowid AND f.item_id = m.item_id") as { c: number }).c,
    ).toBe(3);
    expect((db.get("SELECT COUNT(*) AS c FROM sqlite_master WHERE name = 'sync_tombstones'") as { c: number }).c).toBe(1);
  }

  it("回填 source_origin、五列 FTS 保留既有行并去重，重放幂等", () => {
    const db = createPre0040Db();
    expect(runMigrations(db)).toEqual([MIGRATION_0040]);
    check(db);
    db.run("DELETE FROM schema_migrations WHERE name = ?", MIGRATION_0040);
    expect(runMigrations(db)).toEqual([MIGRATION_0040]);
    check(db);
  });
});
