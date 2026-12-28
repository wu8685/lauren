package core

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type app struct {
	json bool
	root string
	out  io.Writer
	err  io.Writer
}

func Run(args []string, stdout, stderr io.Writer) int {
	a := &app{out: stdout, err: stderr}
	fs := flag.NewFlagSet("lauren", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&a.json, "json", false, "稳定 JSON 输出")
	fs.StringVar(&a.root, "root", "", "项目根目录")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	rest := fs.Args()
	if len(rest) == 0 {
		a.fail(ExitUsage, "用法：lauren init | init-worktree | change | check | status | history | next | session-context | problems | host | skills")
		return ExitUsage
	}
	switch rest[0] {
	case "init":
		return a.cmdInit(rest[1:])
	case "init-worktree":
		return a.cmdInitWorktree(rest[1:])
	case "check":
		return a.cmdCheck(rest[1:])
	case "status":
		return a.cmdStatus(rest[1:])
	case "history":
		return a.cmdHistory(rest[1:])
	case "next":
		return a.cmdNext(rest[1:])
	case "session-context":
		return a.cmdSessionContext(rest[1:])
	case "problems":
		return a.cmdProblems(rest[1:])
	case "host":
		return a.cmdHost(rest[1:])
	case "skills":
		return a.cmdSkills(rest[1:])
	case "change":
		return a.cmdChange(rest[1:])
	case "stage", "pass":
		a.fail(ExitUsage, "没有直接设置阶段或填写 pass 的命令")
		return ExitUsage
	default:
		a.fail(ExitUsage, "未知命令 "+rest[0])
		return ExitUsage
	}
}

func (a *app) projectRoot() (string, error) {
	start := a.root
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		start = wd
	}
	return findRoot(start)
}

func (a *app) emit(code int, v any) int {
	if a.json {
		enc := json.NewEncoder(a.out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
		return code
	}
	return code
}

func (a *app) fail(code int, msg string) int {
	if a.json {
		return a.emit(code, map[string]any{"ok": false, "error": msg})
	}
	fmt.Fprintln(a.err, msg)
	return code
}

func (a *app) cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(a.err)
	env := fs.String("environment", "development", "defaults.environment")
	release := fs.String("release-stage", ReleaseExcluded, "included 或 excluded")
	level := fs.String("artifact-level", LevelStandard, "standard 或 abbreviated")
	branch := fs.String("integration-branch", "", "项目默认集成分支")
	dir := fs.String("dir", "", "要初始化的目录")
	adapter := fs.String("adapter", "", "复制 adapters/<名称> 到项目并加上 require_executed 检查")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	root := *dir
	if root == "" {
		if a.root != "" {
			root = a.root
		} else {
			wd, err := os.Getwd()
			if err != nil {
				return a.fail(ExitInternal, err.Error())
			}
			root = wd
		}
	}
	if strings.TrimSpace(*branch) == "" {
		return a.fail(ExitUsage, "init 需要 --integration-branch。引擎不写死分支名")
	}
	path := filepath.Join(root, "lauren.project.json")
	if _, err := os.Stat(path); err == nil {
		return a.fail(ExitUsage, "lauren.project.json 已存在")
	}
	p := Project{
		Schema:       1,
		Environments: []string{"development", "integration", "staging", "production"},
		Defaults: Defaults{
			Environment: *env, ReleaseStage: *release, ArtifactLevel: *level, IntegrationBranch: *branch,
			PromoteThreshold: 2, CheckTimeoutSeconds: defaultCheckTimeoutSeconds, RedGate: "required",
			DeliveryStaleSeconds: defaultDeliveryStaleSeconds,
		},
		Checks: []CheckSpec{}, Requirements: []Requirement{},
	}
	if strings.TrimSpace(*adapter) != "" {
		if err := installAdapter(root, *adapter, &p); err != nil {
			return a.fail(ExitUsage, err.Error())
		}
	}
	if err := p.validate(); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return a.fail(ExitInternal, err.Error())
	}
	_ = os.MkdirAll(runtimeDir(root), 0o755)
	_ = ensureGitignore(root)
	if a.json {
		return a.emit(ExitOK, map[string]any{"ok": true, "command": "init", "config": path, "runtime": runtimeDir(root)})
	}
	fmt.Fprintf(a.out, "已写入 %s\n单项检查默认超时 %d 秒。Red 门禁缺省为 required；不需要时把 defaults.red_gate 写成 off。\n运行状态在 %s，按变更分目录，不进 git。\n", path, p.Defaults.CheckTimeoutSeconds, runtimeDir(root))
	return ExitOK
}

func ensureGitignore(root string) error {
	line := ".lauren/runtime/"
	p := filepath.Join(root, ".gitignore")
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if strings.Contains(string(b), line) {
		return nil
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		if _, err := f.WriteString("\n"); err != nil {
			return err
		}
	}
	_, err = f.WriteString(line + "\n")
	return err
}

func (a *app) cmdChange(args []string) int {
	if len(args) == 0 {
		return a.fail(ExitUsage, "用法：lauren change create|submit|revise|advance|rollback|block|resume|cancel|accept|declare-version|policy|integration|release|problem|report|ac|env|delivery|red|plan|evidence|baseline")
	}
	switch args[0] {
	case "create":
		return a.changeCreate(args[1:])
	case "submit":
		return a.changeSubmit(args[1:])
	case "revise":
		return a.changeRevise(args[1:])
	case "evidence":
		return a.changeEvidence(args[1:])
	case "advance":
		return a.changeAdvance(args[1:])
	case "rollback":
		return a.changeRollback(args[1:])
	case "block":
		return a.changeBlock(args[1:])
	case "resume":
		return a.changeResume(args[1:])
	case "cancel":
		return a.changeCancel(args[1:])
	case "accept":
		return a.changeAccept(args[1:])
	case "declare-version":
		return a.changeVersion(args[1:])
	case "policy":
		return a.changePolicy(args[1:])
	case "integration":
		return a.changeIntegration(args[1:])
	case "release":
		return a.changeRelease(args[1:])
	case "problem":
		return a.changeProblem(args[1:])
	case "report":
		return a.changeReport(args[1:])
	case "ac":
		return a.changeAC(args[1:])
	case "env":
		return a.changeEnv(args[1:])
	case "delivery":
		return a.changeDelivery(args[1:])
	case "red":
		return a.changeRed(args[1:])
	case "baseline":
		return a.changeBaseline(args[1:])
	case "plan":
		return a.changePlan(args[1:])
	case "stage", "pass":
		return a.fail(ExitUsage, "没有直接设置阶段或填写 pass 的命令")
	default:
		return a.fail(ExitUsage, "未知 change 子命令 "+args[0])
	}
}

func (a *app) changeReport(args []string) int {
	if len(args) == 0 || args[0] != "submit" {
		return a.fail(ExitUsage, "用法：lauren change report submit --requirement <id> --file <路径> --source self|declared|external [--ac <AC-ID>...] [--uncovered <AC-ID=原因>...] [--added <场景>...]")
	}
	fs := flag.NewFlagSet("report submit", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	requirement := fs.String("requirement", "", "")
	file := fs.String("file", "", "")
	source := fs.String("source", "", "self、declared 或 external")
	envFlag := fs.String("environment", "", "")
	var acs, uncovered, added listArgs
	fs.Var(&acs, "ac", "本报告逐项验证了的验收条件，可重复")
	fs.Var(&uncovered, "uncovered", "QA 说明未覆盖的验收条件，格式 AC-ID=原因，可重复")
	fs.Var(&added, "added", "QA 自主新增的场景，可重复")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*requirement) == "" || strings.TrimSpace(*file) == "" || !validSourceKind(*source) {
		return a.fail(ExitUsage, "需要 --requirement、--file，以及 --source self|declared|external。来源只是声明")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以提交 QA 报告"), nil
		}
		var req *Requirement
		for i := range proj.Requirements {
			if proj.Requirements[i].ID == *requirement {
				req = &proj.Requirements[i]
				break
			}
		}
		if req == nil {
			return a.fail(ExitUsage, "没有要求 "+*requirement), nil
		}
		spec := findCheck(proj, req.Check)
		if spec == nil {
			return a.fail(ExitUsage, "要求指向不存在的检查"), nil
		}
		rel, err := reportPathOK(proj, *file)
		if err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		env := *envFlag
		if env == "" {
			env = ch.Policy.Environment
		}
		if !envAccepted(*spec, proj, env) {
			return a.fail(ExitUsage, "环境 "+env+" 不被该检查接受"), nil
		}
		if fp.Kind != "ok" {
			return a.fail(ExitGate, fp.Note), nil
		}
		sum, err := fileDigest(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return a.fail(ExitUsage, "无法读取 QA 报告"), nil
		}
		verified, gaps, revisions, err := reportACEntries(*req, acs, uncovered)
		if err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		var scenarios []string
		for _, s := range added {
			if strings.TrimSpace(s) != "" {
				scenarios = append(scenarios, strings.TrimSpace(s))
			}
		}
		ch.Reports = append(ch.Reports, QAReport{
			ID: newID("q-"), Requirement: req.ID, Path: rel, Digest: sum, Environment: env,
			Fingerprint: fp.Hash, SourceKind: *source, SourceVerified: false, At: time.Now().UTC(),
			EvidenceGeneration: ch.EvidenceGeneration, Subject: ch.subjectHash(),
			ACVerified: verified, ACUncovered: gaps, Added: scenarios, ACRevisions: revisions,
		})
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "report", Message: req.ID + " " + rel + " " + *source})
		return ExitOK, a.payload(root, "change report submit", ch, proj, fp)
	})
}

// reportACEntries 校验报告引用的每条 AC 都属于这个要求，记下当时的 AC 修订。
func reportACEntries(req Requirement, acs, uncovered []string) ([]string, []ACGap, map[string]string, error) {
	byID := map[string]AcceptanceCondition{}
	for _, ac := range req.ACs {
		byID[ac.ID] = ac
	}
	revisions := map[string]string{}
	var verified []string
	seen := map[string]bool{}
	for _, raw := range acs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		ac, ok := byID[id]
		if !ok {
			return nil, nil, nil, fmt.Errorf("验收条件 %s 不属于要求 %s", id, req.ID)
		}
		revisions[id] = acRevision(ac)
		if !seen[id] {
			seen[id] = true
			verified = append(verified, id)
		}
	}
	var gaps []ACGap
	for _, raw := range uncovered {
		id, reason, err := parseSkip(raw)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("--uncovered 的格式是 AC-ID=原因")
		}
		ac, ok := byID[id]
		if !ok {
			return nil, nil, nil, fmt.Errorf("验收条件 %s 不属于要求 %s", id, req.ID)
		}
		if seen[id] {
			return nil, nil, nil, fmt.Errorf("验收条件 %s 不能既验证又未覆盖", id)
		}
		seen[id] = true
		revisions[id] = acRevision(ac)
		gaps = append(gaps, ACGap{ID: id, Reason: reason})
	}
	if len(revisions) == 0 {
		revisions = nil
	}
	return verified, gaps, revisions, nil
}

func (a *app) changeAC(args []string) int {
	if len(args) == 0 || args[0] != "waive" {
		return a.fail(ExitUsage, "用法：lauren change ac waive --ac <AC-ID> --reason <原因> --source <来源> --scope <范围>")
	}
	fs := flag.NewFlagSet("ac waive", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	acID := fs.String("ac", "", "")
	reason := fs.String("reason", "", "")
	source := fs.String("source", "", "")
	scope := fs.String("scope", "", "")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*acID) == "" || strings.TrimSpace(*reason) == "" || strings.TrimSpace(*source) == "" || strings.TrimSpace(*scope) == "" {
		return a.fail(ExitUsage, "豁免需要 --ac、--reason、--source 和 --scope，不能默默跳过")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以豁免验收条件"), nil
		}
		_, ac, ok := findAC(proj, *acID)
		if !ok {
			return a.fail(ExitUsage, "没有验收条件 "+*acID), nil
		}
		if fp.Kind != "ok" {
			return a.fail(ExitGate, fp.Note), nil
		}
		ch.ACWaivers = append(ch.ACWaivers, ACWaiver{
			AC: ac.ID, Revision: acRevision(ac), Reason: strings.TrimSpace(*reason),
			Source: strings.TrimSpace(*source), Scope: strings.TrimSpace(*scope),
			Fingerprint: fp.Hash, Generation: ch.EvidenceGeneration, At: time.Now().UTC(),
		})
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "ac-waive", Message: ac.ID + "：" + strings.TrimSpace(*reason)})
		return ExitOK, a.payload(root, "change ac waive", ch, proj, fp)
	})
}

func (a *app) changeEnv(args []string) int {
	if len(args) == 0 || args[0] != "record" {
		return a.fail(ExitUsage, "用法：lauren change env record --file <结构化报告.json> --source self|declared|external")
	}
	fs := flag.NewFlagSet("env record", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	file := fs.String("file", "", "")
	source := fs.String("source", "", "self、declared 或 external")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*file) == "" || !validSourceKind(*source) {
		return a.fail(ExitUsage, "需要 --file 和 --source self|declared|external。来源只是声明，不会被标成已验证")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	rel, err := reportPathOK(proj, *file)
	if err != nil {
		return a.fail(ExitUsage, "结构化报告"+strings.TrimPrefix(err.Error(), "报告"))
	}
	in, err := envReportFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以记录环境验证证据"), nil
		}
		ev, err := validateEnvReport(root, proj, ch, fp, in)
		if err != nil {
			return a.fail(ExitGate, err.Error()), nil
		}
		ev.SourceKind = *source
		ev.SourceVerified = false
		// 先把 fail/pass 链接进问题库，成功后才把证据追加到变更上。
		// 反过来会在问题库写盘失败时留下「变更已带证据、问题库缺记录」的部分状态。
		if err := noteEnvEvidence(root, &proj, ch, ev, fp); err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		ch.EnvEvidence = append(ch.EnvEvidence, ev)
		msg := ev.Scenario + " " + ev.Environment + " " + ev.Result + "（来源声明 " + *source + "，身份未验证）"
		if ev.FixOf != "" {
			msg += "。复验 " + ev.FixOf + " 发现的缺陷"
		}
		ch.History = append(ch.History, Event{At: ev.At, Kind: "env", Message: msg})
		return ExitOK, a.payload(root, "change env record", ch, proj, fp)
	})
}

func (a *app) changeDelivery(args []string) int {
	if len(args) == 0 {
		return a.fail(ExitUsage, "用法：lauren change delivery import|waive")
	}
	switch args[0] {
	case "import":
		return a.deliveryImport(args[1:])
	case "waive":
		return a.deliveryWaive(args[1:])
	default:
		return a.fail(ExitUsage, "未知 delivery 子命令 "+args[0])
	}
}

