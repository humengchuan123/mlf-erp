# Stage 4D-1 库存作业设计（调拨/盘点/预留/预警）

> 日期：2026-12-30
> 分支：`stage-4d1-inventory-operations`
> 范围：Stage 4D-1（仓库调拨、库存盘点/冻结/盘盈盘亏、销售订单预留、库存预警/Outbox）
> 非本阶段：批次/序列号/保质期（4D-2）、跨组织调拨、WMS/波次/MRP。

---

## 1. 目标

在现有库存余额/流水/成本调整基础上补齐可执行库存作业：

1. **调拨**：同组织仓库间调拨，事务内扣减源仓、按源仓移动平均成本计入目标仓，写双向库存流水，不生成 GL 凭证；跨组织调拨明确拒绝（后续阶段）。
2. **盘点**：按仓库创建盘点单（`counting`）并冻结该仓库库存写操作；提交盘点按实盘数量计算差异，调整余额/移动平均成本、写库存流水、生成盘盈/盘亏 GL 凭证；支持取消盘点释放冻结。
3. **预留**：为已审核/部分发货的销售订单预留剩余库存（`reserved += qty, available -= qty`），阻止其他订单超卖；销售发货自动消耗本方预留（不重复扣减 `available`），订单取消或显式释放时归还 `available`。
4. **预警**：按仓库/物料配置最低（安全库存）与最高库存阈值；在库存变动/规则变更时自动评估，生成/解决库存预警并通过 `outbox_events` 写入通知事件；同一规则/方向存在活动预警时去重抑制，解决后再次越界才重新触发。
5. 全链路保留权限/数据范围/幂等/审计/成本期间锁/GL 对账约束；SDK/OpenAPI/前端与测试、文档完整。

## 2. 非目标

- 批次/序列号/保质期/FEFO（Stage 4D-2）。
- 跨组织/跨租户调拨与内部交易 GL；多工厂、MRP、自动补货、WMS 货位/波次。
- 盘点部分行提交、循环盘点、动态盘点；盘点期间允许出入库（明确冻结）。
- 预留自动在订单审批时创建（保持现有订单审批不依赖库存可用量；预留由明确操作触发，发货/取消自动联动）。
- 修改已过账调拨/盘点/预留；不允许反向调拨（重新调拨）之外的反冲。
- 预警通知的外发通道（邮件/站内信 UI）；仅写入 Outbox 事件并提供预警/规则查询 API。

## 3. 数据模型（迁移 35）

### 3.1 余额不变量约束

`erp.inventory_balances` 增加校验约束：`CHECK (available = on_hand - reserved)`（迁移 35 Up 校验/添加，Down 删除）。所有库存写路径必须同时维护三列。

### 3.2 调拨

`erp.inventory_transfers`：
- `id uuid PK`、`tenant_id`、`org_id`、`code`（唯一 `(tenant_id, code)`）、`transfer_date date`、`from_warehouse_id`、`to_warehouse_id`、`status text DEFAULT 'posted' CHECK (status='posted')`、`reason text NOT NULL`（非空且 ≤500）、`remark text DEFAULT ''`、`created_by uuid`、`created_at`。
- `UNIQUE (tenant_id, id)`；`CHECK (from_warehouse_id <> to_warehouse_id)`。

`erp.inventory_transfer_lines`：
- `id uuid PK`、`tenant_id`、`transfer_id`、`line_no > 0`、`material_id`、`quantity numeric(19,6) > 0`、`unit_cost numeric(19,6) >= 0`（源仓移动平均成本快照）、`amount numeric(19,4) >= 0`（`round(quantity*unit_cost,4)`）、`remark`、`created_at`。
- FK `(tenant_id, transfer_id)` -> `inventory_transfers ON DELETE CASCADE`；`UNIQUE (tenant_id, transfer_id, line_no)`、`UNIQUE (tenant_id, transfer_id, material_id)`。

### 3.3 盘点

`erp.inventory_stocktakes`：
- `id uuid PK`、`tenant_id`、`org_id`、`code`（唯一 `(tenant_id, code)`）、`warehouse_id`、`stocktake_date date`、`status text DEFAULT 'counting' CHECK (status IN ('counting','posted','cancelled'))`、`remark text DEFAULT ''`、`gain_amount numeric(19,4) DEFAULT 0`、`loss_amount numeric(19,4) DEFAULT 0`、`voucher_code text DEFAULT ''`、`created_by`、`created_at`、`posted_at`、`posted_by`、`cancelled_at`、`cancelled_by`。
- `UNIQUE (tenant_id, id)`；部分唯一索引 `inventory_stocktakes_counting_idx (tenant_id, warehouse_id) WHERE status='counting'`：同仓库最多一个进行中盘点（冻结唯一性）。

