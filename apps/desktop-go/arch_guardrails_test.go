package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestArchitectureGuardrails 用 AST 静态检查替代 AGENTS.md / desktop-development.md 中的文字叮嘱：
//  1. 外部网页抓取必须走 safe_fetch.go（net_safety.go SSRF 防护），禁止非测试代码调 http.Get/Post/Head/PostForm/DefaultClient，
//     且新建 http.Client 仅允许在已审计的白名单文件内出现；
//  2. WAL 数据库不得绕过 db_wal.go / backup.go / legacy_migrate.go 直接对 knowledge.db 调用 copyFile；
//  3. -bench 离屏自动化窗口必须处于屏幕外（benchX <= -10000）且不得把 -bench 设为隐藏窗口（隐藏窗口会导致 WebView2 合成器停摆）。
func TestArchitectureGuardrails(t *testing.T) {
	allowedHTTPClientFiles := map[string]bool{
		"ai_chat.go":        true,
		"ai_proxy.go":       true,
		"flaresolverr.go":   true,
		"funasr_service.go": true,
		"managed_tools.go":  true,
		"reading_search.go": true,
		"render_net.go":     true,
		"safe_fetch.go":     true,
		"server_asr.go":     true,
		"server_main.go":    true,
		"updater.go":        true,
	}
	allowedDBCopyFiles := map[string]bool{
		"db_wal.go":         true,
		"backup.go":         true,
		"legacy_migrate.go": true,
	}
	bannedHTTPPkgFuncs := map[string]bool{
		"Get":           true,
		"Post":          true,
		"PostForm":      true,
		"Head":          true,
		"DefaultClient": true,
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	parsedCount := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsedCount++
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", name, err)
		}

		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.SelectorExpr:
				if ident, ok := node.X.(*ast.Ident); ok && ident.Name == "http" {
					if bannedHTTPPkgFuncs[node.Sel.Name] {
						pos := fset.Position(node.Pos())
						t.Errorf("%s:%d 禁止直接使用 http.%s（缺少 SSRF/代理守卫），外部抓取请走 safe_fetch.go", name, pos.Line, node.Sel.Name)
					}
				}
			case *ast.CompositeLit:
				if sel, ok := node.Type.(*ast.SelectorExpr); ok {
					if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "http" && sel.Sel.Name == "Client" {
						if !allowedHTTPClientFiles[filepath.Base(name)] {
							pos := fset.Position(node.Pos())
							t.Errorf("%s:%d 未在白名单内直接构造 http.Client；网页/平台抓取必须走 safe_fetch.go（net_safety.go）", name, pos.Line)
						}
					}
				}
			case *ast.CallExpr:
				if ident, ok := node.Fun.(*ast.Ident); ok && ident.Name == "copyFile" && !allowedDBCopyFiles[name] {
					for _, arg := range node.Args {
						if lit, ok := arg.(*ast.BasicLit); ok && strings.Contains(lit.Value, ".db") {
							pos := fset.Position(node.Pos())
							t.Errorf("%s:%d 禁止对 WAL 数据库直接调用 copyFile（会漏掉 -wal 丢数据），请使用 VACUUM INTO / copyDatabaseFiles / checkpointLiveWAL", name, pos.Line)
						}
					}
				}
			}
			return true
		})
	}
	if parsedCount < 30 {
		t.Fatalf("扫描到的生产 Go 文件数异常过少: %d", parsedCount)
	}

	mainSrcBytes, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	mainSrc := string(mainSrcBytes)
	if !strings.Contains(mainSrc, "X:      benchX(*bench), Y: benchX(*bench)") && !strings.Contains(mainSrc, "benchX(*bench)") {
		t.Errorf("main.go 缺少 benchX(*bench) 离屏窗口坐标设置")
	}
	if strings.Contains(mainSrc, "Hidden: *bench") || strings.Contains(mainSrc, "Hidden: automation") {
		t.Errorf("main.go 不得在 -bench 模式下将窗口设为 Hidden（隐藏窗口会让合成器停摆，截图拿不到新帧）")
	}
	if !strings.Contains(mainSrc, "return -32000") {
		t.Errorf("main.go benchX(true) 必须返回离屏负坐标（-32000）以保证离屏合成器持续出帧")
	}
}
