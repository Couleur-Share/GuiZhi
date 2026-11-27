import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { installWindowMocks } from "../../helpers/window";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { SmartViewsSection } from "../../../src/renderer/components/library/SmartViewsSection";
import { LibraryScopeTabs } from "../../../src/renderer/components/library/LibraryScopeTabs";
import { useKnowledgeStore } from "../../../src/renderer/stores/knowledge.store";
import {
  createSavedLibraryView,
  readSavedLibraryViews,
  writeSavedLibraryViews,
} from "../../../src/renderer/components/library/saved-library-views";

let list: ReturnType<typeof vi.fn>;

const lastQuery = () => list.mock.calls[list.mock.calls.length - 1][0];

describe("待消化剪藏快捷视图", () => {
  beforeAll(async () => {
    await i18nReady;
    await changeLanguage("zh");
  });

  beforeEach(() => {
    localStorage.clear();
    list = vi.fn().mockResolvedValue({ entries: [], total: 0 });
    installWindowMocks({
      api: { knowledge: { list, counts: vi.fn().mockResolvedValue(null) } },
    });
    useKnowledgeStore.setState({
      scope: "favorites",
      collectionId: "col-1",
      tagId: "tag-1",
      platform: "douyin",
      staleUnreviewed: false,
      searchQuery: "",
      page: 1,
      pageCursors: { 1: null },
      selectedId: null,
      selectedItem: null,
    });
  });

  it("点侧栏「待消化剪藏」：回到全部范围、清掉其余条件，并带 staleUnreviewed 查询", async () => {
    const user = userEvent.setup();
    render(<SmartViewsSection />);

    await user.click(screen.getByRole("button", { name: "待消化剪藏" }));

    const state = useKnowledgeStore.getState();
    expect(state).toMatchObject({
      staleUnreviewed: true,
      scope: "all",
      collectionId: null,
      tagId: null,
      platform: null,
    });
    await vi.waitFor(() => expect(list).toHaveBeenCalled());
    expect(lastQuery()).toMatchObject({ scope: "all", staleUnreviewed: true });
    expect(screen.getByRole("button", { name: "待消化剪藏" })).toHaveAttribute("aria-pressed", "true");
  });

  it("再点一次关闭，查询不再携带该条件", async () => {
    const user = userEvent.setup();
    render(<SmartViewsSection />);
    await user.click(screen.getByRole("button", { name: "待消化剪藏" }));
    await user.click(screen.getByRole("button", { name: "待消化剪藏" }));

    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(false);
    await vi.waitFor(() => expect(lastQuery()).not.toHaveProperty("staleUnreviewed"));
  });

  it("切换范围 / 知识库会让它失效；只叠加标签或平台则保留", async () => {
    useKnowledgeStore.getState().setStaleUnreviewed(true);

    useKnowledgeStore.getState().selectTag("tag-9");
    await vi.waitFor(() => expect(useKnowledgeStore.getState().tagId).toBe("tag-9"));
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(true);

    useKnowledgeStore.getState().selectPlatform("bilibili");
    await vi.waitFor(() => expect(useKnowledgeStore.getState().platform).toBe("bilibili"));
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(true);

    useKnowledgeStore.getState().selectCollection("col-2");
    await vi.waitFor(() => expect(useKnowledgeStore.getState().collectionId).toBe("col-2"));
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(false);

    useKnowledgeStore.getState().setStaleUnreviewed(true);
    useKnowledgeStore.getState().setScope("archived");
    await vi.waitFor(() => expect(useKnowledgeStore.getState().scope).toBe("archived"));
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(false);
  });

  it("开启时「全部」范围页签不再高亮，高亮落在待消化剪藏行上", async () => {
    useKnowledgeStore.setState({ scope: "all", collectionId: null, tagId: null, platform: null });
    const { rerender } = render(<LibraryScopeTabs />);
    expect(screen.getByRole("button", { name: /全部/ })).toHaveAttribute("aria-pressed", "true");

    await act(async () => {
      useKnowledgeStore.getState().setStaleUnreviewed(true);
    });
    rerender(<LibraryScopeTabs />);
    expect(screen.getByRole("button", { name: /全部/ })).toHaveAttribute("aria-pressed", "false");
  });

  it("智能视图能保存并恢复待消化剪藏条件", async () => {
    useKnowledgeStore.getState().setStaleUnreviewed(true);
    const view = createSavedLibraryView("每月清理", {
      scope: "all",
      collectionId: null,
      tagId: null,
      platform: null,
      staleUnreviewed: true,
    });
    writeSavedLibraryViews([view!]);
    expect(readSavedLibraryViews()[0]).toMatchObject({ name: "每月清理", staleUnreviewed: true });

    useKnowledgeStore.getState().setScope("favorites");
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(false);

    useKnowledgeStore.getState().applyFacetFilters(readSavedLibraryViews()[0]);
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(true);
  });

  it("没有该条件的旧智能视图恢复时关闭它", async () => {
    useKnowledgeStore.getState().setStaleUnreviewed(true);
    useKnowledgeStore.getState().applyFacetFilters({
      scope: "favorites",
      collectionId: null,
      tagId: null,
      platform: null,
    });
    expect(useKnowledgeStore.getState().staleUnreviewed).toBe(false);
  });
});