// deliveryManifestFile 解析导入的交付一致性清单文件。
func deliveryManifestFile(path string) (deliveryInput, error) {
	var in deliveryInput
	b, err := os.ReadFile(path)
	if err != nil {
		return in, err
	}
	if len(b) > 256*1024 {
		return in, fmt.Errorf("交付一致性清单超过 256KB")
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return in, fmt.Errorf("交付一致性清单不是 JSON：%w", err)
	}
	return in, nil
}

// deliveryImport 记录一份外部工具读回的交付状态。Lauren 不执行 merge、
// push、部署或通知；清单的来源只是声明，不会被标成已验证。
func (a *app) deliveryImport(args []string) int {
	fs := flag.NewFlagSet("delivery import", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	file := fs.String("file", "", "")
	source := fs.String("source", "", "self、declared 或 external")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*file) == "" || !validSourceKind(*source) {
		return a.fail(ExitUsage, "需要 --file 和 --source self|declared|external。来源只是声明，不会被标成已验证")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	rel, err := reportPathOK(proj, *file)
	if err != nil {
		return a.fail(ExitUsage, "交付一致性清单"+strings.TrimPrefix(err.Error(), "报告"))
	}
	in, err := deliveryManifestFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以导入交付一致性清单"), nil
		}
		m, err := validateDeliveryManifest(root, rel, proj, ch, fp, in)
		if err != nil {
			return a.fail(ExitGate, err.Error()), nil
		}
		m.SourceKind = *source
		m.SourceVerified = false
		ch.Delivery = append(ch.Delivery, m)
		ch.History = append(ch.History, Event{At: m.ImportedAt, Kind: "delivery-import",
			Message: m.Path + " 候选 " + m.CandidateHead + "（来源声明 " + *source + "，身份未验证）"})
		return ExitOK, a.payload(root, "change delivery import", ch, proj, fp)
	})
}

// deliveryWaive 显式豁免一条未解决的阻断限制。豁免必须有来源、原因和范围，
// 绑当时的候选指纹和 validation generation；任一变化后不再生效。
func (a *app) deliveryWaive(args []string) int {
	fs := flag.NewFlagSet("delivery waive", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	limitation := fs.String("limitation", "", "")
	reason := fs.String("reason", "", "")
	source := fs.String("source", "", "")
	scope := fs.String("scope", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*limitation) == "" || strings.TrimSpace(*reason) == "" || strings.TrimSpace(*source) == "" || strings.TrimSpace(*scope) == "" {
		return a.fail(ExitUsage, "豁免需要 --limitation、--reason、--source 和 --scope，不能默默放行")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以豁免交付限制"), nil
		}
		if fp.Kind != "ok" {
			return a.fail(ExitGate, fp.Note), nil
		}
		m := ch.latestDelivery()
		if m == nil {
			return a.fail(ExitGate, "还没有导入交付一致性清单，没有可豁免的限制"), nil
		}
		var lim *DeliveryLimitation
		for i := range m.Limitations {
			if m.Limitations[i].ID == strings.TrimSpace(*limitation) {
				lim = &m.Limitations[i]
			}
		}
		if lim == nil {
			return a.fail(ExitUsage, "最新清单里没有限制 "+*limitation), nil
		}
		if !lim.Blocking || lim.Resolved {
			return a.fail(ExitGate, "只能豁免未解决的阻断限制。非阻断限制是警告，已解决的限制不再需要豁免"), nil
		}
		w := DeliveryWaiver{
			ID: newID("dw-"), Limitation: lim.ID, Reason: strings.TrimSpace(*reason),
			Source: strings.TrimSpace(*source), Scope: strings.TrimSpace(*scope),
			Fingerprint: fp.Hash, Generation: ch.EvidenceGeneration, At: time.Now().UTC(),
		}
		ch.DeliveryWaivers = append(ch.DeliveryWaivers, w)
		ch.History = append(ch.History, Event{At: w.At, Kind: "delivery-waive", Message: lim.ID + "：" + w.Reason})
		return ExitOK, a.payload(root, "change delivery waive", ch, proj, fp)
	})
}

func (a *app) changeRed(args []string) int {
	if len(args) == 0 || args[0] != "skip" {
		return a.fail(ExitUsage, "用法：lauren change red skip --reason ...")
	}
	fs := flag.NewFlagSet("red skip", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "跳过 Red 门禁需要 --reason")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以跳过 Red 门禁"), nil
		}
		ch.RedSkip = &RedSkip{Reason: strings.TrimSpace(*reason), At: time.Now().UTC()}
		ch.History = append(ch.History, Event{At: ch.RedSkip.At, Kind: "red-skip", Message: ch.RedSkip.Reason})
		return ExitOK, a.payload(root, "change red skip", ch, proj, fp)
	})
}

// changeBaseline 是行为基线的三个子命令：run（记录基线）、compare（候选对照）、
// judge（异因失败的人工判断）。时机与来源由 CLI 从变更阶段与 --ref 推导，
// 没有参数可以事后把记录标成开发前；不 reset、不 checkout 开发者工作区。
func (a *app) changeBaseline(args []string) int {
	if len(args) == 0 {
		return a.fail(ExitUsage, "用法：lauren change baseline run|compare|judge")
	}
	switch args[0] {
	case "run":
		return a.baselineRun(args[1:])
	case "compare":
		return a.baselineCompare(args[1:])
	case "judge":
		return a.baselineJudge(args[1:])
	default:
		return a.fail(ExitUsage, "未知 change baseline 子命令 "+args[0])
	}
}

// baselineTarget 解析 --behavior 指向的行为声明与检查规格。
func (a *app) baselineTarget(ch *Change, proj Project, behaviorID string) (*compatBehavior, *CheckSpec, string) {
	behaviors := ch.compatBehaviors()
	if len(behaviors) == 0 {
		return nil, nil, "方案没有声明 compat.behaviors。在方案产物里声明需要兼容验证的行为"
	}
	b := findBehavior(behaviors, behaviorID)
	if b == nil {
		return nil, nil, "方案 compat.behaviors 里没有行为 " + behaviorID
	}
	spec := lookupCheck(ch.checks(proj), b.Check)
	if spec == nil {
		return nil, nil, "行为 " + behaviorID + " 指向的检查 " + b.Check + " 不在这次变更的计划里"
	}
	return b, spec, ""
}

func (a *app) baselineRun(args []string) int {
	fs := flag.NewFlagSet("baseline run", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	behaviorID := fs.String("behavior", "", "")
	ref := fs.String("ref", "", "对精确旧版本补跑（标为事后对照）")
	source := fs.String("source", "self", "self、declared 或 external")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*behaviorID) == "" {
		return a.fail(ExitUsage, "需要 --behavior")
	}
	switch *source {
	case "self", "declared", "external":
	default:
		return a.fail(ExitUsage, "--source 只能是 self、declared 或 external")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	cid, err := resolveChangeID(root, *id, true)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if err := WithChange(root, cid, func(ch *Change) error {
		ch.syncCatalog(proj)
		return nil
	}); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	ch0, err := readChange(root, cid)
	if err != nil || ch0 == nil {
		return a.fail(ExitUsage, "找不到变更")
	}
	if ch0.Status != StatusActive {
		return a.fail(ExitGate, "只有进行中的变更可以记录行为基线")
	}
	behavior, spec, why := a.baselineTarget(ch0, proj, *behaviorID)
	if why != "" {
		return a.fail(ExitGate, why)
	}
	// provenance 由变更阶段与 --ref 推导：实现前在当前工作区记录
	// preimplementation；进入实现后只能 --ref 对精确旧版本补跑，恒为
	// retrospective。没有参数可以事后把记录标成开发前。
	runDir := root
	provenance := ProvenancePreimplementation
	baselineSHA := ""
	recID := newID("bl-")
	if *ref == "" {
		if ch0.Stage != StageDemand && ch0.Stage != StagePlan {
			return a.fail(ExitGate, "变更已进入「"+ch0.Stage+"」。不带 --ref 的基线只能在实现前（明确需求/制定方案）记录；用 --ref <sha> 对精确旧版本补跑（将标为事后对照）")
		}
		head, err := gitOut(root, "rev-parse", "HEAD")
		if err != nil {
			return a.fail(ExitCheck, "无法解析当前 HEAD，基线必须记录精确版本："+err.Error())
		}
		baselineSHA = strings.TrimSpace(head)
	} else {
		provenance = ProvenanceRetrospective
		sha, err := gitOut(root, "rev-parse", "--verify", *ref+"^{commit}")
		if err != nil {
			return a.fail(ExitCheck, "基线引用 "+*ref+" 无法解析为提交，无法运行的原因已说明，不记为通过")
		}
		baselineSHA = strings.TrimSpace(sha)
		// 隔离检出：不 reset、不 checkout 开发者工作区。
		runDir = filepath.Join(root, ".lauren", "runtime", "baseline-"+recID)
		if out, err := gitBytes(root, "worktree", "add", "--detach", runDir, baselineSHA); err != nil {
			return a.fail(ExitCheck, "无法为基线建隔离检出："+strings.TrimSpace(string(out)))
		}
	}
	cap, logPath, logDigest := runBaselineScript(root, runDir, cid, proj, *spec, behavior.Selector)
	result, note := baselineResultOf(cap)
	fp := fingerprint(root, ch0.projectView(proj))
	rec := BaselineRecord{
		ID: recID, Behavior: behavior.ID, Check: spec.Name, Selector: cap.selector,
		TestDigest: cap.testDigest, Cases: cap.cases, Argv: append([]string{}, spec.Argv...),
		Environment: ch0.Policy.Environment, BaselineSHA: baselineSHA, CandidateHead: fp.Head,
		Provenance: provenance, RecordedStage: ch0.Stage, Result: result, Note: note,
		SourceKind: *source, SourceVerified: false, EvidenceGeneration: ch0.EvidenceGeneration,
		LogPath: logPath, LogDigest: logDigest, At: time.Now().UTC(),
	}
	code := ExitOK
	switch result {
	case BaselineResultError:
		code = ExitCheck
	case BaselineResultEnvBlocked:
		code = ExitBlocked
	}
	err = WithChange(root, cid, func(ch *Change) error {
		ch.Baselines = append(ch.Baselines, rec)
		ch.History = append(ch.History, Event{At: rec.At, Kind: "baseline", Message: "行为 " + rec.Behavior + " 基线 " + rec.Result + "（" + rec.Provenance + " @ " + shortSHA(rec.BaselineSHA) + "）"})
		return nil
	})
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return a.withChange(cid, func(ch *Change, p Project, fp2 Fingerprint) (int, any) {
		return code, a.payload(root, "change baseline run", ch, p, fp2)
	})
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func (a *app) baselineCompare(args []string) int {
	fs := flag.NewFlagSet("baseline compare", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	behaviorID := fs.String("behavior", "", "只对照指定行为，缺省对照全部声明行为")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	cid, err := resolveChangeID(root, *id, true)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if err := WithChange(root, cid, func(ch *Change) error {
		ch.syncCatalog(proj)
		return nil
	}); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	ch0, err := readChange(root, cid)
	if err != nil || ch0 == nil {
		return a.fail(ExitUsage, "找不到变更")
	}
	if ch0.Status != StatusActive {
		return a.fail(ExitGate, "只有进行中的变更可以做行为对照")
	}
	behaviors := ch0.compatBehaviors()
	if len(behaviors) == 0 {
		return a.fail(ExitGate, "方案没有声明 compat.behaviors。在方案产物里声明需要兼容验证的行为")
	}
	var targets []compatBehavior
	if *behaviorID != "" {
		b := findBehavior(behaviors, *behaviorID)
		if b == nil {
			return a.fail(ExitUsage, "方案 compat.behaviors 里没有行为 "+*behaviorID)
		}
		targets = append(targets, *b)
	} else {
		targets = behaviors
	}
	fp := fingerprint(root, ch0.projectView(proj))
	var comparisons []BaselineComparison
	for _, behavior := range targets {
		spec := lookupCheck(ch0.checks(proj), behavior.Check)
		if spec == nil {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 指向的检查 "+behavior.Check+" 不在这次变更的计划里")
		}
		base := ch0.latestBaseline(behavior.ID)
		if base == nil {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 没有基线记录。先 change baseline run --behavior "+behavior.ID)
		}
		if !ch0.baselineUsable(base) {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 的基线已在修订后失效。重新 change baseline run --behavior "+behavior.ID+"，或由所有者用 change evidence reuse 复核复用")
		}
		if !baselineExecuted(base.Result) {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 的基线结果是 "+base.Result+"，不能用于对照。说明原因后重新 change baseline run --behavior "+behavior.ID)
		}
		cap, logPath, logDigest := runBaselineScript(root, root, cid, proj, *spec, behavior.Selector)
		classification, reason := classifyComparison(base, cap)
		comparisons = append(comparisons, BaselineComparison{
			ID: newID("cmp-"), Behavior: behavior.ID, Baseline: base.ID,
			Classification: classification, Reason: reason, Cases: cap.cases,
			Fingerprint: fp.Hash, EvidenceGeneration: ch0.EvidenceGeneration,
			LogPath: logPath, LogDigest: logDigest, At: time.Now().UTC(),
		})
	}
	code := ExitOK
	err = WithChange(root, cid, func(ch *Change) error {
		for _, cmp := range comparisons {
			ch.Comparisons = append(ch.Comparisons, cmp)
			ch.History = append(ch.History, Event{At: cmp.At, Kind: "baseline-compare", Message: "行为 " + cmp.Behavior + " 对照 " + cmp.Classification})
			// 必保行为的阻塞性分类以非零退出码呈现；changed/known_defect 只留记录。
			if behavior := findBehavior(targets, cmp.Behavior); behavior != nil && behavior.Disposition == DispositionMustPreserve {
				switch cmp.Classification {
				case CompareCompatible, CompareHistorical:
				default:
					code = ExitCheck
				}
			}
		}
		return nil
	})
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return a.withChange(cid, func(ch *Change, p Project, fp2 Fingerprint) (int, any) {
		return code, a.payload(root, "change baseline compare", ch, p, fp2)
	})
}

func (a *app) baselineJudge(args []string) int {
	fs := flag.NewFlagSet("baseline judge", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	behaviorID := fs.String("behavior", "", "")
	verdict := fs.String("verdict", "", "目前只支持 historical")
	reason := fs.String("reason", "", "")
	owner := fs.Bool("owner-confirmed", false, "所有者本人确认。agent 不得自行加上这个参数")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*behaviorID) == "" || strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "人工判断需要 --behavior 和 --reason")
	}
	if *verdict != "historical" {
		return a.fail(ExitUsage, "--verdict 目前只支持 historical：把异因失败判为历史问题")
	}
	if !*owner {
		return a.fail(ExitUsage, "人工判断需要 --owner-confirmed。agent 不得自己加上这个参数，要请所有者执行")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以记录人工判断"), nil
		}
		behavior, _, why := a.baselineTarget(ch, proj, *behaviorID)
		if why != "" {
			return a.fail(ExitGate, why), nil
		}
		cmp := ch.latestComparison(behavior.ID)
		if cmp == nil {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 还没有对照结论。先 change baseline compare"), nil
		}
		if cmp.EvidenceGeneration != ch.EvidenceGeneration || cmp.Fingerprint != fp.Hash {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 的对照结论已过期。重新 change baseline compare 后再判断"), nil
		}
		if cmp.Classification != CompareDivergent {
			return a.fail(ExitGate, "行为 "+behavior.ID+" 的对照分类是 "+cmp.Classification+"，只有异因失败（"+CompareDivergent+"）需要人工判断"), nil
		}
		j := BaselineJudgment{
			ID: newID("bj-"), Comparison: cmp.ID, Behavior: behavior.ID, Verdict: *verdict,
			Reason: strings.TrimSpace(*reason), Fingerprint: fp.Hash, Generation: ch.EvidenceGeneration,
			At: time.Now().UTC(),
		}
		ch.BaselineJudgments = append(ch.BaselineJudgments, j)
		ch.History = append(ch.History, Event{At: j.At, Kind: "baseline-judge", Message: "行为 " + j.Behavior + " 异因失败判为 historical：" + j.Reason})
		return ExitOK, a.payload(root, "change baseline judge", ch, proj, fp)
	})
}

