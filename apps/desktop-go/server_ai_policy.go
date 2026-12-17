package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// 仅由无头服务端维护。规则与索引失效必须和条目移动、删除在同一事务提交。
func (l *Library) initAIPolicy(ctx context.Context) error {
	ddl := []string{
		`CREATE TABLE IF NOT EXISTS server_ai_rules(kind TEXT NOT NULL, id TEXT NOT NULL, mode TEXT NOT NULL CHECK(mode IN ('local','cloud')), PRIMARY KEY(kind,id))`,
		`CREATE TABLE IF NOT EXISTS server_ai_state(id INTEGER PRIMARY KEY CHECK(id=1), guarded INTEGER NOT NULL, revision INTEGER NOT NULL)`,
		`INSERT OR IGNORE INTO server_ai_state VALUES(1,0,0)`,
		// 只统计纯内容编辑。与 server_ai_item_change 在同一次写入中递增，
		// 原有全库版本及旧账本不变，移动、删除、改授权或配置仍会推进策略版本。
		`CREATE TABLE IF NOT EXISTS server_ai_content_edits(id INTEGER PRIMARY KEY CHECK(id=1), edits INTEGER NOT NULL)`,
		`INSERT OR IGNORE INTO server_ai_content_edits VALUES(1,0)`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_content_edit AFTER UPDATE OF title,content,transcript,summary,user_note ON knowledge_items
 WHEN OLD.collection_id IS NEW.collection_id AND OLD.deleted_at IS NEW.deleted_at
 BEGIN UPDATE server_ai_content_edits SET edits=edits+1; END`,
		`CREATE VIEW IF NOT EXISTS server_ai_sources AS SELECT i.id, i.collection_id, CASE
 WHEN i.deleted_at IS NOT NULL OR a.mode='local' OR c.mode='local' THEN 'local'
 WHEN a.mode='cloud' OR c.mode='cloud' THEN 'cloud' ELSE 'inherit' END AS mode
 FROM knowledge_items i LEFT JOIN server_ai_rules a ON a.kind='item' AND a.id=i.id
 LEFT JOIN server_ai_rules c ON c.kind='collection' AND c.id=i.collection_id`,
		`CREATE TABLE IF NOT EXISTS server_ai_retired_wiki(page_id TEXT PRIMARY KEY REFERENCES wiki_pages(id) ON DELETE CASCADE)`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_item_change AFTER UPDATE OF collection_id,deleted_at,title,content,transcript,summary,user_note ON knowledge_items BEGIN
 UPDATE server_ai_state SET revision=revision+1;
 DELETE FROM knowledge_embeddings WHERE item_id=NEW.id AND (NEW.deleted_at IS NOT NULL OR OLD.collection_id IS NOT NEW.collection_id OR OLD.content IS NOT NEW.content OR OLD.title IS NOT NEW.title OR OLD.transcript IS NOT NEW.transcript);
 END`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_item_remove BEFORE DELETE ON knowledge_items BEGIN
 INSERT OR IGNORE INTO server_ai_retired_wiki SELECT page_id FROM wiki_page_sources WHERE item_id=OLD.id;
 DELETE FROM server_ai_rules WHERE kind='item' AND id=OLD.id;
 UPDATE server_ai_state SET revision=revision+1,guarded=EXISTS(SELECT 1 FROM server_ai_rules);
 END`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_collection_remove BEFORE DELETE ON collections BEGIN
 INSERT OR REPLACE INTO server_ai_rules SELECT 'item',id,'local' FROM knowledge_items WHERE collection_id=OLD.id AND EXISTS(SELECT 1 FROM server_ai_rules WHERE kind='collection' AND id=OLD.id AND mode='local');
 DELETE FROM server_ai_rules WHERE kind='collection' AND id=OLD.id;
 UPDATE server_ai_state SET revision=revision+1,guarded=EXISTS(SELECT 1 FROM server_ai_rules);
 END`,
		aiBudgetTable, aiAttemptsTable,
		guardedAskTable,
		// 版本核对只需条目标识、当前归属和时间，无需为这些字段读取长正文所在的数据页。
		`CREATE INDEX IF NOT EXISTS server_ask_item_meta ON knowledge_items(id,deleted_at,collection_id,updated_at)`,
		`CREATE TABLE IF NOT EXISTS server_ask_fingerprints(
 item_id TEXT PRIMARY KEY REFERENCES knowledge_items(id) ON DELETE CASCADE,
 body_version TEXT NOT NULL, transcript_version TEXT NOT NULL)`,
		`CREATE TRIGGER IF NOT EXISTS server_ask_fingerprints_edit AFTER UPDATE OF title,content,transcript,user_note,deleted_at ON knowledge_items
 WHEN OLD.title IS NOT NEW.title OR OLD.content IS NOT NEW.content OR OLD.transcript IS NOT NEW.transcript
 OR OLD.user_note IS NOT NEW.user_note OR OLD.deleted_at IS NOT NEW.deleted_at
 BEGIN DELETE FROM server_ask_fingerprints WHERE item_id=NEW.id; END`,
		`CREATE INDEX IF NOT EXISTS server_ask_note_blocks ON wiki_compile_blocks(item_id,block_key) WHERE job_id GLOB 'notes:*'`,
		aiScheduleTable, aiEmbeddingTable,
		`CREATE TABLE IF NOT EXISTS server_ai_selection(item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,space TEXT NOT NULL,since INTEGER NOT NULL,assets TEXT NOT NULL,PRIMARY KEY(item_id,space))`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_parts_move AFTER UPDATE OF collection_id,deleted_at ON knowledge_items
 WHEN OLD.collection_id IS NOT NEW.collection_id OR OLD.deleted_at IS NOT NEW.deleted_at
 BEGIN DELETE FROM knowledge_vector_parts WHERE item_id=NEW.id;
 DELETE FROM server_ai_selection WHERE item_id=NEW.id; END`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_selection_edit AFTER UPDATE OF title,content,transcript,user_note ON knowledge_items
 WHEN OLD.title IS NOT NEW.title OR OLD.content IS NOT NEW.content OR OLD.transcript IS NOT NEW.transcript OR OLD.user_note IS NOT NEW.user_note
 BEGIN DELETE FROM server_ai_selection WHERE item_id=NEW.id; END`,
		`CREATE TRIGGER IF NOT EXISTS server_ai_cache_change AFTER UPDATE OF collection_id,deleted_at,title,content,transcript,user_note ON knowledge_items
 WHEN OLD.collection_id IS NOT NEW.collection_id OR OLD.deleted_at IS NOT NEW.deleted_at OR OLD.title IS NOT NEW.title OR OLD.content IS NOT NEW.content OR OLD.transcript IS NOT NEW.transcript OR OLD.user_note IS NOT NEW.user_note
 BEGIN DELETE FROM server_ai_embedding_cache WHERE item_id=NEW.id; END`,
		`CREATE INDEX IF NOT EXISTS server_ai_attempt_window ON server_ai_attempts(project,started)`,
	}
	// 兼容已有账本。三个字段和索引同一事务升级，旧记录的任务类型按模型识别。
	columns, err := l.db.Query(ctx, "SELECT name FROM pragma_table_info('server_ai_attempts') WHERE name='job_id'")
	if err != nil {
		return err
	}
	if len(columns.Values) == 0 {
		ddl = append(ddl,
			"ALTER TABLE server_ai_attempts ADD COLUMN job_id TEXT",
			"ALTER TABLE server_ai_attempts ADD COLUMN input_hash TEXT",
			"ALTER TABLE server_ai_attempts ADD COLUMN reviewed INTEGER NOT NULL DEFAULT 0",
		)
	}
	ddl = append(ddl, "CREATE INDEX IF NOT EXISTS server_ai_unresolved ON server_ai_attempts(job_id,id) WHERE "+aiUnresolved)
	var stmts []sqlite.Statement
	for _, sql := range ddl {
		stmts = append(stmts, sqlite.Statement{SQL: sql})
	}
	_, err = l.db.Transaction(ctx, stmts)
	return err
}

