import { isWebRuntime } from "../../runtime";
import { ScreenChoice } from "./TimedQuote";
import { LoadErrorState } from "../ui/LoadErrorState";
import { GlobalArticleConversation } from "./GlobalArticleConversation";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { ArrowDownIcon, SendIcon, SquareIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import { useAskStore } from "../../stores/ask.store";
import { useUIStore } from "../../stores/ui.store";
import { Spinner } from "../ui/Spinner";
import { AskEmptyState } from "./AskEmptyState";
import { noteChangesByMessage, useAskNoteStatus } from "./AskNoteChanges";
import { AnswerComparison, NewerAnswer } from "./AnswerComparison";
import { AnswerChange, CheckSummary, useKnowledgeChanges } from "./AnswerFreshness";
import { AskMessageCard } from "./AskMessageCard";

/** 距底部多少像素以内算「跟在最新消息上」 */
const STICK_TO_BOTTOM_THRESHOLD_PX = 80;
/** 六行正文 + 上下内边距；再长就让输入框自身滚动，不能吞掉回答区。 */
const ASK_INPUT_MAX_HEIGHT_PX = 136;

/**
 * AI 问答页：基于知识库的多轮问答，
 * Agent 检索过程实时展示，回答附可跳转的引用来源。
 */
export function AskWorkspace() {
  const { t } = useTranslation();
  const loadError = useAskStore(s => s.loadError);
  const saveError = useAskStore(s => s.saveError);
  const articleSession = useAskStore((state) => state.articleSession);
  const messages = useAskStore((state) => state.messages);
  const hasLoaded = useAskStore((state) => state.hasLoaded);
  const isRunning = useAskStore((state) => state.isRunning);
  const ask = useAskStore((state) => state.ask);
  const stop = useAskStore((state) => state.stop);
  const initialize = useAskStore((state) => state.initialize);
  const consumeAskDraft = useUIStore((state) => state.consumeAskDraft);

  const [draft, setDraft] = useState("");
  const [includeScreen, setIncludeScreen] = useState(false);
  const [includeFrameNotes, setIncludeFrameNotes] = useState(false);
  const sessionId = useAskStore(state => state.activeSessionId);
  const notes = useAskNoteStatus(messages, sessionId);
  const check = useKnowledgeChanges(articleSession ? [] : messages, sessionId);
  const noteChanges = noteChangesByMessage(messages, notes.loadError ? new Map() : check.originals, notes.status);
  useEffect(() => { setIncludeScreen(false); setIncludeFrameNotes(false); }, [sessionId, articleSession]);
  const [stuckToBottom, setStuckToBottom] = useState(true);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);

  const resizeInput = useCallback(() => {
    const input = inputRef.current;
    if (!input) {
      return;
    }
    // 先松开旧高度再读 scrollHeight：否则从长问题删回短问题时只会越长不缩。
    input.style.height = "auto";
    const nextHeight = Math.min(input.scrollHeight, ASK_INPUT_MAX_HEIGHT_PX);
    input.style.height = `${nextHeight}px`;
    input.style.overflowY =
      input.scrollHeight > ASK_INPUT_MAX_HEIGHT_PX ? "auto" : "hidden";
  }, []);

  // 不按换行符计行：预填的问题会随着窄窗口自动折行，也必须跟着展开。
  useLayoutEffect(() => {
    resizeInput();
  }, [draft, resizeInput]);

  // 侧栏拖宽或窗口缩放时，自动折行数会变；监听元素尺寸才能及时收缩/展开。
  useEffect(() => {
    const input = inputRef.current;
    if (!input || typeof ResizeObserver === "undefined") {
      return;
    }
    const observer = new ResizeObserver(resizeInput);
    observer.observe(input);
    return () => observer.disconnect();
  }, [resizeInput]);

  // 恢复上次会话（会话列表与消息持久化在主进程 SQLite）
  useEffect(() => {
    void initialize();
  }, [initialize]);

  // 从导入结果等上下文入口进来时，只预填而不自动发送：用户先确认问题，
  // 也保留继续补充自己的意图，避免一次误点就消耗模型调用。
  useEffect(() => {
    const draft = consumeAskDraft();
    if (!draft) {
      return;
    }
    setDraft(draft);
    requestAnimationFrame(() => inputRef.current?.focus());
  }, [consumeAskDraft]);

  const scrollToBottom = useCallback(() => {
    const container = scrollRef.current;
    if (container) {
      container.scrollTop = container.scrollHeight;
    }
  }, []);

  // 从历史位置重答也要看到新一轮。开始后仍允许用户上翻。
  useEffect(() => {
    if (isRunning) setStuckToBottom(true);
  }, [isRunning]);

  /**
   * 只有用户本来就跟在底部时才自动滚动。
   *
   * 原先是每次 messages 变化都无条件把 scrollTop 拉到底，而流式回答每来
   * 一个 chunk 就变一次——想往上翻看前一轮的内容根本翻不动，一松手就被拽回去。
   */
  useEffect(() => {
    if (stuckToBottom) {
      scrollToBottom();
    }
  }, [messages, stuckToBottom, scrollToBottom]);

  const handleScroll = () => {
    const container = scrollRef.current;
    if (!container) {
      return;
    }
    const distance =
      container.scrollHeight - container.scrollTop - container.clientHeight;
    setStuckToBottom(distance <= STICK_TO_BOTTOM_THRESHOLD_PX);
  };

  const submit = () => {
    const question = draft.trim();
    if (!question || isRunning) {
      return;
    }
    setDraft("");
    if (includeFrameNotes) void ask(question, includeScreen, true);
    else if (includeScreen) void ask(question, true);
    else void ask(question);
    setIncludeScreen(false);
    setIncludeFrameNotes(false);
  };

  const pickExample = (text: string) => {
    setDraft(text);
    inputRef.current?.focus();
  };

  if (loadError) return <LoadErrorState message={loadError} onRetry={() => void useAskStore.getState().retryLoad()} />;
  if (articleSession?.target) return <GlobalArticleConversation session={articleSession} />;

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden app-wallpaper-section">
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-5">
        <h2 className="shrink-0 text-sm font-semibold text-foreground">
          {t("ask.title", "AI 问答")}
        </h2>
        {messages.length > 0 ? (
          <span className="truncate text-xs text-muted-foreground/70">
            {t("ask.turnCount", "{{count}} 轮问答", { count: messages.length })}
          </span>
        ) : null}
      </div>

      <CheckSummary check={check} scroll={scrollRef} noteChanges={noteChanges} />
      <div className="relative min-h-0 flex-1">
        <div
          data-answer-list ref={scrollRef}
          onScroll={handleScroll}
          className="h-full overflow-y-auto px-5 py-4"
        >
          {saveError ? <div role="alert" className="p-3 text-sm text-destructive">{t("ask.answerNotSaved", "回答尚未保存：{{message}}", { message: saveError })} <button onClick={() => void useAskStore.getState().persist()}>{t("articleAsk.retrySave", "重试保存")}</button></div> : null}
          {!hasLoaded ? (
            // 上次会话读出来之前不画空态：有历史记录的用户否则会先看到一整屏
            // 引导，再被消息列表整块换掉
            <div className="delayed-fade-in flex h-full items-center justify-center">
              <Spinner size="sm" tone="muted" />
            </div>
          ) : messages.length === 0 ? (
            <AskEmptyState onPick={pickExample} />
          ) : (
            <div className="mx-auto max-w-3xl space-y-6">
              {notes.loadError && <LoadErrorState message={notes.loadError} onRetry={notes.retry} />}
              {messages.map((message) => (
                <AskMessageCard key={message.id} message={message} changes={noteChanges.get(message.id)}
                  comparison={check.originals.has(message.id) && <AnswerComparison original={check.originals.get(message.id)} current={message} />}
                  notice={check.newer.has(message.id) ? <NewerAnswer id={check.newer.get(message.id)!} stale={check.changes.has(check.newer.get(message.id)!)} /> : check.changes.has(message.id) && <AnswerChange change={check.changes.get(message.id)!} running={isRunning}
                    onRecheck={() => void ask(message.question, false, false, { recheckOf: message.id })} />} />
              ))}
            </div>
          )}
        </div>

        {/* 翻上去看历史时，给一条明确的回底部出口 */}
        {!stuckToBottom && messages.length > 0 ? (
          <button
            type="button"
            onClick={() => {
              setStuckToBottom(true);
              scrollToBottom();
            }}
            title={t("ask.scrollToLatest", "回到最新")}
            aria-label={t("ask.scrollToLatest", "回到最新")}
            className="absolute bottom-3 left-1/2 inline-flex h-8 w-8 -translate-x-1/2 items-center justify-center rounded-full border border-border bg-popover text-muted-foreground shadow-sm transition-colors hover:text-foreground"
          >
            <ArrowDownIcon className="h-4 w-4" aria-hidden="true" />
          </button>
        ) : null}
      </div>

      <div className="shrink-0 border-t border-border px-5 py-3">
        <div className="mx-auto mb-2 flex max-w-3xl flex-wrap gap-x-5 gap-y-1.5">
          <ScreenChoice checked={includeScreen} onChange={setIncludeScreen} disabled={isRunning} />
          {isWebRuntime() && <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
            <input type="checkbox" checked={includeFrameNotes} disabled={isRunning}
              onChange={event => setIncludeFrameNotes(event.target.checked)} />
            {t("library.askFrameNotes")}
          </label>}
          {includeFrameNotes && <p className="basis-full text-xs leading-5 text-primary">{t("library.askFrameNotesHint")}</p>}
        </div>
        <div className="mx-auto flex max-w-3xl items-end gap-2">
          <textarea
            ref={inputRef}
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && !event.shiftKey) {
                event.preventDefault();
                submit();
              }
            }}
            rows={1}
            placeholder={t(
              "ask.placeholder",
              "输入问题，Enter 发送，Shift+Enter 换行",
            )}
            className="min-h-9 flex-1 resize-none rounded-xl border border-border bg-background/60 px-3.5 py-2 text-sm text-foreground placeholder:text-muted-foreground/70 transition-[height] duration-quick focus:border-primary/50 focus:outline-none"
          />
          {isRunning ? (
            <button
              type="button"
              onClick={stop}
              title={t("ask.stop", "停止")}
              aria-label={t("ask.stop", "停止")}
              className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-border text-foreground transition-colors hover:bg-muted/60"
            >
              <SquareIcon className="h-4 w-4" aria-hidden="true" />
            </button>
          ) : (
            <button
              type="button"
              onClick={submit}
              disabled={!draft.trim()}
              title={t("ask.send", "发送")}
              aria-label={t("ask.send", "发送")}
              className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-primary text-primary-foreground transition-colors hover:bg-primary/90 disabled:opacity-50"
            >
              <SendIcon className="h-4 w-4" aria-hidden="true" />
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
