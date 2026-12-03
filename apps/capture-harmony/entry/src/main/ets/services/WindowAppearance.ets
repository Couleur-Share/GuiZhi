import { common } from '@kit.AbilityKit';
import { window } from '@kit.ArkUI';

interface InsetEdges {
  top: number;
  bottom: number;
  left: number;
  right: number;
}

function emptyEdges(): InsetEdges {
  return { top: 0, bottom: 0, left: 0, right: 0 };
}

function extractEdges(area: window.AvoidArea | undefined, winWidth: number, winHeight: number): InsetEdges {
  if (!area) return emptyEdges();
  const top = area.topRect.height > 0 ? area.topRect.top + area.topRect.height : 0;
  const bottom = area.bottomRect.height > 0
    ? (winHeight > 0 && area.bottomRect.top > 0 ? Math.max(area.bottomRect.height, winHeight - area.bottomRect.top) : area.bottomRect.height)
    : 0;
  const left = area.leftRect.width > 0 ? area.leftRect.left + area.leftRect.width : 0;
  const right = area.rightRect.width > 0
    ? (winWidth > 0 && area.rightRect.left > 0 ? Math.max(area.rightRect.width, winWidth - area.rightRect.left) : area.rightRect.width)
    : 0;
  return { top, bottom, left, right };
}

function mergeEdges(a: InsetEdges, b: InsetEdges): InsetEdges {
  return {
    top: Math.max(a.top, b.top),
    bottom: Math.max(a.bottom, b.bottom),
    left: Math.max(a.left, b.left),
    right: Math.max(a.right, b.right)
  };
}

// 背景铺满窗口，内容使用真实避让区；不隐藏状态栏和系统手势条。
// 按 HarmonyOS 7.0 (API 26.0.0) 沉浸式规范：启用三键导航避让（TYPE_FLOAT_NAVIGATION）并合并四方向避让值，
// 同时监听 windowSizeChange 作为旋转/折叠屏切换的避让区中间态兜底。
export class WindowAppearance {
  private mainWindow: window.Window | undefined;
  private context: common.UIAbilityContext | undefined;
  private listening: boolean = false;
  private sizeListening: boolean = false;
  private onAvoidArea = (_event: window.AvoidAreaOptions): void => {
    try { this.updateInsets(); }
    catch {
      this.restoreSafeLayout().catch(() => {
        AppStorage.setOrCreate('captureError', '屏幕安全区域更新失败，请重新打开应用重试。');
      });
    }
  };
  private onWindowSize = (_size: window.Size): void => {
    try { this.updateInsets(); }
    catch {
      // 尺寸变化兜底重算失败时保持上次安全值，避免误触发回退闪烁
    }
  };

  async attach(stage: window.WindowStage, context: common.UIAbilityContext): Promise<void> {
    this.context = context;
    const main = stage.getMainWindowSync();
    this.mainWindow = main;
    try {
      await main.setWindowLayoutFullScreen(true);
      await this.enableFloatNavigationAvoidArea(main);
      this.updateInsets();
      await this.updateColors();
      main.on('avoidAreaChange', this.onAvoidArea);
      this.listening = true;
      try {
        main.on('windowSizeChange', this.onWindowSize);
        this.sizeListening = true;
      } catch {
        // 部分设备形态不支持 windowSizeChange 时仅依赖 avoidAreaChange
      }
    } catch {
      await this.restoreSafeLayout();
    }
  }

  private async enableFloatNavigationAvoidArea(main: window.Window): Promise<void> {
    if (typeof main.setFloatNavigationAvoidAreaEnabled !== 'function') return;
    try {
      await main.setFloatNavigationAvoidAreaEnabled(true);
    } catch {
      // 非支持形态或权限受限时忽略，继续使用基础避让区
    }
  }

  async refreshAfterLoad(): Promise<void> {
    if (!this.mainWindow) return;
    try {
      this.updateInsets();
      await this.updateColors();
    } catch {
      // 内容装载后补刷安全区与窗口底色，失败不阻断已展示界面
    }
  }

  private readAvoidAreaSafe(main: window.Window, type: window.AvoidAreaType): window.AvoidArea | undefined {
    try {
      return main.getWindowAvoidArea(type);
    } catch {
      return undefined;
    }
  }

