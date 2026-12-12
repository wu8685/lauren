package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	ACPriorityHigh   = "high"
	ACPriorityNormal = "normal"
)

// 验收条件的覆盖状态。门禁只认 verified 和 waived；其余都会在交付时点名。
const (
	ACStateVerified    = "verified"
	ACStateWaived      = "waived"
	ACStateFailed      = "failed"
	ACStateStale       = "stale"
	ACStateNotExecuted = "not_executed"
	ACStateSkipped     = "skipped"
	ACStateUncovered   = "uncovered"
	ACStateQAMissing   = "qa_missing"
)

var acIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (ac AcceptanceCondition) priority() string {
	if ac.Priority == "" {
		return ACPriorityNormal
	}
	return ac.Priority
}

// acRevision 是验收条件内容的语义修订号：同 ID 内容变了就是另一版要求。
func acRevision(ac AcceptanceCondition) string {
	payload := struct {
		ID       string `json:"id"`
		Behavior string `json:"behavior"`
		Given    string `json:"given,omitempty"`
		When     string `json:"when,omitempty"`
		Then     string `json:"then,omitempty"`
		Priority string `json:"priority"`
	}{ac.ID, ac.Behavior, ac.Given, ac.When, ac.Then, ac.priority()}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

func projectHasACs(proj Project) bool {
	for _, req := range proj.Requirements {
		if len(req.ACs) > 0 {
			return true
		}
	}
	return false
}

func findAC(proj Project, id string) (Requirement, AcceptanceCondition, bool) {
	for _, req := range proj.Requirements {
		for _, ac := range req.ACs {
			if ac.ID == id {
				return req, ac, true
			}
		}
	}
	return Requirement{}, AcceptanceCondition{}, false
}

func acRevisionMap(proj Project) map[string]string {
	out := map[string]string{}
	for _, req := range proj.Requirements {
		for _, ac := range req.ACs {
			out[ac.ID] = acRevision(ac)
		}
	}
	return out
}

// acRevisionDiff 比较上次见到的 AC 修订，产出“修订 / 删除 / 新增”的历史描述。
func acRevisionDiff(old, new map[string]string) string {
	var revised, removed, added []string
	for id, rev := range old {
		nr, ok := new[id]
		if !ok {
			removed = append(removed, id)
			continue
		}
		if nr != rev {
			revised = append(revised, id)
		}
	}
	for id := range new {
		if _, ok := old[id]; !ok {
			added = append(added, id)
		}
	}
	if len(revised)+len(removed)+len(added) == 0 {
		return ""
	}
	var parts []string
	if len(revised) > 0 {
		sort.Strings(revised)
		parts = append(parts, "修订 "+strings.Join(revised, "、"))
	}
	if len(removed) > 0 {
		sort.Strings(removed)
		parts = append(parts, "删除 "+strings.Join(removed, "、"))
	}
	if len(added) > 0 {
		sort.Strings(added)
		parts = append(parts, "新增 "+strings.Join(added, "、"))
	}
	return "验收条件变化：" + strings.Join(parts, "；") + "，相关证据按规则失效"
}

// acQAFinding 是一条 AC 在 QA 报告里的最新逐项结论。
type acQAFinding struct {
	report   *QAReport
	result   string // verified 或 uncovered
	reason   string
	fresh    bool
	revMatch bool
	note     string
}

// verified 表示这条结论可以充当高风险 AC 的独立 QA 腿：
// 报告仍有效、基于当前 AC 修订、结论为验证通过，且来源不是实现方自报。
// 来源种类只是声明，程序不认证身份。
func (f *acQAFinding) verified() bool {
	return f != nil && f.fresh && f.revMatch && f.result == "verified" && f.report.SourceKind != "self"
}

// acBehavior 汇总映射检查的行为证据。有仍有效的通过就返回它；
// 否则区分 失败 / 没执行 / 证据过期 三种缺口。
func (c *Change) acBehavior(proj Project, fp Fingerprint, mapped []CheckSpec) (*CheckRun, string, string) {
	anyRun := false
	anyStale := false
	badEff := ""
	badWhy := ""
	for _, spec := range mapped {
		run, why := c.satisfying(spec, proj, fp)
		if run != nil {
			return run, ACStateVerified, ""
		}
		for i := range c.Runs {
			r := &c.Runs[i]
			if r.Name != spec.Name || !envAccepted(spec, proj, r.Environment) {
				continue
			}
			anyRun = true
			switch eff := c.effective(*r, fp); eff {
			case "stale":
				anyStale = true
			case "fail", "partial", "blocked":
				if badEff == "" {
					badEff = eff
					badWhy = why
				}
			}
		}
	}
	switch {
	case badEff != "":
		return nil, ACStateFailed, badWhy
	case !anyRun:
		return nil, ACStateNotExecuted, ""
	case anyStale:
		return nil, ACStateStale, ""
	default:
		return nil, ACStateNotExecuted, ""
	}
}

// acQA 找这条 AC 最新的 QA 逐项结论，并核对报告摘要、候选、环境和 AC 修订。
func (c *Change) acQA(root string, proj Project, req Requirement, ac AcceptanceCondition, fp Fingerprint) *acQAFinding {
	rev := acRevision(ac)
	spec := findCheck(proj, req.Check)
	for i := len(c.Reports) - 1; i >= 0; i-- {
		rep := &c.Reports[i]
		if rep.Requirement != req.ID {
			continue
		}
		result := ""
		reason := ""
		if containsStr(rep.ACVerified, ac.ID) {
			result = "verified"
		}
		for _, gap := range rep.ACUncovered {
			if gap.ID == ac.ID {
				result = "uncovered"
				reason = gap.Reason
			}
		}
		if result == "" {
			continue
		}
		f := &acQAFinding{report: rep, result: result, reason: reason, revMatch: rep.ACRevisions[ac.ID] == rev}
		switch {
		case !f.revMatch:
			f.note = "AC 已修订，QA 证据失效"
		case rep.EvidenceGeneration != 0 && rep.EvidenceGeneration != c.EvidenceGeneration && !c.reportReused(req.ID):
			// 与 reportGate 同一条规则：修订前的报告只作归档，不能充当 QA 腿。
			f.note = "QA 报告属于修订前的 validation generation，只作归档"
		case c.subjectHash() != "" && rep.Subject != "" && rep.Subject != c.subjectHash() && !c.reportReused(req.ID):
			f.note = "QA 报告针对修订前的需求或方案，只作归档"
		case fp.Kind != "ok" || rep.Fingerprint != fp.Hash:
			f.note = "QA 报告不属于当前候选"
		case spec != nil && !envAccepted(*spec, proj, rep.Environment):
			f.note = "QA 报告环境不被该检查接受"
		default:
			sum, err := fileDigest(filepath.Join(root, filepath.FromSlash(rep.Path)))
			switch {
			case err != nil && os.IsNotExist(err):
				f.note = "QA 报告文件缺失"
			case err != nil:
				f.note = "QA 报告无法读取"
			case sum != rep.Digest:
				f.note = "QA 报告摘要不一致"
			default:
				f.fresh = true
			}
		}
		return f
	}
	return nil
}

func (c *Change) acWaiver(acID, revision string, fp Fingerprint) (*ACWaiver, bool) {
	var latest *ACWaiver
	for i := range c.ACWaivers {
		if c.ACWaivers[i].AC == acID {
			latest = &c.ACWaivers[i]
		}
	}
	if latest == nil {
		return nil, false
	}
	// 豁免只绑它记录时的候选、AC 修订和 validation generation：
	// 修订需求/方案推进 generation 后，豁免要重新显式记录。
	valid := latest.Revision == revision && latest.Generation == c.EvidenceGeneration &&
		fp.Kind == "ok" && latest.Fingerprint == fp.Hash
	return latest, valid
}

// acStatus 是一条验收条件的完整覆盖评估。
type acStatus struct {
	AC       AcceptanceCondition
	Req      Requirement
	Revision string
	State    string
	Missing  []string
	Run      *CheckRun
	QA       *acQAFinding
	Waiver   *ACWaiver
	Note     string
}

// evaluateACs 计算所有验收条件的覆盖状态。没有声明 AC 的项目返回空，行为不变。
func (c *Change) evaluateACs(root string, proj Project, fp Fingerprint) []acStatus {
	if !projectHasACs(proj) {
		return nil
	}
	active := c.checks(proj)
	authorized := proj.Checks
	if c.Plan != nil {
		authorized = c.Plan.Authorized
	}
	var out []acStatus
	for _, req := range proj.Requirements {
		for _, ac := range req.ACs {
			st := acStatus{AC: ac, Req: req, Revision: acRevision(ac)}
			var mapped, skipped []CheckSpec
			for _, spec := range active {
				if containsStr(spec.Covers, ac.ID) {
					mapped = append(mapped, spec)
				}
			}
			for _, spec := range authorized {
				if containsStr(spec.Covers, ac.ID) && lookupCheck(active, spec.Name) == nil {
					skipped = append(skipped, spec)
				}
			}
			run, bstate, bnote := c.acBehavior(proj, fp, mapped)
			qa := c.acQA(root, proj, req, ac, fp)
			waiver, waiverOK := c.acWaiver(ac.ID, st.Revision, fp)
			high := ac.priority() == ACPriorityHigh
			switch {
			case run != nil && (!high || qa.verified()):
				st.State = ACStateVerified
				st.Run = run
			case run != nil:
				// 高风险：行为证据在，独立 QA 缺失或已失效。
				st.Run = run
				if waiverOK {
					st.State = ACStateWaived
					st.Waiver = waiver
				} else {
					st.State = ACStateQAMissing
					switch {
					case qa == nil:
						st.Note = "高风险验收条件还没有独立 QA 结论"
					case qa.result == "uncovered" && qa.fresh && qa.revMatch:
						st.Note = "QA 标记未覆盖：" + qa.reason
					default:
						st.Note = qa.note
					}
				}
			case bstate == ACStateFailed:
				// 失败不能被豁免掩盖。
				st.State = ACStateFailed
				st.Note = bnote
			case waiverOK:
				st.State = ACStateWaived
				st.Waiver = waiver
			case len(mapped) == 0:
				if len(skipped) > 0 {
					st.State = ACStateSkipped
					st.Note = "覆盖它的检查都被排除出计划"
				} else {
					st.State = ACStateUncovered
					st.Note = "没有检查声明覆盖它"
				}
			default:
				st.State = bstate
				st.Note = bnote
			}
			if run == nil && st.State != ACStateWaived {
				st.Missing = append(st.Missing, "behavior")
			}
			if high && !qa.verified() && st.State != ACStateWaived && st.State != ACStateVerified {
				st.Missing = append(st.Missing, "qa")
			}
			if qa != nil && !qa.revMatch {
				st.Note = appendNote(st.Note, "AC 已修订，相关证据失效")
			}
			if waiver != nil && !waiverOK && waiver.Revision != st.Revision {
				st.Note = appendNote(st.Note, "豁免基于旧版 AC，修订后失效")
			}
			if waiver != nil && !waiverOK && waiver.Generation != c.EvidenceGeneration {
				st.Note = appendNote(st.Note, "修订推进了 validation generation，豁免失效，需要重新显式豁免")
			}
			st.QA = qa
			if st.Waiver == nil && waiver != nil && !waiverOK {
				st.Waiver = waiver
			}
			out = append(out, st)
		}
	}
	return out
}

func appendNote(note, more string) string {
	if more == "" {
		return note
	}
	if note == "" {
		return more
	}
	return note + "；" + more
}

func acStateText(state string) string {
	switch state {
	case ACStateVerified:
		return "已验证"
	case ACStateWaived:
		return "已豁免"
	case ACStateFailed:
		return "覆盖检查的最新有效结果是失败"
	case ACStateStale:
		return "行为证据已过期（候选变化或 AC 修订）"
	case ACStateNotExecuted:
		return "映射的检查还没有仍有效的执行"
	case ACStateSkipped:
		return "覆盖它的检查都被排除出计划"
	case ACStateUncovered:
		return "没有检查声明覆盖它"
	case ACStateQAMissing:
		return "高风险验收条件缺独立 QA 证据"
	default:
		return state
	}
}

// acGateMessage 是交付门禁对一条未覆盖 AC 的说明。
func acGateMessage(s acStatus) string {
	return fmt.Sprintf("验收条件 %s（要求 %s）未覆盖：%s。补映射检查、重新执行、提交逐项 QA 报告，或 change ac waive 显式豁免",
		s.AC.ID, s.Req.ID, acStateText(s.State))
}

// acGapBrief 给 next 用的一句话缺口描述。
func acGapBrief(s acStatus) string {
	var legs []string
	for _, m := range s.Missing {
		if m == "behavior" {
			legs = append(legs, "行为证据")
		} else {
			legs = append(legs, "独立 QA")
		}
	}
	if len(legs) == 0 {
		return acStateText(s.State)
	}
	return "缺" + strings.Join(legs, "、") + "，或显式豁免"
}

// validateInvariants 校验方案产物里的设计不变量：结构合法，引用的 AC 存在。
func validateInvariants(m map[string]any, proj Project) error {
	raw, ok := m["invariants"]
	if !ok {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("阶段「%s」的 invariants 必须是数组", StagePlan)
	}
	seen := map[string]bool{}
	for _, item := range list {
		im, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("invariants 的每一项必须是对象")
		}
		id, _ := im["id"].(string)
		stmt, _ := im["statement"].(string)
		if strings.TrimSpace(id) == "" || strings.TrimSpace(stmt) == "" {
			return fmt.Errorf("invariants 的每一项需要非空的 id 和 statement")
		}
		if seen[id] {
			return fmt.Errorf("invariant %s 重复", id)
		}
		seen[id] = true
		cv, ok := im["covers"]
		if !ok {
			continue
		}
		cl, ok := cv.([]any)
		if !ok {
			return fmt.Errorf("invariant %s 的 covers 必须是数组", id)
		}
		for _, e := range cl {
			acid, ok := e.(string)
			if !ok {
				return fmt.Errorf("invariant %s 的 covers 必须是验收条件 ID", id)
			}
			if _, _, found := findAC(proj, acid); !found {
				return fmt.Errorf("invariant %s 引用了不存在的验收条件 %s", id, acid)
			}
		}
	}
	return nil
}

