package core

import (
	"encoding/json"
	"os"

	"path/filepath"
	"strings"
	"testing"
)

// baselineProjectJSON 是带 behavior_baseline 配置的最小项目夹具。
// mode 为空字符串表示不写 behavior_baseline 字段（不启用，兼容路径）。
// red_gate 显式 off：这些夹具隔离行为基线门禁，不重放 Red（与 designProjectJSON 同理）。
func baselineProjectJSON(mode string) string {
	cfg := `{
  "schema": 1,
  "environments": ["development"],
  "defaults": {
    "environment": "development",
    "release_stage": "excluded",
    "artifact_level": "standard",
    "integration_branch": "main",
    "red_gate": "off"
  },
  "checks": [
    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true, "environments": ["development"]}
  ],
  "requirements": [
    {"id": "cancel", "claim": "取消语义可追踪", "min_layer": "unit", "required": true, "check": "unit",
     "acs": [{"id": "AC-CANCEL-DEFAULT", "behavior": "默认策略中途取消后资源收敛"}]}
  ]`
	if mode != "" {
		cfg += `,
  "behavior_baseline": {"mode": "` + mode + `"}`
	}
	return cfg + `}`
}

// 数据驱动的检查脚本：契约、测试文件清单和用例结果全部来自文件，
// 测试在基线与候选之间改写这些文件来模拟行为变化。
const baselineUnitSh = `#!/bin/sh
if [ -f checks/env-blocked ]; then
  echo "lauren-contract selector=$(cat checks/selector.txt)"
  while read -r f; do echo "lauren-test-file $f"; done < checks/test-files.txt
  echo "lauren-class classification=environment_blocked"
  echo "bind: port 8080 already in use"
  exit 75
fi
echo "lauren-contract selector=$(cat checks/selector.txt)"
while read -r f; do echo "lauren-test-file $f"; done < checks/test-files.txt
# 套件自身的退出码与逐用例结果分开：已知失败的套件仍可退出 0，
# 逐用例事实由 lauren-case 行承载（历史失败场景靠这个区分）。
while IFS=' ' read -r id st sig; do
  [ -z "$id" ] && continue
  if [ -n "$sig" ]; then
    echo "lauren-case id=$id status=$st signature=$sig"
  else
    echo "lauren-case id=$id status=$st"
  fi
done < checks/cases.txt
exit 0
`

// baselineFiles 写最小夹具：两个默认通过的用例，selector 与行为的 selector 一致。
func baselineFiles(t *testing.T, dir, mode string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), baselineProjectJSON(mode))
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), baselineUnitSh)
	writeFile(t, filepath.Join(dir, "checks", "selector.txt"), "cancel/default\n")
	writeFile(t, filepath.Join(dir, "checks", "test-files.txt"), "tests/cases_test.sh\n")
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid pass\ntakeover pass\n")
	writeFile(t, filepath.Join(dir, "tests", "cases_test.sh"), "# fake test content v1\n")
	writeFile(t, filepath.Join(dir, "src", "logic.txt"), "v1\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"调整取消策略","acceptance":["取消后资源收敛"],"baseline":"存量默认策略"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"实现完成"}`)
}

// writeCompatPlan 写方案产物。compat 是原样嵌入的 JSON 片段，空字符串表示不带 compat 段。
func writeCompatPlan(t *testing.T, dir, name, compat string) {
	t.Helper()
	body := `{"approach":"在既有 reconcile 增加策略分支","risks":"只影响取消路径","prechecks":["unit"]`
	if compat != "" {
		body += `,"compat":` + compat
	}
	body += `}`
	writeFile(t, filepath.Join(dir, "artifacts", name), body)
}

const (
	compatMustPreserve = `{"behaviors":[{"id":"default-cancel","disposition":"must_preserve","check":"unit","selector":"cancel/default","acs":["AC-CANCEL-DEFAULT"]}]}`
	compatChangedOnly  = `{"behaviors":[{"id":"new-policy-cancel","disposition":"changed","check":"unit","selector":"cancel/default"}]}`
)

// walkBaselineToPlan 建变更并走到「制定方案」。
func walkBaselineToPlan(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "调整取消策略")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
}

