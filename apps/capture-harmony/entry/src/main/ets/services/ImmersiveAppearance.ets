import { uiMaterial } from '@kit.ArkUI';
import { deviceInfo } from '@kit.BasicServicesKit';
import { AppPreferences } from './AppPreferences';

export function materialAvailable(): boolean {
  if (typeof deviceInfo.apiAvailable !== 'function') return false;
  if (deviceInfo.apiAvailable('26.0.0')) return uiMaterial.isImmersiveMaterialSupported();
  return false;
}

// HarmonyOS 7.0 (API 26.0.0) 硬件算力材质档位标签，供外观设置页直观展示。
export function materialLevelLabel(): string {
  if (!materialAvailable()) return '';
  if (typeof uiMaterial.getGlobalMaterialLevel !== 'function') return '';
  try {
    const level = uiMaterial.getGlobalMaterialLevel();
    if (level === uiMaterial.MaterialLevel.EXQUISITE) return '精致光感';
    if (level === uiMaterial.MaterialLevel.GENTLE) return '柔和光感';
    if (level === uiMaterial.MaterialLevel.SMOOTH) return '流畅材质';
  } catch {
    // 忽略低版本或模拟器未实现时的异常
  }
  return '';
}

// 名称和五档枚举对应官方 ImmersiveStyle；沿用旧版本保存的 thin/regular/thick 值。
export function materialLabel(value: string): string {
  switch (value) {
    case 'ultraThin': return '超薄';
    case 'thin': return '薄';
    case 'regular': return '常规';
    case 'thick': return '厚';
    case 'ultraThick': return '超厚';
    case 'off': return '关闭';
    default: return '自动（按组件）';
  }
}

function materialStyle(value: string, panel: boolean): uiMaterial.ImmersiveStyle | undefined {
  if (typeof deviceInfo.apiAvailable !== 'function') return undefined;
  if (deviceInfo.apiAvailable('26.0.0')) {
    switch (value) {
      case 'ultraThin': return uiMaterial.ImmersiveStyle.ULTRA_THIN;
      case 'thin': return uiMaterial.ImmersiveStyle.THIN;
      case 'regular': return uiMaterial.ImmersiveStyle.REGULAR;
      case 'thick': return uiMaterial.ImmersiveStyle.THICK;
      case 'ultraThick': return uiMaterial.ImmersiveStyle.ULTRA_THICK;
      // 自动档：面板用 THICK；悬浮胶囊 / 操作条用 REGULAR，THIN 太通透会让列表文字从胶囊下透出
      default: return panel ? uiMaterial.ImmersiveStyle.THICK : uiMaterial.ImmersiveStyle.REGULAR;
    }
  }
  return undefined;
}

export function panelMaterial(settings: AppPreferences): uiMaterial.Material | undefined {
  if (typeof deviceInfo.apiAvailable !== 'function') return undefined;
  if (deviceInfo.apiAvailable('26.0.0')) {
    if (settings.material === 'off') return uiMaterial.Material.empty;
    if (!uiMaterial.isImmersiveMaterialSupported()) return undefined;
    return new uiMaterial.ImmersiveMaterial({
      style: materialStyle(settings.material, true),
      interactive: settings.lightFeedback && !settings.reduceMotion,
      lightEffect: settings.lightFeedback ? { color: Color.White } : null
    });
  }
  return undefined;
}

// 悬浮操作条（多选栏、撤销条等）系统材质：开启光感时使用轻透玻璃 + 阴影，关闭时返回 undefined 走普通实体卡片。
export function floatingBarMaterial(settings: AppPreferences): uiMaterial.Material | undefined {
  if (typeof deviceInfo.apiAvailable !== 'function') return undefined;
  if (deviceInfo.apiAvailable('26.0.0')) {
    if (settings.material === 'off') return undefined;
    if (!uiMaterial.isImmersiveMaterialSupported()) return undefined;
    return new uiMaterial.ImmersiveMaterial({
      style: materialStyle(settings.material, false),
      applyShadow: true,
      interactive: settings.lightFeedback && !settings.reduceMotion,
      lightEffect: settings.lightFeedback ? { color: Color.White } : null
    });
  }
  return undefined;
}

export class CaptureTabsAppearance implements AttributeModifier<TabsAttribute> {
  private hidden: boolean;
  private settings: AppPreferences;
  private safeBottomVp: number;
  constructor(hidden: boolean, settings: AppPreferences, safeBottomVp: number = 0) {
    this.hidden = hidden;
    this.settings = settings;
    this.safeBottomVp = Math.max(0, safeBottomVp);
  }
  applyNormalAttribute(tabs: TabsAttribute): void {
    // 旧系统不存在新方法；在属性调用和枚举解引用之前判断版本。
    if (typeof deviceInfo.apiAvailable !== 'function') {
      tabs.barBackgroundColor($r('app.color.page_background'));
      return;
    }
    if (deviceInfo.apiAvailable('26.0.0')) {
      if (this.hidden || this.settings.tabStyle === 'standard' || this.settings.material === 'off' || !uiMaterial.isImmersiveMaterialSupported()) {
        tabs.barFloatingStyle(undefined);
        // 贴底导航模式下同样保持底部小白条通透：开启材质时用系统厚毛玻璃，否则回退透明/页面底色。
        if (!this.hidden && this.settings.tabStyle === 'standard' && this.settings.material !== 'off' &&
          typeof tabs.barBackgroundBlurStyle === 'function') {
          tabs.barBackgroundColor(Color.Transparent);
          tabs.barBackgroundBlurStyle(BlurStyle.COMPONENT_THICK);
        } else {
          tabs.barBackgroundColor($r('app.color.page_background'));
        }
        return;
      }
      // 悬浮胶囊模式：Tabs 直抵屏幕物理底边；利用系统 FloatingTabBarStyle 的底部遮罩（页面底色，深浅模式自适应），
      // 让滚入胶囊两侧与小白条下方的文字平滑渐隐，避免半截残字与末行标题压住系统手势横条。
      tabs.barBackgroundColor(Color.Transparent);
      tabs.barFloatingStyle({
        barSideMargin: 20,
        barBottomMargin: Math.max(12, Math.round(this.safeBottomVp)),
        maskColor: $r('app.color.page_background'),
        maskHeight: Math.max(12, Math.round(this.safeBottomVp)) + 92,
        adaptToHandedness: this.settings.handedness,
        systemMaterial: new uiMaterial.ImmersiveMaterial({
          style: materialStyle(this.settings.material, false),
          applyShadow: true,
          interactive: settingsInteractive(this.settings),
          lightEffect: this.settings.lightFeedback ? { color: Color.White } : null
        })
      });
    } else {
      tabs.barBackgroundColor($r('app.color.page_background'));
    }
  }
}

function settingsInteractive(settings: AppPreferences): boolean {
  return settings.lightFeedback && !settings.reduceMotion;
}
