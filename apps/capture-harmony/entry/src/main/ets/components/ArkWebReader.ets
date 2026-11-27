import { webview } from '@kit.ArkWeb';
import { common } from '@kit.AbilityKit';

// 内嵌 ArkWeb 安全阅读视图（M2-3）：加载本地渲染的受控 HTML，禁用页面脚本，外部链接交给系统浏览器打开。
@Component
export struct ArkWebReader {
  @Prop @Watch('onHtmlChanged') html: string = '';
  @Prop baseUrl: string = 'https://guizhi.local/';
  @State attached: boolean = false;
  private controller: webview.WebviewController = new webview.WebviewController();

  private loadCurrentHtml(): void {
    if (!this.attached || !this.html) return;
    try {
      const origin = this.baseUrl && this.baseUrl.startsWith('https://') ? `${this.baseUrl}/` : 'https://guizhi.local/';
      this.controller.loadData(this.html, 'text/html', 'UTF-8', origin, '');
    } catch {
      // 控制器尚未就绪或页面已销毁时忽略
    }
  }

  private onHtmlChanged(): void {
    this.loadCurrentHtml();
  }

  private openExternal(url: string): void {
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      ctx.openLink(url, { appLinkingOnly: false }).catch(() => {});
    } catch {}
  }

  build() {
    Web({ src: '', controller: this.controller })
      .javaScriptAccess(false)
      .domStorageAccess(false)
      .fileAccess(false)
      .geolocationAccess(false)
      .zoomAccess(true)
      .darkMode(WebDarkMode.Auto)
      .onControllerAttached(() => {
        this.attached = true;
        this.loadCurrentHtml();
      })
      .onLoadIntercept((event) => {
        const reqUrl = event.data.getRequestUrl();
        if (reqUrl && /^https?:\/\//i.test(reqUrl) && !reqUrl.startsWith('https://guizhi.local')) {
          this.openExternal(reqUrl);
          return true;
        }
        return false;
      })
      .width('100%')
      .layoutWeight(1)
  }
}
