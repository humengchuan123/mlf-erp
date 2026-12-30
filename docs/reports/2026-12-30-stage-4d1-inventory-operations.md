# Stage 4D-1 报告：库存作业（调拨/盘点/预留/预警）

> 日期：2026-12-30
> 分支：`stage-4d1-inventory-operations`
> 设计：`docs/superpowers/specs/2026-12-30-stage-4d1-inventory-operations-design.md`
> 计划：`docs/superpowers/plans/2026-12-30-stage-4d1-inventory-operations.md`
> 状态：实现、单元测试、专用库接口测试（连续两次）、干净库 Stage 3B–4D1 全链路与数据核对、静态检查完成；最终规格复审 **SPEC COMPLIANT**、最终质量复审 **APPROVED**（HEAD `70d29ca` 复审，本次提交回填结论），待用户审阅。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 35：`inventory_balances` 增加 `available = on_hand - reserved` CHECK；新增 `inventory_transfers`/`inventory_transfer_lines`、`inventory_stocktakes`/`inventory_stocktake_lines`（同仓最多一个 `counting` 部分唯一索引）、`inventory_reservations`/`inventory_reservation_lines`（同订单最多一个 `active` 部分唯一索引）、`inventory_alert_rules`/`inventory_stock_alerts`（同规则/方向最多一个 `active` 部分唯一索引）；新增 8 个权限、3 个编码规则（`TR`/`ST`/`RS`）、`inventory_gain_loss -> 6402` GL 映射；Down 在存在任一库存作业/预警数据时拒绝。
- 平台助手：`internal/platform/stockfreeze`（`EnsureUnfrozen`，冻结时 409 `WAREHOUSE_FROZEN`，对非 UUID 输入跳过查询由业务层报 400，修复干净库回归中 `not-a-uuid` 成本调整返回 500 的问题）；`internal/platform/stockalert.Evaluate`（同事务阈值评估、活动预警去重更新、恢复/停用解决、`inventory.stock_alert.triggered/resolved` Outbox 事件）。
- 仓库调拨：同组织仓库间原子调拨，源仓按移动平均成本出库、目标仓加权平均入库，写双向 `inventory_transfer` 流水，不生成 GL；跨组织 400 `CROSS_ORG_TRANSFER`；期间锁、冻结、预留保护、幂等、审计、列表/详情、并发安全。
- 库存盘点：创建即快照余额并冻结仓库；提交按实盘差异调整余额、写 `stocktake_gain`/`stocktake_loss` 流水并生成平衡的 `stocktake` 盘盈盘亏 GL 凭证（盘盈借 1405/贷 6402，盘亏借 6402/贷 1405；差异金额按每行 `round(counted*unit_cost,4) - round(system*unit_cost,4)` 与估值变动完全一致）；零差异不生成凭证；取消释放冻结；`STOCKTAKE_STALE`/`INSUFFICIENT_STOCK`/期间关闭均整单回滚。
- 销售订单预留：显式创建（按订单剩余未发数量整单预留，同订单仅一个 active）；`reserved += qty, available -= qty`；销售发货自动消耗本方预留（`on_hand -= qty, reserved -= min(qty, line_remaining), available -= (qty - consumed)`），全部消耗后预留置 `consumed`，无预留订单保持旧行为；显式释放与订单取消事务化释放剩余预留；订单取消改为单事务（锁订单/行/预留/余额）；冻结时预留创建/释放/带预留的订单取消返回 409 `WAREHOUSE_FROZEN`，无预留订单取消不受影响。
- 盘点冻结接入既有库存写路径：销售发货、销售退货、采购收货、采购退货、成本调整、调拨、预留创建/释放、带剩余预留的订单取消；`stockalert.Evaluate` 接入销售发货、销售/采购退货、采购收货、调拨、盘点提交、预留创建/释放、订单取消释放、预警规则保存。
- 库存预警：规则按仓库/物料 upsert，`low`/`high` 阈值、活动预警去重抑制、恢复/重新触发、规则停用解决、空余额按 0 评估；查询列表/规则过滤。
- HTTP API：新增 15 个端点、权限 `inventory.transfer/stocktake/reservation/alert.read/write`、数据范围过滤、审计动作 `inventory.transfer.create`、`inventory.stocktake.create/post/cancel`、`inventory.reservation.create/release`、`inventory.alert_rule.save`；7 条写路径加入 `Idempotency.DefaultProtectedPaths`。
- SDK/OpenAPI 1.10.0/前端：SDK 新类型与 15 个方法；OpenAPI 新增 11 个 paths、24 个 schemas，修正 `InventoryBalance.avg_cost`、`InventoryTransaction.direction`（含 `adjust`）与 `biz_type` 枚举；前端新增调拨/盘点/预留/预警 4 个页面、路由/菜单/权限门、库存流水方向与业务类型展示、订单发货弹窗通过预留详情接口加载明细并计入本方 active 预留剩余可发量（缺少预留读取权限时不阻断弹窗）；`check-frontend.mjs` 断言同步。
- 接口测试：`tests/api/stage4d1_test.go`（10 个顶层子测试）、`scripts/test/stage4d1-api.ps1`（库 `mlf_erp_stage4d1_test`、端口 18103）、`package.json` `test:api:stage4d1`。
- 复审修复（详见 §7）：`stockfreeze` 使用仓库共享/排他事务 advisory lock 关闭冻结检查与盘点快照竞态；`stockalert` 对 `(tenant, warehouse, material)` 使用事务 advisory lock 串行化规则保存与在途库存写入并处理清理 `max_qty` 时解决事件阈值为 `null`；盘点提交同时校验 `avg_cost` 快照（`STOCKTAKE_STALE`）；调拨/预警规则校验物料与仓库同组织；取消盘点/释放预留提交后用脱离取消的短上下文重载响应；前端发货弹窗改读预留详情、调拨表单源仓变更刷新可用量并校验 6 位小数。

