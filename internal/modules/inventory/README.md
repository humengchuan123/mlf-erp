# inventory 模块

库存模块负责库存余额、库存流水、移动平均成本和成本核算查询，并在 Stage 4C-1 增加成本调整、成本报表和存货-总账对账，在 Stage 4C-2A 增加月结成本快照和期间锁账，在 Stage 4C-2B 增加成本差异自动结转与重开冲回，在 Stage 4B-2C 为成本期间重开接入通用审批，在 Stage 4D-1 增加仓库调拨、盘点冻结/盘盈亏凭证、销售订单库存预留和库存预警。采购收货、销售发货、销售退货、采购退货由采购/销售模块在各自业务事务内完成库存和成本副作用，本模块提供数据模型、查询、成本调整、库存作业和成本报表。

## 分层

- `domain`：库存余额、库存流水、成本调整、估值/COGS/对账模型，成本调整计算和仓储接口。
- `app`：余额/流水查询、成本调整、成本报表和对账应用服务。
- `infra/postgres`：余额/流水查询仓储、成本调整事务、估值/COGS/对账查询。
- `http`：Gin Handler、金额字符串转换、权限和审计。

## 数据模型

### 库存余额

`erp.inventory_balances`：

- 主键 `(tenant_id, warehouse_id, material_id)`；`org_id` 用于数据范围和对账分组。
- `on_hand` 现有数量、`reserved` 预留数量、`available` 可用数量、`avg_cost` 移动平均成本。
- 数据库约束 `inventory_balances_non_negative` 保证 `on_hand`、`reserved`、`available` 不为负；迁移 35 增加 `inventory_balances_available_eq` 保证 `available = on_hand - reserved`。
- 金额/成本使用 `numeric`，API 以字符串返回；数量/均价 6 位小数，金额 4 位小数。

### 库存流水

`erp.inventory_transactions` 是只追加的库存流水：

- `direction`：`in` / `out` / `adjust`。
- `biz_type`：`purchase_receipt`、`sales_shipment`、`sales_return`、`purchase_return`、`cost_adjustment`、`inventory_transfer`、`stocktake_gain`、`stocktake_loss`。
- 记录来源单据 `biz_id` / `biz_code`、数量、单位成本、金额、发生时间和创建人。
- 成本调整流水数量为 0，`amount` 为库存价值调整额（可正可负），`unit_cost` 为新均价。

### 成本调整

- `erp.inventory_cost_adjustments`：`org_id`、`code`、`adjustment_date`、`reason`、`total_amount`、`voucher_code`、`created_by/created_at`。
- `erp.inventory_cost_adjustment_lines`：`line_no`、仓库/物料、`on_hand`、`old_avg_cost`、`new_avg_cost`、`old_value`、`new_value`、`amount`、`remark`。
- 同一调整单内 `(warehouse_id, material_id)` 唯一，`line_no` 从 1 连续；明细随表头级联删除。
- 调整单创建即过账，不提供草稿、编辑或删除。

### 月结成本期间（Stage 4C-2A）

- `erp.inventory_cost_periods`：租户级期间表头，`year/month/period_start/period_end/status`，期初/入库/出库/调整/期末价值、净 COGS、GL 1405 期末余额、GL 6401 期间净发生额、存货/COGS 差异、最近一次差异金额/差异凭证号/冲回凭证号，以及 `closed_at/by`、`reopened_at/by`、`reopen_reason`。
- `erp.inventory_cost_period_lines`：按仓库/物料的快照行，期初/入库/出库数量与价值、调整价值、期末数量/价值、净 COGS；随表头级联删除。
- 约束：`UNIQUE (tenant_id, year, month)`、`UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, period_id, warehouse_id, material_id)`；月份 1–12，状态 `open/closed`。
- 关闭成功后写 `closed`；重开保留快照行并置 `open`，下次关闭删除旧行后按库存流水重建。