// walkBaselineToBuild 提交带 compat 的方案并推进到「实现与自验」。
// 调用前必须已满足必保行为的基线门禁（如 required 模式下先 baseline run）。
func walkBaselineToBuild(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
}

// bbBehavior 从命令 JSON 输出的 behavior_baseline 视图取指定行为的条目。
func bbBehavior(t *testing.T, m map[string]any, id string) map[string]any {
	t.Helper()
	bb, ok := m["behavior_baseline"].(map[string]any)
	if !ok {
		t.Fatalf("输出缺少 behavior_baseline 视图: %v", m)
	}
	list, _ := bb["behaviors"].([]any)
	for _, e := range list {
		em, _ := e.(map[string]any)
		if em["id"] == id {
			return em
		}
	}
	t.Fatalf("behavior_baseline 视图里没有行为 %s: %v", id, bb)
	return nil
}

func changeJSON(t *testing.T, dir string) map[string]any {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, ".lauren", "runtime", "changes"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, ".lauren", "runtime", "changes", e.Name(), "state.json"))
		if err != nil {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err == nil {
			return m
		}
	}
	t.Fatal("找不到变更 JSON")
	return nil
}

// Red 1：required 模式下声明 must_preserve 却没有有效基线，不能离开「制定方案」，
// 错误点名行为与补跑命令；changed / known_defect 不强制基线。
func TestBaselineRequiredBlocksMissingBaseline(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)

	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	_, m, errb := runAt(t, dir, "change", "advance")
	msg := errText(m, errb)
	if !strings.Contains(msg, "default-cancel") || !strings.Contains(msg, "change baseline run") {
		t.Fatalf("缺基线应被点名并阻塞: %s", msg)
	}

	// 只有 changed / known_defect 行为的方案不强制基线。
	writeCompatPlan(t, dir, "plan2.json", `{"behaviors":[
		{"id":"new-policy-cancel","disposition":"changed","check":"unit","selector":"cancel/default"},
		{"id":"legacy-timeout","disposition":"known_defect","check":"unit","selector":"cancel/default"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan2.json")
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("changed/known_defect 不应强制基线: %v", m["stage"])
	}
}

// Red 2：基线过、候选败（regression）于必保行为，不能离开「实现与自验」。
func TestBaselineRegressionBlocks(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	// 候选改变默认取消行为：一个用例转失败。
	writeFile(t, filepath.Join(dir, "src", "logic.txt"), "v2\n")
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail abc123\ntakeover pass\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("regression 对照应返回 ExitCheck，得到 %d: %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "regression" {
		t.Fatalf("应分类为 regression: %v", cmp)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	msg := errText(m, errb)
	if !strings.Contains(msg, "default-cancel") || !strings.Contains(msg, "regression") {
		t.Fatalf("必保行为回归应被点名并阻塞: %s", msg)
	}
}

// Red 3：选择器改变后对照无效，不得报兼容通过。
func TestBaselineSelectorChangeInvalid(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	writeFile(t, filepath.Join(dir, "checks", "selector.txt"), "cancel/other\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("契约失效应返回 ExitCheck，得到 %d: %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "invalid" {
		t.Fatalf("选择器改变应判 invalid: %v", cmp)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("契约失效应阻塞推进: %s", msg)
	}
}

// Red 4a：基线用例在候选缺失，对照无效。
func TestBaselineMissingCaseInvalid(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid pass\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("用例缺失应返回 ExitCheck，得到 %d: %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "invalid" {
		t.Fatalf("用例缺失应判 invalid: %v", cmp)
	}
}

// Red 4b：候选全 skip 不得报兼容通过。
func TestBaselineAllSkipCandidateInvalid(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid skip\ntakeover skip\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("全 skip 应返回 ExitCheck，得到 %d: %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "invalid" {
		t.Fatalf("全 skip 应判 invalid: %v", cmp)
	}
}

// Red 4c：全 skip 的基线不能充当必保行为的有效基线。
func TestBaselineAllSkipBaselineNotValid(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid skip\ntakeover skip\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "all skip")
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	code, m, _ := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel")
	if code != ExitOK {
		t.Fatalf("全 skip 基线运行本身应被记录: code=%d %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	bl, _ := b["baseline"].(map[string]any)
	if bl["result"] != "all_skipped" {
		t.Fatalf("全 skip 基线应记 all_skipped: %v", bl)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("全 skip 基线不应满足必保门禁: %s", msg)
	}
}

// Red 5：两侧异因失败（签名不等）自动判据不足，未人工判断前阻塞；
// judge 不带 --owner-confirmed 被拒绝。
func TestBaselineDivergentNeedsJudgment(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail aaa\ntakeover pass\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "baseline fails")
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	// 同名用例仍失败，但失败签名不同：异因失败。
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail bbb\ntakeover pass\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("异因失败应返回 ExitCheck，得到 %d: %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "unclassified_divergent_failure" {
		t.Fatalf("签名不等应判 unclassified_divergent_failure: %v", cmp)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("异因失败未判断前应阻塞: %s", msg)
	}
	// agent 不得自行加 --owner-confirmed：缺参数被拒绝。
	if code, _, _ := runAt(t, dir, "change", "baseline", "judge", "--behavior", "default-cancel", "--verdict", "historical", "--reason", "同一根因"); code == ExitOK {
		t.Fatal("judge 缺 --owner-confirmed 不应成功")
	}
}

// Red 6：进入实现与自验后，不带 --ref 的基线运行被拒绝并指向 --ref，
// 事后不能伪造开发前记录。
func TestBaselineNoPreimplementationAfterBuild(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "advisory")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	walkBaselineToBuild(t, dir)

	_, m, errb := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel")
	msg := errText(m, errb)
	if !strings.Contains(msg, "--ref") {
		t.Fatalf("进入实现后不带 --ref 应被拒并指向 --ref: %s", msg)
	}
	ch := changeJSON(t, dir)
	if baselines, _ := ch["baselines"].([]any); len(baselines) != 0 {
		t.Fatalf("被拒绝的运行不应留下基线记录: %v", baselines)
	}
}

// Green 7：默认取消行为保持——基线过、候选过，compatible 放行（issue 复盘案例的正向形态）。
func TestBaselineCompatiblePasses(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	m := must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	b := bbBehavior(t, m, "default-cancel")
	bl, _ := b["baseline"].(map[string]any)
	if bl["provenance"] != "preimplementation" || bl["result"] != "pass" {
		t.Fatalf("开发前基线应记 preimplementation/pass: %v", bl)
	}
	if bl["baseline_sha"] != gitSHA(t, dir) {
		t.Fatalf("基线 SHA 应记录当时 HEAD: %v", bl)
	}
	walkBaselineToBuild(t, dir)

	// 新增策略的候选改动：默认用例保持通过。
	writeFile(t, filepath.Join(dir, "src", "logic.txt"), "v2 with new policy\n")
	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b = bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "compatible" {
		t.Fatalf("两侧同过应判 compatible: %v", cmp)
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("compatible 应放行到验收与交付: %v", m["stage"])
	}
}

// Green 8：新策略行为声明 changed，候选行为改变只留对照记录，不设门禁。
func TestBaselineChangedDispositionRecorded(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatChangedOnly)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "new-policy-cancel")
	walkBaselineToBuild(t, dir)

	// 新策略取消语义明确改变：候选失败是预期内的。
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail abc\ntakeover pass\n")
	must(t, dir, ExitOK, "check", "--name", "unit")
	m := must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "new-policy-cancel")
	b := bbBehavior(t, m, "new-policy-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "regression" {
		t.Fatalf("changed 行为的对照应如实记 regression: %v", cmp)
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("changed 行为不设门禁: %v", m["stage"])
	}
}

// Green 9 / AC4：两侧端口冲突——environment_blocked 不记通过、原因可追；
// 阻塞解除后重跑转 compatible。
func TestBaselineEnvironmentBlockedBothSides(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	// 端口被占：基线无法运行，记 environment_blocked，不记通过，不满足必保门禁。
	writeFile(t, filepath.Join(dir, "checks", "env-blocked"), "")
	code, m, _ := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel")
	if code != ExitBlocked {
		t.Fatalf("环境阻塞的运行应返回 ExitBlocked，得到 %d: %v", code, m)
	}
	b := bbBehavior(t, m, "default-cancel")
	bl, _ := b["baseline"].(map[string]any)
	if bl["result"] != "environment_blocked" {
		t.Fatalf("环境阻塞应记 environment_blocked: %v", bl)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("环境阻塞的基线不应满足必保门禁: %s", msg)
	}

	// 端口释放：重跑基线通过，推进到实现。
	if err := os.Remove(filepath.Join(dir, "checks", "env-blocked")); err != nil {
		t.Fatal(err)
	}
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	// 候选侧端口冲突：对照记 environment_blocked，不记通过，阻塞推进。
	writeFile(t, filepath.Join(dir, "checks", "env-blocked"), "")
	code, m, _ = runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("环境阻塞的对照应返回 ExitCheck，得到 %d: %v", code, m)
	}
	b = bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "environment_blocked" {
		t.Fatalf("候选侧环境阻塞应判 environment_blocked: %v", cmp)
	}
	_, m, errb = runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "environment_blocked") {
		t.Fatalf("环境阻塞应阻塞推进并说明原因: %s", msg)
	}

	// 阻塞解除后重跑转 compatible。
	if err := os.Remove(filepath.Join(dir, "checks", "env-blocked")); err != nil {
		t.Fatal(err)
	}
	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b = bbBehavior(t, m, "default-cancel")
	cmp, _ = b["comparison"].(map[string]any)
	if cmp["classification"] != "compatible" {
		t.Fatalf("解除阻塞后重跑应转 compatible: %v", cmp)
	}
	must(t, dir, ExitOK, "change", "advance")
}

// Green 10：接手已有代码——用 --ref 对精确旧版本补跑，标 retrospective，
// 不伪造开发前记录；开发者工作区 HEAD 与未提交改动全程不动。
func TestBaselineRetrospectiveRef(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "advisory")
	gitInit(t, dir)
	v1 := gitSHA(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	walkBaselineToBuild(t, dir)

	// 未提交的候选改动留在开发者工作区。
	writeFile(t, filepath.Join(dir, "src", "logic.txt"), "v2 uncommitted\n")
	m := must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel", "--ref", v1)
	b := bbBehavior(t, m, "default-cancel")
	bl, _ := b["baseline"].(map[string]any)
	if bl["provenance"] != "retrospective" {
		t.Fatalf("--ref 补跑必须标 retrospective: %v", bl)
	}
	if bl["recorded_stage"] != StageBuild {
		t.Fatalf("应记录补跑时所处阶段: %v", bl)
	}
	if bl["baseline_sha"] != v1 {
		t.Fatalf("基线 SHA 应是 --ref 的精确旧版本: %v", bl)
	}
	// 开发者工作区未被 reset/checkout。
	if got := gitSHA(t, dir); got != v1 {
		t.Fatalf("开发者工作区 HEAD 被动过: %s", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "src", "logic.txt")); err != nil || string(b) != "v2 uncommitted\n" {
		t.Fatalf("未提交改动被触碰: %v %v", b, err)
	}
	// 隔离检出保留在 runtime 下。
	matches, _ := filepath.Glob(filepath.Join(dir, ".lauren", "runtime", "baseline-*"))
	if len(matches) == 0 {
		t.Fatal("隔离检出应保留在 .lauren/runtime/baseline-*")
	}

	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b = bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "compatible" {
		t.Fatalf("事后对照满足必保门禁: %v", cmp)
	}
	must(t, dir, ExitOK, "change", "advance")
}

// 另补：--ref 无法解析时运行失败并说明原因，不产出基线。
func TestBaselineRefUnresolvable(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "advisory")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	walkBaselineToBuild(t, dir)

	_, m, errb := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel", "--ref", "0000000000000000000000000000000000000000")
	if msg := errText(m, errb); !strings.Contains(msg, "0000000") {
		t.Fatalf("无法解析的 --ref 应失败并说明原因: %s", msg)
	}
	ch := changeJSON(t, dir)
	if baselines, _ := ch["baselines"].([]any); len(baselines) != 0 {
		t.Fatalf("失败的补跑不应留下基线记录: %v", baselines)
	}
}

// Green 11：两侧同因失败（签名相等）是历史问题，不阻塞必保行为。
func TestBaselineHistoricalSameSignature(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail abc123\ntakeover pass\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "historical failure")
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	// 候选失败签名与基线一致：同一历史失败。
	writeFile(t, filepath.Join(dir, "src", "logic.txt"), "v2\n")
	must(t, dir, ExitOK, "check", "--name", "unit")
	m := must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "historical_same_signature" {
		t.Fatalf("签名相等应判 historical_same_signature: %v", cmp)
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("历史失败不应阻塞: %v", m["stage"])
	}
}

// Green 12：异因失败经 owner 确认的人工判断放行；之后修订方案推进 generation，
// 判断与对照一起失效，必须重新对照。
func TestBaselineJudgeThenReviseInvalidates(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail aaa\ntakeover pass\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "baseline fails")
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail bbb\ntakeover pass\n")
	must(t, dir, ExitOK, "check", "--name", "unit")
	code, _, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("异因失败应返回 ExitCheck: %d", code)
	}
	must(t, dir, ExitOK, "change", "baseline", "judge", "--behavior", "default-cancel",
		"--verdict", "historical", "--reason", "失败都源于同一个已记录的取消竞态，签名差异是日志噪声", "--owner-confirmed")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("人工判断后应放行: %v", m["stage"])
	}

	// 修订方案（非纯文案）：generation 推进，判断与对照失效，回到实现与自验后必须重新对照。
	writeCompatPlan(t, dir, "plan-v2.json", `{"behaviors":[{"id":"default-cancel","disposition":"must_preserve","check":"unit","selector":"cancel/default","acs":["AC-CANCEL-DEFAULT"],"note":"修订：明确取消窗口"}]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan-v2.json",
		"--reason", "明确取消窗口语义", "--impact", "implementation", "--trigger", "QA 提问")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("修订后旧判断与旧对照应失效: %s", msg)
	}
}

