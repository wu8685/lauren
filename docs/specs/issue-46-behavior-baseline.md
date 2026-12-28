# SDD：lauren #46 —— 实现前存量行为基线：同一套用例对照候选并区分历史失败

- 目标仓库：`wu8685/lauren`
- issue 核查基线：`main @ a83c4eb46070ca0bbbdd3b1fa6f0e221d78d1fb9`（issue 登记时点）
- 实现基线：`main @ cff6f9888e93cf371a1cd4c79677ca7ae31d9d69`（#45 已合入后的当前 main）
- 状态：已由 owner 评审通过，本分支按本 SDD 实现。

## 1. 背景与问题

需求产物的 `baseline` 字段（`validateArtifact` 的 StageDemand 必填项）只是一段自由文本，回答不了「开发前既有行为真的跑过、开发后同一行为仍成立」。issue 里的复盘案例：新增策略的 Red/Green 都正常，但默认策略在中途取消时行为变了，直到后期补旧版测试才暴露——Red 门禁证明的是「新行为被测试看见过」，不证明「旧行为没被破坏」。

要补的是**成对验证**：对声明为必须保持的行为，先在实现前的代码上跑一次基线（或接手旧代码时对精确旧版本补跑、明确标为事后对照），候选出来后用**同一测试契约**再跑一次，按两侧结果分类：回归、历史失败、异因失败、环境阻塞、候选修复。同名失败不算同因——要可追溯的失败签名或显式人工判断。

## 2. 既有机制与具体复用点（不新造轮子）

| 需求 | 既有机制 | 复用方式 |
|---|---|---|
| 方案产物结构校验 | `validateArtifact` + `validateInvariants` + `validateDesignReview`（`gates.go`、`ac.go`、`design_review.go`），submit/revise 两条路径都已挂 | 新增 `validateCompat`，与它们并列挂在 `cli.go`/`revise.go` 的方案校验处 |
| 必保行为缺基线的阻塞门禁 | `gate()` 的 `case StagePlan`（revision barrier → design review 缺项 → 放行） | 在 design review 缺项检查之后加基线缺失检查，走同一个 `(string, []string)` 返回；`next` 复用按缺口点名的模式 |
| 候选对照分类门禁 | `gate()` 的 `case StageBuild`（scope 漂移 → 指纹 → 必过自验 → Red） | 在 Red 检查之前加对照分类检查；`status`/`next` 增加 `behavior_baseline` 视图 |
| 证据失效与修订 | `revise.go`：非纯文案修订推进 `EvidenceGeneration`、旧证据失效、声明 `--reuse` 后 `change evidence reuse --owner-confirmed` 复核复用 | 基线记录与对照结论绑 generation，走同一条失效链；复用授权走既有 `EvidenceReuse`，不新开通道 |
| AC 引用校验 | `validateInvariants`：方案引用不存在的 AC 会被拒绝 | 行为条目可选引用 AC ID，复用同一校验模式 |
| 检查执行与日志 | `runCheck`：超时、日志落盘、`redact`、preview、log digest、`lauren-stats`、`lauren-class` 分类行 | 候选侧就是普通 `CheckRun`；基线侧复用同一执行器在隔离 worktree 跑，记录形状一致 |
| 隔离检出 | `captureScopeBaseline` 的 `gitOut`/`gitBytes`、`gitCommitExists`；`.lauren/runtime` 已在 `skipPath` 里被候选忽略 | 基线在 `git worktree add .lauren/runtime/baseline-<id> <sha>` 里跑，**不 reset、不 checkout 开发者工作区** |
| 来源声明 | `EnvEvidence`/`QAReport`/`DeliveryManifest` 的 `SourceKind`（self/declared/external）+ `SourceVerified` 恒 false | 基线产物保留独立来源：同一组字段、同一语义——项目脚本跑出来的也只是声明 |
| 配置变更失效 | `catalogBytes`（`fingerprint.go`）：checks/requirements/design_review 变 → 证据作废 | `behavior_baseline` 配置以 `omitempty` 进 `catalogBytes`，启用/修改即走既有失效链 |
| 人工判断绑定 | `ACWaiver`：绑指纹、AC 修订、generation，任一变化失效 | 异因失败的人工判断（BaselineJudgment）绑对照 ID、候选指纹、generation，同一失效语义 |
| 向后兼容 | ACs、`design_review` 先例：字段缺失 = 旧行为完全不变 | 同一模式 |

