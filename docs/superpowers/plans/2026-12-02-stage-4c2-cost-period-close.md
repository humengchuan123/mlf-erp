# Stage 4C-2A 月结成本快照与期间锁账 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 增加月度成本快照、期间成本报表、幂等关闭/重开，并在已关闭成本期间拒绝库存反写。

**Architecture:** 迁移 30 建 `inventory_cost_periods`/`lines`；平台 `costperiod` 检查已关闭期间；库存流水统一使用单据日期；`inventory` 模块新增 period domain/app/infra/http；销售/采购/退货/成本调整接入期间检查；前端在成本报表页增加“月结成本”页签。

**Tech Stack:** Go 1.25 + Gin + pgx + PostgreSQL + shopspring/decimal；Vue 3 + TypeScript + Element Plus。

**Design:** `docs/superpowers/specs/2026-12-02-stage-4c2-cost-period-close-design.md`

---

## 0. 关键决策

- 4C-2A 只做快照/报表/锁账/幂等关闭/重开；差异结转和 COGS 历史重算在 4C-2B。
- 关闭要求 GL 期间未关闭；关闭后库存反写 409 `COST_PERIOD_CLOSED`。
- 重开带原因，状态回 open；下次关闭覆盖快照，不生成 GL 凭证。
- 库存流水 `occurred_at` 统一为单据日期 12:00。
- 关闭幂等：已关闭再关闭返回现有快照（200）。

## 1. 文件结构

**Create:**
- `db/migrations/000030_cost_period_close.up.sql` / `.down.sql`
- `internal/platform/costperiod/checker.go` / `checker_test.go`
- `internal/modules/inventory/domain/cost_period.go`
- `internal/modules/inventory/app/cost_period_service.go`
- `internal/modules/inventory/infra/postgres/cost_period_repository.go`
- `internal/modules/inventory/http/cost_period_handler.go`
- `tests/api/stage4c2_test.go`
- `scripts/test/stage4c2-api.ps1`
- `docs/reports/2026-12-02-stage-4c2-cost-period-close.md`

**Modify:**
- `db/migrations/README.md`
- `cmd/seed/main.go`（权限）
- `cmd/api/main.go`（装配）
- `internal/modules/gl/domain/voucher.go`（如需期间快照凭证类型；4C-2A 不生成，可跳过）
- 库存流水日期：`internal/modules/sales/infra/postgres/repository.go`、`return_repository.go`、`internal/modules/purchase/infra/postgres/order_repository.go`、`return_repository.go`
- 期间检查：上述 4 个仓储 + `internal/modules/inventory/infra/postgres/cost_repository.go`
- 错误映射：`internal/modules/sales/http/handler.go`、`purchase/http/handler.go`、`inventory/http/cost_handler.go`
- `packages/sdk/src/inventory.ts`
- `api/openapi.yaml`
- `apps/web/src/views/inventory/CostReportView.vue`
- `scripts/test/check-frontend.mjs`
- `package.json`
- `README.md`、`internal/modules/inventory/README.md`、路线图
- `tests/api/stage4c_test.go`（如需兼容日期口径）

---

## 2. Task 1：迁移 30、日期口径、期间检查

### 2.1 迁移 30

表/约束/索引按设计 §3。权限：

```sql
INSERT INTO erp.permissions (code, name, module, type) VALUES
('inventory.cost.close', '关闭成本期间', 'inventory', 'api')
ON CONFLICT (code) DO NOTHING;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.cost.close'
FROM erp.roles r WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
```

Down：存在已关闭期间时拒绝；删除两表/权限。

### 2.2 seed

`permissions` 增加 `inventory.cost.close`；admin 自动获得全部权限。

### 2.3 库存流水日期

将 4 处 `occurred_at` 从 `now()` 改为 `($n::date + time '12:00')`：

