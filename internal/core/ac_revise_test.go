package core

import (
	"path/filepath"
	"strings"
	"testing"
)

// acFullEvidence 在 acWalkToAccept 之后补齐 AC-CANCEL-REPLACE 的反例检查和
// 逐项 QA 报告，让全部验收条件处于已验证状态。
func acFullEvidence(t *testing.T, dir string) {
	t.Helper()
	acWalkToAccept(t, dir)
	must(t, dir, ExitOK, "check", "--name", "cancel-replace", "--environment", "integration")
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "qa.md"), "QA 逐项验证\n")
	must(t, dir, ExitOK, "change", "report", "submit", "--requirement", "pod-ops",
		"--file", ".lauren/reports/qa.md", "--source", "external", "--environment", "integration",
		"--ac", "AC-TAKEOVER-DELETE", "--ac", "AC-RESTART-RECOVERY", "--ac", "AC-OFFLINE-HOLD", "--ac", "AC-CANCEL-REPLACE",
		"--added", "Stopped 阶段并发两次 Delete 的接管顺序")
	m := must(t, dir, ExitOK, "status")
	if got := acViewOf(t, m, "AC-CANCEL-REPLACE")["state"]; got != "verified" {
		t.Fatalf("行为证据和 QA 都补齐后 AC-CANCEL-REPLACE 应已验证: %v", got)
	}
}

// TestACRevisionSharesGenerationClock 配置里改 AC 内容与 change revise 走同一个
// EvidenceGeneration 时钟：不是两套并行的失效机制。ac-revision 事件要点名 generation。
func TestACRevisionSharesGenerationClock(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	acFullEvidence(t, dir)
	gen := must(t, dir, ExitOK, "status")["generation"].(float64)

	// 修改 AC 内容但沿用原 ID。
	edited := strings.Replace(acProjectJSON(),
		"原 OperationJob 消失后 Delete 可接管，不错误恢复旧 Pod",
		"原 OperationJob 消失后 Delete 可接管，且不得重建任何旧容器", 1)
	if edited == acProjectJSON() {
		t.Fatal("夹具替换没有生效")
	}
	writeFile(t, filepath.Join(dir, "lauren.project.json"), edited)
	// 触发一次落库的同步，让目录漂移写入历史。
	must(t, dir, ExitOK, "check", "--name", "unit")

	m := must(t, dir, ExitOK, "status")
	if got := m["generation"].(float64); got != gen+1 {
		t.Fatalf("AC 内容变化要推进与 change revise 同一个 generation: %v -> %v", gen, got)
	}
	v := acViewOf(t, m, "AC-TAKEOVER-DELETE")
	if v["state"] == "verified" {
		t.Fatalf("AC 修订后旧证据不能沿用: %v", v["state"])
	}
	if !strings.Contains(v["note"].(string), "修订") {
		t.Fatalf("要说明证据因 AC 修订失效: %v", v["note"])
	}
	m = must(t, dir, ExitOK, "history")
	found := false
	for _, e := range m["history"].([]any) {
		ev := e.(map[string]any)
		msg := ev["message"].(string)
		if ev["kind"] == "ac-revision" && strings.Contains(msg, "AC-TAKEOVER-DELETE") && strings.Contains(msg, "generation") {
			found = true
		}
	}
	if !found {
		t.Fatalf("ac-revision 历史要点名修订的 AC 和失效到的 generation: %v", m["history"])
	}
}