func (a *app) withChange(id string, fn func(*Change, Project, Fingerprint) (int, any)) int {
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	id, err = resolveChangeID(root, id, true)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	var fp Fingerprint
	var code int
	var payload any
	err = WithChange(root, id, func(ch *Change) error {
		ch.syncCatalog(proj)
		fp = fingerprint(root, ch.projectView(proj))
		code, payload = fn(ch, proj, fp)
		return nil
	})
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if payload == nil {
		return code
	}
	if a.json {
		return a.emit(code, payload)
	}
	if view, ok := payload.(statusPayload); ok {
		writeHuman(a.out, view)
		return code
	}
	fmt.Fprintln(a.out, payload)
	return code
}

func (a *app) changeCreate(args []string) int {
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	fs.SetOutput(a.err)
	goal := fs.String("goal", "", "变更目标")
	env := fs.String("environment", "", "覆盖 defaults.environment")
	release := fs.String("release-stage", "", "included 或 excluded")
	level := fs.String("artifact-level", "", "standard 或 abbreviated")
	branch := fs.String("integration-branch", "", "覆盖集成分支")
	intent := fs.String("integration-intent", "", "branch 或 not_in_current_iteration")
	var skips skipArgs
	fs.Var(&skips, "skip", "可选检查，格式 名称=理由，可重复")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*goal) == "" {
		return a.fail(ExitUsage, "需要 --goal")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	pol := overlayPolicy(Policy{
		Environment: proj.Defaults.Environment, ReleaseStage: proj.Defaults.ReleaseStage,
		ArtifactLevel: proj.Defaults.ArtifactLevel, IntegrationBranch: proj.Defaults.IntegrationBranch,
		IntegrationIntent: IntentBranch,
	}, *env, *release, *level, *branch, *intent)
	if err := validatePolicy(proj, pol); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	plan, err := proj.freezePlan(skips)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	now := time.Now().UTC()
	created := Change{
		ID: newID("c-"), Goal: *goal, Stage: StageDemand, Status: StatusActive, Policy: pol,
		Plan: plan, CatalogHash: catalogHash(projectWithPlan(proj, plan)), CreatedAt: now,
		History: []Event{{At: now, Kind: "create", Message: *goal}},
	}
	if err := createChange(root, &created); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	// 创建相似变更时检索公共问题库，呈现相关历史问题和可选的验收场景。
	// 这是提示，不是门禁；scope=change 的问题不进入检索。
	libs, lerr := loadLibrary(root)
	if lerr != nil {
		return a.fail(ExitInternal, lerr.Error())
	}
	related := problemInfoViews(relatedProblems(libs, *goal))
	if a.json {
		m := map[string]any{"ok": true, "command": "change create", "id": created.ID, "stage": created.Stage, "policy": created.Policy}
		if len(related) > 0 {
			m["related_problems"] = related
		}
		return a.emit(ExitOK, m)
	}
	fmt.Fprintf(a.out, "变更 %s\n阶段: %s\n环境: %s\n发布阶段: %s\n产物级别: %s\n集成: %s %s\n",
		created.ID, created.Stage, pol.Environment, pol.ReleaseStage, pol.ArtifactLevel, pol.IntegrationIntent, pol.IntegrationBranch)
	if len(related) > 0 {
		fmt.Fprintln(a.out, "相关历史问题（提示性，不是门禁）:")
		for _, v := range related {
			fmt.Fprintf(a.out, "  %s %s 次数=%d 逃逸点=%s\n", v.ID, v.Title, v.Count, v.EscapePoint)
			for _, imp := range v.Improvements {
				fmt.Fprintf(a.out, "    可选改进: %s %s 已验证=%t\n", imp.Kind, imp.Target, imp.Verified)
			}
		}
	}
	return ExitOK
}

func (a *app) changePlan(args []string) int {
	if len(args) == 0 {
		return a.fail(ExitUsage, "用法：lauren change plan skip|include|propose|confirm")
	}
	switch args[0] {
	case "skip", "include":
		return a.planEdit(args[0], args[1:])
	case "propose":
		return a.planPropose(args[1:])
	case "confirm":
		return a.planConfirm(args[1:])
	default:
		return a.fail(ExitUsage, "未知 plan 子命令 "+args[0])
	}
}

func (a *app) planEdit(kind string, args []string) int {
	fs := flag.NewFlagSet("plan "+kind, flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	name := fs.String("name", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*name) == "" || (kind == "skip" && strings.TrimSpace(*reason) == "") {
		return a.fail(ExitUsage, "需要 --name；跳过还需要 --reason")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive || ch.Plan == nil {
			return a.fail(ExitGate, "没有可修改的冻结计划"), nil
		}
		if ch.planLocked() {
			return a.fail(ExitGate, "过了明确需求，不能直接改计划。先 change plan propose，再由所有者 change plan confirm --owner-confirmed"), nil
		}
		next := ch.Plan.clone()
		var err error
		if kind == "skip" {
			err = next.skip(*name, *reason)
		} else {
			err = next.include(*name)
		}
		if err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		ch.Plan = next
		ch.invalidateEvidence()
		ch.CatalogHash = catalogHash(ch.projectView(proj))
		ch.notePlan(time.Now().UTC(), kind+" "+*name)
		return ExitOK, a.payload(root, "change plan "+kind, ch, proj, fp)
	})
}

func (a *app) planPropose(args []string) int {
	fs := flag.NewFlagSet("plan propose", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	var skips skipArgs
	var includes includeArgs
	fs.Var(&skips, "skip", "名称=理由")
	fs.Var(&includes, "include", "授权检查名称")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if len(skips) == 0 && len(includes) == 0 {
		return a.fail(ExitUsage, "propose 需要 --skip 或 --include")
	}
	var parsed []SkippedCheck
	for _, raw := range skips {
		name, reason, err := parseSkip(raw)
		if err != nil {
			return a.fail(ExitUsage, err.Error())
		}
		parsed = append(parsed, SkippedCheck{Name: name, Reason: reason})
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive || ch.Plan == nil {
			return a.fail(ExitGate, "没有可修改的冻结计划"), nil
		}
		if !ch.planLocked() {
			return a.fail(ExitGate, "明确需求阶段可以直接 change plan skip 或 include"), nil
		}
		trial := ch.Plan.clone()
		prop := PlanProposal{Skip: parsed, Include: includes, At: time.Now().UTC()}
		if err := trial.apply(prop); err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		ch.PlanPending = &prop
		ch.notePlan(prop.At, "提出计划变更，等待所有者确认")
		return ExitOK, a.payload(root, "change plan propose", ch, proj, fp)
	})
}

func (a *app) planConfirm(args []string) int {
	fs := flag.NewFlagSet("plan confirm", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	owner := fs.Bool("owner-confirmed", false, "所有者本人确认。agent 不得自行加上这个参数")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if !*owner {
		return a.fail(ExitUsage, "确认计划变更需要 --owner-confirmed。agent 不得自己加上这个参数，要请所有者执行")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.PlanPending == nil || ch.Plan == nil {
			return a.fail(ExitGate, "没有待确认的计划变更"), nil
		}
		next := ch.Plan.clone()
		if err := next.apply(*ch.PlanPending); err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		ch.Plan = next
		ch.PlanPending = nil
		ch.invalidateEvidence()
		ch.CatalogHash = catalogHash(ch.projectView(proj))
		ch.notePlan(time.Now().UTC(), "所有者确认了计划变更，相关证据作废")
		return ExitOK, a.payload(root, "change plan confirm", ch, proj, fp)
	})
}

func (a *app) changeSubmit(args []string) int {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	stage := fs.String("stage", "", "")
	art := fs.String("artifact", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *art == "" {
		return a.fail(ExitUsage, "需要 --artifact")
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
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		st := *stage
		if st == "" {
			st = ch.Stage
		}
		if stageIndex(st) < 0 {
			return a.fail(ExitUsage, "未知阶段 "+st), nil
		}
		if stageIndex(st) > stageIndex(ch.Stage) {
			return a.fail(ExitGate, "不能提交还没走到的阶段"), nil
		}
		if (st == StageDemand || st == StagePlan) && ch.artifact(st) != nil && stageIndex(st) < stageIndex(ch.Stage) {
			return a.fail(ExitGate, "「"+st+"」已经走过，直接重交会绕过修订记录。用 change revise 显式修订，记录原因、触发问题、影响策略和证据处置"), nil
		}
		if err := validateArtifact(st, ch.Policy.ArtifactLevel, m); err != nil {
			return a.fail(ExitGate, err.Error()), nil
		}
		if st == StagePlan {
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
		revised := st != ch.Stage || ch.artifact(st) != nil
		ch.addArtifact(st, canon)
		// 方案冻结：记录候选基线，供 design.scope 对照后续已提交与未提交的变化。
		// 重交方案按新 scope 重新冻结：只豁免匹配新 scope 的未提交改动。
		if st == StagePlan && designReviewEnabled(proj) {
			ch.ScopeBaseline = refreezeScopeBaseline(root, proj, ch.ScopeBaseline, designScopeFromBody(m))
		}
		if revised {
			ch.invalidateEvidence()
			ch.Stage = st
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "revise", Message: "修正「" + st + "」，下游结论和证据失效"})
		} else {
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "submit", Message: st})
		}
		return ExitOK, a.payload(root, "change submit", ch, proj, fp)
	})
}

func (a *app) changeAdvance(args []string) int {
	id := flagID(a.err, args)
	if id.err != nil {
		return ExitUsage
	}
	root, _ := a.projectRoot()
	return a.withChange(id.id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Stage == StageRetro {
			if _, err := promoteDue(root, &proj, ch); err != nil {
				return a.fail(ExitGate, err.Error()), nil
			}
		}
		libs, lerr := loadLibrary(root)
		if lerr != nil {
			return a.fail(ExitInternal, lerr.Error()), nil
		}
		next, bad := ch.gate(root, proj, fp, libs)
		if len(bad) > 0 {
			return a.fail(ExitGate, strings.Join(bad, "；")), nil
		}
		if next == StageRelease {
			if wt, oid, ok := findSharedHold(root); ok && oid != ch.ID {
				return a.fail(ExitGate, fmt.Sprintf("共享 staging/production 正被 %s 的变更 %s 占用。其他流程可以继续开发和验收", wt, oid)), nil
			}
			ch.ReleaseHold = &ReleaseHold{Active: true, At: time.Now().UTC()}
		}
		if next == StageRetro && ch.Stage == StageRelease && ch.ReleaseHold != nil {
			ch.ReleaseHold.Active = false
		}
		if next == StatusClosed {
			ch.Status = StatusClosed
			if ch.ReleaseHold != nil {
				ch.ReleaseHold.Active = false
			}
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "close", Message: "复盘完成，正常关闭"})
		} else {
			prev := ch.Stage
			ch.Stage = next
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "advance", Message: prev + " -> " + next})
		}
		return ExitOK, a.payload(root, "change advance", ch, proj, fp)
	})
}

func (a *app) changeRollback(args []string) int {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	to := fs.String("to", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *to == "" || strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "回退需要 --to 和 --reason")
	}
	if stageIndex(*to) < 0 {
		return a.fail(ExitUsage, "未知阶段")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以回退"), nil
		}
		if stageIndex(*to) >= stageIndex(ch.Stage) {
			return a.fail(ExitGate, "只能退回更早的阶段"), nil
		}
		ch.Stage = *to
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "rollback", Message: *reason + " -> " + *to})
		return ExitOK, a.payload(root, "change rollback", ch, proj, fp)
	})
}

func (a *app) changeBlock(args []string) int {
	fs := flag.NewFlagSet("block", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "阻塞需要 --reason")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "当前状态不能阻塞"), nil
		}
		ch.Status = StatusBlocked
		ch.Block = &BlockInfo{Reason: *reason, At: time.Now().UTC()}
		ch.History = append(ch.History, Event{At: ch.Block.At, Kind: "block", Message: *reason})
		return ExitOK, a.payload(root, "change block", ch, proj, fp)
	})
}

func (a *app) changeResume(args []string) int {
	id := flagID(a.err, args)
	if id.err != nil {
		return ExitUsage
	}
	root, _ := a.projectRoot()
	return a.withChange(id.id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusBlocked {
			return a.fail(ExitGate, "变更没有处于阻塞"), nil
		}
		ch.Status = StatusActive
		ch.Block = nil
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "resume", Message: "恢复"})
		return ExitOK, a.payload(root, "change resume", ch, proj, fp)
	})
}

func (a *app) changeCancel(args []string) int {
	fs := flag.NewFlagSet("cancel", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "取消需要 --reason")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status == StatusClosed || ch.Status == StatusCancel {
			return a.fail(ExitGate, "变更已经结束"), nil
		}
		ch.Status = StatusCancel
		msg := *reason
		if ch.ReleaseHold != nil && ch.ReleaseHold.Active {
			msg += "。共享环境占用还在，没有自动撤回部署。人处理完后执行 change release clear"
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "cancel", Message: msg})
		return ExitOK, a.payload(root, "change cancel", ch, proj, fp)
	})
}

