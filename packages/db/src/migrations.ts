import { KNOWLEDGE_BATCH_SCHEMA } from "./knowledge-batch-log";
import { SOURCE_REVISIONS_SCHEMA } from "./source-revisions";
import { VECTOR_PARTS_SCHEMA } from "./vector-parts-schema";
import { SYNC_TOMBSTONES_SCHEMA } from "./sync-tombstones-schema";
import { migrateAskHistory } from "./ask-history";
import { WIKI_COMPILER_SCHEMA, WIKI_INVALIDATION_TRIGGERS } from "./wiki-compiler-schema";
import { ASK_EVIDENCE_SCHEMA } from "./ask-evidence";
import { THEMED_READING_SCHEMA } from "./themed-reading-schema";
import { MOBILE_CAPTURE_SCHEMA } from "./mobile-capture-schema";
import { migrateWebCapture, WEB_SNAPSHOT_SCHEMA } from "./web-capture-schema";
import { RESEARCH_EVIDENCE_SCHEMA, RESEARCH_DOCUMENT_SCHEMA, RESEARCH_SERIES_SCHEMA } from "./research-workflow-schema";
/**
 * Schema 迁移执行器。
 *
 * 新表靠 `CREATE TABLE IF NOT EXISTS` 就能覆盖新老库，但**列级变更不行**：
 * 给既有表加一列时，`IF NOT EXISTS` 会整条跳过，新列只对全新安装生效，
 * 老用户升级后一读新列就 `no such column`。这里补上真正的执行器。
 *
 * 约定：
 * - 每条迁移必须幂等。老库可能已经有目标列（历史上直接改过 schema.ts），
 *   所以统一用 `addColumnIfMissing` 之类的守卫，而不是裸 ALTER。
 * - 迁移只做结构演进与数据修复，不做业务逻辑。
 * - 追加迁移只能加在数组末尾，`name` 一旦发布不可更改。
 */
import { resolveSourcePlatform } from "@guizhi/shared/utils/source-platforms";
import type Database from "./adapter";
import { backfillSourceAccessUris } from "./source-access";

export interface Migration {
  /** 唯一名称，写入 schema_migrations 后不可更改 */
  name: string;
  /**
   * 执行期间关闭外键强制（重建表类迁移必须开启）。
   *
   * SQLite 改不了已有的 CHECK / 外键约束，只能「建新表 → 拷数据 → 删旧表 →
   * 改名」。但开着 `foreign_keys` 时 `DROP TABLE` 会先隐式 DELETE 一遍，
   * 把所有 ON DELETE CASCADE 的子表数据（标签关联、来源记录、Wiki 关联、
   * 语义向量）一并清空。而 `PRAGMA foreign_keys` 在事务内是空操作，
   * 必须由执行器在 BEGIN 之前关掉、COMMIT 之后恢复。
   *
   * 开启后本执行器会在提交前跑 `PRAGMA foreign_key_check`，
   * 留下孤儿行就整条回滚。
   */
  foreignKeysOff?: boolean;
  up: (db: Database.Database) => void;
}

interface ColumnRow {
  name: string;
}

/** 表是否已有该列（迁移幂等的基础） */
export function hasColumn(
  db: Database.Database,
  table: string,
  column: string,
): boolean {
  const rows = db.all(`PRAGMA table_info(${table})`) as ColumnRow[];
  return rows.some((row) => row.name === column);
}

/**
 * 缺列才加；已存在时静默跳过。
 *
 * 表本身不存在也跳过：迁移在 SCHEMA_TABLES 之后执行，正常库里表一定在；
 * 只建了半个库的单测不该因此炸掉整条迁移链。
 */
export function addColumnIfMissing(
  db: Database.Database,
  table: string,
  column: string,
  definition: string,
): void {
  const rows = db.all(`PRAGMA table_info(${table})`) as ColumnRow[];
  if (rows.length === 0 || rows.some((row) => row.name === column)) {
    return;
  }
  db.run(`ALTER TABLE ${table} ADD COLUMN ${column} ${definition}`);
}

/** 建表语句原文；表不存在时为空串。重建表类迁移靠它判断是否已经做过 */
export function getTableDefinition(
  db: Database.Database,
  table: string,
): string {
  const row = db.get(
    "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?",
    table,
  ) as { sql?: string } | undefined;
  return row?.sql ?? "";
}

/** 按当前连接器白名单重算派生的平台字段。 */
function refreshSourcePlatforms(db: Database.Database): void {
  if (!getTableDefinition(db, "source_records")) {
    return;
  }
  const rows = db.all(
    "SELECT id, source_type, source_uri FROM source_records",
  ) as Array<{
    id: string;
    source_type: string;
    source_uri: string | null;
  }>;
  for (const row of rows) {
    db.run(
      "UPDATE source_records SET platform = ? WHERE id = ?",
      resolveSourcePlatform(row.source_type, row.source_uri),
      row.id,
    );
  }
}

