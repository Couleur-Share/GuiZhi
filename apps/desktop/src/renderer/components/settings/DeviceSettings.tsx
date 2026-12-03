import { useCallback, useEffect, useMemo, useState } from "react";
import {
  CheckIcon,
  CopyIcon,
  PlusIcon,
  QrCodeIcon,
  RefreshCwIcon,
  SmartphoneIcon,
  Trash2Icon,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { useToast } from "../ui/Toast";
import { SettingSection } from "./shared";
import { encodeQrMatrix, qrSvgPath } from "../../utils/qrcode";

interface DeviceRecord {
  id: string;
  name: string;
  createdAt: number;
  lastUsedAt: number;
}

interface IssuedDevice {
  device: DeviceRecord;
  token: string;
  pairingUri: string;
}

function formatDateTime(ms: number, neverUsedText: string): string {
  if (!ms) return neverUsedText;
  try {
    return new Date(ms).toLocaleString();
  } catch {
    return String(ms);
  }
}

function buildPairingUri(origin: string, token: string, name: string): string {
  const params = new URLSearchParams({ origin, token, name });
  return `guizhi://connect?${params.toString()}`;
}

export function DeviceSettings() {
  const { t } = useTranslation();
  const { showToast } = useToast();
  const [devices, setDevices] = useState<DeviceRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [deviceName, setDeviceName] = useState(() =>
    t("settings.devicesDefaultName", "我的鸿蒙手机"),
  );
  const [issuing, setIssuing] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [issued, setIssued] = useState<IssuedDevice | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const loadDevices = useCallback(async () => {
    setLoading(true);
    setLoadError(null);
    try {
      const res = await fetch("/api/auth/tokens", {
        method: "GET",
        credentials: "include",
        headers: { Accept: "application/json" },
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || `HTTP ${res.status}`);
      }
      setDevices(Array.isArray(data?.devices) ? data.devices : []);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadDevices();
  }, [loadDevices]);

  const handleIssue = async () => {
    const trimmed = deviceName.trim();
    if (!trimmed) {
      showToast(t("settings.devicesNameRequired", "请填写设备名称"), "error");
      return;
    }
    setIssuing(true);
    try {
      const res = await fetch("/api/auth/tokens", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify({ name: trimmed }),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok || !data?.token || !data?.device) {
        throw new Error(data?.error || `HTTP ${res.status}`);
      }
      const pairingUri = buildPairingUri(window.location.origin, data.token, data.device.name);
      setIssued({ device: data.device, token: data.token, pairingUri });
      setDeviceName("");
      await loadDevices();
      showToast(
        t("settings.devicesIssuedToast", "已签发设备令牌，请扫码或复制连接码"),
        "success",
      );
    } catch (err) {
      showToast(t("settings.devicesIssueFailed", "签发设备令牌失败"), "error", {
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setIssuing(false);
    }
  };

  const handleRevoke = async (dev: DeviceRecord) => {
    setRevokingId(dev.id);
    try {
      const res = await fetch(`/api/auth/tokens/${encodeURIComponent(dev.id)}`, {
        method: "DELETE",
        credentials: "include",
        headers: { Accept: "application/json" },
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(data?.error || `HTTP ${res.status}`);
      }
      if (issued?.device.id === dev.id) {
        setIssued(null);
      }
      await loadDevices();
      showToast(
        t("settings.devicesRevokedToast", "已吊销设备「{{name}}」", {
          name: dev.name,
        }),
        "success",
      );
    } catch (err) {
      showToast(t("settings.devicesRevokeFailed", "吊销设备失败"), "error", {
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setRevokingId(null);
    }
  };

  const copyText = async (key: string, text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      showToast(
        t("settings.devicesCopiedToast", "已复制{{label}}", { label }),
        "success",
      );
      setTimeout(() => setCopiedKey((prev) => (prev === key ? null : prev)), 2000);
    } catch (err) {
      showToast(
        t("settings.devicesCopyFailedToast", "复制{{label}}失败", { label }),
        "error",
        {
          detail: err instanceof Error ? err.message : String(err),
        },
      );
    }
  };

  const qrSvg = useMemo(() => {
    if (!issued) return null;
    try {
      return qrSvgPath(encodeQrMatrix(issued.pairingUri), 4);
    } catch {
      return null;
    }
  }, [issued]);

  const neverUsedText = t("settings.devicesNeverUsed", "尚未使用");
  const authorizedTitle = t("settings.devicesAuthorizedTitle", "已授权设备（{{count}}）", {
    count: devices.length,
  });

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-lg font-semibold text-foreground">
          {t("settings.devices", "移动设备与扫码配对")}
        </h2>
        <p className="mt-1 text-xs text-muted-foreground">
          {t(
            "settings.devicesDesc",
            "为鸿蒙 NEXT 客户端签发独立设备访问令牌（gzt_…），扫码即可直连服务端并同步知识库与 Wiki；支持单设备随时吊销。",
          )}
        </p>
      </div>

      {/* 签发新设备令牌 */}
      <SettingSection title={t("settings.devicesIssueTitle", "签发新设备令牌")}>
        <div className="p-4 space-y-4">
          <div className="flex items-center gap-2 text-sm font-medium text-foreground">
            <QrCodeIcon className="h-4 w-4 text-primary" aria-hidden="true" />
            <span>
              {t("settings.devicesGenerateQrTitle", "生成鸿蒙客户端配对二维码")}
            </span>
          </div>
          <div className="flex flex-col gap-2 sm:flex-row">
            <input
              type="text"
              value={deviceName}
              onChange={(e) => setDeviceName(e.target.value)}
              maxLength={64}
              placeholder={t(
                "settings.devicesNamePlaceholder",
                "例如：Mate 80 Pro Max",
              )}
              aria-label={t("settings.devicesNameLabel", "设备名称")}
              className="h-9 flex-1 rounded-lg border border-border bg-background px-3 text-sm text-foreground outline-none focus:border-primary"
              onKeyDown={(e) => {
                if (e.key === "Enter") void handleIssue();
              }}
            />
            <button
              type="button"
              disabled={issuing || !deviceName.trim()}
              onClick={() => void handleIssue()}
              className="inline-flex h-9 items-center justify-center gap-1.5 rounded-lg bg-primary px-4 text-sm font-medium text-primary-foreground transition-colors hover:bg-primary/90 disabled:opacity-50"
            >
              <PlusIcon className="h-4 w-4" aria-hidden="true" />
              <span>
                {issuing
                  ? t("settings.devicesIssuing", "签发中…")
                  : t("settings.devicesGenerateQr", "生成配对二维码")}
              </span>
            </button>
          </div>

          {issued && (
            <div className="rounded-xl border border-primary/30 bg-primary/5 p-4 space-y-4">
              <div className="flex items-start justify-between gap-2">
                <div className="space-y-1">
                  <div className="text-sm font-medium text-foreground">
                    {t(
                      "settings.devicesIssuedFor",
                      "已为「{{name}}」签发独立令牌",
                      { name: issued.device.name },
                    )}
                  </div>
                  <p className="text-xs text-muted-foreground">
                    {t(
                      "settings.devicesTokenOnceHint",
                      "令牌明文仅此次展示，关闭或刷新页面后无法再次查看；如丢失可直接吊销后重发。",
                    )}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setIssued(null)}
                  className="rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-accent hover:text-foreground"
                >
                  {t("settings.devicesCollapse", "收起")}
                </button>
              </div>

              <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
                {qrSvg && (
                  <div className="shrink-0 rounded-xl border border-border bg-white p-3 shadow-xs">
                    <svg
                      viewBox={qrSvg.viewBox}
                      className="h-44 w-44"
                      role="img"
                      aria-label={t(
                        "settings.devicesQrAlt",
                        "鸿蒙客户端配对二维码",
                      )}
                      shapeRendering="crispEdges"
                    >
                      <rect width="100%" height="100%" fill="#ffffff" />
                      <path d={qrSvg.path} fill="#111827" />
                    </svg>
                  </div>
                )}

                <div className="min-w-0 flex-1 space-y-3 w-full">
                  <div className="space-y-1">
                    <div className="text-xs font-medium text-muted-foreground">
                      {t(
                        "settings.devicesStep1",
                        "1. 鸿蒙 App 点「立即连接服务端 → 扫描连接二维码」直接扫码",
                      )}
                    </div>
                    <div className="text-xs font-medium text-muted-foreground">
                      {t(
                        "settings.devicesStep2",
                        "2. 或在模拟器/无摄像头环境复制下方连接码或令牌手动粘贴：",
                      )}
                    </div>
                  </div>

                  <div className="flex flex-wrap gap-2">
                    <button
                      type="button"
                      onClick={() =>
                        void copyText(
                          "uri",
                          issued.pairingUri,
                          t("settings.devicesPairingCodeLabel", "连接码"),
                        )
                      }
                      className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-border bg-background px-3 text-xs font-medium text-foreground hover:bg-accent"
                    >
                      {copiedKey === "uri" ? (
                        <CheckIcon className="h-3.5 w-3.5 text-emerald-500" />
                      ) : (
                        <CopyIcon className="h-3.5 w-3.5" />
                      )}
                      <span>
                        {t(
                          "settings.devicesCopyPairingCode",
                          "复制配对连接码（guizhi://）",
                        )}
                      </span>
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        void copyText(
                          "token",
                          issued.token,
                          t("settings.devicesTokenLabel", "设备令牌"),
                        )
                      }
                      className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-border bg-background px-3 text-xs font-medium text-foreground hover:bg-accent"
                    >
                      {copiedKey === "token" ? (
                        <CheckIcon className="h-3.5 w-3.5 text-emerald-500" />
                      ) : (
                        <CopyIcon className="h-3.5 w-3.5" />
                      )}
                      <span>
                        {t(
                          "settings.devicesCopyToken",
                          "复制设备令牌（gzt_…）",
                        )}
                      </span>
                    </button>
                  </div>

                  <div className="rounded-lg bg-background/80 border border-border/70 px-3 py-2 font-mono text-xs text-muted-foreground break-all select-all">
                    {issued.token}
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>
      </SettingSection>

      {/* 已授权设备列表 */}
      <SettingSection title={authorizedTitle}>
        <div className="p-4 space-y-3">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2 text-sm font-medium text-foreground">
              <SmartphoneIcon className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
              <span>{authorizedTitle}</span>
            </div>
            <button
              type="button"
              onClick={() => void loadDevices()}
              disabled={loading}
              aria-label={t("settings.devicesRefreshAria", "刷新设备列表")}
              className="inline-flex h-8 items-center gap-1 rounded-lg px-2.5 text-xs text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-50"
            >
              <RefreshCwIcon className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
              <span>{t("settings.devicesRefresh", "刷新")}</span>
            </button>
          </div>

          {loadError ? (
            <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
              {t("settings.devicesLoadFailed", "读取设备列表失败：{{error}}", {
                error: loadError,
              })}
            </div>
          ) : loading ? (
            <div className="py-4 text-center text-xs text-muted-foreground">
              {t("settings.devicesLoading", "正在加载设备列表…")}
            </div>
          ) : devices.length === 0 ? (
            <div className="py-4 text-center text-xs text-muted-foreground">
              {t(
                "settings.devicesEmpty",
                "暂无已配对的移动设备，可在上方生成一个配对二维码。",
              )}
            </div>
          ) : (
            <div className="divide-y divide-border/70">
              {devices.map((dev) => (
                <div key={dev.id} className="flex items-center justify-between gap-3 py-2.5">
                  <div className="min-w-0">
                    <div className="truncate text-sm font-medium text-foreground">{dev.name}</div>
                    <div className="text-xs text-muted-foreground">
                      {t(
                        "settings.devicesMeta",
                        "签发：{{createdAt}} · 最近使用：{{lastUsedAt}}",
                        {
                          createdAt: formatDateTime(dev.createdAt, neverUsedText),
                          lastUsedAt: formatDateTime(dev.lastUsedAt, neverUsedText),
                        },
                      )}
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={revokingId === dev.id}
                    onClick={() => void handleRevoke(dev)}
                    className="inline-flex h-8 shrink-0 items-center gap-1 rounded-lg border border-destructive/30 px-2.5 text-xs text-destructive hover:bg-destructive/10 disabled:opacity-50"
                  >
                    <Trash2Icon className="h-3.5 w-3.5" aria-hidden="true" />
                    <span>
                      {revokingId === dev.id
                        ? t("settings.devicesRevoking", "吊销中…")
                        : t("settings.devicesRevoke", "吊销")}
                    </span>
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>
      </SettingSection>
    </div>
  );
}