`erp.inventory_stocktake_lines`：
- `id uuid PK`、`tenant_id`、`stocktake_id`、`line_no > 0`、`material_id`、`system_qty numeric(19,6) >= 0`（创建时快照 `on_hand`）、`counted_qty numeric(19,6) >= 0`（默认=system）、`diff_qty numeric(19,6)`（`counted - system`）、`unit_cost numeric(19,6) >= 0`（快照 avg_cost）、`diff_amount numeric(19,4)`（正为盘盈、负为盘亏）。
- FK `(tenant_id, stocktake_id)` -> `inventory_stocktakes ON DELETE CASCADE`；`UNIQUE (tenant_id, stocktake_id, material_id)`、`UNIQUE (tenant_id, stocktake_id, line_no)`。

### 3.4 销售订单预留

`erp.inventory_reservations`（预留单头，一张订单最多一个 active）：
- `id uuid PK`、`tenant_id`、`org_id`、`code`（唯一 `(tenant_id, code)`）、`order_id`、`order_code text DEFAULT ''`、`warehouse_id`、`status text DEFAULT 'active' CHECK (status IN ('active','consumed','released'))`、`created_by`、`created_at`、`released_at`、`released_by`。
- `UNIQUE (tenant_id, id)`；FK `(tenant_id, order_id)` -> `erp.sales_orders (tenant_id, id)`；部分唯一索引 `inventory_reservations_active_idx (tenant_id, order_id) WHERE status='active'`。

`erp.inventory_reservation_lines`：
- `id uuid PK`、`tenant_id`、`reservation_id`、`order_line_id`、`material_id`、`quantity numeric(19,6) > 0`（预留时剩余量）、`remaining_qty numeric(19,6) >= 0`、`consumed_qty numeric(19,6) >= 0`、`released_qty numeric(19,6) >= 0`、`CHECK (remaining_qty + consumed_qty + released_qty = quantity)`。
- FK `(tenant_id, reservation_id)` -> `inventory_reservations ON DELETE CASCADE`；FK `(tenant_id, order_line_id)` -> `erp.sales_order_lines (tenant_id, id)`；`UNIQUE (tenant_id, reservation_id, order_line_id)`。

### 3.5 预警

`erp.inventory_alert_rules`：
- `id uuid PK`、`tenant_id`、`org_id`、`warehouse_id`、`material_id`、`min_qty numeric(19,6) NOT NULL DEFAULT 0 CHECK (min_qty >= 0)`、`max_qty numeric(19,6)`（可空；`CHECK (max_qty IS NULL OR max_qty >= min_qty)`）、`active boolean NOT NULL DEFAULT true`、`created_by`、`updated_by`、`created_at`、`updated_at`。
- `UNIQUE (tenant_id, warehouse_id, material_id)`。

`erp.inventory_stock_alerts`：
- `id uuid PK`、`tenant_id`、`rule_id`、`warehouse_id`、`material_id`、`alert_type text CHECK (alert_type IN ('low','high'))`、`status text DEFAULT 'active' CHECK (status IN ('active','resolved'))`、`available_qty numeric(19,6) NOT NULL DEFAULT 0`、`triggered_at`、`resolved_at`、`updated_at`。
- FK `(tenant_id, rule_id)` -> `inventory_alert_rules ON DELETE CASCADE`；部分唯一索引 `inventory_stock_alerts_active_idx (tenant_id, rule_id, alert_type) WHERE status='active'`（去重/抑制）。

### 3.6 种子数据/权限/GL 映射（迁移 35 + `cmd/seed`）

- 权限：`inventory.transfer.read/write`、`inventory.stocktake.read/write`、`inventory.reservation.read/write`、`inventory.alert.read/write`；迁移 35 插入并授予现有 admin 角色；`cmd/seed` 权限列表/管理员授权同步。
- 编码规则：`inventory_transfer` 前缀 `TR`、`inventory_stocktake` 前缀 `ST`、`inventory_reservation` 前缀 `RS`（`yyyyMMdd`、`-`、4 位、日重置），迁移 35 为现有租户插入、`cmd/seed` 同步。
- GL 映射：新增 `inventory_gain_loss` -> `6402`（盘盈盘亏计入存货成本调整科目），迁移 35 为现有租户插入、`cmd/seed` 同步；不新增会计科目。
- `gl_vouchers` 新凭证/来源类型：`stocktake`（Go 常量）。
- Down guard：若调拨单/盘点单/预留/预警规则任一表存在数据则拒绝回滚；否则删除索引/表、删除新增权限/编码规则/映射，并删除余额 CHECK 约束。更新 `db/migrations/README.md`。

