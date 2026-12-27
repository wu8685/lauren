#!/bin/sh
# 端到端示例：方案阶段的设计审查（issue #45）。
# 演示：声明新增持久状态缺论证被点名阻塞；补齐后放行；
# 实现超出 design.scope 声明范围被点名阻塞；用 change revise 扩大声明范围处置。
# 示例把 red_gate 显式设为 off：这里隔离设计审查门禁，不重放 Red（shelf 示例已演示）。
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
BIN=${BIN:-$ROOT/dist/lauren}
if [ ! -x "$BIN" ]; then
  (cd "$ROOT" && go build -o "$BIN" ./cmd/lauren)
fi
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cp -a "$ROOT/examples/design-review/." "$TMP/"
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
    echo "design-review demo: 预期失败但成功了: $*" >&2
    exit 1
  fi
  case "$out" in
    *"$text"*) ;;
    *) echo "design-review demo: 失败但没有点名 $text: $out" >&2; exit 1 ;;
  esac
}

"$BIN" change create --goal "调整任务停止顺序"
"$BIN" change submit --artifact artifacts/demand.json
"$BIN" change advance

# 反例一：声明新增持久状态但缺复用分析，不能离开「制定方案」，错误点名缺项。
"$BIN" change submit --artifact artifacts/plan-gap.json
expect_fail_with "existing_responsibilities" "$BIN" change advance

# 正例：补齐既有职责论证后放行。
"$BIN" change submit --artifact artifacts/plan.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/impl.json

# 反例二：实现超出方案 design.scope 声明的范围（ops/ 不在 allow 里），
# 阻塞离开实现与自验并点名文件。
mkdir -p ops
echo "replicas: 2" > ops/job.yaml
expect_fail_with "ops/job.yaml" "$BIN" change advance
"$BIN" --json status | python3 -c '
import json, sys
dr = json.load(sys.stdin)["design_review"]
assert dr["mode"] == "required", dr
assert dr["scope_drift"] == ["ops/job.yaml"], dr'

# 处置：用 change revise --impact implementation 扩大声明范围。
# 修订走既有 generation 推进与证据失效，范围对照按新方案重新冻结基线。
"$BIN" change revise --stage 制定方案 --artifact artifacts/plan-wide.json \
  --reason "实现确认 ops/job.yaml 属于本次范围" \
  --impact implementation --trigger "停止顺序依赖 ops/job.yaml 的副本数"
"$BIN" --json status | python3 -c '
import json, sys
st = json.load(sys.stdin)
dr = st["design_review"]
assert not dr.get("scope_drift"), dr
assert st["generation"] >= 1, st'

# 走完剩余流程：修订后要重新提交实现产物（revision barrier），再检查、验收、复盘关闭。
"$BIN" change submit --artifact artifacts/impl.json
"$BIN" check --name unit
"$BIN" change advance
"$BIN" change submit --artifact artifacts/accept.json
"$BIN" change accept --what delivery --source human --reason "看过实现与检查" --scope demo
"$BIN" change advance
"$BIN" change submit --artifact artifacts/retro.json
"$BIN" change advance
"$BIN" --json status | python3 -c '
import json, sys
st = json.load(sys.stdin)
assert st["status"] == "closed", st'
echo "design-review demo: OK"
