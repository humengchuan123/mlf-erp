# Stage 4B-2A 报告：贷项退款审批

> 日期：2026-12-24
> 分支：`stage-4b2a-refund-approval`
> 功能/修复 HEAD：`e53fda0`（功能 `dbbcdcf`/`d35c68f`/`fefd72f`；审核修复 `026acba`、`bdfc184`；测试补充 `e53fda0`）
> 设计：`docs/superpowers/specs/2026-12-24-stage-4b2a-refund-approval-design.md`
> 计划：`docs/superpowers/plans/2026-12-24-stage-4b2a-refund-approval.md`
> 状态：实现、单元测试、专用库接口测试、脚本、文档、干净库回归与数据核对完成；最终规格审核 **SPEC COMPLIANT**、质量审核 **APPROVED**，无阻塞问题；待用户审阅。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 32：审批流程/请求支持 `document_type=credit_note_refund`；审批请求增加执行字段；退款状态扩展为 `pending_approval/posted/rejected/cancelled`，增加同一贷项单最多一个待审批退款的部分唯一索引。
- matching `credit_note_refund` 流程的退款先创建 `pending_approval` 退款行和审批请求，不改变贷项余额、不生成 GL 凭证，返回 202 待审批响应。
- 无匹配流程保持原有立即退款行为，返回 200 贷项详情。
- 新增通用审批动作 `POST /approvals/requests/:id/approve|reject|execute` 与执行器注册表；仅已注册执行器的类型可用，订单类型返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`。
- 最终通过执行退款单事务：锁定退款/贷项、按执行时余额重算本位币分摊、更新退款 `posted` 与贷项余额、生成 `credit_note_refund` GL 凭证；重复执行幂等。
- 拒绝执行器把退款行置 `rejected`，无余额/GL 副作用；拒绝后同一贷项可重新申请。
- 存在 `pending_approval` 退款时，该贷项单手工抵用返回 409 `REFUND_APPROVAL_PENDING`（拒绝后恢复可抵用）。
- 通用审批动作按路径中的请求 ID 绑定审批请求，旧请求 ID 不能审批同一单据的新 pending 退款。
- 执行失败（如 GL 期间关闭）记录 `execution_status=failed`/`execution_error`，审批保持 `approved` 且退款保持 `pending_approval`，返回 200；修复后可 `/execute` 重试且不重复退款/凭证。
- 审批请求 DTO 在列表/详情/待办返回 `execution_status`、`execution_error`、`executed_at`、`executed_by`。
- 审批流配置支持“贷项退款”；SDK、OpenAPI 1.7.0、前端流程页/待办页/贷项页同步。
- 本次 Task 6 提交新增 `tests/api/stage4b2a_test.go`、`scripts/test/stage4b2a-api.ps1`、`package.json` 脚本 `test:api:stage4b2a`、README/approval/finance 文档、路线图状态和本报告；**不修改生产代码、SDK、OpenAPI 或前端**。

### 1.2 非目标（Stage 4B-2B）

- 收付款反核销审批、销售发货/采购收货审批、销售/采购退货审批、期间重开审批。
- 并行/会签/或签、委托、转办、升级、超时提醒、通知、审批版本历史。
- 申请人撤回端点、退款撤销/反冲/已过账退款取消。
- 贷项退款专用财务审批权限（沿用 `system.approval.act` + 步骤审批人校验）。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计/计划 | `68f34bf` |
| 迁移 32、审批模型/执行器/通用动作 | `dbbcdcf` |
| 财务退款准备/执行/拒绝、HTTP 接入 | `d35c68f` |
| SDK/OpenAPI/前端 | `fefd72f` |
| 审核修复：通用动作绑定请求 ID / 待审批退款阻止抵用 | `026acba`、`bdfc184` |
| 接口测试、脚本、文档、路线图、报告 | `98f9a99` `test(stage-4b2a): add refund approval tests and docs` |
| 质量复核补充：并发/抵用阻断测试、Stage 4C 分页修复、报告更新 | 本次提交 `test(stage-4b2a): cover concurrent refunds and allocation blocking` |

## 2. 数据模型与迁移 32

- `approval_flows.document_type`、`approval_requests.document_type` CHECK 允许 `sales_order`、`purchase_order`、`credit_note_refund`。
- `approval_requests` 增加：
  - `execution_status text NOT NULL DEFAULT 'none'`，CHECK in (`none`,`executed`,`failed`)。
  - `execution_error text NOT NULL DEFAULT ''`。
  - `executed_at timestamptz NULL`、`executed_by uuid NULL`。
- `finance_credit_note_refunds.status` CHECK 允许 `pending_approval`、`posted`、`rejected`、`cancelled`。
- 部分唯一索引 `finance_credit_note_refunds_pending_idx (tenant_id, credit_note_id) WHERE status='pending_approval'`。
- 迁移 Down 在存在待审批/拒绝/取消退款或非 `none` 执行状态、或使用 `credit_note_refund` 的流程/请求时拒绝回滚；删除执行列、索引并恢复旧 CHECK。

## 3. 流程、接口与事务

### 3.1 退款申请

`POST /api/v1/finance/credit-notes/:id/refunds`（权限 `finance.credit_note.refund`，受 Stage 4A `Idempotency-Key` 保护）：

1. `PrepareRefund` 事务锁定贷项单，校验 `status=open`、剩余原币足够、退款日期/方式/汇率与现金本位币非零，生成退款编码，插入 `pending_approval` 退款行（`voucher_code=''`，预估 `base/cash/fx`）；不更新贷项余额、不生成凭证。
2. 创建审批请求：`document_type=credit_note_refund`、`document_id=退款行ID`、`document_code=退款编码`、`requested_by=当前用户`，金额/本位币/币种/组织来自退款行与贷项。
3. 无匹配流程：同一请求内执行退款，返回 200 贷项详情；执行失败取消 pending 退款并返回原错误。
4. 匹配流程：返回 202 `RefundPendingResponse`（`status=pending_approval`、`credit_note_id/code`、`refund_id/code`、`amount`、`currency`、`approval_pending=true`）。
5. 已有待审批退款：部分唯一索引冲突映射为 409 `REFUND_APPROVAL_PENDING`。
6. 创建审批请求失败：取消 pending 退款并返回错误。

### 3.2 通用审批动作

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/approvals/requests/:id/approve` | `system.approval.act` | body `{comment?}`；审批当前步骤，最终通过调用 `ExecuteApproved` |
| POST | `/api/v1/approvals/requests/:id/reject` | `system.approval.act` | body `{comment}`；空意见 400 `REASON_REQUIRED`；拒绝并调用 `ExecuteRejected` |
| POST | `/api/v1/approvals/requests/:id/execute` | `system.approval.act` | 仅 `approved` 且未 `executed` 时重试 `ExecuteApproved`；已执行幂等返回当前请求 |

