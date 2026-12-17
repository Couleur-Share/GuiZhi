// 归知 2.0 移动端 AI 问答模型、富文本行内解析、导入任务与媒体路径校验（M3，纯 TS，零 @kit.* 依赖）。

export type AskMode = 'knowledge' | 'article';
export type InlineRunKind = 'text' | 'bold' | 'code' | 'cite';

export class InlineRun {
  kind: InlineRunKind = 'text';
  text: string = '';
}

export class RichBlock {
  kind: string = 'paragraph'; // heading | bullet | quote | codeblock | paragraph
  prefix: string = '';
  text: string = '';
  runs: InlineRun[] = [];
}

export class AskCitation {
  ordinal: number = 0;
  kind: string = ''; // item | wiki | article | web
  id: string = '';
  title: string = '';
  snippet: string = '';
  startMs?: number;
  sourceVersion?: string;
}

export class AskHistoryCitation {
  kind: string = '';
  id: string = '';
  sourceVersion?: string;
}

export class AskHistoryEntry {
  question: string = '';
  answer: string = '';
  citations?: AskHistoryCitation[];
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

export class ServerImportTask {
  id: string = '';
  sourceKind: string = '';
  sourceInput: string = '';
  displayName: string = '';
  status: string = ''; // pending | processing | completed | failed | canceled | duplicate
  stage: string = '';
  error: string = '';
  warning: string = '';
  resultItemId: string = '';
  createdAt: number = 0;
  updatedAt: number = 0;
}

export class ServerImportPage {
  entries: ServerImportTask[] = [];
  active: ServerImportTask[] = [];
  total: number = 0;
}

export class ThemedReadingAsset {
  id: string = '';
  fileName: string = '';
  status: string = '';
  alt: string = '';
}

export class ThemedReadingDesign {
  direction: string = '';
  html: string = '';
  css: string = '';
  assets: ThemedReadingAsset[] = [];
}

export class ThemedReadingPage {
  id: string = '';
  itemId: string = '';
  sourceKind: string = '';
  formatVersion: number = 0;
  design: ThemedReadingDesign | null = null;
  assets: ThemedReadingAsset[] = [];
}

export class ThemedReadingResponse {
  success: boolean = false;
  error: string = '';
  document: string = '';
  page: ThemedReadingPage | null = null;
  stale: boolean = false;
}

// 判断服务端 themedReading:get 响应是否包含可渲染内容（兼容 v1/v2 整页 document 与 v3 page.design.html）
export function hasThemedReadingContent(res: ThemedReadingResponse | null | undefined): boolean {
  if (!res) return false;
  if (res.document && res.document.trim().length > 0) return true;
  if (res.page && res.page.design && res.page.design.html && res.page.design.html.trim().length > 0) {
    return true;
  }
  return false;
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

// 解析 AI 回答中的行内加粗（**text**）、行内代码（`code`）与引用角标（[1]），避免原生 Text 裸露 Markdown 符号。
export function parseInlineRuns(raw: string): InlineRun[] {
  const out: InlineRun[] = [];
  if (!raw) return out;
  const re = /(\*\*([^*\n]+)\*\*|`([^`\n]+)`|\[(\d{1,2})\])/g;
  let last = 0;
  let m: RegExpExecArray | null = re.exec(raw);
  while (m !== null) {
    if (m.index > last) {
      const plain = new InlineRun();
      plain.kind = 'text';
      plain.text = raw.slice(last, m.index);
      out.push(plain);
    }
    const token = new InlineRun();
    if (m[2] !== undefined) {
      token.kind = 'bold';
      token.text = m[2];
    } else if (m[3] !== undefined) {
      token.kind = 'code';
      token.text = m[3];
    } else {
      token.kind = 'cite';
      token.text = `[${m[4]}]`;
    }
    out.push(token);
    last = m.index + m[0].length;
    m = re.exec(raw);
  }
  if (last < raw.length) {
    const tail = new InlineRun();
    tail.kind = 'text';
    tail.text = raw.slice(last);
    out.push(tail);
  }
  return out;
}

// 将 Markdown 回答切分为标题、代码块、引用块、列表项与普通段落，供 ArkUI 原生组件渲染。
export function parseRichBlocks(markdown: string): RichBlock[] {
  const lines = (markdown || '').replace(/\r\n/g, '\n').split('\n');
  const blocks: RichBlock[] = [];
  let inCode = false;
  let codeLang = '';
  let codeLines: string[] = [];

  for (let i = 0; i < lines.length; i++) {
    const rawLine = lines[i];
    const trimmed = rawLine.trim();
    if (trimmed.startsWith('```')) {
      if (!inCode) {
        inCode = true;
        codeLang = trimmed.slice(3).trim();
        codeLines = [];
      } else {
        const b = new RichBlock();
        b.kind = 'codeblock';
        b.prefix = codeLang;
        b.text = codeLines.join('\n');
        blocks.push(b);
        inCode = false;
        codeLang = '';
        codeLines = [];
      }
      continue;
    }
    if (inCode) {
      codeLines.push(rawLine);
      continue;
    }
    if (!trimmed || /^[-*_]{3,}$/.test(trimmed)) continue;
    const hMatch = /^#{1,6}\s+(.+)$/.exec(trimmed);
    if (hMatch) {
      const b = new RichBlock();
      b.kind = 'heading';
      b.runs = parseInlineRuns(hMatch[1]);
      blocks.push(b);
      continue;
    }
    if (trimmed.startsWith('>')) {
      const qBody = trimmed.startsWith('> ') ? trimmed.slice(2) : trimmed.slice(1).trim();
      if (qBody) {
        const b = new RichBlock();
        b.kind = 'quote';
        b.runs = parseInlineRuns(qBody);
        blocks.push(b);
      }
      continue;
    }
    const ulMatch = /^[-*+]\s+(.+)$/.exec(trimmed);
    if (ulMatch) {
      const b = new RichBlock();
      b.kind = 'bullet';
      b.prefix = '• ';
      b.runs = parseInlineRuns(ulMatch[1]);
      blocks.push(b);
      continue;
    }
    const olMatch = /^(\d+\.)\s+(.+)$/.exec(trimmed);
    if (olMatch) {
      const b = new RichBlock();
      b.kind = 'bullet';
      b.prefix = `${olMatch[1]} `;
      b.runs = parseInlineRuns(olMatch[2]);
      blocks.push(b);
      continue;
    }
    const b = new RichBlock();
    b.kind = 'paragraph';
    b.runs = parseInlineRuns(trimmed);
    blocks.push(b);
  }
  if (inCode && codeLines.length > 0) {
    const b = new RichBlock();
    b.kind = 'codeblock';
    b.prefix = codeLang;
    b.text = codeLines.join('\n');
    blocks.push(b);
  }
  return blocks;
}

