# Stage 4B-2B 收付款反核销审批设计

> 日期：2026-12-24
> 分支：`stage-4b2b-unallocate-approval`
> 范围：4B-2B（收付款反核销审批；发货/收货/退货/期间重开审批留到 4B-2C）
> 关联：`docs/superpowers/specs/2026-12-24-stage-4b2a-refund-approval-design.md`

---

## 1. 目标

把收付款反核销纳入通用审批流：

- 匹配 `payment_unallocate` 流程时，先创建待审批反核销意图，不删除核销、不恢复发票/收付款余额、不生成汇兑反核销凭证。
- 最终审批通过后执行反核销；拒绝后意图 rejected，无财务副作用。
- 无匹配流程时保持现有立即反核销行为与 200 响应。
- 待审批期间阻止对该收付款新增核销和其他反核销，避免意图失效。
- 执行失败可记录并 `/execute` 重试；同一意图只执行一次。
- 流程配置、待办、SDK/OpenAPI/前端、测试和文档完整。

## 2. 非目标（4B-2C）

- 销售发货、采购收货、销售/采购退货、期间重开审批。
- 反核销的撤销/反向恢复。
- 申请人撤回、委托、并行/会签、通知、流程版本历史。
- 部分核销行反核销（沿用现有限制：按发票整行反核销）。

## 3. 数据模型（迁移 33）

### 3.1 审批文档类型

`approval_flows.document_type`、`approval_requests.document_type` CHECK 增加 `payment_unallocate`。

### 3.2 `erp.finance_payment_unallocation_requests`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uuid PK | 审批 document_id |
| `tenant_id` | uuid NOT NULL | |
| `org_id` | uuid NOT NULL | 来自收付款 |
| `payment_id` | uuid NOT NULL | |
| `payment_code` | text NOT NULL | 展示/审批 document_code |
| `currency` | text NOT NULL | |
| `requested_amount` | numeric(19,4) NOT NULL | 选中核销行原币金额合计 |
| `requested_base_amount` | numeric(19,4) NOT NULL | 本位币金额合计 |
| `reversal_date` | date NOT NULL | |
| `reason` | text NOT NULL | 非空 |
| `invoice_ids` | uuid[] NOT NULL | 选中的发票 ID |
| `status` | text NOT NULL | `pending_approval/executed/rejected/cancelled` |
| `created_by` / `created_at` | | |
| `executed_at` / `executed_by` | | |

- `UNIQUE (tenant_id, id)`；FK `(tenant_id, payment_id)` -> `finance_payments`。
- 部分唯一索引 `(tenant_id, payment_id) WHERE status='pending_approval'`：同一收付款最多一个待审批反核销。
- Down 在存在 pending 意图时拒绝；其他状态无审批请求时可回滚（有审批请求保留历史则拒绝）。

## 4. 申请流程

`POST /finance/payments/:id/unallocate` body 保持 `{invoice_ids, reversal_date, reason}`：

1. 校验 payment/invoice 格式、reason 非空、至少一个发票、重复发票、reversal_date 不早于 payment_date。
2. `PrepareUnallocate` 服务：
   - 读取收付款详情（数据范围）、选中发票对应 allocation；任一发票无核销行 -> `ALLOCATION_NOT_FOUND`。
   - 计算选中核销的 `requested_amount`/`requested_base_amount`。
   - 插入 `pending_approval` 意图行；同收付款已有 pending -> 409 `UNALLOCATE_APPROVAL_PENDING`。
   - 返回意图（含 payment org/code/currency）。
3. `approvals.Start`：`document_type=payment_unallocate`，`document_id=意图ID`，`document_code=收付款编号`，金额/本位币金额/币种/组织。
4. 无匹配流程（started=false）：立即执行该意图，返回原 200 PaymentDetail；失败取消意图并返回原错误。
5. 匹配流程：返回 202：

```json
{
  "status":"pending_approval",
  "payment_id":"...",
  "payment_code":"...",
  "request_id":"...",
  "amount":"...",
  "currency":"...",
  "approval_pending":true
}
```

6. 待审批期间：
   - 同一收付款新增反核销意图 -> 409 `UNALLOCATE_APPROVAL_PENDING`。
   - 对同一收付款 `Allocate` -> 409 `UNALLOCATE_APPROVAL_PENDING`。
   - 审批拒绝/取消后解除阻塞，可重新申请/核销。

## 5. 执行与拒绝

### 5.1 审批执行

`ExecuteUnallocateRequest(ctx, intentID)`：

