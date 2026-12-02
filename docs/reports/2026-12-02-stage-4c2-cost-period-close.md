# Stage 4C-2A 汇总报告：月结成本快照与期间锁账

> 日期：2026-12-02
> 分支：`stage-4c2-cost-period-close`
> 功能/测试 HEAD：`bab9728`（报告与最终审核提交前）
> 设计：`docs/superpowers/specs/2026-12-02-stage-4c2-cost-period-close-design.md`
> 计划：`docs/superpowers/plans/2026-12-02-stage-4c2-cost-period-close.md`
> 状态：开发完成；10 个专项接口子测试、Stage 4C + 4C2 专用库脚本、干净库 Stage 3B–4C2 全链路、数据核对和静态检查全部通过；最终规格审核 **SPEC COMPLIANT**、质量审核 **APPROVED**。

---

## 1. 完成范围

### 1.1 首期范围（4C-2A）

- 月结成本快照：按月冻结租户级库存成本，包含期初、入库、出库、成本调整、期末数量/价值、净 COGS、GL 1405 期末余额、GL 6401 期间净发生额及存货/COGS 差异。
- 期间报表：按年/状态列出成本期间；详情返回表头和仓库/物料明细行。
- 期间锁账：已关闭成本期间内，销售发货、采购收货、销售退货、采购退货、成本调整一律 409 `COST_PERIOD_CLOSED`，先重开。
- 幂等关闭：同一期间重复关闭返回同一快照和明细，不重复写入；重开后再关闭按最新库存流水重建快照。
- 重开：原因必填；重开恢复库存反写并记录 `reopened_at/by/reason`。
- 权限、审计、SDK、OpenAPI、前端和接口测试。

### 1.2 非目标（4C-2B/后续）

- 自动成本差异结转凭证。
- COGS 历史重算/改写发货行成本。
- 历史成本修复工具、批量重算。
- 期间快照历史版本；重开后再关闭覆盖当前快照。
- 成本中心、标准成本、差异分析。
- 调拨、盘点、预留、批次/序列号（Stage 4D）。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计/计划 | `7f2c116` |
| 迁移 30、期间锁检查 | `7359fd1` |
| 期间关闭/重开后端 | `138942c` |
| SDK/OpenAPI/前端 | `1a07ab7` |
| 接口测试/脚本/文档/报告 | 本次提交 |

## 2. 数据模型与迁移 30

### 2.1 期间表头

`erp.inventory_cost_periods`：

- `tenant_id`、`year`、`month`（1–12）、`period_start`（月初）、`period_end`（月末）、`status`（`open/closed`）。
- `opening_value`、`inbound_value`、`outbound_value`、`adjustment_value`、`closing_value`、`cogs_amount`、`gl_inventory_value`、`gl_cogs_amount`、`inventory_difference`、`cogs_difference`，均为 `numeric(19,4)`。
- `closed_at/by`、`reopened_at/by`、`reopen_reason`、`created_at/updated_at`。
- `UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, year, month)`；月份和状态检查约束；`(tenant_id, year DESC, month DESC)` 索引。

### 2.2 期间明细

`erp.inventory_cost_period_lines`：

- 按 `warehouse_id + material_id` 保存 `opening_qty/value`、`inbound_qty/value`、`outbound_qty/value`、`adjustment_value`、`closing_qty/value`、`cogs_amount`。
- 数量 `numeric(19,6)`，金额 `numeric(19,4)`；表头级联删除。
- `UNIQUE (tenant_id, period_id, warehouse_id, material_id)`。

### 2.3 权限与审计

- 新增 `inventory.cost.close`（关闭/重开），迁移 30 和 seed 为 admin 授权；读取快照继续使用 `inventory.cost.read`。
- 关闭审计 `inventory.cost_period.close`，重开审计 `inventory.cost_period.reopen`，资源 `inventory_cost_period`，记录返回快照。

## 3. 库存流水日期口径

