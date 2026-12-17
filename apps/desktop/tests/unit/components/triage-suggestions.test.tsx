import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { TriageSuggestionsPanel } from "../../../src/renderer/components/library/TriageSuggestionsPanel";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("展示近似不等于重复候选、触发双篇对比、忽略，并逐条报告批量采纳部分失败", async () => {
  const onCompare = vi.fn();
  const request = vi.fn()
    .mockResolvedValueOnce(
      Response.json({
        items: [
          {
            itemId: "i1",
            title: "反代配置 v1",
            updatedAt: 100,
            candidates: [
              {
                kind: "similar_version_diff",
                approximate: true,
                itemId: "i1",
                itemUpdatedAt: 100,
                targetId: "i2",
                targetTitle: "反代配置 v2",
                targetUpdatedAt: 200,
                score: 0.72,
                reason: "相似但版本不同",
                differences: ["版本：v1.4 ↔ v2.1"],
                compareIds: ["i1", "i2"],
              },
            ],
            suggestedCollection: {
              kind: "collection",
              targetId: "col-1",
              targetName: "Docker",
              confidence: "high",
              reason: "命中已有合集",
            },
            suggestedTags: [
              {
                kind: "tag",
                targetId: "tag-1",
                targetName: "Nginx",
                confidence: "high",
                reason: "原文出现 Nginx",
              },
            ],
          },
          {
            itemId: "i2",
            title: "反代配置 v2",
            updatedAt: 200,
            candidates: [],
            suggestedCollection: {
              kind: "collection",
              targetId: "col-1",
              targetName: "Docker",
              confidence: "high",
              reason: "命中已有合集",
            },
            suggestedTags: [],
          },
        ],
      }),
    )
    .mockResolvedValueOnce(
      Response.json({
        ok: false,
        total: 2,
        succeeded: 1,
        failed: 1,
        results: [
          { itemId: "i1", ok: true, updatedAt: 101 },
          { itemId: "i2", ok: false, error: "条目已被并发编辑，请刷新后重新核对" },
        ],
      }),
    )
    .mockResolvedValueOnce(Response.json({ items: [] }));

  vi.stubGlobal("fetch", request);
  render(<TriageSuggestionsPanel onCompare={onCompare} />);

  expect(await screen.findByText("近似不等于重复")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "对比两篇" }));
  expect(onCompare).toHaveBeenCalledWith(["i1", "i2"]);

  fireEvent.click(screen.getByRole("button", { name: "确认采纳 2 条归类建议" }));
  await waitFor(() =>
    expect(screen.getByRole("alert")).toHaveTextContent(
      "已处理 2 条 · 成功 1 条 · 失败 1 条",
    ),
  );
  expect(screen.getByRole("alert")).toHaveTextContent(
    "i2：条目已被并发编辑，请刷新后重新核对",
  );
});
