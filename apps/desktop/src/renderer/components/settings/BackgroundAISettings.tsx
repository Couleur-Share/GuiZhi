import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { reportOperationError } from "../../stores/operation-error.store";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { LoadErrorState } from "../ui/LoadErrorState";
import { Select } from "../ui/Select";
import { useToast } from "../ui/Toast";
import { SettingSection, ToggleSwitch } from "./shared";

type Options = {
  project: string;
  native: boolean;
  wiki: boolean;
  images: boolean;
  notes: boolean;
  inputRate: number;
  outputRate: number;
};
type Status = {
  options: Options;
  routes: string;
  embedding: string;
  wiki: string;
  wikiHost: string;
  nativeReady: boolean;
  wikiReady: boolean;
  jobs: Record<
    string,
    {
      state: string;
      failed: boolean;
      reviewToken?: string;
      review?: {
        id: number;
        project: string;
        model: string;
        started: number;
        charged: number;
        status: string;
      }[];
      lastSuccessAt: number | null;
      nextRunAt: number | null;
    }
  >;
  missing: string[];
};
async function background(body: object): Promise<Status> {
  const response = await fetch("/api/ai/background", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error);
  return result;
}

export function BackgroundAISettings({
  projects,
  revision,
  refresh,
}: {
  projects: string[];
  revision: number;
  refresh: () => void;
}) {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const [data, setData] = useState<Status>();
  const [options, setOptions] = useState<Options>();
  const [loadError, setLoadError] = useState("");
  const [pending, setPending] = useState(false);
  const [action, setAction] = useState("");
  const label = t("settings.aiSchedule");
  useEffect(() => {
    let active = true;
    void background({ action: "list" })
      .then((result) => {
        if (active) {
          setData(result);
          setOptions(result.options);
        }
      })
      .catch((err: Error) => {
        if (active) {
          setLoadError(err.message);
          reportOperationError("settings.aiSchedule", label, err);
        }
      });
    return () => {
      active = false;
    };
  }, [label, revision]);
  if (loadError)
    return <LoadErrorState message={loadError} onRetry={refresh} />;
  if (!data || !options) return null;
  const current = options;
  const review = data.jobs[action]?.review;
  const sources = {
    native: data.embedding
      ? "Google · " + data.embedding + " · 768"
      : t("settings.aiChooseNative"),
    wiki: data.wiki
      ? data.wiki + " · " + data.wikiHost
      : t("settings.aiChooseWiki"),
  };
  const enabled = current.native || current.wiki;
  const invalid =
    (enabled && !projects.includes(current.project)) ||
    (current.native && !data.embedding) ||
    (current.wiki &&
      (!data.wiki || current.inputRate <= 0 || current.outputRate <= 0));
  const dirty = JSON.stringify(data.options) !== JSON.stringify(current);
  async function apply(next: string) {
    setPending(true);
    try {
      await background(
        next === "save"
          ? { action: "save", options: current, revision, routes: data?.routes }
          : {
              action: "run",
              id: next,
              reviewToken: data?.jobs[next]?.reviewToken,
            },
      );
      showToast(t("settings.aiSaved"), "success");
      refresh();
    } catch (err) {
      reportOperationError("settings.aiSchedule", label, err);
      refresh();
    } finally {
      setAction("");
      setPending(false);
    }
  }
  function toggle(key: "native" | "wiki" | "images" | "notes", text: string) {
    return (
      <div className="flex items-center justify-between gap-3">
        <span>{text}</span>
        <ToggleSwitch
          ariaLabel={text}
          checked={current[key]}
          disabled={pending}
          onChange={(v) => setOptions({ ...current, [key]: v })}
        />
      </div>
    );
  }
  return (
    <SettingSection title={label}>
      <div className="space-y-4 p-4">
        <p className="text-xs leading-relaxed text-muted-foreground">
          {t("settings.aiScheduleHint")}
        </p>
        <Select
          ariaLabel={t("settings.aiProject")}
          disabled={pending}
          value={current.project}
          options={[
            { value: "", label: t("settings.aiSelectBudget") },
            ...projects.map((value) => ({ value, label: value })),
          ]}
          onChange={(project) => setOptions({ ...current, project })}
        />
        {(["native", "wiki"] as const).map((key) => {
          const id =
            key === "wiki"
              ? "renderer-wiki-compile"
              : "renderer-semantic-index";
          const job = data.jobs[id];
          const ready = key === "wiki" ? data.wikiReady : data.nativeReady;
          return (
            <div
              key={key}
              className="space-y-2 rounded-lg border border-border p-3"
            >
              {toggle(
                key,
                key === "wiki"
                  ? t("settings.aiWikiJob")
                  : t("settings.aiNativeJob"),
              )}
              <p className="break-words text-xs text-muted-foreground">
                {sources[key]}
              </p>
              {key === "native" && current.native && (
                <>
                  {toggle("images", t("settings.aiJobImages"))}
                  {toggle("notes", t("settings.aiJobNotes"))}
                  {data.missing.length > 0 && (
                    <details className="break-all text-xs">
                      <summary className="cursor-pointer">
                        {t("settings.aiMissingImages", {
                          count: data.missing.length,
                        })}
                      </summary>
                      <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap">
                        {data.missing.join("\n")}
                      </pre>
                    </details>
                  )}
                </>
              )}
              {key === "wiki" && current.wiki && (
                <div className="grid gap-2 sm:grid-cols-2">
                  {(["inputRate", "outputRate"] as const).map((rate) => (
                    <label key={rate} className="grid gap-1 text-xs">
                      {rate === "inputRate"
                        ? t("settings.aiInputRate")
                        : t("settings.aiOutputRate")}
                      <input
                        className="min-w-0 rounded-md border border-border bg-background px-3 py-2 text-sm"
                        type="number"
                        min="0"
                        step="any"
                        value={current[rate] || ""}
                        onChange={(e) =>
                          setOptions({
                            ...current,
                            [rate]: Number(e.target.value),
                          })
                        }
                      />
                    </label>
                  ))}
                </div>
              )}
              {data.options[key] && (
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                  <span>
                    {!ready
                      ? t("settings.aiJobBlocked")
                      : job?.state === "running"
                        ? t("settings.aiJobRunning")
                        : job?.review
                          ? t("settings.aiReviewPaused")
                          : job?.failed
                            ? t("settings.aiJobFailed")
                            : t("settings.aiJobScheduled")}
                    {job?.lastSuccessAt &&
                      " · " +
                        t("settings.aiJobLast") +
                        " " +
                        new Date(job.lastSuccessAt).toLocaleString()}
                  </span>
                  <button
                    type="button"
                    className="font-medium text-primary disabled:opacity-50"
                    disabled={
                      !ready || dirty || pending || job?.state === "running"
                    }
                    onClick={() => setAction(id)}
                  >
                    {t(
                      job?.review
                        ? "settings.aiReviewResume"
                        : "settings.aiRunNow",
                    )}
                  </button>
                </div>
              )}
            </div>
          );
        })}
        <div className="flex items-center gap-4">
          <button
            type="button"
            disabled={pending || invalid}
            className="rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50"
            onClick={() => (enabled ? setAction("save") : void apply("save"))}
          >
            {t("settings.aiSaveSchedule")}
          </button>
          <button type="button" onClick={refresh} disabled={pending}>
            {t("settings.aiRefreshJobs")}
          </button>
        </div>
        {action && (
          <ConfirmDialog
            isOpen
            isLoading={pending}
            onClose={() => setAction("")}
            title={review ? t("settings.aiReviewResume") : label}
            confirmText={
              action === "save"
                ? t("common.save")
                : t(review ? "settings.aiResumeConfirmed" : "settings.aiRunNow")
            }
            cancelText={t("common.cancel")}
            onConfirm={() => void apply(action)}
            message={
              <span className="block space-y-2 break-words">
                <strong>{current.project}</strong>
                {current.native && action !== "renderer-wiki-compile" && (
                  <span className="block">
                    {sources.native}
                    {current.images && " · " + t("settings.aiJobImages")}
                    {current.notes && " · " + t("settings.aiJobNotes")}
                  </span>
                )}
                {current.wiki && action !== "renderer-semantic-index" && (
                  <span className="block">
                    {sources.wiki} · ${current.inputRate} / $
                    {current.outputRate}
                  </span>
                )}
                {review && (
                  <>
                    <strong className="block text-amber-700 dark:text-amber-400">
                      {t("settings.aiReviewWarning")}
                    </strong>
                    {action === "renderer-wiki-compile" && (
                      <span className="block">
                        {t("settings.aiReviewWiki")}
                      </span>
                    )}
                    <span className="block max-h-36 select-text overflow-y-auto">
                      {review.map((entry) => (
                        <span className="block" key={entry.id}>
                          #{entry.id} ·{" "}
                          {new Date(entry.started * 1000).toLocaleString()} ·{" "}
                          {entry.project} · {entry.model} · $
                          {(entry.charged / 1e6).toFixed(6)} · {entry.status}
                        </span>
                      ))}
                    </span>
                  </>
                )}
                <span className="block">{t("settings.aiScheduleConfirm")}</span>
              </span>
            }
          />
        )}
      </div>
    </SettingSection>
  );
}
