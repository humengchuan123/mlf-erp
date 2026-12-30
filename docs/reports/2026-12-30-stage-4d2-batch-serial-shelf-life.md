# Stage 4D-2 报告：批次 / 序列号 / 保质期与追溯

> 日期：2026-12-30
> 分支：`stage-4d2-batch-serial-shelf-life`（基于 `stage-4d1-inventory-operations`）
> 设计：`docs/superpowers/specs/2026-12-30-stage-4d2-batch-serial-shelf-life-design.md`
> 计划：`docs/superpowers/plans/2026-12-30-stage-4d2-batch-serial-shelf-life.md`
> 状态：实现、单元测试、专用库接口测试（连续两次）、干净库 Stage 3B–4D2 全链路（21 个顶层测试）与数据核对、静态检查完成；首轮复审问题已全部修复，二次复审（HEAD `ee39dc4`）规格复审 **SPEC COMPLIANT**、质量复审 **APPROVED**（详见 §6）。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 36：物料增加 `batch_managed` / `serial_managed` / `shelf_life_days`；新增批次主数据 `inventory_batches`、仓库×物料×批次余额 `inventory_batch_balances`、批次流水 `inventory_batch_transactions`、序列号档案 `inventory_serials`、序列号事件 `inventory_serial_events`；`purchase_receipt_lines` 增加 `batch_id/batch_no/production_date/expiry_date`；新增权限 `inventory.batch.read`（迁移授予 admin，`cmd/seed` 同步）。Down 在存在任一新的批次/序列号数据时拒绝。
- 平台助手 `internal/platform/lottrack`：共享错误与 `MapError` HTTP 映射；`ResolveBatchDates`（UTC 日期归一、生产日期+保质期计算到期日、范围校验）、`NormalizeSerials`（trim、拒绝空值/重复、保序）、`QuantityMatchesSerialCount` / `IsIntegerQuantity`。
- 物料主数据：创建/更新/列表/详情支持跟踪属性；`shelf_life_days < 0` 或 `> 0` 且非批次管理返回 400；`batch_managed`/`serial_managed` 创建后不可变（修改 400）；旧物料默认 `false/false/0`。
- 采购收货：行可选 `batch_no/production_date/expiry_date/serials`；批次自动建档/日期补全/冲突检测（新建批次使用 `INSERT ... ON CONFLICT DO NOTHING` + 重新锁定，保证并发首次同批次收货均成功而不中止事务）；序列号必填且数量须等于整数收货数量；同一事务写批次余额/入库流水与序列号档案/收货事件；响应行返回批次字段与 `serials`（按请求顺序写 `serial_seq`）；列表同样按 `serial_seq` 加载。
- 销售发货：自动 FEFO（`expiry_date ASC NULLS LAST, batch.created_at, batch.id`，同到期日 FIFO）、过期批次不自动发货（仅剩过期覆盖数量返回 409 `BATCH_EXPIRED`）；序列号显式指定（按序列号字典序加锁避免死锁、响应保持请求顺序）或按批次 FEFO 自动选取；同一发货单多行同物料时在计划中结转已选序列号与已分配批次数量，避免重复分配；写批次扣减/出库流水（含 `allocation_seq`）与序列号 `shipped`/出库事件（含 `serial_seq`）；响应行返回 `batches` 分配与 `serials`；发货单列表/详情按序号加载分配。保留预留消耗、成本、发票、GL 既有逻辑。
- 销售退货：按原发货行批次流水 `allocation_seq` 顺序及原到期日快照扣除既有退货后恢复原批次；序列号必须 `shipped` 且最近事件为原发货行 `sales_shipment`；恢复 `in_stock` 与本仓并写 `sales_return` 批次流水/序列号事件（含 `serial_seq`）。
- 采购退货：按原收货行批次扣减（守卫 `on_hand >= qty`，不足 409 `INSUFFICIENT_BATCH_STOCK`，过期批次允许退回）；序列号必须在本仓且在库、最近事件为原收货行 `purchase_receipt`，置 `returned_to_supplier`；写 `purchase_return` 批次流水/序列号事件。
- 调拨/盘点守卫：跟踪物料调拨返回 409 `TRACKED_MATERIAL_UNSUPPORTED` 并整单回滚；盘点提交跟踪物料差异非零返回 409 `TRACKED_MATERIAL_UNSUPPORTED` 且保持 `counting`，零差异提交允许且不写批次流水；成本调整允许，仅更新 `avg_cost`。
- 只读 API（权限 `inventory.batch.read`）：`GET /inventory/batches`、`GET /inventory/serials`、`GET /inventory/traceability?batch_id=|serial_no=`，覆盖批次库存过滤/排序/过期标记、序列号状态过滤、批次/序列号时间线（收货/发货/销售退货/采购退货）与数据范围过滤。
- 审批与幂等：采购收货、销售发货、销售退货、采购退货审批载荷增加批次/序列号字段（`omitempty` 兼容旧载荷）并在执行时复用同一仓储事务；`Idempotency-Key` 重放不重复创建批次/流水/事件。
- SDK / OpenAPI 1.11.0 / 前端：SDK 物料/收货/发货/退货/库存类型与方法；OpenAPI 路径、schema、错误码与版本；前端新增 `/inventory/batches`“批次与追溯”页，物料页跟踪字段，采购收货/销售发货/采购退货/销售退货弹窗批次/序列号输入；`check-frontend.mjs` 与 `package.json` 同步。
- 测试：`internal/platform/lottrack`、approval payload 单测、inventory batch service 单测；`tests/api/stage4d2_test.go`（8 个顶层子测试）、`scripts/test/stage4d2-api.ps1`（库 `mlf_erp_stage4d2_test`、端口 18104、`pnpm test:api:stage4d2`）。

