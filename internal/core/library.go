package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type LibraryProblem struct {
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	Status        string       `json:"status"`
	Layer         string       `json:"layer"`
	Symptom       string       `json:"symptom"`
	Repro         string       `json:"repro,omitempty"`
	Expected      string       `json:"expected,omitempty"`
	Actual        string       `json:"actual,omitempty"`
	Detail        string       `json:"detail,omitempty"`
	Defense       string       `json:"defense,omitempty"`
	TargetCheck   string       `json:"target_check,omitempty"`
	Scope         string       `json:"scope"`
	Count         int          `json:"count"`
	Occurrences   []Occurrence `json:"occurrences"`
	Disposition   string       `json:"disposition,omitempty"`
	Reason        string       `json:"reason,omitempty"`
	VerifiedFixed bool         `json:"verified_fixed"`
	PromotedCheck string       `json:"promoted_check,omitempty"`
	// PromotedRequirement 是晋升时写进 lauren.project.json 的要求 ID，
	// 让缺陷能追踪到需求矩阵里的新增项。
	PromotedRequirement string `json:"promoted_requirement,omitempty"`
	FailRun             string `json:"fail_run,omitempty"`
	PassRun             string `json:"pass_run,omitempty"`
	// FailEnv/PassEnv 把真实环境发现的缺陷链到环境证据：
	// 失败的证据 ID 和修复后复验通过的证据 ID。
	FailEnv string `json:"fail_env,omitempty"`
	PassEnv string `json:"pass_env,omitempty"`
	// RootCause 是技术根因；EscapePoint / EscapeWhy 是流程逃逸点和
	// “为什么现有检查没有发现”。复盘不能只有修复 diff：没有这两段，
	// 本轮复盘不能关闭。ACs / Source / Report 把缺陷关联到验收条件、
	// 发现来源和原始报告。
	RootCause   string   `json:"root_cause,omitempty"`
	EscapePoint string   `json:"escape_point,omitempty"`
	EscapeWhy   string   `json:"escape_why,omitempty"`
	ACs         []string `json:"acs,omitempty"`
	Source      string   `json:"source,omitempty"`
	Report      string   `json:"report,omitempty"`
	// Improvements 是从这条缺陷沉淀的可复用资产。kind=check 是确定性
	// 门禁（enforced=true），其余是提示类，不宣称强制力。
	Improvements []Improvement `json:"improvements,omitempty"`
}

// Improvement 是一条从缺陷复盘沉淀的改进资产。确定性检查要有
// “对旧缺陷失败、对修复候选通过”的证据才算 Verified；提示类改进
// 要被后续变更显式应用才算 Verified，不宣称具有强制力。
type Improvement struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Target    string    `json:"target"`
	Note      string    `json:"note,omitempty"`
	Enforced  bool      `json:"enforced"`
	Verified  bool      `json:"verified"`
	VerifyHow string    `json:"verify_how,omitempty"`
	// ChangeID 记录登记这条改进的变更；应用必须来自后续变更。
	ChangeID  string    `json:"change_id"`
	AppliedTo []string  `json:"applied_to,omitempty"`
	At        time.Time `json:"at"`
}

// 提示类改进种类。kind=check 单独处理，是确定性门禁。
var improvementKinds = map[string]bool{
	"ac_template":    true,
	"qa_checklist":   true,
	"test_pattern":   true,
	"risk_question":  true,
	"skill_hint":     true,
}

// 流程逃逸点分类：需求遗漏、方案假设、实现错误、测试遗漏、QA 覆盖不足、
// 环境差异、交付状态误读，以及兜底的 other。
var escapePoints = map[string]string{
	"requirement_gap":      "需求遗漏",
	"plan_assumption":      "方案假设",
	"implementation_error": "实现错误",
	"test_gap":             "测试遗漏",
	"qa_coverage":          "QA 覆盖不足",
	"environment_diff":     "环境差异",
	"status_misread":       "交付状态误读",
	"other":                "其他",
}

func validEscapePoint(s string) bool {
	_, ok := escapePoints[s]
	return ok
}