## 4. 平台助手

### 4.1 `internal/platform/stockfreeze`
`EnsureUnfrozen(ctx, q Querier, tenantID, warehouseID string) error`：当存在 `inventory_stocktakes` `status='counting'` 且仓库匹配时返回 `ErrFrozen`（仿 `costperiod`，`Querier` 仅需 `QueryRow`）。

集成到以下事务（在任何库存写入前）：
- 销售发货 `sales Repository.Ship`（订单仓库）；销售退货 `sales ReturnRepository.Create`（发货单仓库）。
- 采购收货 `purchase Repository.Receive`（订单仓库）；采购退货 `purchase ReturnRepository.Create`（收货单仓库）。
- 成本调整 `inventory CostRepository.CreateCostAdjustment`（各明细仓库；冻结时返回 `stockfreeze.ErrFrozen`）。
- 库存调拨与预留：调拨检查源仓与目标仓；预留创建/释放/订单取消释放检查仓库。
- 销售发货/采购收货/退货/成本调整/调拨/预留相关 HTTP `handleError` 将 `stockfreeze.ErrFrozen` 映射为 409 `WAREHOUSE_FROZEN`。
- 盘点自身：创建/提交/取消不调用 `EnsureUnfrozen` 本仓（它就是冻结来源）；其他仓库操作仍可正常。
- 具有活动预留的订单取消在释放预留前检查冻结，冻结时返回 409 `WAREHOUSE_FROZEN`；无预留的订单取消不受冻结影响。

### 4.2 `internal/platform/stockalert`
`Evaluate(ctx, tx pgx.Tx, tenantID, warehouseID string, materialIDs []string) error`（在同一事务内）：
- 查询 `(warehouse_id, material_id in materialIDs)` 的活动规则及当前 `inventory_balances.available`（无余额行按 0）。
- 条件：`low` = `min_qty > 0 AND available < min_qty`；`high` = `max_qty IS NOT NULL AND available > max_qty`。
- 对每个规则/方向：
  - 条件成立且无 active 预警：插入 `inventory_stock_alerts(active)`（唯一索引冲突则仅更新数量），并追加 `outbox_events`（`aggregate_type='inventory_alert'`、`aggregate_id=alert_id`、`event_type='inventory.stock_alert.triggered'`、payload 含 rule/warehouse/material/alert_type/available/threshold）。
  - 条件成立且已有 active：仅更新 `available_qty/updated_at`，不重复写事件（去重抑制）。
  - 条件不成立且存在 active：标记 `resolved` + `resolved_at`，追加 `inventory.stock_alert.resolved` 事件。
- 规则停用（`active=false`）同样解决其 active 预警。
- 并发控制：`Evaluate` 在读取/改写预警前对每个 `(tenant_id, warehouse_id, material_id)` 获取事务级 advisory lock（按物料排序获取）；规则保存事务在 upsert 前获取同一锁，避免规则保存与在途库存写事务相互看不到对方未提交状态而漏判/永久留存过期预警。交易写事务中的 `stockfreeze.EnsureUnfrozen` 持有仓库共享事务 advisory lock，盘点创建持有仓库排他事务 advisory lock，关闭“检查冻结-写入余额”与“快照-提交盘点单”之间的竞态窗口。
- 若规则更新清除了 active `high` 预警对应的 `max_qty`，解决事件 payload 的 `threshold` 为 `null`（原阈值未持久化）。
- 调用点（余额/可用量变化事务提交前）：销售发货、销售退货、采购收货、采购退货、库存调拨（源仓+目标仓）、盘点提交、预留创建/释放、订单取消释放预留、预警规则 upsert（针对该规则）。
- Outbox 表复用 `erp.outbox_events`；本阶段只写入，不实现投递 worker（已知限制）。

## 5. 业务模块流程

### 5.1 调拨（`inventory` 模块）
端点（权限 `inventory.transfer.*`）：
- `POST /api/v1/inventory/transfers`：body `{transfer_date, from_warehouse_id, to_warehouse_id, reason, remark?, lines:[{material_id, quantity, remark?}]}`；成功 201；受 `Idempotency-Key` 保护。
- `GET /api/v1/inventory/transfers`（filters `warehouse_id`(源或目标)、`material_id`、`keyword`、`date_from`、`date_to`、分页）；`GET /api/v1/inventory/transfers/:id`。

