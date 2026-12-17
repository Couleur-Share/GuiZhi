import { isWebRuntime } from "../runtime";
import { translate } from "../i18n";
import { reportOperationError } from "./operation-error.store";
import { webCredentialState } from "./settings/web-credentials";
import { create } from "zustand";
import { persist } from "zustand/middleware";
import type { Settings } from "@guizhi/shared/types";
import type { AIProtocol } from "@guizhi/shared/types";
import { normalizeNetworkProxySettings } from "@guizhi/shared/utils/network-proxy";
import { normalizeFlareSolverrSettings } from "@guizhi/shared/utils/flaresolverr";
import { createAISettingsActions } from "./settings/settings-ai-actions";
import {
  attachProviderIdsToAIModels,
  buildAISettingsSyncPayload,
  dropProviderNameAliases,
  normalizeAIProtocol,
  normalizeModelRouteDefaults,
  normalizePersistedAIModels,
  normalizePersistedAIProviders,
} from "./settings/settings-ai";
import { createDefaultSettingsValues } from "./settings/settings-defaults";
import { createGeneralSettingsActions } from "./settings/settings-general-actions";
import {
  mergeSettingsState,
  migrateSettingsState,
  rehydrateSettingsState,
  stripEphemeralSettings,
} from "./settings/settings-persistence";
import { applyBackgroundImageVars } from "./settings/settings-appearance";
import type {
  AIModelConfig,
  AIProviderConfig,
  ModelRouteDefaults,
  SettingsState,
} from "./settings/settings-types";

export {
  FONT_SIZES,
  getRenderedBackgroundImageBlur,
  getRenderedBackgroundImageOpacity,
  MORANDI_THEMES,
} from "./settings/settings-appearance";
export { AI_SCENARIO_MODEL_ROUTE } from "./settings/settings-ai";
export type {
  AIModelCapabilities,
  AIModelConfig,
  AIModelRoute,
  AIProviderConfig,
  AIQuickSetupInput,
  AIUsageScenario,
  ModelRouteDefaults,
  MotionPreference,
  ScenarioModelDefaults,
  SupportedLanguage,
  ThemeMode,
} from "./settings/settings-types";

function syncSettingsToMain(settings: Partial<Settings>): Promise<void> {
  if (typeof window === "undefined") return Promise.resolve();
  const setSettings = window.api?.settings?.set;
  if (typeof setSettings !== "function") return Promise.resolve();
  return setSettings(settings).catch((error: unknown) => {
    reportOperationError("settings.save", translate("settings.saveAction", "保存设置"), error);
  });
}

let aiSettingsWrite = Promise.resolve(true);
export function waitForAISettingsSave(): Promise<boolean> {
  return aiSettingsWrite;
}

export const useSettingsStore = create<SettingsState>()(
  persist(
    (set, get) => {
      const setTouched = (partial: Partial<SettingsState>) =>
        set({
          ...partial,
          settingsUpdatedAt: new Date().toISOString(),
        } as SettingsState);
      const commitAISettings = (partial: Partial<SettingsState>) => {
        if (isWebRuntime()) {
          const payload = buildAISettingsSyncPayload({ ...get(), ...partial });
          setTouched(webCredentialState(partial));
          // 一次端点编辑可能紧接着更新多个模型，按提交顺序保存。
          const write = aiSettingsWrite.then(async (ok) => {
            if (!ok) return false;
            try {
              await window.api.settings.set(payload);
              return true;
            } catch (error) {
              reportOperationError("settings.save", translate("settings.saveModelAction", "保存模型设置"), error);
              await loadWebSettings();
              return false;
            }
          });
          aiSettingsWrite = write;
          void write.then(() => {
            if (aiSettingsWrite === write) aiSettingsWrite = Promise.resolve(true);
          });
          return;
        }
        setTouched(partial);
        void syncSettingsToMain(buildAISettingsSyncPayload(get()));
      };
      const context = {
        set,
        get,
        setTouched,
        commitAISettings,
        syncSettingsToMain,
      };
      return {
        ...createDefaultSettingsValues(),
        ...createGeneralSettingsActions(context),
        ...createAISettingsActions(context),
      };
    },
    {
      name: "guizhi-settings",
      version: isWebRuntime() ? 4 : 3,
      partialize: stripEphemeralSettings,
      merge: mergeSettingsState,
      migrate: migrateSettingsState,
      onRehydrateStorage: () => (state, error) => {
        if (error) {
          console.error("Failed to rehydrate settings store:", error);
          return;
        }
        queueMicrotask(() => {
          rehydrateSettingsState(state, syncSettingsToMain);
        });
      },
    },
  ),
);

applyBackgroundImageVars(useSettingsStore.getState());

