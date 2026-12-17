import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ExternalLinkIcon, FileTextIcon, SearchIcon } from "lucide-react";
import { translate } from "../../i18n";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";

export type PdfPageSummary = {
  filePage: number;
  printedPage: string;
  kind: "text" | "scanned_ocr" | "scanned_image" | "blank" | "unsupported_encoding";
  excerpt: string;
  tableHeader?: string;
  continuedFromPage?: number;
  jumpUrl: string;
};

export type PdfDocumentOverview = {
  itemId: string;
  updatedAt: number;
  pdfRef: string;
  mediaUrl: string;
  pageCount: number;
  status: "ok" | "partial" | "scanned_only" | "encrypted" | "corrupted";
  limitations: string[];
  pages: PdfPageSummary[];
};

export type PdfSearchHit = {
  itemId: string;
  title: string;
  filePage: number;
  printedPage: string;
  kind: string;
  snippet: string;
  tableHeader?: string;
  continuedFromPage?: number;
  jumpUrl: string;
};

function pdfStatusLabel(status: PdfDocumentOverview["status"]): string {
  switch (status) {
    case "ok":
      return translate("library.pdfStatusOk", "本机已解析全部文字页");
    case "partial":
      return translate("library.pdfStatusPartial", "部分页面可检索（含扫描页或未支持编码）");
    case "scanned_only":
      return translate("library.pdfStatusScannedOnly", "纯扫描图像 PDF（需 OCR，未提取文字）");
    case "encrypted":
      return translate("library.pdfStatusEncrypted", "已加密 PDF（未解锁，未直传云端）");
    case "corrupted":
      return translate("library.pdfStatusCorrupted", "PDF 文件损坏或格式无效");
  }
}

function pdfPageKindLabel(kind: PdfPageSummary["kind"]): string {
  switch (kind) {
    case "text":
      return translate("library.pdfKindText", "文字页");
    case "scanned_ocr":
      return translate("library.pdfKindScannedOcr", "扫描页 · 本机 OCR");
    case "scanned_image":
      return translate("library.pdfKindScannedImage", "扫描图像页");
    case "blank":
      return translate("library.pdfKindBlank", "空白页");
    case "unsupported_encoding":
      return translate("library.pdfKindUnsupported", "未支持编码");
  }
}

export function formatPdfPageLabel(filePage: number, printedPage: string): string {
  if (printedPage && printedPage !== String(filePage)) {
    return translate("library.pdfFileAndPrintedPage", "文件第 {{filePage}} 页（印刷页 {{printedPage}}）", {
      filePage,
      printedPage,
    });
  }
  return translate("library.pdfFilePageOnly", "第 {{filePage}} 页", { filePage });
}