月结快照按库存流水 `occurred_at` 重建。4C-2A 将新写入统一到单据日期当天 12:00（UTC 存储）：

| 单据 | 日期字段 | 写入值 |
|---|---|---|
| 销售发货 | `shipment_date` | 当天 12:00 |
| 采购收货 | `receipt_date` | 当天 12:00 |
| 销售退货 | `return_date` | 当天 12:00 |
| 采购退货 | `return_date` | 当天 12:00 |
| 成本调整 | `adjustment_date` | 当天 12:00 |

SQL 使用 `($n::date + time '12:00')`。历史数据可能仍是 `now()`，本阶段不回填、不重算；干净库和新数据一致。

## 4. 关闭、重开与锁账

### 4.1 关闭

`POST /api/v1/inventory/cost-periods/close`，body `{ "year": 2026, "month": 12 }`，权限 `inventory.cost.close`，成功返回 200。

单事务流程：

1. 校验 year/month 合法且不晚于当前 UTC 月份；未来月份 400 `BAD_REQUEST`。
2. `INSERT ... ON CONFLICT DO NOTHING` 后 `SELECT ... FOR UPDATE` 锁定期间行。
3. 已 `closed` 直接返回现有快照（幂等），不重建明细。
4. 校验 GL 期间（期间月末）存在且未关闭；关闭返回 409 `PERIOD_CLOSED`。
5. 删除旧明细，按库存流水重建：
   - 期初：`occurred_at < period_start` 的 `in/out/adjust` 数量和金额。
   - 期间：`in` 入库、`out` 出库、`adjust` 调整。
   - 期末数量 = 期初 + 入库 - 出库；期末价值 = 期初 + 入库 - 出库 + 调整。
   - 净 COGS = `sales_shipment` 出库金额 - `sales_return` 入库金额。
6. 表头合计；GL 1405 期末余额取 `voucher_date <= period_end` 的 `posted/reversed` 凭证；GL 6401 期间净发生额取 `period_start..period_end`，排除 `period_close/year_close`。
7. 计算 `inventory_difference = closing_value - gl_inventory_value`、`cogs_difference = cogs_amount - gl_cogs_amount`。
8. 置 `closed`，记录 `closed_at/by`，写审计并提交。

### 4.2 重开

`POST /api/v1/inventory/cost-periods/:id/reopen`，body `{ "reason": "..." }`，权限 `inventory.cost.close`，成功返回 200。

- 仅 `closed` 可重开；原因 trim 后必填，空原因 400 `REASON_REQUIRED`；非 closed 409 `CONFLICT`。
- 置 `open`，记录 `reopened_at/by/reason`；保留快照行，下次关闭覆盖。
- 不生成 GL 凭证；不保留历史版本。

### 4.3 期间锁账

- 平台检查 `internal/platform/costperiod.EnsureOpen`：按日期年月查询 `status='closed'` 的成本期间，命中返回 `ErrClosed`。
- 接入销售发货、采购收货、销售退货、采购退货、成本调整；在事务内、任何库存写入前调用，错误映射 409 `COST_PERIOD_CLOSED`。
- 关闭与写入并发：关闭使用行锁和唯一键串行化；已关闭后写入在事务内被拒绝并整体回滚。

## 5. API、SDK 与前端