## 余额与流水查询

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/balances` | `inventory.balance.read` | 库存余额分页列表 |
| GET | `/api/v1/inventory/transactions` | `inventory.transaction.read` | 库存流水分页列表 |

- 筛选：`warehouse_id`、`material_id`、`keyword`（仓库/物料编码或名称）；分页 `page`、`page_size`（默认 20，最大 200）。
- 列表按调用者数据范围过滤组织；返回 `items`、`total`，空数组为 `[]`。
- 余额返回 `on_hand`、`reserved`、`available`、`avg_cost`；流水返回方向、业务类型、来源单号、数量、单位成本、金额和发生时间。

## 成本核算

### 移动平均

- 采购收货按本位币不含税净额/数量更新 `avg_cost`，库存价值增加收货净额。
- 销售发货按发货时点 `avg_cost` 计算 COGS，库存价值减少 `quantity * avg_cost`，`avg_cost` 不变。
- 销售退货按原发货行成本回库，退货后均价按 `(old_value + return_cost) / new_on_hand` 重算。
- 采购退货按原收货成本出库，退货后均价按 `(old_value - return_cost) / new_on_hand` 重算。
- 所有成本计算使用 `shopspring/decimal`；金额四舍五入到 4 位，均价四舍五入到 6 位。

### 销售退货成本

- 退货成本取原发货行 `unit_cost` / `cost_amount` 的比例，部分退货按数量比例分摊。
- 库存回库与 GL 借 `inventory`、贷 `cogs` 在同一业务事务内完成。
- 退货后均价按剩余库存价值/数量重算，测试覆盖部分/全部退货后的估值与对账。

### 采购退货成本

- 退货成本取原收货行本位币净额/数量；GL 贷 `inventory` 同等金额。
- 若按原成本出库会使库存价值为负，返回 409 `COST_VALUATION_NEGATIVE`，要求先做成本调整或按当前成本处理。
- 全部退回时若剩余库存价值仍有正残差（超过 0.0001），返回 409 `COST_VARIANCE_RESIDUAL`，要求先把剩余单位成本调整到原收货成本再退货；否则库存数量为 0 但 GL `inventory` 仍保留残差。
- 不再把 `avg_cost` 静默截断为 0；舍入误差在 0.0001 以内时按 0 处理。
- 正常退货后均价按剩余库存价值/数量重算。

## 成本调整（Stage 4C-1）

### 输入

```json
{
  "adjustment_date": "2026-12-01",
  "reason": "修正期初成本",
  "lines": [
    {
      "warehouse_id": "uuid",
      "material_id": "uuid",
      "new_avg_cost": "123.456789",
      "remark": "按最近采购价修正"
    }
  ]
}
```

### 校验

- 调整日期必填、合法且不能晚于当天；原因 trim 后非空，最长 500 字符。
- 至少一行，最多 100 行；同一 `warehouse_id + material_id` 不可重复。
- `new_avg_cost >= 0`，最多 6 位小数；`on_hand > 0`。
- 新均价与当前均价相同、调整额为 0、库存为 0 时返回 400 `ADJUSTMENT_INVALID`。
- 仓库和物料必须存在且属于当前租户；同一调整单所有仓库必须属于同一组织。
- 期间关闭返回 409 `PERIOD_CLOSED`；整单回滚，库存、流水、调整单和凭证均不变。

### 过账

单事务内：

1. 按 `warehouse_id, material_id` 排序，逐行 `SELECT ... FOR UPDATE` 锁定库存余额。
2. 计算 `old_value = round(on_hand * old_avg_cost, 4)`、`new_value = round(on_hand * new_avg_cost, 4)`、`amount = new_value - old_value`。
3. 更新 `inventory_balances.avg_cost`；数量不变。
4. 写 `inventory_transactions`：`direction=adjust`、`biz_type=cost_adjustment`、`quantity=0`、`unit_cost=new_avg_cost`、`amount=amount`、`occurred_at=adjustment_date 12:00`。
5. 插入调整单表头和行，汇总 `total_amount`。
6. 合计非零时生成 GL 凭证；合计为 0 时不生成凭证，但仍校验期间 open。
7. 提交。

合计为正：借 `inventory` 1405、贷 `cost_adjustment` 6402；合计为负：反向。凭证类型/来源均为 `cost_adjustment`，来源为调整单 ID/编号，摘要“成本调整 <调整单号>”。

### 不可变、审计与幂等

- 调整单不可编辑/删除；错误通过反向成本调整更正，历史保留。
- 创建写审计：`inventory.cost_adjustment.create`，资源 `inventory_cost_adjustment`，记录表头和行快照。
- `POST /api/v1/inventory/cost-adjustments` 纳入幂等保护路径；同一 tenant + key + path + 相同 payload 回放首次响应，不重复调整或过账；同 key 不同 payload 返回 409 `IDEMPOTENCY_CONFLICT`。
- 前端提交生成 UUID，重复点击禁用，超时重试复用同一 key。

## 成本报表

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/cost-adjustments` | `inventory.cost.read` | 调整单分页列表 |
| GET | `/api/v1/inventory/cost-adjustments/:id` | `inventory.cost.read` | 调整单表头 + 行快照 |
| GET | `/api/v1/inventory/valuation` | `inventory.cost.read` | 存货估值 |
| GET | `/api/v1/inventory/cogs` | `inventory.cost.read` | 发货 COGS 明细 |

### 存货估值

- 字段：`warehouse_id/name`、`material_id/code/name`、`on_hand`、`avg_cost`、`value`（`round(on_hand * avg_cost, 4)`）、`updated_at`。
- 筛选：`warehouse_id`、`material_id`、`keyword`；分页。
- `total_value` 为当前筛选条件下全部行的合计，不是当前页合计。

### 发货 COGS

- 来源：`sales_shipment_lines` + `sales_shipments` + 销售订单 + 物料/仓库。
- 字段：发货单 ID/编号/日期、仓库/物料、数量、单位成本、成本金额、订单 ID/编号。
- 筛选：`date_from`、`date_to`、`warehouse_id`、`material_id`、`keyword`；分页。
- `total_cost` 为当前筛选条件下全部行的合计，与发货行 `cost_amount` 一致。

### 成本调整历史

- 列表返回编号、日期、行数、合计金额、原因、凭证号、创建人/时间；筛选 `date_from`、`date_to`、`keyword`（编号/原因）。
- 详情返回表头和行：仓库/物料名称、调整时点数量、原/新均价、原/新价值、调整额、备注。
- 金额 4 位小数，数量/均价 6 位小数；空数组为 `[]`。

## 存货-总账对账

`GET /api/v1/inventory/reconciliation`：

- `inventory_value = Σ round(on_hand * avg_cost, 4)`（当前全部余额）。
- `gl_balance = Σ(debit - credit)`，取科目映射 `inventory`（1405），统计 `posted` / `reversed` 的当前已过账总账（含未来日期凭证）。
- `difference = inventory_value - gl_balance`；`balanced = abs(difference) <= 0.01` 且不存在负余额。
- 返回 `as_of`（报表时间戳，不作为凭证日期截止）、`inventory_value`、`gl_balance`、`difference`、`tolerance=0.01`、`balanced`、`negative_balances`、`scope`。
- 按 `org_id` 分组返回 `items`（组织、库存估值、GL 余额、差额、平衡状态）和总计，差异可定位到组织。
- 按调用者数据范围过滤库存余额和 GL 凭证；`all` 为全租户。
- 负余额检查包含 `on_hand < 0`、`reserved < 0`、`available < 0`、`avg_cost < 0`；存在时 `negative_balances > 0` 且总体不平衡。
- `as_of` 只是报表时间戳，不支持历史期间快照；库存余额和 GL 当前已过账总账（含未来日期凭证）均纳入比较。

## 月结成本与期间锁账（Stage 4C-2A/4C-2B）

### 关闭与差异结转

