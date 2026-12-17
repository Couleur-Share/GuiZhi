import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { BookOpenIcon, ChevronDownIcon, DownloadIcon, ExternalLinkIcon, ImageOffIcon, ListVideoIcon, ScanTextIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import { extractLocalAssetRef } from "@guizhi/shared/utils/media-refs";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { transcriptMatchIndex, useKnowledgeStore } from "../../stores/knowledge.store";
import { reportOperationError } from "../../stores/operation-error.store";
import { formatDuration } from "../imports/import-task-meta";
import { LoadErrorState } from "../ui/LoadErrorState";
import { Modal } from "../ui/Modal";
import { buildVideoNotes, downloadVideoNotes } from "./video-notes-export";

type ScreenText = { startMs: number; text: string; originalText?: string };
type ChapterScreen = ScreenText & { scenes?: ScreenText[]; scanned?: boolean };
type Chapter = { screen?: ChapterScreen; title: string; startMs: number; textOffset: number; playbackUrl?: string };
type Outline = { updatedAt: number; chapters: Chapter[] | null; explicit: boolean; cueOffsets?: [number, number][] };

type Frame = { url?: string; image?: Blob; error?: string };

// 目录和笔记共用一次抽帧。父组件以条目和版本为 key，离开该版本时统一释放。
function useChapterFrames(item: KnowledgeItem, onFailure: (detail: string) => void, screenFrame = false) {
  const [frames, setFrames] = useState<Record<number, Frame>>({});
  const requests = useRef(new Map<number, { result: Promise<Frame>; release: () => void }>());
  useEffect(() => {
    const active = requests.current;
    return () => {
      for (const request of active.values()) request.release();
      active.clear();
    };
  }, []);
  const loadFrame = useCallback((startMs: number, exporting = false) => {
    const active = requests.current;
    const existing = active.get(startMs);
    if (existing) return existing.result;
    const controller = new AbortController();
    let url: string;
    setFrames(old => ({ ...old, [startMs]: {} }));
    async function load(): Promise<Frame> {
      const response = await fetch("/api/transcripts/frame", {
        method: "POST", headers: { "Content-Type": "application/json" }, signal: controller.signal,
        body: JSON.stringify({ itemId: item.id, updatedAt: item.updatedAt, startMs, screenFrame: screenFrame || undefined }),
      });
      if (!response.ok) throw new Error((await response.json()).error);
      const image = await response.blob();
      if (controller.signal.aborted) return {};
      if (!image.size || image.type !== "image/jpeg") throw new Error("未收到有效的章节图片");
      url = URL.createObjectURL(image);
      return { url, image };
    }
    const result = load().catch((cause): Frame => {
      if (controller.signal.aborted) return {};
      active.delete(startMs);
      const message = cause instanceof Error ? cause.message : String(cause);
      if (!exporting) onFailure(`${formatDuration(startMs)}  ${message}`);
      return { error: message };
    }).then(frame => {
      if (!controller.signal.aborted) setFrames(old => ({ ...old, [startMs]: frame }));
      return frame;
    });
    active.set(startMs, { result, release: () => {
      controller.abort();
      if (url) URL.revokeObjectURL(url);
    } });
    return result;
  }, [item.id, item.updatedAt, onFailure, screenFrame]);
  return { frames, loadFrame };
}

type NoteStep = { chapter: Chapter; number?: number; scene?: ScreenText; sceneIndex: number; text: string };

function tutorialSteps(text: string, outline: Outline): NoteStep[] {
  const chapters = outline.chapters!;
  const cues = outline.cueOffsets ?? [];
  // 时间轴指向首词，行首说话人和引号随本段一起展示。
  function paragraphStart(offset: number) {
    const line = text.lastIndexOf("\n", offset - 1) + 1;
    return /^(?:说话人 \d+：)?[\s\p{P}]*$/u.test(text.slice(line, offset)) ? line : offset;
  }
  const starts = chapters.map((ch, i) => i ? paragraphStart(ch.textOffset) : 0);
  let cue = 0;
  return chapters.flatMap((chapter, i) => {
    const end = starts[i + 1] ?? text.length;
    const scenes = [chapter.screen, ...(chapter.screen?.scenes ?? [])];
    // 以讲解开始时间归组。跨画面的句子只出现一次，静默换页不复制上一段。
    let start = starts[i];
    return scenes.map((scene, sceneIndex) => {
      const next = scenes[sceneIndex + 1];
      let stop = end;
      if (next) {
        while (cue < cues.length && cues[cue][0] < next.startMs) cue++;
        if (cue < cues.length) stop = Math.min(end, paragraphStart(cues[cue][1]));
      }
      let body = text.slice(start, stop).trim();
      start = stop;
      if (!sceneIndex && outline.explicit && body.startsWith(chapter.title)) {
        const rest = body.slice(chapter.title.length);
        if (/^[。\r\n]/.test(rest)) body = rest.slice(1).trimStart();
      }
      return { chapter, number: outline.explicit ? undefined : i + 1, scene, sceneIndex, text: body };
    });
  });
}

function ScreenEditor({ item, anchorMs, scene, onSave, onCancel }: {
  item: KnowledgeItem; anchorMs: number; scene: ScreenText; onSave: (text: string) => void; onCancel: () => void;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(scene.text);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const original = scene.originalText ?? scene.text;
  async function save() {
    setSaving(true);
    setError("");
    try {
      const response = await fetch("/api/transcripts/screen/correct", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ itemId: item.id, updatedAt: item.updatedAt, anchorMs,
          startMs: scene.startMs, expectedText: scene.text, text: draft }),
      });
      const data = await response.json();
      if (!response.ok) throw new Error(data.error);
      onSave(data.text);
      window.dispatchEvent(new Event("video-screen-indexed"));
    } catch (cause) {
      setSaving(false);
      setError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.correctScreen", t("library.correctScreen"), cause);
    }
  }
  return <>
    <textarea aria-label={t("library.correctScreen")} autoFocus rows={Math.max(3, Math.min(8, original.split("\n").length + 1))}
      className="mt-1 block w-full resize-y rounded-md border border-border bg-background px-2 py-1.5 text-sm leading-6"
      value={draft} disabled={saving} onChange={event => setDraft(event.target.value)} />
    {error && <div role="alert" className="mt-1 text-destructive">{error}</div>}
    <div className="mt-2 flex flex-wrap items-center gap-2">
      {scene.originalText !== undefined && <button type="button" disabled={saving || draft === original}
        onClick={() => setDraft(original)} className="mr-auto text-primary hover:underline disabled:opacity-50">
        {t("library.restoreScreen")}
      </button>}
      <button type="button" disabled={saving} onClick={onCancel} className="rounded px-2 py-1 hover:bg-accent">
        {t("common.cancel")}
      </button>
      <button type="button" disabled={saving || draft === scene.text} onClick={save}
        className="rounded bg-primary px-3 py-1 text-primary-foreground disabled:opacity-50">
        {saving ? t("library.saving") : t("common.save")}
      </button>
    </div>
  </>;
}

