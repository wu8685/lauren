package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

const (
	StageDemand  = "明确需求"
	StagePlan    = "制定方案"
	StageBuild   = "实现与自验"
	StageAccept  = "验收与交付"
	StageRelease = "发布与观察"
	StageRetro   = "复盘与改进"

	StatusActive  = "active"
	StatusBlocked = "blocked"
	StatusCancel  = "cancelled"
	StatusClosed  = "closed"

	ReleaseIncluded  = "included"
	ReleaseExcluded  = "excluded"
	LevelStandard    = "standard"
	LevelAbbreviated = "abbreviated"

	IntentBranch     = "branch"
	IntentNotCurrent = "not_in_current_iteration"

	// 修订的影响策略。纯文案不动证据；实现细节和需求/不变量都会推进
	// validation generation 并把变更带回适当阶段。
	ImpactCopy           = "copy"
	ImpactImplementation = "implementation"
	ImpactInvariant      = "invariant"

	GateSelf       = "self_verification"
	GateAcceptance = "acceptance"
	GateRelease    = "release"

	BindWorktree    = "worktree"
	BindIntegration = "integration"

	// 环境验证证据的结果与清理状态。environment_blocked 是环境限制，
	// 和验证失败分开；清理被阻断不能得出"场景及清理全部完成"的结论。
	EnvResultPass    = "pass"
	EnvResultFail    = "fail"
	EnvResultBlocked = "environment_blocked"

	CleanupCompleted   = "completed"
	CleanupNotRequired = "not_required"
	CleanupBlocked     = "blocked"

	// 行为基线的项目配置模式。required 时声明为必保的行为缺有效基线不能离开
	// 「制定方案」；advisory 只提示。两种 mode 的对照回归都阻塞——
	// 那是方案自己声明「必须保持」的事实核对，不被提示级软化。
	BaselineRequired = "required"
	BaselineAdvisory = "advisory"

	// 行为条目的处置分类：必须保持、明确改变、已知缺陷。
	DispositionMustPreserve = "must_preserve"
	DispositionChanged      = "changed"
	DispositionKnownDefect  = "known_defect"

	// 基线来源。provenance 由 CLI 从变更阶段与 --ref 推导，没有参数可以事后
	// 把记录标成开发前：接手已有代码补跑精确旧版本恒为 retrospective。
	ProvenancePreimplementation = "preimplementation"
	ProvenanceRetrospective     = "retrospective"

	// 基线运行结果。error（未产出契约）、environment_blocked 与 all_skipped
	// 都不能充当必保行为的有效基线；pass 与 fail 都是真实执行过的事实。
	BaselineResultPass       = "pass"
	BaselineResultFail       = "fail"
	BaselineResultAllSkipped = "all_skipped"
	BaselineResultEnvBlocked = "environment_blocked"
	BaselineResultError      = "error"

	// 对照分类。invalid 是契约失效端态（选择器改变、用例缺失、全 skip、
	// 摘要变化），不得报兼容通过；compatible 与五种结果并列。
	CompareCompatible = "compatible"
	CompareRegression = "regression"
	CompareHistorical = "historical_same_signature"
	CompareDivergent  = "unclassified_divergent_failure"
	CompareEnvBlocked = "environment_blocked"
	CompareFixed      = "fixed"
	CompareInvalid    = "invalid"
)

var StageOrder = []string{StageDemand, StagePlan, StageBuild, StageAccept, StageRelease, StageRetro}

var layerRank = map[string]int{
	"static":           1,
	"unit":             2,
	"integration":      3,
	"interaction":      4,
	"release_readback": 5,
}

const (
	ExitOK       = 0
	ExitInternal = 1
	ExitUsage    = 2
	ExitGate     = 3
	ExitCheck    = 4
	ExitBlocked  = 5
)

type Project struct {
	Schema       int           `json:"schema"`
	Environments []string      `json:"environments"`
	Defaults     Defaults      `json:"defaults"`
	Checks       []CheckSpec   `json:"checks"`
	Requirements []Requirement `json:"requirements"`
	// DesignReview 是项目级设计审查配置。省略整个字段 = 不启用，
	// 门禁、提示和视图都不产生，旧项目行为不变。
	DesignReview *DesignReviewConfig `json:"design_review,omitempty"`
	// BehaviorBaseline 是项目级行为基线配置。省略整个字段 = 不启用：
	// 门禁、提示和视图都不产生，旧项目配置与历史 Change 行为不变。
	BehaviorBaseline *BehaviorBaselineConfig `json:"behavior_baseline,omitempty"`
}

