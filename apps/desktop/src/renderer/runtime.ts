export interface RuntimeCapabilities {
  appUpdate: boolean;
  desktopWindowControls: boolean;
}

type WebRuntimeWindow = Window &
  typeof globalThis & {
    __GUIZHI_WEB__?: boolean;
    __GUIZHI_WEB_MODE__?: boolean;
  };

function getRuntimeWindow(): WebRuntimeWindow | undefined {
  return typeof window === "undefined"
    ? undefined
    : (window as WebRuntimeWindow);
}

/**
 * 是否运行在内置 Web 端（guizhi-server 静态托管的浏览器页面）。
 * Web 端的 preload shim（apps/desktop-go/shim/web.ts）会置 `__GUIZHI_WEB_MODE__`；
 * `__GUIZHI_WEB__` 是更早的同义标记，保留兼容。桌面环境两者都不存在，恒为 false。
 */
export function isWebRuntime(): boolean {
  const runtimeWindow = getRuntimeWindow();
  return (
    runtimeWindow?.__GUIZHI_WEB_MODE__ === true ||
    runtimeWindow?.__GUIZHI_WEB__ === true
  );
}

export function getRuntimeCapabilities(): RuntimeCapabilities {
  if (isWebRuntime()) {
    return {
      appUpdate: false,
      desktopWindowControls: false,
    };
  }

  return {
    appUpdate: true,
    desktopWindowControls: true,
  };
}