function VideoChapter({ chapter, frame, loadFrame, onLocate, note, children, editing }: {
  chapter: Chapter; frame?: Frame; loadFrame: (startMs: number) => void; onLocate: () => void;
  note?: NoteStep; children?: ReactNode; editing?: boolean;
}) {
  const { t } = useTranslation();
  const row = useRef<HTMLLIElement>(null);
  const startMs = note?.scene?.startMs ?? chapter.startMs;
  const time = formatDuration(startMs) + (note?.scene ? "." + String(startMs % 1000).padStart(3, "0") : "");
  useEffect(() => {
    if (frame) return;
    const observer = new IntersectionObserver(([entry]) => {
      if (!entry.isIntersecting) return;
      observer.disconnect();
      loadFrame(startMs);
    });
    observer.observe(row.current!);
    return () => observer.disconnect();
  }, [startMs, frame, loadFrame]);

  const preview = (
    <span className={`relative flex shrink-0 items-center justify-center overflow-hidden rounded-md bg-muted ${note ? "aspect-video w-full" : "h-14 w-24"}`}>
      {frame?.url ? <img src={frame.url} alt="" className="h-full w-full bg-black object-contain" />
        : frame?.error && <ImageOffIcon aria-hidden="true" className="h-4 w-4 text-muted-foreground" />}
      <span className={`absolute rounded bg-black/75 tabular-nums text-white ${note ? "bottom-2 right-2 px-2 py-1 text-xs" : "bottom-0.5 right-0.5 px-1 text-[11px]"}`}>{time}</span>
    </span>
  );
  const retry = frame?.error && <button type="button" title={frame.error} onClick={() => loadFrame(startMs)}
    className="shrink-0 rounded-md px-2 py-1 text-xs text-primary hover:bg-accent">
    {t("library.retryChapterFrame")}
  </button>;
  if (note) {
    const title = note.sceneIndex ? t("library.sceneNumber", { count: note.sceneIndex + 1 }) : chapter.title;
    const jump = t("library.jumpToChapter", { title, time });
    return (
      <li ref={row} className="flex flex-col gap-4 py-6 sm:flex-row sm:items-start sm:gap-6">
        <div className="w-full shrink-0 sm:w-2/5">
          <button type="button" onClick={onLocate} disabled={editing} aria-label={jump} title={jump}
            className="block w-full rounded-md hover:ring-2 hover:ring-primary">{preview}</button>
          {retry}
        </div>
        <div className="min-w-0 flex-1 break-words">
          <h3 className="mb-2 text-base font-semibold">
            {!note.sceneIndex && note.number && <span className="mr-2 text-sm tabular-nums text-primary">{String(note.number).padStart(2, "0")}</span>}
            {title}
          </h3>
          {note.text && <p className="whitespace-pre-wrap text-sm leading-7">{note.text}</p>}
          {children}
        </div>
      </li>
    );
  }
  return (
    <li ref={row} className="flex min-w-0 items-center gap-1">
      <button type="button" onClick={onLocate}
        className="flex min-w-0 flex-1 items-center gap-3 rounded-lg p-1.5 text-left hover:bg-accent">
        {preview}
        <span className="line-clamp-2 break-words text-sm">{chapter.title}</span>
      </button>
      {retry}
    </li>
  );
}

