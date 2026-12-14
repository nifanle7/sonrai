#!/usr/bin/env bash
# Docker 一键运行（用本机镜像 + fixture 曲库挂载，适合快速看效果）
#   ./scripts/docker-run.sh            构建镜像并运行
#   ./scripts/docker-run.sh --pull     跳过构建，直接用已发布的 nifanle7/sonrai:latest
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

NAME="${NAME:-sonrai-local}"
PORT="${PORT:-4535}"
IMAGE="${IMAGE:-nifanle7/sonrai:latest}"
DATA_DIR="${DATA_DIR:-$ROOT/data-docker}"
MUSIC_DIR="${MUSIC_DIR:-$ROOT/fixture/musiclib}"
BOOK_DIR="${BOOK_DIR:-$ROOT/fixture/booklib}"

PULL=0
for a in "$@"; do case "$a" in --pull) PULL=1 ;; -h|--help) grep '^#' "$0" | sed -n '2,4p' | sed 's/^# \{0,1\}//'; exit 0 ;; esac; done

need() { command -v "$1" >/dev/null 2>&1 || { echo "缺少依赖：$1" >&2; exit 1; }; }
need docker
docker info >/dev/null 2>&1 || { echo "Docker daemon 未运行，请先启动 Docker Desktop" >&2; exit 1; }

if [ "$PULL" -eq 0 ]; then
  echo "▸ 构建镜像 $IMAGE（amd64）…"
  docker buildx build --platform linux/amd64 --load -t "$IMAGE" . >/dev/null
  echo "✓ 镜像构建完成"
else
  docker image inspect "$IMAGE" >/dev/null 2>&1 || { echo "本地无镜像 $IMAGE，请去掉 --pull 先构建" >&2; exit 1; }
fi

docker rm -f "$NAME" >/dev/null 2>&1 || true
mkdir -p "$DATA_DIR"

VOLS=(-v "$DATA_DIR:/data")
[ -d "$MUSIC_DIR" ] && VOLS+=(-v "$MUSIC_DIR:/music:ro")
[ -d "$BOOK_DIR" ]  && VOLS+=(-v "$BOOK_DIR:/audiobooks:ro")

echo "▸ 启动容器 $NAME（端口 $PORT）…"
docker run -d --name "$NAME" -p "$PORT:4535" \
  -e TZ="${TZ:-Asia/Shanghai}" \
  -e SONRAI_MUSIC_DIR=/music \
  -e SONRAI_BOOK_DIR=/audiobooks \
  "${VOLS[@]}" "$IMAGE" >/dev/null

for i in $(seq 1 40); do
  curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null 2>&1 && break
  sleep 0.5
done

echo
echo "──────── Sonrai (Docker) 已启动 ────────"
echo "  访问地址：http://localhost:$PORT"
echo "  首次打开会进入向导：创建管理员 → 添加曲库"
echo "    音乐目录（容器内）：/music"
echo "    有声书目录（容器内）：/audiobooks"
echo "  数据目录：$DATA_DIR"
echo "  查看日志：docker logs -f $NAME"
echo "  停止：    docker rm -f $NAME"
echo "────────────────────────────────────────"
if command -v open >/dev/null 2>&1; then open "http://localhost:$PORT" >/dev/null 2>&1 || true; fi
