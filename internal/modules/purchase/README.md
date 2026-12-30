# purchase 模块

采购订单、采购收货与采购退货模块，Stage 3A 建立第一条业务闭环，Stage 3I 补齐退货：

```text
采购订单 → 提交 → 审批 → 收货 → 库存余额/流水
                              ↓
                        采购退货 → 库存出库 / 冲应付、进项税、存货
```

## 分层

- `domain`：订单头/行、收货单头/行、退货单头/行、状态机、金额计算、仓储接口。
- `app`：创建/编辑/提交/审批/取消/收货/退货用例，校验供应商、仓库、物料、剩余可收/可退数量。
- `infra/postgres`：PostgreSQL 仓储；收货在一个事务中完成订单行更新、收货单、库存余额 upsert、库存流水；退货在一个事务中完成收货行已退数量、库存出库、退货凭证、应付贷项单和发票 credited 更新。
- `http`：Gin Handler、金额/数量字符串转换、权限和审计。

## API

| 方法 | 路径 | 权限 |
|---|---|---|
| GET/POST | `/api/v1/purchase/orders` | `purchase.order.read/write` |
| GET/PUT | `/api/v1/purchase/orders/:id` | `purchase.order.read/write` |
| POST | `/api/v1/purchase/orders/:id/submit` | `purchase.order.write` |
| POST | `/api/v1/purchase/orders/:id/approve` | `purchase.order.approve` |
| POST | `/api/v1/purchase/orders/:id/cancel` | `purchase.order.write` |
| POST | `/api/v1/purchase/orders/:id/receive` | `purchase.order.write` |
| GET | `/api/v1/purchase/receipts` | `purchase.receipt.read` |
| POST | `/api/v1/purchase/receipts/:id/returns` | `purchase.return.write` |
| GET | `/api/v1/purchase/returns` | `purchase.return.read` |
| GET | `/api/v1/purchase/returns/:id` | `purchase.return.read` |

创建订单示例：

```json
{
  "supplier_id": "supplier-uuid",
  "warehouse_id": "warehouse-uuid",
  "order_date": "2026-11-16",
  "currency": "CNY",
  "remark": "",
  "lines": [
    {
      "material_id": "material-uuid",
      "quantity": "10",
      "unit_price": "100.0000"
    }
  ]
}
```

收货示例：

```json
{
  "receipt_date": "2026-11-16",
  "remark": "",
  "lines": [
    {
      "order_line_id": "order-line-uuid",
      "quantity": "4"
    }
  ]
}
```

金额和数量在 API 中使用字符串，领域层使用 `shopspring/decimal`，数据库使用 `numeric`，禁止 float。

## 价税分离（Stage 3E）

- 订单头支持 `price_includes_tax`，默认含税。
- 行支持 `tax_rate_id`，默认取物料税率，可覆盖；保存 `tax_rate` 快照。
- 行金额：`amount` 不含税、`tax_amount` 税额、`gross_amount` 含税金额。
- 采购收货按不含税金额更新库存平均成本和库存流水；应付发票使用含税总额。
- 自动凭证：借库存（不含税）/ 借进项税（`input_vat`）/ 贷应付（含税）。

## 多币种（Stage 3F）

- 订单/收货保存 `currency`、`exchange_rate` 和 `base_*` 本位币金额。
- 收货按收货日汇率计算本位币库存成本和应付发票金额。
- 自动凭证只使用本位币金额；库存成本按本位币不含税金额计价。

## 采购退货（Stage 3I）

- 只能按原采购收货行退货，支持部分/全部退货；退货日期不能早于收货日期。
- 收货行累计 `returned_qty` 不能超过 `quantity`，超退返回 409 `OVER_RETURN`。
- 无匹配退货审批流程时即时生效（原 Stage 3I 行为），状态固定 `posted`；Stage 4B-2C 起匹配 `purchase_return` 流程时先进入审批，见下文“业务操作审批”。
- 金额按累计数量差分计算，避免多次部分退货尾差：

