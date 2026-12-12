#!/bin/sh
# 端到端示例：从真实集群发现的 Replace 取消缺陷，到需求矩阵新增项、行为 Red、
# 修复 Green、独立复验、改进资产验证，再到下一个相似变更检索到这段历史。
# 这个示例显式写 red_gate: off，聚焦缺陷复盘反馈环；Red 门禁本身的演示在 examples/shelf。
# promote_threshold 写成 1，让第一次出现就演示晋升；项目里默认是 2，一次出现不晋升。
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
BIN=${BIN:-$ROOT/dist/lauren}
if [ ! -x "$BIN" ]; then
  (cd "$ROOT" && go build -o "$BIN" ./cmd/lauren)
fi
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cp -a "$ROOT/examples/defect-loop/." "$TMP/"
chmod +x "$TMP"/checks/*.sh "$TMP"/app/logic.sh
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
    echo "defect-loop demo: 预期失败但成功了: $*" >&2
    exit 1
  fi
  case "$out" in
    *"$text"*) ;;
    *) echo "defect-loop demo: 失败但没有点名 $text: $out" >&2; exit 1 ;;
  esac
}

# 一次普通变更：初版实现通过了自验和验收。
"$BIN" change create --goal "支持 Replace 操作的取消语义"
"$BIN" change submit --artifact artifacts/demand.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/plan.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/impl.json
"$BIN" check --name unit
"$BIN" change advance
"$BIN" change submit --artifact artifacts/accept.json
"$BIN" check --name interact --environment integration
"$BIN" change accept --what delivery --source human --reason "对照验收条件看过" --scope "defect-loop 示例"
"$BIN" change advance

# 复盘：真实集群 QA 报告了取消卡死。记录缺陷，关联发现来源和原始报告，
# target-check 指向已有但一直没被引用的 cancel-replace；阈值 1，立即晋升为需求矩阵新增项。
"$BIN" change problem add --title "Replace 取消后资源永久卡死" --layer interaction \
  --symptom "取消后资源无 owner 卡死" --source cluster_qa --report "cluster-qa-2026-11-30" \
  --target-check cancel-replace --disposition implemented --reason "已修复并补检查" --scope project
PID=$("$BIN" --json status | python3 -c 'import json,sys; print(json.load(sys.stdin)["problems"][0]["id"])')
python3 - "$TMP" <<'PY'
import json, pathlib, sys
root = pathlib.Path(sys.argv[1])
pb = json.loads(next((root / ".lauren" / "problems").glob("*.json")).read_text())
assert pb["count"] == 1 and pb["status"] == "promoted", pb
assert pb["promoted_check"] == "cancel-replace" and pb["promoted_requirement"].startswith("req-"), pb
assert pb["source"] == "cluster_qa" and pb["report"] == "cluster-qa-2026-11-30", pb
proj = json.loads((root / "lauren.project.json").read_text())
req = [r for r in proj["requirements"] if r["id"] == pb["promoted_requirement"]]
assert req and req[0]["check"] == "cancel-replace" and req[0]["required"], proj
PY

# 没有“根因 + 逃逸点 + 为何漏过”的复盘不能关闭。
"$BIN" change submit --artifact artifacts/retro.json
expect_fail_with 逃逸点 "$BIN" change advance
"$BIN" change problem analyze --problem "$PID" \
  --root-cause "取消路径没有继续驱动停止状态机" \
  --escape qa_coverage \
  --escape-why "实现自验矩阵和首轮独立 QA 都只覆盖实现方提供的用例，没有取消中删除的场景"

# 新反例在修复前必须真实失败（行为 Red），并且绑在当时的环境里。
set +e
"$BIN" check --name cancel-replace --environment integration
code=$?
set -e
if [ "$code" -ne 4 ]; then
  echo "defect-loop demo: 反例在修复前应失败，退出码是 $code" >&2
  exit 1
fi
# 修复：状态机补上取消后的收敛分支。
printf 'cancel-continue\n' >> app/logic.sh
"$BIN" check --name cancel-replace --environment integration

# 修复 Green 之后才能标 verified_fixed；verify 同时把确定性改进标成已验证。
"$BIN" change problem verify --problem "$PID" --check cancel-replace
"$BIN" --json status | python3 -c '
import json, sys
pb = json.load(sys.stdin)["problems"][0]
assert pb["verified_fixed"] is True and pb["fail_run"] and pb["pass_run"], pb
'

# 可复用经验沉淀成两类资产：确定性检查（有强制力，已被 fail→pass 证据验证），
# 和 QA 提示清单（不具强制力，要等后续变更应用才算验证）。
"$BIN" change problem improve --problem "$PID" --kind check --target cancel-replace
"$BIN" change problem improve --problem "$PID" --kind qa_checklist --target "取消类操作 QA 复核单" \
  --note "独立 QA 必须逐项回答取消路径，不复述实现方矩阵"
"$BIN" --json status | python3 -c '
import json, sys
imps = {i["target"]: i for i in json.load(sys.stdin)["problems"][0]["improvements"]}
assert imps["cancel-replace"]["enforced"] is True and imps["cancel-replace"]["verified"] is True, imps
assert imps["取消类操作 QA 复核单"]["enforced"] is False and imps["取消类操作 QA 复核单"]["verified"] is False, imps
'

# 独立复验：针对晋升出的要求提交一份来源为 external 的 QA 报告。来源只是声明，不会被标成已验证。
REQ=$("$BIN" --json status | python3 -c 'import json,sys; print(json.load(sys.stdin)["problems"][0]["promoted_requirement"])')
mkdir -p .lauren/reports
printf '取消场景逐项复验：通过\n' > .lauren/reports/cancel-qa.md
"$BIN" change report submit --requirement "$REQ" --file .lauren/reports/cancel-qa.md --source external --environment integration
"$BIN" change advance
"$BIN" --json status | python3 -c '
import json, sys
m = json.load(sys.stdin)
assert m["status"] == "closed", m["status"]
'

# 问题库可以检索：次数、关联变更、晋升和验证状态分别记录。
"$BIN" --json problems search 取消 | python3 -c '
import json, sys
hits = json.load(sys.stdin)["problems"]
assert len(hits) == 1, hits
pb = hits[0]
assert pb["count"] == 1 and pb["status"] == "promoted" and pb["verified_fixed"] is True, pb
assert pb["escape_point"] == "qa_coverage" and len(pb["changes"]) == 1, pb
'

# 下一个相似变更：创建时就呈现这段历史，提示类改进被应用后才算验证。
"$BIN" --json change create --goal "再次修改 Replace 取消路径" | python3 -c '
import json, sys
m = json.load(sys.stdin)
rel = m.get("related_problems") or []
assert len(rel) == 1 and rel[0]["escape_point"] == "qa_coverage", m
'
IMP=$("$BIN" --json problems list | python3 -c '
import json, sys
pb = json.load(sys.stdin)["problems"][0]
print([i["id"] for i in pb["improvements"] if i["kind"] == "qa_checklist"][0])
')
"$BIN" change problem apply --problem "$PID" --improvement "$IMP"
"$BIN" --json problems list | python3 -c '
import json, sys
pb = json.load(sys.stdin)["problems"][0]
imp = [i for i in pb["improvements"] if i["kind"] == "qa_checklist"][0]
assert imp["verified"] is True and len(imp["applied_to"]) == 1, imp
'
echo "defect-loop demo: 完整链路通过"
