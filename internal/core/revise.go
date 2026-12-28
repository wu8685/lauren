package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// subjectHash 把 QA 报告绑到提交时的需求/方案身份。影响证据的修订发生后，
// 旧报告只能归档，不能充当当前 validation generation 的验收依据。
// 纯文案修订不改变身份：报告审查的是语义，不是错别字。
func (c *Change) subjectHash() string {
	var parts []string
	for _, st := range []string{StageDemand, StagePlan} {
		if h := c.subjectStageHash(st); h != "" {
			parts = append(parts, h)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}

// subjectStageHash 取该阶段用于报告身份绑定的产物 hash：最近一次影响证据的
// 修订之后、或首次纯文案修订之前的产物 hash。纯文案修订虽然也会产生新的产物
// revision，但不参与身份绑定。
func (c *Change) subjectStageHash(stage string) string {
	a := c.artifact(stage)
	if a == nil || len(a.Revisions) == 0 {
		return ""
	}
	h := a.Revisions[len(a.Revisions)-1].Hash
	for i := len(c.Revisions) - 1; i >= 0; i-- {
		rev := c.Revisions[i]
		if rev.Stage != stage {
			continue
		}
		if rev.Impact != ImpactCopy {
			if rev.Hash != "" {
				return rev.Hash
			}
			return h
		}
		h = rev.Supersedes
	}
	return h
}

func (c *Change) latestRevision() *Revision {
	if len(c.Revisions) == 0 {
		return nil
	}
	return &c.Revisions[len(c.Revisions)-1]
}

// latestGateRevision 是最近一次影响证据的修订。纯文案修订不动门禁，
// 也不打断上一次修订声明的待复核复用。
func (c *Change) latestGateRevision() *Revision {
	for i := len(c.Revisions) - 1; i >= 0; i-- {
		if c.Revisions[i].Impact != ImpactCopy {
			return &c.Revisions[i]
		}
	}
	return nil
}

// revisionBarrier 在修订之后要求下游阶段产物重新提交：比阶段产物更新的
// 非纯文案修订会让旧产物失效，不能用修订前的产物继续推进。
func (c *Change) revisionBarrier(stage string) string {
	art := c.artifact(stage)
	if art == nil || len(art.Revisions) == 0 {
		return ""
	}
	artAt := art.Revisions[len(art.Revisions)-1].At
	for i := len(c.Revisions) - 1; i >= 0; i-- {
		rev := c.Revisions[i]
		if rev.Impact == ImpactCopy {
			continue
		}
		if stageIndex(rev.Stage) >= stageIndex(stage) {
			continue
		}
		if rev.At.After(artAt) {
			return fmt.Sprintf("「%s」有修订（revision %d，%s），需要按修订重新提交「%s」产物", rev.Stage, rev.Revision, rev.Impact, stage)
		}
	}
	return ""
}

// reuseValid 限定复用只在它针对的修订仍然最新、且检查目录未再变化时生效。
// 重新提交下游产物会推进 generation，但不推翻这次修订的复用授权；
// 再次修订需求/方案，或 checks/requirements 变了，旧复用一起失效。
func (c *Change) reuseValid(ru EvidenceReuse) bool {
	rev := c.latestGateRevision()
	return rev != nil && ru.RevisionID == rev.ID && ru.CatalogHash == c.CatalogHash
}

// runReused 表示这条旧 generation 的运行经过影响分析和明确授权，
// 被复用到当前 validation generation。候选指纹等其他绑定仍各自生效。
func (c *Change) runReused(id string) bool {
	for _, ru := range c.Reuses {
		if c.reuseValid(ru) && containsStr(ru.Runs, id) {
			return true
		}
	}
	return false
}

func (c *Change) reportReused(requirement string) bool {
	for _, ru := range c.Reuses {
		if c.reuseValid(ru) && containsStr(ru.Requirements, requirement) {
			return true
		}
	}
	return false
}

// pendingReusable 是最近一次影响证据的修订声明可复用、但还没完成复核授权的证据。
func (c *Change) pendingReusable() []string {
	rev := c.latestGateRevision()
	if rev == nil {
		return nil
	}
	var out []string
	for _, name := range rev.ReusableAfterReview {
		used := false
		for _, ru := range c.Reuses {
			if ru.RevisionID == rev.ID && ru.Name == name {
				used = true
				break
			}
		}
		if !used {
			out = append(out, name)
		}
	}
	return out
}

func (c *Change) evidenceKnown(name string) bool {
	for i := range c.Runs {
		if c.Runs[i].Name == name {
			return true
		}
	}
	for i := range c.Reports {
		if c.Reports[i].Requirement == name {
			return true
		}
	}
	// 行为基线按行为名追溯：复核复用授权解析成具体的基线记录 ID。
	for i := range c.Baselines {
		if c.Baselines[i].Behavior == name {
			return true
		}
	}
	return false
}

type csvArgs []string

func (s *csvArgs) String() string { return strings.Join(*s, ",") }
func (s *csvArgs) Set(v string) error {
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			*s = append(*s, item)
		}
	}
	return nil
}

type nameArgs []string

