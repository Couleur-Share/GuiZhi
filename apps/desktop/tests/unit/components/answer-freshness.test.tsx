import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import type { ArticleMessage } from "@guizhi/shared/types/article-ask";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { AnswerChange, useArticleChanges, useKnowledgeChanges } from "../../../src/renderer/components/ask/AnswerFreshness";
import type { AskMessage } from "../../../src/renderer/stores/ask.store";
import type { QaSourceRef } from "../../../src/renderer/services/knowledge-ai/qa";

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });
const source = { kind: "item", ordinal: 1, refId: "a", title: "旧文", evidence: { text: "旧摘录", sourceVersion: "a1" } } as QaSourceRef;
const message: AskMessage = { id: "m", question: "音量？", answer: "65%", sources: [source], status: "done", steps: [] };

it("核对 Web 已完成的正文和零秒转写引用，同一转写多处引用只查一次", async () => {
  const request = vi.fn().mockResolvedValueOnce(Response.json(["changed", "current", "changed", "unknown"]));
  vi.stubGlobal("fetch", request);
  const timed = { ...source, evidence: { ...source.evidence, sourceVersion: "transcript:v1", position: { startMs: 0 } } } as QaSourceRef;
  const messages = [message, { ...message, id: "copy" }, { ...message, id: "new", sources: [
    { ...source, evidence: { ...source.evidence!, sourceVersion: "a2" } }, timed,
    { ...timed, evidence: { ...timed.evidence!, position: { ...timed.evidence!.position!, startMs: 4250 } } },
  ], evidenceSources: [source] }, { ...message, id: "wiki", sources: [{ ...source, kind: "wiki" as const, evidence: undefined }] }];
  const { result, rerender } = renderHook((rows: AskMessage[]) => useKnowledgeChanges(rows, "s"), { initialProps: messages });
  expect(request).not.toHaveBeenCalled();
  vi.stubGlobal("__GUIZHI_WEB__", true);
  rerender([{ ...message, status: "running" }]);
  expect(request).not.toHaveBeenCalled();
  rerender(messages);
  await waitFor(() => expect(result.current.changes.size).toBe(4));
  expect(result.current.changes.get("m")).toEqual({ reason: "changed", titles: ["旧文"] });
  expect(result.current.changes.get("wiki")?.reason).toBe("unknown");
  expect(result.current.changes.get("new")).toEqual({ reason: "changed", titles: ["旧文"] });
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual([
    { kind: "item", id: "a", sourceVersion: "a1" }, { kind: "item", id: "a", sourceVersion: "a2" },
    { kind: "item", id: "a", sourceVersion: "transcript:v1" }, { kind: "wiki", id: "a" },
  ]);
});

it("连续复核只跳到最新有效结果，删除或再次更新时恢复原提醒", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const review = (id: string, recheckOf: string): AskMessage => ({
    ...message, id, recheckOf, sources: [{ ...source, evidence: { ...source.evidence!, sourceVersion: id } }],
  });
  const second = review("b", "m"), third = review("c", "b");
  const rows = [message, second, third, { ...message, id: "same-question" }];
  const request = vi.fn().mockResolvedValueOnce(Response.json(["changed", "changed", "current"]))
    .mockResolvedValueOnce(Response.json(["changed", "changed", "changed"]))
    .mockResolvedValueOnce(Response.json(["changed", "changed", "current"]))
    .mockResolvedValueOnce(Response.json(["changed", "changed"]));
  vi.stubGlobal("fetch", request);
  const { result, rerender } = renderHook((list: AskMessage[]) => useKnowledgeChanges(list, "s"), { initialProps: rows });
  await waitFor(() => expect(result.current.newer.get("m")).toBe("c"));
  expect(result.current.newer.get("b")).toBe("c");
  expect([...result.current.changes.keys()]).toEqual(["same-question"]);
  act(() => { window.dispatchEvent(new Event("focus")); });
  await waitFor(() => expect(result.current.changes.has("c")).toBe(true));
  expect(result.current.changes.size).toBe(2);
  expect(result.current.newer.get("m")).toBe("c");
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.changes.has("c")).toBe(false));
  rerender([message, second]);
  expect(result.current.newer.get("m")).toBe("b");
  expect([...result.current.changes.keys()]).toEqual(["b"]);
  await waitFor(() => expect(request).toHaveBeenCalledTimes(4));
});

