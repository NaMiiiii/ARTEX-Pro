#!/usr/bin/env bash
# Jmg worker 冒烟测试。覆盖设计文档 §5 的 7 类用例。
# 用法：先启动 worker（见 README），再运行：bash tools/jmg-bridge/smoke.sh [port]
set -uo pipefail

PORT="${1:-18081}"
BASE="http://127.0.0.1:${PORT}"
PASS=0
FAIL=0
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# post <name> <json-body-string>：请求体为字符串，输出到 $TMP/<name>.json
post() {
  local name="$1" body="$2"
  printf '%s' "$body" > "$TMP/req-$name.json"
  curl -s --max-time 40 -X POST "$BASE/generate" \
    -H 'Content-Type: application/json' --data-binary @"$TMP/req-$name.json" \
    -o "$TMP/$name.json"
}

check_ok() {
  local name="$1" desc="$2" result
  result=$(python3 -c "
import json
try:
    d=json.load(open('$TMP/$name.json'))
    tl=len(d.get('text') or ''); bl=len(d.get('base64') or '')
    print('OK' if d.get('error') is None and (tl>0 or bl>0) else 'FAIL')
except Exception:
    print('FAIL')
")
  if [[ "$result" == "OK" ]]; then echo "[PASS] $desc"; PASS=$((PASS+1));
  else echo "[FAIL] $desc"; FAIL=$((FAIL+1)); fi
}

check_err() {
  local name="$1" desc="$2" result
  result=$(python3 -c "
import json
try:
    d=json.load(open('$TMP/$name.json'))
    print('OK' if d.get('error') else 'FAIL')
except Exception:
    print('FAIL')
")
  if [[ "$result" == "OK" ]]; then echo "[PASS] $desc"; PASS=$((PASS+1));
  else echo "[FAIL] $desc"; FAIL=$((FAIL+1)); fi
}

echo "=== Jmg worker 冒烟测试 (port=$PORT) ==="

echo "--- 0. health ---"
curl -s --max-time 5 "$BASE/health" -o "$TMP/health.json"
python3 -c "import json; d=json.load(open('$TMP/health.json')); assert d.get('status')=='ok'" \
  && { echo "[PASS] health 返回 ok"; PASS=$((PASS+1)); } \
  || { echo "[FAIL] health"; FAIL=$((FAIL+1)); }

echo "--- 1. 基线 Godzilla/Tomcat/Filter/BASE64 ---"
post base '{"toolType":"Godzilla","serverType":"Tomcat","shellType":"Filter","outputFormat":"BASE64","pass":"testpass","key":"testkey","urlPattern":"/shell","gadgetType":"JDK_AbstractTranslet"}'
check_ok base "基线生成返回非空载荷"

echo "--- 2. 8 种输出格式 ---"
for fmt in CLASS BCEL JSP JAR JAR_AGENT JS BASE64 BIGINTEGER; do
  post "fmt_$fmt" "{\"toolType\":\"Godzilla\",\"serverType\":\"Tomcat\",\"shellType\":\"Filter\",\"outputFormat\":\"$fmt\",\"gadgetType\":\"JDK_AbstractTranslet\",\"pass\":\"p\",\"key\":\"k\"}"
  check_ok "fmt_$fmt" "格式 $fmt 生成成功"
done

echo "--- 3. WFHandlerMethod 仅 Godzilla/SpringWebFlux ---"
post wf_ok '{"toolType":"Godzilla","serverType":"SpringWebFlux","shellType":"WFHandlerMethod","outputFormat":"BASE64","gadgetType":"JDK_AbstractTranslet"}'
check_ok wf_ok "Godzilla/SpringWebFlux/WFHandlerMethod 通过"
post wf_bad '{"toolType":"Behinder","serverType":"SpringWebFlux","shellType":"WFHandlerMethod","outputFormat":"BASE64"}'
check_err wf_bad "非 Godzilla 的 WFHandlerMethod 被拒绝"

echo "--- 4. Jakarta/Valve 矩阵 ---"
post jk_ok '{"toolType":"Godzilla","serverType":"Tomcat","shellType":"JakartaFilter","outputFormat":"BASE64","gadgetType":"JDK_AbstractTranslet"}'
check_ok jk_ok "Tomcat/JakartaFilter 通过"
post jk_bad '{"toolType":"Godzilla","serverType":"WebLogic","shellType":"JakartaFilter","outputFormat":"BASE64"}'
check_err jk_bad "WebLogic/JakartaFilter 被拒绝"
post valve_ok '{"toolType":"Godzilla","serverType":"Tomcat","shellType":"Valve","outputFormat":"BASE64","gadgetType":"NONE"}'
check_ok valve_ok "Tomcat/Valve 通过"
post valve_bad '{"toolType":"Godzilla","serverType":"WebLogic","shellType":"Valve","outputFormat":"BASE64"}'
check_err valve_bad "WebLogic/Valve 被拒绝"

echo "--- 5. 表达式封装 6 种 ---"
i=0
for enc in EL SpEL OGNL FreeMarker Velocity 'ScriptEngineManager(JS)'; do
  i=$((i+1))
  post "expr_$i" "{\"toolType\":\"Godzilla\",\"serverType\":\"Tomcat\",\"shellType\":\"Filter\",\"outputFormat\":\"BASE64\",\"gadgetType\":\"JDK_AbstractTranslet\",\"exprEncoder\":\"$enc\",\"pass\":\"p\",\"key\":\"k\"}"
  check_ok "expr_$i" "表达式封装 $enc 通过"
done

echo "--- 6. Custom 上传校验 ---"
if command -v javac >/dev/null 2>&1; then
  cat > "$TMP/SampleShell.java" <<'JAVA'
public class SampleShell {
    public static String pass = "test";
    public String getUrlPattern() { return "/*"; }
}
JAVA
  (cd "$TMP" && javac SampleShell.java >/dev/null 2>&1)
  B64=$(base64 < "$TMP/SampleShell.class" 2>/dev/null | tr -d '\n' || base64 -i "$TMP/SampleShell.class" | tr -d '\n')
  post custom_ok "{\"toolType\":\"Custom\",\"serverType\":\"Tomcat\",\"shellType\":\"Filter\",\"outputFormat\":\"BASE64\",\"customClassBase64\":\"$B64\"}"
  check_ok custom_ok "Custom 合法 class 生成成功"
  post custom_bad '{"toolType":"Custom","serverType":"Tomcat","shellType":"Filter","outputFormat":"BASE64","customClassBase64":"aGVsbG8="}'
  check_err custom_bad "Custom 非法魔数被拒绝"
else
  echo "[SKIP] 本机无 javac，跳过 Custom 用例"
fi

echo "--- 7. 10 并发不串扰 ---"
for i in $(seq 1 10); do
  printf '%s' "{\"toolType\":\"Godzilla\",\"serverType\":\"Tomcat\",\"shellType\":\"Filter\",\"outputFormat\":\"BASE64\",\"gadgetType\":\"JDK_AbstractTranslet\",\"pass\":\"pass$i\",\"key\":\"key$i\"}" > "$TMP/req-c$i.json"
  curl -s --max-time 40 -X POST "$BASE/generate" -H 'Content-Type: application/json' \
    --data-binary @"$TMP/req-c$i.json" -o "$TMP/conc$i.json" &
done
wait
python3 -c "
import json
ok=0
for i in range(1,11):
    try:
        d=json.load(open('$TMP/conc%d.json'%i))
        ci=d.get('connectionInfo') or {}
        if d.get('error') is None and ci.get('pass')=='pass%d'%i and ci.get('key')=='key%d'%i: ok+=1
    except Exception: pass
print('OK' if ok==10 else 'FAIL')
" | grep -q OK && { echo "[PASS] 10 并发无串扰"; PASS=$((PASS+1)); } || { echo "[FAIL] 10 并发"; FAIL=$((FAIL+1)); }

echo ""
echo "=== 结果: PASS=$PASS FAIL=$FAIL ==="
[[ "$FAIL" -eq 0 ]]
