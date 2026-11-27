package aiflow

// 三级信源秩序（source_tier.go）：分类、显式标注、温和加权，以及它们在问答检索与读取里的落点。

import (
	"context"
	"strings"
	"testing"
)

func TestClassifySourceTier(t *testing.T) {
	cases := []struct {
		origin, note string
		want         SourceTier
		level        string
	}{
		{"manual", "", TierPersonal, "T1"},
		{"agent", "", TierPersonal, "T1"},
		{"manual", "批注", TierPersonal, "T1"},
		{"capture", "我的看法", TierAnnotated, "T1"},
		{"", "只有批注", TierAnnotated, "T1"},
		{"capture", "   ", TierExternal, "T3"},
		{"capture", "", TierExternal, "T3"},
		{"", "", TierUnknown, ""},
	}
	for _, c := range cases {
		if got := ClassifySourceTier(c.origin, c.note); got != c.want || got.Level() != c.level {
			t.Errorf("ClassifySourceTier(%q,%q)=%q/%s，期望 %q/%s", c.origin, c.note, got, got.Level(), c.want, c.level)
		}
	}
	if TierWiki.Level() != "T2" {
		t.Errorf("Wiki 应为 T2，实际 %s", TierWiki.Level())
	}
}

func TestSourceTierLabelsAreExplicit(t *testing.T) {
	want := map[SourceTier]string{
		TierPersonal:  "[信源：用户/Agent 个人实测记录]",
		TierAnnotated: "[信源：含个人批注的外部资料]",
		TierExternal:  "[信源：外部平台剪藏，未经人工核实]",
	}
	for tier, label := range want {
		if tier.Label() != label {
			t.Errorf("%s 的标注=%q，期望 %q", tier, tier.Label(), label)
		}
	}
	if !strings.Contains(TierWiki.Label(), "Wiki") || TierUnknown.Label() != "" {
		t.Errorf("Wiki 标注应含 Wiki、未知层级应无标注：%q / %q", TierWiki.Label(), TierUnknown.Label())
	}
}

func hitIDs(hits []SearchHit) string {
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	return strings.Join(ids, ",")
}

