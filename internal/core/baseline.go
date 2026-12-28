package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// baselineEnabled 表示项目启用了行为基线。省略 behavior_baseline 字段 = 不启用：
// 门禁、提示和视图都不产生，旧项目配置和历史 Change 行为不变。
func baselineEnabled(p Project) bool { return p.BehaviorBaseline != nil }

// compatBehavior 是方案产物 compat.behaviors 里的一条行为声明。
type compatBehavior struct {
	ID          string
	Disposition string
	Check       string
	Selector    string
	ACs         []string
	Note        string
}

// validateCompat 校验方案产物 compat 段的结构，挂在与 validateInvariants、
// validateDesignReview 相同的位置（submit / revise）。只检查结构和明确规则，
// 不判断 disposition 分得对不对；无论是否启用基线都做结构校验。
func validateCompat(m map[string]any, proj Project) error {
	raw, ok := m["compat"]
	if !ok {
		return nil
	}
	cm, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("阶段「%s」的 compat 必须是对象", StagePlan)
	}
	bl, ok := cm["behaviors"]
	if !ok {
		return nil
	}
	list, ok := bl.([]any)
	if !ok {
		return fmt.Errorf("compat.behaviors 必须是数组")
	}
	seen := map[string]bool{}
	for i, item := range list {
		im, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("compat.behaviors[%d] 必须是对象", i)
		}
		id, _ := im["id"].(string)
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("compat.behaviors[%d] 需要非空 id", i)
		}
		if seen[id] {
			return fmt.Errorf("compat.behaviors 的 id %s 重复", id)
		}
		seen[id] = true
		disp, _ := im["disposition"].(string)
		switch disp {
		case DispositionMustPreserve, DispositionChanged, DispositionKnownDefect:
		default:
			return fmt.Errorf("compat.behaviors[%d]（%s）的 disposition 只能是 must_preserve、changed 或 known_defect", i, id)
		}
		check, _ := im["check"].(string)
		if strings.TrimSpace(check) == "" {
			return fmt.Errorf("compat.behaviors[%d]（%s）需要非空 check", i, id)
		}
		if lookupCheck(proj.Checks, check) == nil {
			return fmt.Errorf("compat.behaviors[%d]（%s）指向不存在的检查 %s", i, id, check)
		}
		sel, _ := im["selector"].(string)
		if strings.TrimSpace(sel) == "" {
			return fmt.Errorf("compat.behaviors[%d]（%s）需要非空 selector", i, id)
		}
		if note, present := im["note"]; present {
			if _, isStr := note.(string); !isStr {
				return fmt.Errorf("compat.behaviors[%d]（%s）的 note 必须是字符串", i, id)
			}
		}
		rawACs, present := im["acs"]
		if !present {
			continue
		}
		acs, ok := rawACs.([]any)
		if !ok {
			return fmt.Errorf("compat.behaviors[%d]（%s）的 acs 必须是数组", i, id)
		}
		for _, e := range acs {
			acid, ok := e.(string)
			if !ok {
				return fmt.Errorf("compat.behaviors[%d]（%s）的 acs 必须是验收条件 ID", i, id)
			}
			if _, _, found := findAC(proj, acid); !found {
				return fmt.Errorf("compat.behaviors[%d]（%s）引用了不存在的验收条件 %s", i, id, acid)
			}
		}
	}
	return nil
}

// compatBehaviorsFromBody 从方案产物读出行为清单。没有 compat 段或没有
// behaviors 时返回 nil，门禁与视图都不产生。
func compatBehaviorsFromBody(body map[string]any) []compatBehavior {
	cm, _ := body["compat"].(map[string]any)
	if cm == nil {
		return nil
	}
	list, _ := cm["behaviors"].([]any)
	var out []compatBehavior
	for _, item := range list {
		im, _ := item.(map[string]any)
		if im == nil {
			continue
		}
		b := compatBehavior{
			ID:          strOf(im["id"]),
			Disposition: strOf(im["disposition"]),
			Check:       strOf(im["check"]),
			Selector:    strOf(im["selector"]),
			Note:        strOf(im["note"]),
		}
		if acs, _ := im["acs"].([]any); len(acs) > 0 {
			for _, e := range acs {
				if s, ok := e.(string); ok {
					b.ACs = append(b.ACs, s)
				}
			}
		}
		out = append(out, b)
	}
	return out
}

