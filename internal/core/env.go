package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 环境证据不承认 staging 和 production：那里的读回必须是 release_readback
// 检查绑目标集成分支的精确合入 SHA，分支镜像的验证不能冒充。
func envEvidenceEnvAllowed(proj Project, env string) bool {
	if env == "staging" || env == "production" {
		return false
	}
	return containsStr(proj.Environments, env)
}

var digestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var digestRefRE = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// workloadIdentity 要求容器工作负载记录镜像 digest（推荐）或不可变引用。
// 可变的 tag 和 build SHA 都不能标识实际跑的是哪一份镜像。
func workloadIdentity(w WorkloadVersion) string {
	if digestRE.MatchString(w.ImageDigest) {
		return ""
	}
	if digestRefRE.MatchString(w.ImageRef) {
		return ""
	}
	if w.ImageDigest != "" || w.ImageRef != "" {
		return "镜像版本必须是不可变的：image_digest 写 sha256:<64 位十六进制>，或 image_ref 写 name@sha256:<digest>。可变 tag 和 build SHA 不能标识工作负载"
	}
	return "容器工作负载必须记录镜像 digest（推荐）或 name@sha256:... 的不可变引用，不能只写“已部署”或 build SHA"
}

// envReportInput 是外部执行后导入的结构化报告。Lauren 不执行部署、
// 也不持有集群凭据；报告的来源只是声明，SourceVerified 恒为 false。
type envReportInput struct {
	Environment   string          `json:"environment"`
	Cluster       string          `json:"cluster"`
	Namespace     string          `json:"namespace"`
	ObjectKind    string          `json:"object_kind"`
	ObjectName    string          `json:"object_name"`
	Executor      string          `json:"executor"`
	CandidateHead string          `json:"candidate_head"`
	Workload      WorkloadVersion `json:"workload"`
	Scenario      string          `json:"scenario"`
	AcceptanceIDs []string        `json:"acceptance_ids"`
	Actions       []string        `json:"actions"`
	Observations  []string        `json:"observations"`
	Unverified    []string        `json:"unverified"`
	Report        string          `json:"report"`
	Result        string          `json:"result"`
	Cleanup       string          `json:"cleanup"`
	TempResources []string        `json:"temp_resources"`
	FixOf         string          `json:"fix_of"`
	Note          string          `json:"note"`
}

func redactAll(list []string) []string {
	var out []string
	for _, s := range list {
		if strings.TrimSpace(s) == "" {
			continue
		}
		out = append(out, redact(s))
	}
	return out
}