var errAIRestricted = errors.New("资料仅限本地、授权已变化或无法核实来源，已停止外发")

type aiGuard struct {
	guarded        bool
	revision       int64
	policyRevision int64
	background     bool
	source         *aiSource
	itemID         string
	local          bool
}
type aiGuardKey struct{}

func (l *Library) aiState(ctx context.Context) (aiGuard, error) {
	rows, err := l.db.Query(ctx, "SELECT guarded,revision,revision-edits FROM server_ai_state JOIN server_ai_content_edits USING(id) WHERE id=1")
	if err != nil {
		return aiGuard{}, err
	}
	v := rows.Values[0]
	return aiGuard{guarded: asInt(v[0]) == 1, revision: asInt(v[1]), policyRevision: asInt(v[2])}, nil
}
func (l *Library) aiItemAllowed(ctx context.Context, id string) (bool, error) {
	if !l.headlessServer {
		return true, nil
	}
	rows, err := l.db.Query(ctx, "SELECT 1 FROM server_ai_sources WHERE id=? AND mode!='local'", id)
	return len(rows.Values) > 0, err
}

// 只有服务端能标注来源。旧手动调用在首次设置规则前保持兼容，自动任务始终需要显式授权。
func (l *Library) aiContext(ctx context.Context, item string, manual bool) (context.Context, error) {
	if !l.headlessServer {
		return ctx, nil
	}
	g, err := l.aiState(ctx)
	if err != nil {
		return nil, err
	}
	g.itemID = item
	if item != "" {
		ok, err := l.aiItemAllowed(ctx, item)
		if err != nil {
			return nil, err
		}
		g.local = !ok
	} else if !manual && g.guarded {
		return nil, errAIRestricted
	}
	return context.WithValue(ctx, aiGuardKey{}, g), nil
}

