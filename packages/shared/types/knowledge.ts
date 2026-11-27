/**
 * 知识域类型：条目 / 集合 / 标签。
 * 时间戳统一为 Unix 毫秒（UTC）。
 */

export const KNOWLEDGE_ITEM_TYPES = [
  "note",
  "webpage",
  "video",
  "image",
  "audio",
  "document",
  "snippet",
  "forum",
] as const;

export type KnowledgeItemType = (typeof KNOWLEDGE_ITEM_TYPES)[number];

/**
 * 条目状态只有「活跃」与「归档」两态。
 *
 * v0.6 之前还有一个 inbox 态，本意是「待整理」，但它不 gate 任何消费路径
 * （问答检索、Wiki 编译、语义索引一律无视 status），也没有任何自动化会推进它，
 * 于是永远停在 inbox——「收件箱」和「全部」显示的是同一批条目。
 * 待整理的真实信号是「还没归到任何知识库」，见 scope 的 uncategorized。
 */
export const KNOWLEDGE_ITEM_STATUSES = ["active", "archived"] as const;

export type KnowledgeItemStatus = (typeof KNOWLEDGE_ITEM_STATUSES)[number];

/**
 * 导入后是否仍需人工复核。
 *
 * 这不是新的工作流状态，也不阻断阅读、搜索或问答：归知是个人知识库，
 * 自动抽取有缺口时先保住已经拿到的内容，再把不确定性明确交给用户处理。
 */
export const KNOWLEDGE_REVIEW_STATUSES = ["clear", "needs_review"] as const;

export type KnowledgeReviewStatus =
  (typeof KNOWLEDGE_REVIEW_STATUSES)[number];

/**
 * 条目的信源来源：用户亲手写的、AI 经 MCP 写入的、外部采集（剪藏/导入）的。
 * 整理视角靠它区分「我写的」与「待消化的剪藏」。
 */
export const KNOWLEDGE_SOURCE_ORIGINS = ["manual", "agent", "capture"] as const;

export type KnowledgeSourceOrigin = (typeof KNOWLEDGE_SOURCE_ORIGINS)[number];

export const TAG_COLOR_KEYS = [
  "red",
  "orange",
  "amber",
  "green",
  "teal",
  "blue",
  "indigo",
  "purple",
  "pink",
  "gray",
] as const;

export type TagColorKey = (typeof TAG_COLOR_KEYS)[number];

export interface Tag {
  id: string;
  name: string;
  colorKey: TagColorKey;
  /** 关联的未删除条目数（列表查询时附带） */
  itemCount?: number;
  createdAt: number;
  updatedAt: number;
}

export interface Collection {
  id: string;
  name: string;
  icon?: string | null;
  sortOrder: number;
  /** 集合内未删除条目数（列表查询时附带） */
  itemCount?: number;
  createdAt: number;
  updatedAt: number;
}

export interface KnowledgeItem {
  id: string;
  title: string;
  content: string;
  summary?: string | null;
  transcript?: string | null;
  itemType: KnowledgeItemType;
  status: KnowledgeItemStatus;
  collectionId?: string | null;
  isFavorite: boolean;
  isPinned: boolean;
  /** 导入质量检查的结果；手工创建及未发现异常的条目为 clear。 */
  reviewStatus?: KnowledgeReviewStatus;
  /** 需要复核的具体原因，保留采集阶段的可读诊断。 */
  reviewReasons?: string[];
  /** 最近一次采集的来源 URI（source_records 联查带出；手工条目为 null） */
  sourceUri?: string | null;
  /** 用户对条目的个人批注（与正文分开存放，参与全文检索，权重与标题相同） */
  userNote?: string;
  /** 信源来源：manual / agent / capture */
  sourceOrigin?: KnowledgeSourceOrigin;
  /** 软删除时间；null 表示未在回收站 */
  deletedAt?: number | null;
  createdAt: number;
  updatedAt: number;
  tags: Tag[];
}

/** 列表轻量投影（不含完整正文） */
export interface KnowledgeItemListEntry {
  reviewStatus?: KnowledgeReviewStatus;
  reviewReasons?: string[];
  userNote?: string;
  sourceOrigin?: KnowledgeSourceOrigin;
  id: string;
  title: string;
  /** 正文前段纯文本摘要 */
  snippet: string;
  itemType: KnowledgeItemType;
  status: KnowledgeItemStatus;
  collectionId?: string | null;
  isFavorite: boolean;
  isPinned: boolean;
  /** 采集来源平台（SourcePlatform）；手工条目为 null */
  platform?: string | null;
  deletedAt?: number | null;
  createdAt: number;
  updatedAt: number;
  tags: Tag[];
}

/** 侧栏导航范围。uncategorized = 未归入任何知识库，即待整理队列 */
export const KNOWLEDGE_SCOPES = [
  "uncategorized",
  "all",
  "favorites",
  "archived",
  "trash",
] as const;

export type KnowledgeScope = (typeof KNOWLEDGE_SCOPES)[number];

/** 列表排序字段（置顶条目始终在最前） */
export const KNOWLEDGE_SORT_FIELDS = [
  "updatedAt",
  "createdAt",
  "title",
] as const;

export type KnowledgeSortField = (typeof KNOWLEDGE_SORT_FIELDS)[number];

export type KnowledgeSortOrder = "asc" | "desc";

