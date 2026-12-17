import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { i18nReady } from "../../../src/renderer/i18n";
import { ToastProvider } from "../../../src/renderer/components/ui/Toast";
import { InboxWorkspace } from "../../../src/renderer/components/inbox/InboxWorkspace";
import { useInboxStore } from "../../../src/renderer/stores/inbox.store";
import { useCollectionStore } from "../../../src/renderer/stores/collection.store";
import { useUIStore } from "../../../src/renderer/stores/ui.store";
import { useWikiStore } from "../../../src/renderer/stores/wiki.store";
import { useAskStore } from "../../../src/renderer/stores/ask.store";

afterEach(() => {
  cleanup();
  delete (window as { __GUIZHI_WEB_MODE__?: boolean }).__GUIZHI_WEB_MODE__;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test("Web 端处理中心可切换本地整理建议与本机回顾队列，并串联双篇对比与来源跳转", async () => {
  await i18nReady;
  (window as { __GUIZHI_WEB_MODE__?: boolean }).__GUIZHI_WEB_MODE__ = true;
  const selectPage = vi.fn(async () => {});
  const switchSession = vi.fn(async () => {});
  const setAppModule = vi.fn();

  useInboxStore.setState({
    items: [],
    total: 0,
    counts: {
      "review-required": 0,
      unclassified: 0,
      "import-issue": 0,
      "semantic-pending": 0,
      "wiki-pending": 0,
    },
    isLoading: false,
    loadError: null,
    sectionErrors: {},
    refresh: vi.fn(async () => {}),
  });
  useCollectionStore.setState({
    collections: [],
    fetchCollections: vi.fn(async () => {}),
  });
  useUIStore.setState({ setAppModule } as never);
  useWikiStore.setState({ selectPage } as never);
  useAskStore.setState({ switchSession } as never);

  Object.defineProperty(window, "api", {
    configurable: true,
    value: {
      runtime: "web",
      knowledge: {
        get: vi.fn(async (id: string) => ({
          id,
          title: id === "a1" ? "指南 v1" : "指南 v2",
          content: id === "a1" ? "超时：30s" : "超时：90s",
          updatedAt: 1700000000000,
          deletedAt: null,
        })),
      },
      log: { appError: vi.fn() },
    },
  });

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/api/triage/suggestions") {
        return new Response(
          JSON.stringify({
            items: [
              {
                itemId: "a1",
                title: "指南 v1",
                updatedAt: 100,
                candidates: [
                  {
                    kind: "similar_version_diff",
                    approximate: true,
                    itemId: "a1",
                    itemUpdatedAt: 100,
                    targetId: "a2",
                    targetTitle: "指南 v2",
                    targetUpdatedAt: 200,
                    score: 0.72,
                    reason: "相似但版本不同",
                    differences: ["超时：30s ↔ 90s"],
                    compareIds: ["a1", "a2"],
                  },
                ],
                suggestedTags: [],
              },
            ],
          }),
          { status: 200 },
        );
      }
      if (url === "/api/review/queue") {
        return new Response(
          JSON.stringify({
            items: [
              {
                id: "wiki_review:w79",
                kind: "wiki_review",
                targetId: "w79",
                title: "网关配置汇总",
                whySurfaced: "来源《指南 v2》在页面更新后发生变更",
                lastChangeSummary: "超时由 30s 变更为 90s",
                lastChangeAt: 1700000000000,
                versionStamp: "wiki:1:0:2:x",
                sourceLink: { kind: "wiki", id: "w79", title: "网关配置汇总" },
              },
              {
                id: "ask_review:s79",
                kind: "ask_review",
                targetId: "s79",
                title: "超时问答会话",
                whySurfaced: "历史问答引用来源已变更",
                lastChangeSummary: "引用来源 a1 状态为 changed",
                lastChangeAt: 1700000000000,
                versionStamp: "ask:1:y",
                sourceLink: { kind: "ask", id: "s79", title: "超时问答会话" },
              },
            ],
            total: 2,
          }),
          { status: 200 },
        );
      }
      throw new Error(`unexpected fetch ${url}`);
    }),
  );

  render(
    <ToastProvider>
      <InboxWorkspace />
    </ToastProvider>,
  );

  // 1. 切换到「本地整理建议」，点击「对比两篇」拉起真实 SourceComparison 弹窗
  fireEvent.click(screen.getByRole("tab", { name: "本地整理建议" }));
  expect(await screen.findByText("近似不等于重复")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "对比两篇" }));
  expect(await screen.findByText(/超时 · 30s ↔ 90s/)).toBeTruthy();
  fireEvent.click(screen.getAllByRole("button", { name: /关闭|Close/ })[0]);

  // 2. 切换到「本机回顾队列」，点击「查看来源」分别跳转到 Wiki 页面与历史问答会话
  fireEvent.click(screen.getByRole("tab", { name: "本机回顾队列" }));
  const openBtns = await screen.findAllByRole("button", { name: "查看来源" });
  expect(openBtns.length).toBe(2);

  fireEvent.click(openBtns[0]);
  await waitFor(() => expect(setAppModule).toHaveBeenCalledWith("wiki"));
  expect(selectPage).toHaveBeenCalledWith("w79");

  fireEvent.click(openBtns[1]);
  await waitFor(() => expect(setAppModule).toHaveBeenCalledWith("ask"));
  expect(switchSession).toHaveBeenCalledWith("s79");
});
