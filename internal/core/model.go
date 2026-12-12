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
	ID                 string            `json:"id"`
	Goal               string            `json:"goal"`
	Stage              string            `json:"stage"`
	Status             string            `json:"status"`
	Policy             Policy            `json:"policy"`
	CatalogHash        string            `json:"catalog_hash"`
	EvidenceGeneration int               `json:"evidence_generation"`
	Artifacts          []Artifact        `json:"artifacts"`
	Runs               []CheckRun        `json:"runs"`
	Reports            []QAReport        `json:"reports,omitempty"`
	EnvEvidence        []EnvEvidence     `json:"env_evidence,omitempty"`
	ACWaivers          []ACWaiver        `json:"ac_waivers,omitempty"`
	ACCatalog          map[string]string `json:"ac_catalog,omitempty"`
	Problems           []Problem         `json:"problems"`
	Accepts            []Accept          `json:"accepts"`
	DeclaredVersion    *VersionFact      `json:"declared_version,omitempty"`
	Merge              *MergeRecord      `json:"merge,omitempty"`
	ReleaseHold        *ReleaseHold      `json:"release_hold,omitempty"`
	Block              *BlockInfo        `json:"block,omitempty"`
	History            []Event           `json:"history"`
	CreatedAt          time.Time         `json:"created_at"`
	RedSkip            *RedSkip          `json:"red_skip,omitempty"`
	Plan               *CheckPlan        `json:"plan,omitempty"`
	PlanPending        *PlanProposal     `json:"plan_pending,omitempty"`
	Revisions          []Revision        `json:"revisions,omitempty"`
	Reuses             []EvidenceReuse   `json:"evidence_reuses,omitempty"`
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
