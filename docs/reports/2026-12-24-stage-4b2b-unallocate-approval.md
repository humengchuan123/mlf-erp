# Stage 4B-2B 报告：收付款反核销审批

> 日期：2026-12-24（2026-12-25 多轮审核复审修复）
> 分支：`stage-4b2b-unallocate-approval`
> 功能/修复 HEAD：`19e380b`（设计/计划 `cf4fda8`；迁移/审批/财务/HTTP `b36ab57`；SDK/OpenAPI/前端 `852dee9`；接口测试/脚本/文档/初始报告 `8e336b9`；首轮审核修复 `890e82e` + `d1be338`；第二轮修复 `bd9a7cd`；第三轮修复 `19e380b`）
> 设计：`docs/superpowers/specs/2026-12-24-stage-4b2b-unallocate-approval-design.md`
> 计划：`docs/superpowers/plans/2026-12-24-stage-4b2b-unallocate-approval.md`
> 状态：实现、单元测试、专用库接口测试、脚本、文档、干净库回归与数据核对完成；最终规格复核 **SPEC COMPLIANT**、最终质量复核 **APPROVED**（`19e380b`），待用户审阅。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 33：`approval_flows.document_type` / `approval_requests.document_type` 增加 `payment_unallocate`；新增 `erp.finance_payment_unallocation_requests` 反核销意图表及同一收付款最多一个 `pending_approval` 意图的部分唯一索引。
- 匹配 `payment_unallocate` 流程时，`POST /api/v1/finance/payments/:id/unallocate` 先创建 `pending_approval` 意图和审批请求，不删除核销行、不恢复收付款/发票余额、不生成汇兑反核销凭证；返回 202 待审批响应。
- 无匹配流程时保持原有立即反核销行为，返回 200 收付款详情（含 `allocations`/`reversals`）。
- 待审批期间同一收付款重复反核销和对该收付款新增核销均返回 409 `UNALLOCATE_APPROVAL_PENDING`；拒绝/取消后解除阻塞。
- 复用通用审批动作 `POST /api/v1/approvals/requests/:id/approve|reject|execute` 与执行器注册表；`cmd/api` 为 `payment_unallocate` 注册执行器。
- 最终通过执行反核销事务：删除选中发票核销行、恢复收付款与发票余额/状态、按需生成 `fx_settlement_reversal` 凭证，并标记意图 `executed`、记录 `executed_at/by`；重复执行幂等。
- 拒绝仅标记意图 `rejected`，不修改核销/发票/GL；拒绝后可重新申请或继续核销。
- 执行失败（如 GL 期间关闭）：整体回滚，意图保持 `pending_approval` 并继续阻塞，审批请求保持 `approved` 且 `execution_status=failed`、记录 `execution_error`，响应 200；修复后 `/execute` 重试一次且不重复反核销/凭证。
- 通用取消动作 `POST /api/v1/approvals/requests/:id/cancel`（权限 `system.approval.act`，body `{comment}` 必填）：
  - 允许取消 `status=pending`、`status=approved + execution_status=failed`、以及 `status=cancelled + execution_status=failed` 的失败取消重试；首次取消请求转 `cancelled`、写 `completed_at`、记录 `cancel` 动作（重试不重复写动作、不改 `completed_at`），随后调用执行器 `ExecuteCancelled`（未实现时回退 `ExecuteRejected`）。
  - `payment_unallocate` 与 `credit_note_refund` 执行器实现 `ExecuteCancelled`，分别将意图/退款行标记 `cancelled`；不修改核销、收付款、发票、贷项余额或 GL，解除收付款阻塞且可重新申请/核销。
  - 取消执行器失败时请求保持 `cancelled` + `execution_status=failed`、记录 `execution_error`；再次 `/cancel` 重试执行器，成功记录 `executed`、`executed_at/by` 并清空错误。
  - 取消预检 `CancelGuard`：handler 在动作锁内、`CancelByID` 前调用可选 `ValidateCancel(ctx, documentID, requestID)`；finance 适配器对已 `executed`/`rejected` 的反核销意图或已 `posted`/`rejected` 的退款返回 409 `INVALID_STATUS` 且不改变请求，避免把已执行财务数据的请求改成 `cancelled`。此类 `approved/failed + executed` 请求仍可由 `/execute` 幂等恢复。
  - 其他状态（`approved/executed`、`rejected`、`cancelled/executed`）返回 409 `INVALID_STATUS`；未注册执行器的订单类型返回 400 `APPROVAL_EXECUTOR_NOT_FOUND` 且不写动作/不改状态；空意见返回 400 `REASON_REQUIRED`。
  - 审计动作 `approval.request.cancel`；`execution_status/execution_error/executed_at/executed_by` 与既有动作一致。
- 请求级动作串行化：通用审批动作（approve/reject/execute/cancel）在请求级 PostgreSQL 会话 advisory lock（key 含租户与请求 ID）内执行；锁使用**独立于应用主连接池的专用连接**（进程内信号量限制并行锁连接 8 个，关闭连接即释放会话锁），锁内重新读取并校验请求，覆盖执行器、`MarkExecution` 与审计。锁连接不占用主连接池，锁回调可安全使用主池连接（读请求、财务执行器、标记执行）而不会形成连接池互等；跨进程生效。对同一 `approved/failed` 请求并发 `/execute` 与 `/cancel` 恰好一个成功。
- 财务事务内二次守卫与提交安全：
  - 反核销 `PaymentRepository.Unallocate` 接收 `ApprovalRequestID` 后在同一事务对审批意图行 `SELECT ... FOR UPDATE`，仅 `pending_approval` 可执行（`executed` 幂等返回当前收付款、`cancelled/rejected` 返回 err），在同一事务将意图更新为 `executed`、写入 `executed_at/by`，并在事务内读取收付款结果；事务提交后不再执行额外状态写入或读取（已移除服务层冗余 `MarkUnallocationStatus`），避免已提交执行被报告为 `failed`。
  - 退款沿用退款行锁与 `pending_approval` 条件更新（`ExecutePendingRefund`/`SetRefundStatus`），无提交后失败路径；取消预检与请求级动作锁共同保证不会出现已取消请求仍过账退款。