function ExportNotes({ title, notes, loadFrame, loadScreenFrame, editing }: {
  editing: boolean;
  title: string; notes: NoteStep[];
  loadFrame: (startMs: number, exporting: boolean) => Promise<Frame>;
  loadScreenFrame: (startMs: number, exporting: boolean) => Promise<Frame>;
}) {
  const { t } = useTranslation();
  const [progress, setProgress] = useState<string>();
  const pending = useRef<AbortController>();
  useEffect(() => () => pending.current?.abort(), []);
  const label = t("library.exportVideoNotes", "导出 Markdown");
  async function download() {
    const controller = new AbortController();
    pending.current = controller;
    setProgress(`0 / ${notes.length}`);
    try {
      const entries = [];
      const failures: string[] = [];
      for (const [index, { chapter, scene, sceneIndex, text }] of notes.entries()) {
        const at = scene?.startMs ?? chapter.startMs;
        const { image, error } = await (scene ? loadScreenFrame : loadFrame)(at, true);
        if (controller.signal.aborted) return;
        if (image) entries.push({
          title: sceneIndex ? t("library.sceneNumber", { count: sceneIndex + 1 }) : chapter.title,
          startMs: sceneIndex ? at : chapter.startMs, subheading: !!sceneIndex, scene, text, image,
        });
        else failures.push(`${index + 1} · ${formatDuration(at)}  ${error}`);
        setProgress(`${index + 1} / ${notes.length}`);
      }
      if (failures.length) {
        throw new Error(t("library.notesIncomplete", { count: failures.length, success: entries.length, total: notes.length }) + "\n" + failures.join("\n"));
      }
      const archive = await buildVideoNotes(title, entries, t("library.screenText"), {
        missingScreen: t("library.screenEmpty"),
        missingNarration: t("library.narrationMissing"),
        correctedBadge: t("library.screenCorrected"),
      });
      if (!controller.signal.aborted) downloadVideoNotes(title, archive);
    } catch (error) {
      if (!controller.signal.aborted) reportOperationError("library.exportVideoNotes", label, error);
    } finally {
      if (!controller.signal.aborted) setProgress(undefined);
    }
  }
  return (
    <button type="button" disabled={editing || progress !== undefined} onClick={download}
      title={t("library.videoNotesZip")} aria-label={label}
      className="inline-flex items-center gap-1.5 rounded-md bg-primary/10 px-3 py-2 text-xs font-medium text-primary hover:bg-primary/20 disabled:cursor-wait">
      <DownloadIcon aria-hidden="true" className="h-4 w-4" />
      {progress === undefined ? label : <span aria-live="polite" className="tabular-nums">{progress}</span>}
    </button>
  );
}