/**
 * knowledge_items 的完整定义。重建表时新旧结构必须逐字一致（除 CHECK 之外），
 * 所以这里与 schema.ts 的建表语句共用同一份列清单。
 */
const KNOWLEDGE_ITEMS_COLUMNS = [
  "id",
  "title",
  "content",
  "summary",
  "transcript",
  "item_type",
  "status",
  "collection_id",
  "is_favorite",
  "is_pinned",
  "deleted_at",
  "created_at",
  "updated_at",
] as const;

/** DROP TABLE 会连带删掉表上的索引，重建后要一并补回 */
const KNOWLEDGE_ITEMS_INDEXES = [
  "CREATE INDEX IF NOT EXISTS idx_items_status ON knowledge_items(status)",
  "CREATE INDEX IF NOT EXISTS idx_items_collection ON knowledge_items(collection_id)",
  "CREATE INDEX IF NOT EXISTS idx_items_updated ON knowledge_items(updated_at DESC)",
  "CREATE INDEX IF NOT EXISTS idx_items_deleted ON knowledge_items(deleted_at)",
  "CREATE INDEX IF NOT EXISTS idx_items_favorite ON knowledge_items(is_favorite)",
] as const;

/**
 * 迁移清单。
 *
 * 目前只有一条基线：v0.4.1 之前没有执行器，所有结构都由 schema.ts 的
 * CREATE 语句给出，这条迁移只是把版本戳落到位，让后续迁移有起点。
 */
