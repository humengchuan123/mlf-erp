# Stage 4B-2C 业务操作审批设计（发货/收货/退货/期间重开）

> 日期：2026-12-25
> 分支：`stage-4b2c-operation-approvals`
> 范围：4B-2C（销售发货、采购收货、销售退货、采购退货、总账期间重开、成本期间重开的审批 gating）
> 关联：`docs/superpowers/specs/2026-12-24-stage-4b2b-unallocate-approval-design.md`

---

## 1. 目标

把 6 类业务操作纳入现有通用审批引擎：

1. 销售发货 `POST /sales/orders/:id/ship` → `sales_shipment`
2. 采购收货 `POST /purchase/orders/:id/receive` → `purchase_receipt`
3. 销售退货 `POST /sales/shipments/:id/returns` → `sales_return`
4. 采购退货 `POST /purchase/receipts/:id/returns` → `purchase_return`
5. 总账期间重开 `POST /finance/periods/:id/reopen` → `gl_period_reopen`
6. 成本期间重开 `POST /inventory/cost-periods/:id/reopen` → `cost_period_reopen`

要求：

- 存在匹配的启用的审批流时：先校验并创建 `pending_approval` 操作意图与审批请求，**不产生任何业务/库存/发票/GL/期间副作用**，返回 202 待审批响应。
- 无匹配流程时：保持原有端点行为、状态码（201/200）、响应体、校验错误与幂等行为完全兼容；不创建操作意图。
- 通用审批 `approve/reject/execute/cancel` 复用现有端点/动作锁/执行字段/审计；最终通过执行一次原业务事务；拒绝/取消仅更新意图状态，无副作用；执行失败记录 `failed` 并可 `/execute` 重试或 `/cancel` 取消释放阻塞；取消失败可重试。
- 待审批期间同一业务源单据阻止新的审批意图与直接执行（409 `<TYPE>_APPROVAL_PENDING`），避免并发超发/超收/超退/重复重开；拒绝或取消后解除阻塞，通过执行后源单据状态已反映。
- 保留现有无流程测试/并发测试语义（如并发采购退货仍返回 1×201 + 1×409 `OVER_RETURN`）。

## 2. 非目标

- GL/成本期间关闭、订单审批、贷项退款/反核销已实现行为不变。
- 撤销/反冲已执行发货、收货、退货、期间重开；审批通过后不可逆。
- 部分行审批/多级会签/委派/通知；仅复用现有单级顺序流程。
- 申请人自行撤回（由具备 `system.approval.act` 的审批人通过通用 `/cancel` 操作）。
- 超时/过期自动处理。
- 历史无流程单据自动补审批。

## 3. 数据模型（迁移 34）

### 3.1 审批文档类型

`approval_flows.document_type`、`approval_requests.document_type` CHECK 增加 6 个类型：

`sales_shipment`、`purchase_receipt`、`sales_return`、`purchase_return`、`gl_period_reopen`、`cost_period_reopen`（保留原 `sales_order`、`purchase_order`、`credit_note_refund`、`payment_unallocate`）。

### 3.2 `erp.approval_operation_requests`（通用操作意图）

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uuid PK | 审批 `document_id` |
| `tenant_id` | uuid NOT NULL | |
| `org_id` | uuid NOT NULL | 业务单据组织 |
| `document_type` | text NOT NULL | 上述 6 类型 CHECK |
| `source_id` | uuid NOT NULL | 源单据 ID：订单/发货单/收货单/期间 ID |
| `document_code` | text NOT NULL | 源单据编号：订单号/发货单号/收货单号/期间 `YYYY-MM` |
| `currency` | text NOT NULL | 审批币种；期间重开为 `CNY` |
| `requested_amount` | numeric(19,4) NOT NULL DEFAULT 0 | 原币金额；期间重开为 0 |
| `requested_base_amount` | numeric(19,4) NOT NULL DEFAULT 0 | 本位币金额（流程匹配用）；期间重开为 0 |
| `reason` | text NOT NULL DEFAULT '' | 退货/成本期间重开必填；发货/收货/总账重开为空 |
| `payload` | jsonb NOT NULL DEFAULT '{}' | 规范化请求参数（执行时重放） |
| `status` | text NOT NULL DEFAULT 'pending_approval' | `pending_approval/executed/rejected/cancelled` |
| `created_by` | uuid NOT NULL | 申请人（执行人/业务单据 created_by 使用） |
| `created_at` | timestamptz NOT NULL DEFAULT now() | |
| `executed_at` | timestamptz | 执行时间 |
| `executed_by` | uuid | 审批执行人 |
| `updated_at` | timestamptz NOT NULL DEFAULT now() | |

