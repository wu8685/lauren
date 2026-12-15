package core

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 环境证据夹具显式关闭 Red：这些测试隔离环境验证门禁，不重放分类失败。
func envProjectJSON() string {
	return `{
  "schema": 1,
  "environments": ["development", "integration", "staging", "production"],
  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "red_gate": "off"},
  "checks": [
    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
  ],
  "requirements": [
    {"id": "click", "claim": "Replace 取消不卡死", "min_layer": "interaction", "required": true, "check": "interact", "independent": true, "env_scenarios": ["replace-cancel-during-stopping"]}
  ]
}`
}

func envProject(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), envProjectJSON())
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"a"}`)
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "raw.log"), "apply\nget\nreadback\n")
}

// walkEnvAccept 走到验收与交付：自验、独立验收检查和交付接受都完成，
// 只剩 env_scenarios 声明的环境验证门禁。
func walkEnvAccept(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "环境验证")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	must(t, dir, ExitOK, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
}

func headSHA(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "rev-parse", "HEAD")
	c.Dir = dir
	b, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func testDigest(s string) string {
	if len(s) != 64 {
		panic("digest 要 64 位")
	}
	return s
}

var digestA = testDigest(strings.Repeat("a", 64))
var digestB = testDigest(strings.Repeat("b", 64))

// envReport 给出一份合法的环境验证报告，测试按需改字段。
func envReport(head string) map[string]any {
	return map[string]any{
		"environment":    "integration",
		"cluster":        "sa128-sqa",
		"namespace":      "cafe-qa",
		"object_kind":    "InPlaceSet",
		"object_name":    "cart",
		"executor":       "qa-bot",
		"candidate_head": head,
		"workload": map[string]any{
			"image_digest":    "sha256:" + digestA,
			"rollout_version": "cart-7f9d4",
			"ready":           true,
		},
		"scenario":       "replace-cancel-during-stopping",
		"acceptance_ids": []string{"click"},
		"actions":        []string{"kubectl apply -f ips.yaml", "kubectl delete ips cart --cascade=background"},
		"observations":   []string{"pod cart-0 Ready 读回为 true", "取消后 pod 重建并恢复 Ready"},
		"report":         ".lauren/reports/raw.log",
		"result":         "pass",
		"cleanup":        "completed",
		"temp_resources": []string{"ips/cart"},
	}
}

func writeEnvReport(t *testing.T, dir, name string, report map[string]any) {
	t.Helper()
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, ".lauren", "reports", name), string(b))
}

func recordEnv(t *testing.T, dir string, code int, name string) map[string]any {
	t.Helper()
	return must(t, dir, code, "change", "env", "record", "--file", ".lauren/reports/"+name, "--source", "external")
}

func envViews(m map[string]any) []any {
	v, ok := m["env_evidence"].([]any)
	if !ok {
		return nil
	}
	return v
}

func TestEnvRecordGatesAcceptance(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)

	// 没有环境证据，本地检查和独立验收都过了也不能离开验收。
	_, m, errb := runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "环境验证证据") {
		t.Fatalf("缺环境证据不能通过验收: %s", errText(m, errb))
	}

	// 分支 HEAD 与报告候选不一致时拒绝，防止张冠李戴。
	bad := envReport(headSHA(t, dir))
	bad["candidate_head"] = strings.Repeat("0", 40)
	writeEnvReport(t, dir, "badhead.json", bad)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/badhead.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "不一致") {
		t.Fatalf("候选 HEAD 不一致应拒绝: %s", errText(m, errb))
	}

	writeEnvReport(t, dir, "pass.json", envReport(headSHA(t, dir)))
	m = recordEnv(t, dir, ExitOK, "pass.json")
	evs := envViews(m)
	if len(evs) != 1 {
		t.Fatalf("应有一条环境证据: %#v", m)
	}
	ev := evs[0].(map[string]any)
	if ev["result"] != "pass" || ev["effective_status"] != "pass" || ev["source_verified"] != false {
		t.Fatalf("证据状态不对: %#v", ev)
	}
	if ev["source_kind"] != "external" {
		t.Fatalf("来源声明应保留: %#v", ev)
	}
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("有效环境证据应放行验收")
	}
}

func TestEnvPassRequiresReadback(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"只有部署成功没有行为读回", func(r map[string]any) { r["observations"] = []string{} }, "行为读回"},
		{"没有 Ready 读回", func(r map[string]any) { r["workload"].(map[string]any)["ready"] = false }, "Ready"},
		{"缺 rollout 版本", func(r map[string]any) { delete(r["workload"].(map[string]any), "rollout_version") }, "rollout"},
		{"可变 tag 不能标识镜像", func(r map[string]any) {
			w := r["workload"].(map[string]any)
			delete(w, "image_digest")
			w["image_ref"] = "registry/cart:latest"
		}, "不可变"},
		{"只写 build SHA", func(r map[string]any) { r["workload"] = map[string]any{"rollout_version": head, "ready": true} }, "digest"},
		{"缺操作输入", func(r map[string]any) { r["actions"] = []string{} }, "actions"},
		{"缺执行者", func(r map[string]any) { r["executor"] = "" }, "executor"},
		{"缺 namespace", func(r map[string]any) { r["namespace"] = "" }, "namespace"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := envReport(head)
			tc.mutate(r)
			writeEnvReport(t, dir, "case.json", r)
			_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/case.json", "--source", "self")
			if !strings.Contains(errText(m, errb), tc.want) {
				t.Fatalf("应拒绝（%s）: %s", tc.want, errText(m, errb))
			}
		})
	}
}

func TestEnvSharedProductionRejected(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)
	for _, env := range []string{"staging", "production"} {
		r := envReport(head)
		r["environment"] = env
		writeEnvReport(t, dir, "shared.json", r)
		_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/shared.json", "--source", "external")
		if !strings.Contains(errText(m, errb), "冒充") {
			t.Fatalf("%s 必须走 release_readback 绑合入 SHA: %s", env, errText(m, errb))
		}
	}
}

func TestEnvFailBlockedAndCleanup(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	// fail 必须写原因和真实读回。
	fail := envReport(head)
	fail["result"] = "fail"
	fail["observations"] = []string{"取消后所有 pod 长时间 NotReady，replace 卡死"}
	writeEnvReport(t, dir, "fail-nonote.json", fail)
	_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/fail-nonote.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "失败原因") {
		t.Fatalf("fail 缺原因应拒绝: %s", errText(m, errb))
	}
	fail["note"] = "Replace 取消导致永久全停"
	delete(fail, "observations")
	writeEnvReport(t, dir, "fail-noobs.json", fail)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/fail-noobs.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "读回") {
		t.Fatalf("fail 缺读回应拒绝: %s", errText(m, errb))
	}

	// 合法 fail：记录成功，进问题库，验收被挡住，原因可查询。
	fail["observations"] = []string{"取消后所有 pod 长时间 NotReady，replace 卡死"}
	writeEnvReport(t, dir, "fail.json", fail)
	m = recordEnv(t, dir, ExitOK, "fail.json")
	evs := envViews(m)
	failID := evs[0].(map[string]any)["id"].(string)
	pbs := m["problems"].([]any)
	if len(pbs) != 1 || pbs[0].(map[string]any)["verified_fixed"] != false {
		t.Fatalf("失败应进问题库且未验证: %#v", pbs)
	}
	_, m, errb = runAt(t, dir, "change", "advance")
	if got := errText(m, errb); !strings.Contains(got, "fail") || !strings.Contains(got, "永久全停") {
		t.Fatalf("失败原因要可查询: %s", got)
	}

	// 清理被阻断不能写成验证通过。
	blockedClean := envReport(head)
	blockedClean["cleanup"] = "blocked"
	writeEnvReport(t, dir, "cleanpass.json", blockedClean)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/cleanpass.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "清理被阻断") {
		t.Fatalf("清理阻断的 pass 应拒绝: %s", errText(m, errb))
	}
	// cleanup=blocked 必须列出临时资源。
	blockedClean["result"] = "environment_blocked"
	blockedClean["note"] = "namespace 配额拒绝删除"
	delete(blockedClean, "temp_resources")
	writeEnvReport(t, dir, "cleanblocked.json", blockedClean)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/cleanblocked.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "临时资源") {
		t.Fatalf("阻断清理要列出临时资源: %s", errText(m, errb))
	}
	// 有临时资源就不能写 not_required。
	blockedClean["temp_resources"] = []string{"ips/cart"}
	blockedClean["cleanup"] = "not_required"
	writeEnvReport(t, dir, "cleanblocked.json", blockedClean)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/cleanblocked.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "not_required") {
		t.Fatalf("有临时资源不能写 not_required: %s", errText(m, errb))
	}
	// environment_blocked 与 fail 分开：环境限制不写失败原因也要求写限制。
	blockedClean["cleanup"] = "blocked"
	writeEnvReport(t, dir, "cleanblocked.json", blockedClean)
	m = recordEnv(t, dir, ExitOK, "cleanblocked.json")
	evs = envViews(m)
	last := evs[0].(map[string]any)
	if last["result"] != "environment_blocked" || last["cleanup"] != "blocked" {
		t.Fatalf("blocked 证据: %#v", last)
	}
	tr := last["temp_resources"].([]any)
	if len(tr) != 1 || tr[0] != "ips/cart" {
		t.Fatalf("阻断的临时资源要可查询: %#v", last)
	}
	_, m, errb = runAt(t, dir, "change", "advance")
	if got := errText(m, errb); !strings.Contains(got, "environment_blocked") || !strings.Contains(got, "配额") {
		t.Fatalf("环境限制要可查询: %s", got)
	}
	_ = failID
}

func TestEnvCandidateAndImageInvalidation(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	writeEnvReport(t, dir, "pass.json", envReport(head))
	recordEnv(t, dir, ExitOK, "pass.json")

	// 候选变化后旧证据失效，不能继续满足当前验收。
	writeFile(t, filepath.Join(dir, "app.txt"), "changed\n")
	_, m, errb := runAt(t, dir, "change", "advance")
	if errText(m, errb) == "" {
		t.Fatal("候选变了不能放行")
	}
	st := must(t, dir, ExitOK, "status")
	if got := envViews(st)[0].(map[string]any)["effective_status"]; got != "stale" {
		t.Fatalf("候选变化后证据应 stale，得到 %v", got)
	}
	os.Remove(filepath.Join(dir, "app.txt"))

	// 恢复候选后旧通过重新生效。
	st = must(t, dir, ExitOK, "status")
	if got := envViews(st)[0].(map[string]any)["effective_status"]; got != "pass" {
		t.Fatalf("恢复候选后旧通过应重新生效，得到 %v", got)
	}
	// 镜像变化后的新记录盖过旧通过：digestB 的失败让 digestA 的通过失效。
	fail := envReport(head)
	fail["result"] = "fail"
	fail["note"] = "新镜像回归"
	fail["observations"] = []string{"readiness 探针失败"}
	fail["workload"].(map[string]any)["image_digest"] = "sha256:" + digestB
	writeEnvReport(t, dir, "fail-b.json", fail)
	recordEnv(t, dir, ExitOK, "fail-b.json")
	_, m, errb = runAt(t, dir, "change", "advance")
	if got := errText(m, errb); !strings.Contains(got, "不能沿用更早的通过") {
		t.Fatalf("镜像变化后的失败要盖过旧通过: %s", got)
	}
}

func TestEnvFixChainVerifiesProblem(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	fail := envReport(head)
	fail["result"] = "fail"
	fail["note"] = "Replace 取消导致永久全停"
	fail["observations"] = []string{"取消后所有 pod 永久 NotReady"}
	writeEnvReport(t, dir, "fail.json", fail)
	m := recordEnv(t, dir, ExitOK, "fail.json")
	failID := envViews(m)[0].(map[string]any)["id"].(string)

	// fix_of 校验：不存在的证据、同场景之外、结果不是 pass，都拒绝。
	pass := envReport(head)
	pass["fix_of"] = "e-00000000"
	writeEnvReport(t, dir, "fix.json", pass)
	_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/fix.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "不存在") {
		t.Fatalf("fix_of 指向不存在证据应拒绝: %s", errText(m, errb))
	}
	pass["fix_of"] = failID
	pass["scenario"] = "other-scenario"
	writeEnvReport(t, dir, "fix.json", pass)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/fix.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "同一场景") {
		t.Fatalf("fix_of 要同场景: %s", errText(m, errb))
	}
	pass["scenario"] = "replace-cancel-during-stopping"

	// 修复后的复验：同场景 pass 引用失败证据，问题标成已验证修复，验收放行。
	writeEnvReport(t, dir, "fix.json", pass)
	m = recordEnv(t, dir, ExitOK, "fix.json")
	pbs := m["problems"].([]any)
	if len(pbs) != 1 || pbs[0].(map[string]any)["verified_fixed"] != true {
		t.Fatalf("复验通过后问题应标成已验证修复: %#v", pbs)
	}
	ev := envViews(m)[0].(map[string]any)
	if ev["fix_of"] != failID || ev["result"] != "pass" {
		t.Fatalf("复验链: %#v", ev)
	}
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("复验通过应放行验收")
	}
}

func TestEnvReportDigestAndRevisionInvalidation(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)
	writeEnvReport(t, dir, "pass.json", envReport(head))
	recordEnv(t, dir, ExitOK, "pass.json")

	// 原始报告被改，证据不再新鲜，不能放行。
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "raw.log"), "tampered\n")
	_, m, errb := runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "摘要") {
		t.Fatalf("原始报告摘要漂移不能放行: %s", errText(m, errb))
	}
	st := must(t, dir, ExitOK, "status")
	if envViews(st)[0].(map[string]any)["report_fresh"] != false {
		t.Fatalf("摘要漂移要在状态里可见: %#v", envViews(st))
	}
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "raw.log"), "apply\nget\nreadback\n")

	// 修订方案推进 validation generation：旧环境证据失效，要在新候选上复验。
	writeFile(t, filepath.Join(dir, "artifacts", "plan2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan2.json",
		"--reason", "换实现", "--trigger", "Replace 取消卡死", "--impact", "implementation")
	st = must(t, dir, ExitOK, "status")
	if got := envViews(st)[0].(map[string]any)["effective_status"]; got != "stale" {
		t.Fatalf("修订后旧环境证据应 stale，得到 %v", got)
	}
}

func TestEnvRecordMoreValidation(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	// 结构化报告本身必须是 JSON。
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "notjson.json"), "not json\n")
	_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/notjson.json", "--source", "self")
	if !strings.Contains(errText(m, errb), "JSON") {
		t.Fatalf("非 JSON 报告应拒绝: %s", errText(m, errb))
	}

	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"未知环境", func(r map[string]any) { r["environment"] = "mars" }, "environments"},
		{"结果取值", func(r map[string]any) { r["result"] = "green" }, "pass、fail 或 environment_blocked"},
		{"清理取值", func(r map[string]any) { r["cleanup"] = "done" }, "completed、not_required 或 blocked"},
		{"候选不是 SHA", func(r map[string]any) { r["candidate_head"] = "HEAD~1" }, "SHA"},
		{"blocked 的可变引用", func(r map[string]any) {
			r["result"] = "environment_blocked"
			r["note"] = "集群维护"
			r["workload"] = map[string]any{"image_ref": "registry/cart:latest"}
		}, "不可变"},
		{"fail 不能带 fix_of", func(r map[string]any) {
			r["result"] = "fail"
			r["note"] = "x"
			r["fix_of"] = "e-00000000"
		}, "复验"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := envReport(head)
			tc.mutate(r)
			writeEnvReport(t, dir, "more.json", r)
			_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/more.json", "--source", "self")
			if !strings.Contains(errText(m, errb), tc.want) {
				t.Fatalf("应拒绝（%s）: %s", tc.want, errText(m, errb))
			}
		})
	}

	// fail 且清理被阻断：允许记录，结论仍不是通过。
	failBlocked := envReport(head)
	failBlocked["result"] = "fail"
	failBlocked["note"] = "取消卡死，且临时 namespace 删不掉"
	failBlocked["observations"] = []string{"pod 全停", "namespace cafe-qa-tmp 卡在 Terminating"}
	failBlocked["cleanup"] = "blocked"
	writeEnvReport(t, dir, "failblocked.json", failBlocked)
	m = recordEnv(t, dir, ExitOK, "failblocked.json")
	ev := envViews(m)[0].(map[string]any)
	if ev["result"] != "fail" || ev["cleanup"] != "blocked" {
		t.Fatalf("fail+blocked 清理: %#v", ev)
	}

	// 原始报告缺失：证据不再新鲜，不能放行。
	writeEnvReport(t, dir, "pass.json", envReport(head))
	recordEnv(t, dir, ExitOK, "pass.json")
	os.Remove(filepath.Join(dir, ".lauren", "reports", "raw.log"))
	_, m, errb = runAt(t, dir, "change", "advance")
	if !strings.Contains(errText(m, errb), "缺失") {
		t.Fatalf("原始报告缺失不能放行: %s", errText(m, errb))
	}
}

func TestEnvRecordUsageAndRedaction(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	// 来源只是声明，只接受三种。
	writeEnvReport(t, dir, "pass.json", envReport(head))
	must(t, dir, ExitUsage, "change", "env", "record", "--file", ".lauren/reports/pass.json", "--source", "verified")
	// 报告必须在报告目录里。
	must(t, dir, ExitUsage, "change", "env", "record", "--file", "artifacts/accept.json", "--source", "self")
	// 未知与重复的 AC-ID。
	bad := envReport(head)
	bad["acceptance_ids"] = []string{"nope"}
	writeEnvReport(t, dir, "badac.json", bad)
	_, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/badac.json", "--source", "self")
	if !strings.Contains(errText(m, errb), "已有的要求") {
		t.Fatalf("未知 AC-ID 应拒绝: %s", errText(m, errb))
	}
	bad["acceptance_ids"] = []string{"click", "click"}
	writeEnvReport(t, dir, "badac.json", bad)
	_, m, errb = runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/badac.json", "--source", "self")
	if !strings.Contains(errText(m, errb), "重复") {
		t.Fatalf("重复 AC-ID 应拒绝: %s", errText(m, errb))
	}

	// 命令和参数可记录，但凭据要脱敏。
	secret := envReport(head)
	secret["actions"] = []string{"kubectl apply --token=abc123secret -f ips.yaml"}
	writeEnvReport(t, dir, "secret.json", secret)
	m = recordEnv(t, dir, ExitOK, "secret.json")
	st := must(t, dir, ExitOK, "status")
	b, _ := json.Marshal(st)
	if strings.Contains(string(b), "abc123secret") {
		t.Fatalf("凭据必须脱敏: %s", b)
	}
}

// 问题库写盘失败时，证据不能留在变更上：CLI 报错后 status 里不能查出半写入的证据。
func TestEnvRecordLibraryFailureLeavesNoEvidence(t *testing.T) {
	dir := t.TempDir()
	envProject(t, dir)
	gitInit(t, dir)
	walkEnvAccept(t, dir)
	head := headSHA(t, dir)

	// 合法 fail：触发 noteEnvEvidence 写问题库。
	fail := envReport(head)
	fail["result"] = "fail"
	fail["note"] = "Replace 取消导致永久全停"
	fail["observations"] = []string{"取消后所有 pod 长时间 NotReady，replace 卡死"}
	writeEnvReport(t, dir, "fail.json", fail)

	// 让问题库写不进去，模拟 noteEnvEvidence 的磁盘失败。
	probDir := filepath.Join(dir, ".lauren", "problems")
	if err := os.MkdirAll(probDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(probDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(probDir, 0o755) })

	code, m, errb := runAt(t, dir, "change", "env", "record", "--file", ".lauren/reports/fail.json", "--source", "external")
	if code != ExitInternal {
		t.Fatalf("问题库不可写应报内部错误: code=%d %s", code, errText(m, errb))
	}
	st := must(t, dir, ExitOK, "status")
	if evs := envViews(st); len(evs) != 0 {
		t.Fatalf("记录失败后变更上不能有环境证据: %#v", evs)
	}
}
