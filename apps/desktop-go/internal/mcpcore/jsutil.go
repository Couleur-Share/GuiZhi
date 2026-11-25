package mcpcore

// JavaScript 语义辅助：空白集合、trim、小写、UTF-16 截取与 JSON.stringify 风格的转义。
// 与 apps/desktop-go 主包里的同名函数逐字等价（fts.go / inbox_write.go / snippet.go / knowledge_list.go），
// 因为 MCP 输出必须与 TS 版及 `GuiZhi.exe --mcp` 一致；本包不依赖主包，所以这里保留一份独立副本，
// 由主包 mcp_test.go 的对拍测试保证两份实现不会悄悄跑偏。
// JavaScript semantics helpers, byte-for-byte equivalent to the same-named helpers in the main package.

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf16"
)

// jsSpace 复刻 JavaScript 正则 \s 与 String.prototype.trim 的空白集合，
// 与 Go 的 unicode.IsSpace 在 U+0085、U+FEFF 上不同。
func jsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func jsTrim(s string) string { return strings.TrimFunc(s, jsSpace) }

// jsLower 对应 JS 的 toLowerCase：İ（U+0130）展开为 i + U+0307，词尾 Σ 变 ς，其余同 strings.ToLower。
func jsLower(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case r == 0x130:
			b.WriteString("i\u0307")
		case r == 0x3a3 && isFinalSigma(rs, i):
			b.WriteRune(0x3c2)
		default:
			b.WriteString(strings.ToLower(string(r)))
		}
	}
	return b.String()
}

// isFinalSigma 实现 Unicode 的 Final_Sigma 条件：前面有字母（可隔着 case-ignorable），后面没有字母。
func isFinalSigma(rs []rune, i int) bool {
	isCased := func(r rune) bool {
		return strings.ToLower(string(r)) != string(r) || strings.ToUpper(string(r)) != string(r)
	}
	isIgnorable := func(r rune) bool {
		switch r {
		case '\'', '.', ':', '^', '`', '\u00a8', '\u00ad', '\u00af', '\u00b4', '\u00b7', '\u00b8', '\u2019':
			return true
		}
		return r >= 0x300 && r <= 0x36f
	}
	j := i - 1
	for j >= 0 && isIgnorable(rs[j]) {
		j--
	}
	if j < 0 || !isCased(rs[j]) {
		return false
	}
	k := i + 1
	for k < len(rs) && isIgnorable(rs[k]) {
		k++
	}
	return !(k < len(rs) && isCased(rs[k]))
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// utf16Slice 对应 JS 的 s.slice(0, n)（按 UTF-16 码元）。被截断的代理对在 Go 字符串里无法表示，用 U+FFFD。
func utf16Slice(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}

func u16(s string) []uint16     { return utf16.Encode([]rune(s)) }
func fromU16(u []uint16) string { return string(utf16.Decode(u)) }

// collapseWhitespace 把连续的 JS 空白折成单个空格并两端 trim。
func collapseWhitespace(text string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range text {
		if jsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
			}
			inSpace = true
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return jsTrim(b.String())
}

// marshalNoEscape 是不转义 <>& 的 json.Marshal，去掉结尾换行。
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// jsonString 与 JSON.stringify 对字符串的输出一致（不转义 <>& 与 U+2028/2029）。
func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	out := strings.TrimSuffix(buf.String(), "\n")
	out = strings.ReplaceAll(out, `\u2028`, "\u2028")
	return strings.ReplaceAll(out, `\u2029`, "\u2029")
}

// jsStringifyStrings 等价于 JSON.stringify(string[])。
func jsStringifyStrings(ss []string) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = jsonString(s)
	}
	return "[" + strings.Join(parts, ",") + "]"
}
