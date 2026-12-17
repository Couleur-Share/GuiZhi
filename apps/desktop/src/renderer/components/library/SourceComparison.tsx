import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { KnowledgeItem } from "@guizhi/shared/types";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";
import { Modal } from "../ui/Modal";

// 按原文对照，不将只出现一次的词句推断为事实冲突。
function evidence(item: KnowledgeItem) {
  const lines = [item.content, item.transcript ?? ""].flatMap(text =>
    text.split(/\r?\n|(?<=[。！？])/u).map(line => line.trim()).filter(Boolean));
  const fields = new Map<string, Set<string>>();
  for (const line of lines) {
    const pair = /^([^:：=]{1,60})\s*[:：=]\s*(.+)$/u.exec(line);
    if (!pair) continue;
    const key = pair[1].trim();
    const values = fields.get(key) ?? new Set();
    values.add(pair[2].replace(/[。；;]$/, "").trim());
    fields.set(key, values);
  }
  return { lines, fields, distinct: new Set(lines) };
}

export function compareSources(a: KnowledgeItem, b: KnowledgeItem) {
  const sides = [evidence(a), evidence(b)];
  const conflicts: string[] = [];
  for (const [field, values] of sides[0].fields) {
    const other = sides[1].fields.get(field);
    if (other && (other.size !== values.size || [...values].some(value => !other.has(value)))) {
      conflicts.push(field + " · " + [...values].join(" / ") + " ↔ " + [...other].join(" / "));
    }
  }
  return {
    conflicts,
    same: !!sides[0].lines.length && a.content === b.content && (a.transcript ?? "") === (b.transcript ?? ""),
    differences: sides.map((side, i) => side.lines.filter(line => !sides[1 - i].distinct.has(line))),
  };
}

type Review = (sources: KnowledgeItem[], addition: string) => Promise<{ ok: boolean; error?: string }>;

export function SourceComparison({ ids, onClose, onReview }: {
  ids: string[]; onClose: () => void; onReview?: Review;
}) {
  const { t } = useTranslation();
  const [a, b] = ids;
  const [items, setItems] = useState<KnowledgeItem[]>();
  const [loadError, setLoadError] = useState("");
  const [retry, setRetry] = useState(0);
  const [draft, setDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const label = t("library.compareSources");
  useEffect(() => {
    let active = true;
    setLoadError("");
    setItems(undefined);
    Promise.all([a, b].map(async id => {
      const item = await window.api.knowledge.get(id);
      if (!item || item.deletedAt != null) throw new Error(t("library.sourceUnavailable"));
      return item;
    })).then(pair => {
      if (active) setItems(pair);
    }).catch(cause => {
      if (!active) return;
      setLoadError(cause instanceof Error ? cause.message : String(cause));
      reportOperationError("library.compareSources", label, cause);
    });
    return () => { active = false; };
  }, [a, b, retry, label, t]);
  const result = useMemo(() => items && compareSources(items[0], items[1]), [items]);
  const citation = (item: KnowledgeItem) => (item.title || t("library.untitled")).replace(/[`\r\n]/g, " ")
    + " · " + new Date(item.updatedAt).toISOString() + " · " + item.id;
  async function save() {
    setSaving(true);
    const addition = "### " + t("library.sourceReview") + "\n\n" + draft.trim() + "\n\n"
      + items!.map(item => "- `" + citation(item) + "`").join("\n");
    const saved = await onReview!(items!, addition);
    setSaving(false);
    if (saved.ok) onClose();
    else {
      const message = saved.error || t("library.sourceChanged");
      setError(message);
      reportOperationError("library.sourceReview", t("library.sourceReview"), message);
    }
  }
  return <Modal isOpen title={onReview ? t("library.sourceReview") : label}
    subtitle={t("library.compareScope")} onClose={onClose} size="2xl"
    showCloseButton={!saving} closeOnEscape={!saving && !draft} closeOnBackdrop={!saving && !draft}>
    {loadError ? <LoadErrorState message={loadError} onRetry={() => setRetry(n => n + 1)} />
      : !items || !result ? <p role="status">{t("common.loading")}</p>
      : <div className="space-y-4 text-sm leading-6">
        {result.same && <p role="status" className="rounded-lg bg-accent px-3 py-2">{t("library.sameSources")}</p>}
        {!!result.conflicts.length && <section className="rounded-lg border border-border bg-muted/50 px-3 py-2">
          <h3 className="font-semibold">{t("library.fieldConflicts")}</h3>
          {result.conflicts.map(line => <p key={line} className="break-words">{line}</p>)}
        </section>}
        <div className="grid gap-3 sm:grid-cols-2">
          {items.map((item, i) => <section key={item.id} className="min-w-0 space-y-2 break-words rounded-xl border border-border p-3">
            <h3 className="font-semibold">{item.title || t("library.untitled")}</h3>
            <p className="select-text text-xs text-muted-foreground">{new Date(item.updatedAt).toISOString()} · {item.id}</p>
            <h4 className="text-xs font-medium text-primary">{t("library.uniquePassages", { count: result.differences[i].length })}</h4>
            <div className="max-h-48 select-text space-y-2 overflow-auto">
              {result.differences[i].map((line, n) => <p key={n}>{line}</p>)}
            </div>
            <details>
              <summary className="cursor-pointer text-primary">{t("library.compareOriginal")}</summary>
              <div className="max-h-64 select-text overflow-auto whitespace-pre-wrap">{item.content}
                {item.transcript && <p className="mt-2 border-t pt-2">{item.transcript}</p>}
              </div>
            </details>
          </section>)}
        </div>
        {onReview && <div className="space-y-2">
          <label className="block font-medium">{t("library.reviewConclusion")}
            <textarea rows={3} value={draft} disabled={saving} onChange={e => setDraft(e.target.value)}
              placeholder={t("library.reviewExample")}
              className="mt-1 block w-full resize-y rounded-lg border border-border bg-background px-3 py-2 font-normal"/>
          </label>
          <p className="text-xs text-muted-foreground">{t("library.reviewAppend")}</p>
          {error && <p role="alert" className="select-text text-destructive">{error}</p>}
        </div>}
        <div className="flex justify-end gap-3">
          <button type="button" disabled={saving} onClick={onClose} className="px-3 py-1.5">{t("common.close")}</button>
          {onReview && <button type="button" disabled={saving || !draft.trim()} onClick={() => void save()}
            className="rounded-lg bg-primary px-3 py-1.5 text-primary-foreground disabled:opacity-50">{t("library.confirmReview")}</button>}
        </div>
      </div>}
  </Modal>;
}
