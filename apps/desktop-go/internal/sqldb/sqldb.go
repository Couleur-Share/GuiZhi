// Package sqldb 是纯 Go 的 SQLite 适配层：与 github.com/egoist/mygo/plugins/sqlite 的对外符号与语义对齐，
// 底层换成 modernc.org/sqlite + database/sql，不依赖 Sqlitecore.dll 与 cgo。
//
// 语义要点（与 MyGo 插件一致，业务代码可无感替换）：
//   - 一个 DB 只有一条连接，所有操作串行；排队等待时 ctx 取消立即返回；Close 会中断正在跑的语句。
//   - Execute / Query 只接受恰好一条语句；事务控制、ATTACH、VACUUM INTO 一律拒绝，成组语句用 Transaction。
//   - Transaction 以 BEGIN IMMEDIATE 开始，任一语句失败（含取消）整批回滚，COMMIT 成功后才返回结果。
//   - 默认开启 foreign_keys；busy_timeout 默认 5 秒，负数表示不等待。
//   - BLOB 返回拷贝；Rows 的值只会是 nil / int64 / float64 / string / []byte。
//
// Package sqldb is a pure-Go SQLite adapter that mirrors the public API and semantics of
// github.com/egoist/mygo/plugins/sqlite on top of modernc.org/sqlite and database/sql.
package sqldb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	modsqlite "modernc.org/sqlite" // 纯 Go SQLite（含 FTS5），同时注册 database/sql 驱动 "sqlite"
)

// ErrClosed is returned when an operation uses a closed database.
var ErrClosed = errors.New("sqlite: database is closed")

// Error is an SQLite error. Code is the primary result code; ExtendedCode
// distinguishes such errors as unique, foreign-key and not-null constraints.
type Error struct {
	Code         int
	ExtendedCode int
	Message      string
}

func (e *Error) Error() string { return fmt.Sprintf("sqlite: %s (code %d)", e.Message, e.ExtendedCode) }

// OpenOptions configure a connection. Foreign keys are enabled by default.
type OpenOptions struct {
	// ReadOnly opens an existing database without allowing writes.
	ReadOnly bool
	// BusyTimeout is how long an operation waits for another connection's
	// lock: five seconds when zero, no wait when negative. Cancellation
	// stops the wait early.
	BusyTimeout time.Duration
}

// Result describes a statement. Changes counts directly affected rows;
// LastInsertID is SQLite's last inserted rowid on this connection.
type Result struct {
	Changes      int64 `json:"changes"`
	LastInsertID int64 `json:"lastInsertId"`
}

// Rows holds columns and their values in order, preserving duplicate column
// names. Values are nil, int64, float64, string or []byte. BLOBs are copied
// before the next step, so they remain valid after the statement closes.
type Rows struct {
	Columns []string `json:"columns"`
	Values  [][]any  `json:"rows"`
}

// Statement is one parameterized statement in a transaction.
type Statement struct {
	SQL  string
	Args []any
}

// DB is a connection to SQLite. It is safe from any goroutine; operations
// serialize on the single underlying connection and may be canceled while
// waiting for it. Use Transaction for atomic groups of statements.
type DB struct {
	sql    *sql.DB
	life   context.Context
	cancel context.CancelFunc
	once   sync.Once
	closeE error
}

// defaultBusyTimeout 与 MyGo 插件一致：BusyTimeout 为 0 时等 5 秒。
const defaultBusyTimeout = 5 * time.Second

// Open opens path (or ":memory:"). It creates a missing file unless
// ReadOnly. The parent directory must already exist. Close the returned
// connection when done.
func Open(ctx context.Context, path string, opts OpenOptions) (*DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == "" || strings.IndexByte(path, 0) >= 0 || !utf8.ValidString(path) {
		return nil, errors.New("sqlite: database path must be nonempty UTF-8 without NUL")
	}
	sdb, err := sql.Open("sqlite", dsn(path, opts))
	if err != nil {
		return nil, wrapError(err)
	}
	// 单连接：串行化全部操作；常驻不回收，保证 :memory: 库不会随连接重建而丢失。
	sdb.SetMaxOpenConns(1)
	sdb.SetMaxIdleConns(1)
	sdb.SetConnMaxLifetime(0)
	sdb.SetConnMaxIdleTime(0)
	if err := sdb.PingContext(ctx); err != nil {
		_ = sdb.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, wrapError(err)
	}
	life, cancel := context.WithCancel(context.Background())
	return &DB{sql: sdb, life: life, cancel: cancel}, nil
}

