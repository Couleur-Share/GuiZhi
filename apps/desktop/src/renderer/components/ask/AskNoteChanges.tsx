import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { isWebRuntime } from "../../runtime";
import { translate } from "../../i18n";
import type { QaSourceRef } from "../../services/knowledge-ai/qa";
import { useAskStore, type AskMessage } from "../../stores/ask.store";
import { reportOperationError } from "../../stores/operation-error.store";
import { NewerAnswer, type originalAnswers } from "./AnswerComparison";
import { ConfirmDialog } from "../ui/ConfirmDialog";

type NoteStatus = { itemId: string; version: string; correction: string; local: boolean };
type StatusMap = Record<number, NoteStatus>;

function citations(message: AskMessage) {
  return message.status === "done" ? message.sources.filter(source =>
    source.kind === "item" && !source.cleared && !source.evidence?.cleared && source.evidence?.position?.noteId,
  ) : [];
}

// 每个会话按笔记去重。流式输出期间不随每个字重新请求。
export function useAskNoteStatus(messages: AskMessage[], sessionId: string | null) {
  const refs = new Map<string, { itemId: string; noteId: number }>();
  if (isWebRuntime()) {
    for (const message of messages) {
      for (const source of citations(message)) {
        const noteId = source.evidence!.position!.noteId!;
        refs.set(`${noteId}:${source.refId}`, { itemId: source.refId, noteId });
      }
    }
  }
  const key = JSON.stringify([...refs.values()]);
  const [result, setResult] = useState<{ key: string; sessionId: string | null; data: StatusMap }>();
  const [loadError, setLoadError] = useState("");
  const [revision, setRevision] = useState(0);
  const retry = () => setRevision(n => n + 1);
  useEffect(() => {
    setLoadError("");
    if (key === "[]") return;
    const controller = new AbortController();
    const { signal } = controller;
    const load = async () => {
      const ids = JSON.parse(key);
      const data: StatusMap = {};
      for (let i = 0; i < ids.length; i += 500) {
        const response = await fetch("/api/ask/note-status", {
          method: "POST", headers: { "Content-Type": "application/json" }, signal,
          body: JSON.stringify({ refs: ids.slice(i, i + 500) }),
        });
        const batch = await response.json();
        if (!response.ok) throw new Error(batch.error);
        Object.assign(data, batch);
      }
      if (!signal.aborted) setResult({ key, sessionId, data });
    };
    void load().catch(error => {
      if (signal.aborted) return;
      setLoadError(String(error));
      reportOperationError("ask.noteCheck", translate("ask.historyCheckAction", "核对历史回答引用"), error);
    });
    window.addEventListener("video-note-indexed", retry, { signal });
    window.addEventListener("focus", retry, { signal });
    return () => controller.abort();
  }, [key, sessionId, revision]);
  return { status: result?.key === key && result.sessionId === sessionId ? result.data : undefined, loadError, retry };
}

// 与服务端 matchesNote 共用测试样本。页面只请求笔记标识，旧摘录留在本地比较。
function noteStatus(source: QaSourceRef, current?: NoteStatus) {
  if (!current || current.itemId !== source.refId) return "unavailable";
  if (current.local) return "local";
  const { text, position } = source.evidence!;
  if (position?.noteVersion) return position.noteVersion === current.version ? "current" : "changed";
  let before: string;
  if (/^最新人工补充：/.test(text)) {
    const latestMatch = /^最新人工补充：([\s\S]*?)\n问题：/.exec(text);
    if (!latestMatch) return "unknown";
    before = latestMatch[1];
  } else {
    const origMatch = /^(问题：[\s\S]*?)\n原 AI 回答：/.exec(text);
    if (!origMatch) return "unknown";
    const noteMatch = /\n人工补充：([\s\S]*)$/.exec(origMatch[1]);
    before = noteMatch ? noteMatch[1] : "";
  }
  if (/…（已截断）$/.test(before)) return "unknown";
  return before === current.correction ? "current" : "changed";
}

type NoteChange = {
  source: QaSourceRef; noteId: number; current?: NoteStatus;
  reason: Exclude<ReturnType<typeof noteStatus>, "current">;
  newer?: string; stale?: boolean;
};

