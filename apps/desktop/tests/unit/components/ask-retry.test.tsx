import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { AskWorkspace } from "../../../src/renderer/components/ask/AskWorkspace";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { useAskStore as store, type AskMessage } from "../../../src/renderer/stores/ask.store";
import { deferred } from "../../helpers/heavy-user";

const { engine, configured } = vi.hoisted(() => ({ engine: vi.fn(), configured: vi.fn() }));
vi.mock("../../../src/renderer/services/knowledge-ai/qa", () => ({
  askKnowledgeBase: engine, createQaDeps: () => ({}), QaNoSourceError: class extends Error {},
}));
vi.mock("../../../src/renderer/services/knowledge-ai/ai-invoke", async importOriginal => ({
  ...(await importOriginal<typeof import("../../../src/renderer/services/knowledge-ai/ai-invoke")>()),
  isScenarioConfigured: configured,
}));
vi.mock("../../../src/renderer/components/ui/Toast", () => ({ useToast: () => ({ showToast: vi.fn() }) }));

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const turns: AskMessage[] = ["首轮", "中间轮", "末轮"].map(id => ({
  id, question: id + "问题", answer: id + "答案", status: "done", sources: [], steps: [],
}));
const answer = { text: "追加的答案", sources: [], model: "mock" };

function mockUnguardedWeb(check?: typeof fetch) {
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    if (url === "/api/ai/policy") return Response.json({ guarded: false });
    if (url === "/api/ask/history" && check) return check(url, init);
    throw new Error("未模拟的请求 " + url);
  });
}

beforeEach(() => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  mockUnguardedWeb();
  configured.mockReturnValue(true);
  engine.mockReset();
  store.setState({ activeSessionId: "A", messages: turns, hasLoaded: true, isRunning: false,
    articleSession: null, saveError: null, loadError: null, sessions: [], initialize: vi.fn() });
  let messagesJson = JSON.stringify(turns);
  window.api.askSession = {
    ...window.api.askSession,
    save: vi.fn(async input => {
      messagesJson = input.messagesJson;
      return { ...input, createdAt: 1, updatedAt: 2 };
    }),
    get: vi.fn(async id => ({ id, title: id, createdAt: 1, updatedAt: 2, messagesJson })),
  };
});

it.each(turns.flatMap((turn, index) => ["成功", "请求失败", "停止", "未配置", "保存失败"].map(result => ({
  id: turn.id, index, result,
}))))("重答 $id · $result 时每次保存和重开都保留原会话", async ({ id, index, result }) => {
  const prior = turns.map(turn => ({
    ...turn, sources: [{ kind: "item" as const, ordinal: 1, refId: turn.id, title: "原始引用" }],
  }));
  store.setState({ messages: prior });
  const save = vi.mocked(window.api.askSession.save);
  const pending = deferred<typeof answer>();
  if (result === "未配置") configured.mockReturnValue(false);
  const saveNormally = save.getMockImplementation()!;
  if (result === "保存失败") save.mockRejectedValue(new Error("保存失败"));
  if (result === "停止") engine.mockReturnValueOnce(pending.promise);
  else if (result === "请求失败") engine.mockRejectedValueOnce(new Error("请求失败"));
  else engine.mockResolvedValueOnce(answer);
  const check = vi.fn().mockResolvedValue(Response.json(Array(index).fill(false)));
  mockUnguardedWeb(check);

  const retry = store.getState().retry(id);
  if (result === "停止") {
    await vi.waitFor(() => expect(engine).toHaveBeenCalledOnce());
    store.getState().stop();
    pending.resolve(answer);
  }
  await retry;
  if (result === "保存失败") {
    await vi.waitFor(() => expect(store.getState().saveError).toBe("保存失败"));
    expect(engine).not.toHaveBeenCalled();
    save.mockImplementation(saveNormally);
    expect(await store.getState().persist()).toBe(true);
  } else if (result === "未配置") {
    expect(engine).not.toHaveBeenCalled();
    expect(save).not.toHaveBeenCalled();
    expect(store.getState().messages).toEqual(prior);
  } else {
    expect(engine).toHaveBeenCalledOnce();
    expect(engine.mock.calls[0][0]).toBe(turns[index].question);
    expect(engine.mock.calls[0][1]).toEqual(turns.slice(0, index).map(({ question, answer }) => ({ question, answer })));
    expect(check).toHaveBeenCalledTimes(index ? 1 : 0);
    expect(save).toHaveBeenCalled();
  }
  await store.getState().newSession();
  await store.getState().switchSession("A");
  for (const [input] of save.mock.calls) expect(JSON.parse(input.messagesJson).slice(0, 3)).toEqual(prior);
  const messages = store.getState().messages;
  expect(messages.slice(0, 3)).toEqual(prior);
  expect(messages).toHaveLength(result === "未配置" ? 3 : 4);
  if (result !== "未配置") expect(messages[3]).toMatchObject({
    question: turns[index].question, status: result === "成功" ? "done" : "error",
    answer: result === "成功" ? answer.text : "",
  });
});

