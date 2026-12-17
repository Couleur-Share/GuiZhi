import type {
  NetworkProxySettings,
  UpdateChannel,
} from "@guizhi/shared/types";
import type { AIProtocol } from "@guizhi/shared/types";

export const SUPPORTED_LANGUAGES = ["zh", "en"] as const;

export type SupportedLanguage = (typeof SUPPORTED_LANGUAGES)[number];

export type ThemeMode = "light" | "dark" | "system";
/** system 遵从系统「减少动态效果」；standard 在本机始终播放完整动画 */
export type MotionPreference = "system" | "off" | "reduced" | "standard";
export type AIUsageScenario =
  | "summary"
  | "tagging"
  | "qa"
  | "wiki"
  | "research"
  | "transcription"
  | "ocr";
export type ScenarioModelDefaults = Partial<Record<AIUsageScenario, string>>;
export type AIModelRoute =
  | "mainText"
  | "fastText"
  | "visionText"
  | "embedding"
  | "audioText"
  | "imageGen";
export type ModelRouteDefaults = Partial<Record<AIModelRoute, string>>;

export interface AIModelCapabilities {
  chat?: boolean;
  vision?: boolean;
  reasoning?: boolean;
  toolUse?: boolean;
  webSearch?: boolean;
  embedding?: boolean;
  rerank?: boolean;
  audioTranscription?: boolean;
  imageGeneration?: boolean;
}

export interface AIModelConfig {
  id: string;
  name?: string;
  providerId?: string;
  provider: string;
  apiProtocol: AIProtocol;
  apiKey: string;
  apiUrl: string;
  model: string;
  isDefault?: boolean;
  lastVerifiedAt?: string;
  capabilities?: AIModelCapabilities;
  enabled?: boolean;
}

export interface AIProviderConfig {
  id: string;
  name?: string;
  provider: string;
  apiProtocol: AIProtocol;
  apiKey: string;
  apiUrl: string;
  lastVerifiedAt?: string;
  enabled?: boolean;
}

export interface AIQuickSetupInput {
  provider: Omit<AIProviderConfig, "id">;
  models: Array<{
    name?: string;
    model: string;
    capabilities: AIModelCapabilities;
    verified: boolean;
  }>;
  /** route 指向 models 数组下标，确保整套配置一次提交。 */
  routes: Partial<Record<AIModelRoute, number>>;
}