## 3. 设计

### 3.1 项目配置（`lauren.project.json`，可选）

```json
"behavior_baseline": { "mode": "required" }
```

- `mode: advisory`：`status`/`next` 提示缺项但不阻塞「制定方案 → 实现与自验」。
- `mode: required`：声明为必保的行为缺有效基线，不能离开制定方案。
- 省略整个字段 = 不启用：门禁、提示、视图都不产生。
- 与 #45 同一原则：`advisory` 只软化「缺基线」门禁；方案自己声明的必保行为发生了对照回归，**两种 mode 都阻塞**（声明与事实核对不被提示级软化）。

### 3.2 方案产物扩展：`compat` 段（全部可选，缺省 = 旧行为）

```json
{
  "approach": "...", "risks": [...], "prechecks": [...],
  "compat": {
    "behaviors": [{
      "id": "default-cancel",
      "disposition": "must_preserve",
      "check": "unit",
      "selector": "cancel/default",
      "acs": ["AC-CANCEL-REPLACE"],
      "note": "默认策略中途取消的收敛行为"
    }, {
      "id": "new-policy-cancel",
      "disposition": "changed",
      "check": "unit",
      "selector": "cancel/new-policy",
      "note": "新策略取消语义明确改变"
    }, {
      "id": "legacy-timeout",
      "disposition": "known_defect",
      "check": "unit",
      "selector": "timeout/legacy",
      "note": "旧版已存在的超时泄漏，本次修复"
    }]
  }
}
```

字段语义：

- `disposition` 三选一，对应验收标准「区分必须保持、明确改变、已知缺陷」：`must_preserve` / `changed` / `known_defect`。
- `check` 必须指向项目配置里存在的检查名（命令、超时、环境都来自 `CheckSpec`，不新造命令通道）；`selector` 是传给该检查脚本的用例选择器，CLI 不透明解释、只做一致性比对。
- `acs` 可选，引用存在的需求 AC（复用 `validateInvariants` 的校验），把「必保行为」挂到验收条件上；缺省不引用。
- CLI 只校验结构与引用存在性，不判断 disposition 分得对不对——内容判断留给 QA。

### 3.3 基线运行：时机与来源（provenance）

`lauren change baseline run --id <change> --behavior <id> [--ref <sha>] [--source self|declared|external]`

- **开发前基线（preimplementation）**：不带 `--ref`，在**当前工作区**跑。仅当变更处于「明确需求」或「制定方案」时允许；记录当时的 HEAD 与候选指纹。进入实现与自验之后再不带 `--ref` 运行会被拒绝并指向 `--ref`——时机由 CLI 从变更阶段推导，**没有参数可以事后把记录标成开发前**。
- **事后对照（retrospective）**：带 `--ref <sha>`，CLI 用 `git worktree add .lauren/runtime/baseline-<id> <sha>` 建**隔离检出**跑同一检查命令，跑完保留目录与日志，不 reset、不 checkout、不清理开发者工作区。`--ref` 无法解析或不是提交 → 运行失败并记录原因，不产出基线。
- provenance 字段三件套：`provenance`（preimplementation / retrospective）、`recorded_stage`（记录时变更所处阶段）、`baseline_sha`。事后补跑**可以满足**必保门禁，但视图与证据永远标 `retrospective`，不伪造开发前记录（验收标准原话）。
- 记录内容（验收标准逐字要求）：基线 SHA、测试内容摘要（`test_digest`）、选择器、环境、实际执行用例清单、命令 argv、结果。日志走既有 evidence 目录与 digest/redact 机制。