// Green 13 / AC4：替换测试后旧对照失效；重新跑基线换约（进入实现后只能 retrospective），
// 旧对照只读保留，新对照绑新契约放行。
func TestBaselineRecontractAfterTestChange(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	// 替换测试内容：test_digest 变化，旧对照 invalid。
	writeFile(t, filepath.Join(dir, "tests", "cases_test.sh"), "# fake test content v2 rewritten\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("测试替换后旧对照应失效: %d", code)
	}
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "invalid" {
		t.Fatalf("digest 变化应判 invalid: %v", cmp)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("旧对照失效后不能报兼容通过: %s", msg)
	}

	// 换约：提交新测试，用 --ref 对精确版本重跑基线（ retrospective）。
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "replace tests")
	v2 := gitSHA(t, dir)
	m = must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel", "--ref", v2)
	b = bbBehavior(t, m, "default-cancel")
	bl, _ := b["baseline"].(map[string]any)
	if bl["provenance"] != "retrospective" {
		t.Fatalf("进入实现后换约只能标 retrospective: %v", bl)
	}
	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b = bbBehavior(t, m, "default-cancel")
	cmp, _ = b["comparison"].(map[string]any)
	if cmp["classification"] != "compatible" {
		t.Fatalf("换约后新对照应判 compatible: %v", cmp)
	}
	// 旧对照只读保留为历史。
	ch := changeJSON(t, dir)
	cmps, _ := ch["comparisons"].([]any)
	if len(cmps) < 2 {
		t.Fatalf("旧对照应保留为历史: %v", cmps)
	}
	must(t, dir, ExitOK, "change", "advance")
}