- 执行器注册表 `approvalapp.ExecutorRegistry` 按 `domain.DocumentType` 查找；当前仅注册 `credit_note_refund`。未注册类型（销售/采购订单）调用任一通用端点返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`，不写动作、不改请求/订单；订单继续使用专用订单端点。
- 非最终步骤审批返回 200 `status=pending`、`execution_status=none`，不调用执行器。
- 最终通过：执行器成功 -> `execution_status=executed`、`executed_at/by` 记录、`execution_error=''`；失败 -> `execution_status=failed`、`execution_error` 记录、不写 `executed_at/by`，请求状态仍 `approved`，响应 200。
- 拒绝：执行器成功 -> 请求 `rejected` + `execution_status=executed`；失败记录 `failed`。
- 审批引擎自批/步骤审批人/角色成员/超级管理员兜底不变；自批校验先于步骤审批人校验。

### 3.3 退款执行、拒绝与重试

- `ExecutePendingRefund` 单事务：锁退款行（必须 `pending_approval`；已 `posted` 幂等返回；其它状态 `ErrRefundNotPending`），锁贷项单校验 `status=open`、剩余原币/本位币足够，按执行时余额重算 `base_amount/cash_base_amount/fx_adjustment`，更新退款 `posted` + `voucher_code`、更新贷项 `refunded_*`/`remaining_*`/状态，调用 `PostCreditNoteRefund` 生成凭证；任一步失败整体回滚。
- 审批执行失败只记录审批请求执行状态，回滚退款/余额/凭证；修复原因（期间重开等）后 `/execute` 重新生成凭证号并执行成功；重复 `/execute` 对已执行请求直接返回当前请求，不重复凭证/退款。
- 拒绝执行器将 `pending_approval` 退款置 `rejected`；不改变贷项与 GL；拒绝后退款行仍出现在贷项详情中（`cancelled` 行不返回）。
- 待审批退款阻止贷项抵用：`Allocate` 锁定贷项后检查是否存在 `pending_approval` 退款，存在则返回 409 `REFUND_APPROVAL_PENDING` 且不写抵用行/不更新余额；拒绝退款后可正常抵用。
- 错误映射：409 `REFUND_APPROVAL_PENDING`、`REFUND_NOT_PENDING`（另有 `CREDIT_NOTE_CLOSED`/`OVER_REFUND`/`PERIOD_CLOSED` 等沿用）；400 `APPROVAL_EXECUTOR_NOT_FOUND`/`REASON_REQUIRED`；403 `NOT_APPROVER`/`SELF_APPROVAL`/`FORBIDDEN`；409 `NO_PENDING_APPROVAL`/`INVALID_STATUS`/`APPROVAL_NO_APPROVER`。

### 3.4 权限、SDK、OpenAPI、前端

- 审批流程/待办/历史读取：`system.approval.read`；流程配置：`system.approval.write`；通用审批动作：`system.approval.act`；贷项退款：`finance.credit_note.refund`。
- SDK `approvalApi` 增加通用 `approveRequest/rejectRequest/executeRequest`，类型增加 `credit_note_refund` 与执行字段；`financeApi.creditNotes.refund` 返回 `CreditNote | RefundPendingResponse`。
- OpenAPI 1.7.0 增加通用审批路径、执行字段、文档类型/退款状态枚举与 202/409 响应。
- 前端流程配置支持“贷项退款”；待办页使用通用动作并展示执行状态/错误及重试；贷项页处理 202 待审批提示与状态标签。

## 4. 测试结果

### 4.1 单元测试

- `go test ./... -count=1` 全部通过（包含 `internal/modules/approval/app`、`domain`、`http`、`infra/postgres` 与 `internal/modules/finance/app`、`domain`、`infra/postgres` 的既有及本阶段测试）。

### 4.2 专用库接口测试

命令：`pnpm test:api:stage4b2a`（专用库 `mlf_erp_stage4b2a_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18100，运行 `TestStage4B2A`）。质量复核补充测试后连续两次通过：