`POST /api/v1/inventory/cost-periods/close`，body `{ "year": 2026, "month": 12 }`，权限 `inventory.cost.close`。

- 期间不能晚于当前 UTC 月份；非法 year/month 返回 400 `BAD_REQUEST`。
- 同一租户/年月插入或锁定期间行；已 `closed` 直接返回现有快照，幂等且不重复写明细或差异凭证。
- GL 期间（期间月末）必须存在且未关闭；GL 已关闭返回 409 `PERIOD_CLOSED`。
- 按库存流水 `occurred_at` 重建明细：期初取 `period_start` 之前的 `in/out/adjust`；期间入库 `direction=in`、出库 `direction=out`、调整 `direction=adjust`；期末数量 = 期初 + 入库 - 出库，期末价值 = 期初 + 入库 - 出库 + 调整。
- 净 COGS = 期间 `sales_shipment` 出库金额 - `sales_return` 入库金额；表头为行合计。
- GL 1405 期末余额取 `voucher_date <= period_end` 的 `posted/reversed` 凭证；GL 6401 期间净发生额取 `period_start..period_end`，排除 `period_close/year_close` 类型。
- 计算 `inventory_difference = closing_value - gl_inventory_value`、`cogs_difference = cogs_amount - gl_cogs_amount`。
- 若 `abs(inventory_difference) > 0.01`，在同一事务生成差异凭证：
  - 差额为负（GL 1405 高于库存估值）：借 `cost_adjustment` 6402、贷 `inventory` 1405。
  - 差额为正：借 `inventory` 1405、贷 `cost_adjustment` 6402。
  - 凭证类型/来源 `cost_period_variance`，来源单号 `CP-YYYY-MM`，凭证日期为期间月末，摘要含期间；期间记录 `variance_amount` 和 `variance_voucher_code`，并清空 `reversal_voucher_code`。
- 差额在 0.01 以内不生成凭证，`variance_amount=0`、`variance_voucher_code=''`。
- 写入 `cogs_difference`，状态 `closed` 并记录审计。差异结转后 GL 1405 与期间 `closing_value` 一致。

### 重开与差异冲回

`POST /api/v1/inventory/cost-periods/:id/reopen`，body `{ "reason": "..." }`，权限 `inventory.cost.close`。

- 仅 `closed` 可重开；原因 trim 后必填，空原因 400 `REASON_REQUIRED`，非 closed 返回 409 `CONFLICT`。
- 若最近一次差异凭证存在且尚未冲回，生成反向凭证：类型/来源 `cost_period_variance_reversal`，来源单号 `CP-YYYY-MM-R`，金额取期间 `variance_amount`；记录 `reversal_voucher_code`。
- 重开置 `open`，记录 `reopened_at/by/reason`；保留旧快照行和差异字段，下次关闭覆盖。
- 重开冲回后差异凭证与冲回凭证对 GL 1405 的净影响为 0；原差异凭证保留。
- 再次关闭时重新计算 GL 差异并生成新的差异凭证，更新 `variance_voucher_code` 并清空 `reversal_voucher_code`；同一期间历史上可存在多组差异/冲回凭证。

### 期间锁账

- 平台检查 `internal/platform/costperiod.EnsureOpen` 按单据日期年月查询 `status='closed'` 的成本期间。
- 销售发货、采购收货、销售退货、采购退货、成本调整在事务内写入库存前调用；命中返回 409 `COST_PERIOD_CLOSED`，整单回滚，无库存/单据/凭证副作用。
- 库存流水日期口径统一为单据日期当天 12:00；历史 `now()` 流水不迁移、不重算。

### 期间报表

`GET /api/v1/inventory/cost-periods` 按年/状态列出 `{items,total}`；`GET /api/v1/inventory/cost-periods/:id` 返回表头 + 明细行。金额 4 位、数量 6 位字符串，日期 `YYYY-MM-DD`，空明细数组为 `[]`。

## 成本期间重开审批（Stage 4B-2C）

- 审批流新增 `cost_period_reopen` 文档类型（金额条件按 0 匹配，`document_code` 为 `YYYY-MM`、`currency` 为 `CNY`、金额/本位币为 `0.0000`）。
- 校验顺序：`POST /api/v1/inventory/cost-periods/:id/reopen` 先校验 UUID（非法 400 `BAD_REQUEST`）、请求体 JSON 绑定（非法 400 `BAD_REQUEST`）、原因 trim 必填/长度（空 400 `REASON_REQUIRED`、超长 400 `BAD_REQUEST`）、期间存在（缺失 404 `NOT_FOUND`）与期间状态 `closed`（非 closed 409 `CONFLICT`），再匹配审批流程；校验错误不创建操作意图。
- 匹配流程且期间 `closed`：创建 `pending_approval` 操作意图（源为成本期间 ID、payload `{period_id, reason}`）与审批请求，返回 202 通用待审批响应（`document_type:"cost_period_reopen"`、`document_code:"YYYY-MM"`、`source_id` 为期间 ID、`request_id` 为操作意图 ID、`amount/base_amount:"0.0000"`、`currency:"CNY"`、`approval_pending:true`）；期间保持 `closed`，库存写入仍返回 409 `COST_PERIOD_CLOSED`（发货/收货/退货/成本调整等事务先检查期间锁）。
- 待审批期间同一成本期间再次申请重开返回 409 `COST_PERIOD_REOPEN_APPROVAL_PENDING`；拒绝/取消后解除阻塞并可重新申请；接口路径受 `Idempotency-Key` 保护（同 key 同体重放 202 不新增意图/审批请求，同 key 异体 409 `IDEMPOTENCY_CONFLICT`）。
- 通用审批最终通过或 `/execute` 重试：以申请人身份执行一次原重开事务（期间 `open`、`reopened_by` 为申请人、记录 `reopen_reason`；若存在未冲回的差异凭证则生成 `cost_period_variance_reversal` 反向凭证并写 `reversal_voucher_code`）并标记意图 `executed`；重复 `/execute` 幂等。拒绝/取消仅标记意图 `rejected`/`cancelled`，期间保持 `closed`、无凭证/库存变化。
- 无匹配流程：保持 legacy 200 返回期间详情并写审计 `inventory.cost_period.reopen`，不创建操作意图。
- 执行失败（如 GL 期间已关闭导致差异冲回凭证无法过账）：整体回滚，期间保持 `closed` 且无 reversal 凭证，意图保持 `pending_approval` 并继续阻塞；审批请求为 `approved` + `execution_status=failed`、记录 `execution_error`，HTTP 200；重开 GL 期间后 `/execute` 重试成功一次，或 `/cancel` 取消释放阻塞。
- 审计：待审批申请写 `inventory.cost_period.reopen_request`（资源 `inventory_cost_period`）；审批动作写 `approval.request.approve/reject/execute/cancel`。权限不变：关闭/重开仍需 `inventory.cost.close`，通用审批动作要求 `system.approval.act`。SDK/OpenAPI 1.9.0/前端成本报表页支持 202 待审批并提示“已提交成本期间重开审批，审批通过后执行”。
- 已知限制：差异冲回依赖 GL 期间 open，GL 关闭时执行失败需重开 GL 后重试或取消；审批通过不可撤销已执行重开；期间快照历史/版本对比仍不在本阶段。