// Green 14：未启用 behavior_baseline 配置 + 无 compat 产物，行为与旧版一致，
// 不产生视图。
func TestBaselineDisabledUnchanged(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", "")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("未启用时应按旧行为推进: %v", m["stage"])
	}
	if _, ok := m["behavior_baseline"]; ok {
		t.Fatalf("未启用时不应产生 behavior_baseline 视图: %v", m["behavior_baseline"])
	}
}

// 另补：advisory 模式缺基线放行但有提示；对照回归在两种 mode 下都阻塞。
func TestBaselineAdvisoryMode(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "advisory")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	// advisory 只提示不阻塞。
	m := must(t, dir, ExitOK, "next")
	b := bbBehavior(t, m, "default-cancel")
	gaps, _ := b["gaps"].([]any)
	if len(gaps) == 0 {
		t.Fatalf("advisory 缺基线应有提示: %v", b)
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("advisory 缺基线不应阻塞: %v", m["stage"])
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	// 但方案自己声明的必保行为发生对照回归，advisory 也阻塞。
	head := gitSHA(t, dir)
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel", "--ref", head)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail abc\ntakeover pass\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("regression 对照应返回 ExitCheck: %d", code)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "regression") {
		t.Fatalf("advisory 模式下对照回归仍应阻塞: %s", msg)
	}
}