### 1.2 非目标

- 批次/序列号/保质期/FEFO（Stage 4D-2）。
- 跨组织调拨与内部交易 GL；调拨反向/冲销单（重新发起反向调拨替代）。
- 盘点部分行/循环盘点/动态盘点；盘点冻结期间允许出入库。
- 订单审批时自动预留；部分行预留或修改预留数量（释放后重建）。
- 预警通知外发 UI/Outbox 投递 worker（仅写入 `erp.outbox_events` 与查询 API）。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计与实现计划 | `da7b597` |
| 迁移 35、`cmd/seed` 权限/编码规则/GL 映射、迁移 README | `54075b1` |
| `stockfreeze`、`stockalert`、盘盈亏 GL 过账、幂等路径与单测 | `5a6e2aa` |
| 调拨 domain/app/repo/单测 | `34030ca` |
| 盘点 domain/app/repo/单测 | `3ca53b7` |
| 预留 domain/app/repo + 销售发货消耗/事务化取消订单 | `581ad3d` |
| 预警规则与预警查询 domain/app/repo/单测 | `38a20ac` |
| 既有写路径冻结检查/预警评估/HTTP 错误映射 | `68dbc12` |
| 库存作业 HTTP 接口、装配与 handler 测试 | `c98f523` |
| SDK/OpenAPI 1.10.0/前端页面/check-frontend | `0939820` |
| API 集成测试、脚本、`package.json` | `8cd8071` |
| 修复：`stockfreeze` 跳过非法 UUID（干净库回归发现） | `5704592` |
| 测试清理：释放预警子测试中预留 | `8fbd2d1` |
| 测试补强：预留/盘点取消幂等回放与冲突 | `7f62632` |
| 复审修复：前端发货预留明细加载/403 回退、调拨可用量刷新与精度校验、OpenAPI 清理错误码 | `f36511e` |
| 复审修复：仓库冻结/预警评估 advisory lock、盘点均价快照校验、物料同组织校验、提交后重载上下文、仅解除高阈值时事件阈值 | `8b7cea3` |
| 复审补测：退货冻结、预留释放幂等、同物料多行预留/发货、预警与盘点/释放评估、并发规则保存+发货、15 端点权限、审计动作 | `4f5f41a` |
| 复审文档：设计规格与销售 README 与实现对齐 | `791ed0d` |
| 复审修复二轮：advisory lock key UUID 规范化（小写）、`stockfreeze` 仅接受 `pgx.Tx`、盘点创建先插入 `counting` 头再快照、跨组织物料 404 测试、文档同步 | `9f3ee31` |
| 复审修复二轮：无预留读取权限（403）时发货弹窗不再按原始可用量拦截，改由后端校验并显示提示 | `a444e8e` |

---

## 2. 数据模型与迁移 35

- `erp.inventory_balances`：`inventory_balances_available_eq CHECK (available = on_hand - reserved)`。
- `erp.inventory_transfers` / `inventory_transfer_lines`：唯一 `(tenant_id, code)`，`from_warehouse_id <> to_warehouse_id`，原因非空，状态固定 `posted`；行 `quantity > 0`、`unit_cost/amount >= 0`，同单物料唯一。
- `erp.inventory_stocktakes` / `inventory_stocktake_lines`：状态 `counting/posted/cancelled`；部分唯一索引 `inventory_stocktakes_counting_idx (tenant_id, warehouse_id) WHERE status='counting'`；行记录系统/实盘/差异数量、单位成本、差异金额。
- `erp.inventory_reservations` / `inventory_reservation_lines`：状态 `active/consumed/released`；部分唯一索引 `inventory_reservations_active_idx (tenant_id, order_id) WHERE status='active'`；行 FK 订单行，`remaining_qty + consumed_qty + released_qty = quantity`。
- `erp.inventory_alert_rules` / `inventory_stock_alerts`：规则 `min_qty >= 0`、`max_qty IS NULL OR max_qty >= min_qty`、同仓/物料唯一；预警类型 `low/high`、状态 `active/resolved`，部分唯一索引 `inventory_stock_alerts_active_idx (tenant_id, rule_id, alert_type) WHERE status='active'`。
- 权限：8 个新权限并授予现有 admin 角色；`cmd/seed` 同步权限、3 个编码规则、`inventory_gain_loss` 映射。
- `db/migrations/README.md` 已同步迁移 35 说明与 Down 拒绝条件。

