# 归知 2.0 服务端镜像（guizhi-server）：纯 Go 静态二进制（CGO_ENABLED=0、-tags server），无窗口、无 WebView2。
# 构建上下文必须是仓库根目录：
#   docker build -f apps/server/Dockerfile -t guizhi-server:local .
# 可选：--build-arg VERSION=2.0.0 写入 /healthz 与 `guizhi-server version`。
# Web 端构建产物不在镜像内：运行时把目录挂到 /app/web（见 docker-compose.example.yml）。

FROM golang:1.27-bookworm AS build
WORKDIR /src/apps/desktop-go
# 先只拷依赖清单，源码改动不会使模块缓存失效。
COPY apps/desktop-go/go.mod apps/desktop-go/go.sum ./
COPY apps/desktop-go/third_party ./third_party
RUN go mod download
COPY apps/desktop-go/ ./
ARG VERSION=2.0.0-dev
RUN CGO_ENABLED=0 GOOS=linux go build -tags server -trimpath \
      -ldflags "-s -w -X main.serverVersion=${VERSION}" -o /out/guizhi-server . \
 && mkdir -p /out/data /out/web

# distroless/static：只有 CA 证书与时区库，没有 shell 与包管理器；nonroot 即 uid/gid 65532。
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/guizhi-server /app/guizhi-server
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build /out/web /app/web
ENV GUIZHI_DATA_DIR=/data \
    GUIZHI_LISTEN=0.0.0.0:8790 \
    GUIZHI_WEB_DIST=/app/web
VOLUME ["/data"]
EXPOSE 8790
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/app/guizhi-server", "healthcheck"]
ENTRYPOINT ["/app/guizhi-server"]
CMD ["serve"]