## 库存作业（Stage 4D-1）

### 数据模型（迁移 35）

- `erp.inventory_transfers` / `inventory_transfer_lines`：单组织仓库调拨头/行，状态固定 `posted`；源/目标仓库不可相同，原因必填；行数量 > 0、成本/金额非负，同单物料唯一。
- `erp.inventory_stocktakes` / `inventory_stocktake_lines`：盘点头状态 `counting/posted/cancelled`，同仓库最多一个 `counting`（部分唯一索引）；快照行记录系统数量、实盘数量、差异数量/金额和单位成本。
- `erp.inventory_reservations` / `inventory_reservation_lines`：销售订单预留头状态 `active/consumed/released`，同订单最多一个 `active`（部分唯一索引）；行记录预留数量、剩余、已消耗、已释放，且 `remaining + consumed + released = quantity`。
- `erp.inventory_alert_rules` / `inventory_stock_alerts`：按仓库/物料唯一规则（最低阈值、可选最高阈值、启用状态）；预警状态 `active/resolved`，同规则/方向最多一个 `active`（部分唯一索引）用于去重与抑制。
- 权限 `inventory.transfer/stocktake/reservation/alert.read/write`；编码规则 `inventory_transfer`(TR)、`inventory_stocktake`(ST)、`inventory_reservation`(RS)；GL 映射 `inventory_gain_loss -> 6402`。Down 在存在任一库存作业或预警数据时拒绝回滚。

### 平台助手

- `internal/platform/stockfreeze.EnsureUnfrozen`：存在 `counting` 盘点时返回 `ErrFrozen`，HTTP 映射 409 `WAREHOUSE_FROZEN`。覆盖销售发货、销售/采购退货、采购收货、成本调整、调拨（源仓与目标仓）、预留创建/释放、有剩余预留的订单取消。
- `internal/platform/stockalert.Evaluate`：在业务事务内按仓库/物料评估规则；可用量 `available` 低于最低阈值（`min_qty > 0` 且 `available < min_qty`）触发 `low`，高于最高阈值（`available > max_qty`）触发 `high`；活动预警存在时仅更新数量不重复写事件，条件恢复或规则停用时标记 `resolved`；触发/解决写 `erp.outbox_events`（`aggregate_type=inventory_alert`、`event_type=inventory.stock_alert.triggered/resolved`）。本阶段只写事件，不实现投递 worker。

### 调拨

- `POST /api/v1/inventory/transfers`：同租户同组织仓库间调拨；日期不晚于 UTC 当天、原因必填 ≤500、1–100 行、数量 >0 且 ≤6 位小数、同单物料唯一；跨组织仓库返回 400 `CROSS_ORG_TRANSFER`；物料须存在、启用且与仓库同组织（否则 404 `NOT_FOUND`）；编号与路径 ID 统一规范化为小写 UUID。
- 单事务：成本期间检查 → 仓库/物料/数据范围校验 → 冻结检查 → 按 `(warehouse_id, material_id)` 排序锁定余额（目标仓无余额行则创建 0 行）→ 源仓校验 `on_hand >= quantity` 且 `available >= quantity` → 源仓扣减 `on_hand/available`（均价不变），目标仓按 `(old_on_hand*old_avg + quantity*unit_cost)/(new_on_hand)` 重算移动平均并增加 `on_hand/available` → 写调拨头/行与源仓 `out`/目标仓 `in` 两条 `biz_type=inventory_transfer` 流水 → 评估两仓预警。不生成 GL 凭证。
- 金额/成本/数量返回固定字符串；`GET /transfers` 支持 `warehouse_id`（源或目标）、`material_id`、`keyword`、`date_from`、`date_to`；幂等由 `Idempotency-Key` 保护；审计 `inventory.transfer.create`。

### 盘点

