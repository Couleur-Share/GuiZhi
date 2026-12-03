// 归知 2.0 增量同步与本地离线知识库模型（M2-2）：与 apps/desktop-go/server_sync.go 严格对齐。

export interface SyncItem {
  id: string;
  title: string;
  content: string;
  summary: string | null;
  transcript: string | null;
  itemType: string;
  status: string;
  collectionId: string | null;
  isFavorite: boolean;
  isPinned: boolean;
  reviewStatus: string | null;
  userNote: string;
  sourceOrigin: string;
  deletedAt: number | null;
  createdAt: number;
  updatedAt: number;
  sourceUri: string | null;
  platform: string | null;
  tagIds: string[];
}

export interface SyncCollection {
  id: string;
  name: string;
  icon: string | null;
  sortOrder: number;
  createdAt: number;
  updatedAt: number;
}

export interface SyncTag {
  id: string;
  name: string;
  colorKey: string | null;
  createdAt: number;
  updatedAt: number;
}

export interface SyncTombstone {
  entityType: string;
  entityId: string;
  deletedAt: number;
}

export interface SyncWikiPage {
  id: string;
  title: string;
  kind: string;
  summary: string | null;
  body: string;
  aliasesJson: string | null;
  generatedAt: number | null;
  manualEditedAt: number | null;
  createdAt: number;
  updatedAt: number;
  // 编译来源条目 ID（服务端 wiki_page_sources）；旧版服务端或旧离线缓存缺省，一律经 wikiSourceItemIds 读取。
  sourceItemIds?: string[];
}

export interface SyncItemsResponse {
  ok: boolean;
  type: string;
  since: number;
  serverTime: number;
  hasMore: boolean;
  nextSince: number;
  nextAfter: string;
  items: SyncItem[];
  collections?: SyncCollection[];
  tags?: SyncTag[];
  tombstones?: SyncTombstone[];
  catalogTruncated?: boolean;
}

export interface SyncWikiResponse {
  ok: boolean;
  type: string;
  since: number;
  serverTime: number;
  hasMore: boolean;
  nextSince: number;
  nextAfter: string;
  wikiPages: SyncWikiPage[];
}

export class SyncSnapshot {
  version: number = 2;
  itemsSince: number = 0;
  itemsAfter: string = '';
  wikiSince: number = 0;
  wikiAfter: string = '';
  lastSyncedAt: number = 0;
  items: SyncItem[] = [];
  collections: SyncCollection[] = [];
  tags: SyncTag[] = [];
  wikiPages: SyncWikiPage[] = [];
}

export type SourceTier = 'T1' | 'T3';

export class LibraryFilter {
  query: string = '';
  collectionId: string = '';
  tagId: string = '';
  favoritesOnly: boolean = false;
  staleOnly: boolean = false;
  tierFilter: string = '';
  statusFilter: string = ''; // '' (默认排除 archived) | 'archived' | 'all'
}

export const STALE_CAPTURE_DAYS = 0;
const DAY_MS = 24 * 60 * 60 * 1000;

export function sourceTierOf(item: SyncItem): SourceTier {
  if (item.sourceOrigin === 'manual' || item.sourceOrigin === 'agent') return 'T1';
  if (item.userNote && item.userNote.trim().length > 0) return 'T1';
  return 'T3';
}

export function sourceTierLabel(item: SyncItem): string {
  if (item.sourceOrigin === 'manual') return '个人笔记';
  if (item.sourceOrigin === 'agent') return 'AI 笔记';
  if (item.userNote && item.userNote.trim().length > 0) return '已批注';
  return '剪藏';
}

export function platformLabel(platform: string | null, itemType: string = ''): string {
  const key = (platform || '').trim().toLowerCase();
  switch (key) {
    case 'douyin': return '抖音';
    case 'bilibili': return 'B站';
    case 'wechat': return '公众号';
    case 'xiaohongshu': return '小红书';
    case 'youtube': return 'YouTube';
    case 'linuxdo': return 'Linux.do';
    case 'v2ex': return 'V2EX';
    case 'nodeseek': return 'NodeSeek';
    case 'twolibra': return '2Libra';
    case 'appinn': return '小众软件';
    case 'nga': return 'NGA';
    case 'github': return 'GitHub';
    case 'zhihu': return '知乎';
    case 'twitter':
    case 'x': return 'X';
    case 'jike': return '即刻';
    case 'podcast': return '播客';
    case 'web': return '网页';
    default: break;
  }
  if (key) return platform ? platform.trim() : '';
  const t = (itemType || '').trim().toLowerCase();
  if (t === 'note' || t === 'text') return '笔记';
  if (t === 'video') return '视频';
  if (t === 'audio') return '音频';
  return '';
}

