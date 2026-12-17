import type {
  ArticleContext,
  ArticleTarget,
} from "@guizhi/shared/types/article-ask";
import { translate } from "../../i18n";
import { isWebRuntime } from "../../runtime";
import { HISTORY_TURN_LIMIT } from "./qa-history";
import { QaNoSourceError, type QaPosition, type QaSourceRef } from "./qa";

type SavedTurn = { id: string; status: string };
type GuardedAnswer = {
  answer: string;
  model: string;
  usedFallback: boolean;
  truncated: boolean;
  warnings?: string[];
  sources?: (QaSourceRef & { position?: QaPosition })[];
  article?: ArticleContext;
  screenScoped?: boolean;
  noteScoped?: boolean;
};

// 规则由服务端决定。校验出错时不降级到客户端拼接的模型请求。
export async function guardedAsk(input: {
  sessionId: string | null;
  messageId: string;
  question: string;
  history: SavedTurn[];
  target?: ArticleTarget;
  includeScreen?: boolean;
  includeFrameNotes?: boolean;
  noteReview?: boolean;
  signal: AbortSignal;
}): Promise<GuardedAnswer | null> {
  if (!isWebRuntime()) return null;
  const { signal, target, question, sessionId, messageId } = input;
  const headers = { "Content-Type": "application/json" };
  const policy = await fetch("/api/ai/policy", {
    method: "POST",
    headers,
    signal,
    body: JSON.stringify({ action: "status" }),
  });
  const state = await policy.json();
  if (!policy.ok || typeof state.guarded !== "boolean")
    throw new Error(
      state.error || translate("ask.guardCheckFailed", "无法核对资料权限"),
    );
  if (!state.guarded) return null;
  if (!sessionId)
    throw new Error(translate("ask.guardSession", "请先保存问答会话"));
  if (input.noteReview)
    throw new Error(
      translate("ask.guardNote", "已启用隐私规则，暂不支持单条视频笔记复核。"),
    );
  if (target && target.view !== "body")
    throw new Error(
      translate("ask.guardBody", "已启用隐私规则，请切换到正文后提问。"),
    );
  const historyIds = input.history
    .filter((m) => m.status === "done")
    .slice(-HISTORY_TURN_LIMIT)
    .map((m) => m.id);
  const response = await fetch("/api/ask", {
    method: "POST",
    headers,
    signal,
    body: JSON.stringify({
      mode: target ? "article" : "knowledge",
      question,
      itemId: target?.itemId,
      view: target?.view,
      includeScreen: input.includeScreen,
      includeFrameNotes: input.includeFrameNotes,
      webTurn: {
        sessionId,
        messageId,
        historyIds,
        selection: target?.selection,
      },
    }),
  });
  const result = await response.json();
  signal.throwIfAborted();
  if (!target && response.status === 404) throw new QaNoSourceError();
  if (!response.ok || !result.ok)
    throw new Error(
      result.error || translate("ask.guardServer", "服务端问答失败"),
    );
  return result;
}
