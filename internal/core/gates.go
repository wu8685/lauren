package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

func (c *Change) syncCatalog(proj Project) {
	h := catalogHash(c.projectView(proj))
	if c.CatalogHash == "" {
		c.CatalogHash = h
		c.ACCatalog = acRevisionMap(c.projectView(proj))
		return
	}
	if c.CatalogHash != h {
		view := c.projectView(proj)
		next := acRevisionMap(view)
		c.CatalogHash = h
		c.invalidateEvidence()
		c.History = append(c.History, Event{At: time.Now().UTC(), Kind: "catalog", Message: "checks、requirements 或检查超时变了，已有证据作废"})
		// AC 的修订、删除和新增单独留痕：同一 ID 内容变了不能伪装成同一要求。
		// 失效走的仍是与 change revise 同一个 EvidenceGeneration 时钟，不另起一套。
		if c.ACCatalog != nil {
			if msg := acRevisionDiff(c.ACCatalog, next); msg != "" {
				msg += fmt.Sprintf("（generation %d）", c.EvidenceGeneration)
				c.History = append(c.History, Event{At: time.Now().UTC(), Kind: "ac-revision", Message: msg})
			}
		}
		c.ACCatalog = next
		return
	}
	if c.ACCatalog == nil {
		// 升级前创建的变更没有 AC 目录，补齐但不补造历史。
		c.ACCatalog = acRevisionMap(c.projectView(proj))
	}
}

func (c *Change) artifact(stage string) *Artifact {
	for i := range c.Artifacts {
		if c.Artifacts[i].Stage == stage {
			return &c.Artifacts[i]
		}
	}
	return nil
}

