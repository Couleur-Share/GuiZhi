import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { originalAnswers } from "../../../src/renderer/components/ask/AnswerComparison";
import { AskNoteChanges, changedNoteSources, noteChangesByMessage, useAskNoteStatus } from "../../../src/renderer/components/ask/AskNoteChanges";
import { askKnowledgeBase, type QaDeps, type QaSourceRef } from "../../../src/renderer/services/knowledge-ai/qa";
import { useAskStore, type AskMessage } from "../../../src/renderer/stores/ask.store";
import historyCases from "../../../../desktop-go/testdata/ask-note-history.json";

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const position = { noteId: 7, noteVersion: "old", updatedAt: 1, startMs: 1250, endMs: 4050, matchText: "", textOffset: 0 };
const source = { kind: "item", ordinal: 1, refId: "video", title: "试音", evidence: { text: "问题：音量\n人工补充：65%\n原 AI 回答：70%", position } } as QaSourceRef;
const message: AskMessage = { id: "m", question: "音量？", answer: "65%", sources: [source], status: "done", steps: [] };
const latest = { itemId: "video", version: "new", correction: "75%", local: false };
const review = { itemId: "video", noteId: 7, version: "new" };

it("仅标记实际引用，已清除和未采用的证据都不参与", () => {
  expect(changedNoteSources(message, { 7: latest })).toHaveLength(1);
  expect(changedNoteSources(message, { 7: { ...latest, version: "old" } })).toEqual([]);
  expect(changedNoteSources({ ...message, sources: [{ ...source, cleared: true }], evidenceSources: [source] }, { 7: latest })).toEqual([]);
  expect(changedNoteSources({ ...message, sources: [], evidenceSources: [source] }, { 7: latest })).toEqual([]);
});

it.each(historyCases)("与追问核对一致 · $name", ({ text = "", version, itemId = "video", correction = "", local = false, status }) => {
  const old = { ...message, sources: [{ ...source, evidence: { ...source.evidence!, text, position: { ...position, noteVersion: version } } }] };
  const changes = changedNoteSources(old, itemId ? { 7: { ...latest, itemId, correction, local } } : {});
  expect(changes).toHaveLength(status === "current" ? 0 : 1);
  if (changes.length) expect(changes[0].reason).toBe(status);
});

it("批量去重，重读失败保留警告，切换会话不沿用旧笔记", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  vi.spyOn(console, "error").mockImplementation(() => {});
  const request = vi.fn().mockResolvedValueOnce(Response.json({ 7: latest }))
    .mockResolvedValueOnce(Response.json({ error: "核对失败" }, { status: 500 }));
  vi.stubGlobal("fetch", request);
  const other = { ...message, id: "other", sources: [{ ...source, refId: "other-video" }] };
  const { result, rerender } = renderHook(({ list, session }) => useAskNoteStatus(list, session), {
    initialProps: { list: [message, message, other], session: "s1" },
  });
  await waitFor(() => expect(result.current.status?.[7]).toEqual(latest));
  expect(JSON.parse(request.mock.calls[0][1].body).refs).toEqual([{ itemId: "video", noteId: 7 }, { itemId: "other-video", noteId: 7 }]);
  expect(changedNoteSources(other, result.current.status)[0].current).toBeUndefined();
  act(() => { window.dispatchEvent(new Event("video-note-indexed")); });
  await waitFor(() => expect(result.current.loadError).toContain("核对失败"));
  expect(result.current.status?.[7]).toEqual(latest);
  rerender({ list: [], session: "s2" });
  expect(result.current.status).toBeUndefined();
});

it("只消除已复核的那篇笔记的提醒，其他笔记和再次修改仍需核对", () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const other = { ...source, ordinal: 2, evidence: { ...source.evidence!, position: { ...position, noteId: 8 } } };
  const old = { ...message, sources: [source, other] };
  const fresh = { ...message, id: "new", reviewOf: "m", sources: [
    { ...source, evidence: { ...source.evidence!, position: { ...position, noteVersion: "new" } } },
  ] };
  const rows = [old, fresh], originals = originalAnswers(rows);
  const changes = noteChangesByMessage(rows, originals, { 7: latest, 8: latest }).get("m")!;
  expect(changes.map(c => c.newer)).toEqual(["new", undefined]);
  render(<AskNoteChanges message={old} changes={changes} />);
  expect(screen.getByText(/已有新版回答/)).toBeTruthy();
  expect(screen.getAllByText("用这篇笔记复核")).toHaveLength(1);
  const again = noteChangesByMessage(rows, originals, { 7: { ...latest, version: "next" } });
  expect(again.get("m")![0]).toMatchObject({ newer: "new", stale: true });
  expect(again.get("new")![0].newer).toBeUndefined();
  expect(noteChangesByMessage(rows, originals, { 7: { ...latest, local: true } }).get("m")![0].newer).toBeUndefined();
});

it("复核显式确认后才追加，取消、仅本地、附件失效都不调用", () => {
  const ask = vi.spyOn(useAskStore.getState(), "ask").mockResolvedValue();
  const view = render(<AskNoteChanges message={message} changes={changedNoteSources(message, { 7: latest })} />);
  fireEvent.click(screen.getByText("用这篇笔记复核"));
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(ask).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("用这篇笔记复核"));
  fireEvent.click(screen.getByRole("button", { name: "确认并追加回答" }));
  expect(ask).toHaveBeenCalledWith(message.question, false, true, { ...review, messageId: "m" });
  for (const status of [{ 7: { ...latest, local: true } }, {}]) {
    view.rerender(<AskNoteChanges message={message} changes={changedNoteSources(message, status)} />);
    expect(screen.queryByText("用这篇笔记复核")).toBeNull();
  }
});

it("复核只用当前笔记，不使用旧会话或其他资料，再次纠错时停止", async () => {
  const request = vi.fn().mockResolvedValueOnce(Response.json({ title: "试音", content: "", updatedAt: 1,
    clips: [{ snippet: "人工补充：75%", position: { ...position, noteVersion: "new" } }] }))
    .mockResolvedValueOnce(Response.json({ error: "再次变化" }, { status: 409 }));
  vi.stubGlobal("fetch", request);
  const deps: QaDeps = { chat: vi.fn().mockResolvedValue({ content: "75% [1]", model: "test" }), searchItems: vi.fn(), readItem: vi.fn() };
  const run = () => askKnowledgeBase("音量？", [{ question: "old", answer: "65%" }], deps, undefined, undefined, undefined, review);
  const answer = await run();
  expect(answer.sources[0].evidence?.position?.noteVersion).toBe("new");
  expect(JSON.stringify(vi.mocked(deps.chat).mock.calls)).not.toContain("65%");
  expect(deps.searchItems).not.toHaveBeenCalled();
  expect(deps.readItem).not.toHaveBeenCalled();
  await expect(run()).rejects.toThrow("再次变化");
  expect(deps.chat).toHaveBeenCalledTimes(1);
});