- 202 待审批反核销路径的 `Idempotency-Key` 覆盖：同 key 同体重放 202 且不新增意图/审批请求；同 key 异体 409 `IDEMPOTENCY_CONFLICT`；不产生副作用。
- 并发重复申请由部分唯一索引收敛为一个 202 + 一个 409；并发审批由请求行锁/动作锁收敛为一个 200 + 一个 409，仅执行一次；12 并发取消（超过默认主池 10）全部完成、恰好一个成功。
- 权限、禁止自批、请求列表/详情/待办执行字段与审计日志；SDK/OpenAPI 1.8.0、前端流程页/待办页/收付款页（待办页“撤回申请/放弃执行/重试取消”，取消失败提示组合完整原因与“请在详情中重试取消”）与 `check-frontend` 精确断言同步。

### 1.2 非目标（Stage 4B-2C）

- 销售发货、采购收货、销售/采购退货、期间重开审批。
- 反核销的撤销/反向恢复；部分核销行反核销（沿用按发票整行）。
- 申请人自行撤回、委托、并行/会签、通知、流程版本历史。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计/计划 | `cf4fda8` |
| 迁移 33、审批类型/流程校验、财务意图/执行/阻塞、HTTP 接入、执行器注册、单元测试 | `b36ab57` |
| SDK/OpenAPI 1.8.0/前端流程页/待办页/收付款页/check-frontend | `852dee9` |
| 接口测试、脚本、文档、路线图、初始报告 | `8e336b9` |
| 通用审批取消动作（仓库 `CancelByID`、`CancelExecutor`、handler、SDK/OpenAPI、审批单元测试） | `890e82e` |
| 首轮审核修复：finance 执行器 `ExecuteCancelled` 适配、15 个接口子测试、待办页取消 UI、设计 §6 修正、文档与报告更新 | `d1be338` |
| 第二轮审核修复：请求级动作锁（后改为独立锁连接）、反核销事务内意图状态复核、`cancelled/failed` 取消重试、待办页重试取消、17 个接口子测试 | `bd9a7cd` |
| 第三轮审核修复：独立锁连接（不占主池、进程内 8 并行）与 12 并发取消压力测试；反核销事务内读取结果并移除提交后 mark；`CancelGuard` 取消预检及 finance 校验；取消失败组合提示与精确断言；`completed_at` 断言；触发器故障重试测试；文档/OpenAPI 修正；19 个接口子测试 | `19e380b` |
| 最终复审结论回填 | 本次提交 `docs(stage-4b2b): record final approval review verdicts` |

## 2. 数据模型与迁移 33

- `approval_flows.document_type`、`approval_requests.document_type` CHECK 允许 `sales_order`、`purchase_order`、`credit_note_refund`、`payment_unallocate`。
- 新表 `erp.finance_payment_unallocation_requests`：
  - `id` 主键；`tenant_id`、`org_id`、`payment_id`、`payment_code`、`currency`、`requested_amount`、`requested_base_amount`、`reversal_date`、`reason`、`invoice_ids uuid[]`、`status`、`created_by`、`created_at`、`executed_at`、`executed_by`。
  - 状态 `pending_approval`/`executed`/`rejected`/`cancelled`；`reason` 非空；金额非负；发票 ID 数组非空。
  - `UNIQUE (tenant_id, id)`；FK `(tenant_id, payment_id)` 引用 `erp.finance_payments`。
  - 部分唯一索引 `finance_payment_unallocation_requests_pending_idx (tenant_id, payment_id) WHERE status='pending_approval'`，同一收付款最多一个待审批意图。
- 迁移 Down 在存在待审批意图或 `payment_unallocate` 审批历史时拒绝回滚，并恢复旧 CHECK。

## 3. 流程、接口与事务

### 3.1 反核销申请

`POST /api/v1/finance/payments/:id/unallocate`（权限 `finance.payment.reverse`，受 Stage 4A `Idempotency-Key` 保护）：

1. 校验收付款/发票 UUID、原因非空、至少一张发票、请求内发票不重复、反核销日期不早于收付款日期。
2. `PrepareUnallocate`：按数据范围读取收付款详情，按选中发票核算 `requested_amount/requested_base_amount`；随后在收付款行锁下校验币种/类型/往来单位/核销行存在并插入 `pending_approval` 意图；同一收付款已有 pending 意图时由部分唯一索引映射为 409 `UNALLOCATE_APPROVAL_PENDING`。
3. 创建审批请求：`document_type=payment_unallocate`、`document_id=意图 ID`、`document_code=收付款编号`，金额/本位币金额/币种/组织来自意图与收付款。
4. 无匹配流程：同一请求内执行该意图，返回 200 收付款详情并记审计 `finance.payment.unallocate`；执行失败取消 pending 意图并返回原错误。
5. 匹配流程：返回 202：

```json
{
  "status": "pending_approval",
  "payment_id": "...",
  "payment_code": "...",
  "request_id": "...",
  "amount": "100.0000",
  "currency": "CNY",
  "approval_pending": true
}
```

其中 `request_id` 是 finance 意图 ID（即审批请求 `document_id`），不是审批请求 ID；审批请求 ID 从 `/approvals/pending` 或 `/approvals/requests?document_type=payment_unallocate&document_id=<意图ID>` 获取。申请成功记审计 `finance.payment.unallocate_request`；创建审批请求失败时取消意图。

6. 待审批期间：
   - 同一收付款再次申请反核销：409 `UNALLOCATE_APPROVAL_PENDING`。
   - 对同一收付款 `Allocate`：409 `UNALLOCATE_APPROVAL_PENDING`。
   - 拒绝/取消后解除阻塞，可重新申请或继续核销。

