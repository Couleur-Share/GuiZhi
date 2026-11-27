package main

// AI 交接稿的三级信源标注与个人批注置顶（旧条目无 UserNote / SourceOrigin 时逐字节不变，由 TestAiHandoffParity 保证）。

import (
	"strings"
	"testing"
)

func TestAiHandoffSourceTierLabelsAndNote(t *testing.T) {
	base := aiHandoffItem{Title: "标题", Content: "原文正文", ItemType: "webpage", CreatedAtMs: 1700000000000}
	cases := []struct {
		name         string
		origin, note string
		label        string
		tier         string
	}{
		{"用户原创", "manual", "", "[信源：用户/Agent 个人实测记录]", `source_tier: "T1"`},
		{"Agent 写入", "agent", "", "[信源：用户/Agent 个人实测记录]", `source_tier: "T1"`},
		{"外部资料加批注", "capture", "我的看法", "[信源：含个人批注的外部资料]", `source_tier: "T1"`},
		{"外部剪藏", "capture", "", "[信源：外部平台剪藏，未经人工核实]", `source_tier: "T3"`},
	}
	for _, c := range cases {
		item := base
		item.SourceOrigin, item.UserNote = c.origin, c.note
		text := buildAiHandoff(item, true).Text
		if !strings.Contains(text, c.label) || !strings.Contains(text, c.tier) {
			t.Errorf("%s：缺少信源标注 %s / %s\n%s", c.name, c.label, c.tier, text)
		}
		if strings.Index(text, c.label) > strings.Index(text, "原文正文") || strings.Index(text, "# 标题") > strings.Index(text, c.label) {
			t.Errorf("%s：信源标注应在标题之后、正文之前\n%s", c.name, text)
		}
		hasNote := strings.Contains(text, "## 个人批注")
		if hasNote != (c.note != "") {
			t.Errorf("%s：个人批注段应当且仅当有批注时出现：%v", c.name, hasNote)
		}
		if c.note != "" && (strings.Index(text, "## 个人批注") > strings.Index(text, "原文正文") || !strings.Contains(text, c.note)) {
			t.Errorf("%s：个人批注应独立置顶在正文之前\n%s", c.name, text)
		}
	}
}

func TestAiHandoffWithoutSourceFieldsIsUnchanged(t *testing.T) {
	text := buildAiHandoff(aiHandoffItem{Title: "旧条目", Content: "正文", ItemType: "note", CreatedAtMs: 1700000000000}, true).Text
	for _, banned := range []string{"信源", "个人批注", "source_tier"} {
		if strings.Contains(text, banned) {
			t.Errorf("无来源与批注时不应出现 %q：\n%s", banned, text)
		}
	}
}

func TestAiHandoffNoteSurvivesPartialExport(t *testing.T) {
	item := aiHandoffItem{Title: "视频", Content: "简介", Transcript: strings.Repeat("口播内容。", 100), ItemType: "video",
		SourceOrigin: "capture", UserNote: "关键在第三分钟"}
	text := buildAiHandoff(item, false).Text
	if !strings.Contains(text, "## 个人批注") || !strings.Contains(text, "关键在第三分钟") {
		t.Errorf("不含全文时个人批注仍应保留：\n%s", text)
	}
}