### 1.2 非目标

- 批次/序列号级成本层、批次级 GL（存货成本继续按物料移动平均）。
- 跟踪物料调拨/盘点分配批次（明确返回 409 `TRACKED_MATERIAL_UNSUPPORTED`）；跨组织调拨与内部交易。
- 批次主数据手工增删改/封禁 API；过期批次自动报废、预警与 Outbox 事件（仅查询 `expired` 与发货排除）。
- 序列号拆并/换货/维修/质保、GS1 解析、多级包装；WMS/MRP。
- 不改变既有 Stage 3B–4D-1 流程与普通未跟踪物料默认行为。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计与实现计划 | `4b69de6` |
| 迁移 36、`cmd/seed` 权限、迁移 README | `f3e3d56` |
| `internal/platform/lottrack` 与单测 | `ff56413` |
| 物料跟踪字段后端 | `ea4af09` |
| 采购收货批次/序列号、审批载荷、HTTP 映射与加载 | `c61ed1f` |
| 销售发货 FEFO/FIFO/序列号分配与加载 | `8d8e6b1` |
| 销售退货批次/序列号恢复 | `24a8202` |
| 销售退货先锁聚合余额再锁批次/序列号（锁顺序对齐） | `50169fd` |
| 采购退货批次扣减/序列号退回 | `c8a0eb1` |
| 库存批次/序列号/追溯只读 API、服务、仓储与装配 | `53cab68` |
| 跟踪物料调拨/非零盘点拦截与错误映射 | `c7609de` |
| SDK / OpenAPI 1.11.0 / 前端批次追溯页与表单 / check-frontend | `3b6997d` |
| 接口测试、脚本、`package.json` | `2d42aed` |
| 模块 README、根 README、路线图同步 | `846dbf5` |
| 复审修复：迁移 Down 顺序、并发同批次收货重试、发货多行同物料计划、序列号/分配顺序持久化、序列号追溯按物料消歧、测试补强 | `ee39dc4` |

---

## 2. 数据模型与迁移 36