// DSN 构造 modernc 连接串：file: URI（路径做 URL 转义，Windows 盘符写成 file:///C:/...）+ 模式与 PRAGMA。
func DSN(path string, opts OpenOptions) string {
	return dsn(path, opts)
}

// dsn 构造 modernc 连接串：file: URI（路径做 URL 转义，Windows 盘符写成 file:///C:/...）+ 模式与 PRAGMA。
func dsn(path string, opts OpenOptions) string {
	timeout := opts.BusyTimeout
	if timeout == 0 {
		timeout = defaultBusyTimeout
	}
	ms := timeout.Milliseconds()
	if timeout > 0 && ms == 0 {
		ms = 1
	}
	ms = max(0, min(ms, math.MaxInt32))
	query := "_pragma=foreign_keys(1)&_pragma=busy_timeout(" + strconv.FormatInt(ms, 10) + ")"
	if opts.ReadOnly {
		query = "mode=ro&" + query
	}
	if path == ":memory:" {
		return "file::memory:?" + query
	}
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

// Close cancels in-flight operations, waits for their statements to be
// finalized, and closes the connection. Repeated calls are harmless.
func (d *DB) Close() error {
	d.once.Do(func() {
		d.cancel()
		d.closeE = wrapError(d.sql.Close())
	})
	return d.closeE
}

// Execute runs exactly one statement with positional parameters. Supported
// values are nil, bool, integers, finite floats, strings, []byte and
// json.Number. SQL text may not contain NUL. Transaction control, ATTACH
// and VACUUM INTO are rejected; use Transaction for groups of statements.
func (d *DB) Execute(ctx context.Context, query string, args ...any) (result Result, err error) {
	err = d.operation(ctx, func(ctx context.Context) error {
		info, vals, e := prepare(query, args)
		if e != nil {
			return e
		}
		res, e := d.sql.ExecContext(ctx, query, vals...)
		if e != nil {
			return wrapError(e)
		}
		result = resultOf(res, info)
		return nil
	})
	return
}

// Query runs exactly one statement and copies its rows. It also supports
// statements with RETURNING. For large results, select a bounded page.
func (d *DB) Query(ctx context.Context, query string, args ...any) (rows Rows, err error) {
	err = d.operation(ctx, func(ctx context.Context) error {
		_, vals, e := prepare(query, args)
		if e != nil {
			return e
		}
		rs, e := d.sql.QueryContext(ctx, query, vals...)
		if e != nil {
			return wrapError(e)
		}
		defer rs.Close()
		rows, e = readRows(rs)
		return e
	})
	return
}

// Transaction runs statements under BEGIN IMMEDIATE, without interleaving
// other operations on this connection. Any error, including cancellation,
// rolls back the batch. Results are returned only after COMMIT succeeds.
func (d *DB) Transaction(ctx context.Context, statements []Statement) (results []Result, err error) {
	err = d.operation(ctx, func(ctx context.Context) (err error) {
		if len(statements) == 0 {
			results = []Result{}
			return nil
		}
		// 先整批校验：参数或语句不合法时一条都不执行，也不白占写锁。
		infos := make([]stmtInfo, len(statements))
		vals := make([][]any, len(statements))
		for i, s := range statements {
			if infos[i], vals[i], err = prepare(s.SQL, s.Args); err != nil {
				return fmt.Errorf("sqlite: statement %d: %w", i+1, err)
			}
		}
		conn, err := d.sql.Conn(ctx)
		if err != nil {
			return wrapError(err)
		}
		defer conn.Close()
		if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return wrapError(err)
		}
		committed := false
		defer func() {
			if committed {
				return
			}
			// 清理必须在 ctx 已取消时照样执行。
			if _, rerr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); rerr != nil {
				// SQLITE_INTERRUPT 可能已让 SQLite 自行回滚，此时 ROLLBACK 报「无活动事务」，不算错。
				if !isNoTransaction(rerr) {
					err = errors.Join(err, wrapError(rerr))
					_ = conn.Raw(func(any) error { return driver.ErrBadConn }) // 连接状态不明：丢弃
				}
			}
		}()
		results = make([]Result, 0, len(statements))
		for i, s := range statements {
			if err = ctx.Err(); err != nil {
				return err
			}
			res, e := conn.ExecContext(ctx, s.SQL, vals[i]...)
			if e != nil {
				return fmt.Errorf("sqlite: statement %d: %w", i+1, wrapError(e))
			}
			results = append(results, resultOf(res, infos[i]))
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if d.life.Err() != nil {
			return ErrClosed
		}
		if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
			return wrapError(err)
		}
		committed = true
		return nil
	})
	if err != nil {
		results = nil
	}
	return
}