1. 读取意图（tenant）；`executed` 直接返回 nil（幂等）；其他状态返回 `ErrUnallocateNotPending`/冲突。
2. 以 `scope.Filter{DataScope:"all"}` + tenant 调用现有 `PaymentRepository.Unallocate`（沿用行锁、发票/收付款更新、汇兑反核销凭证逻辑），创建人使用审批执行人，并传入 `ApprovalRequestID`。
3. 反核销事务内校验/更新意图并读取收付款结果后才提交；提交成功后服务层不再执行额外状态写入或读取，避免把已提交执行报告为失败（防御性恢复见 §5.1 旧描述保留于服务层：缺失核销行时补记 executed）。
4. 失败回滚核销/GL（Unallocate 原事务）；意图保持 pending，审批执行状态 failed，可通过 `/execute` 重试，或通过通用取消接口放弃（见 §5.2）。

### 5.2 拒绝/取消

- `RejectUnallocateRequest`：仅 pending -> rejected；不修改收付款、发票、核销或 GL。
- `CancelUnallocateRequest`：pending -> cancelled；不修改收付款、发票、核销或 GL。
- 通用取消接口 `POST /approvals/requests/:id/cancel`（`system.approval.act`，body `{comment}` 必填，空 -> 400 `REASON_REQUIRED`）：
  - 允许 `status=pending` 的请求取消（请求转 `cancelled`，动作 `cancel`）；对 `payment_unallocate`/`credit_note_refund` 的执行器实现可选 `CancelExecutor.ExecuteCancelled`，将意图标记 `cancelled`（无财务副作用）。
  - 允许 `status=approved` 且 `execution_status=failed` 的请求取消（如通过后执行失败被阻塞），同样调用 `ExecuteCancelled` 将意图标记 `cancelled`，解除收付款阻塞且不产生任何核销/发票/GL 变化。
  - 其他状态（包括 `approved/executed`、`rejected`、`cancelled/executed`）->
    409 `INVALID_STATUS`；未注册执行器的文档类型（订单等）-> 400 `APPROVAL_EXECUTOR_NOT_FOUND`；取消成功/失败均记录 execution 字段与 `approval.request.cancel` 审计。
  - 取消预检 `CancelGuard`：执行器可实现可选 `ValidateCancel(ctx, documentID, requestID) error`，handler 在动作锁内、`CancelByID` 之前调用；拒绝时返回错误且不改变请求状态/不写动作/不调用取消执行器。finance 适配器将反核销意图非 `pending_approval/cancelled`（已 `executed`/`rejected`）或退款非 `pending_approval/cancelled`（已 `posted`/`rejected`）映射为 409 `INVALID_STATUS`，因此不会把已执行财务数据对应的请求改成 `cancelled`；此类 `approved/failed + executed` 请求仍可通过 `/execute` 幂等恢复为 `executed`。
  - 取消执行器失败时请求保持 `cancelled` + `execution_status=failed`、记录 `execution_error`；允许再次调用 `/cancel` 重试（`CancelByID` 对 `cancelled + execution_status=failed` 直接返回，不重复写 `cancel` 动作、不改 `completed_at`；重试成功记录 `executed` 并清空错误）。`approved + execution_status=failed` 且执行器取消失败后无 `/execute` 路径（仍非 `approved`）。
  - 未实现 `CancelExecutor` 的执行器回退调用 `ExecuteRejected`。

### 5.3 动作串行化与并发