- `erp.materials`：`batch_managed boolean NOT NULL DEFAULT false`、`serial_managed boolean NOT NULL DEFAULT false`、`shelf_life_days integer NOT NULL DEFAULT 0 CHECK (shelf_life_days >= 0)`。
- `erp.inventory_batches`：`UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, material_id, batch_no)`；`status IN ('active','blocked')`；日期检查 `production_date IS NULL OR expiry_date IS NULL OR expiry_date >= production_date`；索引 `(tenant_id, material_id)`、`(tenant_id, expiry_date)`。
- `erp.inventory_batch_balances`：主键 `(tenant_id, warehouse_id, material_id, batch_id)`；`on_hand numeric(19,6) >= 0`；FK 指向批次。
- `erp.inventory_batch_transactions`：`direction IN ('in','out')`、`biz_type IN ('purchase_receipt','sales_shipment','sales_return','purchase_return')`、`quantity > 0`；记录 `line_id`、`original_line_id`、`allocation_seq`（同一业务行批次分配顺序，销售发货按 FEFO/FIFO 顺序写入、销售退货按此顺序恢复原批次）、批次号/到期日快照、`biz_*`、`occurred_at`；批次/行/业务/原行索引。
- `erp.inventory_serials`：`UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, material_id, serial_no)`；`status IN ('in_stock','shipped','returned_to_supplier')`；`batch_id` 可空 FK，`warehouse_id` 可空；物料/仓库/批次索引。
- `erp.inventory_serial_events`：FK 序列号 `ON DELETE CASCADE`；四类 `event_type`；记录 `line_id`/`original_line_id`/`serial_seq`（同一业务行序列号顺序，列表/详情按此回放请求或选择顺序）/`warehouse_id`/`batch_id` 快照。
- `erp.purchase_receipt_lines`：`batch_id`（FK）、`batch_no NOT NULL DEFAULT ''`、`production_date`、`expiry_date`。
- 权限 `inventory.batch.read`（模块 `inventory`），迁移为现有 `admin` 角色授权；`cmd/seed/main.go` 与 `db/migrations/README.md` 已同步。
- Down 在任一 `inventory_batches` / `inventory_batch_balances` / `inventory_batch_transactions` / `inventory_serials` / `inventory_serial_events` 有数据时抛出异常拒绝回滚；否则按依赖顺序删除表、收货行批次列/FK、权限与物料字段。

---

## 3. 流程与实现细节

### 3.1 平台助手与错误映射

- 共享错误：`ErrBatchInvalid`、`ErrBatchConflict`、`ErrBatchExpired`、`ErrSerialInvalid`、`ErrSerialExists`、`ErrSerialUnavailable`、`ErrInsufficientBatchStock`、`ErrTrackedMaterialUnsupported`。
- `MapError` 统一映射：400 `BATCH_INVALID`/`SERIAL_INVALID`；409 `BATCH_CONFLICT`/`BATCH_EXPIRED`/`SERIAL_EXISTS`/`SERIAL_UNAVAILABLE`/`INSUFFICIENT_BATCH_STOCK`/`TRACKED_MATERIAL_UNSUPPORTED`。采购/销售/库存 HTTP handler 均在原有错误分支前处理。
- `ResolveBatchDates`：规范化 UTC 日期；`shelf_life_days < 0` 拒绝；生产日期+保质期且无到期日时 `AddDate(0,0,days)`；保质期物料无到期日或到期日早于生产日期返回 `ErrBatchInvalid`。
- `NormalizeSerials`：trim、空值/重复返回 `ErrSerialInvalid`、保留首次出现顺序；`QuantityMatchesSerialCount` 要求数量非负整数且等于序列号个数。
- 所有批次/序列号写操作均在业务单据原事务内完成；失败整体回滚，无库存/单据/批次/序列号副作用（含幂等/审批执行路径）。

### 3.2 采购收货（`purchase/infra/postgres/receipt_lottrack.go` + `order_repository.go`）

- 在订单/行/冻结/期间校验后，按物料排序稳定处理；读取物料跟踪标记，先校验后写。
- 批次管理：必须 `batch_no`；`ResolveBatchDates` 计算/校验；按 `(material_id, batch_no)` 排序锁定/创建批次：已有批次缺失日期补全、已有日期不同/状态非 `active` 返回 409 `BATCH_CONFLICT`；同一收货单内同批次多行合并日期并统一回填。非批次管理提交批次或日期返回 400 `BATCH_INVALID`。
- 序列号：非序列号管理提交 `serials` 返回 400 `SERIAL_INVALID`；序列号管理必填、规范化且数量须匹配整数数量；写入 `inventory_serials`（`in_stock`、当前仓、批次可空）并在唯一冲突时返回 409 `SERIAL_EXISTS`；写 `purchase_receipt` 事件。
- 批次管理写 `inventory_batch_balances` upsert 与 `inventory_batch_transactions`（`in/purchase_receipt`、`line_id=original_line_id=收货行`、批次号/到期日快照、`occurred_at` 为收货日期 12:00）。
- 响应行新增 `batch_id`、`batch_no`、`production_date`（可空）、`expiry_date`（可空）、`serials`（`omitempty`）；`loadReceiptLines` 读取批次字段并从收货事件加载序列号（保持顺序）。审批载荷 `receiptApprovalLine` 增加 `batch_no`/`production_date`/`expiry_date`/`serials`（`omitempty`），`decodeReceiptApprovalPayload` 解析回 `ReceiveLineInput`。