export function importStatusLabel(status: string, stage: string = ''): string {
  switch (status) {
    case 'pending': return '排队等待中';
    case 'processing': return stage ? `处理中 · ${stage}` : '服务端处理中';
    case 'completed': return '已入库';
    case 'duplicate': return '已存在（去重）';
    case 'failed': return '采集失败';
    case 'canceled': return '已取消';
    default: return status || '未知状态';
  }
}

// 「近期采集记录」分组头副标：处理中优先，其次失败，否则说明全部已入库。
export function importRecordsSummary(tasks: ServerImportTask[]): string {
  if (!tasks || tasks.length === 0) return '暂无近期记录';
  let activeCount = 0;
  let failedCount = 0;
  for (let i = 0; i < tasks.length; i++) {
    const status = tasks[i].status;
    if (status === 'pending' || status === 'processing') activeCount += 1;
    else if (status === 'failed') failedCount += 1;
  }
  if (activeCount > 0) return `最近 ${tasks.length} 条 · ${activeCount} 条处理中`;
  if (failedCount > 0) return `最近 ${tasks.length} 条 · ${failedCount} 条采集失败`;
  return `最近 ${tasks.length} 条 · 当前无排队任务，全部已入库`;
}

// 顶栏连接状态胶囊的简洁来源：去掉空白、协议与末尾斜杠。
export function compactServerOrigin(origin: string): string {
  return (origin || '').trim().replace(/^https?:\/\//i, '').replace(/\/+$/, '');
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
  // 两种问答都只回传最近三轮及对应的引用版本，不带标题或摘录。
  const recent = turns.filter((t: AskTurn): boolean =>
    !t.pending && !t.error && !!t.question.trim() && !!t.answer.trim()
  ).slice(-3);
  const history: AskHistoryEntry[] = [];
  for (const t of recent) {
    const h = new AskHistoryEntry();
    h.question = t.question.trim();
    h.answer = t.answer.trim().slice(0, 1200);
    const refs: AskHistoryCitation[] = [];
    for (const cite of t.citations) {
      const relevant = mode === 'article' ? cite.kind === 'article'
        : cite.kind === 'wiki' || cite.kind === 'item';
      if (!relevant) continue;
      const ref = new AskHistoryCitation();
      ref.kind = cite.kind;
      ref.id = cite.id;
      // 旧时间片缺少转写指纹，保留标识供服务端跳过该轮。
      if (cite.kind !== 'item' || cite.startMs === undefined || cite.sourceVersion?.startsWith('transcript:')) {
        ref.sourceVersion = cite.sourceVersion;
      }
      refs.push(ref);
    }
    if (refs.length > 0) h.citations = refs;
    history.push(h);
  }
  const body = new AskRequestBody();
  body.mode = mode;
  body.question = trimmed;
  body.itemId = mode === 'article' ? itemId.trim() : '';
  body.view = 'body';
  body.history = history;
  return body;
}