func (a *app) changeAccept(args []string) int {
	fs := flag.NewFlagSet("accept", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	what := fs.String("what", "", "delivery 或 release")
	source := fs.String("source", "", "human、other-session 或 external")
	reason := fs.String("reason", "", "")
	scope := fs.String("scope", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *what != "delivery" && *what != "release" {
		return a.fail(ExitUsage, "--what 只能是 delivery 或 release")
	}
	switch *source {
	case "human", "other-session", "external":
	default:
		return a.fail(ExitUsage, "接受来源只能是 human、other-session 或 external。自验不能改名为独立验收。本地 CLI 不认证人类身份。")
	}
	if strings.TrimSpace(*reason) == "" || strings.TrimSpace(*scope) == "" {
		return a.fail(ExitUsage, "接受需要 --reason 和 --scope")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		acc := Accept{What: *what, Source: *source, Reason: *reason, Scope: *scope, At: time.Now().UTC()}
		if *what == "delivery" {
			if fp.Kind != "ok" {
				return a.fail(ExitGate, fp.Note), nil
			}
			// 高风险验收条件没有有效行为证据或独立 QA 时，不能显式接受交付。
			// 豁免必须先用 change ac waive 记下原因、来源和范围。
			var refused []string
			for _, s := range ch.evaluateACs(root, proj, fp) {
				if !s.Req.Required || s.AC.priority() != ACPriorityHigh {
					continue
				}
				if s.State != ACStateVerified && s.State != ACStateWaived {
					refused = append(refused, s.AC.ID)
				}
			}
			if len(refused) > 0 {
				return a.fail(ExitGate, "高风险验收条件 "+strings.Join(refused, "、")+" 缺行为证据或独立 QA，不能显式接受交付。补齐证据，或 change ac waive 记录豁免"), nil
			}
			// 交付一致性：已导入清单时，候选不一致、读回过期或未豁免的阻断限制
			// 不能显式接受交付；问题按对象点名，指出需要刷新的具体对象。
			if bad := ch.deliveryGate(root, proj, fp, time.Now().UTC()); len(bad) > 0 {
				return a.fail(ExitGate, "交付一致性检查未通过："+strings.Join(bad, "；")), nil
			}
			acc.BindKind = BindWorktree
			acc.Fingerprint = fp.Hash
		} else {
			if !ch.mergedNow() {
				return a.fail(ExitGate, "发布声明要绑到已记录且未撤回的集成 SHA"), nil
			}
			acc.BindKind = BindIntegration
			acc.Fingerprint = ch.Merge.SHA
		}
		ch.Accepts = append(ch.Accepts, acc)
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "accept", Message: *what + " 来源 " + *source})
		return ExitOK, a.payload(root, "change accept", ch, proj, fp)
	})
}

func (a *app) changeVersion(args []string) int {
	fs := flag.NewFlagSet("declare-version", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	ver := fs.String("version", "", "")
	source := fs.String("source", "declaration", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *ver == "" {
		return a.fail(ExitUsage, "需要 --version")
	}
	if *source != "declaration" {
		return a.fail(ExitUsage, "手填版本只能是 declaration。工具读回只能来自 release_readback 检查。")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		ch.DeclaredVersion = &VersionFact{Value: *ver, Source: "declaration", At: time.Now().UTC()}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "declare-version", Message: *ver})
		return ExitOK, a.payload(root, "change declare-version", ch, proj, fp)
	})
}

func (a *app) changePolicy(args []string) int {
	if len(args) == 0 || args[0] != "set" {
		return a.fail(ExitUsage, "用法：lauren change policy set --reason ...")
	}
	fs := flag.NewFlagSet("policy set", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	env := fs.String("environment", "", "")
	release := fs.String("release-stage", "", "")
	level := fs.String("artifact-level", "", "")
	branch := fs.String("integration-branch", "", "")
	intent := fs.String("integration-intent", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "修订 policy 需要 --reason")
	}
	if *env == "" && *release == "" && *level == "" && *branch == "" && *intent == "" {
		return a.fail(ExitUsage, "没有要改的 policy 字段")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		next := overlayPolicy(ch.Policy, *env, *release, *level, *branch, *intent)
		if err := validatePolicy(proj, next); err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		targetChanged := ch.Policy.IntegrationIntent != next.IntegrationIntent || ch.Policy.IntegrationBranch != next.IntegrationBranch
		if targetChanged && ch.Merge != nil && !ch.Merge.Withdrawn {
			return a.fail(ExitGate, fmt.Sprintf("已合入 %s %s，尚未撤回。请先 change integration withdraw，不能只改记录", ch.Merge.Branch, ch.Merge.SHA)), nil
		}
		if ch.Policy.Environment != next.Environment || ch.Policy.ReleaseStage != next.ReleaseStage {
			ch.voidConclusions()
		}
		ch.Policy = next
		if gap := ch.earliestArtifactGap(); gap != "" && stageIndex(gap) < stageIndex(ch.Stage) {
			ch.Stage = gap
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "policy", Message: "artifact_level 变了，已提交的「" + gap + "」不符合新规则"})
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "policy", Message: *reason})
		return ExitOK, a.payload(root, "change policy set", ch, proj, fp)
	})
}

func (a *app) changeIntegration(args []string) int {
	if len(args) == 0 {
		return a.fail(ExitUsage, "用法：lauren change integration record|withdraw")
	}
	switch args[0] {
	case "record":
		return a.integrationRecord(args[1:])
	case "withdraw":
		return a.integrationWithdraw(args[1:])
	default:
		return a.fail(ExitUsage, "未知 integration 子命令")
	}
}

func (a *app) integrationRecord(args []string) int {
	fs := flag.NewFlagSet("integration record", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	sha := fs.String("sha", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if !isSHA(*sha) || strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "需要 --sha 和 --reason。不会自动 merge 或 push")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Policy.IntegrationIntent != IntentBranch {
			return a.fail(ExitGate, "本次流程暂不纳入当前迭代，不能记录合入共享集成分支"), nil
		}
		if ch.Merge != nil && !ch.Merge.Withdrawn {
			return a.fail(ExitGate, "已有未撤回的集成记录 "+ch.Merge.SHA), nil
		}
		ch.Merge = &MergeRecord{Branch: ch.Policy.IntegrationBranch, SHA: *sha, At: time.Now().UTC(), Reason: *reason}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "integrate", Message: ch.Policy.IntegrationBranch + " " + *sha})
		return ExitOK, a.payload(root, "change integration record", ch, proj, fp)
	})
}

func (a *app) integrationWithdraw(args []string) int {
	fs := flag.NewFlagSet("integration withdraw", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "撤回需要 --reason。不会自动改 git 历史")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Merge == nil || ch.Merge.Withdrawn {
			return a.fail(ExitGate, "没有可撤回的集成记录"), nil
		}
		sha := ch.Merge.SHA
		ch.Merge.Withdrawn = true
		for i := range ch.Accepts {
			if ch.Accepts[i].BindKind == BindIntegration && ch.Accepts[i].Fingerprint == sha {
				ch.Accepts[i].Voided = true
			}
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "withdraw", Message: *reason + " " + sha})
		return ExitOK, a.payload(root, "change integration withdraw", ch, proj, fp)
	})
}

func (a *app) changeRelease(args []string) int {
	if len(args) == 0 || args[0] != "clear" {
		return a.fail(ExitUsage, "用法：lauren change release clear --reason ...")
	}
	fs := flag.NewFlagSet("release clear", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "释放共享环境占用需要 --reason")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.ReleaseHold == nil || !ch.ReleaseHold.Active {
			return a.fail(ExitGate, "没有占用共享环境"), nil
		}
		ch.ReleaseHold.Active = false
		ch.ReleaseHold.Note = *reason
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "release-clear", Message: *reason})
		return ExitOK, a.payload(root, "change release clear", ch, proj, fp)
	})
}

func overlayPolicy(base Policy, env, release, level, branch, intent string) Policy {
	if env != "" {
		base.Environment = env
	}
	if release != "" {
		base.ReleaseStage = release
	}
	if level != "" {
		base.ArtifactLevel = level
	}
	if intent != "" {
		base.IntegrationIntent = intent
	}
	if branch != "" {
		base.IntegrationBranch = branch
		if base.IntegrationIntent == "" {
			base.IntegrationIntent = IntentBranch
		}
	}
	if base.IntegrationIntent == IntentNotCurrent {
		base.IntegrationBranch = ""
	}
	return base
}

func isSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func (a *app) changeProblem(args []string) int {
	if len(args) == 0 {
		return a.fail(ExitUsage, "用法：lauren change problem add|analyze|dispose|verify|improve|apply")
	}
	switch args[0] {
	case "add":
		return a.problemAdd(args[1:])
	case "analyze":
		return a.problemAnalyze(args[1:])
	case "dispose":
		return a.problemDispose(args[1:])
	case "verify":
		return a.problemVerify(args[1:])
	case "improve":
		return a.problemImprove(args[1:])
	case "apply":
		return a.problemApply(args[1:])
	default:
		return a.fail(ExitUsage, "未知 problem 子命令")
	}
}

func (a *app) problemAdd(args []string) int {
	fs := flag.NewFlagSet("problem add", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	title := fs.String("title", "", "")
	summary := fs.String("summary", "", "")
	layer := fs.String("layer", "", "")
	symptom := fs.String("symptom", "", "")
	repro := fs.String("repro", "", "")
	expected := fs.String("expected", "", "")
	actual := fs.String("actual", "", "")
	detail := fs.String("detail", "", "")
	note := fs.String("note", "", "")
	target := fs.String("target-check", "", "")
	disp := fs.String("disposition", "", "")
	reason := fs.String("reason", "", "")
	defense := fs.String("defense", "", "")
	scope := fs.String("scope", "project", "")
	rootCause := fs.String("root-cause", "", "技术根因")
	escape := fs.String("escape", "", "流程逃逸点分类")
	escapeWhy := fs.String("escape-why", "", "为什么现有检查没有发现")
	source := fs.String("source", "", "发现来源，如 cluster_qa")
	report := fs.String("report", "", "原始报告引用")
	var acs listArgs
	fs.Var(&acs, "ac", "关联的验收条件 AC-ID，可重复")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *title == "" {
		*title = *summary
	}
	if *title == "" {
		return a.fail(ExitUsage, "问题需要 --title")
	}
	switch *disp {
	case "", "implemented", "later", "rejected":
	default:
		return a.fail(ExitUsage, "--disposition 只能是 implemented、later、rejected，或先留空")
	}
	if *disp != "" && *reason == "" {
		return a.fail(ExitUsage, "写了处置去向就需要 --reason")
	}
	if *scope != "project" && *scope != "change" {
		return a.fail(ExitUsage, "适用范围只能是 project 或 change，不会自动变成全局规则")
	}
	if err := validateEscapeFields(*rootCause, *escape, *escapeWhy); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Stage != StageRetro {
			return a.fail(ExitGate, "记录问题是复盘与改进的内容"), nil
		}
		for _, ac := range acs {
			if _, _, ok := findAC(proj, strings.TrimSpace(ac)); !ok {
				return a.fail(ExitUsage, "没有验收条件 "+ac), nil
			}
		}
		pb, promoted, err := recordProblem(root, &proj, ch, problemInput{
			Title: *title, Layer: *layer, Symptom: *symptom, Repro: *repro, Expected: *expected, Actual: *actual,
			Detail: *detail, Defense: *defense, TargetCheck: *target, Scope: *scope, Note: *note,
			Disposition: *disp, Reason: *reason,
			RootCause: *rootCause, Escape: *escape, EscapeWhy: *escapeWhy, Source: *source, Report: *report,
			ACs: acs,
		}, fp, true)
		if err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		if promoted {
			ch.invalidateEvidence()
			ch.CatalogHash = catalogHash(ch.projectView(proj))
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "problem", Message: pb.ID + " count=" + fmt.Sprint(pb.Count)})
		return ExitOK, a.payload(root, "change problem add", ch, proj, fp)
	})
}

// problemAnalyze 记录技术根因、流程逃逸点和“为什么现有检查没有发现”。
// 没有这段分析的复盘不能关闭。
func (a *app) problemAnalyze(args []string) int {
	fs := flag.NewFlagSet("problem analyze", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	pid := fs.String("problem", "", "")
	rootCause := fs.String("root-cause", "", "技术根因")
	escape := fs.String("escape", "", "流程逃逸点分类")
	escapeWhy := fs.String("escape-why", "", "为什么现有检查没有发现")
	source := fs.String("source", "", "发现来源")
	report := fs.String("report", "", "原始报告引用")
	var acs listArgs
	fs.Var(&acs, "ac", "关联的验收条件 AC-ID，可重复")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *pid == "" {
		return a.fail(ExitUsage, "需要 --problem")
	}
	if err := validateEscapeFields(*rootCause, *escape, *escapeWhy); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if strings.TrimSpace(*rootCause) == "" {
		return a.fail(ExitUsage, "分析需要 --root-cause、--escape 和 --escape-why")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Stage != StageRetro {
			return a.fail(ExitGate, "逃逸点分析是复盘与改进的内容"), nil
		}
		for _, ac := range acs {
			if _, _, ok := findAC(proj, strings.TrimSpace(ac)); !ok {
				return a.fail(ExitUsage, "没有验收条件 "+ac), nil
			}
		}
		libs, err := loadLibrary(root)
		if err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		var pb *LibraryProblem
		for _, item := range libs {
			if item.ID == *pid {
				pb = item
			}
		}
		if pb == nil {
			return a.fail(ExitUsage, "找不到问题"), nil
		}
		if err := analyzeProblem(root, pb, problemInput{
			RootCause: *rootCause, Escape: *escape, EscapeWhy: *escapeWhy,
			Source: *source, Report: *report, ACs: acs,
		}); err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "analyze", Message: pb.ID + " " + pb.EscapePoint})
		return ExitOK, a.payload(root, "change problem analyze", ch, proj, fp)
	})
}

func (a *app) problemDispose(args []string) int {
	fs := flag.NewFlagSet("problem dispose", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	pid := fs.String("problem", "", "")
	disp := fs.String("disposition", "", "")
	reason := fs.String("reason", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	switch *disp {
	case "implemented", "later", "rejected":
	default:
		return a.fail(ExitUsage, "--disposition 只能是 implemented、later 或 rejected")
	}
	if *pid == "" || strings.TrimSpace(*reason) == "" {
		return a.fail(ExitUsage, "需要 --problem、--disposition 和 --reason")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Stage != StageRetro {
			return a.fail(ExitGate, "处置问题是复盘与改进的内容"), nil
		}
		libs, err := loadLibrary(root)
		if err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		for _, pb := range libs {
			if pb.ID != *pid {
				continue
			}
			pb.Disposition = *disp
			pb.Reason = *reason
			if *disp == "rejected" {
				pb.Status = "rejected"
			}
			if err := saveLibraryProblem(root, pb); err != nil {
				return a.fail(ExitInternal, err.Error()), nil
			}
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "dispose", Message: *pid + " " + *disp})
			return ExitOK, a.payload(root, "change problem dispose", ch, proj, fp)
		}
		return a.fail(ExitUsage, "找不到问题"), nil
	})
}

