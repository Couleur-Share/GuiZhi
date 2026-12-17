import { afterEach, describe, expect, it, vi } from "vitest";
import { createDefaultSettingsValues } from "../../../src/renderer/stores/settings/settings-defaults";
import { stripEphemeralSettings, migrateSettingsState, mergeSettingsState, rehydrateSettingsState, takeCredentialMigrationNotice } from "../../../src/renderer/stores/settings/settings-persistence";
import type { SettingsState } from "../../../src/renderer/stores/settings/settings-types";
import { webCredentialState } from "../../../src/renderer/stores/settings/web-credentials";

const secret = "test-credential-only";
const provider = {
  id: "id /端点", apiProtocol: "gemini" as const, provider: "Google",
  apiUrl: "https://example.invalid", apiKey: secret,
};
const model = { ...provider, id: "m1", model: "local-example" };
const state = {
  ...createDefaultSettingsValues(), aiApiKey: secret, aiModel: model.model,
  aiProviders: [provider], aiModels: [model],
  networkProxy: { ...createDefaultSettingsValues().networkProxy, password: secret },
} as SettingsState;

afterEach(() => vi.unstubAllGlobals());

describe("Web 凭据隔离", () => {
  it("升级、合并和保存都去掉服务端凭据，启动不回写缓存代理", () => {
    vi.stubGlobal("__GUIZHI_WEB_MODE__", true);
    const defaults = createDefaultSettingsValues() as SettingsState;
    const merged = mergeSettingsState(state, defaults);
    for (const data of [stripEphemeralSettings(state), migrateSettingsState(state, 3), merged]) {
      expect(JSON.stringify(data)).not.toContain(secret);
      expect(data.theme).toBe(state.theme);
    }
    expect(takeCredentialMigrationNotice()).toBe(true);
    expect(takeCredentialMigrationNotice()).toBe(false);
    migrateSettingsState(defaults, 3);
    expect(takeCredentialMigrationNotice()).toBe(false);
    const sync = vi.fn();
    rehydrateSettingsState(merged, sync);
    expect(sync).not.toHaveBeenCalled();
  });

  it("保存后只持有引用，不改写这次提交的表单", () => {
    const saved = webCredentialState({ aiApiKey: secret, aiModel: model.model, aiProviders: [provider], aiModels: [model] });
    expect(saved.aiApiKey).toBe("guizhi-ref:m:m1");
    expect(saved.aiProviders?.[0].apiKey).toBe("guizhi-ref:p:" + encodeURIComponent(provider.id));
    expect(JSON.stringify(saved)).not.toContain(secret);
    expect(provider.apiKey).toBe(secret);
    expect(webCredentialState({ aiModels: [{ ...model, apiKey: "guizhi-ref:clear" }] }).aiModels?.[0].apiKey).toBe("");
  });

  it("桌面原有持久化行为不变", () => {
    expect(stripEphemeralSettings(state).aiModels[0].apiKey).toBe(secret);
  });
});
