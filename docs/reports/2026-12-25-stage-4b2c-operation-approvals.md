# Stage 4B-2C 报告：业务操作审批（发货/收货/退货/期间重开）

> 日期：2026-12-25
> 分支：`stage-4b2c-operation-approvals`
> 功能 HEAD：`a19b740`（设计/计划 `e6f89e6`；操作意图/执行器/事务守卫 `275d0b0`；期间重开接入 `bf35d53`；采购收货/退货接入 `e117edb`；销售发货/退货接入 `b417942`；SDK/OpenAPI/前端 `2d9d0e8`；API 执行器/路由接线 `a843762`；首轮接口测试/脚本/文档/报告 `5226ba1`；复核修复 `f3f293c` 销售退货事务内读取、`9d5b524` 意图执行人归因审批人、`152e089` 执行人上下文单测；复核补测/文档 `a19b740`；最终文档/复审结论回填：本次提交）
> 设计：`docs/superpowers/specs/2026-12-25-stage-4b2c-operation-approvals-design.md`
> 计划：`docs/superpowers/plans/2026-12-25-stage-4b2c-operation-approvals.md`
> 状态：实现、单元测试、专用库接口测试（连续两次）、脚本、文档、SDK/OpenAPI/前端、复核修复（销售退货事务内读取、意图执行人归因）、复核补测（executed_by 归因、并发 execute/cancel、GL 冲销凭证、发货/收货拒绝无副作用、6 类 legacy 直连 pending 守卫）、干净库全链路回归与数据核对、静态检查完成；最终规格复核 **SPEC COMPLIANT**、最终质量复核 **APPROVED**（`a19b740`/`bc332ae`），待用户审阅。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 34：`approval_flows.document_type` / `approval_requests.document_type` 增加 `sales_shipment`、`purchase_receipt`、`sales_return`、`purchase_return`、`gl_period_reopen`、`cost_period_reopen`；新增通用操作意图表 `erp.approval_operation_requests`（payload、金额/本位币、原因、状态 `pending_approval/executed/rejected/cancelled`、追加 `executed_at/by`），部分唯一索引 `(tenant_id, document_type, source_id) WHERE status='pending_approval'` 保证同一源单据同类型最多一个待审批意图；Down 在存在意图行或新 6 类型审批流程/审批请求数据时拒绝回滚。
- 通用审批能力：`approval/domain/operation_intent.go`、`IntentService`（Create/Get/MarkStatus/Reject/Cancel/ValidateCancel/HasPending/RequesterContext）、`RequestService.MatchFlow`、`OperationExecutor`（`ExecuteApproved`/`ExecuteRejected`/`ExecuteCancelled`/`ValidateCancel`）、`approvalintent` 事务内意图守卫（`LockPending`/`MarkExecuted`/`HasPending`）；`cmd/api` 为 6 个类型注册执行器并接入业务 handler。
- 6 类业务操作接入审批门：
  - 销售发货 `POST /sales/orders/:id/ship` → `sales_shipment`（prepare 只读校验/汇率/税额/本位币金额/payload；`ShipForApproval`；订单事务内意图守卫；202 通用待审批）。
  - 采购收货 `POST /purchase/orders/:id/receive` → `purchase_receipt`（prepare 只读校验；`ReceiveForApproval`；收货事务内意图守卫）。
  - 销售退货 `POST /sales/shipments/:id/returns` → `sales_return`（`PrepareReturnApproval` 读取发货单/累计可退/金额/成本；`CreateForApproval`；退货事务内意图守卫）。
  - 采购退货 `POST /purchase/receipts/:id/returns` → `purchase_return`（`PrepareReturnApproval`/`CreateForApproval`；退货事务内意图守卫）。
  - GL 期间重开 `POST /finance/periods/:id/reopen` → `gl_period_reopen`（open 期间保持 legacy 200 no-op；closed 期间匹配流程生成意图/请求并 202；`ReopenForApproval` 以申请人身份重开并写 `reopened_by`、反关账/FX 冲回凭证）。
  - 成本期间重开 `POST /inventory/cost-periods/:id/reopen` → `cost_period_reopen`（UUID/reason/期间存在/closed 校验先于审批门；closed 期间匹配流程 202；`ReopenForApproval` 以申请人身份重开并记录 `reopened_by/reopen_reason`/差异冲回凭证；GL 关闭时执行失败）。
- 匹配流程时返回 202 通用待审批响应（`status:"pending_approval"`、`document_type`、`document_code`、`source_id`、`request_id`、`amount`、`base_amount`、`currency`、`approval_pending:true`）；`request_id` 为操作意图 ID（审批请求 `document_id`），无业务/库存/发票/GL/期间副作用；无匹配流程保持原 201/200 行为、错误码与幂等行为且不创建意图。
- 待审批期间同一源单据同类型再次申请/直接路径返回 409 `SALES_SHIPMENT_APPROVAL_PENDING` / `PURCHASE_RECEIPT_APPROVAL_PENDING` / `SALES_RETURN_APPROVAL_PENDING` / `PURCHASE_RETURN_APPROVAL_PENDING` / `GL_PERIOD_REOPEN_APPROVAL_PENDING` / `COST_PERIOD_REOPEN_APPROVAL_PENDING`；拒绝/取消后解除阻塞并可重新申请。
- 通用审批动作：最终通过/`/execute` 以申请人身份（`RequesterContext`，全数据范围）重放保存 payload 执行一次原业务事务，业务仓储在同一事务锁定/校验意图并标记 `executed`，重复执行幂等；拒绝/取消仅标记意图 `rejected`/`cancelled`，无副作用；`CancelGuard`（`ValidateCancel`）阻止取消已 executed/rejected 意图；`approved/failed` 请求可 `/cancel` 放弃并解除阻塞，取消失败重试沿用通用审批。
- 执行失败（成本期间关闭导致发货/收货失败、GL 期间关闭导致成本差异冲回失败等）整体回滚、意图保持 pending 继续阻塞，审批请求 `approved` + `execution_status=failed`、记录 `execution_error`、不写 `executed_at/by`、HTTP 200；修复后可 `/execute` 重试一次或 `/cancel` 取消。
- 幂等：6 个端点（含 `/finance/periods/:id/reopen`、`/inventory/cost-periods/:id/reopen`）加入 `idempotency.DefaultProtectedPaths`；202 待审批路径同 key 同体重放不新增意图/审批请求，同 key 异体 409 `IDEMPOTENCY_CONFLICT`。
- 审计：申请写 `sales.shipment.create_request`、`purchase.receipt.create_request`、`sales.return.create_request`、`purchase.return.create_request`、`finance.period.reopen_request`、`inventory.cost_period.reopen_request`；无流程/立即执行保留原业务动作；通用审批动作写 `approval.request.approve/reject/execute/cancel`。
- SDK/OpenAPI 1.9.0/前端：6 类型枚举、`ApprovalPendingResponse`、返回联合类型、流程配置/待办页类型、6 个业务页面 202 待审批提示与刷新；`check-frontend.mjs` 断言更新（含 `package.json` 的 `test:api:stage4b2c`）。
- 复核修复与补测（详见 1.4）：销售退货结果事务内读取（`f3f293c`）；通用审批执行器通过 `approvalintent.WithExecutor` 将意图 `executed_by` 记录为审批人而业务单据创建人/`reopened_by` 仍为申请人（`9d5b524`、单测 `152e089`）；`inventory/README.md` 成本期间重开校验顺序修正；接口测试新增 `executed_by` 归因、同请求并发 `/execute` vs `/cancel`、GL 重开凭证强断言、发货/收货拒绝无副作用、6 类 legacy 直连 pending 守卫覆盖。
- 接口测试 `TestStage4B2C`（16 个顶层子测试）、专用脚本 `scripts/test/stage4b2c-api.ps1`（库 `mlf_erp_stage4b2c_test`、端口 18102）、`package.json` 命令 `pnpm test:api:stage4b2c`、模块/迁移/根 README、路线图、本报告。