func (a *app) problemVerify(args []string) int {
	fs := flag.NewFlagSet("problem verify", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	pid := fs.String("problem", "", "")
	check := fs.String("check", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *pid == "" || *check == "" {
		return a.fail(ExitUsage, "需要 --problem 和 --check")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		libs, err := loadLibrary(root)
		if err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		var pb *LibraryProblem
		for _, item := range libs {
			if item.ID == *pid {
				pb = item
			}
		}
		if pb == nil {
			return a.fail(ExitUsage, "找不到问题"), nil
		}
		failRun, passRun := ch.scanFailPass(*check, fp)
		if failRun == nil || passRun == nil {
			return a.fail(ExitGate, "没有同一检查的旧失败和新通过记录，不能标成已验证修复"), nil
		}
		pb.FailRun = failRun.ID
		pb.PassRun = passRun.ID
		pb.VerifiedFixed = true
		markCheckImprovements(pb, *check, failRun, passRun)
		if err := saveLibraryProblem(root, pb); err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "verify", Message: pb.ID + " " + *check})
		return ExitOK, a.payload(root, "change problem verify", ch, proj, fp)
	})
}

// problemImprove 把可复用经验登记为项目资产。kind=check 是确定性门禁，
// 目标必须是已有检查；其余是提示类改进，不宣称具有强制力。
func (a *app) problemImprove(args []string) int {
	fs := flag.NewFlagSet("problem improve", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	pid := fs.String("problem", "", "")
	kind := fs.String("kind", "", "check、ac_template、qa_checklist、test_pattern、risk_question 或 skill_hint")
	target := fs.String("target", "", "已有检查名或模板名")
	note := fs.String("note", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *pid == "" || strings.TrimSpace(*kind) == "" || strings.TrimSpace(*target) == "" {
		return a.fail(ExitUsage, "需要 --problem、--kind 和 --target")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Stage != StageRetro {
			return a.fail(ExitGate, "登记改进资产是复盘与改进的内容"), nil
		}
		libs, err := loadLibrary(root)
		if err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		var pb *LibraryProblem
		for _, item := range libs {
			if item.ID == *pid {
				pb = item
			}
		}
		if pb == nil {
			return a.fail(ExitUsage, "找不到问题"), nil
		}
		imp, err := addImprovement(root, &proj, ch, pb, *kind, *target, *note, fp)
		if err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		msg := imp.ID + " " + imp.Kind + " " + imp.Target
		if imp.Enforced {
			msg += "（确定性门禁）"
			if imp.Verified {
				msg += "，已有对旧缺陷失败、对修复候选通过的证据"
			} else {
				msg += "，还要用 change problem verify 证明它能挡住旧失败"
			}
		} else {
			msg += "（提示类改进，不具强制力；被后续变更应用才算验证）"
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "improve", Message: pb.ID + " " + msg})
		return ExitOK, a.payload(root, "change problem improve", ch, proj, fp)
	})
}

// problemApply 记录后续变更应用了一条改进。提示类改进靠后续应用验证；
// 登记改进的变更不能自证。
func (a *app) problemApply(args []string) int {
	fs := flag.NewFlagSet("problem apply", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	pid := fs.String("problem", "", "")
	impID := fs.String("improvement", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *pid == "" || strings.TrimSpace(*impID) == "" {
		return a.fail(ExitUsage, "需要 --problem 和 --improvement")
	}
	root, _ := a.projectRoot()
	return a.withChange(*id, func(ch *Change, proj Project, fp Fingerprint) (int, any) {
		if ch.Status != StatusActive {
			return a.fail(ExitGate, "只有进行中的变更可以应用改进"), nil
		}
		libs, err := loadLibrary(root)
		if err != nil {
			return a.fail(ExitInternal, err.Error()), nil
		}
		var pb *LibraryProblem
		for _, item := range libs {
			if item.ID == *pid {
				pb = item
			}
		}
		if pb == nil {
			return a.fail(ExitUsage, "找不到问题"), nil
		}
		imp, err := applyImprovement(root, ch, pb, *impID)
		if err != nil {
			return a.fail(ExitUsage, err.Error()), nil
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "apply", Message: pb.ID + " " + imp.ID + " " + imp.Target})
		return ExitOK, a.payload(root, "change problem apply", ch, proj, fp)
	})
}

// problemInfoView 是跨变更的问题库视图：出现次数、关联变更、晋升和验证
// 状态分别记录，改进资产带强制力区分。
type problemInfoView struct {
	ID                  string            `json:"id"`
	Title               string            `json:"title"`
	Layer               string            `json:"layer"`
	Symptom             string            `json:"symptom"`
	Status              string            `json:"status"`
	Scope               string            `json:"scope"`
	Count               int               `json:"count"`
	Changes             []string          `json:"changes,omitempty"`
	Disposition         string            `json:"disposition,omitempty"`
	RootCause           string            `json:"root_cause,omitempty"`
	EscapePoint         string            `json:"escape_point,omitempty"`
	EscapeWhy           string            `json:"escape_why,omitempty"`
	Source              string            `json:"source,omitempty"`
	Report              string            `json:"report,omitempty"`
	VerifiedFixed       bool              `json:"verified_fixed"`
	PromotedCheck       string            `json:"promoted_check,omitempty"`
	PromotedRequirement string            `json:"promoted_requirement,omitempty"`
	FailRun             string            `json:"fail_run,omitempty"`
	PassRun             string            `json:"pass_run,omitempty"`
	Improvements        []improvementView `json:"improvements,omitempty"`
}

type improvementView struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Target    string   `json:"target"`
	Note      string   `json:"note,omitempty"`
	Enforced  bool     `json:"enforced"`
	Verified  bool     `json:"verified"`
	VerifyHow string   `json:"verify_how,omitempty"`
	AppliedTo []string `json:"applied_to,omitempty"`
}

func improvementViews(imps []Improvement) []improvementView {
	var out []improvementView
	for _, imp := range imps {
		out = append(out, improvementView{
			ID: imp.ID, Kind: imp.Kind, Target: imp.Target, Note: imp.Note,
			Enforced: imp.Enforced, Verified: imp.Verified, VerifyHow: imp.VerifyHow,
			AppliedTo: imp.AppliedTo,
		})
	}
	return out
}

func problemInfoViews(libs []*LibraryProblem) []problemInfoView {
	var out []problemInfoView
	for _, pb := range libs {
		var changes []string
		for _, oc := range pb.Occurrences {
			if !containsStr(changes, oc.ChangeID) {
				changes = append(changes, oc.ChangeID)
			}
		}
		out = append(out, problemInfoView{
			ID: pb.ID, Title: pb.Title, Layer: pb.Layer, Symptom: pb.Symptom,
			Status: pb.Status, Scope: pb.Scope, Count: pb.Count, Changes: changes,
			Disposition: pb.Disposition, RootCause: pb.RootCause, EscapePoint: pb.EscapePoint,
			EscapeWhy: pb.EscapeWhy, Source: pb.Source, Report: pb.Report,
			VerifiedFixed: pb.VerifiedFixed, PromotedCheck: pb.PromotedCheck,
			PromotedRequirement: pb.PromotedRequirement, FailRun: pb.FailRun, PassRun: pb.PassRun,
			Improvements: improvementViews(pb.Improvements),
		})
	}
	return out
}

// cmdProblems 是只读的问题库检索。list 列出全部（包括 change 范围）；
// search 只检索 project 范围的问题，供创建相似变更时参考。
func (a *app) cmdProblems(args []string) int {
	if len(args) == 0 || (args[0] != "list" && args[0] != "search") {
		return a.fail(ExitUsage, "用法：lauren problems list | problems search <关键词...>")
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	libs, err := loadLibrary(root)
	if err != nil {
		return a.fail(ExitInternal, err.Error())
	}
	var matched []*LibraryProblem
	if args[0] == "list" {
		matched = libs
	} else {
		query := strings.Join(args[1:], " ")
		if strings.TrimSpace(query) == "" {
			return a.fail(ExitUsage, "problems search 需要关键词")
		}
		matched = searchProblems(libs, query)
	}
	views := problemInfoViews(matched)
	if views == nil {
		views = []problemInfoView{}
	}
	if a.json {
		return a.emit(ExitOK, map[string]any{"ok": true, "command": "problems " + args[0], "problems": views})
	}
	if len(views) == 0 {
		fmt.Fprintln(a.out, "没有匹配的问题")
		return ExitOK
	}
	for _, v := range views {
		fmt.Fprintf(a.out, "%s %s 次数=%d 状态=%s 范围=%s 已验证修复=%t\n", v.ID, v.Title, v.Count, v.Status, v.Scope, v.VerifiedFixed)
		if v.EscapePoint != "" {
			fmt.Fprintf(a.out, "  逃逸点: %s（%s）\n", v.EscapePoint, v.EscapeWhy)
		}
		for _, imp := range v.Improvements {
			kind := "提示类，不具强制力"
			if imp.Enforced {
				kind = "确定性门禁"
			}
			fmt.Fprintf(a.out, "  改进: %s %s %s 已验证=%t（%s）\n", imp.Kind, imp.Target, kind, imp.Verified, imp.VerifyHow)
		}
	}
	return ExitOK
}

func (a *app) cmdCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(a.err)
	id := fs.String("id", "", "")
	name := fs.String("name", "", "")
	envFlag := fs.String("environment", "", "这次检查的实际环境")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	cid, err := resolveChangeID(root, *id, true)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	ch0, err := readChange(root, cid)
	if err != nil || ch0 == nil {
		return a.fail(ExitUsage, "找不到变更")
	}
	if ch0.Status == StatusBlocked {
		return a.fail(ExitBlocked, "变更被阻塞，未运行检查")
	}
	env := *envFlag
	if env == "" {
		env = ch0.Policy.Environment
	}
	if !containsStr(proj.Environments, env) {
		return a.fail(ExitUsage, "环境 "+env+" 不在项目 environments 里")
	}
	active := ch0.checks(proj)
	var specs []CheckSpec
	for _, ch := range active {
		if *name == "" || ch.Name == *name {
			specs = append(specs, ch)
		}
	}
	if *name != "" && len(specs) == 0 {
		return a.fail(ExitUsage, "这次变更的计划里没有检查 "+*name)
	}
	if len(active) == 0 {
		return a.fail(ExitUsage, "这次变更的计划里没有检查命令")
	}
	if err := WithChange(root, cid, func(ch *Change) error {
		ch.syncCatalog(proj)
		return nil
	}); err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	ch0, err = readChange(root, cid)
	if err != nil || ch0 == nil {
		return a.fail(ExitUsage, "找不到变更")
	}
	fp := fingerprint(root, ch0.projectView(proj))
	var runs []CheckRun
	for _, spec := range specs {
		if spec.Gate == GateRelease || spec.Layer == "release_readback" {
			switch {
			case ch0.Policy.IntegrationIntent != IntentBranch:
				runs = append(runs, blockedRun(spec, proj, env, "暂不纳入当前迭代，不能占用共享预发或生产的发布读回"))
			case ch0.Policy.IntegrationBranch != proj.Defaults.IntegrationBranch:
				runs = append(runs, blockedRun(spec, proj, env, "集成分支还不是项目当前集成分支，不能做共享环境发布读回"))
			case !ch0.mergedNow():
				runs = append(runs, blockedRun(spec, proj, env, "尚未记录合入集成分支，不能把工作区里的版本当成已部署证据"))
			case !envAccepted(spec, proj, env):
				runs = append(runs, blockedRun(spec, proj, env, "环境 "+env+" 不能充当 release_readback。开发或 CI 里打印的版本不是已部署证据"))
			default:
				if wt, oid, ok := findSharedHold(root); ok && oid != ch0.ID {
					runs = append(runs, blockedRun(spec, proj, env, fmt.Sprintf("共享环境正被 %s 的变更 %s 占用", wt, oid)))
					continue
				}
				_ = WithChange(root, cid, func(ch *Change) error {
					if ch.ReleaseHold == nil || !ch.ReleaseHold.Active {
						ch.ReleaseHold = &ReleaseHold{Active: true, At: time.Now().UTC(), Note: "发布读回占用 staging/production"}
					}
					return nil
				})
				runs = append(runs, runCheck(root, cid, proj, spec, fp, ch0.EvidenceGeneration, env, ch0.Policy.IntegrationBranch, ch0.Merge.SHA))
			}
			continue
		}
		if !envAccepted(spec, proj, env) {
			runs = append(runs, blockedRun(spec, proj, env, "环境 "+env+" 不在该检查可接受的证据环境里"))
			continue
		}
		runs = append(runs, runCheck(root, cid, proj, spec, fp, ch0.EvidenceGeneration, env, "", ""))
	}
	fpAfter := fingerprint(root, ch0.projectView(proj))
	code := ExitOK
	err = WithChange(root, cid, func(ch *Change) error {
		ch.syncCatalog(proj)
		if ch.EvidenceGeneration != ch0.EvidenceGeneration {
			return fmt.Errorf("检查期间证据目录变了，请重试")
		}
		for i := range runs {
			ch.Runs = append(ch.Runs, runs[i])
			if runs[i].Status != "pass" {
				code = ExitCheck
			}
		}
		if fpAfter.Kind != "ok" || fpAfter.Hash != fp.Hash {
			for _, r := range runs {
				if r.BindKind == BindWorktree {
					code = ExitCheck
				}
			}
		}
		if err := noteCheckFailures(root, &proj, ch, runs, fp); err != nil {
			return err
		}
		ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "check", Message: fmt.Sprintf("%s 运行 %d 项", env, len(runs))})
		view := a.payload(root, "check", ch, proj, fpAfter)
		view.OK = code == ExitOK
		if a.json {
			_ = a.emit(code, view)
		} else {
			writeHuman(a.out, view)
		}
		return nil
	})
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	return code
}

func blockedRun(spec CheckSpec, proj Project, env, note string) CheckRun {
	now := time.Now().UTC()
	return CheckRun{
		ID: newID("r-"), Name: spec.Name, Layer: spec.Layer, Gate: spec.Gate, Argv: spec.Argv,
		Environment: env, Status: "blocked", Started: now, Ended: now, Note: note,
		BindKind: BindWorktree, CandidateKind: "blocked", TimeoutSeconds: proj.effectiveTimeoutSeconds(spec),
	}
}

