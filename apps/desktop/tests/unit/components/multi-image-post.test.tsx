import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { MultiImagePostPanel } from "../../../src/renderer/components/library/MultiImagePostPanel";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("按原帖序号稳定展示长图、重复图与逐项缺图报错，支持点回原图与离线校正", async () => {
  const onSelectImage = vi.fn();
  vi.stubGlobal(
    "fetch",
    vi.fn()
      .mockResolvedValueOnce(
        Response.json({
          itemId: "post-1",
          updatedAt: 55,
          total: 3,
          validCount: 2,
          missingCount: 1,
          duplicateCount: 1,
          longCount: 1,
          failures: ["图 #2（missing.png）：原图文件缺失或文件名不合法"],
          slots: [
            {
              ordinal: 1,
              asset: "long.png",
              mediaUrl: "/api/media/images/long.png",
              status: "ok",
              width: 600,
              height: 1800,
              isLongScreenshot: true,
              segments: 3,
              contextBefore: "/etc/nginx/conf.d/app.conf",
              ocrText: "原始 OCR",
              effectiveText: "原始 OCR",
            },
            {
              ordinal: 2,
              asset: "missing.png",
              mediaUrl: "/api/media/images/missing.png",
              status: "missing",
              error: "图 #2（missing.png）：原图文件缺失或文件名不合法",
            },
            {
              ordinal: 3,
              asset: "long.png",
              mediaUrl: "/api/media/images/long.png",
              status: "ok",
              duplicateOf: 1,
              effectiveText: "",
            },
          ],
        }),
      )
      .mockResolvedValueOnce(
        Response.json({
          ordinal: 1,
          asset: "long.png",
          text: "人工核对：proxy_read_timeout 120s",
          ocrText: "原始 OCR",
        }),
      ),
  );

  render(<MultiImagePostPanel itemId="post-1" onSelectImage={onSelectImage} />);
  expect(await screen.findByText(/共 3 张图 · 可用 2 张 · 异常 1 张 · 长图 1 张/)).toBeVisible();
  expect(screen.getByText(/长图 · 建议分 3 段审阅/)).toBeVisible();
  expect(screen.getByText(/与图 #1 共用原图/)).toBeVisible();
  expect(screen.getByRole("alert")).toHaveTextContent("图 #2（missing.png）");

  fireEvent.click(screen.getByRole("button", { name: "查看原图 #3" }));
  expect(onSelectImage).toHaveBeenCalledWith(expect.objectContaining({ ordinal: 3, asset: "long.png" }));

  fireEvent.click(screen.getByRole("button", { name: "校正图 #1" }));
  fireEvent.change(screen.getByRole("textbox", { name: "校正图 #1" }), {
    target: { value: "人工核对：proxy_read_timeout 120s" },
  });
  fireEvent.click(screen.getByRole("button", { name: "保存校正" }));
  await waitFor(() => expect(screen.queryByRole("textbox")).toBeNull());
  expect(screen.getByText("人工核对：proxy_read_timeout 120s")).toBeVisible();
});