约束/索引：

- `UNIQUE (tenant_id, id)`；`CHECK (requested_amount >= 0 AND requested_base_amount >= 0)`；`CHECK (document_code <> '' AND currency <> '')`；`document_type` 6 类型 CHECK；`status` CHECK。
- 部分唯一索引 `approval_operation_requests_pending_idx (tenant_id, document_type, source_id) WHERE status='pending_approval'`：同一业务源单据同一类型最多一个待审批意图。
- 查询索引 `(tenant_id, document_type, source_id, status)`。
- Down guard：若 `approval_operation_requests` 存在任何行，或存在 6 个新类型的 `approval_flows`/`approval_requests`，拒绝回滚；否则 drop 表并恢复迁移 33 的 document_type CHECK。更新 `db/migrations/README.md`。

### 3.3 payload 约定

- `sales_shipment`：`{order_id, shipment_date, exchange_rate?, remark, lines:[{order_line_id, quantity}]}`。准备阶段解析默认日期与汇率（若传入则保留），执行时使用保存的日期/汇率。
- `purchase_receipt`：`{order_id, receipt_date, exchange_rate?, remark, lines:[{order_line_id, quantity}]}`。
- `sales_return`：`{shipment_id, return_date, reason, remark, lines:[{shipment_line_id, quantity}]}`。
- `purchase_return`：`{receipt_id, return_date, reason, remark, lines:[{receipt_line_id, quantity}]}`。
- `gl_period_reopen`：`{period_id}`。
- `cost_period_reopen`：`{period_id, reason}`。

payload 按 JSON 存储，服务层 marshal/unmarshal；执行时重新校验业务状态/期间/库存/成本/余额，使用 `scope.Filter{DataScope:"all"}` 与意图 `org_id`、`created_by` 作为申请人身份（不使用审批人身份写业务 created_by/reopened_by）。

## 4. 通用操作意图与执行器

### 4.1 领域与服务

- `approval/domain/operation_intent.go`：`OperationIntent`、状态常量、`ErrOperationPending`（重复 pending）、`ErrOperationNotPending`（非 pending 执行/取消）。
- `approval/domain/repositories.go` 增加 `OperationIntentRepository`：`CreateOperationIntent`、`GetOperationIntent`、`MarkOperationIntentStatus`（条件 `pending_approval`；已是目标状态幂等；否则 `ErrOperationNotPending`）、`HasPendingOperationIntent(ctx, tenantID, documentType, sourceID, excludeIntentID)`。
- postgres 实现 `approval/infra/postgres/operation_intent_repository.go`：唯一 pending 冲突映射 `ErrOperationPending`；payload 以 jsonb 存取。
- `approval/app/intent_service.go`：`Create(ctx, CreateIntentInput)`（生成 UUID、状态 pending、created_at；tenant/requestedBy 来自入参/上下文）、`Get(ctx, id)`、`MarkStatus(ctx, id, status)`、`Reject(ctx,id)`、`Cancel(ctx,id)`、`ValidateCancel(ctx,id)`（pending/cancelled -> nil；executed/rejected -> `approvaldomain.ErrInvalidStatus`）、`HasPending(...)`、`RequesterContext(ctx, intent)`（返回 tenant=`intent.TenantID/OrgID`、actor=`{UserID:intent.CreatedBy, TenantID, OrgID, DataScope:"all"}` 的 context）。
- 新增 `RequestService.MatchFlow(ctx, orgID, documentType, baseAmount) (bool, error)`：调用 `flows.FindMatching` 仅判断是否存在匹配流程，不创建请求。
- `approval/app/operation_executor.go`：`OperationExecutor` 组合 `*IntentService` 与 `execute func(ctx, intentID string) error`：
  - `ExecuteApproved`：调用 `execute(ctx, documentID)`（内部先读取意图；已 `executed` 幂等返回 nil；非 pending 返回错误；执行业务服务并在同一业务事务内标记 executed）。
  - `ExecuteRejected`：`intents.Reject(ctx, documentID)`。
  - `ExecuteCancelled`：`intents.Cancel(ctx, documentID)`。
  - `ValidateCancel`：`intents.ValidateCancel(ctx, documentID)`。
  - `cmd/api/main.go` 为 6 个类型各注册一个 `OperationExecutor`（闭包调用对应模块的 `Execute...ForApproval`）。