export const MIGRATIONS: Migration[] = [
  {
    name: "0001-baseline",
    up: () => {
      // schema.ts 的 CREATE TABLE IF NOT EXISTS 已经建好全部结构
    },
  },
  {
    // Wiki 编译失败退避：老库的 wiki_ingestions 没有这两列
    name: "0002-wiki-ingestion-backoff",
    up: (db) => {
      addColumnIfMissing(
        db,
        "wiki_ingestions",
        "failure_count",
        "INTEGER NOT NULL DEFAULT 0",
      );
      addColumnIfMissing(db, "wiki_ingestions", "next_attempt_at", "INTEGER");
    },
  },
  {
    // 论坛帖子采集：item_type 的 CHECK 要放行 'forum'。
    // 老库的 CHECK 写死了七种类型，不重建表的话论坛条目一入库就被约束打回。
    name: "0003-item-type-forum",
    foreignKeysOff: true,
    up: (db) => {
      const definition = getTableDefinition(db, "knowledge_items");
      // 表不存在（单测建了半个库）或已放行则跳过，保持幂等
      if (!definition || definition.includes("'forum'")) {
        return;
      }

      const columns = KNOWLEDGE_ITEMS_COLUMNS.join(", ");
      db.exec(`
        CREATE TABLE knowledge_items_migrate (
          id TEXT PRIMARY KEY,
          title TEXT NOT NULL DEFAULT '',
          content TEXT NOT NULL DEFAULT '',
          summary TEXT,
          transcript TEXT,
          item_type TEXT NOT NULL DEFAULT 'note'
            CHECK(item_type IN ('note','webpage','video','image','audio','document','snippet','forum')),
          status TEXT NOT NULL DEFAULT 'inbox'
            CHECK(status IN ('inbox','ready','archived')),
          collection_id TEXT REFERENCES collections(id) ON DELETE SET NULL,
          is_favorite INTEGER NOT NULL DEFAULT 0,
          is_pinned INTEGER NOT NULL DEFAULT 0,
          deleted_at INTEGER,
          created_at INTEGER NOT NULL,
          updated_at INTEGER NOT NULL
        );
        INSERT INTO knowledge_items_migrate (${columns})
          SELECT ${columns} FROM knowledge_items;
        DROP TABLE knowledge_items;
        ALTER TABLE knowledge_items_migrate RENAME TO knowledge_items;
        ${KNOWLEDGE_ITEMS_INDEXES.join(";\n        ")};
      `);
    },
  },
  {
    // 采集时选定的标签要随任务持久化，重启恢复后仍能打到条目上
    name: "0004-import-task-tags",
    up: (db) => {
      addColumnIfMissing(db, "import_tasks", "tag_names", "TEXT");
    },
  },
  {
    // 失败调用也计入用量：超时与限流同样产生费用
    name: "0005-ai-usage-failed-calls",
    up: (db) => {
      addColumnIfMissing(
        db,
        "ai_usage_daily",
        "failed_calls",
        "INTEGER NOT NULL DEFAULT 0",
      );
    },
  },
  {
    // Wiki 页面可手动编辑：标记过的页面下一轮编译不再覆盖正文
    name: "0006-wiki-manual-edit",
    up: (db) => {
      addColumnIfMissing(db, "wiki_pages", "manual_edited_at", "INTEGER");
    },
  },
  {
    // 导入列表按条目类型显示图标：抽取成功后回写，老库缺这一列
    name: "0007-import-task-item-type",
    up: (db) => {
      addColumnIfMissing(db, "import_tasks", "item_type", "TEXT");
    },
  },
  {
    // 条目状态三态压成两态：inbox / ready 一并并入 active。
    //
    // inbox 从来没有 gate 过任何东西（问答检索、Wiki 编译、语义索引都不看
    // status），也没有任何自动化会把它推进到 ready，所以它只是一个需要人
    // 手动维护、维护了也不产生任何效果的状态。待整理的信号改用
    // 「collection_id IS NULL」表达，见 KnowledgeItemDB.list 的 uncategorized 分支。
    name: "0008-item-status-two-state",
    foreignKeysOff: true,
    up: (db) => {
      const definition = getTableDefinition(db, "knowledge_items");
      // 表不存在（单测建了半个库）或已是两态则跳过，保持幂等
      if (!definition || definition.includes("'active'")) {
        return;
      }

      const columns = KNOWLEDGE_ITEMS_COLUMNS.join(", ");
      // 旧 CHECK 不放行 'active'，没法先 UPDATE 再重建，只能在拷贝时就地折叠
      const selected = KNOWLEDGE_ITEMS_COLUMNS.map((column) =>
        column === "status"
          ? "CASE WHEN status = 'archived' THEN 'archived' ELSE 'active' END"
          : column,
      ).join(", ");
      db.exec(`
        CREATE TABLE knowledge_items_migrate (
          id TEXT PRIMARY KEY,
          title TEXT NOT NULL DEFAULT '',
          content TEXT NOT NULL DEFAULT '',
          summary TEXT,
          transcript TEXT,
          item_type TEXT NOT NULL DEFAULT 'note'
            CHECK(item_type IN ('note','webpage','video','image','audio','document','snippet','forum')),
          status TEXT NOT NULL DEFAULT 'active'
            CHECK(status IN ('active','archived')),
          collection_id TEXT REFERENCES collections(id) ON DELETE SET NULL,
          is_favorite INTEGER NOT NULL DEFAULT 0,
          is_pinned INTEGER NOT NULL DEFAULT 0,
          deleted_at INTEGER,
          created_at INTEGER NOT NULL,
          updated_at INTEGER NOT NULL
        );
        INSERT INTO knowledge_items_migrate (${columns})
          SELECT ${selected} FROM knowledge_items;
        DROP TABLE knowledge_items;
        ALTER TABLE knowledge_items_migrate RENAME TO knowledge_items;
        ${KNOWLEDGE_ITEMS_INDEXES.join(";\n        ")};
      `);
    },
  },
  {
    // 侧栏「平台」分区：把 source_records.platform 补齐。
    //
    // 这一列建表时就在，但采集管线的 INSERT 从来没写过它，全库皆为 NULL；
    // 唯一写过的是旧版 .NET 迁移，落进去的是老应用自己的一套取值。因此这里
    // 不是「只补 NULL」而是**全部重算**：留着老取值会在分区里多出几个用户
    // 认不出来的分组，而这一列此前没有任何读取方，重算不会弄丢任何在用的数据。
    name: "0009-source-platform",
    up: (db) => {
      // 表不存在（只建了半个库的单测）就跳过，与 addColumnIfMissing 同一约定
      if (!getTableDefinition(db, "source_records")) {
        return;
      }
      db.exec(
        "CREATE INDEX IF NOT EXISTS idx_sources_platform ON source_records(platform)",
      );

      refreshSourcePlatforms(db);
    },
  },
  {
    // 已完成但有缺失的任务要在列表上说出来（转写失败仍会入库并标 completed）
    name: "0010-import-task-warning",
    up: (db) => {
      addColumnIfMissing(db, "import_tasks", "warning", "TEXT");
    },
  },
  {
    // 各阶段耗时与 AI 开销：终态任务此前不留任何耗时痕迹，
    // 「排版慢了八分钟」这类异常只能靠翻数据库发现
    name: "0011-import-task-stage-stats",
    up: (db) => {
      addColumnIfMissing(db, "import_tasks", "stage_stats", "TEXT");
    },
  },
  {
    // 来源刷新副本必须能回到原条目做差异确认；不能只靠同链接猜关联。
    name: "0012-import-task-refresh-origin",
    up: (db) => {
      addColumnIfMissing(db, "import_tasks", "refresh_of_item_id", "TEXT");
    },
  },
  {
    // 导入成功并不总等于内容可以放心依赖：例如视频正文入库了、文字稿失败。
    // 这里不挡住已拿到的内容，而是把不确定性持久化到条目本身；任务记录被
    // 清理后，用户仍能在详情页完成复核。
    name: "0013-knowledge-item-review-status",
    up: (db) => {
      addColumnIfMissing(
        db,
        "knowledge_items",
        "review_status",
        "TEXT NOT NULL DEFAULT 'clear'",
      );
      addColumnIfMissing(db, "knowledge_items", "review_reasons", "TEXT");
    },
  },
  {
    // 用户明确选择的登录态采集策略必须随任务跨重启保留。
    name: "0014-import-authenticated-capture",
    up: (db) => {
      addColumnIfMissing(
        db,
        "import_tasks",
        "capture_strategy",
        "TEXT NOT NULL DEFAULT 'standard'",
      );
      addColumnIfMissing(
        db,
        "import_tasks",
        "comment_limit",
        "INTEGER NOT NULL DEFAULT 0",
      );
    },
  },
  {
    // 评论是独立辅助材料，刻意不接进 knowledge_fts。
    name: "0015-source-comments",
    up: (db) => {
      db.exec(`
        CREATE TABLE IF NOT EXISTS source_comments (
          id TEXT PRIMARY KEY,
          item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
          platform TEXT NOT NULL CHECK(platform IN ('xiaohongshu','douyin')),
          external_id TEXT NOT NULL,
          author_name TEXT NOT NULL DEFAULT '',
          content TEXT NOT NULL DEFAULT '',
          like_count INTEGER NOT NULL DEFAULT 0,
          published_at INTEGER,
          captured_at INTEGER NOT NULL,
          UNIQUE(item_id, platform, external_id)
        );
        CREATE INDEX IF NOT EXISTS idx_source_comments_item
          ON source_comments(item_id, captured_at DESC);
      `);
    },
  },
  {
    // LINUX DO 楼层可作为来源评论补采；SQLite 无法原地修改 CHECK，需重建表。
    name: "0016-source-comments-linuxdo",
    up: (db) => {
      const definition = getTableDefinition(db, "source_comments");
      if (
        !definition ||
        !getTableDefinition(db, "knowledge_items") ||
        definition.includes("'linuxdo'")
      ) {
        return;
      }
      db.exec(`
        CREATE TABLE source_comments_migrate (
          id TEXT PRIMARY KEY,
          item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
          platform TEXT NOT NULL CHECK(platform IN ('xiaohongshu','douyin','linuxdo')),
          external_id TEXT NOT NULL,
          author_name TEXT NOT NULL DEFAULT '',
          content TEXT NOT NULL DEFAULT '',
          like_count INTEGER NOT NULL DEFAULT 0,
          published_at INTEGER,
          captured_at INTEGER NOT NULL,
          UNIQUE(item_id, platform, external_id)
        );
        INSERT INTO source_comments_migrate
          (id, item_id, platform, external_id, author_name, content,
           like_count, published_at, captured_at)
          SELECT id, item_id, platform, external_id, author_name, content,
                 like_count, published_at, captured_at
          FROM source_comments;
        DROP TABLE source_comments;
        ALTER TABLE source_comments_migrate RENAME TO source_comments;
        CREATE INDEX IF NOT EXISTS idx_source_comments_item
          ON source_comments(item_id, captured_at DESC);
      `);
    },
  },
  {
    // 新增 LINUX DO / 小众软件连接器后，已执行 0009 的老库也要从网页桶重分类。
    name: "0017-source-platform-refresh",
    up: refreshSourcePlatforms,
  },
  {
    // 2Libra 上线时 0017 可能已执行，需追加迁移把历史链接从网页桶重分类。
    name: "0018-source-platform-refresh",
    up: refreshSourcePlatforms,
  },
  {
    name: "0019-import-task-query-indexes",
    up: (db) => {
      // 正常启动时 SCHEMA_TABLES 已先建好 import_tasks；保留这个守卫是为了
      // 兼容只含部分历史表的恢复/迁移检查库，与其他列级迁移的幂等边界一致。
      if (!getTableDefinition(db, "import_tasks")) {
        return;
      }
      db.exec(`
        CREATE INDEX IF NOT EXISTS idx_import_tasks_created_id
          ON import_tasks(created_at DESC, id DESC);
        CREATE INDEX IF NOT EXISTS idx_import_tasks_status_created_id
          ON import_tasks(status, created_at DESC, id DESC);
      `);
    },
  },
  {
    name: "0020-platform-discovery-workflows",
    up: (db) => {
      db.exec(`
        CREATE TABLE IF NOT EXISTS platform_discovery_views (
          id TEXT PRIMARY KEY,
          name TEXT NOT NULL,
          platform TEXT NOT NULL CHECK(platform IN ('xiaohongshu','douyin','linuxdo')),
          mode TEXT NOT NULL CHECK(mode IN ('creator','keyword')),
          query TEXT NOT NULL,
          interval_minutes INTEGER NOT NULL DEFAULT 1440,
          enabled INTEGER NOT NULL DEFAULT 0,
          state TEXT NOT NULL DEFAULT 'ready'
            CHECK(state IN ('ready','running','login_required','backoff','paused')),
          last_run_at INTEGER,
          next_run_at INTEGER,
          created_at INTEGER NOT NULL,
          updated_at INTEGER NOT NULL
        );
        CREATE TABLE IF NOT EXISTS platform_discovery_runs (
          id TEXT PRIMARY KEY,
          view_id TEXT NOT NULL REFERENCES platform_discovery_views(id) ON DELETE CASCADE,
          state TEXT NOT NULL CHECK(state IN ('running','completed','failed','canceled')),
          cursor TEXT,
          pages_scanned INTEGER NOT NULL DEFAULT 0,
          candidates_found INTEGER NOT NULL DEFAULT 0,
          error TEXT,
          started_at INTEGER NOT NULL,
          finished_at INTEGER,
          updated_at INTEGER NOT NULL
        );
        CREATE TABLE IF NOT EXISTS platform_discovery_candidates (
          view_id TEXT NOT NULL REFERENCES platform_discovery_views(id) ON DELETE CASCADE,
          platform TEXT NOT NULL,
          external_id TEXT NOT NULL,
          item_json TEXT NOT NULL,
          content_hash TEXT,
          state TEXT NOT NULL DEFAULT 'new'
            CHECK(state IN ('new','dismissed','imported')),
          first_seen_at INTEGER NOT NULL,
          last_seen_at INTEGER NOT NULL,
          PRIMARY KEY (view_id, platform, external_id)
        );
        CREATE INDEX IF NOT EXISTS idx_discovery_views_due
          ON platform_discovery_views(enabled, next_run_at);
        CREATE INDEX IF NOT EXISTS idx_discovery_runs_view
          ON platform_discovery_runs(view_id, started_at DESC);
        CREATE INDEX IF NOT EXISTS idx_discovery_candidates_state
          ON platform_discovery_candidates(view_id, state, first_seen_at DESC);
        CREATE UNIQUE INDEX IF NOT EXISTS idx_discovery_candidates_external
          ON platform_discovery_candidates(platform, external_id);
      `);
    },
  },
  {
    name: "0021-background-jobs",
    up: (db) => {
      db.exec(`
        CREATE TABLE IF NOT EXISTS background_jobs (
          id TEXT PRIMARY KEY,
          kind TEXT NOT NULL
            CHECK(kind IN ('backup','platform-discovery','wiki-compile','semantic-index')),
          scope_id TEXT NOT NULL DEFAULT '',
          state TEXT NOT NULL DEFAULT 'scheduled'
            CHECK(state IN ('scheduled','running','retry_wait','paused','succeeded','failed')),
          payload_json TEXT NOT NULL DEFAULT '{}',
          interval_minutes INTEGER,
          next_run_at INTEGER,
          attempt INTEGER NOT NULL DEFAULT 0,
          lease_owner TEXT,
          lease_until INTEGER,
          last_error TEXT,
          last_success_at INTEGER,
          created_at INTEGER NOT NULL,
          updated_at INTEGER NOT NULL,
          UNIQUE(kind, scope_id)
        );
        CREATE INDEX IF NOT EXISTS idx_background_jobs_due
          ON background_jobs(state, next_run_at);
      `);
    },
  },
  {
    name: "0022-discovery-candidate-identity",
    up: (db) => {
      if (!getTableDefinition(db, "platform_discovery_candidates")) return;
      // 早期开发库按 view_id 分隔同一平台内容；正式契约要求平台内容全局唯一。
      db.exec(`
        DELETE FROM platform_discovery_candidates
        WHERE rowid NOT IN (
          SELECT MAX(rowid) FROM platform_discovery_candidates
          GROUP BY platform, external_id
        );
        CREATE UNIQUE INDEX IF NOT EXISTS idx_discovery_candidates_external
          ON platform_discovery_candidates(platform, external_id);
      `);
    },
  },
  {
    name: "0023-import-warning-acknowledgement",
    up: (db) => {
      addColumnIfMissing(
        db,
        "import_tasks",
        "warning_acknowledged_at",
        "INTEGER",
      );
    },
  },
  {
    name: "0024-research-workflows",
    up: (db) => {
      db.exec(`
        CREATE TABLE IF NOT EXISTS research_runs (
          id TEXT PRIMARY KEY,
          topic TEXT NOT NULL,
          day_range INTEGER NOT NULL CHECK(day_range IN (7,14,30)),
          range_from INTEGER NOT NULL,
          range_to INTEGER NOT NULL,
          depth TEXT NOT NULL CHECK(depth IN ('quick','deep')),
          sources_json TEXT NOT NULL,
          status TEXT NOT NULL CHECK(status IN ('collecting','ready','partial','failed','canceled')),
          report_status TEXT NOT NULL DEFAULT 'none'
            CHECK(report_status IN ('none','generating','ready','failed')),
          report_markdown TEXT,
          report_error TEXT,
          report_prompt_version TEXT,
          saved_item_id TEXT REFERENCES knowledge_items(id) ON DELETE SET NULL,
          created_at INTEGER NOT NULL,
          updated_at INTEGER NOT NULL,
          completed_at INTEGER
        );
        CREATE TABLE IF NOT EXISTS research_source_runs (
          run_id TEXT NOT NULL REFERENCES research_runs(id) ON DELETE CASCADE,
          source TEXT NOT NULL CHECK(source IN ('xiaohongshu','douyin','bilibili')),
          status TEXT NOT NULL
            CHECK(status IN ('pending','running','succeeded','partial','login_required','failed','canceled')),
          method TEXT NOT NULL,
          collected_count INTEGER NOT NULL DEFAULT 0,
          error_code TEXT,
          error TEXT,
          started_at INTEGER,
          finished_at INTEGER,
          PRIMARY KEY (run_id, source)
        );
        CREATE TABLE IF NOT EXISTS research_clusters (
          id TEXT PRIMARY KEY,
          run_id TEXT NOT NULL REFERENCES research_runs(id) ON DELETE CASCADE,
          title TEXT NOT NULL,
          representative_candidate_id TEXT NOT NULL,
          source_count INTEGER NOT NULL
        );
        CREATE TABLE IF NOT EXISTS research_candidates (
          id TEXT PRIMARY KEY,
          run_id TEXT NOT NULL REFERENCES research_runs(id) ON DELETE CASCADE,
          source TEXT NOT NULL CHECK(source IN ('xiaohongshu','douyin','bilibili')),
          external_id TEXT NOT NULL,
          url TEXT NOT NULL,
          normalized_url TEXT NOT NULL,
          title TEXT NOT NULL,
          author TEXT NOT NULL DEFAULT '',
          snippet TEXT NOT NULL DEFAULT '',
          published_at INTEGER,
          date_confidence TEXT NOT NULL DEFAULT 'low'
            CHECK(date_confidence IN ('high','medium','low')),
          media_type TEXT NOT NULL CHECK(media_type IN ('image','video','article')),
          engagement_json TEXT NOT NULL DEFAULT '{}',
          discovery_method TEXT NOT NULL,
          relevance_score INTEGER NOT NULL DEFAULT 0,
          recency_score INTEGER NOT NULL DEFAULT 0,
          engagement_score INTEGER NOT NULL DEFAULT 0,
          overall_score INTEGER NOT NULL DEFAULT 0,
          cluster_id TEXT REFERENCES research_clusters(id) ON DELETE SET NULL,
          state TEXT NOT NULL DEFAULT 'available'
            CHECK(state IN ('available','queued','imported','dismissed')),
          import_task_id TEXT,
          imported_item_id TEXT REFERENCES knowledge_items(id) ON DELETE SET NULL,
          created_at INTEGER NOT NULL,
          updated_at INTEGER NOT NULL,
          UNIQUE(run_id, source, external_id),
          UNIQUE(run_id, normalized_url)
        );
        CREATE INDEX IF NOT EXISTS idx_research_runs_updated
          ON research_runs(updated_at DESC);
        CREATE INDEX IF NOT EXISTS idx_research_sources_run
          ON research_source_runs(run_id, source);
        CREATE INDEX IF NOT EXISTS idx_research_candidates_run_score
          ON research_candidates(run_id, overall_score DESC);
        CREATE INDEX IF NOT EXISTS idx_research_candidates_cluster
          ON research_candidates(cluster_id, overall_score DESC);
        CREATE INDEX IF NOT EXISTS idx_research_candidates_import_task
          ON research_candidates(import_task_id);
      `);
    },
  },
  { name: "0025-research-evidence", up: (db) => db.exec(RESEARCH_EVIDENCE_SCHEMA) },
  { name: "0026-research-documents", up: (db) => db.exec(RESEARCH_DOCUMENT_SCHEMA) },
  { name: "0027-research-series", up: (db) => db.exec(RESEARCH_SERIES_SCHEMA) },
  {
    name: "0028-source-access-uri",
    up(db) {
      addColumnIfMissing(db, "source_records", "access_uri", "TEXT");
      if (hasColumn(db, "source_records", "access_uri") &&
          hasColumn(db, "import_tasks", "result_item_id")) {
        backfillSourceAccessUris(db);
      }
    },
  },
  { name: "0029-mobile-capture", up: db => db.exec(MOBILE_CAPTURE_SCHEMA) },
  { name: "0030-web-capture", foreignKeysOff: true, up: migrateWebCapture },
  { name: "0031-wechat-snapshots", up(db) {
    db.exec(WEB_SNAPSHOT_SCHEMA);
    if (!getTableDefinition(db, "source_records")) return;
    for (const row of db.all("SELECT id,source_uri FROM source_records WHERE source_type='url'") as {id:string;source_uri:string}[]) {
      if (resolveSourcePlatform("url",row.source_uri)==="wechat") db.run("UPDATE source_records SET platform='wechat' WHERE id=?",row.id);
    }
  } },
  { name: "0032-themed-reading", up: db => db.exec(THEMED_READING_SCHEMA) },
  {
    name: "article-ask-sessions",
    up(db) {
      addColumnIfMissing(db, "ask_sessions", "scope", "TEXT NOT NULL DEFAULT 'knowledge'");
      addColumnIfMissing(db, "ask_sessions", "item_id", "TEXT");
      addColumnIfMissing(db, "ask_sessions", "article_title", "TEXT");
      addColumnIfMissing(db, "ask_sessions", "options_json", "TEXT NOT NULL DEFAULT '{}'");
      if (hasColumn(db, "ask_sessions", "scope")) db.exec("CREATE INDEX IF NOT EXISTS idx_ask_sessions_article ON ask_sessions(scope,item_id,updated_at DESC)");
    },
  },
  { name: "0034-ask-evidence-snapshots", up: db => db.exec(ASK_EVIDENCE_SCHEMA) },
  { name: "0035-wiki-fulltext-compiler", up: db => { db.exec(WIKI_COMPILER_SCHEMA); if (getTableDefinition(db, "knowledge_items")) db.exec(WIKI_INVALIDATION_TRIGGERS); } },
  { name: "0036-ask-history-search", up: migrateAskHistory },
  { name: "0037-source-capture-revisions", up: db => db.exec(SOURCE_REVISIONS_SCHEMA) },
  { name: "0038-knowledge-batch-results", up: db => db.exec(KNOWLEDGE_BATCH_SCHEMA) },
  { name: "0039-wiki-checkpoint-source-cleanup", up: db => {
    if (!getTableDefinition(db, "knowledge_items")) return;
    db.exec(`CREATE TRIGGER IF NOT EXISTS wiki_checkpoint_source_deleted AFTER DELETE ON knowledge_items
      BEGIN DELETE FROM wiki_compile_blocks WHERE item_id=OLD.id; DELETE FROM wiki_compile_items WHERE item_id=OLD.id; UPDATE wiki_compile_jobs SET status='cancelled',error='编译来源已彻底删除' WHERE status IN ('running','paused','interrupted') AND NOT EXISTS(SELECT 1 FROM wiki_compile_items i WHERE i.job_id=wiki_compile_jobs.id); END;`);
    db.exec('DELETE FROM wiki_compile_blocks WHERE item_id NOT IN (SELECT id FROM knowledge_items); DELETE FROM wiki_compile_items WHERE item_id NOT IN (SELECT id FROM knowledge_items)');
  } },
  { name: "0040-v2-user-note-and-sync-tombstones", up: migrateV2UserNoteAndTombstones },
  { name: "0041-knowledge-vector-parts", up: (db) => db.exec(VECTOR_PARTS_SCHEMA) },
];