export function wikiKindLabel(kind: string): string {
  const key = (kind || '').trim().toLowerCase();
  switch (key) {
    case 'concept': return '概念';
    case 'topic': return '主题';
    case 'entity': return '实体';
    case 'comparison': return '对比';
    case 'index': return '索引';
    case 'log': return '日志';
    case 'guide': return '指南';
    case 'person': return '人物';
    case 'project': return '项目';
    default: return (kind || '').trim();
  }
}

export function isStaleUnreviewed(item: SyncItem, nowMs: number, days: number = STALE_CAPTURE_DAYS): boolean {
  if (item.deletedAt !== null || item.status === 'archived') return false;
  if (item.sourceOrigin !== 'capture') return false;
  if (item.userNote && item.userNote.trim().length > 0) return false;
  if (item.collectionId && item.collectionId.trim().length > 0) return false;
  if (item.isFavorite) return false;
  // days <= 0：刚采集且未整理的条目即计入「待整理」；显式传正数时才按天数过滤
  if (days <= 0) return true;
  return item.updatedAt > 0 && nowMs - item.updatedAt >= days * DAY_MS;
}

// 卡片兜底预览用的候选文本最多读取的字符数：正文可能很长，列表行只需要开头一小段。
const PREVIEW_SCAN_CHARS = 4000;