export async function loadWebSettings(): Promise<void> {
  try {
    await loadSettingsFromMainProcess();
    useSettingsStore.setState({ webSettingsReady: true, loadError: undefined });
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    useSettingsStore.setState({ webSettingsReady: false, loadError: message });
    reportOperationError("settings.reload", translate("settings.reloadServerAction", "读取服务端设置"), error);
  }
}

/** Load settings owned by the Electron main process into the renderer store. */
export async function loadSettingsFromMainProcess(): Promise<void> {
  if (typeof window === "undefined") return;
  const settings = await window.api?.settings?.get?.();
  if (!settings) return;
  const aiSettings = settings as Settings & {
    aiProvider?: string;
    aiApiProtocol?: AIProtocol;
    aiApiKey?: string;
    aiApiUrl?: string;
    aiModel?: string;
    aiProviders?: AIProviderConfig[];
    aiModels?: AIModelConfig[];
    modelRouteDefaults?: ModelRouteDefaults;
  };
  if (isWebRuntime()) {
    if (!("serverCredentials" in aiSettings) || !aiSettings.serverCredentials) {
      throw new Error("服务端尚未支持安全凭据，请更新后再加载设置");
    }
    for (const row of [...(aiSettings.aiProviders ?? []), ...(aiSettings.aiModels ?? [])]) {
      row.apiKey = (row as { credentialRef?: string }).credentialRef ?? "";
    }
    Object.assign(aiSettings, webCredentialState({ aiModels: aiSettings.aiModels, aiProviders: aiSettings.aiProviders }));
  }
  const state = useSettingsStore.getState();
  const launchAtStartup =
    typeof settings.launchAtStartup === "boolean"
      ? settings.launchAtStartup
      : state.launchAtStartup;
  const minimizeOnLaunch =
    typeof settings.minimizeOnLaunch === "boolean"
      ? settings.minimizeOnLaunch
      : state.minimizeOnLaunch;
  const aiProviders = Array.isArray(aiSettings.aiProviders)
    ? normalizePersistedAIProviders(aiSettings.aiProviders)
    : state.aiProviders;
  const aiModels = Array.isArray(aiSettings.aiModels)
    ? dropProviderNameAliases(
        aiProviders,
        attachProviderIdsToAIModels(
          aiProviders,
          normalizePersistedAIModels(aiSettings.aiModels),
        ),
      )
    : state.aiModels;
  const aiProvider =
    typeof aiSettings.aiProvider === "string"
      ? aiSettings.aiProvider
      : state.aiProvider;
  const aiApiUrl =
    typeof aiSettings.aiApiUrl === "string"
      ? aiSettings.aiApiUrl
      : state.aiApiUrl;
  const networkProxy = normalizeNetworkProxySettings(
    settings.networkProxy ?? state.networkProxy,
  );

  useSettingsStore.setState({
    launchAtStartup,
    minimizeOnLaunch,
    backupAutoEnabled:
      typeof settings.backupAutoEnabled === "boolean"
        ? settings.backupAutoEnabled
        : state.backupAutoEnabled,
    backupIntervalHours:
      typeof settings.backupIntervalHours === "number"
        ? settings.backupIntervalHours
        : state.backupIntervalHours,
    backupKeepCount:
      typeof settings.backupKeepCount === "number"
        ? settings.backupKeepCount
        : state.backupKeepCount,
    ytDlpPath:
      typeof settings.ytDlpPath === "string"
        ? settings.ytDlpPath
        : state.ytDlpPath,
    ffmpegPath:
      typeof settings.ffmpegPath === "string"
        ? settings.ffmpegPath
        : state.ffmpegPath,
    aiProvider,
    aiApiProtocol: normalizeAIProtocol(
      aiSettings.aiApiProtocol ?? state.aiApiProtocol,
      aiProvider,
      aiApiUrl,
    ),
    aiApiKey:
      typeof aiSettings.aiApiKey === "string"
        ? aiSettings.aiApiKey
        : state.aiApiKey,
    aiApiUrl,
    aiModel:
      typeof aiSettings.aiModel === "string"
        ? aiSettings.aiModel
        : state.aiModel,
    aiProviders,
    aiModels,
    modelRouteDefaults: normalizeModelRouteDefaults(
      aiSettings.modelRouteDefaults ?? state.modelRouteDefaults,
    ),
    networkProxy,
    hasProxyPassword: "hasProxyPassword" in settings && settings.hasProxyPassword === true,
    flareSolverr: normalizeFlareSolverrSettings(settings.flareSolverr),
  });

  if (isWebRuntime()) return;
  if (typeof settings.launchAtStartup !== "boolean")
    void syncSettingsToMain({ launchAtStartup });
  if (typeof settings.minimizeOnLaunch !== "boolean")
    void syncSettingsToMain({ minimizeOnLaunch });
  if (!settings.networkProxy) void syncSettingsToMain({ networkProxy });
}