- 通用审批动作（approve/reject/execute/cancel）在请求级 PostgreSQL 会话 advisory lock（key 含租户与请求 ID）内执行：锁使用独立于应用主连接池的专用连接（进程内信号量限制并行锁连接数，默认 8），因此锁回调中通过主池读取请求、`MarkExecution` 及调用财务执行器不会与锁连接形成连接池互等；关闭专用连接即释放会话锁（异常/取消同样释放）。加锁后重新读取请求并校验状态，整个动作（含执行器与 `MarkExecution`/审计）完成后再释放锁；跨进程生效。
- 因此 `/execute` 与 `/cancel`、最终 `/approve` 与 `/execute`、`/reject` 与 `/cancel` 对同一请求不会交错；只有一个动作能改变状态并执行副作用，其余返回 409 `INVALID_STATUS`（或相应状态冲突）。
- 反核销在财务事务内再次校验并锁定审批意图：`PaymentRepository.Unallocate` 在 `ApprovalRequestID` 非空时对意图行 `SELECT ... FOR UPDATE`，仅 `pending_approval` 可继续（`executed` 幂等返回当前收付款、`cancelled/rejected` 返回 409 `UNALLOCATE_NOT_PENDING`），并在同一事务内把意图标记 `executed`、写 `executed_at/by`；事务内同时读取返回的收付款结果，提交后不再有会失败的额外状态更新/读取；取消/拒绝仅能原子更新 `pending_approval` 意图，因此即使绕过接口直接并发调用也不会在意图取消后生成反核销或凭证。
- 退款执行/取消沿用退款行锁与条件更新（`ExecutePendingRefund` 锁退款行并校验 `pending_approval`，`SetRefundStatus` 仅从 `pending_approval` 更新），取消预检 `ValidateCancelRefund` 拒绝已 `posted`/`rejected` 退款（映射 409 `INVALID_STATUS`），加上请求级动作锁后不会出现 `cancelled` 请求已过账退款的状态。
- 动作锁使用独立会话连接（不占用主连接池）且进程内最多 8 个并行锁连接，是请求级串行化开销；高并发作用于同一请求时其余动作等待/冲突。

### 5.4 通用审批动作

复用 Stage 4B-2A 的 `/approvals/requests/:id/approve|reject|execute` 与执行器注册表，并新增 `/approvals/requests/:id/cancel`；`cmd/api` 为 `payment_unallocate` 注册执行器（approved -> ExecuteUnallocateRequest；rejected -> RejectUnallocateRequest；cancelled -> CancelUnallocateRequest）。`credit_note_refund` 同步支持取消（意图 cancelled）；订单/退款既有动作行为不变。

## 6. API/错误码

- 反核销无流程 200 `PaymentDetail` 兼容；匹配流程 202 `UnallocatePendingResponse`。
- 409 `UNALLOCATE_APPROVAL_PENDING`；409 `UNALLOCATE_NOT_PENDING`；其余沿用 `ALLOCATION_NOT_FOUND`/`PAYMENT_NOT_ALLOCATED`/`PERIOD_CLOSED`/`INVALID_STATUS`/`APPROVAL_*`。
- 通用取消：400 `REASON_REQUIRED`、400 `APPROVAL_EXECUTOR_NOT_FOUND`、409 `INVALID_STATUS`。
- 审批请求执行字段复用 `execution_status/execution_error/executed_at/executed_by`。
- 无新权限；审批动作 `system.approval.act`，反核销申请 `finance.payment.reverse`。

## 7. SDK/OpenAPI/前端

- 文档类型 `payment_unallocate`（收付款反核销）。
- `financeApi.payments.unallocate` 返回 `PaymentDetail | UnallocatePendingResponse`。
- OpenAPI 1.8.0；流程/待办页支持该类型，待办批准/拒绝走通用审批 API，执行失败可重试。
- 收付款页反核销返回 pending 时提示“已提交反核销审批，审批通过后执行”，刷新列表/详情。
- check-frontend 断言。

## 8. 测试

### 8.1 单元

- 审批流程接受 `payment_unallocate`；执行器注册/查找；意图状态机/幂等恢复。
- 通用审批取消：请求仓库 SQL 对 `pending` 可取消、`approved+failed` 可取消、`cancelled+failed` 重试不重复写动作/不改 `completed_at`、其他状态 `INVALID_STATUS`（仓储层行为由接口与 handler 测试覆盖）；执行器 `CancelExecutor` 调用或回退、`CancelGuard` 预检拒绝不改变请求、空意见 `REASON_REQUIRED`、无执行器 `APPROVAL_EXECUTOR_NOT_FOUND`、无财务副作用。
- 请求级动作锁 `WithActionLock` 服务委托；handler 在锁内重新读取请求并执行；取消失败后重试成功清空错误、保留原始 `cancel` 动作与 `completed_at`。
- finance：`ValidateCancelUnallocateRequest`/`ValidateCancelRefund` 状态判定（pending/cancelled 可取消，executed/rejected 或 posted/rejected 返回 not pending）；`ExecuteUnallocateRequest` 传入 `ApprovalRequestID` 且成功后不额外 mark；接口测试覆盖 12 并发取消压力（独立锁连接不占主连接池）。

### 8.2 接口 `TestStage4B2B`