export function changedNoteSources(message: AskMessage, status?: StatusMap) {
  if (!status) return [];
  return citations(message).flatMap<NoteChange>(source => {
    const noteId = source.evidence!.position!.noteId!;
    const current = status[noteId];
    const reason = noteStatus(source, current);
    if (reason === "current") return [];
    return [{ source, noteId, reason, current: reason === "unavailable" ? undefined : current }];
  });
}

// 笔记复核仅针对用户选中的那篇笔记，不能抵消同一回答里其他笔记或正文的变化。
export function noteChangesByMessage(messages: AskMessage[], originals: ReturnType<typeof originalAnswers>, status?: StatusMap) {
  const changes = new Map(messages.map(m => [m.id, changedNoteSources(m, status)]));
  if (!status) return changes;
  for (let i = messages.length - 1; i >= 0; i--) {
    const turn = messages[i];
    if (!turn.reviewOf || turn.status !== "done" || turn.truncated || !turn.answer.trim()) continue;
    for (const source of citations(turn)) {
      const { noteId, noteVersion } = source.evidence!.position!;
      const current = status[noteId!];
      if (!current || current.local || current.itemId !== source.refId || !noteVersion) continue;
      let old = originals.get(turn.id);
      while (old) {
        const match = changes.get(old.id)?.find(c => c.noteId === noteId && c.current === current);
        if (!match || match.newer) break;
        match.newer = turn.id;
        match.stale = current.version !== noteVersion;
        old = "reviewOf" in old && old.reviewOf ? originals.get(old.id) : undefined;
      }
    }
  }
  return changes;
}

// 版本变更或撤权时卸载旧确认框，避免沿用上一次选择。
function NoteRecheck({ message, noteId, current }: { message: AskMessage; noteId: number; current: NoteStatus }) {
  const { t } = useTranslation();
  const ask = useAskStore(state => state.ask);
  const running = useAskStore(state => state.isRunning);
  const [open, setOpen] = useState(false);
  const confirm = () => {
    setOpen(false);
    void ask(message.question, false, true, { itemId: current.itemId, noteId, version: current.version, messageId: message.id });
  };
  return <>
    <button type="button" disabled={running} className="mt-2 rounded-md bg-primary px-3 py-1 font-medium text-primary-foreground disabled:opacity-50"
      onClick={() => setOpen(true)}>{t("ask.noteRecheck")}</button>
    <ConfirmDialog isOpen={open} onClose={() => setOpen(false)} onConfirm={confirm}
      title={t("ask.noteRecheck")} message={t("ask.noteConfirmHint")}
      confirmText={t("ask.noteAppend")} cancelText={t("common.cancel")} isLoading={running} />
  </>;
}

export function AskNoteChanges({ message, changes }: {
  message: AskMessage;
  changes: NoteChange[];
}) {
  const { t } = useTranslation();
  const pending = changes.filter(c => !c.newer);
  return <>
    {changes.map(({ source, newer, stale }) => newer && <NewerAnswer key={source.ordinal} id={newer} stale={stale} title={source.title} />)}
    {pending.length > 0 && <section data-stale-answer tabIndex={-1} className="mb-3 space-y-2 rounded-lg border border-amber-500/35 bg-amber-500/5 px-3 py-2 text-xs leading-5">
      <p className="font-medium text-amber-800 dark:text-amber-300">{t("ask.noteStale")}</p>
      {pending.map(({ source, noteId, current, reason }) => (
        <details key={source.ordinal} open={pending.length === 1}>
          <summary className="cursor-pointer break-words text-muted-foreground">{source.title} · {t(`ask.noteReason.${reason}`)}</summary>
          <div className="mt-1 max-h-48 space-y-1 overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere]">
            <p className="text-muted-foreground">{t("ask.noteThen")}</p>
            <p>{source.evidence!.text}</p>
            {current && <>
              <p className="font-medium text-primary">{t("ask.noteNow")}</p>
              <p>{current.correction || t("wiki.noteBlank")}</p>
            </>}
          </div>
          {current && !current.local && <NoteRecheck key={current.version} message={message} noteId={noteId} current={current} />}
        </details>
      ))}
    </section>}
  </>;
}