服务/仓库事务：
1. 校验日期（不晚于当前 UTC 日期）、原因必填/≤500、行 1..100、物料/数量（>0、6 位小数）、无重复物料、源/目标仓库不同；生成 `TR` 编号。
2. 事务：`costperiod.EnsureOpen(transfer_date)` → 校验两个仓库存在且同组织（不同组织返回 400 `CROSS_ORG_TRANSFER`）并按数据范围验证可见 → `stockfreeze.EnsureUnfrozen` 两仓 → 按 `(warehouse_id, material_id)` 排序锁定/读取源余额与目标余额（目标不存在则创建 0 余额行）→ 校验源仓 `on_hand >= qty` 且 `available >= qty`（含预留保护，不足 409 `INSUFFICIENT_STOCK`）→ 更新源仓 `on_hand -= qty, available -= qty`（avg_cost 不变）、目标仓 `on_hand += qty, available += qty`，目标 `avg_cost = round((old_on_hand*old_avg + qty*source_avg)/new_on_hand,6)`；`unit_cost = source_avg`、`amount = round(qty*source_avg,4)`；写调拨头/行；写两条流水：源仓 `direction='out'`、目标仓 `direction='in'`，`biz_type='inventory_transfer'`、`biz_id=transfer.ID`、`biz_code`、`unit_cost`、`amount`、`occurred_at=date+12:00`；不生成 GL；调用 `stockalert.Evaluate` 两仓 → 提交。
3. 审计 `inventory.transfer.create`。

### 5.2 盘点（`inventory` 模块）
端点（权限 `inventory.stocktake.*`）：
- `POST /api/v1/inventory/stocktakes`：body `{warehouse_id, stocktake_date, remark?}`；快照该仓库当前所有 `on_hand > 0 OR reserved > 0` 的余额明细；无可用余额行返回 400 `STOCKTAKE_INVALID`；成功 201，`status='counting'`；受 `Idempotency-Key` 保护。
- `GET /api/v1/inventory/stocktakes`、`GET /api/v1/inventory/stocktakes/:id`。
- `POST /api/v1/inventory/stocktakes/:id/post`：body `{lines:[{material_id, counted_qty}]}`（行可省略；只允许盘点单内物料、数量 ≥0、6 位小数、无重复；未提交行按 `system_qty`）；受 `Idempotency-Key` 保护；成功 200。
- `POST /api/v1/inventory/stocktakes/:id/cancel`：仅 `counting` 可取消，成功 200；释放冻结且不产生库存/GL 变动。

创建事务：`costperiod.EnsureOpen(stocktake_date)`（盘点日期用于后续过账/成本期间锁；也校验日期不晚于当前）→ 校验仓库存在/数据范围 → `stockfreeze.LockWarehouseForStocktake` 获取仓库排他事务 advisory lock（所有库存写事务在 `stockfreeze.EnsureUnfrozen` 中持有同仓库共享锁直到提交，二者串行化，保证快照不被并发写入穿插）→ 插入头（唯一 counting 冲突/已有 counting 仓库 → 409 `STOCKTAKE_IN_PROGRESS`；若同仓另有盘点正在提交，插入会等待其提交后再继续）→ 读取该仓库 `on_hand > 0 OR reserved > 0` 余额行（无可用余额行返回 400 `STOCKTAKE_INVALID`，事务回滚头）→ 复制余额到行（`system_qty=on_hand`, `counted_qty=system_qty`, `unit_cost=avg_cost`, `diff=0`, `diff_amount=0`）→ 提交；审计 `inventory.stocktake.create`。

提交事务：
1. 锁定盘点单 `FOR UPDATE`（租户/数据范围）；仅 `counting` 可提交，否则 409 `INVALID_STATUS`；校验已提交行（未知物料/重复/负数量 → 400 `STOCKTAKE_INVALID`）。
2. `costperiod.EnsureOpen(stocktake_date)`；按物料排序锁定余额行 `FOR UPDATE`；校验当前 `on_hand == system_qty` 且 `avg_cost == unit_cost`（任一不一致返回 409 `STOCKTAKE_STALE` 回滚，仍 counting）。
3. 计算每行 `diff = counted - system`，差异金额统一按 `diff_amount = round(counted * unit_cost,4) - round(system_qty * unit_cost,4)` 计算（`unit_cost` 为快照 avg_cost），保证每行库存估值变动与流水/凭证金额完全一致：
   - 盘盈 `diff > 0`：更新 `on_hand += diff, available += diff`（avg_cost 不变）；流水 `direction='in'`, `biz_type='stocktake_gain'`, `quantity=diff`, `unit_cost`, `amount=diff_amount`。
   - 盘亏 `diff < 0`：`lossQty = -diff`；若余额 `available < lossQty`（含预留保护）或 `on_hand < lossQty` 返回 409 `INSUFFICIENT_STOCK` 整体回滚（盘点单仍 counting）；更新 `on_hand -= lossQty, available -= lossQty`；流水 `direction='out'`, `biz_type='stocktake_loss'`, `quantity=lossQty`, `unit_cost`, `amount=abs(diff_amount)`。
   - 零差异不写流水。