export interface SettingsState {
  themeMode: ThemeMode;
  isDarkMode: boolean;
  themeColor: string;
  themeHue: number;
  themeSaturation: number;
  customThemeHex: string;
  settingsUpdatedAt: string;
  fontSize: string;
  backgroundImageEnabled: boolean;
  backgroundImageFileName?: string;
  backgroundImageOpacity: number;
  backgroundImageBlur: number;
  renderMarkdown: boolean;
  editorMarkdownPreview: boolean;
  motionPreference: MotionPreference;
  autoSave: boolean;
  showLineNumbers: boolean;
  /** Wiki 自动编译开关（ADR 0023：后台把条目增量编译进 LLM 维护的 Wiki），默认关闭 */
  wikiCompileEnabled: boolean;
  launchAtStartup: boolean;
  minimizeOnLaunch: boolean;
  /** 用户已明确授权开机隐藏启动并在托盘执行持久化后台任务 */
  backgroundTasksEnabled: boolean;
  debugMode: boolean;
  closeAction: "ask" | "minimize" | "exit";
  shortcutModes: Record<string, "global" | "local">;
  /** 桌面通知总开关；同步到主进程，由主进程在发通知前读取 */
  enableNotifications: boolean;
  language: SupportedLanguage;
  dataPath: string;
  autoCheckUpdate: boolean;
  useUpdateMirror: boolean;
  updateChannel: UpdateChannel;
  updateChannelExplicitlySet: boolean;
  backupAutoEnabled: boolean;
  backupIntervalHours: number;
  backupKeepCount: number;
  /** yt-dlp 可执行文件路径（空 = 查系统 PATH） */
  ytDlpPath: string;
  /** ffmpeg 可执行文件路径（空 = 托管版 / 系统 PATH） */
  ffmpegPath: string;
  /** 导入在线视频时区分说话人（仅内置本地引擎支持，会让转写慢一倍） */
  transcribeDiarize: boolean;
  aiProvider: string;
  aiApiProtocol: AIProtocol;
  aiApiKey: string;
  aiApiUrl: string;
  aiModel: string;
  aiProviders: AIProviderConfig[];
  aiModels: AIModelConfig[];
  scenarioModelDefaults: ScenarioModelDefaults;
  modelRouteDefaults: ModelRouteDefaults;
  networkProxy: NetworkProxySettings;
  hasProxyPassword?: boolean;
  webSettingsReady?: boolean;
  loadError?: string;
  flareSolverr: import("@guizhi/shared/utils/flaresolverr").FlareSolverrSettings;
  setThemeMode: (mode: ThemeMode) => void;
  setThemeColor: (colorId: string) => void;
  setCustomThemeHex: (hex: string) => void;
  setFontSize: (size: string) => void;
  applyBackgroundImageSelection: (fileName: string) => void;
  setBackgroundImageEnabled: (enabled: boolean) => void;
  setBackgroundImageFileName: (fileName?: string) => void;
  setBackgroundImageOpacity: (opacity: number) => void;
  setBackgroundImageBlur: (blur: number) => void;
  setRenderMarkdown: (enabled: boolean) => void;
  setMotionPreference: (preference: MotionPreference) => void;
  setEditorMarkdownPreview: (enabled: boolean) => void;
  setAutoSave: (enabled: boolean) => void;
  setShowLineNumbers: (enabled: boolean) => void;
  setWikiCompileEnabled: (enabled: boolean) => void;
  setLaunchAtStartup: (enabled: boolean) => void;
  setMinimizeOnLaunch: (enabled: boolean) => void;
  setBackgroundTasksEnabled: (enabled: boolean) => void;
  setDebugMode: (enabled: boolean) => void;
  setEnableNotifications: (enabled: boolean) => void;
  setCloseAction: (action: "ask" | "minimize" | "exit") => void;
  setShortcutMode: (key: string, mode: "global" | "local") => void;
  setLanguage: (lang: string) => void;
  setDataPath: (path: string) => void;
  setAutoCheckUpdate: (enabled: boolean) => void;
  setUseUpdateMirror: (enabled: boolean) => void;
  setUpdateChannel: (channel: UpdateChannel) => void;
  inferUpdateChannel: (version: string) => void;
  setBackupAutoEnabled: (enabled: boolean) => void;
  setBackupIntervalHours: (hours: number) => void;
  setBackupKeepCount: (count: number) => void;
  setYtDlpPath: (path: string) => void;
  setFfmpegPath: (path: string) => void;
  setTranscribeDiarize: (enabled: boolean) => void;
  setAiProvider: (provider: string) => void;
  setAiApiProtocol: (protocol: AIProtocol) => void;
  setAiApiKey: (key: string) => void;
  setAiApiUrl: (url: string) => void;
  setAiModel: (model: string) => void;
  addAiProvider: (config: Omit<AIProviderConfig, "id">) => void;
  updateAiProvider: (id: string, config: Partial<AIProviderConfig>) => void;
  deleteAiProvider: (target: {
    providerId?: string;
    modelIds: string[];
  }) => void;
  addAiModel: (config: Omit<AIModelConfig, "id">) => void;
  updateAiModel: (id: string, config: Partial<AIModelConfig>) => void;
  deleteAiModel: (id: string) => void;
  setDefaultAiModel: (id: string) => void;
  setScenarioModelDefault: (
    scenario: AIUsageScenario,
    modelId: string | null,
  ) => void;
  setModelRouteDefault: (route: AIModelRoute, modelId: string | null) => void;
  applyAiQuickSetup: (input: AIQuickSetupInput) => Promise<void>;
  applyTheme: () => void;
  setNetworkProxy: (updates: Partial<NetworkProxySettings>) => void;
}

export type SettingsActions = {
  [Key in keyof SettingsState as SettingsState[Key] extends (
    ...args: never[]
  ) => unknown
    ? Key
    : never]: SettingsState[Key];
};

export type SettingsValues = Omit<SettingsState, keyof SettingsActions>;
