# Stage 4D-1 报告：库存作业（调拨/盘点/预留/预警）

> 日期：2026-12-30
> 分支：`stage-4d1-inventory-operations`
> 设计：`docs/superpowers/specs/2026-12-30-stage-4d1-inventory-operations-design.md`
> 计划：`docs/superpowers/plans/2026-12-30-stage-4d1-inventory-operations.md`
> 状态：实现、单元测试、专用库接口测试（连续两次）、干净库 Stage 3B–4D1 全链路与数据核对、静态检查完成；规格与质量复审待进行。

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
- HTTP API：新增 16 个端点、权限 `inventory.transfer/stocktake/reservation/alert.read/write`、数据范围过滤、审计动作 `inventory.transfer.create`、`inventory.stocktake.create/post/cancel`、`inventory.reservation.create/release`、`inventory.alert_rule.save`；7 条写路径加入 `Idempotency.DefaultProtectedPaths`。
- SDK/OpenAPI 1.10.0/前端：SDK 新类型与 16 个方法；OpenAPI 新 paths/schemas、修正 `InventoryBalance.avg_cost` 与 `InventoryTransaction.direction` 枚举（含 `adjust`）与 `biz_type` 枚举；前端新增调拨/盘点/预留/预警 4 个页面、路由/菜单/权限门、库存流水方向与业务类型展示、订单发货弹窗计入本方 active 预留剩余可发量；`check-frontend.mjs` 断言同步。
- 接口测试：`tests/api/stage4d1_test.go`（9 个顶层子测试）、`scripts/test/stage4d1-api.ps1`（库 `mlf_erp_stage4d1_test`、端口 18103）、`package.json` `test:api:stage4d1`。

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

- 创建：`costperiod.EnsureOpen` → 仓库存/范围校验 → 读取 `on_hand > 0 OR reserved > 0` 余额快照（空仓 400 `STOCKTAKE_INVALID`）→ 插入 `counting` 头/行（唯一冲突 409 `STOCKTAKE_IN_PROGRESS`）。
- 提交：锁定盘点单（非 `counting` 409 `INVALID_STATUS`）→ `costperiod.EnsureOpen` → 锁定快照行；未知/重复/负值/超 6 位小数 400 `STOCKTAKE_INVALID`；按物料锁定余额并校验 `on_hand == system_qty`（否则 409 `STOCKTAKE_STALE`）；盘盈 `in/stocktake_gain`，盘亏校验 `available/on_hand` 后 `out/stocktake_loss`；按 `round(counted*unit_cost,4) - round(system*unit_cost,4)` 计算差异金额；更新余额（盘盈/亏均调整 `on_hand/available`，均价不变）、流水与行；更新头 `gain/loss/status/posted_*`；非零总额生成 `stocktake` 凭证（`PostStocktake`，`inventory_gain_loss` 映射 6402），零总额仅 `CheckPeriodOpen`；评估预警；提交。
- `PostStocktake` 凭证行：盘盈借 inventory/贷 inventory_gain_loss，盘亏借 inventory_gain_loss/贷 inventory；借=贷=盘盈+盘亏。
- 取消：锁定盘点单，仅 `counting` 可取消，置 `cancelled` 与 `cancelled_at/by`；无库存/凭证副作用。

### 3.3 预留与销售联动

- 创建：锁定订单（校验状态 `approved/partially_shipped`）→ 校验无 active 预留（`RESERVATION_EXISTS`）→ 锁定订单行读取剩余未发数量（无剩余 `RESERVATION_INVALID`）→ 冻结检查 → 按物料聚合锁定余额并校验 `available` → 写头/行 → `reserved += qty, available -= qty` → 预警评估。
- 释放：锁定预留头（非 active 409 `INVALID_STATUS`）→ 锁定剩余行 → 冻结检查 → 按物料聚合锁定余额 → `reserved -= qty, available += qty`（守卫 `reserved >= qty`）→ 行 `released_qty += remaining, remaining = 0` → 头 `released/released_at/by` → 预警评估。
- 销售发货：在锁定订单行后锁定 active 预留头/行；每条发货行 `reservedConsume = min(quantity, remaining)`，按守卫更新余额 `on_hand/reserved/available`；更新预留行 `remaining/consumed`，所有行剩余为 0 时预留 `consumed`；无 active 预留时不消耗预留（旧行为）；锁定顺序 `订单 → 订单行 → 预留头/行 → 余额`；写流水后评估预警。
- 订单取消：`CancelOrder` 单事务锁定订单/行，校验可取消且无已发数量；有 active 预留时冻结检查并释放剩余预留给可用量（按物料排序更新余额、更新预留行/头），评估预警；更新订单 `cancelled`；无预留时保持原语义且不受冻结影响。
- 已在发货事务中移除旧的逐行 `available < quantity` 预检，改由余额守卫更新保证并发安全（多行同物料不再误判）。