```text
priorNet = round(receipt_line.amount × returned_qty / quantity, 4)
newNet   = round(receipt_line.amount × (returned_qty + return_qty) / quantity, 4)
net      = newNet - priorNet
gross    = round(gross_amount × (returned_qty + return_qty) / quantity, 4)
           - round(gross_amount × returned_qty / quantity, 4)
tax      = gross - net
```

- 本位币金额、退货成本同理；全额退货金额与原收货行一致，多次部分退货合计无尾差。
- 退货成本按原收货行本位币净额/数量计算，默认 `unit_cost = base_amount / quantity`（6 位小数）。
- 库存按原收货成本出库：`on_hand`/`available` 减少，重算移动平均成本；库存价值不足时平均成本按 0 处理。
- 库存不足返回 409 `INSUFFICIENT_STOCK`；库存流水 `direction=out`、`biz_type=purchase_return`，`occurred_at` 取实际过账时间。
- 退货凭证：借应付账款（本位币含税）、贷库存商品（本位币净额）、贷进项税（本位币税额，零则省略）；全零不生成凭证。
- 自动生成 `purchase_return` 贷项单，冲原应付发票未付金额，剩余保留为供应商贷项；详见 finance 模块。
- 零金额退货跳过贷项单，库存出库仍执行；采购退货成本取自原收货净额，金额为零时成本也为零，因此不生成凭证。
- 错误码：`OVER_RETURN`/`INSUFFICIENT_STOCK`/`PERIOD_CLOSED` 409，收货行不存在 404，非法 UUID/数量/日期 400。

## 资金/库存操作幂等（Stage 4A）

- `POST /purchase/orders/:id/receive` 和 `POST /purchase/receipts/:id/returns` 支持 `Idempotency-Key`。
- 同一 key + 相同请求体只生成一次收货/退货；重复请求回放首次响应并返回 `Idempotency-Replayed: true`。
- 已完成记录 + 同一 key 不同请求体返回 409 `IDEMPOTENCY_CONFLICT`；并发/进行中同 key 返回 409 `IDEMPOTENCY_IN_PROGRESS`；`failed` 记录任意请求体可重置并重试。
- 前端在收货/退货弹窗打开时生成 `newIdempotencyKey()`（优先 `crypto.randomUUID`，非 HTTPS 回退 `getRandomValues`），成功后清空；网络/5xx/401/403/408/429 及幂等冲突/进行中保留 key，其余 4xx 旋转新 key。
- Header 默认可选；生产强制前需客户端全部接入。实现细节见 finance 模块“资金操作幂等”。

## 审批流（Stage 4B）

- 提交时按单据类型、组织、金额阈值匹配审批流；无匹配流程保持原有 `draft -> submitted -> approved` 直审行为。
- 有匹配流程：订单保持 `submitted`，创建 pending 审批请求；`approve` 按顺序步骤推进，最后一步通过后订单 `approved`；`reject` 后订单回 `draft`；取消订单会取消 pending 请求。
- 审批人支持角色/指定用户；禁止自批；超级管理员可越过角色限制但不能自批。
- 审批最终通过/拒绝后的订单转换使用审批授权范围，审批人不需要拥有订单的数据范围。
- 权限：订单审批 `purchase.order.approve`；流程配置/待办 `system.approval.read/write`。
- 订单详情显示审批历史；待办页统一批准/拒绝。
- 首期只覆盖订单；收货/退货审批已在 Stage 4B-2C 接入（退款/反核销见 finance 与 approval 模块）。

## 业务操作审批（Stage 4B-2C）

- 审批流新增 `purchase_receipt`（采购收货）与 `purchase_return`（采购退货）文档类型；金额条件使用准备阶段计算的原币/本位币金额（收货按订单行数量、汇率、税额/含税合计；退货按累计数量差额与成本预估）。
- 匹配流程时：
  - `POST /purchase/orders/:id/receive` 先执行只读 `PrepareReceiptApproval`（订单状态/行/剩余可收数量/日期/汇率/税额校验，不写库、不占编码），创建 `pending_approval` 操作意图与审批请求，返回 202 通用待审批响应（`status:"pending_approval"`、`document_type:"purchase_receipt"`、`document_code` 为订单号、`source_id` 为订单 ID、`request_id` 为操作意图 ID、`amount/base_amount/currency`、`approval_pending:true`）。订单保持 `approved`，不产生收货单/库存/应付发票/凭证。
  - `POST /purchase/receipts/:id/returns` 先执行只读 `PrepareReturnApproval`（收货单 posted、日期、行归属、累计可退数量、金额/成本校验），创建操作意图与审批请求，返回 202（`document_type:"purchase_return"`、`document_code` 为收货单号、`source_id` 为收货单 ID）；`returned_qty`、库存、贷项单、发票 credited 与 GL 凭证不变。