---

## 3. 流程与实现细节

### 3.1 调拨

- `POST /inventory/transfers`：校验日期/原因/仓库/行/数量/精度/重复物料；生成 `TR` 编码；事务内 `costperiod.EnsureOpen` → 校验两仓可见且同组织（跨组织 `CROSS_ORG_TRANSFER`）→ 两仓冻结检查 → 按 `(warehouse_id, material_id)` 排序锁定源/目标余额（目标缺失创建 0 行）→ 源仓校验并扣减 `on_hand/available`、目标仓加权平均（6 位）并增加 `on_hand/available` → 写头/行与双向流水 → 两仓预警评估 → 提交。
- 不产生 GL；列表按源/目标仓库、物料、关键字、日期过滤；详情返回行。
- 幂等、审计、权限与数据范围过滤完整。

### 3.2 盘点与 GL

- 创建：`costperiod.EnsureOpen` → 仓库存/范围校验 → 获取仓库排他事务 advisory lock（库存写事务在 `EnsureUnfrozen` 持有同仓库共享锁直到提交，串行化消除竞态）→ 插入 `counting` 头（已有 counting 仓库或并发盘点提交冲突时 409 `STOCKTAKE_IN_PROGRESS`；若同仓盘点正在提交，唯一索引等待其提交后再继续）→ 读取 `on_hand > 0 OR reserved > 0` 余额快照（空仓 400 `STOCKTAKE_INVALID`，回滚头）→ 写快照行。
- 提交：锁定盘点单（非 `counting` 409 `INVALID_STATUS`）→ `costperiod.EnsureOpen` → 锁定快照行；未知/重复/负值/超 6 位小数 400 `STOCKTAKE_INVALID`；按物料锁定余额并校验 `on_hand == system_qty` 与 `avg_cost == unit_cost`（否则 409 `STOCKTAKE_STALE`）；盘盈 `in/stocktake_gain`，盘亏校验 `available/on_hand` 后 `out/stocktake_loss`；按 `round(counted*unit_cost,4) - round(system*unit_cost,4)` 计算差异金额；更新余额（盘盈/亏均调整 `on_hand/available`，均价不变）、流水与行；更新头 `gain/loss/status/posted_*`；非零总额生成 `stocktake` 凭证（`PostStocktake`，`inventory_gain_loss` 映射 6402），零总额仅 `CheckPeriodOpen`；评估预警；提交。
- `PostStocktake` 凭证行：盘盈借 inventory/贷 inventory_gain_loss，盘亏借 inventory_gain_loss/贷 inventory；借=贷=盘盈+盘亏。
- 取消：锁定盘点单，仅 `counting` 可取消，置 `cancelled` 与 `cancelled_at/by`；无库存/凭证副作用。

### 3.3 预留与销售联动

- 创建：锁定订单（校验状态 `approved/partially_shipped`）→ 校验无 active 预留（`RESERVATION_EXISTS`）→ 锁定订单行读取剩余未发数量（无剩余 `RESERVATION_INVALID`）→ 冻结检查 → 按物料聚合锁定余额并校验 `available` → 写头/行 → `reserved += qty, available -= qty` → 预警评估。
- 释放：锁定预留头（非 active 409 `INVALID_STATUS`）→ 锁定剩余行 → 冻结检查 → 按物料聚合锁定余额 → `reserved -= qty, available += qty`（守卫 `reserved >= qty`）→ 行 `released_qty += remaining, remaining = 0` → 头 `released/released_at/by` → 预警评估。
- 销售发货：在锁定订单行后锁定 active 预留头/行；每条发货行 `reservedConsume = min(quantity, remaining)`，按守卫更新余额 `on_hand/reserved/available`；更新预留行 `remaining/consumed`，所有行剩余为 0 时预留 `consumed`；无 active 预留时不消耗预留（旧行为）；锁定顺序 `订单 → 订单行 → 预留头/行 → 余额`；写流水后评估预警。
- 订单取消：`CancelOrder` 单事务锁定订单/行，校验可取消且无已发数量；有 active 预留时冻结检查并释放剩余预留给可用量（按物料排序更新余额、更新预留行/头），评估预警；更新订单 `cancelled`；无预留时保持原语义且不受冻结影响。
- 已在发货事务中移除旧的逐行 `available < quantity` 预检，改由余额守卫更新保证并发安全（多行同物料不再误判）。

### 3.4 预警与 Outbox

