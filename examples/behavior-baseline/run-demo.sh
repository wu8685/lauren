#!/bin/sh
# 端到端示例：实现前的存量行为基线与候选对照（issue #46）。
# 演示：缺基线阻塞 → 开发前基线 → 端口阻塞不算通过 → 默认取消行为保持 →
# 新策略行为改变如实记录 → 替换测试后旧对照失效 → 换约放行。
# 示例把 red_gate 显式设为 off：这里隔离行为基线门禁，不重放 Red（shelf 示例已演示）。
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
BIN=${BIN:-$ROOT/dist/lauren}
if [ ! -x "$BIN" ]; then
  (cd "$ROOT" && go build -o "$BIN" ./cmd/lauren)
fi
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cp -a "$ROOT/examples/behavior-baseline/." "$TMP/"
chmod +x "$TMP"/checks/*.sh "$TMP"/src/logic.sh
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
    echo "behavior-baseline demo: 预期失败但成功了: $*" >&2
    exit 1
  fi
  case "$out" in
    *"$text"*) ;;
    *) echo "behavior-baseline demo: 失败但没有点名 $text: $out" >&2; exit 1 ;;
  esac
}

"$BIN" change create --goal "新增取消策略，默认策略行为保持"
"$BIN" change submit --artifact artifacts/demand.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/plan.json

# 反例一：required 模式下必保行为缺基线，不能离开「制定方案」，错误点名补跑命令。
expect_fail_with "change baseline run --behavior default-cancel" "$BIN" change advance

# 开发前基线：在「制定方案」阶段记录，provenance 是 preimplementation。
"$BIN" change baseline run --behavior default-cancel
"$BIN" change baseline run --behavior new-policy-cancel
"$BIN" --json status | python3 -c '
import json, sys
bb = json.load(sys.stdin)["behavior_baseline"]
b = [x for x in bb["behaviors"] if x["id"] == "default-cancel"][0]
assert b["baseline"]["provenance"] == "preimplementation", b
assert b["baseline"]["result"] == "pass", b'

"$BIN" change advance
"$BIN" change submit --artifact artifacts/impl.json

# 反例二：两侧端口冲突。对照记 environment_blocked，不记通过，阻塞推进。
touch checks/env-blocked
set +e
"$BIN" change baseline compare --behavior default-cancel >/dev/null 2>&1
[ $? -ne 0 ] || { echo "behavior-baseline demo: 环境阻塞的对照不应成功" >&2; exit 1; }
set -e
expect_fail_with "environment_blocked" "$BIN" change advance
rm checks/env-blocked

# 新策略行为改变：候选对新策略用例失败，changed 行为如实记 regression，不设门禁。
printf 'new-policy-cancel fail xyz789\n' > checks/cases-new-policy.txt
"$BIN" check --name unit
"$BIN" change baseline compare
"$BIN" --json status | python3 -c '
import json, sys
bb = json.load(sys.stdin)["behavior_baseline"]
by_id = {b["id"]: b for b in bb["behaviors"]}
assert by_id["default-cancel"]["comparison"]["classification"] == "compatible", by_id["default-cancel"]
assert by_id["new-policy-cancel"]["comparison"]["classification"] == "regression", by_id["new-policy-cancel"]'

# 反例三：替换测试内容后旧对照失效（digest 变化），不得报兼容通过。
printf '# 取消行为测试内容 v2 重写\n' > tests/cases_test.sh
set +e
"$BIN" change baseline compare --behavior default-cancel >/dev/null 2>&1
[ $? -ne 0 ] || { echo "behavior-baseline demo: 测试替换后旧对照不应有效" >&2; exit 1; }
set -e
expect_fail_with "invalid" "$BIN" change advance

# 换约：提交新测试，用 --ref 对精确版本重跑基线（进入实现后只能 retrospective）。
git add .
git -c user.email=dev@example.com -c user.name=dev commit -qm "replace tests and add new policy"
HEAD_SHA=$(git rev-parse HEAD)
"$BIN" change baseline run --behavior default-cancel --ref "$HEAD_SHA"
"$BIN" --json status | python3 -c '
import json, sys
bb = json.load(sys.stdin)["behavior_baseline"]
b = [x for x in bb["behaviors"] if x["id"] == "default-cancel"][0]
assert b["baseline"]["provenance"] == "retrospective", b'
"$BIN" check --name unit
"$BIN" change baseline compare --behavior default-cancel
"$BIN" --json status | python3 -c '
import json, sys
bb = json.load(sys.stdin)["behavior_baseline"]
b = [x for x in bb["behaviors"] if x["id"] == "default-cancel"][0]
assert b["comparison"]["classification"] == "compatible", b'

# 走完剩余流程：验收、交付接受、复盘关闭。
"$BIN" change advance
"$BIN" change submit --artifact artifacts/accept.json
"$BIN" change accept --what delivery --source human --reason "看过实现、基线与对照" --scope demo
"$BIN" change advance
"$BIN" change submit --artifact artifacts/retro.json
"$BIN" change advance
"$BIN" --json status | python3 -c '
import json, sys
st = json.load(sys.stdin)
assert st["status"] == "closed", st'
echo "behavior-baseline demo: OK"
