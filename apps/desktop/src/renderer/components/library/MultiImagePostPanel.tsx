import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangleIcon, ImagesIcon, PencilLineIcon } from "lucide-react";
import { translate } from "../../i18n";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";

export type PostImageSlot = {
  ordinal: number;
  asset: string;
  alt?: string;
  mediaUrl: string;
  status: "ok" | "missing" | "invalid";
  error?: string;
  duplicateOf?: number;
  width?: number;
  height?: number;
  isLongScreenshot?: boolean;
  segments?: number;
  contextBefore?: string;
  contextAfter?: string;
  ocrText?: string;
  correction?: string;
  effectiveText?: string;
};

export type PostImageOverview = {
  itemId: string;
  updatedAt: number;
  total: number;
  validCount: number;
  missingCount: number;
  duplicateCount: number;
  longCount: number;
  slots: PostImageSlot[];
  failures: string[];
};

export function MultiImagePostPanel({
  itemId,
  onSelectImage,
}: {
  itemId: string;
  onSelectImage?: (slot: PostImageSlot) => void;
}) {
  const { t } = useTranslation();
  const [data, setData] = useState<PostImageOverview>();
  const [loadError, setLoadError] = useState("");
  const [reload, setReload] = useState(0);
  const [editing, setEditing] = useState<number | null>(null);
  const [draft, setDraft] = useState("");
  const [saveError, setSaveError] = useState("");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let active = true;
    setLoadError("");
    setData(undefined);
    setEditing(null);
    void fetch("/api/post/images", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ itemId }),
    })
      .then(async (res) => {
        const body = await res.json();
        if (!res.ok) throw new Error(body.error || "读取多图清单失败");
        return body as PostImageOverview;
      })
      .then((overview) => {
        if (active) setData(overview);
      })
      .catch((error: Error) => {
        if (!active) return;
        setLoadError(error.message);
        reportOperationError("library.postImages", translate("library.postImagesLoadAction", "读取多图清单"), error);
      });
    return () => {
      active = false;
    };
  }, [itemId, reload]);

  async function saveCorrection(slot: PostImageSlot) {
    if (!data) return;
    setSaving(true);
    setSaveError("");
    try {
      const res = await fetch("/api/post/images/correct", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          itemId: data.itemId,
          updatedAt: data.updatedAt,
          ordinal: slot.ordinal,
          expectedText: slot.correction ?? "",
          text: draft,
        }),
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error || "保存图片校正失败");
      setData((prev) =>
        prev
          ? {
              ...prev,
              slots: prev.slots.map((s) =>
                s.ordinal === slot.ordinal
                  ? {
                      ...s,
                      correction: body.text,
                      effectiveText: body.text || s.ocrText,
                    }
                  : s,
              ),
            }
          : prev,
      );
      setEditing(null);
    } catch (error) {
      const msg = error instanceof Error ? error.message : String(error);
      setSaveError(msg);
      reportOperationError("library.postImageCorrect", translate("library.postImageCorrectAction", "保存图片校正"), error);
    } finally {
      setSaving(false);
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
        {t("library.postImagesLoading", "正在核对多图原序与原件…")}
      </p>
    );
  }
  if (data.total === 0) return null;

  return (
    <section
      aria-label={t("library.postImagesRegionLabel", "多图整帖原序与出处")}
      className="space-y-3 rounded-lg border border-border bg-muted/20 p-3 text-xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 font-medium">
        <span className="inline-flex items-center gap-1.5">
          <ImagesIcon className="h-4 w-4 text-primary" aria-hidden="true" />
          {t("library.postImagesSummary", "共 {{total}} 张图 · 可用 {{valid}} 张", {
            total: data.total,
            valid: data.validCount,
          })}
          {data.missingCount > 0
            ? t("library.postImagesMissingCount", " · 异常 {{count}} 张", {
                count: data.missingCount,
              })
            : ""}
          {data.longCount > 0
            ? t("library.postImagesLongCount", " · 长图 {{count}} 张", {
                count: data.longCount,
              })
            : ""}
        </span>
      </div>

      {data.failures.length > 0 && (
        <div
          role="alert"
          className="space-y-1 rounded-md border border-destructive/30 bg-destructive/5 p-2 text-destructive"
        >
          <p className="inline-flex items-center gap-1 font-medium">
            <AlertTriangleIcon className="h-3.5 w-3.5" aria-hidden="true" />
            {t("library.postImagesPartialUnavailable", "部分原图不可用（序号保持原帖不变）：")}
          </p>
          <ul className="list-disc pl-4">
            {data.failures.map((msg, i) => (
              <li key={i}>{msg}</li>
            ))}
          </ul>
        </div>
      )}

      <ol className="divide-y divide-border">
        {data.slots.map((slot) => (
          <li key={slot.ordinal} className="space-y-1.5 py-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <strong>
                  {t("library.postImageOrdinal", "图 #{{index}}", {
                    index: slot.ordinal,
                  })}
                </strong>
                <span className="text-muted-foreground">{slot.asset}</span>
                {slot.isLongScreenshot && (
                  <span className="rounded bg-primary/10 px-1.5 py-0.5 text-primary">
                    {t("library.postImageLongHint", "长图 · 建议分 {{segments}} 段审阅", {
                      segments: slot.segments,
                    })}
                  </span>
                )}
                {slot.duplicateOf ? (
                  <span className="rounded bg-muted px-1.5 py-0.5 text-muted-foreground">
                    {t("library.postImageDuplicateOf", "与图 #{{index}} 共用原图", {
                      index: slot.duplicateOf,
                    })}
                  </span>
                ) : null}
              </div>
              {slot.status === "ok" ? (
                onSelectImage ? (
                  <button
                    type="button"
                    onClick={() => onSelectImage(slot)}
                    className="font-medium text-primary hover:underline"
                  >
                    {t("library.postImageViewOriginal", "查看原图 #{{index}}", {
                      index: slot.ordinal,
                    })}
                  </button>
                ) : (
                  <a
                    href={slot.mediaUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="font-medium text-primary hover:underline"
                  >
                    {t("library.postImageViewOriginal", "查看原图 #{{index}}", {
                      index: slot.ordinal,
                    })}
                  </a>
                )
              ) : (
                <span className="text-destructive">{slot.error}</span>
              )}
            </div>

            {slot.contextBefore && (
              <p className="whitespace-pre-wrap text-muted-foreground">
                {t("library.postImageContextBefore", "原文上下文：{{text}}", {
                  text: slot.contextBefore,
                })}
              </p>
            )}

            {editing === slot.ordinal ? (
              <div className="space-y-1.5">
                <textarea
                  aria-label={t("library.postImageCorrectLabel", "校正图 #{{index}}", {
                    index: slot.ordinal,
                  })}
                  rows={3}
                  value={draft}
                  disabled={saving}
                  onChange={(e) => setDraft(e.target.value)}
                  className="block w-full rounded-md border border-border bg-background p-2 text-xs"
                />
                {saveError && (
                  <p role="alert" className="text-destructive">
                    {saveError}
                  </p>
                )}
                <div className="flex justify-end gap-2">
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => {
                      setEditing(null);
                      setSaveError("");
                    }}
                  >
                    {t("common.cancel", "取消")}
                  </button>
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => void saveCorrection(slot)}
                    className="rounded bg-primary px-2.5 py-1 text-primary-foreground"
                  >
                    {t("library.postImageSaveCorrection", "保存校正")}
                  </button>
                </div>
              </div>
            ) : (
              <div className="flex items-start justify-between gap-2">
                <p className="select-text whitespace-pre-wrap">
                  {slot.effectiveText ||
                    t("library.postImageEmptyText", "（离线审阅：暂无识别或校正文字）")}
                </p>
                <button
                  type="button"
                  onClick={() => {
                    setEditing(slot.ordinal);
                    setDraft(slot.correction || slot.ocrText || "");
                    setSaveError("");
                  }}
                  className="inline-flex shrink-0 items-center gap-1 text-primary hover:underline"
                >
                  <PencilLineIcon className="h-3 w-3" aria-hidden="true" />
                  {t("library.postImageCorrectLabel", "校正图 #{{index}}", {
                    index: slot.ordinal,
                  })}
                </button>
              </div>
            )}
          </li>
        ))}
      </ol>
    </section>
  );
}