- 销售发货：`shipment.ShipmentDate`
- 采购收货：`receipt.ReceiptDate`
- 销售退货：`ret.ReturnDate`
- 采购退货：`ret.ReturnDate`
成本调整已使用该口径。

### 2.4 平台检查

`internal/platform/costperiod/checker.go`：

```go
var ErrClosed = errors.New("cost period is closed")

type Querier interface {
    QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func EnsureOpen(ctx context.Context, q Querier, tenantID string, date time.Time) error {
    if date.IsZero() { date = time.Now() }
    var closed bool
    err := q.QueryRow(ctx, `
        SELECT EXISTS (
            SELECT 1 FROM erp.inventory_cost_periods
            WHERE tenant_id = $1 AND year = $2 AND month = $3 AND status = 'closed'
        )`, tenantID, date.Year(), int(date.Month())).Scan(&closed)
    if err != nil { return err }
    if closed { return ErrClosed }
    return nil
}
```

单元测试用 fake `pgx.Row`（或接口抽象）覆盖 closed/open/error。若 fake 成本高，可改为 `func isClosed(...)` 纯函数测试 + SQL 集成覆盖。

接入 5 处：在事务内、库存写入前调用。错误映射 409 `COST_PERIOD_CLOSED`。

## 3. Task 2：成本期间 domain/app/repo/http

### 3.1 Domain

`cost_period.go`：
- `CostPeriod`：ID/TenantID/Year/Month/PeriodStart/End/Status/OpeningValue/InboundValue/OutboundValue/AdjustmentValue/ClosingValue/COGSAmount/GLInventoryValue/GLCogsAmount/InventoryDifference/COGS方Difference/ClosedAt/ClosedBy/ReopenedAt/ReopenedBy/ReopenReason/CreatedAt/UpdatedAt/Lines。
- `CostPeriodLine`：WarehouseID/Name、MaterialID/Code/Name、OpeningQty/Value、InboundQty/Value、OutboundQty/Value、AdjustmentValue、ClosingQty/Value、COGSAmount。
- `CostPeriodRepository`：List/Get/Close/Reopen。
- 错误：ErrNotFound/ErrInvalidInput/ErrPeriodClosed/ErrConflict/ErrReasonRequired。

### 3.2 App

`CostPeriodService`：
- `List(ctx, year)` -> repo.List。
- `Get(ctx, id)`。
- `Close(ctx, year, month)`：校验月份/未来月份；调用 repo.Close。
- `Reopen(ctx, id, reason)`：原因必填；repo.Reopen。

### 3.3 Repository

`Close` 单事务：
- `INSERT ... ON CONFLICT DO NOTHING`；`SELECT ... FOR UPDATE`。
- 已 closed -> 读取详情返回（幂等）。
- `glpost.CheckPeriodOpen(ctx, tx, tenantID, periodEnd)`；关闭 -> ErrPeriodClosed。
- 删除旧 lines；按库存流水重建（SQL 聚合）：
  - 期初/期间内 in/out/adjust 按 warehouse/material 聚合。
  - 期初：`occurred_at < period_start`；期间：`>= period_start AND < period_end + 1 day`。
  - closing_qty = opening_qty + inbound_qty - outbound_qty；closing_value = opening_value + inbound_value - outbound_value + adjustment_value。
  - cogs：`biz_type='sales_shipment'` 出库金额 - `biz_type='sales_return'` 入库金额。
- 表头合计。
- GL 1405 期末：posted/reversed，voucher_date <= period_end。
- GL 6401 期间：posted/reversed，period_start <= date <= period_end，`voucher_type NOT IN ('period_close','period_close_reversal','year_close')`。
- differences。
- status closed / closed_at/by；commit。

`Reopen` 单事务：`SELECT FOR UPDATE`；必须 closed；原因必填；status open/reopened_at/by/reason；commit。

`List/Get` join names，数组非 nil。

### 3.4 HTTP