// validateEnvReport 把导入报告变成一条证据。任何关键事实缺失或自相矛盾都拒绝，
// 不允许把"执行了部署命令"记成行为验证通过。
func validateEnvReport(root string, proj Project, ch *Change, fp Fingerprint, in envReportInput) (EnvEvidence, error) {
	ev := EnvEvidence{
		ID: newID("e-"), Environment: strings.TrimSpace(in.Environment),
		Cluster: strings.TrimSpace(in.Cluster), Namespace: strings.TrimSpace(in.Namespace),
		ObjectKind: strings.TrimSpace(in.ObjectKind), ObjectName: strings.TrimSpace(in.ObjectName),
		Executor: strings.TrimSpace(in.Executor), CandidateHead: strings.TrimSpace(in.CandidateHead),
		Scenario: strings.TrimSpace(in.Scenario), Workload: in.Workload,
		Actions: redactAll(in.Actions), Observations: redactAll(in.Observations),
		Unverified: redactAll(in.Unverified), TempResources: redactAll(in.TempResources),
		Result: strings.TrimSpace(in.Result), Cleanup: strings.TrimSpace(in.Cleanup),
		FixOf: strings.TrimSpace(in.FixOf), Note: redact(strings.TrimSpace(in.Note)),
		At: time.Now().UTC(),
	}
	if !envEvidenceEnvAllowed(proj, ev.Environment) {
		if containsStr(proj.Environments, ev.Environment) {
			return ev, fmt.Errorf("环境 %s 的证据必须走 release_readback 检查并绑精确合入 SHA，环境验证证据只覆盖非生产环境，分支镜像验证不能冒充生产发布读回", ev.Environment)
		}
		return ev, fmt.Errorf("环境 %s 不在项目 environments 里", ev.Environment)
	}
	for _, field := range []struct{ name, value string }{
		{"cluster", ev.Cluster}, {"namespace", ev.Namespace},
		{"object_kind", ev.ObjectKind}, {"object_name", ev.ObjectName},
		{"executor", ev.Executor}, {"scenario", ev.Scenario},
	} {
		if field.value == "" {
			return ev, fmt.Errorf("环境证据缺少 %s", field.name)
		}
	}
	if len(in.AcceptanceIDs) == 0 {
		return ev, fmt.Errorf("环境证据必须引用至少一个 AC-ID（acceptance_ids）")
	}
	seen := map[string]bool{}
	for _, id := range in.AcceptanceIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return ev, fmt.Errorf("acceptance_ids 里有空项")
		}
		if seen[id] {
			return ev, fmt.Errorf("AC-ID %s 重复", id)
		}
		seen[id] = true
		found := false
		for _, req := range proj.Requirements {
			if req.ID == id {
				found = true
				break
			}
		}
		if !found {
			return ev, fmt.Errorf("AC-ID %s 不是项目里已有的要求", id)
		}
		ev.AcceptanceIDs = append(ev.AcceptanceIDs, id)
	}
	sort.Strings(ev.AcceptanceIDs)
	if !isSHA(ev.CandidateHead) {
		return ev, fmt.Errorf("candidate_head 必须是提交 SHA，记录验证针对的候选")
	}
	if fp.Kind != "ok" {
		return ev, fmt.Errorf("%s", fp.Note)
	}
	if ev.CandidateHead != fp.Head {
		return ev, fmt.Errorf("报告验证的候选 HEAD %s 与当前工作区 %s 不一致。候选变了旧证据不能继续用，先同步候选再导入", ev.CandidateHead, fp.Head)
	}
	if len(ev.Actions) == 0 {
		return ev, fmt.Errorf("必须记录实际操作输入（actions）")
	}
	switch ev.Result {
	case EnvResultPass, EnvResultFail, EnvResultBlocked:
	case "":
		return ev, fmt.Errorf("缺少 result，只能是 pass、fail 或 environment_blocked")
	default:
		return ev, fmt.Errorf("result 只能是 pass、fail 或 environment_blocked。失败和环境限制分开记录")
	}
	switch ev.Cleanup {
	case CleanupCompleted, CleanupNotRequired, CleanupBlocked:
	case "":
		return ev, fmt.Errorf("缺少 cleanup，只能是 completed、not_required 或 blocked")
	default:
		return ev, fmt.Errorf("cleanup 只能是 completed、not_required 或 blocked")
	}
	if ev.Result == EnvResultBlocked && strings.TrimSpace(ev.Note) == "" {
		return ev, fmt.Errorf("environment_blocked 必须用 note 写明环境限制，限制要可查询")
	}
	if ev.Result == EnvResultFail {
		if strings.TrimSpace(ev.Note) == "" {
			return ev, fmt.Errorf("fail 必须用 note 写明失败原因，原因要可查询")
		}
		if len(ev.Observations) == 0 {
			return ev, fmt.Errorf("fail 也要记录真实读回（observations），不能只写“失败了”")
		}
	}
	if len(ev.TempResources) > 0 && ev.Cleanup == CleanupNotRequired {
		return ev, fmt.Errorf("记录了临时资源就不能写 cleanup=not_required，要记录清理结果")
	}
	if ev.Cleanup == CleanupBlocked {
		if len(ev.TempResources) == 0 {
			return ev, fmt.Errorf("cleanup=blocked 必须列出没清掉的临时资源（temp_resources）")
		}
		if ev.Result == EnvResultPass {
			return ev, fmt.Errorf("清理被阻断是环境限制，不能写成验证通过。把 result 记成 environment_blocked 并说明限制")
		}
	}
	if why := workloadIdentity(ev.Workload); why != "" {
		if ev.Result != EnvResultBlocked {
			return ev, fmt.Errorf("%s", why)
		}
		if ev.Workload.ImageDigest != "" || ev.Workload.ImageRef != "" {
			return ev, fmt.Errorf("%s", why)
		}
	}
	if ev.Result == EnvResultPass {
		if len(ev.Observations) == 0 {
			return ev, fmt.Errorf("只有部署成功、没有行为读回（observations）时，环境场景不能记为 pass")
		}
		if !ev.Workload.Ready {
			return ev, fmt.Errorf("没有 Ready 读回不能记为 pass。部署命令退出码不是工作负载就绪证据")
		}
		if strings.TrimSpace(ev.Workload.RolloutVersion) == "" {
			return ev, fmt.Errorf("pass 必须记录实际 rollout 版本（rollout_version）")
		}
	}
	rel, err := reportPathOK(proj, strings.TrimSpace(in.Report))
	if err != nil {
		return ev, err
	}
	sum, err := fileDigest(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ev, fmt.Errorf("无法读取原始报告 %s", rel)
	}
	ev.ReportPath = rel
	ev.ReportDigest = sum
	if ev.FixOf != "" {
		if ev.Result != EnvResultPass {
			return ev, fmt.Errorf("fix_of 只用于修复后复验通过的证据")
		}
		var prev *EnvEvidence
		for i := range ch.EnvEvidence {
			if ch.EnvEvidence[i].ID == ev.FixOf {
				prev = &ch.EnvEvidence[i]
			}
		}
		if prev == nil {
			return ev, fmt.Errorf("fix_of 指向的证据 %s 不存在", ev.FixOf)
		}
		if prev.Result != EnvResultFail || prev.Scenario != ev.Scenario {
			return ev, fmt.Errorf("fix_of 必须指向同一场景的失败证据，形成发现到复验的链")
		}
		overlap := false
		for _, id := range prev.AcceptanceIDs {
			if containsStr(ev.AcceptanceIDs, id) {
				overlap = true
				break
			}
		}
		if !overlap {
			return ev, fmt.Errorf("fix_of 的失败证据与本次证据没有共同的 AC-ID")
		}
	}
	ev.Fingerprint = fp.Hash
	ev.EvidenceGeneration = ch.EvidenceGeneration
	return ev, nil
}

