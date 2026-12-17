import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useAskStore as store } from "../../../src/renderer/stores/ask.store";
import { qaHistory } from "../../../src/renderer/services/knowledge-ai/qa-history";
import { askKnowledgeBase, createQaDeps, type QaSourceRef } from "../../../src/renderer/services/knowledge-ai/qa";

const { chat, search } = vi.hoisted(() => ({ chat: vi.fn(), search: vi.fn() }));
vi.mock("../../../src/renderer/services/knowledge-ai/ai-invoke", async importOriginal => ({
  ...(await importOriginal<typeof import("../../../src/renderer/services/knowledge-ai/ai-invoke")>()),
  isScenarioConfigured: () => true, runScenarioChat: chat,
}));
vi.mock("../../../src/renderer/services/knowledge-ai/hybrid-search", async () => ({
  ...await import("@guizhi/shared/utils/hybrid-results"), hybridSearchItems: search,
}));

const position = { screen: true, startMs: 0, endMs: 0, updatedAt: 1, matchText: "", textOffset: 0 };
const screen = { kind: "item", ordinal: 1, refId: "video", title: "画面", evidence: { position, text: "旧画面" } } as QaSourceRef;
const plain = { status: "done", question: "普通问题", answer: "普通回答", sources: [] };
beforeEach(() => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  chat.mockReset();
  search.mockReset().mockResolvedValue([{ id: "doc", title: "指南", snippet: "正文" }]);
});
afterEach(() => vi.unstubAllGlobals());

it("旧会话只要引用或读取过画面就跳过整轮，不补位，也不把该轮交给引用核对接口", async () => {
  const request = vi.fn().mockResolvedValue(Response.json([false, false, false]));
  vi.stubGlobal("fetch", request);
  const warning = vi.fn();
  const body: QaSourceRef = { kind: "item", refId: "doc", title: "正文", ordinal: 2 };
  const history = await qaHistory([
    { ...plain, question: "窗口外" }, plain,
    { ...plain, question: "混合引用", sources: [body, screen] },
    { ...plain, question: "未引用的画面", sources: [body], evidenceSources: [screen] },
  ], new AbortController().signal, warning);
  expect(history).toEqual([{ question: plain.question, answer: plain.answer }]);
  expect(warning).toHaveBeenCalledOnce();
  expect(request).not.toHaveBeenCalled();
});

it("仅检索到转写片段时也保留全文指纹，校正后旧问答不会进入检索或提示", async () => {
  const item = { title: "课程", content: "", transcript: "讲解 🎙️\n校准", updatedAt: 1 };
  vi.stubGlobal("api", { knowledge: { get: async () => item } });
  search.mockResolvedValue([]);
  const version = "transcript:7f7af4cddd13a4f61c42a7c6b2282f20d09bdc1627a6228d29ae44ddd0502065";
  const request = vi.fn(async (url, init) => {
    if (url === "/api/ask/wiki") return Response.json({ data: [] });
    if (url === "/api/ask/history") {
      expect(JSON.parse(init.body)).toEqual([{ citations: [{ kind: "item", id: "video", sourceVersion: version }] }]);
      return Response.json([true]);
    }
    if (url === "/api/ask/transcripts") return Response.json([{
      id: "video", title: item.title, snippet: item.transcript.split("\n")[1], position: { ...position, screen: false },
    }]);
    throw new Error("意外请求 " + url);
  });
  vi.stubGlobal("fetch", request);
  chat.mockResolvedValue({ content: "旧回答 [1]", model: "mock" });
  const first = await askKnowledgeBase("旧问题", [], createQaDeps());
  expect(first.sources[0].evidence).toMatchObject({ sourceVersion: version, position: { startMs: 0 }, text: "校准" });
  const old = { status: "done", question: "旧问题", answer: first.text, sources: first.sources };
  item.transcript = "讲解 🎙️\n新版校准";
  const warning = vi.fn();
  const history = await qaHistory([old], new AbortController().signal, warning);
  expect(warning).toHaveBeenCalledOnce();
  chat.mockReset().mockResolvedValue({ content: "新回答 [1]", model: "mock" });
  search.mockClear();
  const next = await askKnowledgeBase("继续", history, createQaDeps());
  expect(JSON.stringify([chat.mock.calls, search.mock.calls])).not.toMatch(/旧问题|旧回答/);
  expect(JSON.stringify(chat.mock.calls)).toContain("新版校准");
  expect(next.sources[0].evidence?.sourceVersion).not.toBe(version);
  expect(old.sources[0].evidence?.text).toBe("校准");
});