### 1.2 非目标

- GL/成本期间关闭、订单审批、贷项退款/收付款反核销既有行为不变。
- 已执行发货、收货、退货、期间重开的撤销/反冲；审批通过后不可逆。
- 部分行审批/多级会签/并行/委托/通知/流程版本历史/超时处理；申请人自行撤回（由具备 `system.approval.act` 的审批人通过通用 `/cancel`）；历史无流程单据自动补审批。
- 本轮复核修复见 1.4；未改动 `2d9d0e8` 的 SDK/OpenAPI/前端内容，`check-frontend.mjs` 的断言沿用首轮测试提交。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计与实现计划 | `e6f89e6` |
| 迁移 34、操作意图/服务/执行器/事务守卫、审批基础单测、幂等路径 | `275d0b0` |
| GL 期间重开 + 成本期间重开审批接入、handler/仓储/单测 | `bf35d53` |
| 采购收货/采购退货审批接入、handler/仓储/单测 | `e117edb` |
| 销售发货/销售退货审批接入、handler/仓储/单测 | `b417942` |
| SDK/OpenAPI 1.9.0/前端 6 页面/流程页/待办页/`check-frontend` 断言 | `2d9d0e8` |
| `cmd/api` 执行器注册、业务 handler 接线与幂等 reopen 路径 | `a843762` |
| 首轮接口测试 `TestStage4B2C`、专用脚本、`package.json`、文档、路线图、报告 | `5226ba1` |
| 复核修复：销售退货 `ReturnRepository.Create` 事务内读取结果后再提交 | `f3f293c` |
| 复核修复：意图执行人归因审批人（`approvalintent.WithExecutor/ExecutorFrom` + `OperationExecutor` + 仓储 `MarkExecuted`） | `9d5b524` |
| 复核补测：`approvalintent`/执行器执行人上下文单测 | `152e089` |
| 复核补测与文档：`TestStage4B2C` 覆盖缺口、inventory README 校验顺序、本报告/复核记录刷新 | 本次提交 `test(stage-4b2c): cover review gaps and refresh regression` |

### 1.4 复核修复与补测

- **销售退货事务内读取（`f3f293c`）**：`sales.ReturnRepository.Create` 在事务提交前读取/组装返回结果，避免提交后读取失败导致接口报错但业务已提交的问题；不改变事务内意图守卫与副作用语义。
- **意图 `executed_by` 归因审批人（`9d5b524`、`152e089`）**：`internal/platform/approvalintent` 新增 `WithExecutor(ctx, userID)` / `ExecutorFrom(ctx)`；`OperationExecutor.ExecuteApproved` 在调用业务执行前写入当前审批人（`currentUserID(ctx)`）；仓储的 `approvalintent.MarkExecuted` 优先使用上下文中的执行人写入 `approval_operation_requests.executed_by`，而业务执行仍使用 `RequesterContext`（申请人身份与 `org_id`/全数据范围），因此 `sales_shipments.created_by`、`sales_returns.created_by`、`purchase_receipts.created_by`、`purchase_returns.created_by`、`gl_period_closes.reopened_by`、`inventory_cost_periods.reopened_by` 保持申请人 `demo_admin`，`approval_operation_requests.executed_by` 与 `approval_requests.executed_by` 为审批人 `admin`。`152e089` 补充 `approvalintent` 与执行器上下文单测；接口测试在 6 类批准执行后用专用库查询同时断言审批请求/意图 `executed_by=admin` 且业务行创建人/重开人为 `demo_admin`。
- **README 校验顺序修正**：`internal/modules/inventory/README.md` 成本期间重开校验顺序改为与 `cost_period_handler.go`/`cost_period_service.go` 一致：UUID（非法 400 `BAD_REQUEST`）→ 请求体 JSON 绑定（非法 400 `BAD_REQUEST`）→ 原因必填/长度（空 400 `REASON_REQUIRED`、超长 400 `BAD_REQUEST`）→ 期间存在（缺失 404 `NOT_FOUND`）→ 期间 `closed`（非 closed 409 `CONFLICT`）→ 匹配审批流程。
- **接口测试覆盖补充（本次提交）**：
  - `executed_by` 归因：`stage4B2CQueryString` / `stage4B2CIntentExecutedBy` / `stage4B2CApprovalRequestExecutedBy` / `stage4B2CExpectExecutedBy` 复用专用库查询；6 类批准执行均断言意图与审批请求 `executed_by=admin`、业务行创建人/重开人=`demo_admin`。
  - 同请求并发 `/execute` vs `/cancel`：审批通过后因成本期间关闭执行失败、重开成本期间后并发调用，断言恰好 1×200（execute 胜者 `approved/executed`，cancel 胜者 `cancelled/executed`）+ 1×409 `INVALID_STATUS`；execute 胜者仅生成 1 条发货/应收发票/1 张凭证且无取消状态；cancel 胜者请求 `cancelled/executed`、意图 `cancelled`、无发货/发票/库存/凭证副作用；待办与意图最终一致，期间恢复 open。
  - GL 期间重开强断言：以人工费用凭证（6602/1002）确保关账生成 `period_close` 凭证（断言 `period_close` 计数 +1、凭证总数增加、关账记录有 `voucher_id`）；202 待审批期间断言期间 closed、凭证总数/`period_close_reversal` 计数/库存余额均不变；批准后断言期间 open、关账记录 `reopened`、`reversal_voucher_id` 指向 posted 的 `period_close_reversal` 凭证且来源/冲销目标正确、过滤列表可查、`period_close_reversal` 计数 +1、凭证总数增加；拒绝变体保持 closed、最新关账记录无冲销凭证/重开人、凭证总数与 `period_close_reversal` 计数不变；结束时冲销人工凭证避免污染后续测试。
  - 发货/收货拒绝无副作用：新增批准订单/采购订单的显式 202→admin 通用拒绝（200 `rejected/executed`），断言订单状态不变、无发货/收货行、应收/应付/全部发票总数、库存与凭证总数不变、待办消失、意图 rejected，并验证拒绝后可重新申请（新意图）再拒绝清理。
  - 6 类 legacy 直连 pending 守卫：对 `sales_shipment`、`purchase_receipt`、`sales_return`、`purchase_return`、`gl_period_reopen`、`cost_period_reopen` 分别创建 202 pending 后停用流程，再调用原端点合法 payload，断言返回对应 409 `<TYPE>_APPROVAL_PENDING`、无新增业务/库存/发票/凭证/退货副作用；随后拒绝 pending 请求清理，GL/成本期间恢复 open，子测试结束无 pending 意图/启用流程。

