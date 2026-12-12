#!/bin/sh
# 端到端示例：31 个测试全部通过，仍因 Replace 取消的验收条件未覆盖而不能交付；
# 补上反例检查和逐项 QA 之后才放行。
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
BIN=${BIN:-$ROOT/dist/lauren}
if [ ! -x "$BIN" ]; then
  (cd "$ROOT" && go build -o "$BIN" ./cmd/lauren)
fi
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cp -a "$ROOT/examples/ac-coverage/." "$TMP/"
chmod +x "$TMP"/checks/*.sh
cd "$TMP"
git init -q -b main
git add .
git -c user.email=dev@example.com -c user.name=dev commit -qm init

expect_fail_with() {
  # expect_fail_with <文本> <命令...>：命令必须失败，且错误里要点名这段文本。
  text=$1; shift
  set +e
  out=$("$@" 2>&1)
  code=$?
  set -e
  if [ "$code" -eq 0 ]; then
    echo "ac-coverage demo: 预期失败但成功了: $*" >&2
    exit 1
  fi
  case "$out" in
    *"$text"*) ;;
    *) echo "ac-coverage demo: 失败但没有点名 $text: $out" >&2; exit 1 ;;
  esac
}

# 这份示例显式写 red_gate: off，聚焦验收条件覆盖；Red 门禁的演示在 examples/shelf。
"$BIN" change create --goal "中断与接管行为可追踪"
"$BIN" change submit --artifact artifacts/demand.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/plan.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/impl.json
"$BIN" check --name unit
"$BIN" change advance
"$BIN" change submit --artifact artifacts/accept.json
"$BIN" check --name matrix --environment integration

# 31 个用例全绿、矩阵也过，但 AC-CANCEL-REPLACE 没有行为证据：交付门禁和显式接受都失败。
"$BIN" --json status | python3 -c '
import json, sys
m = json.load(sys.stdin)
cov = {v["id"]: v for v in m["ac_coverage"]}
unit = [c for c in m["checks"] if c["name"] == "unit"][0]
assert unit["executed"] == 31 and unit["effective_status"] == "pass", unit
assert cov["AC-CANCEL-REPLACE"]["state"] == "not_executed", cov["AC-CANCEL-REPLACE"]
assert cov["AC-TAKEOVER-DELETE"]["state"] == "verified", cov["AC-TAKEOVER-DELETE"]
assert cov["AC-OFFLINE-HOLD"]["state"] == "qa_missing", cov["AC-OFFLINE-HOLD"]
assert cov["AC-CANCEL-REPLACE"]["invariants"] == ["INV-OWNER"], cov["AC-CANCEL-REPLACE"]
assert not m["facts"]["ac_coverage_met"]
'
expect_fail_with AC-CANCEL-REPLACE "$BIN" change advance
expect_fail_with AC-CANCEL-REPLACE "$BIN" change accept --what delivery --source human --reason "看过" --scope "示例"
"$BIN" --json next | python3 -c '
import json, sys
n = json.load(sys.stdin)["next"]
assert any("AC-CANCEL-REPLACE" in x for x in n), n
'

# 补上反例检查：行为证据就位，但还缺逐项的独立 QA。
"$BIN" check --name cancel-replace --environment integration
"$BIN" --json status | python3 -c '
import json, sys
cov = {v["id"]: v for v in json.load(sys.stdin)["ac_coverage"]}
st = cov["AC-CANCEL-REPLACE"]
assert st["state"] == "qa_missing", st
assert st["evidence"]["check"] == "cancel-replace" and st["evidence"]["run"], st
'
expect_fail_with AC-CANCEL-REPLACE "$BIN" change advance

# QA 只复述实现方矩阵、没回答 AC-CANCEL-REPLACE：不算完整验收。
mkdir -p .lauren/reports
echo "QA 逐项验证记录" > .lauren/reports/qa.md
"$BIN" change report submit --requirement pod-ops --file .lauren/reports/qa.md \
  --source external --environment integration \
  --ac AC-TAKEOVER-DELETE --ac AC-RESTART-RECOVERY --ac AC-OFFLINE-HOLD
expect_fail_with AC-CANCEL-REPLACE "$BIN" change advance

# QA 补齐逐项结论并单列自主新增的场景，然后人显式接受，门禁放行。
"$BIN" change report submit --requirement pod-ops --file .lauren/reports/qa.md \
  --source external --environment integration \
  --ac AC-TAKEOVER-DELETE --ac AC-RESTART-RECOVERY --ac AC-OFFLINE-HOLD --ac AC-CANCEL-REPLACE \
  --added "Stopped 阶段并发两次 Delete 的接管顺序"
"$BIN" change accept --what delivery --source human --reason "四条验收条件的行为证据和独立 QA 都看过" --scope "ac-coverage 示例"
"$BIN" change advance
"$BIN" change submit --artifact artifacts/retro.json
"$BIN" change advance
"$BIN" --json status | python3 -c '
import json, sys
m = json.load(sys.stdin)
assert m["status"] == "closed", m["status"]
assert m["facts"]["ac_coverage_met"], m["facts"]
cov = {v["id"]: v for v in m["ac_coverage"]}
assert all(v["state"] == "verified" for v in cov.values()), cov
'
"$BIN" status
echo "ac-coverage demo: OK"
