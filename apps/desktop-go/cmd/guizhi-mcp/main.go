// guizhi-mcp 是归知 MCP server 的独立轻量可执行文件：零 UI、零 Viva、零 MyGo、零 goja，
// 只依赖标准库与 modernc.org/sqlite（见 internal/mcpcore）。AI 客户端（Cursor / Codex / T3 Code 等）
// 每个会话各拉起一个实例，常驻内存必须尽量小——GuiZhi.exe 是含整套 GUI 栈的大程序，不适合做这件事。
//
// 协议与 `GuiZhi.exe --mcp` 完全一致；stdout 只写 JSON-RPC，诊断日志只写 stderr。
// 构建：go build -trimpath -ldflags "-s -w -H=windowsgui -X main.packagedBuild=true -X main.mcpServerVersion=<版本>" ./cmd/guizhi-mcp
// （-H=windowsgui 避免被 GUI 宿主不带 CREATE_NO_WINDOW 拉起时闪出黑色控制台窗口；管道的 stdin/stdout 照常可用。）
// guizhi-mcp is the standalone lightweight MCP server binary (stdlib + modernc sqlite only).
package main

import (
	"context"
	"flag"
	"os"
	"runtime/debug"

	"guizhi-mygo-shell/internal/mcpcore"
)

// 由 -ldflags "-X main.mcpServerVersion=..." 注入；与 GuiZhi.exe 的版本号一致，开发态回落 0.0.0-dev。
var mcpServerVersion = "0.0.0-dev"

// 由 -ldflags "-X main.packagedBuild=true" 注入：打包版才会考虑「安装目录旁的 data」作为数据目录（同 GuiZhi.exe）。
var packagedBuild = "false"

func main() {
	userData := flag.String("userdata", "", "userData 目录（含 data/knowledge.db 与 config/）；不给则按 GUIZHI_DATA_DIR、data-path.json、%APPDATA%\\GuiZhi 的顺序解析，与 GuiZhi.exe 一致")
	// -mcp / --mcp 仅为兼容旧的 `GuiZhi.exe --mcp` 启动参数：接受并忽略。
	_ = flag.Bool("mcp", false, "兼容 GuiZhi.exe --mcp 的参数，接受并忽略")
	flag.Parse()

	// 常驻进程：把 GC 触发点调得比默认保守，用少量 CPU 换更低的常驻内存；用户显式设了 GOGC 就尊重它。
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	mcpcore.RunStdio(context.Background(), os.Stdin, os.Stdout, mcpcore.Options{
		DataDir:       mcpcore.ResolveUserDataDir(*userData, packagedBuild == "true"),
		ServerVersion: mcpServerVersion,
	})
}
