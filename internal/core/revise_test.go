package core

import (
	"path/filepath"
	"strings"
	"testing"
)

// 修订夹具显式关闭 Red。理由：这里隔离的是修订门禁，不重放分类失败。
func reviseProject(t *testing.T, dir, release string) {
	t.Helper()
	project(t, dir, release)
	writeFile(t, filepath.Join(dir, "artifacts", "plan-v2.json"), `{"approach":"删除持久化状态，改由现有事实推导","risks":"推导缺口","prechecks":["unit"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "demand-v2.json"), `{"goal":"空选择要失败","acceptance":["关闭","空选择","失败路径","取消续停"],"baseline":"虚构记事"}`)
}

// reachAccept 走到验收与交付：自验通过、验收检查通过、交付已接受。
func reachAccept(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "修订")
	walkBuild(t, dir)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "接受", "--scope", "fixture")
}

func revisePlan(t *testing.T, dir string, extra ...string) map[string]any {
	t.Helper()
	args := []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--reason", "删除持久化 operation 状态", "--trigger", "取消后旧状态没有属主"}
	args = append(args, extra...)
	return must(t, dir, ExitOK, args...)
}

func factsOf(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	f, ok := m["facts"].(map[string]any)
	if !ok {
		t.Fatalf("没有 facts: %#v", m)
	}
	return f
}

// 端到端防回归：初版 QA 通过 → 架构修订 → 旧证据失效 → 新证据与复验 → 才能交付。
func TestReviseEndToEnd(t *testing.T) {
	dir := t.TempDir()
	reviseProject(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachAccept(t, dir)

	// 已经走过的方案不能用普通提交重改，必须走显式修订。
	_, m, errb := runAt(t, dir, "change", "submit", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json")
	if !strings.Contains(errText(m, errb), "change revise") {
		t.Fatalf("重交已走过的方案必须被拒绝并指向 change revise: %s", errText(m, errb))
	}

	gen := must(t, dir, ExitOK, "status")["generation"].(float64)
	m = revisePlan(t, dir,
		"--impact", "invariant", "--invariants-changed", "operation-ownership,stop-progress",
		"--invalidate", "static", "--retain", "unit", "--reuse", "interact")
	if m["stage"] != StageBuild {
		t.Fatalf("关键方案修订后不能停在验收，应回到实现与自验: %v", m["stage"])
	}
	if m["generation"].(float64) != gen+1 {
		t.Fatalf("修订应推进 validation generation: %v -> %v", gen, m["generation"])
	}
	st := must(t, dir, ExitOK, "status")
	if factsOf(t, st)["delivery_accepted"] != false {
		t.Fatal("旧交付接受不能继续放行")
	}
	for _, name := range []string{"static", "unit", "interact"} {
		if namedCheck(t, st, name)["effective_status"] == "pass" {
			t.Fatalf("旧 generation 的 %s 不能继续算通过", name)
		}
	}
	rev := st["revision"].(map[string]any)
	if rev["impact"] != "invariant" || rev["supersedes"] == "" || rev["trigger"] == "" {
		t.Fatalf("修订记录不完整: %#v", rev)
	}
	pending := rev["pending_reuse"].([]any)
	if len(pending) != 1 || pending[0] != "interact" {
		t.Fatalf("待复核复用清单不对: %#v", rev)
	}

	// 修订前的实现产物不能继续推进。
	_, m, errb = runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "重新提交「实现与自验」产物") {
		t.Fatalf("修订前的实现产物应被拦下: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")

	// 复用必须先有影响分析和所有者确认；作废或未声明的证据不能复用。
	_, m, errb = runAt(t, dir, "change", "evidence", "reuse", "--name", "interact", "--analysis", "交互路径不受状态删除影响")
	if !strings.Contains(errText(m, errb), "owner-confirmed") {
		t.Fatalf("没有所有者确认不能复用: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "evidence", "reuse", "--name", "interact", "--owner-confirmed")
	if !strings.Contains(errText(m, errb), "analysis") {
		t.Fatalf("没有影响分析不能复用: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "evidence", "reuse", "--name", "static", "--analysis", "x", "--owner-confirmed")
	if !strings.Contains(errText(m, errb), "reusable_after_review") {
		t.Fatalf("未声明复用的证据不能复用: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", "interact",
		"--analysis", "交互路径不经持久化状态，修订不影响这条证据", "--owner-confirmed")
	_, m, errb = runAt(t, dir, "change", "evidence", "reuse", "--name", "interact",
		"--analysis", "重复复用", "--owner-confirmed")
	if !strings.Contains(errText(m, errb), "已经复用过") {
		t.Fatalf("同一证据不能复用两次: %s", errText(m, errb))
	}

	// 新 generation 的自验证据，加上被授权复用的验收证据，才能重新交付。
	must(t, dir, ExitOK, "check", "--name", "static")
	must(t, dir, ExitOK, "check", "--name", "unit")
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("自验重跑后应回到验收: %v", m["stage"])
	}
	st = must(t, dir, ExitOK, "status")
	if namedCheck(t, st, "interact")["effective_status"] != "pass" {
		t.Fatalf("授权复用后旧验收证据应继续有效: %#v", namedCheck(t, st, "interact"))
	}
	if len(st["evidence_reuses"].([]any)) != 1 {
		t.Fatalf("状态应给出复用依据: %#v", st)
	}
	_, m, errb = runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "交付尚未被接受") {
		t.Fatalf("旧交付接受作废后必须重新接受: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "复验通过", "--scope", "fixture")
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("新证据齐全后才能交付")
	}

	// 历史没有被覆盖：旧运行、修订记录和复用依据都可查询。
	hist := must(t, dir, ExitOK, "history")
	var sawRevise, sawReuse bool
	for _, e := range hist["history"].([]any) {
		kind := e.(map[string]any)["kind"]
		sawRevise = sawRevise || kind == "revise"
		sawReuse = sawReuse || kind == "evidence-reuse"
	}
	if !sawRevise || !sawReuse {
		t.Fatal("历史必须记录修订和复用事件")
	}
}

// 纯文案修订：不推进 generation、不换阶段、不动证据。
func TestReviseCopyKeepsEvidence(t *testing.T) {
	dir := t.TempDir()
	reviseProject(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachAccept(t, dir)
	gen := must(t, dir, ExitOK, "status")["generation"].(float64)
	m := revisePlan(t, dir, "--impact", "copy", "--trigger", "")
	if m["stage"] != StageAccept {
		t.Fatalf("纯文案修订不应换阶段: %v", m["stage"])
	}
	if m["generation"].(float64) != gen {
		t.Fatalf("纯文案修订不应推进 generation: %v", m["generation"])
	}
	st := must(t, dir, ExitOK, "status")
	if factsOf(t, st)["delivery_accepted"] != true {
		t.Fatal("纯文案修订不能作废交付接受")
	}
	if namedCheck(t, st, "interact")["effective_status"] != "pass" {
		t.Fatal("纯文案修订不能作废检查证据")
	}
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("纯文案修订后应能直接交付")
	}
}

// 实现细节修订：推进 generation 并回到实现与自验，但没有需求/不变量变化。
func TestReviseImplementationRollsBack(t *testing.T) {
	dir := t.TempDir()
	reviseProject(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachAccept(t, dir)
	m := revisePlan(t, dir, "--impact", "implementation")
	if m["stage"] != StageBuild || m["generation"].(float64) != 1 {
		t.Fatalf("实现细节修订应回到实现并推进 generation: %v %v", m["stage"], m["generation"])
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "重新提交「实现与自验」产物") {
		t.Fatalf("实现产物必须重新提交: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "static")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	_, m, errb = runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "interact") {
		t.Fatalf("未复用的验收证据必须重跑: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "重验", "--scope", "fixture")
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("重跑验收后才能交付")
	}
}

// 需求修订：回到制定方案，方案必须按新需求重交，实现产物也要跟着重交。
func TestReviseDemandBarrier(t *testing.T) {
	dir := t.TempDir()
	reviseProject(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "需求修订")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "static")
	must(t, dir, ExitOK, "check", "--name", "unit")

	m := must(t, dir, ExitOK, "change", "revise", "--stage", StageDemand, "--artifact", "artifacts/demand-v2.json",
		"--impact", "invariant", "--reason", "补取消续停要求", "--trigger", "真实集群发现取消后永久停止",
		"--requirements-changed", "AC-CANCEL,AC-TAKEOVER")
	if m["stage"] != StagePlan {
		t.Fatalf("需求修订后应回到制定方案: %v", m["stage"])
	}
	_, m, errb := runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "重新提交「制定方案」产物") {
		t.Fatalf("需求修订后旧方案不能推进: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan-v2.json")
	must(t, dir, ExitOK, "change", "advance")
	_, m, errb = runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "重新提交「实现与自验」产物") {
		t.Fatalf("需求修订后旧实现产物不能推进: %s", errText(m, errb))
	}
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	// 重交下游产物推进 generation 不影响修订屏障本身。
	must(t, dir, ExitOK, "check", "--name", "static")
	must(t, dir, ExitOK, "check", "--name", "unit")
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageAccept {
		t.Fatal("新产物和新自验齐全后应能回到验收")
	}
}

// QA 报告绑 generation 和需求/方案身份：修订前记录的 pass 只作归档。
func TestReviseQAReportArchived(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), `{
	  "schema": 1,
	  "environments": ["development", "integration", "staging", "production"],
	  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "reports_dir": ".lauren/reports", "red_gate": "off"},
	  "checks": [
	    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
	    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
	  ],
	  "requirements": [{"id": "click", "claim": "保存", "min_layer": "interaction", "required": true, "check": "interact", "independent": true, "requires_report": true}]
	}`)
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan-v2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "报告失效")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.txt"), "first\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "click", "--file", ".lauren/reports/qa.txt", "--source", "external", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "接受", "--scope", "fixture")

	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "invariant", "--reason", "换推导方案", "--trigger", "旧状态没有属主",
		"--invariants-changed", "operation-ownership", "--reuse", "interact", "--reuse", "click")
	st := must(t, dir, ExitOK, "status")
	rep := st["reports"].([]any)[0].(map[string]any)
	if rep["fresh"] != false || !strings.Contains(rep["note"].(string), "只作归档") {
		t.Fatalf("修订前的 QA 报告只能归档: %#v", rep)
	}
	// 重新走一遍：实现产物、自验、复用授权。
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", "interact", "--analysis", "交互不受影响", "--owner-confirmed")
	must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", "click", "--analysis", "报告审查的交互路径未变", "--owner-confirmed")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "复验", "--scope", "fixture")
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("复用的报告和新证据齐全后才能交付")
	}

	// 同一身份重新提交的报告属于新 generation；旧报告仍只读保留。
	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "lauren.project.json"), `{
	  "schema": 1,
	  "environments": ["development", "integration", "staging", "production"],
	  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "reports_dir": ".lauren/reports", "red_gate": "off"},
	  "checks": [
	    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
	    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
	  ],
	  "requirements": [{"id": "click", "claim": "保存", "min_layer": "interaction", "required": true, "check": "interact", "independent": true, "requires_report": true}]
	}`)
	writeFile(t, filepath.Join(dir2, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan-v2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir2)
	must(t, dir2, ExitOK, "change", "create", "--goal", "报告重交")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir2, ExitOK, "check", "--name", "unit")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir2, ExitOK, "check", "--name", "interact", "--environment", "integration")
	writeFile(t, filepath.Join(dir2, ".lauren", "reports", "qa.txt"), "first\n")
	must(t, dir2, ExitOK, "change", "report", "submit", "--requirement", "click", "--file", ".lauren/reports/qa.txt", "--source", "external", "--environment", "integration")
	must(t, dir2, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "接受", "--scope", "fixture")
	must(t, dir2, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "implementation", "--reason", "实现细节", "--trigger", "评审意见")
	// 晚到的旧报告不能覆盖当前 verdict；按新身份重交才行。
	st = must(t, dir2, ExitOK, "status")
	if st["reports"].([]any)[0].(map[string]any)["fresh"] != false {
		t.Fatal("修订前记录的报告不能充当当前 generation 的验收")
	}
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir2, ExitOK, "check", "--name", "unit")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir2, ExitOK, "change", "report", "submit", "--requirement", "click", "--file", ".lauren/reports/qa.txt", "--source", "external", "--environment", "integration")
	must(t, dir2, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "复验", "--scope", "fixture")
	if must(t, dir2, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("按修订后的需求/方案重交报告后才能交付")
	}
}

// 发布读回绑 integration 和 generation：修订后旧读回失效，集成记录不被伪造。
func TestReviseReleaseReadbackInvalid(t *testing.T) {
	dir := t.TempDir()
	withReadback := `[
	  {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
	  {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration", "staging"]},
	  {"name": "version", "layer": "release_readback", "gate": "release", "argv": ["./checks/read-version.sh"], "required": true, "environments": ["staging", "production"]}
	]`
	releaseReadyProject(t, dir, withReadback)
	enterRelease(t, dir)
	must(t, dir, ExitOK, "check", "--name", "version", "--environment", "staging")
	if factsOf(t, must(t, dir, ExitOK, "status"))["release_verified"] != true {
		t.Fatal("修订前读回应通过")
	}
	writeFile(t, filepath.Join(dir, "artifacts", "plan-v2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	m := must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "invariant", "--reason", "架构修订", "--trigger", "旧方案有反例", "--invariants-changed", "ownership")
	if m["stage"] != StageBuild {
		t.Fatalf("发布阶段修订关键方案应回到实现与自验: %v", m["stage"])
	}
	st := must(t, dir, ExitOK, "status")
	if factsOf(t, st)["release_verified"] != false || factsOf(t, st)["release_declared"] != false {
		t.Fatal("旧发布读回和发布声明不能继续放行")
	}
	if namedCheck(t, st, "version")["effective_status"] != "stale" {
		t.Fatalf("旧读回应失效: %#v", namedCheck(t, st, "version"))
	}
	merge := st["merge"].(map[string]any)
	if merge["withdrawn"] != false {
		t.Fatal("修订不能伪造一条从未发生的撤回")
	}
	if st["release_hold"] != true {
		t.Fatal("共享环境占用要保留到人处理")
	}
}

// 修订的参数校验：影响策略、触发问题、处置名单都不能乱写。
func TestReviseValidation(t *testing.T) {
	dir := t.TempDir()
	reviseProject(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "校验")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "check", "--name", "unit")

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"只改需求和方案", []string{"change", "revise", "--stage", StageBuild, "--artifact", "artifacts/impl.json", "--impact", "copy", "--reason", "x"}, "只修订"},
		{"影响策略合法", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "major", "--reason", "x"}, "--impact"},
		{"原因必填", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "copy"}, "--reason"},
		{"触发问题必填", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x"}, "--trigger"},
		{"invariant要列变化", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "invariant", "--reason", "x", "--trigger", "y"}, "requirements-changed"},
		{"变化不能记成实现细节", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x", "--trigger", "y", "--invariants-changed", "a"}, "invariant"},
		{"纯文案没有处置", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "copy", "--reason", "x", "--invalidate", "unit"}, "纯文案"},
		{"处置要指向真证据", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x", "--trigger", "y", "--reuse", "nope"}, "不存在"},
		{"作废和复用互斥", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x", "--trigger", "y", "--invalidate", "unit", "--reuse", "unit"}, "不能既作废又可复用"},
		{"作废和保留互斥", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x", "--trigger", "y", "--invalidate", "unit", "--retain", "unit"}, "不能既作废又保留"},
		{"保留和复用互斥", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x", "--trigger", "y", "--retain", "unit", "--reuse", "unit"}, "不能既保留又可复用"},
		{"名单不能重复", []string{"change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json", "--impact", "implementation", "--reason", "x", "--trigger", "y", "--invalidate", "unit", "--invalidate", "unit"}, "重复"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, m, errb := runAt(t, dir, tc.args...)
			if !strings.Contains(errText(m, errb), tc.want) {
				t.Fatalf("期望包含 %q: %s", tc.want, errText(m, errb))
			}
		})
	}

	// 还没有产物时不能修订；没有修订记录时不能复用。
	_, m, errb := runAt(t, dir, "change", "revise", "--stage", StageDemand, "--artifact", "artifacts/demand-v2.json",
		"--impact", "copy", "--reason", "x", "--id", "c-nope")
	if !strings.Contains(errText(m, errb), "找不到变更") {
		t.Fatalf("不存在的变更: %s", errText(m, errb))
	}
	empty := t.TempDir()
	project(t, empty, ReleaseExcluded)
	gitInit(t, empty)
	must(t, empty, ExitOK, "change", "create", "--goal", "空")
	_, m, errb = runAt(t, empty, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan.json", "--impact", "copy", "--reason", "x")
	if !strings.Contains(errText(m, errb), "第一次提交") {
		t.Fatalf("没有产物时应指向 change submit: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, empty, "change", "evidence", "reuse", "--name", "unit", "--analysis", "x", "--owner-confirmed")
	if !strings.Contains(errText(m, errb), "修订记录") {
		t.Fatalf("没有修订不能复用: %s", errText(m, errb))
	}
}

// subjectStageHash 的边界：没有产物时没有身份；旧数据里修订缺 Hash 时回退到
// 已知的最近产物 hash。
func TestSubjectStageHashEdges(t *testing.T) {
	c := &Change{}
	if c.subjectStageHash(StagePlan) != "" {
		t.Fatal("没有产物时不应有身份")
	}
	c.Artifacts = []Artifact{{Stage: StagePlan, Revisions: []ArtifactRev{{Hash: "h1"}, {Hash: "h2"}}}}
	if got := c.subjectStageHash(StagePlan); got != "h2" {
		t.Fatalf("没有修订时用最新产物 hash: %s", got)
	}
	c.Revisions = []Revision{{Stage: StagePlan, Impact: ImpactImplementation, Supersedes: "h1"}}
	if got := c.subjectStageHash(StagePlan); got != "h2" {
		t.Fatalf("旧数据缺 Hash 时回退到最新产物 hash: %s", got)
	}
	c.Revisions = append(c.Revisions, Revision{Stage: StagePlan, Impact: ImpactCopy, Supersedes: "h2", Hash: "h3"})
	c.Artifacts[0].Revisions = append(c.Artifacts[0].Revisions, ArtifactRev{Hash: "h3"})
	if got := c.subjectStageHash(StagePlan); got != "h2" {
		t.Fatalf("纯文案修订不改变身份: %s", got)
	}
	c.Revisions = append(c.Revisions, Revision{Stage: StageDemand, Impact: ImpactCopy, Supersedes: "x", Hash: "y"})
	if got := c.subjectStageHash(StagePlan); got != "h2" {
		t.Fatalf("其他阶段的修订不影响本阶段身份: %s", got)
	}
}

// 纯文案修订 + requires_report：报告绑定的需求/方案身份不因错别字修订改变，
// 修订前提交的 QA 报告继续有效，不需要重交。
func TestReviseCopyKeepsReport(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), `{
	  "schema": 1,
	  "environments": ["development", "integration", "staging", "production"],
	  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "reports_dir": ".lauren/reports", "red_gate": "off"},
	  "checks": [
	    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
	    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
	  ],
	  "requirements": [{"id": "click", "claim": "保存", "min_layer": "interaction", "required": true, "check": "interact", "independent": true, "requires_report": true}]
	}`)
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan-v2.json"), `{"approach":"a（修正错别字）","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "文案修订")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.txt"), "first\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "click", "--file", ".lauren/reports/qa.txt", "--source", "external", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "接受", "--scope", "fixture")

	// 只做纯文案修订：报告必须保持新鲜，验收门禁不被卡。
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "copy", "--reason", "修正错别字")
	st := must(t, dir, ExitOK, "status")
	rep := st["reports"].([]any)[0].(map[string]any)
	if rep["fresh"] != true {
		t.Fatalf("纯文案修订不能让 QA 报告失效: %#v", rep)
	}
	if factsOf(t, st)["delivery_accepted"] != true {
		t.Fatal("纯文案修订不能作废交付接受")
	}
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("纯文案修订后应能直接交付")
	}

	// 需求侧的纯文案修订同样不动报告身份。
	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "lauren.project.json"), `{
	  "schema": 1,
	  "environments": ["development", "integration", "staging", "production"],
	  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "reports_dir": ".lauren/reports", "red_gate": "off"},
	  "checks": [
	    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
	    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
	  ],
	  "requirements": [{"id": "click", "claim": "保存", "min_layer": "interaction", "required": true, "check": "interact", "independent": true, "requires_report": true}]
	}`)
	writeFile(t, filepath.Join(dir2, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "demand-v2.json"), `{"goal":"g（润色）","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan-v2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan-v3.json"), `{"approach":"a3","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir2)
	must(t, dir2, ExitOK, "change", "create", "--goal", "身份连续性")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir2, ExitOK, "check", "--name", "unit")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir2, ExitOK, "check", "--name", "interact", "--environment", "integration")

	// 非纯文案修订改变身份后按新身份重交报告，随后的纯文案修订不能再次推翻它。
	must(t, dir2, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "implementation", "--reason", "实现细节", "--trigger", "评审意见")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir2, ExitOK, "check", "--name", "unit")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "check", "--name", "interact", "--environment", "integration")
	writeFile(t, filepath.Join(dir2, ".lauren", "reports", "qa.txt"), "first\n")
	must(t, dir2, ExitOK, "change", "report", "submit", "--requirement", "click", "--file", ".lauren/reports/qa.txt", "--source", "external", "--environment", "integration")
	must(t, dir2, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "复验", "--scope", "fixture")
	must(t, dir2, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v3.json",
		"--impact", "copy", "--reason", "润色措辞")
	must(t, dir2, ExitOK, "change", "revise", "--stage", StageDemand, "--artifact", "artifacts/demand-v2.json",
		"--impact", "copy", "--reason", "需求文档润色")
	st = must(t, dir2, ExitOK, "status")
	rep = st["reports"].([]any)[0].(map[string]any)
	if rep["fresh"] != true {
		t.Fatalf("非纯文案修订后的连续纯文案修订不能让报告再次失效: %#v", rep)
	}
	if must(t, dir2, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("纯文案修订后应能直接交付")
	}
}

