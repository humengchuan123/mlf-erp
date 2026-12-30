# Stage 4D-2 批次 / 序列号 / 保质期与追溯设计

> 日期：2026-12-30
> 分支：`stage-4d2-batch-serial-shelf-life`（基于 `stage-4d1-inventory-operations`）
> 范围：批次主数据与库存批次余额、序列号全生命周期、保质期/FEFO/FIFO 分配、收货→发货→退货追溯、前端批次追溯页面、SDK/OpenAPI 1.11.0 与测试。
> 非本阶段：跨组织调拨/批次级调拨、批次级盘点调整、WMS、MRP、多计量单位、批次成本层（存货成本仍按物料移动平均）。

---

## 1. 目标

1. 在物料主数据上声明库存跟踪方式：`batch_managed`（批次管理）、`serial_managed`（序列号管理）、`shelf_life_days`（保质期天数，0 表示不要求有效期计算），默认全部关闭，保证既有物料与 Stage 3B–4D-1 流程完全兼容。
2. 采购收货记录批次（批次号、生产日期、到期日）与序列号（逐件），自动创建批次主数据与库存批次余额、序列号档案及事件。
3. 销售发货按批次自动执行 **FEFO（先到期先出，到期日升序，空到期日最后；同到期日按批次建立时间/ID FIFO）**；序列号物料支持显式指定序列号或按批次 FEFO/FIFO 自动选取可用在库序列号；发货响应返回批次分配明细与序列号列表。
4. 销售退货按原发货行的批次分配恢复对应批次库存与到期日，并恢复序列号为在库；采购退货从原收货批次扣减库存并回收序列号为已退供应商。
5. 提供库存批次余额查询、序列号查询与追溯查询（按批次或序列号），完整展示 收货→发货→销售退货/采购退货 时间线，满足路线图验收项“批次/序列号可从收货追溯到发货/退货”。
6. 冻结/期间锁/幂等/权限/审批（操作类审批载荷可携带批次与序列号）等既有约束保持有效；被跟踪物料的调拨与非零差异盘点明确拒绝（`TRACKED_MATERIAL_UNSUPPORTED`），避免批次余额与聚合余额分裂。

## 2. 非目标

- 批次/序列号级成本核算、批次成本层与批次级 GL（沿用 4C 物料移动平均成本与凭证）。
- 批次/序列号管理物料的调拨（4D-1 调拨）与盘盈盘亏（4D-1 盘点提交）——明确返回 409 `TRACKED_MATERIAL_UNSUPPORTED`；零差异盘点提交允许（不改数量）。
- 批次主数据手工增删改、批次封禁/解禁 API（`status` 预留 `active/blocked`，本阶段仅由收货自动建档创建 `active` 批次）。
- 序列号拆并/换货/维修、质保、GS1 条码解析、多级包装。
- 过期批次自动报废/预警/Outbox 事件（查询接口返回 `expired` 标记，排序/发货过滤支持过期控制）。
- 调拨/盘点支持批次分配、跨组织内部交易。

## 3. 数据模型（迁移 36）

### 3.1 物料跟踪字段

`erp.materials` 新增：

- `batch_managed boolean NOT NULL DEFAULT false`
- `serial_managed boolean NOT NULL DEFAULT false`
- `shelf_life_days integer NOT NULL DEFAULT 0`（`CHECK (shelf_life_days >= 0)`）

校验：`shelf_life_days > 0` 时必须 `batch_managed=true`；`batch_managed/serial_managed` 创建后不可修改（防止已有库存失去跟踪），`shelf_life_days` 可更新为非负整数且满足上述约束。既有数据默认 `false/false/0`。

### 3.2 批次与库存批次余额

`erp.inventory_batches`（物料级批次主数据）：