it("删除唯一新版后旧提醒恢复，核对失败也不会把旧记录当成已解决", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json(["changed", "current"]))
    .mockResolvedValueOnce(Response.json({ error: "核对失败" }, { status: 500 }))
    .mockResolvedValueOnce(Response.json(["changed", "current"]))
    .mockResolvedValueOnce(Response.json(["changed"])));
  const rows = [message, { ...message, id: "new", recheckOf: "m", sources: [
    { ...source, evidence: { ...source.evidence!, sourceVersion: "new" } },
  ] }];
  const { result, rerender } = renderHook((list: AskMessage[]) => useKnowledgeChanges(list, "s"), { initialProps: rows });
  await waitFor(() => expect(result.current.newer.get("m")).toBe("new"));
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.loadError).toContain("核对失败"));
  expect(result.current.changes.has("m")).toBe(true);
  expect(result.current.newer.size).toBe(0);
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.newer.get("m")).toBe("new"));
  rerender([message]);
  expect(result.current.newer.size).toBe(0);
  expect(result.current.changes.has("m")).toBe(true);
});

it("不因失败、截断、空回答、缺证据或版本未知而取消提醒", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json(["changed", "current", "unknown"])));
  const ok: AskMessage = { ...message, id: "r", recheckOf: "m", sources: [
    { ...source, evidence: { ...source.evidence!, sourceVersion: "b" } },
  ] };
  const rows = [message, { ...ok, status: "running" as const }, { ...ok, status: "error" as const },
    { ...ok, truncated: true }, { ...ok, answer: " " }, { ...ok, sources: [] },
    { ...ok, sources: [...ok.sources, { ...source, evidence: undefined }] }, { ...ok, sources: [...ok.sources, { ...source, cleared: true }] },
  ].map((turn, i) => i ? { ...turn, id: "r" + i } : turn);
  const { result } = renderHook(() => useKnowledgeChanges(rows, "s"));
  await waitFor(() => expect(result.current.changes.has("m")).toBe(true));
  expect(result.current.newer.size).toBe(0);
});

it("长会话分批发送，复核时旧提醒持续显示，切换会话后忽略迟到的结果", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  let resolve!: (response: Response) => void;
  const late = new Promise<Response>(done => { resolve = done; });
  const request = vi.fn().mockResolvedValueOnce(Response.json(Array(100).fill("current")))
    .mockResolvedValueOnce(Response.json(["changed"])).mockReturnValueOnce(late)
    .mockResolvedValueOnce(Response.json(["current"]));
  vi.stubGlobal("fetch", request);
  const rows = Array.from({ length: 101 }, (_, i) => ({
    ...message, id: String(i), sources: [{ ...source, refId: String(i) }],
  }));
  const { result, rerender } = renderHook(({ id, rows }) => useKnowledgeChanges(rows, id), { initialProps: { id: "s", rows } });
  await waitFor(() => expect(result.current.changes.has("100")).toBe(true));
  expect(request.mock.calls.map(call => JSON.parse(call[1].body).length)).toEqual([100, 1]);
  rerender({ id: "s", rows: [rows[100]] });
  expect(result.current.changes.has("100")).toBe(true);
  rerender({ id: "next", rows: [rows[100]] });
  expect(result.current.changes.size).toBe(0);
  await act(async () => { resolve(Response.json(["changed"])); await late; });
  expect(result.current.changes.size).toBe(0);
});

it("切换会话不沿用旧状态，刷新失败有重试且不会清除警告", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json(["changed"]))
    .mockResolvedValueOnce(Response.json([])).mockResolvedValueOnce(Response.json(["current"]))
    .mockResolvedValueOnce(Response.json(["unavailable"])));
  const { result, rerender } = renderHook((id: string) => useKnowledgeChanges([message], id), { initialProps: "s" });
  await waitFor(() => expect(result.current.changes.size).toBe(1));
  act(() => { window.dispatchEvent(new Event("focus")); });
  await waitFor(() => expect(result.current.loadError).toBeTruthy());
  expect(result.current.changes.size).toBe(1);
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.changes.size).toBe(0));
  rerender("other");
  await waitFor(() => expect(result.current.changes.get("m")).toEqual({ reason: "unavailable" }));
});

