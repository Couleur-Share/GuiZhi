import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { MediaPreview } from "../../../src/renderer/components/library/MediaPreview";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const item = {
  id: "video", itemType: "video", updatedAt: 12, title: "私人标题", content: "[录像](local-video://a.webm)",
} as KnowledgeItem;
const preview = { startMs: 1250, preview: "proof", image: "abc", host: "example.test", model: "视觉模型" };

function setup(pair = false) {
  vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
  const request = vi.fn();
  if (!pair) request.mockResolvedValueOnce(Response.json(preview));
  vi.stubGlobal("fetch", request);
  const pause = vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  const view = render(<MediaPreview item={item} />);
  const video = view.container.querySelector("video")!;
  video.currentTime = 1.234;
  fireEvent.click(screen.getByRole("button", { name: pair ? "对比两帧" : "询问当前画面" }));
  expect(pause).toHaveBeenCalledOnce();
  return { request, video, view };
}

it("无文字稿也能先预览，再明确发送单帧问题。引用使用解码时间，回答按纯文本显示", async () => {
  const { request, video } = setup();
  const send = await screen.findByRole("button", { name: "发送这一帧" });
  expect(send).toBeDisabled();
  expect(screen.getByText(/example.test/)).toBeVisible();
  expect(request).toHaveBeenCalledOnce();
  const base = { itemId: "video", updatedAt: 12, atMs: 1234 };
  expect(request.mock.calls[0][0]).toBe("/api/ask/frame/preview");
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual(base);
  fireEvent.change(screen.getByRole("textbox"), { target: { value: " 哪个按钮？ " } });
  request.mockResolvedValueOnce(Response.json({ answer: "蓝色 <img src=x>", startMs: 1250 }));
  fireEvent.click(send);
  expect(await screen.findByText("蓝色 <img src=x>")).toBeVisible();
  expect(screen.getAllByRole("img")).toHaveLength(1);
  expect(request.mock.calls[1][0]).toBe("/api/ask/frame");
  expect(JSON.parse(request.mock.calls[1][1].body)).toEqual({ ...base, preview: "proof", question: "哪个按钮？" });
  fireEvent.click(screen.getByRole("button", { name: "返回视频 0:01.250" }));
  expect(video.currentTime).toBe(1.251);
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("预览过期时不直接重发，重新预览保留问题，关闭中止尚未完成的请求", async () => {
  const { request } = setup();
  fireEvent.change(await screen.findByRole("textbox"), { target: { value: "颜色" } });
  request.mockResolvedValueOnce(Response.json({ error: "请重新预览" }, { status: 409 }));
  fireEvent.click(screen.getByRole("button", { name: "发送这一帧" }));
  const again = await screen.findByRole("button", { name: "重新预览" });
  expect(request).toHaveBeenCalledTimes(2);
  request.mockResolvedValueOnce(Response.json({ ...preview, preview: "new" }));
  fireEvent.click(again);
  expect(await screen.findByRole("textbox")).toHaveValue("颜色");
  expect(request.mock.calls[2][0]).toBe("/api/ask/frame/preview");
  request.mockReturnValueOnce(new Promise(() => {}));
  fireEvent.click(screen.getByRole("button", { name: "发送这一帧" }));
  expect(JSON.parse(request.mock.calls[3][1].body).preview).toBe("new");
  fireEvent.keyDown(document, { key: "Escape" });
  await waitFor(() => expect(request.mock.calls[3][1].signal.aborted).toBe(true));
});

it("回到零秒选前帧，确认后发送两张图并返回后帧", async () => {
  const { request, video } = setup(true);
  expect(request).not.toHaveBeenCalled();
  expect(screen.getByRole("status")).toHaveTextContent("0:01.234");
  video.currentTime = 0;
  request.mockResolvedValueOnce(Response.json({ ...preview, startMs: 0, image: "early", second: preview }));
  fireEvent.click(screen.getByRole("button", { name: "与当前画面对比" }));
  const send = await screen.findByRole("button", { name: "发送这两帧" });
  expect(send).toBeDisabled();
  expect(screen.getByText(/仅发送这两张图/)).toHaveTextContent("example.test");
  expect(screen.getByAltText("前帧")).toHaveAttribute("src", "data:image/jpeg;base64,early");
  expect(screen.getByAltText("后帧")).toHaveAttribute("src", "data:image/jpeg;base64,abc");
  expect(request).toHaveBeenCalledOnce();
  const base = { itemId: "video", updatedAt: 12, atMs: 0, compareAtMs: 1234 };
  expect(JSON.parse(request.mock.calls[0][1].body)).toEqual(base);
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "什么变了？" } });
  request.mockResolvedValueOnce(Response.json({ answer: "音量变大", startMs: 0, secondStartMs: 1250 }));
  fireEvent.click(send);
  expect(await screen.findByText("音量变大")).toBeVisible();
  expect(request).toHaveBeenCalledTimes(2);
  expect(JSON.parse(request.mock.calls[1][1].body)).toEqual({ ...base, preview: "proof", question: "什么变了？" });
  expect(screen.getByRole("button", { name: "前帧 · 返回视频 0:00.000" })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "后帧 · 返回视频 0:01.250" }));
  expect(video.currentTime).toBe(1.251);
  expect(screen.getByRole("button", { name: "对比两帧" })).toBeVisible();
});

