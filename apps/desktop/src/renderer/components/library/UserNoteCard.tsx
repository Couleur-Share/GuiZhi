import { useCallback, useEffect, useRef, useState } from "react";
import { BookmarkIcon, CheckIcon, Loader2Icon } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { KnowledgeItem } from "@guizhi/shared/types";
import {
  resolveSourceBadge,
  type SourceBadgeKind,
} from "@guizhi/shared/utils/source-tier";
import { translate } from "../../i18n";
import { runGuardedMutation } from "../../stores/operation-error.store";
import { useKnowledgeStore } from "../../stores/knowledge.store";
import { CHIP_BASE, CHIP_MUTED } from "./detail-chips";

/** 停止输入多久后自动保存 */
export const USER_NOTE_SAVE_DEBOUNCE_MS = 800;

type SaveStatus = "idle" | "saving" | "saved" | "error";

const BADGE_STYLE: Record<SourceBadgeKind, string> = {
  personal: `${CHIP_BASE} border-primary/40 bg-primary/10 text-primary`,
  annotated: `${CHIP_BASE} border-primary/30 text-foreground`,
  external: CHIP_MUTED,
};

/** 信源徽标：个人记录 / 含批注资料 / 外部剪藏；来源未知时不显示 */
export function SourceOriginBadge({
  item,
}: {
  item: Pick<KnowledgeItem, "sourceOrigin" | "userNote">;
}) {
  const { t } = useTranslation();
  const kind = resolveSourceBadge(item);
  if (!kind) return null;
  const meta: Record<SourceBadgeKind, { label: string; tip: string }> = {
    personal: {
      label: t("library.sourcePersonal", "个人记录"),
      tip: t(
        "library.sourcePersonalTip",
        "你自己或 Agent 写入的内容，检索与问答时优先参考",
      ),
    },
    annotated: {
      label: t("library.sourceAnnotated", "含批注资料"),
      tip: t(
        "library.sourceAnnotatedTip",
        "外部采集的资料，附有你的个人批注，检索时按个人真知对待",
      ),
    },
    external: {
      label: t("library.sourceExternal", "外部剪藏"),
      tip: t(
        "library.sourceExternalTip",
        "外部采集且没有个人批注，未经人工核实",
      ),
    },
  };
  return (
    <span
      className={BADGE_STYLE[kind]}
      data-testid="source-origin-badge"
      data-kind={kind}
      title={meta[kind].tip}
    >
      {meta[kind].label}
    </span>
  );
}

/**
 * 个人批注 / 核心结论（userNote）卡片，放在条目详情头部下方。
 *
 * 批注与正文分开存放、参与全文检索，不走正文的事务草稿：停止输入后防抖保存，失焦与切走条目时立即保存；
 * 保存经 runGuardedMutation，失败会以带详情的 toast 提示，卡片内保留「重试」，修改内容不会丢。
 * 调用方应以 item.id 作 key，切换条目时本组件整体重建。
 */
