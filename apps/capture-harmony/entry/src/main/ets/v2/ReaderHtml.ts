// 归知 2.0 内嵌 ArkWeb 阅读器安全 HTML 渲染器（M2-3）：离线可用、CSP 禁外部脚本、严格转义防 XSS。

import { SyncItem, SyncWikiPage, parseWikiAliases, sourceTierLabel, sourceTierOf } from './SyncModel';

export class ReaderThemeOptions {
  dark: boolean = false;
  accentHex: string = '#2563EB';
  serverOrigin: string = '';
}

export function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function safeHref(url: string): string {
  const trimmed = url.trim();
  if (/^https?:\/\/[^\s"'<>]+$/i.test(trimmed)) return trimmed;
  return '';
}

function renderInline(raw: string, serverOrigin: string): string {
  let out = escapeHtml(raw);
  // 图片：支持 local-image://name 转为同源 /api/media/images/name，离线时优雅降级显示 alt
  out = out.replace(/!\[([^\]]*)\]\(([^)\s]+)\)/g, (_m: string, alt: string, src: string): string => {
    const cleanAlt = alt || '图片';
    if (src.startsWith('local-image://') && serverOrigin) {
      const name = src.slice('local-image://'.length).replace(/[^A-Za-z0-9._-]/g, '');
      if (name) {
        return `<figure class="gz-img"><img src="${escapeHtml(serverOrigin)}/api/media/images/${name}" alt="${cleanAlt}" loading="lazy" /><figcaption>${cleanAlt}</figcaption></figure>`;
      }
    }
    return `<span class="gz-img-placeholder">[图片：${cleanAlt}]</span>`;
  });
  // 行内代码
  out = out.replace(/`([^`]+)`/g, '<code>$1</code>');
  // 链接（只允许 http/https）
  out = out.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_m: string, label: string, url: string): string => {
    const safe = safeHref(url.replace(/&amp;/g, '&'));
    if (!safe) return label;
    return `<a href="${escapeHtml(safe)}">${label}</a>`;
  });
  // 粗体与斜体
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  out = out.replace(/\*([^*]+)\*/g, '<em>$1</em>');
  return out;
}

export function markdownToSafeHtml(markdown: string, serverOrigin: string = ''): string {
  const lines = (markdown || '').replace(/\r\n/g, '\n').split('\n');
  const html: string[] = [];
  let inCode = false;
  let codeLines: string[] = [];
  let inList = false;
  let inQuote = false;

  const closeBlocks = (): void => {
    if (inList) { html.push('</ul>'); inList = false; }
    if (inQuote) { html.push('</blockquote>'); inQuote = false; }
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trim().startsWith('```')) {
      closeBlocks();
      if (!inCode) {
        inCode = true;
        codeLines = [];
      } else {
        html.push(`<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre>`);
        inCode = false;
        codeLines = [];
      }
      continue;
    }
    if (inCode) {
      codeLines.push(line);
      continue;
    }
    const trimmed = line.trim();
    if (!trimmed) {
      closeBlocks();
      continue;
    }
    if (/^[-*_]{3,}$/.test(trimmed)) {
      closeBlocks();
      html.push('<hr />');
      continue;
    }
    const hMatch = /^(#{1,6})\s+(.+)$/.exec(trimmed);
    if (hMatch) {
      closeBlocks();
      const level = Math.min(hMatch[1].length + 1, 6);
      html.push(`<h${level}>${renderInline(hMatch[2], serverOrigin)}</h${level}>`);
      continue;
    }
    if (trimmed.startsWith('> ')) {
      if (inList) { html.push('</ul>'); inList = false; }
      if (!inQuote) { html.push('<blockquote>'); inQuote = true; }
      html.push(`<p>${renderInline(trimmed.slice(2), serverOrigin)}</p>`);
      continue;
    }
    const liMatch = /^(?:[-*+]|\d+\.)\s+(.+)$/.exec(trimmed);
    if (liMatch) {
      if (inQuote) { html.push('</blockquote>'); inQuote = false; }
      if (!inList) { html.push('<ul>'); inList = true; }
      html.push(`<li>${renderInline(liMatch[1], serverOrigin)}</li>`);
      continue;
    }
    closeBlocks();
    html.push(`<p>${renderInline(trimmed, serverOrigin)}</p>`);
  }
  if (inCode) {
    html.push(`<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre>`);
  }
  closeBlocks();
  return html.join('\n');
}

