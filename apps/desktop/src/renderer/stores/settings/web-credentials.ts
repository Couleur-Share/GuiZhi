import type { SettingsState } from "./settings-types";

export function isStoredKey(value: string): boolean {
  return value.startsWith("guizhi-ref:");
}

// 旧调用方依赖非空 apiKey 判断配置是否可用。Web 内存里只放公开 ID 引用。
export function webCredentialState(partial: Partial<SettingsState>): Partial<SettingsState> {
  const next = { ...partial };
  const ref = (kind: string, id: string, key: string) =>
    key && key !== "guizhi-ref:clear" ? `guizhi-ref:${kind}:${encodeURIComponent(id)}` : "";
  if (partial.aiProviders) next.aiProviders = partial.aiProviders.map((row) => ({
    ...row, apiKey: ref("p", row.id, row.apiKey),
  }));
  if (partial.aiModels) next.aiModels = partial.aiModels.map((row) => ({
    ...row, apiKey: ref("m", row.id, row.apiKey),
  }));
  if (next.aiModels || partial.aiApiKey !== undefined) {
    const chat = next.aiModels?.filter((model) => model.capabilities?.chat !== false);
    const selected = chat?.find((model) => model.isDefault) ?? chat?.[0];
    next.aiApiKey = selected?.apiKey ?? "";
    next.aiProvider = selected?.provider ?? "";
    next.aiApiUrl = selected?.apiUrl ?? "";
    next.aiModel = selected?.model ?? "";
    next.aiApiProtocol = selected?.apiProtocol ?? "openai";
  }
  return next;
}