it("落在同一帧时返回播放器，保留首个标记，不重试原位置", async () => {
  const { request } = setup(true);
  request.mockResolvedValueOnce(Response.json({ error: "相同位置" }, { status: 400 }));
  fireEvent.click(screen.getByRole("button", { name: "与当前画面对比" }));
  fireEvent.click(await screen.findByRole("button", { name: "返回重选另一帧" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("status")).toHaveTextContent("0:01.234");
  expect(request).toHaveBeenCalledOnce();
});

it("标记可取消，旧服务端只返回一帧时阻止发送，切换视频后清除标记", async () => {
  const { request, video, view } = setup(true);
  fireEvent.click(screen.getByRole("button", { name: "取消对比" }));
  video.currentTime = 0;
  fireEvent.click(screen.getByRole("button", { name: "对比两帧" }));
  expect(request).not.toHaveBeenCalled();
  video.currentTime = 2;
  request.mockResolvedValueOnce(Response.json(preview));
  fireEvent.click(screen.getByRole("button", { name: "与当前画面对比" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("未返回两张画面");
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(JSON.parse(request.mock.calls[0][1].body).compareAtMs).toBe(0);
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.getByRole("status")).toHaveTextContent("0:00.000");
  view.rerender(<MediaPreview item={{ ...item, id: "other" }} />);
  expect(screen.getByRole("button", { name: "对比两帧" })).toBeVisible();
  expect(request).toHaveBeenCalledOnce();
});

it("仅点击保存才写入已确认的截图和脱敏问答，保存失败重试不重发模型请求", async () => {
  const { request } = setup();
  vi.spyOn(console, "error").mockImplementation(() => {});
  fireEvent.change(await screen.findByRole("textbox"), { target: { value: "私人问题" } });
  request.mockResolvedValueOnce(Response.json({ answer: "演示回答", noteQuestion: "问题 ***", noteProof: "signed" }));
  fireEvent.click(screen.getByRole("button", { name: "发送这一帧" }));
  const save = await screen.findByRole("button", { name: "保存为图文笔记" });
  expect(request).toHaveBeenCalledTimes(2);
  request.mockResolvedValueOnce(Response.json({ error: "写入失败" }, { status: 500 }));
  fireEvent.click(save);
  expect(await screen.findByRole("alert")).toHaveTextContent("写入失败");
  expect(screen.getByText("演示回答")).toBeVisible();
  expect(JSON.parse(request.mock.calls[2][1].body)).toEqual({
    itemId: item.id, updatedAt: 12, frames: [{ startMs: 1250, image: "abc" }],
    question: "问题 ***", answer: "演示回答", model: "视觉模型", proof: "signed",
  });
  request.mockResolvedValueOnce(Response.json({ id: 1 }));
  fireEvent.click(save);
  fireEvent.click(save);
  expect(await screen.findByText("已保存到本视频的问答笔记")).toBeVisible();
  expect(request.mock.calls.map(args => args[0])).toEqual([
    "/api/ask/frame/preview", "/api/ask/frame", "/api/ask/frame/notes", "/api/ask/frame/notes",
  ]);
});

it("读取笔记失败可重试，按篇回看，替换视频后不再跳转到错误画面", async () => {
  vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
  vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
  vi.spyOn(console, "error").mockImplementation(() => {});
  const note = { total: 2, offset: 0, updatedAt: 12, canSeek: false, question: "问", answer: "较新回答", model: "视觉模型", frames: [preview] };
  const request = vi.fn()
    .mockResolvedValueOnce(Response.json({ error: "读取错误" }, { status: 500 }))
    .mockResolvedValueOnce(Response.json(note))
    .mockResolvedValueOnce(Response.json({ ...note, offset: 1, canSeek: true, answer: "较早回答", frames: [{ startMs: 0, image: "a" }, preview] }));
  vi.stubGlobal("fetch", request);
  const view = render(<MediaPreview item={item} />);
  fireEvent.click(screen.getByRole("button", { name: "问答笔记" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("读取错误");
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByText("较新回答")).toBeVisible();
  expect(screen.getByRole("button", { name: "0:01.250" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "较早一篇" }));
  expect(await screen.findByText("较早回答")).toBeVisible();
  expect(screen.getAllByRole("img")).toHaveLength(2);
  expect(JSON.parse(request.mock.calls[2][1].body)).toEqual({ itemId: item.id, offset: 1 });
  fireEvent.click(screen.getByRole("button", { name: "后帧 · 返回视频 0:01.250" }));
  expect(view.container.querySelector("video")!.currentTime).toBe(1.251);
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("音频、外链和封版桌面端不显示画面提问", () => {
  const view = render(<MediaPreview item={item} />);
  expect(screen.queryByRole("button")).toBeNull();
  vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
  view.rerender(<MediaPreview item={{ ...item, itemType: "audio" }} />);
  expect(screen.queryByRole("button")).toBeNull();
  view.rerender(<MediaPreview item={{ ...item, content: "外链" }} />);
  expect(screen.queryByRole("button")).toBeNull();
});
