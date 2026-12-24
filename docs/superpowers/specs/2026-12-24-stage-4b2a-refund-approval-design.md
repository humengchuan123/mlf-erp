# Stage 4B-2A 贷项退款审批设计

> 日期：2026-12-24
> 分支：`stage-4b2a-refund-approval`
> 范围：4B-2A（贷项退款审批；反核销/发货/收货/退货/期间重开审批留到 4B-2B）
> 关联：`docs/superpowers/specs/2026-11-26-stage-4b-approval-workflow-design.md`

---

## 1. 目标

把贷项单退款纳入通用审批流，保证退款在审批通过前不改变贷项余额、不生成 GL 凭证：

- 匹配到 `credit_note_refund` 审批流时，先创建 `pending_approval` 退款行和审批请求，不执行退款。
- 审批最终通过后执行退款（更新贷项余额、GL 凭证）；拒绝后标记退款 rejected，无余额/GL 副作用。
- 无匹配流程时保持原有立即退款行为与响应。
- 新增通用审批动作入口，供非订单类审批执行器使用；订单审批端点保持不变。
- 审批执行失败可记录并可重试，不重复退款。
- 流程配置、待办页、SDK/OpenAPI/前端和测试完整。

## 2. 非目标（4B-2B）

- 收付款反核销审批、销售发货/采购收货审批、退货审批、期间重开审批。
- 并行/会签/委托/升级/通知/审批版本历史。
- 退款撤销/反冲（退款目前仍为一次性终态）。
- 退款审批的专用财务审批权限（复用 `system.approval.act`，步骤仍校验角色/用户）。

## 3. 数据模型（迁移 32）

### 3.1 审批文档类型扩展

`approval_flows.document_type`、`approval_requests.document_type` 的 CHECK 增加：

```text
credit_note_refund
```

### 3.2 审批请求执行状态

`approval_requests` 增加：

| 字段 | 类型 | 说明 |
|---|---|---|
| `execution_status` | text NOT NULL DEFAULT 'none' | `none/executed/failed` |
| `execution_error` | text NOT NULL DEFAULT '' | 最近执行错误 |
| `executed_at` | timestamptz NULL | |
| `executed_by` | uuid NULL | |

`execution_status` CHECK in (`none`,`executed`,`failed`)。订单审批不设置执行器，保持 `none`。

### 3.3 退款状态

`finance_credit_note_refunds.status` CHECK 扩展为：

```text
pending_approval, posted, rejected, cancelled
```

部分唯一索引：

```sql
CREATE UNIQUE INDEX finance_credit_note_refunds_pending_idx
ON erp.finance_credit_note_refunds (tenant_id, credit_note_id)
WHERE status = 'pending_approval';
```

同一贷项单最多一个待审批退款。待审批行存金额、汇率、退款日期、方式、来源、备注、编码；`base_amount/cash_base_amount/fx_adjustment` 存预估值，最终执行时按当时贷项余额重算并覆盖。

### 3.4 Down

- 存在 `pending_approval` 退款或 `execution_status <> 'none'` 的请求时拒绝回滚。
- 删除部分唯一索引、审批执行列；恢复旧 CHECK（只允许已存在值）。

## 4. 审批流匹配与文档类型

- 新增 `domain.DocumentCreditNoteRefund = "credit_note_refund"`。
- `FlowService` 校验允许四种类型：`sales_order`、`purchase_order`、`credit_note_refund`。
- 流程 UI 新增“贷项退款”；OpenAPI/SDK 文档类型联合同步。

## 5. 退款申请流程

### 5.1 准备退款（无资金副作用）

`POST /finance/credit-notes/:id/refunds` body 保持：

```json
{"refund_date":"2026-12-24","amount":"100.00","exchange_rate":"","method":"bank","reference":"","remark":""}
```

处理：

1. 校验金额、日期、方式、汇率（与现有退款一致）。
2. `PrepareRefund` 事务锁定贷项单，校验 `status=open`、剩余原币 ≥ 金额、计算预估 `base/cash/fx`，生成退款编码，插入 `pending_approval` 退款行（`voucher_code=''`）；不更新贷项余额、不生成凭证。
3. 同一贷项已有 pending 退款 -> 409 `REFUND_APPROVAL_PENDING`。
4. 调用 `approval.RequestService.Start`，`document_type=credit_note_refund`，`document_id=退款行ID`，`document_code=退款编码`，金额/本位币金额/币种/组织。
5. 无匹配流程（`started=false`）：在同一 HTTP 请求内立即执行该 pending 退款（见 §6），返回原有 200 贷项详情（兼容旧行为）。
6. 匹配流程（`started=true`）：返回 202：

