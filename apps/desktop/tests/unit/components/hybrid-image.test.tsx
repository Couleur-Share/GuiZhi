import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { HybridPreview } from "../../../src/renderer/components/library/HybridPreview";
import { useKnowledgeStore } from "../../../src/renderer/stores/knowledge.store";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
const initial = useKnowledgeStore.getState();
afterEach(() => { cleanup(); vi.unstubAllGlobals(); useKnowledgeStore.setState(initial); });

it("只看原图按本页图片相似度排序，返回和切换均不重发查询", async () => {
  const request = vi.fn(async () => Response.json({
    entries: [
      { id: "a", title: "第一篇", matchKind: "image", asset: "one.png", partNumber: 1 },
      { id: "b", title: "文字资料", matchKind: "keyword" },
      { id: "c", title: "第三篇", matchKind: "document", imageMatch: { asset: "two.png", partNumber: 2 } },
    ], imageOrder: [2, 0], total: 25, mode: "hybrid",
  }));
  vi.stubGlobal("fetch", request);
  render(<HybridPreview query="紫色菱形" />);
  fireEvent.click(screen.getByText("混合试搜"));
  fireEvent.click(await screen.findByText("允许并试搜"));
  const pictures = () => screen.getAllByRole("img").map((image) => image.getAttribute("alt"));
  await screen.findByText("只看原图");
  expect(pictures()).toEqual(["第一篇", "第三篇"]);
  fireEvent.click(screen.getByText("只看原图"));
  expect(pictures()).toEqual(["第三篇", "第一篇"]);
  expect(screen.queryByText("文字资料")).toBeNull();
  expect(screen.getByText("当前结果中有 2 张原图，按图片相似度排序")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "原图 #2" }));
  expect(screen.getByRole("img")).toHaveAttribute("src", "/api/media/images/two.png");
  fireEvent.click(screen.getByText("返回结果"));
  expect(pictures()).toEqual(["第三篇", "第一篇"]);
  fireEvent.click(screen.getByText("全部结果"));
  expect(pictures()).toEqual(["第一篇", "第三篇"]);
  expect(screen.getByText("文字资料")).toBeVisible();
  expect(request).toHaveBeenCalledTimes(1);
});

it.each([
  { matchKind: "document", partNumber: 1, imageMatch: { asset: "two.png", partNumber: 2 } },
  { matchKind: "image", partNumber: 2, asset: "two.png" },
])("$matchKind 命中保留摘要，预览正确原图并从预览打开收藏", async hit => {
  const selectItem = vi.fn().mockResolvedValue(true);
  useKnowledgeStore.setState({ selectItem });
  const request = vi.fn(async () => Response.json({
    entries: [{ ...hit, id: "doc", title: "流程图", snippet: "正文示例" }], total: 1, mode: "hybrid",
  }));
  vi.stubGlobal("fetch", request);
  render(<HybridPreview query="紫色菱形" />);
  fireEvent.click(screen.getByText("混合试搜"));
  expect(request).not.toHaveBeenCalled();
  fireEvent.click(await screen.findByText("允许并试搜"));
  expect(await screen.findByText("正文示例")).toBeVisible();
  expect(screen.queryByText("只看原图")).toBeNull();
  expect(screen.getByText(hit.matchKind === "document" ? "正文 #1 · 原图 #2" : "原图 #2")).toBeVisible();
  const open = () => fireEvent.click(screen.getByRole("button", { name: "原图 #2" }));
  open();
  expect(screen.getByRole("img")).toHaveAttribute("src", "/api/media/images/two.png");
  fireEvent.click(screen.getByText("返回结果"));
  open();
  fireEvent.click(screen.getByText("流程图 · 原图 #2"));
  await waitFor(() => expect(selectItem).toHaveBeenCalledWith("doc", undefined));
  expect(request).toHaveBeenCalledTimes(1);
});