it("勾选后只命中讲解仍可追问，阅读时新增画面片段才限制本轮", async () => {
  const voice = { id: "video", title: "教程", snippet: "转写", position: { ...position, screen: false } };
  vi.stubGlobal("api", { knowledge: { get: async () => ({ title: "教程", content: "", transcript: "转写", updatedAt: 1 }) } });
  vi.stubGlobal("fetch", vi.fn()
    .mockResolvedValueOnce(Response.json([voice]))
    .mockResolvedValueOnce(Response.json([voice]))
    .mockResolvedValueOnce(Response.json([{ ...voice, more: [{ snippet: "画面", position }] }])));
  const onScreenMatch = vi.fn();
  const onNoteMatch = vi.fn();
  const deps = createQaDeps({ includeScreen: true, includeFrameNotes: true, onScreenMatch, onNoteMatch });
  await deps.searchItems("转写", 5);
  expect((await deps.readItem("video"))?.clips).toHaveLength(1);
  expect(onScreenMatch).not.toHaveBeenCalled();
  expect((await deps.readItem("video"))?.clips).toHaveLength(2);
  expect(onScreenMatch).toHaveBeenCalledOnce();
  expect(onNoteMatch).not.toHaveBeenCalled();
});

it("阅读才命中的附加笔记也限制本轮", async () => {
  const voice = { id: "video", title: "教程", snippet: "转写", position: { ...position, screen: false } };
  vi.stubGlobal("api", { knowledge: { get: async () => ({ title: "教程", content: "", transcript: "转写", updatedAt: 1 }) } });
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json([voice])).mockResolvedValueOnce(
    Response.json([{ ...voice, more: [{ snippet: "补充", position: { ...voice.position, noteId: 7 } }] }])));
  const onNoteMatch = vi.fn();
  const deps = createQaDeps({ includeFrameNotes: true, onNoteMatch });
  await deps.searchItems("转写", 5);
  expect(onNoteMatch).not.toHaveBeenCalled();
  expect((await deps.readItem("video"))?.clips).toHaveLength(2);
  expect(onNoteMatch).toHaveBeenCalledOnce();
});

it("本轮授权复用有效笔记后，下一轮即使只开画面也不会沿用间接结论", async () => {
  const note = { ...screen, evidence: { ...screen.evidence!, position: { ...position, screen: false, noteId: 7, noteVersion: "v1" } } };
  store.setState({ activeSessionId: "notes", messages: [
    { ...plain, id: "first", status: "done", question: "原始问题", answer: "原始结论", sources: [note], steps: [] },
  ], sessions: [], articleSession: null, isRunning: false });
  vi.stubGlobal("api", {
    knowledge: { get: async () => ({ title: "指南", content: "正文", updatedAt: 1 }) },
    askSession: { save: async input => input },
  });
  const request = vi.fn(async (url, init) => {
    if (url === "/api/ai/policy") return Response.json({ guarded: false });
    if (url === "/api/ask/wiki") return Response.json({ data: [] });
    if (url === "/api/ask/transcripts") return Response.json([]);
    if (url === "/api/ask/history?includeFrameNotes=true") {
      expect(JSON.parse(init.body)).toEqual([{ citations: [{ kind: "item", id: "video", noteId: 7, noteVersion: "v1" }] }]);
      return Response.json([false]);
    }
    throw new Error("意外请求 " + url);
  });
  vi.stubGlobal("fetch", request);
  chat.mockResolvedValue({ content: "间接结论 [1]。", model: "mock" });
  await store.getState().ask("间接问题", false, true);
  expect(JSON.stringify(chat.mock.calls)).toContain("原始结论");
  expect(store.getState().messages.at(-1)).toMatchObject({ status: "done", noteScoped: true, sources: [{ refId: "doc" }] });
  chat.mockReset().mockResolvedValue({ content: "独立回答 [1]。", model: "mock" });
  search.mockClear(); request.mockClear();
  await store.getState().ask("继续", true, false);
  expect(store.getState().messages.at(-1)).toMatchObject({ status: "done", usedFallback: true });
  expect(JSON.stringify([chat.mock.calls, search.mock.calls, request.mock.calls])).not.toMatch(/原始问题|原始结论|间接问题|间接结论|ask\/history/);
  expect(store.getState().messages.at(-1)?.noteScoped).toBeUndefined();
});