it("只核对原问题前的三轮，排除过期轮次，保留后续复核关系", async () => {
  const prior: AskMessage[] = ["更早", "有效", "过期", "最近", "重答目标", "后续复核"].map(id => ({
    ...turns[0], id, question: id, answer: id + "答案",
    sources: [{ kind: "wiki", ordinal: 1, refId: id, title: "资料" }],
  }));
  prior[5].recheckOf = prior[2].id;
  store.setState({ messages: prior });
  const check = vi.fn().mockResolvedValue(Response.json([false, true, false]));
  mockUnguardedWeb(check);
  engine.mockResolvedValueOnce(answer);
  await store.getState().retry("重答目标");
  expect(JSON.parse(check.mock.calls[0][1].body).map(turn => turn.citations[0].id)).toEqual(["有效", "过期", "最近"]);
  expect(engine.mock.calls[0][1]).toEqual([
    { question: "有效", answer: "有效答案" }, { question: "最近", answer: "最近答案" },
  ]);
  await store.getState().newSession();
  await store.getState().switchSession("A");
  const messages = store.getState().messages;
  expect(messages.slice(0, 6)).toEqual(prior);
  expect(messages[6].warnings).toHaveLength(1);
  expect(messages[6].recheckOf).toBeUndefined();
});

it("按回答汇总笔记和正文提醒，跳到首条旧摘录，撤权时关闭复核确认", async () => {
  const note = { ordinal: 1, kind: "item", refId: "video", title: "音量", evidence: {
    text: "最新人工补充：75%…（已截断）\n问题：音量",
    position: { noteId: 7, startMs: 100, endMs: 500, updatedAt: 1, textOffset: 0, matchText: "" },
  } } as AskMessage["sources"][number];
  store.setState({ messages: [
    { ...turns[0], sources: [note] },
    { ...turns[1], sources: [note, { ordinal: 2, kind: "wiki", refId: "wiki", title: "教程" }] },
  ] });
  let local = false;
  vi.stubGlobal("fetch", async (url: string) => {
    if (url === "/api/ask/source-status") return Response.json(["changed"]);
    if (url === "/api/ask/note-status") return Response.json({ 7: { itemId: "video", version: "new", correction: "75% 左右", local } });
    throw new Error("未模拟的请求 " + url);
  });
  const { container } = render(<AskWorkspace />);
  const summary = await screen.findByText("2 条历史回答需核对 · 查看");
  const first = container.querySelector<HTMLElement>("[data-stale-answer]")!;
  first.scrollIntoView = vi.fn();
  fireEvent.click(summary);
  expect(first).toHaveFocus();
  expect(first).toHaveTextContent("旧摘录不完整");
  expect(first.scrollIntoView).toHaveBeenCalledOnce();
  fireEvent.click(screen.getAllByText("用这篇笔记复核")[0]);
  expect(screen.getByRole("alertdialog")).toBeInTheDocument();
  local = true;
  act(() => { window.dispatchEvent(new Event("focus")); });
  expect(await screen.findAllByText(/此笔记仅限本地/)).toHaveLength(2);
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(screen.queryByText("用这篇笔记复核")).toBeNull();
  local = false;
  act(() => { window.dispatchEvent(new Event("focus")); });
  expect(await screen.findAllByText("用这篇笔记复核")).toHaveLength(2);
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(engine).not.toHaveBeenCalled();
});

it("从上方点重新回答后跟随新答案，手动上翻后不再强制滚动", async () => {
  const pending = deferred<typeof answer>();
  engine.mockReturnValueOnce(pending.promise);
  const { container } = render(<AskWorkspace />);
  const list = container.querySelector<HTMLElement>("[data-answer-list]")!;
  Object.defineProperties(list, { scrollHeight: { value: 1200 }, clientHeight: { value: 300 } });
  fireEvent.scroll(list, { target: { scrollTop: 10 } });
  fireEvent.click(screen.getAllByRole("button", { name: "重新回答" })[0]);
  await waitFor(() => expect(engine).toHaveBeenCalledOnce());
  expect(list.scrollTop).toBe(1200);
  fireEvent.scroll(list, { target: { scrollTop: 40 } });
  await act(async () => { pending.resolve(answer); });
  expect(await screen.findByText(answer.text)).toBeInTheDocument();
  expect(screen.getByText("末轮答案")).toBeInTheDocument();
  expect(list.scrollTop).toBe(40);
});
