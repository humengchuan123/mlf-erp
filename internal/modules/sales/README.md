# sales 模块

销售订单、发货出库与销售退货模块，Stage 3B/3H 业务闭环：

```text
销售订单 → 提交 → 审批 → 发货出库 → 库存扣减 → 应收发票
                              ↓
                        销售退货 → 库存回库 → 贷项单冲应收
```

## 分层

- `domain`：销售订单头/行、发货单头/行、退货单头/行、状态机、金额计算、剩余可发数量、剩余可退数量、仓储接口。
- `app`：创建/编辑/提交/审批/取消/发货/退货用例，校验客户、仓库、物料、重复行、剩余可发数量和累计可退数量。
- `infra/postgres`：PostgreSQL 仓储；发货在一个事务中完成订单行更新、库存行锁、库存扣减、库存流水、应收发票和订单状态更新；退货在同一事务中完成退货数量校验、库存回库、库存流水、退货凭证、贷项单和发票 credited 更新。
- `http`：Gin Handler、金额/数量字符串转换、权限和审计。

## API

| 方法 | 路径 | 权限 |
|---|---|---|
| GET/POST | `/api/v1/sales/orders` | `sales.order.read/write` |
| GET/PUT | `/api/v1/sales/orders/:id` | `sales.order.read/write` |
| POST | `/api/v1/sales/orders/:id/submit` | `sales.order.write` |
| POST | `/api/v1/sales/orders/:id/approve` | `sales.order.approve` |
| POST | `/api/v1/sales/orders/:id/cancel` | `sales.order.write` |
| POST | `/api/v1/sales/orders/:id/ship` | `sales.order.write` |
| GET | `/api/v1/sales/shipments` | `sales.shipment.read` |
| POST | `/api/v1/sales/shipments/:id/returns` | `sales.return.write` |
| GET | `/api/v1/sales/returns` | `sales.return.read` |
| GET | `/api/v1/sales/returns/:id` | `sales.return.read` |

创建订单示例：

```json
{
  "customer_id": "customer-uuid",
  "warehouse_id": "warehouse-uuid",
  "order_date": "2026-11-17",
  "currency": "CNY",
  "remark": "",
  "lines": [
    {
      "material_id": "material-uuid",
      "quantity": "10",
      "unit_price": "120.0000"
    }
  ]
}
```

发货示例：

```json
{
  "shipment_date": "2026-11-17",
  "remark": "",
  "lines": [
    {
      "order_line_id": "order-line-uuid",
      "quantity": "4"
    }
  ]
}
```

## 状态机

```text
draft → submitted → approved → partially_shipped → shipped
   └──────────────┴──────────────┘
              cancelled（无发货）
```

## 发货事务

1. `FOR UPDATE` 锁定销售订单和订单行。
2. 校验状态、重复行、剩余可发数量。
3. 按物料稳定排序并 `FOR UPDATE` 锁定库存余额。
4. 校验可用库存。
5. 插入发货单/行、更新已发数量、扣减库存、写库存流水。
6. 生成应收发票。
7. 重算订单状态并提交。

## 资金/库存操作幂等（Stage 4A）

- `POST /sales/orders/:id/ship` 和 `POST /sales/shipments/:id/returns` 支持 `Idempotency-Key`。
- 同一 key + 相同请求体只生成一次发货/退货；重复请求回放首次响应并返回 `Idempotency-Replayed: true`。
- 已完成记录 + 同一 key 不同请求体返回 409 `IDEMPOTENCY_CONFLICT`；并发/进行中同 key 返回 409 `IDEMPOTENCY_IN_PROGRESS`；`failed` 记录任意请求体可重置并重试。
- 前端在发货/退货弹窗打开时生成 `newIdempotencyKey()`（优先 `crypto.randomUUID`，非 HTTPS 回退 `getRandomValues`），成功后清空；网络/5xx/401/403/408/429 及幂等冲突/进行中保留 key，其余 4xx 旋转新 key。
- Header 默认可选；生产强制前需客户端全部接入。实现细节见 finance 模块“资金操作幂等”。

## 前端

- `/sales/orders`：销售订单列表、新建/编辑、详情、提交、审批、取消、发货。
- `/sales/shipments`：发货单列表和详情，显示已退/可退数量，提供退货操作。
- `/sales/returns`：销售退货列表和详情，展示退货行、原发票、贷项单已冲/剩余和凭证号。

