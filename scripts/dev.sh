#!/usr/bin/env bash
# Sonrai 本地一键运行（开发/试用）
#   ./scripts/dev.sh            构建并用 fixture 曲库启动，自动完成首启向导
#   ./scripts/dev.sh --fresh    清空数据目录后重新初始化（会丢失本地数据）
#   ./scripts/dev.sh --no-build 跳过构建，直接启动已有二进制
#   PORT=4535 DATA_DIR=./data MUSIC_DIR=... BOOK_DIR=... ./scripts/dev.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

PORT="${PORT:-4535}"
DATA_DIR="${DATA_DIR:-$ROOT/data}"
BIN="${BIN:-$ROOT/bin/sonrai}"
ADMIN_USER="${ADMIN_USER:-admin}"
ADMIN_PASS="${ADMIN_PASS:-sonrai-demo}"
MUSIC_DIR="${MUSIC_DIR:-$ROOT/fixture/musiclib}"
BOOK_DIR="${BOOK_DIR:-$ROOT/fixture/booklib}"

FRESH=0
NO_BUILD=0
for arg in "$@"; do
  case "$arg" in
    --fresh) FRESH=1 ;;
    --no-build) NO_BUILD=1 ;;
    -h|--help) grep '^#' "$0" | sed -n '2,6p' | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "未知参数：$arg（可用 --fresh / --no-build / --help）" >&2; exit 1 ;;
  esac
done

c_ok()   { printf '\033[32m%s\033[0m\n' "$*"; }
c_info() { printf '\033[36m%s\033[0m\n' "$*"; }
c_warn() { printf '\033[33m%s\033[0m\n' "$*"; }
c_err()  { printf '\033[31m%s\033[0m\n' "$*" >&2; }

# ---------- 1. 依赖检查 ----------
need() { command -v "$1" >/dev/null 2>&1 || { c_err "缺少依赖：$1"; exit 1; }; }
need go
if [ "$NO_BUILD" -eq 0 ]; then need npm; fi
c_ok "✓ 依赖检查通过（go$(go version | awk '{print $3}' | sed 's/^go//')${NO_BUILD:+}）"

# ---------- 2. 清理旧实例 ----------
if lsof -ti tcp:"$PORT" >/dev/null 2>&1; then
  c_warn "端口 ${PORT} 已被占用，正在停止旧进程…"
  lsof -ti tcp:"$PORT" | xargs kill 2>/dev/null || true
  sleep 1
fi

if [ "$FRESH" -eq 1 ]; then
  c_warn "--fresh：清空数据目录 ${DATA_DIR}"
  rm -rf "$DATA_DIR"
fi
mkdir -p "$DATA_DIR"

# ---------- 3. 构建 ----------
if [ "$NO_BUILD" -eq 0 ]; then
  c_info "▸ 构建前端…"
  ( cd apps/web && { [ -d node_modules ] || npm install --no-audit --no-fund; } && npm run build >/dev/null )
  rm -rf apps/server/web/dist && mkdir -p apps/server/web/dist
  cp -R apps/web/dist/. apps/server/web/dist/
  c_info "▸ 构建服务端…"
  ( cd apps/server && CGO_ENABLED=0 go build -trimpath -o "$BIN" ./cmd/sonrai )
  c_ok "✓ 构建完成 → ${BIN}"
else
  [ -x "$BIN" ] || { c_err "--no-build 需要已存在的二进制：${BIN}"; exit 1; }
  c_ok "✓ 使用已有二进制 → ${BIN}"
fi

# ---------- 4. 启动 ----------
export SONRAI_DATA_DIR="$DATA_DIR"
export SONRAI_PORT="$PORT"
LOG="$DATA_DIR/serve.log"
c_info "▸ 启动服务（日志：${LOG}）"
nohup "$BIN" serve >"$LOG" 2>&1 &
PID=$!
echo "$PID" > "$DATA_DIR/serve.pid"

# 等待就绪（最多 30 秒）
for i in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:$PORT/health" >/dev/null 2>&1; then break; fi
  if ! kill -0 "$PID" 2>/dev/null; then
    c_err "启动失败，最近日志："; tail -20 "$LOG" >&2; exit 1
  fi
  sleep 0.5
  [ "$i" -eq 60 ] && { c_err "启动超时，最近日志："; tail -20 "$LOG" >&2; exit 1; }
done
c_ok "✓ 服务已就绪（pid ${PID}）"

# ---------- 5. 首启向导（自动化） ----------
STATUS=$(curl -fsS "http://127.0.0.1:$PORT/api/v1/setup/status" || echo '{}')
if echo "$STATUS" | grep -q '"initialized":false'; then
  c_info "▸ 首次启动，自动创建管理员并挂载 fixture 曲库…"
  LIBS=""
  [ -d "$MUSIC_DIR" ] && LIBS="$LIBS{\"name\":\"音乐\",\"path\":\"$MUSIC_DIR\",\"contentType\":\"music\"},"
  [ -d "$BOOK_DIR" ]  && LIBS="$LIBS{\"name\":\"有声书\",\"path\":\"$BOOK_DIR\",\"contentType\":\"audiobook\"},"
  LIBS="${LIBS%,}"
  BODY="{\"admin\":{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"},\"libraries\":[$LIBS]}"
  if curl -fsS -X POST "http://127.0.0.1:$PORT/api/v1/setup" \
       -H 'Content-Type: application/json' -d "$BODY" >/dev/null; then
    c_ok "✓ 初始化完成（管理员 ${ADMIN_USER} / ${ADMIN_PASS}）"
  else
    c_warn "自动初始化失败，请在网页里手动完成首启向导"
  fi
fi

# ---------- 6. 提示 ----------
URL="http://localhost:$PORT"
echo
c_ok "──────── Sonrai 已启动 ────────"
echo "  访问地址：${URL}"
echo "  登录账号：${ADMIN_USER} / ${ADMIN_PASS}"
echo "  数据目录：${DATA_DIR}"
echo "  日志文件：${LOG}"
echo "  曲库挂载：${MUSIC_DIR}（音乐）${BOOK_DIR:+，${BOOK_DIR}（有声书）}"
echo
echo "  停止服务：kill \$(cat $DATA_DIR/serve.pid)"
echo "  重新开始：./scripts/dev.sh --fresh"
c_ok "────────────────────────────────"

# 尝试自动打开浏览器（macOS/Linux 有 GUI 时）
if [ "${OPEN_BROWSER:-1}" = "1" ]; then
  if command -v open >/dev/null 2>&1; then open "$URL" >/dev/null 2>&1 || true
  elif command -v xdg-open >/dev/null 2>&1; then xdg-open "$URL" >/dev/null 2>&1 || true
  fi
fi