### 3.2 通用审批动作与执行器

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/approvals/requests/:id/approve` | `system.approval.act` | body `{comment?}`；非最后一步保持 pending；最终通过调用 `ExecuteApproved` |
| POST | `/api/v1/approvals/requests/:id/reject` | `system.approval.act` | body `{comment}` 必填；拒绝并调用 `ExecuteRejected` |
| POST | `/api/v1/approvals/requests/:id/execute` | `system.approval.act` | 仅 `approved` 且未执行时重试 `ExecuteApproved`；已执行幂等返回当前请求 |
| POST | `/api/v1/approvals/requests/:id/cancel` | `system.approval.act` | body `{comment}` 必填；取消 `pending`、`approved + execution_status=failed` 或重试 `cancelled + execution_status=failed`，先 `CancelGuard` 预检再调用 `ExecuteCancelled`（无实现回退 `ExecuteRejected`） |

- 执行器注册表新增 `payment_unallocate` 执行器：`ExecuteApproved -> ExecuteUnallocateForApproval`、`ExecuteRejected -> RejectUnallocateForApproval`、`ExecuteCancelled -> CancelUnallocateRequest`、`ValidateCancel` 预检；`credit_note_refund` 执行器同步实现 `ExecuteCancelled` 与 `ValidateCancel`。订单类型仍不注册执行器，调用任一通用端点（含 `/cancel`）返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`。
- 最终通过成功：请求 `approved` + `execution_status=executed`，记录 `executed_at/by`（执行人为审批人），`execution_error=""`。
- 执行失败：请求保持 `approved` + `execution_status=failed`、`execution_error` 记录错误，不写 `executed_at/by`，响应仍 200。
- 拒绝成功：请求 `rejected` + `execution_status=executed`，记录 `executed_at/by`；拒绝原因为空 400 `REASON_REQUIRED`。
- 取消成功：请求 `cancelled` + `execution_status=executed`，记录 `executed_at/by`（取消人）、`execution_error=""`，动作序列末尾为 `cancel`（意见为取消原因）；`approved/failed` 保留先前 `approve` 动作，`cancelled/failed` 重试不新增 `cancel` 动作、不改 `completed_at`。
- 取消执行器失败：请求保持 `cancelled`、`execution_status=failed`、记录 `execution_error`，响应仍 200；再次 `/cancel` 重试执行器，成功后清空错误。其他状态（`approved/executed`、`rejected`、`cancelled/executed`）返回 409 `INVALID_STATUS`。取消后 `/approve|/reject|/execute` 返回 409 `INVALID_STATUS`。
- 取消预检 `CancelGuard`：handler 在锁内重读请求后、`CancelByID` 之前调用执行器 `ValidateCancel`；错误直接映射（finance 非待审批状态 → 409 `INVALID_STATUS`），请求不变、不写动作、不调用取消执行器。`/cancel` 不会取消已 `executed` 意图或已 `posted` 退款对应的请求。
- 请求级动作串行化：每个通用动作先获取 `WithActionLock`（PostgreSQL 会话 advisory lock，独立专用连接，进程内 8 并发信号量），在锁内重新读取请求并校验状态，再执行状态变更、预检、执行器、`MarkExecution` 与审计；关闭专用连接释放会话锁。跨进程生效；同一请求的并发动作仅一个成功，其余返回 409 `INVALID_STATUS`。
- 审批引擎自批/步骤审批人/角色成员/超级管理员兜底不变；自批校验先于步骤审批人校验。

### 3.3 执行、拒绝、取消、重试与并发

- `ExecuteUnallocateRequest`：读取意图；已 `executed` 直接返回 nil；仅 `pending_approval` 可执行，其他状态 409 `UNALLOCATE_NOT_PENDING`。以审批授权范围（`scope.Filter{DataScope:"all"}` + tenant）调用 `PaymentRepository.Unallocate`，并传入 `ApprovalRequestID = request.ID`。
- `PaymentRepository.Unallocate`（`ApprovalRequestID` 非空时）：在反核销事务内对审批意图行 `FOR UPDATE` 并再次校验状态——`pending_approval` 继续执行，`executed` 在事务内读取当前收付款后回滚空事务并返回（幂等），`cancelled/rejected` 返回 `ErrUnallocateNotPending`；反核销完成后在同一事务内将意图更新为 `executed`、写 `executed_at/by`、读取更新后的收付款，随后提交。服务层成功后直接返回，不再执行额外状态写入或读取；提交前任何失败均整体回滚。
- 反核销沿用收付款/发票/核销行锁、余额更新、反核销记录与 FX `fx_settlement_reversal` 凭证逻辑；防御性恢复：若选中的发票已无核销行且反核销报告 `ALLOCATION_NOT_FOUND`/`PAYMENT_NOT_ALLOCATED`，识别为已执行并补记 `executed`。
- 执行失败（如 GL 期间关闭）由 `Unallocate` 事务整体回滚：核销行、收付款/发票余额、凭证不变；意图保持 `pending_approval` 并继续阻塞；审批请求记录 `execution_status=failed`/`execution_error`，修复后 `/execute` 重试一次，或 `/cancel` 取消释放阻塞。
- `RejectUnallocateRequest`/`CancelUnallocateRequest`：仅 `pending_approval` -> `rejected`/`cancelled`（条件更新；已为目标状态幂等返回），不修改收付款、发票、核销或 GL；非 pending 返回 409 `UNALLOCATE_NOT_PENDING`。
- `ValidateCancelUnallocateRequest`：意图 `pending_approval`/`cancelled` 允许取消（重试），`executed`/`rejected` 返回 `ErrUnallocateNotPending`（适配器映射 409 `INVALID_STATUS`）。
- 退款执行/取消：`ExecutePendingRefund` 锁定退款行并校验 `pending_approval` 后过账并提交；`SetRefundStatus` 仅从 `pending_approval` 更新为 `rejected/cancelled`；`ValidateCancelRefund` 对 `posted`/`rejected` 返回 `ErrRefundNotPending`（适配器映射 409 `INVALID_STATUS`）。结合请求级动作锁，不会出现已取消请求仍过账退款。
- 并发：同一收付款并发申请由部分唯一索引保证仅一个 pending 意图；同一请求并发审批/执行/取消由请求级会话锁与数据库行锁保证仅一次生效，反核销行只写入一次、凭证不重复；并发 `/execute` 与 `/cancel` 恰好一个成功；12 并发取消全部完成（独立锁连接不占用主连接池）。
- 202 申请幂等：`Idempotency-Key` 中间件缓存 202 响应，重放不进入 handler、不新增意图/审批请求；同 key 不同体 409 `IDEMPOTENCY_CONFLICT`。