// acInvariants 从最新方案产物读出 不变量 -> AC 的覆盖关系，反转成 AC -> 不变量。
func (c *Change) acInvariants() map[string][]string {
	body, ok := c.latestBody(StagePlan)
	if !ok {
		return nil
	}
	raw, ok := body["invariants"].([]any)
	if !ok {
		return nil
	}
	out := map[string][]string{}
	for _, item := range raw {
		im, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := im["id"].(string)
		cl, _ := im["covers"].([]any)
		for _, e := range cl {
			if acid, ok := e.(string); ok && id != "" {
				out[acid] = append(out[acid], id)
			}
		}
	}
	for id := range out {
		sort.Strings(out[id])
	}
	return out
}

type acEvidenceView struct {
	Check       string `json:"check"`
	Run         string `json:"run"`
	LogPath     string `json:"log_path,omitempty"`
	LogDigest   string `json:"log_digest,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Environment string `json:"environment,omitempty"`
}

type acQAView struct {
	Report     string `json:"report"`
	Path       string `json:"path"`
	SourceKind string `json:"source_kind"`
	Result     string `json:"result"`
	Reason     string `json:"reason,omitempty"`
	Fresh      bool   `json:"fresh"`
	Note       string `json:"note,omitempty"`
}

type acView struct {
	ID          string          `json:"id"`
	Requirement string          `json:"requirement"`
	Required    bool            `json:"required"`
	Priority    string          `json:"priority"`
	Revision    string          `json:"revision"`
	Behavior    string          `json:"behavior"`
	State       string          `json:"state"`
	Missing     []string        `json:"missing,omitempty"`
	Evidence    *acEvidenceView `json:"evidence,omitempty"`
	QA          *acQAView       `json:"qa,omitempty"`
	Waiver      *ACWaiver       `json:"waiver,omitempty"`
	Invariants  []string        `json:"invariants,omitempty"`
	Note        string          `json:"note,omitempty"`
}

func (c *Change) acViews(root string, proj Project, fp Fingerprint) []acView {
	states := c.evaluateACs(root, proj, fp)
	if len(states) == 0 {
		return nil
	}
	inv := c.acInvariants()
	var out []acView
	for _, s := range states {
		v := acView{
			ID: s.AC.ID, Requirement: s.Req.ID, Required: s.Req.Required,
			Priority: s.AC.priority(), Revision: s.Revision, Behavior: s.AC.Behavior,
			State: s.State, Missing: s.Missing, Waiver: s.Waiver,
			Invariants: inv[s.AC.ID], Note: s.Note,
		}
		if s.Run != nil {
			v.Evidence = &acEvidenceView{
				Check: s.Run.Name, Run: s.Run.ID, LogPath: s.Run.LogPath, LogDigest: s.Run.LogDigest,
				Fingerprint: s.Run.Fingerprint, Environment: s.Run.Environment,
			}
		}
		if s.QA != nil {
			v.QA = &acQAView{
				Report: s.QA.report.ID, Path: s.QA.report.Path, SourceKind: s.QA.report.SourceKind,
				Result: s.QA.result, Reason: s.QA.reason, Fresh: s.QA.fresh && s.QA.revMatch, Note: s.QA.note,
			}
		}
		out = append(out, v)
	}
	return out
}

// acCoverageMet 表示所有必达要求的验收条件都已验证或被显式豁免。
func acCoverageMet(states []acStatus) bool {
	for _, s := range states {
		if !s.Req.Required {
			continue
		}
		if s.State != ACStateVerified && s.State != ACStateWaived {
			return false
		}
	}
	return true
}