func noteCheckFailures(root string, proj *Project, ch *Change, runs []CheckRun, fp Fingerprint) error {
	for _, r := range runs {
		if r.Status != "fail" {
			continue
		}
		if r.Gate == GateAcceptance && (ch.Stage == StageAccept || ch.Stage == StageRelease) {
			ch.Stage = StageBuild
			if _, _, err := recordProblem(root, proj, ch, problemInput{
				Title: r.Name + " 验收失败", Layer: r.Layer, Symptom: "验收检查失败", Actual: r.Note, Scope: "change",
			}, fp, false); err != nil {
				return err
			}
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "loop", Message: "验收失败，回到实现与自验"})
		}
		if (r.Gate == GateRelease || r.Layer == "release_readback") && ch.Stage == StageRelease {
			ch.Stage = StageBuild
			if _, _, err := recordProblem(root, proj, ch, problemInput{
				Title: r.Name + " 发布读回失败", Layer: r.Layer, Symptom: "发布读回失败", Actual: "没有自动撤回共享环境", Scope: "change",
			}, fp, false); err != nil {
				return err
			}
			if ch.ReleaseHold != nil {
				ch.ReleaseHold.Note = "发布读回失败，占用保留到人处理"
			}
			ch.History = append(ch.History, Event{At: time.Now().UTC(), Kind: "loop", Message: "发布读回失败，回到实现与自验。没有自动撤回共享环境"})
		}
	}
	return nil
}

func (a *app) cmdStatus(args []string) int  { return a.show("status", flagID(a.err, args), false) }
func (a *app) cmdHistory(args []string) int { return a.show("history", flagID(a.err, args), true) }
func (a *app) cmdNext(args []string) int    { return a.show("next", flagID(a.err, args), false) }

func (a *app) show(cmd string, id idFlag, hist bool) int {
	if id.err != nil {
		return ExitUsage
	}
	root, err := a.projectRoot()
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	proj, err := loadProject(root)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	cid, err := resolveChangeID(root, id.id, false)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if cid == "" {
		p := statusPayload{OK: true, Command: cmd, Next: []string{"创建变更"}, Workspace: workspaceViewOf(root)}
		p.PlanView = describePlan(root, nil, proj, Fingerprint{})
		if a.json {
			return a.emit(ExitOK, p)
		}
		writeHuman(a.out, p)
		return ExitOK
	}
	ch, err := readChange(root, cid)
	if err != nil {
		return a.fail(ExitUsage, err.Error())
	}
	if ch == nil {
		return a.fail(ExitUsage, "找不到变更")
	}
	fp := fingerprint(root, ch.projectView(proj))
	payload := a.payload(root, cmd, ch, proj, fp)
	if hist {
		payload.History = ch.History
	}
	if a.json {
		return a.emit(ExitOK, payload)
	}
	writeHuman(a.out, payload)
	return ExitOK
}

type idFlag struct {
	id  string
	err error
}

func flagID(errw io.Writer, args []string) idFlag {
	fs := flag.NewFlagSet("id", flag.ContinueOnError)
	fs.SetOutput(errw)
	id := fs.String("id", "", "")
	if err := fs.Parse(args); err != nil {
		return idFlag{err: err}
	}
	return idFlag{id: *id}
}

type checkView struct {
	Name            string `json:"name"`
	Layer           string `json:"layer"`
	Gate            string `json:"gate"`
	Environment     string `json:"environment,omitempty"`
	Status          string `json:"status"`
	EffectiveStatus string `json:"effective_status"`
	ExitCode        *int   `json:"exit_code"`
	Cwd             string `json:"cwd,omitempty"`
	LogPath         string `json:"log_path,omitempty"`
	LogBytes        int    `json:"log_bytes"`
	Preview         string `json:"preview,omitempty"`
	Note            string `json:"note,omitempty"`
	TimeoutSeconds  int64  `json:"timeout_seconds,omitempty"`
	Classification  string `json:"classification,omitempty"`
	LogDigest       string `json:"log_digest,omitempty"`
	Executed        *int   `json:"executed,omitempty"`
	Skipped         *int   `json:"skipped,omitempty"`
	ResourceNote    string `json:"resource_note,omitempty"`
	ToolPath        string `json:"tool_path,omitempty"`
}

type reportView struct {
	Requirement    string   `json:"requirement"`
	Path           string   `json:"path"`
	Digest         string   `json:"digest"`
	Environment    string   `json:"environment"`
	Fingerprint    string   `json:"fingerprint"`
	SourceKind     string   `json:"source_kind"`
	SourceVerified bool     `json:"source_verified"`
	Fresh          bool     `json:"fresh"`
	Note           string   `json:"note,omitempty"`
	ACVerified     []string `json:"ac_verified,omitempty"`
	ACUncovered    []ACGap  `json:"ac_uncovered,omitempty"`
	Added          []string `json:"added_scenarios,omitempty"`
}

type envEvidenceView struct {
	ID              string    `json:"id"`
	Scenario        string    `json:"scenario"`
	AcceptanceIDs   []string  `json:"acceptance_ids"`
	Environment     string    `json:"environment"`
	Cluster         string    `json:"cluster"`
	Namespace       string    `json:"namespace"`
	Object          string    `json:"object"`
	ImageDigest     string    `json:"image_digest,omitempty"`
	ImageRef        string    `json:"image_ref,omitempty"`
	RolloutVersion  string    `json:"rollout_version,omitempty"`
	Ready           bool      `json:"ready"`
	Result          string    `json:"result"`
	EffectiveStatus string    `json:"effective_status"`
	Cleanup         string    `json:"cleanup"`
	TempResources   []string  `json:"temp_resources,omitempty"`
	Unverified      []string  `json:"unverified,omitempty"`
	FixOf           string    `json:"fix_of,omitempty"`
	Note            string    `json:"note,omitempty"`
	ReportPath      string    `json:"report_path"`
	ReportFresh     bool      `json:"report_fresh"`
	CandidateHead   string    `json:"candidate_head"`
	SourceKind      string    `json:"source_kind"`
	SourceVerified  bool      `json:"source_verified"`
	Generation      int       `json:"generation"`
	At              time.Time `json:"at"`
}

type problemView struct {
	ID                  string            `json:"id"`
	Summary             string            `json:"summary"`
	Disposition         string            `json:"disposition"`
	Reason              string            `json:"reason"`
	Scope               string            `json:"scope"`
	VerifiedFixed       bool              `json:"verified_fixed"`
	Count               int               `json:"count"`
	Status              string            `json:"status"`
	PromotedCheck       string            `json:"promoted_check,omitempty"`
	PromotedRequirement string            `json:"promoted_requirement,omitempty"`
	RootCause           string            `json:"root_cause,omitempty"`
	EscapePoint         string            `json:"escape_point,omitempty"`
	EscapeWhy           string            `json:"escape_why,omitempty"`
	ACs                 []string          `json:"acs,omitempty"`
	Source              string            `json:"source,omitempty"`
	Report              string            `json:"report,omitempty"`
	FailRun             string            `json:"fail_run,omitempty"`
	PassRun             string            `json:"pass_run,omitempty"`
	Improvements        []improvementView `json:"improvements,omitempty"`
}

type redState struct {
	Required   bool   `json:"required"`
	Recorded   bool   `json:"recorded"`
	Skipped    bool   `json:"skipped"`
	SkipReason string `json:"skip_reason,omitempty"`
}

// designReviewView 是 status/next JSON 里的设计审查视图：缺项、范围漂移和
// 基线异常分别列出。只在项目启用 design_review 时出现。
type designReviewView struct {
	Mode             string   `json:"mode"`
	Gaps             []string `json:"gaps,omitempty"`
	ScopeDrift       []string `json:"scope_drift,omitempty"`
	ScopeBaselineErr string   `json:"scope_baseline_error,omitempty"`
}

// behaviorBaselineView 是 status/next JSON 里的行为基线视图：逐行为列出
// disposition、基线 provenance 与 SHA、对照分类和待办缺口。
// 只在项目启用 behavior_baseline 时出现。
type behaviorBaselineView struct {
	Mode      string                 `json:"mode"`
	Behaviors []baselineBehaviorView `json:"behaviors,omitempty"`
}

type baselineBehaviorView struct {
	ID          string                  `json:"id"`
	Disposition string                  `json:"disposition"`
	Check       string                  `json:"check"`
	Selector    string                  `json:"selector"`
	Baseline    *baselineRecordView     `json:"baseline,omitempty"`
	Comparison  *baselineComparisonView `json:"comparison,omitempty"`
	Gaps        []string                `json:"gaps,omitempty"`
}

type baselineRecordView struct {
	ID            string    `json:"id"`
	Provenance    string    `json:"provenance"`
	RecordedStage string    `json:"recorded_stage"`
	BaselineSHA   string    `json:"baseline_sha"`
	Result        string    `json:"result"`
	Selector      string    `json:"selector"`
	TestDigest    string    `json:"test_digest,omitempty"`
	Valid         bool      `json:"valid"`
	Note          string    `json:"note,omitempty"`
	Generation    int       `json:"generation"`
	At            time.Time `json:"at"`
}

type baselineComparisonView struct {
	ID             string    `json:"id"`
	Classification string    `json:"classification"`
	Reason         string    `json:"reason,omitempty"`
	Judged         bool      `json:"judged,omitempty"`
	Generation     int       `json:"generation"`
	At             time.Time `json:"at"`
}

type revisionView struct {
	Revision            int       `json:"revision"`
	Stage               string    `json:"stage"`
	Impact              string    `json:"impact"`
	Reason              string    `json:"reason"`
	Trigger             string    `json:"trigger,omitempty"`
	Supersedes          string    `json:"supersedes"`
	RequirementsChanged []string  `json:"requirements_changed,omitempty"`
	InvariantsChanged   []string  `json:"design_invariants_changed,omitempty"`
	Invalidated         []string  `json:"invalidated,omitempty"`
	RetainedAsHistory   []string  `json:"retained_as_history,omitempty"`
	ReusableAfterReview []string  `json:"reusable_after_review,omitempty"`
	PendingReuse        []string  `json:"pending_reuse,omitempty"`
	Generation          int       `json:"generation"`
	At                  time.Time `json:"at"`
}

type reuseView struct {
	Name       string    `json:"name"`
	Analysis   string    `json:"analysis"`
	Revision   int       `json:"revision"`
	Generation int       `json:"generation"`
	Runs       int       `json:"runs"`
	At         time.Time `json:"at"`
}

type facts struct {
	ResultsRecorded  bool `json:"results_recorded"`
	DeliveryAccepted bool `json:"delivery_accepted"`
	ReleaseDeclared  bool `json:"release_declared"`
	ReleaseVerified  bool `json:"release_verified"`
	// ProductVerified 与 RequirementsMet 相同，保留给已有调用方。它只表示已配置的 requirement 都有仍有效的通过，不是独立验收。
	ProductVerified       bool   `json:"product_verified"`
	RequirementsMet       bool   `json:"requirements_met"`
	SelfChecksMet         bool   `json:"self_checks_met"`
	AcceptanceChecksMet   bool   `json:"acceptance_checks_met"`
	IndependentAcceptance bool   `json:"independent_acceptance"`
	SourceVerified        bool   `json:"source_verified"`
	AcceptanceSource      string `json:"acceptance_source,omitempty"`
	// ACCoverageMet 为 true 表示必达要求的验收条件都已验证或被显式豁免。
	// 没有声明验收条件的项目恒为 true。
	ACCoverageMet bool `json:"ac_coverage_met"`
}

type statusPayload struct {
	OK              bool              `json:"ok"`
	Command         string            `json:"command"`
	ID              string            `json:"id,omitempty"`
	Goal            string            `json:"goal,omitempty"`
	Stage           string            `json:"stage,omitempty"`
	Status          string            `json:"status,omitempty"`
	Policy          *Policy           `json:"policy,omitempty"`
	Block           string            `json:"block,omitempty"`
	Candidate       Fingerprint       `json:"candidate,omitempty"`
	Merge           *MergeRecord      `json:"merge,omitempty"`
	ReleaseHold     bool              `json:"release_hold,omitempty"`
	DeclaredVersion *VersionFact      `json:"declared_version,omitempty"`
	ToolVersion     *VersionFact      `json:"tool_version,omitempty"`
	Facts           *facts            `json:"facts,omitempty"`
	Generation      int               `json:"generation"`
	Revision        *revisionView     `json:"revision,omitempty"`
	Reuses          []reuseView       `json:"evidence_reuses,omitempty"`
	Red             *redState         `json:"red,omitempty"`
	Checks          []checkView       `json:"checks,omitempty"`
	Problems        []problemView     `json:"problems,omitempty"`
	Reports         []reportView      `json:"reports,omitempty"`
	EnvEvidence     []envEvidenceView `json:"env_evidence,omitempty"`
	Delivery        *deliveryView     `json:"delivery,omitempty"`
	Next            []string          `json:"next,omitempty"`
	PlanPending     *PlanProposal     `json:"plan_pending,omitempty"`
	ACCoverage      []acView          `json:"ac_coverage,omitempty"`
	Workspace       *workspaceView    `json:"workspace,omitempty"`
	PlanView        *planView         `json:"plan_view,omitempty"`
	DesignReview    *designReviewView `json:"design_review,omitempty"`
	// BehaviorBaseline 是行为基线视图，只在项目启用 behavior_baseline 时出现。
	BehaviorBaseline *behaviorBaselineView `json:"behavior_baseline,omitempty"`
	History          []Event               `json:"history,omitempty"`
	Trust            string                `json:"trust,omitempty"`
}

