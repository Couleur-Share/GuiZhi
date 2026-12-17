import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { qaHistory } from "../../../src/renderer/services/knowledge-ai/qa-history";
import { askKnowledgeBase, createQaDeps, type QaDeps, type QaSourceRef } from "../../../src/renderer/services/knowledge-ai/qa";

const note = { kind: "item", refId: "video", title: "私密标题", ordinal: 1, evidence: {
  position: { noteId: 7, noteVersion: "old" }, text: "旧摘录",
} } as QaSourceRef;
const wiki = { kind: "wiki", refId: "wiki", ordinal: 2, evidence: { sourceVersion: "99" } } as QaSourceRef;
const turn = (question: string, sources: QaSourceRef[] = []) => ({
  status: "done", question, answer: question + "的答案", sources,
});
const signal = new AbortController().signal;
beforeEach(() => { vi.stubGlobal("__GUIZHI_WEB__", true); });
afterEach(() => vi.unstubAllGlobals());

it("未勾选笔记时排除混合引用、未采用证据和复核结果，不向前补位或回传旧摘录", async () => {
  const request = vi.fn(async (_url, init) => Response.json(JSON.parse(init.body).map(() => false)));
  vi.stubGlobal("fetch", request);
  const legacy = { ...note, evidence: { ...note.evidence!, position: { ...note.evidence!.position!, noteVersion: undefined } } };
  const warning = vi.fn();
  const history = await qaHistory([
    turn("更早"), turn("混合", [wiki, legacy]), { ...turn("未采用"), evidenceSources: [note] },
    { ...turn("复核"), reviewOf: "old" },
  ], signal, warning);
  expect(history).toEqual([]);
  expect(request).not.toHaveBeenCalled();
  expect(warning).toHaveBeenCalledOnce();
});

it("只核对最近三轮已完成的实际引用，不发送问答或标题，不向更早历史补位", async () => {
  const request = vi.fn().mockResolvedValue(Response.json([false, true, true]));
  vi.stubGlobal("fetch", request);
  const warning = vi.fn();
  const messages = [turn("窗口外"), turn("有效"), turn("过期", [note, wiki]),
    turn("已清除", [{ ...note, cleared: true }]), { ...turn("未完成"), status: "running" }];
  expect(await qaHistory(messages, signal, warning, { includeFrameNotes: true })).toEqual([{ question: "有效", answer: "有效的答案" }]);
  expect(warning).toHaveBeenCalledOnce();
  expect(request.mock.calls[0][0]).toBe("/api/ask/history?includeFrameNotes=true");
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual([
    { citations: [] },
    { citations: [{ kind: "item", id: "video", noteId: 7, noteVersion: "old" },
      { kind: "wiki", id: "wiki", sourceVersion: "99" }] },
    { citations: [{ cleared: true }] },
  ]);
  expect(messages[2].answer).toBe("过期的答案");
});

it("无相关引用时无需请求；旧笔记按留存摘录核对，每次追问重新读取", async () => {
  const request = vi.fn().mockResolvedValueOnce(Response.json([true])).mockResolvedValueOnce(Response.json([false]));
  vi.stubGlobal("fetch", request);
  const warning = vi.fn();
  const legacy = { ...note, evidence: { ...note.evidence!, position: { ...note.evidence!.position!, noteVersion: undefined } } };
  const old = turn("历史", [legacy]);
  await qaHistory([turn("普通")], signal, warning);
  expect(request).not.toHaveBeenCalled();
  const options = { includeFrameNotes: true, onNoteMatch: vi.fn() };
  expect(await qaHistory([old], signal, warning, options)).toEqual([]);
  expect(options.onNoteMatch).not.toHaveBeenCalled();
  expect(JSON.parse(request.mock.calls[0][1].body)[0].citations[0].snippet).toBe("旧摘录");
  expect(await qaHistory([old], signal, warning, options)).toHaveLength(1);
  expect(options.onNoteMatch).toHaveBeenCalledOnce();
  expect(warning).toHaveBeenCalledOnce();
});

it("正文和 Go 服务端使用同一指纹，旧时间片只传标识，不能把更新时间当作转写指纹", async () => {
  const item = { title: "录音 🎙️", content: "混音 <A> & \"B\"\n音量为 75%", transcript: "口播", userNote: "批注", updatedAt: 42 };
  vi.stubGlobal("api", { knowledge: { get: vi.fn().mockResolvedValue(item) } });
  const deps: QaDeps = {
    readItem: createQaDeps().readItem,
    searchItems: vi.fn().mockResolvedValue([{ id: "a", title: item.title, snippet: item.content }]),
    chat: vi.fn().mockResolvedValue({ content: "继续 [1]", model: "test" }),
  };
  const result = await askKnowledgeBase("混音", [], deps);
  const version = "body:687a60f8c20f3c9176f8cd3146d9fef17755a64003cde8ebeabae63c3e98f783";
  expect(result.sources[0].evidence?.sourceVersion).toBe(version);
  const request = vi.fn().mockResolvedValue(Response.json([true]));
  vi.stubGlobal("fetch", request);
  const timed = { ...note, evidence: { ...note.evidence!, sourceVersion: "42", position: { ...note.evidence!.position!, noteId: undefined, startMs: 0 } } };
  const sources = [...result.sources, timed];
  expect(await qaHistory([turn("旧文", sources)], signal, vi.fn())).toEqual([]);
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual([
    { citations: [{ kind: "item", id: "a", sourceVersion: version }, { kind: "item", id: "video" }] },
  ]);
  item.updatedAt = 43;
  expect((await deps.readItem("a"))?.bodyVersion).toBe(version);
  item.content += "改正";
  expect((await deps.readItem("a"))?.bodyVersion).not.toBe(version);
});

it("智能问答与回退检索都不会拿到已排除的问题或回答", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json([false, true])));
  const history = await qaHistory([turn("有效"), turn("旧结论", [note])], signal, vi.fn(), { includeFrameNotes: true });
  const deps: QaDeps = {
    chat: vi.fn().mockResolvedValue({ content: "进入备用检索", model: "test" }),
    searchItems: vi.fn().mockResolvedValue([{ id: "item", title: "新资料", snippet: "正文" }]),
    readItem: vi.fn().mockResolvedValue({ title: "新资料", content: "正文" }),
  };
  const result = await askKnowledgeBase("继续", history, deps);
  expect(result.usedFallback).toBe(true);
  expect(vi.mocked(deps.searchItems).mock.calls[0][0]).toBe("继续 有效");
  for (const [messages] of vi.mocked(deps.chat).mock.calls) {
    expect(JSON.stringify(messages)).not.toContain("旧结论");
    expect(JSON.stringify(messages)).toContain("有效的答案");
  }
});