### 4.2 事务内意图守卫（防取消后副作用/并发重复执行）

新增 `internal/platform/approvalintent` 助手（仿 `costperiod`，接口接受 pgx tx/pool）：

- `LockPending(ctx, tx, tenantID, intentID, documentType, sourceID)`：`SELECT status ... WHERE tenant_id=$1 AND id=$2 AND document_type=$3 AND source_id=$4 FOR UPDATE`；`pending_approval` 通过；`executed` -> `ErrAlreadyExecuted`；其他 -> `ErrNotPending`；不存在 `ErrNotFound`。
- `MarkExecuted(ctx, tx, tenantID, intentID, userID)`：条件 `status='pending_approval'` 更新为 `executed`、`executed_at=now()`、`executed_by=userID`、`updated_at=now()`；影响行数非 1 -> `ErrNotPending`。
- `HasPending(ctx, q, tenantID, documentType, sourceID, excludeIntentID)`：判断是否存在其他 pending 意图（`id <> excludeIntentID`）。

各业务仓库在写入事务内：

- 有 `ApprovalRequestID`（意图 ID）时：事务开始先 `LockPending`（校验类型/源 ID/状态），业务写入完成后 `MarkExecuted`，再提交；任何错误整体回滚，意图保持 pending。
- 无 `ApprovalRequestID` 时（legacy 直接路径）：若存在同类型/源单据 pending 意图，返回各模块的 pending 冲突领域错误 → HTTP 409 `<TYPE>_APPROVAL_PENDING`。
- 业务事务内既有校验（订单状态、剩余数量、库存/成本、期间、期间状态等）保持权威；执行失败整体回滚，意图 pending，审批请求 failed，可 `/execute` 重试或 `/cancel` 取消。

### 4.3 端点流程（6 个端点统一）

1. 现有参数解析/格式校验/权限校验保持不变。
2. **准备阶段**：调用新增 prepare 逻辑（在现有 app service/domain 中提取只读校验/计算，不写库），保留现有业务校验错误码/状态码，并得到：normalized payload、`org_id`、`source_id`、`document_code`（源单据编号；期间为 `YYYY-MM`）、`currency`、`requested_amount`、`requested_base_amount`。
   - 发货：订单状态/行数量/剩余可发、日期、汇率解析、税额/金额/本位币合计；生成 payload。
   - 收货：订单状态/行数量/剩余可收、日期、汇率、税额/金额/本位币合计。
   - 退货：源发货单/收货单状态 `posted`、日期不早于源单据、行归属/数量/累计退货限制、累计差额金额/本位币/成本。
   - 总账期间重开：期间存在；若期间已 `open` 保持 legacy 200 no-op（不进入审批）；
   - 成本期间重开：已有校验（UUID、reason 必填/长度）后，期间存在；非 `closed` 保持原错误（409 `CONFLICT`）。
3. 调 `MatchFlow(orgID, documentType, requested_base_amount)`：
   - 无匹配流程：直接走 legacy 服务路径（201/200 原响应）；若存在 pending 意图，仓库守卫返回 409 `<TYPE>_APPROVAL_PENDING`。不创建意图。
   - 有匹配流程：创建 pending 意图（payload、金额、org、源单据、created_by=actor.UserID）；唯一 pending 冲突 → 409 `<TYPE>_APPROVAL_PENDING`。再调用 `approvals.Start(StartInput{TenantID, OrgID, DocumentType, DocumentID:intent.ID, DocumentCode:intent.DocumentCode, RequestedBy:actor.UserID, Amount, BaseAmount, Currency})`：
     - `Start` 失败：将意图置 `cancelled`，返回原错误映射。
     - `started=false`（竞态流程停用）：立即按意图执行（等价无流程）；执行失败将意图置 `cancelled` 并返回原业务错误映射；成功返回 legacy 201/200 响应并记 legacy 审计。
     - `started=true`：记请求审计，返回 **202**：