  private windowDimensions(main: window.Window): window.Size {
    try {
      if (typeof main.getWindowProperties === 'function') {
        const rect = main.getWindowProperties().windowRect;
        if (rect && rect.width > 0 && rect.height > 0) {
          return { width: rect.width, height: rect.height };
        }
      }
    } catch {
      // 忽略属性读取异常，退回避让矩形自身宽高
    }
    return { width: 0, height: 0 };
  }

  private updateInsets(): void {
    const main = this.mainWindow;
    if (!main) return;
    const dim = this.windowDimensions(main);
    const system = main.getWindowAvoidArea(window.AvoidAreaType.TYPE_SYSTEM);
    const cutout = main.getWindowAvoidArea(window.AvoidAreaType.TYPE_CUTOUT);
    const navigation = main.getWindowAvoidArea(window.AvoidAreaType.TYPE_NAVIGATION_INDICATOR);
    const keyboard = main.getWindowAvoidArea(window.AvoidAreaType.TYPE_KEYBOARD);
    const floatNav = window.AvoidAreaType.TYPE_FLOAT_NAVIGATION !== undefined
      ? this.readAvoidAreaSafe(main, window.AvoidAreaType.TYPE_FLOAT_NAVIGATION)
      : undefined;

    let merged = extractEdges(system, dim.width, dim.height);
    merged = mergeEdges(merged, extractEdges(cutout, dim.width, dim.height));
    merged = mergeEdges(merged, extractEdges(navigation, dim.width, dim.height));
    merged = mergeEdges(merged, extractEdges(floatNav, dim.width, dim.height));

    AppStorage.setOrCreate('captureSafeTop', merged.top);
    AppStorage.setOrCreate('captureSafeBottom', merged.bottom);
    AppStorage.setOrCreate('captureSafeLeft', merged.left);
    AppStorage.setOrCreate('captureSafeRight', merged.right);
    AppStorage.setOrCreate('captureKeyboardVisible', keyboard.bottomRect.height > 0);
  }

  async updateColors(): Promise<void> {
    if (!this.mainWindow || !this.context) return;
    const resources = this.context.resourceManager;
    const foreground = '#' + resources.getColorByNameSync('text_primary').toString(16).padStart(8, '0');
    const background = '#' + resources.getColorByNameSync('page_background').toString(16).padStart(8, '0');
    try {
      this.mainWindow.setWindowBackgroundColor(background);
    } catch {
      // 部分设备不支持在内容加载前设置窗口背景色，留待 loadContent 后补设
    }
    await this.mainWindow.setWindowSystemBarProperties({
      statusBarColor: '#00000000',
      navigationBarColor: '#00000000',
      statusBarContentColor: foreground,
      navigationBarContentColor: foreground,
      enableStatusBarAnimation: true,
      enableNavigationBarAnimation: true
    });
  }

  private async restoreSafeLayout(): Promise<void> {
    const main = this.mainWindow;
    if (!main) return;
    // 回退后注销监听，避免继续写入手工边距造成二次避让。
    if (this.listening) { main.off('avoidAreaChange', this.onAvoidArea); this.listening = false; }
    if (this.sizeListening) { main.off('windowSizeChange', this.onWindowSize); this.sizeListening = false; }
    await main.setWindowLayoutFullScreen(false);
    this.clearInsets();
    AppStorage.setOrCreate('captureError', '系统栏适配未完成，已使用系统安全布局，请重新打开应用重试。');
  }

  private clearInsets(): void {
    AppStorage.setOrCreate('captureSafeTop', 0); AppStorage.setOrCreate('captureSafeBottom', 0);
    AppStorage.setOrCreate('captureSafeLeft', 0); AppStorage.setOrCreate('captureSafeRight', 0);
    AppStorage.setOrCreate('captureKeyboardVisible', false);
  }

  detach(): void {
    if (this.listening) this.mainWindow?.off('avoidAreaChange', this.onAvoidArea);
    if (this.sizeListening) this.mainWindow?.off('windowSizeChange', this.onWindowSize);
    this.listening = false; this.sizeListening = false; this.mainWindow = undefined; this.context = undefined;
  }
}
