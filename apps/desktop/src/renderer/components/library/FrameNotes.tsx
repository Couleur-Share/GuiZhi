import { useEffect, useRef, useState } from "react";
import { BookmarkCheckIcon, BookmarkPlusIcon, DownloadIcon, PencilLineIcon, PlayIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { reportOperationError } from "../../stores/operation-error.store";
import { formatDuration } from "../imports/import-task-meta";
import { LoadErrorState } from "../ui/LoadErrorState";
import { Modal } from "../ui/Modal";
import { highlightText } from "./highlight-text";
import { buildFrameNotes, downloadVideoNotes } from "./video-notes-export";

export type Frame = { image: string; startMs: number };
type FrameNote = { question: string; answer: string; model: string; frames: Frame[] };
type Page = { correction?: string; noteId: number; total: number; canSeek: boolean; offset: number; updatedAt: number } & FrameNote;

export function frameTime(ms: number) {
  return `${formatDuration(ms)}.${String(ms % 1000).padStart(3, "0")}`;
}

export function FramePictures({ frames, onSeek, canSeek = true, index }: {
  index?: { itemId: string; updatedAt: number; noteId: number };
  frames: Frame[]; canSeek?: boolean; onSeek: (startMs: number) => void;
}) {
  const { t } = useTranslation();
  const pair = frames.length === 2;
  return <div className={pair ? "grid gap-3 sm:grid-cols-2" : undefined}>
    {frames.map((picture, position) => {
      const label = position ? t("library.frameLater") : t("library.frameEarlier");
      const time = frameTime(picture.startMs);
      return <div key={picture.startMs} className="overflow-hidden rounded-lg bg-black">
        <img src={`data:image/jpeg;base64,${picture.image}`} alt={pair ? label : t("library.askFrame")}
          className="max-h-[36vh] w-full object-contain" />
        <button type="button" disabled={!canSeek} onClick={() => {
          // 跳入帧内，避免浏览器把 4.100 秒截为 4.099999 秒，显示上一帧。
          onSeek(picture.startMs === 0 ? 0 : picture.startMs + 1);
        }} className="inline-flex w-full items-center justify-center gap-1 bg-muted px-2 py-1.5 text-xs tabular-nums text-foreground enabled:hover:bg-accent">
          {canSeek && <PlayIcon className="h-3 w-3" aria-hidden="true" />}
          {pair && `${label} · `}{canSeek ? t("library.frameReturn", { time }) : time}
        </button>
        {index && canSeek && <FrameIndex {...index} startMs={picture.startMs} />}
      </div>;
    })}
  </div>;
}

async function noteRequest(path: string, body: unknown, signal?: AbortSignal) {
  const response = await fetch("/api/ask/frame/notes" + path, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal,
  });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error);
  return result;
}

function FrameIndex(props: { itemId: string; updatedAt: number; noteId: number; startMs: number }) {
  const { t } = useTranslation();
  const [preview, setPreview] = useState<{ indexed: boolean; project: string; stamp: string }>();
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");
  const time = frameTime(props.startMs);
  async function run() {
    setBusy(true);
    setStatus("");
    setError("");
    try {
      const action = !preview ? "preview" : preview.indexed ? "remove" : "index";
      const result = await noteRequest("/index", { ...props, action, stamp: preview?.stamp });
      if (!preview) setPreview(result);
      else {
        setPreview(undefined);
        setStatus(t(result.indexed ? "library.frameIncluded" : "library.frameExcluded"));
        window.dispatchEvent(new Event("video-frame-index-changed"));
      }
    } catch (cause) {
      setPreview(undefined);
      setError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.frameIndex", t("library.frameIndex", { time }), cause);
    } finally {
      setBusy(false);
    }
  }
  return <div className="space-y-1 bg-background p-2 text-center text-xs leading-5">
    {preview && <p>{t(preview.indexed ? "library.frameRemoveHint" : "library.frameIndexHint", { time, project: preview.project })}</p>}
    {error && <p role="alert" className="text-destructive">{error}</p>}
    {status && <p role="status">{status}</p>}
    {preview && <button type="button" className="mr-3" disabled={busy} onClick={() => setPreview(undefined)}>{t("common.cancel")}</button>}
    <button type="button" className="font-medium text-primary" disabled={busy} onClick={() => void run()}>
      {busy ? t("common.loading") : !preview ? t("library.frameIndex", { time })
        : t(preview.indexed ? "library.frameRemove" : "library.frameSendIndex")}
    </button>
  </div>;
}