## 价税分离（Stage 3E）

- 订单头支持 `price_includes_tax`，默认含税。
- 行支持 `tax_rate_id`，默认取物料税率，可覆盖；保存 `tax_rate` 快照。
- 行金额：`amount` 不含税、`tax_amount` 税额、`gross_amount` 含税金额。
- 订单头：`net_amount`、`tax_amount`、`total_amount`（含税）。
- 发货行从订单行复制税率并重新按发货数量计算；应收发票使用含税总额。
- 自动凭证：借应收（含税）/ 贷收入（不含税）/ 贷销项税（`output_vat`）。

## 多币种（Stage 3F）

- 订单/发货保存 `currency`、`exchange_rate` 和 `base_*` 本位币金额；CNY 汇率为 1。
- 发货按发货日汇率重新计算本位币金额，应收发票继承发货汇率。
- 自动凭证只使用本位币金额。
- 收付款核销按付款汇率与发票汇率差额生成汇兑损益凭证。

## 销售退货（Stage 3H）

- 只能按原发货行退货，支持部分/全部退货；退货日期不能早于发货日期。
- 发货行累计 `returned_qty`，响应返回 `returned_qty` 和 `returnable_qty = quantity - returned_qty`。
- 累计退货数量校验，超退返回 409 `OVER_RETURN`；期间已关账返回 409 `PERIOD_CLOSED`。
- 退货行金额按原发货行比例计算（净额/税额/含税/本位币/成本），按累计数量差额取数并保留 4 位小数，多次部分退货合计与原发货金额一致。
- 库存按原发货行 `unit_cost` 回库，重算移动平均成本：
  `new_avg = (old_on_hand × old_avg + return_cost) / (old_on_hand + return_qty)`。
- 退货事务内写入 `inventory_transactions`（`direction=in`、`biz_type=sales_return`）。
- 生成 `sales_return` 自动凭证：借收入/销项税/库存，贷应收/成本。
- 同时生成贷项单并自动冲原应收发票，退货详情返回 `credit_note_id`、`credit_note_*` 金额和状态。

退货示例：

```json
{
  "return_date": "2026-11-18",
  "reason": "质量问题",
  "remark": "",
  "lines": [
    {
      "shipment_line_id": "shipment-line-uuid",
      "quantity": "1"
    }
  ]
}
```

## 审批流（Stage 4B）

- 提交时按单据类型、组织、金额阈值匹配审批流；无匹配流程保持原有 `draft -> submitted -> approved` 直审行为。
- 有匹配流程：订单保持 `submitted`，创建 pending 审批请求；`approve` 按顺序步骤推进，最后一步通过后订单 `approved`；`reject` 后订单回 `draft`；取消订单会取消 pending 请求。
- 审批人支持角色/指定用户；禁止自批；超级管理员可越过角色限制但不能自批。
- 审批最终通过/拒绝后的订单转换使用审批授权范围，审批人不需要拥有订单的数据范围。
- 权限：订单审批 `sales.order.approve`；流程配置/待办 `system.approval.read/write`。
- 订单详情显示审批历史；待办页统一批准/拒绝。
- 首期只覆盖订单；发货/退货审批已在 Stage 4B-2C 接入（退款/反核销见 finance 与 approval 模块）。

## 业务操作审批（Stage 4B-2C）

- 审批流新增 `sales_shipment`（销售发货）与 `sales_return`（销售退货）文档类型；金额条件使用准备阶段计算的原币/本位币金额（发货按订单行数量、汇率、税额/含税合计；退货按累计数量差额与成本预估）。
- 匹配流程时：
  - `POST /sales/orders/:id/ship` 先执行只读 `PrepareShipmentApproval`（订单/行/剩余可发数量/日期/汇率/税额校验，不写库、不占编码），创建 `pending_approval` 操作意图与审批请求，返回 202 通用待审批响应（`status:"pending_approval"`、`document_type:"sales_shipment"`、`document_code` 为订单号、`source_id` 为订单 ID、`request_id` 为操作意图 ID、`amount/base_amount/currency`、`approval_pending:true`）。订单保持 `approved`，不产生发货单/库存扣减/发票/凭证。
  - `POST /sales/shipments/:id/returns` 先执行只读 `PrepareReturnApproval`（发货单 posted、日期、行归属、累计可退数量、金额/成本校验），创建操作意图与审批请求，返回 202（`document_type:"sales_return"`、`document_code` 为发货单号、`source_id` 为发货单 ID）；`returned_qty`、库存、贷项单、发票 credited 与 GL 凭证不变。