// BehaviorBaselineConfig 是行为基线的项目配置。mode=advisory 只提示缺基线；
// required 时声明为必保的行为缺有效基线不能离开「制定方案」。
type BehaviorBaselineConfig struct {
	Mode string `json:"mode"`
}

// DesignReviewConfig 是方案阶段设计审查的项目配置。mode=advisory 只提示不阻塞；
// required 时声明命中 triggers 的高风险新增缺论证不能离开「制定方案」。
// triggers 是项目自定义的高风险类别词表（如新增持久状态、锁、控制器、共享数据
// 写入者），CLI 只做结构匹配，不内置领域语义。
type DesignReviewConfig struct {
	Mode     string   `json:"mode"`
	Triggers []string `json:"triggers,omitempty"`
}

// ScopeBaseline 是方案冻结时记录的候选基线：当时的 HEAD 与未提交改动清单。
// 之后相对基线的已提交与未提交变化都对照方案 design.scope 声明的范围。
type ScopeBaseline struct {
	HeadSHA string    `json:"head_sha,omitempty"`
	Dirty   []string  `json:"dirty,omitempty"`
	At      time.Time `json:"at"`
}

type Defaults struct {
	Environment         string `json:"environment"`
	ReleaseStage        string `json:"release_stage"`
	ArtifactLevel       string `json:"artifact_level"`
	IntegrationBranch   string `json:"integration_branch"`
	PromoteThreshold    int    `json:"promote_threshold,omitempty"`
	CheckTimeoutSeconds int64  `json:"check_timeout_seconds,omitempty"`
	ReportsDir          string `json:"reports_dir,omitempty"`
	RedGate             string `json:"red_gate,omitempty"`
	// 交付一致性的过期策略与限制策略。delivery_stale_seconds 是外部状态
	// 读回的有效期，旧成功读回不能永久有效；缺省见 defaultDeliveryStaleSeconds。
	// 两个 policy 省略等同 block：临时 Go replace 和依赖未发布默认硬阻断，
	// 显式写 warn 才降级为警告。
	DeliveryStaleSeconds     int64  `json:"delivery_stale_seconds,omitempty"`
	DeliveryReplacePolicy    string `json:"delivery_replace_policy,omitempty"`
	DeliveryUnreleasedPolicy string `json:"delivery_unreleased_policy,omitempty"`
}

type CheckSpec struct {
	Name            string   `json:"name"`
	Layer           string   `json:"layer"`
	Gate            string   `json:"gate"`
	Argv            []string `json:"argv"`
	Required        bool     `json:"required"`
	Environments    []string `json:"environments,omitempty"`
	TimeoutSeconds  int64    `json:"timeout_seconds,omitempty"`
	RequireExecuted bool     `json:"require_executed,omitempty"`
	Resources       []string `json:"resources,omitempty"`
	// Covers 声明这项检查的通过可以充当哪些验收条件的行为证据。
	// 只是结构映射，不证明测试内容真伪；高风险验收条件还要独立 QA。
	Covers []string `json:"covers,omitempty"`
}

type Requirement struct {
	ID             string `json:"id"`
	Claim          string `json:"claim"`
	MinLayer       string `json:"min_layer"`
	Required       bool   `json:"required"`
	Check          string `json:"check"`
	Independent    bool   `json:"independent"`
	RequiresReport bool   `json:"requires_report,omitempty"`
	// ACs 是这条要求的验收条件。空列表保持旧行为：只按检查通过和 QA 报告门禁。
	ACs []AcceptanceCondition `json:"acs,omitempty"`
	// EnvScenarios 声明这条验收还要求真实环境验证：每个场景要有
	// 仍有效的 pass 环境证据。空列表表示不要求。
	EnvScenarios []string `json:"env_scenarios,omitempty"`
}

// AcceptanceCondition 是一条可追踪的验收条件。ID 稳定；内容变化视为语义修订，
// 体现在 revision 上并按规则使旧证据失效，不能沿用原 ID 伪装成同一要求。
type AcceptanceCondition struct {
	ID       string `json:"id"`
	Behavior string `json:"behavior"`
	Given    string `json:"given,omitempty"`
	When     string `json:"when,omitempty"`
	Then     string `json:"then,omitempty"`
	Priority string `json:"priority,omitempty"` // 省略等同 normal；high 需要行为证据加独立 QA
}

