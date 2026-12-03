// 归知 2.0 设置页摘要的纯函数：零 @kit.* 依赖，Node 单测与 ArkTS 编译共用同一份源码。

const KB = 1024;
const MB = 1024 * 1024;

// 把字节数格式化为设置页的缓存占用标签：不足 1 KB 但大于 0 时按 1 KB 显示，避免出现 “0 KB” 的误导。
export function formatCacheBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 KB';
  if (bytes < MB) return `${Math.max(1, Math.round(bytes / KB))} KB`;
  const mb = bytes / MB;
  if (mb >= 100) return `${Math.round(mb)} MB`;
  return `${mb.toFixed(1).replace(/\.0$/, '')} MB`;
}

// 去掉协议前缀与末尾斜杠，只保留主机展示。
export function serverHostLabel(origin: string): string {
  return origin.replace(/^https?:\/\//i, '').replace(/\/+$/, '');
}

// 「归知服务端」入口摘要；syncedLabel 为已格式化的相对时间，空串表示尚未同步。
export function serverSummary(connected: boolean, origin: string, syncedLabel: string): string {
  if (!connected) return '配置服务地址与访问令牌';
  const host = serverHostLabel(origin) || '归知服务端';
  return syncedLabel ? `${host} · ${syncedLabel}同步` : host;
}

export function hasLocalCache(itemCount: number, wikiCount: number, cacheBytes: number): boolean {
  return itemCount > 0 || wikiCount > 0 || cacheBytes > 0;
}

// 「离线缓存与安全」入口摘要：首页仅报本机缓存占用，明细留在二级页。
export function cacheSummary(itemCount: number, wikiCount: number, cacheBytes: number): string {
  if (!hasLocalCache(itemCount, wikiCount, cacheBytes)) return '暂无本机缓存';
  if (cacheBytes > 0) return `已缓存 ${formatCacheBytes(cacheBytes)}`;
  return `已缓存 ${itemCount + wikiCount} 项内容`;
}

export function captureModeLabel(mode: string): string {
  return mode === 'urls' ? '采集链接' : mode === 'text' ? '保存文字' : '自动识别';
}

// 「收集偏好」入口摘要：当前默认方式 + 分享后的去向。
export function captureSummary(mode: string, autoSendShare: boolean): string {
  return `${captureModeLabel(mode)} · ${autoSendShare ? '分享后自动提交' : '分享后留存草稿'}`;
}

export function themeModeLabel(theme: string): string {
  return theme === 'light' ? '浅色' : theme === 'dark' ? '深色' : '跟随系统';
}

// 与 services/AppPreferences 的 AppPreferences 字段一一对应的偏好快照（v2 层零 @kit 依赖，故在此声明接口，由类 implements）。
export interface PreferenceSnapshot {
  theme: string;
  themeColor: string;
  material: string;
  tabStyle: string;
  lightFeedback: boolean;
  handedness: boolean;
  reduceMotion: boolean;
  animationSpeed: string;
  defaultMode: string;
  previewLines: number;
  showCount: boolean;
  autoSendShare: boolean;
}

// 已偏离默认值的偏好项数（0..12）；默认值须与 AppPreferences 字段初值保持一致。
export function customizedPreferenceCount(prefs: PreferenceSnapshot): number {
  let count = 0;
  if (prefs.theme !== 'system') count++;
  if (prefs.themeColor !== 'blue') count++;
  if (prefs.material !== 'system') count++;
  if (prefs.tabStyle !== 'floating') count++;
  if (prefs.lightFeedback !== true) count++;
  if (prefs.handedness !== true) count++;
  if (prefs.reduceMotion !== false) count++;
  if (prefs.animationSpeed !== 'normal') count++;
  if (prefs.defaultMode !== 'auto') count++;
  if (prefs.previewLines !== 3) count++;
  if (prefs.showCount !== true) count++;
  if (prefs.autoSendShare !== false) count++;
  return count;
}

// 「关于归知」客户端版本展示与复制文案。
export function clientVersionDisplay(versionLabel: string): string {
  return `${versionLabel} · HarmonyOS NEXT`;
}

// 「外观、动效与握姿」入口摘要：主题色 · 深浅模式 · 动效。speedLabel 为动效速度名（如 “标准”）。
export function appearanceSummary(paletteLabel: string, theme: string, reduceMotion: boolean, speedLabel: string): string {
  return `${paletteLabel} · ${themeModeLabel(theme)} · ${reduceMotion ? '减少动效' : `${speedLabel}动效`}`;
}
