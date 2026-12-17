import { reportOperationError } from "../../stores/operation-error.store";
import { AskNoteChanges, type changedNoteSources } from "./AskNoteChanges";
import { TimedQuote } from "./TimedQuote";
import { EvidenceExcerpt } from "./EvidenceExcerpt";
import { useMemo, useState } from "react";
import {
  BookOpenIcon,
  CheckIcon,
  ChevronDownIcon,
  CopyIcon,
  Loader2Icon,
  NetworkIcon,
  RotateCcwIcon,
  SettingsIcon,
  SparklesIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { useAskStore, type AskMessage } from "../../stores/ask.store";
import { useKnowledgeStore } from "../../stores/knowledge.store";
import { useUIStore } from "../../stores/ui.store";
import { AnswerBody } from "./AnswerBody";
import {
  buildCitationLabels,
  renumberCitations,
  type CitationLabels,
} from "./qa-citations";
import type { QaSourceRef } from "../../services/knowledge-ai/qa";

/** 打开某条引用来源（Wiki 页面或知识条目） */
function useOpenSource() {
  const selectItem = useKnowledgeStore((state) => state.selectItem);
  const setAppModule = useUIStore((state) => state.setAppModule);

  return async (source: QaSourceRef, end = false) => {
    if (source.kind === "wiki") {
      setAppModule("wiki");
      const { useWikiStore } = await import("../../stores/wiki.store");
      await useWikiStore.getState().selectPage(source.refId);
      return;
    }
    const position = source.evidence?.position;
    if (position && useUIStore.getState().libraryViewMode === "list") {
      useUIStore.getState().setFocusReadingMode(true);
    }
    setAppModule("library");
    const frame = end ? position?.endMs : position?.startMs;
    const opened = await selectItem(source.refId, position ? {
      text: position.matchText, textOffset: position.textOffset,
      startMs: position.playbackUrl ? undefined : position.noteId && frame ? frame + 1 : frame, updatedAt: position.updatedAt,
    } : undefined);
    if (!opened) {
      const error = useKnowledgeStore.getState().detailError;
      if (error) reportOperationError("ask.openSource", source.title, error);
    }
  };
}

/**
 * 检索过程。运行中只显示当前这一步——早先是把已完成的步骤全堆着，
 * 每多一步卡片就长一截，正文在眼皮底下往下跳。
 */
function AgentSteps({ steps, running }: { steps: string[]; running: boolean }) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);

  if (steps.length === 0) {
    return null;
  }

  if (running) {
    return (
      <div className="mb-2 flex items-center gap-1.5 text-xs text-muted-foreground">
        <Loader2Icon className="h-3 w-3 shrink-0 animate-spin" aria-hidden="true" />
        <span className="truncate">{steps[steps.length - 1]}</span>
        {steps.length > 1 ? (
          <span className="shrink-0 tabular-nums text-muted-foreground/50">
            {steps.length}
          </span>
        ) : null}
      </div>
    );
  }

  return (
    <div className="mb-2">
      <button
        type="button"
        onClick={() => setExpanded((value) => !value)}
        aria-expanded={expanded}
        className="flex items-center gap-1 text-xs text-muted-foreground/70 transition-colors hover:text-muted-foreground"
      >
        <ChevronDownIcon
          className={`h-3 w-3 transition-transform duration-quick ${
            expanded ? "" : "-rotate-90"
          }`}
          aria-hidden="true"
        />
        {t("ask.stepsLabel", "检索过程（{{count}} 步）", {
          count: steps.length,
        })}
      </button>
      {expanded ? (
        <ol className="mt-1 space-y-0.5 border-l border-border/60 pl-3">
          {steps.map((step, index) => (
            <li key={index} className="text-xs text-muted-foreground/70">
              {step}
            </li>
          ))}
        </ol>
      ) : null}
    </div>
  );
}

function SourceList({
  sources,
  labels,
  highlighted,
  onLocate,
  onOpen,
}: {
  sources: QaSourceRef[];
  labels: CitationLabels;
  highlighted: number | null;
  onLocate: (source: QaSourceRef, end?: boolean) => void;
  onOpen: (source: QaSourceRef) => void;
}) {
  const { t } = useTranslation();
  const ordered = useMemo(
    () =>
      [...sources].sort(
        (a, b) =>
          (labels.get(a.ordinal) ?? a.ordinal) -
          (labels.get(b.ordinal) ?? b.ordinal),
      ),
    [sources, labels],
  );
  if (sources.length === 0) {
    return null;
  }

  return (
    <div className="mt-3 border-t border-border/60 pt-2">
      <p className="mb-1.5 text-xs font-medium text-muted-foreground">
        {t("ask.sources", "引用来源")}
      </p>
      <div className="flex flex-wrap gap-1.5">
        {ordered.map((source) => (
          <button
            key={source.ordinal}
            type="button"
            data-citation={source.ordinal}
            onClick={() => onOpen(source)}
            className={`inline-flex max-w-64 items-center gap-1 rounded-lg border px-2 py-1 text-xs text-foreground transition-colors ${
              highlighted === source.ordinal
                ? "border-primary bg-primary/10"
                : "border-border/70 bg-background/60 hover:border-primary/40 hover:bg-primary/5"
            }`}
          >
            <span className="shrink-0 font-mono text-[10px] text-primary">
              [{labels.get(source.ordinal) ?? source.ordinal}]
            </span>
            {source.kind === "wiki" ? (
              <NetworkIcon
                className="h-3 w-3 shrink-0 text-muted-foreground"
                aria-hidden="true"
              />
            ) : (
              <BookOpenIcon
                className="h-3 w-3 shrink-0 text-muted-foreground"
                aria-hidden="true"
              />
            )}
            <span className="min-w-0 truncate">{source.title}{source.evidence?.reviewStatus === "needs_review" ? ` · ${t("ask.sourceNeedsReview", "待复核")}` : ""}</span>
          </button>
        ))}
      </div>
      {ordered.map((source) => {
        const e = source.evidence;
        return e?.position && !source.cleared && !e.cleared ? (
          <TimedQuote key={source.ordinal} position={e.position} text={e.text.slice(0, e.quoteLength)}
            label={labels.get(source.ordinal) ?? source.ordinal} onLocate={end => onLocate(source, end)} />
        ) : null;
      })}
    </div>
  );
}