```json
{
  "status":"pending_approval",
  "credit_note_id":"...",
  "credit_note_code":"...",
  "refund_id":"...",
  "refund_code":"...",
  "amount":"100.0000",
  "currency":"CNY",
  "approval_pending":true
}
```

- Start 失败时标记退款 `cancelled` 并返回错误。
- 无匹配流程但立即执行失败时标记退款 `cancelled` 并返回原错误。
- `Idempotency-Key` 继续由中间件保护退款 POST。

### 5.2 通用审批动作

`approvalhttp.Register` 增加执行器注册表 `map[domain.DocumentType]Executor`：

```go
type Executor interface {
    ExecuteApproved(ctx context.Context, documentID, requestID string) error
    ExecuteRejected(ctx context.Context, documentID, requestID string) error
}
```

新增端点（权限 `system.approval.act`）：

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/v1/approvals/requests/:id/approve` | body `{comment?}`；审批当前步骤；最终通过后调用执行器 |
| POST | `/api/v1/approvals/requests/:id/reject` | body `{comment}`；拒绝并调用执行器 |
| POST | `/api/v1/approvals/requests/:id/execute` | 已通过但执行失败/未执行时重试执行器 |

规则：

- 未注册执行器的类型（订单）不能走通用端点，返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`；订单继续使用 `/sales|purchase/orders/:id/approve|reject`。
- 审批引擎校验自批、当前步骤审批人、角色成员、超级管理员兜底不变。
- 最终通过：调用 `ExecuteApproved`；
  - 成功：`execution_status=executed`，`executed_at/by` 记录；
  - 失败：`execution_status=failed`，`execution_error` 记录，审批请求仍为 approved；响应 200 带 `execution_status:"failed"` 和错误信息，不重复退款；之后可调用 `/execute` 重试。
- 拒绝：调用 `ExecuteRejected`（标记退款 `rejected`，无余额/GL 变化），执行状态 recorded；失败记录 failed。
- `/execute` 仅允许 `status=approved` 且未 executed；成功标记 executed；重复调用已 executed 直接返回当前请求（幂等）。
- 审批步骤非最终步骤仍返回 pending；不执行。

## 6. 退款执行（最终通过/立即退款）

仓库方法 `ExecutePendingRefund` 单事务：

1. 锁 `finance_credit_note_refunds`（必须 `pending_approval`），无行/状态不符 -> `ErrRefundNotPending`/`ErrConflict`。
2. 锁对应 `finance_credit_notes`；校验 `status=open`、剩余原币 ≥ 退款金额、剩余本位币足够分摊。
3. 按执行时点贷项剩余重算 `base_amount = AllocateBase(remaining, remainingBase, amount)`、`cash_base = CashBase(amount, storedRate)`、`fx = FXAdjustment(cashBase, base)`。
4. 更新退款行 `status=posted`、重算金额、`voucher_code`；更新贷项 `refunded_*`、`remaining_*`、状态。
5. 调用 `PostCreditNoteRefund` 生成凭证（来源退款 ID/编码、退款日期、金额、方式）。
6. 提交；返回退款行。

失败回滚：余额、退款状态、凭证均不变；退款保持 `pending_approval`，审批执行状态 failed，可重试或拒绝。

同一退款只能执行一次：执行事务锁 + `status='pending_approval'` 守卫；重复执行返回已 posted 退款（幂等）或 `ErrConflict`。已在通过后执行的订单审批不重复。

## 7. 拒绝/取消

- `ExecuteRejected`：`UPDATE finance_credit_note_refunds SET status='rejected' WHERE tenant/id AND status='pending_approval'`；不改变贷项、余额、GL。
- 申请方在待审批时可使用通用 reject（需审批权限/步骤审批人）或后续阶段加撤回；本阶段不新增申请人撤回端点。
- 退款行被拒绝后同一贷项可再次申请。

## 8. API/错误码

### 8.1 审批接口

- `POST /api/v1/approvals/requests/:id/approve`
- `POST /api/v1/approvals/requests/:id/reject`
- `POST /api/v1/approvals/requests/:id/execute`
- 权限：`system.approval.act`
- 400 `APPROVAL_EXECUTOR_NOT_FOUND`；400 `REASON_REQUIRED`（reject 空意见）；409 `NO_PENDING_APPROVAL`/`NOT_APPROVER`/`SELF_APPROVAL`/`INVALID_STATUS`；404 `NOT_FOUND`。