func (c *Change) latestBody(stage string) (map[string]any, bool) {
	a := c.artifact(stage)
	if a == nil || len(a.Revisions) == 0 {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(a.Revisions[len(a.Revisions)-1].Body, &m); err != nil {
		return nil, false
	}
	return m, true
}

func (c *Change) addArtifact(stage string, body []byte) {
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	rev := ArtifactRev{At: time.Now().UTC(), Hash: hash, Body: append(json.RawMessage{}, body...)}
	for i := range c.Artifacts {
		if c.Artifacts[i].Stage == stage {
			if n := len(c.Artifacts[i].Revisions); n > 0 {
				rev.Supersedes = c.Artifacts[i].Revisions[n-1].Hash
			}
			c.Artifacts[i].Revisions = append(c.Artifacts[i].Revisions, rev)
			return
		}
	}
	c.Artifacts = append(c.Artifacts, Artifact{Stage: stage, Revisions: []ArtifactRev{rev}})
}

func (c *Change) voidConclusions() {
	for i := range c.Accepts {
		c.Accepts[i].Voided = true
	}
	c.DeclaredVersion = nil
}

func (c *Change) invalidateEvidence() {
	c.EvidenceGeneration++
	c.voidConclusions()
}

func (c *Change) effective(run CheckRun, fp Fingerprint) string {
	if run.Status == "blocked" {
		return "blocked"
	}
	if run.BindKind == BindIntegration {
		if c.Merge == nil || c.Merge.Withdrawn || c.Merge.SHA != run.IntegrationSHA || c.Merge.Branch != run.IntegrationBranch {
			return "stale"
		}
		if run.EvidenceGeneration != c.EvidenceGeneration && !c.runReused(run.ID) {
			return "stale"
		}
		if resourceDriftReason(run) != "" {
			return "stale"
		}
		return run.Status
	}
	if run.CandidateKind != "ok" {
		return "blocked"
	}
	if fp.Kind != "ok" || run.Fingerprint != fp.Hash {
		return "stale"
	}
	if run.EvidenceGeneration != c.EvidenceGeneration && !c.runReused(run.ID) {
		return "stale"
	}
	if resourceDriftReason(run) != "" {
		return "stale"
	}
	return run.Status
}

func envAccepted(spec CheckSpec, proj Project, env string) bool {
	if spec.Layer == "release_readback" || spec.Gate == GateRelease {
		allowed := spec.Environments
		if len(allowed) == 0 {
			allowed = []string{"staging", "production"}
		}
		return containsStr(allowed, env)
	}
	if len(spec.Environments) > 0 {
		return containsStr(spec.Environments, env)
	}
	return containsStr(proj.Environments, env)
}

func (c *Change) satisfying(spec CheckSpec, proj Project, fp Fingerprint) (*CheckRun, string) {
	// 每个被接受的环境只看自己仍适用的最新一条。另一个环境或另一项检查的结果不覆盖它。
	latest := map[string]int{}
	var drifted []string
	for i := range c.Runs {
		r := &c.Runs[i]
		if r.Name != spec.Name || !envAccepted(spec, proj, r.Environment) {
			continue
		}
		if c.effective(*r, fp) == "stale" {
			if why := resourceDriftReason(*r); why != "" {
				drifted = append(drifted, why)
			}
			continue
		}
		latest[r.Environment] = i
	}
	if len(latest) == 0 {
		if len(drifted) > 0 {
			return nil, spec.Name + " 的" + drifted[len(drifted)-1]
		}
		return nil, spec.Name + " 没有仍有效、且环境被接受的通过记录"
	}
	envs := make([]string, 0, len(latest))
	for env := range latest {
		envs = append(envs, env)
	}
	sort.Strings(envs)
	var pass *CheckRun
	var bad []string
	for _, env := range envs {
		r := &c.Runs[latest[env]]
		eff := c.effective(*r, fp)
		if eff == "pass" {
			if pass == nil || !r.Ended.Before(pass.Ended) {
				pass = r
			}
			continue
		}
		msg := fmt.Sprintf("%s 在 %s 的最新结果是 %s，不能沿用更早的通过", spec.Name, env, eff)
		if strings.Contains(r.Note, "资源") {
			msg += "：" + r.Note
		}
		bad = append(bad, msg)
	}
	if pass != nil {
		return pass, ""
	}
	return nil, strings.Join(bad, "；")
}

func (c *Change) liveAccept(what, bindKind, key string) *Accept {
	var found *Accept
	for i := range c.Accepts {
		a := &c.Accepts[i]
		if a.What == what && !a.Voided && a.BindKind == bindKind && a.Fingerprint == key {
			found = a
		}
	}
	return found
}

func validateArtifact(stage, level string, m map[string]any) error {
	need := func(keys ...string) error {
		for _, k := range keys {
			v, ok := m[k]
			if !ok {
				return fmt.Errorf("阶段「%s」的产物缺少字段 %s", stage, k)
			}
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) == "" {
					return fmt.Errorf("阶段「%s」的字段 %s 为空", stage, k)
				}
			case []any:
				if len(t) == 0 {
					return fmt.Errorf("阶段「%s」的字段 %s 为空", stage, k)
				}
			default:
				return fmt.Errorf("阶段「%s」的字段 %s 类型不对", stage, k)
			}
		}
		return nil
	}
	short := level == LevelAbbreviated
	switch stage {
	case StageDemand:
		if short {
			return need("goal")
		}
		return need("goal", "acceptance", "baseline")
	case StagePlan:
		if short {
			return need("approach")
		}
		return need("approach", "risks", "prechecks")
	case StageBuild, StageAccept:
		return need("summary")
	case StageRelease:
		return need("observation")
	case StageRetro:
		return need("summary")
	default:
		return fmt.Errorf("未知阶段 %s", stage)
	}
}

func (c *Change) requirementMet(root string, req Requirement, proj Project, fp Fingerprint) (bool, string) {
	spec := lookupCheck(c.checks(proj), req.Check)
	if spec == nil {
		return false, "要求 " + req.ID + " 指向不存在的检查 " + req.Check
	}
	if layerRank[spec.Layer] < layerRank[req.MinLayer] {
		return false, "检查 " + spec.Name + " 的层次 " + spec.Layer + " 低于要求 " + req.MinLayer
	}
	if req.Independent && spec.Gate == GateSelf {
		return false, "要求 " + req.ID + " 需要独立验收来源，自验检查 " + spec.Name + " 不能改名充当"
	}
	if _, why := c.satisfying(*spec, proj, fp); why != "" {
		return false, why
	}
	if why := c.reportGate(root, proj, req, spec, fp); why != "" {
		return false, why
	}
	if why := c.envGate(root, req, fp); why != "" {
		return false, why
	}
	return true, ""
}

func findCheck(p Project, name string) *CheckSpec {
	return lookupCheck(p.Checks, name)
}

