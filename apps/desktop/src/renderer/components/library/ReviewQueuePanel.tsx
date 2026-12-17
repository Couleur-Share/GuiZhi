import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckCircle2Icon, ExternalLinkIcon, RefreshCwIcon } from "lucide-react";
import { translate } from "../../i18n";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";

export type ReviewSourceLink = {
  kind: "item" | "wiki" | "ask";
  id: string;
  title: string;
  sourceItemId?: string;
};

export type ReviewQueueItem = {
  id: string;
  kind: "source_review" | "source_change" | "wiki_review" | "ask_review";
  targetId: string;
  title: string;
  whySurfaced: string;
  lastChangeSummary: string;
  lastChangeAt: number;
  versionStamp: string;
  sourceLink: ReviewSourceLink;
};

function reviewKindLabel(kind: ReviewQueueItem["kind"]): string {
  switch (kind) {
    case "source_review":
      return translate("library.reviewKindSourceReview", "待复核资料");
    case "source_change":
      return translate("library.reviewKindSourceChange", "来源变化");
    case "wiki_review":
      return translate("library.reviewKindWikiReview", "Wiki 待复核");
    case "ask_review":
      return translate("library.reviewKindAskReview", "待复核问答");
  }
}

export function ReviewQueuePanel({
  onOpenSource,
}: {
  onOpenSource?: (link: ReviewSourceLink) => void;
}) {
  const { t } = useTranslation();
  const [items, setItems] = useState<ReviewQueueItem[]>();
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [busyId, setBusyId] = useState("");
  const [actionError, setActionError] = useState("");

  useEffect(() => {
    let active = true;
    setLoadError("");
    setItems(undefined);
    void fetch("/api/review/queue", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
    })
      .then(async (res) => {
        const body = await res.json();
        if (!res.ok) throw new Error(body.error || "读取本机回顾队列失败");
        return (body.items ?? []) as ReviewQueueItem[];
      })
      .then((list) => {
        if (active) setItems(list);
      })
      .catch((error: Error) => {
        if (!active) return;
        setLoadError(error.message);
        reportOperationError("library.reviewQueue", translate("library.reviewQueueTitle", "本机回顾队列"), error);
      });
    return () => {
      active = false;
    };
  }, [reload]);

  async function markHandled(item: ReviewQueueItem) {
    setBusyId(item.id);
    setActionError("");
    try {
      const res = await fetch("/api/review/handle", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          kind: item.kind,
          targetId: item.targetId,
          versionStamp: item.versionStamp,
        }),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error || "标记已处理失败");
      setReload((n) => n + 1);
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      setActionError(message);
      reportOperationError("library.reviewHandle", translate("library.reviewHandleAction", "标记回顾已处理"), error);
    } finally {
      setBusyId("");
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
        {t("library.reviewQueueLoading", "正在汇总本机待回顾的变化与复核项…")}
      </p>
    );
  }
  if (items.length === 0) {
    return (
      <div className="space-y-2 rounded-lg border border-border bg-muted/20 p-3 text-xs">
        <p role="status" className="text-muted-foreground">
          {t(
            "library.reviewQueueEmpty",
            "当前没有待回顾的变化或待复核内容（仅本机读取，无后台付费或定时推送）。",
          )}
        </p>
      </div>
    );
  }

  return (
    <section
      aria-label={t("library.reviewQueueTitle", "本机回顾队列")}
      className="space-y-3 rounded-lg border border-border bg-muted/20 p-3 text-xs"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="font-medium">
          {t(
            "library.reviewQueueSummary",
            "本机待回顾（{{count}} 项 · 仅本地记录，无后台外发或推送）",
            { count: items.length },
          )}
        </span>
        <button
          type="button"
          onClick={() => setReload((n) => n + 1)}
          className="inline-flex items-center gap-1 text-muted-foreground hover:text-foreground"
        >
          <RefreshCwIcon className="h-3.5 w-3.5" aria-hidden="true" />
          {t("library.reviewQueueRefresh", "刷新")}
        </button>
      </div>

      {actionError && (
        <p role="alert" className="select-text text-destructive">
          {actionError}
        </p>
      )}

      <ul className="divide-y divide-border">
        {items.map((item) => (
          <li key={item.id} className="space-y-1.5 py-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="rounded bg-primary/15 px-1.5 py-0.5 font-medium text-primary">
                  {reviewKindLabel(item.kind)}
                </span>
                <span className="font-semibold">{item.title}</span>
              </div>
              <div className="flex items-center gap-2">
                {onOpenSource && (
                  <button
                    type="button"
                    onClick={() => onOpenSource(item.sourceLink)}
                    className="inline-flex items-center gap-1 font-medium text-primary hover:underline"
                  >
                    <ExternalLinkIcon className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("library.reviewOpenSource", "查看来源")}
                  </button>
                )}
                <button
                  type="button"
                  disabled={busyId === item.id}
                  onClick={() => void markHandled(item)}
                  className="inline-flex items-center gap-1 rounded border border-border px-2 py-0.5 hover:bg-muted disabled:opacity-50"
                >
                  <CheckCircle2Icon className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("library.reviewMarkHandled", "已处理")}
                </button>
              </div>
            </div>
            <p className="text-foreground">
              {t("library.reviewWhySurfaced", "出现原因：{{reason}}", {
                reason: item.whySurfaced,
              })}
            </p>
            <p className="text-muted-foreground">
              {t("library.reviewLastChange", "上次变化：{{summary}}", {
                summary: item.lastChangeSummary,
              })}
              {item.lastChangeAt > 0 && ` · ${new Date(item.lastChangeAt).toISOString()}`}
            </p>
          </li>
        ))}
      </ul>
    </section>
  );
}