### 3.3 销售发货（`sales/infra/postgres/ship_lottrack.go` + `repository.go`）

- 锁定订单/行、预留、聚合余额后准备分配：读取物料跟踪标记；非序列号管理提交 `serials` 400 `SERIAL_INVALID`；序列号管理数量须为整数且显式序列号数量匹配。
- 显式序列号：按 `(tenant, material, serial_no)` `FOR UPDATE`，校验 `in_stock`、当前仓，批次管理时批次非空且未过期（过期返回 409 `BATCH_EXPIRED`），否则 409 `SERIAL_UNAVAILABLE`。
- 自动序列号：`in_stock` 当前仓且所属批次未过期，按 `expiry_date ASC NULLS LAST, batch.created_at, batch.id, serial.created_at, serial.id` 排序 `LIMIT` 锁定，不足时若有足够过期批次则 409 `BATCH_EXPIRED`，否则 409 `INSUFFICIENT_STOCK`。
- 批次分配：序列号+批次双管理按所选序列号批次计数并锁定批次余额校验；仅批次管理按 FEFO/FIFO 查询 `on_hand > 0` 且未过期批次并扣减；仅剩过期覆盖数量返回 409 `BATCH_EXPIRED`，否则不足 409 `INSUFFICIENT_BATCH_STOCK`。
- 在既有聚合余额/预留/成本/发票/GL 流程的同一循环内，扣减批次余额、写 `out/sales_shipment` 批次流水（`line_id=original_line_id=发货行`）、更新序列号为 `shipped` 且清空仓库并写 `sales_shipment` 事件；失败整体回滚。
- 响应行新增 `batches:[{batch_id,batch_no,expiry_date,quantity}]`（`omitempty`）与 `serials`（`omitempty`）；发货单列表/详情通过批次流水与序列号事件加载分配/序列号。审批载荷行增加 `serials`（`omitempty`）。

### 3.4 销售退货（`sales/infra/postgres/return_lottrack.go` + `return_repository.go`）

- 事务顺序：锁定发货单/行 → 构建退货行 → 期间/冻结检查 → 按物料排序锁定聚合库存余额 → 读取物料跟踪标记并准备批次/序列号计划（锁定序列号/校验/计算可退批次余量）→ 校验/准备通过后才写入退货单/行与 `returned_qty` → 应用聚合余额、批次恢复、序列号恢复与库存流水/贷项/凭证。
- 序列号：非序列号管理提交序列号 400 `SERIAL_INVALID`；序列号管理必填、数量匹配整数退货数量；锁定序列号校验 `status='shipped'`、最近事件（按 `created_at DESC, occurred_at DESC, id DESC`）为 `sales_shipment` 且 `line_id=原发货行`；否则 409 `SERIAL_UNAVAILABLE`。
- 批次恢复：读取原发货行 `sales_shipment out` 流水（按批次 FEFO/建立顺序）与既有 `sales_return in` 数量，得到每批次可退余量；序列号路径按所属批次汇总并校验不超过余量；非序列号路径按原分配顺序消耗余量，余量不足返回 409 `INSUFFICIENT_BATCH_STOCK`。恢复批次余额（upsert `on_hand += qty`）并写 `in/sales_return` 流水（`line_id=退货行`、`original_line_id=原发货行`，保留到期日快照）。
- 序列号恢复：更新为 `in_stock`、`warehouse_id=退货仓`（守卫 `status='shipped'`），写 `sales_return` 事件（`line_id=退货行`、`original_line_id=原发货行`）；响应行返回 `serials`（加载器按事件读取）。
- 审批载荷行增加 `serials`（`omitempty`），执行复用同一 Create 仓储路径。

### 3.5 采购退货（`purchase/infra/postgres/purchase_return_lottrack.go` + `return_repository.go`）

