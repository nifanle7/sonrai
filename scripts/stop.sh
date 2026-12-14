#!/usr/bin/env bash
# 停止本地 dev.sh 启动的 Sonrai 实例
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DATA_DIR="${DATA_DIR:-$ROOT/data}"
PIDFILE="$DATA_DIR/serve.pid"
PORT="${PORT:-4535}"

stopped=0
if [ -f "$PIDFILE" ]; then
  PID=$(cat "$PIDFILE")
  if kill -0 "$PID" 2>/dev/null; then kill "$PID" 2>/dev/null && stopped=1; echo "已停止 pid $PID"; fi
  rm -f "$PIDFILE"
fi
# 兜底：按端口清理
if lsof -ti tcp:"$PORT" >/dev/null 2>&1; then
  lsof -ti tcp:"$PORT" | xargs kill 2>/dev/null || true
  echo "已停止占用端口 $PORT 的进程"; stopped=1
fi
[ "$stopped" -eq 0 ] && echo "没有正在运行的 Sonrai 实例"