type Occurrence struct {
	At          time.Time `json:"at"`
	ChangeID    string    `json:"change_id"`
	Environment string    `json:"environment,omitempty"`
	Note        string    `json:"note,omitempty"`
	// Generation / Fingerprint 记下这次出现时的 validation generation 和
	// 候选指纹，让缺陷能追踪到当时的代码与证据代次。
	Generation  int    `json:"generation,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func problemsDir(root string) string {
	return filepath.Join(root, ".lauren", "problems")
}

func normKey(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func (p *LibraryProblem) sameAs(title, layer, symptom string) bool {
	return normKey(p.Title) == normKey(title) && normKey(p.Layer) == normKey(layer) && normKey(p.Symptom) == normKey(symptom)
}

func (p *LibraryProblem) seenIn(changeID string) bool {
	for _, oc := range p.Occurrences {
		if oc.ChangeID == changeID {
			return true
		}
	}
	return false
}

func loadLibrary(root string) ([]*LibraryProblem, error) {
	entries, err := os.ReadDir(problemsDir(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*LibraryProblem
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(problemsDir(root), e.Name()))
		if err != nil {
			return nil, err
		}
		var pb LibraryProblem
		if err := json.Unmarshal(b, &pb); err != nil {
			return nil, fmt.Errorf("问题文件 %s 无法解析：%w", e.Name(), err)
		}
		out = append(out, &pb)
	}
	return out, nil
}

func saveLibraryProblem(root string, pb *LibraryProblem) error {
	if err := os.MkdirAll(problemsDir(root), 0o755); err != nil {
		return err
	}
	return writeAtomicJSON(filepath.Join(problemsDir(root), pb.ID+".json"), pb)
}

type problemInput struct {
	Title, Layer, Symptom, Repro, Expected, Actual, Detail, Defense, TargetCheck, Scope, Note, Disposition, Reason string
	RootCause, Escape, EscapeWhy, Source, Report                                                                  string
	ACs                                                                                                           []string
}

// validateEscapeFields 强制“根因、逃逸点、为何漏过”要么都不写、要么写全，
// 防止只记录修复 diff 就结束复盘。
func validateEscapeFields(rootCause, escape, escapeWhy string) error {
	n := 0
	for _, v := range []string{rootCause, escape, escapeWhy} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	if strings.TrimSpace(rootCause) == "" {
		return fmt.Errorf("逃逸点分析需要技术根因（--root-cause）")
	}
	if !validEscapePoint(escape) {
		return fmt.Errorf("逃逸点只能是 requirement_gap、plan_assumption、implementation_error、test_gap、qa_coverage、environment_diff、status_misread 或 other")
	}
	if strings.TrimSpace(escapeWhy) == "" {
		return fmt.Errorf("必须回答为什么现有检查没有发现（--escape-why），不能只记录修复")
	}
	return nil
}

func recordProblem(root string, proj *Project, ch *Change, in problemInput, fp Fingerprint, promote bool) (*LibraryProblem, bool, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, false, fmt.Errorf("问题需要标题")
	}
	if in.Layer == "" {
		in.Layer = "unit"
	}
	if in.Symptom == "" {
		in.Symptom = in.Title
	}
	if in.Scope == "" {
		in.Scope = "project"
	}
	if in.Scope != "project" && in.Scope != "change" {
		return nil, false, fmt.Errorf("适用范围只能是 project 或 change，不会自动变成全局规则")
	}
	libs, err := loadLibrary(root)
	if err != nil {
		return nil, false, err
	}
	var pb *LibraryProblem
	for _, item := range libs {
		if item.sameAs(in.Title, in.Layer, in.Symptom) {
			pb = item
			break
		}
	}
	now := time.Now().UTC()
	if pb == nil {
		pb = &LibraryProblem{
			ID: newID("p-"), Title: normKey(in.Title), Status: "open", Layer: normKey(in.Layer), Symptom: normKey(in.Symptom), Scope: in.Scope,
		}
	} else {
		// 新的一次出现不沿用上一轮的处置或已验证结论。
		pb.Disposition = ""
		pb.Reason = ""
		pb.VerifiedFixed = false
		pb.FailRun = ""
		pb.PassRun = ""
		pb.FailEnv = ""
		pb.PassEnv = ""
		if pb.Status != "promoted" {
			pb.Status = "open"
		}
	}
	fill := func(dst *string, src string) {
		if strings.TrimSpace(src) != "" {
			*dst = src
		}
	}
	fill(&pb.Repro, in.Repro)
	fill(&pb.Expected, in.Expected)
	fill(&pb.Actual, in.Actual)
	fill(&pb.Detail, in.Detail)
	fill(&pb.Defense, in.Defense)
	fill(&pb.TargetCheck, in.TargetCheck)
	fill(&pb.RootCause, in.RootCause)
	fill(&pb.EscapeWhy, in.EscapeWhy)
	fill(&pb.Source, in.Source)
	fill(&pb.Report, in.Report)
	if strings.TrimSpace(in.Escape) != "" {
		pb.EscapePoint = strings.TrimSpace(in.Escape)
	}
	for _, ac := range in.ACs {
		ac = strings.TrimSpace(ac)
		if ac != "" && !containsStr(pb.ACs, ac) {
			pb.ACs = append(pb.ACs, ac)
		}
	}
	pb.Scope = in.Scope
	if in.Disposition != "" {
		pb.Disposition = in.Disposition
		pb.Reason = in.Reason
		if in.Disposition == "rejected" && pb.Status != "promoted" {
			pb.Status = "rejected"
		}
	}
	pb.Occurrences = append(pb.Occurrences, Occurrence{
		At: now, ChangeID: ch.ID, Environment: ch.Policy.Environment, Note: in.Note,
		Generation: ch.EvidenceGeneration, Fingerprint: fp.Hash,
	})
	pb.Count = len(pb.Occurrences)
	promoted := false
	if promote && pb.Status == "open" && pb.Disposition != "rejected" && pb.Count >= proj.promoteThreshold() && pb.TargetCheck != "" {
		if err := promoteIntoProject(root, proj, pb); err != nil {
			return nil, false, err
		}
		promoted = true
	}
	if err := saveLibraryProblem(root, pb); err != nil {
		return nil, false, err
	}
	return pb, promoted, nil
}

func validCheckName(name string) bool {
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "..") || strings.Contains(name, " ") {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func promoteIntoProject(root string, proj *Project, pb *LibraryProblem) error {
	name := pb.TargetCheck
	if !validCheckName(name) {
		return fmt.Errorf("达到晋升阈值时必须给出已有检查的 target-check，名称只能包含字母、数字、减号和下划线")
	}
	spec := findCheck(*proj, name)
	if spec == nil {
		return fmt.Errorf("target-check %s 不是项目里已有的检查，不会生成占位脚本", name)
	}
	wantLayer, _ := mapProblemLayer(pb.Layer)
	if layerRank[spec.Layer] < layerRank[wantLayer] {
		return fmt.Errorf("检查 %s 的层次 %s 低于问题层次 %s", name, spec.Layer, wantLayer)
	}
	claim := pb.Title
	exists := false
	reqID := "req-" + pb.ID
	for _, req := range proj.Requirements {
		if req.Check == name && normKey(req.Claim) == normKey(claim) {
			exists = true
			reqID = req.ID
			break
		}
	}
	if !exists {
		_, gate := mapProblemLayer(pb.Layer)
		proj.Requirements = append(proj.Requirements, Requirement{
			ID: reqID, Claim: claim, MinLayer: wantLayer, Required: true, Check: name, Independent: gate == GateAcceptance,
		})
		if err := writeAtomicJSON(filepath.Join(root, "lauren.project.json"), proj); err != nil {
			return err
		}
	}
	pb.Status = "promoted"
	pb.PromotedCheck = name
	pb.PromotedRequirement = reqID
	return nil
}

func mapProblemLayer(layer string) (string, string) {
	switch normKey(layer) {
	case "lint", "static":
		return "static", GateSelf
	case "unit":
		return "unit", GateSelf
	case "regression", "integration":
		return "integration", GateSelf
	case "interaction":
		return "interaction", GateAcceptance
	case "release", "release_readback":
		return "release_readback", GateRelease
	default:
		if layerRank[layer] > 0 {
			if layer == "interaction" {
				return layer, GateAcceptance
			}
			if layer == "release_readback" {
				return layer, GateRelease
			}
			return layer, GateSelf
		}
		return "static", GateSelf
	}
}

func promoteDue(root string, proj *Project, ch *Change) (bool, error) {
	libs, err := loadLibrary(root)
	if err != nil {
		return false, err
	}
	changed := false
	for _, pb := range libs {
		if pb == nil || !pb.seenIn(ch.ID) || pb.Status != "open" || pb.Disposition == "rejected" {
			continue
		}
		if pb.Count < proj.promoteThreshold() || pb.TargetCheck == "" {
			continue
		}
		if err := promoteIntoProject(root, proj, pb); err != nil {
			return changed, err
		}
		if err := saveLibraryProblem(root, pb); err != nil {
			return changed, err
		}
		changed = true
	}
	if changed {
		ch.invalidateEvidence()
		ch.CatalogHash = catalogHash(ch.projectView(*proj))
	}
	return changed, nil
}

func libsFor(root string, ch *Change) []*LibraryProblem {
	libs, err := loadLibrary(root)
	if err != nil {
		return nil
	}
	var out []*LibraryProblem
	for _, pb := range libs {
		if pb.seenIn(ch.ID) {
			out = append(out, pb)
		}
	}
	return out
}

func (c *Change) libraryVerified(pb *LibraryProblem, fp Fingerprint) bool {
	if pb.FailEnv != "" || pb.PassEnv != "" {
		return c.envVerified(pb, fp)
	}
	if pb.FailRun == "" || pb.PassRun == "" {
		return false
	}
	var fail, pass *CheckRun
	for i := range c.Runs {
		if c.Runs[i].ID == pb.FailRun {
			fail = &c.Runs[i]
		}
		if c.Runs[i].ID == pb.PassRun {
			pass = &c.Runs[i]
		}
	}
	if fail == nil || pass == nil || fail.Name != pass.Name || fail.Status != "fail" || !pass.Ended.After(fail.Ended) {
		return false
	}
	return c.effective(*pass, fp) == "pass"
}

// scanFailPass 在同一项检查上找“先失败、后有仍然有效的通过”。
// 失败那次是行为反例对旧缺陷的真实失败；通过那次绑在修复后的候选上。
func (c *Change) scanFailPass(check string, fp Fingerprint) (failRun, passRun *CheckRun) {
	for i := range c.Runs {
		r := &c.Runs[i]
		if r.Name != check {
			continue
		}
		if r.Status == "fail" {
			failRun = r
			passRun = nil
		}
		if r.Status == "pass" && failRun != nil && r.Ended.After(failRun.Ended) && c.effective(*r, fp) == "pass" {
			passRun = r
		}
	}
	return failRun, passRun
}

// analyzeProblem 记录技术根因、流程逃逸点和“为什么现有检查没有发现”。
// 这是复盘能不能关闭的硬条件，不接受只写修复 diff。
func analyzeProblem(root string, pb *LibraryProblem, in problemInput) error {
	if err := validateEscapeFields(in.RootCause, in.Escape, in.EscapeWhy); err != nil {
		return err
	}
	if strings.TrimSpace(in.RootCause) == "" {
		return fmt.Errorf("分析需要 --root-cause、--escape 和 --escape-why")
	}
	pb.RootCause = strings.TrimSpace(in.RootCause)
	pb.EscapePoint = strings.TrimSpace(in.Escape)
	pb.EscapeWhy = strings.TrimSpace(in.EscapeWhy)
	if strings.TrimSpace(in.Source) != "" {
		pb.Source = strings.TrimSpace(in.Source)
	}
	if strings.TrimSpace(in.Report) != "" {
		pb.Report = strings.TrimSpace(in.Report)
	}
	for _, ac := range in.ACs {
		ac = strings.TrimSpace(ac)
		if ac != "" && !containsStr(pb.ACs, ac) {
			pb.ACs = append(pb.ACs, ac)
		}
	}
	return saveLibraryProblem(root, pb)
}

// addImprovement 把可复用经验登记为项目资产。kind=check 是确定性门禁，
// 目标必须是项目里已有的检查；其余种类是提示类，enforced=false，
// 不宣称具有强制力。
func addImprovement(root string, proj *Project, ch *Change, pb *LibraryProblem, kind, target, note string, fp Fingerprint) (*Improvement, error) {
	kind = strings.TrimSpace(kind)
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, fmt.Errorf("改进需要 --target 指向检查名或模板名")
	}
	enforced := false
	if kind == "check" {
		if !validCheckName(target) || findCheck(*proj, target) == nil {
			return nil, fmt.Errorf("kind=check 的改进必须指向项目里已有的检查，不会生成占位脚本")
		}
		enforced = true
	} else if !improvementKinds[kind] {
		return nil, fmt.Errorf("--kind 只能是 check、ac_template、qa_checklist、test_pattern、risk_question 或 skill_hint")
	}
	for i := range pb.Improvements {
		if pb.Improvements[i].Kind == kind && pb.Improvements[i].Target == target {
			return nil, fmt.Errorf("已经登记过同样的改进 %s/%s", kind, target)
		}
	}
	imp := Improvement{
		ID: newID("i-"), Kind: kind, Target: target, Note: strings.TrimSpace(note),
		Enforced: enforced, ChangeID: ch.ID, At: time.Now().UTC(),
	}
	// 确定性检查在登记时就可以核对证据：对旧缺陷失败、对修复候选通过。
	if enforced {
		if fail, pass := ch.scanFailPass(target, fp); fail != nil && pass != nil {
			imp.Verified = true
			imp.VerifyHow = fmt.Sprintf("同一检查先失败后通过 fail=%s pass=%s", fail.ID, pass.ID)
		}
	}
	pb.Improvements = append(pb.Improvements, imp)
	if err := saveLibraryProblem(root, pb); err != nil {
		return nil, err
	}
	return &pb.Improvements[len(pb.Improvements)-1], nil
}

// applyImprovement 记录后续变更应用了这条改进。只有提示类改进靠应用来
// 验证；确定性检查靠 fail→pass 证据。应用必须来自登记改进之后的另一个变更。
func applyImprovement(root string, ch *Change, pb *LibraryProblem, impID string) (*Improvement, error) {
	for i := range pb.Improvements {
		imp := &pb.Improvements[i]
		if imp.ID != impID {
			continue
		}
		if imp.ChangeID == ch.ID {
			return nil, fmt.Errorf("改进要在后续变更中应用才算验证，登记它的变更不能自证")
		}
		if containsStr(imp.AppliedTo, ch.ID) {
			return nil, fmt.Errorf("本变更已经记录过这次应用")
		}
		imp.AppliedTo = append(imp.AppliedTo, ch.ID)
		if !imp.Enforced && !imp.Verified {
			imp.Verified = true
			imp.VerifyHow = "已在后续变更 " + ch.ID + " 应用"
		}
		if err := saveLibraryProblem(root, pb); err != nil {
			return nil, err
		}
		return imp, nil
	}
	return nil, fmt.Errorf("问题 %s 没有改进 %s", pb.ID, impID)
}

// markCheckImprovements 在一次成功的 problem verify 之后，把目标检查上的
// 确定性改进标成已验证。
func markCheckImprovements(pb *LibraryProblem, check string, failRun, passRun *CheckRun) {
	for i := range pb.Improvements {
		imp := &pb.Improvements[i]
		if imp.Kind == "check" && imp.Target == check && !imp.Verified {
			imp.Verified = true
			imp.VerifyHow = fmt.Sprintf("同一检查先失败后通过 fail=%s pass=%s", failRun.ID, passRun.ID)
		}
	}
}

// matchTokens 把查询切成匹配用的 token：ASCII 词按整词，CJK 按二元组，
// 单个汉字按单字。检索是确定性的提示，不是语义理解。
func matchTokens(q string) []string {
	var toks []string
	for _, w := range strings.Fields(q) {
		r := []rune(w)
		if len(r) == 0 {
			continue
		}
		ascii := true
		for _, c := range r {
			if c > 127 {
				ascii = false
				break
			}
		}
		switch {
		case ascii && len(r) >= 2:
			toks = append(toks, w)
		case len(r) == 1 && unicode.Is(unicode.Han, r[0]):
			toks = append(toks, w)
		case !ascii:
			for i := 0; i+1 < len(r); i++ {
				toks = append(toks, string(r[i:i+2]))
			}
		}
	}
	return toks
}

func matchProblem(pb *LibraryProblem, query string) bool {
	q := normKey(query)
	if q == "" {
		return false
	}
	text := normKey(pb.Title + " " + pb.Symptom + " " + pb.Detail + " " + pb.Defense)
	if strings.Contains(text, q) {
		return true
	}
	for _, tok := range matchTokens(q) {
		if strings.Contains(text, tok) {
			return true
		}
	}
	return false
}

// searchProblems 在公共问题库里检索。scope=change 的问题只留在自己的
// 变更里，不进入跨变更检索，避免单次缺陷污染公共库。
func searchProblems(libs []*LibraryProblem, query string) []*LibraryProblem {
	var out []*LibraryProblem
	for _, pb := range libs {
		if pb.Scope != "project" {
			continue
		}
		if matchProblem(pb, query) {
			out = append(out, pb)
		}
	}
	return out
}

// relatedProblems 在创建变更时按目标检索相关历史问题，供人选择适用的
// 验收场景。这是呈现，不是门禁。
func relatedProblems(libs []*LibraryProblem, goal string) []*LibraryProblem {
	return searchProblems(libs, goal)
}

// envVerified 判定环境证据链是否仍证明问题已修复：同一变更里有一条
// 失败证据和一条更晚、仍有效的通过证据。
func (c *Change) envVerified(pb *LibraryProblem, fp Fingerprint) bool {
	if pb.FailEnv == "" || pb.PassEnv == "" {
		return false
	}
	var fail, pass *EnvEvidence
	for i := range c.EnvEvidence {
		if c.EnvEvidence[i].ID == pb.FailEnv {
			fail = &c.EnvEvidence[i]
		}
		if c.EnvEvidence[i].ID == pb.PassEnv {
			pass = &c.EnvEvidence[i]
		}
	}
	if fail == nil || pass == nil || fail.Result != EnvResultFail || !pass.At.After(fail.At) {
		return false
	}
	return c.envEffective(*pass, fp) == EnvResultPass
}