export function SaveFrameNote({ item, note, proof }: { item: KnowledgeItem; note: FrameNote; proof: string }) {
  const { t } = useTranslation();
  const [state, setState] = useState<"idle" | "saving" | "saved">("idle");
  const [error, setError] = useState("");
  async function save() {
    setState("saving");
    setError("");
    try {
      await noteRequest("", { itemId: item.id, updatedAt: item.updatedAt, ...note, proof });
      setState("saved");
      window.dispatchEvent(new Event("video-note-indexed"));
    } catch (cause) {
      setState("idle");
      setError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.frameNoteSave", t("library.frameNoteSave"), cause);
    }
  }
  return <div className="flex flex-wrap items-center justify-end gap-2 border-t border-border pt-3">
    {error && <p role="alert" className="flex-1 text-xs text-destructive">{error}</p>}
    {state === "saved" ? <p role="status" className="inline-flex items-center gap-2 text-sm text-primary">
      <BookmarkCheckIcon className="h-4 w-4" aria-hidden="true" />{t("library.frameNoteSaved")}
    </p> : <button type="button" disabled={state === "saving"} onClick={() => void save()}
      className="inline-flex items-center gap-2 rounded-lg bg-primary px-3 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50">
      <BookmarkPlusIcon className="h-4 w-4" aria-hidden="true" />
      {t(state === "saving" ? "library.frameNoteSaving" : "library.frameNoteSave")}
    </button>}
  </div>;
}

function ExportFrameNotes({ itemId, videoTitle, current }: {
  itemId: string; videoTitle: string; current: Page;
}) {
  const { t } = useTranslation();
  const pending = useRef<AbortController>();
  const [progress, setProgress] = useState("");
  const [error, setError] = useState("");
  useEffect(() => () => pending.current?.abort(), []);

  async function download(all: boolean) {
    const controller = new AbortController();
    pending.current = controller;
    const total = all ? current.total : 1;
    setProgress(`0 / ${total}`);
    setError("");
    try {
      const notes = [];
      const failures: string[] = [];
      for (let i = 0; i < total; i++) {
        const offset = all ? i : current.offset;
        try {
          const page: Page = offset === current.offset ? current
            : await noteRequest("/read", { itemId, offset }, controller.signal);
          if (controller.signal.aborted) return;
          if (page.total !== current.total || page.updatedAt !== current.updatedAt || page.offset !== offset) {
            throw new Error(t("library.frameExportChanged"));
          }
          const frames = page.frames.map(({ startMs, image }) => {
            const raw = atob(image);
            if (!raw.startsWith("\xff\xd8") || !raw.endsWith("\xff\xd9")) {
              throw new Error(t("library.frameExportImage"));
            }
            const bytes = new Uint8Array(raw.length);
            for (let j = 0; j < raw.length; j++) bytes[j] = raw.charCodeAt(j);
            return { startMs, image: bytes };
          });
          notes.push({ noteId: page.noteId, question: page.question, answer: page.answer, correction: page.correction, frames });
        } catch (cause) {
          if (controller.signal.aborted) return;
          failures.push(`#${offset + 1} · ${cause instanceof Error ? cause.message : String(cause)}`);
        }
        setProgress(`${i + 1} / ${total}`);
      }
      if (failures.length) {
        throw new Error(t("library.frameExportIncomplete", { total, success: notes.length, count: failures.length })
          + "\n" + failures.join("\n"));
      }
      const title = `${videoTitle || t("library.untitled")} · ${t("library.frameNotes")}`;
      const archive = buildFrameNotes(title, notes, {
        question: t("library.noteQuestion"), answer: t("library.noteAnswer"), correction: t("library.noteCorrection"),
        earlier: t("library.frameEarlier"), later: t("library.frameLater"),
      });
      downloadVideoNotes(all ? title : `${title}-${current.noteId}`, archive);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.exportVideoNotes", t("library.exportVideoNotes"), cause);
    } finally {
      setProgress("");
    }
  }

  return <div className="border-t border-border pt-3">
    <div className="flex flex-wrap items-center gap-2">
      <p className="min-w-48 flex-1 text-xs leading-5 text-muted-foreground">{t("library.frameExportHint")}</p>
      {progress ? <>
        <span role="status" className="text-xs tabular-nums">{progress}</span>
        <button type="button" className="rounded-lg border px-3 py-1.5 text-sm" onClick={() => pending.current?.abort()}>
          {t("common.cancel")}
        </button>
      </> : <>
        {current.total > 1 && <button type="button" onClick={() => void download(true)}
          className="rounded-lg border border-border px-3 py-1.5 text-sm hover:bg-accent">
          {t("library.frameExportAll", { count: current.total })}
        </button>}
        <button type="button" onClick={() => void download(false)}
          className="inline-flex items-center gap-2 rounded-lg bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground">
          <DownloadIcon className="h-4 w-4" aria-hidden="true" />{t("library.frameExportOne")}
        </button>
      </>}
    </div>
    {error && <p role="alert" className="mt-2 whitespace-pre-wrap text-xs text-destructive">{error}</p>}
  </div>;
}

