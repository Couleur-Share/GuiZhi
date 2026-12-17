import { useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { isWebRuntime } from "../../runtime";
import type { ArticleMessage } from "@guizhi/shared/types/article-ask";
import type { AskMessage } from "../../stores/ask.store";
import { rewriteOutsideCode } from "./qa-citations";

export type Turn = (AskMessage | ArticleMessage) & { recheckOf?: string };

// 只在本会话中按明确的复核关系配对。原轮删除后不能用同名问题或相邻回答替代。
export function originalAnswers(messages: Turn[]) {
  const prior = new Map<string, Turn>();
  const pairs = new Map<string, Turn | undefined>();
  if (!isWebRuntime()) return pairs;
  for (const message of messages) {
    if (message.status !== "done") continue;
    const id = message.recheckOf ?? ("reviewOf" in message ? message.reviewOf : undefined);
    if (id) pairs.set(message.id, prior.get(id));
    prior.set(message.id, message);
  }
  return pairs;
}

// 引用编号属于各自的回答。只忽略有效标号，保留代码里的数组下标和版本号。
function parts(turn: Turn) {
  const sources = new Map(turn.sources.map(s => [s.ordinal, s] as const));
  const cited = new Set<number>();
  const text = rewriteOutsideCode(turn.answer, (match, ordinals) => {
    if (!ordinals.every(n => sources.has(n))) return match;
    ordinals.forEach(n => cited.add(n));
    return "";
  });
  const sentences = text.split(/\n+|(?<=[。！？])|(?<=[!?])(?![=])|(?<=\.)\s+/u)
    .map(line => line.trim().replace(/[ \t]+([。！？.!?])$/u, "$1")).filter(Boolean);
  return { sentences, citations: [...cited].map(n => sources.get(n)!) };
}

// 按出现次数匹配，重复句不会被一次匹配全部消掉。只比较字面，不推断事实。
export function compareAnswers(original: Turn, current: Turn) {
  const before = parts(original), after = parts(current);
  const counts = new Map<string, number>();
  for (const line of before.sentences) counts.set(line, (counts.get(line) ?? 0) + 1);
  const shared: string[] = [], added: string[] = [];
  for (const line of after.sentences) {
    const count = counts.get(line) ?? 0;
    if (count) {
      counts.set(line, count - 1);
      shared.push(line);
    } else added.push(line);
  }
  const removed = before.sentences.filter(line => {
    const count = counts.get(line)!;
    if (count) counts.set(line, count - 1);
    return count > 0;
  });
  return { removed, added, shared, before: before.citations, after: after.citations };
}

// 只有一对不同的句子时才逐段标记。百分数和版本号保持完整，避免把 65% 只标成 6。
function highlight(lines: string[], other: string[]) {
  if (lines.length !== 1 || other.length !== 1) return lines.join("\n");
  const tokens = (line: string) => line.match(/\d+(?:\.\d+)*%?|[a-zA-Z]+|./gu)!;
  const a = tokens(lines[0]), b = tokens(other[0]);
  const limit = Math.min(a.length, b.length);
  let start = 0, end = 0;
  while (start < limit && a[start] === b[start]) start++;
  while (end < limit - start && a.at(-1 - end) === b.at(-1 - end)) end++;
  if (start + end === a.length || !start && !end) return lines[0];
  return <>{a.slice(0, start).join("")}<mark className="rounded bg-amber-400/25 px-0.5 font-semibold text-foreground">{a.slice(start, a.length - end).join("")}</mark>{a.slice(a.length - end).join("")}</>;
}

function Version({ label, children, sources }: { label: string; children: ReactNode; sources: ReturnType<typeof parts>["citations"] }) {
  const { t } = useTranslation();
  return <section className="min-w-0 space-y-2 rounded-lg border border-border bg-background/70 p-3">
    <h4 className="font-semibold">{label}</h4>
    <p className="whitespace-pre-wrap">{children || t("ask.diff.none")}</p>
    <div className="space-y-1 border-t border-border pt-2 text-xs leading-5 text-muted-foreground">
      {!sources.length && <p>{t("ask.diff.noCitation")}</p>}
      {sources.map((s, i) => s.cleared || s.evidence?.cleared
        ? <p key={s.ordinal}>{t("ask.evidenceCleared")}</p>
        : <details key={s.ordinal} open={sources.length === 1}>
            <summary className="cursor-pointer font-medium hover:underline">[{i + 1}] {s.title}</summary>
            <blockquote className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap border-l-2 border-border pl-2">{s.evidence?.text || t("ask.evidenceNotSaved")}</blockquote>
          </details>)}
    </div>
  </section>;
}

function ComparisonBody({ original, current }: { original: Turn; current: Turn }) {
  const { t } = useTranslation();
  const diff = compareAnswers(original, current);
  return <div className="space-y-2 px-3 pb-3 text-sm leading-6 [overflow-wrap:anywhere]">
    <p className="text-xs leading-5 text-muted-foreground">{t("ask.diff.hint")}</p>
    {(original.truncated || current.truncated) && <p className="text-xs text-amber-800 dark:text-amber-300">{t("ask.diff.truncated")}</p>}
    <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))] gap-2">
      <Version label={t("ask.diff.before")} sources={diff.before}>{highlight(diff.removed, diff.added)}</Version>
      <Version label={t("ask.diff.after")} sources={diff.after}>{highlight(diff.added, diff.removed)}</Version>
    </div>
    {!!diff.shared.length && <details open={!diff.removed.length && !diff.added.length}>
      <summary className="cursor-pointer text-xs font-medium leading-6 hover:underline">{t("ask.diff.shared", { count: diff.shared.length })}</summary>
      <p className="whitespace-pre-wrap">{diff.shared.join("\n")}</p>
    </details>}
  </div>;
}

export function NewerAnswer({ id, title, stale }: { id: string; title?: string; stale?: boolean }) {
  const { t } = useTranslation();
  return <button type="button" className="mb-2 block max-w-full rounded-lg bg-primary/5 px-3 py-2 text-left text-xs font-medium text-primary hover:underline [overflow-wrap:anywhere]"
    onClick={event => {
      const buttons = event.currentTarget.closest("[data-answer-list]")!.querySelectorAll<HTMLButtonElement>("[data-review-id]");
      const target = Array.from(buttons).find(button => button.dataset.reviewId === id)!;
      target.focus({ preventScroll: true });
      target.scrollIntoView({ block: "center" });
    }}>{title && <span>{title} · </span>}{t(stale ? "ask.newerStale" : "ask.newerAnswer")}</button>;
}

export function AnswerComparison({ original, current }: { original?: Turn; current: Turn }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const id = useId();
  const panel = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (open) panel.current?.scrollIntoView({ block: "start" });
  }, [open]);
  if (!original) return <p className="mb-2 text-xs text-muted-foreground">{t("ask.diff.missing")}</p>;
  return <div ref={panel} className="mb-3 scroll-mt-2 rounded-lg border border-primary/25 bg-primary/5">
    <button type="button" className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-primary hover:underline"
      data-review-id={current.id} aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
      {t("ask.diff.title")}<span aria-hidden>{open ? "−" : "+"}</span>
    </button>
    <div id={id} hidden={!open}>{open && <ComparisonBody original={original} current={current} />}</div>
  </div>;
}