export interface KnowledgeItemQuery {
  /** Internal retrieval exclusion, applied before ranking and pagination. */
  excludedItemIds?: string[];
  scope: KnowledgeScope;
  collectionId?: string;
  tagId?: string;
  /** 采集来源平台（SourcePlatform）；见 shared/utils/source-platforms.ts */
  platform?: string;
  /**
   * 把结果限制在若干知识库内（MCP 的可访问范围）。与 collectionId 是两回事：
   * 那个是「用户此刻在看哪个库」，这个是「调用方最多能看见哪些库」，两者叠加。
   * 不传 = 不限制。
   */
  collectionScope?: {
    ids: string[];
    /** 未分类条目（collection_id IS NULL）是否也算在内 */
    includeUncategorized: boolean;
  };
  /** 全文搜索关键词；非空时结果按相关性排序 */
  search?: string;
  /**
   * 搜索串的编译方式，默认 phrase（片段 AND、中文整段相邻）。
   * 自然语言问句要用 recall，否则中文长句会被编译成一个
   * 要求逐字连续出现的 phrase，必然零命中。
   */
  searchMode?: "phrase" | "recall";
  /** scope=all 时把归档条目一并纳入（AI 问答检索：归档 ≠ 移出知识） */
  includeArchived?: boolean;
  /** 默认 updatedAt；search 非空时被相关度排序覆盖 */
  sortBy?: KnowledgeSortField;
  /** 默认 desc；search 非空时被相关度排序覆盖 */
  sortOrder?: KnowledgeSortOrder;
  limit?: number;
  /** 不透明 keyset 游标；提供时优先于 offset。 */
  cursor?: string | null;
  offset?: number;
  /** 整理视角：只看某个信源来源的条目 */
  sourceOrigin?: KnowledgeSourceOrigin;
  /** 整理视角：只看未归入任何知识库的条目（与 scope 叠加） */
  uncategorizedOnly?: boolean;
  /**
   * 整理视角：「待消化剪藏」——来源为 capture、没有批注、未归知识库、未收藏，
   * 且超过 staleDays 天没有更新。
   */
  staleUnreviewed?: boolean;
  /** staleUnreviewed 的未更新天数阈值，默认 30；非正数按默认处理 */
  staleDays?: number;
}

/**
 * 侧栏分面计数的上下文。
 *
 * 三个分面（知识库 / 标签 / 平台）在统计各自的选项时会忽略同组条件，
 * 但保留这里的其余条件；范围数字仍是全局概览，不受此对象影响。
 */
export interface KnowledgeFacetCountsQuery {
  scope: KnowledgeScope;
  collectionId?: string;
  tagId?: string;
  /** 采集来源平台（SourcePlatform）；见 shared/utils/source-platforms.ts */
  platform?: string;
  /** 与列表相同的全文检索条件，避免搜索结果与侧栏可选项脱节。 */
  search?: string;
  searchMode?: "phrase" | "recall";
  /** scope=all 时是否纳入归档；正常知识库浏览保持 false。 */
  includeArchived?: boolean;
}

/**
 * 批量修改多个条目。
 *
 * 标签用「追加 / 移除」而不是整体替换：批量打标签时各条目原有的标签不一样，
 * 替换语义会把它们一起抹掉。
 */
export interface BulkUpdateKnowledgeItemsInput {
  collectionId?: string | null;
  isFavorite?: boolean;
  isPinned?: boolean;
  status?: KnowledgeItemStatus;
  addTagNames?: string[];
  removeTagNames?: string[];
  reviewStatus?: KnowledgeReviewStatus;
  reviewReasons?: string[];
}

export interface KnowledgeItemListResult {
  entries: KnowledgeItemListEntry[];
  total: number;
  /** 当前页之后仍有数据时返回；下一页应优先使用它。 */
  nextCursor?: string | null;
}

export interface CreateKnowledgeItemInput {
  title?: string;
  content?: string;
  /** 口播转写稿（在线视频导入时随条目一并写入） */
  transcript?: string | null;
  itemType?: KnowledgeItemType;
  status?: KnowledgeItemStatus;
  collectionId?: string | null;
  tagNames?: string[];
  reviewStatus?: KnowledgeReviewStatus;
  reviewReasons?: string[];
  /** 个人批注；默认空 */
  userNote?: string;
  /** 信源来源；通过外部入口创建且未传时按 manual，采集管线显式传 capture */
  sourceOrigin?: KnowledgeSourceOrigin;
}

export interface UpdateKnowledgeItemInput {
  title?: string;
  content?: string;
  summary?: string | null;
  transcript?: string | null;
  itemType?: KnowledgeItemType;
  status?: KnowledgeItemStatus;
  collectionId?: string | null;
  isFavorite?: boolean;
  isPinned?: boolean;
  reviewStatus?: KnowledgeReviewStatus;
  reviewReasons?: string[];
  /** 全量替换标签（按名称，缺失的自动创建） */
  tagNames?: string[];
  userNote?: string;
  sourceOrigin?: KnowledgeSourceOrigin;
}

/**
 * 侧栏计数。
 *
 * 范围数字是全局概览；三个 by… 映射则是当前筛选上下文下的分面计数。
 */
export interface KnowledgeCounts {
  uncategorized: number;
  all: number;
  favorites: number;
  archived: number;
  trash: number;
  byCollection: Record<string, number>;
  byTag: Record<string, number>;
  /** 按采集来源平台分组；手工条目没有来源记录，不出现在任何一组里 */
  byPlatform: Record<string, number>;
}

export interface CreateCollectionInput {
  name: string;
  icon?: string | null;
}

export interface UpdateCollectionInput {
  name?: string;
  icon?: string | null;
  sortOrder?: number;
}

export interface CreateTagInput {
  name: string;
  colorKey?: TagColorKey;
}

export interface UpdateTagInput {
  name?: string;
  colorKey?: TagColorKey;
}
