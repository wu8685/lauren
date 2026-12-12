package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// acProjectJSON 是验收条件追踪的流程夹具。unit 打印 executed=31，复现
// “31 个叶子用例全部通过、但 Replace 取消没有成为可追踪验收条件”的事故形状。
// Red 显式关闭：这组夹具只隔离覆盖门禁，不重放分类失败。
func acProjectJSON() string {
	return `{
  "schema": 1,
  "environments": ["development", "integration", "staging", "production"],
  "defaults": {
    "environment": "development",
    "release_stage": "excluded",
    "artifact_level": "standard",
    "integration_branch": "main",
    "reports_dir": ".lauren/reports",
    "red_gate": "off"
  },
  "checks": [
    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true, "require_executed": true},
    {"name": "matrix", "layer": "integration", "gate": "acceptance", "argv": ["./checks/matrix.sh"], "required": true, "environments": ["integration"],
     "covers": ["AC-TAKEOVER-DELETE", "AC-RESTART-RECOVERY", "AC-OFFLINE-HOLD"]},
    {"name": "cancel-replace", "layer": "integration", "gate": "acceptance", "argv": ["./checks/cancel-replace.sh"], "required": false, "environments": ["integration"],
     "covers": ["AC-CANCEL-REPLACE"]}
  ],
  "requirements": [
    {"id": "pod-ops", "claim": "中断与接管的行为可追踪", "min_layer": "integration", "required": true, "check": "matrix", "independent": true, "requires_report": true,
     "acs": [
       {"id": "AC-CANCEL-REPLACE", "behavior": "Replace 取消后资源收敛", "given": "Replace 进行中", "when": "Stopping 或 Stopped 时 OperationJob 被删除", "then": "继续必要停止或恢复，不出现无 owner 的永久卡死", "priority": "high"},
       {"id": "AC-TAKEOVER-DELETE", "behavior": "原 OperationJob 消失后 Delete 可接管，不错误恢复旧 Pod", "priority": "normal"},
       {"id": "AC-RESTART-RECOVERY", "behavior": "Restart 被取消后，新 Restart 能接管并恢复全部容器"},
       {"id": "AC-OFFLINE-HOLD", "behavior": "Offline 中断后保持停止，不借接管绕过 Online", "priority": "high"}
     ]}
  ]
}`
}