// ACGap 是 QA 报告里“逐项说明未覆盖”的一条：哪个验收条件、为什么没有覆盖。
type ACGap struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// ACWaiver 是对一条验收条件的显式豁免。必须记录原因、来源和范围，
// 绑定当时的候选指纹、AC 修订和 validation generation；任一变化后不再生效，
// 不能默默跳过。
type ACWaiver struct {
	AC          string    `json:"ac"`
	Revision    string    `json:"revision"`
	Reason      string    `json:"reason"`
	Source      string    `json:"source"`
	Scope       string    `json:"scope"`
	Fingerprint string    `json:"fingerprint"`
	Generation  int       `json:"generation"`
	At          time.Time `json:"at"`
}

type Policy struct {
	Environment       string `json:"environment"`
	ReleaseStage      string `json:"release_stage"`
	ArtifactLevel     string `json:"artifact_level"`
	IntegrationBranch string `json:"integration_branch,omitempty"`
	IntegrationIntent string `json:"integration_intent"`
}

type Change struct {
	ID                 string             `json:"id"`
	Goal               string             `json:"goal"`
	Stage              string             `json:"stage"`
	Status             string             `json:"status"`
	Policy             Policy             `json:"policy"`
	CatalogHash        string             `json:"catalog_hash"`
	EvidenceGeneration int                `json:"evidence_generation"`
	Artifacts          []Artifact         `json:"artifacts"`
	Runs               []CheckRun         `json:"runs"`
	Reports            []QAReport         `json:"reports,omitempty"`
	EnvEvidence        []EnvEvidence      `json:"env_evidence,omitempty"`
	Delivery           []DeliveryManifest `json:"delivery,omitempty"`
	DeliveryWaivers    []DeliveryWaiver   `json:"delivery_waivers,omitempty"`
	ACWaivers          []ACWaiver         `json:"ac_waivers,omitempty"`
	ACCatalog          map[string]string  `json:"ac_catalog,omitempty"`
	Problems           []Problem          `json:"problems"`
	Accepts            []Accept           `json:"accepts"`
	DeclaredVersion    *VersionFact       `json:"declared_version,omitempty"`
	Merge              *MergeRecord       `json:"merge,omitempty"`
	ReleaseHold        *ReleaseHold       `json:"release_hold,omitempty"`
	Block              *BlockInfo         `json:"block,omitempty"`
	History            []Event            `json:"history"`
	CreatedAt          time.Time          `json:"created_at"`
	RedSkip            *RedSkip           `json:"red_skip,omitempty"`
	Plan               *CheckPlan         `json:"plan,omitempty"`
	PlanPending        *PlanProposal      `json:"plan_pending,omitempty"`
	Revisions          []Revision         `json:"revisions,omitempty"`
	Reuses             []EvidenceReuse    `json:"evidence_reuses,omitempty"`
	// ScopeBaseline 是方案冻结时记录的候选基线，供 design.scope 对照。
	// 旧 Change 没有此字段：只要方案产物没声明 scope，行为与旧版一致。
	ScopeBaseline *ScopeBaseline `json:"scope_baseline,omitempty"`
	// Baselines / Comparisons / BaselineJudgments 是行为基线证据：
	// 基线运行、候选对照结论和异因失败的人工判断。旧 Change 没有这些字段，
	// 只要方案产物没声明 compat.behaviors，行为与旧版一致。
	Baselines         []BaselineRecord     `json:"baselines,omitempty"`
	Comparisons       []BaselineComparison `json:"comparisons,omitempty"`
	BaselineJudgments []BaselineJudgment   `json:"baseline_judgments,omitempty"`
}

// BaselineCase 是基线或对照运行记录的一条实际执行用例。Signature 是脚本对
// 归一化失败输出的哈希，CLI 原样记录、只比对相等性，不理解语义。
type BaselineCase struct {
	ID        string `json:"id"`
	Status    string `json:"status"` // pass、fail、skip
	Signature string `json:"signature,omitempty"`
}

