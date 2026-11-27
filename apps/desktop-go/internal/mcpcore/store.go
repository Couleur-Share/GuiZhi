package mcpcore

// 知识库只读访问：标准库 database/sql + modernc.org/sqlite，不引入 MyGo / Sqlitecore.dll，
// 所以独立二进制没有任何原生 DLL 依赖。SQL 与主包 knowledge_list.go / library.go / knowledge_write.go
// 里的 MCP 路径保持同一语义（过滤条件、bm25 权重、排序），只去掉 MCP 用不到的列与分页游标。
// Read-only knowledge store on database/sql + modernc sqlite; SQL mirrors the main package's MCP code path.

import (
	"context"
	"database/sql"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // 纯 Go SQLite（含 FTS5），与主包使用同一版本
)

const (
	busyTimeoutMs = 8000
	// cacheSizeKiB 是页缓存上限（负数 = KiB，约 2 MiB）：MCP 进程常驻在每个 AI 客户端里，FTS 检索后不该长期滞留大块缓存。
	cacheSizeKiB = -2000
)

// bm25 权重按 knowledge_fts 的列序映射（UNINDEXED 的 item_id 也占一位）。
// 归知 2.0 起是五列 (item_id, title, user_note, content, tags)：title=10, user_note=10, content=1, tags=5；
// 尚未升级到迁移 0040 的旧库只有四列，沿用旧权重，免得 user_note 的权重错位到 content 上。
const (
	ftsRankV2     = "bm25(knowledge_fts, 0.0, 10.0, 10.0, 1.0, 5.0)"
	ftsRankLegacy = "bm25(knowledge_fts, 0.0, 10.0, 1.0, 5.0)"
)

type store struct {
	db      *sql.DB
	ftsRank string // 与库里 knowledge_fts 列数匹配的 bm25 表达式
}

// readOnlyDSN 构造只读连接串：mode=ro + busy_timeout + cache_size。
// 路径经 URL 转义（空格、#、?、% 与非 ASCII），Windows 盘符路径写成 file:///C:/...，UNC 写成 file:////host/share/...。
// 带 -wal 的库在 mode=ro 下照常读取（SQLite 会走 WAL 索引），与主包 MyGo 的 ReadOnly 打开方式等价。
func readOnlyDSN(path string) string {
	return fileURI(path, "mode=ro&_pragma=busy_timeout("+strconv.Itoa(busyTimeoutMs)+")&_pragma=cache_size("+strconv.Itoa(cacheSizeKiB)+")")
}

// fileURI 把文件路径转成 SQLite 的 file: URI（路径部分做 URL 转义，query 原样附加）。
func fileURI(path, query string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	slash := filepath.ToSlash(path)
	if len(slash) >= 2 && slash[1] == ':' { // Windows 盘符
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash, RawQuery: query}
	return u.String()
}

// openStore 打开只读连接并 Ping：sql.Open 本身不连库，不 Ping 就会把打开失败推迟到首条查询。
func openStore(ctx context.Context, dbPath string) (*store, error) {
	db, err := sql.Open("sqlite", readOnlyDSN(dbPath))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // 串行处理请求，一条连接足够，也把页缓存压到最小
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return &store{db: db, ftsRank: detectFtsRank(ctx, db)}, nil
}

// detectFtsRank 看 knowledge_fts 有没有 user_note 列来选 bm25 权重；探测失败（表不存在等）按新结构处理，
// 真正的错误会在随后的检索里以原文报出。
func detectFtsRank(ctx context.Context, db *sql.DB) string {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('knowledge_fts') WHERE name = 'user_note'`).Scan(&n)
	if err == nil && n == 0 {
		var cols int
		if db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('knowledge_fts')`).Scan(&cols) == nil && cols > 0 {
			return ftsRankLegacy
		}
	}
	return ftsRankV2
}

func (s *store) close() error { return s.db.Close() }

// shrinkMemory 执行 PRAGMA shrink_memory，把连接上空闲的页缓存还给分配器。
// 连接正被占用时按 ctx 超时放弃，不会阻塞调用方。
func (s *store) shrinkMemory(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "PRAGMA shrink_memory")
	return err
}

type collection struct{ id, name string }