// TestACReviseInvalidatesQAConclusions change revise 推进 generation 后，即使 AC
// 内容本身没变，QA 逐项结论也随报告一起归档（与要求级门禁同一套身份）；所有者
// 授权的复用可以恢复报告和逐项结论，不需要重交 QA。
func TestACReviseInvalidatesQAConclusions(t *testing.T) {
	dir := t.TempDir()
	acFixture(t, dir)
	writeFile(t, filepath.Join(dir, "artifacts", "plan-v2.json"), `{"approach":"取消路径改由 owner 推导","risks":"推导缺口","prechecks":["unit"],
	  "invariants":[
	    {"id":"INV-OWNER","statement":"任何停止中的资源都有 owner","covers":["AC-CANCEL-REPLACE","AC-OFFLINE-HOLD"]},
	    {"id":"INV-TAKEOVER","statement":"同类操作可接管已消失的原操作","covers":["AC-TAKEOVER-DELETE","AC-RESTART-RECOVERY"]}
	  ]}`)
	acFullEvidence(t, dir)

	// 方案级 invariant 修订：声明 unit/matrix/cancel-replace 和 QA 报告可复核复用。
	m := must(t, dir, ExitOK, "change", "revise", "--stage", StagePlan, "--artifact", "artifacts/plan-v2.json",
		"--reason", "取消后旧状态没有属主", "--trigger", "Replace 取消卡死",
		"--impact", "invariant", "--invariants-changed", "INV-OWNER",
		"--reuse", "unit", "--reuse", "matrix", "--reuse", "cancel-replace", "--reuse", "pod-ops")
	if m["stage"] != StageBuild {
		t.Fatalf("方案修订后应回到实现与自验: %v", m["stage"])
	}

	// AC 内容没变（逐项修订号仍匹配），但报告属于修订前的身份：
	// 逐项结论与要求级报告一起归档，AC 视图不能继续显示已验证。
	m = must(t, dir, ExitOK, "status")
	v := acViewOf(t, m, "AC-CANCEL-REPLACE")
	if v["state"] == "verified" {
		t.Fatalf("修订推进 generation 后 AC 不能沿用旧结论: %v", v["state"])
	}
	qa := v["qa"].(map[string]any)
	if qa["fresh"] == true || !strings.Contains(qa["note"].(string), "修订前") {
		t.Fatalf("QA 逐项结论要随报告身份一起失效并说明原因: %v", qa)
	}

	// 修订后的流程：重新提交实现产物，所有者确认复用全部证据。
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	for _, name := range []string{"unit", "matrix", "cancel-replace", "pod-ops"} {
		must(t, dir, ExitOK, "change", "evidence", "reuse", "--name", name,
			"--analysis", "取消路径推导不变，修订不影响这条证据", "--owner-confirmed")
	}
	m = must(t, dir, ExitOK, "change", "advance")
	if m["stage"] != StageAccept {
		t.Fatalf("复用后应回到验收: %v", m["stage"])
	}

	// AC 内容没有变：复用恢复报告身份后，逐项结论重新有效，不需要重交 QA。
	m = must(t, dir, ExitOK, "status")
	v = acViewOf(t, m, "AC-CANCEL-REPLACE")
	if v["state"] != "verified" {
		t.Fatalf("复用后 AC-CANCEL-REPLACE 应恢复已验证: %v", v)
	}
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "复用证据齐了", "--scope", "fixture")
	if got := must(t, dir, ExitOK, "change", "advance")["stage"]; got != StageRetro {
		t.Fatalf("修订-复用闭环后应放行: %v", got)
	}
}

// TestACReuseDoesNotCrossACRevision 复用授权只跨越报告身份（generation/subject），
// 跨不过单条 AC 的内容修订：被复用的报告如果审的是旧版 AC，逐项结论依然失效。
// 这是 QA 报告同时绑两套字段的原因——粗身份可被授权跨越，细身份不能。
func TestACReuseDoesNotCrossACRevision(t *testing.T) {
	proj := Project{Requirements: []Requirement{{ID: "r", Check: "matrix",
		ACs: []AcceptanceCondition{{ID: "AC-1", Behavior: "新版行为"}}}}}
	ch := &Change{
		CatalogHash:        "cat",
		EvidenceGeneration: 2,
		Revisions:          []Revision{{ID: "v-1", Revision: 1, Stage: StagePlan, Impact: ImpactInvariant, Generation: 2}},
		Reuses:             []EvidenceReuse{{ID: "u-1", Name: "r", RevisionID: "v-1", Requirements: []string{"r"}, CatalogHash: "cat"}},
		Reports: []QAReport{{
			ID: "q-1", Requirement: "r", Fingerprint: "fp", SourceKind: "external",
			EvidenceGeneration: 1, ACVerified: []string{"AC-1"},
			ACRevisions: map[string]string{"AC-1": "old-revision"},
		}},
	}
	fp := Fingerprint{Kind: "ok", Hash: "fp"}
	// 复用确实跨越了粗身份：reportRevisionGate 不再拦截。
	if why := ch.reportRevisionGate(&ch.Reports[0]); why != "" {
		t.Fatalf("复用后报告身份不应再拦截: %s", why)
	}
	// 但逐项结论认的是审过的那版 AC：内容修订号不匹配就失效。
	_, ac, _ := findAC(proj, "AC-1")
	f := ch.acQA(t.TempDir(), proj, proj.Requirements[0], ac, fp)
	if f == nil || f.revMatch || f.fresh {
		t.Fatalf("旧版 AC 的逐项结论不能因复用恢复: %+v", f)
	}
	if !strings.Contains(f.note, "AC 已修订") {
		t.Fatalf("要说明结论失效是因为 AC 已修订: %s", f.note)
	}
	if f.verified() {
		t.Fatal("失效结论不能充当独立 QA")
	}
}
