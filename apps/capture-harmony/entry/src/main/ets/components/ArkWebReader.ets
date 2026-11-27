import { webview } from '@kit.ArkWeb';
import { common } from '@kit.AbilityKit';
import { MediaCacheStore } from '../services/MediaCacheStore';
import { extractMediaPath, guessMimeType } from '../v2/AskModel';

// 内嵌 ArkWeb 安全阅读视图（M2-3 / M3）：
// 加载本地渲染的受控 HTML，禁用页面脚本；
// 拦截同源 /api/media/* 请求，经本机离线缓存 + Bearer Token 鉴权回填（飞行模式离线也能看图）；
// 外部主帧链接点击交给系统浏览器打开。
@Component
export struct ArkWebReader {
  @Prop @Watch('onHtmlChanged') html: string = '';
  @Prop baseUrl: string = 'https://guizhi.local/';
  @Prop authToken: string = '';
  @Prop themeMode: string = 'system'; // system | light | dark
  @State attached: boolean = false;
  private controller: webview.WebviewController = new webview.WebviewController();
  private mediaCache: MediaCacheStore | undefined;

  aboutToAppear(): void {
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      this.mediaCache = new MediaCacheStore(ctx);
    } catch {}
  }

  private normalizedOrigin(): string {
    return this.baseUrl && this.baseUrl.startsWith('https://') ? this.baseUrl.replace(/\/+$/, '') : '';
  }

  private loadCurrentHtml(): void {
    if (!this.attached || !this.html) return;
    try {
      const clean = this.normalizedOrigin();
      const origin = clean ? `${clean}/` : 'https://guizhi.local/';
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

  private handleMediaIntercept(reqUrl: string): WebResourceResponse | null {
    const origin = this.normalizedOrigin();
    if (!origin || !this.mediaCache) return null;
    const media = extractMediaPath(reqUrl, origin);
    if (media === null) return null;

    const response = new WebResourceResponse();
    response.setResponseMimeType(guessMimeType(media.name));
    response.setResponseEncoding('utf-8');

    const cached = this.mediaCache.readCached(media.kind, media.name);
    if (cached !== null) {
      response.setResponseCode(200);
      response.setReasonMessage('OK');
      response.setResponseData(cached);
      response.setResponseIsReady(true);
      return response;
    }

    if (!this.authToken) {
      response.setResponseCode(401);
      response.setReasonMessage('Unauthorized');
      response.setResponseData('');
      response.setResponseIsReady(true);
      return response;
    }

    response.setResponseIsReady(false);
    this.mediaCache.fetchAndCache(origin, this.authToken, media.kind, media.name)
      .then((buf: ArrayBuffer | null) => {
        if (buf !== null) {
          response.setResponseCode(200);
          response.setReasonMessage('OK');
          response.setResponseData(buf);
        } else {
          response.setResponseCode(404);
          response.setReasonMessage('Not Found');
          response.setResponseData('');
        }
        response.setResponseIsReady(true);
      })
      .catch(() => {
        response.setResponseCode(502);
        response.setReasonMessage('Bad Gateway');
        response.setResponseData('');
        response.setResponseIsReady(true);
      });
    return response;
  }

  private resolvedDarkMode(): WebDarkMode {
    if (this.themeMode === 'dark') return WebDarkMode.On;
    if (this.themeMode === 'light') return WebDarkMode.Off;
    return WebDarkMode.Auto;
  }

  build() {
    Web({ src: '', controller: this.controller })
      .javaScriptAccess(false)
      .domStorageAccess(false)
      .fileAccess(false)
      .geolocationAccess(false)
      .zoomAccess(true)
      .darkMode(this.resolvedDarkMode())
      .onControllerAttached(() => {
        this.attached = true;
        this.loadCurrentHtml();
      })
      .onInterceptRequest((event) => {
        if (!event) return null;
        return this.handleMediaIntercept(event.request.getRequestUrl());
      })
      .onLoadIntercept((event) => {
        const reqUrl = event.data.getRequestUrl();
        const isMain = event.data.isMainFrame();
        const origin = this.normalizedOrigin();
        if (!isMain) return false;
        if (reqUrl && /^https?:\/\//i.test(reqUrl) &&
          !reqUrl.startsWith('https://guizhi.local') &&
          (!origin || !reqUrl.startsWith(origin))) {
          this.openExternal(reqUrl);
          return true;
        }
        return false;
      })
      .width('100%')
      .layoutWeight(1)
  }
}
