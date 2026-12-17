import { Blob as NodeBlob } from "node:buffer";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { TranscriptChapters } from "../../../src/renderer/components/library/TranscriptChapters";
import { useKnowledgeStore } from "../../../src/renderer/stores/knowledge.store";
import { reportOperationError } from "../../../src/renderer/stores/operation-error.store";

vi.mock("../../../src/renderer/stores/operation-error.store", () => ({ reportOperationError: vi.fn() }));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  useKnowledgeStore.setState({ transcriptTarget: null });
});

it("章节读取失败可重试，重复原句定位到所选时间段", async () => {
  const item = { id: "v", updatedAt: 42, transcript: "🎧校准。校准。" } as KnowledgeItem;
  vi.stubGlobal("fetch", vi.fn()
    .mockResolvedValueOnce(Response.json({ error: "读取时间轴失败" }, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ updatedAt: 42, explicit: false, chapters: [
      { title: "校准", startMs: 0, textOffset: 2 },
      { title: "校准", startMs: 120250, textOffset: 5 },
    ] })));
  render(<TranscriptChapters item={item} initiallyOpen />);
  expect(await screen.findByRole("alert")).toHaveTextContent("读取时间轴失败");
  expect(reportOperationError).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button"));
  fireEvent.click(await screen.findByRole("button", { name: /2:00.*校准/ }));
  expect(useKnowledgeStore.getState().transcriptTarget).toEqual({ id: "v", text: "校准", index: 1, startMs: 120250 });
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByRole("button")).toHaveAttribute("aria-expanded", "false");
});

it("只为可见的本地章节请求画面，重试不影响跳转，退出时释放预览", async () => {
  const item = { id: "v", updatedAt: 12, itemType: "video", content: "[视频](local-video://sample.webm)", transcript: "准备。导出。保留原片。" } as KnowledgeItem;
  const visible: Array<() => void> = [];
  vi.stubGlobal("IntersectionObserver", class {
    constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
      visible.push(() => callback([{ isIntersecting: true }]));
    }
    observe() {}
    disconnect() {}
  });
  const release = vi.fn();
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = () => "blob:test-frame";
    static revokeObjectURL = release;
  });
  const request = vi.fn()
    .mockResolvedValueOnce(Response.json({ updatedAt: 12, explicit: true, chapters: [
      { title: "准备", startMs: 0, textOffset: 0 }, { title: "导出", startMs: 5250, textOffset: 3 },
    ] }))
    .mockResolvedValueOnce(Response.json({ error: "取帧失败" }, { status: 422 }))
    .mockResolvedValueOnce(new Response("frame", { headers: { "Content-Type": "image/jpeg" } }));
  vi.stubGlobal("fetch", request);
  const view = render(<TranscriptChapters item={item} initiallyOpen />);
  await waitFor(() => expect(visible).toHaveLength(2));
  expect(request).toHaveBeenCalledTimes(1);
  await act(async () => visible[1]());
  expect(request.mock.calls[1][0]).toBe("/api/transcripts/frame");
  expect(JSON.parse(request.mock.calls[1][1].body)).toEqual({ itemId: "v", updatedAt: 12, startMs: 5250 });
  fireEvent.click(await screen.findByTitle(/取帧失败/));
  const image = await screen.findByRole("presentation");
  expect(image).toHaveAttribute("src", "blob:test-frame");
  fireEvent.click(screen.getByRole("button", { name: "图文笔记" }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(dialog.getByText("保留原片。")).toBeVisible();
  const noteImage = dialog.getByRole("presentation");
  expect(noteImage).toHaveAttribute("src", "blob:test-frame");
  fireEvent.click(noteImage);
  expect(useKnowledgeStore.getState().transcriptTarget?.startMs).toBe(5250);
  expect(request).toHaveBeenCalledTimes(3);
  view.unmount();
  expect(release).toHaveBeenCalledWith("blob:test-frame");
  expect(release).toHaveBeenCalledOnce();
});