// BaselineRecord 是一次行为基线运行：基线 SHA、测试内容摘要、选择器、环境、
// 实际执行用例、命令和结果。provenance 由 CLI 从变更阶段与 --ref 推导，
// 事后补跑精确旧版本恒为 retrospective，不能冒充开发前记录。
type BaselineRecord struct {
	ID                 string         `json:"id"`
	Behavior           string         `json:"behavior"`
	Check              string         `json:"check"`
	Selector           string         `json:"selector"`
	TestDigest         string         `json:"test_digest,omitempty"`
	Cases              []BaselineCase `json:"cases,omitempty"`
	Argv               []string       `json:"argv"`
	Environment        string         `json:"environment"`
	BaselineSHA        string         `json:"baseline_sha"`
	CandidateHead      string         `json:"candidate_head,omitempty"`
	Provenance         string         `json:"provenance"`
	RecordedStage      string         `json:"recorded_stage"`
	Result             string         `json:"result"`
	Note               string         `json:"note,omitempty"`
	SourceKind         string         `json:"source_kind"`
	SourceVerified     bool           `json:"source_verified"`
	EvidenceGeneration int            `json:"evidence_generation"`
	LogPath            string         `json:"log_path,omitempty"`
	LogDigest          string         `json:"log_digest,omitempty"`
	At                 time.Time      `json:"at"`
}

// BaselineComparison 是一次候选对照结论：与哪条基线、按同一测试契约分类、
// 绑候选指纹和 validation generation。旧对照只读保留，替换基线或测试后
// 旧对照失效，新对照绑新契约。
type BaselineComparison struct {
	ID                 string         `json:"id"`
	Behavior           string         `json:"behavior"`
	Baseline           string         `json:"baseline"`
	Classification     string         `json:"classification"`
	Reason             string         `json:"reason,omitempty"`
	Cases              []BaselineCase `json:"cases,omitempty"`
	Fingerprint        string         `json:"fingerprint"`
	EvidenceGeneration int            `json:"evidence_generation"`
	LogPath            string         `json:"log_path,omitempty"`
	LogDigest          string         `json:"log_digest,omitempty"`
	At                 time.Time      `json:"at"`
}

// BaselineJudgment 是对一次异因失败对照的人工判断。同名失败不足以认定历史
// 问题；签名也不足时，判断必须显式记录理由，并绑对照 ID、候选指纹和
// validation generation——任一变化后不再生效（与 ACWaiver 同一语义）。
type BaselineJudgment struct {
	ID          string    `json:"id"`
	Comparison  string    `json:"comparison"`
	Behavior    string    `json:"behavior"`
	Verdict     string    `json:"verdict"`
	Reason      string    `json:"reason"`
	Fingerprint string    `json:"fingerprint"`
	Generation  int       `json:"generation"`
	At          time.Time `json:"at"`
}

// Revision 是一次显式的需求/方案修订。历史产物和证据只读保留；
// 非纯文案修订会推进 validation generation，旧结论不能再放行。
type Revision struct {
	ID                  string    `json:"id"`
	Revision            int       `json:"revision"`
	Stage               string    `json:"stage"`
	Impact              string    `json:"impact"`
	Reason              string    `json:"reason"`
	Trigger             string    `json:"trigger,omitempty"`
	Supersedes          string    `json:"supersedes"`
	Hash                string    `json:"hash"`
	RequirementsChanged []string  `json:"requirements_changed,omitempty"`
	InvariantsChanged   []string  `json:"design_invariants_changed,omitempty"`
	Invalidated         []string  `json:"invalidated,omitempty"`
	RetainedAsHistory   []string  `json:"retained_as_history,omitempty"`
	ReusableAfterReview []string  `json:"reusable_after_review,omitempty"`
	Generation          int       `json:"generation"`
	At                  time.Time `json:"at"`
}

// EvidenceReuse 记录一条证据在影响分析和明确授权之后被复用到当前
// validation generation。运行和报告本体不改写，复用只通过这条记录追溯。
type EvidenceReuse struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Runs         []string  `json:"runs,omitempty"`
	Requirements []string  `json:"requirements,omitempty"`
	Analysis     string    `json:"analysis"`
	RevisionID   string    `json:"revision_id"`
	Revision     int       `json:"revision"`
	Generation   int       `json:"generation"`
	CatalogHash  string    `json:"catalog_hash,omitempty"`
	At           time.Time `json:"at"`
	// Baselines 是被复用到当前 generation 的行为基线记录 ID。修订声明
	// --reuse 的行为名在复核授权时解析成这组。对照结论与人工判断绑候选
	// 指纹，修订必然触碰产物文件（计入指纹），因此不存在跨代复用——
	// 只有基线（绑旧版本，不绑候选指纹）可以跨代复用。
	Baselines []string `json:"baselines,omitempty"`
}