4. `gain_amount = Σ正 diff_amount`、`loss_amount = Σ|负 diff_amount|`；更新行 `counted_qty/diff_qty/diff_amount`、头 `gain_amount/loss_amount/status='posted'/posted_at/posted_by`。
5. GL：`gain+loss > 0` 时新增 `glpost.PostStocktake`（`voucher_type/source_type='stocktake'`, `source_id=stocktake.ID`, `source_code=stocktake.Code`, `voucher_date=stocktake_date`）；行：盘盈 Dr `inventory`(1405) gain / Cr `inventory_gain_loss`(6402) gain；盘亏 Dr `inventory_gain_loss`(6402) loss / Cr `inventory`(1405) loss；合计借=贷=gain+loss；回写 `voucher_code`。总额为 0 时调用 `glpost.CheckPeriodOpen` 但不生成凭证。
6. `stockalert.Evaluate` 对变更物料；审计 `inventory.stocktake.post`；提交。
7. 取消：锁定盘点单，仅 counting → `cancelled/cancelled_at/cancelled_by`；无余额/流水/GL；审计 `inventory.stocktake.cancel`。

### 5.3 销售订单预留（`inventory` 模块 + `sales` 联动）
表见 §3.4。端点（权限 `inventory.reservation.*`）：
- `POST /api/v1/inventory/reservations`：body `{order_id}`；为指定销售订单所有未发货行按 `quantity - shipped_qty` 预留；受 `Idempotency-Key` 保护；成功 201。
- `GET /api/v1/inventory/reservations`（filters `order_id`、`status`、`warehouse_id`、`keyword`、分页）与 `GET /api/v1/inventory/reservations/:id`（含 lines）。
- `POST /api/v1/inventory/reservations/:id/release`：释放 active 预留单剩余数量；成功 200；受 `Idempotency-Key` 保护。

创建事务：
1. 校验 `order_id`；锁定订单 `FOR UPDATE`（租户/数据范围）；不存在 404；状态必须 `approved` 或 `partially_shipped`（否则 400 `RESERVATION_INVALID`）；检查该订单不存在 active 预留（否则 409 `RESERVATION_EXISTS`）。
2. 读取订单行计算 `remaining = quantity - shipped_qty`；至少一行 >0，否则 400 `RESERVATION_INVALID`；`warehouse_id = order.warehouse_id`、`org_id = order.org_id`。
3. `stockfreeze.EnsureUnfrozen(warehouse)`；按物料聚合锁定余额 `FOR UPDATE`（订单行按 material_id 排序）；余额不存在或 `available < 聚合预留量` → 409 `INSUFFICIENT_STOCK` 整体回滚；更新 `reserved += qty, available -= qty`（`available = on_hand - reserved` 保持）。
4. 生成 `RS` 编号，插入预留头（active）与行（`quantity=remaining, remaining_qty=remaining, consumed_qty=0, released_qty=0`）；`stockalert.Evaluate` 该仓物料；审计 `inventory.reservation.create`；提交。

释放事务（显式释放 / 订单取消调用）：
- 锁定预留头 `FOR UPDATE`；仅 `active` 可释放（其他 409 `INVALID_STATUS`）；`stockfreeze.EnsureUnfrozen`；按物料排序锁定余额；对每行 `remaining_qty>0`：余额 `reserved -= remaining, available += remaining`（守卫 `reserved >= remaining`）；行 `released_qty += remaining, remaining_qty = 0`；头 `status='released', released_at, released_by`；`stockalert.Evaluate`；审计 `inventory.reservation.release`（订单取消仅记录订单取消审计，不单独写释放审计或写 `inventory.reservation.release`？设计：订单取消释放记 `inventory.reservation.release` 由 sales repo 不写 audit；保持 sales cancel 审计即可，预留状态可查询）。

