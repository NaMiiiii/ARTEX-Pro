#!/usr/bin/env bash
# 哥斯拉 worker 冒烟测试。需先启动 worker（见 README），再执行本脚本。
set -uo pipefail

PORT="${1:-18091}"
BASE="http://127.0.0.1:${PORT}"
REQ="$(mktemp)"
OUT="$(mktemp)"
trap 'rm -f "$REQ" "$OUT"' EXIT
PASS=0
FAIL=0

post() {
  local name="$1" body="$2"
  printf '%s' "$body" > "$REQ"
  curl -s --max-time 60 -X POST "$BASE/$name" \
    -H 'Content-Type: application/json' --data-binary @"$REQ" -o "$OUT"
}

check_ok() {
  local desc="$1" result
  result=$(python3 -c "
import json
try:
    d=json.load(open('$OUT'))
    print('OK' if d.get('error') is None else 'FAIL')
except Exception:
    print('FAIL')
")
  if [[ "$result" == "OK" ]]; then echo "[PASS] $desc"; PASS=$((PASS+1));
  else echo "[FAIL] $desc"; FAIL=$((FAIL+1)); fi
}

check_err() {
  local desc="$1" result
  result=$(python3 -c "
import json
try:
    d=json.load(open('$OUT'))
    print('OK' if d.get('error') else 'FAIL')
except Exception:
    print('FAIL')
")
  if [[ "$result" == "OK" ]]; then echo "[PASS] $desc"; PASS=$((PASS+1));
  else echo "[FAIL] $desc"; FAIL=$((FAIL+1)); fi
}

echo "=== 哥斯拉 worker 冒烟测试 (port=$PORT) ==="

echo "--- 0. health ---"
curl -s --max-time 10 "$BASE/health" -o "$OUT"
python3 -c "import json; d=json.load(open('$OUT')); assert d.get('status')=='ok'" \
  && { echo "[PASS] health 返回 ok"; PASS=$((PASS+1)); } \
  || { echo "[FAIL] health"; FAIL=$((FAIL+1)); }

echo "--- 1. options 注册表 ---"
curl -s --max-time 20 "$BASE/options" -o "$OUT"
python3 -c "
import json
d=json.load(open('$OUT'))
assert len(d.get('payloads') or []) == 5
assert sum(len(v) for v in (d.get('matrix') or {}).values()) == 27
assert len(d.get('plugins') or []) >= 50
assert 'ARTEX_DEFAULT' in (d.get('c2Profiles') or {}).get('JavaDynamicPayload', [])
" && { echo "[PASS] 5 payload / 27 cryption / 插件清单 / 默认 C2 profile"; PASS=$((PASS+1)); } \
  || { echo "[FAIL] options"; FAIL=$((FAIL+1)); }

echo "--- 2. 标准 shell 生成 ---"
post generate '{"payload":"JavaDynamicPayload","cryption":"JAVA_AES_BASE64","pass":"testpass","secretKey":"testkey"}'
check_ok "JavaDynamicPayload/JAVA_AES_BASE64 生成成功"
post generate '{"payload":"PhpDynamicPayload","cryption":"PHP_XOR_BASE64","pass":"testpass","secretKey":"testkey"}'
check_ok "PhpDynamicPayload/PHP_XOR_BASE64 生成成功"
post generate '{"payload":"AspDynamicPayload","cryption":"ASP_BASE64","pass":"testpass","secretKey":"testkey"}'
check_ok "AspDynamicPayload/ASP_BASE64 生成成功"

echo "--- 3. C2 生成 ---"
post generate '{"payload":"JavaDynamicPayload","cryption":"JAVA_C2","pass":"testpass","secretKey":"testkey","c2ProfileName":"ARTEX_DEFAULT","suffix":"jsp"}'
check_ok "JAVA_C2/ARTEX_DEFAULT 生成成功"

echo "--- 4. 非法组合拒绝 ---"
post generate '{"payload":"JavaDynamicPayload","cryption":"PHP_XOR_BASE64","pass":"p","secretKey":"k"}'
check_err "跨 payload 加密器组合被拒绝"

echo "--- 5. 会话安全边界 ---"
post session '{"sessionId":"smoke-unverified","targetUrl":"http://127.0.0.1/test","payload":"JavaDynamicPayload","cryption":"JAVA_AES_BASE64","pass":"p","secretKey":"k"}'
check_err "未验证资产的目标被拒绝"
curl -s --max-time 10 "$BASE/session/smoke-missing/files?path=/" -o "$OUT"
check_err "不存在的会话被拒绝"

echo
echo "=== 结果: PASS=$PASS FAIL=$FAIL ==="
[[ "$FAIL" -eq 0 ]]