func (a *app) payload(root, cmd string, ch *Change, proj Project, fp Fingerprint) statusPayload {
	p := statusPayload{
		OK: true, Command: cmd, ID: ch.ID, Goal: ch.Goal, Stage: ch.Stage, Status: ch.Status,
		Policy: &ch.Policy, Candidate: fp, Merge: ch.Merge, DeclaredVersion: ch.DeclaredVersion,
		Next: nextActions(root, ch, proj, fp, libsFor(root, ch)), PlanPending: ch.PlanPending,
		Generation: ch.EvidenceGeneration,
		Trust:      trustNote,
		Workspace:  workspaceViewOf(root),
		PlanView:   describePlan(root, ch, proj, fp),
	}
	if designReviewEnabled(proj) {
		drv := &designReviewView{Mode: proj.DesignReview.Mode}
		if body, ok := ch.latestBody(StagePlan); ok {
			drv.Gaps = designReviewGaps(body, proj)
		}
		if drift, baseErr := ch.scopeDrift(root, proj); baseErr != "" {
			drv.ScopeBaselineErr = baseErr
		} else {
			drv.ScopeDrift = drift
		}
		p.DesignReview = drv
	}
	if baselineEnabled(proj) {
		bbv := &behaviorBaselineView{Mode: proj.BehaviorBaseline.Mode}
		for _, b := range ch.compatBehaviors() {
			bv := baselineBehaviorView{ID: b.ID, Disposition: b.Disposition, Check: b.Check, Selector: b.Selector}
			if rec := ch.latestBaseline(b.ID); rec != nil {
				bv.Baseline = &baselineRecordView{
					ID: rec.ID, Provenance: rec.Provenance, RecordedStage: rec.RecordedStage,
					BaselineSHA: rec.BaselineSHA, Result: rec.Result, Selector: rec.Selector,
					TestDigest: rec.TestDigest, Valid: baselineExecuted(rec.Result) && ch.baselineUsable(rec),
					Note: rec.Note, Generation: rec.EvidenceGeneration, At: rec.At,
				}
			}
			if cmp := ch.latestComparison(b.ID); cmp != nil {
				bv.Comparison = &baselineComparisonView{
					ID: cmp.ID, Classification: cmp.Classification, Reason: cmp.Reason,
					Judged: ch.judgmentValid(cmp, fp), Generation: cmp.EvidenceGeneration, At: cmp.At,
				}
			}
			if gap := ch.baselineGapFor(b); gap != "" {
				bv.Gaps = append(bv.Gaps, gap)
			}
			if gap := ch.comparisonGapFor(b, fp); gap != "" && ch.Stage != StagePlan && ch.Stage != StageDemand {
				bv.Gaps = append(bv.Gaps, gap)
			}
			bbv.Behaviors = append(bbv.Behaviors, bv)
		}
		p.BehaviorBaseline = bbv
	}
	if rev := ch.latestRevision(); rev != nil {
		p.Revision = &revisionView{
			Revision: rev.Revision, Stage: rev.Stage, Impact: rev.Impact, Reason: rev.Reason,
			Trigger: rev.Trigger, Supersedes: rev.Supersedes, RequirementsChanged: rev.RequirementsChanged,
			InvariantsChanged: rev.InvariantsChanged, Invalidated: rev.Invalidated,
			RetainedAsHistory: rev.RetainedAsHistory, ReusableAfterReview: rev.ReusableAfterReview,
			PendingReuse: ch.pendingReusable(), Generation: rev.Generation, At: rev.At,
		}
	}
	for _, ru := range ch.Reuses {
		p.Reuses = append(p.Reuses, reuseView{
			Name: ru.Name, Analysis: ru.Analysis, Revision: ru.Revision,
			Generation: ru.Generation, Runs: len(ru.Runs), At: ru.At,
		})
	}
	if ch.Block != nil && ch.Status == StatusBlocked {
		p.Block = ch.Block.Reason
	}
	if ch.ReleaseHold != nil && ch.ReleaseHold.Active {
		p.ReleaseHold = true
	}
	seen := map[string]bool{}
	for i := len(ch.Runs) - 1; i >= 0; i-- {
		r := ch.Runs[i]
		if seen[r.Name+"@"+r.Environment] {
			continue
		}
		seen[r.Name+"@"+r.Environment] = true
		note := r.Note
		if ch.effective(r, fp) == "stale" {
			if why := resourceDriftReason(r); why != "" {
				if note == "" {
					note = why
				} else {
					note += "；" + why
				}
			}
		}
		if note == "" {
			note = r.ResourceNote
		}
		p.Checks = append([]checkView{{
			Name: r.Name, Layer: r.Layer, Gate: r.Gate, Environment: r.Environment,
			Status: r.Status, EffectiveStatus: ch.effective(r, fp), ExitCode: r.ExitCode,
			Cwd: r.Cwd, LogPath: r.LogPath, LogBytes: r.LogBytes, Preview: r.Preview, Note: note,
			TimeoutSeconds: r.TimeoutSeconds, Classification: r.Classification, LogDigest: r.LogDigest,
			Executed: r.Executed, Skipped: r.Skipped, ResourceNote: r.ResourceNote, ToolPath: r.ToolPath,
		}}, p.Checks...)
	}
	product := len(proj.Requirements) > 0
	for _, req := range proj.Requirements {
		if !req.Required {
			continue
		}
		ok, _ := ch.requirementMet(root, req, proj, fp)
		if !ok {
			product = false
		}
	}
	if len(proj.Requirements) == 0 {
		product = false
	}
	releaseVerified := ch.releaseReadbackVerified(proj, fp)
	var tool *VersionFact
	if hasReleaseReadback(ch.checks(proj)) {
		for _, spec := range ch.checks(proj) {
			if spec.Layer != "release_readback" {
				continue
			}
			run, _ := ch.satisfying(spec, proj, fp)
			if run != nil {
				if v := toolVersionFrom(*run); v != "" {
					tool = &VersionFact{Value: v, Source: "tool", At: run.Ended}
				}
			}
		}
	}
	p.ToolVersion = tool
	source := ""
	if fp.Kind == "ok" {
		if acc := ch.liveAccept("delivery", BindWorktree, fp.Hash); acc != nil {
			source = acc.Source
		}
	}
	p.Facts = &facts{
		ResultsRecorded:       len(ch.Runs) > 0,
		DeliveryAccepted:      source != "",
		ReleaseDeclared:       ch.mergedNow() && ch.liveAccept("release", BindIntegration, ch.Merge.SHA) != nil,
		ReleaseVerified:       releaseVerified,
		ProductVerified:       product,
		RequirementsMet:       product,
		SelfChecksMet:         ch.gateChecksMet(proj, GateSelf, fp),
		AcceptanceChecksMet:   ch.gateChecksMet(proj, GateAcceptance, fp),
		IndependentAcceptance: ch.independentRequirementsMet(root, proj, fp),
		SourceVerified:        false,
		AcceptanceSource:      source,
		ACCoverageMet:         acCoverageMet(ch.evaluateACs(root, proj, fp)),
	}
	p.ACCoverage = ch.acViews(root, proj, fp)
	for _, rep := range ch.Reports {
		fresh, note := ch.describeReport(root, proj, rep, fp)
		p.Reports = append(p.Reports, reportView{
			Requirement: rep.Requirement, Path: rep.Path, Digest: rep.Digest, Environment: rep.Environment,
			Fingerprint: rep.Fingerprint, SourceKind: rep.SourceKind, SourceVerified: false,
			Fresh: fresh, Note: note,
			ACVerified: rep.ACVerified, ACUncovered: rep.ACUncovered, Added: rep.Added,
		})
	}
	// 环境证据每个（场景、环境）只展示最新一条；更早的留在变更里不展示。
	envSeen := map[string]bool{}
	for i := len(ch.EnvEvidence) - 1; i >= 0; i-- {
		ev := ch.EnvEvidence[i]
		key := ev.Scenario + "@" + ev.Environment
		if envSeen[key] {
			continue
		}
		envSeen[key] = true
		fresh, why := envReportFresh(root, ev)
		note := ev.Note
		if !fresh {
			if note != "" {
				note += "；"
			}
			note += why
		}
		p.EnvEvidence = append([]envEvidenceView{{
			ID: ev.ID, Scenario: ev.Scenario, AcceptanceIDs: ev.AcceptanceIDs,
			Environment: ev.Environment, Cluster: ev.Cluster, Namespace: ev.Namespace,
			Object:      ev.ObjectKind + "/" + ev.ObjectName,
			ImageDigest: ev.Workload.ImageDigest, ImageRef: ev.Workload.ImageRef,
			RolloutVersion: ev.Workload.RolloutVersion, Ready: ev.Workload.Ready,
			Result: ev.Result, EffectiveStatus: ch.envEffective(ev, fp),
			Cleanup: ev.Cleanup, TempResources: ev.TempResources, Unverified: ev.Unverified,
			FixOf: ev.FixOf, Note: note, ReportPath: ev.ReportPath, ReportFresh: fresh,
			CandidateHead: ev.CandidateHead, SourceKind: ev.SourceKind, SourceVerified: false,
			Generation: ev.EvidenceGeneration, At: ev.At,
		}}, p.EnvEvidence...)
	}
	p.Red = &redState{Required: proj.redRequired(), Recorded: ch.redRecorded()}
	p.Delivery = ch.buildDeliveryView(root, proj, fp, time.Now().UTC())
	if ch.RedSkip != nil && strings.TrimSpace(ch.RedSkip.Reason) != "" {
		p.Red.Skipped = true
		p.Red.SkipReason = ch.RedSkip.Reason
	}
	for _, pb := range libsFor(root, ch) {
		p.Problems = append(p.Problems, problemView{
			ID: pb.ID, Summary: pb.Title, Disposition: pb.Disposition, Reason: pb.Reason,
			Scope: pb.Scope, VerifiedFixed: ch.libraryVerified(pb, fp),
			Count: pb.Count, Status: pb.Status, PromotedCheck: pb.PromotedCheck,
			PromotedRequirement: pb.PromotedRequirement, RootCause: pb.RootCause,
			EscapePoint: pb.EscapePoint, EscapeWhy: pb.EscapeWhy, ACs: pb.ACs,
			Source: pb.Source, Report: pb.Report, FailRun: pb.FailRun, PassRun: pb.PassRun,
			Improvements: improvementViews(pb.Improvements),
		})
	}
	return p
}

type workspaceView struct {
	Worktree     string `json:"worktree"`
	Runtime      string `json:"runtime"`
	ConfigPath   string `json:"config_path"`
	ConfigMode   string `json:"config_mode"`
	MainWorktree string `json:"main_worktree,omitempty"`
	ResourceDir  string `json:"resource_dir,omitempty"`
	Entry        string `json:"entry,omitempty"`
}

func workspaceViewOf(root string) *workspaceView {
	lay, _, err := locate(root)
	if err != nil {
		return nil
	}
	return &workspaceView{
		Worktree: lay.Worktree, Runtime: lay.Runtime, ConfigPath: lay.ConfigPath, ConfigMode: lay.ConfigMode,
		MainWorktree: lay.MainWorktree, ResourceDir: lay.ResourceDir, Entry: lay.Entry,
	}
}

type planView struct {
	Source string          `json:"source"`
	Checks []planCheckView `json:"checks,omitempty"`
}

type planCheckView struct {
	Name         string   `json:"name"`
	Argv         []string `json:"argv,omitempty"`
	Resolved     string   `json:"resolved,omitempty"`
	Resources    []string `json:"resources,omitempty"`
	SkipReason   string   `json:"skip_reason,omitempty"`
	Evidence     string   `json:"evidence,omitempty"`
	EvidenceNote string   `json:"evidence_note,omitempty"`
	ProjectArgv  []string `json:"project_argv,omitempty"`
}

func describePlan(root string, ch *Change, proj Project, fp Fingerprint) *planView {
	resourceDir := root
	if lay, _, err := locate(root); err == nil && lay.ResourceDir != "" {
		resourceDir = lay.ResourceDir
	}
	view := &planView{Source: "live"}
	var active []CheckSpec
	if ch != nil && ch.Plan != nil {
		view.Source = "frozen"
		active = ch.Plan.Checks
		for _, sk := range ch.Plan.Skips {
			view.Checks = append(view.Checks, planCheckView{Name: sk.Name, SkipReason: sk.Reason, Evidence: "skipped"})
		}
	} else {
		active = proj.Checks
	}
	live := map[string]CheckSpec{}
	for _, spec := range proj.Checks {
		live[spec.Name] = spec
	}
	for _, spec := range active {
		item := planCheckView{Name: spec.Name, Argv: redactArgs(spec.Argv), Resources: spec.Resources}
		if exe, _, _, _, _, err := resolveCheckCommand(root, resourceDir, spec.Argv); err == nil {
			item.Resolved = redact(exe)
		} else {
			item.EvidenceNote = err.Error()
		}
		if lp, ok := live[spec.Name]; ok && !sameStrings(lp.Argv, spec.Argv) {
			item.ProjectArgv = redactArgs(lp.Argv)
		}
		if ch != nil {
			ev, note := planCheckEvidence(ch, spec, proj, fp)
			item.Evidence = ev
			if note != "" {
				item.EvidenceNote = note
			}
		}
		view.Checks = append(view.Checks, item)
	}
	return view
}

func planCheckEvidence(ch *Change, spec CheckSpec, proj Project, fp Fingerprint) (string, string) {
	_, why := ch.satisfying(spec, proj, fp)
	var latest *CheckRun
	for i := range ch.Runs {
		r := &ch.Runs[i]
		if r.Name != spec.Name || !envAccepted(spec, proj, r.Environment) {
			continue
		}
		if latest == nil || r.Ended.After(latest.Ended) {
			latest = r
		}
	}
	if why == "" {
		return "pass", ""
	}
	if latest == nil {
		return "missing", why
	}
	eff := ch.effective(*latest, fp)
	if eff == "" || eff == "pass" {
		eff = "stale"
	}
	return eff, why
}