/**
 * 0040（归知 2.0 / M1-0）：条目个人批注 user_note、信源来源 source_origin、同步删除墓碑，
 * 并把 knowledge_fts 升级为带 user_note 列的 5 列结构。全部幂等：重放不会重复回填或重建。
 * Go 实现见 apps/desktop-go/db_migrate.go 的 migrateV2UserNote。
 */
function migrateV2UserNoteAndTombstones(db: Database.Database): void {
  addColumnIfMissing(db, "knowledge_items", "user_note", "TEXT NOT NULL DEFAULT ''");
  addColumnIfMissing(db, "knowledge_items", "source_origin", "TEXT NOT NULL DEFAULT ''");
  if (hasColumn(db, "knowledge_items", "source_origin")) {
    // 只回填尚未标记的行：有来源记录的是外部采集，其余视为用户原创。
    const hasSources = getTableDefinition(db, "source_records") !== "";
    db.exec(`UPDATE knowledge_items SET source_origin = ${
      hasSources
        ? "CASE WHEN EXISTS(SELECT 1 FROM source_records sr WHERE sr.item_id = knowledge_items.id) THEN 'capture' ELSE 'manual' END"
        : "'manual'"
    } WHERE source_origin = ''`);
  }
  db.exec(SYNC_TOMBSTONES_SCHEMA);
  upgradeKnowledgeFtsWithUserNote(db);
}

