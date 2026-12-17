import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { useWikiStore } from "../../../src/renderer/stores/wiki.store";
import { WikiNoteChanges, useWikiNoteChanges } from "../../../src/renderer/components/wiki/WikiNoteChanges";

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const entry = {
  itemId: "demo", title: "试音", startMs: 1250,
  before: "", after: "音量 75%", review: false, local: false,
};

it("纠错以纯文本显示，预览按视频去重并排除仅本地和待审建议", () => {
  const show = vi.fn();
  window.addEventListener("wiki-compile-preview", show, { once: true });
  render(<WikiNoteChanges entries={[
    entry, { ...entry, startMs: 4050, after: "<b>文本</b>" },
    { ...entry, itemId: "local", local: true }, { ...entry, itemId: "manual", review: true },
  ]} />);
  expect(screen.getByText("<b>文本</b>")).toBeTruthy();
  expect(screen.getAllByText("无人工补充")).toHaveLength(4);
  expect(show).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "预览更新" }));
  expect(show.mock.calls[0][0].detail).toEqual({ noteItemIds: ["demo"] });
});

it("已重编的手写页提示审阅，不重复调用模型", () => {
  render(<WikiNoteChanges entries={[{ ...entry, review: true }]} />);
  expect(screen.getByText(/请在页末核对/)).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});

it("笔记修改后刷新，读取失败保留提醒，重试成功才清除", async () => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  vi.spyOn(console, "error").mockImplementation(() => {});
  const request = vi.fn()
    .mockResolvedValueOnce(Response.json({ page: [entry] }))
    .mockResolvedValueOnce(Response.json({ error: "核对失败" }, { status: 500 }))
    .mockResolvedValueOnce(Response.json({}));
  vi.stubGlobal("fetch", request);
  useWikiStore.setState({ catalog: [{ id: "page" }] as ReturnType<typeof useWikiStore.getState>["catalog"] });
  const { result } = renderHook(useWikiNoteChanges);
  await waitFor(() => expect(result.current.changes.page).toEqual([entry]));
  act(() => { window.dispatchEvent(new Event("video-note-indexed")); });
  await waitFor(() => expect(result.current.loadError).toContain("核对失败"));
  expect(result.current.changes.page).toEqual([entry]);
  act(() => result.current.retry());
  await waitFor(() => expect(result.current.changes).toEqual({}));
  expect(result.current.loadError).toBe("");
});