// operation 在连接上独占地跑 fn：调用方 ctx 取消或 Close 都会中断正在执行的语句。
func (d *DB) operation(ctx context.Context, fn func(ctx context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.life.Err() != nil {
		return ErrClosed
	}
	opCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.life, cancel)
	defer stop()
	err := fn(opCtx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if d.life.Err() != nil {
			return ErrClosed
		}
	}
	return err
}

// isNoTransaction 判断 ROLLBACK 失败是否只是「事务早已不在了」。
func isNoTransaction(err error) bool {
	return strings.Contains(err.Error(), "no transaction is active")
}

// wrapError 把 modernc 的错误转成 *Error（带主/扩展结果码）；其余错误原样返回。
func wrapError(err error) error {
	if err == nil {
		return nil
	}
	var me *modsqlite.Error
	if errors.As(err, &me) {
		code := me.Code()
		return &Error{Code: code & 255, ExtendedCode: code, Message: me.Error()}
	}
	return err
}

func resultOf(res sql.Result, info stmtInfo) Result {
	var out Result
	if res == nil {
		return out
	}
	// sqlite3_changes 对 DDL / SELECT 保留上一条 DML 的值；MyGo 对这类语句报 0，这里按语句类型对齐。
	if info.dml {
		out.Changes, _ = res.RowsAffected()
	}
	out.LastInsertID, _ = res.LastInsertId()
	return out
}

// readRows 读完整个结果集：列名保持顺序与重名；BLOB 拷贝；空结果仍有列名。
func readRows(rs *sql.Rows) (Rows, error) {
	cols, err := rs.Columns()
	if err != nil {
		return Rows{}, wrapError(err)
	}
	out := Rows{Columns: append([]string{}, cols...), Values: [][]any{}}
	for rs.Next() {
		cells := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range cells {
			ptrs[i] = &cells[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			return Rows{}, wrapError(err)
		}
		for i, v := range cells {
			cells[i] = goValue(v)
		}
		out.Values = append(out.Values, cells)
	}
	if err := rs.Err(); err != nil {
		return Rows{}, wrapError(err)
	}
	return out, nil
}

// goValue 把驱动返回的列值规整为 nil / int64 / float64 / string / []byte。
func goValue(v any) any {
	switch x := v.(type) {
	case nil, int64, float64, string:
		return x
	case []byte:
		if x == nil {
			return []byte{}
		}
		return append([]byte{}, x...)
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	}
	return v
}

// prepare 校验 SQL 与参数，返回语句类型与可交给驱动的参数值。
func prepare(query string, args []any) (stmtInfo, []any, error) {
	info, err := inspectSQL(query)
	if err != nil {
		return info, nil, err
	}
	vals := make([]any, len(args))
	for i, a := range args {
		v, err := value(a)
		if err != nil {
			return info, nil, fmt.Errorf("sqlite: parameter %d: %w", i+1, err)
		}
		vals[i] = v
	}
	return info, vals, nil
}

// value 把 Go 参数转成 SQLite 能存的值（与 MyGo 插件接受的类型一致）。
func value(arg any) (any, error) {
	switch v := arg.(type) {
	case nil:
		return nil, nil
	case []byte:
		if len(v) > math.MaxInt32 {
			return nil, errors.New("BLOB is too large")
		}
		if v == nil {
			return []byte{}, nil
		}
		return v, nil
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, nil
		}
		if !strings.ContainsAny(string(v), ".eE") {
			return nil, errors.New("integer exceeds SQLite's signed 64-bit range")
		}
		f, err := v.Float64()
		if err != nil {
			return nil, err
		}
		return value(f)
	}
	v := reflect.ValueOf(arg)
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			return int64(1), nil
		}
		return int64(0), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v.Uint() > math.MaxInt64 {
			return nil, errors.New("integer exceeds SQLite's signed 64-bit range")
		}
		return int64(v.Uint()), nil
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.New("number must be finite")
		}
		return f, nil
	case reflect.String:
		s := v.String()
		if len(s) > math.MaxInt32 || !utf8.ValidString(s) {
			return nil, errors.New("text must be UTF-8 and fit in a C int")
		}
		return s, nil
	}
	return nil, fmt.Errorf("unsupported value %T", arg)
}