### 3.4 权限、SDK、OpenAPI、前端

- 权限：反核销申请 `finance.payment.reverse`；通用审批动作（approve/reject/execute/cancel）`system.approval.act`；审批流程/待办/历史读取 `system.approval.read`，流程配置 `system.approval.write`。
- SDK `approvalApi` 文档类型/执行字段/`cancelRequest` 同步；`financeApi.payments.unallocate` 返回 `PaymentDetail | UnallocatePendingResponse`。
- OpenAPI 1.8.0 增加 `payment_unallocate` 枚举、202 待审批响应、409 `UNALLOCATE_APPROVAL_PENDING`/`UNALLOCATE_NOT_PENDING`，以及通用 `/approvals/requests/{id}/cancel`（允许 pending、approved+failed、cancelled+failed 重试；409 描述包含三种允许状态）、`ApprovalCancelInput`、`REASON_REQUIRED`/`APPROVAL_EXECUTOR_NOT_FOUND`/`INVALID_STATUS` 文档。
- 前端流程配置/待办页支持“收付款反核销”及通用动作/执行失败重试；待办页详情在 `pending` 或 `execution_status=failed`（含 `approved` 执行失败、`cancelled` 取消失败）时对具备 `system.approval.act` 的用户显示“撤回申请/放弃执行/重试取消”，弹出必填原因对话框调用 `approvalApi.cancelRequest` 并刷新；取消失败提示 `取消执行失败：<错误或未知错误>，请在详情中重试取消`；收付款页处理 202 待审批提示“已提交反核销审批，审批通过后执行”并刷新列表/详情；`check-frontend` 断言组合提示完整字符串与重试标签。

## 4. 测试结果

### 4.1 单元测试

- `go test ./... -count=1` 全部通过（包含 approval 与 finance 的既有及本阶段单元测试）。
- 审批单元覆盖：服务 `CancelByID`/`WithActionLock` 委托；handler 取消 `pending`、取消 `approved + failed`、回退 `ExecuteRejected`、执行失败记录、取消失败后 `cancelled + failed` 重试成功并保留原始单条 `cancel` 动作与 `completed_at`、`CancelGuard` 拒绝时 409 `INVALID_STATUS` 且不改请求/不写动作/不调用取消执行器、`approved/executed`/`rejected`/`cancelled/executed` 返回 409 `INVALID_STATUS`、空意见 400 `REASON_REQUIRED`、未注册执行器 400 `APPROVAL_EXECUTOR_NOT_FOUND`；请求仓库测试常量及流程校验。
- finance 单元覆盖：`ExecuteUnallocateRequest` 传入 `ApprovalRequestID`、成功后不调用额外 `MarkUnallocationStatus`；`ValidateCancelUnallocateRequest` 与 `ValidateCancelRefund` 状态判定（pending/cancelled 可取消，executed/rejected 或 posted/rejected 返回 not pending）、参数校验与查询错误传播；既有取消/防御性恢复测试通过。

### 4.2 专用库接口测试