- 事务顺序与销售退货一致：锁定收货单/行 → 构建退货行 → 期间/冻结 → 锁定聚合库存余额 → 跟踪校验/批次余额锁定 → 写退货单/行与 `returned_qty` → 应用聚合/批次/序列号/凭证/贷项。
- 序列号：非序列号管理提交序列号 400 `SERIAL_INVALID`；序列号管理必填且数量匹配整数退货数量；锁定序列号校验 `in_stock`、当前仓、最近事件为 `purchase_receipt` 且 `line_id=原收货行`；双管理时校验序列号批次等于原收货行批次；否则 409 `SERIAL_UNAVAILABLE`。
- 批次：取原收货行 `batch_id/batch_no/expiry_date`，`FOR UPDATE` 锁定批次余额并校验 `on_hand >= qty`（否则 409 `INSUFFICIENT_BATCH_STOCK`，大小写/日期按原收货快照；过期批次允许退回）；应用时扣减批次余额并写 `out/purchase_return` 流水（`line_id=退货行`、`original_line_id=原收货行`）。
- 序列号置 `returned_to_supplier`、清空仓库并写 `purchase_return` 事件；响应行返回 `serials`。
- 审批载荷行增加 `serials`（`omitempty`）。

### 3.6 跟踪物料守卫与既有流程

- 调拨：加载物料跟踪标记，任一 `batch_managed`/`serial_managed` 物料返回 409 `TRACKED_MATERIAL_UNSUPPORTED`，发生在任何余额锁/写入前，整单回滚；普通物料调拨行为不变。
- 盘点：创建快照仍包含所有余额行；提交时对 `counted_qty != system_qty` 的行检查跟踪标记，命中返回 409 `TRACKED_MATERIAL_UNSUPPORTED`（事务回滚，盘点保持 `counting`）；零差异提交正常过账且不变更余额、不写批次流水。
- 成本调整仅修改 `avg_cost`，允许跟踪物料；冻结/期间锁继续生效。
- 所有既有聚合库存余额与库存流水逻辑保留，跟踪物料同仓批次余额合计与聚合 `on_hand` 保持一致（接口测试与干净库数据核对验证）。

### 3.7 只读 API 与数据范围

- `GET /inventory/batches`：`inventory.batch.read`；查询参数 `material_id/warehouse_id/keyword/expired/expiry_before/page/page_size`；`expired` 以当前 UTC 日期计算；`expiry_before` 为 `expiry_date <= date`；按 `expiry_date ASC NULLS LAST, batch_no, warehouse code, batch id` 排序；`on_hand` 6 位字符串；日期 `YYYY-MM-DD` 或 `null`；数据范围按仓库组织过滤。
- `GET /inventory/serials`：`inventory.batch.read`；参数 `material_id/warehouse_id/batch_id/status/keyword/page/page_size`；`status` 仅允许 `in_stock/shipped/returned_to_supplier`（或空）；按 `serial_no` 排序；`batch_id/batch_no/warehouse_id` 为可空字段；数据范围按物料组织过滤。
- `GET /inventory/traceability`：`inventory.batch.read`；`batch_id`/`serial_no` 必须且只能提供一个（否则 400 `BAD_REQUEST`，非法 UUID 400，不存在 404 `NOT_FOUND`）；`serial_no` 查询支持可选 `material_id` 消歧（序列号按物料唯一；未提供且多个物料命中同一序列号时返回 400 `BAD_REQUEST`，前端从序列号列表点击追溯时自动携带 `material_id`）；返回 `batch`/`serial` 信息与 `movements`（按 `occurred_at ASC, id ASC`）；批次事件来自批次流水（`source=batch`），序列号事件来自序列号事件（`source=serial`，数量 `1.000000`，方向由事件类型推导）；数据范围按物料组织过滤。
- 查询 handler 对非法筛选/状态返回 400 `BAD_REQUEST`；列表/追溯均只在已提交单据事务后可见。

---

## 4. 测试结果

### 4.1 静态检查

- `gofmt -l ./cmd ./internal ./db ./tests`：无输出。
- `go vet ./...`：通过。
- `go test ./... -count=1`：通过（最终复跑见 §9 回填）。
- OpenAPI YAML 使用 `goccy/go-yaml` 解析成功，`info.version = 1.11.0`。
- `pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`：通过。

### 4.2 专用库接口测试（`pnpm test:api:stage4d2`，库 `mlf_erp_stage4d2_test`，端口 18104）

`TestStage4D2` 8 个顶层子测试，覆盖设计 §8.2：

