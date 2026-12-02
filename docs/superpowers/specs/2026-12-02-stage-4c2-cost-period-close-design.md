# Stage 4C-2A 月结成本快照与期间锁账设计

> 日期：2026-12-02
> 分支：`stage-4c2-cost-period-close`
> 范围：4C-2A（月结成本快照、期间报表、关账后拒绝库存反写、幂等关闭/重开）
> 后续：4C-2B（成本差异结转、COGS 重算调整、历史成本修复工具）
> 关联：`docs/superpowers/specs/2026-12-01-stage-4c-cost-accounting-design.md`

---

## 1. 目标

在 4C-1 成本调整/估值/对账基础上补齐月结成本：

- 按月冻结库存成本快照：期初、入库、出库、成本调整、期末数量/价值、COGS。
- 期间成本报表：按月/仓库/物料查看期初、入库、出库、调整、期末、COGS。
- 月结幂等：同一期间重复关闭返回同一快照，不重复计算/副作用。
- 关账后拒绝反写：已关闭成本期间内，销售发货、采购收货、销售/采购退货、成本调整一律 409，先重开。
- 重开：带原因重开已关闭期间；重开后允许反写，再次关闭重新生成快照。
- 重跑结果一致：相同数据重复关闭得到相同结果；关闭期间无并发写入。
- 权限、审计、SDK/OpenAPI/前端和接口测试完整。

## 2. 非目标（4C-2B）

- 自动成本差异结转凭证（存货估值 vs GL 的差额自动过账）。
- COGS 历史重算/改写发货行成本。
- 历史成本修复工具、批量重算。
- 成本中心/标准成本/差异分析。
- 期间快照的历史审计版本（重开后再关闭覆盖当前快照）。

## 3. 数据模型（迁移 30）

### 3.1 `erp.inventory_cost_periods`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uuid PK | |
| `tenant_id` | uuid NOT NULL | |
| `year` | integer NOT NULL | |
| `month` | integer NOT NULL | 1–12 |
| `period_start` | date NOT NULL | 月初 |
| `period_end` | date NOT NULL | 月末 |
| `status` | text NOT NULL | `open` / `closed` |
| `opening_value` | numeric(19,4) NOT NULL DEFAULT 0 | 期初库存价值 |
| `inbound_value` | numeric(19,4) NOT NULL DEFAULT 0 | 入库价值 |
| `outbound_value` | numeric(19,4) NOT NULL DEFAULT 0 | 出库价值 |
| `adjustment_value` | numeric(19,4) NOT NULL DEFAULT 0 | 成本调整净额 |
| `closing_value` | numeric(19,4) NOT NULL DEFAULT 0 | 期末库存价值 |
| `cogs_amount` | numeric(19,4) NOT NULL DEFAULT 0 | 期间净 COGS（发货 - 销售退货） |
| `gl_inventory_value` | numeric(19,4) NOT NULL DEFAULT 0 | GL 1405 期末余额 |
| `gl_cogs_amount` | numeric(19,4) NOT NULL DEFAULT 0 | GL 6401 期间净发生额 |
| `inventory_difference` | numeric(19,4) NOT NULL DEFAULT 0 | `closing_value - gl_inventory_value` |
| `cogs_difference` | numeric(19,4) NOT NULL DEFAULT 0 | `cogs_amount - gl_cogs_amount` |
| `closed_at` | timestamptz NULL | |
| `closed_by` | uuid NULL | |
| `reopened_at` | timestamptz NULL | |
| `reopened_by` | uuid NULL | |
| `reopen_reason` | text NOT NULL DEFAULT '' | |
| `created_at` / `updated_at` | timestamptz | |

约束/索引：

- `UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, year, month)`。
- `CHECK (month BETWEEN 1 AND 12)`、`CHECK (status IN ('open','closed'))`。
- 索引 `(tenant_id, year DESC, month DESC)`。

### 3.2 `erp.inventory_cost_period_lines`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uuid PK | |
| `tenant_id` | uuid NOT NULL | |
| `period_id` | uuid NOT NULL | |
| `warehouse_id` | uuid NOT NULL | |
| `material_id` | uuid NOT NULL | |
| `opening_qty` / `opening_value` | numeric(19,6) / numeric(19,4) | 期初 |
| `inbound_qty` / `inbound_value` | numeric | 期间入库 |
| `outbound_qty` / `outbound_value` | numeric | 期间出库 |
| `adjustment_value` | numeric(19,4) | 期间成本调整净额 |
| `closing_qty` / `closing_value` | numeric | 期末 |
| `cogs_amount` | numeric(19,4) | 该物料期间净 COGS |
| `created_at` | timestamptz | |

