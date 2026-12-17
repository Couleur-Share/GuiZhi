import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { PdfPagePanel } from "../../../src/renderer/components/library/PdfPagePanel";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";

beforeAll(async () => {
  await i18nReady;
  await changeLanguage("zh");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("区分文件页与印刷页码，诚实标注扫描页/空白页与跨页表头，支持同词多页回跳原页", async () => {
  const onOpenPage = vi.fn();
  vi.stubGlobal(
    "fetch",
    vi.fn()
      .mockResolvedValueOnce(
        Response.json({
          itemId: "pdf-1",
          updatedAt: 100,
          pdfRef: "import-abc.pdf",
          mediaUrl: "/api/media/documents/import-abc.pdf",
          pageCount: 50,
          status: "partial",
          limitations: ["检测到 1 页扫描图像页（无内嵌文字层），需要 OCR 后才能检索页内文字。"],
          pages: [
            {
              filePage: 1,
              printedPage: "i",
              kind: "text",
              excerpt: "前言索引 AnchorKeyword",
              jumpUrl: "/api/media/documents/import-abc.pdf#page=1",
            },
            {
              filePage: 4,
              printedPage: "2",
              kind: "blank",
              excerpt: "",
              jumpUrl: "/api/media/documents/import-abc.pdf#page=4",
            },
            {
              filePage: 5,
              printedPage: "3",
              kind: "scanned_image",
              excerpt: "",
              jumpUrl: "/api/media/documents/import-abc.pdf#page=5",
            },
            {
              filePage: 11,
              printedPage: "9",
              kind: "text",
              excerpt: "max_retries | 3 | 跨页续表验证项",
              tableHeader: "参数名 | 默认值 | 说明",
              continuedFromPage: 10,
              jumpUrl: "/api/media/documents/import-abc.pdf#page=11",
            },
          ],
        }),
      )
      .mockResolvedValueOnce(
        Response.json({
          total: 2,
          hits: [
            {
              itemId: "pdf-1",
              title: "手册",
              filePage: 1,
              printedPage: "i",
              kind: "text",
              snippet: "前言索引 AnchorKeyword",
              jumpUrl: "/api/media/documents/import-abc.pdf#page=1",
            },
            {
              itemId: "pdf-1",
              title: "手册",
              filePage: 50,
              printedPage: "48",
              kind: "text",
              snippet: "End appendix AnchorKeyword",
              jumpUrl: "/api/media/documents/import-abc.pdf#page=50",
            },
          ],
        }),
      ),
  );

  render(<PdfPagePanel itemId="pdf-1" onOpenPage={onOpenPage} />);
  expect(await screen.findByText(/共 50 页/)).toBeVisible();
  expect(screen.getByText(/文件第 1 页（印刷页 i）/)).toBeVisible();
  expect(screen.getAllByText(/扫描图像页/).length).toBeGreaterThanOrEqual(2);
  expect(screen.getByText(/续自第 10 页表头：参数名/)).toBeVisible();

  fireEvent.change(screen.getByRole("searchbox", { name: "在 PDF 页内搜索" }), {
    target: { value: "AnchorKeyword" },
  });
  fireEvent.click(screen.getByRole("button", { name: "页内搜索" }));
  expect(await screen.findByText("命中 2 页")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "翻回第 50 页" }));
  expect(onOpenPage).toHaveBeenCalledWith(
    "/api/media/documents/import-abc.pdf#page=50",
    50,
  );
});

it("加载失败展示错误与重试按钮，不伪装成空态", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn()
      .mockResolvedValueOnce(Response.json({ error: "磁盘读取失败" }, { status: 500 }))
      .mockResolvedValueOnce(
        Response.json({
          itemId: "pdf-enc",
          updatedAt: 1,
          pdfRef: "enc.pdf",
          mediaUrl: "/api/media/documents/enc.pdf",
          pageCount: 0,
          status: "encrypted",
          limitations: ["PDF 已加密"],
          pages: [],
        }),
      ),
  );

  render(<PdfPagePanel itemId="pdf-enc" />);
  expect(await screen.findByText("磁盘读取失败")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: /重试/ }));
  expect(await screen.findByText(/已加密 PDF/)).toBeVisible();
});