- `POST /api/v1/inventory/stocktakes`：校验仓库与成本期间，快照该仓 `on_hand > 0 OR reserved > 0` 余额为 `counting` 盘点单并冻结仓库；无余额返回 400 `STOCKTAKE_INVALID`；同仓已有 `counting` 返回 409 `STOCKTAKE_IN_PROGRESS`。
- `POST /api/v1/inventory/stocktakes/:id/post`：仅 `counting` 可提交；未提供行按系统数量；未知物料/重复/负数量/超 6 位小数返回 400 `STOCKTAKE_INVALID`。事务内校验成本期间、锁定余额并校验当前 `on_hand` 与快照 `system_qty`、`avg_cost` 与快照 `unit_cost` 一致（不一致 409 `STOCKTAKE_STALE`）；盘盈 `in/stocktake_gain`、盘亏 `out/stocktake_loss`，盘亏超过 `available`/`on_hand` 返回 409 `INSUFFICIENT_STOCK` 整体回滚；差异金额按 `round(counted*unit_cost,4) - round(system*unit_cost,4)` 计算，保证库存估值变动与 GL 盘盈亏金额一致。
- 盘盈/盘亏合计非零时生成 `stocktake` 类型/来源凭证：盘盈借 `inventory`(1405) 贷 `inventory_gain_loss`(6402)，盘亏借 `inventory_gain_loss` 贷 `inventory`；合计为零时仅校验 GL 期间，不生成凭证。提交后释放冻结并评估预警；`POST /stocktakes/:id/cancel` 仅取消 `counting` 并释放冻结（无库存/凭证副作用）；已提交/取消再操作返回 409 `INVALID_STATUS`。
- 审计 `inventory.stocktake.create/post/cancel`。

### 销售订单预留

- `POST /api/v1/inventory/reservations`：按 `order_id` 为 `approved`/`partially_shipped` 订单的所有未发完订单行按 `quantity - shipped_qty` 创建预留；同订单已有 active 返回 409 `RESERVATION_EXISTS`；状态不符或无可预留行 400 `RESERVATION_INVALID`；可用量不足 409 `INSUFFICIENT_STOCK`；冻结返回 409 `WAREHOUSE_FROZEN`。锁订单 → 锁订单行 → 聚合物料锁余额 → `reserved += qty, available -= qty`，写预留头/行并评估预警。
- 销售发货自动消耗本方 active 预留：每条发货行 `reservedConsume = min(quantity, 预留行剩余)`，余额更新 `on_hand -= quantity, reserved -= reservedConsume, available -= (quantity - reservedConsume)`（守卫均不为负），预留行 `remaining_qty -= reservedConsume, consumed_qty += reservedConsume`；预留全部行剩余为 0 时头状态置 `consumed`。无 active 预留时行为与原发货一致（`reservedConsume = 0`）。
- `POST /api/v1/inventory/reservations/:id/release` 与订单取消（`POST /sales/orders/:id/cancel`）释放剩余预留给 `available` 并标记 `released`；已释放/已消耗/非 active 返回 409 `INVALID_STATUS`；冻结时释放或带剩余预留的订单取消返回 409 `WAREHOUSE_FROZEN` 并整体回滚；无预留订单取消不受冻结影响。订单取消已从事务外读取+更新改为单事务（锁订单/行/预留/余额后更新状态）。
- 发货、退货、收货、采购退货、调拨、盘点提交、预留创建/释放、订单取消释放、规则保存均在同一事务内调用 `stockalert.Evaluate`。
- 审计 `inventory.reservation.create/release`；列表支持 `order_id`、`status`、`warehouse_id`、`keyword`。

### 预警规则与预警列表

- `POST /api/v1/inventory/alert-rules`：按 `(warehouse_id, material_id)` upsert，校验仓库与物料均存在、启用且属于同一组织（仓库按调用者数据范围可见，物料按组织校验，缺失/跨组织返回 404 `NOT_FOUND`），`min_qty >= 0`、`max_qty` 为空或 `>= min_qty`、最多 6 位小数；保存即评估当前可用量；统一返回 200。`GET /alert-rules` 支持 `warehouse_id`、`material_id`、`active`。
- `GET /api/v1/inventory/alerts` 支持 `status`（active/resolved）、`alert_type`（low/high）、`warehouse_id`、`material_id`；默认活动预警优先、触发时间倒序。审计 `inventory.alert_rule.save`。
- 错误码：`CROSS_ORG_TRANSFER`、`TRANSFER_INVALID`、`STOCKTAKE_INVALID`、`RESERVATION_INVALID`、`ALERT_RULE_INVALID`（400）；`INSUFFICIENT_STOCK`、`WAREHOUSE_FROZEN`、`STOCKTAKE_IN_PROGRESS`、`STOCKTAKE_STALE`、`INVALID_STATUS`、`RESERVATION_EXISTS`、`COST_PERIOD_CLOSED`、`PERIOD_CLOSED`、`CONFLICT`（409）。

## 批次 / 序列号 / 保质期与追溯（Stage 4D-2）

### 数据模型（迁移 36）

- `erp.materials` 增加 `batch_managed`、`serial_managed`、`shelf_life_days`（默认 `false/false/0`；标记创建后不可变，`shelf_life_days > 0` 必须批次管理）。
- `erp.inventory_batches`：物料级批次主数据（批次号按物料唯一、生产日期、到期日、状态 `active/blocked`、日期范围检查）；`erp.inventory_batch_balances`：仓库×物料×批次在手余额（`on_hand >= 0`）。
- `erp.inventory_batch_transactions`：批次流水（`direction=in/out`；`biz_type=purchase_receipt/sales_shipment/sales_return/purchase_return`；记录 `line_id` 当前业务行、`original_line_id` 原收货/发货行、批次号与到期日快照；`occurred_at` 为单据日期 12:00）。
- `erp.inventory_serials`：序列号档案（状态 `in_stock/shipped/returned_to_supplier`，在库时记录仓库与所属批次）；`erp.inventory_serial_events`：序列号事件（同四类业务，`line_id/original_line_id` 关联）。
- `erp.purchase_receipt_lines` 增加 `batch_id/batch_no/production_date/expiry_date`；新增权限 `inventory.batch.read`（迁移 36 授予 admin，`cmd/seed` 同步）。Down 在存在任一新的批次/序列号数据时拒绝。
- 不变量：跟踪物料同仓 `SUM(inventory_batch_balances.on_hand) = inventory_balances.on_hand`；序列号在库数量与跟踪库存一致。

### 物料跟踪属性