type CheckPlan struct {
	Authorized     []CheckSpec    `json:"authorized"`
	Checks         []CheckSpec    `json:"checks"`
	Skips          []SkippedCheck `json:"skips,omitempty"`
	TimeoutSeconds int64          `json:"timeout_seconds"`
}

type SkippedCheck struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type PlanProposal struct {
	Skip    []SkippedCheck `json:"skip,omitempty"`
	Include []string       `json:"include,omitempty"`
	At      time.Time      `json:"at"`
}

type Artifact struct {
	Stage     string        `json:"stage"`
	Revisions []ArtifactRev `json:"revisions"`
}

type ArtifactRev struct {
	At         time.Time       `json:"at"`
	Hash       string          `json:"hash"`
	Body       json.RawMessage `json:"body"`
	Supersedes string          `json:"supersedes,omitempty"`
}

type CheckRun struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Layer              string          `json:"layer"`
	Gate               string          `json:"gate"`
	Argv               []string        `json:"argv"`
	Cwd                string          `json:"cwd"`
	Environment        string          `json:"environment"`
	ExitCode           *int            `json:"exit_code"`
	Status             string          `json:"status"`
	Started            time.Time       `json:"started"`
	Ended              time.Time       `json:"ended"`
	LogPath            string          `json:"log_path,omitempty"`
	LogBytes           int             `json:"log_bytes"`
	Preview            string          `json:"preview,omitempty"`
	Fingerprint        string          `json:"fingerprint,omitempty"`
	EvidenceGeneration int             `json:"evidence_generation"`
	BindKind           string          `json:"bind_kind"`
	IntegrationBranch  string          `json:"integration_branch,omitempty"`
	IntegrationSHA     string          `json:"integration_sha,omitempty"`
	CandidateKind      string          `json:"candidate_kind"`
	Note               string          `json:"note,omitempty"`
	TimeoutSeconds     int64           `json:"timeout_seconds,omitempty"`
	Classification     string          `json:"classification,omitempty"`
	LogDigest          string          `json:"log_digest,omitempty"`
	Executed           *int            `json:"executed,omitempty"`
	Skipped            *int            `json:"skipped,omitempty"`
	ResourceStamps     []ResourceStamp `json:"resource_stamps,omitempty"`
	ResourceDigest     string          `json:"resource_digest,omitempty"`
	ResourceNote       string          `json:"resource_note,omitempty"`
	ToolPath           string          `json:"tool_path,omitempty"`
}

type RedSkip struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type QAReport struct {
	ID                 string    `json:"id"`
	Requirement        string    `json:"requirement"`
	Path               string    `json:"path"`
	Digest             string    `json:"digest"`
	Environment        string    `json:"environment"`
	Fingerprint        string    `json:"fingerprint"`
	SourceKind         string    `json:"source_kind"`
	SourceVerified     bool      `json:"source_verified"`
	EvidenceGeneration int       `json:"evidence_generation,omitempty"`
	Subject            string    `json:"subject,omitempty"`
	At                 time.Time `json:"at"`
	// ACVerified / ACUncovered 是 QA 对要求里每条验收条件的逐项说明：
	// 验证过的、以及没覆盖并给出原因的。Added 单列 QA 自主新增的场景。
	// ACRevisions 记下提交时每条 AC 的修订，AC 内容变化后旧结论失效。
	ACVerified  []string          `json:"ac_verified,omitempty"`
	ACUncovered []ACGap           `json:"ac_uncovered,omitempty"`
	Added       []string          `json:"added_scenarios,omitempty"`
	ACRevisions map[string]string `json:"ac_revisions,omitempty"`
}

// WorkloadVersion 是环境证据里工作负载的精确版本。容器工作负载必须有
// 镜像 digest（推荐）或 name@sha256:... 的不可变引用；不能只写 build SHA
// 或"已部署"。Ready 和 RolloutVersion 来自环境读回，不是部署命令的退出码。
type WorkloadVersion struct {
	ImageDigest    string `json:"image_digest,omitempty"`
	ImageRef       string `json:"image_ref,omitempty"`
	RolloutVersion string `json:"rollout_version,omitempty"`
	Ready          bool   `json:"ready"`
}