- `id uuid PK`, `tenant_id`, `material_id`, `batch_no text`, `production_date date NULL`, `expiry_date date NULL`, `status text DEFAULT 'active'`, `created_by`, `created_at`, `updated_at`。
- 唯一 `(tenant_id, id)`、`(tenant_id, material_id, batch_no)`；检查 `btrim(batch_no) <> ''`、`status IN ('active','blocked')`、`production_date/expiry_date` 均存在时 `expiry_date >= production_date`。
- 索引 `(tenant_id, material_id)`、`(tenant_id, expiry_date)`。

`erp.inventory_batch_balances`（仓库×物料×批次余额）：

- `tenant_id`, `org_id`, `warehouse_id`, `material_id`, `batch_id`, `on_hand numeric(19,6) DEFAULT 0 CHECK (on_hand >= 0)`, `updated_at`。
- 主键 `(tenant_id, warehouse_id, material_id, batch_id)`；FK `(tenant_id, batch_id)` -> `inventory_batches`；索引 `(tenant_id, material_id)`、`(tenant_id, batch_id)`。
- 不变量：对 `batch_managed` 物料，同一仓库/物料 `SUM(batch_balances.on_hand) = inventory_balances.on_hand`。

`erp.inventory_batch_transactions`（批次流水，追溯来源）：

- `id`, `tenant_id`, `org_id`, `warehouse_id`, `material_id`, `batch_id`, `batch_no`（快照）, `expiry_date`（快照，可空）；
- `direction in ('in','out')`；`biz_type in ('purchase_receipt','sales_shipment','sales_return','purchase_return')`；
- `biz_id`, `biz_code`, `biz_date date`；`line_id`（本业务行 ID：收货行/发货行/退货行）；`original_line_id`（原始收货行或发货行 ID，便于退货按原批次分摊与追溯）；
- `allocation_seq integer NOT NULL DEFAULT 0`（同一业务行内批次分配顺序；销售发货按 FEFO/FIFO 分配顺序写入，销售退货按此顺序恢复原批次）；
- `quantity numeric(19,6) > 0`, `occurred_at`（单据日期 12:00）, `created_by`, `created_at`。
- FK `(tenant_id, batch_id)` -> batches；索引 `(tenant_id, batch_id, occurred_at)`、`(tenant_id, line_id)`、`(tenant_id, original_line_id)`、`(tenant_id, biz_id)`。

### 3.3 序列号

`erp.inventory_serials`：

- `id`, `tenant_id`, `material_id`, `batch_id uuid NULL`（批次+序列号双管理时记录所属批次）, `serial_no text`, `status in ('in_stock','shipped','returned_to_supplier')`, `warehouse_id uuid NULL`（在库时所属仓，发出/退供应商后为 NULL）, `created_by`, `created_at`, `updated_at`。
- 唯一 `(tenant_id, id)`、`(tenant_id, material_id, serial_no)`；检查 `btrim(serial_no) <> ''`；FK `(tenant_id, batch_id)` -> batches；索引 `(tenant_id, material_id, status)`、`(tenant_id, warehouse_id, material_id, status)`、`(tenant_id, batch_id)`。

`erp.inventory_serial_events`（序列号生命周期流水）：

- `id`, `tenant_id`, `serial_id`, `serial_no`, `material_id`, `batch_id NULL`, `warehouse_id`, `event_type in ('purchase_receipt','sales_shipment','sales_return','purchase_return')`, `biz_id`, `biz_code`, `biz_date`, `line_id`, `original_line_id`, `serial_seq integer NOT NULL DEFAULT 0`（同一业务行内序列号顺序，用于列表/详情回放请求或选择顺序）, `occurred_at`, `created_by`, `created_at`。
- FK `(tenant_id, serial_id)` -> serials ON DELETE CASCADE；索引 `(tenant_id, serial_id, occurred_at)`、`(tenant_id, line_id)`、`(tenant_id, biz_id)`。

### 3.4 收货行扩展与权限