### 5.1 API

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/cost-periods` | `inventory.cost.read` | 按年/状态列出 `{items,total}` |
| GET | `/api/v1/inventory/cost-periods/:id` | `inventory.cost.read` | 表头 + 明细 |
| POST | `/api/v1/inventory/cost-periods/close` | `inventory.cost.close` | 关闭/幂等返回 |
| POST | `/api/v1/inventory/cost-periods/:id/reopen` | `inventory.cost.close` | 带原因重开 |

- 金额 4 位、数量 6 位字符串；日期 `YYYY-MM-DD`；`closed_at/reopened_at/created_at/updated_at` 为 RFC3339；明细数组始终 `[]`。
- 错误码：400 `BAD_REQUEST`/`REASON_REQUIRED`；403 权限不足；404 `NOT_FOUND`；409 `PERIOD_CLOSED`（GL）/`COST_PERIOD_CLOSED`（库存反写）/`CONFLICT`；500 `INTERNAL`。

### 5.2 SDK/OpenAPI

- `packages/sdk/src/inventory.ts` 新增 `CostPeriodStatus`、`CostPeriodLine`、`CostPeriod`、`CloseCostPeriodInput`、`ReopenCostPeriodInput`。
- `inventoryApi` 新增 `costPeriods`、`costPeriod`、`closeCostPeriod`、`reopenCostPeriod`。
- OpenAPI `1.5.0` 新增 4 个路径、请求/响应 schema 和权限/错误说明。

### 5.3 前端

- `/inventory/cost-reports` 新增“月结成本”页签：年份选择、期间列表（月份、状态、期末价值、COGS、差异）、关闭按钮、详情抽屉、重开原因输入。
- 无 `inventory.cost.close` 时隐藏关闭/重开；关闭期间提示锁账；`COST_PERIOD_CLOSED` 显示为业务错误。

## 6. 测试结果

### 6.1 专用库接口测试

`pnpm test:api:stage4c2`（专用库 `mlf_erp_stage4c2_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18099，一次重置后运行 Stage 4C + 4C2）：

- `TestStage4C2` **10/10 PASS**：第一次 2.16s，第二次 2.15s。
- `TestStage4C` **15/15 PASS**：第一次 3.76s，第二次 3.61s。
- 包总耗时：第一次 6.965s，第二次 5.851s；两次连续运行均通过。

`TestStage4C2` 子测试：

1. `close current month creates snapshot`：关闭当前月，校验状态、表头/明细、行数学、表头合计、存货/COGS 差异；另取试算平衡表 1405 `closing` 与 6401 `period_debit - period_credit`，独立核对快照 GL 字段。
2. `close is idempotent`：重复关闭返回同一 ID/数值/明细，期间行唯一。
3. `closed period rejects inventory writes`：关闭后发货、收货、销售退货、采购退货、成本调整均 409 `COST_PERIOD_CLOSED`，流水/单据/调整/凭证/余额无变化。
4. `reopen requires reason and restores writes`：空原因 400 `REASON_REQUIRED`；重开成功且恢复成本调整；再关闭包含新调整。
5. `list and detail contract`：`{items,total}`、年/状态筛选、列表/明细 `lines` 数组、4/6 位金额数量、404/非法 ID/非法查询。
6. `permissions`：`demo_dept` 列表/详情/关闭/重开 403；admin 可读且幂等关闭。
7. `future month and GL closed`：未来月份和非法月份 400；GL 关闭时成本关闭 409 `PERIOD_CLOSED`，成本期间保持 open；恢复 GL。
8. `snapshot COGS matches source`：受控物料发货 40、退货 10，快照行 COGS = 30；期初/入库/出库/期末数量和金额精确匹配；表头 COGS = 明细合计。
9. `reopen then close recomputes`：重开、成本调整、再关闭；同一期间 ID，调整/期末价值按调整额更新，COGS 不变，期间行唯一。
10. `empty month serializes empty lines`：关闭无库存流水的 2020-01，关闭/详情响应均返回 `lines: []` 而非省略或 `null`，表头金额为 0；随后重开清理。

> 说明：Go 测试文件按文件名排序，`stage4c2_test.go` 在 `stage4c_test.go` 之前执行。`TestStage4C2` 结束时会重开当前成本期间，避免后续 `TestStage4C` 的库存写入被锁；关闭/重开行为已在子测试内断言。

### 6.2 干净库 Stage 3B–4C2 全链路

数据库 `mlf_erp_stage4c2_clean`；迁移 30、seed、demo、API（端口 18098）：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，包耗时 `48.364s`。

