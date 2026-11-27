import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { installWindowMocks } from "../../helpers/window";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import {
  USER_NOTE_SAVE_DEBOUNCE_MS,
  UserNoteCard,
} from "../../../src/renderer/components/library/UserNoteCard";
import { useKnowledgeStore } from "../../../src/renderer/stores/knowledge.store";
import { useOperationErrorStore } from "../../../src/renderer/stores/operation-error.store";

function makeItem(patch: Partial<KnowledgeItem> = {}): KnowledgeItem {
  return {
    id: "item-1",
    title: "标题",
    content: "正文",
    summary: null,
    transcript: null,
    itemType: "webpage",
    status: "active",
    collectionId: null,
    isFavorite: false,
    isPinned: false,
    sourceUri: "https://example.com/a",
    userNote: "",
    sourceOrigin: "capture",
    deletedAt: null,
    createdAt: 0,
    updatedAt: 0,
    tags: [],
    ...patch,
  };
}

let update: ReturnType<typeof vi.fn>;

describe("详情页个人批注卡片", () => {
  beforeAll(async () => {
    await i18nReady;
    await changeLanguage("zh");
  });

  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(console, "error").mockImplementation(() => {});
    useOperationErrorStore.setState({ latest: null });
    update = vi.fn(async (_id: string, patch: { userNote?: string }) =>
      makeItem({ userNote: patch.userNote }),
    );
    installWindowMocks({ api: { knowledge: { update }, log: { appError: vi.fn() } } });
    useKnowledgeStore.setState({ entries: [], selectedId: null, selectedItem: null });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("按来源与批注显示信源徽标", () => {
    const { rerender } = render(<UserNoteCard item={makeItem()} />);
    expect(screen.getByTestId("source-origin-badge")).toHaveTextContent("外部剪藏");

    rerender(<UserNoteCard item={makeItem({ userNote: "值得复盘" })} />);
    expect(screen.getByTestId("source-origin-badge")).toHaveTextContent("含批注资料");

    rerender(<UserNoteCard item={makeItem({ sourceOrigin: "manual" })} />);
    expect(screen.getByTestId("source-origin-badge")).toHaveTextContent("个人记录");
  });

  it("来源未知时不显示徽标", () => {
    render(<UserNoteCard item={makeItem({ sourceOrigin: undefined })} />);
    expect(screen.queryByTestId("source-origin-badge")).not.toBeInTheDocument();
  });

  it("停止输入后防抖保存：连续输入只落一次，且把结果写回 store", async () => {
    useKnowledgeStore.setState({ selectedId: "item-1", selectedItem: makeItem() });
    render(<UserNoteCard item={makeItem()} />);
    const input = screen.getByTestId("user-note-input");

    fireEvent.change(input, { target: { value: "核" } });
    await vi.advanceTimersByTimeAsync(USER_NOTE_SAVE_DEBOUNCE_MS - 100);
    fireEvent.change(input, { target: { value: "核心结论" } });
    await vi.advanceTimersByTimeAsync(USER_NOTE_SAVE_DEBOUNCE_MS - 100);
    expect(update).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(200);
    expect(update).toHaveBeenCalledTimes(1);
    expect(update).toHaveBeenCalledWith("item-1", { userNote: "核心结论" });
    expect(useKnowledgeStore.getState().selectedItem?.userNote).toBe("核心结论");
    expect(screen.getByRole("status")).toHaveTextContent("已保存");
  });

  it("失焦立即保存，没改动时不发请求", async () => {
    render(<UserNoteCard item={makeItem({ userNote: "旧批注" })} />);
    const input = screen.getByTestId("user-note-input");

    fireEvent.blur(input);
    await vi.advanceTimersByTimeAsync(0);
    expect(update).not.toHaveBeenCalled();

    fireEvent.change(input, { target: { value: "新批注" } });
    fireEvent.blur(input);
    await vi.advanceTimersByTimeAsync(0);
    expect(update).toHaveBeenCalledWith("item-1", { userNote: "新批注" });
  });

  it("允许清空批注（空串也是合法的保存值）", async () => {
    render(<UserNoteCard item={makeItem({ userNote: "旧批注" })} />);
    fireEvent.change(screen.getByTestId("user-note-input"), { target: { value: "" } });
    fireEvent.blur(screen.getByTestId("user-note-input"));
    await vi.advanceTimersByTimeAsync(0);
    expect(update).toHaveBeenCalledWith("item-1", { userNote: "" });
  });

  it("保存失败：原因进错误通道（toast 的详情），卡片保留内容并可重试", async () => {
    update.mockRejectedValueOnce(new Error("SQLITE_BUSY: database is locked"));
    render(<UserNoteCard item={makeItem()} />);
    const input = screen.getByTestId("user-note-input");

    fireEvent.change(input, { target: { value: "我的想法" } });
    fireEvent.blur(input);
    await vi.advanceTimersByTimeAsync(0);

    expect(useOperationErrorStore.getState().latest).toMatchObject({
      actionKey: "library.actionSaveUserNote",
      message: "SQLITE_BUSY: database is locked",
    });
    expect(screen.getByRole("alert")).toHaveTextContent("保存失败");
    expect(input).toHaveValue("我的想法");

    await act(async () => {
      fireEvent.click(screen.getByTestId("user-note-retry"));
    });
    expect(update).toHaveBeenCalledTimes(2);
    expect(update).toHaveBeenLastCalledWith("item-1", { userNote: "我的想法" });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("已保存");
  });

  it("条目不存在（update 返回 null）同样按失败处理，不会误报已保存", async () => {
    update.mockResolvedValueOnce(null);
    render(<UserNoteCard item={makeItem()} />);
    fireEvent.change(screen.getByTestId("user-note-input"), { target: { value: "x" } });
    fireEvent.blur(screen.getByTestId("user-note-input"));
    await vi.advanceTimersByTimeAsync(0);
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(useOperationErrorStore.getState().latest?.message).toContain("条目不存在");
  });

  it("保存途中又有输入：本轮结束后接着保存最新内容", async () => {
    let release!: () => void;
    update.mockImplementationOnce(
      (_id: string, patch: { userNote?: string }) =>
        new Promise((resolve) => {
          release = () => resolve(makeItem({ userNote: patch.userNote }));
        }),
    );
    render(<UserNoteCard item={makeItem()} />);
    const input = screen.getByTestId("user-note-input");

    fireEvent.change(input, { target: { value: "第一版" } });
    fireEvent.blur(input);
    await vi.advanceTimersByTimeAsync(0);
    fireEvent.change(input, { target: { value: "第二版" } });

    await act(async () => release());
    await vi.advanceTimersByTimeAsync(0);
    expect(update.mock.calls.map((call) => call[1])).toEqual([
      { userNote: "第一版" },
      { userNote: "第二版" },
    ]);
  });

  it("卸载（切走条目）时把没存的批注存掉", async () => {
    const { unmount } = render(<UserNoteCard item={makeItem()} />);
    fireEvent.change(screen.getByTestId("user-note-input"), { target: { value: "切走前的想法" } });
    unmount();
    await vi.advanceTimersByTimeAsync(0);
    expect(update).toHaveBeenCalledWith("item-1", { userNote: "切走前的想法" });
  });

  it("回收站条目只读", () => {
    render(<UserNoteCard item={makeItem({ userNote: "批注" })} readOnly />);
    expect(screen.getByTestId("user-note-input")).toHaveAttribute("readonly");
  });

  it("外部改动（Agent 整理）会同步进来，但不覆盖未保存的本地输入", () => {
    const { rerender } = render(<UserNoteCard item={makeItem({ userNote: "旧" })} />);
    rerender(<UserNoteCard item={makeItem({ userNote: "Agent 写的" })} />);
    expect(screen.getByTestId("user-note-input")).toHaveValue("Agent 写的");

    fireEvent.change(screen.getByTestId("user-note-input"), { target: { value: "我正在写" } });
    rerender(<UserNoteCard item={makeItem({ userNote: "又被外部改了" })} />);
    expect(screen.getByTestId("user-note-input")).toHaveValue("我正在写");
  });
});