```json
{
  "status": "pending_approval",
  "document_type": "sales_shipment",
  "document_code": "SO-...",
  "source_id": "...",
  "request_id": "...",
  "amount": "100.0000",
  "base_amount": "100.0000",
  "currency": "CNY",
  "approval_pending": true
}
```

`request_id` 为操作意图 ID（审批请求 `document_id`），不是审批请求 ID。期间重开 `amount/base_amount="0.0000"`、`currency="CNY"`、`document_code` 为 `YYYY-MM`。

4. 执行（通用审批执行器/无流程立即执行）：加载意图，`executed` 幂等返回 nil，非 pending 返回错误；用 `RequesterContext`（申请人身份 + 全部数据范围）调用 `...ForApproval(execCtx, payload, intent.ID)`；业务仓库事务内检查/标记意图并完成原业务事务。执行失败不留下部分业务变更（事务回滚），意图保持 pending，审批请求 `approved/failed`，HTTP 200。
5. 拒绝/取消：`IntentService.Reject`/`Cancel` 仅更新意图状态（条件 pending；已目标状态幂等；已 executed/rejected 拒绝），不触碰业务数据/期间/库存/GL。取消预检 `ValidateCancel` 在请求状态转换前拒绝已 executed/rejected 意图（409 `INVALID_STATUS`）。

### 4.4 各流程细节

- **销售发货**：`ShipmentService` 提取 prepare/validation（含 FX 解析、税额/体积/本位币、payload 规范化）；新增 `ShipForApproval(ctx, orderID, input, intentID)`（复用 `Ship`，将 `ApprovalRequestID` 写入 `domain.Shipment`）。`sales OrderRepository.Ship` 增加意图守卫（docType `sales_shipment`、source=orderID），无意图路径检查 pending → `ErrShipmentApprovalPending`。执行仍走原事务：库存扣减、发货行、应收发票、GL 凭证、订单状态更新。
- **采购收货**：`ReceiptService` 提取 prepare；新增 `ReceiveForApproval`；`domain.Receipt.ApprovalRequestID`；`purchase Repository.Receive` 守卫（docType `purchase_receipt`、source=orderID）→ `ErrReceiptApprovalPending`；执行原事务：库存加权平均、入库流水、应付发票、GL、订单状态。
- **销售退货**：`ReturnService` 增加 `PrepareApproval`（通过 `ReturnRepository.Prepare` 只读加载/锁定无写：shipment posted、日期、`BuildReturnLines` 累计差额金额/成本）；`CreateForApproval` 将 `ApprovalRequestID` 传入 `ReturnCreateParams`；`ReturnRepository.Create` 守卫（docType `sales_return`、source=shipmentID）→ `ErrReturnApprovalPending`；执行原事务：退货行、`returned_qty`、库存恢复/流水、GL、贷项与发票抵减。
- **采购退货**：`ReturnService.PrepareApproval`（`ReturnRepository.Prepare`、`BuildReturnLines`、成本/金额）；`CreateForApproval`；`ReturnRepository.Create` 守卫（docType `purchase_return`、source=receiptID）→ `ErrReturnApprovalPending`；执行原事务：退货行、`returned_qty`、库存/成本校验与流量、GL、贷项与应付抵减。
- **总账期间重开**：`PeriodService` 增加 `PrepareReopen`（只读获取期间/状态）与 `ReopenForApproval(ctx, periodID, intentID)`；`PeriodRepository.Reopen` 增加 `approvalRequestID` 参数并事务内守卫（docType `gl_period_reopen`、source=periodID）→ `ErrPeriodReopenApprovalPending`；仅在期间 `closed` 时创建意图/进入审批（open 走 legacy no-op 200）。执行使用意图申请人 `org_id`/`created_by` 记录 `reopened_by`/FX/冲销凭证创建人；期间状态、反关账凭证、P&L/FX 冲销与原事务一致。
- **成本期间重开**：`CostPeriodService` 增加 `ReopenForApproval(ctx, periodID, reason, intentID)`；`CostPeriodRepository.Reopen` 增加 `approvalRequestID` 参数并事务内守卫（docType `cost_period_reopen`、source=periodID）→ `ErrCostPeriodApprovalPending`；原 reason/UUID/长度/非 closed 校验在准备与执行均保留；执行使用意图申请人身份/组织；差异冲回凭证逻辑与现有相同（GL 期间关闭时执行失败，重开 GL 后 `/execute` 重试）。

