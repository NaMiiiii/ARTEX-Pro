#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
LIB="$ROOT/lib/Godzilla特战版-Webshell免杀生成.jar"
CLASSES="$ROOT/build/classes"
OUT="$ROOT/build/godzilla-bridge.jar"

if [[ ! -f "$LIB" ]]; then
  echo "[build] 缺少依赖 JAR：$LIB" >&2
  exit 1
fi

JAVAC="${JAVAC:-javac}"
JAR="${JAR:-jar}"

if "$JAVAC" -help 2>&1 | grep -q -- '--release'; then
  RELEASE_FLAG=(--release 8)
else
  RELEASE_FLAG=(-source 8 -target 8)
fi

mkdir -p "$CLASSES"

echo "[build] 编译 Java 源码（${RELEASE_FLAG[*]}, classpath=Godzilla JAR）..."
find "$ROOT/src/main/java" -name '*.java' -print0 \
  | xargs -0 "$JAVAC" "${RELEASE_FLAG[@]}" -encoding UTF-8 -cp "$LIB" -d "$CLASSES"

echo "[build] 打包 $OUT ..."
"$JAR" cfe "$OUT" gz.bridge.GzMain -C "$CLASSES" .
echo "[build] 完成: $OUT"