func strOf(v any) string {
	s, _ := v.(string)
	return s
}

func (c *Change) compatBehaviors() []compatBehavior {
	body, ok := c.latestBody(StagePlan)
	if !ok {
		return nil
	}
	return compatBehaviorsFromBody(body)
}

func findBehavior(list []compatBehavior, id string) *compatBehavior {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// latestBaseline 取行为最近一条基线记录。旧记录只读保留为历史。
func (c *Change) latestBaseline(behavior string) *BaselineRecord {
	for i := len(c.Baselines) - 1; i >= 0; i-- {
		if c.Baselines[i].Behavior == behavior {
			return &c.Baselines[i]
		}
	}
	return nil
}

// latestComparison 取行为最近一条对照结论。旧对照只读保留为历史。
func (c *Change) latestComparison(behavior string) *BaselineComparison {
	for i := len(c.Comparisons) - 1; i >= 0; i-- {
		if c.Comparisons[i].Behavior == behavior {
			return &c.Comparisons[i]
		}
	}
	return nil
}

// baselineReused 表示这条旧 generation 的基线经过影响分析和明确授权，
// 被复用到当前 validation generation（与 runReused 同一机制）。
func (c *Change) baselineReused(id string) bool {
	for _, ru := range c.Reuses {
		if c.reuseValid(ru) && containsStr(ru.Baselines, id) {
			return true
		}
	}
	return false
}

// baselineUsable 表示基线记录在当前 validation generation 内有效：
// 本代记录，或经修订声明并复核复用的旧代记录。
func (c *Change) baselineUsable(b *BaselineRecord) bool {
	return b.EvidenceGeneration == c.EvidenceGeneration || c.baselineReused(b.ID)
}

// baselineExecuted 表示基线是真实执行过的事实。error、environment_blocked
// 和 all_skipped 都不能充当必保行为的基线——全 skip 不得报兼容通过。
func baselineExecuted(result string) bool {
	return result == BaselineResultPass || result == BaselineResultFail
}

// baselineGapFor 返回单个必保行为的缺基线说明，空字符串表示无缺口。
func (c *Change) baselineGapFor(b compatBehavior) string {
	if b.Disposition != DispositionMustPreserve {
		return ""
	}
	rec := c.latestBaseline(b.ID)
	if rec == nil {
		return "行为 " + b.ID + " 声明为必须保持，但没有基线记录。用 change baseline run --behavior " + b.ID + " 在实现前记录，或用 --ref 对精确旧版本补跑（将标为事后对照）"
	}
	if !baselineExecuted(rec.Result) {
		return "行为 " + b.ID + " 的基线结果是 " + rec.Result + "，不能充当必保行为的基线。说明无法运行的原因后重新 change baseline run --behavior " + b.ID
	}
	if !c.baselineUsable(rec) {
		return "行为 " + b.ID + " 的基线已在修订后失效。重新 change baseline run --behavior " + b.ID + "，或由所有者用 change evidence reuse 复核复用"
	}
	return ""
}

// baselineGaps 是「制定方案 → 实现与自验」的缺基线门禁：required 模式下
// 逐个点名没有有效基线的必保行为。
func (c *Change) baselineGaps(p Project) []string {
	if !baselineEnabled(p) {
		return nil
	}
	var gaps []string
	for _, b := range c.compatBehaviors() {
		if gap := c.baselineGapFor(b); gap != "" {
			gaps = append(gaps, gap)
		}
	}
	return gaps
}

// judgmentValid 表示这次异因失败对照有一条仍生效的人工判断：
// 绑对照 ID、候选指纹和 validation generation，任一变化后失效。
func (c *Change) judgmentValid(cmp *BaselineComparison, fp Fingerprint) bool {
	for i := range c.BaselineJudgments {
		j := &c.BaselineJudgments[i]
		if j.Comparison == cmp.ID && j.Generation == c.EvidenceGeneration && j.Fingerprint == fp.Hash {
			return true
		}
	}
	return false
}

// comparisonGapFor 返回单个必保行为的对照缺口说明，空字符串表示无缺口。
// 对照门禁是方案自己声明「必须保持」的事实核对，两种 mode 都阻塞。
func (c *Change) comparisonGapFor(b compatBehavior, fp Fingerprint) string {
	if b.Disposition != DispositionMustPreserve {
		return ""
	}
	cmp := c.latestComparison(b.ID)
	if cmp == nil {
		return "行为 " + b.ID + " 还没有当前候选的对照结论。用 change baseline compare --behavior " + b.ID
	}
	if cmp.EvidenceGeneration != c.EvidenceGeneration {
		return "行为 " + b.ID + " 的对照结论已在修订后失效。重新 change baseline compare --behavior " + b.ID
	}
	if cmp.Fingerprint != fp.Hash {
		return "行为 " + b.ID + " 的对照结论是基于更早候选的，候选已变化。重新 change baseline compare --behavior " + b.ID
	}
	switch cmp.Classification {
	case CompareCompatible, CompareHistorical:
		return ""
	case CompareDivergent:
		if c.judgmentValid(cmp, fp) {
			return ""
		}
		return "行为 " + b.ID + " 两侧异因失败，签名不一致。用 change baseline judge --behavior " + b.ID + " --verdict historical --reason ... --owner-confirmed 人工判断，或修复后重跑对照"
	case CompareRegression:
		return "行为 " + b.ID + " 基线通过而候选失败（regression）：声明为必须保持的行为发生回归。修复候选后重新对照，或用 change revise 修订方案调整 disposition"
	case CompareInvalid:
		return "行为 " + b.ID + " 的对照契约失效（invalid）：" + cmp.Reason + "。选择器改变、用例缺失、全 skip 不得报兼容通过；按新契约重新 change baseline run 换约后再对照"
	case CompareEnvBlocked:
		return "行为 " + b.ID + " 对照环境阻塞（environment_blocked）：" + cmp.Reason + "。说明无法运行的原因后重跑，不记作通过"
	case CompareFixed:
		return "行为 " + b.ID + " 基线失败而候选通过（fixed）：声明为必须保持但基线并不可用，说明标记有误。用 change revise 修订方案调整 disposition，或修正基线标记后重新对照"
	}
	return "行为 " + b.ID + " 的对照分类未知：" + cmp.Classification
}

// baselineComparisonGaps 是「实现与自验 → 验收与交付」的对照门禁。
func (c *Change) baselineComparisonGaps(p Project, fp Fingerprint) []string {
	if !baselineEnabled(p) {
		return nil
	}
	var gaps []string
	for _, b := range c.compatBehaviors() {
		if gap := c.comparisonGapFor(b, fp); gap != "" {
			gaps = append(gaps, gap)
		}
	}
	return gaps
}

// ---- runner 协议解析与执行 ----

var (
	contractLine = regexp.MustCompile(`^lauren-contract selector=(\S+)\s*$`)
	testFileLine = regexp.MustCompile(`^lauren-test-file\s+(\S+)\s*$`)
	caseLine     = regexp.MustCompile(`^lauren-case\s+id=(\S+)\s+status=(pass|fail|skip)(?:\s+signature=(\S+))?\s*$`)
)

// contractCapture 是一次基线/对照运行从脚本输出解析出的测试契约与逐用例结果。
type contractCapture struct {
	selector   string
	testFiles  []string
	testDigest string
	cases      []BaselineCase
	envBlocked bool
	note       string // 无法运行或无法建立契约的原因
	exitCode   int
}

// parseContract 解析 runner 协议行。契约行与统计行同一约定：后面的覆盖前面的；
// 同一用例 ID 重复时以最后一行为准。
func parseContract(raw string) *contractCapture {
	cap := &contractCapture{exitCode: -1}
	byID := map[string]BaselineCase{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if m := contractLine.FindStringSubmatch(line); m != nil {
			cap.selector = m[1]
			continue
		}
		if m := testFileLine.FindStringSubmatch(line); m != nil {
			cap.testFiles = append(cap.testFiles, m[1])
			continue
		}
		if m := caseLine.FindStringSubmatch(line); m != nil {
			byID[m[1]] = BaselineCase{ID: m[1], Status: m[2], Signature: m[3]}
		}
	}
	for _, c := range byID {
		cap.cases = append(cap.cases, c)
	}
	sort.Slice(cap.cases, func(i, j int) bool { return cap.cases[i].ID < cap.cases[j].ID })
	cap.envBlocked = classificationFromLog(raw) == BaselineResultEnvBlocked
	return cap
}

// computeTestDigest 由 CLI 对脚本声明的测试文件清单计算内容摘要：
// 脚本只声明、不自己算，摘要可独立复核。文件缺失或越界是错误。
func computeTestDigest(dir string, files []string) (string, error) {
	if len(files) == 0 {
		return "", fmt.Errorf("输出里没有 lauren-test-file 行，无法确定测试内容")
	}
	var lines []string
	for _, f := range files {
		if strings.Contains(f, "..") || filepath.IsAbs(f) {
			return "", fmt.Errorf("测试文件路径越界：%s", f)
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			return "", fmt.Errorf("无法读取测试文件 %s：%v", f, err)
		}
		sum := sha256.Sum256(b)
		lines = append(lines, f+" "+hex.EncodeToString(sum[:]))
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

// runBaselineScript 在 runDir（当前工作区或隔离检出）执行检查脚本并解析契约。
// 日志落在主检出 .lauren 的 evidence 目录，走既有 redact 与截断机制。
// 基线运行不是门禁证据，不写 ch.Runs。selector 通过 LAUREN_SELECTOR 传给脚本，
// 让同一检查可以按行为圈定用例；脚本不读它也不影响契约比对。
func runBaselineScript(root, runDir, changeID string, proj Project, spec CheckSpec, selector string) (*contractCapture, string, string) {
	cap := &contractCapture{exitCode: -1}
	resourceDir := root
	if lay, _, lerr := locate(root); lerr == nil && lay.ResourceDir != "" {
		resourceDir = lay.ResourceDir
	}
	exe, args, _, _, _, rerr := resolveCheckCommand(runDir, resourceDir, spec.Argv)
	logID := newID("b-")
	writeLog := func(raw string) (string, string) {
		if len(raw) > 1<<20 {
			raw = raw[:1<<20] + "\n[truncated]\n"
		}
		evDir := filepath.Join(changeDir(root, changeID), "evidence")
		_ = os.MkdirAll(evDir, 0o755)
		logPath := filepath.Join(evDir, logID+".log")
		_ = os.WriteFile(logPath, []byte(raw), 0o644)
		sum := sha256.Sum256([]byte(raw))
		return logPath, hex.EncodeToString(sum[:])
	}
	if rerr != nil {
		cap.note = rerr.Error()
		p, d := writeLog(cap.note)
		return cap, p, d
	}
	secs := proj.effectiveTimeoutSeconds(spec)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(secs)*checkTimeoutUnit)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args[1:]...)
	configureCheckProcess(cmd)
	cmd.Dir = runDir
	cmd.Path = exe
	cmd.Args = args
	cmd.Env = append(os.Environ(), "LAUREN_WORKTREE="+runDir, "LAUREN_RESOURCE="+resourceDir, "LAUREN_SELECTOR="+selector)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	raw := fmt.Sprintf("timeout_seconds=%d\n%s", secs, redact(buf.String()))
	logPath, logDigest := writeLog(raw)
	cap = parseContract(raw)
	if ctx.Err() == context.DeadlineExceeded {
		cap.note = fmt.Sprintf("检查超时（%d秒）", secs)
		return cap, logPath, logDigest
	}
	if ee, ok := err.(*exec.ExitError); ok {
		cap.exitCode = ee.ExitCode()
	} else if err == nil {
		cap.exitCode = 0
	} else if err != nil {
		cap.note = err.Error()
		return cap, logPath, logDigest
	}
	if !cap.envBlocked {
		digest, derr := computeTestDigest(runDir, cap.testFiles)
		if derr != nil {
			cap.note = derr.Error()
		} else {
			cap.testDigest = digest
		}
	}
	return cap, logPath, logDigest
}

// baselineResultOf 把一次基线运行的解析结果归约成记录结论。
func baselineResultOf(cap *contractCapture) (string, string) {
	if cap.note != "" {
		return BaselineResultError, cap.note
	}
	if cap.envBlocked {
		return BaselineResultEnvBlocked, "环境阻塞，无法运行"
	}
	if len(cap.cases) == 0 {
		return BaselineResultError, "输出里没有 lauren-case 行，无法建立测试契约"
	}
	if allCasesSkip(cap.cases) {
		return BaselineResultAllSkipped, "全部用例 skip，不算真实执行"
	}
	for _, c := range cap.cases {
		if c.Status == "fail" {
			return BaselineResultFail, ""
		}
	}
	return BaselineResultPass, ""
}

func allCasesSkip(cases []BaselineCase) bool {
	if len(cases) == 0 {
		return false
	}
	for _, c := range cases {
		if c.Status != "skip" {
			return false
		}
	}
	return true
}

func caseSet(cases []BaselineCase) map[string]BaselineCase {
	out := map[string]BaselineCase{}
	for _, c := range cases {
		out[c.ID] = c
	}
	return out
}

// classifyComparison 按同一测试契约对候选结果与基线分类。
// 同名失败不足以认定历史问题：同因失败要求签名相等且非空。
func classifyComparison(b *BaselineRecord, cap *contractCapture) (string, string) {
	if cap.envBlocked {
		return CompareEnvBlocked, "候选侧环境阻塞，无法运行"
	}
	if cap.note != "" {
		return CompareInvalid, "候选侧未产出契约：" + cap.note
	}
	if b.Result == BaselineResultEnvBlocked {
		return CompareEnvBlocked, "基线侧环境阻塞：" + b.Note
	}
	if cap.selector != b.Selector {
		return CompareInvalid, "选择器从 " + b.Selector + " 变为 " + cap.selector
	}
	if cap.testDigest != b.TestDigest {
		return CompareInvalid, "测试内容摘要变化，旧契约不再适用"
	}
	if len(cap.cases) == 0 {
		return CompareInvalid, "候选侧没有执行用例"
	}
	if allCasesSkip(b.Cases) || allCasesSkip(cap.cases) {
		return CompareInvalid, "一侧全部用例 skip"
	}
	cand := caseSet(cap.cases)
	var missing []string
	for _, c := range b.Cases {
		if c.Status == "skip" {
			continue
		}
		if _, ok := cand[c.ID]; !ok {
			missing = append(missing, c.ID)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return CompareInvalid, "基线用例在候选缺失：" + strings.Join(missing, "、")
	}
	bFails := map[string]string{}
	for _, c := range b.Cases {
		if c.Status == "fail" {
			bFails[c.ID] = c.Signature
		}
	}
	cFails := map[string]string{}
	for _, c := range cap.cases {
		if c.Status == "fail" {
			cFails[c.ID] = c.Signature
		}
	}
	if len(bFails) == 0 && len(cFails) == 0 {
		return CompareCompatible, ""
	}
	if len(cFails) == 0 {
		return CompareFixed, ""
	}
	for id := range cFails {
		if _, ok := bFails[id]; !ok {
			return CompareRegression, "候选用例 " + id + " 新增失败"
		}
	}
	// 候选失败 ⊆ 基线失败：签名相等且非空才算同一历史失败。
	for id, sig := range cFails {
		if sig == "" || bFails[id] == "" || bFails[id] != sig {
			return CompareDivergent, "用例 " + id + " 两侧失败签名不一致"
		}
	}
	return CompareHistorical, ""
}