it("收起目录时也能读图文笔记，按原文偏移切段并保留说话人、重复标题及最后一句", async () => {
  const transcript = "🎧 前言。校准。保留第一段。\n说话人 2：校准。<b>第二段</b>。";
  const item = { id: "v", updatedAt: 12, itemType: "video", content: "[视频](local-video://sample.webm)", transcript } as KnowledgeItem;
  vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} });
  const request = vi.fn().mockResolvedValueOnce(Response.json({ updatedAt: 12, explicit: false, chapters: [
    { title: "校准", startMs: 0, textOffset: transcript.indexOf("校准") },
    { title: "校准", startMs: 5250, textOffset: transcript.lastIndexOf("校准") },
  ] }));
  vi.stubGlobal("fetch", request);
  render(<TranscriptChapters item={item} initiallyOpen={false} />);
  fireEvent.click(await screen.findByRole("button", { name: "图文笔记" }));
  const dialog = within(await screen.findByRole("dialog"));
  const rows = dialog.getAllByRole("listitem");
  expect(rows.map(row => row.querySelector("p")?.textContent)).toEqual(transcript.split("\n"));
  expect(request).toHaveBeenCalledOnce();
  fireEvent.click(within(rows[1]).getByRole("button"));
  expect(useKnowledgeStore.getState().transcriptTarget).toEqual({ id: "v", text: "校准", index: 1, startMs: 5250 });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("仅有平台字幕时不展示本地视频笔记", async () => {
  const item = { id: "v", updatedAt: 12, itemType: "video", content: "", transcript: "校准。" } as KnowledgeItem;
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json({ updatedAt: 12, explicit: false, chapters: [
    { title: "校准", startMs: 0, textOffset: 0, playbackUrl: "https://example.org/" },
  ] })));
  render(<TranscriptChapters item={item} initiallyOpen />);
  expect(await screen.findByRole("link")).toHaveAttribute("href", "https://example.org/");
  expect(screen.queryByRole("button", { name: "图文笔记" })).toBeNull();
});

async function openExport(request: ReturnType<typeof vi.fn>) {
  const item = {
    id: "clip", updatedAt: 12, title: "剪辑 / 入门", itemType: "video",
    content: "[视频](local-video://sample.webm)", transcript: "准备。校准。导出。",
  } as KnowledgeItem;
  vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = () => "blob:test";
    static revokeObjectURL = vi.fn();
  });
  vi.stubGlobal("fetch", request.mockResolvedValueOnce(Response.json({ updatedAt: 12, explicit: true, chapters: [
    { title: "准备", startMs: 250, textOffset: 0 },
    { title: "校准", startMs: 1250, textOffset: 3 },
    { title: "导出", startMs: 2250, textOffset: 6 },
  ] })));
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  render(<TranscriptChapters item={item} initiallyOpen={false} />);
  fireEvent.click(await screen.findByRole("button", { name: "图文笔记" }));
  const button = await screen.findByRole("button", { name: "导出 Markdown" });
  return { button, click };
}

it("导出逐章汇总失败，不下载残缺文件，重试仅补取缺失图片", async () => {
  vi.mocked(reportOperationError).mockClear();
  const request = vi.fn();
  const { button, click } = await openExport(request);
  // jsdom 的 Blob 没有 arrayBuffer，用原生 Blob 模拟浏览器读取 JPEG。
  vi.stubGlobal("Blob", NodeBlob);
  const jpeg = () => new Response("frame", { headers: { "Content-Type": "image/jpeg" } });
  request.mockResolvedValueOnce(Response.json({ error: "首帧失败" }, { status: 422 }))
    .mockResolvedValueOnce(jpeg())
    .mockResolvedValueOnce(new Response("<html>错误页</html>", { headers: { "Content-Type": "text/html" } }));
  fireEvent.click(button);
  await waitFor(() => expect(button).toBeEnabled());
  expect(reportOperationError).toHaveBeenCalledWith("library.exportVideoNotes", "导出 Markdown",
    expect.objectContaining({ message: expect.stringMatching(/首帧失败[\s\S]*未收到有效的章节图片/) }));
  expect(click).not.toHaveBeenCalled();
  request.mockResolvedValueOnce(jpeg()).mockResolvedValueOnce(jpeg());
  fireEvent.click(button);
  await waitFor(() => expect(button).toBeEnabled());
  expect(reportOperationError).toHaveBeenCalledTimes(1);
  expect(click).toHaveBeenCalledOnce();
  expect(click.mock.instances[0].download).toBe("GuiZhi-剪辑 _ 入门.zip");
  expect(request.mock.calls.slice(1).map(([, init]) => JSON.parse(init.body).startMs)).toEqual([250, 1250, 2250, 250, 2250]);
});