| 运行 | TestStage4B2A | 结果 |
|---|---|---|
| 第一次 | 5.87s | PASS（包耗时 5.936s） |
| 第二次 | 5.77s | PASS（包耗时 5.834s） |

`TestStage4B2A` 共 15 个顶层子测试 + 1 个嵌套子测试，全部通过：

1. `no flow refunds immediately`：无流程退款 200 贷项详情，退款 posted、余额扣减、`credit_note_refund` 凭证平衡（借 1122 1 / 贷 1002 1），无审批请求/待办。
2. `flow creates pending refund without side effects`：admin 审批步骤流程下 demo_admin 退款 202 pending；响应字段、贷项余额/状态不变、pending 退款行无凭证、审批请求 `execution_status=none`、待办含 `credit_note_refund`、无 GL 凭证。
3. `admin approves and executes refund`：demo_admin 自批返回 403 `SELF_APPROVAL`；admin 通用 approve 返回 200 `approved/executed`、记录 `executed_by/executed_at`、退款 posted、贷项余额 90、唯一平衡凭证、待办消失；重复 `/execute` 幂等。嵌套 `wrong approver and non-final approval`：创建仅有 `system.approval.read/act` 的非超管审批人（self scope，步骤 2），错误步骤审批返回 403 `NOT_APPROVER`；步骤 1 admin 通过返回 `pending`、`current_step=2`、`execution_status=none` 且无余额/凭证副作用；步骤 2 审批人通过后执行退款并生成凭证。
4. `reject marks refund rejected`：空拒绝意见 400 `REASON_REQUIRED`；admin reject 200 `rejected/executed`；退款 rejected、凭证号为空、无凭证、贷项余额不变、待办消失；拒绝后再次 approve 409 `INVALID_STATUS`。
5. `stale request id cannot approve newer pending refund`：旧请求被拒绝后同一贷项新建 pending 退款请求，使用旧请求 ID approve 返回 409 `INVALID_STATUS`/`ALREADY_ACTED`，新请求保持 pending、无动作、无执行副作用（验证通用动作按路径请求 ID 绑定）。
6. `self approval blocked`：仅申请人用户步骤的流程在申请阶段返回 409 `APPROVAL_NO_APPROVER`（退款被取消且详情隐藏）；两步流程跳过申请人步骤（记录 `skip` 动作）、demo_admin 通用 approve 返回 403 `SELF_APPROVAL`、admin 通过后执行退款并记录 skip/approve 动作。
7. `duplicate pending refund rejected`：同一贷项第二次退款 409 `REFUND_APPROVAL_PENDING`；拒绝后可重新申请并审批通过，旧退款 rejected 无凭证、新退款 posted 有凭证。
8. `execution failure can be retried`：关闭当前 GL 期间后 admin 通过 -> 200 `approved/failed`、`execution_error` 非空、退款仍 pending、余额/凭证不变；重开期间 `/execute` -> 200 `approved/executed`、退款 posted、余额 90、唯一凭证；再次 `/execute` 幂等不新增凭证/退款、`executed_at` 不变。
9. `generic action refuses order requests`：启用销售订单流程后提交订单 pending，admin 对订单请求调用通用 approve/reject/execute 均 400 `APPROVAL_EXECUTOR_NOT_FOUND`，无动作/订单仍 submitted；取消订单取消请求并停用流程。
10. `permissions`：demo_dept 通用 approve/reject/execute、流程列表、待办、请求列表、贷项退款均 403 `FORBIDDEN`；admin 流程列表与贷项读取正常。
11. `idempotency`：相同 `Idempotency-Key` 两次 POST 退款均返回 202 且 `refund_id/refund_code/status` 一致；仅一条 pending 退款行和一个审批请求；无凭证；拒绝清理后无 pending。
12. `execution fields and list contract`：请求详情/列表/过滤列表包含 `execution_status/execution_error/executed_at/executed_by` 与数组字段；通过/拒绝/重试请求字段与动作一致；审计日志包含 `finance.credit_note.refund`、`finance.credit_note.refund_request`、`approval.request.approve`、`approval.request.reject`、`approval.request.execute`。
13. `pending refund blocks credit note allocation`：高优先级 `credit_note_refund` 流程下 demo_admin 申请 1.00 退款 pending 后，对该贷项抵用新建未付发票返回 409 `REFUND_APPROVAL_PENDING`，贷项剩余/已抵用、抵用行与候选发票已冲金额均不变；admin 拒绝退款后重新抵用 10.00 成功（剩余 90.0000、已抵用 10.0000、抵用行 1 条、发票已冲 10.00/未收 190.00/`partially_paid`）。
14. `concurrent duplicate refunds and approvals`：两个 goroutine 并发申请同一贷项退款，结果恰好一个 202 pending + 一个 409 `REFUND_APPROVAL_PENDING`/`CREDIT_NOTE_CLOSED`，仅一条 pending 退款行、余额不变、无凭证；从待办取请求 ID 后两个 goroutine 并发审批，结果恰好一个 200 `approved/executed` + 一个 409 `INVALID_STATUS`/`ALREADY_ACTED`/`NO_PENDING_APPROVAL`；余额仅扣减一次（90.0000）、仅一条 posted 退款、唯一凭证且借贷平衡（借 1122 10 / 贷 1002 10）、无重复 GL 来源、待办消失。
15. `cleanup`：全部创建的审批流停用（`credit_note_refund` 流程均 inactive）、无 pending 退款审批、当前期间恢复 open。