/**
 * FTS5 不能 ALTER 加列：新建 5 列表 → 拷贝既有（已分词的）行 → 换名 → 重建 item_id→rowid 映射。
 * 同一条目有重复索引行时只保留最新一行。库里还没有 knowledge_fts（全新安装，由 SCHEMA_INDEXES 直接建 5 列表）则跳过；
 * 缺失索引行的条目由启动时的 backfillMissingFtsRows 补齐（那条路径已写入 user_note 列）。
 */
function upgradeKnowledgeFtsWithUserNote(db: Database.Database): void {
  if (!getTableDefinition(db, "knowledge_fts") || hasColumn(db, "knowledge_fts", "user_note")) return;
  db.exec(`
    CREATE VIRTUAL TABLE knowledge_fts_v40 USING fts5(item_id UNINDEXED, title, user_note, content, tags);
    INSERT INTO knowledge_fts_v40 (item_id, title, user_note, content, tags)
      SELECT item_id, title, '', content, tags FROM knowledge_fts
      WHERE rowid IN (SELECT MAX(rowid) FROM knowledge_fts WHERE item_id IS NOT NULL GROUP BY item_id);
    DROP TABLE knowledge_fts;
    ALTER TABLE knowledge_fts_v40 RENAME TO knowledge_fts;
    CREATE TABLE IF NOT EXISTS knowledge_fts_map (item_id TEXT PRIMARY KEY, fts_rowid INTEGER NOT NULL);
    DELETE FROM knowledge_fts_map;
    INSERT INTO knowledge_fts_map (item_id, fts_rowid) SELECT item_id, rowid FROM knowledge_fts WHERE item_id IS NOT NULL;
  `);
}

