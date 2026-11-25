package mcpcore

// MCP 可访问范围（config/mcp.json）：对应主包 mcp.go 的 mcpScope 读取与可见性判断。
// 每次工具调用都重读文件，所以用户在归知里改了范围立即生效。
// 写入（mcp:setScope）留在 GUI 主程序，这里只读。
// MCP access scope (config/mcp.json): read-only mirror of the main package's mcpScope.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

const scopeFileName = "mcp.json"

type scope struct {
	Mode               string
	AllowedCollections []string
	AllowUncategorized bool
}

func defaultScope() scope {
	return scope{Mode: "all", AllowedCollections: []string{}, AllowUncategorized: true}
}

// parseScope 对应 parseMcpScope：坏数据（非法 JSON、尾随垃圾、非对象）一律退回「全部可见」。
// 数组能被 JS 当对象用但没有这些属性，结果同样是默认值。
func parseScope(data []byte) scope {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // 超大数字在 JS 里是 Infinity 而不是解析错误
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return defaultScope()
	}
	if _, err := dec.Token(); err != io.EOF { // 值之后只允许空白
		return defaultScope()
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return defaultScope()
	}
	s := defaultScope()
	if obj["mode"] == "selected" {
		s.Mode = "selected"
	}
	if arr, ok := obj["allowedCollectionIds"].([]any); ok {
		seen := map[string]bool{}
		for _, v := range arr {
			if id, ok := v.(string); ok && id != "" && !seen[id] {
				seen[id] = true
				s.AllowedCollections = append(s.AllowedCollections, id)
			}
		}
	}
	if b, ok := obj["allowUncategorized"].(bool); ok {
		s.AllowUncategorized = b
	}
	return s
}

func readScope(configDir string) scope {
	data, err := os.ReadFile(filepath.Join(configDir, scopeFileName))
	if err != nil {
		return defaultScope()
	}
	return parseScope(data)
}

// visible 判断条目所在合集是否对 MCP 开放；collectionID 为空表示未归入任何合集。
func (s scope) visible(collectionID string) bool {
	if s.Mode == "all" {
		return true
	}
	if collectionID == "" {
		return s.AllowUncategorized
	}
	for _, a := range s.AllowedCollections {
		if a == collectionID {
			return true
		}
	}
	return false
}

// empty 为真表示「一条都不给看」：selected 且没勾任何合集、也不含未归合集。
func (s scope) empty() bool {
	return s.Mode == "selected" && len(s.AllowedCollections) == 0 && !s.AllowUncategorized
}