> 测试实现说明：
> - 设计 §10.2 将 demo_admin 审批简写为 403 `NOT_APPROVER`；实际引擎先校验“申请人不能审批自己的请求”，且 demo_admin 是该退款申请人（同时为超级管理员），因此该断言实际为 403 `SELF_APPROVAL`。独立非超管审批人用例单独断言了 403 `NOT_APPROVER`。
> - 仅申请人用户步骤的流程创建请求时按既有 `ResolveApprovalSteps` 规则返回 409 `APPROVAL_NO_APPROVER`；两步混合流程覆盖了跳过申请人步骤与通用动作 403 `SELF_APPROVAL`。
> - 贷项单测试 helper 先付清发票再退货，使退货贷项保持 `open`（剩余 100.0000）；若直接对未付发票退货，贷项会自动冲减为 `applied`，无法退款。
> - 并发测试的 goroutine 只调用 `stage4BRawPost` 并通过结果切片/通道收集，不在 goroutine 内调用 `t.Fatal`；审批用例同时覆盖了请求 ID 绑定修复。

### 4.3 干净库 Stage 3B–4B2A

数据库：`mlf_erp_stage4b2a_clean`；迁移 32 + seed + demo；独立 API 端口 18098：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，包耗时 `51.376s`，17 个顶层测试全部通过：