- 规则保存事务：获取 `(tenant, warehouse, material)` 事务 advisory lock → 仓库/物料存在、启用、同组织与数据范围校验 → upsert（冲突更新保留 `created_by`）→ 立即评估该规则。
- `stockalert.Evaluate`：按物料排序获取同一事务 advisory lock（与规则保存串行化，避免规则保存与在途库存写入互相看不到未提交状态）→ 按物料排序读取 `available`（无余额按 0）→ 锁定规则行（`FOR UPDATE`）→ `low = min_qty > 0 && available < min_qty`、`high = max_qty != nil && available > max_qty`；规则停用视为两个方向均不成立。规则更新清除 active 高库存预警的 `max_qty` 时，解决事件 `threshold` 为 `null`。
- 触发新方向：插入 `active` 预警并写 `inventory.stock_alert.triggered`；已 active：仅更新 `available_qty/updated_at`，不写事件；条件解除/规则停用：更新 `resolved/resolved_at` 并写 `inventory.stock_alert.resolved`；事件写入 `erp.outbox_events`（`aggregate_type=inventory_alert`，payload 含 alert/rule/warehouse/material/type/status/available_qty/threshold）。
- 列表默认活动优先再按触发时间倒序；支持状态/类型/仓库/物料过滤。

### 3.5 权限、幂等、审计与数据范围

- 权限：`inventory.transfer.read/write`、`inventory.stocktake.read/write`、`inventory.reservation.read/write`、`inventory.alert.read/write`；迁移 35 授予现有 admin，`cmd/seed` 用于新库。
- 幂等：`DefaultProtectedPaths` 新增 `/inventory/transfers`、`/inventory/stocktakes`、`/inventory/stocktakes/:id/post`、`/inventory/stocktakes/:id/cancel`、`/inventory/reservations`、`/inventory/reservations/:id/release`、`/inventory/alert-rules`。
- 数据范围：查询按 `org_id`（订单/仓库/规则所属组织）过滤；创建/操作前校验仓库或订单可见性；跨租户隔离沿用中间件与 tenant 条件。
- 审计动作与资源：`inventory.transfer.create`/`inventory_transfer`、`inventory.stocktake.create/post/cancel`/`inventory_stocktake`、`inventory.reservation.create/release`/`inventory_reservation`、`inventory.alert_rule.save`/`inventory_alert_rule`。

---

## 4. 测试结果

### 4.1 单元测试

- `go vet ./...` 通过；`go test ./... -count=1` 全部通过。
- 新增/覆盖单测：`stockfreeze`（未冻结/冻结/查询错误/空标识/非法 UUID/共享锁查询次数/盘点排他锁/大小写 UUID lock key 规范化）、`stockalert`（阈值条件边界/去重排序辅助/material lock key UUID 规范化）、`glpost.PostStocktake`（零/盘盈/盘亏/组合凭证行借贷与科目）、调拨/盘点/预留/预警 app service 校验与编码生成、inventory HTTP 解析（含大写 UUID 规范化）与响应格式。

### 4.2 专用库接口测试（复审修复后连续两次）

命令：`pnpm test:api:stage4d1`（每次 DROP/CREATE `mlf_erp_stage4d1_test` + migrate/seed/demo，API 端口 18103，运行 `TestStage4D1`）。

| 运行 | TestStage4D1 | 包耗时 | 命令墙钟 | 结果 |
|---|---|---|---|---|
| 第一次 | 8.89s | 9.738s | 39.034s | PASS |
| 第二次 | 7.91s | 7.982s | 28.274s | PASS |

`TestStage4D1` 10 个顶层子测试全部通过：