命令：`pnpm test:api:stage4b2b`（专用库 `mlf_erp_stage4b2b_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18101，运行 `TestStage4B2B`）。第三轮审核修复后连续两次通过：

| 运行 | TestStage4B2B | 包耗时 | 结果 |
|---|---|---|---|
| 第一次 | 7.51s | 7.585s | PASS |
| 第二次 | 7.36s | 7.437s | PASS |

`TestStage4B2B` 共 19 个顶层子测试，全部通过：

1. `no flow unallocate is immediate`：无匹配流程时反核销立即返回 200 收付款详情（`allocated_amount=0.0000`、`status=unallocated`、核销行删除、反核销记录 1 条、发票 `paid_amount=0.0000`/`open`、发票反核销记录 1 条）；无审批请求/待办，凭证总数不变。
2. `flow creates pending unallocate without side effects`：admin 审批步骤流程下 demo_admin 申请返回 202，校验 `status/payment_id/payment_code/request_id/amount/currency/approval_pending`；收付款/发票/GL 不变、无反核销记录；待办包含 `payment_unallocate`；请求详情 `document_type=payment_unallocate`、金额/本位币 100.0000、`execution_status=none`、无动作。
3. `approve executes unallocate`：demo_admin 自批 403 `SELF_APPROVAL` 且无副作用；admin 通用 approve 返回 200 `approved/executed`、`executed_by/executed_at` 记录、核销行删除、收付款 `unallocated`、发票 `open`、唯一反核销记录（`created_by=admin`）；待办消失；重复 `/execute` 幂等不新增反核销。
4. `reject leaves allocation intact`：空拒绝意见 400 `REASON_REQUIRED`；admin 拒绝返回 200 `rejected/executed`，收付款/发票仍全额核销、无 GL 变化、待办消失；拒绝后再 approve 409 `INVALID_STATUS`；同一收付款可重新发起 pending 反核销并可再次拒绝。
5. `pending blocks allocation and duplicate unallocate`：收付款 200 已核销 100 到发票 A 后申请反核销 A；再次反核销 A 409 `UNALLOCATE_APPROVAL_PENDING`；对发票 B 新增核销 100 同样 409 `UNALLOCATE_APPROVAL_PENDING`，收付款/发票 B 无变化；拒绝后新增核销成功，收付款 `allocated_amount=200.0000`/`allocated`、发票 B `paid`。
6. `self approval blocked`：仅 demo_admin 用户步骤的流程在申请阶段返回 409 `APPROVAL_NO_APPROVER` 且无 pending 请求/副作用；高优先级两步流程（admin 步骤 1 + demo_admin 步骤 2）申请成功并记录步骤 2 `skip`，demo_admin 通用 approve 返回 403 `SELF_APPROVAL`，admin 拒绝清理后核销/凭证不变。
7. `concurrent duplicate requests and approvals`：两个 goroutine 并发申请反核销，结果恰好一个 202 pending + 一个 409 `UNALLOCATE_APPROVAL_PENDING`；仅一个审批请求与一个对应待办项；从待办取请求 ID 后两个 goroutine 并发审批，结果恰好一个 200 `approved/executed` + 一个 409；收付款仅反核销一次、唯一反核销记录、发票恢复 `open`、待办消失。
8. `execution failure can be retried`：USD 100 发票（汇率 7.2，本位币 720）与 USD 100 收款（汇率 7.3，本位币 730）核销生成 `fx_settlement` 凭证（借 1122 10 / 贷 660302 10）；pending 反核销请求 `base_amount=730.0000`。关闭当前 GL 期间后 admin approve 返回 200 `approved/failed`、`execution_error` 含期间关闭信息、无 `executed_at/by`；收付款/发票/原结算凭证不变、无 `fx_settlement_reversal` 凭证；意图仍 pending 且再次申请返回 409 `UNALLOCATE_APPROVAL_PENDING`。重开期间后 `/execute` 返回 200 `approved/executed`、生成唯一 `fx_settlement_reversal` 凭证（借 660301 10 / 贷 1122 10，与原凭证反向、来源 ID 一致、备注“汇兑结算反核销”）、收付款 `unallocated`、发票 `open`、唯一反核销记录含 1 个 FX 凭证号；再次 `/execute` 幂等、`executed_at` 不变、凭证/反核销不重复；用例末尾重新核销该收款以关闭美元发票，避免影响后续期间关闭。
9. `cancel pending request releases block`：pending 请求空取消意见 400 `REASON_REQUIRED` 且请求保持 `pending`/无动作；admin `/cancel` 返回 200 `cancelled/executed`、`execution_error=""`、`executed_by=admin`、`executed_at` 记录、唯一 `cancel` 动作及意见；收付款/发票保持全额核销、无 GL 变化、待办消失；重复 `/cancel`、`/approve`、`/execute` 均 409 `INVALID_STATUS`；取消后可重新申请反核销并经 approve 成功执行一次，`approved/executed` 请求 `/cancel` 返回 409 `INVALID_STATUS`。
10. `idempotency on pending unallocate`：`Idempotency-Key` 首次与重放均返回 202 `status=pending_approval`、相同 `request_id/payment_id/payment_code/amount/approval_pending`；仅一个审批请求与一个待办项，收付款/发票/GL 不变；同 key 不同原因返回 409 `IDEMPOTENCY_CONFLICT` 且仍仅一个审批请求/待办；随后 admin 拒绝清理（`rejected/executed`）。
11. `cancel approved failed execution releases block`：USD 发票/收款（已全额核销、无 open 美元发票）关闭期间后 approve 返回 200 `approved/failed`；阻塞期间再次反核销 409 `UNALLOCATE_APPROVAL_PENDING`；空意见取消 400 `REASON_REQUIRED` 且请求保持 `approved/failed`；admin `/cancel` 返回 200 `cancelled/executed`、`execution_error=""`、动作 `[approve, cancel]`；收付款/发票/核销保持 100 已核销、无 `fx_settlement_reversal`、原 `fx_settlement` 保留、凭证总数（期间关闭后基线）不变、待办消失；再次 `/cancel`、`/approve`、`/execute` 均 409 `INVALID_STATUS`；重开期间后同一收款可重新发起 pending 反核销并经 reject 清理，证明阻塞解除且取消无副作用。
12. `concurrent execute and cancel settle one outcome`：准备 USD 已核销收付款并关闭期间 approve 得到 `approved/failed`，重开期间后并发调用 `/execute` 与 `/cancel`；结果恰好一个 200 + 一个 409 `INVALID_STATUS`。若 `/execute` 胜出：请求 `approved/executed`、最后动作 `approve`、收付款 `unallocated`、唯一反核销与唯一 FX 反核销凭证，随后重新核销结清发票；若 `/cancel` 胜出：请求 `cancelled/executed`、最后动作 `cancel`、收付款/发票保持全额核销、无核销/凭证副作用、原 `fx_settlement` 保留；最终待办均消失。
13. `cancel retry succeeds after transient executor failure`：通过与 `DATABASE_URL` 连接的临时数据库触发器让意图 `pending_approval -> cancelled` 更新抛出瞬时异常（意图保持 pending，预检通过）；首次 `/cancel` 返回 200 `cancelled/failed`、`execution_error` 非空、`executed_at/by` 为空、记录 `completed_at`，收付款/发票/凭证无变化，待办消失；再次 `/cancel` 仍失败，动作仍为原始单条 `cancel`（意见为第一次原因）、`completed_at` 不变；移除触发器后重试 `/cancel` 返回 200 `cancelled/executed`、`execution_error=""`、`executed_by=admin`、`executed_at` 记录、动作仍为原始单条 `cancel`、`completed_at` 不变；收付款/发票/凭证不变；再次 `/cancel` 与 `/execute` 均 409 `INVALID_STATUS`。
14. `cancel guard refuses when intent already executed`：故障注入将待审批意图置为 `executed` 后调用 `/cancel` 返回 409 `INVALID_STATUS`；请求保持 `pending/none`、无动作、收付款仍全额核销、无凭证变化、待办仍存在；恢复意图为 `pending_approval` 后 reject 清理成功（`rejected/executed`）。
15. `many concurrent cancel actions serialize without pool exhaustion`：12 个并发 `/cancel`（超过默认 `DB_MAX_CONNS=10`）全部完成；恰好一个 200 `cancelled/executed`、11 个 409 `INVALID_STATUS`；请求最终 `cancelled/executed`、仅一条 `cancel` 动作；收付款/发票保持全额核销、无核销/凭证副作用、待办消失。
16. `cancel pending credit note refund`：`credit_note_refund` 流程下 pending 退款空意见取消 400 `REASON_REQUIRED`；admin `/cancel` 返回 200 `cancelled/executed`、`executed_by=admin`、`cancel` 动作；贷项 `refunded_amount=0`/`remaining_amount=100`、详情 `refunds` 不再列出已取消行、无退款凭证、待办消失；取消后同一贷项可重新申请 pending 退款并由 reject 清理。
17. `generic cancel refuses order request`：启用 `sales_order` 流程后 demo_admin 提交订单生成 pending 请求；admin 对请求调用 `/cancel` 与 `/approve` 均返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`，请求保持 `pending`、无动作、`execution_status=none`，订单保持 `submitted`；专用订单取消后请求为 `cancelled` 且仅记录专用 `cancel` 动作，订单 `cancelled`。
18. `permissions and contract`：demo_dept 反核销、审批流程列表、待办、请求列表/详情及通用 approve/reject/execute/cancel 均 403 `FORBIDDEN` 且无副作用；admin 流程列表含 `payment_unallocate` 流程；请求详情/列表包含执行字段与 `steps/actions` 数组，approved/rejected/cancelled 过滤与按 `document_id` 查询正确（取消请求项 `execution_status=executed`、`execution_error=""`、最后动作为 `cancel`，含取消失败重试后的请求；退回应答 `cancelled/executed`；订单请求仅含专用取消动作）；审计日志包含 `finance.payment.unallocate`、`finance.payment.unallocate_request`、`approval.request.approve`、`approval.request.reject`、`approval.request.execute`、`approval.request.cancel`（pending 取消、failed 取消、取消失败重试请求、退款取消）。
19. `cleanup`：所有创建的 `payment_unallocate` 流程停用且 `active=false`；无 pending `payment_unallocate` 待办/审批请求；当前期间恢复 `open`。