/** 当前代码期望的 schema 版本（= 迁移条数），写入 PRAGMA user_version */
export const SCHEMA_VERSION = MIGRATIONS.length;

export function getSchemaVersion(db: Database.Database): number {
  const row = db.get("PRAGMA user_version") as
    { user_version?: number } | undefined;
  return row?.user_version ?? 0;
}

interface ForeignKeyViolation {
  table?: string;
  rowid?: number;
}

/** 重建表后校验没有留下悬空引用；有就让整条迁移回滚 */
function assertNoForeignKeyViolations(db: Database.Database): void {
  const violations = db.pragma("foreign_key_check") as ForeignKeyViolation[];
  if (!Array.isArray(violations) || violations.length === 0) {
    return;
  }
  const tables = [...new Set(violations.map((row) => row.table ?? "?"))];
  throw new Error(
    `迁移后存在外键孤儿行（${violations.length} 行，涉及 ${tables.join(", ")}）`,
  );
}

/**
 * 执行单条迁移。
 *
 * foreignKeysOff 的迁移要在事务外先关掉外键强制——`PRAGMA foreign_keys`
 * 在事务内部是空操作，写在 up() 里不起任何作用。
 */
function applyMigration(db: Database.Database, migration: Migration): void {
  const run = db.transaction(() => {
    migration.up(db);
    if (migration.foreignKeysOff) {
      assertNoForeignKeyViolations(db);
    }
    db.run(
      "INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)",
      migration.name,
      Date.now(),
    );
  });

  if (!migration.foreignKeysOff) {
    run();
    return;
  }

  db.pragma("foreign_keys = OFF");
  try {
    run();
  } finally {
    db.pragma("foreign_keys = ON");
  }
}

/**
 * 执行所有未应用的迁移。
 *
 * 每条迁移单独一个事务：一条失败时前面成功的保持已应用状态，
 * 重启后从失败那条继续，而不是整批回滚后反复重跑。
 */
export function runMigrations(db: Database.Database): string[] {
  db.exec(`
    CREATE TABLE IF NOT EXISTS schema_migrations (
      name TEXT PRIMARY KEY,
      applied_at INTEGER NOT NULL
    )
  `);

  const appliedRows = db.all("SELECT name FROM schema_migrations") as {
    name: string;
  }[];
  const applied = new Set(appliedRows.map((row) => row.name));

  const executed: string[] = [];
  for (const migration of MIGRATIONS) {
    if (applied.has(migration.name)) {
      continue;
    }
    applyMigration(db, migration);
    executed.push(migration.name);
  }

  // user_version 是备份/恢复做版本比对的依据（PRAGMA 不接受参数绑定）
  db.exec(`PRAGMA user_version = ${SCHEMA_VERSION}`);
  return executed;
}
