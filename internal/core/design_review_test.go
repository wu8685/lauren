package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// designProjectJSON 是带 design_review 配置的最小项目夹具。
// red_gate 显式 off：这些夹具隔离设计审查门禁，不重放 Red（与 projectJSON 同理）。
func designProjectJSON(mode string) string {
	return `{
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
    {"id": "paths", "claim": "关闭与空选择路径", "min_layer": "unit", "required": true, "check": "unit"}
  ],
  "design_review": {"mode": "` + mode + `", "triggers": ["persistent_state", "lock", "controller", "shared_writer"]}}`
}

func designProject(t *testing.T, dir, mode string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), designProjectJSON(mode))
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"改停止顺序","acceptance":["取消后资源收敛"],"baseline":"虚构控制器"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"实现完成"}`)
}

// writePlan 写方案产物。design 是原样嵌入的 JSON 片段，空字符串表示不带 design 段。
func writePlan(t *testing.T, dir, name, design string) {
	t.Helper()
	body := `{"approach":"在既有 reconcile 增加策略分支","risks":"只影响停止顺序","prechecks":["unit"]`
	if design != "" {
		body += `,"design":` + design
	}
	body += `}`
	writeFile(t, filepath.Join(dir, "artifacts", name), body)
}

// walkToPlan 建变更并走到「制定方案」阶段。
func walkToPlan(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "改停止顺序")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
}

// Red 用例 1/2：required 模式下声明 persistent_state 缺复用分析、或 cleanup_owner 空白，
// 不能离开「制定方案」，错误点名具体缺项。
func TestDesignReviewRequiredBlocksIncompletePlan(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)

	writePlan(t, dir, "plan-missing-reuse.json", `{"additions":[{
		"kind":"persistent_state","summary":"新增操作状态记录",
		"alternatives":["在既有 reconcile 中增加策略分支（最小方案）"],
		"rationale":"交错执行需要可追溯状态",
		"write_owner":"controller A","cleanup_owner":"controller A","migration":"not_required: 无历史数据"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan-missing-reuse.json")
	_, m, errb := runAt(t, dir, "change", "advance")
	msg := errText(m, errb)
	if !strings.Contains(msg, "additions[0]") || !strings.Contains(msg, "existing_responsibilities") {
		t.Fatalf("缺复用分析应被点名并阻塞: %s", msg)
	}

	// cleanup_owner 空白字符串不算填写。
	writePlan(t, dir, "plan-blank-cleanup.json", `{"additions":[{
		"kind":"persistent_state","summary":"新增操作状态记录",
		"existing_responsibilities":"既有 controller A 负责生命周期对账",
		"alternatives":["在既有 reconcile 中增加策略分支（最小方案）"],
		"rationale":"交错执行需要可追溯状态",
		"write_owner":"controller A","cleanup_owner":"   ","migration":"not_required: 无历史数据"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan-blank-cleanup.json")
	_, m, errb = runAt(t, dir, "change", "advance")
	msg = errText(m, errb)
	if !strings.Contains(msg, "cleanup_owner") {
		t.Fatalf("空白 cleanup_owner 应被点名并阻塞: %s", msg)
	}
}

// Green 用例 6：合理新增状态（必填全齐，含 not_required 迁移说明）放行。
func TestDesignReviewCompleteAdditionPasses(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)

	writePlan(t, dir, "plan-complete.json", `{"additions":[{
		"kind":"persistent_state","summary":"新增操作状态记录",
		"existing_responsibilities":"既有 controller A 负责生命周期对账，新增状态只记录操作进度",
		"alternatives":["在既有 reconcile 中增加策略分支（最小方案）"],
		"rationale":"取消窗口需要跨 reconcile 的持久进度，策略分支无法表达",
		"write_owner":"controller A","cleanup_owner":"controller A 在终态清理",
		"migration":"not_required: 无历史数据"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan-complete.json")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("完整新增论证应放行到实现与自验: %v", m["stage"])
	}
}

// Green 用例 5 的对照组：未命中 trigger 的 addition 只写 summary 即可推进。
func TestDesignReviewNonTriggeredAdditionMinimal(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan-docs.json", `{"additions":[{"kind":"docs","summary":"补一段注释"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan-docs.json")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("未命中 trigger 的 addition 不应要求长文: %v", m["stage"])
	}
}

// Green 用例 5：启用审查但方案无 additions、无 scope，与旧行为一致放行。
func TestDesignReviewMinimalPlanUnchanged(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", "")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("最小策略扩展应放行: %v", m["stage"])
	}
}

// Red 用例 3/4：scope 声明 internal/a/**，候选改了 internal/b/x.go（未提交和已提交两种），
// 阻塞离开实现与自验并点名文件；只改 summary 文本不能消除漂移。
func TestDesignReviewScopeDriftBlocksBuild(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	// 范围内改动不漂移。
	writeFile(t, filepath.Join(dir, "internal", "a", "x.go"), "package a\n")
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); strings.Contains(msg, "internal/b") || strings.Contains(msg, "范围") {
		t.Fatalf("范围内改动不应报漂移: %s", msg)
	}

	// 未提交的越界改动。
	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	_, m, errb = runAt(t, dir, "change", "advance")
	msg := errText(m, errb)
	if !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("越界文件应被点名: %s", msg)
	}
	// next 同样点名漂移处置路径。
	st := must(t, dir, ExitOK, "status")
	nextDrift := false
	for _, n := range st["next"].([]any) {
		if s, _ := n.(string); strings.Contains(s, "处置范围漂移") && strings.Contains(s, "internal/b/x.go") {
			nextDrift = true
		}
	}
	if !nextDrift {
		t.Fatalf("next 应点名范围漂移: %v", st["next"])
	}

	// 已提交的越界改动也不能漏报（工作区变干净不等于无漂移）。
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "add b")
	_, m, errb = runAt(t, dir, "change", "advance")
	msg = errText(m, errb)
	if !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("越界文件提交后仍应被点名: %s", msg)
	}

	// 只改 summary 产物文本不能消除漂移。
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"补充说明：顺手改了 internal/b"}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	_, m, errb = runAt(t, dir, "change", "advance")
	msg = errText(m, errb)
	if !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("补 summary 不能消除漂移: %s", msg)
	}
}