## 2. 数据模型与迁移 34

- `approval_flows.document_type`、`approval_requests.document_type` CHECK 增加 `sales_shipment`、`purchase_receipt`、`sales_return`、`purchase_return`、`gl_period_reopen`、`cost_period_reopen`（保留 `sales_order`、`purchase_order`、`credit_note_refund`、`payment_unallocate`）。
- 新表 `erp.approval_operation_requests`：
  - `id` 主键（审批请求 `document_id`）、`tenant_id`、`org_id`、`document_type`（6 类型 CHECK）、`source_id`、`document_code`、`currency`、`requested_amount`、`requested_base_amount`、`reason`、`payload`（jsonb）、`status`、`created_by`、`created_at`、`executed_at`、`executed_by`、`updated_at`。
  - `UNIQUE (tenant_id, id)`；`CHECK (requested_amount >= 0 AND requested_base_amount >= 0)`；`CHECK (document_code <> '' AND currency <> '')`；状态 `pending_approval/executed/rejected/cancelled`。
  - 部分唯一索引 `approval_operation_requests_pending_idx (tenant_id, document_type, source_id) WHERE status='pending_approval'`：同源同类型最多一个待审批意图；查询索引 `(tenant_id, document_type, source_id, status)`。
- payload（规范化请求参数，JSON 存储，执行时重放）：发货/收货 `{order_id, date, exchange_rate?, remark, lines:[{*_line_id, quantity}]}`；退货 `{shipment_id/receipt_id, return_date, reason, remark, lines:[{*_line_id, quantity}]}`；GL 重开 `{period_id}`；成本重开 `{period_id, reason}`。
- 迁移 Down 在 `approval_operation_requests` 存在任何行，或存在 6 个新类型的 `approval_flows`/`approval_requests` 数据时拒绝回滚；否则 drop 表/索引并恢复迁移 33 文档类型 CHECK。`db/migrations/README.md` 已同步。

## 3. 流程、接口与事务

### 3.1 端点流程（6 类统一）

1. 既有参数解析/格式校验/权限校验保持不变。
2. 只读 prepare（不写库、不占编码、不产生库存/发票/凭证/期间副作用）执行原有业务校验并计算 payload、`org_id`、`source_id`、`document_code`（源单据编号/期间 `YYYY-MM`）、`currency`、`requested_amount`、`requested_base_amount`。
3. `RequestService.MatchFlow(orgID, documentType, baseAmount)`：
   - 无匹配流程：直接走 legacy 服务路径（201/200）；若存在同源同类型 pending 意图，仓储事务守卫返回对应 409 `<TYPE>_APPROVAL_PENDING`；不创建意图。
   - 有匹配流程：`IntentService.Create` 创建 `pending_approval` 意图（唯一 pending 冲突 → 409 对应阻塞错误），再调用 `RequestService.Start` 创建审批请求（`document_id` = 意图 ID、`document_code` = 源单据编号、金额/本位币/币种来自意图）：
     - `Start` 失败（如仅申请人步骤 `APPROVAL_NO_APPROVER`）：取消意图并返回原错误映射。
     - `Start` 返回 `started=false`（流程竞态停用）：立即按意图执行（失败则取消意图并返回原业务错误）；成功返回 legacy 201/200 并记 legacy 审计。
     - `started=true`：记请求审计并返回 202 通用待审批响应。

202 响应示例：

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

`request_id` 是操作意图 ID（审批请求 `document_id`），不是审批请求 ID；期间重开 `amount/base_amount="0.0000"`、`currency="CNY"`、`document_code="YYYY-MM"`。

### 3.2 各业务细节

- **销售发货**：`ShipmentService.PrepareShipmentApproval` 提取订单状态/行/剩余可发/日期/汇率 (`fx.Resolve`)/价税/本位币合计校验；`ShipForApproval(ctx, orderID, input, intentID)` 复用 `Ship` 并把 `ApprovalRequestID` 写入 `domain.Shipment`；`OrderRepository.Ship` 事务开始 `approvalintent.LockPending(sales_shipment, source=orderID)` 或 legacy `HasPending` 阻塞，业务写入（库存扣减、发货行、应收发票、GL 凭证、订单状态）完成后 `MarkExecuted`。
- **采购收货**：`ReceiptService.PrepareReceiptApproval` 只读校验/计算；`ReceiveForApproval`；`purchase` 仓储 `Receive` 事务内守卫（`purchase_receipt`, source=orderID）→ `ErrReceiptApprovalPending`，完成后标记意图 executed（库存加权平均、入库流水、应付发票、GL、订单状态）。
- **销售退货**：`ReturnService.PrepareReturnApproval` 通过 `ReturnRepository.Prepare` 只读加载 posted 发货单和行、日期、`BuildReturnLines` 累计差额金额/成本；`CreateForApproval` 将意图 ID 传入 `ReturnCreateParams`；`ReturnRepository.Create` 守卫（`sales_return`, source=shipmentID）→ `ErrReturnApprovalPending`；执行原事务（退货行、`returned_qty`、库存回库/流水、GL、贷项单与发票抵减），并在事务提交前读取退货结果（`f3f293c`），避免提交后读取失败。
- **采购退货**：`ReturnService.PrepareReturnApproval`（`ReturnRepository.Prepare`、`BuildReturnLines`、成本/金额）；`CreateForApproval`；`ReturnRepository.Create` 守卫（`purchase_return`, source=receiptID）→ `ErrReturnApprovalPending`；执行原事务（退货行、`returned_qty`、库存/成本校验与流水、GL、贷项与应付抵减）。
- **GL 期间重开**：`PeriodService.PrepareReopen` 只读读取期间；期间 `open` 保持 legacy 200 no-op 不进入审批、不创建意图；`closed` 且匹配流程时创建意图/审批请求并 202；`ReopenForApproval`/`PeriodRepository.Reopen(..., approvalRequestID)` 事务内守卫（`gl_period_reopen`, source=periodID）→ `ErrPeriodReopenApprovalPending`，以申请人身份重开期间、写 `gl_period_closes.reopened_by`、生成反关账/FX 冲回凭证并 `MarkExecuted`。
- **成本期间重开**：`CostPeriodService.PrepareReopen` 与 handler 依次校验 UUID（非法 400 `BAD_REQUEST`）、请求体 JSON 绑定（非法 400 `BAD_REQUEST`）、reason 必填/长度（空原因 400 `REASON_REQUIRED`、超长 400 `BAD_REQUEST`）、期间存在（缺失 404 `NOT_FOUND`）/closed（非 closed 409 `CONFLICT`）先于审批门；匹配流程时创建意图/请求 202；`ReopenForApproval`/`CostPeriodRepository.Reopen` 事务内守卫（`cost_period_reopen`, source=periodID）→ `ErrCostPeriodApprovalPending`，以申请人身份置 open、记录 `reopened_by/reopen_reason`、必要时生成 `cost_period_variance_reversal` 凭证并 `MarkExecuted`；GL 期间关闭时差异冲回失败整体回滚。