func redactArgs(argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	out := make([]string, len(argv))
	for i, arg := range argv {
		out[i] = redact(arg)
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func writeHuman(w io.Writer, p statusPayload) {
	if p.Workspace != nil {
		fmt.Fprintf(w, "工作区: %s\n配置来源: %s (%s)\n运行状态: %s\n", p.Workspace.Worktree, p.Workspace.ConfigPath, p.Workspace.ConfigMode, p.Workspace.Runtime)
		if p.Workspace.ConfigMode == modeShared && p.Workspace.Entry == "" {
			fmt.Fprintln(w, "本地入口: 还没有。可以执行 lauren init-worktree")
		}
	}
	if p.PlanView != nil {
		fmt.Fprintf(w, "计划来源: %s\n", p.PlanView.Source)
		for _, c := range p.PlanView.Checks {
			if c.SkipReason != "" {
				fmt.Fprintf(w, "  %s 已排除：%s\n", c.Name, c.SkipReason)
				continue
			}
			fmt.Fprintf(w, "  %s %s\n", c.Name, strings.Join(c.Argv, " "))
			if c.EvidenceNote != "" {
				fmt.Fprintf(w, "    %s\n", c.EvidenceNote)
			}
			if len(c.ProjectArgv) > 0 {
				fmt.Fprintf(w, "    当前共享配置是 %s，没有自动升级\n", strings.Join(c.ProjectArgv, " "))
			}
		}
	}
	if p.PlanPending != nil {
		fmt.Fprintln(w, "待确认计划变更: 需要所有者执行 change plan confirm --owner-confirmed")
	}
	if p.ID == "" {
		fmt.Fprintln(w, "这个工作区没有进行中的变更")
		fmt.Fprintln(w, "下一合法动作:")
		for _, n := range p.Next {
			fmt.Fprintln(w, "  - "+n)
		}
		return
	}
	fmt.Fprintf(w, "变更: %s\n目标: %s\n阶段: %s\n状态: %s\n验证代次: %d\n", p.ID, p.Goal, p.Stage, p.Status, p.Generation)
	if p.Revision != nil {
		fmt.Fprintf(w, "最近修订: revision %d 修订「%s」影响=%s 原因=%s\n", p.Revision.Revision, p.Revision.Stage, p.Revision.Impact, p.Revision.Reason)
		if p.Revision.Trigger != "" {
			fmt.Fprintf(w, "  触发问题: %s\n", p.Revision.Trigger)
		}
		if len(p.Revision.Invalidated) > 0 {
			fmt.Fprintf(w, "  已作废: %s\n", strings.Join(p.Revision.Invalidated, "、"))
		}
		if len(p.Revision.RetainedAsHistory) > 0 {
			fmt.Fprintf(w, "  只作审计: %s\n", strings.Join(p.Revision.RetainedAsHistory, "、"))
		}
		if len(p.Revision.PendingReuse) > 0 {
			fmt.Fprintf(w, "  待复核复用: %s（需要影响分析和所有者确认）\n", strings.Join(p.Revision.PendingReuse, "、"))
		}
	}
	for _, ru := range p.Reuses {
		fmt.Fprintf(w, "  已复用: %s → generation %d（依据：%s）\n", ru.Name, ru.Generation, ru.Analysis)
	}
	if p.Policy != nil {
		fmt.Fprintf(w, "环境: %s\n发布阶段: %s\n产物级别: %s\n集成意图: %s\n集成分支: %s\n",
			p.Policy.Environment, p.Policy.ReleaseStage, p.Policy.ArtifactLevel, p.Policy.IntegrationIntent, p.Policy.IntegrationBranch)
	}
	if p.Block != "" {
		fmt.Fprintf(w, "阻塞: %s\n", p.Block)
	}
	fmt.Fprintf(w, "候选: %s %s\n", p.Candidate.Kind, p.Candidate.Hash)
	if p.Merge != nil {
		fmt.Fprintf(w, "集成记录: %s %s 已撤回=%t\n", p.Merge.Branch, p.Merge.SHA, p.Merge.Withdrawn)
	}
	if p.ReleaseHold {
		fmt.Fprintln(w, "共享环境占用: 是")
	}
	if p.Red != nil && p.Red.Required {
		fmt.Fprintf(w, "Red 门禁: 已记录=%t 已跳过=%t", p.Red.Recorded, p.Red.Skipped)
		if p.Red.SkipReason != "" {
			fmt.Fprintf(w, " 理由=%s", p.Red.SkipReason)
		}
		fmt.Fprintln(w)
	}
	if p.Facts != nil {
		fmt.Fprintf(w, "结果已记录: %t\n交付已接受: %t\n交付来源声明: %s\n来源身份已验证: %t（身份未验证）\n发布已声明: %t（不是机器读回）\n发布已由工具读回: %t\n已配置要求有通过记录: %t（不是独立验收）\n必过自验已通过: %t\n必过验收检查已通过: %t\n独立要求有通过记录: %t\n",
			p.Facts.ResultsRecorded, p.Facts.DeliveryAccepted, p.Facts.AcceptanceSource, p.Facts.SourceVerified,
			p.Facts.ReleaseDeclared, p.Facts.ReleaseVerified, p.Facts.RequirementsMet,
			p.Facts.SelfChecksMet, p.Facts.AcceptanceChecksMet, p.Facts.IndependentAcceptance)
	}
	if p.DeclaredVersion != nil {
		fmt.Fprintf(w, "声明版本: %s（来源 %s，不是机器读回）\n", p.DeclaredVersion.Value, p.DeclaredVersion.Source)
	}
	if p.ToolVersion != nil {
		fmt.Fprintf(w, "工具读回版本: %s\n", p.ToolVersion.Value)
	}
	if len(p.Checks) > 0 {
		fmt.Fprintln(w, "检查:")
		for _, c := range p.Checks {
			exit := "未退出"
			if c.ExitCode != nil {
				exit = fmt.Sprintf("exit %d", *c.ExitCode)
			}
			fmt.Fprintf(w, "  %s %s %s env=%s timeout=%ds 记录=%s 有效=%s %s\n", c.Name, c.Gate, c.Layer, c.Environment, c.TimeoutSeconds, c.Status, c.EffectiveStatus, exit)
			if c.Note != "" {
				fmt.Fprintf(w, "    %s\n", c.Note)
			}
		}
	}
	if len(p.Reports) > 0 {
		fmt.Fprintln(w, "QA 报告:")
		for _, rep := range p.Reports {
			fmt.Fprintf(w, "  %s %s 来源声明=%s 已验证=%t 摘要仍匹配=%t\n", rep.Requirement, rep.Path, rep.SourceKind, rep.SourceVerified, rep.Fresh)
		}
	}
	if len(p.ACCoverage) > 0 {
		fmt.Fprintln(w, "验收条件覆盖:")
		for _, v := range p.ACCoverage {
			fmt.Fprintf(w, "  %s %s 状态=%s 要求=%s 修订=%s\n", v.ID, v.Priority, v.State, v.Requirement, v.Revision)
			if v.Evidence != nil {
				fmt.Fprintf(w, "    行为: %s %s env=%s 日志=%s\n", v.Evidence.Check, v.Evidence.Run, v.Evidence.Environment, v.Evidence.LogPath)
			}
			if v.QA != nil {
				fmt.Fprintf(w, "    QA: %s %s 结论=%s 有效=%t\n", v.QA.Report, v.QA.SourceKind, v.QA.Result, v.QA.Fresh)
			}
			if v.Waiver != nil {
				fmt.Fprintf(w, "    豁免: %s 来源=%s 范围=%s\n", v.Waiver.Reason, v.Waiver.Source, v.Waiver.Scope)
			}
			if len(v.Missing) > 0 {
				var legs []string
				for _, m := range v.Missing {
					if m == "behavior" {
						legs = append(legs, "行为证据")
					} else {
						legs = append(legs, "独立 QA")
					}
				}
				fmt.Fprintf(w, "    缺: %s\n", strings.Join(legs, "、"))
			}
			if v.Note != "" {
				fmt.Fprintf(w, "    %s\n", v.Note)
			}
		}
	}
	if len(p.EnvEvidence) > 0 {
		fmt.Fprintln(w, "环境验证证据（非生产，不冒充生产发布读回）:")
		for _, ev := range p.EnvEvidence {
			fmt.Fprintf(w, "  %s %s %s %s@%s/%s 结果=%s 有效=%s 清理=%s 来源声明=%s 已验证=%t\n",
				ev.ID, ev.Scenario, strings.Join(ev.AcceptanceIDs, ","), ev.Environment, ev.Cluster, ev.Namespace,
				ev.Result, ev.EffectiveStatus, ev.Cleanup, ev.SourceKind, ev.SourceVerified)
			img := ev.ImageDigest
			if img == "" {
				img = ev.ImageRef
			}
			fmt.Fprintf(w, "    镜像=%s rollout=%s ready=%t 候选=%s 报告=%s 摘要仍匹配=%t\n",
				img, ev.RolloutVersion, ev.Ready, ev.CandidateHead, ev.ReportPath, ev.ReportFresh)
			if len(ev.Unverified) > 0 {
				fmt.Fprintf(w, "    未验证项: %s\n", strings.Join(ev.Unverified, "、"))
			}
			if ev.Cleanup == CleanupBlocked {
				fmt.Fprintf(w, "    清理被阻断，不是“场景及清理全部完成”: %s\n", strings.Join(ev.TempResources, "、"))
			}
			if ev.FixOf != "" {
				fmt.Fprintf(w, "    复验修复: %s\n", ev.FixOf)
			}
			if ev.Note != "" {
				fmt.Fprintf(w, "    %s\n", ev.Note)
			}
		}
	}
	if p.Delivery != nil {
		dv := p.Delivery
		fmt.Fprintln(w, "交付一致性清单（来源只是声明，读回有有效期）:")
		fmt.Fprintf(w, "  候选=%s 读回时间=%s 新鲜=%t 一致=%t 来源声明=%s 已验证=%t\n",
			dv.CandidateHead, dv.ReadAt.Format(time.RFC3339), dv.Fresh, dv.Consistent, dv.SourceKind, dv.SourceVerified)
		if dv.FreshNote != "" {
			fmt.Fprintf(w, "    %s\n", dv.FreshNote)
		}
		if dv.PR != nil {
			fmt.Fprintf(w, "  PR: %s#%s %s→%s head=%s base=%s 合并性=%s CI=%s reviewer=%s 已合并=%t",
				dv.PR.Repo, dv.PR.Number, dv.PR.SourceBranch, dv.PR.TargetBranch,
				dv.PR.HeadSHA, dv.PR.BaseSHA, dv.PR.Mergeable, dv.PR.CI, dv.PR.Reviews, dv.PR.Merged)
			if dv.PR.MergedSHA != "" {
				fmt.Fprintf(w, " 合入=%s", dv.PR.MergedSHA)
			}
			fmt.Fprintln(w)
		}
		for _, dep := range dv.Dependencies {
			replace := ""
			if dep.Replace {
				replace = " 临时replace=是"
			}
			fmt.Fprintf(w, "  依赖: %s %s PR=%s release=%s 引用=%s%s\n",
				dep.ID, dep.Repo, dep.PR, dep.ReleaseTag, dep.ReferencedVersion, replace)
		}
		for _, b := range dv.Builds {
			img := b.ImageDigest
			if img == "" {
				img = b.ImageRef
			}
			fmt.Fprintf(w, "  构建: %s pipeline=%s 源=%s 镜像=%s 结果=%s\n", b.ID, b.Pipeline, b.SourceCommit, img, b.Result)
		}
		for _, d := range dv.Deployments {
			img := d.ImageDigest
			if img == "" {
				img = d.ImageRef
			}
			fmt.Fprintf(w, "  部署: %s %s@%s/%s 镜像=%s rollout=%s ready=%t\n",
				d.ID, d.Environment, d.Cluster, d.Namespace, img, d.RolloutVersion, d.Ready)
		}
		for _, lim := range dv.Limitations {
			fmt.Fprintf(w, "  限制: %s %s 阻断=%t 已解决=%t 已豁免=%t %s\n",
				lim.ID, lim.Kind, lim.Blocking, lim.Resolved, lim.Waived, lim.Description)
		}
		for _, is := range dv.Issues {
			fmt.Fprintf(w, "  一致性问题: %s %s %s\n", is.Severity, is.Code, is.Object)
			fmt.Fprintf(w, "    %s\n", is.Detail)
		}
	}
	if len(p.Problems) > 0 {
		fmt.Fprintln(w, "问题:")
		for _, pb := range p.Problems {
			fmt.Fprintf(w, "  %s %s 次数=%d 状态=%s 已验证修复=%t 范围=%s\n", pb.ID, pb.Disposition, pb.Count, pb.Status, pb.VerifiedFixed, pb.Scope)
			if pb.EscapePoint != "" {
				fmt.Fprintf(w, "    根因: %s\n    逃逸点: %s（为何漏过: %s）\n", pb.RootCause, pb.EscapePoint, pb.EscapeWhy)
			}
			for _, imp := range pb.Improvements {
				kind := "提示类，不具强制力"
				if imp.Enforced {
					kind = "确定性门禁"
				}
				fmt.Fprintf(w, "    改进: %s %s 已验证=%t（%s）\n", imp.Kind, imp.Target, imp.Verified, kind)
			}
		}
	}
	fmt.Fprintln(w, "下一合法动作:")
	if len(p.Next) == 0 {
		fmt.Fprintln(w, "  - （无）")
	}
	for _, n := range p.Next {
		fmt.Fprintln(w, "  - "+n)
	}
	if len(p.History) > 0 {
		fmt.Fprintln(w, "历史:")
		for _, e := range p.History {
			fmt.Fprintf(w, "  %s %s\n", e.Kind, e.Message)
		}
	}
}

func safePath(root, rel string) (string, error) {
	if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		return "", fmt.Errorf("产物路径必须是项目内的相对路径")
	}
	clean := filepath.Clean(rel)
	full := filepath.Join(root, clean)
	relBack, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(relBack, "..") {
		return "", fmt.Errorf("产物路径越界")
	}
	return full, nil
}

func (a *app) cmdSkills(args []string) int {
	if len(args) == 0 || args[0] != "check" {
		return a.fail(ExitUsage, "用法：lauren skills check")
	}
	root := a.root
	if root == "" {
		if exe, err := os.Executable(); err == nil {
			root = filepath.Dir(filepath.Dir(exe))
		}
	}
	wd, _ := os.Getwd()
	candidates := []string{root, wd}
	var base string
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(c, "skills", "lauren-workflow", "SKILL.md")); err == nil {
			base = c
			break
		}
	}
	if base == "" {
		return a.fail(ExitUsage, "找不到 skills/lauren-workflow/SKILL.md")
	}
	skill := filepath.Join(base, "skills", "lauren-workflow", "SKILL.md")
	b, err := os.ReadFile(skill)
	if err != nil {
		return a.fail(ExitInternal, err.Error())
	}
	text := string(b)
	if !strings.HasPrefix(text, "---\n") {
		return a.fail(ExitGate, "SKILL.md 缺少 frontmatter")
	}
	rest := strings.TrimPrefix(text, "---\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return a.fail(ExitGate, "SKILL.md frontmatter 未闭合")
	}
	fm := rest[:end]
	if !strings.Contains(fm, "name: lauren-workflow") || !strings.Contains(fm, "description:") {
		return a.fail(ExitGate, "SKILL.md 需要 name 和 description")
	}
	for _, rel := range []string{".agents/skills/lauren-workflow", ".claude/skills/lauren-workflow"} {
		p := filepath.Join(base, rel)
		if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil {
			return a.fail(ExitGate, "官方入口不存在: "+rel)
		}
	}
	man, err := os.ReadFile(filepath.Join(base, ".claude-plugin", "plugin.json"))
	if err != nil {
		return a.fail(ExitGate, "缺少 .claude-plugin/plugin.json")
	}
	var raw map[string]any
	if err := json.Unmarshal(man, &raw); err != nil {
		return a.fail(ExitGate, "plugin.json 无法解析")
	}
	if raw["name"] != "lauren" {
		return a.fail(ExitGate, "plugin.json 的 name 不是 lauren")
	}
	if _, ok := raw["hooks"]; ok {
		return a.fail(ExitGate, "v0.1 清单不包含 hooks")
	}
	if _, ok := raw["mcp"]; ok {
		return a.fail(ExitGate, "v0.1 清单不包含 mcp")
	}
	if a.json {
		return a.emit(ExitOK, map[string]any{"ok": true, "command": "skills check", "skill": skill})
	}
	fmt.Fprintln(a.out, "Skill 入口可用。门禁仍只在 lauren CLI 里。这不表示宿主已经注入了这段上下文。")
	return ExitOK
}
