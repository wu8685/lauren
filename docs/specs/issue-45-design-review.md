# SDD：lauren #45 —— 制定方案阶段的最小改动 / 复用 / 新增状态设计审查

- 目标仓库：`wu8685/lauren`
- 基线：`main @ a83c4eb46070ca0bbbdd3b1fa6f0e221d78d1fb9`
- 状态：已由 owner 评审通过并实现（PR 见 issue #45 链接）

## 1. 背景与问题

方案阶段现有结构约束只有 `approach` / `risks` / `prechecks` 三个非空字段（`internal/core/gates.go` 的 `validateArtifact`）。"风险已描述"回答不了"这次改动是否需要新的执行者"——issue 里的复盘案例：一次只该改停止顺序的需求，曾被做成第二控制器 + 第二把锁 + 持久化操作状态，交错执行留下无人恢复的对象；正确答案只是在既有逻辑里加一个策略分支。

要补的不是"写更多文档"，而是**结构化的设计审查**：当方案声明新增高风险元素（持久状态、锁、控制器、共享数据写入者）时，必须先回答"为什么不能复用既有职责"，并声明允许变更的范围，供实现阶段对照。

## 2. 既有机制与具体复用点（不新造轮子）

| 需求 | 既有机制 | 复用方式 |
|---|---|---|
| 方案产物结构校验 | `validateArtifact` + `validateInvariants`（`gates.go`、`ac.go`），`change submit`/`change revise` 都已挂 | 新增 `validateDesignReview`，与 invariants 并列挂在同一处（submit 与 revise 两条路径） |
| 方案阶段门禁 | `gate()` 的 `case StagePlan` | 在 `revisionBarrier` 之后加 design review 缺项检查，走同一个 `(string, []string)` 返回 |
| `next` 点名缺项 | `nextActions` 已有按缺口点名的模式（AC 缺口、`pending_reuse`） | 复用同一模式列出 design review 具体缺项与范围漂移 |
| "明确不变的行为" | 方案产物已有 `invariants` 字段（引用不存在的 AC 会被拒绝） | **直接复用**，不新增"不变行为"字段 |
| 实现超出声明范围 | `change revise` 修订机制：impact 策略、generation 推进、证据失效、回到实现与自验 | scope 漂移的唯一消解路径是修订方案（或回退越界改动），完全沿用 #33，不新开处置通道 |
| 候选文件清单 | `fingerprint.go` 的 `parsePorcelainZ` / `ignoredCandidate` / `skipPath` | scope 对照用同一套忽略规则，`.lauren/`、runtime 不算越界 |
| 配置变更失效 | `catalogHash` 对检查/要求目录做摘要（`fingerprint.go` 的 `catalogBytes`） | `design_review` 配置加入 `catalogBytes`（`omitempty`，nil 时摘要不变化），启用/修改即走既有"目录变了证据作废"链 |
| 向后兼容 | ACs、`requires_report` 等先例：字段缺失 = 旧行为完全不变 | 同一模式 |

## 3. 设计

### 3.1 项目配置（`lauren.project.json`，可选）

```json
"design_review": {
  "mode": "required",
  "triggers": ["persistent_state", "lock", "controller", "shared_writer"]
}
```

- `mode: advisory`：`status`/`next` 提示缺项但不阻塞推进；"普通提示不能冒充强制门禁"。
- `mode: required`：缺项阻塞「制定方案 → 实现与自验」。
- `triggers` 是项目自定义的高风险类别词表（示例给四个，项目可增删）。CLI 只做结构匹配，不内置领域语义。
- 省略整个 `design_review` 字段 = 不启用：门禁、提示和视图都不产生。

### 3.2 方案产物扩展（全部可选，缺省 = 旧行为）