### 3.3 审批动作、执行失败、取消与并发

- 通用动作复用 `/approvals/requests/:id/approve|reject|execute|cancel`、请求级独立锁连接会话锁（跨进程、进程内最多 8 并行锁连接）、动作锁内重读并校验请求，以及 `approval_requests` 执行字段（`execution_status`、`execution_error`、`executed_at/by`）、`steps`/`actions` DTO。自批校验先于步骤审批人校验，禁止自批（403 `SELF_APPROVAL`）；仅申请人用户步骤返回 409 `APPROVAL_NO_APPROVER` 并取消意图；非审批人 403 `NOT_APPROVER`（超级管理员可越过步骤审批人限制但不能自批）。
- 最终通过成功：请求 `approved` + `execution_status=executed`，记录 `executed_at/by`；业务事务使用申请人上下文（`RequesterContext`：申请人的 `created_by`/`org_id`/全数据范围），业务单据创建人/`reopened_by` 为申请人而非审批人；`OperationExecutor.ExecuteApproved` 同时通过 `approvalintent.WithExecutor(ctx, 审批人)` 传递执行人，仓储 `MarkExecuted` 将 `approval_operation_requests.executed_by` 记录为审批人，与 `approval_requests.executed_by` 一致（`9d5b524`，单测 `152e089`）。
- 执行失败：业务事务回滚，意图保持 `pending_approval` 并继续阻塞；请求保持 `approved` + `execution_status=failed`、记录 `execution_error`、不写 `executed_at/by`，HTTP 200。修复后 `/execute` 重试，成功时清除错误并执行一次；重复 `/execute` 幂等。`/cancel` 可将 `approved/failed` 请求转 `cancelled/executed` 并取消意图，无业务副作用且释放阻塞。
- 拒绝：`rejected` + `executed`，仅意图标记 `rejected`，无副作用；取消：`cancelled` + `executed`，仅意图标记 `cancelled`；`CancelGuard` 阻止取消已 executed/rejected 意图（409 `INVALID_STATUS`）。`cancelled/failed` 取消失败重试语义沿用通用审批。
- 并发：同一源单据并发申请由部分唯一索引收敛为 1×202 + 1×409；同一请求并发 approve 由请求级动作锁与执行器串行化为 1×200 + 1×409，仅执行一次业务事务；同请求并发 `/execute` 与 `/cancel`（`approved/failed`）由请求锁串行化为恰好 1×200 + 1×409 `INVALID_STATUS`，execute 胜者仅执行一次业务事务，cancel 胜者无业务/库存/发票/GL 副作用且意图 cancelled；事务内 `LockPending` 防止取消后仍产生副作用（取消与执行由请求锁 + 意图行锁保护）。
- 幂等：新增 `/finance/periods/:id/reopen`、`/inventory/cost-periods/:id/reopen` 保护路径；原有发货/收货/退货路径继续受保护；202 待审批响应被幂等缓存，同 key 同体重放相同 `request_id/amount/...`，不新增意图/审批请求，同 key 异体 409 `IDEMPOTENCY_CONFLICT`。

### 3.4 权限、SDK、OpenAPI、前端

- 权限不变：发货 `sales.order.write`、收货 `purchase.order.write`、销售退货 `sales.return.write`、采购退货 `purchase.return.write`、GL 期间重开 `finance.period.close`、成本期间重开 `inventory.cost.close`；通用审批动作要求 `system.approval.act`，流程/待办/请求读取 `system.approval.read`。
- SDK：`ApprovalDocumentType`/`ApprovalPendingResponse`、`approvalApi` 类型与字段；`salesApi.ship`/`returns.create`、`purchaseApi.receive`/`returns.create`、`glApi.periods.reopen`、`inventoryApi.reopenCostPeriod` 返回联合类型。
- OpenAPI `1.9.0`：6 类型枚举、6 端点 202 `ApprovalPendingResponse` 与 409 对应阻塞错误、`ApprovalPendingResponse` schema、`GlPeriodReopenResult`、重开路径参数/幂等与错误码说明。
- 前端：审批流程配置/待办页支持 6 类型与通用动作/重试/取消；销售订单/发货、采购订单/收货、会计期间、成本报表页处理 202 待审批提示（“已提交发货/收货/销售退货/采购退货/反关账/成本期间重开审批，审批通过后执行”）并清 key/关弹窗/刷新；`check-frontend.mjs` 增加对应断言及 `package.json` 的 `test:api:stage4b2c` 断言。

## 4. 测试结果

### 4.1 单元测试

- `go test ./... -count=1` 全部通过（含 approval 的 `MatchFlow`/`IntentService`/`OperationExecutor`/`ValidateCancel`/操作意图仓储、`approvalintent` 守卫 SQL 与 `WithExecutor`/`ExecutorFrom`/`markExecuted` 执行人归因单测（`9d5b524`、`152e089`）、sales/purchase/gl/inventory 的 prepare/for-approval 路径单测与既有全部测试）。
- 复核修复生产代码提交：`f3f293c`（销售退货结果事务内读取）、`9d5b524`（意图 `executed_by` 归因审批人）；对应单测 `152e089`；测试与文档补测/刷新见本次提交。

### 4.2 专用库接口测试

命令：`pnpm test:api:stage4b2c`（每次 DROP/CREATE 专用库 `mlf_erp_stage4b2c_test` + migrate/seed/demo，API 端口 18102，运行 `TestStage4B2C`）。最终连续两次通过：

| 运行 | TestStage4B2C | 包耗时 | 命令墙钟 | 结果 |
|---|---|---|---|---|
| 第一次 | 11.41s | 11.480s | 31.272s | PASS |
| 第二次 | 11.66s | 11.729s | 29.996s | PASS |

`TestStage4B2C` 共 16 个顶层子测试，全部通过：