- `POST/PUT /api/v1/masterdata/materials` 支持 `batch_managed`、`serial_managed`、`shelf_life_days`，列表/详情返回这些字段；非跟踪物料默认 `false/false/0`，旧收货/发货/退货流程不变。
- `batch_managed`、`serial_managed` 创建后修改返回 400 `BAD_REQUEST`；`shelf_life_days < 0` 或 `> 0` 且非批次管理返回 400 `BAD_REQUEST`。

### 收货、发货、退货与守卫

- 采购收货行可选 `batch_no/production_date/expiry_date/serials`：批次日期按生产日期+保质期计算到期日，已有批次缺失日期自动补全，日期/状态冲突返回 409 `BATCH_CONFLICT`；重复序列号 409 `SERIAL_EXISTS`；数量与序列号个数不符/非整数/空值/重复 400 `SERIAL_INVALID`。写批次余额/入库流水、序列号档案（`in_stock`）与收货事件；失败整体回滚；响应行返回批次字段与 `serials`。
- 销售发货行可选 `serials`：批次管理按 **FEFO**（`expiry_date ASC NULLS LAST, batch.created_at ASC, batch.id ASC`）消耗 `expiry_date >= shipment_date` 的批次，同到期日按批次建立 FIFO；过期批次不自动发货，仅剩过期批次覆盖数量返回 409 `BATCH_EXPIRED`，其余批次不足 409 `INSUFFICIENT_BATCH_STOCK`。序列号管理支持显式 `serials`（在库、当前仓、批次未过期、数量等于整数发货数量）或按批次 FEFO 自动选择在库序列号；不可用 409 `SERIAL_UNAVAILABLE`，库存/序列号不足 409 `INSUFFICIENT_STOCK`。响应行返回 `batches` 分配与 `serials`；发货单列表/详情加载相同分配。
- 销售退货：序列号物料必须提供 `serials`（数量等于整数退货数量）；序列号须 `shipped` 且最近事件为原发货行 `sales_shipment`。批次按原发货行 `sales_shipment out` 流水扣除既有 `sales_return in` 已退数量后按原分配顺序恢复（序列号按所属批次恢复），超可退余量返回 409 `SERIAL_UNAVAILABLE`/`INSUFFICIENT_BATCH_STOCK`。写 `in/sales_return` 批次流水与 `sales_return` 序列号事件（`original_line_id=原发货行`），序列号恢复 `in_stock` 并回到退货仓。
- 采购退货：序列号物料必须提供 `serials`；序列号须 `in_stock`、当前仓、最近事件为原收货行 `purchase_receipt`；批次管理从原收货行批次扣减（守卫 `on_hand >= qty`，否则 409 `INSUFFICIENT_BATCH_STOCK`），过期批次允许退回供应商；写 `out/purchase_return` 流水与 `purchase_return` 事件，序列号置 `returned_to_supplier`。
- 发货/收货/退货审批载荷携带 `batch_no/production_date/expiry_date/serials` 且 `omitempty` 兼容旧载荷，执行复用同一仓储逻辑。
- 调拨任一跟踪物料行返回 409 `TRACKED_MATERIAL_UNSUPPORTED`（整单回滚）；盘点提交跟踪物料差异非零返回 409 `TRACKED_MATERIAL_UNSUPPORTED` 并保持 `counting`，零差异允许且不写批次流水；成本调整允许，仅更新 `avg_cost`。
- 跟踪物料聚合余额与批次余额在同一事务更新，发货/退货按物料排序先锁聚合余额、再锁序列号/批次余额；冻结/成本期间/幂等约束保持有效。

