import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import AIPrivacySettings from "../../../src/renderer/components/settings/AIPrivacySettings";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

vi.mock("../../../src/renderer/components/ui/Toast", () => ({
  useToast: () => ({ showToast: vi.fn() }),
}));
vi.mock("../../../src/renderer/components/settings/BackgroundAISettings", () => ({
  BackgroundAISettings: () => null,
}));
vi.mock("../../../src/renderer/components/settings/VectorIndexSettings", () => ({
  VectorIndexSettings: () => null,
}));

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("明确区分项目预算、仅记用量和本机零外发口径，并展示流水任务归属与核对状态", async () => {
  vi.stubGlobal("fetch", async () =>
    Response.json({
      revision: 3,
      guarded: true,
      targets: [],
      budgets: [
        { project: "demo", daily: 100000, monthly: 500000, today: 1639, month: 1639 },
      ],
      attempts: [
        {
          id: 11,
          project: "demo",
          model: "gemini-embedding-2",
          started: 1700000000,
          attempt: 1,
          reserved: 1639,
          charged: 2,
          units: 10,
          status: "ok",
          jobId: "",
          reviewed: false,
        },
        {
          id: 12,
          project: "demo",
          model: "synthetic-wiki",
          started: 1700000100,
          attempt: 1,
          reserved: 500,
          charged: 500,
          units: 0,
          status: "unknown",
          jobId: "renderer-wiki-compile",
          reviewed: true,
        },
      ],
    }),
  );

  render(<AIPrivacySettings />);
  expect(await screen.findByText("计费与数据离机口径")).toBeVisible();
  expect(screen.getByText(/受本项目预算约束/)).toBeVisible();
  expect(screen.getByText(/仅计入调用用量统计/)).toBeVisible();
  expect(screen.getByText(/本机处理（零云端外发、零费用）/)).toBeVisible();
  expect(await screen.findByText(/混合试搜查询.*预留 \$0\.001639/)).toBeVisible();
  expect(screen.getByText(/Wiki 编译.*\(unknown\) · 已核对/)).toBeVisible();
});
