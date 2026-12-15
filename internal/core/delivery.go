package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 交付一致性问题的严重度。blocking 是候选不一致或阻断限制，接受交付前必须
// 解决（刷新读回、重新导入，或对阻断限制显式豁免）；warning 是过程状态
// 观察（CI、reviewer、mergeable 等），单独展示，不做候选一致性阻断。
const (
	deliveryBlocking = "blocking"
	deliveryWarning  = "warning"
)

type deliveryIssue struct {
	Object   string `json:"object"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
}

// deliveryInput 是外部工具导入的只读交付状态。Lauren 不内置平台 connector，
// 清单的来源只是声明，读回时间决定是否过期。
type deliveryInput struct {
	CandidateHead string               `json:"candidate_head"`
	ReadAt        string               `json:"read_at"`
	PR            *DeliveryPR          `json:"pr"`
	Dependencies  []DeliveryDependency `json:"dependencies"`
	Builds        []DeliveryBuild      `json:"builds"`
	Deployments   []DeliveryDeployment `json:"deployments"`
	Limitations   []DeliveryLimitation `json:"limitations"`
	Note          string               `json:"note"`
}

func validMergeable(v string) bool {
	switch v {
	case "mergeable", "conflicting", "unknown":
		return true
	}
	return false
}

func validCI(v string) bool {
	switch v {
	case "passing", "failing", "pending", "unknown":
		return true
	}
	return false
}

func validReviews(v string) bool {
	switch v {
	case "approved", "changes_requested", "pending", "none", "unknown":
		return true
	}
	return false
}

func validBuildResult(v string) bool {
	switch v {
	case "success", "failed", "running", "unknown":
		return true
	}
	return false
}

// imageID 归一化镜像身份：digest（推荐）或 name@sha256:... 的不可变引用。
// 可变 tag 和 build SHA 都不能标识实际跑的是哪一份镜像，返回空串。
func imageID(digest, ref string) string {
	if digestRE.MatchString(digest) {
		return digest
	}
	if digestRefRE.MatchString(ref) {
		return ref
	}
	return ""
}

// validateDeliveryManifest 把导入清单变成一条记录。关键事实缺失、自相矛盾
// 或绑错候选都拒绝；清单文件的摘要由程序计算，不能手填。
func validateDeliveryManifest(root, rel string, proj Project, ch *Change, fp Fingerprint, in deliveryInput) (DeliveryManifest, error) {
	m := DeliveryManifest{ID: newID("d-"), ImportedAt: time.Now().UTC()}
	m.CandidateHead = strings.TrimSpace(in.CandidateHead)
	if !isSHA(m.CandidateHead) {
		return m, fmt.Errorf("candidate_head 必须是提交 SHA，记录状态读回针对的候选")
	}
	if fp.Kind != "ok" {
		return m, fmt.Errorf("%s", fp.Note)
	}
	if m.CandidateHead != fp.Head {
		return m, fmt.Errorf("清单读回的候选 HEAD %s 与当前工作区 %s 不一致。候选变了旧读回不能继续用，先同步候选再导入", m.CandidateHead, fp.Head)
	}
	rawRead := strings.TrimSpace(in.ReadAt)
	if rawRead == "" {
		return m, fmt.Errorf("缺少 read_at：外部状态必须带读回时间，旧成功读回不能永久有效")
	}
	readAt, err := time.Parse(time.RFC3339, rawRead)
	if err != nil {
		return m, fmt.Errorf("read_at 必须是 RFC3339 时间：%w", err)
	}
	if readAt.After(m.ImportedAt.Add(5 * time.Minute)) {
		return m, fmt.Errorf("read_at 不能在未来：读回时间要可核对")
	}
	m.ReadAt = readAt.UTC()
	if pr := in.PR; pr != nil {
		p := *pr
		for _, field := range []struct{ name, value string }{
			{"repo", p.Repo}, {"number", p.Number},
			{"source_branch", p.SourceBranch}, {"target_branch", p.TargetBranch},
		} {
			if strings.TrimSpace(field.value) == "" {
				return m, fmt.Errorf("PR 缺少 %s", field.name)
			}
		}
		if !isSHA(p.HeadSHA) {
			return m, fmt.Errorf("PR 的 head_sha 必须是提交 SHA")
		}
		if !isSHA(p.BaseSHA) {
			return m, fmt.Errorf("PR 的 base_sha 必须是提交 SHA")
		}
		if !validMergeable(p.Mergeable) {
			return m, fmt.Errorf("PR 的 mergeable 只能是 mergeable、conflicting 或 unknown")
		}
		if !validCI(p.CI) {
			return m, fmt.Errorf("PR 的 ci 只能是 passing、failing、pending 或 unknown")
		}
		if !validReviews(p.Reviews) {
			return m, fmt.Errorf("PR 的 reviews 只能是 approved、changes_requested、pending、none 或 unknown")
		}
		if p.Merged {
			if !isSHA(p.MergedSHA) {
				return m, fmt.Errorf("merged 为 true 时 merged_sha 必须是合入提交 SHA")
			}
		} else if strings.TrimSpace(p.MergedSHA) != "" {
			return m, fmt.Errorf("merged 为 false 时不能写 merged_sha。合入与否和合入 SHA 是同一个事实的两半，不能自相矛盾")
		}
		m.PR = &p
	}
	seen := map[string]bool{}
	for _, dep := range in.Dependencies {
		dep.ID = strings.TrimSpace(dep.ID)
		dep.Repo = strings.TrimSpace(dep.Repo)
		if dep.ID == "" || dep.Repo == "" {
			return m, fmt.Errorf("依赖缺少 id 或 repo")
		}
		if seen["dep:"+dep.ID] {
			return m, fmt.Errorf("依赖 %s 重复", dep.ID)
		}
		seen["dep:"+dep.ID] = true
		m.Dependencies = append(m.Dependencies, dep)
	}
	for _, b := range in.Builds {
		b.ID = strings.TrimSpace(b.ID)
		b.Pipeline = strings.TrimSpace(b.Pipeline)
		b.SourceCommit = strings.TrimSpace(b.SourceCommit)
		if b.ID == "" || b.Pipeline == "" {
			return m, fmt.Errorf("构建缺少 id 或 pipeline")
		}
		if seen["build:"+b.ID] {
			return m, fmt.Errorf("构建 %s 重复", b.ID)
		}
		seen["build:"+b.ID] = true
		if !isSHA(b.SourceCommit) {
			return m, fmt.Errorf("构建 %s 的 source_commit 必须是提交 SHA", b.ID)
		}
		if imageID(b.ImageDigest, b.ImageRef) == "" {
			return m, fmt.Errorf("构建 %s 的镜像必须是不可变的：image_digest 写 sha256:<64 位十六进制>，或 image_ref 写 name@sha256:<digest>。可变 tag 不能标识构建产物", b.ID)
		}
		if !validBuildResult(b.Result) {
			return m, fmt.Errorf("构建 %s 的 result 只能是 success、failed、running 或 unknown", b.ID)
		}
		if r := strings.TrimSpace(b.Report); r != "" {
			rel, err := reportPathOK(proj, r)
			if err != nil {
				return m, fmt.Errorf("构建 %s 的报告%w", b.ID, err)
			}
			b.Report = rel
		}
		m.Builds = append(m.Builds, b)
	}
	for _, d := range in.Deployments {
		d.ID = strings.TrimSpace(d.ID)
		d.Environment = strings.TrimSpace(d.Environment)
		if d.ID == "" {
			return m, fmt.Errorf("部署缺少 id")
		}
		if seen["deploy:"+d.ID] {
			return m, fmt.Errorf("部署 %s 重复", d.ID)
		}
		seen["deploy:"+d.ID] = true
		if !containsStr(proj.Environments, d.Environment) {
			return m, fmt.Errorf("部署 %s 的环境 %s 不在项目 environments 里", d.ID, d.Environment)
		}
		if strings.TrimSpace(d.Cluster) == "" || strings.TrimSpace(d.Namespace) == "" {
			return m, fmt.Errorf("部署 %s 缺少 cluster 或 namespace", d.ID)
		}
		if imageID(d.ImageDigest, d.ImageRef) == "" {
			return m, fmt.Errorf("部署 %s 的镜像必须是不可变的：image_digest 写 sha256:<64 位十六进制>，或 image_ref 写 name@sha256:<digest>。“已部署”和可变 tag 都不能标识工作负载", d.ID)
		}
		m.Deployments = append(m.Deployments, d)
	}
	for _, lim := range in.Limitations {
		lim.ID = strings.TrimSpace(lim.ID)
		lim.Kind = strings.TrimSpace(lim.Kind)
		lim.Description = redact(strings.TrimSpace(lim.Description))
		if lim.ID == "" || lim.Kind == "" {
			return m, fmt.Errorf("限制缺少 id 或 kind")
		}
		if seen["lim:"+lim.ID] {
			return m, fmt.Errorf("限制 %s 重复", lim.ID)
		}
		seen["lim:"+lim.ID] = true
		if lim.Description == "" {
			return m, fmt.Errorf("限制 %s 缺少 description。阻断与非阻断限制都要可查询，不能只躺在自由文本里", lim.ID)
		}
		m.Limitations = append(m.Limitations, lim)
	}
	m.Note = redact(strings.TrimSpace(in.Note))
	m.Fingerprint = fp.Hash
	m.Generation = ch.EvidenceGeneration
	sum, err := fileDigest(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return m, fmt.Errorf("无法读取交付清单 %s", rel)
	}
	m.Path = rel
	m.Digest = sum
	return m, nil
}

// deliveryStale 判断清单的外部状态读回是否已过有效期。
func (c *Change) deliveryManifestFreshness(root string, proj Project, m DeliveryManifest, fp Fingerprint, now time.Time) (bool, string) {
	sum, err := fileDigest(filepath.Join(root, filepath.FromSlash(m.Path)))
	if err != nil {
		if os.IsNotExist(err) {
			return false, "交付清单文件缺失"
		}
		return false, "交付清单文件无法读取"
	}
	if sum != m.Digest {
		return false, "交付清单文件摘要不一致或被改，旧读回不能继续用"
	}
	if m.Generation != c.EvidenceGeneration {
		return false, "validation generation 变了，清单绑定的验收代次已过期"
	}
	if fp.Kind != "ok" || m.Fingerprint != fp.Hash {
		return false, "候选已变化（可能 rebase），清单绑定的候选与当前工作区不一致"
	}
	if now.Sub(m.ReadAt) > time.Duration(proj.deliveryStaleSeconds())*time.Second {
		return false, fmt.Sprintf("状态读回已超过有效期 %d 秒，旧成功读回不能永久有效", proj.deliveryStaleSeconds())
	}
	return true, ""
}

// deliveryWaiverEffective 判断某条阻断限制的豁免对当前候选是否仍生效。
// 豁免绑当时的候选指纹和 validation generation，任一变化后不再生效。
func (c *Change) deliveryWaiverEffective(limitation string, fp Fingerprint) bool {
	if fp.Kind != "ok" {
		return false
	}
	found := false
	for _, w := range c.DeliveryWaivers {
		if w.Limitation == limitation && w.Fingerprint == fp.Hash && w.Generation == c.EvidenceGeneration {
			found = true
		}
	}
	return found
}

// deliveryIssues 对最新一份清单做一致性核对：各对象是否指向同一候选，
// 未解决限制是否阻断，外部读回是否过期。PR、CI、reviewer、合并和部署
// 状态分别展示，过程状态只作警告，不冒充候选一致性。
func (c *Change) deliveryIssues(root string, proj Project, fp Fingerprint, now time.Time) []deliveryIssue {
	m := c.latestDelivery()
	if m == nil {
		return nil
	}
	var issues []deliveryIssue
	add := func(object, code, severity, detail string) {
		issues = append(issues, deliveryIssue{Object: object, Code: code, Severity: severity, Detail: detail})
	}
	fresh, why := c.deliveryManifestFreshness(root, proj, *m, fp, now)
	if !fresh {
		code := "manifest_not_fresh"
		switch {
		case strings.Contains(why, "摘要") || strings.Contains(why, "缺失") || strings.Contains(why, "无法读取"):
			code = "manifest_digest_drift"
		case strings.Contains(why, "generation"):
			code = "generation_mismatch"
		case strings.Contains(why, "候选"):
			code = "candidate_mismatch"
			why += "。QA 与状态读回必须针对新候选重验后重新导入"
		case strings.Contains(why, "有效期"):
			code = "stale_readback"
			why += "。需要刷新外部状态读回"
		}
		add("manifest "+m.ID, code, deliveryBlocking, why)
	}
	if pr := m.PR; pr != nil {
		obj := "pr " + pr.Repo + "#" + pr.Number
		if fp.Kind == "ok" && pr.HeadSHA != m.CandidateHead {
			add(obj, "pr_head_mismatch", deliveryBlocking,
				fmt.Sprintf("PR head %s 与状态读回候选 %s 不一致。QA 通过的是 A、代码已 rebase 到 B 时不能交付，需要重验并刷新读回", pr.HeadSHA, m.CandidateHead))
		}
		switch pr.Mergeable {
		case "conflicting":
			add(obj, "pr_conflicting", deliveryWarning, "PR 有合并冲突")
		case "unknown":
			add(obj, "pr_mergeable_unknown", deliveryWarning, "PR 合并性未读回，需要刷新")
		}
		switch pr.CI {
		case "failing":
			add(obj, "ci_failing", deliveryWarning, "PR 的 CI 失败")
		case "pending":
			add(obj, "ci_pending", deliveryWarning, "PR 的 CI 还在跑，需要刷新")
		case "unknown":
			add(obj, "ci_unknown", deliveryWarning, "PR 的 CI 状态未读回，需要刷新")
		}
		switch pr.Reviews {
		case "changes_requested":
			add(obj, "reviews_changes_requested", deliveryWarning, "reviewer 要求修改")
		case "pending":
			add(obj, "reviews_pending", deliveryWarning, "reviewer 还没有结论，需要刷新")
		case "none", "unknown":
			add(obj, "reviews_none", deliveryWarning, "没有 reviewer 读回，需要刷新")
		}
		if c.mergedNow() && pr.Merged && pr.MergedSHA != c.Merge.SHA {
			add(obj, "merge_sha_mismatch", deliveryBlocking,
				fmt.Sprintf("PR 记录的合入 SHA %s 与本次集成记录 %s 不一致", pr.MergedSHA, c.Merge.SHA))
		}
	}
	buildImage := map[string]string{}
	for _, b := range m.Builds {
		obj := "build " + b.ID
		srcOK := b.SourceCommit == m.CandidateHead
		if c.mergedNow() && b.SourceCommit == c.Merge.SHA {
			srcOK = true
		}
		if !srcOK {
			add(obj, "build_source_mismatch", deliveryBlocking,
				fmt.Sprintf("构建源 commit %s 既不是状态读回候选 %s 也不是合入 SHA，来源不明", b.SourceCommit, m.CandidateHead))
		}
		switch b.Result {
		case "failed":
			add(obj, "build_failed", deliveryWarning, "构建结果失败")
		case "running":
			add(obj, "build_running", deliveryWarning, "构建还在跑，需要刷新")
		case "unknown":
			add(obj, "build_unknown", deliveryWarning, "构建结果未读回，需要刷新")
		}
		buildImage[imageID(b.ImageDigest, b.ImageRef)] = b.ID
	}
	for _, d := range m.Deployments {
		obj := "deployment " + d.ID
		img := imageID(d.ImageDigest, d.ImageRef)
		buildID, built := buildImage[img]
		if !built {
			add(obj, "image_digest_mismatch", deliveryBlocking,
				"工作负载实际镜像 digest 不来自任何记录的构建，不能冒充该构建的产物")
		}
		if d.Environment == "staging" || d.Environment == "production" {
			switch {
			case !c.mergedNow():
				add(obj, "production_without_merge", deliveryBlocking,
					"还没有合入集成分支的记录，分支镜像不能充当 "+d.Environment+" 的发布证据")
			case built && buildSource(m.Builds, buildID) != c.Merge.SHA:
				add(obj, "build_not_merged_sha", deliveryBlocking,
					"镜像由分支 commit 构建，不能标记为合入 SHA "+c.Merge.SHA+" 的生产发布证据。生产 release 必须绑定目标分支合入 SHA")
			}
		}
		if !d.Ready {
			add(obj, "deployment_not_ready", deliveryWarning, "工作负载没有 Ready 读回")
		}
	}
	replaceBlock := proj.Defaults.DeliveryReplacePolicy != "warn"
	unreleasedBlock := proj.Defaults.DeliveryUnreleasedPolicy != "warn"
	for _, dep := range m.Dependencies {
		obj := "dependency " + dep.ID
		if dep.Replace {
			sev := deliveryWarning
			if replaceBlock {
				sev = deliveryBlocking
			}
			add(obj, "dependency_replace", sev,
				"主仓 go.mod 还有临时本地 replace，依赖 "+dep.Repo+" 没有走已发布版本")
		}
		if strings.TrimSpace(dep.ReleaseTag) == "" {
			sev := deliveryWarning
			if unreleasedBlock {
				sev = deliveryBlocking
			}
			add(obj, "dependency_unreleased", sev,
				"依赖 "+dep.Repo+" 还没有 release tag，未发布的依赖不能只是自由文本备注")
		} else if dep.ReferencedVersion != "" && dep.ReferencedVersion != dep.ReleaseTag {
			add(obj, "dependency_version_mismatch", deliveryBlocking,
				fmt.Sprintf("API release 是 %s，主仓实际引用 %s，指向的不是同一候选", dep.ReleaseTag, dep.ReferencedVersion))
		}
	}
	for _, lim := range m.Limitations {
		if lim.Resolved {
			continue
		}
		obj := "limitation " + lim.ID
		if lim.Blocking {
			if c.deliveryWaiverEffective(lim.ID, fp) {
				continue
			}
			add(obj, "limitation_blocking", deliveryBlocking,
				"未解决的阻断限制 "+lim.ID+"（"+lim.Kind+"）："+lim.Description+"。"+
					"不能靠修改 summary 文本绕过；确要放行用 change delivery waive 记录来源、原因和范围")
		} else {
			add(obj, "limitation_open", deliveryWarning,
				"未解决的非阻断限制 "+lim.ID+"（"+lim.Kind+"）："+lim.Description)
		}
	}
	return issues
}

func buildSource(builds []DeliveryBuild, id string) string {
	for _, b := range builds {
		if b.ID == id {
			return b.SourceCommit
		}
	}
	return ""
}

func (c *Change) latestDelivery() *DeliveryManifest {
	if len(c.Delivery) == 0 {
		return nil
	}
	return &c.Delivery[len(c.Delivery)-1]
}

type deliveryLimitationView struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Blocking    bool   `json:"blocking"`
	Resolved    bool   `json:"resolved"`
	Waived      bool   `json:"waived"`
}

// deliveryView 是脱敏的机器可读交付摘要，供 Agent 和人工 review 使用。
// PR、CI、reviewer、合并和部署状态分别展示；来源只是声明，已验证恒为 false。
type deliveryView struct {
	ID             string                   `json:"id"`
	CandidateHead  string                   `json:"candidate_head"`
	ReadAt         time.Time                `json:"read_at"`
	ImportedAt     time.Time                `json:"imported_at"`
	Fresh          bool                     `json:"fresh"`
	FreshNote      string                   `json:"fresh_note,omitempty"`
	Consistent     bool                     `json:"consistent"`
	SourceKind     string                   `json:"source_kind"`
	SourceVerified bool                     `json:"source_verified"`
	PR             *DeliveryPR              `json:"pr,omitempty"`
	Dependencies   []DeliveryDependency     `json:"dependencies,omitempty"`
	Builds         []DeliveryBuild          `json:"builds,omitempty"`
	Deployments    []DeliveryDeployment     `json:"deployments,omitempty"`
	Limitations    []deliveryLimitationView `json:"limitations,omitempty"`
	Issues         []deliveryIssue          `json:"issues,omitempty"`
	Note           string                   `json:"note,omitempty"`
}

func (c *Change) buildDeliveryView(root string, proj Project, fp Fingerprint, now time.Time) *deliveryView {
	m := c.latestDelivery()
	if m == nil {
		return nil
	}
	fresh, why := c.deliveryManifestFreshness(root, proj, *m, fp, now)
	issues := c.deliveryIssues(root, proj, fp, now)
	consistent := true
	for _, is := range issues {
		if is.Severity == deliveryBlocking {
			consistent = false
			break
		}
	}
	v := &deliveryView{
		ID: m.ID, CandidateHead: m.CandidateHead, ReadAt: m.ReadAt, ImportedAt: m.ImportedAt,
		Fresh: fresh, FreshNote: why, Consistent: consistent,
		SourceKind: m.SourceKind, SourceVerified: false,
		PR: m.PR, Dependencies: m.Dependencies, Builds: m.Builds, Deployments: m.Deployments,
		Issues: issues, Note: m.Note,
	}
	for _, lim := range m.Limitations {
		v.Limitations = append(v.Limitations, deliveryLimitationView{
			ID: lim.ID, Kind: lim.Kind, Description: lim.Description,
			Blocking: lim.Blocking, Resolved: lim.Resolved,
			Waived: lim.Blocking && !lim.Resolved && c.deliveryWaiverEffective(lim.ID, fp),
		})
	}
	return v
}

// deliveryGate 汇总接受交付前的阻断一致性问题。没有导入过清单时保持旧行为：
// 不作额外门禁。问题按对象点名，status/next 据此指向需要刷新的具体对象。
func (c *Change) deliveryGate(root string, proj Project, fp Fingerprint, now time.Time) []string {
	var bad []string
	for _, is := range c.deliveryIssues(root, proj, fp, now) {
		if is.Severity != deliveryBlocking {
			continue
		}
		bad = append(bad, is.Code+"（"+is.Object+"）："+is.Detail)
	}
	return bad
}