### 批次/序列号/追溯 API

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/batches` | `inventory.batch.read` | 批次库存余额；筛选 `material_id`、`warehouse_id`、`keyword`、`expired`（true/false）、`expiry_before`（YYYY-MM-DD，`expiry_date <=`）；按 `expiry_date ASC NULLS LAST, batch_no, warehouse code` 排序；返回 `batch_id/tenant_id/material_id/material_code/material_name/batch_no/production_date/expiry_date/status/warehouse_id/warehouse_name/on_hand(6位)/expired/created_at/updated_at`；按仓库组织数据范围过滤 |
| GET | `/api/v1/inventory/serials` | `inventory.batch.read` | 序列号列表；筛选 `material_id`、`warehouse_id`、`batch_id`、`status`（`in_stock/shipped/returned_to_supplier`）、`keyword`；按 `serial_no` 排序；`batch_id/batch_no/warehouse_id` 可为 `null`，`warehouse_name` 空串；按物料组织数据范围过滤 |
| GET | `/api/v1/inventory/traceability` | `inventory.batch.read` | `batch_id` 与 `serial_no` 必须且只能提供一个（否则 400 `BAD_REQUEST`，不存在 404 `NOT_FOUND`）；`serial_no` 查询可选 `material_id` 消歧（序列号按物料唯一；未提供且多物料命中同一序列号时返回 400 `BAD_REQUEST`）；返回 `batch`/`serial` 信息与按 `occurred_at ASC, id ASC` 排序的 `movements`（`source`、`event_type`、`direction`、仓库、数量 6 位、批次/到期日、序列号、`biz_id/biz_code/biz_date`、`line_id/original_line_id`、`occurred_at`） |

- `expired` 以当前 UTC 日期计算：`expiry_date < 今天`；`expired=false` 包含空到期日。
- 错误码：`BATCH_INVALID`/`SERIAL_INVALID` 400；`BATCH_CONFLICT`、`BATCH_EXPIRED`、`SERIAL_EXISTS`、`SERIAL_UNAVAILABLE`、`INSUFFICIENT_BATCH_STOCK`、`TRACKED_MATERIAL_UNSUPPORTED` 409。
- 幂等：采购收货/销售发货/退货仍受 `Idempotency-Key` 保护，重放不重复创建批次/流水/序列号事件。
- 前端新增 `/inventory/batches`“批次与追溯”页（批次库存/序列号/追溯查询三个页签），路由/菜单受 `inventory.batch.read` 控制；物料页增加批次/序列号/保质期字段，采购收货、销售发货、采购退货、销售退货弹窗增加可选批次/序列号输入；SDK/OpenAPI 1.11.0 同步。

## 负库存策略

- **禁止负库存**：`on_hand`、`reserved`、`available` 均不得为负；数据库约束保留。
- 销售发货、采购退货可用量不足返回 409 `INSUFFICIENT_STOCK`，不产生库存/GL 副作用。
- 不提供“允许负库存”配置；未来如需支持，单独设计估价和会计处理。
- 对账包含负余额检查；历史异常数据会标记不平衡。

## API 与权限

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/api/v1/inventory/balances` | `inventory.balance.read` |
| GET | `/api/v1/inventory/transactions` | `inventory.transaction.read` |
| GET | `/api/v1/inventory/batches` | `inventory.batch.read` |
| GET | `/api/v1/inventory/serials` | `inventory.batch.read` |
| GET | `/api/v1/inventory/traceability` | `inventory.batch.read` |
| GET | `/api/v1/inventory/cost-adjustments` | `inventory.cost.read` |
| POST | `/api/v1/inventory/cost-adjustments` | `inventory.cost.write` |
| GET | `/api/v1/inventory/cost-adjustments/:id` | `inventory.cost.read` |
| GET | `/api/v1/inventory/valuation` | `inventory.cost.read` |
| GET | `/api/v1/inventory/cogs` | `inventory.cost.read` |
| GET | `/api/v1/inventory/reconciliation` | `inventory.cost.read` |
| GET | `/api/v1/inventory/cost-periods` | `inventory.cost.read` |
| GET | `/api/v1/inventory/cost-periods/:id` | `inventory.cost.read` |
| POST | `/api/v1/inventory/cost-periods/close` | `inventory.cost.close` |
| POST | `/api/v1/inventory/cost-periods/:id/reopen` | `inventory.cost.close` |
| GET/POST | `/api/v1/inventory/transfers` | `inventory.transfer.read` / `inventory.transfer.write` |
| GET | `/api/v1/inventory/transfers/:id` | `inventory.transfer.read` |
| GET/POST | `/api/v1/inventory/stocktakes` | `inventory.stocktake.read` / `inventory.stocktake.write` |
| GET | `/api/v1/inventory/stocktakes/:id` | `inventory.stocktake.read` |
| POST | `/api/v1/inventory/stocktakes/:id/post` | `inventory.stocktake.write` |
| POST | `/api/v1/inventory/stocktakes/:id/cancel` | `inventory.stocktake.write` |
| GET/POST | `/api/v1/inventory/reservations` | `inventory.reservation.read` / `inventory.reservation.write` |
| GET | `/api/v1/inventory/reservations/:id` | `inventory.reservation.read` |
| POST | `/api/v1/inventory/reservations/:id/release` | `inventory.reservation.write` |
| GET/POST | `/api/v1/inventory/alert-rules` | `inventory.alert.read` / `inventory.alert.write` |
| GET | `/api/v1/inventory/alerts` | `inventory.alert.read` |

- 新增权限 `inventory.cost.read` / `inventory.cost.write`；迁移 29 和 `cmd/seed` 为 admin 角色授权。迁移 30 新增 `inventory.cost.close`，用于关闭/重开成本期间。迁移 35 新增 `inventory.transfer/stocktake/reservation/alert.read/write` 并为 admin 授权；本阶段新写接口全部加入 `Idempotency.DefaultProtectedPaths`。迁移 36 新增 `inventory.batch.read` 并为 admin 授权（`cmd/seed` 同步），用于批次/序列号/追溯只读查询。
- 读取按租户和数据范围过滤；成本调整写入要求当前租户、可访问组织，并写审计。
- 编码规则：`cost_adjustment` -> `CA`，日期 `yyyyMMdd`，4 位日重置；GL 凭证继续使用 `gl_voucher`。

## 测试