销售发货消耗（`sales Repository.Ship` 修改）：
- 在锁定订单行后，查询该订单 active 预留头及行 `FOR UPDATE`（`inventory_reservations`/`inventory_reservation_lines`）。
- 对每条发货行数量 `q`：`reservedConsume = min(q, 对应订单行预留 remaining_qty)`；`unreserved = q - reservedConsume`。
- 余额更新改为：`on_hand -= q, reserved -= reservedConsume, available -= unreserved`，守卫 `on_hand >= q AND reserved >= reservedConsume AND available >= unreserved`；不足 409 `INSUFFICIENT_STOCK` 整体回滚。
- 消耗预留言：`remaining_qty -= reservedConsume, consumed_qty += reservedConsume`；若该预留头所有行 `remaining_qty=0` → 头 `status='consumed'`（记录 `updated_at` 或复用 `released_at` 不置；header 无 consumed 时间列可加 `consumed_at/consumed_by` 或仅 status；设计加 `consumed_at`? 现有表定义未列；可复用 `released_at` 不合适；增加 `closed_at timestamptz`? 简化仅 status）。
- 无 active 预留时 `reservedConsume=0`，行为与原逻辑一致（`available -= q`）；修复同物料多行预检查按聚合数量校验。
- 发货成功后 `stockalert.Evaluate` 本仓物料。

订单取消释放（`sales` 模块）：
- `OrderService.Cancel` 改为调用新仓库取消事务（保留原错误语义：不存在 404、状态不允许或已有发货 409 `INVALID_STATUS`）：锁定订单 `FOR UPDATE` → 校验 `CanCancel` 且无 `shipped_qty > 0` → 查找 active 预留头/行 `FOR UPDATE`：
  - 若存在剩余预留：`stockfreeze.EnsureUnfrozen`；按物料排序锁定余额，`reserved -= remaining, available += remaining`（守卫）；行 `released_qty += remaining, remaining_qty = 0`；头 `released`；`stockalert.Evaluate`。
  - 更新订单状态 `cancelled`（`WHERE status = 旧状态` 失败返回 409 `CONFLICT` 或 `ErrInvalidStatus`，保持既有语义）。
- 未发货已审核订单可取消并释放预留；部分发货/已发货仍不可取消。

### 5.4 预警规则/预警查询（`inventory` 模块）
端点（权限 `inventory.alert.*`）：
- `POST /api/v1/inventory/alert-rules`：body `{warehouse_id, material_id, min_qty, max_qty?, active?}`；按 `(warehouse,material)` upsert；校验仓库/物料存在且同组织/数据范围、`min_qty >= 0`、`max_qty` 为空或 `>= min_qty`、6 位小数；事务内 upsert 并调用 `stockalert.Evaluate`（该规则）；成功 201/200（统一 200 OK 或 201 Created；设计选 201 首次/200 更新？简化统一 200 OK `AlertRule`）；受 `Idempotency-Key` 保护。
- `GET /api/v1/inventory/alert-rules`（filters `warehouse_id`、`material_id`、`active`、分页）。
- `GET /api/v1/inventory/alerts`（filters `status`(active/resolved)、`alert_type`(low/high)、`warehouse_id`、`material_id`、分页；默认按 active 优先、触发时间倒序）。
- 审计 `inventory.alert_rule.save`。

Outbox 事件通过 `erp.outbox_events` 写入（`status='pending'`），本阶段无投递 worker；`GET /inventory/alerts` 展示当前/历史预警。

## 6. API/错误码/权限/幂等

- 新端点汇总：
  - `GET/POST /inventory/transfers`、`GET /inventory/transfers/:id`
  - `GET/POST /inventory/stocktakes`、`GET /inventory/stocktakes/:id`、`POST /inventory/stocktakes/:id/post`、`POST /inventory/stocktakes/:id/cancel`
  - `GET/POST /inventory/reservations`、`GET /inventory/reservations/:id`、`POST /inventory/reservations/:id/release`
  - `POST /inventory/alert-rules`、`GET /inventory/alert-rules`、`GET /inventory/alerts`
- 响应金额/数量字符串（数量 6 位、金额 4 位，与现有库存接口一致）；列表分页 `{items,total}`。
- 错误码：
  - 400 `BAD_REQUEST`（非法请求/日期/数量/格式）、`REASON_REQUIRED`、`CROSS_ORG_TRANSFER`、`TRANSFER_INVALID`、`STOCKTAKE_INVALID`、`RESERVATION_INVALID`、`ALERT_RULE_INVALID`；
  - 404 `NOT_FOUND`；
  - 409 `INSUFFICIENT_STOCK`、`WAREHOUSE_FROZEN`、`STOCKTAKE_IN_PROGRESS`、`STOCKTAKE_STALE`、`INVALID_STATUS`、`RESERVATION_EXISTS`、`COST_PERIOD_CLOSED`、`PERIOD_CLOSED`、`CONFLICT`、`GL_CONFLICT`、`IDEMPOTENCY_CONFLICT`/`IDEMPOTENCY_*`；
  - 403 `FORBIDDEN`；401。
