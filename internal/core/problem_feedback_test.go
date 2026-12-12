package core

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// reachRetro 走完需求到验收，停在复盘与改进。夹具的 red_gate 是 off，只隔离复盘门禁。
func reachRetro(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "复盘反馈")
	walkBuild(t, dir)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "接受", "--scope", "fixture")
	if m := must(t, dir, ExitOK, "change", "advance"); m["stage"] != StageRetro {
		t.Fatalf("应进入复盘，得到 %v", m["stage"])
	}
}

func problemIDAt(t *testing.T, m map[string]any, i int) string {
	t.Helper()
	pbs, ok := m["problems"].([]any)
	if !ok || len(pbs) <= i {
		t.Fatalf("没有第 %d 个问题: %#v", i, m["problems"])
	}
	return pbs[i].(map[string]any)["id"].(string)
}

func problemByID(t *testing.T, m map[string]any, id string) map[string]any {
	t.Helper()
	for _, raw := range m["problems"].([]any) {
		pv := raw.(map[string]any)
		if pv["id"] == id {
			return pv
		}
	}
	t.Fatalf("视图中没有问题 %s", id)
	return nil
}

func improvementByTarget(t *testing.T, pv map[string]any, target string) map[string]any {
	t.Helper()
	for _, raw := range pv["improvements"].([]any) {
		iv := raw.(map[string]any)
		if iv["target"] == target {
			return iv
		}
	}
	t.Fatalf("问题 %#v 没有 target=%s 的改进", pv["id"], target)
	return nil
}