- 单元测试覆盖成本调整计算、行校验、对账差额/容差/负余额、采购退货负价值边界和全退正残差边界。
- `pnpm test:api:stage4c` 使用专用库 `mlf_erp_stage4c_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18097，运行 `TestStage4C` 15 个子测试。
- 子测试覆盖估值基线、成本上调/下调、多行净额 0、校验、期间关闭回滚、权限、幂等、估值/COGS 筛选、负库存、销售/采购退货、租户/数据范围、列表/详情契约。
- `pnpm test:api:stage4c2` 使用专用库 `mlf_erp_stage4c2_test`，API 端口 18099，一次重置后运行 Stage 4C + 4C2 + 4C2B：`TestStage4C2` 10 个子测试覆盖关闭快照数学、试算平衡独立 GL 核对、幂等、期间锁账、重开原因、列表/详情、权限、未来月份/GL 关闭、COGS 来源、重开重算和空期间 `lines: []`；`TestStage4C2B` 7 个子测试覆盖差异自动结转（负/正方向）、重开冲回、再次关闭新差异凭证、关闭幂等、零差异无凭证、权限/错误和清理后 GL 平衡。
- `pnpm test:api:stage4d1` 使用专用库 `mlf_erp_stage4d1_test`、API 端口 18103，运行 `TestStage4D1` 10 个顶层子测试：调拨成功/加权平均/双向流水/无 GL/幂等；调拨校验/原子性/预留保护/跨组织；盘点冻结/盘盈亏/凭证/对账/零差异/取消；盘点校验回滚/预留保护/关闭成本期间与 GL 期间；盘点冻结下销售/采购退货拒绝；预留生命周期/拒绝超卖/部分发货消耗/legacy 订单/同物料多行；预留释放/订单取消释放/冻结/校验/释放幂等；预警规则/阈值触发/去重/恢复/重新触发/停用/调拨、预留与盘点提交评估；规则校验/过滤；并发调拨/并发盘点/并发预留/并发规则保存与发货/幂等回放/15 端点权限/审计。
- `pnpm test:api:stage4d2` 使用专用库 `mlf_erp_stage4d2_test`、API 端口 18104，运行 `TestStage4D2` 8 个顶层子测试：物料跟踪字段校验/旧流程兼容；批次收货日期计算/补全冲突/查询过滤；FEFO/FIFO（含同到期日 FIFO、空到期日）与过期批次拦截；序列号全生命周期（自动/显式发货、销售/采购退货、序列号+批次、仅序列号、追溯时间线）；批次销售退货恢复与采购退货扣减/库存不足；追溯校验/403/401；跟踪物料调拨/非零盘点拦截、零差异盘点与成本调整；冻结/期间关闭/幂等回放/并发批次与序列号防超卖。

## 已知限制

- 月结成本冻结/期间锁账和期间报表已在 4C-2A 完成；成本差异自动结转和重开冲回已在 4C-2B 完成；COGS 重算、历史成本修复和期间快照版本历史仍在后续阶段。当前只有当前日期对账，历史期间使用月结快照。
- 差异结转按租户净额生成一张凭证，GL 库存科目为租户/组织级，不能按仓库/物料直接拆分差异；COGS 差异仍只报告，不自动调整。
- 同一期间多次关闭/重开会保留历史差异/冲回凭证，但期间只记录最近一次差异金额、差异凭证号和冲回凭证号，不提供版本对比。
- 需按月份顺序关闭成本期间；关闭较晚月份不会冻结较早的 open 月份，回填到较早月份的库存写入仍会被允许。关闭事务与已开始的库存写入之间没有共享锁，并发窗口内可能漏记快照。
- 成本调整不接审批；通过权限、原因、审计和不可变单据控制。
- GL 库存科目为租户+组织级，不能按仓库/物料直接对账；差异只能定位到组织，再通过估值明细分析。
- 对账不支持按历史日期重建库存估值/GL；`as_of` 只是报表时间戳，当前库存和当前已过账总账（含未来日期凭证）均纳入比较。
- 调拨首期仅支持同组织，不生成 GL（跨组织调拨/内部交易待后续）；不支持反向/冲销调拨，需重新发起反向调拨。
- 盘点为按仓库整体冻结期间所有库存写操作（发货/收货/退货/成本调整/调拨/预留创建与释放）；不支持部分行盘点、循环/动态盘点；盘点提交要求快照 `on_hand` 与 `avg_cost` 均未变化（`STOCKTAKE_STALE`）；盘点创建与提交顺序由仓库 advisory lock 与 `counting` 唯一索引串行化，极端异常（如直接改库）由提交时快照校验兜底。
- 预留由显式 API 创建（不在订单审批时自动预留），按订单整单剩余未发数量创建，同订单仅一个 active；不支持部分行预留或修改数量（释放后重建）；订单部分发货后剩余行可再次预留。发货消耗本方预留，订单取消/显式释放归还 available。
- 预警只写 `erp.outbox_events` 并通过 `/inventory/alerts` 查询，未实现 Outbox 投递 worker/通知 UI；阈值基于 `available`；停用规则会解决活动预警；无活动预警时重复评估不会重复写事件。规则更新清除 active 高库存预警的 `max_qty` 时，解决事件 `threshold` 为 `null`（原阈值未持久化）。
- 库存作业并发控制：库存写事务在 `stockfreeze.EnsureUnfrozen` 中持有仓库共享事务 advisory lock 直到提交；盘点创建持有仓库排他事务 advisory lock 后先插入 `counting` 头（若同仓盘点正在提交，`counting` 唯一索引会等待其提交），再读取余额快照并写行，关闭检查冻结/快照提交竞态；预警评估与规则保存对 `(tenant, warehouse, material)` 使用同一事务 advisory lock 串行化（锁 key 中的 UUID 规范化为小写），避免规则保存与库存变动并发漏判。
- 移动平均按 6 位均价与 4 位金额逐行舍入；目标仓 `avg_cost` 保留 6 位后，其估值增量与按 `quantity * 源仓均价` 计算的流水金额之间可能出现与目标仓在库数量成比例的舍入差（上界约 `0.5 × new_on_hand × 1e-6 + 0.0001`，大批量高精度成本下可能超过 0.01 对账容差），沿用既有采购收货/退货移动平均口径；本阶段不改变存货计价模型，调拨不生成 GL。
- 物料同组织校验与既有采购/销售订单校验（仅按数据范围校验，不比较物料与仓库组织）不完全一致；若历史数据存在跨组织物料/仓库库存，调拨与预警规则会返回 404，需先完成主数据/历史数据整理，本阶段不做自动回填或放宽。
- 批次/序列号仅支持物料级批次与仓库级批次余额；不支持跨批次成本层/批次级 GL（存货成本仍按物料移动平均），也不支持调拨/盘点分配批次（跟踪物料调拨和非零盘点直接返回 `TRACKED_MATERIAL_UNSUPPORTED`，零差异盘点允许）。
- 批次状态 `blocked` 仅为数据库预留，本阶段无手工批次 CRUD/封禁 API；批次仅由采购收货自动建档，过期批次不自动预警/报废/写 Outbox，仅查询返回 `expired` 且发货自动排除；不实现序列号拆并/换货/维修/质保、GS1 解析、多级包装。
- 序列号事件和批次流水使用单据日期 12:00 作为 `occurred_at`；同日多事件在追溯时间线中按 `occurred_at, id` 排序，时间相同则次序由事件 ID 决定（业务单据号/行 ID 保留在事件字段中）。
- 测试库为单租户；租户隔离通过 `tenant_id` 和部门用户断言覆盖，不是双租户端到端测试。
- 成本调整不提供编辑/删除/草稿；更正需要反向调整。