- Stage3B、3BAnonymous、3C、3D、3E、3F、3G、3H、3I、3J、3K
- Stage4A、4B2A、4B、4C2、4C2B、4C
- `TestStage4B2A` 5.65s PASS（15 顶层 + 1 嵌套子测试）
- `TestStage4C` 3.62s PASS；其中 `increase_avg_cost_posts_balanced_voucher`、`decrease_avg_cost_posts_reverse_voucher` 通过新增 `stage4CFindAdjustmentTransaction` 跨页查找交易（修复库存流水超过 200 行时第一页漏查的问题），断言未放宽。

### 4.4 数据核对

以下为全链路干净库测试结束后的数据库查询结果（包含 Stage 3J/4A/4B 等既有阶段的退款与审批数据）：

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 32，`dirty = false` |
| 退款行状态分布 | `posted` 24、`rejected` 5、`cancelled` 2、`pending_approval` 0 |
| 同一贷项重复 `pending_approval` | 0 |
| 凭证不变量违反（posted 无凭证或非 posted 有凭证） | 0 |
| posted 退款缺少对应 `credit_note_refund` 凭证 | 0 |
| `credit_note_refund` 凭证无对应退款或凭证号不一致 | 0 |
| `approval_requests`（`credit_note_refund`） | approved/executed 7、rejected/executed 5、failed 0、pending 0 |
| approved+executed 缺少 `executed_by/executed_at` 或含错误 | 0 |
| 待审批退款审批请求 | 0 |
| 重复 GL 来源 `(tenant_id, source_type, source_id)`（非空来源） | 0 |
| 贷项退款重复凭证（按来源单号计数） | 0（每个退款来源恰好 1 张凭证） |
| 负库存余额 / 负贷项金额 | 0 / 0 |
| 贷项余额不变量 `applied+refunded+remaining=amount`（原币/本位币）违反 | 0 |
| 审计日志 | `finance.credit_note.refund` 17、`finance.credit_note.refund_request` 12、`finance.credit_note.allocate` 14、`approval.request.approve` 8、`approval.request.reject` 5、`approval.request.execute` 1 |
| GL 当前期间（2026-12） | `open`（测试结束前已重开；全链路其他阶段保留自身历史关闭期间） |
| 成本期间快照/差异/冲回（4C2B 回归） | 由既有 Stage 4C2B 清理与报告覆盖；本阶段无新增异常 |

说明：

- `cancelled` 的两行包含本阶段“仅申请人步骤”申请失败产生的取消退款以及既有阶段产生的取消退款；均无凭证且不参与 pending 唯一索引。
- 本阶段执行失败用例最终重试成功，因此结束时不存在 `failed` 状态请求；失败状态已在子测试 8 的响应、详情和列表中验证。
- 退款/审批/抵用审计计数为全库全链路汇总，包含既有 Stage 3J 抵用、Stage 3J/4A 退款审计和 Stage 4B 订单审批审计；本阶段新增的抵用阻断后成功抵用与并发测试计入其中。
- 干净库全链路中 Stage 4C 的库存流水已超过 200 行，`stage4CFindAdjustmentTransaction` 跨页找到成本调整流水，`increase_avg_cost_posts_balanced_voucher` 与 `decrease_avg_cost_posts_reverse_voucher` 均通过且原有金额/凭证/余额断言保持不变。

## 5. 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go test ./... -count=1` | 全部通过 |
| `go vet ./...` | 通过 |
| `go vet -tags=integration ./tests/api` | 通过 |
| `go test -tags=integration ./tests/api -run '^$'` | 编译通过 |
| `npx -y yaml@2 valid api/openapi.yaml` | 通过 |
| `pnpm typecheck:web` | 通过 |
| `pnpm test:frontend` | `Frontend completeness check passed.` |
| `pnpm build:web` | 通过（仅既有 chunk-size 警告） |
| `git diff --check` | 无空白错误 |

## 6. 审核状态与重点关注