1. `transfer success weighted average ledger and idempotency`：双仓不同成本建仓 → 调拨 → 源仓扣减、目标仓加权平均 `15.555556`、双向流水 `inventory_transfer`、无 GL 凭证、列表按仓库/物料过滤、详情、幂等重放同 ID/编号、同 key 异体 409 `IDEMPOTENCY_CONFLICT`。
2. `transfer validation atomicity and reserved stock`：同仓/缺原因/未来日期/重复物料/零数量/跨组织仓库 `WH-EAST`（400 `CROSS_ORG_TRANSFER`）/跨组织物料 `MAT-DEMO-011`（404 `NOT_FOUND`）/超量库存校验及无副作用；预留 7 后可用 3 时调拨 4 被拒且余额不变，释放后调拨成功。
3. `stocktake freeze post GL and cancel`：创建快照 `counting`、同仓重复 409 `STOCKTAKE_IN_PROGRESS`；冻结期间发货、预留、调拨出入、成本调整、采购收货均 409 `WAREHOUSE_FROZEN`，非冻结仓收货正常；提交盘盈 +5/盘亏 -2 后余额、流水、头/行、凭证号、`stocktake` 凭证行（1405/6402 借贷 50/40）、对账差额不变与负余额 0；重复提交/取消 409；零差异提交无凭证；取消释放冻结后调拨成功。
4. `stocktake validation rollback and closed periods`：空仓 400 `STOCKTAKE_INVALID`；未知/重复/负/超精度行、预留保护下超额盘亏 409 `INSUFFICIENT_STOCK` 且保持 `counting` 可取消；关闭成本期间时调拨/创建盘点 409 `COST_PERIOD_CLOSED` 并重开恢复；关闭 GL 期间时提交 409 `PERIOD_CLOSED`、回滚保持 `counting`、无凭证/余额变化，重开 GL 后提交成功。
5. `stocktake freeze blocks sales and purchase returns`（新增）：先收货 10、发货 2，创建 `counting` 盘点后销售退货与采购退货均 409 `WAREHOUSE_FROZEN`，余额与流水不变，取消盘点清理。
6. `reservation lifecycle blocks oversell and consumes on shipment`：预留 6（`reserved=6, available=4`）、幂等重放、同 key 异体冲突、重复预留 409；订单 B 发货 5 被 409 `INSUFFICIENT_STOCK` 阻止且无发货单；订单 A 分两次发货（2+4）消耗预留：余额 `8/4/4 → 4/0/4`、预留行剩余/消耗与头 `consumed`、订单状态 `partially_shipped → shipped`；订单 B 剩余 1 可再次预留并释放；无预留订单 C 发货按可用量成功；同物料多行订单（2+3）预留两行并分别发货、预留最终 `consumed`（最终余额 `1/0/1`）。
7. `reservation release cancel validation and freeze`：冻结期间释放预留/取消带预留订单均 409 `WAREHOUSE_FROZEN` 且状态/余额不变；无预留订单冻结时取消成功；取消盘点后释放成功（`released/released_at/by`、行 `released_qty=4`），释放幂等重放返回同一 released 预留；再次释放 409；订单取消自动释放预留并恢复余额；草稿/已提交/不存在/超库存校验与无副作用。
8. `stock alerts rules evaluation dedup and resolution`：规则范围外无预警；发货降至 4 触发 low（含规则/阈值/可用量字段）；再发货至 3 更新同一 active 预警不重复；收货至 18 解决 low 并触发 high；再发货至 4 解决 high 并新建 low；降低 min 解决；提高 min 再次触发；停用规则解决并出现在 `active=false` 规则列表；调拨与预留触发/更新低库存，释放预留后活动预警更新为可用 2；盘点提交盘盈 2 后可用恢复 4，低库存预警解决；空余额规则保存即触发 `available=0`；清理预留。
9. `alert rule validation and filters`：负 min、max<min、超精度 400 `ALERT_RULE_INVALID`；不存在仓库/物料 404；跨组织物料 `MAT-DEMO-011` 配本组织仓库 404 `NOT_FOUND`；非法预警过滤 400。
10. `concurrency idempotency permissions and audit`：两并发调拨仅 1×201 + 1×409 `INSUFFICIENT_STOCK`，源/目标余额与持久化单据正确；两并发创建盘点仅 1×201 + 1×409 `STOCKTAKE_IN_PROGRESS`；两并发预留同订单仅 1×201 + 1×409 `RESERVATION_EXISTS`；盘点提交幂等重放与异体冲突且仅 1 次流水；盘点取消幂等重放；并发规则保存（min=7）与发货（available 10→6）后恰有一条 active low 预警且可用量为 6（验证 advisory lock 收敛）；`demo_dept` 15 个新端点全部 403、匿名 401；审计日志含 7 个新写动作（含 `inventory.alert_rule.save`）且无遗留 counting/异常。

### 4.3 干净库 Stage 3B–4D1 全链路

数据库：`mlf_erp_stage4d1_clean`；迁移 1..35 + seed + demo；独立 API 端口 18098；`APP_ENV=test DB_ENABLED=true DATABASE_URL=postgres://mlf:mlf@localhost:5432/mlf_erp_stage4d1_clean?sslmode=disable TEST_API_BASE_URL=http://localhost:18098`。

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，包耗时 `84.152s`，命令墙钟 `85.904s`，20 个顶层测试全部通过：
Stage3B 2.39s、3BAnonymous 0.00s、3C 1.07s、3D 3.73s、3E 0.65s、3F 1.63s、3G 0.93s、3H 2.31s、3I 3.54s、3J 13.78s、3K 7.37s、4A 1.53s、4B2A 6.36s、4B2B 8.33s、4B2C 12.66s、4B 3.19s、4C2 2.16s、4C2B 0.83s、4C 3.80s、4D1 7.85s。

说明：首次干净库运行中 `TestStage4C/adjustment_validation` 因新增 `stockfreeze` 对 `warehouse_id="not-a-uuid"` 执行 SQL UUID 转换返回 500 而失败；已在 `5704592` 让 `stockfreeze` 跳过非法 UUID（交由业务层返回 400 `ADJUSTMENT_INVALID`）并补单测。复审修复后又完整重置干净库重跑，上表为复审修复后的最终结果。