function MessageError({ message }: { message: AskMessage }) {
  const { t } = useTranslation();
  const requestSettingsSection = useUIStore(
    (state) => state.requestSettingsSection,
  );

  if (message.errorKind === "not-configured") {
    return (
      <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        <TriangleAlertIcon
          className="h-4 w-4 text-amber-500"
          aria-hidden="true"
        />
        {t("ask.notConfigured", "尚未配置 AI 服务")}
        <button
          type="button"
          onClick={() => requestSettingsSection("ai")}
          className="inline-flex items-center gap-1 rounded-md bg-primary/10 px-2 py-0.5 text-xs text-primary transition-colors hover:bg-primary/20"
        >
          <SettingsIcon className="h-3 w-3" aria-hidden="true" />
          {t("ask.goToSettings", "前往设置")}
        </button>
      </div>
    );
  }

  if (message.errorKind === "no-source") {
    return (
      <p className="text-sm text-muted-foreground">
        {t(
          "ask.noSource",
          "知识库中没有找到与问题相关的资料。先采集一些内容，或换个问法试试。",
        )}
      </p>
    );
  }

  return (
    <p className="flex items-start gap-1.5 text-sm text-destructive/90">
      <TriangleAlertIcon
        className="mt-0.5 h-4 w-4 shrink-0"
        aria-hidden="true"
      />
      {message.error}
    </p>
  );
}

