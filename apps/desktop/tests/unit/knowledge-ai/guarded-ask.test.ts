import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useAskStore } from "../../../src/renderer/stores/ask.store";
import { useArticleAskStore } from "../../../src/renderer/stores/article-ask.store";

const chat = vi.hoisted(() => vi.fn());
vi.mock(
  "../../../src/renderer/services/knowledge-ai/ai-invoke",
  async (original) => ({
    ...(await original<
      typeof import("../../../src/renderer/services/knowledge-ai/ai-invoke")
    >()),
    isScenarioConfigured: () => true,
    runScenarioChat: chat,
  }),
);

const target = { itemId: "a", view: "body" as const };
const requests: { url: string; body: Record<string, unknown> }[] = [];
const previous = ["outside", "one", "two", "three"].map((id) => ({
  id,
  status: "done" as const,
  answer: "旧回答",
  question: "旧问题",
  sources: [],
  steps: [],
}));

beforeEach(() => {
  vi.stubGlobal("__GUIZHI_WEB__", true);
  requests.length = 0;
  chat.mockReset();
  vi.stubGlobal("api", {
    ...window.api,
    askSession: {
      save: vi.fn(async (input: object) => ({
        ...input,
        createdAt: 1,
        updatedAt: 2,
      })),
    },
  });
  useAskStore.setState({
    activeSessionId: "session",
    messages: previous,
    articleSession: null,
    isRunning: false,
    sessions: [],
  });
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    requests.push({ url, body });
    if (url === "/api/ai/policy") return Response.json({ guarded: true });
    if (url !== "/api/ask") throw new Error("意外请求 " + url);
    if (body.mode === "article")
      return Response.json({
        ok: true,
        answer: "正文回答",
        model: "fake",
        article: {
          title: "公开",
          target,
          fingerprint: "current",
          sources: [{ kind: "article", ordinal: 1, text: "当前正文" }],
        },
      });
    return Response.json({
      ok: true,
      answer: "服务端回答 [1]",
      model: "fake",
      warnings: ["跳过旧记录"],
      sources: [
        {
          kind: "item",
          ordinal: 1,
          title: "视频",
          refId: "clip",
          evidence: { text: "讲解" },
          position: { startMs: 1200 },
        },
      ],
    });
  });
});
afterEach(() => vi.unstubAllGlobals());

it("全库追问只传最近三轮消息编号，保存服务端依据、时间和提醒", async () => {
  await useAskStore.getState().ask("继续");
  const last = useAskStore.getState().messages.at(-1)!;
  expect(last).toMatchObject({
    status: "done",
    answer: "服务端回答 [1]",
    warnings: ["跳过旧记录"],
  });
  expect(last.sources[0].evidence?.position?.startMs).toBe(1200);
  expect(requests).toEqual([
    { url: "/api/ai/policy", body: { action: "status" } },
    {
      url: "/api/ask",
      body: {
        mode: "knowledge",
        question: "继续",
        webTurn: {
          sessionId: "session",
          messageId: last.id,
          historyIds: ["one", "two", "three"],
        },
      },
    },
  ]);
  expect(chat).not.toHaveBeenCalled();
});

it("重试只引用被重试消息之前的历史，不继承画面授权", async () => {
  await useAskStore.getState().retry("two");
  expect(requests[1].body).toMatchObject({
    includeScreen: false,
    webTurn: { historyIds: ["outside", "one"] },
  });
  expect(chat).not.toHaveBeenCalled();
});

it("本文追问使用服务端原文上下文，明确提示未联网", async () => {
  useArticleAskStore.setState({
    sessionId: "article",
    target,
    itemId: "a",
    messages: [],
    loading: false,
    running: false,
    loadError: null,
    webEnabled: true,
  });
  expect(await useArticleAskStore.getState().ask("总结", target)).toBe(true);
  expect(await useArticleAskStore.getState().ask("继续", target)).toBe(true);
  const [first, second] = useArticleAskStore.getState().messages;
  expect(requests.at(-1)?.body).toEqual({
    mode: "article",
    itemId: "a",
    view: "body",
    question: "继续",
    webTurn: {
      sessionId: "article",
      messageId: second.id,
      historyIds: [first.id],
    },
  });
  expect(second).toMatchObject({
    status: "done",
    webStatus: "off",
    context: { fingerprint: "current" },
  });
  expect(second.warnings.join("")).toContain("未联网");
  expect(chat).not.toHaveBeenCalled();
});

it("服务端拒绝后保留历史，不改用通用模型代理", async () => {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockResolvedValueOnce(Response.json({ guarded: true }))
      .mockResolvedValueOnce(
        Response.json({ error: "授权已变化" }, { status: 403 }),
      ),
  );
  await useAskStore.getState().ask("继续");
  expect(useAskStore.getState().messages.at(-1)).toMatchObject({
    status: "error",
    error: "授权已变化",
  });
  expect(useAskStore.getState().messages.slice(0, -1)).toEqual(previous);
  expect(chat).not.toHaveBeenCalled();
});