### 8.2 退款接口

- 202 pending 响应（见 §5.1）；无流程/审批通过后仍为 200 贷项详情（审批通过是独立接口，不返回贷项详情）。
- 409 `REFUND_APPROVAL_PENDING`：同一贷项已有待审批退款。
- 409 `REFUND_NOT_PENDING`：执行/拒绝时退款不在待审批状态。
- 审批执行失败：响应 200 `execution_status=failed`，包含 `execution_error`，不返回 5xx（审批已完成，执行可重试）。

### 8.3 审批请求 DTO

`ApprovalRequest` 增加：`execution_status`、`execution_error`、`executed_at`、`executed_by`。列表/详情/待办包含。

## 9. 前端/SDK/OpenAPI

- 流程配置：`document_type` 增加 `credit_note_refund`（贷项退款）。
- 待我审批：
  - 退款待办的批准/拒绝调用通用 `approvalApi.approveRequest/rejectRequest`；订单仍调用销售/采购 API。
  - 类型标签“贷项退款”；详情显示执行状态/错误；已通过但失败可在请求详情重试执行（若页面可打开）。
- 贷项单退款弹窗：
  - 202 响应提示“已提交审批，审批通过后执行退款”，关闭弹窗并刷新详情/列表；不把 202 当普通贷项响应。
  - 状态显示 pending_approval/rejected/cancelled。
- OpenAPI 1.6.1/1.7.0 增加通用审批路径、执行字段、退款 202/错误、文档类型枚举。
- SDK：`approvalApi.approveRequest/rejectRequest/executeRequest`；`financeApi.creditNotes.refund` 返回 `CreditNote | RefundPendingResponse`；类型联合。

## 10. 测试

### 10.1 单元测试

- 审批文档类型校验允许 `credit_note_refund`。
- 执行器注册/查找、未注册类型拒绝。
- 退款准备/执行/拒绝的领域/服务行为（可用 fake repo）。
- 通用审批执行失败/重试状态转换（fake executor）。

### 10.2 接口测试 `TestStage4B2A`

专用库 `mlf_erp_stage4b2a_test`，端口 180...：
1. 无流程：退款立即 200，贷项余额/退款 posted/GL 凭证（兼容）。
2. 有流程：demo_admin 申请退款 -> 202 pending；贷项余额不变、无凭证；待办含 `credit_note_refund`。
3. demo_admin 审批 -> 403 `NOT_APPROVER`；admin 通过 -> 200 executed；退款 posted、余额更新、GL 凭证、审计；待办消失。
4. 拒绝：admin reject -> 退款 rejected，贷项余额/GL 不变。
5. 自批：申请人=审批步骤用户 -> 403 `SELF_APPROVAL`。
6. 同贷项重复 pending -> 409 `REFUND_APPROVAL_PENDING`；拒绝后可重新申请。
7. 执行失败/重试：关闭期间后通过审批 -> 200 execution_status failed；重开期间后 `/execute` -> executed、退款 posted、无重复凭证。
8. 无执行器类型（订单）走通用端点 -> 400 `APPROVAL_EXECUTOR_NOT_FOUND`。
9. 权限：无 `system.approval.act` 403；流程配置/待办可见。
10. 幂等/审计/流程文档类型/列表详情 execution 字段。

### 10.3 干净库

`mlf_erp_stage4b2a_clean`：迁移 32，Stage 3B–4B2A；数据核对：无重复 pending 退款、无重复 GL、审批执行状态一致、退款余额不变量。

## 11. 验收标准

- [ ] 匹配流程的退款不立即产生资金/GL 副作用。
- [ ] 最终审批通过执行一次退款；拒绝无副作用。
- [ ] 执行失败可重试且不重复退款。
- [ ] 无流程保持原有立即退款。
- [ ] 通用审批端点只对已注册类型生效，订单仍走原端点。
- [ ] 流程配置/待办/贷项页/SDK/OpenAPI 完整。
- [ ] 单元、接口、干净库通过。

## 12. 已知限制

- 仅贷项退款；反核销/发货/收货/退货/期间重开审批在 4B-2B。
- 仅单级通用审批动作；无申请人撤回/委托/通知。
- 执行是审批后独立事务；执行失败依赖重试，不自动补偿。
- 退款执行按当时贷项余额重算本位币分摊；若期间关闭/余额不足，审批可先通过但执行 failed。
- 待审批退款预览金额可能与执行时不同（按当时余额）。