- `erp.purchase_receipt_lines` 新增 `batch_id uuid NULL`、`batch_no text NOT NULL DEFAULT ''`、`production_date date NULL`、`expiry_date date NULL`；索引 `(tenant_id, batch_id)`。
- 权限：新增 `inventory.batch.read`（查看批次、序列号、追溯）；迁移 36 为现有 admin 角色授权，`cmd/seed` 同步。查询端点受该权限保护；批次/序列号写入随采购/销售既有写权限与单据事务完成。
- Down：存在任一 `inventory_batches`/`inventory_batch_balances`/`inventory_batch_transactions`/`inventory_serials`/`inventory_serial_events` 数据时拒绝回滚；否则删除索引/列/表与权限并移除物料字段。
- 更新 `db/migrations/README.md`。

## 4. 平台助手 `internal/platform/lottrack`

- 共享错误：`ErrBatchInvalid`、`ErrBatchConflict`、`ErrBatchExpired`、`ErrSerialInvalid`、`ErrSerialExists`、`ErrSerialUnavailable`、`ErrInsufficientBatchStock`、`ErrTrackedMaterialUnsupported`。
- 纯函数：
  - `ResolveBatchDates(productionDate, expiryDate *time.Time, shelfLifeDays int) (*time.Time, *time.Time, error)`：规范化为 UTC 日期；提供生产日期+保质期天数且未提供到期日时计算 `production_date + shelf_life_days`；`expiry_date < production_date` 或需要保质期但无法计算时返回 `ErrBatchInvalid`。
  - `NormalizeSerials(values []string) ([]string, error)`：trim、拒绝空值、拒绝请求内重复，返回保序列表；空输入返回空列表。
  - `QuantityMatchesSerialCount(quantity decimal.Decimal, serialCount int) bool`：数量必须为非负整数且等于序列号数量。
- 错误映射：采购/销售/库存 HTTP handler 将 `BATCH_INVALID`/`SERIAL_INVALID` 映射 400，`BATCH_CONFLICT`/`BATCH_EXPIRED`/`SERIAL_EXISTS`/`SERIAL_UNAVAILABLE`/`INSUFFICIENT_BATCH_STOCK`/`TRACKED_MATERIAL_UNSUPPORTED` 映射 409。

## 5. 业务流

### 5.1 物料主数据

- `POST/PUT /masterdata/materials` 与列表/详情响应增加 `batch_managed`、`serial_managed`、`shelf_life_days`。
- 创建：`shelf_life_days < 0` 或 `shelf_life_days > 0 && !batch_managed` -> 400；存储标记。
- 更新：变更 `batch_managed` 或 `serial_managed` -> 400（不可变）；`shelf_life_days` 按创建规则校验；`materialRequest` 缺省字段保持 false/0，兼容既有测试。

### 5.2 采购收货

- `POST /purchase/orders/:id/receive` 行新增可选 `batch_no`、`production_date`、`expiry_date`、`serials`。
- 校验（与既有行/数量/冻结/期间检查同事务，失败整体回滚）：
  - 非批次管理物料提交 `batch_no`/日期 -> 400 `BATCH_INVALID`；批次管理物料 `batch_no` 为空 -> 400 `BATCH_INVALID`。
  - 非序列号管理物料提交 `serials` -> 400 `SERIAL_INVALID`；序列号管理物料 `serials` 必填且数量必须等于整数收货数量、无空值/重复 -> 否则 400 `SERIAL_INVALID`。
  - 批次日期按 `lottrack.ResolveBatchDates` 解析；按 `(tenant, material, batch_no)` 锁定已有批次：
    - 新批次：插入 `inventory_batches`（`production_date`/`expiry_date` 可空，满足规则），`status='active'`。
    - 已有批次：日期缺失时补全；已有值与新值冲突 -> 409 `BATCH_CONFLICT`；`status != 'active'` -> 409 `BATCH_CONFLICT`。
  - 序列号已存在 `(tenant, material, serial_no)` -> 409 `SERIAL_EXISTS`。