// 另补：known_defect 行为由候选修复（fixed）是验证路径；
// must_preserve 行为出现 fixed 说明基线标记有误，阻塞并提示修订方案。
func TestBaselineFixedClassification(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid fail leak\ntakeover pass\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "known defect")
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", `{"behaviors":[
		{"id":"legacy-timeout","disposition":"known_defect","check":"unit","selector":"cancel/default"},
		{"id":"default-cancel","disposition":"must_preserve","check":"unit","selector":"cancel/default"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "legacy-timeout")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)

	// 候选修复了缺陷：全部通过。
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "cancel-mid pass\ntakeover pass\n")
	must(t, dir, ExitOK, "check", "--name", "unit")
	code, m, _ := runAt(t, dir, "change", "baseline", "compare")
	if code != ExitCheck {
		t.Fatalf("must_preserve 行为出现 fixed 应返回 ExitCheck: %d", code)
	}
	b := bbBehavior(t, m, "legacy-timeout")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "fixed" {
		t.Fatalf("known_defect 候选修复应判 fixed: %v", cmp)
	}
	// must_preserve 行为出现 fixed：基线标记有误，阻塞并提示修订。
	b = bbBehavior(t, m, "default-cancel")
	cmp, _ = b["comparison"].(map[string]any)
	if cmp["classification"] != "fixed" {
		t.Fatalf("must_preserve 两侧结果应判 fixed: %v", cmp)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") || !strings.Contains(msg, "修订") {
		t.Fatalf("must_preserve 出现 fixed 应阻塞并提示修订方案: %s", msg)
	}
}

