package sqldb

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func testDB(t *testing.T, path string) *DB {
	t.Helper()
	db, err := Open(context.Background(), path, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func execute(t *testing.T, db *DB, sql string, args ...any) Result {
	t.Helper()
	r, err := db.Execute(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func query(t *testing.T, db *DB, sql string, args ...any) Rows {
	t.Helper()
	r, err := db.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestValues(t *testing.T) {
	db := testDB(t, ":memory:")
	values := []any{nil, int64(math.MinInt64), int64(math.MaxInt64), -3.125, "中文🙂\x00text", []byte{0, 1, 255}, []byte{}, "", true}
	rows := query(t, db, "SELECT ? AS same, ? AS same, ?, ?, ?, ?, ?, ?, ?", values...)
	want := append([]any{}, values...)
	want[8] = int64(1)
	if !reflect.DeepEqual(rows.Values, [][]any{want}) {
		t.Fatalf("values = %#v, want %#v", rows.Values, want)
	}
	if rows.Columns[0] != "same" || rows.Columns[1] != "same" {
		t.Fatal(rows.Columns)
	}
	execute(t, db, "CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT UNIQUE, bytes BLOB)")
	r := execute(t, db, "INSERT INTO items(name, bytes) VALUES (?, ?)", "it's a ?; DROP TABLE items; --", []byte{1, 2})
	if r.Changes != 1 || r.LastInsertID != 1 {
		t.Fatal(r)
	}
	if n := execute(t, db, "CREATE TABLE other (n)").Changes; n != 0 {
		t.Fatalf("DDL changes = %d", n)
	}
	if n := execute(t, db, "SELECT 1").Changes; n != 0 {
		t.Fatalf("SELECT changes = %d", n)
	}
	got := query(t, db, "SELECT name, bytes FROM items").Values[0]
	if got[0] != "it's a ?; DROP TABLE items; --" || !reflect.DeepEqual(got[1], []byte{1, 2}) {
		t.Fatal(got)
	}
	// BLOB 内存归 Go 所有，后续语句不会改写它。
	_ = query(t, db, "SELECT randomblob(65536)")
	if !reflect.DeepEqual(got[1], []byte{1, 2}) {
		t.Fatal("BLOB changed after a later step")
	}
	if rows := query(t, db, "SELECT * FROM items WHERE 0"); len(rows.Values) != 0 || len(rows.Columns) != 3 {
		t.Fatal(rows)
	}
	if r := query(t, db, "INSERT INTO items(name) VALUES ('returning') RETURNING id"); r.Values[0][0] != int64(2) {
		t.Fatal(r)
	}
	if r := query(t, db, "SELECT ?, ?, ?", json.Number("42"), json.Number("0.25"), uint32(7)); !reflect.DeepEqual(r.Values[0], []any{int64(42), 0.25, int64(7)}) {
		t.Fatal(r)
	}
	if r := execute(t, db, "UPDATE items SET name = name || '!' WHERE id IN (1, 2)"); r.Changes != 2 {
		t.Fatalf("UPDATE changes = %d", r.Changes)
	}
	if r := execute(t, db, "WITH x(n) AS (SELECT 1) DELETE FROM items WHERE id IN (SELECT n FROM x)"); r.Changes != 1 {
		t.Fatalf("WITH DELETE changes = %d", r.Changes)
	}
}

func TestSQLiteFeatures(t *testing.T) {
	db := testDB(t, ":memory:")
	if v, _ := query(t, db, "SELECT sqlite_version()").Values[0][0].(string); !strings.HasPrefix(v, "3.") {
		t.Fatalf("SQLite = %v", v)
	}
	execute(t, db, "CREATE TABLE parent (id PRIMARY KEY)")
	execute(t, db, "CREATE TABLE child (parent REFERENCES parent(id))")
	_, err := db.Execute(context.Background(), "INSERT INTO child VALUES (1)")
	var sqliteErr *Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code != 19 || sqliteErr.ExtendedCode != 787 {
		t.Fatalf("foreign key: %v", err)
	}
	execute(t, db, "CREATE VIRTUAL TABLE search USING fts5(body)")
	execute(t, db, "INSERT INTO search VALUES ('hello sqlite')")
	if n := query(t, db, "SELECT count(*) FROM search WHERE search MATCH 'sqlite'").Values[0][0]; n != int64(1) {
		t.Fatal(n)
	}
	if v := query(t, db, `SELECT json_extract('{"a":42}', '$.a')`).Values[0][0]; v != int64(42) {
		t.Fatal(v)
	}
	execute(t, db, "VACUUM")
	// PRAGMA 经 Execute / Query 都能跑，含 shrink_memory 与带返回值的 PRAGMA。
	execute(t, db, "PRAGMA shrink_memory")
	execute(t, db, "PRAGMA cache_size = -2000")
	if n := query(t, db, "PRAGMA cache_size").Values[0][0]; n != int64(-2000) {
		t.Fatalf("cache_size = %v", n)
	}
	if n := query(t, db, "PRAGMA foreign_keys").Values[0][0]; n != int64(1) {
		t.Fatalf("foreign_keys = %v", n)
	}
}

func TestValidationBeforeExecution(t *testing.T) {
	db := testDB(t, ":memory:")
	execute(t, db, "CREATE TABLE items (n UNIQUE)")
	for _, sql := range []string{
		"INSERT INTO items VALUES (1); INSERT INTO items VALUES (2)", "INSERT INTO items VALUES (3); invalid sql",
		"INSERT INTO items VALUES (4)\x00;", "", "-- only a comment", "BEGIN", "COMMIT", "ROLLBACK", "SAVEPOINT foo", "RELEASE foo",
		"ATTACH ':memory:' AS other", "VACUUM INTO 'outside.db'", "/* c */ begin immediate",
	} {
		if _, err := db.Execute(context.Background(), sql); err == nil {
			t.Errorf("accepted %q", sql)
		}
	}
	if n := query(t, db, "SELECT count(*) FROM items").Values[0][0]; n != int64(0) {
		t.Fatalf("partial SQL ran: %v", n)
	}
	execute(t, db, "INSERT INTO items VALUES (?) ; -- trailing comment\n /* another */", 1)
	// 字符串、注释、标识符里的分号与关键字不是第二条语句。
	execute(t, db, "INSERT INTO items VALUES ('a;b') -- ; DROP TABLE items")
	execute(t, db, `/* x; */ INSERT INTO items VALUES ("c;d")`)
	// 触发器体内的分号不算多语句，CASE … END 不会被误判成触发器结束。
	execute(t, db, "CREATE TABLE log (n)")
	execute(t, db, `CREATE TRIGGER items_ai AFTER INSERT ON items BEGIN
		INSERT INTO log VALUES (CASE WHEN new.n = 'z' THEN 1 ELSE 2 END);
		INSERT INTO log VALUES (3);
	END;`)
	execute(t, db, "INSERT INTO items VALUES ('z')")
	if n := query(t, db, "SELECT count(*) FROM log").Values[0][0]; n != int64(2) {
		t.Fatalf("trigger log = %v", n)
	}
	for _, args := range [][]any{nil, {1, 2}, {math.NaN()}, {math.Inf(1)}, {uint64(math.MaxUint64)}, {json.Number("9223372036854775808")}, {struct{}{}}, {"\xff"}} {
		if _, err := db.Execute(context.Background(), "INSERT INTO items VALUES (?)", args...); err == nil {
			t.Errorf("accepted args %#v", args)
		}
	}
}

func TestTransactions(t *testing.T) {
	db := testDB(t, ":memory:")
	execute(t, db, "CREATE TABLE items (n UNIQUE)")
	results, err := db.Transaction(context.Background(), []Statement{{"INSERT INTO items VALUES (?)", []any{1}}, {"INSERT INTO items VALUES (?)", []any{2}}})
	if err != nil || len(results) != 2 || results[0].Changes != 1 || results[1].Changes != 1 {
		t.Fatalf("%v, %v", results, err)
	}
	for _, second := range []string{"INSERT INTO items VALUES (2)", "COMMIT", "SAVEPOINT escape", "not sql"} {
		results, err := db.Transaction(context.Background(), []Statement{{SQL: "INSERT INTO items VALUES (3)"}, {SQL: second}})
		if err == nil || results != nil {
			t.Fatalf("batch succeeded: %q: %v %v", second, results, err)
		}
		if n := query(t, db, "SELECT count(*) FROM items").Values[0][0]; n != int64(2) {
			t.Fatalf("batch did not roll back: %q: %v", second, n)
		}
	}
	if r, err := db.Transaction(context.Background(), nil); err != nil || r == nil || len(r) != 0 {
		t.Fatalf("empty batch: %v %v", r, err)
	}
	// 失败后连接仍可开新事务（回滚彻底）。
	if _, err := db.Transaction(context.Background(), []Statement{{SQL: "INSERT INTO items VALUES (9)"}}); err != nil {
		t.Fatal(err)
	}
}

const longQuery = "WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<1000000000) SELECT sum(x) FROM n"

func TestCancellationAndRollback(t *testing.T) {
	db := testDB(t, ":memory:")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := db.Query(ctx, longQuery); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation: %v", err)
	}
	if n := query(t, db, "SELECT 42").Values[0][0]; n != int64(42) {
		t.Fatal(n)
	}
	execute(t, db, "CREATE TABLE items (n)")
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := db.Transaction(ctx, []Statement{{SQL: "INSERT INTO items VALUES (1)"}, {SQL: longQuery}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("batch cancellation: %v", err)
	}
	if n := query(t, db, "SELECT count(*) FROM items").Values[0][0]; n != int64(0) {
		t.Fatal("canceled batch did not roll back", n)
	}
	// 已取消的 ctx 直接返回，不碰连接。
	dead, stop := context.WithCancel(context.Background())
	stop()
	if _, err := db.Query(dead, "SELECT 1"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestConcurrentOperations(t *testing.T) {
	db := testDB(t, ":memory:")
	execute(t, db, "CREATE TABLE counter(n)")
	execute(t, db, "INSERT INTO counter VALUES (0)")
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 8 {
				if _, err := db.Execute(context.Background(), "UPDATE counter SET n=n+1"); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if n := query(t, db, "SELECT n FROM counter").Values[0][0]; n != int64(128) {
		t.Fatal(n)
	}
}

func TestCloseAndQueuedCancellation(t *testing.T) {
	db := testDB(t, ":memory:")
	done := make(chan error, 1)
	go func() {
		_, err := db.Query(context.Background(), longQuery)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond) // 让长查询先占住连接
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := db.Query(ctx, "SELECT 1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued cancellation: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("close did not interrupt query")
	}
	if _, err := db.Query(context.Background(), "SELECT 1"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := db.Transaction(context.Background(), []Statement{{SQL: "SELECT 1"}}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDiskReadOnlyAndBusy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "disk.db")
	w := testDB(t, path)
	execute(t, w, "CREATE TABLE items(n)")
	execute(t, w, "INSERT INTO items VALUES (42)")
	r, err := Open(context.Background(), path, OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if n := query(t, r, "SELECT n FROM items").Values[0][0]; n != int64(42) {
		t.Fatal(n)
	}
	if _, err := r.Execute(context.Background(), "DELETE FROM items"); err == nil {
		t.Fatal("read-only write succeeded")
	}
	missing := filepath.Join(t.TempDir(), "missing.db")
	if _, err := Open(context.Background(), missing, OpenOptions{ReadOnly: true}); err == nil {
		t.Fatal("read-only open created or accepted a missing file")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("read-only open created the file")
	}
	b, err := Open(context.Background(), path, OpenOptions{BusyTimeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	// w 的事务以 BEGIN IMMEDIATE 持有写锁（第一条只是 SELECT，但写锁在 BEGIN 时就占住了），期间 b 的写入应报 SQLITE_BUSY（5）。
	txCtx, stopTx := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := w.Transaction(txCtx, []Statement{{SQL: "SELECT 1"}, {SQL: longQuery}})
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	_, err = b.Execute(context.Background(), "INSERT INTO items VALUES (1)")
	var sqliteErr *Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code != 5 {
		t.Fatalf("busy: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := b.Execute(ctx, "INSERT INTO items VALUES (1)"); err == nil {
		t.Fatal("busy cancellation: expected an error")
	}
	stopTx()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("transaction after cancel: %v", err)
	}
	// 事务取消后写锁释放，b 能正常写入。
	if _, err := b.Execute(context.Background(), "INSERT INTO items VALUES (1)"); err != nil {
		t.Fatal(err)
	}
}
func TestWALConcurrentReadWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.db")
	w := testDB(t, path)
	if mode := query(t, w, "PRAGMA journal_mode = WAL").Values[0][0]; mode != "wal" {
		t.Fatalf("journal_mode = %v", mode)
	}
	execute(t, w, "CREATE TABLE items(n INTEGER)")
	r, err := Open(context.Background(), path, OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 200 {
			if _, err := w.Transaction(context.Background(), []Statement{{SQL: "INSERT INTO items VALUES (?)", Args: []any{i}}}); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Go(func() {
		last := int64(0)
		for range 200 {
			rows, err := r.Query(context.Background(), "SELECT count(*) FROM items")
			if err != nil {
				t.Error(err)
				return
			}
			n, _ := rows.Values[0][0].(int64)
			if n < last {
				t.Errorf("count went backwards: %d -> %d", last, n)
				return
			}
			last = n
		}
	})
	wg.Wait()
	if n := query(t, r, "SELECT count(*) FROM items").Values[0][0]; n != int64(200) {
		t.Fatalf("reader saw %v rows, want 200", n)
	}
	// 写入后留在 -wal 里的数据，读连接照样看得见；shrink_memory 在读写两端都可执行。
	execute(t, w, "PRAGMA shrink_memory")
	execute(t, r, "PRAGMA shrink_memory")
}

func TestPathEscaping(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "带 空格 #100%")
	if runtime.GOOS != "windows" {
		dir = filepath.Join(dir, "a?b") // Windows 路径不允许 ?
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db := testDB(t, filepath.Join(dir, "库 1.db"))
	execute(t, db, "CREATE TABLE t(n)")
	execute(t, db, "INSERT INTO t VALUES (1)")
	if _, err := os.Stat(filepath.Join(dir, "库 1.db")); err != nil {
		t.Fatal(err)
	}
	if got := dsn(`C:\Users\a b\k.db`, OpenOptions{}); !strings.Contains(got, "file:///") {
		t.Fatalf("dsn = %q", got)
	}
	if got := dsn(":memory:", OpenOptions{BusyTimeout: -1}); !strings.Contains(got, "busy_timeout(0)") {
		t.Fatalf("dsn = %q", got)
	}
	if got := dsn("x.db", OpenOptions{ReadOnly: true, BusyTimeout: 8 * time.Second}); !strings.Contains(got, "mode=ro") || !strings.Contains(got, "busy_timeout(8000)") {
		t.Fatalf("dsn = %q", got)
	}
}