- 写库：
  - 收货行写入 `batch_id/batch_no/production_date/expiry_date`。
  - 既有聚合余额更新保持；批次管理物料：upsert `inventory_batch_balances` (`on_hand += qty`) 并写 `inventory_batch_transactions` `in purchase_receipt`（`line_id=original_line_id=收货行 ID`，批次号/到期日快照，`biz_date=receipt_date`，`occurred_at=receipt_date 12:00`）。
  - 序列号管理物料：逐序列号插入 `inventory_serials`（`in_stock`、所属仓、`batch_id` 可空）与 `inventory_serial_events` `purchase_receipt`（`line_id=original_line_id=收货行 ID`）。
  - 成功写入后照常评估库存预警；收货响应行返回新增字段 `batch_id/batch_no/production_date/expiry_date/serials`。

### 5.3 销售发货（FEFO/FIFO + 序列号）

- `POST /sales/orders/:id/ship` 行新增可选 `serials`；审批载荷携带 `serials`（`omitempty` 保持旧载荷不变）。
- 发货事务在既有订单/冻结/预留/成本期间/聚合余额锁之后：
  - 读取每条行物料跟踪标记。非序列号物料提交 `serials` -> 400 `SERIAL_INVALID`。
  - 序列号管理物料：
    - 数量必须为整数；显式 `serials` 数量必须等于发货数量 -> 否则 400 `SERIAL_INVALID`。
    - 显式序列号：按 `(tenant, material, serial_no)` 锁定查询，必须 `status='in_stock'`、`warehouse_id=发货仓`，否则 409 `SERIAL_UNAVAILABLE`；若批次管理，序列号所属批次必须未过期。
    - 未显式提供：按 `inventory_serials` `in_stock`、当前仓、物料筛选，按所属批次 `expiry_date ASC NULLS LAST, batch.created_at, batch.id, serial.created_at, serial.id` 排序（无批次按 `serial.created_at, id`）锁定并取前 `quantity` 条；不足 -> 409 `INSUFFICIENT_STOCK`。
    - 序列号所属批次（批次+序列号双管理）作为批次分配来源；批次管理但非序列号管理物料执行批次分配。
  - 批次分配（批次管理）：
    - 自动 FEFO/FIFO：锁定 `inventory_batch_balances JOIN inventory_batches` 中 `on_hand > 0` 且 `expiry_date IS NULL OR expiry_date >= shipment_date` 的行，按 `expiry_date ASC NULLS LAST, batch.created_at ASC, batch.id ASC` 消耗至发货数量；若可用（未过期）批次不足而总批次余额足够（仅剩过期批次）-> 409 `BATCH_EXPIRED`；不足且非过期原因 -> 409 `INSUFFICIENT_BATCH_STOCK`。
    - 序列号来源批次：按序列号所属批次聚合数量；批次余额不足 -> 409 `INSUFFICIENT_BATCH_STOCK`。
  - 每行写：
    - 聚合余额/预留消耗逻辑保持不变（`on_hand -= qty, reserved -= consume, available -= unreserved`）。
    - 批次分配：`inventory_batch_balances.on_hand -= qty`（守卫 `>= qty`）；写 `inventory_batch_transactions` `out sales_shipment`（`line_id=original_line_id=发货行 ID`）。
    - 序列号：更新为 `shipped`、`warehouse_id=NULL`（守卫状态与仓库）；写 `inventory_serial_events` `sales_shipment`（`line_id=original_line_id=发货行 ID`）。
  - 发货响应行新增 `batches:[{batch_id,batch_no,expiry_date,quantity}]` 与 `serials:[...]`（未跟踪时省略/为空）；发货单详情/列表加载相同分配与序列号。

### 5.4 销售退货