- 权限：新增 `inventory.transfer.read/write`、`inventory.stocktake.read/write`、`inventory.reservation.read/write`、`inventory.alert.read/write`；既有权限不变。
- `Idempotency-Key` 受保护路径新增：`/api/v1/inventory/transfers`、`/api/v1/inventory/stocktakes`、`/api/v1/inventory/stocktakes/:id/post`、`/api/v1/inventory/stocktakes/:id/cancel`、`/api/v1/inventory/reservations`、`/api/v1/inventory/reservations/:id/release`、`/api/v1/inventory/alert-rules`。
- 审计动作：`inventory.transfer.create`、`inventory.stocktake.create/post/cancel`、`inventory.reservation.create/release`、`inventory.alert_rule.save`（资源类型 `inventory_transfer`/`inventory_stocktake`/`inventory_reservation`/`inventory_alert_rule`）。
- 数据范围：新查询/创建按现有库存/销售组织范围规则过滤（`scope.FromActor`，org 通过仓库/订单 org 校验）；跨租户隔离沿用现有中间件与 tenant 过滤。

## 7. SDK/OpenAPI/前端

- OpenAPI 升至 `1.10.0`：新增上述 paths/schemas/错误码/权限说明；修正既有 `InventoryBalance` 增加 `avg_cost`、`InventoryTransaction.direction` 枚举加入 `adjust`。
- SDK `packages/sdk/src/inventory.ts`：新增类型（Transfer/TransferLine/CreateTransferInput、Stocktake/StocktakeLine/CreateStocktakeInput/PostStocktakeInput、Reservation/ReservationLine、AlertRule、StockAlert）与 API 方法（transfers list/get/create(idempotencyKey)、stocktakes list/get/create/post/cancel(idempotencyKey)、reservations list/get/create/release(idempotencyKey)、alertRules list/save(idempotencyKey)、alerts list）。
- 前端新增页面/路由/菜单（受对应 read 权限控制）：
  - `/inventory/transfers` 调拨列表/新建（源/目标仓库、日期、原因、物料行、备注，幂等键，成功后刷新）。
  - `/inventory/stocktakes` 盘点列表/新建（仓库/日期/备注）；详情抽屉展示快照行、录入实盘数量、提交盘点（幂等键）、取消盘点；状态/差异/凭证展示。
  - `/inventory/reservations` 预留列表/详情与“新建预留”（选择已审核/部分发货销售订单）、“释放”（幂等键）；状态/剩余量展示。
  - `/inventory/alerts` 预警页（预警列表 active/resolved 筛选 + 规则配置/保存）。
  - `OrderListView.vue` 发货弹窗：加载该订单 active 预留，计算可发数量时计入本方预留（`available + own_reserved`），避免误拦截；后端仍为权威校验。
  - `BalanceListView.vue`/`TransactionListView.vue` 方向标签支持 `adjust` 与展示新业务类型文本；`DefaultLayout.vue` 菜单与 `router/index.ts` 路由；`check-frontend.mjs` 断言。
- 前端 POST 操作沿用 `newIdempotencyKey`/`shouldRetainIdempotencyKey` 模式。

## 8. 测试

### 8.1 单元
- 平台：`stockfreeze.EnsureUnfrozen`（冻结/未冻结）、`stockalert.Evaluate`（低/高触发、去重、解决、重新触发、停用规则；可用 fake/单元或 SQL 逻辑测试）。
- 领域/服务：调拨输入校验/金额/成本计算、盘点差异/盘盈盘亏金额校验、预留数量/状态校验、预警规则校验；GL 映射/stocktake 过账辅助（如可单测）。
- 既有所有模块单测保持通过。

