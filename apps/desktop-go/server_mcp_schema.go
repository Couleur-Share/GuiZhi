package main

// Remote MCP 2.0 的七个正交工具清单与 JSON Schema（docs/agents/server-v2-plan.md §5.2）。
// 前五个只读；save_note / organize_items 标记 write，只对 allowWrite=true 的 Token 出现在 tools/list 并允许调用。

func schemaObj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func schemaStr(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func schemaBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func schemaStrs(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}
func schemaInt(desc string, min, max int) map[string]any {
	return map[string]any{"type": "integer", "minimum": min, "maximum": max, "description": desc}
}

func remoteMCPTools() []remoteTool {
	return []remoteTool{
		{name: "list_taxonomy", title: "列出合集与标签",
			desc:   "列出当前 Token 可见的合集（含条目数与未归合集计数）与标签（只统计可见条目数）。整理知识库前先调用它，了解现有分类，避免重复建合集和标签。",
			schema: schemaObj(map[string]any{}), run: toolListTaxonomy},
		{name: "search_knowledge", title: "检索归知知识库",
			desc: "在用户的个人知识库里检索条目，返回 id、标题、信源层级（T1 个人真知 / T3 外部剪藏）、合集、标签、个人批注与片段；T1 条目会被温和加权。" +
				"query 可为空，配合 uncategorizedOnly / staleOnly / tag 等过滤条件遍历待整理项。",
			schema: schemaObj(map[string]any{
				"mode":              map[string]any{"type": "string", "enum": []string{"text", "hybrid", "transcript"}, "description": "默认 text。transcript 仅在本地检索有权读取的转写稿，需要 query。命中有时间码时附带 startMs 和 endMs（毫秒），平台字幕可附原视频定位链接 playbackUrl。hybrid 在 Token 获准时可将查询词发送至 Google，total 仅为两路去重候选数。"},
				"transcriptItemId":  schemaStr("仅 transcript 模式，指定一条命中条目的 id 以读取它的片段"),
				"passageOffset":     map[string]any{"type": "integer", "minimum": 0, "description": "指定 transcriptItemId 后，可跳过已读片段。passages 每页最多 5 处，passageCount 为该条目的片段总数。"},
				"query":             schemaStr("检索关键词；可为空以按过滤条件遍历"),
				"limit":             schemaInt("最多返回几条，默认 10", 1, remoteSearchMaxLimit),
				"platform":          map[string]any{"type": "string", "enum": mcpPlatforms, "description": "只看某个来源平台"},
				"collection":        schemaStr("只看某个合集（名称或 id）"),
				"tag":               schemaStr("只看带某个标签的条目（名称或 id）"),
				"uncategorizedOnly": schemaBool("只看未归合集的条目"),
				"staleOnly":         schemaBool("只看「待消化剪藏」：外部采集、无批注、未归合集、未收藏、超过 30 天未更新"),
				"sourceTier":        map[string]any{"type": "string", "enum": []string{"personal", "external", "all"}, "description": "personal=T1 个人真知（原创/Agent 写入/带批注），external=T3 未批注外部剪藏"},
			}), run: toolSearchKnowledge},
		{name: "read_item", title: "读取条目完整交接稿",
			desc: "按 id 读取条目的完整 AI 交接稿（Markdown）：顶部有显式信源层级标注，个人批注独立置顶，之后是元信息、总结与正文/文字稿。",
			schema: schemaObj(map[string]any{
				"id":              schemaStr("条目 id，由 search_knowledge 返回"),
				"includeFullText": schemaBool("是否包含完整口播文字稿与论坛逐楼回复，默认 true；只想判断主题时设 false 可省 token"),
			}, "id"), run: toolReadItem},
		{name: "search_wiki", title: "检索编译 Wiki",
			desc: "检索由 AI 基于个人资料编译的 Wiki 页面（T2 信源）。只返回来源全部在授权范围内的页面。",
			schema: schemaObj(map[string]any{
				"query": schemaStr("检索关键词"),
				"limit": schemaInt("最多返回几页，默认 10", 1, remoteWikiMaxLimit),
			}, "query"), run: toolSearchWiki},
		{name: "read_wiki", title: "读取 Wiki 页面",
			desc: "按 id 或标题读取 Wiki 页面：编译正文、出链与可见来源条目列表。",
			schema: schemaObj(map[string]any{
				"id":    schemaStr("页面 id，由 search_wiki 返回"),
				"title": schemaStr("页面标题（不区分大小写与多余空白）；与 id 二选一"),
			}), run: toolReadWiki},
		{name: "save_note", title: "保存一条 Markdown 笔记", write: true,
			desc: "新建一条 Markdown 笔记，标记为 Agent 写入（T1 个人真知）。只新增，不修改已有条目。" +
				"collection 可填可见合集的名称或 id；不存在时设 createCollectionIfMissing=true 会新建，新合集对本 Token 自动可见。",
			schema: schemaObj(map[string]any{
				"title":                     schemaStr("标题"),
				"content":                   schemaStr("Markdown 正文"),
				"userNote":                  schemaStr("个人批注（可选，独立置顶、优先检索）"),
				"collection":                schemaStr("目标合集名称或 id；省略则放入未归合集（需 Token 允许）"),
				"createCollectionIfMissing": schemaBool("合集不存在时是否新建"),
				"tags":                      schemaStrs("标签名；不存在会自动创建"),
			}, "title", "content"), run: toolSaveNote},
		{name: "organize_items", title: "整理条目", write: true,
			desc: "对 ids 里的条目逐条整理并逐条返回回执：移动合集（targetCollection 为空串表示移到未归合集）、增删标签、归档/取消归档、追加个人批注。" +
				"绝不改写原文 content/transcript，不删除、不进回收站。mergeTags 把可见条目上的标签 from 迁移成 to。",
			schema: schemaObj(map[string]any{
				"ids":                       schemaStrs("要整理的条目 id（最多 100 条）"),
				"targetCollection":          schemaStr("目标合集名称或 id；空串表示移到未归合集"),
				"createCollectionIfMissing": schemaBool("目标合集不存在时是否新建（对本 Token 自动可见）"),
				"addTags":                   schemaStrs("要添加的标签名"),
				"removeTags":                schemaStrs("要移除的标签名"),
				"archive":                   schemaBool("true 归档，false 取消归档"),
				"userNote":                  schemaStr("追加个人批注；条目已有批注时并入而不覆盖"),
				"mergeTags": map[string]any{"type": "object", "description": "把可见条目上的标签 from 合并为 to",
					"properties": map[string]any{"from": schemaStr("旧标签名"), "to": schemaStr("新标签名")}, "required": []string{"from", "to"}, "additionalProperties": false},
			}), run: toolOrganizeItems},
	}
}
