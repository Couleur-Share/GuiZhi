import { translate } from "../../i18n";
import { isWebRuntime } from "../../runtime";
import type { QaSourceRef, QaTurn } from "./qa";

export const HISTORY_TURN_LIMIT = 3;

type HistoryMessage = QaTurn & {
  status: string;
  sources: QaSourceRef[];
  evidenceSources?: QaSourceRef[];
  screenScoped?: boolean;
  noteScoped?: boolean;
  reviewOf?: string;
};

function isScreenSource(source: QaSourceRef) {
  return source.evidence?.position?.screen;
}

function isNoteSource(source: QaSourceRef) {
  return source.evidence?.position?.noteId;
}

// 与服务端 askBodyVersion 和 askTranscriptVersion 共用内容格式，不回传全文。
async function contentVersion(kind: "body" | "transcript", data: string) {
  const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(data));
  return kind + ":" + Array.from(new Uint8Array(hash), byte => byte.toString(16).padStart(2, "0")).join("");
}

export function qaBodyVersion(item: { title: string; content: string; transcript?: string | null; userNote?: string }) {
  return contentVersion("body", JSON.stringify([item.title || "无标题", item.content, item.transcript ?? "", item.userNote ?? ""]));
}

export function qaTranscriptVersion(transcript: string) {
  return contentVersion("transcript", transcript);
}

// 旧时间片只有条目更新时间，不能当作转写指纹。提醒和追问使用同一判断。
export function qaSourceVersion(evidence: QaSourceRef["evidence"]) {
  const version = evidence?.sourceVersion;
  return evidence?.position && !version?.startsWith("transcript:") ? undefined : version;
}

// 旧会话还要核对曾读过的 Wiki，避免只引用正文的回答带出笔记。只需页面 ID 和版本。
function references(turn: HistoryMessage) {
  const citations = [];
  const sources = [...turn.sources];
  for (const source of turn.evidenceSources ?? []) {
    if (source.kind === "wiki" && !sources.some(s => s.kind === "wiki" && s.refId === source.refId &&
      s.evidence?.sourceVersion === source.evidence?.sourceVersion)) sources.push(source);
  }
  for (const source of sources) {
    const { kind, refId: id, evidence } = source;
    if (source.cleared || evidence?.cleared) {
      citations.push({ cleared: true });
      break;
    }
    if (evidence?.position?.noteId) {
      const { noteId, noteVersion } = evidence.position;
      citations.push({ kind, id, noteId, noteVersion, snippet: noteVersion ? undefined : evidence.text });
    } else {
      citations.push({ kind, id, sourceVersion: qaSourceVersion(evidence) });
    }
  }
  return { citations };
}

// 发起追问时重新核对，不依赖页面上次展示的状态。过滤前锁定窗口，不向更早的会话取材。
export async function qaHistory(
  messages: HistoryMessage[],
  signal: AbortSignal,
  onWarning: (message: string) => void,
  options?: { includeFrameNotes?: boolean; onNoteMatch?: () => void },
): Promise<QaTurn[]> {
  const candidates = messages.filter(message => message.status === "done").slice(-HISTORY_TURN_LIMIT);
  // 画面再次勾选只授权重新检索。旧记录还要查看当时读取但未引用的证据。
  let recent = candidates.filter(turn => !turn.screenScoped &&
    !turn.sources.some(isScreenSource) && !turn.evidenceSources?.some(isScreenSource));
  if (recent.length < candidates.length) {
    onWarning(translate("ask.screenHistorySkipped", "已跳过使用画面文字的历史问答，原记录仍保留。"));
  }
  // 先排除未授权的笔记，避免把旧摘录送到核对接口。仅有搜索摘要时没有版本可核对。
  const beforeNotes = recent.length;
  recent = recent.filter(turn => {
    if (turn.sources.some(isNoteSource)) return options?.includeFrameNotes && isWebRuntime();
    return !turn.noteScoped && !turn.reviewOf && !turn.evidenceSources?.some(isNoteSource);
  });
  if (recent.length < beforeNotes) {
    onWarning(translate("ask.noteHistorySkipped", "已跳过本轮未授权或无法核对的视频笔记问答，原记录仍保留。"));
  }
  if (isWebRuntime()) {
    const refs = recent.map(references);
    if (refs.some(turn => turn.citations.length)) {
      const withNotes = recent.some(turn => turn.sources.some(isNoteSource));
      const response = await fetch(withNotes ? "/api/ask/history?includeFrameNotes=true" : "/api/ask/history", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify(refs), signal,
      });
      const skip = await response.json();
      if (!response.ok) throw new Error(skip.error);
      if (!Array.isArray(skip) || skip.length !== recent.length || skip.some(value => typeof value !== "boolean")) {
        throw new Error(translate("ask.historyCheckFailed", "无法核对追问引用，请重试"));
      }
      if (skip.some(Boolean)) {
        onWarning(translate("ask.historySkipped", "本次追问已排除引用过期或不可用的历史问答，原记录仍保留。"));
        recent = recent.filter((_, i) => !skip[i]);
      }
      // 本轮即使最终只引用正文，也可能沿用了上轮笔记的结论。
      if (recent.some(turn => turn.sources.some(isNoteSource))) options?.onNoteMatch?.();
    }
  }
  return recent.map(({ question, answer }) => ({ question, answer }));
}
