import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { i18nReady } from "../../../src/renderer/i18n";
import { ReviewQueuePanel } from "../../../src/renderer/components/library/ReviewQueuePanel";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("读取失败显式重试、展示出现原因与上次变化并支持点回来源与处理后进入空态", async () => {
  await i18nReady;
  let queueCalls = 0;
  let handled = false;
  const opened = vi.fn();

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/api/review/queue") {
        queueCalls++;
        if (queueCalls === 1) {
          return new Response(JSON.stringify({ error: "读取本机回顾队列失败" }), {
            status: 500,
          });
        }
        return new Response(
          JSON.stringify({
            items: handled
              ? []
              : [
                  {
                    id: "wiki_review:w1",
                    kind: "wiki_review",
                    targetId: "w1",
                    title: "网关超时配置",
                    whySurfaced: "来源《网关指南 v2.5》在 Wiki 更新后发生变更",
                    lastChangeSummary: "来源《网关指南 v2.5》内容已变化，Wiki 结论需重新核对",
                    lastChangeAt: 1700000000000,
                    versionStamp: "wiki:1:0:2:abc",
                    sourceLink: {
                      kind: "wiki",
                      id: "w1",
                      title: "网关超时配置",
                      sourceItemId: "g2",
                    },
                  },
                ],
            total: handled ? 0 : 1,
            localOnly: true,
          }),
          { status: 200 },
        );
      }
      if (url === "/api/review/handle") {
        handled = true;
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      throw new Error(`unexpected ${url}`);
    }),
  );

  render(<ReviewQueuePanel onOpenSource={opened} />);

  // 1. 读取失败不得伪装为空态
  expect(await screen.findByText("读取本机回顾队列失败")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: /重试|Retry/ }));

  // 2. 展示出现原因、上次变化与可点回来源
  expect(await screen.findByText("网关超时配置")).toBeTruthy();
  expect(screen.getByText(/出现原因：来源《网关指南 v2\.5》/)).toBeTruthy();
  expect(screen.getByText(/上次变化：来源《网关指南 v2\.5》/)).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "查看来源" }));
  expect(opened).toHaveBeenCalledWith({
    kind: "wiki",
    id: "w1",
    title: "网关超时配置",
    sourceItemId: "g2",
  });

  // 3. 处理完最后一项后进入干净空态
  fireEvent.click(screen.getByRole("button", { name: "已处理" }));
  await waitFor(() =>
    expect(screen.getByRole("status")).toHaveTextContent("当前没有待回顾的变化或待复核内容"),
  );
});