function ScreenIndex({ item, chapters, onResult, running, setRunning, editing }: {
  running: boolean; setRunning: (value: boolean) => void; editing: boolean;
  item: KnowledgeItem; chapters: Chapter[]; onResult: (chapter: Chapter, screen: ChapterScreen) => void;
}) {
  const { t } = useTranslation();
  const pending = useRef<AbortController>();
  useEffect(() => () => pending.current?.abort(), []);
  const scanScenes = chapters.every(chapter => !!chapter.screen);
  const remaining = chapters.filter(chapter => scanScenes ? !chapter.screen?.scanned : !chapter.screen);
  const added = chapters.reduce((sum, chapter) => sum + (chapter.screen?.scenes?.length ?? 0), 0);
  const label = scanScenes ? t("library.scanScenes", "补扫场景变化") : t("library.readScreen", "识别画面文字");

  async function recognize() {
    const controller = new AbortController();
    pending.current = controller;
    setRunning(true);
    const failures: string[] = [];
    let completed = 0;
    for (const chapter of remaining) {
      try {
        while (!controller.signal.aborted) {
          const response = await fetch("/api/transcripts/screen", {
            method: "POST", headers: { "Content-Type": "application/json" }, signal: controller.signal,
            body: JSON.stringify({ itemId: item.id, updatedAt: item.updatedAt, startMs: chapter.startMs, scanScenes }),
          });
          const result = await response.json();
          if (!response.ok) throw new Error(result.error);
          if (scanScenes && typeof result.scanned !== "boolean") throw new Error(t("library.sceneUnsupported"));
          onResult(chapter, result);
          if (!scanScenes || result.scanned) {
            completed++;
            break;
          }
        }
        if (controller.signal.aborted) break;
      } catch (error) {
        if (controller.signal.aborted) break;
        failures.push(`${formatDuration(chapter.startMs)}  ${error instanceof Error ? error.message : String(error)}`);
      }
    }
    if (completed || scanScenes) window.dispatchEvent(new Event("video-screen-indexed"));
    if (failures.length) {
      reportOperationError(scanScenes ? "library.scanScenes" : "library.readScreen", label, [
        t(scanScenes ? "library.sceneFailures" : "library.screenFailures", { success: completed, count: failures.length }), ...failures,
      ].join("\n"));
    }
    if (!controller.signal.aborted) setRunning(false);
  }

  return (
    <div className="flex flex-wrap items-center gap-3 border-b border-border/60 py-3 text-xs">
      <ScanTextIcon aria-hidden="true" className="h-4 w-4 shrink-0 text-primary" />
      <div className="min-w-36 flex-1 leading-5 text-muted-foreground">
        {!scanScenes ? t("library.screenHint") : remaining.length
          ? t("library.sceneHint", { count: added }) : t("library.sceneComplete", { count: added })}
      </div>
      <span aria-live="polite" className="tabular-nums text-muted-foreground">
        {(!scanScenes || running || remaining.length < chapters.length) && `${chapters.length - remaining.length} / ${chapters.length}`}
      </span>
      {!!remaining.length && <button type="button" onClick={recognize} disabled={running || editing}
        className="rounded-md bg-primary/10 px-3 py-2 font-medium text-primary hover:bg-primary/20 disabled:cursor-wait">
        {running ? t(scanScenes ? "library.scanningScenes" : "library.readingScreen") : label}
      </button>}
    </div>
  );
}