- Stage 3B、3BAnonymous、3C、3D、3E、3F、3G、3H、3I、3J、3K、4A、4B、4C2、4C 全部通过。
- `TestStage4C2` 2.30s，10/10；`TestStage4C` 4.25s，15/15。
- 全链路结束后通过 API 重新关闭当前成本期间，用于数据核对。

### 6.3 数据核对

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 30，`dirty = false` |
| 成本期间 | 2 行：2026-12 `closed`（10 行明细）；2020-01 `open`（空期间测试清理后保留，0 行） |
| 期间明细行 | 10 |
| 表头 vs 明细合计 | 两个期间期初/入库/出库/调整/期末/COGS 差额均为 `0.0000` |
| 重复 `(tenant_id, year, month)` | 0 |
| 新销售/采购/退货/调整流水日期 | `occurred_at::date` 与单据日期不一致 0 条（5 类） |
| 关闭期间写入 | 关闭后创建的销售发货/采购收货/销售退货/采购退货/成本调整单据 0 条 |
| 负库存余额 | 0 |
| 库存估值 vs GL 1405 | 13829.9957 vs 13829.9964，差额 `-0.0007`（容差 0.01 内） |
| 期间 `inventory_difference` | 两个期间均 `0.0000` |
| 期间 `cogs_difference` | 两个期间均 `0.0000` |

> 库存流水 `occurred_at` 统一为单据日期 12:00，而 `closed_at` 是关闭时刻，因此不能用 `occurred_at > closed_at` 判断反写；数据核对改用来源单据 `created_at > closed_at`，5 类单据均为 0。

### 6.4 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go test ./... -count=1` | 全部包通过 |
| `go vet ./...` | 通过 |
| `go vet -tags=integration ./tests/api` | 通过 |
| `npx -y yaml@2 valid api/openapi.yaml` | 通过 |
| `pnpm typecheck:web` | 通过 |
| `pnpm test:frontend` | `Frontend completeness check passed.` |
| `pnpm build:web` | 通过（仅既有 chunk-size 警告） |
| `git diff --check` | 通过（仅 Git LF→CRLF 提示） |

## 7. 代码审核

- 最终规格审核：**SPEC COMPLIANT**。审核确认迁移 30、库存流水单据日期口径、5 条写路径的期间锁、幂等关闭/重开、快照数学、GL 1405/6401 对照、API/SDK/前端和测试均符合设计。
- 最终质量审核：**APPROVED**，无阻塞问题。审核确认：期间快照 SQL、锁顺序、日期边界、重开覆盖语义和测试数据核对均正确；遗留项仅为已文档化的并发窗口和前月回填限制。
- 审核中补齐：所有期间响应 `lines` 始终为 `[]`（含空月份）；GL 差异用 trial balance 独立对照；报告补充“后期关闭不冻结前期 open 月份”和关闭并发窗口限制。

## 8. 已知限制

- 成本差异自动结转、COGS 历史重算、历史成本修复工具和期间快照版本历史在 4C-2B。
- 历史 `now()` 库存流水可能落在错误期间；本阶段只统一新写入，不回填历史。
- 重开不生成 GL 凭证；再次关闭覆盖快照，不保留版本历史。
- 期间差异只是报告值，不自动过账。
- GL 库存科目为租户/组织级；期间明细按仓库/物料，差异不能直接追到 GL 分录。
- 关闭前需避免并发库存写入；当前通过期间行锁和“关闭后拒绝写入”保证一致性，但关闭事务与已开始的库存写入之间没有共享锁，并发窗口内仍可能漏记快照，也未实现长事务排队提示。
- 关闭较晚月份不会自动冻结较早的 open 月份；回填到较早 open 月份的库存写入仍会被允许，导致期间链不连续。需要按月份顺序关闭，才能得到可追溯的冻结链。
- 测试库为单租户；租户隔离通过 `tenant_id` 和部门用户权限断言覆盖，不是双租户端到端测试。
- 专用脚本和干净库均依赖本地 Docker PostgreSQL；干净库全链路耗时约 1 分钟。
