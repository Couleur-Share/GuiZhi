import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { reportOperationError } from "../../stores/operation-error.store";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { LoadErrorState } from "../ui/LoadErrorState";
import { useToast } from "../ui/Toast";
import { Select } from "../ui/Select";
import { VectorIndexSettings } from "./VectorIndexSettings";
import { BackgroundAISettings } from "./BackgroundAISettings";
import { SettingSection } from "./shared";

type Mode = "inherit" | "local" | "cloud";
type Target = {
  id: string;
  name: string;
  kind: string;
  mode: Mode;
  effective: Mode;
};
type Preview = {
  target: Target;
  mode: Mode;
  revision: number;
  items: number;
  blocked: number;
  tokens: string[];
};
type Budget = {
  project: string;
  daily: number;
  monthly: number;
  today: number;
  month: number;
};
type Attempt = {
  id: number;
  project: string;
  model: string;
  started: number;
  attempt: number;
  reserved?: number;
  charged: number;
  units: number;
  status: string;
  jobId?: string;
  reviewed?: boolean;
};
type Overview = {
  revision: number;
  guarded: boolean;
  targets: Target[];
  budgets: Budget[];
  attempts: Attempt[];
  coverage?: {
    budgeted: string[];
    usageOnly: string[];
    localOnly: string[];
  };
};

async function request<T>(body: object): Promise<T> {
  const response = await fetch("/api/ai/policy", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error);
  return data as T;
}

const money = (micros: number) => "$" + (micros / 1e6).toFixed(6);
const field =
  "min-w-0 rounded-md border border-border bg-background px-3 py-2 text-sm";
const button =
  "rounded-md bg-primary px-4 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50";