**Runner 契约**（检查脚本的输出协议，复用 `lauren-class`/`lauren-stats` 的行协议风格）：

- `lauren-contract selector=<sel>` 后接若干 `lauren-test-file <path>`：CLI 自己哈希这些文件算 `test_digest`（路径 + 内容哈希排序后 sha256），脚本只声明、不自己算——摘要可独立复核。
- 每个用例一行 `lauren-case id=<id> status=pass|fail|skip [signature=<hex>]`。`signature` 是脚本对归一化失败输出（去时间戳/地址/临时路径）的哈希；CLI 原样记录，不理解语义。
- 环境无法运行（如端口被占）：脚本写 `lauren-class classification=environment_blocked` 并以约定退出码退出；该侧记为 environment_blocked，**不记通过、不记失败**，原因进记录。

### 3.4 同一测试契约：身份与失效

对照合法当且仅当两侧契约同一：

1. `selector` 字符串相等；
2. `test_digest` 相等；
3. 基线侧执行过的每个用例 ID 在候选侧都出现（候选**允许叠加新增用例**——基线允许叠加新增测试，但任何增删改都要重新跑基线换约，见下）；
4. 两侧都非全 skip，且两侧都不是 environment_blocked（否则按环境阻塞分类，不报兼容）。

违例处置：

- 选择器改变、用例缺失、任一侧全 skip → 对照结论为 `invalid`，**不得报兼容通过**（验收标准原话），`next` 点名哪条不符。
- 换测试、换选择器、换基线（`test_digest` 或 selector 变化）→ 旧对照全部失效，必须 `baseline run` 重新跑基线换约；旧基线与旧对照只读保留为历史，**替换后旧对照失效**（验收标准 AC4），新对照绑新契约。重新跑基线本身也要遵守 3.3 的 provenance 规则——进入实现后换约只能标 retrospective。

### 3.5 五种对照结果与证据要求

`lauren change baseline compare --id <change> [--behavior <id>]` 在当前候选上跑同一检查，与最新有效基线逐行为分类（另有 `compatible` 与 `invalid` 两个端态）：

| 分类 | 两侧结果 | 证据要求 | 门禁效果 |
|---|---|---|---|
| `compatible`（两侧同过） | 基线 pass、候选 pass | 两侧 run 记录 + 契约同一 | must_preserve 的通过路径 |
| `regression`（基线过候选败） | 基线 pass、候选 fail | 候选失败签名与日志 digest | **必保行为阻塞** Build→Accept |
| `historical_same_signature`（两侧同因失败） | 两侧 fail 且 signature 相等 | **签名相等是可追溯判据；同名失败不够** | 视为历史问题，不阻塞 |
| `unclassified_divergent_failure`（两侧异因失败） | 两侧 fail 但 signature 不等（或缺签名） | 自动判据不足，**必须人工判断**：`change baseline judge --verdict historical --reason ... --owner-confirmed`，判断绑对照 ID + 指纹 + generation（ACWaiver 模式） | 未判断前阻塞 |
| `environment_blocked`（环境阻塞） | 任一侧无法运行 | 记录无法运行的原因（端口冲突等），**不记作通过**；可说明原因后重跑或人工豁免 | 阻塞，原因可追 |
| `fixed`（候选修复） | 基线 fail、候选 pass | 两侧记录 | known_defect 的验证路径；must_preserve 行为出现 fixed 说明基线标记有误，提示修订方案 |

`changed` 行为不设门禁，只留对照记录。判断（judge）与豁免都走 owner-confirmed，agent 不得自行加参数——与 `change evidence reuse` 同一约定。

### 3.6 门禁行为

**Plan → Build（`gate()` StagePlan 分支，design review 检查之后）**：