### 8.2 接口 `TestStage4D1`
专用脚本 `scripts/test/stage4d1-api.ps1`（DB `mlf_erp_stage4d1_test`，端口 18103，`test:api:stage4d1`）。覆盖：
1. 调拨：创建/列表/详情；源仓扣减/目标仓增加/加权平均/双向流水/无 GL；幂等重放与冲突。
2. 调拨校验/原子性：同仓/重复物料/跨组织/数量非法/原因缺失；库存不足（含预留保护）整体回滚无流水；成本期间关闭 `COST_PERIOD_CLOSED`；冻结仓库 `WAREHOUSE_FROZEN`。
3. 盘点生命周期：创建 counting 快照；冻结期间发货/收货/退货/调拨/成本调整/预留均 409 `WAREHOUSE_FROZEN`；提交盘盈+盘亏：余额/流水/状态/金额/凭证（借贷、科目 1405/6402、凭证类型/来源/备注）与库存-GL 对账一致；已提交不可重复提交/取消；无差异提交无凭证；取消盘点释放冻结无副作用。
4. 盘点校验/异常：仓库无余额 400；同仓重复 counting 409 `STOCKTAKE_IN_PROGRESS`；非法/重复/未知行 400；盘亏超过 available（含预留）409 `INSUFFICIENT_STOCK` 回滚并保持 counting；成本期间关闭 `COST_PERIOD_CLOSED`、GL 期间关闭 `PERIOD_CLOSED` 回滚可取消。
5. 预留主流程：预留订单 remaining → reserved/available 变化；其他订单发货被 `INSUFFICIENT_STOCK` 阻止；本方发货消耗预留（部分发货后 reserved 剩余、available 不重复扣减；最终 consumed）；订单行 `shipped_qty`/余额一致。
6. 预留释放：显式释放恢复 available；订单取消自动释放（订单 cancelled、预留 released、余额恢复）；重复释放 409；预留校验（草稿/已发货/未审核订单、重复 active、无可预留行、库存不足、冻结仓库）；列表/详情/权限。
7. 预警：规则保存（首次/更新/校验非法 min/max/负值/不存在仓库物料）；自动评估满足 low/high 生成 active 预警与 outbox；重复评估/库存变动不重复触发；条件恢复 resolved + outbox；再次越界新建 active/新事件；停用规则解决；库存变动（调拨/发货/收货/盘点/预留）自动触发；`GET /alerts` 过滤/字段；outbox 数据核对。
8. 并发与幂等：并发调拨同源库存超卖仅一笔成功、其余 409 且无负库存；并发创建盘点同仓仅一个 counting；关键 POST `Idempotency-Key` 同体回放/异体冲突、无重复单据/流水/凭证/Outbox。
9. 权限、数据范围、审计与列表/详情契约：`demo_dept` 新端点 403、列表/详情字段/分页/过滤、审计动作；清理恢复期间 open、取消遗留 counting 盘点/释放测试预留/无活动冻结。
10. 回归：既有 Stage 3B–4B2C 测试在干净库全部通过（预留/冻结/余额约束不破坏旧流程）。

### 8.3 干净库
`mlf_erp_stage4d1_clean`：迁移 35 + seed + demo + API :18098，`go test -tags=integration ./tests/api -run 'TestStage3|TestStage4'` 全链路通过；数据核对：迁移 35；调拨/盘点/预留/预警表状态与金额、库存余额 `available=on_hand-reserved` 违反 0、盘点凭证与库存估值/GL 对账、Outbox 事件、既有不变量（负库存/金额/重复 GL/期间 open 等）全部通过；报告记录本次数据。

## 9. 验收

- [ ] 调拨同组织原子执行、成本加权、流水完整、无 GL；跨组织/冻结/期间/库存不足正确拒绝。
- [ ] 盘点创建快照+冻结、提交差异调整/流水/盘盈盘亏凭证/对账一致、取消释放冻结；异常整体回滚。
- [ ] 订单预留减少 available 防超卖；发货消耗、取消/显式释放归还；无预留流程保持原行为；UI 发货不误拦截本方预留。
- [ ] 预警规则/自动评估/Outbox 事件/去重抑制/恢复再触发完整。
- [ ] SDK/OpenAPI 1.10.0/前端页面/路由/菜单/check-frontend 同步。
- [ ] 单元、专用接口测试两次、干净库 Stage 3B–4D1 与数据核对、静态检查全部通过。
- [ ] 最终规格/质量审核通过，用户审阅。

## 10. 已知限制

- 预留为显式创建（不对订单审批自动预留），以满足既有订单审批可在无库存时进行的语义；发货/取消自动消耗/释放。同订单仅一个 active 预留，预留按整单剩余量创建，不支持部分行预留或修改数量（释放后重建）。
- 盘点按仓库整体冻结期间的所有库存写操作（发货/收货/退货/调拨/成本调整/预留变更）；销售订单取消仅在需要释放预留时受冻结影响；盘点单据不支持部分行/动态盘点；快照后若余额异常变化提交返回 `STOCKTAKE_STALE`。
- 调拨首期仅同组织，不生成 GL（存货总账按组织汇总，内部仓库移动不改变组织存货总额）；跨组织调拨待后续。
- 预警仅写入 `erp.outbox_events` 并由 `GET /inventory/alerts` 查询，未实现投递 worker/通知 UI；阈值评估基于 `available`；Outbox 事件不做失败重试/消费确认。
- 成本期间/GL 期间锁继续使用既有 `costperiod`/GL 检查，不增加新的跨模块全局锁；盘点冻结与期间关闭并发窗口沿用现有约束。
- 成本期间快照 SQL 沿用 `direction in/out` 归集库存变动：调拨、盘盈（`in`）与盘亏（`out`）计入相应入库/出库金额，COGS 仅统计销售发货/销售退货（既有 SQL 不变）。
