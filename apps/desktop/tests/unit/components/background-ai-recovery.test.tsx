import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { BackgroundAISettings } from "../../../src/renderer/components/settings/BackgroundAISettings";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

vi.mock("../../../src/renderer/components/ui/Toast", () => ({
  useToast: () => ({ showToast: vi.fn() }),
}));

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});
afterEach(() => {
  vi.unstubAllGlobals();
});

const id = "renderer-semantic-index";
const wikiID = "renderer-wiki-compile";
function setup(job: object, wikiJob?: object) {
  const requests: object[] = [];
  const refresh = vi.fn();
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    requests.push(JSON.parse(String(init.body)));
    return Response.json({
      options: {
        project: "fake",
        native: true,
        wiki: !!wikiJob,
        images: false,
        notes: false,
        inputRate: 1,
        outputRate: 2,
      },
      embedding: "gemini-embedding-2",
      nativeReady: true,
      wiki: "fake-chat",
      wikiHost: "example.invalid",
      wikiReady: !!wikiJob,
      missing: [],
      jobs: { [id]: job, [wikiID]: wikiJob },
    });
  });
  render(
    <BackgroundAISettings projects={["fake"]} revision={1} refresh={refresh} />,
  );
  return { requests, refresh };
}

it("逐条展示待核对费用，取消不重发，明确确认后携带本次核对标识", async () => {
  const { requests, refresh } = setup({
    state: "paused",
    failed: true,
    reviewToken: "fake-review",
    review: [
      {
        id: 8,
        started: 100,
        project: "old",
        model: "fake-model",
        charged: 1639,
        status: "pending",
      },
      {
        id: 9,
        started: 101,
        project: "fake",
        model: "synthetic",
        charged: 8,
        status: "unknown",
      },
    ],
  });
  const resume = await screen.findByRole("button", { name: "核对费用并恢复" });
  fireEvent.click(resume);
  const dialog = within(screen.getByRole("alertdialog"));
  expect(dialog.getByText(/可能重复计费/)).toBeTruthy();
  expect(
    dialog.getByText(/#8 .*old · fake-model · \$0\.001639 · pending/),
  ).toBeTruthy();
  expect(
    dialog.getByText(/#9 .*fake · synthetic · \$0\.000008 · unknown/),
  ).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: "取消" }));
  expect(requests).toEqual([{ action: "list" }]);
  fireEvent.click(resume);
  fireEvent.click(screen.getByRole("button", { name: "已核对，继续执行" }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(requests).toEqual([
    { action: "list" },
    { action: "run", id, reviewToken: "fake-review" },
  ]);
});

it("Wiki 清楚区分恢复排期和中断分块，核对标识不传给向量任务", async () => {
  const { requests, refresh } = setup(
    { state: "scheduled", failed: false },
    {
      state: "paused",
      reviewToken: "fake-wiki",
      review: [
        {
          id: 10,
          started: 100,
          project: "fake",
          model: "fake-chat",
          charged: 12,
          status: "received",
        },
      ],
    },
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "核对费用并恢复" }),
  );
  expect(screen.getByText(/已中断的分块不会自动重跑/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fireEvent.click(screen.getByRole("button", { name: "立即执行" }));
  const dialog = within(screen.getByRole("alertdialog"));
  expect(dialog.queryByText(/可能重复计费/)).toBeNull();
  fireEvent.click(dialog.getByRole("button", { name: "立即执行" }));
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(requests).toEqual([{ action: "list" }, { action: "run", id }]);
});

it("普通任务仍按原协议执行", async () => {
  const { requests, refresh } = setup({ state: "scheduled", failed: false });
  fireEvent.click(await screen.findByRole("button", { name: "立即执行" }));
  fireEvent.click(
    within(screen.getByRole("alertdialog")).getByRole("button", {
      name: "立即执行",
    }),
  );
  await waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  expect(requests).toEqual([{ action: "list" }, { action: "run", id }]);
});