it("手动识别未完成的画面，逐张汇总失败，重试保留已索引和无文字的章节", async () => {
  vi.mocked(reportOperationError).mockClear();
  const request = vi.fn();
  await openExport(request);
  const button = screen.getByRole("button", { name: "识别画面文字" });
  expect(request).toHaveBeenCalledOnce();
  request.mockResolvedValueOnce(Response.json({ startMs: 550, text: "Docker Desktop" }))
    .mockResolvedValueOnce(Response.json({ error: "识别失败" }, { status: 422 }))
    .mockResolvedValueOnce(Response.json({ startMs: 2450, text: "" }));
  fireEvent.click(button);
  await waitFor(() => expect(button).toBeEnabled());
  expect(reportOperationError).toHaveBeenCalledWith("library.readScreen", "识别画面文字",
    expect.stringContaining("0:01  识别失败"));
  expect(screen.getByText("Docker Desktop")).toBeInTheDocument();
  request.mockResolvedValueOnce(Response.json({ startMs: 1650, text: "连接超时" }));
  fireEvent.click(button);
  expect(await screen.findByRole("button", { name: "补扫场景变化" })).toBeEnabled();
  expect(screen.queryByRole("button", { name: "识别画面文字" })).toBeNull();
  expect(screen.getByText("连接超时")).toBeInTheDocument();
  expect(request.mock.calls.slice(1).map(([path, init]) => {
    expect(path).toBe("/api/transcripts/screen");
    return JSON.parse(init.body).startMs;
  })).toEqual([250, 1250, 2250, 1250]);
});

it("识别章首后手动补扫，续扫未完成的章节，再按场景时间定位", async () => {
  const request = vi.fn();
  await openExport(request);
  const base = { startMs: 300, text: "片头" };
  request.mockResolvedValueOnce(Response.json(base))
    .mockResolvedValueOnce(Response.json({ startMs: 1250, text: "中段" }))
    .mockResolvedValueOnce(Response.json({ startMs: 2250, text: "片尾" }));
  fireEvent.click(screen.getByRole("button", { name: "识别画面文字" }));
  const scan = await screen.findByRole("button", { name: "补扫场景变化" });
  expect(request).toHaveBeenCalledTimes(4);
  request.mockResolvedValueOnce(Response.json({ ...base, scanned: false }))
    .mockResolvedValueOnce(Response.json({ ...base, scanned: true, scenes: [{ startMs: 950, text: "Docker" }] }))
    .mockResolvedValueOnce(Response.json({ error: "读取失败" }, { status: 422 }))
    .mockResolvedValueOnce(Response.json({ startMs: 2250, text: "片尾", scanned: true }));
  fireEvent.click(scan);
  await waitFor(() => expect(scan).toBeEnabled());
  request.mockResolvedValueOnce(Response.json({ startMs: 1250, text: "中段", scanned: true }));
  fireEvent.click(scan);
  await waitFor(() => expect(scan).not.toBeInTheDocument());
  expect(request.mock.calls.slice(4).map(([, init]) => {
    const body = JSON.parse(init.body);
    expect(body.scanScenes).toBe(true);
    return body.startMs;
  })).toEqual([250, 250, 1250, 2250, 1250]);
  expect(screen.getByText("Docker")).toBeInTheDocument();
  fireEvent.click(screen.getByText("0:00.950"));
  expect(useKnowledgeStore.getState().transcriptTarget).toEqual({ id: "clip", text: "", startMs: 950, index: 0 });
});