- 无匹配流程时保持原有立即执行：收货返回 201 收货单（库存增加、移动平均成本、应付发票、凭证、订单状态），退货返回 201 退货单（`returned_qty`、库存出库/成本校验、贷项单、应付冲减、凭证），且不创建操作意图；既有 `OVER_RECEIVE`/`OVER_RETURN`/`INSUFFICIENT_STOCK`/`COST_VALUATION_NEGATIVE`/`COST_VARIANCE_RESIDUAL`/`COST_PERIOD_CLOSED`/`PERIOD_CLOSED` 等错误码不变。
- 待审批阻塞：同一订单再次收货返回 409 `PURCHASE_RECEIPT_APPROVAL_PENDING`，同一收货单再次退货返回 409 `PURCHASE_RETURN_APPROVAL_PENDING`（仓库守卫同时拦截无意图直接路径）；拒绝/取消后解除阻塞并可重新申请，执行通过后源单据状态已变化（订单 `received` / 已退数量更新）。
- 执行：通用审批 `/approvals/requests/:id/approve|reject|execute|cancel` 复用统一执行器与请求级动作锁；最终通过/`/execute` 调用 `ReceiveForApproval`/`CreateForApproval`，以申请人身份与数据范围重放 payload 执行一次原业务事务（收货行、库存余额/流水、应付发票、GL 凭证、订单状态；退货行、`returned_qty`、库存出库/成本、贷项/应付冲减、凭证）。业务仓储事务内 `approvalintent.LockPending` 校验意图仍 `pending_approval`（已 `executed` 幂等，其他状态拒绝）并在完成后 `MarkExecuted`；已执行重复 `/execute` 幂等。
- 拒绝/取消：仅将操作意图标记 `rejected`/`cancelled`，不修改订单/收货行/库存/应付/贷项/凭证；取消预检阻止对已 executed/rejected 意图的取消。
- 执行失败（成本期间关闭 `COST_PERIOD_CLOSED`、库存不足/成本校验失败、GL 期间关闭、可供数量变化）：整单事务回滚，意图保持 pending 并继续阻塞；审批请求为 `approved` + `execution_status=failed`、记录 `execution_error`、不写执行时间/人，HTTP 200；修复（重开成本期间等）后 `/execute` 重试成功一次，或 `/cancel` 放弃并释放阻塞。
- 幂等：收货/退货 202 待审批路径受 `Idempotency-Key` 保护，同 key 同体重放 202 且不新增意图/审批请求，同 key 异体返回 409 `IDEMPOTENCY_CONFLICT`。
- 审计：待审批申请写 `purchase.receipt.create_request`（资源采购订单）/`purchase.return.create_request`（资源收货单）；无流程或立即执行保留 `purchase.receipt.create`/`purchase.return.create`；审批动作写 `approval.request.approve/reject/execute/cancel`。
- 权限不变：收货 `purchase.order.write`、退货 `purchase.return.write`；通用审批动作要求 `system.approval.act`。SDK/OpenAPI 1.9.0/前端采购订单页与收货页处理 202 待审批响应并提示“已提交收货审批，审批通过后执行”/“已提交采购退货审批，审批通过后执行”。
- 已知限制：整单申请不支持按行部分审批（保留部分数量多次收货/退货语义）；执行时重算为准，准备时金额/成本仅作展示与流程匹配；审批通过后不可撤销/反冲；执行失败需人工修复后重试或取消。

## 盘点冻结与库存预警（Stage 4D-1）