## 5. API 与错误码

- 待审批冲突（409）：
  - `SALES_SHIPMENT_APPROVAL_PENDING`
  - `PURCHASE_RECEIPT_APPROVAL_PENDING`
  - `SALES_RETURN_APPROVAL_PENDING`
  - `PURCHASE_RETURN_APPROVAL_PENDING`
  - `GL_PERIOD_REOPEN_APPROVAL_PENDING`
  - `COST_PERIOD_REOPEN_APPROVAL_PENDING`
- 202 通用待审批响应（上述 6 端点）；无流程保持原 201（发货/收货/退货）或 200（期间重开）。
- 现有业务错误码保持（`OVER_SHIPMENT`/`OVER_RECEIVE`/`OVER_RETURN`/`INSUFFICIENT_STOCK`/`COST_PERIOD_CLOSED`/`PERIOD_CLOSED`/`COST_VALUATION_NEGATIVE`/`COST_VARIANCE_RESIDUAL`/`YEAR_CLOSED`/`CONFLICT`/`REASON_REQUIRED` 等）。
- 通用审批错误沿用 approval：400 `REASON_REQUIRED`/`APPROVAL_EXECUTOR_NOT_FOUND`；403 `FORBIDDEN`/`NOT_APPROVER`/`SELF_APPROVAL`；409 `INVALID_STATUS`/`APPROVAL_NO_APPROVER`/`PENDING_APPROVAL_EXISTS` 等。
- 审批请求 DTO 沿用 `execution_status`（`none/executed/failed`）、`execution_error`、`executed_at`、`executed_by`、`steps`、`actions`。
- 权限不变：各业务操作原权限（`sales.order.write`、`purchase.order.write`、`sales.return.write`、`purchase.return.write`、`finance.period.close`、`inventory.cost.close`）+ 通用审批 `system.approval.act`。
- `Idempotency-Key`：现有发货/收货/退货路径已受保护；新增 `/api/v1/finance/periods/:id/reopen`、`/api/v1/inventory/cost-periods/:id/reopen` 到 `idempotency.DefaultProtectedPaths`，202/200/201 同 key 同体回放，不同体 409 `IDEMPOTENCY_CONFLICT`。
- 审计：
  - 请求路径新增动作：`sales.shipment.create_request`、`purchase.receipt.create_request`、`sales.return.create_request`、`purchase.return.create_request`、`finance.period.reopen_request`、`inventory.cost_period.reopen_request`（resource_type 对应源/目标资源，resource_id 为源单据 ID 或期间 ID）。
  - 无流程/立即执行成功保留原审计动作：`sales.shipment.create`、`purchase.receipt.create`、`sales.return.create`、`purchase.return.create`、`finance.period.reopen`、`inventory.cost_period.reopen`。
  - 审批动作由通用 handler 记录 `approval.request.approve/reject/execute/cancel`。

## 6. SDK / OpenAPI / 前端

- OpenAPI 版本 `1.9.0`：新增 6 个 document_type 枚举值；6 个端点增加 202 `ApprovalPendingResponse` 与对应 409 待审批错误；`ApprovalPendingResponse` schema 字段（上）；更新 `/finance/periods/{id}/reopen`、`/inventory/cost-periods/{id}/reopen` 202/409/参数说明；generic approval 动作描述包含新类型。
- SDK：
  - `ApprovalDocumentType` 增加 6 值；`ApprovalPendingResponse`（通用待审批响应）类型。
  - `salesApi.ship` 返回 `Promise<SalesShipment | ApprovalPendingResponse>`；`salesApi.returns.create` 返回 `Promise<SalesReturn | ApprovalPendingResponse>`。
  - `purchaseApi.receive` 返回 `Promise<PurchaseReceipt | ApprovalPendingResponse>`；`purchaseApi.returns.create` 返回 `Promise<PurchaseReturn | ApprovalPendingResponse>`。
  - `glApi.periods.reopen` 返回 `Promise<ApprovalPendingResponse | {id:string; status:string}>`（或明确 legacy 类型）；`inventoryApi.reopenCostPeriod` 返回 `Promise<CostPeriod | ApprovalPendingResponse>`。