function MessageActions({
  message,
  copyText,
  canRetry,
}: {
  canRetry: boolean;
  message: AskMessage;
  copyText: string;
}) {
  const { t } = useTranslation();
  const retry = useAskStore((state) => state.retry);
  const removeMessage = useAskStore((state) => state.removeMessage);
  const isRunning = useAskStore((state) => state.isRunning);
  const [copied, setCopied] = useState(false);

  const copyAnswer = async () => {
    await navigator.clipboard.writeText(copyText);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const actionClass =
    "inline-flex h-6 items-center gap-1 rounded-md px-1.5 text-[11px] text-muted-foreground transition-colors hover:bg-accent/60 hover:text-foreground";

  return (
    <div className="mt-2 flex items-center gap-0.5 opacity-0 transition-opacity duration-quick group-hover/turn:opacity-100 group-focus-within/turn:opacity-100">
      {message.answer ? (
        <button type="button" onClick={() => void copyAnswer()} className={actionClass}>
          {copied ? (
            <CheckIcon className="h-3 w-3" aria-hidden="true" />
          ) : (
            <CopyIcon className="h-3 w-3" aria-hidden="true" />
          )}
          {copied ? t("ask.copied", "已复制") : t("ask.copyAnswer", "复制")}
        </button>
      ) : null}
      {canRetry && <button
        type="button"
        onClick={() => void retry(message.id)}
        disabled={isRunning}
        className={`${actionClass} disabled:opacity-40`}
      >
        <RotateCcwIcon className="h-3 w-3" aria-hidden="true" />
        {t("ask.retryTurn", "重新回答")}
      </button>}
      <button
        type="button"
        onClick={() => removeMessage(message.id)}
        className={`${actionClass} hover:bg-destructive/10 hover:text-destructive`}
      >
        <Trash2Icon className="h-3 w-3" aria-hidden="true" />
        {t("common.delete", "删除")}
      </button>
    </div>
  );
}

/**
 * 一轮问答。回答正文里的 `[n]` 是可点的锚点：点击滚到底部对应的来源并高亮，
 * 再点来源本身才跳去原文——中间这一步让「这句话依据哪份资料」看得见。
 */
export function AskMessageCard({ message, changes = [], notice, comparison }: { message: AskMessage; comparison?: React.ReactNode; notice?: React.ReactNode; changes?: ReturnType<typeof changedNoteSources> }) {
  const { t } = useTranslation();
  const openSource = useOpenSource();
  const [sourceChoice, setSourceChoice] = useState<{ list: 'sources' | 'evidenceSources'; index: number } | null>(null);
  const source = sourceChoice ? message[sourceChoice.list]?.[sourceChoice.index] : null;
  const setSource = (value: QaSourceRef | null) => {
    const list = value && message.sources.includes(value) ? 'sources' : 'evidenceSources';
    setSourceChoice(value ? { list, index: message[list]?.indexOf(value) ?? -1 } : null);
  };
  const [highlighted, setHighlighted] = useState<number | null>(null);
  const ordinals = useMemo(
    () => message.sources.map((s) => s.ordinal),
    [message.sources],
  );
  const labels = useMemo(
    () => buildCitationLabels(message.answer, ordinals),
    [message.answer, ordinals],
  );

  const focusCitation = (ordinal: number) => {
    const target = message.sources.find(s => s.ordinal === ordinal);
    if (target?.evidence?.position && !target.cleared && !target.evidence.cleared) {
      void openSource(target);
      return;
    }
    setSource(target ?? null);
    setHighlighted(ordinal);
    window.setTimeout(() => setHighlighted(null), 2000);
  };

  const isRunning = message.status === "running";

  return (
    <div className="group/turn space-y-3">
      <div className="flex justify-end">
        <div className="max-w-[85%] whitespace-pre-wrap rounded-2xl rounded-br-md bg-primary px-4 py-2.5 text-sm text-primary-foreground">
          {message.question}
        </div>
      </div>

      <div className="rounded-2xl rounded-bl-md border border-border/70 bg-background/60 px-4 py-3">
        {message.reviewOf && <p className="mb-2 text-xs font-medium text-primary">{t("ask.noteReviewResult")}</p>}
        {notice}
        {comparison}
        {changes.length > 0 && <AskNoteChanges message={message} changes={changes} />}
        <AgentSteps steps={message.steps} running={isRunning} />
        {message.warnings?.map(warning => <p key={warning} role="status" className="mb-2 text-xs text-muted-foreground">{warning}</p>)}

        {message.status === "error" ? (
          <MessageError message={message} />
        ) : null}
        {message.answer ? (
          <>
            <AnswerBody answer={message.answer} ordinals={ordinals} labels={labels} onCitation={focusCitation} />
            {message.truncated ? (
              <p className="mt-2 flex items-start gap-1.5 text-xs text-amber-600 dark:text-amber-500">
                <TriangleAlertIcon
                  className="mt-0.5 h-3.5 w-3.5 shrink-0"
                  aria-hidden="true"
                />
                {t(
                  "ask.answerTruncated",
                  "回答达到模型输出长度上限，内容可能不完整。",
                )}
              </p>
            ) : null}
          </>
        ) : isRunning && message.steps.length === 0 ? (
          <Loader2Icon
            className="h-4 w-4 animate-spin text-muted-foreground"
            aria-hidden="true"
          />
        ) : null}

        {message.status === "done" ? (
          <SourceList
            sources={message.sources}
            labels={labels}
            highlighted={highlighted}
            onLocate={(entry, end) => void openSource(entry, end)}
            onOpen={setSource}
          />
        ) : null}

        {message.evidenceSources?.length ? <details className="my-2 text-xs text-muted-foreground"><summary className="cursor-pointer">{t("ask.evidenceAll", "本次读取的全部证据（{{count}}）", { count: message.evidenceSources.length })}</summary><div className="flex flex-wrap gap-2 py-2">{message.evidenceSources.map((entry, index) => <button key={index} className="rounded border border-border px-2 py-1 text-left" onClick={() => setSource(entry)}>{entry.title}</button>)}</div></details> : null}
        {source ? <EvidenceExcerpt evidence={source.evidence} cleared={source.cleared} onCurrent={() => void openSource(source)} onClose={() => setSource(null)} /> : null}
        {!isRunning ? (
          <div className="mt-1 flex flex-wrap items-center gap-x-2">
            {/* 走了兜底管线 = Agent 协议没跑通，回答质量与检索深度都会差一档，
                不标出来用户无从解释为什么这次答得浅 */}
            {message.model ? (
              <span className="mt-2 inline-flex items-center gap-1 text-[11px] text-muted-foreground/60">
                <SparklesIcon className="h-3 w-3" aria-hidden="true" />
                {message.model}
              </span>
            ) : null}
            {message.usedFallback ? (
              <span
                title={t(
                  "ask.fallbackHint",
                  "本轮未能走通 Agent 检索协议，改用一次性检索作答",
                )}
                className="mt-2 rounded-md bg-amber-500/10 px-1.5 py-0.5 text-[11px] text-amber-600 dark:text-amber-400"
              >
                {t("ask.fallbackBadge", "简易检索")}
              </span>
            ) : null}
            <span className="min-w-0 flex-1" />
            <MessageActions
              canRetry={!notice && !changes.length && !message.reviewOf && !message.recheckOf}
              message={message}
              copyText={renumberCitations(message.answer, new Set(ordinals), labels)}
            />
          </div>
        ) : null}
      </div>
    </div>
  );
}