function wrapReaderDocument(title: string, metaHtml: string, bodyHtml: string, theme: ReaderThemeOptions): string {
  const bg = theme.dark ? '#111417' : '#FAFBFC';
  const card = theme.dark ? '#1B2026' : '#FFFFFF';
  const fg = theme.dark ? '#E8ECEF' : '#181C20';
  const muted = theme.dark ? '#9AA5B1' : '#5F6B7A';
  const border = theme.dark ? '#2B323B' : '#E3E8EE';
  const codeBg = theme.dark ? '#161B22' : '#F2F5F8';
  const accent = /^#[0-9A-Fa-f]{6}$/.test(theme.accentHex) ? theme.accentHex : '#2563EB';
  const imgSrc = theme.serverOrigin ? `'self' data: ${escapeHtml(theme.serverOrigin)}` : "'self' data:";

  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src ${imgSrc};" />
<style>
  * { box-sizing: border-box; }
  body { margin: 0; padding: 14px 16px 40px; background: ${bg}; color: ${fg};
    font-family: -apple-system, BlinkMacSystemFont, "HarmonyOS Sans SC", sans-serif;
    font-size: 16px; line-height: 1.75; word-break: break-word; }
  h1 { font-size: 22px; line-height: 1.35; margin: 0 0 10px; }
  h2 { font-size: 19px; margin: 22px 0 8px; }
  h3, h4 { font-size: 17px; margin: 18px 0 6px; }
  .meta { font-size: 12px; color: ${muted}; margin-bottom: 14px; display: flex; flex-wrap: wrap; gap: 6px; }
  .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; background: ${card}; border: 1px solid ${border}; }
  .badge-t1 { color: ${accent}; border-color: ${accent}; }
  .box { background: ${card}; border: 1px solid ${border}; border-radius: 14px; padding: 12px 14px; margin: 12px 0 16px; }
  .box-title { font-size: 12px; font-weight: 600; color: ${accent}; margin-bottom: 6px; }
  p { margin: 0 0 12px; }
  ul { padding-left: 20px; margin: 0 0 12px; }
  li { margin: 4px 0; }
  blockquote { margin: 12px 0; padding: 8px 12px; border-left: 3px solid ${accent}; background: ${card}; color: ${muted}; border-radius: 0 10px 10px 0; }
  pre { background: ${codeBg}; border: 1px solid ${border}; border-radius: 10px; padding: 12px; overflow-x: auto; font-size: 13px; line-height: 1.55; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; background: ${codeBg}; padding: 1px 5px; border-radius: 5px; font-size: 13px; }
  pre code { background: transparent; padding: 0; }
  a { color: ${accent}; text-decoration: none; }
  hr { border: none; border-top: 1px solid ${border}; margin: 18px 0; }
  .gz-img { margin: 12px 0; text-align: center; }
  .gz-img img { max-width: 100%; border-radius: 10px; }
  .gz-img figcaption, .gz-img-placeholder { font-size: 12px; color: ${muted}; }
</style>
</head>
<body>
<h1>${escapeHtml(title || '无标题')}</h1>
${metaHtml}
${bodyHtml}
</body>
</html>`;
}

export function renderItemReaderHtml(
  item: SyncItem,
  collectionName: string,
  tagNames: string[],
  theme: ReaderThemeOptions
): string {
  const tier = sourceTierOf(item);
  const badges: string[] = [
    `<span class="badge ${tier === 'T1' ? 'badge-t1' : ''}">${escapeHtml(tier)} · ${escapeHtml(sourceTierLabel(item))}</span>`
  ];
  if (collectionName) badges.push(`<span class="badge">${escapeHtml(collectionName)}</span>`);
  for (let i = 0; i < tagNames.length; i++) {
    badges.push(`<span class="badge">#${escapeHtml(tagNames[i])}</span>`);
  }
  const metaHtml = `<div class="meta">${badges.join('')}</div>`;
  const parts: string[] = [];
  if (item.userNote && item.userNote.trim()) {
    parts.push(`<div class="box"><div class="box-title">个人批注（高权重信源）</div>${markdownToSafeHtml(item.userNote, theme.serverOrigin)}</div>`);
  }
  if (item.summary && item.summary.trim()) {
    parts.push(`<div class="box"><div class="box-title">AI 摘要</div>${markdownToSafeHtml(item.summary, theme.serverOrigin)}</div>`);
  }
  const mainBody = item.content && item.content.trim()
    ? item.content
    : (item.transcript && item.transcript.trim() ? item.transcript : '暂无正文内容');
  parts.push(markdownToSafeHtml(mainBody, theme.serverOrigin));
  return wrapReaderDocument(item.title || '无标题', metaHtml, parts.join('\n'), theme);
}

export function renderWikiReaderHtml(page: SyncWikiPage, theme: ReaderThemeOptions): string {
  const aliases = parseWikiAliases(page.aliasesJson);
  const badges: string[] = [`<span class="badge badge-t1">T2 · 编译 Wiki</span>`];
  if (page.kind) badges.push(`<span class="badge">${escapeHtml(page.kind)}</span>`);
  if (aliases.length > 0) badges.push(`<span class="badge">别名：${escapeHtml(aliases.join(' / '))}</span>`);
  const metaHtml = `<div class="meta">${badges.join('')}</div>`;
  const parts: string[] = [];
  if (page.summary && page.summary.trim()) {
    parts.push(`<div class="box"><div class="box-title">词条摘要</div>${markdownToSafeHtml(page.summary, theme.serverOrigin)}</div>`);
  }
  parts.push(markdownToSafeHtml(page.body || '暂无词条正文', theme.serverOrigin));
  return wrapReaderDocument(page.title || 'Wiki 词条', metaHtml, parts.join('\n'), theme);
}