1. `no-flow operations remain compatible`：无匹配流程时 6 个操作保持原行为（销售发货 201、采购收货 201、销售退货 201、采购退货 201、GL 重开 200、成本重开 200）并验证发货/收货/退货/重开副作用（库存、发票/贷项、凭证、订单状态、`returned_qty`、期间状态）；数据库断言 6 类操作均未创建 `approval_operation_requests` 行，无 pending 意图。
2. `sales shipment approval lifecycle`：`sales_shipment` 流程（admin 步骤）下 demo_admin 申请返回 202 通用字段（`document_type/document_code=订单号/source_id=订单 ID/request_id=意图 ID/amount=base_amount=100.0000/CNY/approval_pending`）；订单保持 approved、无发货单/库存/凭证变化；审批请求 `document_type=sales_shipment/document_id=意图 ID/document_code=订单号/amount/base/currency` 与待办可见；重复申请 409 `SALES_SHIPMENT_APPROVAL_PENDING`；demo_admin 自批 403 `SELF_APPROVAL`；admin approve 200 `approved/executed`、`executed_by=admin`、`executed_at`、动作 approve；发货单 posted、应收发票、库存扣减、凭证 1 张、订单 shipped、发货 `created_by=demo_admin`（申请人身份）、意图 executed；专用库断言意图 `created_by=demo_admin`、意图与审批请求 `executed_by=admin`；重复 `/execute` 幂等（`executed_at` 不变、无重复发货/库存/凭证）；拒绝变体：新批准订单 202→admin 拒绝 200 `rejected/executed`（动作 reject、意图 rejected），订单仍 approved、无发货行/应收发票、应收账款与全部发票总数/库存/凭证总数不变、待办消失，拒绝后同订单可重新申请（新意图）并拒绝清理。
3. `purchase receipt approval lifecycle`：`purchase_receipt` 流程下申请 202、订单/收货/库存/凭证不变；重复 409 `PURCHASE_RECEIPT_APPROVAL_PENDING`；自批 403；admin approve 执行一次：收货单 posted、应付发票（100.0000）、posted 凭证、库存 +1、订单 received、收货 `created_by=demo_admin`、意图 executed；专用库断言意图 `created_by=demo_admin`、意图与审批请求 `executed_by=admin`；重复 `/execute` 幂等且无重复收货/库存；拒绝变体：新批准采购订单 202→admin 拒绝 200 `rejected/executed`（动作 reject、意图 rejected），订单仍 approved、无收货行/应付发票、应付与全部发票总数/库存/凭证总数不变、待办消失，拒绝后可重新申请（新意图）并拒绝清理。
4. `sales return approval lifecycle`：`sales_return` 流程下申请 202（`document_code` 发货单号）；`returned_qty`/库存/发票 credited/凭证不变；重复 409 `SALES_RETURN_APPROVAL_PENDING`；approve 执行一次：`returned_qty=1`、退货单 posted、贷项单 applied、发票 credited 100/outstanding 0/paid、库存回库 +1、凭证 +1、`created_by=demo_admin`、意图与审批请求 `executed_by=admin`；重复 `/execute` 幂等；拒绝变体 200 `rejected/executed` 无副作用（`returned_qty=0`/无退货/库存/发票/凭证变化），拒绝后同一发货单可重新申请（新意图）再拒绝清理。
5. `purchase return approval lifecycle`：`purchase_return` 流程下申请 202（`document_code` 收货单号）、无 `returned_qty`/库存/应付/凭证变化；重复 409 `PURCHASE_RETURN_APPROVAL_PENDING`；approve 执行一次：`returned_qty=1`、退货单 posted、贷项单 applied、应付发票 credited 100/paid、库存 -1、凭证 +1、`created_by=demo_admin`、意图与审批请求 `executed_by=admin`；重复 `/execute` 幂等；拒绝变体无副作用，拒绝后重新申请（新意图）并拒绝清理。
6. `gl period reopen approval lifecycle`：`gl_period_reopen` 流程下先以人工费用凭证（6602/1002，50）确保关账产生 `period_close` 凭证；关闭当前期间后断言 `period_close` 计数 +1、凭证总数增加、最新关账记录有 `voucher_id`；demo_admin 申请返回 202（`document_code=YYYY-MM`、`amount/base_amount=0.0000`、`CNY`、`source_id=期间 ID`），断言期间仍 closed、凭证总数/`period_close_reversal` 计数/库存余额均不变；重复 409 `GL_PERIOD_REOPEN_APPROVAL_PENDING`；approve 执行一次：期间 open、最新 `gl_period_closes.reopened_by=demo_admin`、状态 reopened、`reversal_voucher_id` 指向 posted 的 `period_close_reversal` 凭证（来源 `YYYY-MM`、`reversal_of_voucher_id` 为关账凭证）、`period_close_reversal` 过滤列表可查、计数 +1、凭证总数增加、意图 executed、意图与审批请求 `executed_by=admin`；重复 `/execute` 幂等且凭证总数不变；open 期间再次调用保持 legacy 200 no-op 且不新增意图；拒绝变体再次关账（`period_close` 计数 +1）后申请 202，期间/凭证总数保持不变，拒绝后期间保持 closed、最新关账记录无 `reopened_by`/`reversal_voucher_id`、状态 closed、`period_close_reversal` 计数与凭证总数不变、意图 rejected，拒绝后可重新申请并拒绝清理，最后停用流程并 legacy 重开恢复 open（`period_close_reversal` 再 +1）并冲销人工凭证夹具。
7. `cost period reopen approval lifecycle`：`cost_period_reopen` 流程下空原因 400 `REASON_REQUIRED`、非法 UUID 400 `BAD_REQUEST`、不存在 404 `NOT_FOUND` 均在审批门之前且不创建意图；关闭成本期间后申请 202（`document_code=YYYY-MM`、0 金额、CNY），期间保持 closed、仓库仍拒绝库存写入（发货 409 `COST_PERIOD_CLOSED`，无发货/库存变化）；重复 409 `COST_PERIOD_REOPEN_APPROVAL_PENDING`；approve 执行一次：期间 open、`reopen_reason` 匹配、`reopened_by=demo_admin`、意图 executed、意图与审批请求 `executed_by=admin`、重复 `/execute` 幂等；open 期间调用保持 409 `CONFLICT` 且不创建新意图；拒绝变体保持 closed 无凭证；拒绝后可重新申请，pending 请求空意见取消 400 `REASON_REQUIRED`，取消成功 `cancelled/executed`（动作 cancel、意图 cancelled、期间仍 closed、无凭证、解除阻塞），重复 cancel/execute 409 `INVALID_STATUS`，取消后可重新申请并拒绝清理；最后停用流程并 legacy 重开恢复 open。
8. `self approval and permissions`：混合两步流程（admin 步骤 1 + demo_admin 步骤 2）下 demo_admin 申请（GL 期间重开）成功且步骤 2 自动 `skip`、`current_step=1`；demo_admin 自批 403 `SELF_APPROVAL` 且请求保持 pending（仅 skip 动作）/期间 closed；admin 拒绝清理。仅 demo_admin 用户步骤的 `sales_shipment` 流程申请 409 `APPROVAL_NO_APPROVER`，仅 1 条 cancelled 意图、无 pending/发货。demo_dept 对 6 个业务端点（发货/收货/销售退货/采购退货/GL 重开/成本重开）、审批流程列表、待办、请求列表/详情、通用 approve/reject/execute/cancel 全部 403 `FORBIDDEN`，pending 请求无动作/无发货变化，最后 admin 拒绝清理。
9. `execution failure retries once`：成本期间关闭时 `sales_shipment` 申请 202（pending 正常），admin approve 返回 200 `approved/failed`、`execution_error` 含 closed、无 `executed_at/by`、订单保持 approved、无发货/库存/凭证变化、意图仍 pending 且重复申请 409 `SALES_SHIPMENT_APPROVAL_PENDING`；重开成本期间后 `/execute` 返回 200 `approved/executed`、发货 1 条、库存 -1、凭证 +1、订单 shipped、意图 executed；重复 `/execute` 幂等（`executed_at` 不变、无重复副作用）。
10. `failed execution can be cancelled`：成本期间关闭时 `purchase_receipt` 申请 pending、approve 失败（`approved/failed`）；空意见 cancel 400 `REASON_REQUIRED` 且请求不变；admin `/cancel` 返回 200 `cancelled/executed`、`execution_error=""`、动作 [approve, cancel]、意图 cancelled、无收货/库存/凭证/订单变化、待办消失；重复 cancel/approve/execute 409 `INVALID_STATUS`；取消后同一订单可重新申请 202（新意图）并拒绝清理，证明阻塞解除；重开成本期间。
11. `cost period reopen fails while GL closed and retries`：人工凭证（借 1405/贷 6402 50）制造差异后关闭成本期间产生差异凭证（`variance_voucher_code` 非空、`variance_amount` 非零）；创建 `cost_period_reopen` 流程并关闭 GL 期间；demo_admin 申请 202、重复 409 `COST_PERIOD_REOPEN_APPROVAL_PENDING`；approve 返回 200 `approved/failed`、`execution_error` 含 closed、成本期间保持 closed 且无 reversal 凭证、凭证总数不变、意图 pending；GL 仍关闭时 `/execute` 再次 `approved/failed` 且无副作用；重开 GL 期间后 `/execute` 成功一次：成本期间 open、`reopened_by=demo_admin`、`reopen_reason` 匹配、生成 reversal 凭证（凭证总数 +1）、意图 executed、重复 `/execute` 幂等；恢复人工凭证后 `inventory/reconciliation` 差额在 0.01 内，停用流程并保持 GL/成本期间 open。
12. `concurrent duplicate requests and approvals`：`sales_shipment` 流程下两个 goroutine 并发申请同一订单，结果恰好 1×202（pending 字段正确）+ 1×409 `SALES_SHIPMENT_APPROVAL_PENDING`，仅 1 条 pending 意图与 1 条 pending 审批请求；随后两个 goroutine 并发 approve，结果恰好 1×200 `approved/executed` + 1×409（`INVALID_STATUS/ALREADY_ACTED/NO_PENDING_APPROVAL`），仅 1 条发货单、库存 -1、凭证 +1、订单 shipped；重复 `/execute` 幂等。
13. `concurrent execute and cancel settle one outcome`：`sales_shipment` 申请在成本期间关闭时 admin approve 返回 `approved/failed` 且无副作用、意图仍 pending；重开成本期间后两个 goroutine 并发调用同一请求的 `/execute` 与 `/cancel`（comment `race cancel`），断言恰好 1×200 + 1×409 `INVALID_STATUS`；execute 胜者请求 `approved/executed`、`executed_by=admin`、意图 `executed` 且 `executed_by=admin`、唯一 1 条 posted 发货单与应收发票、库存 -1、凭证 +1、订单 shipped、无 cancel 动作；cancel 胜者请求 `cancelled/executed`、`executed_by=admin`、意图 `cancelled`、无发货/发票/库存/凭证变化、订单 approved、恰有 1 条 cancel 动作；两种结果下待办均不含该意图、数据库无 pending 意图，最后恢复成本期间 open 并停用流程。
14. `idempotency on pending operation requests`：销售发货 202 路径携带 `Idempotency-Key` 首次/重放均 202 且响应体完全一致（同 `request_id`）、仅 1 条意图/审批请求、无发货/库存/凭证变化；同 key 不同备注 409 `IDEMPOTENCY_CONFLICT` 且仍仅 1 条意图；拒绝清理后同订单可重新申请并拒绝清理。GL 期间重开 202 路径同样验证同 key 同体重放 202 相同 `request_id`、仅 1 条 pending 意图/审批请求、期间仍 closed；同 key 不同 body 409 `IDEMPOTENCY_CONFLICT` 且仍仅 1 条审批请求；拒绝清理后停用流程并 legacy 重开期间。
15. `legacy direct paths honor pending guards for all six operations`：对 6 类操作分别创建 202 pending 并停用流程，再用合法 payload 调用原端点，断言返回对应 409 `<TYPE>_APPROVAL_PENDING`：`sales_shipment`（订单仍 approved、无发货行/应收发票、库存/凭证/全部发票总数不变）、`purchase_receipt`（订单仍 approved、无收货行/应付发票、库存/凭证/全部发票总数不变）、`sales_return`（`returned_qty=0`、无退货行、发票 credited 0/open、库存/凭证/全部发票总数不变）、`purchase_return`（`returned_qty=0`、无退货行、应付发票 credited 0/open、库存/凭证/全部发票总数不变）、`gl_period_reopen`（期间仍 closed、库存/凭证总数不变）、`cost_period_reopen`（期间仍 closed、凭证总数不变）；每次拒绝 pending 请求清理并断言意图 rejected，GL/成本期间 legacy 重开恢复 open，子测试末尾无 pending 意图。
16. `audit list detail and cleanup`：6 类主请求详情/列表校验 `document_type/document_id/document_code/status/execution_status/execution_error/executed_at/executed_by/steps/actions` 与 approve 动作；拒绝/取消/重试/并发请求状态与动作校验；待办列表无新 6 类型；审计日志包含 `sales.shipment.create_request`、`purchase.receipt.create_request`、`sales.return.create_request`、`purchase.return.create_request`、`finance.period.reopen_request`、`inventory.cost_period.reopen_request`、6 个 legacy 动作（`sales.shipment.create`、`purchase.receipt.create`、`sales.return.create`、`purchase.return.create`、`finance.period.reopen`、`inventory.cost_period.reopen`）及 `approval.request.approve/reject/cancel/execute`；清理停用全部创建的流程并验证 `active=false`、无启用的新类型流程、数据库无 pending 意图/新类型 pending 审批请求、当前 GL/成本期间均为 open。

