package core

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	DesignReviewRequired = "required"
	DesignReviewAdvisory = "advisory"
)

// designReviewEnabled 表示项目启用了设计审查。省略 design_review 字段 = 不启用：
// 门禁、提示和视图都不产生，旧项目配置和历史 Change 行为不变。
func designReviewEnabled(p Project) bool { return p.DesignReview != nil }

// validateDesignReview 校验方案产物 design 段的结构，挂在与 validateInvariants
// 相同的位置（submit / revise）。只检查结构和明确规则，不判断方案内容对错；
// 无论是否启用审查都做结构校验。
func validateDesignReview(m map[string]any) error {
	raw, ok := m["design"]
	if !ok {
		return nil
	}
	d, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("阶段「%s」的 design 必须是对象", StagePlan)
	}
	if err := validateDesignAdditions(d["additions"]); err != nil {
		return err
	}
	return validateDesignScope(d["scope"])
}

func validateDesignAdditions(raw any) error {
	if raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("design.additions 必须是数组")
	}
	for i, item := range list {
		im, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("design.additions[%d] 必须是对象", i)
		}
		kind, _ := im["kind"].(string)
		if strings.TrimSpace(kind) == "" {
			return fmt.Errorf("design.additions[%d] 需要非空 kind", i)
		}
		summary, _ := im["summary"].(string)
		if strings.TrimSpace(summary) == "" {
			return fmt.Errorf("design.additions[%d] 需要非空 summary", i)
		}
		for _, k := range []string{"existing_responsibilities", "rationale", "write_owner", "cleanup_owner", "migration"} {
			if v, present := im[k]; present {
				if _, isStr := v.(string); !isStr {
					return fmt.Errorf("design.additions[%d] 的 %s 必须是字符串", i, k)
				}
			}
		}
		if err := validateDesignStringList(im["alternatives"], fmt.Sprintf("design.additions[%d].alternatives", i)); err != nil {
			return err
		}
	}
	return nil
}

func validateDesignScope(raw any) error {
	if raw == nil {
		return nil
	}
	sm, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("design.scope 必须是对象")
	}
	if err := validateDesignStringList(sm["allow"], "design.scope.allow"); err != nil {
		return err
	}
	return validateDesignStringList(sm["deny"], "design.scope.deny")
}

func validateDesignStringList(raw any, field string) error {
	if raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("%s 必须是字符串数组", field)
	}
	for _, e := range list {
		s, ok := e.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return fmt.Errorf("%s 的每一项必须是非空字符串", field)
		}
	}
	return nil
}