```json
{
  "approach": "...", "risks": [...], "prechecks": [...],
  "invariants": [...],
  "design": {
    "additions": [{
      "kind": "persistent_state",
      "summary": "OperationJob 操作状态记录",
      "existing_responsibilities": "既有 controller X 已负责生命周期对账……",
      "alternatives": ["在既有 reconcile 中增加策略分支（最小方案）"],
      "rationale": "选择新增状态而非最小方案的理由……",
      "write_owner": "...", "cleanup_owner": "...", "migration": "..."
    }],
    "scope": { "allow": ["internal/controller/**"], "deny": [] }
  }
}
```

字段语义：

- `additions`：方案**声明**的新增元素。`kind` 命中 `triggers` 时，`existing_responsibilities`（复用分析）、`alternatives`（至少一条最小替代）、`rationale`、`write_owner`、`cleanup_owner`、`migration` 必填（`cleanup_owner`/`migration` 可填 `not_required: <理由>`，不允许空白——对应验收标准"写入和清理责任或迁移路径"）。
- 未命中 trigger 的 `additions` 项：只要求 `summary`，不写长文。
- `scope.allow`：允许变更的仓库相对路径 glob 集合。`deny` 显式禁区（命中即漂移）。两者都省略或都为空 = 不做 scope 对照（保持旧行为）。glob 语义：`**` 跨任意级目录（`**/` 含零级），`*` 匹配单段， `?` 匹配单字符，其余字符按字面处理，整体锚定。
- 注意：lauren 的产物文件（如 `artifacts/`）属于候选（计入指纹）。声明 `allow` 白名单时应包含产物目录，否则提交实现产物本身会被记为漂移。

### 3.3 门禁行为

**Plan → Build（`gate()` StagePlan 分支）**：

1. 配置未启用 → 不检查（兼容）。
2. advisory → 不影响返回；`next`/`status` 附提示。
3. required → 对每个命中 trigger 的 addition 校验必填字段；缺项按名列出（"additions[0]（persistent_state）声明新增高风险元素，缺 existing_responsibilities、migration。先回答为什么既有职责不能复用、写入和清理谁负责、迁移路径是什么"），阻塞推进，`next` 点名同样缺项。填写完整 → 放行。

**Build → Accept（scope 对照）**：仅当方案产物声明了 `scope`：

- 以方案冻结时记录的候选基线为基准（提交方案产物时记录当时的 HEAD 与未提交改动清单；冻结时已存在的未提交改动属于基线）。之后相对基线的**已提交与未提交**候选变化里，凡命中 `deny` 或不匹配 `allow` 的文件即 **scope drift**。
- 有漂移 → 阻塞离开实现与自验，逐个列出越界文件与处置路径：**回退越界改动，或 `change revise --stage 制定方案 --impact implementation` 修订方案扩大声明范围**。修订走既有 generation 推进与证据失效，并按新方案重新冻结基线。重新冻结保留旧基线提交，**只把匹配新 scope 的未提交改动并入豁免**；不匹配新 scope 的既有越界改动继续报漂移，直到被回退或被新 allow 覆盖——修订动作本身不能消除漂移，否则 `design.scope` 声明会与事实脱节（评审实证过的缺陷）。只改 build 阶段 summary 文本**不**清除漂移（漂移由文件事实驱动，不由文本驱动）——满足"不能靠补一句 summary 消除差异"。越界文件已提交也不能漏报：冻结时还没有提交的空 HEAD 基线，把 HEAD 跟踪的全部文件都当作冻结后的已提交变化。
- scope 漂移是方案自己声明范围的事实核对，**不受 mode 软化**：`advisory` 只软化「缺项论证」门禁，两种 mode 的漂移都阻塞。
- 基线无法解析（提交被 reset/rebase 抹掉、旧版本未记录基线）→ 阻塞并说明原因，指向用 `change revise` 重新冻结，不静默放行；此时整体重记基线是恢复路径。`copy`（纯文案）修订不重新冻结基线。

### 3.4 兼容性