- 无匹配流程时保持原有立即执行：发货返回 201 发货单（库存扣减、应收发票、凭证、订单状态），退货返回 201 退货单（`returned_qty`、库存回库、贷项单、发票冲减、凭证），且不创建操作意图；原因/数量/状态/库存/期间等既有错误码不变。
- 待审批阻塞：同一订单再次发货返回 409 `SALES_SHIPMENT_APPROVAL_PENDING`，同一发货单再次退货返回 409 `SALES_RETURN_APPROVAL_PENDING`（同事务守卫同时拦截无意图直接路径）；拒绝/取消后解除阻塞并可重新申请，执行通过后源单据状态已变化（订单 `shipped` / 已退数量更新）。
- 执行：通用审批 `/approvals/requests/:id/approve|reject|execute|cancel` 复用统一执行器与请求级动作锁；最终通过/`/execute` 调用 `ShipForApproval`/`CreateForApproval`，以申请人身份与数据范围重放 payload 执行一次原业务事务（发货行、库存扣减/回补、库存流水、应收发票/贷项单、GL 凭证、订单状态、`returned_qty`）。业务仓储事务内 `approvalintent.LockPending` 校验意图仍 `pending_approval`（已 `executed` 幂等，其他状态拒绝）并在完成后 `MarkExecuted`；已执行重复 `/execute` 幂等。
- 拒绝/取消：仅将操作意图标记 `rejected`/`cancelled`，不修改订单/发货行/库存/发票/贷项/凭证；取消预检阻止对已 executed/rejected 意图的取消。
- 执行失败（如成本期间关闭 `COST_PERIOD_CLOSED`、库存不足、GL 期间关闭）：整单事务回滚，意图保持 pending 并继续阻塞；审批请求为 `approved` + `execution_status=failed`、记录 `execution_error`、不写执行时间/人，HTTP 200；修复（重开成本期间等）后 `/execute` 重试成功一次，或 `/cancel` 放弃并释放阻塞。
- 幂等：发货/退货 202 待审批路径受 `Idempotency-Key` 保护，同 key 同体重放 202 且不新增意图/审批请求，同 key 异体返回 409 `IDEMPOTENCY_CONFLICT`。
- 审计：待审批申请写 `sales.shipment.create_request`（资源销售订单）/`sales.return.create_request`（资源发货单）；无流程或立即执行保留 `sales.shipment.create`/`sales.return.create`；审批动作写 `approval.request.approve/reject/execute/cancel`。
- 权限不变：发货 `sales.order.write`、退货 `sales.return.write`；通用审批动作要求 `system.approval.act`。SDK/OpenAPI 1.9.0/前端订单页与发货页处理 202 待审批响应并提示“已提交发货审批，审批通过后执行”/“已提交销售退货审批，审批通过后执行”。
- 已知限制：整单申请不支持按行部分审批（保留部分数量多次发货/退货语义）；执行时重算为准，准备时金额/成本仅作展示与流程匹配；审批通过后不可撤销/反冲；执行失败需人工修复后重试或取消。

## 库存预留与盘点冻结（Stage 4D-1）