// designReviewGaps 返回方案里命中高风险触发项、但必填论证缺失的缺项清单。
// 哪些字段必填由项目配置的 triggers 决定；CLI 只按结构点名缺项，
// 不评估论证内容是否成立——内容判断留给 QA 和 scope 对照。
func designReviewGaps(body map[string]any, p Project) []string {
	if !designReviewEnabled(p) {
		return nil
	}
	d, _ := body["design"].(map[string]any)
	if d == nil {
		return nil
	}
	list, _ := d["additions"].([]any)
	if len(list) == 0 {
		return nil
	}
	triggers := map[string]bool{}
	for _, tr := range p.DesignReview.Triggers {
		triggers[tr] = true
	}
	var gaps []string
	for i, item := range list {
		im, _ := item.(map[string]any)
		if im == nil {
			continue
		}
		kind, _ := im["kind"].(string)
		if !triggers[kind] {
			continue
		}
		var missing []string
		if s, _ := im["existing_responsibilities"].(string); strings.TrimSpace(s) == "" {
			missing = append(missing, "existing_responsibilities")
		}
		if alts, _ := im["alternatives"].([]any); len(alts) == 0 {
			missing = append(missing, "alternatives")
		}
		for _, k := range []string{"rationale", "write_owner", "cleanup_owner", "migration"} {
			if s, _ := im[k].(string); strings.TrimSpace(s) == "" {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			gaps = append(gaps, fmt.Sprintf("additions[%d]（%s）声明新增高风险元素，缺 %s。先回答为什么既有职责不能复用、写入和清理谁负责、迁移路径是什么",
				i, kind, strings.Join(missing, "、")))
		}
	}
	return gaps
}

// designScope 是方案声明的允许变更范围。allow 为空表示不限定白名单，
// 两者都为空等同未声明，不做对照（保持旧行为）。
type designScope struct {
	Allow []string
	Deny  []string
}

func designScopeFromBody(body map[string]any) *designScope {
	d, _ := body["design"].(map[string]any)
	if d == nil {
		return nil
	}
	sm, _ := d["scope"].(map[string]any)
	if sm == nil {
		return nil
	}
	sc := &designScope{
		Allow: designStringList(sm["allow"]),
		Deny:  designStringList(sm["deny"]),
	}
	if len(sc.Allow) == 0 && len(sc.Deny) == 0 {
		return nil
	}
	return sc
}

func designStringList(raw any) []string {
	list, _ := raw.([]any)
	var out []string
	for _, e := range list {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// drift 判断路径是否越界：命中 deny 即漂移；否则声明了 allow 时，不匹配任何
// allow 模式即漂移。
func (sc *designScope) drift(path string) bool {
	for _, pattern := range sc.Deny {
		if scopeGlobMatch(pattern, path) {
			return true
		}
	}
	if len(sc.Allow) == 0 {
		return false
	}
	for _, pattern := range sc.Allow {
		if scopeGlobMatch(pattern, path) {
			return false
		}
	}
	return true
}

// captureScopeBaseline 记录方案冻结时的候选基线：当时的 HEAD 与未提交改动清单。
// 冻结时已存在的未提交改动属于基线，之后不再报漂移。
func captureScopeBaseline(root string, proj Project) *ScopeBaseline {
	b := &ScopeBaseline{At: time.Now().UTC()}
	head, err := gitOut(root, "rev-parse", "HEAD")
	if err == nil {
		b.HeadSHA = strings.TrimSpace(head)
	}
	status, err := gitBytes(root, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return b
	}
	entries, err := parsePorcelainZ(status)
	if err != nil {
		return b
	}
	for _, ent := range entries {
		p := filepath.ToSlash(ent.path)
		if !scopeCandidate(p, proj) {
			continue
		}
		b.Dirty = append(b.Dirty, p)
	}
	sort.Strings(b.Dirty)
	return b
}

// refreezeScopeBaseline 在方案重新提交或修订时重新冻结候选基线。
// 首次冻结（无旧基线）记录当时的全部未提交改动。之后重新冻结保留旧基线
// HEAD，只有匹配新 scope 的未提交改动才并入豁免清单；不匹配新 scope 的既有
// 越界改动不并入，继续报漂移，直到被回退或被新 allow 覆盖——否则任何方案
// 修订都会把已发生的越界改动洗进基线，漂移被修订动作本身静默消除，
// design.scope 声明从此与事实脱节。旧基线 HEAD 无法解析（reset/rebase 抹掉）
// 时整体重记，这是基线异常时文档化的恢复路径。copy（纯文案）修订不调用这里，
// 保留旧基线。
func refreezeScopeBaseline(root string, proj Project, old *ScopeBaseline, scope *designScope) *ScopeBaseline {
	fresh := captureScopeBaseline(root, proj)
	if old == nil || (old.HeadSHA != "" && !gitCommitExists(root, old.HeadSHA)) {
		return fresh
	}
	merged := &ScopeBaseline{At: fresh.At, HeadSHA: old.HeadSHA}
	seen := map[string]bool{}
	for _, d := range old.Dirty {
		seen[d] = true
		merged.Dirty = append(merged.Dirty, d)
	}
	for _, d := range fresh.Dirty {
		if seen[d] {
			continue
		}
		if scope != nil && scope.drift(d) {
			continue // 不匹配新 scope 的越界改动不并入豁免
		}
		seen[d] = true
		merged.Dirty = append(merged.Dirty, d)
	}
	sort.Strings(merged.Dirty)
	return merged
}

func gitCommitExists(root, sha string) bool {
	_, err := gitBytes(root, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// scopeCandidate 是参与范围对照的候选路径：与候选指纹同一套忽略规则，
// 外加项目配置自身。
func scopeCandidate(path string, p Project) bool {
	return !ignoredCandidate(path, p) && path != "lauren.project.json"
}

// scopeDrift 对照方案 design.scope 声明的范围：方案冻结之后已提交（相对基线
// HEAD）和未提交的候选变化里，越界文件即漂移。漂移由文件事实驱动，只改
// summary 文本不能消除；处置是回退越界改动，或用 change revise 修订方案扩大
// 声明范围（沿用既有 generation 推进与证据失效）。无法解析基线时返回原因，
// 不静默放行。
func (c *Change) scopeDrift(root string, p Project) ([]string, string) {
	if !designReviewEnabled(p) {
		return nil, ""
	}
	body, ok := c.latestBody(StagePlan)
	if !ok {
		return nil, ""
	}
	scope := designScopeFromBody(body)
	if scope == nil {
		return nil, ""
	}
	if c.ScopeBaseline == nil {
		return nil, "方案冻结时没有记录候选基线（可能由旧版本提交）。用 change revise --stage 制定方案 修订方案重新冻结基线"
	}
	baseDirty := map[string]bool{}
	for _, d := range c.ScopeBaseline.Dirty {
		baseDirty[d] = true
	}
	changed := map[string]bool{}
	if c.ScopeBaseline.HeadSHA != "" {
		if !gitCommitExists(root, c.ScopeBaseline.HeadSHA) {
			return nil, "方案冻结时的基线提交 " + c.ScopeBaseline.HeadSHA + " 已无法解析（可能经过 reset 或 rebase）。用 change revise --stage 制定方案 修订方案重新冻结基线"
		}
		head, err := gitOut(root, "rev-parse", "HEAD")
		if err == nil && strings.TrimSpace(head) != c.ScopeBaseline.HeadSHA {
			diff, err := gitBytes(root, "diff", "--name-only", "-z", c.ScopeBaseline.HeadSHA, "HEAD")
			if err != nil {
				return nil, "无法比较基线提交与当前 HEAD：" + err.Error()
			}
			for _, f := range splitPathZ(diff) {
				if scopeCandidate(f, p) {
					changed[f] = true
				}
			}
		}
	} else if _, err := gitOut(root, "rev-parse", "HEAD"); err == nil {
		// 空 HEAD 基线（首次提交前冻结）：冻结后的已提交变化就是 HEAD 跟踪的
		// 全部文件。越界文件已提交也不能漏报。
		tree, err := gitBytes(root, "ls-tree", "-r", "--name-only", "-z", "HEAD")
		if err != nil {
			return nil, "无法读取基线后已提交的文件清单：" + err.Error()
		}
		for _, f := range splitPathZ(tree) {
			if scopeCandidate(f, p) {
				changed[f] = true
			}
		}
	}
	status, err := gitBytes(root, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return nil, "无法读取 git 状态：" + err.Error()
	}
	entries, err := parsePorcelainZ(status)
	if err != nil {
		return nil, err.Error()
	}
	for _, ent := range entries {
		f := filepath.ToSlash(ent.path)
		if !scopeCandidate(f, p) {
			continue
		}
		changed[f] = true
	}
	var drift []string
	for f := range changed {
		if baseDirty[f] {
			continue // 冻结时已存在的改动是基线的一部分，提交也不算越界
		}
		if scope.drift(f) {
			drift = append(drift, f)
		}
	}
	sort.Strings(drift)
	return drift, ""
}

func splitPathZ(data []byte) []string {
	var out []string
	for _, rec := range bytes.Split(data, []byte{0}) {
		if len(rec) > 0 {
			out = append(out, filepath.ToSlash(string(rec)))
		}
	}
	return out
}

// scopeGlobMatch 匹配仓库相对路径：** 跨任意级目录（**/ 含零级），* 匹配单段
// 内任意字符，? 匹配单段内单字符，其余字符按字面处理，整体锚定。
func scopeGlobMatch(pattern, name string) bool {
	re, err := regexp.Compile("^" + scopeGlobRegex(pattern) + "$")
	if err != nil {
		return false
	}
	return re.MatchString(name)
}

func scopeGlobRegex(pattern string) string {
	runes := []rune(strings.TrimPrefix(pattern, "./"))
	var b strings.Builder
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				if i+2 < len(runes) && runes[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(runes[i])))
		}
	}
	return b.String()
}