// collections 对应 collectionList：按 sort_order、created_at 排序。
func (s *store) collections(ctx context.Context) ([]collection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.name FROM collections c ORDER BY c.sort_order, c.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []collection
	for rows.Next() {
		var c collection
		if err := rows.Scan(&c.id, &c.name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// searchQuery 是 search_knowledge 对库的查询条件（scope=all、含已归档、recall 模式固定）。
type searchQuery struct {
	match        string   // 已构造好的 FTS5 MATCH 串
	term         string   // 用户原始检索词（做片段定位用，不进 SQL）
	collectionID string   // 非空：只看这个合集
	platform     string   // 非空：只看该来源平台
	scoped       bool     // true：只给 scopeIDs / includeUncat 范围内的条目
	scopeIDs     []string //
	includeUncat bool     //
	limit        int64
}

type searchHit struct {
	id, title, itemType string
	collectionID        string // 空：未归入合集
	platform            string // 空：无来源记录
	updatedAt           int64
	snippet             string
}

func placeholders(n int, sep string) string {
	return strings.TrimSuffix(strings.Repeat("?"+sep, n), sep)
}

// search 对应 knowledgeList(scope=all, includeArchived=true, searchMode=recall)：返回总命中数与前 limit 条。
func (s *store) search(ctx context.Context, q searchQuery) (int64, []searchHit, error) {
	cond := []string{"i.deleted_at IS NULL"}
	var params []any
	if q.collectionID != "" {
		cond = append(cond, "i.collection_id = ?")
		params = append(params, q.collectionID)
	}
	if q.scoped {
		var branches []string
		if len(q.scopeIDs) > 0 {
			branches = append(branches, "i.collection_id IN ("+placeholders(len(q.scopeIDs), ", ")+")")
			for _, id := range q.scopeIDs {
				params = append(params, id)
			}
		}
		if q.includeUncat {
			branches = append(branches, "i.collection_id IS NULL")
		}
		if len(branches) > 0 {
			cond = append(cond, "("+strings.Join(branches, " OR ")+")")
		} else {
			cond = append(cond, "0") // 一个都没选就是「一条都不给看」
		}
	}
	if q.platform != "" {
		cond = append(cond, "EXISTS (SELECT 1 FROM source_records sr WHERE sr.item_id = i.id AND sr.platform = ?)")
		params = append(params, q.platform)
	}
	join := `JOIN (
        SELECT item_id, ` + s.ftsRank + ` AS fts_rank
        FROM knowledge_fts
        WHERE knowledge_fts MATCH ?
      ) f ON f.item_id = i.id`
	params = append([]any{q.match}, params...)
	where := "WHERE " + strings.Join(cond, " AND ")

	var total int64
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) AS count FROM knowledge_items i "+join+" "+where, params...).Scan(&total); err != nil {
		return 0, nil, err
	}

	projection := `(SELECT s.platform FROM source_records s
          WHERE s.item_id = i.id
          ORDER BY s.captured_at DESC LIMIT 1)`
	var projectionParams []any
	if q.platform != "" {
		projection = `(SELECT s.platform FROM source_records s
          WHERE s.item_id = i.id AND s.platform = ?
          ORDER BY s.captured_at DESC LIMIT 1)`
		projectionParams = []any{q.platform}
	}
	query := `SELECT i.id, i.title, i.item_type, i.collection_id, i.updated_at,
              substr(i.content, 1, ` + strconv.Itoa(searchSourceLength) + `) AS content,
              ` + projection + ` AS platform
       FROM knowledge_items i ` + join + ` ` + where + `
       ORDER BY f.fts_rank ASC, i.updated_at DESC, i.id DESC LIMIT ?`
	args := append(append(append([]any{}, projectionParams...), params...), q.limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var hits []searchHit
	for rows.Next() {
		var h searchHit
		var content string
		var collectionID, platform sql.NullString
		if err := rows.Scan(&h.id, &h.title, &h.itemType, &collectionID, &h.updatedAt, &content, &platform); err != nil {
			return 0, nil, err
		}
		h.collectionID, h.platform = collectionID.String, platform.String
		h.snippet = makeSearchSnippet(content, q.term)
		hits = append(hits, h)
	}
	return total, hits, rows.Err()
}

type itemRecord struct {
	title, content, summary, transcript, itemType string
	collectionID, sourceURI                       string
	createdAt                                     int64
	tags                                          []string
	collectionName                                string
}

// item 对应 knowledgeGet + 标签 + 合集名；条目不存在返回 nil。注意与主包一致：不过滤回收站（deleted_at）。
func (s *store) item(ctx context.Context, id string) (*itemRecord, error) {
	var r itemRecord
	var summary, transcript, collectionID, sourceURI sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT i.title, i.content, i.summary, i.transcript, i.item_type, i.collection_id, i.created_at, (
         SELECT s.source_uri FROM source_records s
         WHERE s.item_id = i.id
         ORDER BY s.captured_at DESC LIMIT 1
       ) AS source_uri
       FROM knowledge_items i WHERE i.id = ?`, id).Scan(
		&r.title, &r.content, &summary, &transcript, &r.itemType, &collectionID, &r.createdAt, &sourceURI)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.summary, r.transcript, r.collectionID, r.sourceURI = summary.String, transcript.String, collectionID.String, sourceURI.String

	rows, err := s.db.QueryContext(ctx, `SELECT t.name FROM knowledge_item_tags kit
       JOIN tags t ON t.id = kit.tag_id
       WHERE kit.item_id IN (?)
       ORDER BY t.name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		r.tags = append(r.tags, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	if r.collectionID != "" {
		var name sql.NullString
		err := s.db.QueryRowContext(ctx, "SELECT name FROM collections WHERE id = ?", r.collectionID).Scan(&name)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		r.collectionName = name.String
	}
	return &r, nil
}