export function UserNoteCard({
  item,
  readOnly = false,
}: {
  item: KnowledgeItem;
  readOnly?: boolean;
}) {
  const { t } = useTranslation();
  const itemId = item.id;
  const serverNote = item.userNote ?? "";
  const [value, setValue] = useState(serverNote);
  const [status, setStatus] = useState<SaveStatus>("idle");
  // latest：输入框当前内容；saved：最近一次确认落盘（或从服务端读到）的内容
  const latestRef = useRef(serverNote);
  const savedRef = useRef(serverNote);
  const savingRef = useRef(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // 外部改动（Agent 整理、刷新）同步进来；有未保存的本地输入时不覆盖
  useEffect(() => {
    if (latestRef.current !== savedRef.current || serverNote === savedRef.current) return;
    latestRef.current = serverNote;
    savedRef.current = serverNote;
    setValue(serverNote);
  }, [serverNote]);

  const persist = useCallback(
    async (next: string): Promise<boolean> => {
      let saved: KnowledgeItem | null = null;
      const ok = await runGuardedMutation(
        "library.actionSaveUserNote",
        translate("library.actionSaveUserNote", "保存个人批注"),
        async () => {
          saved = await window.api.knowledge.update(itemId, { userNote: next });
          if (!saved) throw new Error("条目不存在或已被删除");
        },
      );
      if (!ok || !saved) return false;
      savedRef.current = next;
      useKnowledgeStore.getState().applyServerItem(saved);
      return true;
    },
    [itemId],
  );

  /** 把最新内容落盘；保存途中又有输入则在本轮结束后接着存，失败即停（由用户重试） */
  const flush = useCallback(async () => {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (savingRef.current) return;
    savingRef.current = true;
    try {
      while (latestRef.current !== savedRef.current) {
        setStatus("saving");
        if (!(await persist(latestRef.current))) {
          setStatus("error");
          return;
        }
      }
      setStatus("saved");
    } finally {
      savingRef.current = false;
    }
  }, [persist]);

  const flushRef = useRef(flush);
  flushRef.current = flush;
  // 切走条目 / 卸载时把没存的存掉
  useEffect(
    () => () => {
      if (latestRef.current !== savedRef.current) void flushRef.current();
    },
    [],
  );

  const onChange = (next: string) => {
    setValue(next);
    latestRef.current = next;
    if (status !== "saving") setStatus("idle");
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      void flush();
    }, USER_NOTE_SAVE_DEBOUNCE_MS);
  };

  const statusLabel =
    status === "saving"
      ? t("library.userNoteSaving", "保存中…")
      : status === "saved"
        ? t("library.userNoteSaved", "已保存")
        : null;

  return (
    <section
      data-testid="user-note-card"
      aria-label={t("library.userNoteTitle", "个人批注")}
      className="shrink-0 px-6 pb-2"
    >
      <div className="rounded-xl border border-border/70 bg-muted/20 px-3 py-2">
        <div className="mb-1 flex items-center gap-2 text-xs">
          <BookmarkIcon
            className="h-3.5 w-3.5 shrink-0 text-muted-foreground"
            aria-hidden="true"
          />
          <span className="font-medium text-muted-foreground">
            {t("library.userNoteTitle", "个人批注")}
          </span>
          <SourceOriginBadge item={item} />
          <span className="min-w-0 flex-1" />
          {status === "error" ? (
            <span className="inline-flex items-center gap-1.5 text-destructive" role="alert">
              {t("library.userNoteSaveFailed", "保存失败")}
              <button
                type="button"
                data-testid="user-note-retry"
                onClick={() => void flush()}
                className="rounded px-1 underline-offset-2 hover:underline"
              >
                {t("common.retry", "重试")}
              </button>
            </span>
          ) : statusLabel ? (
            <span
              className="inline-flex items-center gap-1 text-muted-foreground"
              role="status"
            >
              {status === "saving" ? (
                <Loader2Icon
                  className="h-3 w-3 animate-spin motion-reduce:animate-none"
                  aria-hidden="true"
                />
              ) : (
                <CheckIcon className="h-3 w-3" aria-hidden="true" />
              )}
              {statusLabel}
            </span>
          ) : null}
        </div>
        <textarea
          value={value}
          data-testid="user-note-input"
          readOnly={readOnly}
          rows={2}
          aria-label={t("library.userNoteTitle", "个人批注")}
          onChange={(event) => onChange(event.target.value)}
          onBlur={() => void flush()}
          placeholder={t(
            "library.userNotePlaceholder",
            "写下你的看法或核心结论，搜索与问答会优先参考",
          )}
          className="max-h-40 min-h-[2.75rem] w-full resize-y bg-transparent text-sm leading-relaxed text-foreground placeholder:text-muted-foreground/70 focus:outline-none read-only:cursor-default"
        />
      </div>
    </section>
  );
}