### 4.3 干净库 Stage 3B–4B2B

数据库：`mlf_erp_stage4b2b_clean`；迁移 33 + seed + demo；独立 API 端口 18098：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

第三轮审核修复后结果：**PASS**，包耗时 `60.530s`，18 个顶层测试全部通过：

- Stage3B（2.18s）、Stage3BAnonymous（0.00s）、Stage3C（1.06s）、Stage3D（3.90s）、Stage3E（0.66s）、Stage3F（1.67s）、Stage3G（0.90s）、Stage3H（2.55s）、Stage3I（3.60s）、Stage3J（12.55s）、Stage3K（6.98s）
- Stage4A（1.37s）、Stage4B2A（5.94s）、Stage4B2B（7.91s）、Stage4B（2.96s）、Stage4C2（1.97s）、Stage4C2B（0.79s）、Stage4C（3.47s）

### 4.4 数据核对

以下为第三轮修复后干净库全链路测试结束后的数据库查询结果（本次运行并发 `/execute` 与 `/cancel` 用例为 **cancel 胜出**）：

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 33，`dirty = false` |
| 反核销意图状态分布 | `executed` 27、`rejected` 7、`cancelled` 8、`pending_approval` 0（合计 42） |
| 同一收付款重复 `pending_approval` | 0 |
| 遗留 pending 意图 | 0 |
| `executed` 意图缺少 `executed_at/executed_by` | 0 |
| 非 `executed` 意图带 `executed_at/by` | 0 |
| 意图字段违反（金额/编码/原因/发票数组） | 0 |
| 收付款核销不变量（已核销=核销行合计、状态/余额边界）违反 | 0 |
| 发票核销不变量（已付=核销行原币合计、金额边界、状态与未结清一致）违反 | 0（FX 核销的 `base_paid_amount` 按发票汇率 720 记账，与核销行付款汇率本位币 730 不同属预期） |
| `executed` 意图缺少对应发票反核销记录 | 0 |
| 反核销记录总数 / 缺失字段或金额非法 | 28 / 0 |
| 孤儿反核销记录（收付款/发票缺失） | 0 |
| 同一 `allocation_id` 重复反核销记录 | 0 |
| 反核销记录仍关联有效核销行（应为 0） | 0 |
| 重复 GL 来源 `(tenant_id, source_type, source_id)` | 0 |
| FX 凭证数量（`fx_settlement` / `fx_settlement_reversal`） | 15 / 8 |
| FX 重估凭证数量（`fx_revaluation` / `fx_revaluation_reversal` / `fx_revaluation_reopen` / `fx_revaluation_reversal_reopen`） | 16 / 16 / 12 / 12 |
| `approval_requests`（`payment_unallocate`） | `approved/executed` 4、`cancelled/executed` 5、`rejected/executed` 7；`failed` 0、`pending` 0 |
| 审批请求执行元数据缺失或 `executed` 却带错误或 `failed` 无错误 | 0 / 0 |
| `payment_unallocate` 审批请求与意图/收付款字段不一致或状态对应不一致 | 0 / 0 |
| `payment_unallocate` 取消动作数 | 5 |
| 退款状态分布（`finance_credit_note_refunds`） | `posted` 24、`rejected` 6、`cancelled` 3（合计 33） |
| 同一贷项单重复 `pending_approval` 退款 / pending 退款 | 0 / 0 |
| `approval_requests`（`credit_note_refund`） | `approved/executed` 7、`cancelled/executed` 1、`rejected/executed` 6；`failed` 0、`pending` 0 |
| `credit_note_refund` 取消动作数 | 1 |
| 审计日志 | `finance.payment.unallocate` 23、`finance.payment.unallocate_request` 16、`approval.request.approve` 14、`approval.request.cancel` 8、`approval.request.execute` 2、`approval.request.reject` 13、`finance.credit_note.refund` 17 |
| 负库存余额 | 0 |
| 负发票/负收付款金额 | 0 / 0 |
| GL 期间（2026 年 1–12 月） | 全部 `open`（当前 2026-12 为 `open`） |
| 遗留启用审批流程 | 0 |

说明：

