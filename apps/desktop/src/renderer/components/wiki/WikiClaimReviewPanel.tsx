import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangleIcon, ShieldAlertIcon } from "lucide-react";
import { translate } from "../../i18n";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";

export type WikiClaimEntry = {
  itemId: string;
  title: string;
  authority: "human_correction" | "source";
  authorityRank: number;
  sourceTier: string;
  value: string;
  quote: string;
  version?: string;
  date?: string;
  condition?: string;
  updatedAt: number;
};

export type WikiClaimComparison = {
  field: string;
  conflictKind: "numeric_or_value_conflict" | "freshness_or_version_diff";
  autoDecided: boolean;
  guidance: string;
  entries: WikiClaimEntry[];
};

export type WikiWordingNote = {
  itemId: string;
  title: string;
  quotes: string[];
  message: string;
};

export type WikiConflictBrief = {
  page: {
    id: string;
    title: string;
    updatedAt: number;
    mixedLocal: boolean;
    needsReview: boolean;
    reviewReasons?: string[];
    autoDecided: boolean;
  };
  claims: WikiClaimComparison[];
  wordingOnly: WikiWordingNote[];
};

export function WikiClaimReviewPanel({
  pageId,
  updatedAt,
  onOpenSource,
}: {
  pageId: string;
  updatedAt: number;
  onOpenSource?: (itemId: string) => void;
}) {
  const { t } = useTranslation();
  const [brief, setBrief] = useState<WikiConflictBrief>();
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);

  useEffect(() => {
    let active = true;
    setLoadError("");
    setBrief(undefined);
    void fetch("/api/wiki/conflict-brief", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ pageId }),
    })
      .then(async (res) => {
        const body = await res.json();
        if (!res.ok) throw new Error(body.error || "读取 Wiki 结论对照失败");
        return body as WikiConflictBrief;
      })
      .then((data) => {
        if (active) setBrief(data);
      })
      .catch((error: Error) => {
        if (!active) return;
        setLoadError(error.message);
        reportOperationError(
          "wiki.conflictBrief",
          translate("wiki.claimReviewRegionLabel", "Wiki 结论溯源与冲突复核"),
          error,
        );
      });
    return () => {
      active = false;
    };
  }, [pageId, updatedAt, reload]);

  if (loadError) {
    return (
      <div className="my-3">
        <LoadErrorState
          message={loadError}
          onRetry={() => setReload((n) => n + 1)}
        />
      </div>
    );
  }
  if (!brief) {
    return null;
  }

  const hasContent =
    brief.page.mixedLocal ||
    brief.page.needsReview ||
    brief.claims.length > 0 ||
    brief.wordingOnly.length > 0;
  if (!hasContent) {
    return null;
  }

  return (
    <section
      aria-label={t("wiki.claimReviewRegionLabel", "Wiki 结论溯源与冲突复核")}
      className="my-4 space-y-3 rounded-lg border border-border bg-muted/20 p-3 text-xs"
    >
      {brief.page.mixedLocal && (
        <div
          role="status"
          className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 p-2 text-amber-800 dark:text-amber-300"
        >
          <ShieldAlertIcon className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
          <span>
            {t(
              "wiki.claimReviewMixedLocalNotice",
              "包含仅本地来源：此 Wiki 页面已被隔离，不会进入云端问答、追问历史或 MCP，仅限管理员本机查看。",
            )}
          </span>
        </div>
      )}

      {brief.page.needsReview && (
        <div
          role="alert"
          className="space-y-1 rounded-md border border-destructive/40 bg-destructive/10 p-2 text-destructive"
        >
          <p className="inline-flex items-center gap-1.5 font-medium">
            <AlertTriangleIcon className="h-3.5 w-3.5" aria-hidden="true" />
            {t("wiki.claimReviewNeedsReview", "来源已变更，建议重新复核本页结论")}
          </p>
          {brief.page.reviewReasons?.map((reason, idx) => (
            <p key={idx}>· {reason}</p>
          ))}
        </div>
      )}

      {brief.claims.map((claim) => (
        <div
          key={claim.field}
          className="space-y-2 rounded-md border border-border bg-background p-2.5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-semibold">
              {t("wiki.claimReviewField", "结论字段：{{field}}", {
                field: claim.field,
              })}
            </span>
            <span className="rounded bg-amber-500/15 px-1.5 py-0.5 text-[11px] text-amber-700 dark:text-amber-400">
              {t("wiki.claimReviewNoAutoDecide", "不自动裁决")}
            </span>
          </div>
          <p className="text-muted-foreground">{claim.guidance}</p>
          <ul className="divide-y divide-border">
            {claim.entries.map((entry, idx) => (
              <li key={`${entry.itemId}-${entry.authority}-${idx}`} className="space-y-1 py-1.5">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span
                    className={
                      entry.authority === "human_correction"
                        ? "rounded bg-primary/15 px-1.5 py-0.5 font-medium text-primary"
                        : "rounded bg-muted px-1.5 py-0.5 text-muted-foreground"
                    }
                  >
                    {entry.authority === "human_correction"
                      ? t("wiki.claimReviewHumanAuthority", "人工校正 · {{tier}}", {
                          tier: entry.sourceTier,
                        })
                      : t("wiki.claimReviewSourceAuthority", "原资料 · {{tier}}", {
                          tier: entry.sourceTier,
                        })}
                  </span>
                  {onOpenSource ? (
                    <button
                      type="button"
                      onClick={() => onOpenSource(entry.itemId)}
                      className="font-medium text-primary hover:underline"
                    >
                      {entry.title}
                    </button>
                  ) : (
                    <span className="font-medium">{entry.title}</span>
                  )}
                  {(entry.version || entry.date) && (
                    <span className="text-muted-foreground">
                      {[entry.version, entry.date].filter(Boolean).join(" · ")}
                    </span>
                  )}
                </div>
                {entry.condition && (
                  <p className="text-muted-foreground">
                    {t("wiki.claimReviewCondition", "适用条件：{{condition}}", {
                      condition: entry.condition,
                    })}
                  </p>
                )}
                <p className="select-text rounded bg-muted/40 px-2 py-1 font-mono text-[11px]">
                  {t("wiki.claimReviewQuote", "原句：{{quote}}", {
                    quote: entry.quote,
                  })}
                </p>
              </li>
            ))}
          </ul>
        </div>
      ))}

      {brief.claims.length === 0 && brief.wordingOnly.length > 0 && (
        <div className="space-y-1.5 rounded-md border border-border bg-background p-2.5">
          <p className="font-medium">
            {t("wiki.claimReviewWordingOnly", "仅标题或表述不同，不自动裁决")}
          </p>
          {brief.wordingOnly.map((w) => (
            <div key={w.itemId} className="space-y-0.5">
              <p className="font-medium">{w.title}</p>
              {w.quotes.map((q, idx) => (
                <p key={idx} className="text-muted-foreground">
                  「{q}」
                </p>
              ))}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
