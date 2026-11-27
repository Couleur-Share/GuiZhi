import type { KnowledgeSourceOrigin } from "../types/knowledge";

/**
 * 条目在界面上的信源徽标（对应 docs/agents/server-v2-plan.md 第 4 节的三级信源秩序）：
 * - personal：个人记录（用户原创 manual / Agent 写入 agent，T1）
 * - annotated：含个人批注的外部资料（外部采集但用户写了批注，同样算 T1）
 * - external：外部剪藏（外部采集且没有批注，T3，未经人工核实）
 */
export type SourceBadgeKind = "personal" | "annotated" | "external";

/**
 * 计算信源徽标。sourceOrigin 缺失（旧运行时或尚未回填）时无法判断，返回 null——
 * 宁可不显示，也不把无从判断的条目标成「外部剪藏」误导用户。
 */
export function resolveSourceBadge(item: {
  sourceOrigin?: KnowledgeSourceOrigin | null;
  userNote?: string | null;
}): SourceBadgeKind | null {
  if (item.sourceOrigin === "manual" || item.sourceOrigin === "agent") {
    return "personal";
  }
  if (item.sourceOrigin === "capture") {
    return (item.userNote ?? "").trim() ? "annotated" : "external";
  }
  return null;
}
