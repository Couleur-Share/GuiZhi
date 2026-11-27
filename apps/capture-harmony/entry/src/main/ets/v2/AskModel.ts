// 归知 2.0 移动端 AI 问答模型与受控媒体路径解析（M3，纯 TS，零 @kit.* 依赖，供 ArkTS 与 Node 单测共用）。

export type AskMode = 'knowledge' | 'article';

export class AskCitation {
  ordinal: number = 0;
  kind: string = ''; // item | wiki | article | web
  id: string = '';
  title: string = '';
  snippet: string = '';
}

export class AskHistoryEntry {
  question: string = '';
  answer: string = '';
}

export class AskRequestBody {
  mode: AskMode = 'knowledge';
  question: string = '';
  itemId: string = '';
  view: string = 'body';
  history: AskHistoryEntry[] = [];
}

export class AskResponse {
  ok: boolean = false;
  answer: string = '';
  model: string = '';
  usedFallback: boolean = false;
  truncated: boolean = false;
  warnings: string[] = [];
  citations: AskCitation[] = [];
}

export class AskTurn {
  id: string = '';
  question: string = '';
  answer: string = '';
  model: string = '';
  error: string = '';
  pending: boolean = false;
  warnings: string[] = [];
  citations: AskCitation[] = [];
}

export class MediaPathInfo {
  kind: string = ''; // images | videos
  name: string = '';
}

const SAFE_MEDIA_NAME = /^[A-Za-z0-9][A-Za-z0-9._-]{0,160}$/;

// 解析同源 /api/media/{images|videos}/{name} 路径，拒绝跨站与路径穿越。
export function extractMediaPath(requestUrl: string, serverOrigin: string): MediaPathInfo | null {
  if (!requestUrl || !serverOrigin) return null;
  const origin = serverOrigin.replace(/\/+$/, '');
  const prefix = `${origin}/api/media/`;
  if (!requestUrl.startsWith(prefix)) return null;
  const rest = requestUrl.slice(prefix.length).split(/[?#]/)[0];
  const slash = rest.indexOf('/');
  if (slash <= 0) return null;
  const kind = rest.slice(0, slash);
  const rawName = rest.slice(slash + 1);
  if (kind !== 'images' && kind !== 'videos') return null;
  if (!rawName || rawName.includes('/') || rawName.includes('..') || !SAFE_MEDIA_NAME.test(rawName)) {
    return null;
  }
  const info = new MediaPathInfo();
  info.kind = kind;
  info.name = rawName;
  return info;
}

export function guessMimeType(name: string): string {
  const lower = (name || '').toLowerCase();
  if (lower.endsWith('.png')) return 'image/png';
  if (lower.endsWith('.jpg') || lower.endsWith('.jpeg')) return 'image/jpeg';
  if (lower.endsWith('.webp')) return 'image/webp';
  if (lower.endsWith('.gif')) return 'image/gif';
  if (lower.endsWith('.svg')) return 'image/svg+xml';
  if (lower.endsWith('.avif')) return 'image/avif';
  if (lower.endsWith('.mp4')) return 'video/mp4';
  if (lower.endsWith('.webm')) return 'video/webm';
  return 'application/octet-stream';
}

// 组装 /api/ask 请求体：仅携带最近 8 轮已完成对话，过滤空值与失败轮次。
export function buildAskRequestBody(
  mode: AskMode,
  question: string,
  itemId: string,
  turns: AskTurn[]
): AskRequestBody {
  const trimmed = (question || '').trim();
  if (!trimmed) throw new Error('请输入提问内容');
  if (mode === 'article' && !(itemId || '').trim()) {
    throw new Error('围绕本文提问缺少条目编号');
  }
  const history: AskHistoryEntry[] = [];
  for (let i = 0; i < turns.length; i++) {
    const t = turns[i];
    if (!t.pending && !t.error && t.question.trim() && t.answer.trim()) {
      const h = new AskHistoryEntry();
      h.question = t.question.trim();
      h.answer = t.answer.trim().slice(0, 1200);
      history.push(h);
    }
  }
  const body = new AskRequestBody();
  body.mode = mode;
  body.question = trimmed;
  body.itemId = mode === 'article' ? itemId.trim() : '';
  body.view = 'body';
  body.history = history.length > 8 ? history.slice(history.length - 8) : history;
  return body;
}