### 4.4 数据核对（干净库测试结束后）

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 35，`dirty=false` |
| 余额不变量违反（`available <> on_hand - reserved` 或任一列/均价为负） | 0 |
| 调拨单数 / 双向流水数量金额不一致 | 6 / 0 |
| 盘点状态 | `posted` 5、`cancelled` 7、`counting` 0 |
| 已提交盘点头盘盈亏与流水金额不一致 / 非零差异缺凭证号 | 0 / 0 |
| `stocktake` GL 凭证（总数 / posted） / 借贷不平 | 4 / 4 / 0 |
| 预留状态 | `consumed` 2、`released` 7、`active` 0 |
| 预留行 `remaining+consumed+released <> quantity` | 0 |
| `reserved <> 0` 的余额行 / active 剩余与余额 reserved 不一致 | 0 / 0 |
| 预警状态 | `active` 2、`resolved` 5；活动预警同规则/方向重复 0 |
| 预警规则 | 启用 3、停用 1 |
| Outbox 事件 | `inventory.stock_alert.triggered` 7、`inventory.stock_alert.resolved` 5（全部 `pending`） |
| 成本期间 / 当前 GL 期间关闭数 | 0 / 0 |
| 非手工 GL 凭证重复来源 / 全量借贷不平凭证 | 0 / 0 |
| 编码规则 | `inventory_transfer=TR`、`inventory_stocktake=ST`、`inventory_reservation=RS` |
| GL 映射 | `inventory_gain_loss=6402` |
| 新权限 / admin 授权 | 8 / 8 |

Outbox 事件样例（triggered）：

```json
{"status":"active","rule_id":"751fc941-6dba-474e-b0b1-a694163e5b5d","alert_id":"23cda2e7-1f14-4d92-8fc9-05f67d2faeb6","threshold":"5.000000","alert_type":"low","material_id":"67d6f8e4-406a-4a5e-acf8-1ac4556387bf","warehouse_id":"e424951d-c990-4118-b215-4ee1b2ef512c","available_qty":"4.000000"}
```

### 4.5 静态检查

- `gofmt -l ./cmd ./internal ./db`：clean。
- `go vet ./...`：通过。
- `go test ./... -count=1`：通过。
- `pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`：通过（Vite 构建仅既有 chunk 体积提示；复审修复后已重新运行）。
- OpenAPI YAML 经 `goccy/go-yaml` 解析校验通过。

---

## 5. SDK / OpenAPI / 前端

- OpenAPI 版本 `1.10.0`，新增 11 个 paths 与 24 个 schemas，补充 Stage 4D-1 说明、权限、错误码；修正 `InventoryBalance.avg_cost`、`InventoryTransaction.direction`（`in/out/adjust`）与 `biz_type` 枚举；`POST /inventory/stocktakes` 不再错误声明 `WAREHOUSE_FROZEN`。
- SDK `packages/sdk/src/inventory.ts`：新增 `InventoryTransfer(Line)`、`InventoryStocktake(Line)`、`InventoryReservation(Line)`、`InventoryAlertRule`、`InventoryStockAlert` 与对应 Input 类型；`inventoryApi` 新增 15 个方法（transfers/transfer/createTransfer、stocktakes/stocktake/createStocktake/postStocktake/cancelStocktake、reservations/reservation/createReservation/releaseReservation、alertRules/saveAlertRule/stockAlerts）；全部写方法支持 `idempotencyKey`。
- 前端：
  - `/inventory/transfers`：列表/筛选/详情/新建（日期、源/目标仓库、原因、备注、物料行与源仓可用量查询、数量金额提示、确认与幂等提交）。
  - `/inventory/stocktakes`：列表/筛选/详情/新建；计数中可录入实盘数量、提交盘点（确认、幂等）或取消盘点（释放冻结）；显示盘盈亏金额、凭证号、差异行。
  - `/inventory/reservations`：列表/筛选/详情；选择已审核/部分发货订单新建预留；有效预留可释放（确认、幂等）；展示预留/剩余/已消耗/已释放。
  - `/inventory/alerts`：活动/历史预警筛选列表 + 预警规则列表/筛选/新建或编辑（仓库、物料、最低/最高阈值、启用开关、幂等保存）。
  - 库存流水显示 `adjust` 方向与业务类型中文标签（含调拨/盘点盘盈亏）。
  - 销售订单发货弹窗先查询订单 active 预留头，再调用 `GET /inventory/reservations/:id` 读取明细行，把本方剩余预留计入可发数量校验；缺少 `inventory.reservation.read`（403）时容忍读取失败、不阻断弹窗。
  - 调拨表单源仓库变化时刷新所有行源仓可用量，按仓库/物料/请求序号丢弃过期响应；客户端校验数量 >0 且最多 6 位小数。
- 路由/菜单/权限门与 `check-frontend.mjs` 断言同步。

---

## 6. 已知限制