it.each(["画面", "笔记"])("搜索中看过%s但只引用正文，重开后追问、重答和重新授权都不复用旧摘要结论", async kind => {
  const notes = kind === "笔记";
  let saved = "";
  vi.stubGlobal("api", {
    knowledge: { get: async () => ({ title: "指南", content: "正文", updatedAt: 1 }) },
    askSession: {
      save: async input => { saved = input.messagesJson; return input; },
      get: async id => ({ id, messagesJson: saved }),
    },
  });
  store.setState({ activeSessionId: kind, messages: [], sessions: [], articleSession: null, isRunning: false });
  let snippet = "首轮摘要标记";
  const request = vi.fn(async (url, init) => {
    const input = JSON.parse(init.body);
    if (url === "/api/ai/policy") return Response.json({ guarded: false });
    if (url === "/api/ask/wiki") return Response.json({ data: [] });
    if (url === "/api/ask/history") return Response.json(input.map(() => false));
    if (url === "/api/ask/transcripts") return Response.json((notes ? input.includeFrameNotes : input.includeScreen)
      ? [{ id: "video", title: "教程", snippet, position: notes ? { ...position, screen: false, noteId: 7, noteVersion: "v1" } : position }] : []);
    throw new Error("意外请求 " + url);
  });
  vi.stubGlobal("fetch", request);
  for (const content of ['{"action":"search","query":"校准"}', '{"action":"read","target":2}',
    '{"action":"answer","text":"旧摘要结论 [2]。"}']) chat.mockResolvedValueOnce({ content, model: "mock" });
  await store.getState().ask("首次问题", !notes, notes);
  expect(JSON.stringify(chat.mock.calls)).toContain(snippet);
  expect(store.getState().messages[0]).toMatchObject({ status: "done", sources: [{ refId: "doc" }] });
  await store.getState().newSession();
  await store.getState().switchSession(kind);
  expect(store.getState().messages[0].answer).toContain("旧摘要结论");
  snippet = "校正后摘要标记";
  chat.mockResolvedValue({ content: "新回答 [1]。", model: "mock" });
  for (const mode of ["关闭", "重答", "再次勾选"]) {
    chat.mockClear(); search.mockClear(); request.mockClear();
    if (mode === "重答") await store.getState().retry(store.getState().messages[1].id);
    else await store.getState().ask("继续", !notes && mode === "再次勾选", notes && mode === "再次勾选");
    const last = store.getState().messages.at(-1)!;
    expect(last).toMatchObject({ status: "done", usedFallback: true });
    expect(JSON.stringify([chat.mock.calls, search.mock.calls, request.mock.calls])).not.toMatch(/旧摘要结论|首次问题|首轮摘要标记/);
    expect(last.warnings).toHaveLength(1);
    expect(JSON.stringify(chat.mock.calls).includes(snippet)).toBe(mode === "再次勾选");
  }
  expect(store.getState().messages[0].answer).toContain("旧摘要结论");
});