export function TranscriptChapters({ item, initiallyOpen }: { item: KnowledgeItem; initiallyOpen: boolean }) {
  const { t } = useTranslation();
  const [outline, setOutline] = useState<Outline>();
  const [expanded, setExpanded] = useState(initiallyOpen);
  const [loadError, setLoadError] = useState("");
  const [retry, setRetry] = useState(0);
  const [notesOpen, setNotesOpen] = useState(false);
  const [editing, setEditing] = useState<ScreenText>();
  const [scanning, setScanning] = useState(false);
  const closeNotes = useCallback(() => {
    setNotesOpen(false);
    setScanning(false);
  }, []);
  const notes = useMemo(() => notesOpen && outline?.chapters ? tutorialSteps(item.transcript!, outline) : undefined,
    [notesOpen, outline, item.transcript]);
  const label = t("library.transcriptChapters");
  // 同一批画面可能因附件缺失一起失败，合并提示并保留各个时间点的原因。
  const [failures, setFailures] = useState<string[]>([]);
  const onFailure = useCallback((detail: string) => setFailures(previous => [...previous, detail]), []);
  const { frames, loadFrame } = useChapterFrames(item, onFailure);
  const { frames: screenFrames, loadFrame: loadScreenFrame } = useChapterFrames(item, onFailure, true);
  useEffect(() => {
    if (!failures.length) return;
    const timer = window.setTimeout(() => {
      reportOperationError("library.chapterPreview", t("library.chapterPreview"), failures.join("\n"));
      setFailures([]);
    }, 350);
    return () => window.clearTimeout(timer);
  }, [failures, t]);
  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      setLoadError("");
      try {
        const response = await fetch("/api/transcripts/chapters", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ itemId: item.id }), signal: controller.signal,
        });
        const data = await response.json();
        if (!response.ok) throw new Error(data.error);
        if (!controller.signal.aborted) setOutline(data);
      } catch (error) {
        if (controller.signal.aborted) return;
        setLoadError(String(error));
        reportOperationError("library.transcriptChapters", label, error);
      }
    }
    void load();
    return () => controller.abort();
  }, [item.id, retry, label]);

  if (loadError) return <div className="max-h-[35%] overflow-y-auto">
    <LoadErrorState message={loadError} onRetry={() => setRetry(n => n + 1)} />
  </div>;
  if (!outline?.chapters?.length || outline.updatedAt !== item.updatedAt) return null;
  const heading = outline.explicit ? label : t("library.transcriptTimeIndex");
  const localVideo = item.itemType === "video" && extractLocalAssetRef(item.content, "local-video") && !outline.chapters[0].playbackUrl;
  const chapters = outline.chapters;
  const notesLabel = t("library.videoNotes", "图文笔记");
  function updateScreen(chapter: Chapter, screen: ChapterScreen) {
    setOutline(current => ({ ...current!, chapters: current!.chapters!.map(ch =>
      ch.startMs === chapter.startMs ? { ...ch, screen } : ch) }));
  }
  function saveCorrection(chapter: Chapter, scene: ScreenText, text: string) {
    const original = scene.originalText ?? scene.text;
    const corrected = { ...scene, text, originalText: text === original ? undefined : original };
    const screen = chapter.screen!;
    updateScreen(chapter, scene === screen ? corrected : {
      ...screen, scenes: screen.scenes!.map(s => s === scene ? corrected : s),
    });
    setEditing(undefined);
  }
  function locate(chapter: Chapter, sceneMs?: number) {
    closeNotes();
    setExpanded(false);
    useKnowledgeStore.setState({ transcriptTarget: {
      id: item.id, text: sceneMs === undefined ? chapter.title : "",
      index: sceneMs === undefined ? transcriptMatchIndex(item.transcript!, chapter.title, chapter.textOffset) : 0,
      startMs: chapter.playbackUrl ? undefined : sceneMs ?? chapter.startMs,
    } });
  }
  return (
    <nav aria-label={heading} className="shrink-0 border-b border-border/60 px-5 py-1">
      <div className="flex items-center gap-2">
        <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}
          className="flex min-w-0 flex-1 items-center gap-2 rounded-md px-1 py-1.5 text-xs font-medium hover:bg-accent">
          <ListVideoIcon aria-hidden="true" className="h-4 w-4 text-primary" />
          {heading}
          <span className="text-muted-foreground">{outline.chapters.length}</span>
          <ChevronDownIcon aria-hidden="true" className={`ml-auto h-4 w-4 ${expanded ? "rotate-180" : ""}`} />
        </button>
        {localVideo && <button type="button" aria-haspopup="dialog" onClick={() => setNotesOpen(true)}
          className="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1.5 text-xs font-medium text-primary hover:bg-accent">
          <BookOpenIcon aria-hidden="true" className="h-4 w-4" />
          {notesLabel}
        </button>}
      </div>
      <ol hidden={!expanded} className={`overflow-y-auto overscroll-contain pb-1 ${!expanded ? "hidden" : localVideo
        ? "grid max-h-[min(28vh,14rem)] grid-cols-[repeat(auto-fill,minmax(min(100%,19rem),1fr))] gap-x-3"
        : "max-h-[min(20vh,12rem)]"}`}>
        {outline.chapters.map(chapter => {
          if (localVideo) return <VideoChapter key={chapter.startMs} chapter={chapter} frame={frames[chapter.startMs]} loadFrame={loadFrame} onLocate={() => locate(chapter)} />;
          const time = formatDuration(chapter.startMs);
          return <li key={chapter.startMs} className="flex items-center gap-2">
            <button type="button" onClick={() => locate(chapter)}
              className="flex min-w-0 flex-1 items-baseline gap-3 rounded-md px-2 py-1.5 text-left text-sm hover:bg-accent">
              <span className="shrink-0 text-xs tabular-nums text-primary">{time}</span>
              <span className="truncate">{chapter.title}</span>
            </button>
            {chapter.playbackUrl && <a href={chapter.playbackUrl} target="_blank" rel="noopener noreferrer"
              aria-label={t("library.openOriginalAt", { title: chapter.title, time })}
              className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1.5 text-xs text-primary hover:bg-accent">
              <ExternalLinkIcon className="h-3.5 w-3.5" aria-hidden="true" />
              {t("library.openOriginalVideo")}
            </a>}
          </li>;
        })}
      </ol>
      {localVideo && <Modal isOpen={!!notes} onClose={closeNotes} showCloseButton={!editing} closeOnBackdrop={!editing} closeOnEscape={!editing} size="2xl" title={notesLabel} subtitle={item.title}
        headerActions={notes && <ExportNotes editing={!!editing} title={item.title} notes={notes} loadFrame={loadFrame} loadScreenFrame={loadScreenFrame} />}
        contentClassName="overflow-y-auto overscroll-contain px-5 sm:px-8">
        {notes && <ScreenIndex item={item} chapters={chapters} onResult={updateScreen}
          running={scanning} setRunning={setScanning} editing={!!editing} />}
        <ol className="divide-y divide-border/60">
          {notes?.map(note => {
            const { chapter, scene } = note;
            return <VideoChapter key={`${chapter.startMs}-${scene?.startMs ?? "preview"}`} chapter={chapter}
              frame={scene ? screenFrames[scene.startMs] : frames[chapter.startMs]}
              loadFrame={scene ? loadScreenFrame : loadFrame} onLocate={() => locate(chapter, scene?.startMs)} note={note} editing={!!editing}>
              {scene && <div className="mt-3 rounded-md bg-muted/60 px-3 py-2 text-xs leading-5">
                <div className="mb-1 flex items-center gap-2 font-medium text-muted-foreground">
                  {t("library.screenText")}
                  {scene.originalText !== undefined && <span className="text-primary">{t("library.screenCorrected")}</span>}
                  {editing !== scene && <button type="button" disabled={scanning || !!editing} onClick={() => setEditing(scene)}
                    className="ml-auto rounded px-1 text-primary hover:underline disabled:opacity-50">{t("library.correctScreen")}</button>}
                </div>
                {editing === scene ? <ScreenEditor item={item} scene={scene} anchorMs={note.sceneIndex ? scene.startMs : chapter.startMs}
                  onCancel={() => setEditing(undefined)} onSave={text => saveCorrection(chapter, scene, text)} />
                  : <p className="select-text whitespace-pre-wrap">{scene.text || t("library.screenEmpty")}</p>}
              </div>}
            </VideoChapter>;
          })}
        </ol>
      </Modal>}
    </nav>
  );
}