it("本文按视图去重，只发来源标识，选段和问题不影响核对", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const target = { itemId: "a", view: "body" as const };
  const context = { target, title: "声卡", fingerprint: "新", sources: [], clipped: false };
  const read = vi.fn().mockResolvedValue({ success: true, context });
  vi.stubGlobal("api", { articleAsk: { context: read } });
  const old: ArticleMessage = { ...message, sources: [], webEnabled: true, webStatus: "ready", warnings: [],
    context: { ...context, target: { ...target, selection: "旧选段" }, fingerprint: "旧" } };
  const { result } = renderHook(() => useArticleChanges([old, { ...old, id: "new", context }], "s", "a"));
  await waitFor(() => expect(result.current.changes.size).toBe(1));
  expect(result.current.changes.get("m")?.reason).toBe("changed");
  expect(read).toHaveBeenCalledTimes(1);
  expect(read).toHaveBeenCalledWith({ target, question: "" });
});

it("本文复核按当前视图的指纹验证，失效后恢复提醒", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const context = { target: { itemId: "a", view: "body" as const }, title: "声卡", fingerprint: "新", sources: [], clipped: false };
  const read = vi.fn().mockResolvedValueOnce({ success: true, context })
    .mockResolvedValueOnce({ success: true, context: { ...context, fingerprint: "再更新" } });
  vi.stubGlobal("api", { articleAsk: { context: read } });
  const old: ArticleMessage = { ...message, sources: [], webEnabled: false, webStatus: "off", warnings: [], context: { ...context, fingerprint: "旧" } };
  const rows = [old, { ...old, id: "r", recheckOf: "m", context, answer: "75%" }];
  const { result, rerender } = renderHook((rev: number) => useArticleChanges(rows, "s", "a", rev), { initialProps: 1 });
  await waitFor(() => expect(result.current.newer.get("m")).toBe("r"));
  expect(result.current.changes.size).toBe(0);
  rerender(2);
  await waitFor(() => expect(result.current.changes.has("r")).toBe(true));
  expect(result.current.newer.get("m")).toBe("r");
  expect(result.current.changes.size).toBe(1);
});

it("旧快照不可用时展示错误，同时仍能核对同一会话中的正文", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  vi.spyOn(console, "error").mockImplementation(() => {});
  const context = { target: { itemId: "a", view: "body" as const }, title: "声卡", fingerprint: "新", sources: [], clipped: false };
  const read = vi.fn().mockResolvedValueOnce({ success: false, error: "快照已删除" }).mockResolvedValue({ success: true, context });
  vi.stubGlobal("api", { articleAsk: { context: read } });
  const old: ArticleMessage = { ...message, sources: [], webEnabled: false, webStatus: "off", warnings: [], context: { ...context, fingerprint: "旧" } };
  const snapshot: ArticleMessage = { ...old, id: "snapshot", context: { ...context, target: { itemId: "a", view: "snapshot", versionId: "v" } } };
  const { result } = renderHook(() => useArticleChanges([snapshot, old], "s", "a"));
  await waitFor(() => expect(result.current.loadError).toContain("快照已删除"));
  expect(result.current.changes.get("m")?.reason).toBe("changed");
  expect(result.current.changes.get("snapshot")?.reason).toBe("unavailable");
});

it("只在用户点击后复核，生成中禁用，来源不可用时没有复核按钮", () => {
  const onRecheck = vi.fn();
  const { rerender } = render(<AnswerChange change={{ reason: "changed" }} running onRecheck={onRecheck} />);
  fireEvent.click(screen.getByText("重新检索并复核"));
  expect(onRecheck).not.toHaveBeenCalled();
  rerender(<AnswerChange change={{ reason: "changed" }} running={false} onRecheck={onRecheck} />);
  fireEvent.click(screen.getByText("重新检索并复核"));
  expect(onRecheck).toHaveBeenCalledTimes(1);
  rerender(<AnswerChange change={{ reason: "unavailable" }} running={false} onRecheck={onRecheck} />);
  expect(screen.queryByText("重新检索并复核")).toBeNull();
});