function cleanPreviewText(raw: string): string {
  const lines = raw
    .slice(0, PREVIEW_SCAN_CHARS)
    .replace(/```[\s\S]*?(```|$)/g, ' ')
    .replace(/!\[[^\]]*\]\([^)]*\)/g, ' ')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/https?:\/\/\S+/gi, ' ')
    .split(/\r?\n/);
  const bodyLines: string[] = [];
  for (let i = 0; i < lines.length; i++) {
    if (/^\s*---+\s*$/.test(lines[i])) continue;
    const trimmed = lines[i].replace(/^\s*(#{1,6}|>+|-|\*)\s*/, '').replace(/(\*\*|`)/g, '').trim();
    if (!trimmed) continue;
    // 跳过归知入库生成的顶栏元数据行（如“平台：V2EX · 作者：… · 节点：…”“站点：…”），直达真正正文或简介
    if (bodyLines.length === 0 && /^(平台|站点|来源|原文链接|原文|发布时间|时长)\s*[：:]/.test(trimmed)) continue;
    bodyLines.push(trimmed.replace(/^(简介|主帖|正文)\s*[：:]\s*/, ''));
  }
  return bodyLines.join(' ').replace(/\s+/g, ' ').trim();
}

// 无个人批注的卡片兜底摘要：按 summary → content → transcript 取首个清洗后非空的文本，去掉 Markdown 标记、图片、链接与裸 URL 后截断。
export function itemPreviewExcerpt(item: SyncItem, maxChars: number = 120): string {
  if (item.userNote && item.userNote.trim().length > 0) return '';
  const sources: string[] = [item.summary || '', item.content || '', item.transcript || ''];
  for (let i = 0; i < sources.length; i++) {
    const text = cleanPreviewText(sources[i]);
    if (!text) continue;
    return text.length > maxChars ? `${text.slice(0, maxChars).trim()}…` : text;
  }
  return '';
}

export function parseWikiAliases(aliasesJson: string | null): string[] {
  if (!aliasesJson) return [];
  try {
    const parsed = JSON.parse(aliasesJson) as string[];
    if (!Array.isArray(parsed)) return [];
    const out: string[] = [];
    for (let i = 0; i < parsed.length; i++) {
      const value = typeof parsed[i] === 'string' ? parsed[i].trim() : '';
      if (value) out.push(value);
    }
    return out;
  } catch {
    return [];
  }
}

export function applyItemsPage(snapshot: SyncSnapshot, page: SyncItemsResponse): SyncSnapshot {
  const itemMap = new Map<string, SyncItem>();
  for (let i = 0; i < snapshot.items.length; i++) {
    itemMap.set(snapshot.items[i].id, snapshot.items[i]);
  }
  const incomingItems = page.items || [];
  for (let i = 0; i < incomingItems.length; i++) {
    const item = incomingItems[i];
    if (item.deletedAt !== null && item.deletedAt !== undefined) {
      itemMap.delete(item.id);
    } else {
      itemMap.set(item.id, item);
    }
  }

  const colMap = new Map<string, SyncCollection>();
  for (let i = 0; i < snapshot.collections.length; i++) {
    colMap.set(snapshot.collections[i].id, snapshot.collections[i]);
  }
  const incomingCols = page.collections || [];
  for (let i = 0; i < incomingCols.length; i++) {
    colMap.set(incomingCols[i].id, incomingCols[i]);
  }

  const tagMap = new Map<string, SyncTag>();
  for (let i = 0; i < snapshot.tags.length; i++) {
    tagMap.set(snapshot.tags[i].id, snapshot.tags[i]);
  }
  const incomingTags = page.tags || [];
  for (let i = 0; i < incomingTags.length; i++) {
    tagMap.set(incomingTags[i].id, incomingTags[i]);
  }

  const wikiMap = new Map<string, SyncWikiPage>();
  for (let i = 0; i < snapshot.wikiPages.length; i++) {
    wikiMap.set(snapshot.wikiPages[i].id, snapshot.wikiPages[i]);
  }

  const tombstones = page.tombstones || [];
  for (let i = 0; i < tombstones.length; i++) {
    const tb = tombstones[i];
    if (tb.entityType === 'knowledge_item' || tb.entityType === 'item') {
      itemMap.delete(tb.entityId);
    } else if (tb.entityType === 'collection') {
      colMap.delete(tb.entityId);
    } else if (tb.entityType === 'tag') {
      tagMap.delete(tb.entityId);
    } else if (tb.entityType === 'wiki_page' || tb.entityType === 'wiki') {
      wikiMap.delete(tb.entityId);
    }
  }

  const next = new SyncSnapshot();
  next.version = 2;
  next.itemsSince = page.nextSince;
  next.itemsAfter = page.hasMore ? page.nextAfter : '';
  next.wikiSince = snapshot.wikiSince;
  next.wikiAfter = snapshot.wikiAfter;
  next.lastSyncedAt = page.serverTime || snapshot.lastSyncedAt;
  next.items = Array.from(itemMap.values()).sort((a: SyncItem, b: SyncItem): number => {
    if (a.isPinned !== b.isPinned) return a.isPinned ? -1 : 1;
    return b.updatedAt - a.updatedAt;
  });
  next.collections = Array.from(colMap.values()).sort((a: SyncCollection, b: SyncCollection): number => {
    if (a.sortOrder !== b.sortOrder) return a.sortOrder - b.sortOrder;
    return a.name.localeCompare(b.name);
  });
  next.tags = Array.from(tagMap.values()).sort((a: SyncTag, b: SyncTag): number => a.name.localeCompare(b.name));
  next.wikiPages = Array.from(wikiMap.values()).sort((a: SyncWikiPage, b: SyncWikiPage): number => b.updatedAt - a.updatedAt);
  return next;
}

export function applyWikiPage(snapshot: SyncSnapshot, page: SyncWikiResponse): SyncSnapshot {
  const wikiMap = new Map<string, SyncWikiPage>();
  for (let i = 0; i < snapshot.wikiPages.length; i++) {
    wikiMap.set(snapshot.wikiPages[i].id, snapshot.wikiPages[i]);
  }
  const incoming = page.wikiPages || [];
  for (let i = 0; i < incoming.length; i++) {
    // 升级后服务端返回的 sourceItemIds（含 []）归一化后原地保留数组类型，落盘后不再被判为旧协议缺字段。
    if (Array.isArray(incoming[i].sourceItemIds)) {
      incoming[i].sourceItemIds = wikiSourceItemIds(incoming[i]);
    }
    wikiMap.set(incoming[i].id, incoming[i]);
  }
  const next = new SyncSnapshot();
  next.version = 2;
  next.itemsSince = snapshot.itemsSince;
  next.itemsAfter = snapshot.itemsAfter;
  next.wikiSince = page.nextSince;
  next.wikiAfter = page.hasMore ? page.nextAfter : '';
  next.lastSyncedAt = page.serverTime || snapshot.lastSyncedAt;
  next.items = snapshot.items.slice();
  next.collections = snapshot.collections.slice();
  next.tags = snapshot.tags.slice();
  next.wikiPages = Array.from(wikiMap.values()).sort((a: SyncWikiPage, b: SyncWikiPage): number => b.updatedAt - a.updatedAt);
  return next;
}

function splitTerms(query: string): string[] {
  const raw = query.trim().toLowerCase().split(/\s+/);
  const terms: string[] = [];
  for (let i = 0; i < raw.length; i++) {
    if (raw[i]) terms.push(raw[i]);
  }
  return terms;
}

export function searchItems(
  items: SyncItem[],
  tags: SyncTag[],
  filter: LibraryFilter,
  nowMs: number = Date.now()
): SyncItem[] {
  const tagNameMap = new Map<string, string>();
  for (let i = 0; i < tags.length; i++) {
    tagNameMap.set(tags[i].id, tags[i].name.toLowerCase());
  }
  const terms = splitTerms(filter.query);
  const scored: Array<[number, SyncItem]> = [];

  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item.deletedAt !== null) continue;
    if (filter.statusFilter === 'archived') {
      if (item.status !== 'archived') continue;
    } else if (filter.statusFilter !== 'all' && item.status === 'archived') {
      continue;
    }
    if (filter.collectionId === '__uncategorized__') {
      if (item.collectionId) continue;
    } else if (filter.collectionId && item.collectionId !== filter.collectionId) {
      continue;
    }
    if (filter.tagId && !item.tagIds.includes(filter.tagId)) continue;
    if (filter.favoritesOnly && !item.isFavorite) continue;
    if (filter.staleOnly && !isStaleUnreviewed(item, nowMs)) continue;
    if (filter.tierFilter && sourceTierOf(item) !== filter.tierFilter) continue;

    if (terms.length === 0) {
      scored.push([0, item]);
      continue;
    }

    const title = (item.title || '').toLowerCase();
    const note = (item.userNote || '').toLowerCase();
    const summary = (item.summary || '').toLowerCase();
    const body = (item.content || '').toLowerCase();
    const transcript = (item.transcript || '').toLowerCase();
    const tagParts: string[] = [];
    for (let t = 0; t < item.tagIds.length; t++) {
      const name = tagNameMap.get(item.tagIds[t]);
      if (name) tagParts.push(name);
    }
    const tagText = tagParts.join(' ');

    let matchedAll = true;
    let score = 0;
    for (let k = 0; k < terms.length; k++) {
      const term = terms[k];
      let termScore = 0;
      if (title.includes(term)) termScore += 10;
      if (note.includes(term)) termScore += 10;
      if (tagText.includes(term)) termScore += 5;
      if (summary.includes(term)) termScore += 3;
      if (body.includes(term) || transcript.includes(term)) termScore += 1;
      if (termScore === 0) {
        matchedAll = false;
        break;
      }
      score += termScore;
    }
    if (!matchedAll) continue;
    // T1 个人真知检索加权，与服务端三级信源排序保持一致
    if (sourceTierOf(item) === 'T1') score += 4;
    scored.push([score, item]);
  }

  scored.sort((a: [number, SyncItem], b: [number, SyncItem]): number => {
    if (terms.length > 0 && a[0] !== b[0]) return b[0] - a[0];
    if (a[1].isPinned !== b[1].isPinned) return a[1].isPinned ? -1 : 1;
    return b[1].updatedAt - a[1].updatedAt;
  });

  const out: SyncItem[] = [];
  for (let i = 0; i < scored.length; i++) out.push(scored[i][1]);
  return out;
}