func lookupCheck(checks []CheckSpec, name string) *CheckSpec {
	for i := range checks {
		if checks[i].Name == name {
			return &checks[i]
		}
	}
	return nil
}

func (c *Change) requiredFresh(p Project, gate string, fp Fingerprint) []string {
	var bad []string
	for _, ch := range c.checks(p) {
		if ch.Gate != gate || !ch.Required {
			continue
		}
		if _, why := c.satisfying(ch, p, fp); why != "" {
			bad = append(bad, why)
		}
	}
	return bad
}

func (c *Change) mergedNow() bool {
	return c.Merge != nil && !c.Merge.Withdrawn && c.Merge.Branch == c.Policy.IntegrationBranch && c.Policy.IntegrationIntent == IntentBranch
}

func (c *Change) gate(root string, p Project, fp Fingerprint, libs []*LibraryProblem) (string, []string) {
	if c.Status == StatusCancel {
		return "", []string{"变更已取消"}
	}
	if c.Status == StatusClosed {
		return "", []string{"变更已正常关闭"}
	}
	if c.Status == StatusBlocked {
		return "", []string{"变更被阻塞：" + c.Block.Reason}
	}
	body, ok := c.latestBody(c.Stage)
	if !ok {
		return "", []string{"当前阶段「" + c.Stage + "」还没有产物"}
	}
	if err := validateArtifact(c.Stage, c.Policy.ArtifactLevel, body); err != nil {
		return "", []string{err.Error()}
	}
	switch c.Stage {
	case StageDemand:
		return StagePlan, nil
	case StagePlan:
		if why := c.revisionBarrier(StagePlan); why != "" {
			return "", []string{why}
		}
		// 启用强制设计审查时，声明命中触发项的高风险新增缺论证不能离开方案阶段。
		// advisory 模式只在 next/status 提示，不阻塞。
		if designReviewEnabled(p) && p.DesignReview.Mode == DesignReviewRequired {
			if gaps := designReviewGaps(body, p); len(gaps) > 0 {
				return "", gaps
			}
		}
		// required 模式下，声明为必保的行为缺有效基线不能离开方案阶段。
		// advisory 只在 next/status 提示。事后补跑精确旧版本可以满足，
		// 但永远标 retrospective，不伪造开发前记录。
		if baselineEnabled(p) && p.BehaviorBaseline.Mode == BaselineRequired {
			if gaps := c.baselineGaps(p); len(gaps) > 0 {
				return "", gaps
			}
		}
		return StageBuild, nil
	case StageBuild:
		if why := c.revisionBarrier(StageBuild); why != "" {
			return "", []string{why}
		}
		// 方案声明了 design.scope 时，实现不能超出声明范围。漂移由文件事实驱动，
		// 只改 summary 文本不能消除；处置是回退越界改动，或修订方案扩大声明。
		// scope 漂移是方案自己声明范围的事实核对，不受 mode 软化：advisory 只软化
		// 「缺项论证」门禁（见 StagePlan 分支），两种 mode 的漂移都阻塞。
		if drift, baseErr := c.scopeDrift(root, p); baseErr != "" {
			return "", []string{baseErr}
		} else if len(drift) > 0 {
			bad := make([]string, 0, len(drift))
			for _, f := range drift {
				bad = append(bad, "实现超出方案 design.scope 声明的范围："+f+"。回退该改动，或用 change revise --stage 制定方案 --impact implementation 修订方案扩大声明范围")
			}
			return "", bad
		}
		if fp.Kind != "ok" {
			return "", []string{fp.Note}
		}
		// 方案声明了 compat.behaviors 时，必保行为要有当前 generation、当前
		// 候选指纹下的对照结论。对照是方案自己声明「必须保持」的事实核对，
		// 不受 mode 软化（同 scope 漂移）：回归、契约失效、环境阻塞、未判断的
		// 异因失败和标记有误的 fixed 都阻塞。
		if gaps := c.baselineComparisonGaps(p, fp); len(gaps) > 0 {
			return "", gaps
		}
		if !hasRequiredCheck(c.checks(p), GateSelf) {
			return "", []string{"没有配置必过的自验检查。空检查配置不能通过实现与自验"}
		}
		bad := c.requiredFresh(p, GateSelf, fp)
		if len(bad) > 0 {
			return "", bad
		}
		if why := c.redBlocked(p); why != "" {
			return "", []string{why}
		}
		return StageAccept, nil
	case StageAccept:
		if fp.Kind != "ok" {
			return "", []string{fp.Note}
		}
		var bad []string
		if !hasRequiredCheck(c.checks(p), GateAcceptance) && !hasRequiredRequirement(p) {
			bad = append(bad, "没有配置必过的验收检查或验收要求。空配置不能通过验收与交付")
		}
		bad = append(bad, c.requiredFresh(p, GateAcceptance, fp)...)
		for _, req := range p.Requirements {
			if !req.Required {
				continue
			}
			ok, why := c.requirementMet(root, req, p, fp)
			if !ok {
				bad = append(bad, why)
			}
		}
		for _, s := range c.evaluateACs(root, p, fp) {
			if !s.Req.Required {
				continue
			}
			if s.State != ACStateVerified && s.State != ACStateWaived {
				bad = append(bad, acGateMessage(s))
			}
		}
		if c.liveAccept("delivery", BindWorktree, fp.Hash) == nil {
			bad = append(bad, "交付尚未被接受。检查通过不等于交付接受")
		}
		// 已导入交付清单时，推进前重新核对一致性：接受后发生的 rebase、
		// 读回过期或清单漂移同样挡住推进，不能沿用接受时的旧结论。
		bad = append(bad, c.deliveryGate(root, p, fp, time.Now().UTC())...)
		if len(bad) > 0 {
			return "", bad
		}
		if c.Policy.ReleaseStage == ReleaseExcluded {
			return StageRetro, nil
		}
		if c.Policy.IntegrationIntent != IntentBranch {
			return "", []string{"本次流程暂不纳入当前迭代，不能进入共享环境的发布与观察"}
		}
		if c.Policy.IntegrationBranch != p.Defaults.IntegrationBranch {
			return "", []string{"集成分支还不是项目当前集成分支 " + p.Defaults.IntegrationBranch + "，不能占用共享预发或生产"}
		}
		if !c.mergedNow() {
			return "", []string{"尚未记录已合入集成分支 " + c.Policy.IntegrationBranch + "。不会自动 merge 或 push"}
		}
		return StageRelease, nil
	case StageRelease:
		if !c.mergedNow() {
			return "", []string{"集成记录已失效，不能把发布读回当作通过"}
		}
		if c.liveAccept("release", BindIntegration, c.Merge.SHA) == nil {
			return "", []string{"还没有对这个集成版本的发布声明。声明不是工具读回"}
		}
		if !hasReleaseReadback(c.checks(p)) {
			return "", []string{"启用了发布阶段，但没有必过的 release_readback。普通检查和发布声明都不能代替机器读回"}
		}
		bad := c.requiredFresh(p, GateRelease, fp)
		if len(bad) > 0 {
			return "", bad
		}
		// 生产发布证据必须绑合入 SHA：交付清单里由分支 commit 构建的镜像
		// 不能冒充合入 SHA 的生产发布，推进前再核对一次。
		if bad := c.deliveryGate(root, p, fp, time.Now().UTC()); len(bad) > 0 {
			return "", bad
		}
		return StageRetro, nil
	case StageRetro:
		var bad []string
		for _, pb := range libs {
			if pb == nil || !pb.seenIn(c.ID) {
				continue
			}
			if pb.Count >= p.promoteThreshold() && pb.Status != "promoted" && pb.Disposition != "rejected" {
				bad = append(bad, "问题 "+pb.ID+" 已达到晋升阈值但还没登记到已有检查。later 不能跳过；可以指定 target-check，或把处置写成 rejected")
			}
			if pb.Disposition == "" || strings.TrimSpace(pb.Reason) == "" {
				bad = append(bad, "问题 "+pb.ID+" 还没有处置去向和理由")
			}
			// 复盘必须回答“哪个环节本可最早发现、为什么现有检查没拦住”，
			// 不能只记录修复 diff。rejected 说明不是缺陷，免于分析。
			if pb.Disposition != "rejected" && (pb.EscapePoint == "" || strings.TrimSpace(pb.EscapeWhy) == "" || strings.TrimSpace(pb.RootCause) == "") {
				bad = append(bad, "问题 "+pb.ID+" 还没有根因和逃逸点分析。用 change problem analyze 记录技术根因、逃逸点分类和为什么现有检查没发现")
			}
		}
		for _, pb := range c.Problems {
			if pb.Disposition == "" || strings.TrimSpace(pb.Reason) == "" {
				bad = append(bad, "变更里还有未写入公共库的问题 "+pb.ID+"，还没有处置")
			}
		}
		if len(bad) > 0 {
			return "", bad
		}
		return StatusClosed, nil
	default:
		return "", []string{"未知阶段"}
	}
}

