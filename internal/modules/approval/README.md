# approval 模块

Stage 4B 通用审批流引擎，首期接入销售订单和采购订单；Stage 4B-2A 接入贷项单退款审批（`credit_note_refund`）；Stage 4B-2B 接入收付款反核销审批（`payment_unallocate`）。

## 数据模型

迁移 27 创建四张表，迁移 32 扩展审批与退款审批能力，迁移 33 增加收付款反核销审批：

- `approval_flows`：流程定义（单据类型、组织、条件、阈值、优先级、启停）；`document_type` 支持 `sales_order`、`purchase_order`、`credit_note_refund`、`payment_unallocate`。
- `approval_flow_steps`：顺序步骤（`role` / `user` 审批人）。
- `approval_requests`：单据审批请求（`pending/approved/rejected/cancelled`、当前步骤、申请人、金额）；迁移 32 增加执行字段：
  - `execution_status`：`none` / `executed` / `failed`，默认 `none`。
  - `execution_error`：最近一次执行错误，默认空字符串。
  - `executed_at` / `executed_by`：最近一次成功执行时间/执行人（失败不写入）。
- `approval_actions`：append-only 审批动作（`approve/reject/cancel/skip`、意见、审批人、时间）；`skip` 表示申请人本人的用户步骤被自动跳过，不代表通过。
- finance 迁移 33 新增 `finance_payment_unallocation_requests`：收付款反核销意图（`pending_approval`/`executed`/`rejected`/`cancelled`；同一收付款最多一个待审批意图的部分唯一索引）。

同一单据最多一个 `pending` 请求（部分唯一索引）。有审批请求（含历史）的流程禁止编辑/删除，但可通过独立停用接口切换 `active`。

## 匹配

- 按 `document_type` + `active` + 组织（NULL 为租户级，或等于单据组织）+ 条件匹配。
- 条件：`always` 或 `amount_gte`（订单使用本位币 `base_total_amount`；贷项退款使用准备退款时的预估本位币金额；收付款反核销使用选中核销行的原币/本位币金额合计）。
- 排序：组织专属优先、`priority DESC`、创建时间 DESC。
- 无匹配流程：不创建请求；订单保持原有直审行为，贷项退款保持原有立即退款行为，收付款反核销保持原有立即反核销行为。

## 审批人

- `role`：该角色下任意用户；通过 `erp.user_roles` 判断。
- `user`：指定用户。
- 顺序审批，每步一次动作；`approval_actions` 部分唯一索引防并发重复。
- 禁止自批：申请人不能审批自己的请求；创建/推进时跳过申请人的 `user` 步骤；全部跳过返回 `APPROVAL_NO_APPROVER`。
- 超级管理员可越过步骤审批人限制（角色或指定用户），但仍不能自批。
- 通用端点与订单端点共用同一审批引擎和审批人校验；自批校验先于步骤审批人校验。

## 状态与单据联动

```text
pending --approve(非最后一步)--> pending（current_step + 1）
pending --approve(最后一步)--> approved -> 订单 submitted -> approved
pending --reject--> rejected -> 订单 submitted -> draft
pending --cancel--> cancelled -> 订单 -> cancelled
```

- 审批中的订单保持 `submitted`。
- 拒绝后订单回 `draft`，重新提交创建新请求。
- 审批最终通过/拒绝后的订单转换使用审批授权范围（租户内），不要求审批人拥有订单的数据范围。

## API

### 流程、待办与历史

| 方法 | 路径 | 权限 |
|---|---|---|
| GET/POST | `/api/v1/system/approval-flows` | `system.approval.read` / `write` |
| GET/PUT/DELETE | `/api/v1/system/approval-flows/:id` | `system.approval.read` / `write` |
| POST | `/api/v1/system/approval-flows/:id/active` | `system.approval.write` |
| GET | `/api/v1/approvals/pending` | `system.approval.read` |
| GET | `/api/v1/approvals/requests` | `system.approval.read` |
| GET | `/api/v1/approvals/requests/:id` | `system.approval.read` |

请求 DTO 在列表、详情、待办均返回 `execution_status`、`execution_error`、`executed_at`、`executed_by`；`steps`/`actions` 始终为数组。

### 订单动作

- `POST /sales/orders/:id/approve` / `reject`，权限 `sales.order.approve`。
- `POST /purchase/orders/:id/approve` / `reject`，权限 `purchase.order.approve`。
- 提交 `POST /orders/:id/submit` 返回 `approval_pending`；如已有 pending 请求，保持 submitted 并返回 409 `PENDING_APPROVAL_EXISTS`。
- 非最后一步审批返回 `{status:"pending", current_step, approval_pending:true}`；最后一步通过后订单 approved。
- 取消订单会取消 pending 请求。

### 通用审批动作与执行器（Stage 4B-2A）

