import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { isWebRuntime } from "../../runtime";
import { translate } from "../../i18n";
import { reportOperationError } from "../../stores/operation-error.store";
import { useWikiStore } from "../../stores/wiki.store";
import { frameTime } from "../library/FrameNotes";
import { Button } from "../ui/Button";

type NoteChange = {
  itemId: string;
  title: string;
  startMs: number;
  before: string;
  after: string;
  review: boolean;
  local: boolean;
};
export type WikiChanges = Record<string, NoteChange[]>;

export function useWikiNoteChanges() {
  const catalog = useWikiStore(state => state.catalog);
  const [changes, setChanges] = useState<WikiChanges>({});
  const [loadError, setLoadError] = useState("");
  const [revision, setRevision] = useState(0);
  const retry = () => setRevision(value => value + 1);

  useEffect(() => {
    if (!isWebRuntime() || !catalog.length) return;
    const controller = new AbortController();
    const { signal } = controller;
    const load = async () => {
      try {
        const response = await fetch("/api/wiki/note-changes", { signal });
        const result = await response.json();
        if (!response.ok) throw new Error(result.error);
        if (!signal.aborted) {
          setChanges(result);
          setLoadError("");
        }
      } catch (error) {
        if (signal.aborted) return;
        setLoadError(String(error));
        reportOperationError("wiki.checkNotes", translate("wiki.checkNotesAction", "核对 Wiki 笔记来源"), error);
      }
    };
    void load();
    window.addEventListener("video-note-indexed", retry, { signal });
    window.addEventListener("focus", retry, { signal });
    return () => controller.abort();
  }, [catalog, revision]);

  return { changes, loadError, retry };
}

export function WikiNoteChanges({ entries }: { entries: NoteChange[] }) {
  const { t } = useTranslation();
  const compiling = useWikiStore(state => state.isCompiling);
  const ids = [...new Set(entries.filter(c => !c.review && !c.local).map(c => c.itemId))];
  const preview = () => window.dispatchEvent(new CustomEvent("wiki-compile-preview", {
    detail: { noteItemIds: ids },
  }));

  return (
    <section className="mb-4 rounded-xl border border-amber-500/35 bg-amber-500/5 px-4 py-3 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-medium text-amber-800 dark:text-amber-300">
          {t("wiki.noteWarning", { count: entries.length })}
        </h3>
        {ids.length > 0 && <Button variant="secondary" disabled={compiling} onClick={preview}>
          {t("wiki.notePreview")}
        </Button>}
      </div>
      <div className="max-h-64 overflow-auto">
        {entries.map((entry, index) => (
          <details key={index} open={entries.length === 1} className="mt-2 text-xs leading-5">
            <summary className="cursor-pointer break-words text-muted-foreground">
              {entry.title} · {frameTime(entry.startMs)}
            </summary>
            <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 whitespace-pre-wrap [overflow-wrap:anywhere]">
              <dt className="text-muted-foreground">{t("wiki.noteBefore")}</dt>
              <dd>{entry.before || t("wiki.noteBlank")}</dd>
              <dt className="font-medium text-primary">{t("wiki.noteAfter")}</dt>
              <dd>{entry.after || t("wiki.noteBlank")}</dd>
            </dl>
            {entry.local && !entry.review && <p className="mt-1 text-muted-foreground">{t("wiki.noteLocal")}</p>}
          </details>
        ))}
      </div>
      {entries.every(c => c.review) && <p className="mt-2 text-xs">{t("wiki.noteReview")}</p>}
    </section>
  );
}