// envEffective 计算一条环境证据对当前候选是否仍然适用。候选指纹或
// validation generation 变了就失效；修订后的复用授权不覆盖环境证据，
// 真实环境必须在当前候选上重新验证。
func (c *Change) envEffective(ev EnvEvidence, fp Fingerprint) string {
	if fp.Kind != "ok" || ev.Fingerprint != fp.Hash {
		return "stale"
	}
	if ev.EvidenceGeneration != c.EvidenceGeneration {
		return "stale"
	}
	return ev.Result
}

// envReportFresh 重新核对原始报告摘要。报告被改或丢失时证据不再新鲜。
func envReportFresh(root string, ev EnvEvidence) (bool, string) {
	sum, err := fileDigest(filepath.Join(root, filepath.FromSlash(ev.ReportPath)))
	if err != nil {
		if os.IsNotExist(err) {
			return false, "原始报告缺失"
		}
		return false, "原始报告无法读取"
	}
	if sum != ev.ReportDigest {
		return false, "原始报告摘要不一致"
	}
	return true, ""
}

// envScenarioGate 判定一个验收场景是否被仍有效的环境证据满足。
// 同一（场景、环境）只看最新一条：后来的 fail 或 environment_blocked
// 盖过更早的 pass，另一个环境的记录不互相覆盖。
func (c *Change) envScenarioGate(root, reqID, scenario string, fp Fingerprint) string {
	latest := map[string]int{}
	for i := range c.EnvEvidence {
		ev := &c.EnvEvidence[i]
		if ev.Scenario != scenario || !containsStr(ev.AcceptanceIDs, reqID) {
			continue
		}
		if c.envEffective(*ev, fp) == "stale" {
			continue
		}
		latest[ev.Environment] = i
	}
	if len(latest) == 0 {
		return "场景 " + scenario + " 没有仍有效的环境验证证据。候选或镜像变了之后旧证据不能继续满足当前验收"
	}
	envs := make([]string, 0, len(latest))
	for env := range latest {
		envs = append(envs, env)
	}
	sort.Strings(envs)
	pass := false
	var bad []string
	for _, env := range envs {
		ev := c.EnvEvidence[latest[env]]
		fresh, why := envReportFresh(root, ev)
		switch {
		case !fresh:
			bad = append(bad, "场景 "+scenario+" 在 "+env+" 的"+why)
		case ev.Result == EnvResultPass:
			pass = true
		default:
			note := ev.Note
			if ev.Cleanup == CleanupBlocked {
				if note != "" {
					note += "；"
				}
				note += "清理被阻断：" + strings.Join(ev.TempResources, "、")
			}
			msg := "场景 " + scenario + " 在 " + env + " 的最新结果是 " + ev.Result + "，不能沿用更早的通过"
			if note != "" {
				msg += "：" + note
			}
			bad = append(bad, msg)
		}
	}
	if pass {
		return ""
	}
	return strings.Join(bad, "；")
}

