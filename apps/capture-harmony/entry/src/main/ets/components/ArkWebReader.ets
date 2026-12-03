import { webview } from '@kit.ArkWeb';
import { common } from '@kit.AbilityKit';
import { MediaCacheStore } from '../services/MediaCacheStore';
import { ThemePalette } from '../services/ThemePalette';
import { extractMediaPath, guessMimeType } from '../v2/AskModel';
import { LOCAL_READER_ORIGIN, extractActionLinkTarget, extractItemLinkTarget, extractWikiLinkTarget } from '../v2/ReaderHtml';

// 内嵌 ArkWeb 安全阅读视图（M2-3 / M3）：
// 加载本地渲染的受控 HTML，禁用页面脚本；
// 拦截同源 /api/media/* 请求，经本机离线缓存 + Bearer Token 鉴权回填（飞行模式与清除凭证后离线也能看图）；
// 拦截 [[Wiki 双链]] 跳转对应词条，外部主帧链接点击交给系统浏览器打开。
@Component
export struct ArkWebReader {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop @Watch('onHtmlChanged') html: string = '';
  @Prop baseUrl: string = 'https://guizhi.local/';
  @Prop authToken: string = '';
  @Prop themeMode: string = 'system'; // system | light | dark
  @State attached: boolean = false;
  @State pageReady: boolean = false;
  private controller: webview.WebviewController = new webview.WebviewController();
  private mediaCache: MediaCacheStore | undefined;

  onOpenWikiLink: (target: string) => void = () => {};
  onOpenItemLink: (itemId: string) => void = () => {};
  onReaderAction: (action: string) => void = () => {};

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
    if (!this.mediaCache) return null;
    const origin = this.normalizedOrigin();
    const effectiveOrigin = origin || LOCAL_READER_ORIGIN;
    const media = extractMediaPath(reqUrl, effectiveOrigin) || extractMediaPath(reqUrl, LOCAL_READER_ORIGIN);
    if (media === null) return null;

    const response = new WebResourceResponse();
    response.setResponseMimeType(guessMimeType(media.name));
    response.setResponseEncoding('utf-8');

    // 优先命中本机离线媒体缓存：即便已清除设备凭证（origin/authToken 为空）或处于飞行模式，仍可正常渲染已缓存图片
    const cached = this.mediaCache.readCached(media.kind, media.name);
    if (cached !== null) {
      response.setResponseCode(200);
      response.setReasonMessage('OK');
      response.setResponseData(cached);
      response.setResponseIsReady(true);
      return response;
    }

    if (!origin || !this.authToken) {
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
    Stack({ alignContent: Alignment.Center }) {
      Web({ src: '', controller: this.controller })
        .javaScriptAccess(false)
        .domStorageAccess(false)
        .fileAccess(false)
        .geolocationAccess(false)
        .zoomAccess(true)
        .darkMode(this.resolvedDarkMode())
        .backgroundColor($r('app.color.page_background'))
        .onControllerAttached(() => {
          this.attached = true;
          this.loadCurrentHtml();
        })
        .onPageEnd(() => {
          this.pageReady = true;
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
          const wikiTarget = extractWikiLinkTarget(reqUrl);
          if (wikiTarget) {
            this.onOpenWikiLink(wikiTarget);
            return true;
          }
          const actionTarget = extractActionLinkTarget(reqUrl);
          if (actionTarget) {
            this.onReaderAction(actionTarget);
            return true;
          }
          const itemTarget = extractItemLinkTarget(reqUrl);
          if (itemTarget) {
            this.onOpenItemLink(itemTarget);
            return true;
          }
          if (reqUrl && /^https?:\/\//i.test(reqUrl) &&
            !reqUrl.startsWith(LOCAL_READER_ORIGIN) &&
            (!origin || !reqUrl.startsWith(origin))) {
            this.openExternal(reqUrl);
            return true;
          }
          return false;
        })
        .width('100%')
        .height('100%')

      if (!this.pageReady) {
        Column({ space: 10 }) {
          LoadingProgress().width(24).height(24).color(this.palette.accent)
          Text('正在准备阅读排版…').fontSize(12).fontColor($r('app.color.text_tertiary'))
        }.hitTestBehavior(HitTestMode.None)
      }
    }.width('100%').layoutWeight(1)
  }
}