- 采购收货与采购退货在库存写入前调用 `stockfreeze.EnsureUnfrozen`：仓库存在 `counting` 盘点时返回 409 `WAREHOUSE_FROZEN`，整单回滚，不产生收货/退货、库存、发票或凭证副作用。
- 收货/退货成功写入库存后，在同一事务内调用 `stockalert.Evaluate` 评估该仓库物料的库存预警并写 Outbox 事件（阈值触发/解决、活动预警去重抑制）。
- 无匹配审批流程或审批执行时同样适用冻结检查与预警评估；审批失败/回滚不产生预警事件。

## 批次 / 序列号 / 保质期（Stage 4D-2）

- 收货行新增 `batch_no`、`production_date`、`expiry_date`、`serials`。批次管理物料必须提供 `batch_no`，非批次管理物料提交批次或日期返回 400 `BATCH_INVALID`；序列号管理物料必须提供 `serials` 且数量为整数并等于收货数量，否则 400 `SERIAL_INVALID`；非序列号管理物料提交 `serials` 同样 400。
- 批次日期由 `internal/platform/lottrack.ResolveBatchDates` 归一化为 UTC 日期：提供生产日期、物料 `shelf_life_days > 0` 且未填到期日时自动计算到期日；到期日早于生产日期或保质期物料无法计算到期日返回 400 `BATCH_INVALID`。相同物料+批次号再次收货时缺失日期自动补全；已有日期/状态（`blocked`）冲突返回 409 `BATCH_CONFLICT`。重复序列号返回 409 `SERIAL_EXISTS`。
- 收货事务在同一事务中写入 `inventory_batch_balances`/`inventory_batch_transactions`（`in/purchase_receipt`，`line_id=original_line_id=收货行`）以及 `inventory_serials`/`inventory_serial_events`（`purchase_receipt`）；失败整体回滚，无批次/序列号/库存/应付/凭证副作用。响应行返回 `batch_id/batch_no/production_date/expiry_date/serials`，收货列表同样加载批次字段与序列号。
- 采购退货行可选 `serials`：序列号管理必填且数量等于整数退货数量；序列号须在库、当前仓、物料匹配且最近事件为原收货行 `purchase_receipt`，否则 409 `SERIAL_UNAVAILABLE`；批次管理按原收货行 `batch_id` 锁定批次余额并扣减（`on_hand >= qty` 否则 409 `INSUFFICIENT_BATCH_STOCK`，过期批次允许退回），写 `out/purchase_return` 批次流水（`line_id=退货行`、`original_line_id=原收货行`）；序列号置 `returned_to_supplier` 并写 `purchase_return` 事件。退货响应行返回 `serials`。
- 退货事务先按物料排序锁定聚合库存余额，再锁定序列号/批次余额，与发货事务锁顺序一致；跟踪物料仍受盘点冻结与成本期间关闭约束，失败整体回滚。
- 审批载荷 `receiptApprovalLine`/`purchaseReturnApprovalLine` 增加 `batch_no/production_date/expiry_date/serials`（`omitempty` 兼容旧载荷），审批执行复用同一仓储逻辑。
- 校验顺序：`BuildReturnLines` 先校验原收货行与 `OVER_RETURN`；事务内按物料排序锁定聚合库存余额后执行批次/序列号校验（含 `INSUFFICIENT_BATCH_STOCK`/`SERIAL_UNAVAILABLE`），随后写退货单/行与 `returned_qty`，再校验聚合 `INSUFFICIENT_STOCK` 与成本（`COST_VALUATION_NEGATIVE`/`COST_VARIANCE_RESIDUAL`）；因此批次不足可能先于聚合库存/成本错误返回。成本计算、凭证和贷项规则不变。接口测试见 `pnpm test:api:stage4d2`。

## 状态机

```text
draft → submitted → approved → partially_received → received
   └──────────────┴──────────────┴──→ cancelled（无收货）
```

## 后续

- 采购退货审批、质检、换货、供应商退款。
- 供应商贷项抵其他发票、VAT 红字进项发票、成本层恢复。
- 价格协议、供应商绩效。
- 销售出库、调拨、盘点。
- 采购订单/收货/退货事件接入 Outbox。