约束：FK `(tenant_id, period_id)` -> header ON DELETE CASCADE；`UNIQUE (tenant_id, period_id, warehouse_id, material_id)`。

### 3.3 权限

- 新增 `inventory.cost.close`（关闭/重开成本期间）；迁移和 seed 为 admin 授权。
- 读取期间快照使用 `inventory.cost.read`。

## 4. 库存流水日期口径

月结快照按库存流水 `occurred_at` 重建。4C-1 只有成本调整使用单据日期，销售/采购仍用 `now()`。本阶段统一：

- 销售发货：`shipment_date` 当天 12:00。
- 采购收货：`receipt_date` 当天 12:00。
- 销售退货：`return_date` 当天 12:00。
- 采购退货：`return_date` 当天 12:00。
- 成本调整：`adjustment_date` 当天 12:00（已有）。

SQL 使用 `($n::date + time '12:00')`。历史数据可能仍是 `now()`，文档注明；干净库/新数据一致。

## 5. 期间锁账

### 5.1 关闭

`POST /api/v1/inventory/cost-periods/close` body `{ "year": 2026, "month": 12 }`，权限 `inventory.cost.close`。

流程（单事务）：

1. 校验 year/month；期间不能晚于当前 UTC 月份。
2. 查询/插入 `inventory_cost_periods` 行（`ON CONFLICT DO NOTHING`），然后 `SELECT ... FOR UPDATE`。
3. 已 `closed`：直接返回现有快照（幂等）。
4. 校验 GL 期间存在且未关闭（`glpost.CheckPeriodOpen`，期间月末）；关闭则 409 `PERIOD_CLOSED`。
5. 删除旧明细（若重开过），按库存流水重建：
   - 期初：`occurred_at < period_start` 的 `in`/`out`/`adjust` 数量和金额。
   - 期间入库：`direction='in'`；出库：`direction='out'`；调整：`direction='adjust'`。
   - 期末：期初 + 入库 - 出库；调整额加总到期初价值（数量不变）。
   - 净 COGS：`sales_shipment` 出库金额 - `sales_return` 入库金额（按仓库/物料）。
6. 表头合计；GL 1405 期末余额（`voucher_date <= period_end`，posted/reversed）；GL 6401 期间净发生额（`period_start <= voucher_date <= period_end`，排除 period_close/year_close 类型）。
7. `inventory_difference = closing_value - gl_inventory_value`；`cogs_difference = cogs_amount - gl_cogs_amount`。
8. 状态 `closed`，记录 closed_at/by；commit。

### 5.2 重开

`POST /api/v1/inventory/cost-periods/:id/reopen` body `{ "reason": "..." }`，权限 `inventory.cost.close`。

- 仅 `closed` 可重开；原因必填。
- 状态改 `open`，记录 reopened_at/by/reason；保留快照行，下次关闭覆盖。
- 不生成 GL 凭证（4C-2A 不做差异结转）。

### 5.3 拒绝反写

新增平台检查 `internal/platform/costperiod`：

```go
var ErrClosed = errors.New("cost period is closed")
func EnsureOpen(ctx context.Context, q Querier, tenantID string, date time.Time) error
```

查询该日期所在年月是否存在 `status='closed'` 的成本期间；存在返回 `ErrClosed`。

接入：

- 销售发货（`shipment_date`）
- 采购收货（`receipt_date`）
- 销售退货（`return_date`）
- 采购退货（`return_date`）
- 成本调整（`adjustment_date`）

在事务内、任何库存写入之前调用；命中返回 409 `COST_PERIOD_CLOSED`。

### 5.4 并发

- 关闭使用 `FOR UPDATE` + 唯一键，重复关闭串行并返回同一快照。
- 关闭期间与库存写入并发：库存写入先检查期间；关闭获取行锁后生成快照；已关闭后写入被拒绝。
- 关闭事务使用当前读；GL 期间未关闭，避免与 GL 关账并发。

