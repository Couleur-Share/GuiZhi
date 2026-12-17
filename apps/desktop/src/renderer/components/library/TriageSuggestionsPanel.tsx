import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { GitCompareArrowsIcon, SparklesIcon } from "lucide-react";
import { translate } from "../../i18n";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";

export type TriageCandidate = {
  kind: "same_url" | "same_content_diff_title" | "similar_version_diff";
  approximate: boolean;
  itemId: string;
  itemUpdatedAt: number;
  targetId: string;
  targetTitle: string;
  targetUpdatedAt: number;
  score: number;
  reason: string;
  differences?: string[];
  compareIds: [string, string];
};

export type TriageTaxonomySuggestion = {
  kind: "collection" | "tag";
  targetId: string;
  targetName: string;
  confidence: "high" | "low";
  reason: string;
};

export type TriageItemReport = {
  itemId: string;
  title: string;
  updatedAt: number;
  collectionId?: string;
  candidates: TriageCandidate[];
  suggestedCollection?: TriageTaxonomySuggestion;
  suggestedTags: TriageTaxonomySuggestion[];
};

export type TriageBatchResult = {
  ok: boolean;
  total: number;
  succeeded: number;
  failed: number;
  results: { itemId: string; ok: boolean; error?: string }[];
};

export function TriageSuggestionsPanel({
  itemId,
  onCompare,
  onApplied,
}: {
  itemId?: string;
  onCompare?: (ids: [string, string]) => void;
  onApplied?: () => void;
}) {
  const { t } = useTranslation();
  const [items, setItems] = useState<TriageItemReport[]>();
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [busy, setBusy] = useState(false);
  const [batchSummary, setBatchSummary] = useState<TriageBatchResult | null>(null);

  useEffect(() => {
    let active = true;
    setLoadError("");
    setItems(undefined);
    void fetch("/api/triage/suggestions", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(itemId ? { itemId } : {}),
    })
      .then(async (res) => {
        const body = await res.json();
        if (!res.ok) throw new Error(body.error || "读取本地整理建议失败");
        return (body.items ?? []) as TriageItemReport[];
      })
      .then((list) => {
        if (active) setItems(list);
      })
      .catch((error: Error) => {
        if (!active) return;
        setLoadError(error.message);
        reportOperationError("library.triage", translate("library.triageLoadAction", "本地整理建议"), error);
      });
    return () => {
      active = false;
    };
  }, [itemId, reload]);

  async function dismiss(
    kind: string,
    sourceId: string,
    targetId: string,
    itemUpdatedAt: number,
    targetUpdatedAt: number,
  ) {
    setBusy(true);
    try {
      const res = await fetch("/api/triage/dismiss", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          kind,
          itemId: sourceId,
          targetId,
          itemUpdatedAt,
          targetUpdatedAt,
        }),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error || "忽略建议失败");
      if (body.succeeded > 0) {
        onApplied?.();
      }
      setReload((n) => n + 1);
    } catch (error) {
      reportOperationError("library.triageDismiss", translate("library.triageDismissAction", "忽略整理建议"), error);
    } finally {
      setBusy(false);
    }
  }

  async function applyBatch(reports: TriageItemReport[]) {
    const actions = reports
      .filter((r) => r.suggestedCollection || r.suggestedTags.length > 0)
      .map((r) => ({
        itemId: r.itemId,
        expectedUpdatedAt: r.updatedAt,
        collectionId: r.suggestedCollection?.targetId,
        addTagIds: r.suggestedTags.map((t) => t.targetId),
      }));
    if (!actions.length) return;
    setBusy(true);
    setBatchSummary(null);
    try {
      const res = await fetch("/api/triage/apply", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ actions }),
      });
      const body = (await res.json()) as TriageBatchResult & { error?: string };
      if (!res.ok) throw new Error(body.error || "批量采纳失败");
      setBatchSummary(body);
      if (!body.ok) {
        const failedLines = body.results
          .filter((r) => !r.ok)
          .map((r) => `${r.itemId}：${r.error || translate("library.triageItemFailed", "失败")}`);
        reportOperationError(
          "library.triageApply",
          translate(
            "library.triageApplyPartialSummary",
            "整理建议采纳：成功 {{succeeded}} 条，失败 {{failed}} 条",
            { succeeded: body.succeeded, failed: body.failed },
          ),
          failedLines.join("\n"),
        );
      }
      if (body.succeeded > 0) {
        onApplied?.();
      }
      setReload((n) => n + 1);
    } catch (error) {
      reportOperationError("library.triageApply", translate("library.triageApplyAction", "采纳整理建议"), error);
    } finally {
      setBusy(false);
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
  if (!items) {
    return (
      <p role="status" className="py-2 text-xs text-muted-foreground">
        {t("library.triageLoading", "正在基于本地证据核对重复与归类建议…")}
      </p>
    );
  }
  const batchSummaryBlock = batchSummary ? (
    <div
      role={batchSummary.ok ? "status" : "alert"}
      className="space-y-1 rounded-md border border-border bg-background p-2"
    >
      <p className="font-medium">
        {t(
          "library.triageBatchSummary",
          "已处理 {{total}} 条 · 成功 {{succeeded}} 条 · 失败 {{failed}} 条",
          {
            total: batchSummary.total,
            succeeded: batchSummary.succeeded,
            failed: batchSummary.failed,
          },
        )}
      </p>
      {batchSummary.results
        .filter((r) => !r.ok)
        .map((r) => (
          <p key={r.itemId} className="select-text text-destructive">
            {r.itemId}：{r.error}
          </p>
        ))}
    </div>
  ) : null;

  if (items.length === 0) {
    return (
      <div className="space-y-2">
        {batchSummaryBlock}
        <p role="status" className="py-2 text-xs text-muted-foreground">
          {t("library.triageEmpty", "当前没有需要人工确认的本地整理建议。")}
        </p>
      </div>
    );
  }

  const actionable = items.filter(
    (r) => r.suggestedCollection || r.suggestedTags.length > 0,
  );

  return (
    <section
      aria-label={t("library.triageRegionLabel", "人工确认的本地整理建议")}
      className="space-y-3 rounded-lg border border-border bg-muted/20 p-3 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 font-medium">
          <SparklesIcon className="h-4 w-4 text-primary" aria-hidden="true" />
          {t(
            "library.triageBanner",
            "仅基于本地证据的整理建议（不自动删改或合并）",
          )}
        </span>
        {actionable.length > 0 && (
          <button
            type="button"
            disabled={busy}
            onClick={() => void applyBatch(actionable)}
            className="rounded-md bg-primary px-2.5 py-1 font-medium text-primary-foreground disabled:opacity-50"
          >
            {t("library.triageApplyAll", "确认采纳 {{count}} 条归类建议", {
              count: actionable.length,
            })}
          </button>
        )}
      </div>

      {batchSummaryBlock}

      <ul className="divide-y divide-border">
        {items.map((rep) => (
          <li key={rep.itemId} className="space-y-2 py-2.5">
            <p className="font-semibold">{rep.title}</p>

            {rep.candidates.map((cand) => (
              <div
                key={`${cand.kind}-${cand.targetId}`}
                className="space-y-1 rounded-md border border-border bg-background p-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span>
                    {t("library.triageCompareTarget", "对比对象：")}
                    <strong>{cand.targetTitle}</strong>
                    {cand.approximate && (
                      <span className="ml-1.5 rounded bg-amber-500/15 px-1.5 py-0.5 text-amber-700 dark:text-amber-400">
                        {t("library.triageApproxBadge", "近似不等于重复")}
                      </span>
                    )}
                  </span>
                  <div className="flex items-center gap-2">
                    {onCompare && (
                      <button
                        type="button"
                        onClick={() => onCompare(cand.compareIds)}
                        className="inline-flex items-center gap-1 font-medium text-primary hover:underline"
                      >
                        <GitCompareArrowsIcon className="h-3.5 w-3.5" aria-hidden="true" />
                        {t("library.triageCompareTwo", "对比两篇")}
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() =>
                        void dismiss(
                          cand.kind,
                          cand.itemId,
                          cand.targetId,
                          cand.itemUpdatedAt,
                          cand.targetUpdatedAt,
                        )
                      }
                      className="text-muted-foreground hover:text-foreground"
                    >
                      {t("library.triageDismiss", "忽略")}
                    </button>
                  </div>
                </div>
                <p className="text-muted-foreground">{cand.reason}</p>
                {cand.differences?.map((d, i) => (
                  <p key={i} className="text-muted-foreground">
                    · {d}
                  </p>
                ))}
              </div>
            ))}

            {(rep.suggestedCollection || rep.suggestedTags.length > 0) && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-muted/40 p-2">
                <div className="space-y-0.5">
                  {rep.suggestedCollection && (
                    <p>
                      {t("library.triageSuggestedCollection", "建议合集：")}
                      <strong>{rep.suggestedCollection.targetName}</strong>（
                      {rep.suggestedCollection.reason}）
                    </p>
                  )}
                  {rep.suggestedTags.length > 0 && (
                    <p>
                      {t("library.triageSuggestedTags", "建议存量标签：")}
                      <strong>
                        {rep.suggestedTags.map((tag) => tag.targetName).join("、")}
                      </strong>
                    </p>
                  )}
                </div>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => void applyBatch([rep])}
                  className="rounded border border-primary px-2 py-1 font-medium text-primary hover:bg-primary/10"
                >
                  {t("library.triageApplyOne", "采纳此条")}
                </button>
              </div>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