- **最终规格审核：SPEC COMPLIANT；最终质量审核：APPROVED。** 审核确认：通用审批动作绑定路径请求 ID（旧请求 ID 不能审批新 pending 请求）；待审批退款阻止贷项抵用；并发重复退款与并发审批只成功一次、不重复退款/凭证；Stage 4C 交易跨页查找修复后干净库全链路通过。
- 审核修复提交：`026acba`（request ID 绑定）、`bdfc184`（抵用阻塞）、`e53fda0`（并发/抵用测试与 Stage 4C 分页）；实现代码 `dbbcdcf`/`d35c68f`/`fefd72f`。
- 建议审核重点关注：
  - 审批通过/拒绝与执行器副作用处于不同事务：审批状态先提交，执行失败仅记录 `failed`；该语义是否符合资金操作要求及错误处理预期。
  - `/execute` 对已执行请求直接返回当前请求且不记审计（幂等），对已拒绝/待审批请求返回 409 `INVALID_STATUS`。
  - 仅申请人步骤流程的 `APPROVAL_NO_APPROVER` 与混合流程跳过步骤行为，以及设计 §10.2 中 demo_admin 自批错误码与实现 `SELF_APPROVAL` 的差异已在测试中按实际实现覆盖。
  - 退款执行按执行时余额重算 `base/cash/fx`，待审批预览仅作展示；期间关闭导致执行失败的恢复路径依赖人工/API 重试。
  - 退款状态 `cancelled` 行在贷项详情不展示但保留在数据库（审计/数据核对可见）；`rejected` 行展示且可重新申请。

## 7. 已知限制

- 仅覆盖 `credit_note_refund`；反核销、销售发货、采购收货、销售/采购退货、期间重开审批待 4B-2B。
- 仅单级顺序通用审批动作；无申请人撤回（需审批人拒绝）、委托、并行/会签、通知、升级、流程版本历史。
- 退款审批最终通过后的执行是独立事务，失败不自动重试/补偿；需修复原因（如重开期间）后调用 `/execute`。
- 执行失败时审批请求保持 `approved` 且 `execution_status=failed`；重复执行已成功请求幂等，不重复退款/凭证。
- 同一贷项仅允许一个待审批退款；待审批期间禁止新增抵用（409 `REFUND_APPROVAL_PENDING`），拒绝后可重新申请/抵用；已过账退款为一次性终态，不支持撤销/反冲/取消。
- 待审批退款预估 `base/cash/fx` 可能与执行时不同（按执行时贷项余额重算）；期间关闭或余额变化可能导致审批通过但执行失败。
- 退款 POST 的 `Idempotency-Key` 沿用 Stage 4A 可选语义；生产强制前客户端必须传 key。
- 审批请求列表 N+1 加载步骤/动作等既有性能限制未在本阶段处理。
- 专用接口测试库为单租户；跨租户/复杂组织数据范围沿用既有测试与 `tenant_id` 断言覆盖。
- 干净库全链路回归依赖本地 Docker PostgreSQL，约 50 秒。

## 8. 验收清单

- [x] 匹配流程退款先生成 pending，不产生余额/GL 副作用，202 响应与待办可见。
- [x] 无流程保持立即退款 200 兼容行为。
- [x] 最终通过执行一次退款并生成凭证；拒绝无副作用；重复执行幂等。
- [x] 执行失败记录错误并可 `/execute` 重试且不重复退款/凭证。
- [x] 同一贷项重复 pending 返回 409 `REFUND_APPROVAL_PENDING`，拒绝后可重新申请。
- [x] 通用审批端点仅对已注册类型生效，订单返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`。
- [x] 权限、自批/非审批人校验、幂等、审计、列表/详情执行字段覆盖。
- [x] 待审批退款阻止贷项抵用，拒绝后恢复抵用；并发重复退款与并发审批仅成功一次、不重复凭证。
- [x] Stage 4C 成本调整交易跨页查找，干净库全链路 `TestStage4C` 与 `TestStage4B2A` 均通过。
- [x] 专用库接口测试与 Stage 3B–4B2A 干净库全链路通过。
- [x] README、approval/finance 模块 README、路线图、OpenAPI/前端同步（SDK/OpenAPI/前端由前序提交完成）。
- [x] 最终规格审核 **SPEC COMPLIANT**；最终质量审核 **APPROVED**。
- [ ] 用户审阅。