// envGate 是 requirementMet 的环境验证部分。只检查要求声明过的场景；
// 额外的环境证据记录在变更里但不放行其他要求。
func (c *Change) envGate(root string, req Requirement, fp Fingerprint) string {
	for _, scenario := range req.EnvScenarios {
		if why := c.envScenarioGate(root, req.ID, scenario, fp); why != "" {
			return why
		}
	}
	return ""
}

// noteEnvEvidence 把环境验证的失败记入公共问题库（反例），并在修复后
// 复验通过时把链补全。第一次失败只记录，不晋升；处置仍发生在复盘。
func noteEnvEvidence(root string, proj *Project, ch *Change, ev EnvEvidence, fp Fingerprint) error {
	if ev.Result == EnvResultFail {
		layer := "interaction"
		if len(ev.AcceptanceIDs) > 0 {
			if spec := findCheck(*proj, requirementCheck(*proj, ev.AcceptanceIDs[0])); spec != nil {
				layer = spec.Layer
			}
		}
		pb, _, err := recordProblem(root, proj, ch, problemInput{
			Title: ev.Scenario + " 环境验证失败", Layer: layer, Symptom: "真实环境验证失败",
			Actual: ev.Note, Scope: "change",
		}, fp, false)
		if err != nil {
			return err
		}
		pb.FailEnv = ev.ID
		pb.PassEnv = ""
		pb.VerifiedFixed = false
		return saveLibraryProblem(root, pb)
	}
	if ev.Result == EnvResultPass && ev.FixOf != "" {
		libs, err := loadLibrary(root)
		if err != nil {
			return err
		}
		for _, pb := range libs {
			if pb.FailEnv != ev.FixOf {
				continue
			}
			pb.PassEnv = ev.ID
			pb.VerifiedFixed = true
			if err := saveLibraryProblem(root, pb); err != nil {
				return err
			}
		}
	}
	return nil
}

// envReportFile 解析导入的结构化报告文件。
func envReportFile(path string) (envReportInput, error) {
	var in envReportInput
	b, err := os.ReadFile(path)
	if err != nil {
		return in, err
	}
	if len(b) > 256*1024 {
		return in, fmt.Errorf("环境验证报告超过 256KB")
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return in, fmt.Errorf("环境验证报告不是 JSON：%w", err)
	}
	return in, nil
}
