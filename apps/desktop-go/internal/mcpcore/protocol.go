package mcpcore

// MCP 协议层：JSON-RPC 类型、zod 风格的校验报错、工具定义与入参校验。
// 协议行为按 @modelcontextprotocol/server 2.0.0 的实测结果对拍（含协议版本协商、zod 校验报错原文），
// 与主包 mcp_server.go 的 `--mcp` 实现逐字节一致。
// Protocol layer, byte-identical to the main package's `--mcp` implementation.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// SDK 2.0.0 的 legacy 协商表（实测：2026-07-28 及未知版本回落到最新）。
var supportedVersions = []string{"2024-10-07", "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}

const latestVersion = "2025-11-25"

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// zod 的 invalid_type 问题（协议层校验报错会把 issues 数组整段 JSON.stringify 进 message）。
type zodTypeIssue struct {
	Expected string `json:"expected"`
	Code     string `json:"code"`
	Path     []any  `json:"path"`
	Message  string `json:"message"`
}

func zodIssuesJSON(issues []zodTypeIssue) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(issues)
	return strings.TrimRight(buf.String(), "\n")
}

// zodTypeName 对应 zod v4 的 parsedType：invalid_type 报错里的 "received X"。
func zodTypeName(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		if math.IsNaN(t) {
			return "nan"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

func zodExpected(expected string, v any, present bool) string {
	got := "undefined"
	if present {
		got = zodTypeName(v)
	}
	return fmt.Sprintf("Invalid input: expected %s, received %s", expected, got)
}

func isString(v any) bool { _, ok := v.(string); return ok }
func isObject(v any) bool { _, ok := v.(map[string]any); return ok }

// ── 工具定义（文案与 server.ts 逐字一致）──

const searchDesc = "在用户的「归知」个人知识库里做全文检索，返回匹配条目的 id、标题、来源平台与正文片段。" +
	"知识库里存的是用户主动采集的内容：抖音/B站/小红书/YouTube 视频（含完整口播转写稿）、" +
	"V2EX 讨论帖、网页剪藏、本地图文与音视频。" +
	"想了解某条的完整内容时，再用 read_item 加上这里返回的 id。"

const readDesc = "按 id 读取归知知识库中某个条目的完整记录，返回一份自包含的 Markdown：" +
	"来源链接、平台、作者、时长等元信息，AI 生成的内容总结，以及完整的口播文字稿或图中文字。" +
	"开头附有阅读须知，说明这份材料的来源与可信度边界，请照它说的做。"

var platforms = []string{"douyin", "bilibili", "xiaohongshu", "youtube", "v2ex", "web", "local"}

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }

func toolList() []any {
	schema := func(props map[string]any, order []string, required []string) json.RawMessage {
		// 键序与 zod 输出一致：type, $schema, properties, required
		var sb strings.Builder
		sb.WriteString(`{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":{`)
		for i, k := range order {
			if i > 0 {
				sb.WriteString(",")
			}
			kb, _ := json.Marshal(k)
			vb, _ := marshalNoEscape(props[k])
			sb.Write(kb)
			sb.WriteString(":")
			sb.Write(vb)
		}
		sb.WriteString(`},"required":`)
		rb, _ := json.Marshal(required)
		sb.Write(rb)
		sb.WriteString("}")
		return json.RawMessage(sb.String())
	}
	searchProps := map[string]any{
		"query":      rawJSON(`{"type":"string","description":"检索关键词。可以是词组；中文长句会被自动拆词，不必逐字精确"}`),
		"limit":      rawJSON(`{"description":"最多返回几条，默认 10","type":"integer","minimum":1,"maximum":50}`),
		"platform":   rawJSON(`{"description":"只看某个来源平台的条目","type":"string","enum":["douyin","bilibili","xiaohongshu","youtube","v2ex","web","local"]}`),
		"collection": rawJSON(`{"description":"只看某个合集（按名字精确匹配）","type":"string"}`),
	}
	readProps := map[string]any{
		"id":              rawJSON(`{"type":"string","description":"条目 id，由 search_knowledge 返回"}`),
		"includeFullText": rawJSON(`{"description":"是否包含完整口播文字稿与论坛逐楼回复，默认 true。只想快速判断这条讲什么时可以设为 false，能省下大量 token","type":"boolean"}`),
	}
	return []any{
		map[string]any{"name": "search_knowledge", "title": "检索归知知识库", "description": searchDesc,
			"inputSchema": schema(searchProps, []string{"query", "limit", "platform", "collection"}, []string{"query"})},
		map[string]any{"name": "read_item", "title": "读取归知条目全文", "description": readDesc,
			"inputSchema": schema(readProps, []string{"id", "includeFullText"}, []string{"id"})},
	}
}

// ── 入参校验（zod 对象：按 shape 顺序逐字段校验，未知键静默丢弃）──

// validateToolArgs 返回校验错误（SDK 把多条问题以 ", " 拼接）；ok 时通过 args 返回已规整的字段。
func validateToolArgs(tool string, raw any, has bool) (issues []string, args map[string]any) {
	args = map[string]any{}
	// SDK：args ?? {}
	if !has || raw == nil {
		raw = map[string]any{}
	}
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return []string{zodExpected("object", raw, true)}, nil
	}
	field := func(name string) (any, bool) { v, ok := obj[name]; return v, ok }
	str := func(name string, required bool) {
		v, ok := field(name)
		if !ok {
			if required {
				issues = append(issues, name+": "+zodExpected("string", nil, false))
			}
			return
		}
		if _, isStr := v.(string); !isStr {
			issues = append(issues, name+": "+zodExpected("string", v, true))
			return
		}
		args[name] = v
	}
	switch tool {
	case "search_knowledge":
		str("query", true)
		if v, ok := field("limit"); ok {
			n, isNum := v.(float64)
			switch {
			case !isNum:
				issues = append(issues, "limit: "+zodExpected("number", v, true))
			default:
				bad := false
				switch {
				case n != math.Trunc(n) || math.IsInf(n, 0): // int 检查带 abort，后面的 min/max 不再报
					issues = append(issues, "limit: Invalid input: expected int, received number")
					bad = true
				case n < 1:
					issues = append(issues, "limit: Too small: expected number to be >=1")
					bad = true
				case n > 50:
					issues = append(issues, "limit: Too big: expected number to be <=50")
					bad = true
				}
				if !bad {
					args["limit"] = n
				}
			}
		}
		if v, ok := field("platform"); ok {
			s, isStr := v.(string)
			valid := false
			if isStr {
				for _, p := range platforms {
					if p == s {
						valid = true
					}
				}
			}
			if !valid {
				quoted := make([]string, len(platforms))
				for i, p := range platforms {
					quoted[i] = `"` + p + `"`
				}
				issues = append(issues, "platform: Invalid option: expected one of "+strings.Join(quoted, "|"))
			} else {
				args["platform"] = s
			}
		}
		str("collection", false)
	case "read_item":
		str("id", true)
		if v, ok := field("includeFullText"); ok {
			if b, isBool := v.(bool); isBool {
				args["includeFullText"] = b
			} else {
				issues = append(issues, "includeFullText: "+zodExpected("boolean", v, true))
			}
		}
	}
	return issues, args
}