- 反核销意图 `cancelled` 8 条：Stage 3K 的 2 个关闭期间回滚用例 + Stage 4B-2B 仅申请人步骤流程 `APPROVAL_NO_APPROVER` 1 条 + pending 请求取消 1 条 + `approved/failed` 请求取消 1 条 + 取消失败重试最终取消 1 条 + 12 并发取消胜出 1 条 + 并发 execute/cancel 中 cancel 胜出 1 条；均无对应反核销记录。
- 反核销意图 `rejected` 7 条：拒绝、重新申请后拒绝、阻塞解除拒绝、自发两步流程清理拒绝、幂等清理拒绝、失败取消后重新申请清理拒绝、取消预检场景恢复意图后 reject 清理；均无对应反核销记录。
- 反核销意图 `executed` 27 条与审批请求 `approved/executed` 4 + `cancelled/executed` 5 + `rejected/executed` 7 对应（另含无审批请求的 Stage 3K 直接反核销等）：通过执行、并发审批、失败重试成功、pending 取消后重新申请通过；无重复反核销/凭证；本次并发 execute/cancel 为 cancel 胜出，无新增反核销。
- 并发 `/execute` 与 `/cancel` 用例结果为非确定性二选一；本次记录为 **cancel 胜出**。若 execute 胜出，预期数据为：意图 `executed` 28/`cancelled` 7、反核销记录 29、`fx_settlement` 16、`fx_settlement_reversal` 9、`payment_unallocate` 审批请求 `approved/executed` 5/`cancelled/executed` 4、取消动作 4、审计 `approval.request.cancel` 7 与 `approval.request.execute` 3，其余不变（测试断言两种结果均一致）。
- 取消预检场景不产生取消动作；12 并发取消与取消失败重试用例各产生一条 `cancel` 动作与唯一已取消意图；取消重试的额外两次尝试不新增动作（5 条取消动作对应 5 个 `cancelled` 请求）。
- 审计 `approval.request.cancel` 8 条：pending 取消 1、failed 取消 1、取消失败重试 3 次尝试、12 并发取消胜出 1、并发 execute/cancel 中 cancel 胜出 1、退款取消 1；取消预检拒绝不写审计。
- 退款 `cancelled` 3 条：原审批请求创建失败/立即退款失败补偿 2 条 + 取消 pending 退款 1 条；`cancelled` 行按既有语义不在贷项详情 `refunds` 中返回。
- 干净库全链路测试包含 Stage 3K 的 2 个关闭期间回滚用例、Stage 4B-2B 的关闭期间失败重试、失败后取消、并发 execute/cancel、取消失败重试、取消预检与 12 并发取消用例，最终期间均为 `open`。

## 5. 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go build ./...` | 通过 |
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

- **审核记录：**
  - 首轮规格审核：**ISSUES**（`approved/failed` 无退出路径；`TestStage4B2B` 缺 202 幂等、超期、无执行器覆盖）。
  - 首轮质量审核：**CHANGES REQUIRED**（同上退出路径；缺 202 幂等重放/冲突与无执行器测试；设计 §6 文案“退款/`PendingUnallocateResponse`”错误）。
  - 首轮修复（`890e82e` + `d1be338`）：新增通用 `/approvals/requests/:id/cancel`（`pending` 或 `approved + execution_status=failed` -> `cancelled`，执行器 `ExecuteCancelled` 标记意图/退款 `cancelled`，无财务副作用）；finance 两个执行器接入 `ExecuteCancelled`；待办页增加“撤回申请/放弃执行”；`TestStage4B2B` 增至 15 个子测试（取消 pending、202 幂等重放/冲突、取消 approved/failed、取消退款、订单无执行器 `/cancel` 拒绝、权限/审计/过滤扩展）；设计 §5/§6/§8 修正并补充取消契约。
  - 规格复审（`d1be338`）：**SPEC COMPLIANT**。
  - 第二轮质量审核（`d1be338`）：**CHANGES REQUIRED**——(1) `/execute` 与 `/cancel` 对 `approved/failed` 请求并发未串行化，财务执行未在事务内复核意图状态；(2) 取消执行器失败后 `cancelled/failed` 无重试路径，前端提示“请稍后重试”与实际不符。
  - 第二轮修复（`bd9a7cd`）：动作锁、反核销事务内意图状态复核、`CancelByID` 重试不重复动作、前端“重试取消”、17 个接口子测试与 handler/service 单元测试。
  - 第三轮规格审核（`bd9a7cd`）：**ISSUES**——(1) 动作锁事务占用主连接池连接，回调再取主池连接，在主池耗尽时自死锁；响应在提交前写出；(2) 设计 §5.2 仍写 `cancelled` 一律 409，OpenAPI 409 描述遗漏 `cancelled+failed` 重试；(3) 设计声称仓储 `CancelByID` 重试不改 `completed_at` 有单测但无仓储测试且接口/handler 未断言 `completed_at` 不变。
  - 第三轮质量审核（`bd9a7cd`）：**CHANGES REQUIRED**——(1) 主池自死锁与响应早于提交问题，需非占用主池的锁方案与压力测试；(2) 反核销提交后仍可能因 `r.Get` 或冗余 `MarkUnallocationStatus` 失败把已提交执行报告为 failed，且取消可作用于意图已 executed 的请求导致 `cancelled/failed` 卡死；(3) 取消失败提示 `result.execution_error || '请在详情中重试取消'` 在错误非空时省略了重试指引，前端断言过弱。
  - 第三轮修复（`19e380b`）：
    - 动作锁改为独立于应用主连接池的专用会话锁连接（进程内信号量 8 并行，关闭连接即释放），不再占用/等待主池连接，消除自死锁；新增 12 并发 `/cancel`（> 默认 `DB_MAX_CONNS=10`）压力子测试，验证 1 成功 + 11 冲突且无副作用。
    - `PaymentRepository.Unallocate` 在事务内读取返回收付款（提交后无读取/写入），服务层移除冗余 `MarkUnallocationStatus(executed)`；执行器成功路径不再存在提交后失败点。
    - 新增 `CancelGuard` 预检与 finance `ValidateCancelUnallocateRequest`/`ValidateCancelRefund`，handler 在状态转换前调用；已 `executed`/`rejected` 意图与 `posted`/`rejected` 退款对应请求取消返回 409 `INVALID_STATUS` 且请求不变；新增接口子测试与 handler/service 单元测试。
    - 前端取消失败提示改为 `取消执行失败：${result.execution_error || '未知错误'}，请在详情中重试取消`；`check-frontend` 断言完整模板字符串。
    - 取消失败重试接口测试改用临时数据库触发器制造瞬时失败（意图保持 pending，预检通过）；handler 与接口测试均断言 `completed_at` 原值不变、动作仍为原始单条 `cancel`。
    - 设计/OpenAPI/README/路线图/报告修正 `cancelled/executed` 与 `cancelled+failed` 重试、独立锁连接、取消预检、提交后语义及 19 个子测试说明。
  - 最终复审（`19e380b`）：规格 **SPEC COMPLIANT**；质量 **APPROVED**。