// EnvEvidence 是一次真实环境验证的结构化证据，独立于生产发布读回。
// 它绑候选指纹和 validation generation：候选、镜像、目标对象或场景变了，
// 旧证据不再满足当前验收。Staging/production 不承认这类证据——
// 那里的读回必须是 release_readback 检查绑精确合入 SHA。
type EnvEvidence struct {
	ID                 string          `json:"id"`
	AcceptanceIDs      []string        `json:"acceptance_ids"`
	Scenario           string          `json:"scenario"`
	Environment        string          `json:"environment"`
	Cluster            string          `json:"cluster"`
	Namespace          string          `json:"namespace"`
	ObjectKind         string          `json:"object_kind"`
	ObjectName         string          `json:"object_name"`
	Executor           string          `json:"executor"`
	CandidateHead      string          `json:"candidate_head"`
	Fingerprint        string          `json:"fingerprint"`
	Workload           WorkloadVersion `json:"workload"`
	Actions            []string        `json:"actions"`
	Observations       []string        `json:"observations"`
	Unverified         []string        `json:"unverified,omitempty"`
	ReportPath         string          `json:"report_path"`
	ReportDigest       string          `json:"report_digest"`
	Result             string          `json:"result"`
	Cleanup            string          `json:"cleanup"`
	TempResources      []string        `json:"temp_resources,omitempty"`
	FixOf              string          `json:"fix_of,omitempty"`
	Note               string          `json:"note,omitempty"`
	SourceKind         string          `json:"source_kind"`
	SourceVerified     bool            `json:"source_verified"`
	EvidenceGeneration int             `json:"evidence_generation"`
	At                 time.Time       `json:"at"`
}

// DeliveryPR 是主 PR 的状态读回。opened、CI passed、review approved、merged
// 是不同事实，分别记录，不合并成一个 delivered=true。身份是 repo + number。
type DeliveryPR struct {
	Repo         string `json:"repo"`
	Number       string `json:"number"`
	SourceBranch string `json:"source_branch"`
	TargetBranch string `json:"target_branch"`
	HeadSHA      string `json:"head_sha"`
	BaseSHA      string `json:"base_sha"`
	Mergeable    string `json:"mergeable"` // mergeable、conflicting、unknown
	CI           string `json:"ci"`        // passing、failing、pending、unknown
	Reviews      string `json:"reviews"`   // approved、changes_requested、pending、none、unknown
	Merged       bool   `json:"merged"`
	MergedSHA    string `json:"merged_sha,omitempty"`
}

// DeliveryDependency 是一条跨仓库依赖的读回：API repo 的 PR、release tag，
// 和主仓 go.mod/vendor 实际引用的版本。临时本地 replace 要结构化记录，
// 不能只躺在自由文本里继续交付。
type DeliveryDependency struct {
	ID                string `json:"id"`
	Repo              string `json:"repo"`
	PR                string `json:"pr,omitempty"`
	ReleaseTag        string `json:"release_tag,omitempty"`
	ReferencedVersion string `json:"referenced_version,omitempty"`
	Replace           bool   `json:"replace,omitempty"`
}

// DeliveryBuild 是一次构建的读回：pipeline、源 commit、镜像不可变引用和结果。
// 镜像用 digest（sha256:<64 位十六进制>）或 name@sha256:... 标识，可变 tag 不行。
type DeliveryBuild struct {
	ID           string `json:"id"`
	Pipeline     string `json:"pipeline"`
	SourceCommit string `json:"source_commit"`
	ImageRepo    string `json:"image_repo"`
	ImageTag     string `json:"image_tag,omitempty"`
	ImageDigest  string `json:"image_digest,omitempty"`
	ImageRef     string `json:"image_ref,omitempty"`
	Result       string `json:"result"` // success、failed、running、unknown
	Report       string `json:"report,omitempty"`
}