`RegisterCostPeriod(group, service, audit, log)`：
- GET `/inventory/cost-periods` `inventory.cost.read`
- GET `/inventory/cost-periods/:id` `inventory.cost.read`
- POST `/inventory/cost-periods/close` `inventory.cost.close`
- POST `/inventory/cost-periods/:id/reopen` `inventory.cost.close`

DTO：金额 4dp、数量 6dp、日期、状态；close body `{year,month}`；reopen body `{reason}`；关闭成功 200（幂等）或 201；重开 200。审计 `inventory.cost_period.close/reopen`。

错误映射：ErrPeriodClosed -> 409 `PERIOD_CLOSED`（GL）或 `COST_PERIOD_CLOSED` 由 costperiod 检查；ErrConflict -> 409；ErrReasonRequired -> 400 `REASON_REQUIRED`；ErrInvalidInput -> 400。

### 3.5 装配

`cmd/api` 创建 `inventoryCostPeriodRepository/service`，`RegisterCostPeriod`。

## 4. Task 3：SDK/OpenAPI/前端

- SDK 类型 `CostPeriod`、`CostPeriodLine`、`CloseCostPeriodInput`；方法 `costPeriods({year})`、`costPeriod(id)`、`closeCostPeriod({year,month})`、`reopenCostPeriod(id,{reason})`。
- OpenAPI 1.5.0，4 个路径 + schema + 权限/错误。
- 成本报表页新增“月结成本”页签：
  - 年份选择、期间列表、关闭按钮（`inventory.cost.close`）、详情抽屉、重开原因。
  - 显示期初/入库/出库/调整/期末/COGS/GL 差异/状态。
  - 关闭后提示锁账；错误 `COST_PERIOD_CLOSED` 显示。
- check-frontend 断言。

## 5. Task 4：测试、脚本、文档、干净库、报告

### 5.1 测试

`tests/api/stage4c2_test.go`，`TestStage4C2`：
1. 关闭当前月；快照状态/合计/行。
2. 幂等关闭。
3. 关闭后发货/收货/销售退货/采购退货/成本调整 409 `COST_PERIOD_CLOSED` 且无副作用。
4. 重开原因必填；重开后反写恢复；再次关闭新快照。
5. 列表/详情契约/权限/404/非法月份。
6. 快照数学：期初+入库-出库=期末数量；调整影响价值；COGS 与发货/退货一致。
7. GL 差异与查询一致。
8. 未来月份 400；GL 期间关闭 409 `PERIOD_CLOSED`。

脚本 `stage4c2-api.ps1`：DB `mlf_erp_stage4c2_test`，端口 18099；先跑 Stage 4C 再 Stage 4C2（同一重置库），或只跑 4C2 但自行准备库存。`package.json` 增加 `test:api:stage4c2`。

### 5.2 干净库

`mlf_erp_stage4c2_clean`，迁移 30，Stage 3B–4C2 全链路；数据核对：期间快照/明细/合计、锁账、无负库存、GL 差异。

### 5.3 文档/报告

README、inventory README、路线图、报告 `docs/reports/2026-12-02-stage-4c2-cost-period-close.md`；最终审核后回填。

## 6. 验收清单

- [ ] 快照期初/入库/出库/调整/期末/COGS 关系正确。
- [ ] 重复关闭幂等。
- [ ] 关闭后反写 409 且无副作用；重开恢复。
- [ ] GL 期间关闭拒绝。
- [ ] 列表/详情/权限/审计。
- [ ] SDK/OpenAPI/前端。
- [ ] Stage 3B–4C2 干净库。
- [ ] 用户审阅。

## 7. 已知限制

- 差异结转/COGS 重算/历史修复在 4C-2B。
- 历史 `now()` 流水日期可能不准确。
- 重开覆盖快照，无版本历史；不生成 GL 凭证。
- GL 库存科目组织级；期间明细仓库/物料。
- 单租户测试库；关闭前需避免并发写。