it("校正章首与补扫画面互不覆盖，冲突保留草稿，恢复需保存，搜索只在保存成功后刷新", async () => {
  const request = vi.fn();
  const { button } = await openExport(request);
  const indexed = vi.fn();
  const base = { startMs: 550, text: "目录", scenes: [{ startMs: 950, text: "Dockcr" }] };
  request.mockResolvedValueOnce(Response.json(base))
    .mockResolvedValueOnce(Response.json({ startMs: 1250, text: "中段" }))
    .mockResolvedValueOnce(Response.json({ startMs: 2250, text: "" }));
  fireEvent.click(screen.getByRole("button", { name: "识别画面文字" }));
  const scan = await screen.findByRole("button", { name: "补扫场景变化" });
  window.addEventListener("video-screen-indexed", indexed);
  const edit = (i: number) => fireEvent.click(screen.getAllByRole("button", { name: "校正文字" })[i]);
  const save = () => fireEvent.click(screen.getByRole("button", { name: "保存" }));
  const input = () => screen.getByRole("textbox", { name: "校正文字" });
  edit(1);
  expect(input()).toHaveValue("Dockcr");
  expect(scan).toBeDisabled();
  expect(button).toBeDisabled();
  fireEvent.change(input(), { target: { value: "Docker" } });
  request.mockResolvedValueOnce(Response.json({ error: "画面文字已更新" }, { status: 409 }));
  save();
  expect(await screen.findByRole("alert")).toHaveTextContent("画面文字已更新");
  expect(input()).toHaveValue("Docker");
  expect(indexed).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(screen.getByText("Dockcr")).toBeVisible();
  edit(1);
  fireEvent.change(input(), { target: { value: "Docker" } });
  request.mockResolvedValueOnce(Response.json({ text: "Docker" }));
  save();
  expect(await screen.findByText("Docker", { selector: "p" })).toBeVisible();
  expect(indexed).toHaveBeenCalledOnce();
  expect(request.mock.calls[5][0]).toBe("/api/transcripts/screen/correct");
  expect(JSON.parse(request.mock.calls[5][1].body)).toEqual({
    itemId: "clip", updatedAt: 12, anchorMs: 950, startMs: 950, expectedText: "Dockcr", text: "Docker",
  });
  edit(0);
  fireEvent.change(input(), { target: { value: "菜单" } });
  request.mockResolvedValueOnce(Response.json({ text: "菜单" }));
  save();
  expect(await screen.findByText("菜单", { selector: "p" })).toBeVisible();
  expect(JSON.parse(request.mock.calls[6][1].body)).toMatchObject({ anchorMs: 250, startMs: 550 });
  expect(screen.getAllByText("已校正")).toHaveLength(2);
  edit(1);
  fireEvent.click(screen.getByRole("button", { name: "恢复识别原文" }));
  expect(input()).toHaveValue("Dockcr");
  expect(indexed).toHaveBeenCalledTimes(2);
  request.mockResolvedValueOnce(Response.json({ text: "Dockcr" }));
  save();
  expect(await screen.findByText("Dockcr", { selector: "p" })).toBeVisible();
  expect(screen.getByText("菜单")).toBeVisible();
  expect(screen.getAllByText("已校正")).toHaveLength(1);
  expect(indexed).toHaveBeenCalledTimes(3);
  window.removeEventListener("video-screen-indexed", indexed);
  expect(button).toBeEnabled();
  expect(scan).toBeEnabled();
});

it("按讲解起点分配到画面，保留说话人和末句，连续静默换页不重复原文，按识别时间导出", async () => {
  const transcript = "第一章 准备。打开窗口。\n说话人 2：确认。\n第二章 检查。确认。";
  const item = { id: "clip", updatedAt: 12, title: "教程", itemType: "video",
    content: "[视频](local-video://sample.webm)", transcript } as KnowledgeItem;
  const second = transcript.indexOf("第二章");
  const request = vi.fn().mockResolvedValueOnce(Response.json({
    updatedAt: 12, explicit: true, cueOffsets: [[0, 0], [3000, transcript.indexOf("确认")], [5000, second]],
    chapters: [
      { title: "第一章 准备", startMs: 0, textOffset: 0, screen: { startMs: 400, text: "菜单", scenes: [
        { startMs: 1200, text: "选项" }, { startMs: 3000, text: "属性" }, { startMs: 4500, text: "关闭" },
      ] } },
      { title: "第二章 检查", startMs: 5000, textOffset: second },
    ],
  }));
  vi.stubGlobal("fetch", request);
  vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = () => "blob:test";
    static revokeObjectURL = vi.fn();
  });
  vi.stubGlobal("Blob", NodeBlob);
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  render(<TranscriptChapters item={item} initiallyOpen={false} />);
  fireEvent.click(await screen.findByRole("button", { name: "图文笔记" }));
  const rows = within(await screen.findByRole("dialog")).getAllByRole("listitem");
  expect(rows.map(row => Array.from(row.querySelectorAll("p"), p => p.textContent))).toEqual([
    ["打开窗口。", "菜单"], ["选项"], ["说话人 2：确认。", "属性"], ["关闭"], ["确认。"],
  ]);
  request.mockImplementation(async () => new Response("frame", { headers: { "Content-Type": "image/jpeg" } }));
  fireEvent.click(screen.getByRole("button", { name: "导出 Markdown" }));
  await waitFor(() => expect(click).toHaveBeenCalledOnce());
  expect(request.mock.calls.slice(1).map(([, init]) => {
    const { startMs, screenFrame } = JSON.parse(init.body);
    return [startMs, screenFrame];
  })).toEqual([[400, true], [1200, true], [3000, true], [4500, true], [5000, undefined]]);
});

it("导出期间关闭笔记，不再补帧或下载", async () => {
  const request = vi.fn();
  const { button, click } = await openExport(request);
  let finish: (value: Response) => void;
  request.mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve; }));
  fireEvent.click(button);
  expect(button).toBeDisabled();
  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await act(async () => finish(new Response("frame", { headers: { "Content-Type": "image/jpeg" } })));
  expect(request).toHaveBeenCalledTimes(2);
  expect(click).not.toHaveBeenCalled();
});
