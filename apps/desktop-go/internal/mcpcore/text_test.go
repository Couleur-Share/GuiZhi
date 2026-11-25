package mcpcore

import (
	"strings"
	"testing"
)

func TestBuildRecallMatchQuery(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"!!!", "", false},
		{"hello", `"hello"*`, true},
		{"hello world", `"hello"* OR "world"*`, true},
		{"检索", `"检 索"`, true},
		{"为什么检索很慢", `"检 索"`, true}, // 虚词被切掉；单字实词「慢」在有双字实词时被丢弃
		{`say "hi"`, `"say"* OR """hi"""*`, true},
		{"a b c d e f g h i j", `"a"* OR "b"* OR "c"* OR "d"* OR "e"* OR "f"* OR "g"* OR "h"*`, true}, // 最多 8 个子句
	}
	for _, c := range cases {
		got, ok := buildRecallMatchQuery(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%q → %q (%v)，want %q (%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSnippets(t *testing.T) {
	if got := makeSnippet("# 标题\n\n> 引用 **加粗** [链接](http://x) `code`\n- 列表项"); got != "标题 引用 加粗 链接 code 列表项" {
		t.Errorf("toPlainText：%q", got)
	}
	long := strings.Repeat("字", 200)
	if got := makeSnippet(long); got != strings.Repeat("字", 160)+"…" {
		t.Errorf("长文本应截到 160 个 UTF-16 单元：%d", len([]rune(got)))
	}
	// 命中靠后时，片段前面留 30 个字符并带省略号
	text := strings.Repeat("前", 100) + "目标词" + strings.Repeat("后", 200)
	got := makeSearchSnippet(text, "目标词")
	if !strings.HasPrefix(got, "…"+strings.Repeat("前", 30)+"目标词") || !strings.HasSuffix(got, "…") {
		t.Errorf("命中片段：%q", got)
	}
	// 命中靠前 / 未命中：退回开头片段
	if got := makeSearchSnippet("目标词在最前面", "目标词"); got != "目标词在最前面" {
		t.Errorf("靠前命中：%q", got)
	}
	if got := makeSearchSnippet("没有命中", "zzz"); got != "没有命中" {
		t.Errorf("未命中：%q", got)
	}
	// 代理对按 UTF-16 码元计长度
	if n := utf16Len("a😀"); n != 3 {
		t.Errorf("utf16Len：%d", n)
	}
}

func TestJSStringHelpers(t *testing.T) {
	if got := jsTrim("\ufeff \u00a0x\u3000"); got != "x" {
		t.Errorf("jsTrim：%q", got)
	}
	if got := jsLower("İΑΣ"); got != "i\u0307ας" {
		t.Errorf("jsLower：%q", got)
	}
	if got := jsonString("<a>&\u2028"); got != "\"<a>&\u2028\"" {
		t.Errorf("jsonString：%q", got)
	}
	if got := withThousands(1234567); got != "1,234,567" {
		t.Errorf("withThousands：%q", got)
	}
}

func TestHandoffForumDropsReplies(t *testing.T) {
	item := aiHandoffItem{Title: "帖", ItemType: "forum", CreatedAtMs: 1_700_000_000_000,
		Content: "正文\n\n## 讨论总结\n总结内容\n\n## 讨论\n第一楼\n第二楼"}
	full := buildAiHandoff(item, true)
	short := buildAiHandoff(item, false)
	if !strings.Contains(full.Text, "第一楼") || strings.Contains(short.Text, "第一楼") || !strings.Contains(short.Text, "总结内容") {
		t.Errorf("includeFullText=false 应只去掉逐楼回复：\n%s", short.Text)
	}
	if short.OmittedChars == 0 || !strings.Contains(short.Text, "逐楼回复原文共") {
		t.Errorf("应登记略去的字数：%+v", short)
	}
}
