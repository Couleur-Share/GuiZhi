import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { FrameNotes } from "../../../src/renderer/components/library/FrameNotes";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { reportOperationError } from "../../../src/renderer/stores/operation-error.store";
import { downloadVideoNotes } from "../../../src/renderer/components/library/video-notes-export";

vi.mock("../../../src/renderer/stores/operation-error.store", () => ({ reportOperationError: vi.fn() }));
vi.mock("../../../src/renderer/components/library/video-notes-export", async (original) => ({
  ...await original<typeof import("../../../src/renderer/components/library/video-notes-export")>(),
  downloadVideoNotes: vi.fn(),
}));

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
});

const note = {
  total: 3, offset: 1, noteId: 12, updatedAt: 7, canSeek: false, question: "问题", answer: "回答", model: "模拟",
  frames: [{ image: "/9j/2Q==", startMs: 1250 }],
};

async function setup() {
  const request = vi.fn().mockResolvedValueOnce(Response.json(note));
  vi.stubGlobal("fetch", request);
  const view = render(<FrameNotes itemId="v" videoTitle="录音演示" match={{ noteId: 12 }} onSeek={vi.fn()} onClose={vi.fn()} />);
  const one = await screen.findByRole("button", { name: "导出本篇" });
  const all = screen.getByRole("button", { name: "导出本视频全部 3 篇" });
  return { view, request, one, all };
}

it("附件已更换仍可导出当前保存的原图，导出全部时只加载同一视频的其余笔记", async () => {
  const { request, one, all } = await setup();
  fireEvent.click(one);
  expect(request).toHaveBeenCalledOnce();
  expect(downloadVideoNotes).toHaveBeenCalledOnce();
  request.mockResolvedValueOnce(Response.json({ ...note, offset: 0, noteId: 13 }))
    .mockResolvedValueOnce(Response.json({ ...note, offset: 2, noteId: 11 }));
  fireEvent.click(all);
  await waitFor(() => expect(downloadVideoNotes).toHaveBeenCalledTimes(2));
  expect(request.mock.calls.map(([url]) => url)).toEqual(Array(3).fill("/api/ask/frame/notes/read"));
  expect(request.mock.calls.map(([, init]) => JSON.parse(init.body))).toEqual([
    { itemId: "v", noteId: 12 }, { itemId: "v", offset: 0 }, { itemId: "v", offset: 2 },
  ]);
});

it("逐条汇总读取失败和损坏的截图，不下载残缺包，列表变化同样拒绝", async () => {
  const { request, all } = await setup();
  request.mockResolvedValueOnce(Response.json({ error: "读取失败" }, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ ...note, offset: 2, frames: [{ image: "YQ==", startMs: 0 }] }));
  fireEvent.click(all);
  const error = await screen.findByRole("alert");
  expect(error).toHaveTextContent("成功 1 篇，失败 2 篇");
  expect(error).toHaveTextContent("#1 · 读取失败");
  expect(error).toHaveTextContent("#3 · 截图缺失或格式错误");
  expect(reportOperationError).toHaveBeenCalledOnce();
  request.mockResolvedValueOnce(Response.json({ ...note, offset: 0, total: 4 }))
    .mockResolvedValueOnce(Response.json({ ...note, offset: 2, updatedAt: 8 }));
  fireEvent.click(screen.getByRole("button", { name: /导出本视频全部/ }));
  expect(await screen.findByRole("alert")).toHaveTextContent("笔记列表已变化");
  expect(downloadVideoNotes).not.toHaveBeenCalled();
});

it("保存补充冲突时保留草稿，取消不会更改原文", async () => {
  const { request } = await setup();
  request.mockResolvedValueOnce(Response.json({ error: "笔记已变化" }, { status: 409 }));
  fireEvent.click(screen.getByText("补充或纠错"));
  const input = screen.getByRole("textbox");
  fireEvent.change(input, { target: { value: "我的新理解" } });
  fireEvent.keyDown(document, { key: "Escape" });
  fireEvent.click(screen.getByText("保存"));
  expect(await screen.findByRole("alert")).toHaveTextContent("笔记已变化");
  expect(input).toHaveValue("我的新理解");
  expect(input).toBeEnabled();
  expect(reportOperationError).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByText("取消"));
  expect(screen.getByText("回答")).toBeVisible();
  expect(screen.queryByText("我的新理解")).toBeNull();
  expect(request).toHaveBeenCalledTimes(2);
});

it("关闭笔记取消批量导出", async () => {
  const { request, all, view } = await setup();
  request.mockReturnValueOnce(new Promise(() => {}));
  fireEvent.click(all);
  expect(screen.getByRole("status")).toHaveTextContent("0 / 3");
  view.unmount();
  expect(request.mock.calls[1][1].signal.aborted).toBe(true);
  expect(downloadVideoNotes).not.toHaveBeenCalled();
});
