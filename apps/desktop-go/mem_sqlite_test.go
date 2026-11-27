package main

// SQLite 页缓存封顶与空闲收缩的真实库测试：临时 WAL 库 + 读写 / 只读双连接，不 mock mygo 插件。
// Real-database tests for the SQLite page-cache cap and idle shrink (temp WAL db, rw + ro connections).

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// openSQLiteMemoryPair 建一个临时 WAL 库并返回读写 / 只读两条连接（只读必须在库已建好后打开）。
func openSQLiteMemoryPair(t *testing.T) (rw, ro *sqlite.DB) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mem.db")
	rw, err := sqlite.Open(ctx, path, sqlite.OpenOptions{})
	if err != nil {
		t.Fatalf("打开读写连接：%v", err)
	}
	t.Cleanup(func() { rw.Close() })
	if _, err := rw.Query(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		t.Fatalf("切 WAL：%v", err)
	}
	if _, err := rw.Execute(ctx, "CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := rw.Execute(ctx, "INSERT INTO t (v) VALUES (?)", fmt.Sprintf("row-%d-%0200d", i, i)); err != nil {
			t.Fatal(err)
		}
	}
	ro, err = sqlite.Open(ctx, path, sqlite.OpenOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("打开只读连接：%v", err)
	}
	t.Cleanup(func() { ro.Close() })
	return rw, ro
}

func cacheSizeOf(t *testing.T, db *sqlite.DB) int64 {
	t.Helper()
	rows, err := db.Query(context.Background(), "PRAGMA cache_size")
	if err != nil || len(rows.Values) != 1 || len(rows.Values[0]) != 1 {
		t.Fatalf("读 cache_size：%v %v", rows, err)
	}
	n, ok := rows.Values[0][0].(int64)
	if !ok {
		t.Fatalf("cache_size 类型 %T", rows.Values[0][0])
	}
	return n
}

// 实测结论：mygo 只读连接上 Execute 与 Query 都允许 PRAGMA cache_size / shrink_memory，故统一用 Execute。
func TestSQLiteMemoryReadOnlyConnectionAllowsPragma(t *testing.T) {
	_, ro := openSQLiteMemoryPair(t)
	ctx := context.Background()
	for _, stmt := range []string{"PRAGMA cache_size = -2000", "PRAGMA shrink_memory"} {
		if _, err := ro.Execute(ctx, stmt); err != nil {
			t.Errorf("只读连接 Execute(%q) 应成功：%v", stmt, err)
		}
		if _, err := ro.Query(ctx, stmt); err != nil {
			t.Errorf("只读连接 Query(%q) 应成功：%v", stmt, err)
		}
	}
	// 只读语义不能被 PRAGMA 绕开
	if _, err := ro.Execute(ctx, "DELETE FROM t"); err == nil {
		t.Error("只读连接不应允许写入")
	}
}

func TestSQLiteMemoryConfigureCapsCacheSize(t *testing.T) {
	rw, ro := openSQLiteMemoryPair(t)
	configureSQLiteMemory(context.Background(), rw, ro)
	if got := cacheSizeOf(t, rw); got != sqliteRWCacheSizeKiB {
		t.Errorf("读写连接 cache_size = %d，想要 %d", got, sqliteRWCacheSizeKiB)
	}
	if got := cacheSizeOf(t, ro); got != sqliteROCacheSizeKiB {
		t.Errorf("只读连接 cache_size = %d，想要 %d", got, sqliteROCacheSizeKiB)
	}
}

func TestSQLiteMemoryConfigureToleratesNil(t *testing.T) {
	rw, _ := openSQLiteMemoryPair(t)
	configureSQLiteMemory(context.Background(), nil, nil)
	configureSQLiteMemory(context.Background(), rw, nil)
	if got := cacheSizeOf(t, rw); got != sqliteRWCacheSizeKiB {
		t.Errorf("只配读写连接：cache_size = %d", got)
	}
}

// 已关闭的连接上设置失败只记日志，不 panic、不阻断。
func TestSQLiteMemoryConfigureClosedConnectionDoesNotPanic(t *testing.T) {
	rw, ro := openSQLiteMemoryPair(t)
	rw.Close()
	ro.Close()
	configureSQLiteMemory(context.Background(), rw, ro)
	(&Library{db: rw, ro: ro}).shrinkSQLiteMemory()
}

func TestSQLiteMemoryShrinkScenarios(t *testing.T) {
	rw, ro := openSQLiteMemoryPair(t)
	ctx := context.Background()
	// 先把页缓存读热，再收缩
	for _, db := range []*sqlite.DB{rw, ro} {
		if _, err := db.Query(ctx, "SELECT count(*), sum(length(v)) FROM t"); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		lib  *Library
	}{
		{"nil 库", nil},
		{"空库", &Library{}},
		{"双连接", &Library{db: rw, ro: ro}},
		{"仅读写", &Library{db: rw}},
		{"仅只读", &Library{ro: ro}},
		{"ro 与 db 同一连接", &Library{db: rw, ro: rw}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { defer close(done); c.lib.shrinkSQLiteMemory() }()
			select {
			case <-done:
			case <-time.After(sqliteShrinkTimeout + 3*time.Second):
				t.Fatal("shrinkSQLiteMemory 不应阻塞")
			}
		})
	}
	// 收缩只释放缓存，数据与连接都应仍可用
	rows, err := rw.Query(ctx, "SELECT count(*) FROM t")
	if err != nil || rows.Values[0][0].(int64) != 200 {
		t.Errorf("收缩后读写连接数据异常：%v %v", rows, err)
	}
	if rows, err = ro.Query(ctx, "SELECT count(*) FROM t"); err != nil || rows.Values[0][0].(int64) != 200 {
		t.Errorf("收缩后只读连接数据异常：%v %v", rows, err)
	}
}

// 连接被长事务占住时，收缩在超时内放弃，TrimMemory 整体不被卡死。
func TestSQLiteMemoryShrinkBusyConnectionTimesOut(t *testing.T) {
	rw, ro := openSQLiteMemoryPair(t)
	l := &Library{db: rw, ro: ro}
	hold, release := make(chan struct{}), make(chan struct{})
	go func() {
		// 用递归 CTE 制造一次足够长的查询，占住读写连接的 gate。
		close(hold)
		_, _ = rw.Query(context.Background(), "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 30000000) SELECT count(*) FROM c")
		close(release)
	}()
	<-hold
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	l.shrinkSQLiteMemory()
	if d := time.Since(start); d > sqliteShrinkTimeout+3*time.Second {
		t.Errorf("shrinkSQLiteMemory 耗时 %v，应在超时内返回", d)
	}
	rw.Close() // 中断仍在跑的长查询，避免拖慢测试
	<-release
}