### 4.3 干净库 Stage 3B–4B2C

数据库：`mlf_erp_stage4b2c_clean`；迁移 34 + seed + demo；独立 API 端口 18098；环境 `APP_ENV=test DB_ENABLED=true DATABASE_URL=postgres://mlf:mlf@localhost:5432/mlf_erp_stage4b2c_clean?sslmode=disable TEST_API_BASE_URL=http://localhost:18098`：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，go test 包耗时 `77.237s`（命令墙钟 `81.738s`），19 个顶层测试全部通过：

- Stage3B（2.16s）、Stage3BAnonymous（0.00s）、Stage3C（1.02s）、Stage3D（3.65s）、Stage3E（0.63s）、Stage3F（1.60s）、Stage3G（0.99s）、Stage3H（2.20s）、Stage3I（3.54s）、Stage3J（13.43s）、Stage3K（7.62s）
- Stage4A（1.46s）、Stage4B2A（6.34s）、Stage4B2B（8.60s）、Stage4B2C（13.14s）、Stage4B（3.23s）、Stage4C2B（0.81s）、Stage4C2（2.34s）、Stage4C（3.74s）

说明：测试文件按字典序执行，`TestStage4B2C` 位于 `TestStage4B2B` 之后、`TestStage4B` 之前；干净库运行未出现旧 Stage 3/4 测试因新 prepare 校验/守卫失败的回归；测试完成后 API 进程已停止。首次干净库尝试中 `TestStage4B2C` 的 GL 重开强断言假定关账凭证总数恰好 +1，但干净库沿用了旧阶段未核销外币发票，关账额外生成 FX 重估凭证（以及次期冲回），已改为断言 `period_close` 计数 +1、凭证总数增加（`>`）且 `period_close_reversal` 计数/凭证详情/总账不变；修正后重置干净库完整重跑通过（上表为最终结果）。