// 仅供按来源逐项核对的后台任务使用。Wiki 领取分块前还没有当前来源。
func (g aiGuard) backgroundContext(ctx context.Context, source *aiSource) context.Context {
	g.background, g.source = true, source
	return context.WithValue(ctx, aiGuardKey{}, g)
}

func (l *Library) verifyAIContext(ctx context.Context) error {
	if !l.headlessServer {
		return nil
	}
	g, ok := ctx.Value(aiGuardKey{}).(aiGuard)
	if !ok || g.local {
		return errAIRestricted
	}
	now, err := l.aiState(ctx)
	if err != nil {
		return err
	}
	if now.revision == g.revision {
		return nil
	}
	if !g.background || now.policyRevision != g.policyRevision {
		return errAIRestricted
	}
	if g.source != nil {
		fresh, err := l.cloudSource(ctx, g.source.ID)
		if err != nil {
			return err
		}
		if fresh.Version != g.source.Version || fresh.Digest != g.source.Digest {
			return errAIRestricted
		}
	}
	return nil
}

// 在传输层再次检查，覆盖重试及导入中还没有归属的 OCR、总结、转写、配图。
type aiGuardTransport struct {
	lib  *Library
	next http.RoundTripper
}

func (t aiGuardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	err := t.lib.verifyAIContext(r.Context())
	// MCP 令牌独立于资料策略版本，预算预留后仍可能被撤销。
	if check, ok := r.Context().Value(queryPermissionKey{}).(func() error); err == nil && ok {
		err = check()
	}
	if err != nil {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, err
	}
	return t.next.RoundTrip(r)
}

type aiSource struct {
	ID, Title, Content, Transcript, Note string
	Version                              int64
	Digest                               [32]byte
}

func (l *Library) cloudSource(ctx context.Context, id string) (aiSource, error) {
	rows, err := l.db.Query(ctx, `SELECT i.title,i.content,i.transcript,i.updated_at,i.collection_id,i.user_note FROM knowledge_items i JOIN server_ai_sources s ON i.id=s.id WHERE i.id=? AND s.mode='cloud'`, id)
	if err != nil {
		return aiSource{}, err
	}
	if len(rows.Values) != 1 {
		return aiSource{}, errAIRestricted
	}
	v := rows.Values[0]
	s := aiSource{ID: id, Title: str(v[0]), Content: str(v[1]), Transcript: str(v[2]), Version: asInt(v[3]), Note: str(v[5])}
	s.Digest = sha256.Sum256([]byte(strings.Join([]string{s.Title, s.Content, s.Transcript, str(v[4]), s.Note}, "\x00")))
	return s, nil
}
