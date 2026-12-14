#!/usr/bin/env bash
# 生成 M0 冒烟测试 fixture 曲库（DEP-23）：
#  - 一张 3 曲音乐专辑（MP3 + FLAC + 带内嵌封面）
#  - 一本 4 文件多章节有声书（合成章节）
#  - 一本 M4B 带内嵌章节
#  - 一个 .aax DRM 文件（应被拒绝入库）
#  - 一个 Series (02) - Title 命名书目录
set -euo pipefail
FFMPEG="${FFMPEG:-/opt/homebrew/bin/ffmpeg}"
BASE="$(cd "$(dirname "$0")/.." && pwd)/fixture"
MUSIC="$BASE/musiclib"
BOOKS="$BASE/booklib"
rm -rf "$MUSIC" "$BOOKS"; mkdir -p "$MUSIC" "$BOOKS"

tone() { # tone <freq> <secs> <out> [codec args...]
  local freq=$1 secs=$2 out=$3; shift 3
  "$FFMPEG" -y -loglevel error -f lavfi -i "sine=frequency=${freq}:duration=${secs}" -q:a 2 "$@" "$out"
}

# —— 音乐：Moonlit Circuits / Analog Skies（3 曲，CD 抓轨风格连续音）——
A="$MUSIC/Moonlit Circuits/Analog Skies"
mkdir -p "$A"
tone 440 6 "$A/01 - Intro.mp3" -metadata artist="Moonlit Circuits" -metadata album="Analog Skies" -metadata album_artist="Moonlit Circuits" -metadata track=1 -metadata date=2021 -metadata genre="Synthwave"
tone 554 6 "$A/02 - Neon Drift.mp3" -metadata artist="Moonlit Circuits" -metadata album="Analog Skies" -metadata album_artist="Moonlit Circuits" -metadata track=2 -metadata date=2021 -metadata genre="Synthwave"
tone 659 5 "$A/03 - Outro.flac" -metadata artist="Moonlit Circuits" -metadata album="Analog Skies" -metadata album_artist="Moonlit Circuits" -metadata track=3 -metadata date=2021 -metadata genre="Synthwave"

# 第二张专辑 + 内嵌封面
A2="$MUSIC/Kai Riverstone/Paper Boats"
mkdir -p "$A2"
"$FFMPEG" -y -loglevel error -f lavfi -i "gradients=size=600x600:duration=1" -frames:v 1 /tmp/cover.png
tone 392 5 "$A2/1 - Harbor Lights.mp3" -metadata artist="Kai Riverstone" -metadata album="Paper Boats" -metadata album_artist="Kai Riverstone" -metadata track=1 -metadata date=2019 -metadata genre="Folk"
"$FFMPEG" -y -loglevel error -i "$A2/1 - Harbor Lights.mp3" -i /tmp/cover.png -map 0:a -map 1 -c copy -id3v2_version 3 -metadata:s:v title="Album cover" -metadata:s:v comment="Cover (front)" "$A2/tmp.mp3" && mv "$A2/tmp.mp3" "$A2/1 - Harbor Lights.mp3"

# —— 有声书 1：多文件合成章节（《三体》风格 CJK 命名，DEP-26 语料）——
B1="$BOOKS/刘慈欣/三体"
mkdir -p "$B1"
tone 220 8 "$B1/01 - 科学家往事.mp3" -metadata title="科学家往事" -metadata album="三体" -metadata artist="刘慈欣" -metadata narrator="_broadcast_" -metadata track=1
tone 233 8 "$B1/02 - 死亡之夏.mp3"   -metadata title="死亡之夏"     -metadata album="三体" -metadata artist="刘慈欣" -metadata narrator="_broadcast_" -metadata track=2
tone 247 8 "$B1/03 - 紧急协调.mp3"   -metadata title="紧急协调"     -metadata album="三体" -metadata artist="刘慈欣" -metadata narrator="_broadcast_" -metadata track=3
tone 261 6 "$B1/04 - 宇宙闪烁.mp3"   -metadata title="宇宙闪烁"     -metadata album="三体" -metadata artist="刘慈欣" -metadata narrator="_broadcast_" -metadata track=4

# —— 有声书 2：M4B 内嵌章节（单文件）——
B2="$BOOKS/Dune (01) - Dune"
mkdir -p "$B2"
cat > /tmp/chapters.txt <<'EOF'
;FFMETADATA1
[CHAPTER]
TIMEBASE=1/1000
START=0
END=5000
title=Arrakis
[CHAPTER]
TIMEBASE=1/1000
START=5000
END=10000
title=The Duke
[CHAPTER]
TIMEBASE=1/1000
START=10000
END=15000
title=Fremen
EOF
"$FFMPEG" -y -loglevel error -f lavfi -i "sine=frequency=196:duration=15" -c:a aac -b:a 64k /tmp/dune.m4a
"$FFMPEG" -y -loglevel error -i /tmp/dune.m4a -i /tmp/chapters.txt -map_metadata 1 -c copy -movflags +faststart "$B2/Dune.m4b"

# —— DRM 假文件：必须被扫描报告捕获且不入库（ABD-13）——
mkdir -p "$BOOKS/Audible Purchase"
head -c 4096 /dev/urandom > "$BOOKS/Audible Purchase/secret-book.aax"

echo "fixture 已生成：$MUSIC + $BOOKS"
find "$MUSIC" "$BOOKS" -type f | sort
