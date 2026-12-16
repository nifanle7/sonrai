# Sonrai · 多架构镜像（DEP-01：amd64 / arm64 / armv7）
# 纯 Go + CGO 关闭：modernc.org/sqlite 无需交叉工具链。

# ---------- 1) 前端 ----------
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/apps/web
# 镜像源可通过 --build-arg 覆盖：国内构建时传 NPM_REGISTRY=https://registry.npmmirror.com
ARG NPM_REGISTRY=https://registry.npmjs.org
COPY apps/web/package.json apps/web/package-lock.json* ./
RUN npm ci --no-audit --no-fund --registry=${NPM_REGISTRY} 2>/dev/null || npm install --no-audit --no-fund --registry=${NPM_REGISTRY}
COPY apps/web/ ./
RUN npm run build

# ---------- 2) 后端（TARGETPLATFORM 由 buildx 注入）----------
FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS server
WORKDIR /src/apps/server
# 镜像源可通过 --build-arg 覆盖：国内构建时传 GO_PROXY=https://goproxy.cn,direct
ARG GO_PROXY=https://proxy.golang.org,direct
COPY apps/server/go.mod apps/server/go.sum ./
RUN go env -w GOPROXY=${GO_PROXY} && go mod download
COPY apps/server/ ./
COPY --from=web /src/apps/web/dist ./web/dist

ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=0.3.2
# GOARM 由 TARGETVARIANT 推导（arm/v7 → 7）
RUN export CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    && case "$TARGETARCH$TARGETVARIANT" in armv7) export GOARM=7;; esac \
    && go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" \
       -o /out/sonrai ./cmd/sonrai

# ---------- 3) 运行层：alpine + 内置 FFmpeg（DEP-03）----------
FROM alpine:3.20 AS runtime
# 以 root 运行（NAS 兼容）：极空间等 NAS 的绑定挂载目录属主多样（root/1000/其他），
# 且 NAS 界面可能强制指定非 root 用户。容器以 root 运行可对 /data 与媒体库获得最大兼容性，
# 容器本身有命名空间隔离。这样彻底避免 SQLite "unable to open database file (14)"。
RUN apk add --no-cache ffmpeg ca-certificates tzdata
COPY --from=server /out/sonrai /usr/local/bin/sonrai

# 转码并发限制为 2：控制 FFmpeg 内存（8 核 NAS 默认 4 槽会到 800MB+）
ENV SONRAI_DATA_DIR=/data \
    SONRAI_HOST=0.0.0.0 \
    SONRAI_PORT=4535 \
    PUID=1000 PGID=1000 \
    SONRAI_TRANSCODE_MAX_CONCURRENCY=2

VOLUME ["/data"]
EXPOSE 4535
USER root

# 内置 HEALTHCHECK（DEP-12）：指向 /health
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["sonrai", "health"]

# PUID/PGID 映射在入口脚本尽力修正 /data 属主（无法 chown 时仅告警，DEP-11）
COPY --chmod=755 deploy/docker-entrypoint.sh /entrypoint.sh
ENTRYPOINT ["/entrypoint.sh"]
CMD ["serve"]