### 4.4 数据核对

以下为干净库全链路测试结束后的数据库查询结果（psql）：

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 34，`dirty = false` |
| `approval_operation_requests` 总数 / pending | 37 / 0 |
| `approval_operation_requests` 状态分布 | `executed` 9、`rejected` 24、`cancelled` 4 |
| 同源同类型重复 `pending_approval` 意图 | 0 |
| `executed` 意图缺少 `executed_at/executed_by` | 0 |
| 非 `executed` 意图带 `executed_at/executed_by` | 0 |
| 意图字段违反（金额负数/空编码/空币种） | 0 |
| `executed` 意图 `executed_by = created_by` / `executed_by != created_by` | 0 / 9（全部 9 条已执行业务意图均由审批人 admin 执行、申请人 demo_admin 创建） |
| `executed` 意图与审批请求 `executed_by` 不一致 / `requested_by != intent.created_by` | 0 / 0 |
| 无对应审批请求的意图 | 1（仅申请人步骤流程申请阶段 `APPROVAL_NO_APPROVER`，意图已 cancelled；无请求） |
| `approval_operation_requests` 类型/状态明细 | `sales_shipment` executed 3/rejected 6/cancelled 2；`purchase_receipt` executed 1/rejected 4/cancelled 1；`sales_return` executed 1/rejected 3；`purchase_return` executed 1/rejected 3；`gl_period_reopen` executed 1/rejected 5；`cost_period_reopen` executed 2/rejected 3/cancelled 1 |
| `approval_requests`（新 6 类型）总数 | 36 |
| 新 6 类型审批请求状态分布 | `approved/executed` 9、`rejected/executed` 24、`cancelled/executed` 3 |
| 新 6 类型 pending / failed / none | 0 / 0 / 0 |
| 新 6 类型 `executed` 缺少执行元数据 / 带错误 | 0 / 0 |
| 新 6 类型终态非 `executed` | 0 |
| 新 6 类型意图-请求字段/状态对应不一致 | 0（状态映射 0；document_code/amount/base_amount/currency 字段 0） |
| 全量 `approval_requests` 状态（含既有类型） | 新 6 类型如上；`credit_note_refund` approved 7/cancelled 1/rejected 6；`payment_unallocate` approved 5/cancelled 4/rejected 7；`sales_order` approved 10/cancelled 6/rejected 1；`purchase_order` approved 1（订单类型历史行为，execution_status none） |
| 全量 pending 审批请求 / pending 操作意图 | 0 / 0 |
| 遗留启用审批流程（任意类型） | 0 |
| 负库存余额（`on_hand/reserved/available/avg_cost < 0`） | 0 |
| 负发票金额（`total/paid/credited/base_*`） / 负收付款金额 | 0 / 0 |
| 收付款已核销金额 != 核销行原币合计 | 0 |
| 发票已付金额 != 核销行原币合计 | 0 |
| 重复 GL 来源 `(tenant_id, source_type, source_id)` | 0 |
| 反核销记录孤儿（收付款/发票缺失） / 重复 `allocation_id` / 仍关联有效核销行 | 0 / 0 / 0 |
| `finance_payment_unallocation_requests` 状态 | `executed` 28、`rejected` 7、`cancelled` 7，`pending_approval` 0（合计 42）；重复 pending 0 |
| `finance_credit_note_refunds` 状态 | `posted` 24、`rejected` 6、`cancelled` 3，`pending_approval` 0（合计 33） |
| `inventory_cost_periods` 状态 | 全部 `open`（2 条：2020-01、2026-12，无 closed；当前 2026-12 为 open） |
| GL 期间（2026 年 1–12 月） | 全部 `open`（其他年度由既有 Stage 3 测试留存的 closed/open 属预期） |
| `approval_flows` 活动状态 | 全部 `active=false`（新 6 类型流程数：sales_shipment 8、purchase_receipt 3、sales_return 2、purchase_return 2、gl_period_reopen 4、cost_period_reopen 3） |
| 审计（新动作） | `sales.shipment.create_request` 10、`purchase.receipt.create_request` 6、`sales.return.create_request` 4、`purchase.return.create_request` 4、`finance.period.reopen_request` 6、`inventory.cost_period.reopen_request` 6、`approval.request.approve` 25、`approval.request.reject` 37、`approval.request.execute` 6、`approval.request.cancel` 10 |
| 审计（legacy 动作） | `sales.shipment.create` 143、`purchase.receipt.create` 49、`sales.return.create` 57、`purchase.return.create` 19、`finance.period.reopen` 23、`inventory.cost_period.reopen` 16 |

说明：

- 操作意图总数 37 与审批请求总数 36 的差异为 1 条 `cancelled` 意图：`self approval and permissions` 中仅 demo_admin 用户步骤的 `sales_shipment` 流程在申请阶段返回 409 `APPROVAL_NO_APPROVER`，按设计取消意图且不创建审批请求；其余 36 条意图均有且仅有一条审批请求且状态/字段一一对应（executed↔approved/executed、rejected↔rejected/executed、cancelled↔cancelled/executed，其中 cancelled 请求 3 条分别为待审批取消、失败执行取消、并发 execute/cancel 的 cancel 胜者）。
- 本轮新增覆盖使意图数量由 26 增至 37（+11）：发货拒绝/重申请 2、收货拒绝/重申请 2、并发 execute/cancel 1、6 类 legacy 直连守卫 6；本次干净库运行中并发 execute/cancel 胜者为 cancel（若 execute 胜出，则对应 executed 意图/approved 请求 +1、cancelled -1，属预期二选一）。
- 干净库中所有失败执行请求均在测试内通过 `/execute` 重试成功或被 `/cancel` 取消，故最终 `failed` 0；未发现重复发货/收货/退货/凭证/期间副作用或遗留 pending；未发现任何 `executed` 意图 `executed_by` 与审批请求不一致或等于申请人（复核修复 `9d5b524` 生效）。
- 既有 Stage 4B-2B 反核销意图/退款分布与 4B-2B 报告基线一致（42 条反核销意图：executed 28/rejected 7/cancelled 7；33 条退款：posted 24/rejected 6/cancelled 3）。
- 期间相关数据在 `TestStage4B2C` 结束后均恢复为 open，后续 Stage 4C/4C2/4C2B 正常通过；GL 重开强断言使用的人工费用凭证夹具已在子测试结束前冲销。