- 调拨首期仅同组织，不生成 GL；不支持反向/冲销单，需重新发起反向调拨。
- 盘点为按仓库整体冻结；提交要求 `on_hand` 与 `avg_cost` 均与快照一致（否则 `STOCKTAKE_STALE`）；不支持部分行/循环/动态盘点；冻结期间创建盘点单不检查自身冻结，其他仓库操作不受影响。
- 预留由显式 API 创建，不随订单审批自动创建；按整单剩余量创建，同订单仅一个 active；不支持部分行/修改数量；订单取消仅在存在剩余预留时受冻结影响；订单取消仍不允许已发货（含部分发货）订单。
- 预警仅写入 Outbox 事件与查询 API，未实现投递 worker/通知 UI；阈值基于 `available`；规则配置为仓库+物料级单一最低/最高阈值；规则清除高库存 `max_qty` 时解决事件 `threshold` 为 `null`。
- 移动平均按 6 位均价、4 位金额逐行舍入；目标仓 `avg_cost` 保留 6 位后，其估值增量与按 `quantity * 源仓均价` 计算的流水金额之间可能出现与目标仓在库数量成比例的舍入差（上界约 `0.5 × new_on_hand × 1e-6 + 0.0001`，大批量高精度成本下可能超过 0.01 对账容差），沿用现有采购收货/退货移动平均口径；本阶段不改变存货计价模型。
- 物料同组织校验（调拨/预警规则要求物料与仓库同组织，否则 404）严于既有采购/销售订单校验（仅按数据范围校验）；若历史数据存在跨组织物料/仓库库存，需先整理主数据/历史数据，本阶段不做自动回填或放宽。
- 盘点快照创建与库存写事务通过仓库事务 advisory lock 串行化，创建时先插入 `counting` 头再读快照（与并发盘点提交通过 `counting` 唯一索引等待/串行化）；`STOCKTAKE_STALE` 分支（含 `on_hand`/`avg_cost` 漂移）在仅经 API 的正常流程中不可达（冻结阻断写入），由代码校验与复审覆盖，未做直接改库的自动化用例。
- 测试库为单租户（默认租户），租户隔离沿用 `tenant_id` 过滤与 `demo_dept` 权限/数据范围断言；跨租户端到端未单独构造第二租户。
- 未新增审批流程类型；调拨/盘点/预留/预警均即时生效，受权限、期间锁、冻结、幂等与审计约束。

---

## 7. 复审记录

### 7.1 首轮独立复审（2026-12-30）

- **规格复审：NOT COMPLIANT**（其余后端/迁移/GL/预留/预警/SDK/OpenAPI/测试均通过），发现：
  - F1（MAJOR）：发货弹窗从列表接口读取 `lines`，列表只返回表头，导致本方预留实际未计入可发量，且 `Promise.all` 在缺少 `inventory.reservation.read` 时会 403 阻断弹窗。
  - F2（MINOR）：盘点创建快照/插入顺序与设计文本不完全一致，提交仅校验 `on_hand` 未校验 `avg_cost`。
  - F3（MINOR）：退货冻结、预警在盘点/释放后的评估、`inventory.alert_rule.save` 审计、全部端点 403 等测试覆盖缺口。
  - F4（MINOR）：报告端点/SDK/路径数量（16）不准确，实际为 15/15/11；子测试命名与报告不一致。
  - F5（MINOR）：预警规则/调拨物料未校验与仓库同组织。
- **代码质量复审：CHANGES REQUESTED**，发现：
  1. （MAJOR）同 F1 发货弹窗预留明细与 403 回归。
  2. （MAJOR）预警规则保存与在途库存写事务并发时可能双方均看不到对方未提交状态，导致预警永久过期/错误。
  3. （MAJOR）盘点提交忽略 `avg_cost` 快照，可能造成估值与 GL 盘盈亏金额不一致。
  4. （MAJOR）调拨/预警规则物料未校验组织边界。
  5. （MINOR）冻结检查与盘点快照为 check-then-act 竞态。
  6. （MINOR）调拨逐行舍入可能导致估值与流水极小漂移（已记录为已知限制）。
  7. （MINOR）清除 `max_qty` 解决高库存预警时事件阈值错误使用 `min_qty`。
  8. （MINOR）取消盘点/释放预留提交后使用请求上下文重载，客户端取消可能导致 500/幂等失败。
  9. （MINOR）调拨 UI 源仓切换后可用量不刷新、快速切换响应乱序、未校验 6 位小数。
  10. （MINOR）文档计数/描述漂移、设计文档 `start_date/end_date`、OpenAPI `WAREHOUSE_FROZEN` 描述错误及测试缺口。

### 7.2 复审修复与复测

- `f36511e`：发货弹窗改为通过预留详情接口读取明细并容忍 403；调拨 UI 源仓变化刷新可用量、请求序号防乱序、6 位小数校验；OpenAPI 去除盘点创建错误的 `WAREHOUSE_FROZEN`；`check-frontend` 断言补强。
- `8b7cea3`：`stockfreeze` 增加仓库共享/排他事务 advisory lock（`EnsureUnfrozen` 持共享锁、盘点创建持排他锁）；`stockalert` 增加 `(tenant, warehouse, material)` 事务 advisory lock（`Evaluate` 与规则保存共享）；盘点提交增加 `avg_cost` 快照校验；调拨/预警规则校验物料与仓库同组织；取消盘点/释放预留提交后用 `context.WithoutCancel` + 5s 超时重载；清除 `max_qty` 时解决事件阈值为 `null`。
- `4f5f41a`：新增退货冻结子测试、同物料多行预留/发货、释放预留幂等重放、预留释放与盘点提交预警评估、并发规则保存+发货、15 端点权限与 `inventory.alert_rule.save` 审计断言。
- `791ed0d`：设计文档修正 `date_from/date_to`、盘点创建顺序/锁说明、`avg_cost` 陈旧校验、差异金额公式、预警/冻结 advisory lock 说明；销售 README 修正弹窗预留明细与 403 行为。
- 修复后复测：`go vet ./...`、`go test ./... -count=1`、`pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`；专用库 `pnpm test:api:stage4d1` 连续两次通过（§4.2）；干净库 Stage 3B–4D1 20 个顶层测试通过（§4.3）与数据核对（§4.4）。
- 最终复审结论：见 §7.3 最终复审结果。

