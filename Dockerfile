# Sonrai · 多架构镜像（DEP-01：amd64 / arm64）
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

ARG TARGETOS TARGETARCH
ARG VERSION=0.3.8
RUN export CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    && go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" \
       -o /out/sonrai ./cmd/sonrai

# ---------- 2.5) 静态 FFmpeg / FFprobe（DEP-03）----------
# 用现成的 musl 静态二进制替代 apk ffmpeg（约 130MB → 约 60MB/架构）。
# 来源：shaka-project/static-ffmpeg-binaries n7.1-2，Alpine 构建、完全静态；
# 含 Sonrai 所需的全部能力：libmp3lame / libopus / aac / flac / atempo / concat / mjpeg / image2。
# SHA256 固定：构建时校验，防止供应链篡改。
FROM --platform=$BUILDPLATFORM alpine:3.20 AS ffmpeg
ARG TARGETARCH
WORKDIR /dl
RUN set -eux; \
    case "$TARGETARCH" in \
      amd64) \
        FFMPEG_SHA=c656811eecb083e3e0e8ee706a572fd919d275ba5ab34eb9f4762302afce4270; \
        FFPROBE_SHA=31c308c383fc0be13c5b8d83e98eb4acca7011f2f79eec8dc57a2a04796255e5; \
        FFMPEG_FILE=ffmpeg-linux-x64; \
        FFPROBE_FILE=ffprobe-linux-x64 ;; \
      arm64) \
        FFMPEG_SHA=2f0f372203f3675b6cc25f176276aef49e17d66c5f0452d5d25cbaf2767e57f0; \
        FFPROBE_SHA=9c0ddedd1216a2c6e831e4347b3706d9674859718ce3a96b9020bd81aec79c3c; \
        FFMPEG_FILE=ffmpeg-linux-arm64; \
        FFPROBE_FILE=ffprobe-linux-arm64 ;; \
      *) echo "Unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    BASE=https://github.com/shaka-project/static-ffmpeg-binaries/releases/download/n7.1-2; \
    wget -q -O ffmpeg "$BASE/$FFMPEG_FILE"; \
    wget -q -O ffprobe "$BASE/$FFPROBE_FILE"; \
    echo "$FFMPEG_SHA  ffmpeg" | sha256sum -c -; \
    echo "$FFPROBE_SHA  ffprobe" | sha256sum -c -; \
    chmod 755 ffmpeg ffprobe

# ---------- 3) 运行层：alpine + 内置 FFmpeg（DEP-03）----------
FROM alpine:3.20 AS runtime
# 以 root 运行（NAS 兼容）：极空间等 NAS 的绑定挂载目录属主多样（root/1000/其他），
# 且 NAS 界面可能强制指定非 root 用户。容器以 root 运行可对 /data 与媒体库获得最大兼容性，
# 容器本身有命名空间隔离。这样彻底避免 SQLite "unable to open database file (14)"。
RUN apk add --no-cache ca-certificates tzdata
COPY --from=ffmpeg /dl/ffmpeg /usr/local/bin/ffmpeg
COPY --from=ffmpeg /dl/ffprobe /usr/local/bin/ffprobe
COPY --from=server /out/sonrai /usr/local/bin/sonrai

# 插件不随镜像预装：全部由用户在设置页从官方索引一键安装或本地上传（完全独立仓库化）。
# 服务端仍保留 SyncFromDisk 以兼容用户手动放入 DATA_DIR/plugins 的场景。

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