## 6. API

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/cost-periods` | `inventory.cost.read` | 按年/状态列出期间 |
| GET | `/api/v1/inventory/cost-periods/:id` | `inventory.cost.read` | 表头 + 明细 |
| POST | `/api/v1/inventory/cost-periods/close` | `inventory.cost.close` | 关闭/幂等返回 |
| POST | `/api/v1/inventory/cost-periods/:id/reopen` | `inventory.cost.close` | 带原因重开 |

DTO：

- 表头金额 4 位/数量 6 位字符串；日期 `YYYY-MM-DD`；时间 RFC3339。
- 明细数组始终 `[]`。
- 列表 `{items,total}`。
- 关闭请求/响应；重开响应同详情。

## 7. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 400 | `BAD_REQUEST` | 非法 year/month/日期/原因空 |
| 403 | 权限不足 | 缺少 read/close |
| 404 | `NOT_FOUND` | 期间不存在 |
| 409 | `COST_PERIOD_CLOSED` | 已关闭期间发生库存反写 |
| 409 | `PERIOD_CLOSED` | GL 期间已关闭 |
| 409 | `PERIOD_NOT_FOUND`/`CONFLICT` | 期间状态冲突 |
| 500 | `INTERNAL` | 未预期错误 |

## 8. 前端

- 成本报表页新增“月结成本”页签：
  - 年份选择、期间列表（月份、状态、期末价值、COGS、差异）。
  - 关闭当前月/选定月按钮（`inventory.cost.close`）。
  - 详情抽屉：表头 + 明细（期初/入库/出库/调整/期末/COGS）。
  - 重开按钮 + 原因输入。
  - 平衡状态/差异标签；关闭期间提示“已锁账，库存反写将拒绝”。
- 路由/菜单不变（继续在成本报表页）。
- SDK `inventoryApi` 增加 `costPeriods`、`costPeriod`、`closeCostPeriod`、`reopenCostPeriod`。
- OpenAPI 1.5.0。

## 9. 测试

### 9.1 单元测试

- 快照计算：期初/入库/出库/调整/期末关系；COGS 净额；差额。
- 关闭幂等；重开原因必填；已关闭检查。

### 9.2 接口测试（`TestStage4C2`）

专用库 `mlf_erp_stage4c2_test`，端口 18099；脚本先运行 Stage 4C 再 Stage 4C2（同一重置库）。

1. 关闭当前月 -> 201/200 快照；状态 closed；明细/合计关系。
2. 幂等关闭 -> 同一 ID/数值，无重复行。
3. 关闭后发货/收货/销售退货/采购退货/成本调整 -> 409 `COST_PERIOD_CLOSED`，无副作用。
4. 重开（原因必填）-> open；反写恢复；再次关闭 -> 新快照。
5. 期间列表/详情契约、权限（read/close）、404、非法月份。
6. 快照数学：opening + inbound - outbound = closing qty；adjustment 影响 value；cogs 与发货/退货一致。
7. GL 差异：关闭时 `inventory_difference`/`cogs_difference` 与 GL 查询一致。
8. 未来月份关闭 -> 400；GL 期间关闭 -> 409 `PERIOD_CLOSED`。

### 9.3 干净库

`mlf_erp_stage4c2_clean`：迁移 30，Stage 3B–4C2 全链路；数据核对：期间快照状态/明细/合计、无负库存、期间锁生效。

## 10. 验收标准

- [ ] 月度快照包含期初/入库/出库/调整/期末/COGS，合计关系正确。
- [ ] 重复关闭幂等，结果一致。
- [ ] 关闭后库存反写被拒绝，无副作用；重开后可反写。
- [ ] 关闭要求 GL 期间未关闭；GL 关闭返回 409。
- [ ] 期间列表/详情/权限/审计完整。
- [ ] SDK/OpenAPI/前端完整。
- [ ] Stage 3B–4C2 干净库通过。
- [ ] 用户审阅通过。

## 11. 已知限制

- 自动差异结转、COGS 历史重算、历史修复工具在 4C-2B。
- 期间快照按库存流水日期重建；历史数据在日期口径统一前的 `now()` 流水可能不准确。
- 重开不生成 GL 凭证；快照覆盖，不保留版本历史。
- 对账/期间差异是报告值，不自动过账。
- GL 库存科目仍是组织级；期间明细按仓库/物料。
- 单租户测试库；期间关闭前需确保无并发写。