执行器注册表 `ExecutorRegistry` 以 `domain.DocumentType` 为键注册执行器：

```go
type Executor interface {
    ExecuteApproved(ctx context.Context, documentID, requestID string) error
    ExecuteRejected(ctx context.Context, documentID, requestID string) error
}

// 可选：未实现时取消动作回退调用 ExecuteRejected。
type CancelExecutor interface {
    ExecuteCancelled(ctx context.Context, documentID, requestID string) error
}
```

只有已注册执行器的单据类型可以使用通用端点；订单类型不注册执行器，继续使用专用订单端点。

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/approvals/requests/:id/approve` | `system.approval.act` | body `{comment?}`；审批当前步骤，最终通过执行 `ExecuteApproved` |
| POST | `/api/v1/approvals/requests/:id/reject` | `system.approval.act` | body `{comment}` 必填；拒绝并执行 `ExecuteRejected` |
| POST | `/api/v1/approvals/requests/:id/execute` | `system.approval.act` | 对已通过未执行/失败的请求重试 `ExecuteApproved` |
| POST | `/api/v1/approvals/requests/:id/cancel` | `system.approval.act` | body `{comment}` 必填；取消 `pending` 或 `approved + execution_status=failed` 的请求，执行 `ExecuteCancelled`（或回退 `ExecuteRejected`） |

规则：

- 未注册执行器的类型（订单）调用任一通用端点返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`，不写入动作或修改请求/订单。
- 非最后一步通过返回 200 `status:"pending"`、`execution_status:"none"`，不调用执行器。
- 最终通过：执行器成功则请求 `approved` + `execution_status:"executed"`，记录 `executed_at/executed_by`；失败则请求仍为 `approved` + `execution_status:"failed"`，记录 `execution_error`，不写 `executed_at/executed_by`，响应仍为 200（不返回 5xx），可调用 `/execute` 重试或 `/cancel` 取消。
- 拒绝：请求 `rejected`；执行器成功记录 `execution_status:"executed"`，失败记录 `failed`；拒绝原因空白返回 400 `REASON_REQUIRED`。
- 取消：仅允许 `pending` 的请求、`approved` 且 `execution_status=failed` 的请求，或 `cancelled` 且 `execution_status=failed` 的失败取消重试；新取消将请求置 `cancelled` 并记录 `cancel` 动作、`completed_at`（重试不重复写动作、不改 `completed_at`）；随后执行 `ExecuteCancelled`（未实现则回退 `ExecuteRejected`），成功记录 `execution_status:"executed"`、`executed_at/executed_by` 并清空 `execution_error`；失败记录 `execution_status:"failed"` 与错误，响应仍为 200，可再次 `/cancel` 重试。其他状态（含 `approved/executed`、`rejected`、`cancelled/executed`）返回 409 `INVALID_STATUS`；取消意见空白返回 400 `REASON_REQUIRED`。该路径用于放弃待审批申请、审批已通过但执行失败、或取消失败后的重试，不产生业务/财务副作用（由执行器保证）。
- 取消预检：执行器可实现可选 `CancelGuard`（`ValidateCancel(ctx, documentID, requestID) error`），handler 在动作锁内、`CancelByID` 之前调用；拒绝时直接返回错误且不改变请求状态、不写动作、不调用取消执行器。`payment_unallocate` 意图已 `executed`/`rejected` 或 `credit_note_refund` 退款已 `posted`/`rejected` 时预检映射为 409 `INVALID_STATUS`，避免把已执行财务数据的请求改为 `cancelled`。
- 串行化：所有通用动作（approve/reject/execute/cancel）在请求级 PostgreSQL 会话 advisory lock（按租户+请求 ID，使用独立于应用主连接池的专用锁连接，进程内最多 8 个并行锁连接，关闭连接即释放）内执行，加锁后重新读取并校验请求，涵盖执行器调用与 `MarkExecution`；同一请求的 `/execute` 与 `/cancel` 等并发动作只有一个能生效，其他返回 409 `INVALID_STATUS`。`/execute` 仅允许 `status=approved` 且未 `executed`；已 `executed` 的请求重复调用直接返回当前请求（幂等，不重复执行/审计）。
- 执行器失败只影响 `execution_status/execution_error`，审批状态不回滚；业务副作用由执行器自行事务回滚。审计动作 `approval.request.approve/reject/execute/cancel`。

### 贷项退款审批（credit_note_refund）