func TestMergeHybridResultsBoostsPersonalGently(t *testing.T) {
	ext := func(id string) SearchHit { return SearchHit{ID: id, Tier: TierExternal} }
	// 个人记录排在 FTS 第 3 名：加权后越过前两名外部剪藏，但没有无条件置顶之外的越级
	got := MergeHybridResults([]SearchHit{ext("a"), ext("b"), {ID: "p", Tier: TierPersonal}}, nil, 10)
	if hitIDs(got) != "p,a,b" {
		t.Errorf("T1 应略微上浮到最前，实际 %s", hitIDs(got))
	}
	// 差距远超加权范围时不越级：T1 在第 40 名，外部第 1 名仍在前
	fts := []SearchHit{ext("top")}
	for i := 0; i < 38; i++ {
		fts = append(fts, ext("x"+string(rune('a'+i%26))+string(rune('a'+i/26))))
	}
	fts = append(fts, SearchHit{ID: "late", Tier: TierPersonal})
	if got := MergeHybridResults(fts, nil, 50); got[0].ID != "top" {
		t.Errorf("加权是温和的，第 40 名的 T1 不该越过第 1 名：%s", got[0].ID)
	}
	// 来源未知的命中不受影响：顺序与加权前一致，Tier 保持为空
	plain := []SearchHit{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	if got := MergeHybridResults(plain, nil, 10); hitIDs(got) != "1,2,3" || got[0].Tier != TierUnknown {
		t.Errorf("无来源信息时不应改变排序：%s", hitIDs(got))
	}
}

func TestMergeHybridResultsKeepsTierFromFTSWhenSemanticOnlyKnowsIDs(t *testing.T) {
	fts := []SearchHit{{ID: "a", Tier: TierExternal}, {ID: "p", Tier: TierAnnotated}}
	sem := []SearchHit{{ID: "p", MatchText: "命中片段"}, {ID: "a"}}
	got := MergeHybridResults(fts, sem, 10)
	for _, h := range got {
		if h.ID == "p" && (h.Tier != TierAnnotated || h.MatchText != "命中片段") {
			t.Errorf("融合后应保留 FTS 的层级与语义的命中片段：%+v", h)
		}
	}
}

func TestRerankByTierIsStableAndNoopWithoutTiers(t *testing.T) {
	plain := []SearchHit{{ID: "1"}, {ID: "2", Tier: TierExternal}}
	if got := RerankByTier(plain); &got[0] != &plain[0] {
		t.Error("没有任何需要加权的命中时应原样返回")
	}
	got := RerankByTier([]SearchHit{{ID: "e1", Tier: TierExternal}, {ID: "p1", Tier: TierPersonal}, {ID: "p2", Tier: TierPersonal}})
	if hitIDs(got) != "p1,p2,e1" {
		t.Errorf("同层级保持原相对顺序，实际 %s", hitIDs(got))
	}
}

func TestQAAgentLabelsTiersAndPinsPersonalNote(t *testing.T) {
	var prompts []string
	replies := []string{`{"action":"search","query":"主题"}`, `{"action":"read","target":1}`, `{"action":"answer","text":"结论 [1]"}`}
	deps := QADeps{
		Chat: func(_ context.Context, messages []ChatMessage, _ ScenarioChatOptions) (ScenarioChatResult, error) {
			prompts = append(prompts, messages[len(messages)-1].Content)
			next := replies[0]
			replies = replies[1:]
			return ScenarioChatResult{Content: next, Model: "m"}, nil
		},
		SearchItems: func(context.Context, string, int) ([]SearchHit, error) {
			return []SearchHit{{ID: "a", Title: "我的复盘", Snippet: "摘录", Tier: TierPersonal}, {ID: "b", Title: "某剪藏", Snippet: "摘录", Tier: TierExternal}, {ID: "c", Title: "来源未知", Snippet: "摘录"}}, nil
		},
		ReadItem: func(_ context.Context, id string) (*QAItemContent, error) {
			return &QAItemContent{Title: "我的复盘", Content: "正文 " + id, SourceOrigin: "capture", UserNote: "我不同意原文的第二点"}, nil
		},
	}
	answer, err := (&QAEngine{Deps: deps}).Ask(context.Background(), "问题", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Sources) != 1 {
		t.Fatalf("应引用一份资料，实际 %+v", answer.Sources)
	}
	search := prompts[1] // 第二轮对话看到的是检索结果
	if !strings.Contains(search, "（条目）"+TierPersonal.Label()+"《我的复盘》") || !strings.Contains(search, "（条目）"+TierExternal.Label()+"《某剪藏》") {
		t.Errorf("检索结果应逐条标注信源层级：\n%s", search)
	}
	if !strings.Contains(search, "（条目）《来源未知》") {
		t.Errorf("来源未知的命中不应硬标层级：\n%s", search)
	}
	read := prompts[2] // 第三轮看到的是阅读结果
	noteAt, bodyAt := strings.Index(read, "个人批注（用户亲笔"), strings.Index(read, "内容：\n正文 a")
	if !strings.Contains(read, TierAnnotated.Label()) || noteAt < 0 || bodyAt < 0 || noteAt > bodyAt {
		t.Errorf("读取结果应带层级标注，且个人批注置顶在原文之前：\n%s", read)
	}
}

func TestQASingleShotLabelsTiersInContext(t *testing.T) {
	var userPrompt string
	deps := QADeps{
		Chat: func(_ context.Context, messages []ChatMessage, _ ScenarioChatOptions) (ScenarioChatResult, error) {
			if len(messages) > 0 && !strings.Contains(messages[0].Content, "action") {
				userPrompt = messages[len(messages)-1].Content
				return ScenarioChatResult{Content: "回答 [1]", Model: "m"}, nil
			}
			return ScenarioChatResult{Content: "不是 JSON", Model: "m"}, nil
		},
		SearchItems: func(context.Context, string, int) ([]SearchHit, error) {
			return []SearchHit{{ID: "a", Title: "笔记", Snippet: "摘录"}}, nil
		},
		ReadItem: func(context.Context, string) (*QAItemContent, error) {
			return &QAItemContent{Title: "笔记", Content: "正文", SourceOrigin: "agent", UserNote: "要点"}, nil
		},
	}
	if _, err := (&QAEngine{Deps: deps}).Ask(context.Background(), "问题", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(userPrompt, "《笔记》"+TierPersonal.Label()) || !strings.Contains(userPrompt, "个人批注（用户亲笔") {
		t.Errorf("兜底管线的资料上下文应带层级标注与置顶批注：\n%s", userPrompt)
	}
}