// 再次修订会推翻上一次的复用授权；检查目录变化同样让复用失效。
func TestReviseReuseExpires(t *testing.T) {
	dir := t.TempDir()
	reviseProject(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachAccept(t, dir)
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "invariant", "--reason", "第一次修订", "--trigger", "反例",
		"--invariants-changed", "ownership", "--reuse", "interact")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", "interact", "--analysis", "不受影响", "--owner-confirmed")
	writeFile(t, filepath.Join(dir, "artifacts", "plan-v3.json"), `{"approach":"再换方案","risks":"r","prechecks":["p"]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v3.json",
		"--impact", "invariant", "--reason", "第二次修订", "--trigger", "又有反例", "--invariants-changed", "stop-progress")
	st := must(t, dir, ExitOK, "status")
	if namedCheck(t, st, "interact")["effective_status"] == "pass" {
		t.Fatal("再次修订后，针对上一次修订的复用授权必须失效")
	}
	_, m, errb := runAt(t, dir, "change", "evidence", "reuse", "--name", "interact", "--analysis", "旧授权", "--owner-confirmed")
	if !strings.Contains(errText(m, errb), "reusable_after_review") {
		t.Fatalf("第二次修订没有声明时，旧复用授权不能续命: %s", errText(m, errb))
	}

	// 检查目录变化（所有者确认的计划变更）同样推翻复用授权。
	dir2 := t.TempDir()
	writeFile(t, filepath.Join(dir2, "lauren.project.json"), `{
	  "schema": 1,
	  "environments": ["development", "integration", "staging", "production"],
	  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "red_gate": "off"},
	  "checks": [
	    {"name": "static", "layer": "static", "gate": "self_verification", "argv": ["./checks/static.sh"], "required": true},
	    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
	    {"name": "lint", "layer": "static", "gate": "self_verification", "argv": ["./checks/static.sh"], "required": false},
	    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
	  ],
	  "requirements": [{"id": "click", "claim": "真实交互", "min_layer": "interaction", "required": true, "check": "interact", "independent": true}]
	}`)
	writeFile(t, filepath.Join(dir2, "checks", "static.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir2, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "plan-v2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir2, "artifacts", "accept.json"), `{"summary":"a"}`)
	gitInit(t, dir2)
	must(t, dir2, ExitOK, "change", "create", "--goal", "目录变化", "--skip", "lint=先不跑")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir2, ExitOK, "check", "--name", "static")
	must(t, dir2, ExitOK, "check", "--name", "unit")
	must(t, dir2, ExitOK, "change", "advance")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir2, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir2, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--impact", "invariant", "--reason", "修订", "--trigger", "反例", "--invariants-changed", "ownership", "--reuse", "interact")
	must(t, dir2, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir2, ExitOK, "change", "evidence", "reuse", "--name", "interact", "--analysis", "不受影响", "--owner-confirmed")
	must(t, dir2, ExitOK, "change", "plan", "propose", "--include", "lint")
	must(t, dir2, ExitOK, "change", "plan", "confirm", "--owner-confirmed")
	st = must(t, dir2, ExitOK, "status")
	if namedCheck(t, st, "interact")["effective_status"] == "pass" {
		t.Fatal("检查目录变化后，复用授权不能让旧证据复活")
	}
}