func isReleaseReadback(ch CheckSpec) bool {
	return ch.Required && ch.Gate == GateRelease && ch.Layer == "release_readback"
}

func hasReleaseReadback(checks []CheckSpec) bool {
	for _, ch := range checks {
		if isReleaseReadback(ch) {
			return true
		}
	}
	return false
}

func (c *Change) releaseReadbackVerified(p Project, fp Fingerprint) bool {
	checks := c.checks(p)
	if !hasReleaseReadback(checks) {
		return false
	}
	for _, ch := range checks {
		if !isReleaseReadback(ch) {
			continue
		}
		if _, why := c.satisfying(ch, p, fp); why != "" {
			return false
		}
	}
	return true
}

func (c *Change) gateChecksMet(p Project, gate string, fp Fingerprint) bool {
	if !hasRequiredCheck(c.checks(p), gate) {
		return false
	}
	return len(c.requiredFresh(p, gate, fp)) == 0
}

func (c *Change) independentRequirementsMet(root string, p Project, fp Fingerprint) bool {
	found := false
	for _, req := range p.Requirements {
		if !req.Required || !req.Independent {
			continue
		}
		found = true
		ok, _ := c.requirementMet(root, req, p, fp)
		if !ok {
			return false
		}
	}
	return found
}

func hasRequiredCheck(checks []CheckSpec, gate string) bool {
	for _, ch := range checks {
		if ch.Gate == gate && ch.Required {
			return true
		}
	}
	return false
}

