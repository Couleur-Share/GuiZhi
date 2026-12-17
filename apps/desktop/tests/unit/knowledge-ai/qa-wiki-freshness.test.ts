import { afterEach, expect, it, vi } from "vitest";
import { askKnowledgeBase, createQaDeps, type QaSourceRef } from "../../../src/renderer/services/knowledge-ai/qa";
import { qaHistory } from "../../../src/renderer/services/knowledge-ai/qa-history";

afterEach(() => vi.unstubAllGlobals());

it.each(["目录", "搜索", "正文", "出链"])("只在模型实际接触笔记页时限制历史 · %s", async mode => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const onNoteMatch = vi.fn();
  const entry = { id: "n", normalizedTitle: "录音", title: "笔记页标题", noteScoped: true };
  const body = mode === "出链" ? "普通内容 [[录音]]" : "普通内容";
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    const request = JSON.parse(init.body);
    expect(request.includeFrameNotes).toBe(true);
    if (request.action === "catalog") return Response.json({ data: [entry] });
    if (request.action === "search") return Response.json({ data: [
      { id: "w", title: "指南", summary: "步骤", kind: "topic" },
    ], noteScoped: mode === "搜索" });
    if (request.action === "read") return Response.json({
      data: { page: { id: "w", title: "指南", body, updatedAt: 12 }, sources: [] }, noteScoped: mode === "正文",
    });
    throw new Error("意外请求");
  }));
  const chat = vi.fn();
  for (const content of ['{"action":"search","query":"指南"}', '{"action":"read","target":1}',
    '{"action":"answer","text":"按步骤操作 [1]。"}']) chat.mockResolvedValueOnce({ content, model: "mock" });
  const deps = { ...createQaDeps({ includeFrameNotes: true, onNoteMatch }), chat, searchItems: async () => [] };
  const result = await askKnowledgeBase("步骤", [], deps);
  expect(result.sources[0].refId).toBe("w");
  expect(JSON.stringify(chat.mock.calls).includes("笔记页标题")).toBe(mode === "出链");
  expect(onNoteMatch).toHaveBeenCalledTimes(mode === "目录" ? 0 : 1);
});

it("旧会话核对未采用的 Wiki 证据，只传去重后的标识和版本", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const page = { kind: "wiki", refId: "w", title: "标题", evidence: { text: "旧笔记内容", sourceVersion: "12" } } as QaSourceRef;
  const request = vi.fn().mockResolvedValue(Response.json([true]));
  vi.stubGlobal("fetch", request);
  const turn = { status: "done", sources: [], evidenceSources: [page, page], question: "旧问题", answer: "旧结论" };
  expect(await qaHistory([turn], new AbortController().signal, vi.fn())).toEqual([]);
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual([{ citations: [{ kind: "wiki", id: "w", sourceVersion: "12" }] }]);
});

it("Web 问答的目录、搜索和阅读共用核对接口，重复提醒只显示一次", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const warning = "已跳过可能过时的 Wiki 页面";
  const request = vi.fn()
    .mockResolvedValueOnce(Response.json({ data: [{ id: "fresh" }] }))
    .mockResolvedValueOnce(Response.json({ data: [], warning }))
    .mockResolvedValueOnce(Response.json({ data: null, warning }));
  vi.stubGlobal("fetch", request);
  const onWarning = vi.fn();
  const deps = createQaDeps({ includeFrameNotes: true, onWarning });
  expect(await deps.getWikiCatalog?.()).toEqual([{ id: "fresh" }]);
  expect(await deps.searchWikiPages?.("试音", 4)).toEqual([]);
  expect(await deps.readWikiPage?.("old")).toBeNull();
  expect(onWarning).toHaveBeenCalledTimes(1);
  expect(onWarning).toHaveBeenCalledWith(warning);
  expect(request.mock.calls.map(([url, init]) => [url, JSON.parse(init.body)])).toEqual([
    ["/api/ask/wiki", { action: "catalog", includeFrameNotes: true }],
    ["/api/ask/wiki", { action: "search", query: "试音", includeFrameNotes: true }],
    ["/api/ask/wiki", { action: "read", id: "old", includeFrameNotes: true }],
  ]);
});

it("默认不启用笔记，核对失败时停止使用 Wiki", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const request = vi.fn().mockResolvedValue(Response.json({ error: "无法核对来源" }, { status: 500 }));
  vi.stubGlobal("fetch", request);
  await expect(createQaDeps().readWikiPage?.("old")).rejects.toThrow("无法核对来源");
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual({ action: "read", id: "old" });
});