## 5. 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go build ./...` | 通过 |
| `go test ./... -count=1` | 全部通过 |
| `go vet ./...` | 通过 |
| `go vet -tags=integration ./tests/api` | 通过 |
| `go test -tags=integration ./tests/api -run '^$'` | 编译通过（no tests to run） |
| `npx -y yaml@2 valid api/openapi.yaml` | 通过 |
| `pnpm typecheck:web` | 通过 |
| `pnpm test:frontend` | `Frontend completeness check passed.` |
| `pnpm build:web` | 通过（仅既有 chunk-size 警告） |
| `git diff --check` | 通过（仅有仓库既有 LF/CRLF 提示，无空白错误） |

## 6. 审核状态与重点关注

- 审核记录：首轮规格/质量复核阻塞项已修复（`f3f293c` 销售退货事务内读取、`9d5b524` + `152e089` 意图执行人归因审批人及单测、`a19b740` 测试补测与报告刷新、`inventory/README.md` 校验顺序修正）；最终规格复核 **SPEC COMPLIANT**；质量复核确认实现/测试/数据无误，`bc332ae` 修正 README/路线图子测试计数为 16 后最终质量复核 **APPROVED**（`a19b740`/`bc332ae`）；用户审阅待进行。
- 建议审阅重点关注：
  - 202 待审批响应中的 `request_id` 为操作意图 ID（审批请求 `document_id`），不是审批请求 ID；测试按 `document_type + document_id=<意图ID>` 查审批请求/待办；`document_code` 为源单据编号/期间 `YYYY-MM`。
  - 无流程兼容：6 端点保持原 201/200 与错误码/幂等行为且不创建操作意图；GL 期间已 open 保持 legacy 200 no-op 不创建意图；成本期间校验顺序为 UUID → 请求体 JSON 绑定 → 原因必填/长度 → 期间存在 → closed，先于审批门（README 已同步）。
  - 阻塞与释放：待审批期间同源同类型重复/直接路径（流程停用后的 legacy 路径）均返回对应 `*_APPROVAL_PENDING`，6 类已逐一覆盖且无副作用；拒绝/取消后解除阻塞可重新申请；通过执行后源单据状态已变化。
  - 执行与失败语义：业务事务以申请人身份执行（创建人/`reopened_by` 为申请人而非审批人），意图 `executed_by`/审批请求 `executed_by` 为审批人（`WithExecutor` + `MarkExecuted`）；事务内 `LockPending`/`MarkExecuted` 防止取消后副作用；执行失败（成本期间关闭、GL 期间关闭差异冲回失败）整体回滚、意图保持 pending 并继续阻塞、请求 `approved/failed`，修复后 `/execute` 成功一次，或 `/cancel` 取消释放阻塞；`approved/executed` 请求取消被 `CancelGuard` 409 拒绝。
  - 幂等与并发：销售发货与 GL 期间重开 202 路径同 key 同体重放/异体冲突覆盖；并发申请 1×202+1×409、并发 approve 1×200+1×409 且只执行一次；同请求并发 `/execute` 与 `/cancel` 恰好 1×200 + 1×409 `INVALID_STATUS`，cancel 胜者无任何业务/库存/发票/GL 副作用；请求级会话锁/事务守卫沿用 4B-2B 机制。
  - GL 重开凭证：关账生成 `period_close` 凭证与开账冲销凭证强断言（`period_close`/`period_close_reversal` 计数、关账记录 `reversal_voucher_id`、冲销凭证类型/来源/被冲销凭证、过滤列表可查、待审批/拒绝期间凭证与库存不变）。
  - 数据说明：干净库存在 1 条无审批请求的 cancelled 意图（仅申请人步骤流程 `APPROVAL_NO_APPROVER`），其余 36 条意图/请求状态一一对应；所有 9 条 executed 意图 `executed_by` 均为审批人且不等于申请人；所有期间恢复 open、无启用流程、无 pending。
  - 复核修复含生产代码提交 `f3f293c`、`9d5b524` 与单测 `152e089`；`finance/README.md` 同步移除“4B-2C 待做”旧描述，`inventory/README.md` 校验顺序已修正。

## 7. 已知限制

- 仅支持单级顺序通用审批；无申请人自行撤回（由具备 `system.approval.act` 的审批人通过通用 `/cancel` 取消）、委托、并行/会签、通知、流程版本历史、超时/过期处理。
- 审批通过后的执行是独立事务：执行时期间关闭、库存不足、成本/期间异常会使执行 `failed`，需修复后 `/execute` 重试或 `/cancel` 取消释放阻塞；申请时金额/成本/日期/汇率为准备时点快照/预估值，执行以事务内重算与校验为准。
- 待审批期间阻塞同一业务源单据（订单/发货单/收货单/期间）同类型后续操作；订单取消、其他源单据操作与期间关闭不因本审批阻塞，可能导致执行失败并按上述重试/取消处理。
- 已执行操作不可撤销/反冲；退货/发货/收货不支持按行部分审批（仍按整单申请，保留部分数量/多次操作语义）。
- 操作意图 `payload` 为业务参数 JSON 快照；直接修改数据库源单据/期间可能使执行失败，以执行事务校验为准。
- 通用审批动作使用独立锁连接串行化并在执行器调用期间持有（进程内最多 8 并行锁连接；不占用应用主连接池），高并发同一请求其余动作等待/返回 409；审批请求列表 N+1 既有性能限制未处理。
- 专用库接口测试与干净库全链路依赖本地 Docker PostgreSQL/PowerShell；干净库全链路回归本次包耗时约 77 秒，测试库为单租户。

## 8. 验收清单

- [x] 6 类操作匹配流程时先生成 pending 操作意图/审批请求，不产生业务/库存/发票/GL/期间副作用，202 响应字段正确。
- [x] 无流程保持原 201/200、错误与幂等行为，且不创建意图。
- [x] 审批通过以申请人身份执行一次并写回源单据/库存/发票/GL/期间；拒绝/取消无副作用；执行失败记录 `approved/failed` 并可 `/execute` 重试或 `/cancel` 取消；已执行重复 `/execute` 幂等且取消预检/状态机正确。
- [x] 待审批期间阻塞同源同类型重复/直接操作（6 个 `*_APPROVAL_PENDING`），拒绝/取消后解除；事务内意图守卫防止取消后副作用。
- [x] 自批/权限/幂等（销售发货与 GL 重开 202 路径）/并发申请与审批/审计/列表详情执行字段契约完整。
- [x] SDK/OpenAPI 1.9.0/前端 6 页面与流程/待办页、`check-frontend`（含 `test:api:stage4b2c`）同步。
- [x] 单元测试、专用库接口测试连续两次、干净库 Stage 3B–4B2C 全链路回归与数据核对通过。
- [x] 静态检查全部通过（gofmt/build/go test/go vet/integration vet/compile/OpenAPI YAML/typecheck/test:frontend/build:web）。
- [x] 最终规格复核（`a19b740`：SPEC COMPLIANT）。
- [x] 最终质量复核（`a19b740`/`bc332ae`：APPROVED）。
- [ ] 用户审阅。
