package mcpcore

// 对应主包 fts.go 的 BuildFtsMatchQuery（recall 模式）：把用户搜索串构造成 FTS5 MATCH 查询。
// 索引侧的 SegmentTextForFts 只在写入时用，MCP 只读，所以不带。
// Mirrors BuildFtsMatchQuery of the main package; the index-side segmenter is write-only and omitted.

import (
	"sort"
	"strings"
	"unicode"
)

// isCjkChar 对应 CJK_PATTERN：/[\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff\u3040-\u30ff\uac00-\ud7af]/
func isCjkChar(r rune) bool {
	switch {
	case r >= 0x3400 && r <= 0x4dbf,
		r >= 0x4e00 && r <= 0x9fff,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0x3040 && r <= 0x30ff,
		r >= 0xac00 && r <= 0xd7af:
		return true
	}
	return false
}

func quoteFtsString(v string) string { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }

// hasSearchableToken：纯标点片段分词后是空 phrase，会把整个 AND 查询清零。
func hasSearchableToken(v string) bool {
	for _, r := range v {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}

const maxRecallClauses = 8

var cjkStopwords = func() [][]rune {
	words := []string{
		"为什么", "是不是", "怎么样", "怎么办",
		"怎么", "怎样", "如何", "什么", "哪些", "哪个", "多少",
		"可以", "能否", "需要", "应该", "我们", "你们", "他们",
		"这个", "那个", "这些", "那些", "一下", "一个", "没有",
		"以及", "还是", "或者", "并且", "但是", "因为", "所以",
		"的", "了", "着", "是", "在", "和", "与", "及", "或",
		"吗", "呢", "吧", "啊", "有", "会", "要", "对", "把",
		"被", "从", "到", "给", "让", "用", "跟", "向", "并",
		"都", "也", "又", "很", "太", "就", "才", "再", "还",
	}
	rs := make([][]rune, len(words))
	for i, w := range words {
		rs[i] = []rune(w)
	}
	// 按长度倒序、同长度保持原顺序（JS 的 sort 自 ES2019 起稳定）
	sort.SliceStable(rs, func(a, b int) bool { return len(rs[a]) > len(rs[b]) })
	return rs
}()

func hasPrefixRunes(rest, word []rune) bool {
	if len(rest) < len(word) {
		return false
	}
	for i, r := range word {
		if rest[i] != r {
			return false
		}
	}
	return true
}

// splitCjkRunForRecall 按虚词切开一段连续中文，返回实词片段。
func splitCjkRunForRecall(run string) []string {
	chars := []rune(run)
	var segments []string
	var buf []rune
	flush := func() {
		if len(buf) > 0 {
			segments = append(segments, string(buf))
			buf = nil
		}
	}
	for i := 0; i < len(chars); {
		matched := 0
		for _, w := range cjkStopwords {
			if hasPrefixRunes(chars[i:], w) {
				matched = len(w)
				break
			}
		}
		if matched > 0 {
			flush()
			i += matched
			continue
		}
		buf = append(buf, chars[i])
		i++
	}
	flush()
	return segments
}

func spacedRunes(s string) string {
	rs := []rune(s)
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = string(r)
	}
	return strings.Join(parts, " ")
}

// buildRecallMatchQuery 把用户搜索串构造成 FTS5 recall 模式的 MATCH 查询；ok=false 表示没有可检索内容。
func buildRecallMatchQuery(search string) (string, bool) {
	trimmed := jsTrim(search)
	if trimmed == "" {
		return "", false
	}
	var clauses []string
	var cjkRun []rune
	var ascii strings.Builder

	flushCjk := func() {
		if len(cjkRun) == 0 {
			return
		}
		run := string(cjkRun)
		cjkRun = nil
		segments := splitCjkRunForRecall(run)
		var meaningful []string
		for _, s := range segments {
			if len([]rune(s)) > 1 {
				meaningful = append(meaningful, s)
			}
		}
		kept := meaningful
		if len(kept) == 0 {
			if len(segments) > 0 {
				kept = segments
			} else {
				kept = []string{run}
			}
		}
		for _, s := range kept {
			clauses = append(clauses, quoteFtsString(spacedRunes(s)))
		}
	}
	flushAscii := func() {
		word := jsTrim(ascii.String())
		if word != "" && hasSearchableToken(word) {
			clauses = append(clauses, quoteFtsString(word)+"*")
		}
		ascii.Reset()
	}

	for _, r := range trimmed {
		switch {
		case isCjkChar(r):
			flushAscii()
			cjkRun = append(cjkRun, r)
		case jsSpace(r):
			flushAscii()
			flushCjk()
		default:
			flushCjk()
			ascii.WriteRune(r)
		}
	}
	flushAscii()
	flushCjk()

	if len(clauses) == 0 {
		return "", false
	}
	if len(clauses) > maxRecallClauses {
		clauses = clauses[:maxRecallClauses]
	}
	return strings.Join(clauses, " OR "), true
}