// DeliveryDeployment 是一个环境里工作负载实际跑哪份镜像的读回。
// 分支镜像可以提供测试环境集成证据，但生产发布证据必须绑合入 SHA。
type DeliveryDeployment struct {
	ID             string `json:"id"`
	Environment    string `json:"environment"`
	Cluster        string `json:"cluster"`
	Namespace      string `json:"namespace"`
	ImageDigest    string `json:"image_digest,omitempty"`
	ImageRef       string `json:"image_ref,omitempty"`
	RolloutVersion string `json:"rollout_version,omitempty"`
	Ready          bool   `json:"ready"`
}

// DeliveryLimitation 是一条未解决限制。阻断与非阻断分开：API 未发布、
// 临时 replace、必需 QA 过期、CRD/部署约束未满足等是阻断，不能靠改
// summary 文本绕过；豁免必须有来源、原因和范围。
type DeliveryLimitation struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Blocking    bool   `json:"blocking,omitempty"`
	Resolved    bool   `json:"resolved,omitempty"`
}

// DeliveryManifest 是一份导入的交付一致性清单：PR、跨仓库依赖、构建、
// 部署和未解决限制，绑定候选 SHA、候选指纹、validation generation 和读回时间。
// 清单文件摘要由程序计算；来源只是声明，SourceVerified 恒为 false。
type DeliveryManifest struct {
	ID             string               `json:"id"`
	Path           string               `json:"path"`
	Digest         string               `json:"digest"`
	CandidateHead  string               `json:"candidate_head"`
	Fingerprint    string               `json:"fingerprint"`
	Generation     int                  `json:"generation"`
	ReadAt         time.Time            `json:"read_at"`
	ImportedAt     time.Time            `json:"imported_at"`
	PR             *DeliveryPR          `json:"pr,omitempty"`
	Dependencies   []DeliveryDependency `json:"dependencies,omitempty"`
	Builds         []DeliveryBuild      `json:"builds,omitempty"`
	Deployments    []DeliveryDeployment `json:"deployments,omitempty"`
	Limitations    []DeliveryLimitation `json:"limitations,omitempty"`
	Note           string               `json:"note,omitempty"`
	SourceKind     string               `json:"source_kind"`
	SourceVerified bool                 `json:"source_verified"`
}

// DeliveryWaiver 是对一条阻断限制的显式豁免，绑定当时的候选指纹和
// validation generation；任一变化后不再生效，不能默默放行。
type DeliveryWaiver struct {
	ID          string    `json:"id"`
	Limitation  string    `json:"limitation"`
	Reason      string    `json:"reason"`
	Source      string    `json:"source"`
	Scope       string    `json:"scope"`
	Fingerprint string    `json:"fingerprint"`
	Generation  int       `json:"generation"`
	At          time.Time `json:"at"`
}

type Problem struct {
	ID          string `json:"id"`
	Summary     string `json:"summary"`
	Repro       string `json:"repro"`
	Expected    string `json:"expected"`
	Actual      string `json:"actual"`
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
	Defense     string `json:"defense"`
	Scope       string `json:"scope"`
	FailRun     string `json:"fail_run,omitempty"`
	PassRun     string `json:"pass_run,omitempty"`
}

type Accept struct {
	What        string    `json:"what"`
	Source      string    `json:"source"`
	Reason      string    `json:"reason"`
	Scope       string    `json:"scope"`
	At          time.Time `json:"at"`
	Voided      bool      `json:"voided"`
	BindKind    string    `json:"bind_kind"`
	Fingerprint string    `json:"fingerprint"`
}

type VersionFact struct {
	Value  string    `json:"value"`
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

type MergeRecord struct {
	Branch    string    `json:"branch"`
	SHA       string    `json:"sha"`
	At        time.Time `json:"at"`
	Withdrawn bool      `json:"withdrawn"`
	Reason    string    `json:"reason"`
}

type ReleaseHold struct {
	Active bool      `json:"active"`
	At     time.Time `json:"at"`
	Note   string    `json:"note,omitempty"`
}

type BlockInfo struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type Event struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
}

type Fingerprint struct {
	Kind  string `json:"kind"`
	Hash  string `json:"hash"`
	Head  string `json:"head,omitempty"`
	Note  string `json:"note,omitempty"`
	Dirty bool   `json:"dirty"`
}

type WorktreePointer struct {
	ChangeID string `json:"change_id"`
}

func newID(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func stageIndex(name string) int {
	for i, s := range StageOrder {
		if s == name {
			return i
		}
	}
	return -1
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