export function PdfPagePanel({
  itemId,
  onOpenPage,
}: {
  itemId: string;
  onOpenPage?: (jumpUrl: string, filePage: number) => void;
}) {
  const { t } = useTranslation();
  const [data, setData] = useState<PdfDocumentOverview>();
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [query, setQuery] = useState("");
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState("");
  const [hits, setHits] = useState<PdfSearchHit[] | null>(null);

  useEffect(() => {
    let active = true;
    setLoadError("");
    setData(undefined);
    setHits(null);
    void fetch("/api/pdf/pages", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ itemId }),
    })
      .then(async (res) => {
        const body = await res.json();
        if (!res.ok) throw new Error(body.error || "读取 PDF 索引失败");
        return body as PdfDocumentOverview;
      })
      .then((overview) => {
        if (active) setData(overview);
      })
      .catch((error: Error) => {
        if (!active) return;
        setLoadError(error.message);
        reportOperationError("library.pdfPages", translate("library.pdfPagesLoadAction", "读取 PDF 页级索引"), error);
      });
    return () => {
      active = false;
    };
  }, [itemId, reload]);

  async function runSearch(e: React.FormEvent) {
    e.preventDefault();
    const trimmed = query.trim();
    if (!trimmed) {
      setHits(null);
      setSearchError("");
      return;
    }
    setSearching(true);
    setSearchError("");
    try {
      const res = await fetch("/api/pdf/search", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ itemId, query: trimmed }),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error || "PDF 搜索失败");
      setHits(body.hits ?? []);
    } catch (error) {
      const msg = error instanceof Error ? error.message : String(error);
      setSearchError(msg);
      reportOperationError("library.pdfSearch", translate("library.pdfSearchAction", "PDF 页内搜索"), error);
    } finally {
      setSearching(false);
    }
  }

  if (loadError) {
    return (
      <LoadErrorState
        message={loadError}
        onRetry={() => setReload((n) => n + 1)}
      />
    );
  }
  if (!data) {
    return (
      <p role="status" className="py-2 text-xs text-muted-foreground">
        {t("library.pdfLoading", "正在读取 PDF 原件页级索引…")}
      </p>
    );
  }

  function jumpLink(jumpUrl: string, filePage: number, label: string) {
    if (onOpenPage) {
      return (
        <button
          type="button"
          onClick={() => onOpenPage(jumpUrl, filePage)}
          className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline"
        >
          {label}
          <ExternalLinkIcon className="h-3 w-3" aria-hidden="true" />
        </button>
      );
    }
    return (
      <a
        href={jumpUrl}
        target="_blank"
        rel="noopener noreferrer"
        className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline"
      >
        {label}
        <ExternalLinkIcon className="h-3 w-3" aria-hidden="true" />
      </a>
    );
  }

  return (
    <section
      aria-label={t("library.pdfRegionLabel", "PDF 原件与页级定位")}
      className="space-y-3 rounded-lg border border-border bg-muted/20 p-3 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 font-medium">
          <FileTextIcon className="h-4 w-4 text-primary" aria-hidden="true" />
          <span>{pdfStatusLabel(data.status)}</span>
          <span className="text-muted-foreground">
            {t("library.pdfTotalPages", "· 共 {{count}} 页", { count: data.pageCount })}
          </span>
        </div>
        {jumpLink(data.mediaUrl, 1, t("library.pdfOpenOriginal", "打开原件"))}
      </div>

      {data.limitations.length > 0 && (
        <ul role="status" className="list-disc space-y-1 pl-4 text-amber-700 dark:text-amber-400">
          {data.limitations.map((lim, i) => (
            <li key={i}>{lim}</li>
          ))}
        </ul>
      )}

      {data.pages.length > 0 && (
        <form onSubmit={(e) => void runSearch(e)} className="flex gap-2">
          <input
            type="search"
            aria-label={t("library.pdfSearchInputLabel", "在 PDF 页内搜索")}
            placeholder={t("library.pdfSearchPlaceholder", "搜索正文或跨页表格关键词…")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="min-w-0 flex-1 rounded-md border border-border bg-background px-2.5 py-1.5 text-xs"
          />
          <button
            type="submit"
            disabled={searching}
            className="inline-flex items-center gap-1 rounded-md bg-primary px-3 py-1.5 font-medium text-primary-foreground disabled:opacity-50"
          >
            <SearchIcon className="h-3.5 w-3.5" aria-hidden="true" />
            {searching
              ? t("library.pdfSearching", "检索中…")
              : t("library.pdfSearchSubmit", "页内搜索")}
          </button>
        </form>
      )}

      {searchError && (
        <p role="alert" className="text-destructive">
          {searchError}
        </p>
      )}

      {hits !== null ? (
        <div className="space-y-2">
          <p className="text-muted-foreground">
            {t("library.pdfSearchHitCount", "命中 {{count}} 页", { count: hits.length })}
          </p>
          {hits.length === 0 ? (
            <p className="text-muted-foreground">
              {t("library.pdfSearchNoHits", "未在已解析的文字页中找到匹配内容。")}
            </p>
          ) : (
            <ol className="divide-y divide-border">
              {hits.map((hit) => (
                <li key={`${hit.itemId}-${hit.filePage}`} className="space-y-1 py-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium">
                      {formatPdfPageLabel(hit.filePage, hit.printedPage)}
                    </span>
                    {jumpLink(
                      hit.jumpUrl,
                      hit.filePage,
                      t("library.pdfJumpBackPage", "翻回第 {{page}} 页", {
                        page: hit.filePage,
                      }),
                    )}
                  </div>
                  {hit.tableHeader && hit.continuedFromPage ? (
                    <p className="text-muted-foreground">
                      {t(
                        "library.pdfTableContinuedFromFilePage",
                        "续自文件第 {{page}} 页表头：{{header}}",
                        { page: hit.continuedFromPage, header: hit.tableHeader },
                      )}
                    </p>
                  ) : null}
                  <p className="line-clamp-2 text-muted-foreground">{hit.snippet}</p>
                </li>
              ))}
            </ol>
          )}
        </div>
      ) : (
        data.pages.length > 0 && (
          <ol className="max-h-56 divide-y divide-border overflow-y-auto">
            {data.pages.map((page) => (
              <li key={page.filePage} className="space-y-0.5 py-1.5">
                <div className="flex items-center justify-between gap-2">
                  <span>
                    <strong>{formatPdfPageLabel(page.filePage, page.printedPage)}</strong> ·{" "}
                    {pdfPageKindLabel(page.kind)}
                  </span>
                  {jumpLink(
                    page.jumpUrl,
                    page.filePage,
                    t("library.pdfLocatePage", "定位 #page={{page}}", {
                      page: page.filePage,
                    }),
                  )}
                </div>
                {page.tableHeader && page.continuedFromPage ? (
                  <p className="text-muted-foreground">
                    {t(
                      "library.pdfTableContinuedFromPage",
                      "续自第 {{page}} 页表头：{{header}}",
                      { page: page.continuedFromPage, header: page.tableHeader },
                    )}
                  </p>
                ) : null}
                {page.excerpt && (
                  <p className="line-clamp-1 text-muted-foreground">{page.excerpt}</p>
                )}
              </li>
            ))}
          </ol>
        )
      )}
    </section>
  );
}
