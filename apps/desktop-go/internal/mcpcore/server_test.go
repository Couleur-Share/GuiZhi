package mcpcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInitializeAndToolsList(t *testing.T) {
	dir := newFixtureDir(t)
	out := runLines(t, dir,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01","capabilities":{},"clientInfo":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":5,"method":"nope"}`,
		`这不是 JSON`,
	)
	rs := parseResponses(t, out)
	if len(rs) != 5 {
		t.Fatalf("通知与坏行不应有响应，得到 %d 条：%s", len(rs), out)
	}
	r1 := rs[0]["result"].(map[string]any)
	if r1["protocolVersion"] != "2025-03-26" || r1["serverInfo"].(map[string]any)["version"] != "9.9.9-test" {
		t.Errorf("协商结果不对：%v", r1)
	}
	if rs[1]["result"].(map[string]any)["protocolVersion"] != latestVersion {
		t.Errorf("未知版本应回落到最新：%v", rs[1])
	}
	tools := rs[2]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "search_knowledge" || tools[1].(map[string]any)["name"] != "read_item" {
		t.Errorf("工具列表不对：%v", tools)
	}
	if rs[4]["error"].(map[string]any)["message"] != "Method not found" {
		t.Errorf("未知方法：%v", rs[4])
	}
	// 工具 schema 的键序固定（与 zod 输出一致）
	if !strings.Contains(out, `"inputSchema":{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{"query":`) {
		t.Errorf("inputSchema 键序不对：%s", out)
	}
}

func TestInitializeValidationErrorText(t *testing.T) {
	out := runLines(t, newFixtureDir(t), `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`)
	msg := parseResponses(t, out)[0]["error"].(map[string]any)["message"].(string)
	want := "[\n  {\n    \"expected\": \"string\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"params\",\n      \"protocolVersion\"\n    ],\n    \"message\": \"Invalid input: expected string, received number\"\n  },\n" +
		"  {\n    \"expected\": \"object\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"params\",\n      \"capabilities\"\n    ],\n    \"message\": \"Invalid input: expected object, received undefined\"\n  },\n" +
		"  {\n    \"expected\": \"object\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"params\",\n      \"clientInfo\"\n    ],\n    \"message\": \"Invalid input: expected object, received undefined\"\n  }\n]"
	if msg != want {
		t.Errorf("zod 报错文本不一致：\n%s", msg)
	}
}

func TestToolArgumentValidation(t *testing.T) {
	dir := newFixtureDir(t)
	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"search_knowledge", map[string]any{}, "Input validation error: Invalid arguments for tool search_knowledge: query: Invalid input: expected string, received undefined"},
		{"search_knowledge", map[string]any{"query": "x", "limit": 0}, "Input validation error: Invalid arguments for tool search_knowledge: limit: Too small: expected number to be >=1"},
		{"search_knowledge", map[string]any{"query": "x", "limit": 51}, "Input validation error: Invalid arguments for tool search_knowledge: limit: Too big: expected number to be <=50"},
		{"search_knowledge", map[string]any{"query": "x", "limit": 1.5}, "Input validation error: Invalid arguments for tool search_knowledge: limit: Invalid input: expected int, received number"},
		{"search_knowledge", map[string]any{"query": "x", "platform": "weibo"}, `Input validation error: Invalid arguments for tool search_knowledge: platform: Invalid option: expected one of "douyin"|"bilibili"|"xiaohongshu"|"youtube"|"v2ex"|"web"|"local"`},
		{"read_item", map[string]any{"id": "a", "includeFullText": "yes"}, "Input validation error: Invalid arguments for tool read_item: includeFullText: Invalid input: expected boolean, received string"},
	}
	for _, c := range cases {
		text, isErr := callTool(t, dir, c.tool, c.args)
		if !isErr || text != c.want {
			t.Errorf("%s %v:\n got  %q (isError=%v)\n want %q", c.tool, c.args, text, isErr, c.want)
		}
	}
	// 未知工具是协议级错误
	out := runLines(t, dir, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`)
	if e := parseResponses(t, out)[0]["error"].(map[string]any); e["code"] != float64(-32602) || e["message"] != "Tool nope not found" {
		t.Errorf("未知工具：%v", e)
	}
}

func TestSearchKnowledge(t *testing.T) {
	dir := seedStandardFixture(t)
	text, isErr := callTool(t, dir, "search_knowledge", map[string]any{"query": "检索"})
	if isErr {
		t.Fatalf("不应报错：%s", text)
	}
	// 回收站（a6）不出现；归档（a5）出现；按 bm25 / updated_at 排序
	for _, want := range []string{"id=a1  type=note  platform=web  collection=开发笔记  updated=", "id=a5", "id=a4", "1. 归知检索设计", "用 read_item 工具加上面某条的 id"} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少 %q：\n%s", want, text)
		}
	}
	if strings.Contains(text, "id=a6") {
		t.Errorf("回收站条目不应被检索到：\n%s", text)
	}
	if !strings.HasPrefix(text, "找到 ") || !strings.Contains(text, "条与「检索」相关的条目") {
		t.Errorf("标题行不对：%s", text)
	}

	// 合集与平台过滤
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索", "collection": "  开发笔记 "})
	if strings.Contains(text, "id=a4") || !strings.Contains(text, "id=a1") {
		t.Errorf("合集过滤不对：\n%s", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索", "platform": "web"})
	if !strings.Contains(text, "找到 1 条") || !strings.Contains(text, "id=a1") {
		t.Errorf("平台过滤不对：\n%s", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索", "collection": "不存在"})
	if text != "没有名为「不存在」的合集。现有：开发笔记、生活、Empty" {
		t.Errorf("未知合集文案：%q", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索", "limit": 1})
	if !strings.Contains(text, "，下面列出前 1 条：") || strings.Count(text, "id=") != 1 {
		t.Errorf("limit 截断文案不对：\n%s", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "zzzz不存在的词"})
	if text != "没有找到与「zzzz不存在的词」相关的条目。可以换个说法，或者把关键词拆得更短一些。" {
		t.Errorf("无命中文案：%q", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "   "})
	if text != "请给出检索关键词。" {
		t.Errorf("空检索词：%q", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "!!!"}) // 纯标点：没有可检索内容
	if !strings.HasPrefix(text, "没有找到与「!!!」相关的条目") {
		t.Errorf("纯标点检索词：%q", text)
	}
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "untitled-marker"})
	if !strings.Contains(text, "1. （无标题）") {
		t.Errorf("无标题条目：\n%s", text)
	}
	// 片段定位到命中处，前后带省略号
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "FTS5"})
	if !strings.Contains(text, "…") || !strings.Contains(text, "FTS5") {
		t.Errorf("片段应定位到命中处：\n%s", text)
	}
}

func TestReadItem(t *testing.T) {
	dir := seedStandardFixture(t)
	text, isErr := callTool(t, dir, "read_item", map[string]any{"id": "a2"})
	if isErr {
		t.Fatalf("不应报错：%s", text)
	}
	for _, want := range []string{
		"title: \"视频：Go 并发\"", "source: \"https://b23.tv/x\"", "platform: \"bilibili\"", "author: \"老王\"", "duration: \"10:00\"",
		"original_title: \"Go 并发入门\"", "type: video", "collection: \"开发笔记\"", "summary: \"讲解 Go 并发\"", "generator: 归知 GuiZhi",
		"# 视频：Go 并发", "【阅读须知】以下是「归知」从一条视频自动生成的结构化记录", "（图片：图，未包含在本文件中）", "## 口播文字稿", "大家好今天讲 us state",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少 %q：\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, "\n") {
		t.Errorf("交接稿应以换行结尾")
	}
	text, _ = callTool(t, dir, "read_item", map[string]any{"id": "a2", "includeFullText": false})
	if !strings.Contains(text, "完整口播文字稿共 ") || !strings.Contains(text, "本次未包含。开头是：") {
		t.Errorf("includeFullText=false 应截断文字稿：\n%s", text)
	}
	text, _ = callTool(t, dir, "read_item", map[string]any{"id": "a1"})
	if !strings.Contains(text, `tags: ["sqlite","检索"]`) {
		t.Errorf("标签应按名字排序：\n%s", text)
	}
	text, isErr = callTool(t, dir, "read_item", map[string]any{"id": "nope"})
	if !isErr || text != "找不到 id 为 nope 的条目。它可能已被删除；用 search_knowledge 重新检索一次。" {
		t.Errorf("不存在的条目：%q", text)
	}
	text, isErr = callTool(t, dir, "read_item", map[string]any{"id": "  "})
	if !isErr || text != "请给出条目 id。" {
		t.Errorf("空 id：%q", text)
	}
	// 与主包一致：读取不过滤回收站
	if text, isErr = callTool(t, dir, "read_item", map[string]any{"id": "a6"}); isErr || !strings.Contains(text, "# 回收站里的检索") {
		t.Errorf("回收站条目应可按 id 读取：%q", text)
	}
}

func writeScope(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "config", scopeFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScopeFiltersSearchAndRead(t *testing.T) {
	dir := seedStandardFixture(t)

	writeScope(t, dir, `{"version":1,"mode":"selected","allowedCollectionIds":["c-life"],"allowUncategorized":false}`)
	text, _ := callTool(t, dir, "search_knowledge", map[string]any{"query": "检索"})
	if strings.Contains(text, "id=a1") || strings.Contains(text, "id=a4") || !strings.Contains(text, "id=a3") {
		t.Errorf("selected 范围只应看到「生活」合集：\n%s", text)
	}
	// 合集名只在范围内解析
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索", "collection": "开发笔记"})
	if text != "没有名为「开发笔记」的合集。现有：生活" {
		t.Errorf("范围外合集：%q", text)
	}
	text, isErr := callTool(t, dir, "read_item", map[string]any{"id": "a1"})
	if !isErr || text != "条目 a1 不在归知向 MCP 开放的范围内。可在归知的「设置 → MCP 接入」里调整可访问范围。" {
		t.Errorf("范围外读取：%q", text)
	}
	if _, isErr = callTool(t, dir, "read_item", map[string]any{"id": "a3"}); isErr {
		t.Errorf("范围内读取不应报错")
	}

	writeScope(t, dir, `{"mode":"selected","allowedCollectionIds":[],"allowUncategorized":true}`)
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索"})
	if !strings.Contains(text, "id=a4") || strings.Contains(text, "id=a1") || strings.Contains(text, "id=a3") {
		t.Errorf("只开放未归合集：\n%s", text)
	}

	writeScope(t, dir, `{"mode":"selected","allowedCollectionIds":[],"allowUncategorized":false}`)
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索"})
	if text != "归知当前没有向 MCP 开放任何合集。请在归知的「设置 → MCP 接入」里调整可访问范围。" {
		t.Errorf("空范围：%q", text)
	}

	writeScope(t, dir, `{"mode":"selected","allowedCollectionIds":["c-dev"`) // 坏 JSON：退回全部可见
	text, _ = callTool(t, dir, "search_knowledge", map[string]any{"query": "检索"})
	if !strings.Contains(text, "id=a1") || !strings.Contains(text, "id=a3") {
		t.Errorf("坏 JSON 应退回全部可见：\n%s", text)
	}
}

func TestParseScope(t *testing.T) {
	def := defaultScope()
	for _, raw := range []string{``, `null`, `[]`, `"x"`, `{"mode":`, `{"mode":"selected"} trailing`, "\ufeff{}"} {
		got := parseScope([]byte(raw))
		if got.Mode != def.Mode || got.AllowUncategorized != def.AllowUncategorized || len(got.AllowedCollections) != 0 || got.AllowedCollections == nil {
			t.Errorf("%q 应退回默认值：%+v", raw, got)
		}
	}
	got := parseScope([]byte(`{"mode":"selected","allowedCollectionIds":["a","","a",1,"b",null],"allowUncategorized":false,"x":1e999}`))
	if got.Mode != "selected" || strings.Join(got.AllowedCollections, ",") != "a,b" || got.AllowUncategorized {
		t.Errorf("规整结果不对：%+v", got)
	}
	if got := parseScope([]byte(`{"mode":"weird","allowUncategorized":"no"}`)); got.Mode != "all" || !got.AllowUncategorized {
		t.Errorf("非法 mode / 非布尔 allowUncategorized：%+v", got)
	}
}

func TestMissingDatabaseReportsPathToModel(t *testing.T) {
	dir := t.TempDir()
	text, isErr := callTool(t, dir, "search_knowledge", map[string]any{"query": "x"})
	dbPath, _ := filepath.Abs(filepath.Join(dir, "data", "knowledge.db"))
	want := "检索归知知识库失败：找不到归知的知识库文件：" + dbPath + "\n若归知把数据目录改到了别处，请给 MCP server 设置 GUIZHI_DATA_DIR 环境变量指向该目录（含 data 子目录的那一层）。"
	if !isErr || text != want {
		t.Errorf("缺库文案：\n got  %q\n want %q", text, want)
	}
	text, isErr = callTool(t, dir, "read_item", map[string]any{"id": "x"})
	if !isErr || !strings.HasPrefix(text, "读取归知条目失败：找不到归知的知识库文件：") {
		t.Errorf("read_item 缺库文案：%q", text)
	}
}

func TestNotADatabaseIsReportedNotFatal(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "knowledge.db"), []byte(strings.Repeat("not a sqlite file ", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	text, isErr := callTool(t, dir, "search_knowledge", map[string]any{"query": "x"})
	if !isErr || !strings.HasPrefix(text, "检索归知知识库失败：") {
		t.Errorf("坏库应作为工具错误返回而不是崩溃：%q", text)
	}
}

// 超过读缓冲（64 KB）的单行请求必须被完整读到（ReadBytes 自动扩容）。
func TestOversizedLineIsHandled(t *testing.T) {
	dir := seedStandardFixture(t)
	huge := strings.Repeat("检索 ", 60000) // ≈ 400 KB
	params, _ := json.Marshal(map[string]any{"name": "search_knowledge", "arguments": map[string]any{"query": huge, "limit": 1}})
	line := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":` + string(params) + `}`
	if len(line) <= readBufferSize {
		t.Fatalf("测试行必须大于读缓冲，当前 %d", len(line))
	}
	rs := parseResponses(t, runLines(t, dir, line, `{"jsonrpc":"2.0","id":8,"method":"ping"}`))
	if len(rs) != 2 || rs[0]["id"] != float64(7) || rs[1]["id"] != float64(8) {
		t.Fatalf("超长行与后续请求都应有响应：%v", rs)
	}
}

// 输入在没有结尾换行时关闭，最后一行仍要处理。
func TestLastLineWithoutNewline(t *testing.T) {
	var out strings.Builder
	RunStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), &out, Options{DataDir: t.TempDir()})
	if out.String() != `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n" {
		t.Errorf("得到 %q", out.String())
	}
}

// shrinkProbe 记录空闲收缩触发次数（server.onIdleShrink 的测试探针）。
type shrinkProbe struct {
	mu   sync.Mutex
	n    int
	errs []error
}

func (p *shrinkProbe) hook(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	p.errs = append(p.errs, err)
}

func (p *shrinkProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

func waitShrinkCount(t *testing.T, p *shrinkProbe, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for p.count() < want {
		if time.Now().After(deadline) {
			t.Fatalf("等待空闲收缩超时：已触发 %d 次，想要 %d", p.count(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func toolCall(t *testing.T, srv *server, name string, args map[string]any) {
	t.Helper()
	if _, rpcErr := srv.callTool(context.Background(), name, args, true); rpcErr != nil {
		t.Fatalf("callTool：%v", rpcErr)
	}
}

// 工具调用结束后经过空闲时长触发一次收缩；之后没有新调用就不再重复触发。
func TestIdleShrinkFiresAfterToolCall(t *testing.T) {
	dir := seedStandardFixture(t)
	probe := &shrinkProbe{}
	srv := &server{dataDir: dir, version: "t", idleShrinkDelay: 20 * time.Millisecond, onIdleShrink: probe.hook}
	defer srv.close()

	toolCall(t, srv, "search_knowledge", map[string]any{"query": "检索"})
	waitShrinkCount(t, probe, 1)
	if probe.errs[0] != nil {
		t.Errorf("shrinkMemory 不应出错：%v", probe.errs[0])
	}
	time.Sleep(100 * time.Millisecond)
	if n := probe.count(); n != 1 {
		t.Errorf("没有新调用时不应重复收缩：%d 次", n)
	}
	// 再来一次调用，再次计时并触发
	toolCall(t, srv, "read_item", map[string]any{"id": "a1"})
	waitShrinkCount(t, probe, 2)
}

// 返回错误文本的调用（条目不存在）只要库已打开，同样重新计时。
func TestIdleShrinkFiresAfterToolErrorResult(t *testing.T) {
	dir := seedStandardFixture(t)
	probe := &shrinkProbe{}
	srv := &server{dataDir: dir, version: "t", idleShrinkDelay: 20 * time.Millisecond, onIdleShrink: probe.hook}
	defer srv.close()
	toolCall(t, srv, "read_item", map[string]any{"id": "no-such-item"})
	waitShrinkCount(t, probe, 1)
}

// 库没打开（找不到文件）时不建定时器，也不会误触发。
func TestIdleShrinkNotArmedWithoutStore(t *testing.T) {
	probe := &shrinkProbe{}
	srv := &server{dataDir: t.TempDir(), version: "t", idleShrinkDelay: 10 * time.Millisecond, onIdleShrink: probe.hook}
	defer srv.close()
	toolCall(t, srv, "search_knowledge", map[string]any{"query": "x"})
	time.Sleep(80 * time.Millisecond)
	if n := probe.count(); n != 0 {
		t.Errorf("库未打开不应收缩：%d 次", n)
	}
}

// 连续调用期间（间隔小于空闲时长）不会收缩：每次调用都撤销旧计时。
func TestIdleShrinkResetsOnActivity(t *testing.T) {
	dir := seedStandardFixture(t)
	probe := &shrinkProbe{}
	srv := &server{dataDir: dir, version: "t", idleShrinkDelay: 150 * time.Millisecond, onIdleShrink: probe.hook}
	defer srv.close()
	for i := 0; i < 5; i++ {
		toolCall(t, srv, "read_item", map[string]any{"id": "a1"})
		time.Sleep(30 * time.Millisecond)
	}
	if n := probe.count(); n != 0 {
		t.Errorf("持续活动期间不应收缩：%d 次", n)
	}
	waitShrinkCount(t, probe, 1)
}

// 有调用在途时回调让路；close() 之后不再触发。
func TestIdleShrinkSkipsInFlightAndStopsAfterClose(t *testing.T) {
	dir := seedStandardFixture(t)
	probe := &shrinkProbe{}
	srv := &server{dataDir: dir, version: "t", idleShrinkDelay: 150 * time.Millisecond, onIdleShrink: probe.hook}
	toolCall(t, srv, "read_item", map[string]any{"id": "a1"})

	// 模拟在途调用：直接以当前代号触发回调，应因 inFlight>0 放弃
	srv.beginCall()
	srv.idleShrink(srv.idleGen)
	srv.idleShrink(srv.idleGen - 1)
	if n := probe.count(); n != 0 {
		t.Fatalf("在途调用时不应收缩：%d 次", n)
	}
	srv.endCall() // 重新计时，随后触发
	waitShrinkCount(t, probe, 1)

	// 重新计时后立刻 close：定时器被停掉，已排队的回调也因 closed 放弃
	toolCall(t, srv, "read_item", map[string]any{"id": "a1"})
	srv.close()
	time.Sleep(300 * time.Millisecond)
	if n := probe.count(); n != 1 {
		t.Errorf("close() 之后不应再收缩：共 %d 次", n)
	}
	srv.idleShrink(srv.idleGen) // 直接调用回调也应因 closed 放弃
	if n := probe.count(); n != 1 {
		t.Errorf("close() 之后回调不应执行：共 %d 次", n)
	}
	// close 之后的调用（理论上不会发生）不得重新建定时器
	srv.beginCall()
	srv.endCall()
	if srv.idleTimer != nil {
		t.Error("close() 之后不应再建定时器")
	}
}

// 并发调用 + 空闲收缩 + close 竞态（配合 -race）。
func TestIdleShrinkConcurrentWithCallsAndClose(t *testing.T) {
	dir := seedStandardFixture(t)
	srv := &server{dataDir: dir, version: "t", idleShrinkDelay: time.Millisecond}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = srv.callTool(context.Background(), "search_knowledge", map[string]any{"query": "检索"}, true)
				time.Sleep(time.Millisecond)
			}
		}()
	}
	wg.Wait()
	time.Sleep(20 * time.Millisecond)
	srv.close()
	srv.close() // 重复关闭无害
}

func TestDefaultServerVersion(t *testing.T) {
	var out strings.Builder
	RunStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{}}}`+"\n"), &out, Options{DataDir: t.TempDir()})
	if !strings.Contains(out.String(), `"serverInfo":{"name":"guizhi","version":"0.0.0-dev"}`) {
		t.Errorf("默认版本号：%s", out.String())
	}
}