// acFixture 写一个带验收条件矩阵的项目。matrix 与 cancel-replace 都以 0 退出。
func acFixture(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), acProjectJSON())
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\necho 'lauren-stats executed=31 skipped=0'\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "matrix.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "cancel-replace.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"中断接管可追踪","acceptance":["AC-CANCEL-REPLACE","AC-TAKEOVER-DELETE","AC-RESTART-RECOVERY","AC-OFFLINE-HOLD"],"baseline":"31 个叶子用例"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"状态机收敛","risks":"取消后无 owner","prechecks":["unit"],
	  "invariants":[
	    {"id":"INV-OWNER","statement":"任何停止中的资源都有 owner","covers":["AC-CANCEL-REPLACE","AC-OFFLINE-HOLD"]},
	    {"id":"INV-TAKEOVER","statement":"同类操作可接管已消失的原操作","covers":["AC-TAKEOVER-DELETE","AC-RESTART-RECOVERY"]}
	  ]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"实现状态机"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"按矩阵验收"}`)
	gitInit(t, dir)
}

// acWalkToAccept 走到验收与交付：unit 通过（31 个用例），matrix 在 integration 通过。
func acWalkToAccept(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "中断接管")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "matrix", "--environment", "integration")
}

func acViewOf(t *testing.T, m map[string]any, id string) map[string]any {
	t.Helper()
	list, ok := m["ac_coverage"].([]any)
	if !ok {
		t.Fatalf("status 缺少 ac_coverage: %v", m)
	}
	for _, item := range list {
		v := item.(map[string]any)
		if v["id"] == id {
			return v
		}
	}
	t.Fatalf("ac_coverage 里没有 %s: %v", id, list)
	return nil
}

// TestACThirtyOneGreenButUnmapped 是 Issue 的端到端反例：31 个测试全部通过、
// 矩阵检查也通过，但 AC-CANCEL-REPLACE 没有任何检查映射，交付门禁必须失败。
func TestACThirtyOneGreenButUnmapped(t *testing.T) {
	dir := t.TempDir()
	// 去掉 cancel-replace 的 covers，让 AC-CANCEL-REPLACE 完全没有映射。
	noMap := strings.Replace(acProjectJSON(), `,
     "covers": ["AC-CANCEL-REPLACE"]`, "", 1)
	writeFile(t, filepath.Join(dir, "lauren.project.json"), noMap)
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\necho 'lauren-stats executed=31 skipped=0'\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "matrix.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "cancel-replace.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir)
	acWalkToAccept(t, dir)

	m := must(t, dir, ExitOK, "status")
	for _, item := range m["checks"].([]any) {
		v := item.(map[string]any)
		if v["name"] == "unit" {
			if v["executed"].(float64) != 31 {
				t.Fatalf("unit 应真实执行 31 个用例: %v", v)
			}
			if v["effective_status"] != "pass" {
				t.Fatalf("31 个用例应全部通过: %v", v)
			}
		}
	}
	if got := acViewOf(t, m, "AC-CANCEL-REPLACE")["state"]; got != "uncovered" {
		t.Fatalf("没有检查映射的 AC 应是 uncovered: %v", got)
	}

	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if text := errText(m, errb); !strings.Contains(text, "AC-CANCEL-REPLACE") || !strings.Contains(text, "高风险") {
		t.Fatalf("高风险 AC 无证据时不能显式接受交付: %s", text)
	}
	_, m, errb = runAt(t, dir, "change", "advance")
	if text := errText(m, errb); !strings.Contains(text, "AC-CANCEL-REPLACE") {
		t.Fatalf("必需 AC 无映射时交付门禁要失败并点名: %s", text)
	}
	m = must(t, dir, ExitOK, "next")
	found := false
	for _, n := range m["next"].([]any) {
		if strings.Contains(n.(string), "AC-CANCEL-REPLACE") {
			found = true
		}
	}
	if !found {
		t.Fatalf("next 要列出具体缺失的 AC，而不是笼统提示: %v", m["next"])
	}
}

// TestACFullEvidenceFlow 走完补反例、QA 逐项说明之后才放行。
func TestACFullEvidenceFlow(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)

	m := must(t, dir, ExitOK, "status")
	if got := acViewOf(t, m, "AC-CANCEL-REPLACE")["state"]; got != "not_executed" {
		t.Fatalf("cancel-replace 已映射但没跑，应是 not_executed: %v", got)
	}
	if got := acViewOf(t, m, "AC-TAKEOVER-DELETE")["state"]; got != "verified" {
		t.Fatalf("matrix 通过应让普通 AC 已验证: %v", got)
	}
	if got := acViewOf(t, m, "AC-OFFLINE-HOLD")["state"]; got != "qa_missing" {
		t.Fatalf("高风险 AC 有行为证据但没有独立 QA，应是 qa_missing: %v", got)
	}
	if inv := acViewOf(t, m, "AC-CANCEL-REPLACE")["invariants"].([]any); len(inv) != 1 || inv[0] != "INV-OWNER" {
		t.Fatalf("方案不变量要连到 AC: %v", inv)
	}

	// 高风险 AC 缺证据，显式接受交付被拒绝。
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if text := errText(m, errb); !strings.Contains(text, "AC-CANCEL-REPLACE") {
		t.Fatalf("缺证据的高风险 AC 不能显式接受: %s", text)
	}

	// 补上反例测试：行为证据就位，但 QA 还没逐项说明。
	must(t, dir, ExitOK, "check", "--name", "cancel-replace", "--environment", "integration")
	m = must(t, dir, ExitOK, "status")
	ev := acViewOf(t, m, "AC-CANCEL-REPLACE")
	if ev["state"] != "qa_missing" {
		t.Fatalf("行为证据就位、QA 缺失时应是 qa_missing: %v", ev["state"])
	}
	be := ev["evidence"].(map[string]any)
	if be["check"] != "cancel-replace" || be["run"] == "" || be["log_path"] == "" || be["fingerprint"] == "" {
		t.Fatalf("行为证据要定位到命令、日志和候选: %v", be)
	}

	// QA 只复述实现方矩阵、没回答 AC-CANCEL-REPLACE：提交可以，门禁不放行。
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.md"), "QA 逐项验证\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-TAKEOVER-DELETE", "--ac", "AC-RESTART-RECOVERY", "--ac", "AC-OFFLINE-HOLD")
	_, m, errb = runAt(t, dir, "change", "advance")
	if text := errText(m, errb); !strings.Contains(text, "AC-CANCEL-REPLACE") {
		t.Fatalf("QA 未回答全部 AC 时不能算完整验收: %s", text)
	}

	// QA 补齐逐项结论并单列自主新增的场景。
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-TAKEOVER-DELETE", "--ac", "AC-RESTART-RECOVERY", "--ac", "AC-OFFLINE-HOLD", "--ac", "AC-CANCEL-REPLACE",
		"--added", "Stopped 阶段并发两次 Delete 的接管顺序")
	m = must(t, dir, ExitOK, "status")
	qa := acViewOf(t, m, "AC-CANCEL-REPLACE")["qa"].(map[string]any)
	if qa["result"] != "verified" || qa["source_kind"] != "external" || qa["fresh"] != true {
		t.Fatalf("QA 证据要定位到报告和来源: %v", qa)
	}
	foundAdded := false
	for _, item := range m["reports"].([]any) {
		rep := item.(map[string]any)
		added, _ := rep["added_scenarios"].([]any)
		if len(added) == 1 && strings.Contains(added[0].(string), "并发两次 Delete") {
			foundAdded = true
		}
	}
	if !foundAdded {
		t.Fatalf("QA 自主新增的场景要单列: %v", m["reports"])
	}

	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "证据齐了", "--scope", "fixture")
	if got := must(t, dir, ExitOK, "change", "advance")["stage"]; got != StageRetro {
		t.Fatalf("行为证据和 QA 都补齐后应放行: %v", got)
	}
}

// TestACWaiver 显式豁免必须记录原因、来源和范围，且只绑当前候选与当前 AC 修订。
func TestACWaiver(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)

	_, m, errb := runAt(t, dir, "change", "ac", "waive", "--ac", "AC-CANCEL-REPLACE", "--source", "human", "--scope", "本次变更")
	if text := errText(m, errb); !strings.Contains(text, "reason") {
		t.Fatalf("豁免不能不写原因: %s", text)
	}
	_, m, errb = runAt(t, dir, "change", "ac", "waive", "--ac", "AC-NOPE", "--reason", "r", "--source", "human", "--scope", "s")
	if text := errText(m, errb); !strings.Contains(text, "AC-NOPE") {
		t.Fatalf("豁免不存在的 AC 要被拒绝: %s", text)
	}

	must(t, dir, ExitOK, "change", "ac", "waive", "--ac", "AC-CANCEL-REPLACE",
		"--reason", "本期 Replace 不接取消路径", "--source", "human", "--scope", "仅本次变更")
	// QA 报告仍要逐项说明：豁免的 AC 可以写成未覆盖并给原因。
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.md"), "QA 报告\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-TAKEOVER-DELETE", "--ac", "AC-RESTART-RECOVERY", "--ac", "AC-OFFLINE-HOLD",
		"--uncovered", "AC-CANCEL-REPLACE=本期豁免，见豁免记录")
	m = must(t, dir, ExitOK, "status")
	v := acViewOf(t, m, "AC-CANCEL-REPLACE")
	if v["state"] != "waived" {
		t.Fatalf("豁免后状态应是 waived: %v", v["state"])
	}
	w := v["waiver"].(map[string]any)
	if w["reason"] == "" || w["source"] != "human" || w["scope"] == "" {
		t.Fatalf("豁免要记录原因、来源和范围: %v", w)
	}
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "含豁免接受", "--scope", "fixture")
	if got := must(t, dir, ExitOK, "change", "advance")["stage"]; got != StageRetro {
		t.Fatalf("豁免记录完整后应放行: %v", got)
	}
}

// TestACWaiverBoundToCandidate 候选变了，豁免不能默默沿用。
func TestACWaiverBoundToCandidate(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)
	must(t, dir, ExitOK, "change", "ac", "waive", "--ac", "AC-CANCEL-REPLACE",
		"--reason", "本期豁免", "--source", "human", "--scope", "本次变更")
	m := must(t, dir, ExitOK, "status")
	if acViewOf(t, m, "AC-CANCEL-REPLACE")["state"] != "waived" {
		t.Fatal("豁免应对当前候选生效")
	}
	writeFile(t, filepath.Join(dir, "app.txt"), "候选变了\n")
	m = must(t, dir, ExitOK, "status")
	v := acViewOf(t, m, "AC-CANCEL-REPLACE")
	if v["state"] == "waived" {
		t.Fatalf("候选变了之后豁免不能继续生效: %v", v)
	}
}

// TestACRevisionInvalidatesEvidence AC 内容变化要留下修订记录，相关证据按规则失效。
func TestACRevisionInvalidatesEvidence(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)
	must(t, dir, ExitOK, "check", "--name", "cancel-replace", "--environment", "integration")
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.md"), "QA 报告\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-TAKEOVER-DELETE", "--ac", "AC-RESTART-RECOVERY", "--ac", "AC-OFFLINE-HOLD", "--ac", "AC-CANCEL-REPLACE")
	m := must(t, dir, ExitOK, "status")
	if acViewOf(t, m, "AC-CANCEL-REPLACE")["state"] != "verified" {
		t.Fatal("修订前 AC-CANCEL-REPLACE 应已验证")
	}

	// 修改 AC 内容但沿用原 ID：视同语义修订，证据失效。
	edited := strings.Replace(acProjectJSON(),
		"原 OperationJob 消失后 Delete 可接管，不错误恢复旧 Pod",
		"原 OperationJob 消失后 Delete 可接管，且不得重建任何旧容器", 1)
	if edited == acProjectJSON() {
		t.Fatal("夹具替换没有生效")
	}
	writeFile(t, filepath.Join(dir, "lauren.project.json"), edited)
	m = must(t, dir, ExitOK, "status")
	v := acViewOf(t, m, "AC-TAKEOVER-DELETE")
	if v["state"] == "verified" {
		t.Fatalf("AC 修订后旧证据不能沿用: %v", v["state"])
	}
	if !strings.Contains(v["note"].(string), "修订") {
		t.Fatalf("要说明证据因 AC 修订失效: %v", v["note"])
	}
	// 触发一次落库的同步，历史里要留下哪个 AC 被修订。
	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "history")
	found := false
	for _, e := range m["history"].([]any) {
		ev := e.(map[string]any)
		if ev["kind"] == "ac-revision" && strings.Contains(ev["message"].(string), "AC-TAKEOVER-DELETE") {
			found = true
		}
	}
	if !found {
		t.Fatalf("历史要留下 AC 修订记录: %v", m["history"])
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if text := errText(m, errb); !strings.Contains(text, "AC-TAKEOVER-DELETE") {
		t.Fatalf("AC 修订后交付门禁要重新失败: %s", text)
	}
}

// TestACSkippedAndUnmapped 覆盖“全 skip”和“未映射”两种状态。
func TestACSkippedAndUnmapped(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), `{
  "schema": 1,
  "environments": ["development", "integration", "staging", "production"],
  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "red_gate": "off"},
  "checks": [
    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
    {"name": "matrix", "layer": "integration", "gate": "acceptance", "argv": ["./checks/matrix.sh"], "required": true, "environments": ["integration"], "covers": ["AC-A"]},
    {"name": "extra", "layer": "integration", "gate": "acceptance", "argv": ["./checks/extra.sh"], "required": false, "environments": ["integration"], "covers": ["AC-B"]}
  ],
  "requirements": [
    {"id": "req", "claim": "两个 AC", "min_layer": "integration", "required": true, "check": "matrix",
     "acs": [
       {"id": "AC-A", "behavior": "A 的行为"},
       {"id": "AC-B", "behavior": "B 的行为"},
       {"id": "AC-C", "behavior": "C 的行为"}
     ]}
  ]
}`)
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "matrix.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "extra.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "三种状态", "--skip", "extra=本期不覆盖 B")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "matrix", "--environment", "integration")

	m := must(t, dir, ExitOK, "status")
	if got := acViewOf(t, m, "AC-A")["state"]; got != "verified" {
		t.Fatalf("AC-A 应已验证: %v", got)
	}
	if got := acViewOf(t, m, "AC-B")["state"]; got != "skipped" {
		t.Fatalf("覆盖检查被排除出计划的 AC 应是 skipped: %v", got)
	}
	if got := acViewOf(t, m, "AC-C")["state"]; got != "uncovered" {
		t.Fatalf("没有任何映射的 AC 应是 uncovered: %v", got)
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	text := errText(m, errb)
	if !strings.Contains(text, "AC-B") || !strings.Contains(text, "AC-C") {
		t.Fatalf("门禁要分别点名被跳过和未映射的 AC: %s", text)
	}
}

// TestACFailedState 覆盖检查失败时状态是 failed，豁免不能掩盖失败。
func TestACFailedState(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	writeFile(t, filepath.Join(dir, "checks", "cancel-replace.sh"), "#!/bin/sh\nexit 1\n")
	acWalkToAccept(t, dir)
	must(t, dir, ExitCheck, "check", "--name", "cancel-replace", "--environment", "integration")
	m := must(t, dir, ExitOK, "status")
	if got := acViewOf(t, m, "AC-CANCEL-REPLACE")["state"]; got != "failed" {
		t.Fatalf("覆盖检查最新结果失败时应是 failed: %v", got)
	}
	must(t, dir, ExitOK, "change", "ac", "waive", "--ac", "AC-CANCEL-REPLACE",
		"--reason", "想掩盖失败", "--source", "human", "--scope", "本次变更")
	m = must(t, dir, ExitOK, "status")
	if got := acViewOf(t, m, "AC-CANCEL-REPLACE")["state"]; got != "failed" {
		t.Fatalf("豁免不能掩盖失败中的检查: %v", got)
	}
}

// TestACInvariantRefs 方案不变量引用的 AC 必须存在。
func TestACInvariantRefs(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	writeFile(t, filepath.Join(dir, "artifacts", "bad-plan.json"), `{"approach":"a","risks":"r","prechecks":["p"],
	  "invariants":[{"id":"INV-X","statement":"不存在的引用","covers":["AC-NOPE"]}]}`)
	must(t, dir, ExitOK, "change", "create", "--goal", "不变量")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	_, m, errb := runAt(t, dir, "change", "submit", "--artifact", "artifacts/bad-plan.json")
	if text := errText(m, errb); !strings.Contains(text, "AC-NOPE") {
		t.Fatalf("不变量引用未知 AC 要被拒绝: %s", text)
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
}

// TestACReportFlagValidation QA 报告引用的 AC 必须属于该要求，且不能既验证又未覆盖。
func TestACReportFlagValidation(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.md"), "QA 报告\n")
	_, m, errb := runAt(t, dir, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-NOPE")
	if text := errText(m, errb); !strings.Contains(text, "AC-NOPE") {
		t.Fatalf("报告引用未知 AC 要被拒绝: %s", text)
	}
	_, m, errb = runAt(t, dir, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-CANCEL-REPLACE", "--uncovered", "AC-CANCEL-REPLACE=又说没覆盖")
	if text := errText(m, errb); !strings.Contains(text, "AC-CANCEL-REPLACE") {
		t.Fatalf("同一 AC 不能既验证又未覆盖: %s", text)
	}
}

// TestACSelfQANotIndependent 高风险 AC 的 QA 腿不接受实现方自报。
func TestACSelfQANotIndependent(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)
	must(t, dir, ExitOK, "check", "--name", "cancel-replace", "--environment", "integration")
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.md"), "实现方自报\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "self", "--environment", "integration",
		"--ac", "AC-TAKEOVER-DELETE", "--ac", "AC-RESTART-RECOVERY", "--ac", "AC-OFFLINE-HOLD", "--ac", "AC-CANCEL-REPLACE")
	m := must(t, dir, ExitOK, "status")
	if got := acViewOf(t, m, "AC-CANCEL-REPLACE")["state"]; got != "qa_missing" {
		t.Fatalf("self 来源不能充当高风险 AC 的独立 QA: %v", got)
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if text := errText(m, errb); !strings.Contains(text, "独立 QA") {
		t.Fatalf("要说明缺的是独立 QA: %s", text)
	}
}

// TestACAbsentWithoutACs 没有声明 AC 的旧项目不出现覆盖视图，行为不变。
func TestACAbsentWithoutACs(t *testing.T) {
	dir := t.TempDir()
	project(t, dir, "excluded")
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "旧项目")
	m := must(t, dir, ExitOK, "status")
	if _, ok := m["ac_coverage"]; ok {
		t.Fatalf("没有 AC 的项目不应出现 ac_coverage: %v", m["ac_coverage"])
	}
}

// TestACConfigValidation 配置层面的 AC 校验。
func TestACConfigValidation(t *testing.T) {
	base := acProjectJSON()
	cases := []struct {
		name    string
		replace [2]string
		want    string
	}{
		{"重复 AC ID", [2]string{`"id": "AC-TAKEOVER-DELETE"`, `"id": "AC-CANCEL-REPLACE"`}, "重复"},
		{"未知 covers", [2]string{`"covers": ["AC-TAKEOVER-DELETE"`, `"covers": ["AC-NOPE", "AC-TAKEOVER-DELETE"`}, "AC-NOPE"},
		{"非法优先级", [2]string{`"priority": "high"}`, `"priority": "urgent"}`}, "priority"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			body := strings.Replace(base, tc.replace[0], tc.replace[1], 1)
			if body == base {
				t.Fatal("夹具替换没有生效")
			}
			writeFile(t, filepath.Join(dir, "lauren.project.json"), body)
			gitInit(t, dir)
			_, m, errb := runAt(t, dir, "status")
			if text := errText(m, errb); !strings.Contains(text, tc.want) {
				t.Fatalf("期望校验错误含 %q: %s", tc.want, text)
			}
		})
	}
	// AC 缺 behavior 也要拒绝。
	dir := t.TempDir()
	body := strings.Replace(base, `"behavior": "Replace 取消后资源收敛", `, ``, 1)
	if body == base {
		t.Fatal("夹具替换没有生效")
	}
	writeFile(t, filepath.Join(dir, "lauren.project.json"), body)
	gitInit(t, dir)
	_, m, errb := runAt(t, dir, "status")
	if text := errText(m, errb); !strings.Contains(text, "behavior") {
		t.Fatalf("AC 缺用户可观察行为要被拒绝: %s", text)
	}
	// 顺手确认合法配置能过校验。
	if err := os.WriteFile(filepath.Join(dir, "lauren.project.json"), []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	must(t, dir, ExitOK, "status")
}

// TestACUnitBranches 覆盖评估辅助函数的分支：修订 diff、状态文案、不变量校验的错误路径。
func TestACUnitBranches(t *testing.T) {
	if got := acRevisionDiff(map[string]string{"A": "1"}, map[string]string{"A": "1"}); got != "" {
		t.Fatalf("无变化应为空: %q", got)
	}
	msg := acRevisionDiff(map[string]string{"A": "1", "B": "2"}, map[string]string{"A": "3", "C": "4"})
	for _, want := range []string{"修订 A", "删除 B", "新增 C"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("diff 缺 %q: %s", want, msg)
		}
	}
	if appendNote("", "x") != "x" || appendNote("a", "x") != "a；x" || appendNote("a", "") != "a" {
		t.Fatal("appendNote 拼接不对")
	}
	for _, st := range []string{ACStateVerified, ACStateWaived, ACStateFailed, ACStateStale, ACStateNotExecuted, ACStateSkipped, ACStateUncovered, ACStateQAMissing} {
		if acStateText(st) == "" {
			t.Fatalf("状态 %s 没有文案", st)
		}
	}
	if acStateText("别的") != "别的" {
		t.Fatal("未知状态应原样返回")
	}
	if got := acGapBrief(acStatus{State: ACStateUncovered}); got == "" {
		t.Fatal("没有缺口时也要有描述")
	}
	// 非必达要求的 AC 不影响覆盖结论。
	states := []acStatus{{Req: Requirement{Required: false}, State: ACStateUncovered}}
	if !acCoverageMet(states) {
		t.Fatal("可选要求的 AC 不阻断覆盖结论")
	}

	proj := Project{Requirements: []Requirement{{ID: "r", ACs: []AcceptanceCondition{{ID: "AC-1", Behavior: "b"}}}}}
	if err := validateInvariants(map[string]any{}, proj); err != nil {
		t.Fatalf("没有 invariants 应通过: %v", err)
	}
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"不是数组", map[string]any{"invariants": "x"}, "数组"},
		{"项不是对象", map[string]any{"invariants": []any{"x"}}, "对象"},
		{"缺 id", map[string]any{"invariants": []any{map[string]any{"statement": "s"}}}, "id"},
		{"重复 id", map[string]any{"invariants": []any{
			map[string]any{"id": "I", "statement": "s"},
			map[string]any{"id": "I", "statement": "s2"},
		}}, "重复"},
		{"covers 不是数组", map[string]any{"invariants": []any{map[string]any{"id": "I", "statement": "s", "covers": "AC-1"}}}, "数组"},
		{"covers 不是字符串", map[string]any{"invariants": []any{map[string]any{"id": "I", "statement": "s", "covers": []any{1}}}}, "ID"},
	}
	for _, tc := range cases {
		if err := validateInvariants(tc.body, proj); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: 期望错误含 %q: %v", tc.name, tc.want, err)
		}
	}
	if err := validateInvariants(map[string]any{"invariants": []any{
		map[string]any{"id": "I", "statement": "s", "covers": []any{"AC-1"}},
	}}, proj); err != nil {
		t.Fatalf("合法不变量应通过: %v", err)
	}
}

// TestACWaiverVoidedByRevise 需求/方案的非纯文案修订推进 validation generation 后，
// 豁免和 QA 腿都不能沿用，要重新显式记录。
func TestACWaiverVoidedByRevise(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acWalkToAccept(t, dir)
	must(t, dir, ExitOK, "change", "ac", "waive", "--ac", "AC-CANCEL-REPLACE",
		"--reason", "本期豁免", "--source", "human", "--scope", "本次变更")
	m := must(t, dir, ExitOK, "status")
	if acViewOf(t, m, "AC-CANCEL-REPLACE")["state"] != "waived" {
		t.Fatal("修订前豁免应生效")
	}
	writeFile(t, filepath.Join(dir, "artifacts", "plan2.json"), `{"approach":"状态机收敛，补上取消路径","risks":"取消后无 owner","prechecks":["unit"],
	  "invariants":[{"id":"INV-OWNER","statement":"任何停止中的资源都有 owner","covers":["AC-CANCEL-REPLACE","AC-OFFLINE-HOLD"]}]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan2.json",
		"--impact", "implementation", "--reason", "补上取消路径", "--trigger", "真实集群发现取消后全停")
	m = must(t, dir, ExitOK, "status")
	v := acViewOf(t, m, "AC-CANCEL-REPLACE")
	if v["state"] == "waived" {
		t.Fatalf("修订推进 generation 后豁免不能沿用: %v", v["state"])
	}
	if !strings.Contains(v["note"].(string), "豁免失效") {
		t.Fatalf("要说明豁免因修订失效: %v", v["note"])
	}
	// 修订过的方案产物里引用未知 AC 同样被拒绝。
	writeFile(t, filepath.Join(dir, "artifacts", "bad-plan2.json"), `{"approach":"a","risks":"r","prechecks":["p"],
	  "invariants":[{"id":"INV-Y","statement":"坏引用","covers":["AC-NOPE"]}]}`)
	_, m, errb := runAt(t, dir, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/bad-plan2.json",
		"--impact", "implementation", "--reason", "r", "--trigger", "t")
	if text := errText(m, errb); !strings.Contains(text, "AC-NOPE") {
		t.Fatalf("revise 也要校验不变量引用: %s", text)
	}
}
