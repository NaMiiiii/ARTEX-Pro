#!/usr/bin/env bash
# 编译 Jmg worker。依赖 jmg-gui JAR 内自带的 javassist/servlet/表达式类，
# --release 8 与 JAR 字节码级别一致；编译产物为 build/jmg-bridge.jar。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
LIB="$ROOT/lib/jmg-gui-1.0.9_250101.jar"
SRC="$ROOT/src/main/java"
BUILD="$ROOT/build"
CLASSES="$BUILD/classes"
OUT="$BUILD/jmg-bridge.jar"

if [[ ! -f "$LIB" ]]; then
  echo "[build] 缺少依赖 JAR: $LIB" >&2
  echo "[build] 请将 jmg-gui-1.0.9_250101.jar 放到 tools/jmg-bridge/lib/" >&2
  exit 1
fi

JAVAC="${JAVA_HOME:+$JAVA_HOME/bin/}javac"
JAR="${JAVA_HOME:+$JAVA_HOME/bin/}jar"

rm -rf "$CLASSES"
mkdir -p "$CLASSES"

# JDK 9+ 用 --release 8 防止误用高版本 API；JDK 8 自身即 8，回退 -source/-target 8。
if "$JAVAC" -help 2>&1 | grep -q -- '--release'; then
  RELEASE_FLAG=(--release 8)
  echo "[build] 编译 Java 源码（--release 8, classpath=Jmg GUI JAR）..."
else
  RELEASE_FLAG=(-source 8 -target 8)
  echo "[build] 编译 Java 源码（-source 8 -target 8, classpath=Jmg GUI JAR）..."
fi

find "$SRC" -name '*.java' -print0 | xargs -0 "$JAVAC" "${RELEASE_FLAG[@]}" -encoding UTF-8 \
  -cp "$LIB" -d "$CLASSES"

echo "[build] 打包 $OUT ..."
"$JAR" cfe "$OUT" jmg.bridge.Main -C "$CLASSES" .

echo "[build] 完成: $OUT"
