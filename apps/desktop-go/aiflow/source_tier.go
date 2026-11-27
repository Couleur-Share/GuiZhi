package aiflow

// 三级信源秩序（归知 2.0，docs/agents/server-v2-plan.md §4.3）：
//
//	T1 个人真知：source_origin 为 manual / agent，或带有个人批注（user_note）的条目；
//	T2 编译 Wiki：wiki_pages，由 AI 基于个人资料整理；
//	T3 外部原始剪藏：其余未批注的外部采集条目，未经人工核实。
//
// 这里只提供分类、标注文案与「温和加权」，不做硬过滤——T3 仍可被检索到，只是排序上让位于 T1。
// 零值（TierUnknown）表示调用方没有提供来源信息：不标注、不加权，旧调用方与 golden 行为完全不变。

import "sort"

// SourceTier 是条目所属的信源层级；零值表示未知。
type SourceTier string

const (
	TierUnknown SourceTier = ""
	// TierPersonal 是 T1：用户原创或 Agent 复盘（manual / agent）。
	TierPersonal SourceTier = "personal"
	// TierAnnotated 也属 T1：外部采集的资料，但用户写过个人批注。
	TierAnnotated SourceTier = "annotated"
	// TierWiki 是 T2：编译 Wiki 页面。
	TierWiki SourceTier = "wiki"
	// TierExternal 是 T3：外部平台剪藏，没有个人批注。
	TierExternal SourceTier = "external"
)

// ClassifySourceTier 按来源与批注判定条目层级。origin 为 manual / agent / capture / 空串。
// 来源与批注都为空视为未知（历史数据在迁移里回填过 origin，正常不会出现）。
func ClassifySourceTier(origin, userNote string) SourceTier {
	switch {
	case origin == "manual" || origin == "agent":
		return TierPersonal
	case jsTrim(userNote) != "":
		return TierAnnotated
	case origin == "capture":
		return TierExternal
	}
	return TierUnknown
}

// Level 返回 "T1" / "T2" / "T3"；未知返回空串。
func (t SourceTier) Level() string {
	switch t {
	case TierPersonal, TierAnnotated:
		return "T1"
	case TierWiki:
		return "T2"
	case TierExternal:
		return "T3"
	}
	return ""
}

// Label 返回给模型与 Agent 看的显式信源标注；未知返回空串。
func (t SourceTier) Label() string {
	switch t {
	case TierPersonal:
		return "[信源：用户/Agent 个人实测记录]"
	case TierAnnotated:
		return "[信源：含个人批注的外部资料]"
	case TierWiki:
		return "[信源：编译 Wiki，AI 基于个人资料整理]"
	case TierExternal:
		return "[信源：外部平台剪藏，未经人工核实]"
	}
	return ""
}

// IsPersonal 报告是否属于 T1。
func (t SourceTier) IsPersonal() bool { return t.Level() == "T1" }

// TierBoost 是检索排序的温和加权系数：T1 略微上浮，其余保持 1。
//
// 融合分按 1/(60+名次) 递减，1.25 的系数大约让 T1 条目越过其后 15 名左右的 T3 条目，
// 而不是无条件置顶——强相关的外部资料仍能排在弱相关的个人记录前面。
func TierBoost(t SourceTier) float64 {
	switch t {
	case TierPersonal:
		return 1.25
	case TierAnnotated:
		return 1.15
	}
	return 1
}

// RerankByTier 按名次与信源加权重排一组已排好序的命中（稳定排序）。
// 没有任何命中需要加权时原样返回，不改变切片。
func RerankByTier(hits []SearchHit) []SearchHit {
	boosted := false
	for _, h := range hits {
		if TierBoost(h.Tier) != 1 {
			boosted = true
			break
		}
	}
	if !boosted {
		return hits
	}
	scores := make([]float64, len(hits))
	order := make([]int, len(hits))
	for i, h := range hits {
		scores[i] = TierBoost(h.Tier) / float64(rrfK+i+1)
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	out := make([]SearchHit, len(hits))
	for i, idx := range order {
		out[i] = hits[idx]
	}
	return out
}
