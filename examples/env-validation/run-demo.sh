#!/bin/sh
# 端到端示例：真实集群发现 Replace 取消卡死，到修复后的环境复验。
# 证据是虚构的导入报告；Lauren 不执行部署，只校验结构化事实和绑定。
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
BIN=${BIN:-$ROOT/dist/lauren}
if [ ! -x "$BIN" ]; then
  (cd "$ROOT" && go build -o "$BIN" ./cmd/lauren)
fi
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
cp -a "$ROOT/examples/env-validation/." "$TMP/"
chmod +x "$TMP"/checks/*.sh
cd "$TMP"
git init -q -b main
git add .
git -c user.email=dev@example.com -c user.name=dev commit -qm init
DIGEST_A=$(printf 'a%.0s' $(seq 64))
DIGEST_B=$(printf 'b%.0s' $(seq 64))

"$BIN" change create --goal "Replace 取消不能永久全停"
"$BIN" change submit --artifact artifacts/demand.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/plan.json
"$BIN" change advance
"$BIN" change submit --artifact artifacts/impl.json
"$BIN" check --name unit
"$BIN" change advance
"$BIN" change submit --artifact artifacts/accept.json
"$BIN" check --name interact --environment integration
"$BIN" change accept --what delivery --source human --reason "看过失败路径" --scope "env-validation 示例"

# 本地功能测试和独立验收都过了，但没有真实环境证据不能离开验收。
if "$BIN" change advance 2>/dev/null; then
  echo "env-validation demo: 缺环境证据不应放行" >&2
  exit 1
fi

# QA 在 sa128-sqa 发现：Replace 在 stopping 中被取消，工作负载永久全停。
mkdir -p .lauren/reports
cat > .lauren/reports/raw-fail.log <<'LOG'
$ kubectl delete ips cart --cascade=background
inplaceset.apps/cart delete requested
$ kubectl get pods -l app=cart
NAME      READY   STATUS     RESTARTS   AGE
cart-0    0/1     NotReady   0          12m
cart-1    0/1     NotReady   0          12m
观察 12 分钟无恢复：取消 replace 后所有副本停在 NotReady。
LOG
cat > .lauren/reports/replace-cancel-fail.json <<EOF
{
  "environment": "integration",
  "cluster": "sa128-sqa",
  "namespace": "cafe-qa",
  "object_kind": "InPlaceSet",
  "object_name": "cart",
  "executor": "qa-bot",
  "candidate_head": "$(git rev-parse HEAD)",
  "workload": {"image_digest": "sha256:$DIGEST_A", "rollout_version": "cart-a1", "ready": false},
  "scenario": "replace-cancel-during-stopping",
  "acceptance_ids": ["click"],
  "actions": ["kubectl apply -f ips.yaml", "kubectl delete ips cart --cascade=background"],
  "observations": ["取消后所有 pod 停在 NotReady，12 分钟无恢复"],
  "unverified": ["并发取消未覆盖"],
  "report": ".lauren/reports/raw-fail.log",
  "result": "fail",
  "cleanup": "completed",
  "temp_resources": ["ips/cart"],
  "note": "Replace 取消导致永久全停"
}
EOF
"$BIN" change env record --file .lauren/reports/replace-cancel-fail.json --source external
FAIL_ID=$("$BIN" --json status | python3 -c 'import json,sys; print(json.load(sys.stdin)["env_evidence"][0]["id"])')

# 失败原因可查询，问题进公共库但还没验证修复。
if "$BIN" change advance 2>&1 | grep -q 永久全停; then :; else
  echo "env-validation demo: 失败原因应可查询" >&2
  exit 1
fi
python3 - "$TMP" <<'PY'
import json, pathlib, sys
root = pathlib.Path(sys.argv[1])
files = list((root / ".lauren" / "problems").glob("*.json"))
assert len(files) == 1, files
pb = json.loads(files[0].read_text())
assert pb["verified_fixed"] is False and pb["fail_env"], pb
PY

# 修复候选：代码变了，旧环境证据随之失效，不能继续满足当前验收。
printf 'fixed logic: cancel keeps old replicas until new ones are Ready\n' > app/logic.txt
git add app/logic.txt
git -c user.email=dev@example.com -c user.name=dev commit -qm fix
"$BIN" --json status | python3 -c 'import json,sys; ev=json.load(sys.stdin)["env_evidence"][0]; assert ev["effective_status"]=="stale", ev'
"$BIN" check --name unit
"$BIN" check --name interact --environment integration
"$BIN" change accept --what delivery --source human --reason "修复后重新看过" --scope "env-validation 示例"

# 修复后同场景复验：新镜像 digest，用 fix_of 引用失败证据。
cat > .lauren/reports/raw-pass.log <<'LOG'
$ kubectl delete ips cart --cascade=background
inplaceset.apps/cart delete requested
$ kubectl get pods -l app=cart
NAME      READY   STATUS    RESTARTS   AGE
cart-0    1/1     Running   0          40s
cart-1    1/1     Running   0          40s
取消后旧副本保留到新副本 Ready，服务无中断。
LOG
cat > .lauren/reports/replace-cancel-pass.json <<EOF
{
  "environment": "integration",
  "cluster": "sa128-sqa",
  "namespace": "cafe-qa",
  "object_kind": "InPlaceSet",
  "object_name": "cart",
  "executor": "qa-bot",
  "candidate_head": "$(git rev-parse HEAD)",
  "workload": {"image_digest": "sha256:$DIGEST_B", "rollout_version": "cart-b2", "ready": true},
  "scenario": "replace-cancel-during-stopping",
  "acceptance_ids": ["click"],
  "actions": ["kubectl apply -f ips.yaml", "kubectl delete ips cart --cascade=background"],
  "observations": ["取消后旧副本保留到新副本 Ready，读回 ready=true，rollout=cart-b2"],
  "report": ".lauren/reports/raw-pass.log",
  "result": "pass",
  "cleanup": "completed",
  "temp_resources": ["ips/cart"],
  "fix_of": "$FAIL_ID"
}
EOF
"$BIN" change env record --file .lauren/reports/replace-cancel-pass.json --source external

# 复验通过：问题标成已验证修复，验收放行进入复盘。
"$BIN" --json status | python3 -c 'import json,sys; pb=json.load(sys.stdin)["problems"][0]; assert pb["verified_fixed"] is True, pb'
"$BIN" change advance
PID=$("$BIN" --json status | python3 -c 'import json,sys; print(json.load(sys.stdin)["problems"][0]["id"])')
"$BIN" change problem dispose --problem "$PID" --disposition implemented --reason "复验通过，防御已进检查与问题库"
# 复盘还要回答根因和逃逸点：为什么实现自验和首轮 QA 没有发现。
"$BIN" change problem analyze --problem "$PID" \
  --root-cause "取消后旧副本提前回收" \
  --escape environment_diff \
  --escape-why "自验矩阵只跑本地，没有真实集群里 Stopping 中删除的场景"
"$BIN" change submit --artifact artifacts/retro.json
"$BIN" change advance
"$BIN" status