专用库/脚本，端口 18101：
1. 无流程：反核销立即 200，核销/发票/凭证变化（兼容 Stage 3K）。
2. 有流程：申请 -> 202 pending；核销、发票、GL 不变；待办可见；审批请求金额/类型正确。
3. 待审批阻塞：同收付款再次反核销 -> 409 `UNALLOCATE_APPROVAL_PENDING`；新增核销 -> 409 `UNALLOCATE_APPROVAL_PENDING`。
4. 审批通过：admin 通用 approve -> executed；核销行删除、发票/收付款余额恢复、汇兑反核销凭证生成；执行字段记录。
5. 拒绝：意图 rejected，核销/发票/GL 不变；拒绝后可重新申请/核销。
6. 自批/非审批人/NOT_APPROVER。
7. 执行失败/重试与取消退出：关闭 GL 期间，审批通过 -> execution failed；重开期间 `/execute` -> executed；仅反核销一次、凭证不重复；另一请求在 failed 后调用 `/cancel`（含空意见 400、审批意见必填）-> 请求 `cancelled/executed`、意图 `cancelled`、无核销/发票/GL 副作用、阻塞解除、可重新申请/核销。
8. 并发重复申请与并发审批只成功一次；对同一 `approved/failed` 请求并发 `/execute` 与 `/cancel` 时恰好一个成功（另一个 409 `INVALID_STATUS`），且 `cancelled` 请求绝无反核销/FX 反核销凭证副作用。
9. 权限、幂等/冲突、无执行器拒绝、待审批请求取消、审计、列表/详情契约：`Idempotency-Key` 在 202 待审批路径同键同体重放 202 且不新增意图/审批请求，同键异体 409 `IDEMPOTENCY_CONFLICT`；订单类型调用 `/cancel` 返回 400 `APPROVAL_EXECUTOR_NOT_FOUND` 且无动作/状态变化；`pending` 请求 `/cancel` -> 请求/意图 cancelled 且无财务副作用；无执行器的审批请求无法通用审批；`approved/executed` 请求 `/cancel` -> 409 `INVALID_STATUS`。
10. 取消执行器失败重试：通过测试库临时触发器让意图取消更新抛出瞬时异常，首次 `/cancel` 执行失败 -> 200 `cancelled/failed`、无财务副作用、仅一条原始 `cancel` 动作、`completed_at` 记录一次；再次失败仍不重复动作且 `completed_at` 不变；移除故障后重试 `/cancel` -> 200 `cancelled/executed`、`execution_error=""`、动作仍为原始单条 `cancel`、`completed_at` 不变；已完成取消再调用返回 409 `INVALID_STATUS`。
11. 取消预检：将待审批意图状态改为 `executed`（故障注入）后调用 `/cancel` -> 409 `INVALID_STATUS`，请求保持 `pending`、无动作、无财务变化、待办仍存在；恢复意图后由 reject 清理。
12. 主连接池耗尽压力：12 个并发 `/cancel`（大于默认 `DB_MAX_CONNS=10`）全部完成，恰好一个 200 `cancelled/executed`、11 个 409 `INVALID_STATUS`，仅一条 `cancel` 动作、无财务副作用。
13. 清理流程/期间。

### 8.3 干净库

`mlf_erp_stage4b2b_clean`：迁移 33，Stage 3B–4B2B；数据核对：无 pending 意图、核销/发票余额一致、无重复反核销行/GL、执行元数据完整。

## 9. 验收

- [ ] 匹配流程反核销不立即改核销/发票/GL。
- [ ] 通过后执行一次；拒绝无副作用；失败可重试，`approved/failed` 可通过 `/cancel` 取消并解除阻塞且无财务副作用。
- [ ] 待审批期间阻止同收付款核销和再次反核销。
- [ ] 无流程保持 200 兼容。
- [ ] 流程/待办/收付款页/SDK/OpenAPI 完整。
- [ ] 单元、接口、干净库通过。
- [ ] 用户审阅。

## 10. 已知限制

- 仅反核销；发货/收货/退货/期间重开待 4B-2C。
- 反核销仍为按发票整行、无恢复/撤销。
- 执行是审批后独立事务，失败依赖 `/execute` 重试或 `/cancel` 取消释放阻塞；取消执行器失败可重试 `/cancel`（重试不再新增 `cancel` 动作）；取消预检依赖动作锁，若在预检后由非动作路径直接并发修改财务意图，执行器取消仍会失败并可留待重试/排查。
- 待审批期间阻塞该收付款新增核销，可能影响并行操作。
- 审批请求无超时/超期自动状态（沿用既有审批模型，不设超时审批状态）；申请人撤回、委托、并行/会签、通知、流程版本历史不在本阶段。
- 审批请求列表 N+1 等既有性能限制未处理。
