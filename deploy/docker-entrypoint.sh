#!/bin/sh
# Sonrai 容器入口 —— NAS 兼容版（极空间 Z4 Pro）。
# NAS 上的绑定挂载目录属主多样（root / 1000 / 其他），且部分 NAS 界面会强制指定非 root 用户。
# 为彻底避免 SQLite CANTOPEN(14)，容器直接以 root 运行（容器本身有命名空间隔离），
# 这样对 /data 与只读挂载的媒体库都有最大兼容性。
# 本脚本仅做可写性诊断：/data 不可写时打印明确原因，便于排查挂载配置。
set -e

DATA_DIR="${SONRAI_DATA_DIR:-/data}"

if ! touch "$DATA_DIR/.sonrai-write-test" 2>/dev/null; then
  echo "===================================================================" >&2
  echo " Sonrai: 数据目录 $DATA_DIR 不可写！" >&2
  echo " 目录属性: $(ls -ld "$DATA_DIR" 2>/dev/null || echo '不存在')" >&2
  echo " 当前用户: $(id)" >&2
  echo " 请确认极空间容器「文件夹路径」里已把宿主机 data 目录挂载到 /data，" >&2
  echo " 且权限为「读写」（不是「只读」）。例如：" >&2
  echo "   /volume1/docker/sonrai/data  →  /data  (读写)" >&2
  echo "===================================================================" >&2
fi
rm -f "$DATA_DIR/.sonrai-write-test" 2>/dev/null || true

exec sonrai "$@"