- `POST /sales/shipments/:id/returns` 行新增可选 `serials`；审批载荷携带 `serials`（`omitempty`）。
- 事务内在原发货行/数量/金额/成本校验与聚合余额回库时：
  - 非序列号物料提交 `serials` -> 400 `SERIAL_INVALID`；序列号管理物料 `serials` 必填且数量等于整数退货数量。
  - 序列号校验（锁定序列号）：必须 `status='shipped'`、物料匹配，且最近一次序列号事件为 `sales_shipment` 且 `line_id = 退货行.ShipmentLineID`；否则 409 `SERIAL_UNAVAILABLE`。通过后按序列号所属批次聚合。
  - 批次恢复（批次管理）：读取原发货行批次流水 `sales_shipment out`（按 `occurred_at, id`），减去该原发货行既有 `sales_return in` 已退数量得到各批次可退余量：
    - 序列号管理：按序列号所属批次聚合，必须不超过对应批次可退余量，否则 409 `SERIAL_UNAVAILABLE`。
    - 非序列号管理：按原分配顺序消耗可退余量，总和必须等于退货数量（否则 409 `SERIAL_UNAVAILABLE`/`INSUFFICIENT_BATCH_STOCK`）。
    - 更新 `inventory_batch_balances.on_hand += qty`；写 `inventory_batch_transactions` `in sales_return`（`line_id=退货行 ID`, `original_line_id=原发货行 ID`，保留原到期日快照）。
    - 序列号恢复为 `in_stock`、`warehouse_id=退货仓`；写 `inventory_serial_events` `sales_return`（`line_id=退货行 ID`, `original_line_id=原发货行 ID`）。
  - 退货响应行返回 `serials`（如有）。
- 审批执行路径复用同一仓储逻辑。

### 5.5 采购退货

- `POST /purchase/receipts/:id/returns` 行新增可选 `serials`；审批载荷携带 `serials`。
- 校验与写库：
  - 非序列号物料提交 `serials` -> 400 `SERIAL_INVALID`；序列号管理物料必填且数量等于整数退货数量。
  - 批次管理：读取原收货行批次（`purchase_receipt_lines.batch_id` 或原收货批次流水），锁定批次余额，检查 `on_hand >= qty`（否则 409 `INSUFFICIENT_BATCH_STOCK`），扣减并写 `inventory_batch_transactions` `out purchase_return`（`line_id=退货行 ID`, `original_line_id=原收货行 ID`）；过期批次允许退回供应商。
  - 序列号：必须 `status='in_stock'`、`warehouse_id=退货仓`、物料匹配，且最近事件为 `purchase_receipt` 且 `line_id = 原收货行 ID`；否则 409 `SERIAL_UNAVAILABLE`（或 `SERIAL_INVALID` 格式）。更新为 `returned_to_supplier`、`warehouse_id=NULL`，写 `inventory_serial_events` `purchase_return`。

### 5.6 调拨/盘点/成本调整与冻结

- 调拨：任一行为 `batch_managed` 或 `serial_managed` 物料时返回 409 `TRACKED_MATERIAL_UNSUPPORTED`（整单回滚）；普通物料行为不变。
- 盘点：创建快照照常包含全部物料（含跟踪物料）；提交时若任一跟踪物料行 `counted_qty != system_qty` 返回 409 `TRACKED_MATERIAL_UNSUPPORTED` 并整体回滚；零差异允许提交（不改数量、不写批次流水）；盘点冻结照常阻断收货/发货/退货。
- 成本调整只改聚合 `avg_cost`，不改变数量与批次，允许；冻结检查保持。
- 收货/发货/退货的冻结检查、成本期间锁、预留消耗、预警评估顺序与错误码保持 Stage 4D-1 行为；批次/序列号写入在同一事务提交/回滚，并先校验再写聚合余额，失败无任何单据/库存副作用。

## 6. 批次/序列号/追溯 API（inventory 模块，权限 `inventory.batch.read`）

### 6.1 `GET /api/v1/inventory/batches`