// 另补：结构校验——submit 与 revise 两条路径都拒绝坏结构：
// disposition 非法、check 不存在、acs 引用不存在、id 重复、selector 为空。
func TestBaselineValidateCompatStructure(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)

	bad := []struct {
		name   string
		compat string
		want   string
	}{
		{"bad-disposition", `{"behaviors":[{"id":"x","disposition":"keep","check":"unit","selector":"s"}]}`, "disposition"},
		{"unknown-check", `{"behaviors":[{"id":"x","disposition":"must_preserve","check":"nope","selector":"s"}]}`, "nope"},
		{"unknown-ac", `{"behaviors":[{"id":"x","disposition":"must_preserve","check":"unit","selector":"s","acs":["AC-NOPE"]}]}`, "AC-NOPE"},
		{"dup-id", `{"behaviors":[{"id":"x","disposition":"changed","check":"unit","selector":"s"},{"id":"x","disposition":"changed","check":"unit","selector":"s"}]}`, "重复"},
		{"empty-selector", `{"behaviors":[{"id":"x","disposition":"changed","check":"unit","selector":" "}]}`, "selector"},
		{"behaviors-not-array", `{"behaviors":{}}`, "behaviors"},
	}
	for _, tc := range bad {
		writeCompatPlan(t, dir, "plan-"+tc.name+".json", tc.compat)
		if code, m, errb := runAt(t, dir, "change", "submit", "--artifact", "artifacts/plan-"+tc.name+".json"); code == ExitOK {
			t.Fatalf("%s 应被拒绝", tc.name)
		} else if msg := errText(m, errb); !strings.Contains(msg, tc.want) {
			t.Fatalf("%s 的错误应点名 %s: %s", tc.name, tc.want, msg)
		}
	}

	// revise 路径同样校验。
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	writeCompatPlan(t, dir, "plan-bad.json", `{"behaviors":[{"id":"x","disposition":"keep","check":"unit","selector":"s"}]}`)
	if code, m, errb := runAt(t, dir, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan-bad.json",
		"--reason", "试坏结构", "--impact", "copy"); code == ExitOK {
		t.Fatal("revise 路径应拒绝坏结构")
	} else if msg := errText(m, errb); !strings.Contains(msg, "disposition") {
		t.Fatalf("revise 路径的错误应点名 disposition: %s", msg)
	}
}