func hasRequiredRequirement(p Project) bool {
	for _, req := range p.Requirements {
		if req.Required {
			return true
		}
	}
	return false
}

func (c *Change) verifiedFixed(pb Problem, fp Fingerprint) bool {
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
	if fail == nil || pass == nil {
		return false
	}
	if fail.Name != pass.Name || fail.Status != "fail" || !pass.Ended.After(fail.Ended) {
		return false
	}
	return c.effective(*pass, fp) == "pass"
}

func (c *Change) earliestArtifactGap() string {
	for _, stage := range StageOrder {
		body, ok := c.latestBody(stage)
		if !ok {
			continue
		}
		if err := validateArtifact(stage, c.Policy.ArtifactLevel, body); err != nil {
			return stage
		}
	}
	return ""
}

func validatePolicy(p Project, pol Policy) error {
	if !containsStr(p.Environments, pol.Environment) {
		return fmt.Errorf("environment %s 不在项目 environments 里", pol.Environment)
	}
	if pol.ReleaseStage != ReleaseIncluded && pol.ReleaseStage != ReleaseExcluded {
		return fmt.Errorf("release_stage 只能是 included 或 excluded")
	}
	if pol.ArtifactLevel != LevelStandard && pol.ArtifactLevel != LevelAbbreviated {
		return fmt.Errorf("artifact_level 只能是 standard 或 abbreviated")
	}
	switch pol.IntegrationIntent {
	case IntentBranch:
		if strings.TrimSpace(pol.IntegrationBranch) == "" {
			return fmt.Errorf("integration_intent 为 branch 时必须给出 integration_branch")
		}
	case IntentNotCurrent:
		return nil
	default:
		return fmt.Errorf("integration_intent 只能是 branch 或 not_in_current_iteration")
	}
	return nil
}

