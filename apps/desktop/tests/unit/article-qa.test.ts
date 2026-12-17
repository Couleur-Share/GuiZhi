import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ArticleContext, ArticleMessage } from "@guizhi/shared/types/article-ask";
const chat = vi.hoisted(() => vi.fn());
vi.mock("../../src/renderer/services/knowledge-ai/ai-invoke", () => ({ runScenarioChat: chat }));
import { askArticle } from "../../src/renderer/services/knowledge-ai/article-qa";
const context: ArticleContext = { target: { itemId: "a", view: "body" }, title: "文章", fingerprint: "hash", clipped: false, sources: [{ ordinal: 1, kind: "article", title: "原文", text: "证据" }] };
afterEach(() => vi.unstubAllGlobals());
beforeEach(() => {
  chat.mockReset();
  Object.defineProperty(window, "api", { configurable: true, value: { articleAsk: { context: vi.fn().mockResolvedValue({ success: true, context }), search: vi.fn(), cancelSearch: vi.fn().mockResolvedValue({ success: true }) }, knowledge: { get: vi.fn().mockResolvedValue({ id: "a", deletedAt: null }) } } });
});
const turn = (question: string, snapshot: ArticleContext): ArticleMessage => ({
  id: question, question, answer: question + "的结论", status: "done", sources: snapshot.sources,
  context: snapshot, warnings: [], webEnabled: false, webStatus: "off",
});

it("Web 先取最近三轮完成记录再核对，联网规划和回答只收到有效历史", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  chat.mockResolvedValueOnce({ content: '["查询"]', model: "test" }).mockResolvedValueOnce({ content: "结论 [1]", model: "test" });
  vi.mocked(window.api.articleAsk.search).mockResolvedValue({ success: true, sources: [] });
  const patches: Partial<ArticleMessage>[] = [];
  const history = [
    turn("窗口外", context), turn("有效选段", { ...context, target: { ...context.target, selection: "选段" } }),
    turn("旧视图", { ...context, target: { ...context.target, view: "summary" } }),
    turn("旧正文", { ...context, fingerprint: "old" }), { ...turn("失败记录", context), status: "error" as const },
  ];
  await askArticle({ target: context.target, question: "继续", history, webEnabled: true, requestId: "r",
    signal: new AbortController().signal, patch: p => patches.push(p) });
  expect(JSON.parse(chat.mock.calls[0][1][1].content).previousQuestion).toBe("有效选段");
  expect(JSON.parse(chat.mock.calls[1][1][1].content).history).toEqual([{ question: "有效选段", answer: "有效选段的结论" }]);
  expect(patches.find(p => p.warnings)?.warnings?.filter(w => w.includes("排除"))).toHaveLength(1);
  expect(history[3].answer).toBe("旧正文的结论");
});

it("Web 重答刷新正文，排除已清除和无版本记录，不发送旧快照", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  chat.mockResolvedValue({ content: "依据当前来源", model: "test" });
  const old = { ...context, fingerprint: "old", sources: [{ ...context.sources[0], text: "旧快照" }] };
  const history = [
    turn("已清除", { ...context, sources: [{ ...context.sources[0], cleared: true }] }),
    { ...turn("无版本", context), context: undefined },
    turn("原文已变", { ...context, sources: [{ ...context.sources[0], fingerprint: "补充旧版本" }] }),
  ];
  const input = { target: context.target, context: old, question: "解释", history, webEnabled: false,
    requestId: "r", signal: new AbortController().signal, patch: vi.fn() };
  await askArticle(input);
  const payload = JSON.parse(chat.mock.calls[0][1][1].content);
  expect(payload.history).toEqual([]);
  expect(payload.sources[0].text).toBe("证据");
  expect(old.sources[0].text).toBe("旧快照");
  vi.mocked(window.api.articleAsk.context).mockResolvedValue({ success: false, error: "选段已失效" });
  await expect(askArticle(input)).rejects.toThrow("选段已失效");
  expect(chat).toHaveBeenCalledOnce();
});

it("画面文字按次启用，重试不会重发缓存中的画面", async () => {
  const target = { itemId: "a", view: "transcript" as const };
  const input = { target, question: "校准", history: [], webEnabled: false, requestId: "r", signal: new AbortController().signal, patch: vi.fn() };
  chat.mockResolvedValue({ content: "说明 [1]", model: "test" });
  await askArticle({ ...input, includeScreen: true });
  expect(window.api.articleAsk.context).toHaveBeenCalledWith({ target, question: "校准", includeScreen: true });
  const cached = { ...context, sources: [{ ...context.sources[0], text: "旧画面", position: { screen: true } }] };
  await askArticle({ ...input, context: cached });
  expect(window.api.articleAsk.context).toHaveBeenLastCalledWith({ target, question: "校准" });
  expect(JSON.stringify(chat.mock.calls.at(-1))).not.toContain("旧画面");
});

it("不联网只调用一次问答，流式增量正确累积", async () => {
  const patches: Partial<ArticleMessage>[] = [];
  chat.mockImplementation(async (_scenario, _messages, options) => { options.onDelta("第一段"); options.onDelta("第二段"); return { content: "第一段第二段", model: "test" }; });
  await askArticle({ target: context.target, question: "解释", history: [], webEnabled: false, requestId: "r", signal: new AbortController().signal, patch: p => patches.push(p) });
  expect(chat).toHaveBeenCalledTimes(1);
  expect(window.api.articleAsk.search).not.toHaveBeenCalled();
  expect(patches.some(p => p.answer === "第一段第二段")).toBe(true);
  expect(patches.at(-1)?.status).toBe("done");
});
it("搜索失败仍生成解释并明确保留未查证状态", async () => {
  chat.mockResolvedValueOnce({ content: '["概念"]', model: "test" }).mockResolvedValueOnce({ content: "结合本文解释[1]", model: "test", finishReason: "length" });
  vi.mocked(window.api.articleAsk.search).mockResolvedValue({ success: false, error: "HTTP 402" });
  const patches: Partial<ArticleMessage>[] = [];
  await askArticle({ target: context.target, question: "解释", history: [], webEnabled: true, requestId: "r", signal: new AbortController().signal, patch: p => patches.push(p) });
  expect(patches.some(p => p.webStatus === "failed")).toBe(true);
  expect(patches.some(p => p.warnings?.join().includes("402"))).toBe(true);
  expect(patches.at(-1)?.truncated).toBe(true);
});
it("重试使用保存的上下文，删除文章后不能继续", async () => {
  chat.mockResolvedValue({ content: "旧依据", model: "test" });
  const input = { target: context.target, context, question: "解释", history: [], webEnabled: false, requestId: "r", signal: new AbortController().signal, patch: vi.fn() };
  await askArticle(input); expect(window.api.articleAsk.context).not.toHaveBeenCalled();
  vi.mocked(window.api.knowledge.get).mockResolvedValue(null);
  await expect(askArticle(input)).rejects.toThrow("已删除");
});