- 前端：
  - `ApprovalFlowListView.vue` 筛选/表单/documentTypeLabel 支持 6 新类型（销售发货/采购收货/销售退货/采购退货/总账期间重开/成本期间重开）。
  - `PendingApprovalView.vue` `usesGenericApproval` 包含 6 新类型；标签；审批/拒绝/重试/撤回/放弃/重试取消逻辑复用；
  - `OrderListView.vue`（销售）`saveShip`：若返回 `status==='pending_approval'`（`approval_pending:true`）提示“已提交发货审批，审批通过后执行”，清空幂等 key、关闭弹窗、刷新列表/详情；不把 pending 当 shipment。
  - `ShipmentListView.vue` `saveReturn`：pending 提示“已提交销售退货审批，审批通过后执行”，清 key/关弹窗/刷新。
  - `purchase/OrderListView.vue` `saveReceive`：pending 提示“已提交收货审批，审批通过后执行”，清 key/关弹窗/刷新。
  - `PurchaseReceiptListView.vue` `saveReturn`：pending 提示“已提交采购退货审批，审批通过后执行”，清 key/关弹窗/刷新。
  - `PeriodListView.vue` `reopenPeriod`：若返回 202 pending 提示“已提交反关账审批，审批通过后执行”并刷新；legacy 200 保持原提示。
  - `CostReportView.vue` `submitReopen`：若返回 pending 提示“已提交成本期间重开审批，审批通过后执行”，关闭重开弹窗并刷新期间列表/详情；legacy CostPeriod 保持原逻辑。
  - `scripts/test/check-frontend.mjs` 增加对应断言（类型、返回联合、pending 判断与提示、OpenAPI 1.9.0/路径/枚举、包脚本 stage4b2c）。

## 7. 测试

### 7.1 单元

- approval：`MatchFlow`（存在/不存在）；`IntentService` 创建/唯一 pending/状态机（pending→executed/rejected/cancelled，幂等/非 pending 拒绝）；`ValidateCancel`；`OperationExecutor` 委托与取消预检；intent postgres 唯一约束映射（如可）。
- `approvalintent` 助手 SQL/参数（如可测）及各模块 prepare/for-approval 路径的单元测试（sales 发货/退货、purchase 收货/退货、GL/cost reopen 可测部分）。
- 既有 approval/finance/其他模块测试全部通过。

### 7.2 接口测试 `TestStage4B2C`

专用脚本 `scripts/test/stage4b2c-api.ps1`（数据库 `mlf_erp_stage4b2c_test`，端口 18102），`package.json` 增加 `test:api:stage4b2c`。覆盖：