export default function AIPrivacySettings() {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const [kind, setKind] = useState("collection");
  const [search, setSearch] = useState("");
  const [reload, setReload] = useState(0);
  const [data, setData] = useState<Overview>();
  const [loadError, setLoadError] = useState("");
  const [pending, setPending] = useState(false);
  const [preview, setPreview] = useState<Preview>();
  const [project, setProject] = useState("");
  const [daily, setDaily] = useState("");
  const [monthly, setMonthly] = useState("");
  const modes = {
    inherit: t("settings.aiInherit"),
    local: t("settings.aiLocal"),
    cloud: t("settings.aiCloud"),
  };

  useEffect(() => {
    let active = true;
    setLoadError("");
    setData(undefined);
    const timer = setTimeout(() => {
      void request<Overview>({ action: "list", kind, search })
        .then((result) => {
          if (active) setData(result);
        })
        .catch((error: Error) => {
          if (!active) return;
          setLoadError(error.message);
          reportOperationError(
            "settings.aiPrivacy",
            t("settings.aiPrivacy"),
            error,
          );
        });
    }, 180);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [kind, search, reload, t]);

  async function update(
    action: "preview" | "save" | "budget",
    target?: Target,
    mode?: Mode,
  ) {
    setPending(true);
    try {
      if (action === "preview" && target && mode) {
        const result = await request<Omit<Preview, "target" | "mode">>({
          action,
          kind,
          id: target.id,
          mode,
        });
        setPreview({ ...result, target, mode });
      } else {
        const body =
          action === "budget"
            ? {
                project,
                daily: Math.round(Number(daily) * 1e6),
                monthly: Math.round(Number(monthly) * 1e6),
                revision: data?.revision,
              }
            : {
                id: preview?.target.id,
                mode: preview?.mode,
                revision: preview?.revision,
              };
        setData(await request<Overview>({ action, kind, search, ...body }));
        setPreview(undefined);
        showToast(t("settings.aiSaved"), "success");
      }
    } catch (error) {
      setPreview(undefined);
      reportOperationError(
        "settings.aiPrivacy",
        t("settings.aiPrivacy"),
        error,
      );
      setReload((v) => v + 1);
    } finally {
      setPending(false);
    }
  }

  if (loadError)
    return (
      <LoadErrorState
        message={loadError}
        onRetry={() => setReload((v) => v + 1)}
      />
    );

  return (
    <div className="space-y-6 text-sm">
      <SettingSection title={t("settings.aiPolicyScope")}>
        <div className="space-y-3 p-4">
          <p className="font-medium">
            {data && t(data.guarded ? "settings.aiStatus" : "settings.aiOff")}
          </p>
          <p className="text-muted-foreground">
            {t("settings.aiPolicyExplain")}
          </p>
          <div className="flex gap-2">
            <Select
              className="w-32 shrink-0"
              ariaLabel={t("settings.aiPolicyScope")}
              disabled={pending}
              value={kind}
              onChange={(value) => {
                setKind(value);
                setSearch("");
              }}
              options={[
                { value: "collection", label: t("settings.aiCollections") },
                { value: "item", label: t("settings.aiItems") },
              ]}
            />
            <input
              className={field + " flex-1"}
              type="search"
              disabled={pending}
              value={search}
              placeholder={t("settings.aiFind")}
              aria-label={t("settings.aiFind")}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
          <div className="max-h-64 divide-y divide-border overflow-auto">
            {!data
              ? t("common.loading")
              : !data.targets.length
                ? t("settings.aiEmpty")
                : data.targets.map((target) => (
                    <div
                      className="flex items-center justify-between gap-2 py-2"
                      key={target.id}
                    >
                      <div className="min-w-0">
                        <div className="truncate">
                          {target.name || target.id}
                        </div>
                        <div className="text-xs text-muted-foreground">
                          {t("settings.aiEffective")} ·{" "}
                          {modes[target.effective]}
                        </div>
                      </div>
                      <Select
                        ariaLabel={target.name || target.id}
                        value={target.mode}
                        disabled={pending}
                        className="w-40 shrink-0"
                        align="end"
                        onChange={(value) =>
                          void update("preview", target, value as Mode)
                        }
                        options={Object.entries(modes).map(
                          ([value, label]) => ({ value, label }),
                        )}
                      />
                    </div>
                  ))}
          </div>
          <p className="text-xs leading-relaxed text-muted-foreground">
            {t("settings.aiPolicyWarning")}
          </p>
        </div>
      </SettingSection>
      <SettingSection title={t("settings.aiBudget")}>
        <div className="space-y-4 p-4">
          <p className="text-muted-foreground">
            {t("settings.aiBudgetExplain")}
          </p>
          <div className="grid gap-2 rounded-md border border-border bg-muted/30 p-3 text-xs">
            <p className="font-medium text-foreground">
              {t("settings.aiCoverageTitle")}
            </p>
            <p>
              <strong>{t("settings.aiCoverageBudgeted")}：</strong>
              {t("settings.aiCoverageBudgetedDesc")}
            </p>
            <p>
              <strong>{t("settings.aiCoverageUsageOnly")}：</strong>
              {t("settings.aiCoverageUsageOnlyDesc")}
            </p>
            <p>
              <strong>{t("settings.aiCoverageLocalOnly")}：</strong>
              {t("settings.aiCoverageLocalOnlyDesc")}
            </p>
          </div>
          <form
            className="grid items-end gap-3 sm:grid-cols-[2fr_1fr_1fr_auto]"
            onSubmit={(e) => {
              e.preventDefault();
              void update("budget");
            }}
          >
            <label className="grid gap-1">
              {t("settings.aiProject")}
              <input
                className={field}
                required
                pattern="[a-z][a-z0-9\-]{0,62}"
                value={project}
                onChange={(e) => setProject(e.target.value)}
              />
            </label>
            <label className="grid gap-1">
              {t("settings.aiDaily")}
              <input
                className={field}
                required
                type="number"
                min="0"
                step="0.000001"
                value={daily}
                onChange={(e) => setDaily(e.target.value)}
              />
            </label>
            <label className="grid gap-1">
              {t("settings.aiMonthly")}
              <input
                className={field}
                required
                type="number"
                min={daily || "0"}
                step="0.000001"
                value={monthly}
                onChange={(e) => setMonthly(e.target.value)}
              />
            </label>
            <button
              type="submit"
              className={button}
              disabled={pending || !data}
            >
              {t("common.save")}
            </button>
          </form>
          {data?.budgets.map((b) => (
            <button
              type="button"
              key={b.project}
              className="block w-full rounded-md bg-muted/50 p-3 text-left"
              onClick={() => {
                setProject(b.project);
                setDaily(String(b.daily / 1e6));
                setMonthly(String(b.monthly / 1e6));
              }}
            >
              <strong>{b.project}</strong> · {money(b.daily)} /{" "}
              {money(b.monthly)}
              <span className="block text-xs text-muted-foreground">
                {t("settings.aiUsage")} · {money(b.today)} / {money(b.month)}
              </span>
            </button>
          ))}
        </div>
      </SettingSection>
      {data && (
        <BackgroundAISettings
          projects={data.budgets
            .filter((b) => b.daily > 0 && b.monthly > 0)
            .map((b) => b.project)}
          revision={data.revision}
          refresh={() => setReload((v) => v + 1)}
        />
      )}
      {data && <VectorIndexSettings key={data.revision} />}
      <SettingSection title={t("settings.aiAttempts")}>
        <div className="divide-y divide-border p-4">
          {data && !data.attempts.length && (
            <p className="text-muted-foreground">
              {t("settings.aiNoAttempts")}
            </p>
          )}
          {data?.attempts.map((a) => {
            const jobLabel =
              a.jobId === "renderer-semantic-index"
                ? t("settings.aiJobLabelSemantic")
                : a.jobId === "renderer-wiki-compile"
                  ? t("settings.aiJobLabelWiki")
                  : a.jobId === ""
                    ? t("settings.aiJobLabelQuery")
                    : "";
            return (
              <p key={a.id} className="select-text py-2">
                {new Date(a.started * 1000).toLocaleString()} · {a.project}
                {jobLabel ? ` · ${jobLabel}` : ""} · {a.model} ·{" "}
                {t("settings.aiTry", { attempt: a.attempt, units: a.units })} ·{" "}
                {money(a.charged)}
                {typeof a.reserved === "number" && a.reserved !== a.charged
                  ? ` (${t("settings.aiReservedLabel")} ${money(a.reserved)})`
                  : ""}{" "}
                ·{" "}
                {t(
                  a.status === "ok"
                    ? "settings.aiSuccess"
                    : a.status === "received"
                      ? "settings.aiReceived"
                      : ["pending", "unknown"].includes(a.status)
                        ? "settings.aiUnknown"
                        : ["cancelled", "budget"].includes(a.status)
                          ? "settings.aiPaused"
                          : "settings.aiFailed",
                )}{" "}
                ({a.status})
                {a.reviewed ? ` · ${t("settings.aiReviewedBadge")}` : ""}
              </p>
            );
          })}
        </div>
      </SettingSection>
      {preview && (
        <ConfirmDialog
          isOpen
          isLoading={pending}
          title={t("settings.aiPreview")}
          onClose={() => setPreview(undefined)}
          confirmText={t("common.save")}
          cancelText={t("common.cancel")}
          onConfirm={() => void update("save")}
          message={
            <span className="block space-y-2 break-words">
              <strong>
                {preview.target.name} → {modes[preview.mode]}
              </strong>
              <span className="block">
                {t("settings.aiImpact", {
                  count: preview.items,
                  blocked: preview.blocked,
                })}
              </span>
              <span className="block">
                {t("settings.aiTokens")} ·{" "}
                {preview.tokens.join(", ") || t("settings.aiNone")}
              </span>
              <span className="block">{t("settings.aiPolicyWarning")}</span>
            </span>
          }
        />
      )}
    </div>
  );
}
