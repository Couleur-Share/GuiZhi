import { useEffect, useState, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import type { ArticleContext, ArticleMessage } from "@guizhi/shared/types/article-ask";
import { isWebRuntime } from "../../runtime";
import { translate } from "../../i18n";
import { hasScreen, matchesArticle } from "../../services/knowledge-ai/article-qa";
import { qaSourceVersion } from "../../services/knowledge-ai/qa-history";
import type { AskMessage } from "../../stores/ask.store";
import { reportOperationError } from "../../stores/operation-error.store";
import { originalAnswers, type Turn } from "./AnswerComparison";
import type { noteChangesByMessage } from "./AskNoteChanges";
import { LoadErrorState } from "../ui/LoadErrorState";

type Reason = "changed" | "unavailable" | "unknown";
type Change = { reason: Reason; titles?: string[] };

// 只用去重后的来源标识触发检查。流式文本变化不触发读取，切换会话后忽略迟到的结果。
function useVersions<T>(sessionId: string | null, keys: string[], load: (keys: string[], signal: AbortSignal, fail: (error: Error) => void) => Promise<Map<string, T>>, revision?: number) {
  const key = JSON.stringify([...new Set(keys)]);
  const [result, setResult] = useState<{ sessionId: string | null; data: Map<string, T> }>();
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const retry = () => setAttempt(n => n + 1);
  useEffect(() => {
    setLoadError("");
    if (key === "[]") { setResult(undefined); return; }
    const controller = new AbortController();
    const { signal } = controller;
    const fail = (error: Error) => {
      if (signal.aborted) return;
      setLoadError(String(error));
      reportOperationError("ask.historyCheck", translate("ask.historyCheckAction", "核对历史回答引用"), error);
    };
    void load(JSON.parse(key), signal, fail).then(data => {
      if (!signal.aborted) setResult({ sessionId, data });
    }).catch(fail);
    window.addEventListener("focus", retry, { signal });
    window.addEventListener("wiki-contributions-updated", retry, { signal });
    window.addEventListener("video-note-indexed", retry, { signal });
    return () => controller.abort();
  }, [sessionId, key, keys.length, revision, attempt, load]);
  return { data: result?.sessionId === sessionId ? result.data : undefined, loadError, retry };
}

async function knowledgeVersions(keys: string[], signal: AbortSignal) {
  const data = new Map<string, Reason | "current">();
  for (let i = 0; i < keys.length; i += 100) {
    const batch = keys.slice(i, i + 100);
    const response = await fetch("/api/ask/source-status", {
      method: "POST", headers: { "Content-Type": "application/json" }, signal,
      body: JSON.stringify(batch.map(key => JSON.parse(key))),
    });
    const statuses = await response.json();
    if (!response.ok) throw new Error(statuses.error);
    if (!Array.isArray(statuses) || statuses.length !== batch.length ||
        statuses.some(s => !["current", "changed", "unknown", "unavailable"].includes(s))) {
      throw new Error(translate("ask.historyCheckFailed", "无法核对追问引用，请重试"));
    }
    batch.forEach((key, index) => data.set(key, statuses[index]));
  }
  return data;
}

// 沿明确的复核关系回溯。来源再次变化时只保留最新版的复核入口，旧版跳到该提醒。
function reviewState(messages: Turn[], changes: Map<string, Change>, checked: Set<string>) {
  const originals = originalAnswers(messages);
  const newer = new Map<string, string>();
  for (let i = messages.length - 1; i >= 0; i--) {
    const turn = messages[i];
    if (!turn.recheckOf || !checked.has(turn.id) || newer.has(turn.id) || turn.truncated || !turn.answer.trim()) continue;
    let old = originals.get(turn.id);
    while (old && changes.has(old.id) && changes.get(old.id)!.reason !== "unavailable") {
      newer.set(old.id, turn.id);
      changes.delete(old.id);
      old = old.recheckOf ? originals.get(old.id) : undefined;
    }
  }
  return { changes, newer, originals };
}

export function useKnowledgeChanges(messages: AskMessage[], sessionId: string | null) {
  const changes = new Map<string, Change>();
  const pending = new Set<string>();
  const refs = isWebRuntime() ? messages.filter(m => m.status === "done").flatMap(m =>
    m.sources.flatMap(({ kind, refId, evidence, title, cleared }) => {
      if (cleared || evidence?.cleared) {
        pending.add(m.id);
        changes.set(m.id, { reason: "unavailable" });
        return [];
      }
      // 画面按次授权，人工笔记独立核对。普通时间片使用转写全文版本。
      if (evidence?.position?.screen || evidence?.position?.noteId) { pending.add(m.id); return []; }
      return [{ id: m.id, title, key: JSON.stringify({ kind, id: refId, sourceVersion: qaSourceVersion(evidence) }) }];
    })
  ) : [];
  const { data, ...check } = useVersions(sessionId, refs.map(r => r.key), knowledgeVersions);
  const checked = new Set<string>();
  for (const { id, title, key } of refs) {
    const reason = data?.get(key);
    if (!check.loadError && (reason === "current" || reason === "changed")) checked.add(id);
    else pending.add(id);
    const old = changes.get(id);
    if (!reason || reason === "current" || old?.reason === "unavailable") continue;
    if (reason === "unavailable") changes.set(id, { reason });
    else if (old?.reason === reason) {
      if (!old.titles!.includes(title)) old.titles!.push(title);
    }
    else if (!old || reason === "changed") changes.set(id, { reason, titles: [title] });
  }
  for (const id of pending) checked.delete(id);
  return { ...check, ...reviewState(messages, changes, checked) };
}

async function articleVersions(keys: string[], signal: AbortSignal, fail: (error: Error) => void) {
  const data = new Map<string, ArticleContext | null>();
  const errors = new Set<string>();
  for (const key of keys) {
    // 空问题只读取已保存的阅读来源，不带旧选段、屏幕授权或联网请求。
    const response = await window.api.articleAsk.context({ target: JSON.parse(key), question: "" });
    signal.throwIfAborted();
    if (!response.success || !response.context) {
      errors.add(response.error || translate("ask.articleReadFailed", "本文读取失败"));
      data.set(key, null);
    } else data.set(key, response.context);
  }
  if (errors.size) fail(new Error([...errors].join("；")));
  return data;
}

export function useArticleChanges(messages: ArticleMessage[], sessionId: string | null, currentId: string, updatedAt?: number) {
  const changes = new Map<string, Change>();
  const refs = isWebRuntime() ? messages.flatMap(message => {
    const prior = message.context;
    if (message.status !== "done") return [];
    if (message.sources.some(s => s.cleared || s.evidence?.cleared) || prior?.sources.some(s => s.cleared || s.evidence?.cleared)) {
      changes.set(message.id, { reason: "unavailable" });
      return [];
    }
    if (!prior || prior.target.itemId !== currentId || hasScreen(prior)) return [];
    const { itemId, view, versionId, sourceKind } = prior.target;
    return [{ message, key: JSON.stringify({ itemId, view, versionId, sourceKind }) }];
  }) : [];
  const { data, ...check } = useVersions(sessionId, refs.map(r => r.key), articleVersions, updatedAt);
  const checked = new Set<string>();
  for (const { message, key } of refs) {
    const current = data?.get(key);
    if (current && !check.loadError && message.context?.fingerprint) checked.add(message.id);
    if (current === null) changes.set(message.id, { reason: "unavailable" });
    else if (current && !matchesArticle(message, current)) {
      changes.set(message.id, { reason: message.context?.fingerprint ? "changed" : "unknown" });
    }
  }
  return { ...check, ...reviewState(messages, changes, checked) };
}

export function CheckSummary({ check, scroll, noteChanges }: {
  check: ReturnType<typeof useKnowledgeChanges>;
  scroll: RefObject<HTMLDivElement | null>;
  noteChanges?: ReturnType<typeof noteChangesByMessage>;
}) {
  const { t } = useTranslation();
  if (check.loadError) return <LoadErrorState message={check.loadError} onRetry={check.retry} />;
  let count = check.changes.size;
  noteChanges?.forEach((notes, id) => {
    if (!check.changes.has(id) && notes.some(note => !note.newer)) count++;
  });
  if (!count) return null;
  return <button type="button" className="shrink-0 bg-amber-500/10 px-4 py-1.5 text-left text-xs text-amber-800 hover:underline dark:text-amber-300"
    onClick={() => {
      const first = scroll.current?.querySelector<HTMLElement>("[data-stale-answer]");
      first?.focus({ preventScroll: true });
      first?.scrollIntoView({ block: "center" });
    }}>{t("ask.checkCount", { count })}</button>;
}

export function AnswerChange({ change, article, running, onRecheck }: {
  change: Change; article?: boolean; running: boolean; onRecheck: () => void;
}) {
  const { t } = useTranslation();
  return <section data-stale-answer tabIndex={-1} className="mb-3 space-y-1 rounded-lg border border-amber-500/35 bg-amber-500/5 px-3 py-2 text-xs leading-5">
    <p className="font-medium text-amber-800 dark:text-amber-300">{t(`ask.checkReason.${change.reason}`)}</p>
    {change.titles && <p className="break-words">{change.titles.join("、")}</p>}
    {change.reason !== "unavailable" && <>
      <p className="text-muted-foreground">{t(article ? "ask.articleCheckHint" : "ask.checkHint")}</p>
      <button type="button" disabled={running} className="font-medium text-primary hover:underline disabled:opacity-50" onClick={onRecheck}>
        {t(article ? "ask.articleRecheck" : "ask.recheck")}
      </button>
    </>}
  </section>;
}