1. 无流程兼容：6 个端点无匹配流程时保持原 201/200 响应与副作用（验证至少每类一次：发货、收货、销售退货、采购退货、总账重开、成本重开）。
2. `sales_shipment`：匹配流程 202 通用 pending 字段；订单/库存/发票/凭证不变、无发货行；待办可见；审批请求 `document_type=sales_shipment`、`document_id=意图ID`、金额/本位币/币种正确；admin approve → executed：发货行、库存扣减、应收发票、凭证、订单状态更新；拒绝无副作用；后续可重新申请。
3. `purchase_receipt`：202 无副作用；approve 执行收货（库存/应付/凭证/订单状态）；reject 无副作用。
4. `sales_return`：202 无副作用（`returned_qty`/库存/贷项/发票/凭证不变）；approve 执行退货（`returned_qty`、库存恢复、贷项、发票抵减、凭证）；reject 无副作用。
5. `purchase_return`：202 无副作用；approve 执行退货（库存/成本、贷项、应付抵减、凭证）；reject 无副作用。
6. `gl_period_reopen`：关闭当前/某期间；202 后期间仍 closed、库存/凭证不变；重复请求 409 `GL_PERIOD_REOPEN_APPROVAL_PENDING`；approve 执行重开（状态 open、反关账凭证/FX 反转、`reopened_by` 为申请人）；reject 后期间仍 closed；open 期间调用保持 legacy 200 no-op 且不产生意图。
7. `cost_period_reopen`：关闭成本期间；reason 必填校验先于审批；202 后期间仍 closed、库存写入仍 `COST_PERIOD_CLOSED`；重复 409 `COST_PERIOD_REOPEN_APPROVAL_PENDING`；approve 执行重开（状态 open、reversal 凭证、`reopened_by` 申请人）；reject 无副作用。
8. 待审批阻塞与解除：各源单据 pending 期间再次操作 409 对应 `*_APPROVAL_PENDING`（发货/收货按订单，退货按发货单/收货单，期间按期间）；拒绝/取消后允许重新操作。
9. 自批/非审批人/权限：混合两步流程自批 403 `SELF_APPROVAL`；`demo_dept` 无权限调用 6 端点及审批端点 403；审批列表/详情字段。
10. 执行失败/重试/取消：待审批意图存在时关闭期间使执行失败（如采购收货/销售发货在关闭的成本或 GL 期间；成本期间重开在 GL 期间关闭时差异冲回失败）→ approve 200 `approved/failed` 无副作用；修复后 `/execute` 成功一次且不重复；`approved/failed` `/cancel` 后无财务/库存副作用并解除阻塞。
11. 并发：同一源单据并发申请仅一个 202 + 一个 409；并发审批仅一个 200 + 一个 409，副作用一次；同请求并发 `/execute` 与 `/cancel` 恰好一个生效（可复用 4B2B 模式）。
12. 幂等：对 202 路径（如发货或期间重开）带 `Idempotency-Key` 同 key 同体重放 202 且不新增意图/审批请求、无重复副作用；同 key 异体 409 `IDEMPOTENCY_CONFLICT`。
13. 取消与预检：pending 请求 `/cancel` 后意图 cancelled、无副作用、阻塞解除；`/execute` 已执行请求幂等；取消预检/guard 对已 executed 意图拒绝（可采用单元/接口故障注入或集成覆盖）。
14. 审计、列表/详情契约（`document_type`/`document_id`/`document_code`/`execution_status`/`actions`、`steps`）与清理（停用测试流程、恢复期间 open、无 pending 意图/审批请求）。

### 7.3 干净库

`mlf_erp_stage4b2c_clean`：迁移 34 + seed + demo + API :18098，运行 `TestStage3|TestStage4`（Stage 3B–4B2C）全部通过；数据核对：迁移 34，`approval_operation_requests` 无 pending/无重复 pending，状态分布与审批请求执行字段一致，业务/库存/发票/GL/期间不变量无新增违反，2026 期间 open，无遗留启用流程；现有阶段数据核对保持。

## 8. 验收

- [ ] 6 类操作匹配流程时先生成 pending 操作意图/审批请求，不产生业务/库存/发票/GL/期间副作用，202 响应正确。
- [ ] 无流程保持原 201/200、错误与幂等行为。
- [ ] 通过执行一次并写回源单据/库存/发票/GL/期间；拒绝/取消无副作用；执行失败可 `/execute` 重试或 `/cancel` 取消；已执行/非 pending 状态处理正确。
- [ ] 待审批期间阻塞同源单据重复/并发操作（409 对应错误），拒绝/取消后解除；事务内守卫防止取消后副作用。
- [ ] 自批/权限/幂等/并发/审计/列表详情契约完整。
- [ ] SDK/OpenAPI 1.9.0/前端流程页/待办页/6 个业务页面/check-frontend 同步。
- [ ] 单元、专用库接口测试两次、干净库回归与数据核对通过；静态检查全部通过。
- [ ] 用户审阅。

## 9. 已知限制

- 审批通过后的执行是独立事务，执行期间期间关闭/库存不足/成本异常等会使执行 `failed`，需修复后重试或取消；审批请求金额/预估为本位币在准备时点计算，退货/执行成本等以执行时事务重算为准（FX 汇率/日期采用准备时解析值）。
- 待审批期间阻塞同一业务源单据（订单/发货单/收货单/期间）的后续同类型操作；订单取消、其他源单据操作与期间关闭不因本审批阻塞，可能导致执行失败并按上述重试/取消处理。
- 已执行操作不可撤销/反冲；退货/发货/收货不支持部分行审批（仍按整单申请，但保留现有部分数量/多次操作语义）。
- 无申请撤回、委托、并行/会签、通知、流程版本、超时处理；审批请求列表 N+1 既有性能限制。
- 操作意图 table 的 payload JSON 为业务参数快照；直接修改数据库源单据/期间可能使执行失败，按执行事务校验为准。
- 现有无流程并发测试语义保持；流程启用后同一源单据并发操作只允许一个待审批意图。