### 7.3 第二轮复审与修复（2026-12-30）

- **规格复审（follow-up）：SPEC COMPLIANT**，确认首轮 F1–F5 均已修复；仅提出 3 项非阻塞观察：并发盘点提交与新建的窄窗口/文档措辞、README 9→10 子测试与仅 `on_hand` 描述的残余漂移、Outbox/跨组织物料缺少自动化 API 断言（后续已补跨组织物料 404 断言并修正文档）。
- **质量复审（follow-up）：CHANGES REQUESTED**，提出：
  1. （MAJOR）advisory lock key 直接拼接原始 UUID，若接口传入大写/混合大小写 UUID 会绕过同一仓库/物料的锁（`parseUUID` 未规范化），导致盘点冻结/预警并发锁失效。
  2. （MINOR）发货弹窗捕获预留查询 403 后仍按原始 `available` 拦截，无法发本方预留库存。
  3. （MINOR）`PostStocktake` 不参与仓库 advisory lock，新建盘点可能在其提交前快照旧余额后等待 `counting` 唯一索引。
  4. （MINOR）舍入漂移上界 `≤0.0001` 描述不准确（目标仓 `avg_cost` 6 位舍入误差随在库数量放大）。
  5. （MINOR）物料同组织校验严于既有采购/销售订单且缺少跨组织物料 404 测试；`stockfreeze` 公共接口注释仍允许 pool。
- 第二轮修复：
  - `9f3ee31`：`stockfreeze`/`stockalert` 锁 key 对 UUID 规范化小写并补单测；`inventory/http.parseUUID` 返回规范化小写 UUID（覆盖全部新端点与成本调整路径）；`stockfreeze` 接口改为仅接受 `pgx.Tx`；`CreateStocktake` 在获取排他锁后先插入 `counting` 头再读取快照（若并发盘点提交中，由 `counting` 唯一索引等待其提交后再快照），关闭新建-提交竞态；补充调拨/预警规则跨组织物料 404 断言；修正 README/报告/设计文档相关描述与舍入上界说明。
  - `a444e8e`：发货弹窗区分“无预留”与“预留查询 403 不可用”；后者跳过客户端可用量上限校验（仍受未发数量约束）、默认填满未发数量、显示提示并由后端权威校验。
- 第二轮修复后最终验证（覆盖以上全部代码改动）：`gofmt -l` clean、`go vet ./...`、`go test ./... -count=1`、`pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web` 全部通过；专用库 `pnpm test:api:stage4d1` 连续两次通过（§4.2）；干净库 Stage 3B–4D1 20 个顶层测试通过（§4.3）与数据核对（§4.4，计数与上一轮一致：6 调拨、posted 5/cancelled 7 盘点、4 stocktake 凭证、consumed 2/released 7 预留、active 2/resolved 5 预警、7 triggered/5 resolved Outbox）。
- 最终复审结论（HEAD `70d29ca`）：规格复审 **SPEC COMPLIANT**、质量复审 **APPROVED**；质量复审仅保留一项非阻塞 UI 建议（403 回退分支“库存可用”列显示未发数量而非 `-`/待校验，已由顶部提示说明由后端校验）。

---

## 8. 验收对照

- [x] 调拨同组织原子执行、成本加权、流水完整、无 GL；跨组织/冻结/期间/库存不足正确拒绝。
- [x] 盘点创建快照+冻结、提交差异调整/流水/盘盈盘亏凭证/对账一致、取消释放冻结；异常整体回滚。
- [x] 订单预留减少 available 防超卖；发货消耗、取消/显式释放归还；无预留流程保持旧行为；UI 发货计入本方预留。
- [x] 预警规则/自动评估/Outbox 事件/去重抑制/恢复再触发/规则停用完整。
- [x] SDK/OpenAPI 1.10.0/前端页面/路由/菜单/check-frontend 同步。
- [x] 单元测试、专用库接口测试两次、干净库 Stage 3B–4D1 与数据核对、静态检查全部通过。
- [x] 首轮/第二轮规格与质量复审问题修复并重新验证。
- [x] 最终规格/质量复审确认（SPEC COMPLIANT / APPROVED）。
- [ ] 用户审阅。
- [ ] 批次/序列号/保质期（Stage 4D-2，非 4D-1 范围）。