### 3.4 预警与 Outbox

- 规则保存事务：仓库/物料存在与范围校验 → upsert（冲突更新保留 `created_by`）→ 立即评估该规则。
- `stockalert.Evaluate`：按物料排序读取 `available`（无余额按 0）→ 锁定规则行（`FOR UPDATE`）→ `low = min_qty > 0 && available < min_qty`、`high = max_qty != nil && available > max_qty`；规则停用视为两个方向均不成立。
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
- 新增/覆盖单测：`stockfreeze`（未冻结/冻结/查询错误/空标识/非法 UUID）、`stockalert`（阈值条件边界/去重排序辅助）、`glpost.PostStocktake`（零/盘盈/盘亏/组合凭证行借贷与科目）、调拨/盘点/预留/预警 app service 校验与编码生成、inventory HTTP 解析与响应格式。

### 4.2 专用库接口测试（连续两次）

命令：`pnpm test:api:stage4d1`（每次 DROP/CREATE `mlf_erp_stage4d1_test` + migrate/seed/demo，API 端口 18103，运行 `TestStage4D1`）。

| 运行 | TestStage4D1 | 包耗时 | 命令墙钟 | 结果 |
|---|---|---|---|---|
| 第一次 | 6.51s | 7.223s | 27.967s | PASS |
| 第二次 | 6.56s | 6.625s | 26.287s | PASS |

`TestStage4D1` 9 个顶层子测试全部通过：

1. `transfer_success_weighted_average_ledger_and_idempotency`：双仓不同成本建仓 → 调拨 → 源仓扣减、目标仓加权平均 `15.555556`、双向流水 `inventory_transfer`、无 GL 凭证、列表按仓库/物料过滤、详情、幂等重放同 ID/编号、同 key 异体 409 `IDEMPOTENCY_CONFLICT`。
2. `transfer_validation_atomicity_and_reserved_stock`：同仓/缺原因/未来日期/重复物料/零数量/跨组织 `WH-EAST`/超量库存校验及无副作用；预留 7 后可用 3 时调拨 4 被拒且余额不变，释放后调拨成功。
3. `stocktake_freeze_post_GL_and_cancel`：创建快照 `counting`、同仓重复 409 `STOCKTAKE_IN_PROGRESS`；冻结期间发货、预留、调拨出入、成本调整、采购收货均 409 `WAREHOUSE_FROZEN`，非冻结仓收货正常；提交盘盈 +5/盘亏 -2 后余额、流水、头/行、凭证号、`stocktake` 凭证行（1405/6402 借贷 50/40）、对账差额不变与负余额 0；重复提交/取消 409；零差异提交无凭证；取消释放冻结后调拨成功。
4. `stocktake_validation_rollback_and_closed_periods`：空仓 400 `STOCKTAKE_INVALID`；未知/重复/负/超精度行、预留保护下超额盘亏 409 `INSUFFICIENT_STOCK` 且保持 `counting` 可取消；关闭成本期间时调拨/创建盘点 409 `COST_PERIOD_CLOSED` 并重开恢复；关闭 GL 期间时提交 409 `PERIOD_CLOSED`、回滚保持 `counting`、无凭证/余额变化，重开 GL 后提交成功。
5. `reservation_lifecycle_blocks_oversell_and_consumes_on_shipment`：预留 6（`reserved=6, available=4`）、幂等重放、同 key 异体冲突、重复预留 409；订单 B 发货 5 被 409 `INSUFFICIENT_STOCK` 阻止且无发货单；订单 A 分两次发货（2+4）消耗预留：余额 `8/4/4 → 4/0/4`、预留行剩余/消耗与头 `consumed`、订单状态 `partially_shipped → shipped`；订单 B 剩余 1 可再次预留并释放；无预留订单 C 发货按可用量成功。
6. `reservation_release_cancel_validation_and_freeze`：冻结期间释放预留/取消带预留订单均 409 `WAREHOUSE_FROZEN` 且状态/余额不变；无预留订单冻结时取消成功；取消盘点后释放成功（`released/released_at/by`、行 `released_qty=4`）；再次释放 409；订单取消自动释放预留并恢复余额；草稿/已提交/不存在/超库存校验与无副作用。
7. `stock_alerts_rules_evaluation_dedup_and_resolution`：规则范围外无预警；发货降至 4 触发 low（含规则/阈值/可用量字段）；再发货至 3 更新同一 active 预警不重复；收货至 18 解决 low 并触发 high；再发货至 4 解决 high 并新建 low；降低 min 解决；提高 min 再次触发；停用规则解决并出现在 `active=false` 规则列表；调拨与预留触发/更新低库存；空余额规则保存即触发 `available=0`；清理预留。
8. `alert_rule_validation_and_filters`：负 min、max<min、超精度 400 `ALERT_RULE_INVALID`；不存在仓库/物料 404；非法预警过滤 400。
9. `concurrency_idempotency_permissions_and_audit`：两并发调拨仅 1×201 + 1×409 `INSUFFICIENT_STOCK`，源/目标余额与持久化单据正确；两并发创建盘点仅 1×201 + 1×409 `STOCKTAKE_IN_PROGRESS`；两并发预留同订单仅 1×201 + 1×409 `RESERVATION_EXISTS`；盘点提交幂等重放与异体冲突且仅 1 次流水；盘点取消幂等重放；`demo_dept` 新端点全部 403、匿名 401；审计日志含 6 个新写动作且无遗留 counting/异常。

