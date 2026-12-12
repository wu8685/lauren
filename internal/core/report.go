package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (p Project) reportsDir() string {
	d := strings.TrimSpace(p.Defaults.ReportsDir)
	if d == "" {
		return ".lauren/reports"
	}
	return filepath.ToSlash(filepath.Clean(d))
}

func validateReportsDir(d string) error {
	if strings.TrimSpace(d) == "" {
		return nil
	}
	if filepath.IsAbs(d) || strings.Contains(d, "..") {
		return fmt.Errorf("defaults.reports_dir 必须是 .lauren 下的相对路径")
	}
	clean := filepath.ToSlash(filepath.Clean(d))
	if clean == ".lauren" || !strings.HasPrefix(clean, ".lauren/") {
		return fmt.Errorf("defaults.reports_dir 必须在 .lauren/ 下")
	}
	if clean == ".lauren/runtime" || strings.HasPrefix(clean, ".lauren/runtime/") || clean == ".lauren/problems" || strings.HasPrefix(clean, ".lauren/problems/") {
		return fmt.Errorf("defaults.reports_dir 不能占用 runtime 或 problems")
	}
	return nil
}

func reportPathOK(proj Project, rel string) (string, error) {
	if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		return "", fmt.Errorf("报告路径必须是项目内的相对路径")
	}
	clean := filepath.ToSlash(filepath.Clean(rel))
	dir := proj.reportsDir()
	if clean != dir && !strings.HasPrefix(clean, dir+"/") {
		return "", fmt.Errorf("报告必须放在 %s", dir)
	}
	return clean, nil
}

func fileDigest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func validSourceKind(kind string) bool {
	switch kind {
	case "self", "declared", "external":
		return true
	default:
		return false
	}
}

func (c *Change) latestReport(requirement string) *QAReport {
	var found *QAReport
	for i := range c.Reports {
		if c.Reports[i].Requirement == requirement {
			found = &c.Reports[i]
		}
	}
	return found
}

func requirementCheck(proj Project, id string) string {
	for _, req := range proj.Requirements {
		if req.ID == id {
			return req.Check
		}
	}
	return ""
}

func (c *Change) describeReport(root string, proj Project, rep QAReport, fp Fingerprint) (bool, string) {
	if latest := c.latestReport(rep.Requirement); latest != nil && latest.ID != rep.ID {
		return false, "已被同一要求的更新报告代替"
	}
	spec := findCheck(proj, requirementCheck(proj, rep.Requirement))
	note := c.reportGate(root, proj, Requirement{ID: rep.Requirement, RequiresReport: true}, spec, fp)
	return note == "", note
}

// reportRevisionGate 核对报告的需求/方案身份：属于修订前的 validation generation
// 或修订前的需求/方案内容时，报告只作归档。所有者明确授权的复用（evidence reuse）
// 可以跨越这一层；缺这两个字段的旧报告按修订前规则评估，历史证据不被破坏。
// 要求级门禁和 AC 逐项结论共用这一条规则，不各建一套。
func (c *Change) reportRevisionGate(rep *QAReport) string {
	if c.reportReused(rep.Requirement) {
		return ""
	}
	if rep.EvidenceGeneration != 0 && rep.EvidenceGeneration != c.EvidenceGeneration {
		return "要求 " + rep.Requirement + " 的 QA 报告属于修订前的 validation generation，只作归档"
	}
	if subject := c.subjectHash(); rep.Subject != "" && subject != "" && rep.Subject != subject {
		return "要求 " + rep.Requirement + " 的 QA 报告针对修订前的需求或方案，只作归档"
	}
	return ""
}

func (c *Change) reportGate(root string, proj Project, req Requirement, spec *CheckSpec, fp Fingerprint) string {
	if !req.RequiresReport {
		return ""
	}
	rep := c.latestReport(req.ID)
	if rep == nil {
		return "要求 " + req.ID + " 需要 QA 报告，还没有提交"
	}
	if why := c.reportRevisionGate(rep); why != "" {
		return why
	}
	if fp.Kind != "ok" || rep.Fingerprint != fp.Hash {
		return "要求 " + req.ID + " 的 QA 报告不属于当前候选"
	}
	if spec != nil && !envAccepted(*spec, proj, rep.Environment) {
		return "要求 " + req.ID + " 的 QA 报告环境不被该检查接受"
	}
	full := filepath.Join(root, filepath.FromSlash(rep.Path))
	sum, err := fileDigest(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "要求 " + req.ID + " 的 QA 报告文件缺失"
		}
		return "要求 " + req.ID + " 的 QA 报告无法读取"
	}
	if sum != rep.Digest {
		return "要求 " + req.ID + " 的 QA 报告摘要不一致"
	}
	if why := reportACComplete(req, rep); why != "" {
		return why
	}
	return ""
}

// reportACComplete 要求 QA 报告逐项说明每条验收条件：验证过，或未覆盖并给出原因。
// 只复述实现方矩阵、漏掉任何一条 AC，都不能算完整验收。
func reportACComplete(req Requirement, rep *QAReport) string {
	if len(req.ACs) == 0 {
		return ""
	}
	var missing []string
	for _, ac := range req.ACs {
		answered := containsStr(rep.ACVerified, ac.ID)
		if !answered {
			for _, gap := range rep.ACUncovered {
				if gap.ID == ac.ID && strings.TrimSpace(gap.Reason) != "" {
					answered = true
				}
			}
		}
		if !answered {
			missing = append(missing, ac.ID)
			continue
		}
		if rep.ACRevisions[ac.ID] != acRevision(ac) {
			return "要求 " + req.ID + " 的 QA 报告基于旧版验收条件 " + ac.ID + "，AC 已修订，需要重新逐项说明"
		}
	}
	if len(missing) > 0 {
		return "要求 " + req.ID + " 的 QA 报告没有逐项说明验收条件 " + strings.Join(missing, "、")
	}
	return ""
}