1. 配置未启用或方案无 `compat` 段 → 不检查（兼容）。
2. required → 每个 `must_preserve` 行为要有一条**当前 generation 内有效**的基线记录；缺则阻塞并点名：「行为 default-cancel 声明为必须保持，但没有有效基线。用 change baseline run --behavior default-cancel 在实现前记录，或用 --ref 对精确旧版本补跑（将标为事后对照）」。advisory 只在 `next`/`status` 提示。
3. changed / known_defect 不强制基线。

**Build → Accept（`gate()` StageBuild 分支，Red 检查之前）**：仅当方案声明了 `compat.behaviors`：

- 每个 must_preserve 行为要有当前 generation、当前候选指纹下的对照结论；`compatible` / `historical_same_signature` / 已人工判断 historical → 放行；`regression` / `invalid` / `environment_blocked` / 未判断的异因失败 → 逐个点名阻塞，处置路径：修复候选、重跑对照、补人工判断，或 `change revise` 修订方案改 disposition（走既有 generation 推进，不新开通道）。
- 对照门禁是方案自己声明「必须保持」的事实核对，**两种 mode 都阻塞**（同 #45 scope 漂移的原则）。

### 3.7 失效链

- `change revise`（非纯文案）→ generation 推进 → 基线、对照、人工判断全部失效；修订可 `--reuse` 声明，复核复用走 `change evidence reuse --owner-confirmed`（扩展到基线记录名）。纯文案修订不动基线。
- checks/requirements/behavior_baseline 配置变化 → `syncCatalog` 既有链 → 证据作废。
- 契约变化（selector / test_digest / 用例集）→ 3.4：旧对照 `invalid`，重新跑基线换约。
- 基线 SHA 被 reset/rebase 抹掉 → 已生成的对照不失效（结果已是事实），但视图标注基线不可解析；重新跑基线走 `--ref` 换约。

### 3.8 兼容性

- 旧项目配置、旧历史 Change、无 `compat` 段的方案产物：行为逐字节不变。
- `behavior_baseline` 配置经 `omitempty` 进 `catalogBytes`：nil 时目录摘要与旧版一致；启用/修改走既有失效链并留历史事件。
- CLI 只做结构与明确规则检查（disposition 枚举、check 存在、契约同一、签名相等），不判断行为分类是否正确、不解析自然语言——与 #45 同一边界，文档写明。

## 4. 输入 / 输出

- **输入**：`lauren.project.json` 的 `behavior_baseline` 段；方案产物 `compat` 段；`change baseline run [--ref] [--source]` / `compare` / `judge` 三个子命令参数；git 只读命令（rev-parse、worktree add、status）；检查脚本在标准输出写的 `lauren-contract` / `lauren-test-file` / `lauren-case` / `lauren-class` 行。
- **输出**：`change advance` 的阻塞信息（缺基线 / 回归 / 契约失效 / 环境阻塞 / 待判断，逐条点名）；`status`/`next` JSON 增加 `behavior_baseline` 视图（`mode`、`behaviors[]`：disposition、基线 provenance 与 SHA、契约状态、对照分类、待办缺口）；基线记录与日志落在 `.lauren/` 下（runtime 已被候选指纹忽略），对照与判断写入 Change JSON。不新增外部副作用，绝不 reset 开发者工作区。
- **退出码**：沿用既有 `ExitOK/ExitUsage/ExitGate/ExitBlocked`；环境阻塞的运行记 blocked，不算通过。

## 5. Red / Green 用例（临时 Git 仓库，覆盖验收标准 AC4）

**Red（先红后绿，实现前捕获失败证据）**：

1. required 模式声明 must_preserve 无基线 → plan→build 被拒，点名行为与补跑命令。
2. 基线 pass、候选 fail（regression）于 must_preserve → build→accept 被拒。
3. 选择器改后再 compare → `invalid`，不报兼容通过。
4. 基线用例在候选缺失 / 候选全 skip → `invalid`。
5. 两侧异因失败未人工判断 → 被拒；judge 不带 `--owner-confirmed` → 被拒。
6. 进入实现后不带 `--ref` 跑基线 → 被拒并指向 `--ref`（事后不能伪造开发前记录）。