### 4.3 干净库 Stage 3B–4D1 全链路

数据库：`mlf_erp_stage4d1_clean`；迁移 1..35 + seed + demo；独立 API 端口 18098；`APP_ENV=test DB_ENABLED=true DATABASE_URL=postgres://mlf:mlf@localhost:5432/mlf_erp_stage4d1_clean?sslmode=disable TEST_API_BASE_URL=http://localhost:18098`。

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，包耗时 `80.189s`，命令墙钟 `82.066s`，20 个顶层测试全部通过：
Stage3B 2.21s、3BAnonymous 0.00s、3C 1.04s、3D 3.64s、3E 0.64s、3F 1.62s、3G 0.87s、3H 2.15s、3I 3.37s、3J 13.07s、3K 7.18s、4A 1.52s、4B2A 6.18s、4B2B 8.22s、4B2C 12.35s、4B 3.06s、4C2 2.11s、4C2B 0.80s、4C 3.70s、4D1 6.39s。

说明：首次干净库运行中 `TestStage4C/adjustment_validation` 因新增 `stockfreeze` 对 `warehouse_id="not-a-uuid"` 执行 SQL UUID 转换返回 500 而失败；已在 `5704592` 让 `stockfreeze` 跳过非法 UUID（交由业务层返回 400 `ADJUSTMENT_INVALID`）并补单测，随后完整重置干净库重跑通过。

### 4.4 数据核对（干净库测试结束后）

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 35，`dirty=false` |
| 余额不变量违反（`available <> on_hand - reserved` 或任一列/均价为负） | 0 |
| 调拨单数 / 双向流水数量金额不一致 | 6 / 0 |
| 盘点状态 | `posted` 4、`cancelled` 6、`counting` 0 |
| 已提交盘点头盘盈亏与流水金额不一致 / 非零差异缺凭证号 | 0 / 0 |
| `stocktake` GL 凭证（总数 / posted） / 借贷不平 | 3 / 3 / 0 |
| 预留状态 | `consumed` 1、`released` 7、`active` 0 |
| 预留行 `remaining+consumed+released <> quantity` | 0 |
| `reserved <> 0` 的余额行 / active 剩余与余额 reserved 不一致 | 0 / 0 |
| 预警状态 | `active` 2、`resolved` 4；活动预警同规则/方向重复 0 |
| 预警规则 | 启用 3、停用 1 |
| Outbox 事件 | `inventory.stock_alert.triggered` 6、`inventory.stock_alert.resolved` 4（全部 `pending`） |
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
- `pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`：通过（Vite 构建仅既有 chunk 体积提示）。
- OpenAPI YAML 经 `goccy/go-yaml` 解析校验通过。