// 另补：修订后基线经 --reuse 声明 + owner 复核复用，可以跨越 generation 继续对照。
func TestBaselineReuseAcrossRevise(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)
	must(t, dir, ExitOK, "check", "--name", "unit")

	// 非纯文案修订：基线失效。修订声明 --reuse 只是候选。
	writeCompatPlan(t, dir, "plan-v2.json", `{"behaviors":[{"id":"default-cancel","disposition":"must_preserve","check":"unit","selector":"cancel/default","acs":["AC-CANCEL-DEFAULT"],"note":"修订文案"}]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan-v2.json",
		"--reason", "实现细节调整", "--impact", "implementation", "--trigger", "自验发现", "--reuse", "default-cancel")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	_, m, errb := runAt(t, dir, "change", "baseline", "compare", "--behavior", "default-cancel")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("未复核复用前基线应失效: %s", msg)
	}

	// owner 复核复用后，旧基线可以充当对照基线。
	must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", "default-cancel",
		"--analysis", "修订只调整实现细节，不涉及取消行为与测试契约", "--owner-confirmed")
	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "compatible" {
		t.Fatalf("复核复用后应能对照: %v", cmp)
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("复用基线的对照应放行: %v", m["stage"])
	}
}

// 另补：没有 lauren-case 行的运行不能产出契约，记 error 不记通过。
func TestBaselineNoContractLines(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cases.txt"), "\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "no cases")
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	code, m, _ := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel")
	if code == ExitOK {
		t.Fatalf("没有用例行的运行不应记为可用基线: %v", m)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "default-cancel") {
		t.Fatalf("无用例行不应满足必保门禁: %s", msg)
	}
}

// 另补：参数与状态错误路径——非法 source、未知行为、无 compat 段、
// judge 的前置条件、声明的测试文件缺失。
func TestBaselineErrorPaths(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")

	if code, _, _ := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel", "--source", "bogus"); code != ExitUsage {
		t.Fatalf("非法 --source 应 ExitUsage: %d", code)
	}
	if code, m, errb := runAt(t, dir, "change", "baseline", "run", "--behavior", "nope"); code == ExitOK {
		t.Fatal("未知行为不应能跑基线")
	} else if msg := errText(m, errb); !strings.Contains(msg, "nope") {
		t.Fatalf("未知行为应被点名: %s", msg)
	}
	if code, _, _ := runAt(t, dir, "change", "baseline", "compare", "--behavior", "nope"); code != ExitUsage {
		t.Fatalf("compare 未知行为应 ExitUsage: %d", code)
	}
	if code, m, errb := runAt(t, dir, "change", "baseline", "judge", "--behavior", "default-cancel", "--verdict", "historical", "--reason", "x", "--owner-confirmed"); code == ExitOK {
		t.Fatal("没有对照结论时 judge 不应成功")
	} else if msg := errText(m, errb); !strings.Contains(msg, "对照结论") {
		t.Fatalf("judge 前置缺失应说明: %s", msg)
	}
	if code, _, _ := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel", "--ref", "HEAD", "--source"); code != ExitUsage {
		t.Fatalf("缺参数值应 ExitUsage: %d", code)
	}

	// 声明的测试文件缺失：不能建立契约，记 error 不记通过。
	writeFile(t, filepath.Join(dir, "checks", "test-files.txt"), "tests/missing.go\n")
	code, m, _ := runAt(t, dir, "change", "baseline", "run", "--behavior", "default-cancel")
	if code != ExitCheck {
		t.Fatalf("测试文件缺失应 ExitCheck: %d", code)
	}
	b := bbBehavior(t, m, "default-cancel")
	bl, _ := b["baseline"].(map[string]any)
	if bl["result"] != "error" {
		t.Fatalf("测试文件缺失应记 error: %v", bl)
	}
	writeFile(t, filepath.Join(dir, "checks", "test-files.txt"), "tests/cases_test.sh\n")

	// 无 compat 段的方案：compare 直接拒绝。
	dir2 := t.TempDir()
	baselineFiles(t, dir2, "required")
	gitInit(t, dir2)
	walkBaselineToPlan(t, dir2)
	writeCompatPlan(t, dir2, "plan.json", "")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	if code, m, errb := runAt(t, dir2, "change", "baseline", "compare"); code == ExitOK {
		t.Fatal("无 compat 段不应能对照")
	} else if msg := errText(m, errb); !strings.Contains(msg, "compat.behaviors") {
		t.Fatalf("无 compat 段应说明: %s", msg)
	}
}

// 另补：judge 只接受异因失败的对照；compatible 的对照不能判。
func TestBaselineJudgeOnlyDivergent(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)
	must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")

	code, m, errb := runAt(t, dir, "change", "baseline", "judge", "--behavior", "default-cancel", "--verdict", "historical", "--reason", "x", "--owner-confirmed")
	if code == ExitOK {
		t.Fatal("compatible 的对照不应能人工判断")
	}
	if msg := errText(m, errb); !strings.Contains(msg, "compatible") {
		t.Fatalf("应说明当前分类: %s", msg)
	}
	// verdict 非法。
	if code, _, _ := runAt(t, dir, "change", "baseline", "judge", "--behavior", "default-cancel", "--verdict", "fine", "--reason", "x", "--owner-confirmed"); code != ExitUsage {
		t.Fatalf("非法 verdict 应 ExitUsage: %d", code)
	}
	// 候选变化后对照过期，不能判断旧对照。
	writeFile(t, filepath.Join(dir, "src", "logic.txt"), "v2\n")
	code, m, errb = runAt(t, dir, "change", "baseline", "judge", "--behavior", "default-cancel", "--verdict", "historical", "--reason", "x", "--owner-confirmed")
	if code == ExitOK {
		t.Fatal("过期对照不应能人工判断")
	}
	if msg := errText(m, errb); !strings.Contains(msg, "过期") {
		t.Fatalf("过期对照应说明: %s", msg)
	}
}

// 另补：基线可以经复核复用跨 generation，对照结论不能——它绑候选指纹与
// 证据代数，修订后必须重新对照（修订必然触碰产物文件，不存在跨代对照）。
func TestBaselineComparisonNotReusableAcrossRevise(t *testing.T) {
	dir := t.TempDir()
	baselineFiles(t, dir, "required")
	gitInit(t, dir)
	walkBaselineToPlan(t, dir)
	writeCompatPlan(t, dir, "plan.json", compatMustPreserve)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "baseline", "run", "--behavior", "default-cancel")
	walkBaselineToBuild(t, dir)
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")

	// 修订产物复用同一路径，避免新增文件改变候选指纹。
	writeCompatPlan(t, dir, "plan.json", `{"behaviors":[{"id":"default-cancel","disposition":"must_preserve","check":"unit","selector":"cancel/default","note":"r1"}]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan.json",
		"--reason", "r1", "--impact", "implementation", "--trigger", "t1", "--reuse", "default-cancel")
	must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", "default-cancel", "--analysis", "只改文案", "--owner-confirmed")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")

	// 基线已复用，但旧对照（旧 generation）不能充当推进依据。
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "对照结论已在修订后失效") {
		t.Fatalf("旧对照应失效并要求重新对照: %s", msg)
	}
	m = must(t, dir, ExitOK, "change", "baseline", "compare", "--behavior", "default-cancel")
	b := bbBehavior(t, m, "default-cancel")
	cmp, _ := b["comparison"].(map[string]any)
	if cmp["classification"] != "compatible" {
		t.Fatalf("重新对照应判 compatible: %v", cmp)
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("重新对照后应放行: %v", m["stage"])
	}
}
