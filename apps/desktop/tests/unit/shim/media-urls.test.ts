import { afterEach, describe, expect, it } from "vitest";
import {
  getMediaUrlMode,
  rewriteMediaDocument,
  rewriteMediaUrl,
  setMediaUrlMode,
} from "../../../../desktop-go/shim/media-urls";

afterEach(() => setMediaUrlMode("desktop"));

describe("rewriteMediaUrl：桌面（默认）", () => {
  it("默认模式是 desktop，行为与 WebView2 方案一致", () => {
    expect(getMediaUrlMode()).toBe("desktop");
    expect(rewriteMediaUrl("local-image://a.png")).toBe("http://local-image.localhost/a.png");
    expect(rewriteMediaUrl("local-video://clip.mp4")).toBe("http://local-video.localhost/clip.mp4");
  });

  it("名称按解码再编码规整，已编码与未编码等价", () => {
    expect(rewriteMediaUrl("local-image://%E5%9B%BE%20%E7%89%87.png")).toBe(
      "http://local-image.localhost/%E5%9B%BE%20%E7%89%87.png",
    );
    expect(rewriteMediaUrl("local-image://图 片.png")).toBe("http://local-image.localhost/%E5%9B%BE%20%E7%89%87.png");
  });

  it("非本地媒体地址原样返回", () => {
    expect(rewriteMediaUrl("https://example.com/a.png")).toBe("https://example.com/a.png");
    expect(rewriteMediaUrl("data:image/png;base64,AAAA")).toBe("data:image/png;base64,AAAA");
  });
});

describe("rewriteMediaUrl：Web 同源媒体", () => {
  it("显式传 web 即改写为 /api/media/images|videos/", () => {
    expect(rewriteMediaUrl("local-image://a.png", "web")).toBe("/api/media/images/a.png");
    expect(rewriteMediaUrl("local-video://clip.mp4", "web")).toBe("/api/media/videos/clip.mp4");
  });

  it("切到 web 模式后不必再传参数", () => {
    setMediaUrlMode("web");
    expect(rewriteMediaUrl("local-image://%E5%9B%BE.png")).toBe("/api/media/images/%E5%9B%BE.png");
  });

  it("Web 模式丢掉 . / .. 段，名称带不出 /api/media/ 目录", () => {
    expect(rewriteMediaUrl("local-image://..\\..\\secret.png", "web")).toBe("/api/media/images/secret.png");
    expect(rewriteMediaUrl("local-image://a/../../b.png", "web")).toBe("/api/media/images/a/b.png");
  });

  it("非法百分号序列按原文编码，不抛错", () => {
    expect(rewriteMediaUrl("local-image://100%.png", "web")).toBe("/api/media/images/100%25.png");
  });
});

describe("rewriteMediaDocument", () => {
  const html = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src local-image: data:; media-src local-video:"><img src="local-image://a.png"><video src="local-video://v.mp4"></video>`;

  it("桌面：srcdoc 里的地址与 CSP 都改写为 http://<scheme>.localhost", () => {
    const out = rewriteMediaDocument(html, "desktop");
    expect(out).toContain('src="http://local-image.localhost/a.png"');
    expect(out).toContain('src="http://local-video.localhost/v.mp4"');
    expect(out).toContain("img-src http://local-image.localhost data:");
    expect(out).toContain("media-src http://local-video.localhost");
  });

  it("Web：地址改为同源路径，CSP 的 img-src / media-src 放行页面同源（沙箱 srcdoc 是不透明来源，'self' 不够）", () => {
    const out = rewriteMediaDocument(html, "web");
    expect(out).toContain('src="/api/media/images/a.png"');
    expect(out).toContain('src="/api/media/videos/v.mp4"');
    expect(out).toContain(`img-src ${location.origin} data:`);
    expect(out).toContain(`media-src ${location.origin}`);
    expect(out).not.toContain("local-image");
    expect(out).not.toContain("local-video");
  });

  it("没有本地媒体引用的文档原样返回", () => {
    const plain = "<p>hello</p>";
    expect(rewriteMediaDocument(plain, "web")).toBe(plain);
  });
});
