import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { compareSources, SourceComparison } from "../../../src/renderer/components/library/SourceComparison";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });
const left = { id: "v1", title: "旧版", updatedAt: 1000, content: "每日归档。保存期：7 天。", transcript: "原始转写" } as KnowledgeItem;
const right = { ...left, id: "v2", title: "新版", updatedAt: 2000, content: "每日归档。保存期: 30 天。" };

it("逐句对照并标出同名字段；空文本不推断为重复", () => {
  expect(compareSources(left, right)).toEqual({ conflicts: ["保存期 · 7 天 ↔ 30 天"], same: false,
    differences: [["保存期：7 天。"], ["保存期: 30 天。"]] });
  expect(compareSources(left, { ...left, id: "copy" }).same).toBe(true);
  const empty = { ...left, content: "", transcript: "" };
  expect(compareSources(empty, empty).same).toBe(false);
  expect(compareSources(left, { ...left, transcript: "转写已更改" }).same).toBe(false);
});

it("复核只在确认后提交结论和两份出处，冲突时保留草稿和两篇原文", async () => {
  const appError = vi.fn();
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  vi.stubGlobal("api", { knowledge: { get: async (id: string) => id === "v1" ? left : right }, log: { appError } });
  const review = vi.fn().mockResolvedValue({ ok: false });
  const close = vi.fn();
  render(<SourceComparison ids={["v1","v2"]} onClose={close} onReview={review} />);
  const button = await screen.findByRole("button", { name: "确认追加到 Wiki" });
  expect(button).toBeDisabled();
  fireEvent.click(screen.getAllByText("查看原文和转写")[0]);
  expect(within(screen.getByRole("dialog")).getByText(left.content)).toBeVisible();
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "以新版为准" } });
  expect(review).not.toHaveBeenCalled();
  fireEvent.click(button);
  expect(await screen.findByRole("alert")).toHaveTextContent("已变化");
  expect(screen.getByRole("textbox")).toHaveValue("以新版为准");
  expect(close).not.toHaveBeenCalled();
  const [sources, text] = review.mock.calls[0];
  expect(sources).toEqual([left,right]);
  expect(text).toContain("以新版为准");
  expect(text).toContain("旧版 · 1970-01-01T00:00:01.000Z · v1");
  expect(text).toContain("新版 · 1970-01-01T00:00:02.000Z · v2");
  expect(text).not.toContain("原始转写");
  expect(appError).toHaveBeenCalledOnce();
});

it("来源读取失败显示原因并可重试，不把缺失当空文", async () => {
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  const get = vi.fn(async (id: string) => ({ ...right, id })).mockRejectedValueOnce(new Error("合成读取失败"));
  vi.stubGlobal("api", { knowledge: { get }, log: { appError: vi.fn() } });
  render(<SourceComparison ids={["v1","v2"]} onClose={vi.fn()} />);
  expect(await screen.findByText(/合成读取失败/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: /重试/ }));
  expect(await screen.findByText(/可能是重复资料/)).toBeVisible();
});
