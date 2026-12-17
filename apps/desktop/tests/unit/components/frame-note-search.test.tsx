import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { TranscriptResults } from "../../../src/renderer/components/library/TranscriptResults";
import { useKnowledgeStore } from "../../../src/renderer/stores/knowledge.store";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

const initial = useKnowledgeStore.getState();
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  useKnowledgeStore.setState(initial);
});

const line = { snippet: "内置麦克风", matchText: "麦克风", textOffset: 2 };
const hit = {
  id: "v", title: "录音设置", matchKind: "frameNote", updatedAt: 12, passageCount: 2,
  passages: [
    { noteId: 1, startMs: 0, secondStartMs: 4050, question: line, answer: line },
    { noteId: 2, startMs: 0, answer: line },
  ],
};

it("同一时间的笔记独立列出，按 ID 打开旧笔记并定位双帧中的后帧", async () => {
  vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
  const selectItem = vi.fn().mockResolvedValue(true);
  useKnowledgeStore.setState({ searchQuery: "麦克风", scope: "favorites", selectItem });
  const request = vi.fn(async (url: string, options: RequestInit) => {
    const body = JSON.parse(String(options.body));
    if (url === "/api/ask/frame/notes/read") return Response.json({
      noteId: 1, total: 3, offset: 2, updatedAt: 15, canSeek: true, question: "原问题", answer: "原回答包含麦克风",
      frames: [{ startMs: 0, image: "a" }, { startMs: 4050, image: "b" }],
    });
    return Response.json(body.notesOnly ? { total: 1, entries: [hit] } : { total: 0, entries: [] });
  });
  vi.stubGlobal("fetch", request);
  render(<TranscriptResults />);
  const group = within(await screen.findByRole("region", { name: "问答笔记" }));
  const search = request.mock.calls.map(([, options]) => JSON.parse(String(options.body))).find(body => body.notesOnly);
  expect(search).toMatchObject({ scope: "favorites", search: "麦克风" });
  fireEvent.click(group.getByRole("button", { name: /录音设置/ }));
  expect(group.getAllByText("回答")).toHaveLength(2);
  expect(group.getAllByText("麦克风", { selector: "mark" })).toHaveLength(3);
  fireEvent.click(group.getByRole("button", { name: /问题/ }));
  expect(await screen.findByText("原问题")).toBeVisible();
  expect(within(screen.getByRole("dialog")).getByText("麦克风", { selector: "mark" })).toBeVisible();
  expect(JSON.parse(String(request.mock.calls.at(-1)![1].body))).toEqual({ itemId: "v", noteId: 1 });
  expect(screen.getByText("3 / 3")).toBeVisible();
  expect(selectItem).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "后帧 · 返回视频 0:04.050" }));
  await waitFor(() => expect(selectItem).toHaveBeenCalledWith("v", {
    text: "", textOffset: 0, updatedAt: 15, startMs: 4051,
  }));
});

it("编辑后即使不再匹配搜索，仍能查看原回答、修改补充并明确清空", async () => {
  vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
  useKnowledgeStore.setState({ searchQuery: "麦克风", scope: "all" });
  let correction = line.snippet;
  const writes: unknown[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, options: RequestInit) => {
    const body = JSON.parse(String(options.body));
    if (url === "/api/ask/frame/notes/read") return Response.json({
      noteId: 1, total: 2, offset: 0, updatedAt: 15, canSeek: true, question: "原问题", answer: "原回答",
      frames: [{ startMs: 0, image: "a" }], correction,
    });
    if (url === "/api/ask/frame/notes/correction") {
      writes.push(body);
      correction = body.text;
      return Response.json({ text: correction });
    }
    return Response.json(body.notesOnly && correction === line.snippet
      ? { total: 1, entries: [{ ...hit, passageCount: 1, passages: [{ noteId: 1, startMs: 0, correction: line }] }] }
      : { total: 0, entries: [] });
  }));
  render(<TranscriptResults />);
  const group = within(await screen.findByRole("region", { name: "问答笔记" }));
  fireEvent.click(group.getByRole("button", { name: /我的补充/ }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(await dialog.findByText("麦克风", { selector: "mark" })).toBeVisible();
  fireEvent.click(dialog.getByText("编辑补充"));
  const input = dialog.getByRole("textbox", { name: "我的补充" });
  expect(input).toHaveValue(line.snippet);
  expect(dialog.getByText("较早一篇")).toBeDisabled();
  expect(dialog.queryByText("导出本篇")).toBeNull();
  fireEvent.change(input, { target: { value: "  外接声卡  " } });
  fireEvent.click(dialog.getByText("保存"));
  await waitFor(() => expect(screen.queryByRole("region", { name: "问答笔记" })).toBeNull());
  expect(writes).toEqual([{ itemId: "v", noteId: 1, updatedAt: 15, expectedText: line.snippet, text: "外接声卡" }]);
  expect(dialog.getByText("原回答")).toBeVisible();
  expect(dialog.getByText("外接声卡")).toBeVisible();
  fireEvent.click(dialog.getByText("编辑补充"));
  fireEvent.change(dialog.getByRole("textbox"), { target: { value: "" } });
  fireEvent.click(dialog.getByText("确认清空补充"));
  expect(await dialog.findByText("补充或纠错")).toBeVisible();
  expect(writes[1]).toMatchObject({ expectedText: "外接声卡", text: "" });
});

it("刚保存的笔记刷新当前查询，不重复加载转写和画面文字", async () => {
  vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
  useKnowledgeStore.setState({ searchQuery: "麦克风", scope: "all" });
  let saved = false;
  const request = vi.fn(async (_url: string, options: RequestInit) => Response.json(
    saved && JSON.parse(String(options.body)).notesOnly ? { total: 1, entries: [hit] } : { total: 0, entries: [] },
  ));
  vi.stubGlobal("fetch", request);
  render(<TranscriptResults />);
  await waitFor(() => expect(request).toHaveBeenCalledTimes(3));
  saved = true;
  fireEvent(window, new Event("video-note-indexed"));
  expect(await screen.findByRole("region", { name: "问答笔记" })).toBeVisible();
  expect(request).toHaveBeenCalledTimes(4);
});
