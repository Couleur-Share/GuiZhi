# 归知 2.0 服务端镜像（guizhi-server）：纯 Go 静态二进制（CGO_ENABLED=0、-tags server）+ 内置 Web 端 + 阅读组件库。
# 构建上下文必须是仓库根目录：
#   docker build -f apps/server/Dockerfile -t guizhi-server:local .
# 可选：--build-arg VERSION=2.0.0 写入 /healthz 与 `guizhi-server version`。
# 镜像已内置 /app/web 与 /app/reading_libraries.json，开箱即用；也可通过卷挂载覆盖自定义前端产物。
# 镜像同时内置系统级 yt-dlp、ffmpeg、tesseract-ocr 与 poppler-utils（运行阶段为 debian:bookworm-slim，非 root、兼容只读根文件系统）。

FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS web-build
WORKDIR /src
RUN npm install --global pnpm@11.1.0

# 先只拷工作区清单，源码改动不会使依赖层失效。
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY packages/core/package.json ./packages/core/
COPY packages/db/package.json ./packages/db/
COPY packages/shared/package.json ./packages/shared/
COPY apps/desktop/package.json ./apps/desktop/
COPY apps/desktop-go/package.json ./apps/desktop-go/
COPY apps/capture-relay/package.json ./apps/capture-relay/
COPY apps/capture-web/package.json ./apps/capture-web/
RUN pnpm install --frozen-lockfile --filter @guizhi/desktop... --filter @guizhi/desktop-go...

COPY packages ./packages
COPY apps/desktop ./apps/desktop
COPY apps/desktop-go/shim ./apps/desktop-go/shim
COPY apps/desktop-go/jsgen ./apps/desktop-go/jsgen
COPY apps/desktop-go/vite.web.config.ts apps/desktop-go/vite.web-preload.config.ts ./apps/desktop-go/
RUN pnpm build:web \
 && pnpm exec tsx apps/desktop-go/jsgen/build-reading-libs.mts

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS go-build
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=2.0.0-dev
WORKDIR /src/apps/desktop-go
# 先只拷依赖清单，源码改动不会使模块缓存失效。
COPY apps/desktop-go/go.mod apps/desktop-go/go.sum ./
COPY apps/desktop-go/third_party ./third_party
RUN go mod download
COPY apps/desktop-go/ ./
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags server -trimpath \
      -ldflags "-s -w -X main.serverVersion=${VERSION}" -o /out/guizhi-server . \
 && mkdir -p /out/data

# yt-dlp 单独在轻量 Python 阶段安装到前缀目录：运行镜像只带 yt-dlp 及其依赖，不带 pip / setuptools / wheel。
FROM python:3.11-slim-bookworm AS ytdlp-build
RUN pip install --no-cache-dir --prefix=/opt/ytdlp "yt-dlp[default]"

# 运行阶段：debian:bookworm-slim（自带 Python 3.11）+ 系统级 ffmpeg 与 yt-dlp，供服务端 B 站 / YouTube 在线视频采集
# 与转写前音频压缩使用。仍以非 root（uid/gid 65532）运行，兼容 compose 的 read_only: true 根文件系统：
# 只有 /data 卷与 /tmp 可写，yt-dlp 缓存经 XDG_CACHE_HOME 落在 /tmp。服务端不开放运行时下载可执行文件。
FROM debian:bookworm-slim
ARG VERSION=2.0.0-dev
LABEL org.opencontainers.image.title="guizhi-server" \
      org.opencontainers.image.description="归知 2.0 自托管 AI 个人知识与 Agent 记忆中枢（含内置 Web 端与 Remote HTTP MCP）" \
      org.opencontainers.image.source="https://github.com/Couleur-Share/GuiZhi" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.version="${VERSION}"
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata ffmpeg python3 tesseract-ocr tesseract-ocr-eng tesseract-ocr-chi-sim poppler-utils \
 && rm -rf /var/lib/apt/lists/*
# Debian 的 python3 只搜索 dist-packages，需要 PYTHONPATH 才能找到 /usr/local 下的 site-packages。
ENV PYTHONPATH=/usr/local/lib/python3.11/site-packages
COPY --from=ytdlp-build /opt/ytdlp /usr/local
# pip 生成的 bin/yt-dlp shebang 指向 Python 镜像里的解释器路径，在 Debian 上不存在：改写成显式调用系统 python3 的包装脚本。
RUN printf '#!/bin/sh\nexec /usr/bin/python3 -m yt_dlp "$@"\n' > /usr/local/bin/yt-dlp \
 && chmod 0755 /usr/local/bin/yt-dlp \
 && /usr/local/bin/yt-dlp --version \
 && tesseract --list-langs | grep -qx chi_sim \
 && tesseract --list-langs | grep -qx eng \
 && pdftotext -v \
 && pdftoppm -v \
 && ffmpeg -version
COPY --from=go-build /out/guizhi-server /app/guizhi-server
COPY --from=web-build /src/apps/desktop-go/dist/web /app/web
COPY --from=web-build /src/apps/desktop-go/reading_libraries.json /app/reading_libraries.json
COPY --from=go-build --chown=65532:65532 /out/data /data
ENV GUIZHI_DATA_DIR=/data \
    GUIZHI_LISTEN=0.0.0.0:8790 \
    GUIZHI_WEB_DIST=/app/web \
    HOME=/tmp \
    XDG_CACHE_HOME=/tmp/xdg-cache \
    PYTHONIOENCODING=utf-8 \
    PYTHONPATH=/usr/local/lib/python3.11/site-packages
VOLUME ["/data"]
EXPOSE 8790
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/app/guizhi-server", "healthcheck"]
ENTRYPOINT ["/app/guizhi-server"]
CMD ["serve"]