function CorrectionEditor({ itemId, note, onSave, onCancel }: {
  itemId: string; note: Page; onSave: (text: string) => void; onCancel: () => void;
}) {
  const { t } = useTranslation();
  const original = note.correction ?? "";
  const [draft, setDraft] = useState(original);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  async function save() {
    setSaving(true);
    setError("");
    try {
      const result = await noteRequest("/correction", {
        itemId, noteId: note.noteId, updatedAt: note.updatedAt, expectedText: original, text: draft.trim(),
      });
      onSave(result.text);
      window.dispatchEvent(new Event("video-note-indexed"));
    } catch (cause) {
      setSaving(false);
      setError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.noteCorrection", t("library.noteCorrection"), cause);
    }
  }
  return <div className="space-y-2 border-t border-border pt-3">
    <label className="block font-medium">{t("library.noteCorrection")}
      <textarea autoFocus rows={3} disabled={saving} value={draft} onChange={e => setDraft(e.target.value)}
        placeholder={t("library.noteCorrectionPlaceholder")}
        className="mt-1 block w-full resize-y rounded-lg border border-border bg-background px-3 py-2 font-normal" />
    </label>
    {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
    <div className="flex flex-wrap items-center gap-2">
      <p className="min-w-48 flex-1 text-xs leading-5 text-muted-foreground">{t("library.noteCorrectionHint")}</p>
      <button type="button" disabled={saving} onClick={onCancel} className="rounded-lg px-3 py-1.5 hover:bg-accent">
        {t("common.cancel")}
      </button>
      <button type="button" disabled={saving || draft.trim() === original} onClick={() => void save()}
        className="rounded-lg bg-primary px-3 py-1.5 font-medium text-primary-foreground disabled:opacity-50">
        {saving ? t("library.saving") : original && !draft.trim() ? t("library.clearNoteCorrection") : t("common.save")}
      </button>
    </div>
  </div>;
}

export function FrameNotes({ itemId, videoTitle, match, onSeek, onClose }: {
  itemId: string;
  videoTitle: string;
  match?: { noteId: number; question?: { matchText: string }; answer?: { matchText: string }; correction?: { matchText: string } };
  onSeek: (startMs: number, updatedAt: number) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [editing, setEditing] = useState(false);
  const [position, setPosition] = useState(match ? { noteId: match.noteId } : { offset: 0 });
  const [retry, setRetry] = useState(0);
  const [note, setNote] = useState<Page>();
  const [loadError, setLoadError] = useState("");
  const title = t("library.frameNotes");
  const activeMatch = note?.noteId === match?.noteId ? match : undefined;
  useEffect(() => {
    const controller = new AbortController();
    setNote(undefined);
    setLoadError("");
    noteRequest("/read", { itemId, ...position }, controller.signal).then(result => {
      if (!controller.signal.aborted) setNote(result);
    }).catch(cause => {
      if (controller.signal.aborted) return;
      setLoadError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.frameNotes", title, cause);
    });
    return () => controller.abort();
  }, [itemId, position, retry, title]);

  return <Modal isOpen onClose={onClose} showCloseButton={!editing} closeOnEscape={!editing} closeOnBackdrop={!editing}
    size={note?.frames?.length === 2 ? "2xl" : "xl"}
    title={title} contentClassName="overflow-y-auto px-5 py-4">
    {loadError ? <LoadErrorState message={loadError} onRetry={() => setRetry(n => n + 1)} />
      : !note ? <p role="status">{t("common.loading")}</p>
      : !note.total ? <p className="py-6 text-center text-sm text-muted-foreground">{t("library.frameNotesEmpty")}</p>
      : <article className="space-y-3 break-words text-sm leading-6">
        <div className="flex items-center justify-between gap-3">
          <span className="text-xs text-muted-foreground">{note.model}</span>
          <div className="flex items-center gap-3 text-xs tabular-nums">
            <button type="button" disabled={editing || note.offset === 0} onClick={() => setPosition({ offset: note.offset - 1 })}
              className="text-primary disabled:text-muted-foreground">{t("library.frameNoteNewer")}</button>
            <span>{note.offset + 1} / {note.total}</span>
            <button type="button" disabled={editing || note.offset + 1 >= note.total} onClick={() => setPosition({ offset: note.offset + 1 })}
              className="text-primary disabled:text-muted-foreground">{t("library.frameNoteOlder")}</button>
          </div>
        </div>
        <FramePictures key={note.noteId} frames={note.frames} canSeek={note.canSeek && !editing}
          index={{ itemId, updatedAt: note.updatedAt, noteId: note.noteId }} onSeek={ms => {
          onSeek(ms, note.updatedAt);
          onClose();
        }} />
        {!note.canSeek && <p className="text-xs text-muted-foreground">{t("library.frameNoteChanged")}</p>}
        <h3 className="whitespace-pre-wrap font-semibold">{highlightText(note.question, activeMatch?.question?.matchText ?? "")}</h3>
        <p className="select-text whitespace-pre-wrap">{highlightText(note.answer, activeMatch?.answer?.matchText ?? "")}</p>
        {editing ? <CorrectionEditor itemId={itemId} note={note} onCancel={() => setEditing(false)}
          onSave={correction => {
            setNote({ ...note, correction });
            setEditing(false);
          }} /> : <>
          {note.correction ? <div className="rounded-lg bg-primary/5 px-3 py-2">
            <div className="mb-1 flex items-center justify-between text-xs font-medium text-primary">
              {t("library.noteCorrection")}
              <button type="button" onClick={() => setEditing(true)} className="py-1 hover:underline">
                {t("library.editNoteCorrection")}
              </button>
            </div>
            <p className="select-text whitespace-pre-wrap">{highlightText(note.correction, activeMatch?.correction?.matchText ?? "")}</p>
          </div> : <button type="button" onClick={() => setEditing(true)}
            className="inline-flex items-center gap-1.5 text-sm font-medium text-primary hover:underline">
            <PencilLineIcon className="h-4 w-4" aria-hidden="true" />{t("library.addNoteCorrection")}
          </button>}
          <ExportFrameNotes key={note.noteId} itemId={itemId} videoTitle={videoTitle} current={note} />
        </>}
      </article>}
  </Modal>;
}
