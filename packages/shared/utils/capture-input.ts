import { detectForumPlatform } from "@guizhi/shared/utils/forum-platforms";
import { detectVideoPlatform } from "@guizhi/shared/utils/video-platforms";
import {
  extractUrlsFromText,
  isHttpUrlLike,
} from "@guizhi/shared/utils/url-text";

// 采集管线（主进程）也要从视频简介里抠链接，实现搬去了 shared。
// 这里保留再导出，采集框那些调用点与测试不必跟着改路径。
export { extractUrlsFromText, isHttpUrlLike };

/** 该链接有专用采集连接器（视频平台 / 论坛），而不是走通用网页抓取 */
function hasPlatformConnector(url: string): boolean {
  return detectVideoPlatform(url) !== null || detectForumPlatform(url) !== null;
}

export type CaptureDraft =
  | { kind: "empty" }
  | { kind: "urls"; urls: string[] }
  | { kind: "text"; text: string }
  /**
   * 文字里夹着链接：两种解释都成立，由 prefer 定默认、界面上可改判。
   * accompanyingNote 是链接之外的用户附言（已剔除平台分享口令的样板文字），没有时不出现该字段。
   */
  | {
      kind: "mixed";
      urls: string[];
      text: string;
      prefer: "urls" | "text";
      accompanyingNote?: string;
    };

/**
 * 平台生成的分享口令样板：抖音「复制打开抖音，看看…」、快手/淘宝「复制此链接，打开…」、
 * 小红书「😆 口令 😆」与「复制本条信息，打开【小红书】查看」、B 站「【标题-哔哩哔哩】」。
 * 这些是软件替用户写的，不是用户的话，不能当个人批注存下来。
 */
const SHARE_BOILERPLATE_PATTERNS: RegExp[] = [
  /复制(打开|此链接|此消息|本条信息|这段内容|整段)/,
  /打开\s*(抖音|小红书|Dou音|快手|微博|哔哩哔哩|B站|bilibili)/i,
  /😆\s*[A-Za-z0-9]{6,}\s*😆/u,
  /【[^】]*[-|｜丨—]\s*(哔哩哔哩|小红书|bilibili)[^】]*】/i,
];

/**
 * 取出文字里链接之外的用户附言：去掉所有链接、折叠多余空白，保留用户自己的换行。
 * 命中平台分享口令样板时返回空串——那段话不是用户写的。
 */
export function extractAccompanyingNote(text: string, urls: string[]): string {
  // 长链接先删：避免短链接是长链接前缀时把后者削成残片
  let rest = text;
  for (const url of [...urls].sort((a, b) => b.length - a.length)) {
    rest = rest.split(url).join(" ");
  }
  const note = rest
    .split("\n")
    .map((line) => line.replace(/[ \t]+/g, " ").trim())
    .join("\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
  if (!note) return "";
  return SHARE_BOILERPLATE_PATTERNS.some((pattern) => pattern.test(note)) ? "" : note;
}

/**
 * 解析采集框内容。
 *
 * 从浏览器书签或笔记里复制一批链接粘进来是采集的核心用例，而此前只要输入
 * 含任何空白就判定为非链接，整段被塞进一条文本笔记——没有报错也没有提示，
 * 用户以为导入了 20 个网页，实际得到一条纯文本。
 *
 * 按空白切分：全部是 http(s) 链接才作为链接批处理。混进文字的走 mixed——
 * 抖音「0.02 复制打开抖音，看看【…】 https://v.douyin.com/xxx/ :3pm 12/15」
 * 这类分享口令按整段存文本是纯粹的误判，那段话是平台生成的样板而非用户写的
 * 上下文；但「明天看这个 <链接>」里的说明文字是用户自己写的，丢掉才是误判。
 * 两者形状一样，区别只在链接指向哪儿：有专用连接器（视频平台 / 论坛）的
 * 默认采集链接，其余默认存文本，两种都能在提示栏上一键改判。
 */
export function parseCaptureDraft(value: string): CaptureDraft {
  const trimmed = value.trim();
  if (!trimmed) {
    return { kind: "empty" };
  }

  const tokens = trimmed.split(/\s+/).filter(Boolean);
  if (tokens.length > 0 && tokens.every(isHttpUrlLike)) {
    // 同一批里重复粘贴的链接去重，避免生成重复任务
    return { kind: "urls", urls: [...new Set(tokens)] };
  }

  const embedded = extractUrlsFromText(trimmed);
  if (embedded.length > 0) {
    const accompanyingNote = extractAccompanyingNote(trimmed, embedded);
    return {
      kind: "mixed",
      urls: embedded,
      text: trimmed,
      prefer: embedded.every(hasPlatformConnector) ? "urls" : "text",
      ...(accompanyingNote ? { accompanyingNote } : {}),
    };
  }

  return { kind: "text", text: trimmed };
}

export type CaptureAction =
  | { kind: "empty" }
  /** 按链接采集；混合输入里链接之外的用户附言随 accompanyingNote 带出，供写入条目的个人批注 */
  | { kind: "urls"; urls: string[]; accompanyingNote?: string }
  | { kind: "text"; text: string };

/** 结合用户在提示栏上的改判，算出提交时真正要做的事 */
export function resolveCaptureAction(
  draft: CaptureDraft,
  override: "urls" | "text" | null,
): CaptureAction {
  if (draft.kind !== "mixed") {
    return draft;
  }
  return (override ?? draft.prefer) === "urls"
    ? {
        kind: "urls",
        urls: draft.urls,
        ...(draft.accompanyingNote ? { accompanyingNote: draft.accompanyingNote } : {}),
      }
    : { kind: "text", text: draft.text };
}