function sameStringArray(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

function sameSyncItem(a: SyncItem, b: SyncItem): boolean {
  return a.updatedAt === b.updatedAt &&
    a.title === b.title &&
    a.content === b.content &&
    a.summary === b.summary &&
    a.transcript === b.transcript &&
    a.status === b.status &&
    a.collectionId === b.collectionId &&
    a.isFavorite === b.isFavorite &&
    a.isPinned === b.isPinned &&
    a.reviewStatus === b.reviewStatus &&
    a.userNote === b.userNote &&
    a.sourceOrigin === b.sourceOrigin &&
    a.sourceUri === b.sourceUri &&
    a.platform === b.platform &&
    sameStringArray(a.tagIds, b.tagIds);
}

function sameSyncWikiPage(a: SyncWikiPage, b: SyncWikiPage): boolean {
  return a.updatedAt === b.updatedAt &&
    a.title === b.title &&
    a.kind === b.kind &&
    a.summary === b.summary &&
    a.body === b.body &&
    a.aliasesJson === b.aliasesJson &&
    a.generatedAt === b.generatedAt &&
    a.manualEditedAt === b.manualEditedAt &&
    Array.isArray(a.sourceItemIds) === Array.isArray(b.sourceItemIds) &&
    sameStringArray(wikiSourceItemIds(a), wikiSourceItemIds(b));
}

// 本地缓存是否仍含旧协议词条（sourceItemIds 缺字段）。已升级服务端对无来源词条返回 []，不算缺字段。
export function hasLegacyMissingWikiSources(pages: SyncWikiPage[]): boolean {
  if (!pages || pages.length === 0) return false;
  for (let i = 0; i < pages.length; i++) {
    if (!Array.isArray(pages[i].sourceItemIds)) return true;
  }
  return false;
}

// 服务端是否已支持词条来源：以返回页首条词条是否携带数组类型 sourceItemIds 判定（空数组也算支持）。
export function serverSupportsWikiSources(page: SyncWikiResponse): boolean {
  const list = page ? page.wikiPages : undefined;
  return Array.isArray(list) && list.length > 0 && Array.isArray(list[0].sourceItemIds);
}

// 归一化词条来源条目 ID：缺省/非数组/非字符串/空串一律忽略，保序去重。
export function wikiSourceItemIds(page: SyncWikiPage): string[] {
  const raw = page.sourceItemIds;
  if (!raw || !Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (let i = 0; i < raw.length; i++) {
    const id = typeof raw[i] === 'string' ? raw[i].trim() : '';
    if (id && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

// 服务端游标使用 since >=（含等号），每次增量拉取都会回传最新毫秒的边界记录；
// 按实际差异计数，避免无变更刷新时误报“已更新 N 条”。
export function countItemsPageChanges(before: SyncSnapshot, page: SyncItemsResponse): number {
  const prevMap = new Map<string, SyncItem>();
  for (let i = 0; i < before.items.length; i++) {
    prevMap.set(before.items[i].id, before.items[i]);
  }
  const changed = new Set<string>();
  const incoming = page.items || [];
  for (let i = 0; i < incoming.length; i++) {
    const item = incoming[i];
    const prev = prevMap.get(item.id);
    if (item.deletedAt !== null && item.deletedAt !== undefined) {
      if (prev !== undefined) changed.add(item.id);
    } else if (prev === undefined || !sameSyncItem(prev, item)) {
      changed.add(item.id);
    }
  }
  const tombstones = page.tombstones || [];
  for (let i = 0; i < tombstones.length; i++) {
    const tb = tombstones[i];
    if ((tb.entityType === 'knowledge_item' || tb.entityType === 'item') && prevMap.has(tb.entityId)) {
      changed.add(tb.entityId);
    }
  }
  return changed.size;
}

export function countWikiTombstoneRemovals(before: SyncSnapshot, page: SyncItemsResponse): number {
  const prevWiki = new Set<string>();
  for (let i = 0; i < before.wikiPages.length; i++) {
    prevWiki.add(before.wikiPages[i].id);
  }
  const removed = new Set<string>();
  const tombstones = page.tombstones || [];
  for (let i = 0; i < tombstones.length; i++) {
    const tb = tombstones[i];
    if ((tb.entityType === 'wiki_page' || tb.entityType === 'wiki') && prevWiki.has(tb.entityId)) {
      removed.add(tb.entityId);
    }
  }
  return removed.size;
}

export function countWikiPageChanges(before: SyncSnapshot, page: SyncWikiResponse): number {
  const prevMap = new Map<string, SyncWikiPage>();
  for (let i = 0; i < before.wikiPages.length; i++) {
    prevMap.set(before.wikiPages[i].id, before.wikiPages[i]);
  }
  const changed = new Set<string>();
  const incoming = page.wikiPages || [];
  for (let i = 0; i < incoming.length; i++) {
    const w = incoming[i];
    const prev = prevMap.get(w.id);
    if (prev === undefined || !sameSyncWikiPage(prev, w)) {
      changed.add(w.id);
    }
  }
  return changed.size;
}

export function formatSyncNotice(
  hadCache: boolean,
  itemsSynced: number,
  wikiSynced: number,
  prevItems: number,
  prevWiki: number,
  totalItems: number,
  totalWiki: number
): string {
  if (!hadCache) {
    if (totalItems > 0 && totalWiki > 0) return `已同步 ${totalItems} 条知识 · ${totalWiki} 页 Wiki`;
    if (totalItems > 0) return `已同步 ${totalItems} 条知识`;
    if (totalWiki > 0) return `已同步 ${totalWiki} 页 Wiki`;
    return '已是最新';
  }
  if (itemsSynced > 0 && wikiSynced > 0) return `已更新 ${itemsSynced} 条知识 · ${wikiSynced} 页 Wiki`;
  if (itemsSynced > 0) return `已更新 ${itemsSynced} 条知识`;
  if (wikiSynced > 0) return `已更新 ${wikiSynced} 页 Wiki`;
  if (totalItems !== prevItems || totalWiki !== prevWiki) return '知识库已同步最新变化';
  return '已是最新';
}

// 词条加权打分：标题 10、别名 8、摘要 4、正文 1，所有词都必须命中；未命中返回 -1。
function scoreWikiPage(p: SyncWikiPage, terms: string[]): number {
  const title = (p.title || '').toLowerCase();
  const aliases = parseWikiAliases(p.aliasesJson).join(' ').toLowerCase();
  const summary = (p.summary || '').toLowerCase();
  const body = (p.body || '').toLowerCase();
  let score = 0;
  for (let k = 0; k < terms.length; k++) {
    const term = terms[k];
    let ts = 0;
    if (title.includes(term)) ts += 10;
    if (aliases.includes(term)) ts += 8;
    if (summary.includes(term)) ts += 4;
    if (body.includes(term)) ts += 1;
    if (ts === 0) return -1;
    score += ts;
  }
  return score;
}

export function searchWikiPages(pages: SyncWikiPage[], query: string, kindFilter: string = ''): SyncWikiPage[] {
  const kindKey = (kindFilter || '').trim();
  const base = kindKey
    ? pages.filter((p: SyncWikiPage): boolean => (p.kind || '').trim() === kindKey)
    : pages;
  const terms = splitTerms(query);
  if (terms.length === 0) return base.slice();
  const scored: Array<[number, SyncWikiPage]> = [];
  for (let i = 0; i < base.length; i++) {
    const score = scoreWikiPage(base[i], terms);
    if (score >= 0) scored.push([score, base[i]]);
  }
  scored.sort((a: [number, SyncWikiPage], b: [number, SyncWikiPage]): number => {
    if (a[0] !== b[0]) return b[0] - a[0];
    return b[1].updatedAt - a[1].updatedAt;
  });
  const out: SyncWikiPage[] = [];
  for (let i = 0; i < scored.length; i++) out.push(scored[i][1]);
  return out;
}

// 列表展示用别名：按大小写不敏感去重，并隐去已被标题完整包含的冗余短别名（检索仍用完整 parseWikiAliases）。
export function distinctWikiAliases(title: string, aliasesJson: string | null): string[] {
  const titleKey = (title || '').trim().toLowerCase();
  const all = parseWikiAliases(aliasesJson);
  const seen = new Set<string>();
  const out: string[] = [];
  for (let i = 0; i < all.length; i++) {
    const key = all[i].toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    if (titleKey && titleKey.includes(key)) continue;
    out.push(all[i]);
  }
  return out;
}

// 一次 O(N) 预处理：每页「双向关联词条数」= 本页指向的其他词条 ∪ 指向本页的其他词条（去重，排除自身）。
export function computeWikiLinkCounts(pages: SyncWikiPage[]): Map<string, number> {
  const keyToId = new Map<string, string>();
  for (let i = 0; i < pages.length; i++) {
    const idKey = (pages[i].id || '').trim().toLowerCase();
    const titleKey = (pages[i].title || '').trim().toLowerCase();
    if (idKey && !keyToId.has(idKey)) keyToId.set(idKey, pages[i].id);
    if (titleKey && !keyToId.has(titleKey)) keyToId.set(titleKey, pages[i].id);
  }
  for (let i = 0; i < pages.length; i++) {
    const aliases = parseWikiAliases(pages[i].aliasesJson);
    for (let j = 0; j < aliases.length; j++) {
      const key = aliases[j].toLowerCase();
      if (key && !keyToId.has(key)) keyToId.set(key, pages[i].id);
    }
  }
  const neighbors = new Map<string, Set<string>>();
  for (let i = 0; i < pages.length; i++) neighbors.set(pages[i].id, new Set<string>());
  const linkRe = /\[\[([^\]\n]+)\]\]/g;
  for (let i = 0; i < pages.length; i++) {
    const page = pages[i];
    if (!page.body) continue;
    linkRe.lastIndex = 0;
    let m: RegExpExecArray | null = linkRe.exec(page.body);
    while (m !== null) {
      const targetId = keyToId.get(normalizeWikiTargetKey(m[1]));
      if (targetId !== undefined && targetId !== page.id) {
        const mine = neighbors.get(page.id);
        const theirs = neighbors.get(targetId);
        if (mine !== undefined) mine.add(targetId);
        if (theirs !== undefined) theirs.add(page.id);
      }
      m = linkRe.exec(page.body);
    }
  }
  const out = new Map<string, number>();
  for (let i = 0; i < pages.length; i++) {
    const set = neighbors.get(pages[i].id);
    out.set(pages[i].id, set === undefined ? 0 : set.size);
  }
  return out;
}

export type WikiSortMode = 'recent' | 'links' | 'title';

// 有效（未删除、未归档）条目 -> 所属合集 ID 的索引；无合集的条目不入表。
export function buildItemCollectionIndex(items: SyncItem[]): Map<string, string> {
  const out = new Map<string, string>();
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    if (it.deletedAt !== null && it.deletedAt !== undefined) continue;
    if (it.status === 'archived') continue;
    if (it.collectionId) out.set(it.id, it.collectionId);
  }
  return out;
}

function wikiPageCollectionIds(page: SyncWikiPage, itemCollection: Map<string, string>): string[] {
  const ids = wikiSourceItemIds(page);
  const out: string[] = [];
  for (let i = 0; i < ids.length; i++) {
    const cid = itemCollection.get(ids[i]);
    if (cid !== undefined && !out.includes(cid)) out.push(cid);
  }
  return out;
}

function compareWikiBySort(a: SyncWikiPage, b: SyncWikiPage, sortMode: WikiSortMode, linkCounts: Map<string, number>): number {
  if (sortMode === 'title') return (a.title || '').localeCompare(b.title || '', 'zh-CN');
  if (sortMode === 'links') {
    const diff = (linkCounts.get(b.id) ?? 0) - (linkCounts.get(a.id) ?? 0);
    if (diff !== 0) return diff;
  }
  return b.updatedAt - a.updatedAt;
}

// 类型 + 来源合集筛选后的词条（不含搜索词与排序）；列表占位符、分类计数都基于它。
export function scopeWikiPages(pages: SyncWikiPage[], items: SyncItem[], kindFilter: string, collectionFilter: string): SyncWikiPage[] {
  const kindKey = (kindFilter || '').trim();
  let base = kindKey ? pages.filter((p: SyncWikiPage): boolean => (p.kind || '').trim() === kindKey) : pages.slice();
  if (collectionFilter) {
    const itemCollection = buildItemCollectionIndex(items);
    base = base.filter((p: SyncWikiPage): boolean => wikiPageCollectionIds(p, itemCollection).includes(collectionFilter));
  }
  return base;
}

// 列表页：类型 + 来源合集筛选 → 搜索打分（有搜索词时分数优先）→ 按排序模式（同分/无搜索词）。
export function filterAndSortWikiPages(
  pages: SyncWikiPage[],
  items: SyncItem[],
  query: string,
  kindFilter: string,
  collectionFilter: string,
  sortMode: WikiSortMode,
  linkCounts: Map<string, number>
): SyncWikiPage[] {
  const base = scopeWikiPages(pages, items, kindFilter, collectionFilter);
  const terms = splitTerms(query);
  if (terms.length === 0) {
    return base.sort((a: SyncWikiPage, b: SyncWikiPage): number => compareWikiBySort(a, b, sortMode, linkCounts));
  }
  const scored: Array<[number, SyncWikiPage]> = [];
  for (let i = 0; i < base.length; i++) {
    const score = scoreWikiPage(base[i], terms);
    if (score >= 0) scored.push([score, base[i]]);
  }
  scored.sort((a: [number, SyncWikiPage], b: [number, SyncWikiPage]): number => {
    if (a[0] !== b[0]) return b[0] - a[0];
    return compareWikiBySort(a[1], b[1], sortMode, linkCounts);
  });
  const out: SyncWikiPage[] = [];
  for (let i = 0; i < scored.length; i++) out.push(scored[i][1]);
  return out;
}

// 每个来源合集关联的词条数（同一词条命中同合集多篇来源只计 1 次）；可限定当前词条类型。
export function wikiCollectionCounts(pages: SyncWikiPage[], items: SyncItem[], kindFilter: string = ''): Map<string, number> {
  const itemCollection = buildItemCollectionIndex(items);
  const kindKey = (kindFilter || '').trim();
  const out = new Map<string, number>();
  for (let i = 0; i < pages.length; i++) {
    if (kindKey && (pages[i].kind || '').trim() !== kindKey) continue;
    const cids = wikiPageCollectionIds(pages[i], itemCollection);
    for (let j = 0; j < cids.length; j++) out.set(cids[j], (out.get(cids[j]) ?? 0) + 1);
  }
  return out;
}
function normalizeWikiTargetKey(raw: string): string {
  const base = (raw || '').split('|')[0].split('#')[0].trim();
  return base.toLowerCase();
}

// 按标题、ID 或别名解析 [[Wiki 双链]] 目标词条，支持离线直达。
export function resolveWikiLink(pages: SyncWikiPage[], rawTarget: string): SyncWikiPage | null {
  const key = normalizeWikiTargetKey(rawTarget);
  if (!key) return null;
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    if (p.id.toLowerCase() === key || (p.title || '').trim().toLowerCase() === key) {
      return p;
    }
  }
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    const aliases = parseWikiAliases(p.aliasesJson);
    for (let j = 0; j < aliases.length; j++) {
      if (aliases[j].toLowerCase() === key) return p;
    }
  }
  return null;
}

// 计算当前词条的反向链接（引用了当前词条标题或别名的其它 Wiki 页）。
export function findWikiBacklinks(pages: SyncWikiPage[], current: SyncWikiPage): SyncWikiPage[] {
  if (!current) return [];
  const keys = new Set<string>();
  const titleKey = (current.title || '').trim().toLowerCase();
  if (titleKey) keys.add(titleKey);
  const aliases = parseWikiAliases(current.aliasesJson);
  for (let i = 0; i < aliases.length; i++) {
    const k = aliases[i].trim().toLowerCase();
    if (k) keys.add(k);
  }
  if (keys.size === 0) return [];

  const out: SyncWikiPage[] = [];
  const linkRe = /\[\[([^\]\n]+)\]\]/g;
  for (let i = 0; i < pages.length; i++) {
    const candidate = pages[i];
    if (candidate.id === current.id || !candidate.body) continue;
    linkRe.lastIndex = 0;
    let m: RegExpExecArray | null = linkRe.exec(candidate.body);
    let hit = false;
    while (m !== null) {
      if (keys.has(normalizeWikiTargetKey(m[1]))) {
        hit = true;
        break;
      }
      m = linkRe.exec(candidate.body);
    }
    if (hit) out.push(candidate);
  }
  return out;
}
