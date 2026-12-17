import { useRef, useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useKnowledgeStore } from "../../stores/knowledge.store";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";
import { Modal } from "../ui/Modal";
import { FrameNotes, frameTime } from "./FrameNotes";
import { useUIStore } from "../../stores/ui.store";

type Hit = {
  id: string;
  title: string;
  matchKind: "keyword" | "image" | "document" | "note" | "transcript" | "frame";
  updatedAt: number;
  startMs?: number;
  frameNoteId?: string;
  partNumber?: number;
  snippet: string;
  asset?: string;
  imageMatch?: { asset: string; partNumber: number };
};
type Result = {
  total: number;
  entries: Hit[];
  imageOrder?: number[];
  notice?: string;
  mode: "text" | "hybrid";
};

export function HybridPreview({ query }: { query: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [data, setData] = useState<Result>();
  const [imagesOnly, setImagesOnly] = useState(false);
  const [photo, setPhoto] = useState<Hit>();
  const photoImage = photo?.imageMatch ?? photo;
  const [frame, setFrame] = useState<Hit>();
  const request = useRef<AbortController>();
  useEffect(() => () => request.current?.abort(), []);
  useEffect(() => {
    // 从命中笔记移除索引后，返回确认页，不自动重发查询词。
    const invalidate = () => setData(undefined);
    window.addEventListener("video-frame-index-changed", invalidate);
    return () => window.removeEventListener("video-frame-index-changed", invalidate);
  }, []);
  const title = t("settings.vectorPreview");
  function close() {
    request.current?.abort();
    setPending(false);
    setOpen(false);
    setPhoto(undefined);
    setFrame(undefined);
    setData(undefined);
    setLoadError("");
  }
  async function search() {
    const { scope, collectionId, tagId, platform, staleUnreviewed } =
      useKnowledgeStore.getState();
    const controller = new AbortController();
    request.current = controller;
    setPending(true);
    setImagesOnly(false);
    setLoadError("");
    try {
      const response = await fetch("/api/ai/search", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          allowCloud: true,
          query: {
            search: query,
            scope,
            collectionId,
            tagId,
            platform,
            staleUnreviewed,
          },
        }),
        signal: controller.signal,
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.error);
      if (!controller.signal.aborted) setData(body);
    } catch (error) {
      if (controller.signal.aborted) return;
      setLoadError(String(error));
      reportOperationError("settings.vectorPreview", title, error);
    } finally {
      if (!controller.signal.aborted) setPending(false);
    }
  }
  async function select(hit: Hit, startMs = hit.startMs ? hit.startMs + 1 : hit.startMs, updatedAt = hit.updatedAt) {
    if (await useKnowledgeStore.getState().selectItem(hit.id, startMs === undefined ? undefined : {
      text: "", textOffset: 0, startMs, updatedAt,
    })) {
      if (useUIStore.getState().libraryViewMode === "list") useUIStore.getState().setFocusReadingMode(true);
      close();
    }
    else
      reportOperationError(
        "settings.vectorPreview",
        title,
        useKnowledgeStore.getState().detailError ||
          t("settings.vectorReadError"),
      );
  }
  const kinds = {
    keyword: t("settings.vectorKeyword"),
    image: t("settings.vectorImage"),
    frame: t("library.frameHit"),
    document: t("settings.vectorBody"),
    transcript: t("settings.vectorTranscript"),
    note: t("settings.vectorNote"),
  };
  const src = (name: string) => "/api/media/images/" + encodeURIComponent(name);
  const entries = imagesOnly && data?.imageOrder
    ? data.imageOrder.map((index) => data.entries[index])
    : data?.entries;
  return (
    <>
      <button
        type="button"
        className="shrink-0 rounded-md px-2 py-1.5 text-xs font-medium text-primary hover:bg-accent"
        onClick={() => setOpen(true)}
      >
        {title}
      </button>
      {frame && <FrameNotes itemId={frame.id} videoTitle={frame.title} match={{ noteId: Number(frame.frameNoteId) }}
        onSeek={(ms, updatedAt) => void select(frame, ms, updatedAt)} onClose={() => setFrame(undefined)} />}
      <Modal
        isOpen={open && !frame}
        onClose={close}
        size="lg"
        title={title}
        subtitle={query}
      >
        {loadError ? (
          <LoadErrorState message={loadError} onRetry={() => void search()} />
        ) : !data ? (
          <div className="space-y-4 text-sm">
            <p>{t("settings.vectorConsent")}</p>
            <div className="flex justify-end gap-3">
              <button type="button" onClick={close}>
                {t("common.cancel")}
              </button>
              <button
                type="button"
                disabled={pending}
                onClick={() => void search()}
                className="rounded-md bg-primary px-4 py-2 font-medium text-primary-foreground disabled:opacity-50"
              >
                {pending ? t("settings.vectorBusy") : t("settings.vectorRun")}
              </button>
            </div>
          </div>
        ) : photo && photoImage?.asset ? (
          <div className="space-y-2">
            <button
              type="button"
              className="text-sm text-primary"
              onClick={() => setPhoto(undefined)}
            >
              {t("settings.vectorBack")}
            </button>
            <img
              src={src(photoImage.asset)}
              alt={photo.title}
              className="mx-auto max-h-[56vh] max-w-full object-contain"
            />
            <button
              type="button"
              className="break-words text-sm text-primary"
              onClick={() => void select(photo)}
            >
              {photo.title} · {kinds.image} #{photoImage.partNumber}
            </button>
          </div>
        ) : (
          <div className="space-y-3">
            {data.notice && (
              <p role="status" className="rounded-md bg-muted p-3 text-sm">
                {data.notice}
              </p>
            )}
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <p className="text-muted-foreground">
                {imagesOnly
                  ? t("settings.vectorImageCount", { count: data.imageOrder?.length })
                  : t("settings.vectorCount", { count: data.total, shown: data.entries.length })}
              </p>
              {data.imageOrder?.length && data.entries.length > 1 ? (
                <button
                  type="button"
                  className="rounded-md border border-border px-2.5 py-1.5 font-medium text-primary hover:bg-accent aria-pressed:bg-accent"
                  aria-pressed={imagesOnly}
                  onClick={() => setImagesOnly(!imagesOnly)}
                >
                  {imagesOnly ? t("settings.vectorAllResults") : t("settings.vectorImagesOnly")}
                </button>
              ) : null}
            </div>
            <div className="divide-y divide-border">
              {entries?.map((hit) => {
                const image = hit.imageMatch ?? hit;
                return (
                  <div key={hit.id} className="flex items-center gap-3 py-3">
                    {hit.frameNoteId && <button type="button" onClick={() => setFrame(hit)}
                      className="w-24 shrink-0 rounded-md border border-border p-2 text-xs text-primary">
                      {t("library.frameNotes")}
                    </button>}
                    {image.asset && (
                      <button
                        type="button"
                        onClick={() => setPhoto(hit)}
                        className="shrink-0 rounded-md border border-border"
                        aria-label={kinds.image + " #" + image.partNumber}
                      >
                        <img
                          className="h-16 w-24 rounded-md object-contain"
                          src={src(image.asset)}
                          alt={hit.title}
                        />
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => void select(hit)}
                      className="min-w-0 flex-1 space-y-1 text-left text-sm hover:text-primary"
                    >
                      <span className="block truncate font-medium">
                        {hit.title || t("settings.vectorUntitled")}
                      </span>
                      <span className="block text-xs text-primary">
                        {kinds[hit.matchKind]}{" "}
                        {hit.startMs !== undefined && frameTime(hit.startMs)}
                        {hit.partNumber && "#" + hit.partNumber}
                        {hit.imageMatch && ` · ${kinds.image} #${hit.imageMatch.partNumber}`}
                      </span>
                      <span className="line-clamp-2 break-words text-xs text-muted-foreground">
                        {hit.snippet}
                      </span>
                    </button>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </Modal>
    </>
  );
}