- 旧项目配置、旧历史 Change、无 `design` 字段的产物：行为逐字节不变（可选字段缺失即跳过）。
- `design_review` 配置经 `omitempty` 进入 `catalogBytes`：nil 时目录摘要与旧版一致；启用/修改本身即走既有失效链并留历史事件。
- CLI 只检查结构与明确规则，不声称能判断方案正确性；`additions` 是否如实声明超出 CLI 能力，由 QA 与 scope 对照兜底，文档明确写出这一边界。

## 4. 输入 / 输出

- **输入**：`lauren.project.json` 的 `design_review` 段；方案产物 JSON 的 `design` 段；git 候选文件清单（只读）。
- **输出**：`change advance` 的缺项/漂移阻塞信息；`status`/`next` JSON 增加 `design_review` 视图（`mode`、`gaps`、`scope_drift`、`scope_baseline_error`）。不写共享状态，不新增外部副作用。

## 5. Red / Green 用例

**Red（先红后绿，实现前已捕获失败证据）**：

1. required 模式下声明 `persistent_state` 缺复用分析 → plan→build 被拒，错误点名缺 `existing_responsibilities`。
2. 声明新状态但 `cleanup_owner` 空白字符串 → 被拒（空字符串不算填写）。
3. scope 声明为 `internal/a/**`，候选改了 `internal/b/x.go`（未提交与已提交两种）→ build→accept 被拒并点名该文件。
4. 只改 summary 产物文本后再推进 → 漂移仍在。

**Green**：

5. 最小策略扩展（无 additions、无 scope）→ 与旧行为一致放行。
6. 合理新增状态（必填全齐，含 `not_required: <理由>` 的 migration）→ 放行。
7. scope 漂移后 `change revise --impact implementation` 扩大声明 → 证据失效（generation 推进）、漂移消除。
8. advisory 模式缺项 → 放行但 `next` 有提示、`status` 视图可追。
9. 兼容：无 `design_review` 配置 + 无 `design` 产物 → 全部既有测试不变。

另补：结构校验（submit 与 revise 两条路径都拒绝坏结构）、deny 压过 allow、只声明 deny、基线缺失/不可解析/空 HEAD 三种异常、glob 匹配单元测试；review 后补的对照用例：不扩大声明范围的修订**不**消除漂移（未提交与已提交两种，对照 Green 7）、copy 修订保留旧基线、advisory 模式下 scope 漂移仍阻塞、空 HEAD 基线下冻结后提交的越界文件不漏报。

**三组验收测试**对应 issue AC4：最小策略扩展（5）、合理新增状态（6）、缺失论证（1–4）。

## 6. 实现（对应代码）

1. `model.go`：`Project.DesignReview *DesignReviewConfig`、`Change.ScopeBaseline *ScopeBaseline`。
2. `internal/core/design_review.go`：`validateDesignReview`、`designReviewGaps`、`scopeDrift`、`captureScopeBaseline`、`scopeGlobMatch`。
3. `gates.go`：StagePlan 分支挂缺项检查；StageBuild 分支挂 scope drift 检查；`nextActions` 点名。
4. `cli.go` / `revise.go`：`change submit`/`change revise` 的方案校验处挂 `validateDesignReview`（与 `validateInvariants` 同位），方案冻结时记录候选基线。
5. `fingerprint.go`：`catalogBytes` 纳入 `design_review`。
6. `store.go`：`design_review` 配置合法性校验。
7. 测试：`design_review_test.go` 覆盖第 5 节全部用例。
8. `examples/design-review/`：可运行示例（正反两例）。

## 7. 消融实验

见 PR 正文的消融实验章节：基线与完整候选用同一套测试、输入、环境，在隔离 worktree 逐个摘除组件（缺项门禁 / 漂移门禁 / next·status 点名 / advisory 分支 / revise 路径挂载），记录命令、SHA、摘除前后结果，恢复后复跑确认因果。

## 8. 明确不做

- 不做语义判断（CLI 不评估方案优劣、不解析自然语言）。
- 不改 `change revise` 的 impact 语义；不新增处置通道。
- 不强制所有变更写 `design`；不启用时零成本。