1. `material_tracking_flags_validation_and_legacy_flow`
2. `batch_receipt_dates_balances_and_queries`
3. `batch_FEFO_shipment_FIFO_ties_and_expired_guard`
4. `serial_lifecycle_shipment_returns_trace_and_serial-only_flow`
5. `batch_sales_return_and_purchase_return_restoration`
6. `traceability_validation_permissions_and_auth`
7. `tracked_material_transfer_stocktake_guards_and_cost_adjustment`
8. `freeze_period_concurrency_and_idempotency_regression`

连续两次结果（最终验证，HEAD `ee39dc4` 之后）：

- 第 1 次：`TestStage4D2` `PASS`（`11.41s`），包 `ok`（`11.474s`）。
- 第 2 次：`TestStage4D2` `PASS`（`11.37s`），包 `ok`（`11.442s`）。
- 子测试（第 2 次）：物料跟踪字段校验与旧流程 `0.65s`；批次收货日期/余额/查询 `1.28s`；FEFO/FIFO（含空到期日与过期拦截）`1.15s`；序列号全生命周期/追溯/仅序列号与多行同物料 `2.97s`；批次销售退货恢复与采购退货扣减 `1.01s`；追溯校验/权限 `0.44s`；跟踪物料调拨/盘点拦截与成本调整 `0.81s`；冻结/期间/并发/幂等 `2.78s`。

### 4.3 干净库回归（`mlf_erp_stage4d2_clean`，端口 18098）

- 重建数据库 → `go run ./cmd/migrate -direction up`（迁移 36）→ `seed` → `demo` → 启动 API。
- `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v`：**21 个顶层测试全部通过**，包总用时 `93.371s`；`TestStage4D2` 用时 `10.86s`（最终验证在修复提交 `ee39dc4` 后重跑）。
- 通过列表：`TestStage3B`、`TestStage3BAnonymous`、`TestStage3C`、`TestStage3D`、`TestStage3E`、`TestStage3F`、`TestStage3G`、`TestStage3H`、`TestStage3I`、`TestStage3J`、`TestStage3K`、`TestStage4A`、`TestStage4B2A`、`TestStage4B2B`、`TestStage4B`、`TestStage4B2C`、`TestStage4C2`、`TestStage4C2B`、`TestStage4C`、`TestStage4D1`、`TestStage4D2`。

### 4.4 干净库数据核对

| 核对项 | 结果 |
|---|---|
| `schema_migrations` 版本 / dirty | `36` / `f` |
| 库存余额负值（`on_hand/reserved/available/avg_cost < 0`） | 0 |
| `available = on_hand - reserved` 违反 | 0 |
| 批次余额 `on_hand < 0` | 0 |
| 跟踪物料同仓 `SUM(batch_balances.on_hand) = inventory_balances.on_hand` 差异 | 0 |
| 批次余额与批次流水净额（`in - out`）差异 | 0 |
| 序列号在库数量与聚合 `on_hand`（序列号管理物料）差异 | 0 |
| 序列号状态与最近事件/仓库一致性差异 | 0 |
| 批次流水/序列号事件孤儿引用 | 0 / 0 |
| 重复序列号（tenant+material+serial_no） | 0 |
| 收货行批次字段/批次落库一致性差异 | 0 |
| 收货行数量与批次入库流水合计差异 | 0 |
| 收货行数量与序列号收货事件数量差异 | 0 |
| GL 凭证借贷不平衡数 | 0 |
| 当前成本期间 / GL 期间状态 | `2026-12` open / `2026-12` open |
| 遗留 `counting` 盘点数 | 0 |
| `inventory.batch.read` 权限 / admin 授权 | 1 / 1 |
| 批次流水按类型（收货入库 36 / 销售出库 21 / 销售退货入库 4 / 采购退货出库 2） | 63 条 |
| 序列号事件按类型（收货 17 / 发货 9 / 销售退货 3 / 采购退货 2） | 31 条 |
| 表计数（批次 33 / 批次余额 33 / 序列号 17 / Outbox 事件 12） | 与业务流一致 |

补充验证：在有数据的数据库执行 `migrate down -steps 1` 被 Down 守卫拒绝（退出码 1）；在空库（`mlf_erp_stage4d2_migtest`）执行 up → down 回到版本 35 且新表/列全部删除 → up 回到版本 36 成功。

---

## 5. 已知限制

