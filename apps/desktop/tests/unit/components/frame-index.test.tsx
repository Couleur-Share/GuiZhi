import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { HybridPreview } from "../../../src/renderer/components/library/HybridPreview";
import { useKnowledgeStore } from "../../../src/renderer/stores/knowledge.store";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
const initial = useKnowledgeStore.getState();
afterEach(() => { cleanup(); vi.unstubAllGlobals(); useKnowledgeStore.setState(initial); });

const hit = { id: "v", title: "示例", matchKind: "frame", frameNoteId: "2", startMs: 1000, updatedAt: 42 };
async function search() {
  render(<HybridPreview query="蓝色" />);
  fireEvent.click(screen.getByText("混合试搜"));
  fireEvent.click(await screen.findByText("允许并试搜"));
  return screen.findByText(/回看画面/);
}

it.each([0,1000])("按命中版本定位 %i 毫秒的帧", async startMs => {
  const selectItem = vi.fn().mockResolvedValue(true);
  useKnowledgeStore.setState({ selectItem });
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({ entries: [{...hit, startMs}], total: 1 })));
  fireEvent.click(await search());
  await waitFor(() => expect(selectItem).toHaveBeenCalledWith("v", { text: "", textOffset: 0, updatedAt: 42, startMs: startMs ? 1001 : 0 }));
});

it("移除前可取消，移除后清空旧结果且不再次自动试搜", async () => {
  const request = vi.fn(async (url: string, options: RequestInit) => {
    const body = JSON.parse(String(options.body));
    if (url === "/api/ai/search") return Response.json({ entries: [hit], total: 1 });
    if (url.endsWith("/read")) return Response.json({ noteId: 2, total: 1, offset: 0, canSeek: true,
      updatedAt: 42, question: "原问题", answer: "原回答", frames: [{startMs: 1000, image: "YQ=="}] });
    return Response.json(body.action === "preview" ? { indexed: true, stamp: "preview" } : { indexed: false });
  });
  vi.stubGlobal("fetch", request);
  await search();
  fireEvent.click(screen.getByText("问答笔记"));
  fireEvent.click(await screen.findByText(/管理 .* 的画面索引/));
  fireEvent.click(await screen.findByText("取消"));
  expect(request).toHaveBeenCalledTimes(3);
  fireEvent.click(screen.getByText(/管理 .* 的画面索引/));
  fireEvent.click(await screen.findByText("确认移除索引"));
  expect(await screen.findByText("已从混合试搜移除")).toBeVisible();
  expect(JSON.parse(String(request.mock.calls.at(-1)![1].body))).toEqual({
    itemId: "v", noteId: 2, startMs: 1000, updatedAt: 42, action: "remove", stamp: "preview",
  });
  fireEvent.click(await screen.findByRole("button", { name: "关闭" }));
  expect(await screen.findByText("允许并试搜")).toBeVisible();
  expect(screen.queryByText(/回看画面/)).toBeNull();
  expect(request.mock.calls.filter(([url]) => url === "/api/ai/search")).toHaveLength(1);
});
