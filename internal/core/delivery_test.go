package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 交付一致性夹具显式关闭 Red：这些测试隔离交付清单门禁，不重放分类失败。
func deliveryProjectJSON() string {
	return `{
  "schema": 1,
  "environments": ["development", "integration", "staging", "production"],
  "defaults": {"environment": "development", "release_stage": "excluded", "artifact_level": "standard", "integration_branch": "main", "red_gate": "off"},
  "checks": [
    {"name": "unit", "layer": "unit", "gate": "self_verification", "argv": ["./checks/unit.sh"], "required": true},
    {"name": "interact", "layer": "interaction", "gate": "acceptance", "argv": ["./checks/interact.sh"], "required": true, "environments": ["integration"]}
  ],
  "requirements": [
    {"id": "click", "claim": "Replace 取消不卡死", "min_layer": "interaction", "required": true, "check": "interact", "independent": true}
  ]
}`
}

func deliveryProject(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "lauren.project.json"), deliveryProjectJSON())
	writeFile(t, filepath.Join(dir, "checks", "unit.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "checks", "interact.sh"), "#!/bin/sh\nexit 0\n")
	writeFile(t, filepath.Join(dir, "artifacts", "demand.json"), `{"goal":"g","acceptance":["a"],"baseline":"b"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "plan.json"), `{"approach":"a","risks":"r","prechecks":["p"]}`)
	writeFile(t, filepath.Join(dir, "artifacts", "impl.json"), `{"summary":"s"}`)
	writeFile(t, filepath.Join(dir, "artifacts", "accept.json"), `{"summary":"a"}`)
}

// walkDeliveryAccept 走到验收与交付：自验和独立验收检查都已通过，
// 接受动作留给各测试自己触发，好观察交付清单门禁。
func walkDeliveryAccept(t *testing.T, dir string) {
	t.Helper()
	must(t, dir, ExitOK, "change", "create", "--goal", "交付一致性")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/demand.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/plan.json")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/impl.json")
	must(t, dir, ExitOK, "check", "--name", "unit")
	must(t, dir, ExitOK, "change", "advance")
	must(t, dir, ExitOK, "change", "submit", "--artifact", "artifacts/accept.json")
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
}

// deliveryManifest 给出一份合法的交付一致性清单，测试按需改字段。
// 覆盖「API 依赖 → 主 PR → 构建 → 测试环境部署」的完整对象链。
func deliveryManifest(head string) map[string]any {
	return map[string]any{
		"candidate_head": head,
		"read_at":        time.Now().UTC().Format(time.RFC3339),
		"pr": map[string]any{
			"repo": "org/main", "number": "42",
			"source_branch": "feature/container-safe", "target_branch": "main",
			"head_sha": head, "base_sha": strings.Repeat("1", 40),
			"mergeable": "mergeable", "ci": "passing", "reviews": "approved",
			"merged": false,
		},
		"dependencies": []any{map[string]any{
			"id": "cafe-extension-api", "repo": "org/cafe-extension-api",
			"pr": "12", "release_tag": "v0.3.0", "referenced_version": "v0.3.0",
		}},
		"builds": []any{map[string]any{
			"id": "aci-1001", "pipeline": "aci", "source_commit": head,
			"image_repo": "registry/cafe", "image_tag": "v0.3.0-rc1",
			"image_digest": "sha256:" + digestA, "result": "success",
		}},
		"deployments": []any{map[string]any{
			"id": "sa128-sqa", "environment": "integration", "cluster": "sa128", "namespace": "sqa",
			"image_digest": "sha256:" + digestA, "rollout_version": "cafe-v0.3.0-rc1", "ready": true,
		}},
	}
}

func writeDeliveryManifest(t *testing.T, dir, name string, manifest map[string]any) {
	t.Helper()
	b, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, ".lauren", "reports", name), string(b))
}

func importDelivery(t *testing.T, dir string, code int, name string) map[string]any {
	t.Helper()
	return must(t, dir, code, "change", "delivery", "import", "--file", ".lauren/reports/"+name, "--source", "external")
}

func deliveryViewOf(m map[string]any) map[string]any {
	v, ok := m["delivery"].(map[string]any)
	if !ok {
		return nil
	}
	return v
}

func deliveryIssues(m map[string]any) []any {
	v := deliveryViewOf(m)
	if v == nil {
		return nil
	}
	issues, _ := v["issues"].([]any)
	return issues
}

func issueCodes(m map[string]any) []string {
	var out []string
	for _, raw := range deliveryIssues(m) {
		is := raw.(map[string]any)
		out = append(out, is["code"].(string)+"("+is["severity"].(string)+")")
	}
	return out
}

func hasIssue(m map[string]any, code string) bool {
	for _, raw := range deliveryIssues(m) {
		if raw.(map[string]any)["code"] == code {
			return true
		}
	}
	return false
}

func acceptDelivery(t *testing.T, dir string, code int) map[string]any {
	t.Helper()
	return must(t, dir, code, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
}

// commitFile 提交一个新文件让 HEAD 前进，模拟 rebase 后候选变化。
func commitFile(t *testing.T, dir, name, body string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), body)
	runGit(t, dir, "add", name)
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", name)
}

func TestDeliveryImportConsistentChain(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 完整一致的清单：PR、依赖、构建、部署指向同一候选。
	writeDeliveryManifest(t, dir, "ok.json", deliveryManifest(head))
	m := importDelivery(t, dir, ExitOK, "ok.json")
	dv := deliveryViewOf(m)
	if dv == nil {
		t.Fatalf("状态里要有交付清单视图: %#v", m)
	}
	if dv["consistent"] != true || dv["source_verified"] != false {
		t.Fatalf("一致清单: %#v", dv)
	}
	if dv["source_kind"] != "external" || dv["read_at"] == nil || dv["read_at"] == "" {
		t.Fatalf("来源声明与读回时间要保留: %#v", dv)
	}
	// PR、CI、reviewer、合并状态分别展示，不互相替代。
	pr, ok := dv["pr"].(map[string]any)
	if !ok {
		t.Fatalf("PR 状态要单独展示: %#v", dv)
	}
	for _, field := range []string{"head_sha", "base_sha", "mergeable", "ci", "reviews", "merged"} {
		if _, ok := pr[field]; !ok {
			t.Fatalf("PR 缺少字段 %s: %#v", field, pr)
		}
	}
	if pr["ci"] != "passing" || pr["reviews"] != "approved" || pr["merged"] != false {
		t.Fatalf("PR 状态展示: %#v", pr)
	}
	if len(deliveryIssues(m)) != 0 {
		t.Fatalf("一致清单不能有一致性问题: %#v", deliveryIssues(m))
	}

	// 一致性通过后才能显式接受交付并推进。
	acceptDelivery(t, dir, ExitOK)
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("一致清单应放行验收与交付")
	}
}

func TestDeliveryImportValidation(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 候选不是当前 HEAD 时拒绝导入，防止把别的候选的状态张冠李戴。
	bad := deliveryManifest(head)
	bad["candidate_head"] = strings.Repeat("0", 40)
	writeDeliveryManifest(t, dir, "badhead.json", bad)
	_, m, errb := runAt(t, dir, "change", "delivery", "import", "--file", ".lauren/reports/badhead.json", "--source", "external")
	if !strings.Contains(errText(m, errb), "不一致") {
		t.Fatalf("候选 HEAD 不一致应拒绝: %s", errText(m, errb))
	}

	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"候选不是 SHA", func(v map[string]any) { v["candidate_head"] = "HEAD~1" }, "SHA"},
		{"缺读回时间", func(v map[string]any) { delete(v, "read_at") }, "read_at"},
		{"读回时间在未来", func(v map[string]any) {
			v["read_at"] = time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
		}, "未来"},
		{"merged 缺合入 SHA", func(v map[string]any) {
			v["pr"].(map[string]any)["merged"] = true
		}, "merged_sha"},
		{"未合并却带合入 SHA", func(v map[string]any) {
			v["pr"].(map[string]any)["merged_sha"] = strings.Repeat("2", 40)
		}, "merged"},
		{"CI 取值", func(v map[string]any) { v["pr"].(map[string]any)["ci"] = "green" }, "ci"},
		{"构建用可变 tag", func(v map[string]any) {
			b := v["builds"].([]any)[0].(map[string]any)
			delete(b, "image_digest")
			b["image_ref"] = "registry/cafe:latest"
		}, "不可变"},
		{"构建源不是 SHA", func(v map[string]any) {
			v["builds"].([]any)[0].(map[string]any)["source_commit"] = "abc"
		}, "SHA"},
		{"部署环境未知", func(v map[string]any) {
			v["deployments"].([]any)[0].(map[string]any)["environment"] = "mars"
		}, "environments"},
		{"部署镜像可变", func(v map[string]any) {
			d := v["deployments"].([]any)[0].(map[string]any)
			delete(d, "image_digest")
			d["image_ref"] = "registry/cafe:latest"
		}, "不可变"},
		{"限制缺描述", func(v map[string]any) {
			v["limitations"] = []any{map[string]any{"id": "L1", "kind": "crd", "blocking": true}}
		}, "description"},
		{"限制 ID 重复", func(v map[string]any) {
			v["limitations"] = []any{
				map[string]any{"id": "L1", "kind": "crd", "description": "a", "blocking": true},
				map[string]any{"id": "L1", "kind": "api", "description": "b"},
			}
		}, "重复"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := deliveryManifest(head)
			tc.mutate(v)
			writeDeliveryManifest(t, dir, "case.json", v)
			_, m, errb := runAt(t, dir, "change", "delivery", "import", "--file", ".lauren/reports/case.json", "--source", "self")
			if !strings.Contains(errText(m, errb), tc.want) {
				t.Fatalf("应拒绝（%s）: %s", tc.want, errText(m, errb))
			}
		})
	}

	// 来源只是声明，只接受三种；清单必须放在报告目录。
	writeDeliveryManifest(t, dir, "ok.json", deliveryManifest(head))
	must(t, dir, ExitUsage, "change", "delivery", "import", "--file", ".lauren/reports/ok.json", "--source", "verified")
	must(t, dir, ExitUsage, "change", "delivery", "import", "--file", "artifacts/accept.json", "--source", "self")
}

func TestDeliveryRebaseCandidateMismatch(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	writeDeliveryManifest(t, dir, "ok.json", deliveryManifest(head))
	importDelivery(t, dir, ExitOK, "ok.json")

	// rebase/新提交之后，清单绑定的候选过期：一致性检查明确失败并要求重验。
	commitFile(t, dir, "rebased.txt", "rebased\n")
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "candidate_mismatch") || !strings.Contains(got, "重验") {
		t.Fatalf("rebase 后要明确失败并要求重验: %s", got)
	}
	st := must(t, dir, ExitOK, "status")
	if !hasIssue(st, "candidate_mismatch") {
		t.Fatalf("状态里要有一致性问题: %#v", issueCodes(st))
	}
	if dv := deliveryViewOf(st); dv["consistent"] != false || dv["fresh"] != false {
		t.Fatalf("候选变化后清单不再新鲜一致: %#v", dv)
	}
	// next 要点名需要刷新的具体对象。
	nx := must(t, dir, ExitOK, "next")
	var nexts []string
	for _, raw := range nx["next"].([]any) {
		nexts = append(nexts, raw.(string))
	}
	found := false
	for _, n := range nexts {
		if strings.Contains(n, "candidate_mismatch") {
			found = true
		}
	}
	if !found {
		t.Fatalf("next 要点名待刷新对象: %#v", nexts)
	}

	// 用新候选重新导入一致清单后恢复。
	head2 := headSHA(t, dir)
	v := deliveryManifest(head2)
	writeDeliveryManifest(t, dir, "ok2.json", v)
	m = importDelivery(t, dir, ExitOK, "ok2.json")
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("重新导入后应一致: %#v", deliveryViewOf(m))
	}
	acceptDelivery(t, dir, ExitOK)
}

func TestDeliveryStaleReadback(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	// 缩短过期策略：读回超过 60 秒就过期。
	writeFile(t, filepath.Join(dir, "lauren.project.json"), strings.Replace(
		deliveryProjectJSON(), `"red_gate": "off"`, `"red_gate": "off", "delivery_stale_seconds": 60`, 1))
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	v := deliveryManifest(head)
	v["read_at"] = time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	writeDeliveryManifest(t, dir, "stale.json", v)
	m := importDelivery(t, dir, ExitOK, "stale.json")
	if !hasIssue(m, "stale_readback") {
		t.Fatalf("过期读回要有 stale_readback: %#v", issueCodes(m))
	}
	dv := deliveryViewOf(m)
	if dv["fresh"] != false || dv["consistent"] != false {
		t.Fatalf("旧成功读回不能永久有效: %#v", dv)
	}
	if dv["read_at"] == nil || dv["read_at"] == "" {
		t.Fatalf("读回时间要展示: %#v", dv)
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "stale_readback") || !strings.Contains(got, "刷新") {
		t.Fatalf("过期读回不能放行，要要求刷新: %s", got)
	}
}

func TestDeliveryPRHeadMismatch(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// QA/状态读回针对 A，PR head 已经是 B：候选不一致明确失败。
	v := deliveryManifest(head)
	v["pr"].(map[string]any)["head_sha"] = strings.Repeat("3", 40)
	writeDeliveryManifest(t, dir, "prdrift.json", v)
	m := importDelivery(t, dir, ExitOK, "prdrift.json")
	if !hasIssue(m, "pr_head_mismatch") {
		t.Fatalf("PR head 与候选不一致: %#v", issueCodes(m))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "pr_head_mismatch") {
		t.Fatalf("PR head 漂移不能放行: %s", got)
	}
}

func TestDeliveryBuildAndImageConsistency(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 构建源既不是候选也不是合入 SHA：来源不明。
	v := deliveryManifest(head)
	v["builds"].([]any)[0].(map[string]any)["source_commit"] = strings.Repeat("4", 40)
	writeDeliveryManifest(t, dir, "builddrift.json", v)
	m := importDelivery(t, dir, ExitOK, "builddrift.json")
	if !hasIssue(m, "build_source_mismatch") {
		t.Fatalf("构建源漂移: %#v", issueCodes(m))
	}

	// 部署镜像不来自任何记录的构建：不能冒充。
	v = deliveryManifest(head)
	v["deployments"].([]any)[0].(map[string]any)["image_digest"] = "sha256:" + digestB
	writeDeliveryManifest(t, dir, "imgdrift.json", v)
	m = importDelivery(t, dir, ExitOK, "imgdrift.json")
	if !hasIssue(m, "image_digest_mismatch") {
		t.Fatalf("部署镜像与构建不一致: %#v", issueCodes(m))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "image_digest_mismatch") {
		t.Fatalf("镜像不一致不能放行: %s", got)
	}
}

func TestDeliveryBranchImageNotProductionEvidence(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 还没有合入记录，就声称分支镜像部署到生产：不能冒充生产发布证据。
	v := deliveryManifest(head)
	v["deployments"].([]any)[0].(map[string]any)["environment"] = "production"
	writeDeliveryManifest(t, dir, "prod.json", v)
	m := importDelivery(t, dir, ExitOK, "prod.json")
	if !hasIssue(m, "production_without_merge") {
		t.Fatalf("未合入就部署生产: %#v", issueCodes(m))
	}

	// 已记录合入 SHA 之后，分支 commit 构建的镜像不能充当合入 SHA 的生产发布证据。
	mergeSHA := strings.Repeat("5", 40)
	must(t, dir, ExitOK, "change", "integration", "record", "--sha", mergeSHA, "--reason", "合入 main")
	v = deliveryManifest(head)
	v["deployments"].([]any)[0].(map[string]any)["environment"] = "staging"
	writeDeliveryManifest(t, dir, "prod2.json", v)
	m = importDelivery(t, dir, ExitOK, "prod2.json")
	if !hasIssue(m, "build_not_merged_sha") {
		t.Fatalf("分支镜像不能冒充合入 SHA 的生产证据: %#v", issueCodes(m))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "build_not_merged_sha") {
		t.Fatalf("分支镜像生产证据不能放行: %s", got)
	}

	// 绑定合入 SHA 的构建才是一致的生产发布候选。
	v = deliveryManifest(head)
	v["builds"].([]any)[0].(map[string]any)["source_commit"] = mergeSHA
	v["builds"].([]any)[0].(map[string]any)["image_digest"] = "sha256:" + digestB
	v["deployments"].([]any)[0].(map[string]any)["environment"] = "production"
	v["deployments"].([]any)[0].(map[string]any)["image_digest"] = "sha256:" + digestB
	writeDeliveryManifest(t, dir, "prod3.json", v)
	m = importDelivery(t, dir, ExitOK, "prod3.json")
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("合入 SHA 构建加生产部署应一致: %#v", issueCodes(m))
	}
}

func TestDeliveryDependencyPolicies(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 缺省：临时 Go replace 是硬阻断。
	v := deliveryManifest(head)
	dep := v["dependencies"].([]any)[0].(map[string]any)
	dep["replace"] = true
	writeDeliveryManifest(t, dir, "replace.json", v)
	m := importDelivery(t, dir, ExitOK, "replace.json")
	if !hasIssue(m, "dependency_replace") {
		t.Fatalf("临时 replace 要被点名: %#v", issueCodes(m))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "dependency_replace") {
		t.Fatalf("缺省临时 replace 硬阻断: %s", got)
	}

	// 缺省：依赖未发布（没有 release tag）是硬阻断。
	v = deliveryManifest(head)
	delete(v["dependencies"].([]any)[0].(map[string]any), "release_tag")
	writeDeliveryManifest(t, dir, "unreleased.json", v)
	_, m, errb = runAt(t, dir, "change", "delivery", "import", "--file", ".lauren/reports/unreleased.json", "--source", "external")
	if errText(m, errb) != "" {
		t.Fatalf("未发布依赖仍应可导入记录: %s", errText(m, errb))
	}
	if !hasIssue(m, "dependency_unreleased") {
		t.Fatalf("未发布依赖要被点名: %#v", issueCodes(m))
	}
	_, m, errb = runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "dependency_unreleased") {
		t.Fatalf("缺省未发布依赖硬阻断: %s", got)
	}

	// release tag 与主仓实际引用版本不一致：指向的不是同一候选。
	v = deliveryManifest(head)
	v["dependencies"].([]any)[0].(map[string]any)["referenced_version"] = "v0.2.9"
	writeDeliveryManifest(t, dir, "depdrift.json", v)
	m = importDelivery(t, dir, ExitOK, "depdrift.json")
	if !hasIssue(m, "dependency_version_mismatch") {
		t.Fatalf("依赖版本不一致: %#v", issueCodes(m))
	}

	// 可配置降级为警告：显式写 warn 后不再阻断，但问题仍展示。
	writeFile(t, filepath.Join(dir, "lauren.project.json"), strings.Replace(
		deliveryProjectJSON(), `"red_gate": "off"`,
		`"red_gate": "off", "delivery_replace_policy": "warn", "delivery_unreleased_policy": "warn"`, 1))
	v = deliveryManifest(head)
	dep = v["dependencies"].([]any)[0].(map[string]any)
	dep["replace"] = true
	delete(dep, "release_tag")
	writeDeliveryManifest(t, dir, "warn.json", v)
	m = importDelivery(t, dir, ExitOK, "warn.json")
	if !hasIssue(m, "dependency_replace") || !hasIssue(m, "dependency_unreleased") {
		t.Fatalf("降级后问题仍要展示: %#v", issueCodes(m))
	}
	for _, raw := range deliveryIssues(m) {
		is := raw.(map[string]any)
		if is["severity"] == "blocking" {
			t.Fatalf("warn 策略下不能有阻断: %#v", is)
		}
	}
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("只有警告时清单算一致: %#v", deliveryViewOf(m))
	}
	acceptDelivery(t, dir, ExitOK)
}

func TestDeliveryLimitationWaiver(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	withLimitation := func() map[string]any {
		v := deliveryManifest(head)
		v["limitations"] = []any{map[string]any{
			"id": "L-CRD", "kind": "crd_constraint",
			"description": "CRD 版本约束未满足，需要集群升级", "blocking": true,
		}}
		return v
	}

	// 阻断限制不能靠改 summary 文本绕过：结构化限制直接挡住接受。
	writeDeliveryManifest(t, dir, "lim.json", withLimitation())
	m := importDelivery(t, dir, ExitOK, "lim.json")
	if !hasIssue(m, "limitation_blocking") {
		t.Fatalf("阻断限制要被点名: %#v", issueCodes(m))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "limitation_blocking") || !strings.Contains(got, "L-CRD") {
		t.Fatalf("阻断限制不能放行: %s", got)
	}

	// 豁免必须有来源、原因和范围；指向不存在的限制或非阻断限制都拒绝。
	must(t, dir, ExitUsage, "change", "delivery", "waive", "--limitation", "L-CRD", "--reason", "接受风险", "--source", "owner", "--scope", "")
	must(t, dir, ExitUsage, "change", "delivery", "waive", "--limitation", "L-NOPE", "--reason", "接受风险", "--source", "owner", "--scope", "本次交付")
	v2 := deliveryManifest(head)
	v2["limitations"] = []any{map[string]any{"id": "L-INFO", "kind": "note", "description": "提示"}}
	writeDeliveryManifest(t, dir, "lim2.json", v2)
	importDelivery(t, dir, ExitOK, "lim2.json")
	_, m, errb = runAt(t, dir, "change", "delivery", "waive", "--limitation", "L-INFO", "--reason", "接受风险", "--source", "owner", "--scope", "本次交付")
	if got := errText(m, errb); got == "" || strings.Contains(got, "已豁免") {
		t.Fatalf("非阻断限制不能豁免: %s", got)
	}

	// 重新导入带阻断限制的清单，然后显式豁免：接受放行，豁免在状态里可见。
	writeDeliveryManifest(t, dir, "lim3.json", withLimitation())
	importDelivery(t, dir, ExitOK, "lim3.json")
	m = must(t, dir, ExitOK, "change", "delivery", "waive", "--limitation", "L-CRD", "--reason", "接受风险", "--source", "owner", "--scope", "本次交付")
	dv := deliveryViewOf(m)
	lims, _ := dv["limitations"].([]any)
	if len(lims) != 1 || lims[0].(map[string]any)["waived"] != true {
		t.Fatalf("豁免要可见: %#v", dv)
	}
	acceptDelivery(t, dir, ExitOK)

	// 豁免绑当时候选：候选变化后豁免失效，阻断限制重新生效。
	commitFile(t, dir, "drift.txt", "drift\n")
	_, m, errb = runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "再看", "--scope", "fixture")
	if got := errText(m, errb); got == "" {
		t.Fatal("候选变化后旧豁免不能继续放行")
	}

	// 已解决的阻断限制不再阻断。
	os.Remove(filepath.Join(dir, "drift.txt"))
	runGit(t, dir, "add", "drift.txt")
	runGit(t, dir, "-c", "user.email=dev@example.com", "-c", "user.name=dev", "commit", "-m", "remove drift")
	head = headSHA(t, dir)
	v3 := withLimitation()
	v3["candidate_head"] = head
	v3["pr"].(map[string]any)["head_sha"] = head
	v3["builds"].([]any)[0].(map[string]any)["source_commit"] = head
	v3["limitations"].([]any)[0].(map[string]any)["resolved"] = true
	writeDeliveryManifest(t, dir, "lim4.json", v3)
	m = importDelivery(t, dir, ExitOK, "lim4.json")
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("已解决限制不再阻断: %#v", issueCodes(m))
	}
}

func TestDeliveryManifestTamperAndRedaction(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 清单文件被改：旧读回不再新鲜，不能放行，状态里可见。
	writeDeliveryManifest(t, dir, "ok.json", deliveryManifest(head))
	importDelivery(t, dir, ExitOK, "ok.json")
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "ok.json"), "tampered\n")
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "摘要") {
		t.Fatalf("清单摘要漂移不能放行: %s", got)
	}
	st := must(t, dir, ExitOK, "status")
	if dv := deliveryViewOf(st); dv["fresh"] != false {
		t.Fatalf("摘要漂移要在状态里可见: %#v", dv)
	}

	// 凭据必须脱敏：日志和 JSON 输出不含 token。
	secret := deliveryManifest(head)
	secret["limitations"] = []any{map[string]any{
		"id": "L1", "kind": "note", "description": "临时调试 token=abc123secret 待回收",
	}}
	secret["note"] = "kubectl --token=abc123secret 读回"
	writeDeliveryManifest(t, dir, "secret.json", secret)
	m = importDelivery(t, dir, ExitOK, "secret.json")
	b, _ := json.Marshal(m)
	if strings.Contains(string(b), "abc123secret") {
		t.Fatalf("凭据必须脱敏: %s", b)
	}
	st = must(t, dir, ExitOK, "status")
	b, _ = json.Marshal(st)
	if strings.Contains(string(b), "abc123secret") {
		t.Fatalf("status 里凭据必须脱敏: %s", b)
	}
}

func TestDeliveryWarningsDoNotBlock(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// CI 失败、reviewer 要求修改、构建结果失败：作为警告单独展示，不做候选一致性阻断。
	v := deliveryManifest(head)
	v["pr"].(map[string]any)["ci"] = "failing"
	v["pr"].(map[string]any)["reviews"] = "changes_requested"
	v["pr"].(map[string]any)["mergeable"] = "conflicting"
	v["builds"].([]any)[0].(map[string]any)["result"] = "failed"
	writeDeliveryManifest(t, dir, "warn.json", v)
	m := importDelivery(t, dir, ExitOK, "warn.json")
	codes := issueCodes(m)
	joined := strings.Join(codes, ",")
	for _, want := range []string{"ci_failing", "reviews_changes_requested", "pr_conflicting", "build_failed"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("要展示 %s: %s", want, joined)
		}
	}
	for _, raw := range deliveryIssues(m) {
		if raw.(map[string]any)["severity"] == "blocking" {
			t.Fatalf("过程状态是警告不是一致性阻断: %#v", raw)
		}
	}
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("只有过程状态警告时算一致: %#v", deliveryViewOf(m))
	}
}

func TestDeliveryImportMoreValidation(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// 未知子命令与缺文件。
	must(t, dir, ExitUsage, "change", "delivery", "merge")
	if code, _, _ := runAt(t, dir, "change", "delivery"); code != ExitUsage {
		t.Fatal("缺子命令应报用法")
	}
	must(t, dir, ExitUsage, "change", "delivery", "import", "--file", ".lauren/reports/none.json", "--source", "self")

	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"PR 缺 repo", func(v map[string]any) { v["pr"].(map[string]any)["repo"] = "" }, "PR 缺少"},
		{"base 不是 SHA", func(v map[string]any) { v["pr"].(map[string]any)["base_sha"] = "main" }, "base_sha"},
		{"head 不是 SHA", func(v map[string]any) { v["pr"].(map[string]any)["head_sha"] = "x" }, "head_sha"},
		{"mergeable 取值", func(v map[string]any) { v["pr"].(map[string]any)["mergeable"] = "yes" }, "mergeable"},
		{"reviews 取值", func(v map[string]any) { v["pr"].(map[string]any)["reviews"] = "ok" }, "reviews"},
		{"read_at 格式", func(v map[string]any) { v["read_at"] = "昨天" }, "RFC3339"},
		{"依赖缺 id", func(v map[string]any) {
			v["dependencies"] = []any{map[string]any{"repo": "org/x"}}
		}, "id 或 repo"},
		{"依赖重复", func(v map[string]any) {
			dep := v["dependencies"].([]any)[0]
			v["dependencies"] = []any{dep, dep}
		}, "重复"},
		{"构建缺 pipeline", func(v map[string]any) {
			delete(v["builds"].([]any)[0].(map[string]any), "pipeline")
		}, "pipeline"},
		{"构建重复", func(v map[string]any) {
			b := v["builds"].([]any)[0]
			v["builds"] = []any{b, b}
		}, "重复"},
		{"构建 result 取值", func(v map[string]any) {
			v["builds"].([]any)[0].(map[string]any)["result"] = "green"
		}, "result"},
		{"构建报告不在报告目录", func(v map[string]any) {
			v["builds"].([]any)[0].(map[string]any)["report"] = "artifacts/accept.json"
		}, "报告"},
		{"部署缺 namespace", func(v map[string]any) {
			delete(v["deployments"].([]any)[0].(map[string]any), "namespace")
		}, "cluster 或 namespace"},
		{"部署重复", func(v map[string]any) {
			d := v["deployments"].([]any)[0]
			v["deployments"] = []any{d, d}
		}, "重复"},
		{"部署缺 id", func(v map[string]any) {
			delete(v["deployments"].([]any)[0].(map[string]any), "id")
		}, "缺少 id"},
		{"限制缺 kind", func(v map[string]any) {
			v["limitations"] = []any{map[string]any{"id": "L1", "description": "a"}}
		}, "kind"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := deliveryManifest(head)
			tc.mutate(v)
			writeDeliveryManifest(t, dir, "more.json", v)
			_, m, errb := runAt(t, dir, "change", "delivery", "import", "--file", ".lauren/reports/more.json", "--source", "self")
			if !strings.Contains(errText(m, errb), tc.want) {
				t.Fatalf("应拒绝（%s）: %s", tc.want, errText(m, errb))
			}
		})
	}

	// 清单必须是 JSON，且不能超过 256KB。
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "notjson.json"), "not json\n")
	_, m, errb := runAt(t, dir, "change", "delivery", "import", "--file", ".lauren/reports/notjson.json", "--source", "self")
	if !strings.Contains(errText(m, errb), "JSON") {
		t.Fatalf("非 JSON 清单应拒绝: %s", errText(m, errb))
	}
	writeFile(t, filepath.Join(dir, ".lauren", "reports", "big.json"), strings.Repeat(" ", 257*1024))
	_, m, errb = runAt(t, dir, "change", "delivery", "import", "--file", ".lauren/reports/big.json", "--source", "self")
	if !strings.Contains(errText(m, errb), "256KB") {
		t.Fatalf("超大清单应拒绝: %s", errText(m, errb))
	}
}

func TestDeliveryGenerationAndMergeSHAMismatch(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	// PR 记录的合入 SHA 与本次集成记录不一致：合入事实不能张冠李戴。
	mergeSHA := strings.Repeat("6", 40)
	must(t, dir, ExitOK, "change", "integration", "record", "--sha", mergeSHA, "--reason", "合入 main")
	v := deliveryManifest(head)
	v["pr"].(map[string]any)["merged"] = true
	v["pr"].(map[string]any)["merged_sha"] = strings.Repeat("7", 40)
	writeDeliveryManifest(t, dir, "merged.json", v)
	m := importDelivery(t, dir, ExitOK, "merged.json")
	if !hasIssue(m, "merge_sha_mismatch") {
		t.Fatalf("合入 SHA 不一致: %#v", issueCodes(m))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "merge_sha_mismatch") {
		t.Fatalf("合入 SHA 不一致不能放行: %s", got)
	}
	must(t, dir, ExitOK, "change", "integration", "withdraw", "--reason", "重走")

	// 修订方案推进 validation generation：清单绑定的验收代次过期。
	v = deliveryManifest(head)
	writeDeliveryManifest(t, dir, "gen.json", v)
	importDelivery(t, dir, ExitOK, "gen.json")
	writeFile(t, filepath.Join(dir, "artifacts", "plan2.json"), `{"approach":"a2","risks":"r","prechecks":["p"]}`)
	must(t, dir, ExitOK, "change", "revise", "--stage", "制定方案", "--artifact", "artifacts/plan2.json",
		"--reason", "换实现", "--trigger", "Replace 取消卡死", "--impact", "implementation")
	st := must(t, dir, ExitOK, "status")
	if !hasIssue(st, "generation_mismatch") {
		t.Fatalf("修订后清单应按 generation 过期: %#v", issueCodes(st))
	}
	if dv := deliveryViewOf(st); dv["fresh"] != false || dv["consistent"] != false {
		t.Fatalf("代次过期要在状态里可见: %#v", dv)
	}
	// 旧清单的豁免同样失效：阻断限制重新生效。
	if dv := deliveryViewOf(st); dv["pr"] == nil {
		t.Fatalf("过期清单的对象仍要展示: %#v", dv)
	}

	// 修订后针对新代次重新导入：清单恢复新鲜，代次问题消失。
	writeDeliveryManifest(t, dir, "gen2.json", deliveryManifest(head))
	m = importDelivery(t, dir, ExitOK, "gen2.json")
	if hasIssue(m, "generation_mismatch") {
		t.Fatalf("新代次重新导入后不应再有代次问题: %#v", issueCodes(m))
	}
}

func TestDeliveryMissingManifestFile(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)
	head := headSHA(t, dir)

	writeDeliveryManifest(t, dir, "ok.json", deliveryManifest(head))
	importDelivery(t, dir, ExitOK, "ok.json")
	os.Remove(filepath.Join(dir, ".lauren", "reports", "ok.json"))
	st := must(t, dir, ExitOK, "status")
	if !hasIssue(st, "manifest_digest_drift") {
		t.Fatalf("清单缺失要可见: %#v", issueCodes(st))
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "缺失") {
		t.Fatalf("清单缺失不能放行: %s", got)
	}
}

// 端到端：API PR/tag → 主仓 PR/rebase → ACI 镜像 → 测试环境 → 最终候选一致性检查。
func TestDeliveryEndToEnd(t *testing.T) {
	dir := t.TempDir()
	deliveryProject(t, dir)
	gitInit(t, dir)
	walkDeliveryAccept(t, dir)

	// 第一轮：API release tag v0.3.0、主仓 PR head、ACI 构建和 sa128-sqa 部署都指向 head1。
	head1 := headSHA(t, dir)
	writeDeliveryManifest(t, dir, "round1.json", deliveryManifest(head1))
	m := importDelivery(t, dir, ExitOK, "round1.json")
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("第一轮应一致: %#v", issueCodes(m))
	}

	// rebase：PR head 前进到 head2，旧清单的 QA 和状态读回全部指向旧候选。
	commitFile(t, dir, "rebase-fix.txt", "conflict handling\n")
	head2 := headSHA(t, dir)
	if head2 == head1 {
		t.Fatal("夹具错误：rebase 后 HEAD 没变")
	}
	_, m, errb := runAt(t, dir, "change", "accept", "--what", "delivery", "--source", "human", "--reason", "看过", "--scope", "fixture")
	if got := errText(m, errb); !strings.Contains(got, "candidate_mismatch") {
		t.Fatalf("rebase 后旧候选不能交付: %s", got)
	}

	// 第二轮：rebase 后用新候选重新构建、重新部署测试环境、重新读回。
	// rebase 同时作废旧候选上的验收检查，按 policy 要在新候选上重验。
	must(t, dir, ExitOK, "check", "--name", "interact", "--environment", "integration")
	v := deliveryManifest(head2)
	v["builds"].([]any)[0].(map[string]any)["id"] = "aci-1002"
	v["builds"].([]any)[0].(map[string]any)["image_digest"] = "sha256:" + digestB
	v["deployments"].([]any)[0].(map[string]any)["image_digest"] = "sha256:" + digestB
	writeDeliveryManifest(t, dir, "round2.json", v)
	m = importDelivery(t, dir, ExitOK, "round2.json")
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("第二轮重新读回后应一致: %#v", issueCodes(m))
	}
	acceptDelivery(t, dir, ExitOK)

	// 合入 main：生产发布证据必须绑合入 SHA，分支镜像不能冒充。
	must(t, dir, ExitOK, "change", "integration", "record", "--sha", head2, "--reason", "合入 main")
	v = deliveryManifest(head2)
	v["builds"] = []any{
		map[string]any{
			"id": "aci-1002", "pipeline": "aci", "source_commit": head2,
			"image_repo": "registry/cafe", "image_tag": "v0.3.0-rc2",
			"image_digest": "sha256:" + digestB, "result": "success",
		},
	}
	v["deployments"] = []any{
		map[string]any{
			"id": "sa128-sqa", "environment": "integration", "cluster": "sa128", "namespace": "sqa",
			"image_digest": "sha256:" + digestB, "rollout_version": "cafe-v0.3.0-rc2", "ready": true,
		},
		map[string]any{
			"id": "prod-rollout", "environment": "production", "cluster": "prod", "namespace": "cafe",
			"image_digest": "sha256:" + digestB, "rollout_version": "cafe-v0.3.0", "ready": true,
		},
	}
	writeDeliveryManifest(t, dir, "round3.json", v)
	m = importDelivery(t, dir, ExitOK, "round3.json")
	if deliveryViewOf(m)["consistent"] != true {
		t.Fatalf("合入 SHA 的生产部署应一致: %#v", issueCodes(m))
	}
	// 最终一致性检查通过，交付候选可推进。
	if must(t, dir, ExitOK, "change", "advance")["stage"] != StageRetro {
		t.Fatal("最终一致性检查通过应放行")
	}
}