func TestRetroRequiresEscapeAnalysis(t *testing.T) {
	dir := t.TempDir()
	project(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachRetro(t, dir)
	m := must(t, dir, ExitOK, "change", "problem", "add", "--title", "取消后卡死", "--layer", "unit", "--symptom", "资源无 owner", "--disposition", "implemented", "--reason", "已修复")
	pid := problemIDAt(t, m, 0)
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/retro.json")
	_, m, errb := runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "逃逸点") {
		t.Fatalf("缺逃逸点分析不能关闭复盘: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "analyze", "--problem", pid, "--escape", "test_gap", "--escape-why", "单元测试没有取消路径")
	if !strings.Contains(errText(m, errb), "根因") {
		t.Fatalf("分析缺根因应拒绝: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "analyze", "--problem", pid, "--root-cause", "状态机漏了取消分支", "--escape", "拍脑袋", "--escape-why", "没测")
	if !strings.Contains(errText(m, errb), "逃逸点") {
		t.Fatalf("未知逃逸点分类应拒绝: %s", errText(m, errb))
	}
	m = must(t, dir, ExitOK, "change", "problem", "analyze", "--problem", pid, "--root-cause", "状态机漏了取消分支", "--escape", "test_gap", "--escape-why", "单元测试没有取消路径")
	pv := problemByID(t, m, pid)
	if pv["escape_point"] != "test_gap" || pv["root_cause"] != "状态机漏了取消分支" || pv["escape_why"] != "单元测试没有取消路径" {
		t.Fatalf("分析字段没有落到视图: %#v", pv)
	}
	if m := must(t, dir, ExitOK, "change", "advance"); m["status"] != StatusClosed {
		t.Fatalf("分析补齐后应能关闭复盘: %#v", m["status"])
	}
}

func TestRetroRejectedProblemNeedsNoAnalysis(t *testing.T) {
	dir := t.TempDir()
	project(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachRetro(t, dir)
	must(t, dir, ExitOK, "change", "problem", "add", "--title", "误报", "--disposition", "rejected", "--reason", "不是缺陷")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/retro.json")
	if m := must(t, dir, ExitOK, "change", "advance"); m["status"] != StatusClosed {
		t.Fatal("rejected 的问题不要求逃逸点分析")
	}
}

// acProject 带一条有验收条件的要求，用来测问题与 AC 的关联。red_gate 显式 off：这里不测 Red。
func acProject(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), `{
	  "schema": 1,
	  "environments": ["development", "integration", "staging", "production"],
	  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "red_gate": "off"},
	  "checks": [
	    {"name": "static", "layer": "static", "gate": "self_verification", "argv": ["./checks/static.sh"], "required": true, "environments": ["development", "integration"]},
	    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true, "environments": ["development", "integration"], "covers": ["AC-CANCEL"]},
	    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration", "staging"]}
	  ],
	  "requirements": [
	    {"id": "ops", "claim": "取消行为可追踪", "min_layer": "unit", "required": true, "check": "unit",
	     "acs": [{"id": "AC-CANCEL", "behavior": "取消后资源收敛"}]}
	  ]
	}`)
	writeFile(t, filepath.Join(dir, "checks", "static.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "retro.json"), `{"summary":"s"}`)
}

func TestProblemLinkage(t *testing.T) {
	dir := t.TempDir()
	acProject(t, dir)
	gitInit(t, dir)
	reachRetro(t, dir)
	_, m, errb := runAt(t, dir, "change", "problem", "add", "--title", "关联失败", "--ac", "AC-NOPE")
	if !strings.Contains(errText(m, errb), "AC-NOPE") {
		t.Fatalf("不存在的 AC 应拒绝: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "add", "--title", "关联失败", "--escape", "qa_coverage")
	if !strings.Contains(errText(m, errb), "根因") {
		t.Fatalf("只给逃逸点不给根因应拒绝: %s", errText(m, errb))
	}
	m = must(t, dir, ExitOK, "change", "problem", "add",
		"--title", "真实集群才发现取消卡死", "--layer", "unit", "--symptom", "取消后卡死",
		"--ac", "AC-CANCEL", "--source", "cluster_qa", "--report", "qa-2026-11-30",
		"--root-cause", "状态机漏分支", "--escape", "qa_coverage", "--escape-why", "QA 只覆盖实现方矩阵",
		"--disposition", "implemented", "--reason", "已修复")
	pid := problemIDAt(t, m, 0)
	pv := problemByID(t, m, pid)
	if pv["source"] != "cluster_qa" || pv["report"] != "qa-2026-11-30" || pv["escape_point"] != "qa_coverage" {
		t.Fatalf("链接字段没有落到视图: %#v", pv)
	}
	acs, ok := pv["acs"].([]any)
	if !ok || len(acs) != 1 || acs[0] != "AC-CANCEL" {
		t.Fatalf("AC 关联没有落到视图: %#v", pv)
	}
	st := must(t, dir, ExitOK, "status")
	libs, err := loadLibrary(dir)
	if err != nil || len(libs) != 1 {
		t.Fatalf("问题库: %v %d", err, len(libs))
	}
	pb := libs[0]
	oc := pb.Occurrences[0]
	if oc.ChangeID != st["id"].(string) {
		t.Fatalf("出现记录应关联变更: %#v", oc)
	}
	fp := st["candidate"].(map[string]any)["hash"].(string)
	if oc.Fingerprint == "" || oc.Fingerprint != fp {
		t.Fatalf("出现记录应关联当时的候选指纹: %#v vs %s", oc, fp)
	}
	if gen := st["generation"].(float64); oc.Generation != int(gen) {
		t.Fatalf("出现记录应关联当时的 validation generation: %#v vs %v", oc, gen)
	}
	// analyze 补充关联第二条 AC 形式的线索被拒绝：AC-CANCEL 已关联，不能重复
	_, m, errb = runAt(t, dir, "change", "problem", "analyze", "--problem", pid,
		"--root-cause", "状态机漏分支", "--escape", "qa_coverage", "--escape-why", "QA 只覆盖实现方矩阵", "--ac", "AC-CANCEL")
	if errText(m, errb) != "" && !strings.Contains(errText(m, errb), "重复") {
		// 允许幂等或明确重复报错，但不允许别的失败
		if !strings.Contains(errText(m, errb), "重复") {
			t.Fatalf("重复关联 AC 只能幂等或报重复: %s", errText(m, errb))
		}
	}
}

func TestProblemImprovements(t *testing.T) {
	dir := t.TempDir()
	project(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	must(t, dir, ExitOK, "change", "create", "--goal", "改进资产")
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 1\n")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitCheck, "check", "--name", "unit") // 旧缺陷在反例下真实失败
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	must(t, dir, ExitOK, "check", "--name", "static")
	must(t, dir, ExitOK, "check", "--name", "unit") // 修复候选通过
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "接受", "--scope", "fixture")
	must(t, dir, ExitOK, "change", "advance")

	m := must(t, dir, ExitOK, "change", "problem", "add", "--title", "取消后卡死", "--layer", "unit", "--symptom", "资源无 owner",
		"--target-check", "unit", "--disposition", "implemented", "--reason", "已修复")
	pid := problemIDAt(t, m, 0)
	must(t, dir, ExitOK, "change", "problem", "analyze", "--problem", pid, "--root-cause", "状态机漏分支", "--escape", "test_gap", "--escape-why", "没有取消路径用例")

	_, m, errb := runAt(t, dir, "change", "problem", "improve", "--problem", pid, "--kind", "check", "--target", "ghost")
	if !strings.Contains(errText(m, errb), "已有的检查") {
		t.Fatalf("确定性改进必须指向已有检查: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "improve", "--problem", pid, "--kind", "咒语", "--target", "x")
	if !strings.Contains(errText(m, errb), "kind") {
		t.Fatalf("未知改进种类应拒绝: %s", errText(m, errb))
	}
	m = must(t, dir, ExitOK, "change", "problem", "improve", "--problem", pid, "--kind", "qa_checklist", "--target", "取消类操作复核单", "--note", "QA 逐项问取消路径")
	pv := problemByID(t, m, pid)
	hint := improvementByTarget(t, pv, "取消类操作复核单")
	if hint["enforced"] != false || hint["verified"] != false {
		t.Fatalf("提示类改进不具强制力，登记时未验证: %#v", hint)
	}
	hintID := hint["id"].(string)
	m = must(t, dir, ExitOK, "change", "problem", "improve", "--problem", pid, "--kind", "check", "--target", "unit")
	unitImp := improvementByTarget(t, problemByID(t, m, pid), "unit")
	if unitImp["enforced"] != true || unitImp["verified"] != true || unitImp["verify_how"] == "" {
		t.Fatalf("已有失败再通过证据的确定性改进应在登记时标验证: %#v", unitImp)
	}
	m = must(t, dir, ExitOK, "change", "problem", "improve", "--problem", pid, "--kind", "check", "--target", "static")
	staticImp := improvementByTarget(t, problemByID(t, m, pid), "static")
	if staticImp["verified"] != false {
		t.Fatalf("没有失败证据的检查不能宣称验证: %#v", staticImp)
	}
	_, m, errb = runAt(t, dir, "change", "problem", "improve", "--problem", pid, "--kind", "check", "--target", "unit")
	if !strings.Contains(errText(m, errb), "同样的改进") {
		t.Fatalf("重复登记同一改进应拒绝: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "apply", "--problem", pid, "--improvement", hintID)
	if !strings.Contains(errText(m, errb), "后续") {
		t.Fatalf("同一变更里的应用不算后续应用: %s", errText(m, errb))
	}

	// static 先失败后通过，problem verify 会标记对应确定性改进。
	writeFile(t, filepath.Join(dir, "checks", "static.sh"), "#!/bin/sh\nexit 1\n")
	must(t, dir, ExitCheck, "check", "--name", "static")
	writeFile(t, filepath.Join(dir, "checks", "static.sh"), "#!/bin/sh\nexit 0\n")
	must(t, dir, ExitOK, "check", "--name", "static")
	m = must(t, dir, ExitOK, "change", "problem", "verify", "--problem", pid, "--check", "static")
	staticImp = improvementByTarget(t, problemByID(t, m, pid), "static")
	if staticImp["verified"] != true {
		t.Fatalf("fail→pass 证据应标记确定性改进已验证: %#v", staticImp)
	}

	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/retro.json")
	if m := must(t, dir, ExitOK, "change", "advance"); m["status"] != StatusClosed {
		t.Fatal("应能关闭")
	}

	// 后续变更应用提示类改进，改进才算验证。
	must(t, dir, ExitOK, "change", "create", "--goal", "后续变更")
	must(t, dir, ExitOK, "change", "problem", "apply", "--problem", pid, "--improvement", hintID)
	_, m, errb = runAt(t, dir, "change", "problem", "apply", "--problem", pid, "--improvement", hintID)
	if !strings.Contains(errText(m, errb), "已经记录") {
		t.Fatalf("重复应用应拒绝: %s", errText(m, errb))
	}
	_, lm, _ := runAt(t, dir, "problems", "list")
	var found map[string]any
	for _, raw := range lm["problems"].([]any) {
		p := raw.(map[string]any)
		if p["id"] == pid {
			found = p
		}
	}
	if found == nil {
		t.Fatalf("problems list 应包含 %s: %#v", pid, lm)
	}
	hint = improvementByTarget(t, found, "取消类操作复核单")
	if hint["verified"] != true {
		t.Fatalf("提示类改进被后续变更应用后应标验证: %#v", hint)
	}
	applied := hint["applied_to"].([]any)
	if len(applied) != 1 {
		t.Fatalf("应用记录应包含后续变更: %#v", hint)
	}
}

func TestProblemFeedbackEdgeCases(t *testing.T) {
	dir := t.TempDir()
	project(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachRetro(t, dir)
	m := must(t, dir, ExitOK, "change", "problem", "add", "--title", "取消后卡死", "--disposition", "later", "--reason", "先记下")
	pid := problemIDAt(t, m, 0)

	// analyze 找不到问题、improve/apply 找不到问题或改进，都要明确报错。
	_, m, errb := runAt(t, dir, "change", "problem", "analyze", "--problem", "p-none", "--root-cause", "r", "--escape", "test_gap", "--escape-why", "w")
	if !strings.Contains(errText(m, errb), "找不到问题") {
		t.Fatalf("analyze 未知问题: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "improve", "--problem", "p-none", "--kind", "skill_hint", "--target", "x")
	if !strings.Contains(errText(m, errb), "找不到问题") {
		t.Fatalf("improve 未知问题: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "change", "problem", "apply", "--problem", pid, "--improvement", "i-none")
	if !strings.Contains(errText(m, errb), "没有改进") {
		t.Fatalf("apply 未知改进: %s", errText(m, errb))
	}
	// analyze 可以补充来源和原始报告。
	m = must(t, dir, ExitOK, "change", "problem", "analyze", "--problem", pid, "--root-cause", "r", "--escape", "test_gap", "--escape-why", "w",
		"--source", "independent_qa", "--report", "qa-round-2")
	pv := problemByID(t, m, pid)
	if pv["source"] != "independent_qa" || pv["report"] != "qa-round-2" {
		t.Fatalf("analyze 应补充来源和报告: %#v", pv)
	}
	// 单个汉字也能检索。
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/retro.json")
	must(t, dir, ExitOK, "change", "advance")
	_, m, _ = runAt(t, dir, "problems", "search", "卡")
	if len(m["problems"].([]any)) != 1 {
		t.Fatalf("单字检索应命中: %#v", m["problems"])
	}
	// problems 的用法错误和人读输出。
	_, m, errb = runAt(t, dir, "problems")
	if !strings.Contains(errText(m, errb), "用法") {
		t.Fatalf("缺子命令应给用法: %s", errText(m, errb))
	}
	_, m, errb = runAt(t, dir, "problems", "search")
	if !strings.Contains(errText(m, errb), "关键词") {
		t.Fatalf("缺关键词应拒绝: %s", errText(m, errb))
	}
	var out, herrb bytes.Buffer
	if code := Run([]string{"--root", dir, "problems", "list"}, &out, &herrb); code != ExitOK || !strings.Contains(out.String(), "逃逸点") {
		t.Fatalf("人读 list 应包含逃逸点: %d %s %s", code, out.String(), herrb.String())
	}
	var out2 bytes.Buffer
	if code := Run([]string{"--root", dir, "problems", "search", "不存在的东西"}, &out2, &herrb); code != ExitOK || !strings.Contains(out2.String(), "没有匹配") {
		t.Fatalf("空结果的人读输出: %d %s", code, out2.String())
	}
}

func TestProblemSearchAndSurfacing(t *testing.T) {

	dir := t.TempDir()
	project(t, dir, ReleaseExcluded)
	gitInit(t, dir)
	reachRetro(t, dir)
	m := must(t, dir, ExitOK, "change", "problem", "add", "--title", "Replace 取消后资源卡死", "--layer", "interaction",
		"--symptom", "取消后资源无 owner", "--disposition", "implemented", "--reason", "已修复", "--scope", "project")
	pid := problemIDAt(t, m, 0)
	must(t, dir, ExitOK, "change", "problem", "analyze", "--problem", pid, "--root-cause", "状态机漏分支", "--escape", "qa_coverage", "--escape-why", "QA 只覆盖实现方矩阵")
	m = must(t, dir, ExitOK, "change", "problem", "add", "--title", "本次临时配置错误", "--symptom", "临时",
		"--disposition", "later", "--reason", "只影响本次", "--scope", "change")
	pid2 := ""
	for _, raw := range m["problems"].([]any) {
		pv := raw.(map[string]any)
		if pv["summary"] == "本次临时配置错误" {
			pid2 = pv["id"].(string)
		}
	}
	if pid2 == "" || pid2 == pid {
		t.Fatalf("没有找到第二个问题: %#v", m["problems"])
	}
	must(t, dir, ExitOK, "change", "problem", "analyze", "--problem", pid2, "--root-cause", "手滑", "--escape", "environment_diff", "--escape-why", "本地配置不同")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/retro.json")
	must(t, dir, ExitOK, "change", "advance")

	_, m, _ = runAt(t, dir, "problems", "search", "取消")
	hits := m["problems"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["id"] != pid {
		t.Fatalf("检索应命中项目级问题: %#v", hits)
	}
	_, m, _ = runAt(t, dir, "problems", "search", "临时")
	if len(m["problems"].([]any)) != 0 {
		t.Fatalf("change 范围的问题不进入跨变更检索: %#v", m["problems"])
	}
	_, m, _ = runAt(t, dir, "problems", "list")
	if len(m["problems"].([]any)) != 2 {
		t.Fatalf("list 列出全部，包括 change 范围: %#v", m["problems"])
	}
	for _, raw := range m["problems"].([]any) {
		p := raw.(map[string]any)
		if p["id"] == pid {
			if p["count"].(float64) != 1 || p["status"] != "open" || p["escape_point"] != "qa_coverage" {
				t.Fatalf("次数、晋升和验证状态应分别记录: %#v", p)
			}
			changes := p["changes"].([]any)
			if len(changes) != 1 {
				t.Fatalf("应列出关联变更: %#v", p)
			}
		}
	}

	m = must(t, dir, ExitOK, "change", "create", "--goal", "修复取消路径的卡死问题")
	rel, ok := m["related_problems"].([]any)
	if !ok || len(rel) != 1 || rel[0].(map[string]any)["id"] != pid {
		t.Fatalf("相似变更应呈现相关历史问题: %#v", m)
	}
	must(t, dir, ExitOK, "change", "cancel", "--reason", "换一个")

	var out, errb2 bytes.Buffer
	if code := Run([]string{"--root", dir, "change", "create", "--goal", "又一次取消相关修复"}, &out, &errb2); code != ExitOK || !strings.Contains(out.String(), "相关历史问题") {
		t.Fatalf("人读输出应呈现相关历史问题: %d %s %s", code, out.String(), errb2.String())
	}
	must(t, dir, ExitOK, "change", "cancel", "--reason", "再换")

	m = must(t, dir, ExitOK, "change", "create", "--goal", "完全无关的重命名")
	if _, ok := m["related_problems"]; ok {
		t.Fatalf("不相关的目标不应呈现历史问题: %#v", m)
	}
	must(t, dir, ExitOK, "change", "cancel", "--reason", "收尾")
}
