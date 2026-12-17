import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { reportOperationError } from "../../stores/operation-error.store";
import { LoadErrorState } from "../ui/LoadErrorState";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { Select } from "../ui/Select";
import { useToast } from "../ui/Toast";
import { SettingSection, ToggleSwitch } from "./shared";

type Token = { id: string; name: string; allowed: boolean };
type Status = {
  eligible: number;
  ready: number;
  collections: { id: string; name: string }[];
  tokens: Token[];
  enabled: boolean;
  project: string;
  notes: boolean;
  images: boolean;
};
type Batch = { items: number; texts: number; images: number; stamp: string };
const endpoint = "/api/ai/index";
async function post<T>(body: object, path = endpoint): Promise<T> {
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  const data = await response.json();
  if (!response.ok || data.success === false) throw new Error(data.error);
  return data;
}
export function VectorIndexSettings() {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const [status, setStatus] = useState<Status>();
  const [reload, setReload] = useState(0);
  const [loadError, setLoadError] = useState("");
  const [collection, setCollection] = useState("");
  const [batch, setBatch] = useState<Batch>();
  const [token, setToken] = useState<Token>();
  const [pending, setPending] = useState(false);
  const title = t("settings.vectorIndex");
  useEffect(() => {
    let active = true;
    setLoadError("");
    void post<Status>({ action: "list" })
      .then((data) => {
        if (active) setStatus(data);
      })
      .catch((error: Error) => {
        if (!active) return;
        setLoadError(error.message);
        reportOperationError("settings.vectorIndex", title, error);
      });
    return () => {
      active = false;
    };
  }, [reload, title]);
  function close() {
    setBatch(undefined);
    setToken(undefined);
  }
  async function submit(action: "preview" | "queue" | "token", target?: Token) {
    setPending(true);
    try {
      if (action === "preview") {
        setBatch(await post<Batch>({ action, collection }));
        return;
      }
      if (action === "token" && target)
        await post(
          [{ id: target.id, allowCloudQuery: !target.allowed }],
          "/api/rpc/mcp:updateTokenScope",
        );
      else await post({ action, collection, stamp: batch?.stamp });
      showToast(
        action === "queue" ? t("settings.vectorQueued") : t("settings.aiSaved"),
        "success",
      );
      close();
      setReload((v) => v + 1);
    } catch (err) {
      close();
      reportOperationError("settings.vectorIndex", title, err);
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
  if (!status) return null;
  const name = status.collections.find((c) => c.id === collection)?.name;
  return (
    <SettingSection title={title}>
      <div className="space-y-3 p-4">
        <div className="flex flex-wrap justify-between gap-2 font-medium">
          <span>
            {t("settings.vectorProgress", {
              ready: status.ready,
              total: status.eligible,
            })}
          </span>
          <button
            type="button"
            className="text-primary"
            onClick={() => setReload((v) => v + 1)}
          >
            {t("settings.aiRefreshJobs")}
          </button>
        </div>
        <p className="text-xs leading-relaxed text-muted-foreground">
          {t("settings.vectorGuide")}
        </p>
        {status.collections.length > 0 && (
          <div className="flex items-center gap-3">
            <Select
              ariaLabel={t("settings.vectorCollection")}
              className="min-w-0 flex-1"
              disabled={pending}
              value={collection}
              onChange={setCollection}
              options={[
                { value: "", label: t("settings.vectorCollection") },
                ...status.collections.map((c) => ({
                  value: c.id,
                  label: c.name,
                })),
              ]}
            />
            <button
              className="shrink-0 rounded-md border border-border px-3 py-2 disabled:opacity-50"
              type="button"
              disabled={!name || pending}
              onClick={() => void submit("preview")}
            >
              {t("settings.vectorEstimate")}
            </button>
          </div>
        )}
        {!status.enabled && (
          <p className="text-xs text-muted-foreground">
            {t("settings.vectorDisabled")}
          </p>
        )}
        {status.tokens.length > 0 && (
          <>
            <p className="border-t border-border pt-3 font-medium">
              {t("settings.vectorTokens")}
            </p>
            <p className="text-xs text-muted-foreground">
              {t("settings.vectorPermission")}
            </p>
            {status.tokens.map((tok) => (
              <div
                key={tok.id}
                className="flex items-center justify-between gap-2"
              >
                <span className="break-all">{tok.name}</span>
                <ToggleSwitch
                  ariaLabel={tok.name}
                  checked={tok.allowed}
                  disabled={pending}
                  onChange={(allowed) =>
                    allowed ? setToken(tok) : void submit("token", tok)
                  }
                />
              </div>
            ))}
          </>
        )}
        {batch && (!batch.items || !status.enabled) && (
          <p role="status">{t("settings.vectorEstimateCount", batch)}</p>
        )}
        {(token || (batch && batch.items > 0 && status.enabled)) && (
          <ConfirmDialog
            isOpen
            isLoading={pending}
            title={
              token ? t("settings.vectorTokens") : t("settings.vectorConfirm")
            }
            confirmText={token ? t("common.save") : t("settings.vectorQueue")}
            cancelText={t("common.cancel")}
            onClose={close}
            onConfirm={() => void submit(token ? "token" : "queue", token)}
            message={
              token ? (
                <span>
                  {token.name} · {t("settings.vectorPermission")}
                </span>
              ) : (
                batch && (
                  <span className="block space-y-2">
                    <strong>
                      {name} · {status.project}
                    </strong>
                    <span className="block">
                      {t("settings.vectorEstimateCount", batch)}
                    </span>
                    <span className="block">
                      {t("settings.vectorBill")}
                      {status.notes && " · " + t("settings.aiJobNotes")}
                      {status.images && " · " + t("settings.aiJobImages")}
                    </span>
                  </span>
                )
              )
            }
          />
        )}
      </div>
    </SettingSection>
  );
}