**Green**：

7. 默认取消行为保持：基线 pass + 候选 pass → compatible 放行（issue 复盘案例的正向形态）。
8. 新策略行为声明 changed、候选行为改变 → 放行，对照记录留痕。
9. 两侧端口冲突 → environment_blocked，不记通过，原因可追；端口释放后重跑转 compatible。
10. 接手已有代码：`--ref <旧版 sha>` 隔离 worktree 补跑 → provenance=retrospective，满足必保门禁且标记不消失；开发者工作区 HEAD 与未提交改动全程不动。
11. 两侧同因失败（signature 相等）→ historical，must_preserve 放行。
12. 异因失败 + owner-confirmed judge historical → 放行；之后 revise 推进 generation → 判断失效需重新记录。
13. 替换测试后重新 baseline run 换约：旧对照 `invalid` 留历史，新对照放行。
14. 兼容：无 `behavior_baseline` 配置 + 无 `compat` 产物 → 全部既有测试不变。

另补：结构校验（submit 与 revise 两条路径拒绝坏结构：disposition 非法、check 不存在、acs 引用不存在）、契约 digest 单元测试、全 skip 两侧各自出现、基线 SHA 不可解析、advisory 模式缺基线放行但对照回归仍阻塞。

## 6. 实现（对应代码，评审后才动工）

1. `model.go`：`Project.BehaviorBaseline *BehaviorBaselineConfig`；`Change.Baselines []BaselineRecord`、`Change.Comparisons []BaselineComparison`、`Change.BaselineJudgments []BaselineJudgment`。
2. `internal/core/baseline.go`：`validateCompat`、`baselineGaps`、`runBaseline`（worktree 隔离 + runner 协议解析 + test_digest 计算）、`compareBaseline`（契约核对 + 五种分类）、judge 绑定与失效。
3. `gates.go`：StagePlan 挂缺基线检查；StageBuild 挂对照分类检查；`nextActions` 点名。
4. `cli.go` / `revise.go`：`change submit`/`change revise` 方案校验处挂 `validateCompat`；新增 `change baseline run|compare|judge` 子命令。
5. `fingerprint.go`：`catalogBytes` 纳入 `behavior_baseline`。
6. `store.go`：配置合法性校验（mode 枚举）。
7. 测试：`baseline_test.go` 覆盖第 5 节全部用例（临时 Git 仓库）。
8. `examples/behavior-baseline/`：可运行示例（默认取消保持 / 新策略改变 / 端口冲突 / 换约失效四个场景）。
9. `skills/lauren-workflow/SKILL.md` 与 `docs/v0.1.md`：Agent 操作说明（何时跑基线、provenance 不可伪造、环境阻塞不算通过、judge 要 owner 自己确认）。

## 7. 消融实验

见 PR 正文的消融实验章节：基线与完整候选用同一套测试、输入、环境，在隔离 worktree 逐个摘除组件——① Plan→Build 缺基线门禁；② Build→Accept 对照分类门禁；③ 契约同一性检查（selector/digest/用例集/全 skip）；④ provenance 推导与 retrospective 标记；⑤ revise 失效挂接；⑥ status/next 点名。每组记录命令、SHA、摘除前后结果，恢复后复跑确认因果。

## 8. 明确不做

- 不做语义判断：CLI 不评估 disposition 分类是否正确、不解析失败日志内容（签名由脚本算，CLI 只比对相等性）。
- 不改 `change revise` 的 impact 语义；不新开证据处置通道（复用、豁免、人工判断都挂既有模式）。
- 不强制所有变更声明 `compat`；未启用时零成本。
- 不做跨仓库/跨服务的行为基线；基线只覆盖本仓库检查可达的行为。
- 不自动清理隔离 worktree 之外的任何东西；隔离检出目录的保留与清理由后续 issue 决定，本次只保证不触碰开发者工作区。