- 权限 `inventory.batch.read`。查询参数：`material_id`、`warehouse_id`、`keyword`（批次号/物料编码/名称/仓库名）、`expired`（true/false，可选）、`expiry_before`（YYYY-MM-DD，可选，过滤 `expiry_date IS NOT NULL AND expiry_date <= expiry_before`）、分页 `page/page_size`。
- 返回 `{items,total}`，每项：`batch_id`、`tenant_id`、`material_id`、`material_code`、`material_name`、`batch_no`、`production_date`（`YYYY-MM-DD` 或 `null`）、`expiry_date`（`YYYY-MM-DD` 或 `null`）、`status`、`warehouse_id`、`warehouse_name`、`on_hand`（6 位小数）、`expired`（`expiry_date < 当前 UTC 日期`）、`created_at`、`updated_at`；按 `expiry_date ASC NULLS LAST`、批次号、仓库排序；数据范围按仓库组织过滤。

### 6.2 `GET /api/v1/inventory/serials`

- 权限同上。查询参数：`material_id`、`warehouse_id`、`batch_id`、`status`（`in_stock/shipped/returned_to_supplier`）、`keyword`（序列号/物料编码/名称/批次号）、分页。
- 返回 `{items,total}`：`id`,`tenant_id`,`material_id`,`material_code`,`material_name`,`batch_id`（可为 null 字符串形式，返回 `""`? 统一用 `null` 或空串——采用 `*string` 序列化为 `null`）、`batch_no`（`*string`）、`serial_no`,`status`,`warehouse_id`（`*string`）、`warehouse_name`（空字符串）、`created_at`,`updated_at`；按 `serial_no` 排序；数据范围按物料组织过滤。

### 6.3 `GET /api/v1/inventory/traceability`

- 权限同上。查询参数：`batch_id` 或 `serial_no`（必须且只能提供一个，否则 400 `BAD_REQUEST`）；可选 `material_id`（仅用于 `serial_no` 查询消歧：序列号按物料唯一，未提供且多个物料存在相同序列号时返回 400 `BAD_REQUEST`）；不存在 404 `NOT_FOUND`。
- 返回：
  - `batch`: 批次信息（`batch_id`,`material_id`,`material_code`,`material_name`,`batch_no`,`production_date`,`expiry_date`,`status`,`created_at`）或 `null`；
  - `serial`: 序列号信息（`id`,`material_id`,`material_code`,`material_name`,`batch_id`,`batch_no`,`serial_no`,`status`,`warehouse_id`,`warehouse_name`,`created_at`,`updated_at`）或 `null`；
  - `movements`: 时间线数组，按 `occurred_at ASC, id ASC`：
    - 批次查询：来自 `inventory_batch_transactions`（收货入库、销售出库、销售退货入库、采购退货出库），字段 `source:"batch"`, `event_type`（`biz_type`）, `direction`（`in/out`）, `warehouse_id`,`warehouse_name`,`quantity`（6 位）,`batch_id`,`batch_no`,`expiry_date`（`YYYY-MM-DD` 或 null）,`serial_no:""` (省略? 统一空字符串),`biz_id`,`biz_code`,`biz_date`,`line_id`,`original_line_id`,`occurred_at`。
    - 序列号查询：来自 `inventory_serial_events`，`source:"serial"`，`quantity:"1.000000"`，`direction`：`purchase_receipt`/`sales_return` 为 `in`，`sales_shipment`/`purchase_return` 为 `out`；`batch_id/batch_no/expiry_date` 来自事件/批次；`serial_no` 为序列号；其余字段同上。
- 同一批次/序列号全部操作均来自已提交单据；未产生事件前不会出现。

## 7. SDK / OpenAPI / 前端