- 销售发货事务在锁定订单行后锁定本方 `active` 预留（`inventory_reservations` / `inventory_reservation_lines`），每条发货行先消耗预留 `reservedConsume = min(quantity, remaining_qty)`：库存余额更新 `on_hand -= quantity, reserved -= reservedConsume, available -= (quantity - reservedConsume)` 并守卫各列非负；预留行同步 `remaining_qty -= reservedConsume, consumed_qty += reservedConsume`，预留全部行剩余为 0 时头状态置 `consumed`。无 active 预留时 `reservedConsume = 0`，行为与旧版一致；超额发货/可用不足仍返回 409 `INSUFFICIENT_STOCK`，整单回滚。
- 订单取消 `POST /sales/orders/:id/cancel` 改为单事务：锁定订单与订单行 → 校验状态与未发货 → 如有 active 预留则冻结检查、按物料排序释放剩余预留（`reserved -= remaining, available += remaining`）、标记预留 `released` 并评估预警 → 更新订单为 `cancelled`。带剩余预留且仓库处于盘点冻结时返回 409 `WAREHOUSE_FROZEN`；无预留订单取消不受冻结影响；错误语义保持 `NOT_FOUND`/`INVALID_STATUS`/`CONFLICT`。
- 销售发货与销售退货在库存写入前调用 `stockfreeze.EnsureUnfrozen`，冻结时返回 409 `WAREHOUSE_FROZEN` 且无单据/库存/发票/凭证副作用；成功写入后在同一事务内调用 `stockalert.Evaluate` 评估库存预警/Outbox 事件。
- 前端发货弹窗先按订单查询 active 预留头，再调用预留详情接口读取明细行，将本方剩余预留计入可发数量校验（`available + 本方预留`），避免误拦截本方预留库存；缺少 `inventory.reservation.read` 权限时容忍读取失败并按未含本方预留的可用量展示，不阻断发货弹窗；后端仍为权威校验。

## 批次 / 序列号 / 保质期（Stage 4D-2）

- 发货行可选 `serials`；非序列号管理物料提交 `serials` 返回 400 `SERIAL_INVALID`。序列号管理物料数量须为整数；显式提供时数量须等于序列号个数，序列号须为当前仓在库且所属批次未过期，否则 400 `SERIAL_INVALID` / 409 `SERIAL_UNAVAILABLE` / `BATCH_EXPIRED`；未显式提供时按批次 FEFO 顺序自动选取在库序列号，不足返回 409 `INSUFFICIENT_STOCK`（仅剩过期批次返回 `BATCH_EXPIRED`）。
- 批次管理物料（非序列号）发货自动 FEFO/FIFO 分配：锁定未过期且 `on_hand > 0` 的批次，按 `expiry_date ASC NULLS LAST, batch.created_at ASC, batch.id ASC` 消耗；过期批次不参与自动发货，仅剩过期批次覆盖发货数量时返回 409 `BATCH_EXPIRED`，其余不足返回 409 `INSUFFICIENT_BATCH_STOCK`。序列号+批次双管理按所选序列号所属批次汇总扣减。
- 发货事务保持既有订单/预留/成本/金额/发票/GL 流程，同时扣减批次余额、写 `out/sales_shipment` 批次流水（`line_id=original_line_id=发货行`）、更新序列号为 `shipped` 且清空仓库、写 `sales_shipment` 序列号事件；响应行返回 `batches:[{batch_id,batch_no,expiry_date,quantity}]` 与 `serials`，发货单列表/详情加载相同分配。
- 销售退货行可选 `serials`：序列号管理必填且数量等于整数退货数量；序列号须为 `shipped` 且最近事件为原发货行的 `sales_shipment`（`line_id=原发货行`），否则 409 `SERIAL_UNAVAILABLE`。批次恢复按原发货行 `sales_shipment out` 流水扣除既有 `sales_return in` 已退数量后按原分配顺序恢复（序列号按所属批次恢复并校验不超可退余量），写 `in/sales_return` 批次流水与 `sales_return` 序列号事件（`line_id=退货行`、`original_line_id=原发货行`），序列号恢复 `in_stock` 并回到退货仓。响应行返回 `serials`。
- 退货事务先按物料排序锁定聚合库存余额，再锁定序列号/批次余额；冻结/期间锁/成本/贷项/GL 规则保持 4D-1 及既有行为，失败整体回滚。
- 审批载荷行增加 `serials`（`omitempty`）并保持旧载荷兼容；执行路径复用同一仓储逻辑。
- 前端销售订单发货弹窗增加可选序列号输入，发货单退货弹窗增加序列号输入；新增批次追溯页 `/inventory/batches` 查看发货/退货时间线。接口测试见 `pnpm test:api:stage4d2`。

## 后续

- 报价、价格协议、折扣、客户信用。
- 批次/序列号追溯增强（客户/批次报告）、预留审批与自动预留策略。
- 事件 Outbox 投递 worker。