---

## 5. SDK / OpenAPI / 前端

- OpenAPI 版本 `1.10.0`，新增 16 个 paths 与 25+ schemas，补充 Stage 4D-1 说明、权限、错误码；修正 `InventoryBalance.avg_cost`、`InventoryTransaction.direction`（`in/out/adjust`）与 `biz_type` 枚举。
- SDK `packages/sdk/src/inventory.ts`：新增 `InventoryTransfer(Line)`、`InventoryStocktake(Line)`、`InventoryReservation(Line)`、`InventoryAlertRule`、`InventoryStockAlert` 与对应 Input 类型；`inventoryApi` 新增 transfers/transfer/createTransfer、stocktakes/stocktake/createStocktake/postStocktake/cancelStocktake、reservations/reservation/createReservation/releaseReservation、alertRules/saveAlertRule/stockAlerts；全部写方法支持 `idempotencyKey`。
- 前端：
  - `/inventory/transfers`：列表/筛选/详情/新建（日期、源/目标仓库、原因、备注、物料行与源仓可用量查询、数量金额提示、确认与幂等提交）。
  - `/inventory/stocktakes`：列表/筛选/详情/新建；计数中可录入实盘数量、提交盘点（确认、幂等）或取消盘点（释放冻结）；显示盘盈亏金额、凭证号、差异行。
  - `/inventory/reservations`：列表/筛选/详情；选择已审核/部分发货订单新建预留；有效预留可释放（确认、幂等）；展示预留/剩余/已消耗/已释放。
  - `/inventory/alerts`：活动/历史预警筛选列表 + 预警规则列表/筛选/新建或编辑（仓库、物料、最低/最高阈值、启用开关、幂等保存）。
  - 库存流水显示 `adjust` 方向与业务类型中文标签（含调拨/盘点盘盈亏）。
  - 销售订单发货弹窗加载订单 active 预留并把本方剩余预留计入可发数量校验，避免误拦截本方预留库存。
- 路由/菜单/权限门与 `check-frontend.mjs` 断言同步。

---

## 6. 已知限制

- 调拨首期仅同组织，不生成 GL；不支持反向/冲销单，需重新发起反向调拨。
- 盘点为按仓库整体冻结；提交要求 `on_hand` 与快照一致（否则 `STOCKTAKE_STALE`）；不支持部分行/循环/动态盘点；冻结期间创建盘点单不检查自身冻结，其他仓库操作不受影响。
- 预留由显式 API 创建，不随订单审批自动创建；按整单剩余量创建，同订单仅一个 active；不支持部分行/修改数量；订单取消仅在存在剩余预留时受冻结影响；订单取消仍不允许已发货（含部分发货）订单。
- 预警仅写入 Outbox 事件与查询 API，未实现投递 worker/通知 UI；阈值基于 `available`；规则配置为仓库+物料级单一最低/最高阈值。
- 批次/序列号/保质期/FEFO 留待 Stage 4D-2。
- 测试库为单租户（默认租户），租户隔离沿用 `tenant_id` 过滤与 `demo_dept` 权限/数据范围断言；跨租户端到端未单独构造第二租户。
- 未新增审批流程类型；调拨/盘点/预留/预警均即时生效，受权限、期间锁、冻结、幂等与审计约束。

---

## 7. 复审记录

待规格复审与质量复审完成后回填结论与修复提交。

---

## 8. 验收对照

- [x] 调拨同组织原子执行、成本加权、流水完整、无 GL；跨组织/冻结/期间/库存不足正确拒绝。
- [x] 盘点创建快照+冻结、提交差异调整/流水/盘盈盘亏凭证/对账一致、取消释放冻结；异常整体回滚。
- [x] 订单预留减少 available 防超卖；发货消耗、取消/显式释放归还；无预留流程保持旧行为；UI 发货计入本方预留。
- [x] 预警规则/自动评估/Outbox 事件/去重抑制/恢复再触发/规则停用完整。
- [x] SDK/OpenAPI 1.10.0/前端页面/路由/菜单/check-frontend 同步。
- [x] 单元测试、专用库接口测试两次、干净库 Stage 3B–4D1 与数据核对、静态检查全部通过。
- [ ] 最终规格/质量审核与用户审阅（复审进行中）。
- [ ] 批次/序列号/保质期（Stage 4D-2，非 4D-1 范围）。