- 建议审阅重点关注：
  - 202 待审批响应中的 `request_id` 是 finance 意图 ID（审批请求 `document_id`），不是审批请求 ID；测试按此从待办/请求列表取审批请求 ID，并在 README/报告中说明。
  - 禁止自批：仅申请人用户步骤的流程在申请阶段按既有 `ResolveApprovalSteps` 返回 409 `APPROVAL_NO_APPROVER` 并取消意图；两步混合流程覆盖跳过申请人步骤及通用 approve 返回 403 `SELF_APPROVAL`。
  - 取消退出路径：`/cancel` 需 `system.approval.act` 与必填意见；`approved/failed` 取消后请求 `cancelled/executed`，意图 `cancelled`，解除阻塞且无核销/发票/GL 变化；`cancelled/failed` 可重试且不新增 `cancel` 动作/不改 `completed_at`；`approved/executed` 等状态取消返回 409 `INVALID_STATUS`；已执行财务数据的请求由 `CancelGuard` 在状态转换前拒绝（409 `INVALID_STATUS`）。
  - 动作串行化：每个通用动作持有独立专用锁连接上的 PostgreSQL 会话 advisory lock 直至执行器与 `MarkExecution` 完成（进程内最多 8 并行锁，不占用主连接池）；跨进程，同一请求并发动作仅一个成功；额外数据库连接上限 8/进程。
  - 同一收付款待审批期间阻塞新增核销：设计中的一致性保障，但会影响并行核销/反核销操作，拒绝/取消/通过执行后解除。
  - FX 反核销在关闭期间执行失败时由 `Unallocate` 事务整体回滚，重开期间后重试只生成一张 `fx_settlement_reversal` 凭证，原 `fx_settlement` 凭证保留；取消/失败请求不会生成反核销或冲销凭证。
  - 并发 execute/cancel 用例为二选一结果（执行或取消，均断言无混合副作用）；数据核对章节记录本次胜出结果（cancel）与另一结果的预期差异。
  - 取消失败重试用例通过测试库临时触发器注入瞬时失败（不通过 HTTP 可达的持久业务故障），测试后清理触发器/函数；取消 `posted` 退款或 `executed` 意图仍被预检拒绝。

## 7. 已知限制

- 仅覆盖 `payment_unallocate`；销售发货、采购收货、销售/采购退货、期间重开审批留到 4B-2C。
- 反核销仅支持按发票整行，不支持部分金额；不支持反核销撤销/反向恢复，已反核销只能重新核销。
- 审批通过后的反核销执行是独立事务：期间关闭等执行失败会使审批已通过但执行 `failed`，需修复后 `/execute` 重试或 `/cancel` 取消释放阻塞；取消失败可重试 `/cancel`（重试需在仍打开的详情或直接调用 API 操作，已取消请求不在待办列表）；预检依赖请求级动作锁，若预检后由非动作路径直接并发修改财务数据，执行器取消仍可能失败并留待排查/重试。
- 待审批期间阻塞该收付款新增核销，可能影响并行操作；拒绝/取消/通过执行后恢复。
- 通用审批动作使用独立会话锁连接（每进程最多 8 并行锁，不占用应用主连接池，但会额外占用数据库连接）并在整个执行器调用期间持有，高并发时同一请求的其余动作等待/冲突。
- 仅单级顺序通用审批动作；无申请人自行撤回、委托、并行/会签、通知、流程版本历史；审批请求无超时/超期状态（沿用既有审批模型）。
- 审批请求列表 N+1 加载步骤/动作等既有性能限制未处理。
- 专用接口测试库为单租户；跨租户/复杂组织数据范围沿用既有测试与断言覆盖；取消重试/预检接口测试通过 `DATABASE_URL` 直接在专用测试库注入临时触发器与意图状态故障。
- 干净库全链路回归依赖本地 Docker PostgreSQL，本次约 61 秒。

## 8. 验收清单

- [x] 匹配流程反核销先生成 pending 意图/审批请求，不产生核销/发票/GL 副作用，202 响应与待办可见。
- [x] 无流程保持 200 立即反核销兼容行为。
- [x] 最终通过执行一次反核销（含 FX 反核销凭证）；拒绝无副作用；重复执行幂等。
- [x] 执行失败记录错误并可 `/execute` 重试，仅反核销/凭证一次。
- [x] `pending`、`approved + execution_status=failed`、`cancelled + execution_status=failed`（重试）请求可调用 `/cancel`：请求/意图状态正确、无财务副作用、解除阻塞、不重复动作/不改 `completed_at`；其他状态 409 `INVALID_STATUS`；订单无执行器 400 `APPROVAL_EXECUTOR_NOT_FOUND`；`CancelGuard` 阻止取消已 executed/rejected 意图或 posted/rejected 退款对应请求。
- [x] 请求级会话锁（独立专用锁连接、进程内 8 并行，不占用主池）与反核销事务内意图状态复核/结果读取：并发 `/execute` 与 `/cancel` 恰好一个成功，`cancelled` 请求绝不产生反核销或凭证；提交后无失败路径；12 并发取消无连接池死锁。
- [x] 待审批期间阻止同收付款新增核销和再次反核销（409 `UNALLOCATE_APPROVAL_PENDING`），拒绝/取消后恢复。
- [x] 202 待审批申请 `Idempotency-Key` 重放/冲突覆盖。
- [x] 并发重复申请与并发审批均仅成功一次。
- [x] 权限、自批/非审批人、审计、请求列表/详情执行字段覆盖。
- [x] README、approval/finance 模块 README、路线图（4B-2B 完成、4B-2C 待开始）、OpenAPI/SDK/前端（含待办页撤回/放弃执行/重试取消及组合失败提示）同步。
- [x] 专用库接口测试两次与 Stage 3B–4B2B 干净库全链路通过，数据核对通过。
- [x] 静态检查全部通过。
- [x] 首轮规格复审（`d1be338`：SPEC COMPLIANT）。
- [x] 最终规格复审（`19e380b`：SPEC COMPLIANT）。
- [x] 最终质量复审（`19e380b`：APPROVED）。
- [ ] 用户审阅。