- OpenAPI 升至 **1.11.0**，追加 Stage 4D-2 说明；更新 `Material`/物料输入 schema（跟踪字段）、收货行/发货行/退货行输入与响应（批次字段、序列号、批次分配）；新增 `/inventory/batches`、`/inventory/serials`、`/inventory/traceability` paths 与 schemas；新增权限说明 `inventory.batch.read`；新增错误码 `BATCH_INVALID`/`BATCH_CONFLICT`/`BATCH_EXPIRED`/`SERIAL_INVALID`/`SERIAL_EXISTS`/`SERIAL_UNAVAILABLE`/`INSUFFICIENT_BATCH_STOCK`/`TRACKED_MATERIAL_UNSUPPORTED`。
- SDK：
  - `masterdata.ts`：`Material`/`MaterialInput` 增加 `batch_managed?`/`serial_managed?`/`shelf_life_days?`（Material 必填，Input 可选）。
  - `purchase.ts`：收货行输入增加 `batch_no?`/`production_date?`/`expiry_date?`/`serials?`；`PurchaseReceiptLine` 响应增加批次字段与 `serials?`；采购退货行输入增加 `serials?`。
  - `sales.ts`：发货行输入增加 `serials?`；`ShipmentLine` 响应增加 `batches?`/`serials?`；销售退货行输入增加 `serials?`。
  - `inventory.ts`：新增 `InventoryBatchBalance`、`InventorySerial`、`InventoryTraceMovement`、`InventoryTraceability` 类型与 `inventoryApi.batches(params)`、`serials(params)`、`traceability(params)`。
- 前端：
  - 新增 `/inventory/batches` 页面（批次与追溯，权限 `inventory.batch.read`）：批次库存列表（物料/仓库/关键字/是否过期筛选、分页）、序列号列表（物料/仓库/状态/关键字筛选、分页）、追溯查询（按批次或序列号查询，展示批次/序列号信息与时间线表格）。
  - 路由/菜单/`DefaultLayout.canSupplyChain` 增加 `inventory.batch.read` 与入口“批次追溯”。
  - 物料管理页（`MaterialListView.vue`）新建/编辑表单增加 `批次管理`/`序列号管理` 开关与 `保质期天数` 输入，并在表格/详情展示；编辑时跟踪标记按现有值展示。
  - 采购订单收货弹窗行增加可选的批次号/生产日期/到期日/序列号输入；销售发货弹窗行增加可选序列号输入；销售退货/采购退货弹窗行增加可选序列号输入（仅在跟踪物料使用时需要；普通物料保持原有行为，请求字段为空/省略）。
  - `check-frontend.mjs` 增加新页面/路由/菜单/SDK/OpenAPI/物料页/收货发货退货字段断言与 `package.json` `test:api:stage4d2`。

## 8. 测试

### 8.1 单元
- `internal/platform/lottrack`：日期计算/校验、序列号规范化、数量与序列号计数匹配。
- 既有全部单测保持通过；新增服务/仓储逻辑中的物料标记校验由接口测试覆盖。