- 审批流 `document_type=credit_note_refund`，匹配后由 finance 模块创建 `pending_approval` 退款行并调用 `RequestService.Start`；申请单号/ID 为退款行 ID/编码。
- 最终通过执行 finance 执行器：将退款行置 `posted`、重算并更新贷项余额、写入凭证号并生成 `credit_note_refund` 凭证；失败（如期间关闭）保持退款 `pending_approval` 且余额/凭证不变，可重试。
- 拒绝执行 finance 执行器：退款行置 `rejected`，贷项余额与 GL 不变。
- 取消执行 finance 执行器：`pending_approval` 退款行置 `cancelled`（贷项详情 `refunds` 不返回已取消行），贷项余额与 GL 不变；只要审批请求处于 `pending` 或 `approved + execution_status=failed` 均可通过 `/cancel` 放弃，取消后可重新申请退款。申请 `pending` 请求时请求转 `cancelled` 且无退款副作用。
- 退款接口本身仍由 `finance.credit_note.refund` 权限保护并支持 `Idempotency-Key`；通用审批动作要求 `system.approval.act`。详见 `internal/modules/finance/README.md`。

### 收付款反核销审批（payment_unallocate）

- 审批流 `document_type=payment_unallocate`，匹配后由 finance 模块创建 `pending_approval` 意图（`finance_payment_unallocation_requests`）并调用 `RequestService.Start`；`document_id` 为意图 ID，`document_code` 为收付款编号，金额/本位币金额取选中核销行合计，币种为收付款币种。
- 最终通过执行 finance 执行器：以审批授权范围执行现有反核销事务（删除选中发票核销行、恢复收付款与发票余额/状态、按需生成 `fx_settlement_reversal` 凭证），成功后意图标记 `executed` 并记录 `executed_at/by`；同一意图重复执行幂等。
- 执行失败（如 GL 期间关闭）整体回滚，意图保持 `pending_approval` 且继续阻塞，审批请求为 `approved` + `execution_status=failed`、记录 `execution_error` 且不写 `executed_at/by`，响应仍为 200，可调用 `/execute` 重试。
- 拒绝执行 finance 执行器：意图标记 `rejected`，不修改核销、发票或 GL；拒绝后可重新申请或核销。
- 取消执行 finance 执行器：意图标记 `cancelled`，不修改核销、发票或 GL；`pending` 请求或审批已通过但执行失败（`approved + execution_status=failed`）的请求均可通过 `POST /approvals/requests/:id/cancel`（body `{comment}` 必填）取消，请求转 `cancelled` 并记录 `cancel` 动作，解除收付款阻塞且无财务副作用，取消后可重新申请或核销。若取消执行器失败，请求保持 `cancelled/failed`，可再次调用同一 `/cancel` 重试（不重复写 `cancel` 动作），成功后清空错误。
- 串行化：通用审批动作在请求级数据库锁内执行；同时反核销事务内对审批意图行加锁并再次校验 `pending_approval`、在同一事务标记 `executed`，因此并发 `/execute` 与 `/cancel` 只有一个生效，不会出现已取消请求仍生成反核销/凭证。
- 待审批期间对同一收付款重复反核销或新增核销返回 409 `UNALLOCATE_APPROVAL_PENDING`；申请接口仍由 `finance.payment.reverse` 保护，通用审批动作要求 `system.approval.act`。详见 `internal/modules/finance/README.md`。

## 错误码

- 400 `INVALID_APPROVAL_FLOW`
- 400 `APPROVAL_EXECUTOR_NOT_FOUND`（未注册执行器的单据类型调用通用端点）
- 400 `REASON_REQUIRED`（拒绝/取消原因为空）
- 403 `FORBIDDEN`（缺少权限）/ `NOT_APPROVER` / `SELF_APPROVAL`
- 404 `NOT_FOUND`
- 409 `FLOW_IN_USE`（含历史请求的流程编辑/删除）/ `PENDING_APPROVAL_EXISTS`（已有 pending，提交保持 submitted）/ `NO_PENDING_APPROVAL` / `ALREADY_ACTED` / `APPROVAL_NO_APPROVER` / `INVALID_STATUS`
- finance 反核销审批错误：409 `UNALLOCATE_APPROVAL_PENDING` / `UNALLOCATE_NOT_PENDING`（详见 finance README）

## 已知限制

- Stage 4B-2A/4B-2B 已接入 `credit_note_refund` 与 `payment_unallocate` 通用审批与执行器；销售发货、采购收货、销售/采购退货、期间重开审批留到 4B-2C。
- 跨模块状态转换/审批动作不是单事务；通用审批动作与执行器也是两个事务（审批先提交，执行状态单独记录），极端情况需人工核对。
- 不支持并行/会签/委托/升级/通知/复杂条件；无申请人自行撤回（需审批权限用户通过通用 `/cancel` 取消 `pending` 或 `approved + failed` 请求）。
- 流程无版本历史；有请求时不能编辑/删除，只能停用后新建。
- 角色步骤可能无人可批，需要管理员调整角色或流程。
- 超级管理员可越过步骤审批人限制（角色或指定用户，不能自批）。
- 执行器失败不自动重试；依赖调用方/审批人调用 `/execute` 重试，或通过 `/cancel` 取消释放阻塞。