- 批次仅支持物料级批次与仓库级批次余额，不提供批次成本层/批次级 GL；存货成本继续按物料移动平均。
- 跟踪物料不支持调拨与有差异盘点（明确 409 `TRACKED_MATERIAL_UNSUPPORTED`）；零差异盘点允许。跨组织调拨/内部交易仍不支持。
- 批次状态 `blocked` 仅预留；无手工批次 CRUD/封禁 API，批次仅由采购收货自动建档；过期批次不自动报废/预警/写 Outbox，仅查询标记 `expired` 且发货自动排除。
- 序列号不支持拆并、换货、维修、质保、GS1 解析、多级包装；追溯时间线按 `occurred_at ASC, id ASC` 排序，同一单据日期 12:00 的多条事件顺序由事件 ID 决定（业务单据号/行 ID 保留在事件字段中）；批次/序列号在业务行内的顺序分别由 `allocation_seq`/`serial_seq` 持久化，仅用于列表/详情与退货恢复。
- 序列号按 `(tenant, material, serial_no)` 唯一；不同物料可共用同一 `serial_no`，此时按 `serial_no` 追溯必须提供 `material_id`，否则返回 400 `BAD_REQUEST`；前端从序列号列表点击追溯会自动携带 `material_id`。
- 审批流程集成通过校验载荷序列化/反序列化与 legacy 路径覆盖，未新增端到端审批流界面场景；执行复用同一仓储逻辑。

---

## 6. 复审结论

### 6.1 首轮复审发现与修复（提交 `ee39dc4`）

**规格复审（首轮 SPEC NOT COMPLIANT）：**

- 迁移 36 Down 先删除 `inventory_batches` 后删除 `purchase_receipt_lines` FK，空库回滚也会失败 → 调整为先删除收货行 FK/批次列再删除批次表，并验证空库 up/down/up 与有数据拒绝回滚。
- 销售发货多行同物料时，各行计划基于未变更的当前库存，第二行会重复选序列号/重复分配批次 → 在 `prepareShipmentLots` 中跨行维护已计划序列号与各物料批次计划数量，自动选号/批次分配均扣除已计划量，并补充多行同物料批次/序列号发货测试。
- 销售退货批次恢复顺序/到期日快照与原始分配顺序的偏差 → 迁移 36 为批次流水增加 `allocation_seq`、为序列号事件增加 `serial_seq`；发货写入 `allocation_seq`，退货按 `t.expiry_date` 快照与 `allocation_seq` 恢复，列表/详情按序号持久化顺序加载。
- 显式多序列号发货按请求顺序加锁可能死锁 → 改为按序列号字典序加锁、返回/事件保持请求顺序。
- 补强测试覆盖：空到期日 FEFO（NULLS LAST）、错误仓序列号、仅序列号退货、多行同物料发货、期间关闭下发货/退货、并发首次收货、物料缺省字段。

**质量复审（首轮 NOT APPROVED）：**

- 并发首次同批次收货时唯一冲突中止事务，重试查询报 `25P02` 导致 500 → 改为 `INSERT ... ON CONFLICT DO NOTHING` + 循环重试 `SELECT ... FOR UPDATE`，并新增并发首次收货测试。
- 不同物料可共享同一 `serial_no`，按 `serial_no` 追溯会随机命中物料 → `GET /inventory/traceability` 支持可选 `material_id` 消歧；多个命中且未指定 `material_id` 返回 400 `BAD_REQUEST`；前端点击序列号行追溯时携带 `material_id`，SDK/OpenAPI/README 同步并补充双物料同序列号测试。
- 采购退货 README 校验顺序描述与实现不一致 → 修正文档为：`BuildReturnLines` 先校验 `OVER_RETURN`；事务内锁聚合余额后先做批次/序列号校验（`INSUFFICIENT_BATCH_STOCK`/`SERIAL_UNAVAILABLE`），随后写单据/`returned_qty` 并校验聚合库存与成本。
- 收货序列号创建响应与列表顺序不一致 → 通过 `serial_seq` 持久化业务行内序列号顺序，创建响应与列表/详情加载统一。
- 补充并发首次收货与同序列号多物料追溯测试（见 §4.2 子测试 4/6/8）。

### 6.2 二次复审（HEAD `ee39dc4`）

- **规格复审**：逐项核对上述修复与设计规格，无剩余发现；结论 **SPEC COMPLIANT**。
- **质量复审**：逐项核对并发首次收货、序列号追溯消歧、退货分配顺序、序列号顺序持久化、测试与文档；无剩余发现；结论 **APPROVED**。