// Green 用例 7：scope 漂移后用 change revise --impact implementation 扩大声明范围，
// 证据失效、被新 allow 覆盖的漂移消除；不被新 allow 覆盖的既有越界文件继续点名。
// 与 TestDesignReviewReviseWithoutScopeExpansionKeepsDrift 互为对照：这里漂移能消除
// 靠的是声明范围真的扩大，不是修订动作本身重新冻结基线。
func TestDesignReviewReviseExpandsScopeClearsDrift(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	writeFile(t, filepath.Join(dir, "ops", "job.yaml"), "replicas: 2\n")
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("前置条件：应存在漂移: %s", msg)
	}
	genBefore := must(t, dir, ExitOK, "status")["generation"].(float64)

	// 修订只把 internal/b/** 纳入声明：internal/b/x.go 的漂移消除，
	// ops/job.yaml 不在新 allow 里，必须继续点名。
	writePlan(t, dir, "plan2.json", `{"scope":{"allow":["internal/a/**","internal/b/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan,
		"--artifact", "artifacts/plan2.json", "--reason", "实现需要扩展范围",
		"--impact", "implementation", "--trigger", "停止顺序依赖 internal/b 的辅助函数")
	st := must(t, dir, ExitOK, "status")
	if st["generation"].(float64) <= genBefore {
		t.Fatalf("修订应推进 generation: %v -> %v", genBefore, st["generation"])
	}
	dr := designReviewViewOf(t, st)
	d, _ := dr["scope_drift"].([]any)
	if len(d) != 1 || d[0].(string) != "ops/job.yaml" {
		t.Fatalf("只有被新 allow 覆盖的漂移应消除，ops/job.yaml 应继续点名: %v", d)
	}

	// 回退未被覆盖的越界改动后漂移才清空。
	if err := os.Remove(filepath.Join(dir, "ops", "job.yaml")); err != nil {
		t.Fatal(err)
	}
	st = must(t, dir, ExitOK, "status")
	dr = designReviewViewOf(t, st)
	if d, _ := dr["scope_drift"].([]any); len(d) != 0 {
		t.Fatalf("回退越界改动后漂移应清空: %v", d)
	}
	// 推进失败只能是因为没跑检查或修订屏障，不能再是漂移。
	_, m, errb = runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); strings.Contains(msg, "internal/b/x.go") || strings.Contains(msg, "范围") {
		t.Fatalf("修订后不应再报漂移: %s", msg)
	}
}

// 基线无法解析时报缺失原因，不静默放行。
func TestDesignReviewScopeBaselineUnresolvable(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	// 篡改 state.json 里的基线，模拟 reset/rebase 后基线消失。
	m := must(t, dir, ExitOK, "status")
	cid := m["id"].(string)
	statePath := filepath.Join(dir, ".lauren", "runtime", "changes", cid, "state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	sb, ok := state["scope_baseline"].(map[string]any)
	if !ok {
		t.Fatalf("方案冻结时应记录 scope_baseline: %v", state)
	}

	// 先覆盖基线整体缺失（如审查启用前提交的旧方案）。
	delete(state, "scope_baseline")
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(statePath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	_, m2, errb := runAt(t, dir, "change", "advance")
	msg := errText(m2, errb)
	if !strings.Contains(msg, "基线") {
		t.Fatalf("基线缺失应报原因: %s", msg)
	}

	// 再覆盖基线提交无法解析（reset/rebase 后消失）。
	sb["head_sha"] = strings.Repeat("0", 40)
	state["scope_baseline"] = sb
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(statePath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	_, m2, errb = runAt(t, dir, "change", "advance")
	msg = errText(m2, errb)
	if !strings.Contains(msg, "基线") {
		t.Fatalf("基线无法解析应报缺失原因: %s", msg)
	}
	// status 视图同样给出基线异常原因，不是静默空漂移。
	st := must(t, dir, ExitOK, "status")
	dr := designReviewViewOf(t, st)
	if s, _ := dr["scope_baseline_error"].(string); !strings.Contains(s, "基线") {
		t.Fatalf("status 视图应给出 scope_baseline_error: %v", dr)
	}

	// HeadSHA 为空（如无提交时冻结）：只对照冻结后的未提交变化。
	sb["head_sha"] = ""
	sb["dirty"] = nil
	state["scope_baseline"] = sb
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(statePath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	_, m2, errb = runAt(t, dir, "change", "advance")
	msg = errText(m2, errb)
	if !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("空 HEAD 基线应仍能对未提交越界报漂移: %s", msg)
	}
}

// Green 用例 8：advisory 模式缺项放行，但 next 有提示、status 有缺项视图。
func TestDesignReviewAdvisoryMode(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "advisory")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"additions":[{
		"kind":"lock","summary":"新增第二把保护锁",
		"alternatives":["复用既有锁"],"rationale":"…",
		"write_owner":"A","cleanup_owner":"A","migration":"not_required: 无"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	// 方案阶段：advisory 缺项不阻塞，但 next 点名。
	st := must(t, dir, ExitOK, "status")
	next := st["next"].([]any)
	found := false
	for _, n := range next {
		if s, _ := n.(string); strings.Contains(s, "设计审查") && strings.Contains(s, "existing_responsibilities") {
			found = true
		}
	}
	if !found {
		t.Fatalf("next 应点名设计审查缺项: %v", next)
	}
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("advisory 缺项不应阻塞: %v", m["stage"])
	}
	// 推进后缺项仍可在 status 视图追溯。
	st = must(t, dir, ExitOK, "status")
	dr := designReviewViewOf(t, st)
	if dr["mode"] != "advisory" {
		t.Fatalf("mode=%v", dr["mode"])
	}
	gaps, _ := dr["gaps"].([]any)
	if len(gaps) == 0 || !strings.Contains(gaps[0].(string), "existing_responsibilities") {
		t.Fatalf("advisory 应提示缺项: %v", gaps)
	}
}

// required 模式下 next 点名缺项（A3 的对照）。
func TestDesignReviewNextNamesGaps(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"additions":[{"kind":"lock","summary":"新增第二把保护锁"}]}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	st := must(t, dir, ExitOK, "status")
	next := st["next"].([]any)
	found := false
	for _, n := range next {
		if s, _ := n.(string); strings.Contains(s, "设计审查") && strings.Contains(s, "migration") {
			found = true
		}
	}
	if !found {
		t.Fatalf("next 应点名设计审查缺项: %v", next)
	}
}

// 结构校验：submit 和 revise 两条路径都拒绝坏结构。
func TestDesignReviewStructuralValidation(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)

	bad := map[string]string{
		"plan-bad1.json":  `{"additions":[{"kind":"","summary":"x"}]}`,
		"plan-bad2.json":  `{"additions":[{"kind":"docs"}]}`,
		"plan-bad3.json":  `{"additions":[{"kind":"docs","summary":"x","alternatives":["  "]}]}`,
		"plan-bad4.json":  `{"scope":{"allow":"internal/a/**"}}`,
		"plan-bad5.json":  `"just-a-string"`,
		"plan-bad6.json":  `{"additions":"not-an-array"}`,
		"plan-bad7.json":  `{"additions":[1]}`,
		"plan-bad8.json":  `{"additions":[{"kind":"docs","summary":"x","rationale":1}]}`,
		"plan-bad9.json":  `{"scope":{"deny":"internal/gen/**"}}`,
		"plan-bad10.json": `{"scope":"internal/a/**"}`,
	}
	for name, design := range bad {
		writePlan(t, dir, name, design)
		_, m, errb := runAt(t, dir, "change", "submit", "--artifact", "artifacts/"+name)
		if msg := errText(m, errb); !strings.Contains(msg, "design") {
			t.Fatalf("%s 应被拒并提到 design: %s", name, msg)
		}
	}

	// revise 路径同样校验结构（不能只挂 submit）。
	writePlan(t, dir, "plan.json", "")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	writePlan(t, dir, "plan-bad6.json", `{"additions":[{"kind":"docs"}]}`)
	_, m, errb := runAt(t, dir, "change", "revise", "--stage", StagePlan,
		"--artifact", "artifacts/plan-bad6.json", "--reason", "试验", "--impact", "copy")
	if msg := errText(m, errb); !strings.Contains(msg, "design") {
		t.Fatalf("revise 路径应同样拒绝坏结构: %s", msg)
	}
}

// glob 匹配单元测试。
func TestScopeGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"internal/a/**", "internal/a/x.go", true},
		{"internal/a/**", "internal/a/b/c.go", true},
		{"internal/a/**", "internal/b/x.go", false},
		{"internal/a/*", "internal/a/x.go", true},
		{"internal/a/*", "internal/a/b/c.go", false},
		{"**/*.go", "x.go", true},
		{"**/*.go", "a/b/c.go", true},
		{"**/*.go", "a/b/c.txt", false},
		{"*.go", "x.go", true},
		{"*.go", "a/x.go", false},
		{"docs/?.md", "docs/a.md", true},
		{"docs/?.md", "docs/ab.md", false},
		{"internal/a", "internal/a", true},
		{"internal/a", "internal/abc", false},
		{"internal/[a]/x.go", "internal/[a]/x.go", true}, // 元字符按字面处理
	}
	for _, c := range cases {
		if got := scopeGlobMatch(c.pattern, c.path); got != c.want {
			t.Errorf("scopeGlobMatch(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

// Green 用例 9：无 design_review 配置、无 design 产物 → 旧行为。
// 由既有测试套件整体保证；这里补一个显式回归：带 design 产物但未配置时，
// 只校验结构、不启用任何门禁。
func TestDesignReviewDisabledIgnoresGaps(t *testing.T) {
	dir := t.TempDir()
	project(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "不启用审查")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	writePlan(t, dir, "plan.json", `{"additions":[{"kind":"persistent_state","summary":"只写 summary"}],
		"scope":{"allow":["internal/a/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("未启用审查时缺项不应阻塞: %v", m["stage"])
	}
	// 未启用时 scope 声明同样不产生门禁和视图。
	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	st := must(t, dir, ExitOK, "status")
	if _, ok := st["design_review"]; ok {
		t.Fatalf("未启用审查时不应有 design_review 视图: %v", st["design_review"])
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); strings.Contains(msg, "范围") || strings.Contains(msg, "internal/b") {
		t.Fatalf("未启用审查时不应报漂移: %s", msg)
	}
}

// deny 命中即漂移，即使 allow 覆盖同一路径。
func TestDesignReviewScopeDenyWins(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/**"],"deny":["internal/gen/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")

	writeFile(t, filepath.Join(dir, "internal", "a", "x.go"), "package a\n")
	st := must(t, dir, ExitOK, "status")
	dr := designReviewViewOf(t, st)
	if d, _ := dr["scope_drift"].([]any); len(d) != 0 {
		t.Fatalf("allow 范围内不应漂移: %v", d)
	}

	writeFile(t, filepath.Join(dir, "internal", "gen", "x.go"), "package gen\n")
	st = must(t, dir, ExitOK, "status")
	dr = designReviewViewOf(t, st)
	d, _ := dr["scope_drift"].([]any)
	if len(d) != 1 || d[0].(string) != "internal/gen/x.go" {
		t.Fatalf("deny 应压过 allow: %v", d)
	}
}

// 只声明 deny 时，未命中 deny 的路径不漂移。
func TestDesignReviewScopeDenyOnly(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"deny":["internal/gen/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")

	writeFile(t, filepath.Join(dir, "anywhere", "x.go"), "package anywhere\n")
	st := must(t, dir, ExitOK, "status")
	dr := designReviewViewOf(t, st)
	if d, _ := dr["scope_drift"].([]any); len(d) != 0 {
		t.Fatalf("只声明 deny 时未命中路径不应漂移: %v", d)
	}
}

// designReviewViewOf 取 status 的 design_review 视图；缺失时报显式断言失败，
// 不让调用方撞上 nil 类型断言 panic（消融 A3 摘除视图时按断言失败枚举）。
func designReviewViewOf(t *testing.T, st map[string]any) map[string]any {
	t.Helper()
	dr, ok := st["design_review"].(map[string]any)
	if !ok {
		t.Fatalf("status 应有 design_review 视图: %v", st)
	}
	return dr
}

// driftListed 报告 status 输出的 design_review.scope_drift 是否点名了 want。
func driftListed(st map[string]any, want string) bool {
	dr, _ := st["design_review"].(map[string]any)
	list, _ := dr["scope_drift"].([]any)
	for _, d := range list {
		if s, _ := d.(string); s == want {
			return true
		}
	}
	return false
}

// scopeBaselineRaw 读取 state.json 里的 scope_baseline，用于断言基线是否被改动。
func scopeBaselineRaw(t *testing.T, dir string) string {
	t.Helper()
	m := must(t, dir, ExitOK, "status")
	cid := m["id"].(string)
	raw, err := os.ReadFile(filepath.Join(dir, ".lauren", "runtime", "changes", cid, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	sb, err := json.Marshal(state["scope_baseline"])
	if err != nil {
		t.Fatal(err)
	}
	return string(sb)
}

// 对照测试（review 阻断项）：change revise 不扩大声明范围时，漂移不能靠修订动作
// 重新冻结基线来消除。越界文件无论未提交还是已提交，修订后都必须继续被点名，
// 直到被回退或被新 allow 覆盖。
func TestDesignReviewReviseWithoutScopeExpansionKeepsDrift(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	// 未提交的越界改动。
	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("前置条件：应存在漂移: %s", msg)
	}

	// 用完全相同的 allow 修订方案：漂移不能消除。
	writePlan(t, dir, "plan-same.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan,
		"--artifact", "artifacts/plan-same.json", "--reason", "确认声明范围不变",
		"--impact", "implementation", "--trigger", "评审意见确认无需扩范围")
	st := must(t, dir, ExitOK, "status")
	if !driftListed(st, "internal/b/x.go") {
		t.Fatalf("不扩大声明范围的修订不应消除未提交漂移: %v", st["design_review"])
	}
	// 按修订重新提交实现产物后，推进仍被同一漂移阻塞。
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	_, m, errb = runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("修订后推进仍应被同一漂移阻塞: %s", msg)
	}

	// 回退（删除未提交的越界文件）后漂移消除，证明基线不是卡死状态。
	if err := os.Remove(filepath.Join(dir, "internal", "b", "x.go")); err != nil {
		t.Fatal(err)
	}
	if st = must(t, dir, ExitOK, "status"); driftListed(st, "internal/b/x.go") {
		t.Fatalf("回退越界改动后漂移应消除: %v", st["design_review"])
	}

	// 越界文件已提交时同样不能靠修订消除。
	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "add b")
	if st = must(t, dir, ExitOK, "status"); !driftListed(st, "internal/b/x.go") {
		t.Fatalf("前置条件：越界文件提交后应存在漂移: %v", st["design_review"])
	}
	writePlan(t, dir, "plan-same2.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan,
		"--artifact", "artifacts/plan-same2.json", "--reason", "仍不扩大声明范围",
		"--impact", "implementation", "--trigger", "评审意见确认无需扩范围")
	st = must(t, dir, ExitOK, "status")
	if !driftListed(st, "internal/b/x.go") {
		t.Fatalf("越界文件已提交时，不扩大声明范围的修订不应消除漂移: %v", st["design_review"])
	}

	// 提交回退（删除越界文件）后漂移消除。
	runGit(t, dir, "rm", "-q", "internal/b/x.go")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "revert b")
	st = must(t, dir, ExitOK, "status")
	if driftListed(st, "internal/b/x.go") {
		t.Fatalf("提交回退后漂移应消除: %v", st["design_review"])
	}
}

// advisory 软化的是「缺项论证」门禁；scope 漂移是方案自己声明范围的事实核对，
// 不受 mode 软化，两种模式都阻塞离开实现与自验（docs/v0.1.md 与 spec §3.3 的语义）。
func TestDesignReviewAdvisoryScopeDriftBlocks(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "advisory")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	m := must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageBuild {
		t.Fatalf("advisory 无漂移时应放行: %v", m["stage"])
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("advisory 模式下 scope 漂移仍应阻塞并点名: %s", msg)
	}
	st := must(t, dir, ExitOK, "status")
	dr := designReviewViewOf(t, st)
	if dr["mode"] != "advisory" {
		t.Fatalf("mode=%v", dr["mode"])
	}
	if !driftListed(st, "internal/b/x.go") {
		t.Fatalf("advisory 的 status 视图应同样点名漂移: %v", dr)
	}
}

// copy（纯文案）修订不重新冻结基线：基线逐字节不变，既有漂移继续点名。
func TestDesignReviewCopyReviseKeepsScopeBaseline(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	gitInit(t, dir)
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	baseBefore := scopeBaselineRaw(t, dir)
	writePlan(t, dir, "plan-copy.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan,
		"--artifact", "artifacts/plan-copy.json", "--reason", "只修订文案", "--impact", "copy")

	if baseAfter := scopeBaselineRaw(t, dir); baseAfter != baseBefore {
		t.Fatalf("copy 修订不应改动基线:\n前 %s\n后 %s", baseBefore, baseAfter)
	}
	if st := must(t, dir, ExitOK, "status"); !driftListed(st, "internal/b/x.go") {
		t.Fatalf("copy 修订后既有漂移应继续点名: %v", st["design_review"])
	}
}

// 空 HEAD 基线（首次提交前冻结）：冻结后创建并提交的越界文件不能漏报。
// 冻结时不存在的 HEAD 意味着 HEAD 跟踪的全部文件都是冻结后的已提交变化。
func TestDesignReviewEmptyHeadBaselineCommittedDrift(t *testing.T) {
	dir := t.TempDir()
	designProject(t, dir, "required")
	runGit(t, dir, "init", "-b", "main") // 不提交：方案在首个提交之前冻结
	walkToPlan(t, dir)
	writePlan(t, dir, "plan.json", `{"scope":{"allow":["internal/a/**","artifacts/**"]}}`)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	// 冻结后才创建的越界文件，随首个提交进入仓库，工作区干净。
	writeFile(t, filepath.Join(dir, "internal", "b", "x.go"), "package b\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "init")
	st := must(t, dir, ExitOK, "status")
	if !driftListed(st, "internal/b/x.go") {
		t.Fatalf("空 HEAD 基线下，冻结后提交的越界文件应被点名: %v", st["design_review"])
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if msg := errText(m, errb); !strings.Contains(msg, "internal/b/x.go") {
		t.Fatalf("空 HEAD 基线下，冻结后提交的越界文件应阻塞推进: %s", msg)
	}
}
