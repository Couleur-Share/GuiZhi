import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { i18nReady } from "../../../src/renderer/i18n";
import { WikiClaimReviewPanel } from "../../../src/renderer/components/wiki/WikiClaimReviewPanel";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("按结论展示原句、版本、适用条件、来源层级及仅本地隔离提示，读取失败显式重试", async () => {
  await i18nReady;
  let calls = 0;
  const openSource = vi.fn();
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => {
      calls++;
      if (calls === 1) {
        return new Response(JSON.stringify({ error: "核对 Wiki 结论来源失败" }), {
          status: 500,
        });
      }
      return new Response(
        JSON.stringify({
          page: {
            id: "w-timeout",
            title: "反代超时配置",
            updatedAt: 100,
            mixedLocal: true,
            needsReview: true,
            reviewReasons: ["来源《集群指南 v2.4》在页面更新后发生变更，建议重新复核"],
            autoDecided: false,
          },
          claims: [
            {
              field: "超时",
              conflictKind: "numeric_or_value_conflict",
              autoDecided: false,
              guidance: "存在明确数值或参数冲突，请对照原句、适用条件与来源层级人工复核（不自动裁决）",
              entries: [
                {
                  itemId: "g2",
                  title: "集群指南 v2.4（人工校正）",
                  authority: "human_correction",
                  authorityRank: 1,
                  sourceTier: "T1",
                  value: "60s",
                  quote: "超时：60s",
                  condition: "内网代理实测",
                  updatedAt: 200,
                },
                {
                  itemId: "g2",
                  title: "集群指南 v2.4",
                  authority: "source",
                  authorityRank: 2,
                  sourceTier: "T3",
                  value: "90s",
                  quote: "超时：90s",
                  version: "v2.4",
                  date: "2026-03-15",
                  condition: "集群生产环境",
                  updatedAt: 200,
                },
              ],
            },
          ],
          wordingOnly: [],
        }),
        { status: 200 },
      );
    }),
  );

  render(
    <WikiClaimReviewPanel pageId="w-timeout" updatedAt={100} onOpenSource={openSource} />,
  );

  // 首轮失败展示 LoadErrorState 而非静默空态
  expect(await screen.findByText("核对 Wiki 结论来源失败")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: /重试|Retry/ }));

  expect(await screen.findByText(/包含仅本地来源/)).toBeTruthy();
  expect(screen.getByRole("alert")).toHaveTextContent("集群指南 v2.4");
  expect(screen.getByText("结论字段：超时")).toBeTruthy();
  expect(screen.getByText("不自动裁决")).toBeTruthy();
  expect(screen.getByText("人工校正 · T1")).toBeTruthy();
  expect(screen.getByText("适用条件：内网代理实测")).toBeTruthy();
  expect(screen.getByText("原句：超时：60s")).toBeTruthy();
  expect(screen.getByText("v2.4 · 2026-03-15")).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "集群指南 v2.4（人工校正）" }));
  expect(openSource).toHaveBeenCalledWith("g2");
});