func (s *nameArgs) String() string { return strings.Join(*s, ",") }
func (s *nameArgs) Set(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return fmt.Errorf("名称不能为空")
	}
	*s = append(*s, v)
	return nil
}

func dedupeNames(list []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, name := range list {
		if seen[name] {
			return nil, fmt.Errorf("证据 %s 重复出现", name)
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func (a *app) changeRevise(args []string) int {
	fs := flag.NewFlagSet("revise", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	stage := fs.String("stage", "", "明确需求 或 制定方案")
	art := fs.String("artifact", "", "")
	impact := fs.String("impact", "", "copy、implementation 或 invariant")
	reason := fs.String("reason", "", "")
	trigger := fs.String("trigger", "", "")
	var reqChanged, invChanged csvArgs
	var invalidate, retain, reuse nameArgs
	fs.Var(&reqChanged, "requirements-changed", "变化的需求 ID，逗号分隔")
	fs.Var(&invChanged, "invariants-changed", "变化的设计不变量，逗号分隔")
	fs.Var(&invalidate, "invalidate", "明确作废的证据名称，可重复")
	fs.Var(&retain, "retain", "只作审计保留的证据名称，可重复")
	fs.Var(&reuse, "reuse", "声明可复核复用的证据名称，可重复")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *stage != StageDemand && *stage != StagePlan {
		return a.fail(ExitUsage, "change revise 只修订「明确需求」或「制定方案」。其他阶段产物用 change submit")
	}
	switch *impact {
	case ImpactCopy, ImpactImplementation, ImpactInvariant:
	default:
		return a.fail(ExitUsage, "--impact 只能是 copy（纯文案）、implementation（实现细节）或 invariant（需求/不变量）")
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "修订需要 --reason")
	}
	if *impact != ImpactCopy && strings.TrimSpace(*trigger) == "" {
		return a.fail(ExitUsage, "非纯文案修订需要 --trigger 记录触发问题")
	}
	if *impact == ImpactInvariant && len(reqChanged) == 0 && len(invChanged) == 0 {
		return a.fail(ExitUsage, "invariant 修订需要 --requirements-changed 或 --invariants-changed")
	}
	if *impact != ImpactInvariant && (len(reqChanged) > 0 || len(invChanged) > 0) {
		return a.fail(ExitUsage, "需求或设计不变量变了就是 invariant 修订，不能记成 copy 或 implementation")
	}
	if *impact == ImpactCopy && (len(invalidate) > 0 || len(retain) > 0 || len(reuse) > 0) {
		return a.fail(ExitUsage, "纯文案修订不作废证据，不能声明证据处置")
	}
	if *art == "" {
		return a.fail(ExitUsage, "需要 --artifact 提交修订后的产物")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	full, err := safePath(root, *art)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if len(raw) > 256*1024 {
		return a.fail(ExitUsage, "产物超过 256KB")
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return a.fail(ExitUsage, "产物不是 JSON 对象")
	}
	canon, _ := json.Marshal(m)
	badInvalid, err := dedupeNames(invalidate)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	retained, err := dedupeNames(retain)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	reusable, err := dedupeNames(reuse)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	for _, name := range reusable {
		if containsStr(badInvalid, name) {
			return a.fail(ExitUsage, "证据 "+name+" 不能既作废又可复用")
		}
		if containsStr(retained, name) {
			return a.fail(ExitUsage, "证据 "+name+" 不能既保留又可复用")
		}
	}
	for _, name := range retained {
		if containsStr(badInvalid, name) {
			return a.fail(ExitUsage, "证据 "+name+" 不能既作废又保留")
		}
	}
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以修订需求或方案"), nil
		}
		prev := ch.artifact(*stage)
		if prev == nil || len(prev.Revisions) == 0 {
			return a.fail(ExitGate, "「"+*stage+"」还没有产物。第一次提交用 change submit"), nil
		}
		if err := validateArtifact(*stage, ch.Policy.ArtifactLevel, m); err != nil {
			return a.fail(ExitGate, err.Error()), nil
		}
		if *stage == StagePlan {
			if err := validateInvariants(m, proj); err != nil {
				return a.fail(ExitGate, err.Error()), nil
			}
			if err := validateDesignReview(m); err != nil {
				return a.fail(ExitGate, err.Error()), nil
			}
			if err := validateCompat(m, proj); err != nil {
				return a.fail(ExitGate, err.Error()), nil
			}
		}
		for _, name := range append(append(append([]string{}, badInvalid...), retained...), reusable...) {
			if !ch.evidenceKnown(name) {
				return a.fail(ExitUsage, "证据 "+name+" 不存在。处置只接受检查名、QA 报告的要求 ID 或行为基线的行为名，不是自由文本"), nil
			}
		}
		supersedes := prev.Revisions[len(prev.Revisions)-1].Hash
		ch.addArtifact(*stage, canon)
		// 方案修订即重新冻结候选基线：扩大 design.scope 是漂移的显式处置。
		// 重新冻结只豁免匹配新 scope 的未提交改动，不把既有越界改动洗进基线。
		// copy（纯文案）修订不重新冻结范围，保留旧基线。
		if *stage == StagePlan && designReviewEnabled(proj) && (ch.ScopeBaseline == nil || *impact != ImpactCopy) {
			ch.ScopeBaseline = refreezeScopeBaseline(root, proj, ch.ScopeBaseline, designScopeFromBody(m))
		}
		now := time.Now().UTC()
		rev := Revision{
			ID: newID("v-"), Revision: len(ch.Revisions) + 1, Stage: *stage, Impact: *impact,
			Reason: strings.TrimSpace(*reason), Trigger: strings.TrimSpace(*trigger),
			Supersedes: supersedes, RequirementsChanged: reqChanged, InvariantsChanged: invChanged,
			Invalidated: badInvalid, RetainedAsHistory: retained, ReusableAfterReview: reusable,
			At: now,
		}
		var newHash string
		if art := ch.artifact(*stage); art != nil {
			newHash = art.Revisions[len(art.Revisions)-1].Hash
		}
		rev.Hash = newHash
		msg := fmt.Sprintf("revision %d 修订「%s」（%s）：%s", rev.Revision, *stage, *impact, rev.Reason)
		if *impact != ImpactCopy {
			ch.invalidateEvidence()
			succ := StageBuild
			if *stage == StageDemand {
				succ = StagePlan
			}
			if stageIndex(ch.Stage) > stageIndex(succ) {
				msg += "。回到「" + succ + "」"
				ch.Stage = succ
			}
			if ch.ReleaseHold != nil && ch.ReleaseHold.Active {
				ch.ReleaseHold.Note = "需求或方案已修订，占用保留到人处理"
			}
			if rev.Trigger != "" {
				msg += "。触发问题：" + rev.Trigger
			}
		}
		rev.Generation = ch.EvidenceGeneration
		ch.Revisions = append(ch.Revisions, rev)
		ch.History = append(ch.History, Event{At: now, Kind: "revise", Message: msg})
		return ExitOK, a.payload(root, "change revise", ch, proj, fp)
	})
}

func (a *app) changeEvidence(args []string) int {
	if len(args) == 0 || args[0] != "reuse" {
		return a.fail(ExitUsage, "用法：lauren change evidence reuse --name <证据> --analysis <影响分析> --owner-confirmed")
	}
	fs := flag.NewFlagSet("evidence reuse", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	name := fs.String("name", "", "")
	analysis := fs.String("analysis", "", "")
	owner := fs.Bool("owner-confirmed", false, "所有者本人确认。agent 不得自行加上这个参数")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*name) == "" || strings.TrimSpace(*analysis) == "" {
		return a.fail(ExitUsage, "复用证据需要 --name 和 --analysis（影响分析）")
	}
	if !*owner {
		return a.fail(ExitUsage, "复用证据需要 --owner-confirmed。agent 不得自己加上这个参数，要请所有者执行")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以复用证据"), nil
		}
		rev := ch.latestGateRevision()
		if rev == nil {
			return a.fail(ExitGate, "没有影响证据的修订记录。只有修订声明为 reusable_after_review 的证据才能复用"), nil
		}
		if !containsStr(rev.ReusableAfterReview, *name) {
			return a.fail(ExitGate, "证据 "+*name+" 不在最近一次修订（revision "+fmt.Sprint(rev.Revision)+"）声明的 reusable_after_review 里"), nil
		}
		for _, ru := range ch.Reuses {
			if ru.RevisionID == rev.ID && ru.Name == *name {
				return a.fail(ExitGate, "证据 "+*name+" 已经复用过"), nil
			}
		}
		ru := EvidenceReuse{
			ID: newID("u-"), Name: *name, Analysis: strings.TrimSpace(*analysis),
			RevisionID: rev.ID, Revision: rev.Revision, Generation: ch.EvidenceGeneration,
			CatalogHash: ch.CatalogHash, At: time.Now().UTC(),
		}
		for i := range ch.Runs {
			r := &ch.Runs[i]
			if r.Name == *name && r.EvidenceGeneration < ch.EvidenceGeneration {
				ru.Runs = append(ru.Runs, r.ID)
			}
		}
		for i := range ch.Reports {
			if ch.Reports[i].Requirement == *name {
				ru.Requirements = append(ru.Requirements, *name)
				break
			}
		}
		// 行为基线证据按行为名解析：旧 generation 的基线记录复用到当前代。
		for i := range ch.Baselines {
			if ch.Baselines[i].Behavior == *name && ch.Baselines[i].EvidenceGeneration < ch.EvidenceGeneration {
				ru.Baselines = append(ru.Baselines, ch.Baselines[i].ID)
			}
		}
		if len(ru.Runs) == 0 && len(ru.Requirements) == 0 && len(ru.Baselines) == 0 {
			return a.fail(ExitGate, "没有名为 "+*name+" 的旧 generation 证据可复用"), nil
		}
		ch.Reuses = append(ch.Reuses, ru)
		ch.History = append(ch.History, Event{At: ru.At, Kind: "evidence-reuse", Message: *name + " 复用到 generation " + fmt.Sprint(ru.Generation) + "：" + ru.Analysis})
		return ExitOK, a.payload(root, "change evidence reuse", ch, proj, fp)
	})
}