func nextActions(root string, c *Change, p Project, fp Fingerprint, libs []*LibraryProblem) []string {
	if c == nil {
		return []string{"创建变更"}
	}
	if c.Status == StatusClosed || c.Status == StatusCancel {
		return []string{}
	}
	if c.Status == StatusBlocked {
		return []string{"恢复", "取消"}
	}
	var n []string
	n = append(n, "提交当前阶段产物")
	if c.Stage == StageBuild || c.Stage == StageAccept || c.Stage == StageRelease {
		n = append(n, "运行检查")
	}
	if _, bad := c.gate(root, p, fp, libs); len(bad) == 0 {
		n = append(n, "申请推进")
	}
	if stageIndex(c.Stage) > 0 {
		n = append(n, "申请回退")
	}
	// 点名设计审查的具体缺项与范围漂移，而不是笼统提示"补文档"。
	// advisory 模式的提示不冒充强制门禁：只列项，不影响推进。
	if designReviewEnabled(p) {
		if c.Stage == StagePlan {
			if body, ok := c.latestBody(StagePlan); ok {
				hint := "补齐设计审查："
				if p.DesignReview.Mode == DesignReviewAdvisory {
					hint = "设计审查缺项（advisory，不阻塞）："
				}
				for _, gap := range designReviewGaps(body, p) {
					n = append(n, hint+gap)
				}
			}
		}
		if c.Stage == StageBuild {
			if drift, baseErr := c.scopeDrift(root, p); baseErr != "" {
				n = append(n, "修复范围对照基线："+baseErr)
			} else {
				for _, f := range drift {
					n = append(n, "处置范围漂移："+f+"（回退改动，或修订方案扩大 design.scope 声明）")
				}
			}
		}
	}
	// 点名行为基线的具体缺口：缺基线（plan）与对照缺口（build）。
	// advisory 模式的提示不冒充强制门禁：只列项，不影响推进。
	if baselineEnabled(p) {
		if c.Stage == StagePlan {
			hint := "补齐行为基线："
			if p.BehaviorBaseline.Mode == BaselineAdvisory {
				hint = "行为基线缺项（advisory，不阻塞）："
			}
			for _, gap := range c.baselineGaps(p) {
				n = append(n, hint+gap)
			}
		}
		if c.Stage == StageBuild {
			for _, gap := range c.baselineComparisonGaps(p, fp) {
				n = append(n, "处置基线对照："+gap)
			}
		}
	}
	if c.Stage == StageAccept {
		n = append(n, "记录交付接受")
		if c.Policy.ReleaseStage == ReleaseIncluded {
			n = append(n, "记录合入集成分支")
		}
		// 点名具体缺失的验收条件，而不是笼统提示“需要 QA”。
		for _, s := range c.evaluateACs(root, p, fp) {
			if s.Req.Required && s.State != ACStateVerified && s.State != ACStateWaived {
				n = append(n, "补齐验收条件 "+s.AC.ID+"："+acGapBrief(s))
			}
		}
	}
	if c.Stage == StageRelease {
		n = append(n, "记录发布声明")
	}
	if c.ReleaseHold != nil && c.ReleaseHold.Active {
		n = append(n, "人确认后释放共享环境占用")
	}
	if c.Stage == StageRetro {
		n = append(n, "记录问题处置")
		for _, pb := range libs {
			if pb != nil && pb.seenIn(c.ID) && pb.Disposition != "rejected" && (pb.EscapePoint == "" || pb.EscapeWhy == "") {
				n = append(n, "补齐问题 "+pb.ID+" 的根因与逃逸点分析（change problem analyze）")
			}
		}
	}
	envWanted := false
	for _, req := range p.Requirements {
		if req.Required && len(req.EnvScenarios) > 0 {
			envWanted = true
			break
		}
	}
	if envWanted {
		n = append(n, "导入环境验证证据（change env record）")
	}
	// 点名需要刷新的具体交付对象，而不是笼统提示"交付不一致"。
	if len(c.Delivery) > 0 {
		for _, is := range c.deliveryIssues(root, p, fp, time.Now().UTC()) {
			if is.Severity == deliveryBlocking {
				n = append(n, "刷新交付状态 "+is.Object+"（"+is.Code+"）")
			}
		}
	} else if c.Stage == StageAccept || c.Stage == StageRelease {
		n = append(n, "导入交付一致性清单（change delivery import）")
	}
	if len(c.pendingReusable()) > 0 {
		n = append(n, "复核并复用修订声明的可复用证据")
	}
	n = append(n, "修订需求或方案", "修订 policy", "阻塞", "取消")
	return n
}
