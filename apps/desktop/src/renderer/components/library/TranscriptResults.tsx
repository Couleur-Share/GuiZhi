import { useEffect, useState } from "react";
import { AudioLinesIcon, ChevronDownIcon, ExternalLinkIcon, NotebookTextIcon, ScanTextIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import { isWebRuntime } from "../../runtime";
import { useKnowledgeStore } from "../../stores/knowledge.store";
import { useLibraryWorkflowStore } from "../../stores/library-workflow.store";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";
import { highlightText } from "./highlight-text";
import { FrameNotes, frameTime } from "./FrameNotes";

type Match = {
  snippet: string;
  matchText: string;
  textOffset: number;
};
type TextPassage = Match & { startMs?: number; playbackUrl?: string };
type NotePassage = { noteId: number; startMs: number; secondStartMs?: number; question?: Match; answer?: Match; correction?: Match };
type Passage = TextPassage | NotePassage;
type Hit = { matchKind: "screen" | "transcript" | "frameNote"; id: string; title: string; updatedAt: number; passageCount: number; passages: Passage[] };

function formatPosition(ms: number) {
  const seconds = Math.floor(ms / 1000);
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}
type Page = { entries: Hit[]; total: number; nextCursor: string | null };
type Props = { onOpen?: () => void };

async function loadTranscripts(body: string, signal?: AbortSignal): Promise<Page> {
  const response = await fetch("/api/search/transcripts", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body,
    signal,
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error);
  return data;
}

function TranscriptGroup({ hit, query, open, refresh }: {
  hit: Hit;
  query: string;
  open: (passage: Passage) => void;
  refresh: () => void;
}) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  const [extra, setExtra] = useState<Passage[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const passages = [...hit.passages, ...extra];
  const multiple = hit.passageCount > 1;
  const title = hit.title || t("library.untitled");

  async function more() {
    setLoading(true);
    setError("");
    try {
      const result = await loadTranscripts(JSON.stringify({
        ...JSON.parse(query), transcriptItemId: hit.id, passageOffset: passages.length,
      }));
      const next = result.entries[0];
      if (!next || next.updatedAt !== hit.updatedAt) {
        refresh();
        return;
      }
      setExtra((old) => [...old, ...next.passages]);
    } catch (cause) {
      setError(String(cause));
      reportOperationError("library.transcriptMatches", t("library.morePassages"), cause);
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="border-b border-border/50 last:border-0">
      {multiple && (
        <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}
          className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm font-medium hover:bg-accent">
          <span className="truncate">{title}</span>
          <span className="ml-auto shrink-0 text-xs text-primary">
            {t(hit.matchKind === "frameNote" ? "library.noteMatchCount" : "library.passageCount", { count: hit.passageCount })}
          </span>
          <ChevronDownIcon className={expanded ? "h-4 w-4 rotate-180" : "h-4 w-4"} aria-hidden="true" />
        </button>
      )}
      {(expanded ? passages : passages.slice(0, 1)).map((p, index) => "noteId" in p ? (
        <button key={p.noteId} type="button" onClick={() => open(p)}
          className="block w-full rounded-md px-2 py-2 text-left hover:bg-accent">
          <span className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
            <span className="rounded bg-primary/10 px-1.5 text-xs tabular-nums text-primary">
              {frameTime(p.startMs)}{p.secondStartMs !== undefined && ` · ${frameTime(p.secondStartMs)}`}
            </span>
            {!multiple && <span className="truncate text-sm font-medium">{title}</span>}
          </span>
          {(["question", "answer", "correction"] as const).map(field => {
            const line = p[field];
            return line && <span key={field} className="mt-1 block break-words text-xs leading-5 text-muted-foreground">
              <span className="mr-1.5 font-medium text-foreground">{t(field === "question" ? "library.noteQuestion" : field === "answer" ? "library.noteAnswer" : "library.noteCorrection")}</span>
              {highlightText(line.snippet, line.matchText)}
            </span>;
          })}
        </button>
      ) : (
        <div key={p.startMs ?? p.textOffset} className="flex items-center gap-1">
          <button type="button" onClick={() => open(p)}
            className="min-w-0 flex-1 rounded-md px-2 py-1.5 text-left hover:bg-accent">
            <span className="flex items-baseline gap-2">
              {p.startMs !== undefined ? (
                <span className="shrink-0 rounded bg-primary/10 px-1.5 text-xs tabular-nums text-primary">
                  {formatPosition(p.startMs)}{hit.matchKind === "screen" && `.${String(p.startMs % 1000).padStart(3, "0")}`}
                </span>
              ) : multiple && <span className="text-xs tabular-nums text-muted-foreground">#{index + 1}</span>}
              {multiple ? (
                <span className="min-w-0 break-words text-xs leading-5 text-muted-foreground">
                  {highlightText(p.snippet, p.matchText)}
                </span>
              ) : <span className="truncate text-sm font-medium">{title}</span>}
            </span>
            {!multiple && (
              <span className="mt-0.5 block break-words text-xs leading-5 text-muted-foreground">
                {highlightText(p.snippet, p.matchText)}
              </span>
            )}
          </button>
          {p.playbackUrl && p.startMs !== undefined && (
            <a href={p.playbackUrl} target="_blank" rel="noopener noreferrer"
              aria-label={t("library.openOriginalAt", { title, time: formatPosition(p.startMs) })}
              className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-2 text-xs text-primary hover:bg-accent">
              <ExternalLinkIcon className="h-3.5 w-3.5" aria-hidden="true" />
              {t("library.openOriginalVideo")}
            </a>
          )}
        </div>
      ))}
      {expanded && passages.length < hit.passageCount && (
        error ? <LoadErrorState message={error} onRetry={() => void more()} /> : (
          <button type="button" disabled={loading} onClick={() => void more()}
            className="px-2 py-2 text-xs text-primary hover:underline disabled:opacity-50">
            {t(hit.matchKind === "frameNote" ? "library.moreNoteMatches" : "library.morePassages")} ({passages.length}/{hit.passageCount})
          </button>
        )
      )}
    </div>
  );
}

export function TranscriptResults({ onOpen }: Props) {
  const query = useKnowledgeStore((s) =>
    isWebRuntime() && s.scope !== "trash" && s.searchQuery.trim()
      ? JSON.stringify({
          search: s.searchQuery.trim(),
          scope: s.scope,
          collectionId: s.collectionId,
          tagId: s.tagId,
          platform: s.platform,
          staleUnreviewed: s.staleUnreviewed,
        })
      : "",
  );
  return query ? <div className="max-h-[45vh] shrink-0 overflow-y-auto empty:hidden">
    <TranscriptMatches key={query} query={query} onOpen={onOpen} />
    <TranscriptMatches key={`notes:${query}`} query={JSON.stringify({ ...JSON.parse(query), notesOnly: true })} notes onOpen={onOpen} />
    <TranscriptMatches key={`screen:${query}`} query={JSON.stringify({ ...JSON.parse(query), screenOnly: true })} screen onOpen={onOpen} />
  </div> : null;
}

function TranscriptMatches({ query, onOpen, screen, notes }: Props & { query: string; screen?: boolean; notes?: boolean }) {
  const { t } = useTranslation();
  const entries = useKnowledgeStore((s) => s.entries);
  const [page, setPage] = useState<Page>();
  const [cursor, setCursor] = useState<string | null>(null);
  const [retry, setRetry] = useState(0);
  const [collapsed, setCollapsed] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [pending, setPending] = useState(false);
  const [target, setTarget] = useState<{ itemId: string; videoTitle: string; match: NotePassage }>();
  const labelKey = notes ? "library.frameNotes" : screen ? "library.screenText" : "library.transcriptMatches";
  const label = t(labelKey);
  const Icon = notes ? NotebookTextIcon : screen ? ScanTextIcon : AudioLinesIcon;

  useEffect(() => {
    if (!screen && !notes) return;
    const event = notes ? "video-note-indexed" : "video-screen-indexed";
    const refresh = () => { setCursor(null); setRetry(n => n + 1); };
    window.addEventListener(event, refresh);
    return () => window.removeEventListener(event, refresh);
  }, [screen, notes]);

  // 普通列表刷新（编辑、移入回收站等）时丢弃旧的转写页和游标。
  useEffect(() => {
    setCursor(null);
    setPage(undefined);
  }, [entries]);

  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      setPending(true);
      setLoadError("");
      try {
        const data = await loadTranscripts(JSON.stringify({ ...JSON.parse(query), cursor }), controller.signal);
        if (!controller.signal.aborted) {
          setPage((old) => cursor && old
            ? { ...data, entries: [...old.entries, ...data.entries] }
            : data);
        }
      } catch (error) {
        if (controller.signal.aborted) return;
        setLoadError(String(error));
        reportOperationError(labelKey, label, error);
      } finally {
        if (!controller.signal.aborted) setPending(false);
      }
    }
    const timer = window.setTimeout(() => void load(), cursor ? 0 : 180);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [query, cursor, entries, retry, label, labelKey]);

  async function open(hit: Pick<Hit, "id" | "updatedAt">, passage: Pick<TextPassage, "matchText" | "textOffset" | "startMs" | "playbackUrl">, results: Hit[]) {
    const store = useKnowledgeStore.getState();
    if (!(await store.selectItem(hit.id, {
      text: screen ? "" : passage.matchText, textOffset: screen ? 0 : passage.textOffset,
      startMs: passage.playbackUrl ? undefined : passage.startMs, updatedAt: hit.updatedAt,
    }))) {
      const error = useKnowledgeStore.getState().detailError;
      if (error) reportOperationError(labelKey, label, error);
      return;
    }
    store.clearSelection();
    if (onOpen) {
      useLibraryWorkflowStore.setState({ reviewIds: results.map((entry) => entry.id), skipped: [] });
      onOpen();
    }
  }

  // 修改补充后可能不再命中当前搜索，详情仍应保留到用户关闭。
  const dialog = target && <FrameNotes {...target} onClose={() => setTarget(undefined)}
    onSeek={(startMs, updatedAt) => void open({ id: target.itemId, updatedAt },
      { startMs, matchText: "", textOffset: 0 }, page?.entries ?? [])} />;
  if (loadError) {
    return <>{dialog}<LoadErrorState message={loadError} onRetry={() => setRetry((n) => n + 1)} /></>;
  }
  if (!page?.total) return <>{dialog}</>;
  return <>
    {dialog}
    <section aria-label={label} className="shrink-0 border-b border-border bg-accent/20 px-3 py-1.5">
      <button type="button" aria-expanded={!collapsed} onClick={() => setCollapsed(!collapsed)}
        className="flex w-full items-center gap-2 py-1 text-xs font-medium text-primary">
        <Icon className="h-4 w-4" aria-hidden="true" />
        {label}
        <span className="tabular-nums text-muted-foreground">{notes ? t("library.noteVideoCount", { count: page.total }) : page.total}</span>
        <ChevronDownIcon aria-hidden="true" className={collapsed ? "ml-auto h-4 w-4 -rotate-90" : "ml-auto h-4 w-4"} />
      </button>
      {!collapsed && (
        <div>
          {page.entries.map((hit) => (
            <TranscriptGroup key={`${hit.id}:${hit.updatedAt}:${retry}`} hit={hit} query={query}
              open={(passage) => "noteId" in passage
                ? setTarget({ itemId: hit.id, videoTitle: hit.title, match: passage })
                : void open(hit, passage, page.entries)}
              refresh={() => { setCursor(null); setRetry((n) => n + 1); }} />
          ))}
          {page.nextCursor && (
            <button type="button" disabled={pending} onClick={() => setCursor(page.nextCursor)}
              className="px-2 py-1 text-xs text-primary hover:underline disabled:opacity-50">
              {notes ? t("library.moreNoteMatches") : screen ? t("library.moreScreen") : t("library.moreTranscripts")}
            </button>
          )}
        </div>
      )}
    </section>
  </>;
}