### 8.2 接口 `TestStage4D2`
专用脚本 `scripts/test/stage4d2-api.ps1`（库 `mlf_erp_stage4d2_test`、端口 18104、`pnpm test:api:stage4d2`）：
1. 物料跟踪属性创建/更新/列表/详情；`shelf_life_days > 0` 必须批次管理、标记创建后不可变、负值拒绝；普通物料默认字段 `false/false/0` 且旧收货/发货流程不受影响。
2. 批次收货与查询：批次物料收货（显式到期日；生产日期+保质期自动计算到期日；已有批次补全/冲突 `BATCH_CONFLICT`）；重复批次同物料累计；批次余额与聚合 `on_hand` 一致；`GET /inventory/batches` 过滤（物料/仓库/关键字/过期/到期日前）与字段契约。
3. 批次 FEFO/FIFO 发货：多批次不同到期日（含空到期日）自动按 FEFO/FIFO 分配、跨批次分配金额/数量正确；响应返回 `batches` 分配；批次余额/流水/聚合余额一致；发货单详情/列表加载分配；过期批次不自动发货，仅剩过期库存时 409 `BATCH_EXPIRED`。
4. 序列号收货/发货/销售退货/采购退货：序列号物料收货（自动创建 `in_stock` 序列号、重复 `SERIAL_EXISTS`、数量不匹配 `SERIAL_INVALID`）；自动 FEFO/FIFO 选取序列号发货与显式序列号发货；不可用/错误仓序列号 409 `SERIAL_UNAVAILABLE`；销售退货恢复在库与仓/批次、重复序列号/未发货序列号拒绝；采购退货标记 `returned_to_supplier`；序列号列表过滤与字段。
5. 销售退货批次恢复（非序列号）：跨批次发货后部分/全部退货按原发货分配恢复对应批次与到期日、多批次退完不超退；采购退货扣减原收货批次并记录流水；批次余额与聚合余额始终一致。
6. 追踪：按批次查询 `GET /inventory/traceability` 完整包含收货→发货→销售退货/采购退货事件与单号/日期/仓库/数量/批次/到期日；按 `serial_no` 查询完整事件时间线（含批次信息）；仅 `batch_id`/`serial_no` 二选一校验（400/404）；数据范围/权限（`demo_dept` 403、匿名 401）。
7. 跟踪物料不支持操作：调拨跟踪物料 409 `TRACKED_MATERIAL_UNSUPPORTED` 且无副作用；盘点提交跟踪物料有差异时 409 `TRACKED_MATERIAL_UNSUPPORTED` 回滚并保持 counting，零差异提交允许（无批次流水）；成本调整允许；普通物料调拨/盘点旧行为保持。
8. 冻结/期间/并发/幂等回归：盘点冻结时批次收货/发货/退货 409 `WAREHOUSE_FROZEN`；成本期间关闭 409 `COST_PERIOD_CLOSED`；并发发货同一批次/序列号不会超卖（恰一成功，余额/批次/序列号不超发）；发货/收货幂等重放不重复创建批次/流水/序列号事件；审批载荷单元测试验证 `batch_no`/`production_date`/`expiry_date`/`serials` 在 `purchase_receipt`、`sales_shipment`、`sales_return`、`purchase_return` 审批意图中的序列化/反序列化保留（并保持旧载荷字段 `omitempty` 兼容），仓储执行路径与 legacy 共用。
9. 清理：确保无未关闭盘点/期间 open、无测试残留影响（无活动冻结）。

### 8.3 干净库
`mlf_erp_stage4d2_clean`：迁移 1..36 + seed + demo，API 端口 18098，`go test -tags=integration ./tests/api -run 'TestStage3|TestStage4'` 全链路通过（Stage 3B–4D-2 共 21 个顶层测试）；数据核对：迁移版本 36、余额不变量、跟踪物料 `SUM(batch_balances.on_hand)=inventory_balances.on_hand`、批次余额/流水/序列号事件/状态一致性、过期批次与追溯数据、批次/序列号与聚合流水数量金额一致、既有负库存/凭证/期间/Outbox 不变量全部通过；报告记录测试与核对数据。

## 9. 验收

- [ ] 批次/序列号主数据与跟踪标记、收货自动创建批次/序列号、库存批次余额与流水。
- [ ] FEFO/FIFO 自动分配与过期批次控制；序列号显式/自动分配。
- [ ] 销售退货恢复原批次与序列号；采购退货扣减原批次与序列号。
- [ ] `GET /inventory/batches`、`/inventory/serials`、`/inventory/traceability` 完整追溯收货→发货→退货。
- [ ] 跟踪物料调拨/非零盘点明确拒绝；普通物料旧行为不变；冻结/期间/幂等/并发正确。
- [ ] SDK/OpenAPI 1.11.0/前端批次追溯页与物料/收货/发货/退货表单/`check-frontend` 同步。
- [ ] 单元、专用接口测试两次、干净库 Stage 3B–4D-2、数据核对、静态检查、最终规格/质量复审通过。
