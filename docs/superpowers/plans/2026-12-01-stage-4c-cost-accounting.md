# Stage 4C-1 成本调整与存货对账 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为库存模块增加可审计的成本调整单、存货估值/COGS/成本调整报表和存货-总账对账，明确负库存策略，并校验退货成本边界。

**Architecture:** 在 `inventory` 模块新增 cost domain/app/infra/http；迁移 29 建调整单表、GL 科目 `6402` 与映射；成本调整事务内锁余额、更新 `avg_cost`、写库存流水、调用 GL `PostCostAdjustment` 生成凭证；报表/对账复用库存余额、发货行和 GL 凭证。月结成本留到 4C-2。

**Tech Stack:** Go 1.25 + Gin + pgx/v5 + PostgreSQL + shopspring/decimal；Vue 3 + TypeScript + Element Plus。

**Design:** `docs/superpowers/specs/2026-12-01-stage-4c-cost-accounting-design.md`

---

## 0. 范围与关键决策

- 首期只做成本调整、成本报表、存货-GL 对账、负库存策略、退货成本校验。
- 成本调整不接审批；权限 `inventory.cost.read/write` + 原因必填 + 审计 + 不可变单据。
- 成本调整一次创建即过账，不提供编辑/删除；错误用反向调整修正。
- 调整输入为 `new_avg_cost`；系统计算 `old_value/new_value/amount`。
- 多行合计为 0 时允许（仅物料间成本重分类），不生成 GL 凭证。
- 对账为当前已过账总账口径（含未来日期凭证），按组织分组；`as_of` 仅作报表时间戳，历史期间快照留到 4C-2。
- 负库存保持禁止；采购退货若会把库存价值冲成负数，返回 409 `COST_VALUATION_NEGATIVE`。
- `POST /inventory/cost-adjustments` 接入现有幂等中间件。

## 1. 文件结构

**Create:**

- `db/migrations/000029_cost_accounting.up.sql`
- `db/migrations/000029_cost_accounting.down.sql`
- `internal/modules/inventory/domain/cost.go`
- `internal/modules/inventory/domain/cost_test.go`
- `internal/modules/inventory/app/cost_service.go`
- `internal/modules/inventory/app/cost_service_test.go`
- `internal/modules/inventory/infra/postgres/cost_repository.go`
- `internal/modules/gl/infra/postgres/posting_cost.go`
- `internal/modules/inventory/http/cost_handler.go`
- `packages/sdk/src/inventory.ts`（修改）
- `apps/web/src/views/inventory/CostAdjustmentListView.vue`
- `apps/web/src/views/inventory/CostReportView.vue`
- `tests/api/stage4c_test.go`
- `scripts/test/stage4c-api.ps1`
- `docs/reports/2026-12-01-stage-4c-cost-accounting.md`

**Modify:**

- `db/migrations/README.md`
- `cmd/seed/main.go`
- `cmd/api/main.go`
- `internal/modules/gl/domain/voucher.go`
- `internal/modules/purchase/domain/errors.go`
- `internal/modules/purchase/domain/return.go`
- `internal/modules/purchase/domain/return_test.go`
- `internal/modules/purchase/infra/postgres/return_repository.go`
- `internal/modules/purchase/http/handler.go`
- `internal/platform/idempotency/config.go`
- `packages/sdk/src/index.ts`（如需）
- `api/openapi.yaml`
- `apps/web/src/router/index.ts`
- `apps/web/src/layouts/DefaultLayout.vue`
- `scripts/test/check-frontend.mjs`
- `package.json`
- `README.md`
- `internal/modules/inventory/README.md`
- `internal/modules/gl/README.md`
- `docs/superpowers/plans/2026-11-25-audit-follow-up.md`

---

## 2. Task 1：迁移 29、GL 科目、权限、编码规则

**Files:**
- Create: `db/migrations/000029_cost_accounting.up.sql`
- Create: `db/migrations/000029_cost_accounting.down.sql`
- Modify: `db/migrations/README.md`
- Modify: `cmd/seed/main.go`

- [ ] **Step 1: 写 up 迁移**

```sql
-- Stage 4C-1: inventory cost adjustments, GL account and permissions.

CREATE TABLE erp.inventory_cost_adjustments (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    code text NOT NULL,
    adjustment_date date NOT NULL,
    reason text NOT NULL,
    total_amount numeric(19,4) NOT NULL DEFAULT 0,
    voucher_code text NOT NULL DEFAULT '',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_cost_adjustments_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_cost_adjustments_code_key UNIQUE (tenant_id, code)
);
CREATE INDEX inventory_cost_adjustments_date_idx
    ON erp.inventory_cost_adjustments (tenant_id, adjustment_date DESC);
CREATE INDEX inventory_cost_adjustments_org_idx
    ON erp.inventory_cost_adjustments (tenant_id, org_id, adjustment_date DESC);

CREATE TABLE erp.inventory_cost_adjustment_lines (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    adjustment_id uuid NOT NULL,
    line_no integer NOT NULL CHECK (line_no > 0),
    warehouse_id uuid NOT NULL,
    material_id uuid NOT NULL,
    on_hand numeric(19,6) NOT NULL,
    old_avg_cost numeric(19,6) NOT NULL,
    new_avg_cost numeric(19,6) NOT NULL,
    old_value numeric(19,4) NOT NULL,
    new_value numeric(19,4) NOT NULL,
    amount numeric(19,4) NOT NULL,
    remark text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_cost_adjustment_lines_adjustment_fk
        FOREIGN KEY (tenant_id, adjustment_id)
        REFERENCES erp.inventory_cost_adjustments (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_cost_adjustment_lines_line_key
        UNIQUE (tenant_id, adjustment_id, line_no),
    CONSTRAINT inventory_cost_adjustment_lines_item_key
        UNIQUE (tenant_id, adjustment_id, warehouse_id, material_id)
);
CREATE INDEX inventory_cost_adjustment_lines_material_idx
    ON erp.inventory_cost_adjustment_lines (tenant_id, material_id);

INSERT INTO erp.gl_accounts (
    id, tenant_id, code, name, type, direction, level, is_leaf, status
)
SELECT gen_random_uuid(), t.id, '6402', '存货成本调整', 'expense', 'debit', 2, true, 'active'
FROM erp.tenants t
ON CONFLICT (tenant_id, code) DO NOTHING;

UPDATE erp.gl_accounts child
SET parent_id = parent.id
FROM erp.gl_accounts parent
WHERE child.tenant_id = parent.tenant_id
  AND parent.code = '6400'
  AND child.code = '6402'
  AND child.parent_id IS NULL;

INSERT INTO erp.gl_account_mappings (tenant_id, key, account_code)
SELECT t.id, 'cost_adjustment', '6402'
FROM erp.tenants t
ON CONFLICT DO NOTHING;

INSERT INTO erp.permissions (code, name, module, type) VALUES
    ('inventory.cost.read', '查看成本', 'inventory', 'api'),
    ('inventory.cost.write', '管理成本调整', 'inventory', 'api')
ON CONFLICT (code) DO NOTHING;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM erp.roles r
JOIN erp.permissions p ON p.code IN ('inventory.cost.read', 'inventory.cost.write')
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;

INSERT INTO erp.code_rules (
    id, tenant_id, entity, prefix, date_pattern, separator,
    sequence_length, reset_policy, status
)
SELECT gen_random_uuid(), t.id, 'cost_adjustment', 'CA', 'yyyyMMdd', '-', 4, 'day', 'active'
FROM erp.tenants t
ON CONFLICT (tenant_id, entity) DO NOTHING;
```

- [ ] **Step 2: 写 down 迁移**

```sql
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM erp.inventory_cost_adjustments) THEN
        RAISE EXCEPTION 'cannot rollback cost accounting while cost adjustments exist';
    END IF;
END $$;

DROP TABLE IF EXISTS erp.inventory_cost_adjustment_lines;
DROP TABLE IF EXISTS erp.inventory_cost_adjustments;

DELETE FROM erp.role_permissions
WHERE permission_code IN ('inventory.cost.read', 'inventory.cost.write');
DELETE FROM erp.permissions
WHERE code IN ('inventory.cost.read', 'inventory.cost.write');
DELETE FROM erp.code_rules WHERE entity = 'cost_adjustment';
DELETE FROM erp.gl_account_mappings WHERE key = 'cost_adjustment';
DELETE FROM erp.gl_accounts a
WHERE a.code = '6402'
  AND NOT EXISTS (
      SELECT 1 FROM erp.gl_voucher_lines l
      WHERE l.tenant_id = a.tenant_id AND l.account_id = a.id
  );
```

- [ ] **Step 3: seed 增加权限、编码规则、GL 科目和映射**

`cmd/seed/main.go`：

- `permissions` 增加：

```go
{"inventory.cost.read", "查看成本", "inventory", "api"},
{"inventory.cost.write", "管理成本调整", "inventory", "api"},
```

- `defaultCodeRules` 增加：

```go
{"cost_adjustment", "CA", "yyyyMMdd", "-", 4, "day"},
```

- `seedGL` 的科目 VALUES 增加：

```go
('6402', '存货成本调整', 'expense', 'debit', 2, true),
```

- `seedGL` 的父科目 UPDATE 的 6400 分支加入 `'6402'`：

```sql
(parent.code = '6400' AND child.code IN ('6401', '6402', '6601', '6602', '6603', '6801'))
```

- `seedGL` 的映射 VALUES 增加：

```go
('cost_adjustment', '6402'),
```

- [ ] **Step 4: migrations README**

增加：

```markdown
- `000029_cost_accounting`：库存成本调整表头/行、GL 科目 `6402` 与 `cost_adjustment` 映射、`inventory.cost.read/write` 权限、`cost_adjustment` 编码规则。Down 在存在调整单时拒绝执行。
```

- [ ] **Step 5: 应用迁移并验证**

```bash
go run ./cmd/migrate -direction up
docker exec mlf-erp-dev-postgres-1 psql -U mlf -d mlf_erp -c "select version, dirty from schema_migrations;"
docker exec mlf-erp-dev-postgres-1 psql -U mlf -d mlf_erp -c "select code, name from erp.gl_accounts where code='6402'; select * from erp.gl_account_mappings where key='cost_adjustment';"
```

Expected: 版本 29 / false；6402 与映射存在。

- [ ] **Step 6: 提交**

```bash
git add db/migrations/000029_cost_accounting.up.sql db/migrations/000029_cost_accounting.down.sql db/migrations/README.md cmd/seed/main.go
git commit -m "feat(stage-4c): add cost accounting schema and GL mapping"
```

---

## 3. Task 2：成本领域模型与 app 服务

**Files:**
- Create: `internal/modules/inventory/domain/cost.go`
- Create: `internal/modules/inventory/domain/cost_test.go`
- Create: `internal/modules/inventory/app/cost_service.go`
- Create: `internal/modules/inventory/app/cost_service_test.go`

- [ ] **Step 1: 领域类型与错误**

```go
package domain

import (
    "errors"
    "time"

    "github.com/mlf-erp/mlf-erp/internal/platform/scope"
    "github.com/shopspring/decimal"
)

var (
    ErrNotFound          = errors.New("not found")
    ErrInvalidInput      = errors.New("invalid input")
    ErrReasonRequired    = errors.New("adjustment reason is required")
    ErrAdjustmentInvalid = errors.New("invalid cost adjustment")
    ErrCostValuationNegative = errors.New("cost valuation would become negative")
)

type CostAdjustment struct {
    ID             string
    TenantID       string
    OrgID          string
    Code           string
    AdjustmentDate time.Time
    Reason         string
    TotalAmount    decimal.Decimal
    VoucherCode    string
    CreatedBy      string
    CreatedAt      time.Time
    Lines          []*CostAdjustmentLine
}

type CostAdjustmentLine struct {
    ID            string
    TenantID      string
    AdjustmentID  string
    LineNo        int
    WarehouseID   string
    WarehouseName string
    MaterialID    string
    MaterialCode  string
    MaterialName  string
    OnHand        decimal.Decimal
    OldAvgCost    decimal.Decimal
    NewAvgCost    decimal.Decimal
    OldValue      decimal.Decimal
    NewValue      decimal.Decimal
    Amount        decimal.Decimal
    Remark        string
    CreatedAt     time.Time
}

type CostAdjustmentInput struct {
    AdjustmentDate time.Time
    Reason         string
    Lines          []CostAdjustmentLineInput
}

type CostAdjustmentLineInput struct {
    WarehouseID string
    MaterialID  string
    NewAvgCost  decimal.Decimal
    Remark      string
}

type ValuationRow struct {
    TenantID      string
    OrgID         string
    WarehouseID   string
    WarehouseName string
    MaterialID    string
    MaterialCode  string
    MaterialName  string
    OnHand        decimal.Decimal
    AvgCost       decimal.Decimal
    Value         decimal.Decimal
    UpdatedAt     time.Time
}

type COGSRow struct {
    ShipmentID    string
    ShipmentCode  string
    ShipmentDate  time.Time
    WarehouseID   string
    WarehouseName string
    MaterialID    string
    MaterialCode  string
    MaterialName  string
    Quantity      decimal.Decimal
    UnitCost      decimal.Decimal
    CostAmount    decimal.Decimal
    OrderID       string
    OrderCode     string
}

type OrganizationReconciliation struct {
    OrgID          string
    OrgName        string
    InventoryValue decimal.Decimal
    GLBalance      decimal.Decimal
    Difference     decimal.Decimal
    Balanced       bool
}

type Reconciliation struct {
    AsOf             time.Time
    InventoryValue   decimal.Decimal
    GLBalance        decimal.Decimal
    Difference       decimal.Decimal
    Tolerance        decimal.Decimal
    Balanced         bool
    NegativeBalances int
    Items            []*OrganizationReconciliation
}

type CostRepository interface {
    CreateCostAdjustment(ctx context.Context, filter scope.Filter, tenantID, userID string, adjustment *CostAdjustment, voucherCode string) error
    GetCostAdjustment(ctx context.Context, filter scope.Filter, tenantID, id string) (*CostAdjustment, error)
    ListCostAdjustments(ctx context.Context, filter scope.Filter, tenantID string, dateFrom, dateTo time.Time, keyword string, offset, limit int) ([]*CostAdjustment, int, error)
    ListValuation(ctx context.Context, filter scope.Filter, tenantID, warehouseID, materialID, keyword string, offset, limit int) ([]*ValuationRow, int, decimal.Decimal, error)
    ListCOGS(ctx context.Context, filter scope.Filter, tenantID string, dateFrom, dateTo time.Time, warehouseID, materialID, keyword string, offset, limit int) ([]*COGSRow, int, decimal.Decimal, error)
    Reconciliation(ctx context.Context, filter scope.Filter, tenantID string, asOf time.Time) (*Reconciliation, error)
}

// ComputeAdjustment validates and computes the value change for one line.
func ComputeAdjustment(onHand, oldAvgCost, newAvgCost decimal.Decimal) (oldValue, newValue, amount decimal.Decimal, err error) {
    if !onHand.IsPositive() || newAvgCost.IsNegative() {
        return decimal.Zero, decimal.Zero, decimal.Zero, ErrAdjustmentInvalid
    }
    oldValue = onHand.Mul(oldAvgCost).Round(4)
    newValue = onHand.Mul(newAvgCost).Round(4)
    amount = newValue.Sub(oldValue).Round(4)
    if amount.IsZero() {
        return decimal.Zero, decimal.Zero, decimal.Zero, ErrAdjustmentInvalid
    }
    return oldValue, newValue, amount, nil
}
```

- [ ] **Step 2: app 服务**

`CostService` 依赖 `domain.CostRepository` 和 `CodeGenerator`（与 purchase app 相同接口 `Next(ctx, tenantID, entity)`）。

关键逻辑：

```go
func (s *CostService) Create(ctx context.Context, input domain.CostAdjustmentInput) (*domain.CostAdjustment, error) {
    tenantID := tenantIDFrom(ctx)
    userID := userIDFrom(ctx)
    reason := strings.TrimSpace(input.Reason)
    if reason == "" {
        return nil, domain.ErrReasonRequired
    }
    if input.AdjustmentDate.IsZero() || len(input.Lines) == 0 {
        return nil, domain.ErrAdjustmentInvalid
    }
    seen := make(map[string]struct{}, len(input.Lines))
    lines := make([]*domain.CostAdjustmentLine, 0, len(input.Lines))
    for i, item := range input.Lines {
        if item.WarehouseID == "" || item.MaterialID == "" || item.NewAvgCost.IsNegative() {
            return nil, domain.ErrAdjustmentInvalid
        }
        key := item.WarehouseID + ":" + item.MaterialID
        if _, exists := seen[key]; exists {
            return nil, domain.ErrAdjustmentInvalid
        }
        seen[key] = struct{}{}
        lines = append(lines, &domain.CostAdjustmentLine{
            LineNo: i + 1, WarehouseID: item.WarehouseID, MaterialID: item.MaterialID,
            NewAvgCost: item.NewAvgCost, Remark: strings.TrimSpace(item.Remark),
        })
    }
    code, err := s.codes.Next(ctx, tenantID, "cost_adjustment")
    if err != nil {
        return nil, err
    }
    voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
    if err != nil {
        return nil, err
    }
    adjustment := &domain.CostAdjustment{
        ID: uuid.NewString(), TenantID: tenantID, Code: code,
        AdjustmentDate: input.AdjustmentDate, Reason: reason,
        CreatedBy: userID, Lines: lines,
    }
    filter := scope.FromActor(ctx, tenantID)
    if err := s.repo.CreateCostAdjustment(ctx, filter, tenantID, userID, adjustment, voucherCode); err != nil {
        return nil, err
    }
    return s.repo.GetCostAdjustment(ctx, filter, tenantID, adjustment.ID)
}
```

`userIDFrom(ctx)` 用 `auth.ActorFrom`；若为空返回 `domain.ErrInvalidInput`。`ListCostAdjustments`、`GetCostAdjustment`、`Valuation`、`COGS`、`Reconciliation` 做分页/默认日期归一化后委托仓储；`Reconciliation` 传 `time.Now()`。

- [ ] **Step 3: 单元测试**

`domain/cost_test.go`：

- `ComputeAdjustment` 上调、下调、四舍五入、零变化、负库存、负均价。
- `purchase` 负价值边界在 Task 5 单独测试。

`app/cost_service_test.go`：使用 fake repository/code generator 覆盖：

- 原因为空 -> `ErrReasonRequired`。
- 空行/负均价/重复行 -> `ErrAdjustmentInvalid`。
- 正常创建生成 CA/GL 编号并调用仓储，返回详情。
- 列表/详情/估值/COGS/对账委托参数正确。

- [ ] **Step 4: 运行测试**

```bash
gofmt -w internal/modules/inventory
go test ./internal/modules/inventory/... -count=1
go vet ./internal/modules/inventory/...
```

- [ ] **Step 5: 提交**

```bash
git add internal/modules/inventory/domain internal/modules/inventory/app
git commit -m "feat(stage-4c): add cost adjustment domain and service"
```

---

## 4. Task 3：GL 过账与 PostgreSQL 仓储

**Files:**
- Create: `internal/modules/gl/infra/postgres/posting_cost.go`
- Modify: `internal/modules/gl/domain/voucher.go`
- Create: `internal/modules/inventory/infra/postgres/cost_repository.go`

- [ ] **Step 1: GL 常量**

`internal/modules/gl/domain/voucher.go` 增加：

```go
VoucherTypeCostAdjustment = "cost_adjustment"
SourceTypeCostAdjustment  = "cost_adjustment"
```

- [ ] **Step 2: GL 过账函数**

`internal/modules/gl/infra/postgres/posting_cost.go`：

```go
package postgres

import (
    "context"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
    "github.com/shopspring/decimal"
)

type CostAdjustmentPosting struct {
    TenantID    string
    OrgID       string
    VoucherCode string
    SourceID    string
    SourceCode  string
    CreatedBy   string
    VoucherDate time.Time
    Amount      decimal.Decimal
}

func PostCostAdjustment(ctx context.Context, tx pgx.Tx, input CostAdjustmentPosting) error {
    amount := input.Amount.Round(4)
    if amount.IsZero() {
        return nil
    }
    lines := make([]postingLine, 0, 2)
    if amount.IsPositive() {
        lines = append(lines,
            postingLine{AccountKey: "inventory", Summary: "存货成本调整", Debit: amount},
            postingLine{AccountKey: "cost_adjustment", Summary: "存货成本调整", Credit: amount},
        )
    } else {
        lines = append(lines,
            postingLine{AccountKey: "cost_adjustment", Summary: "存货成本调整", Debit: amount.Abs()},
            postingLine{AccountKey: "inventory", Summary: "存货成本调整", Credit: amount.Abs()},
        )
    }
    return postVoucherTx(ctx, tx, voucherPostingInput{
        TenantID: input.TenantID, OrgID: input.OrgID, VoucherCode: input.VoucherCode,
        VoucherDate: input.VoucherDate, VoucherType: domain.VoucherTypeCostAdjustment,
        SourceType: domain.SourceTypeCostAdjustment, SourceID: input.SourceID,
        SourceCode: input.SourceCode, Memo: "成本调整 " + input.SourceCode,
        CreatedBy: input.CreatedBy, Lines: lines,
    })
}
```

- [ ] **Step 3: 仓储实现**

`internal/modules/inventory/infra/postgres/cost_repository.go` 使用 `*pgxpool.Pool`，构造函数 `NewCostRepository(db)`。

**CreateCostAdjustment：**

1. `tx.Begin`；defer rollback。
2. 按 `warehouse_id, material_id` 排序副本。
3. 每行：
   - 查仓库组织：

```sql
SELECT org_id::text FROM erp.warehouses
WHERE tenant_id = $1 AND id = $2
```

   - 查物料存在：

```sql
SELECT EXISTS (
    SELECT 1 FROM erp.materials WHERE tenant_id = $1 AND id = $2
)
```

   - 锁余额：

```sql
SELECT on_hand::text, avg_cost::text
FROM erp.inventory_balances
WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
FOR UPDATE
```

   - 无余额 -> `domain.ErrAdjustmentInvalid`（库存 0 不能调整）。
   - 仓库组织必须一致；首行设置 `adjustment.OrgID`。
   - `domain.ComputeAdjustment` 计算；错误 -> `ErrAdjustmentInvalid`。
   - 保存行快照到内存。
4. 计算 `totalAmount`。
5. 插入表头：

```sql
INSERT INTO erp.inventory_cost_adjustments (
    id, tenant_id, org_id, code, adjustment_date, reason,
    total_amount, voucher_code, created_by
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
```

6. 对每行：

```sql
UPDATE erp.inventory_balances
SET avg_cost = $4, updated_at = now()
WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
```

```sql
INSERT INTO erp.inventory_transactions (
    id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type,
    biz_id, biz_code, quantity, unit_cost, amount, occurred_at, created_by
) VALUES (
    $1,$2,$3,$4,$5,'adjust','cost_adjustment',$6,$7,0,$8,$9,
    ($10::date + time '12:00'), $11
)
```

```sql
INSERT INTO erp.inventory_cost_adjustment_lines (
    id, tenant_id, adjustment_id, line_no, warehouse_id, material_id,
    on_hand, old_avg_cost, new_avg_cost, old_value, new_value, amount, remark
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
```

7. 若 `totalAmount` 非零，调用 `glpost.PostCostAdjustment`，传入 `adjustment.OrgID`、`voucherCode`、`adjustment.ID/Code`、`adjustment.AdjustmentDate`、`totalAmount`。成功后将 `voucherCode` 写入表头；合计 0 时清空 `voucher_code`。
8. commit。

**读取：**

- `ListCostAdjustments`：按日期范围/关键字过滤，`count(*)` + 分页；每行加载 `line_count`（子查询），不需要加载明细。
- `GetCostAdjustment`：表头 + 行 join `warehouses`、`materials`，按 `line_no` 排序；应用 scope。
- `ListValuation`：join warehouses/materials，`value = round(on_hand*avg_cost,4)`；`total` 和 `total_value` 使用相同 where 的聚合查询；应用 `scope`（复制 `appendInventoryFilters` 逻辑到 `cost_repository.go`，或调用同包函数）。
- `ListCOGS`：join `sales_shipment_lines l`、`sales_shipments s`、`sales_orders o`、`warehouses`、`materials`；日期范围按 `s.shipment_date`；应用 scope 到 `s.org_id`。
- `Reconciliation`：
  - inventory 按 `b.org_id` 分组求和 `round(on_hand*avg_cost,4)`，join organizations 取名称；应用 scope。
  - GL 按 `v.org_id` 分组求和 `l.debit-l.credit`，条件 `v.status IN ('posted','reversed')`、join 映射 `key='inventory'`；当前已过账总账包含未来日期凭证，`asOf` 只用于响应时间戳；应用 scope。
  - 负余额计数：`on_hand<0 OR reserved<0 OR available<0 OR avg_cost<0`。
  - 合并组织，计算 `difference`、`balanced = abs(difference) <= 0.01`，总计同样规则。
- 错误映射：`pgx.ErrNoRows` -> `ErrNotFound`；唯一/外键错误 -> `ErrAdjustmentInvalid`。

- [ ] **Step 4: 测试/提交**

```bash
gofmt -w internal/modules/gl internal/modules/inventory
go build ./...
go test ./internal/modules/inventory/... ./internal/modules/gl/... -count=1
go vet ./...
git add internal/modules/gl/domain/voucher.go internal/modules/gl/infra/postgres/posting_cost.go internal/modules/inventory/infra/postgres/cost_repository.go
git commit -m "feat(stage-4c): add cost repository and GL posting"
```

---

## 5. Task 4：HTTP API、幂等路径、装配

**Files:**
- Create: `internal/modules/inventory/http/cost_handler.go`
- Modify: `cmd/api/main.go`
- Modify: `internal/platform/idempotency/config.go`

- [ ] **Step 1: 路由**

`cost_handler.go`：

```go
func RegisterCost(
    group *gin.RouterGroup,
    costs *app.CostService,
    audit *systemapp.AuditService,
    log *slog.Logger,
) {
    h := &CostHandler{costs: costs, audit: audit, log: log}
    inventory := group.Group("/inventory")
    inventory.GET("/cost-adjustments", authmw.RequirePermission("inventory.cost.read"), h.listAdjustments)
    inventory.POST("/cost-adjustments", authmw.RequirePermission("inventory.cost.write"), h.createAdjustment)
    inventory.GET("/cost-adjustments/:id", authmw.RequirePermission("inventory.cost.read"), h.getAdjustment)
    inventory.GET("/valuation", authmw.RequirePermission("inventory.cost.read"), h.valuation)
    inventory.GET("/cogs", authmw.RequirePermission("inventory.cost.read"), h.cogs)
    inventory.GET("/reconciliation", authmw.RequirePermission("inventory.cost.read"), h.reconciliation)
}
```

- [ ] **Step 2: DTO 与解析**

创建请求：

```json
{
  "adjustment_date": "2026-12-01",
  "reason": "修正期初成本",
  "lines": [
    {"warehouse_id": "...", "material_id": "...", "new_avg_cost": "123.456789", "remark": ""}
  ]
}
```

- `adjustment_date` 必填，`time.Parse("2006-01-02")`；`new_avg_cost` 用 `decimal.NewFromString`；空/非法 -> 400 `BAD_REQUEST`。
- 响应金额 `StringFixed(4)`，均价 `StringFixed(6)`，数量 `StringFixed(6)`，日期 `2006-01-02`，时间 RFC3339。
- 列表 `{items,total}`；估值 `{items,total,total_value}`；COGS `{items,total,total_cost}`；对账 `{as_of,inventory_value,gl_balance,difference,tolerance,balanced,negative_balances,items}`。
- 数组始终 `[]`，不返回 null。

- [ ] **Step 3: 错误映射**

```go
case errors.Is(err, domain.ErrNotFound):
    404 NOT_FOUND
case errors.Is(err, domain.ErrReasonRequired):
    400 REASON_REQUIRED
case errors.Is(err, domain.ErrAdjustmentInvalid):
    400 ADJUSTMENT_INVALID
case errors.Is(err, gldomain.ErrPeriodClosed):
    409 PERIOD_CLOSED
case errors.Is(err, gldomain.ErrUnbalanced):
    400 UNBALANCED
case errors.Is(err, gldomain.ErrInvalidInput):
    400 BAD_REQUEST
default:
    log + 500 INTERNAL
```

- [ ] **Step 4: 审计**

`createAdjustment` 成功后 `recordAudit(c, "inventory.cost_adjustment.create", "inventory_cost_adjustment", adjustment.ID, response)`。

- [ ] **Step 5: 幂等路径与装配**

`internal/platform/idempotency/config.go` 的 `DefaultProtectedPaths` 增加：

```go
"/api/v1/inventory/cost-adjustments": {},
```

`cmd/api/main.go` 在现有 inventory 查询服务后：

```go
inventoryCostRepository := inventorypostgres.NewCostRepository(db)
inventoryCostService := inventoryapp.NewCostService(inventoryCostRepository, codeRuleService)
inventoryhttp.RegisterCost(protected, inventoryCostService, auditService, log)
```

- [ ] **Step 6: 验证/提交**

```bash
gofmt -w internal/modules/inventory/http cmd/api/main.go internal/platform/idempotency
go build ./...
go test ./... -count=1
go vet ./...
git add internal/modules/inventory/http/cost_handler.go cmd/api/main.go internal/platform/idempotency/config.go
git commit -m "feat(stage-4c): add cost adjustment API"
```

---

## 6. Task 5：采购退货成本守卫（负价值与全退残差）

**Files:**
- Modify: `internal/modules/purchase/domain/errors.go`
- Modify: `internal/modules/purchase/domain/return.go`
- Modify: `internal/modules/purchase/domain/return_test.go`
- Modify: `internal/modules/purchase/infra/postgres/return_repository.go`
- Modify: `internal/modules/purchase/http/handler.go`

- [ ] **Step 1: 领域错误与计算函数**

`errors.go` 增加：

```go
ErrCostValuationNegative = errors.New("cost valuation would become negative")
ErrCostVarianceResidual  = errors.New("cost residual requires adjustment before full return")
```

`return.go` 增加：

```go
func ComputePurchaseReturnAvgCost(onHand, avgCost, costAmount, returnQty decimal.Decimal) (decimal.Decimal, error) {
    tolerance := decimal.RequireFromString("0.0001")
    newOnHand := onHand.Sub(returnQty)
    if newOnHand.IsNegative() {
        return decimal.Zero, ErrInsufficientStock
    }
    newValue := onHand.Mul(avgCost).Round(4).Sub(costAmount.Round(4))
    if newValue.IsNegative() && newValue.Abs().GreaterThan(tolerance) {
        return decimal.Zero, ErrCostValuationNegative
    }
    if newValue.IsNegative() {
        newValue = decimal.Zero
    }
    if newOnHand.IsZero() {
        if newValue.Abs().LessThanOrEqual(tolerance) {
            return decimal.Zero, nil
        }
        if newValue.IsPositive() {
            return decimal.Zero, ErrCostVarianceResidual
        }
        return decimal.Zero, ErrCostValuationNegative
    }
    return newValue.Div(newOnHand).Round(6), nil
}
```

全部退回（`new_on_hand == 0`）时，正残差 `old_value - return_cost > 0.0001` 返回 409 `COST_VARIANCE_RESIDUAL`，要求先把剩余单位成本调整到原收货成本再退货；残差在 ±0.0001 以内视为 0；负残差仍返回 409 `COST_VALUATION_NEGATIVE`。

- [ ] **Step 2: 仓储使用**

`return_repository.go` 替换 `newAvgCost` 计算：

```go
newAvgCost, err := ComputePurchaseReturnAvgCost(oldOnHand, oldAvgCost, line.CostAmount, line.Quantity)
if err != nil {
    return nil, err
}
```

- [ ] **Step 3: HTTP 映射**

`handleError` 增加：

```go
case errors.Is(err, domain.ErrCostValuationNegative):
    httpx.Error(c, http.StatusConflict, "COST_VALUATION_NEGATIVE", "cost adjustment required before this return")
case errors.Is(err, domain.ErrCostVarianceResidual):
    httpx.Error(c, http.StatusConflict, "COST_VARIANCE_RESIDUAL", "cost adjustment required before full return")
```

- [ ] **Step 4: 单元测试**

`return_test.go` 增加：

- 正常：on_hand 10、avg 100、cost 200、return 2 -> new avg 100。
- 负价值：on_hand 1、avg 10、cost 100、return 1 -> `ErrCostValuationNegative`。
- 全部退回零残差：on_hand 2、avg 100、cost 200、return 2 -> 0。
- 全部退回正残差：on_hand 1、avg 100、cost 50、return 1 -> `ErrCostVarianceResidual`。
- 全部退回残差 0.0001 以内：cost 99.9999 -> 0，不报错。
- 舍入边界：-0.0001 允许并归零；绝对值超过 0.0001 的负残差仍返回 `ErrCostValuationNegative`。
- 退货数量超过 on_hand -> `ErrInsufficientStock`。

- [ ] **Step 5: 验证/提交**

```bash
gofmt -w internal/modules/purchase
go test ./internal/modules/purchase/... -count=1
go build ./...
pnpm test:api:stage3i
git add internal/modules/purchase/domain internal/modules/purchase/infra/postgres/return_repository.go internal/modules/purchase/http/handler.go
git commit -m "fix(stage-4c): guard purchase return cost valuation"
```

---

## 7. Task 6：SDK、OpenAPI、完整度检查

**Files:**
- Modify: `packages/sdk/src/inventory.ts`
- Modify: `packages/sdk/src/index.ts`（仅当需要）
- Modify: `api/openapi.yaml`
- Modify: `scripts/test/check-frontend.mjs`

- [ ] **Step 1: SDK 类型与方法**

`inventory.ts` 增加：

```ts
export interface CostAdjustmentLine {
  id: string
  line_no: number
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  on_hand: string
  old_avg_cost: string
  new_avg_cost: string
  old_value: string
  new_value: string
  amount: string
  remark: string
}

export interface CostAdjustment {
  id: string
  tenant_id: string
  org_id: string
  code: string
  adjustment_date: string
  reason: string
  total_amount: string
  voucher_code: string
  created_by: string
  created_at: string
  line_count: number
  lines?: CostAdjustmentLine[]
}

export interface CreateCostAdjustmentInput {
  adjustment_date: string
  reason: string
  lines: Array<{ warehouse_id: string; material_id: string; new_avg_cost: string; remark?: string }>
}

export interface InventoryValuation {
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  on_hand: string
  avg_cost: string
  value: string
  updated_at: string
}

export interface InventoryCOGS {
  shipment_id: string
  shipment_code: string
  shipment_date: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  quantity: string
  unit_cost: string
  cost_amount: string
  order_id: string
  order_code: string
}

export interface OrganizationReconciliation {
  org_id: string
  org_name: string
  inventory_value: string
  gl_balance: string
  difference: string
  balanced: boolean
}

export interface InventoryReconciliation {
  as_of: string
  inventory_value: string
  gl_balance: string
  difference: string
  tolerance: string
  balanced: boolean
  negative_balances: number
  items: OrganizationReconciliation[]
}
```

`inventoryApi` 增加：

```ts
costAdjustments(params: { date_from?: string; date_to?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<CostAdjustment>>
costAdjustment(id: string): Promise<CostAdjustment>
createCostAdjustment(input: CreateCostAdjustmentInput, idempotencyKey?: string): Promise<CostAdjustment>
valuation(params: { warehouse_id?: string; material_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryValuation> & { total_value: string }>
cogs(params: { date_from?: string; date_to?: string; warehouse_id?: string; material_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryCOGS> & { total_cost: string }>
reconciliation(): Promise<InventoryReconciliation>
```

`createCostAdjustment` 使用 `api.post(path, input, { idempotencyKey })`。

- [ ] **Step 2: OpenAPI 1.4.0**

- `info.version: 1.4.0`，描述加入 Stage 4C-1。
- 新增：

```yaml
/inventory/cost-adjustments:
  get: ... inventory.cost.read
  post: ... inventory.cost.write, Idempotency-Key header
/inventory/cost-adjustments/{id}:
  get: ... inventory.cost.read
/inventory/valuation:
  get: ... inventory.cost.read
/inventory/cogs:
  get: ... inventory.cost.read
/inventory/reconciliation:
  get: ... inventory.cost.read
```

- Schemas：`CostAdjustmentLine`、`CostAdjustment`、`CreateCostAdjustmentInput`、`InventoryValuation`、`InventoryCOGS`、`OrganizationReconciliation`、`InventoryReconciliation`，以及列表响应包装。
- 错误码：400 `REASON_REQUIRED`/`ADJUSTMENT_INVALID`、409 `PERIOD_CLOSED`/`COST_VALUATION_NEGATIVE`/`INSUFFICIENT_STOCK`。
- `POST` 增加 `Idempotency-Key` header 描述。

- [ ] **Step 3: check-frontend**

增加断言：

- SDK：`CostAdjustment`、`InventoryValuation`、`InventoryCOGS`、`InventoryReconciliation`、`costAdjustments`、`createCostAdjustment`、`/inventory/cost-adjustments`、`/inventory/valuation`、`/inventory/cogs`、`/inventory/reconciliation`。
- OpenAPI：上述路径、`CostAdjustment:`、`InventoryReconciliation:`、`Idempotency-Key`。
- 不加入 UI 断言（Task 7）。

- [ ] **Step 4: 验证/提交**

```bash
npx -y yaml@2 valid api/openapi.yaml
pnpm typecheck:web
pnpm test:frontend
pnpm build:web
git add packages/sdk/src/inventory.ts packages/sdk/src/index.ts api/openapi.yaml scripts/test/check-frontend.mjs
git commit -m "feat(stage-4c): add cost SDK and OpenAPI"
```

---

## 8. Task 7：前端成本调整与成本报表

**Files:**
- Create: `apps/web/src/views/inventory/CostAdjustmentListView.vue`
- Create: `apps/web/src/views/inventory/CostReportView.vue`
- Modify: `apps/web/src/router/index.ts`
- Modify: `apps/web/src/layouts/DefaultLayout.vue`
- Modify: `scripts/test/check-frontend.mjs`

- [ ] **Step 1: 路由/菜单**

- `/inventory/cost-adjustments`，名称 `inventory-cost-adjustments`，标题“成本调整”，权限 `inventory.cost.read`。
- `/inventory/cost-reports`，名称 `inventory-cost-reports`，标题“成本报表”，权限 `inventory.cost.read`。
- 菜单放在“库存”组，图标与现有库存菜单一致。

- [ ] **Step 2: 成本调整页**

- 列表：编号、日期、行数、合计金额、原因、凭证号、创建人/时间。
- 新建按钮仅 `inventory.cost.write` 可见。
- 新建弹窗：
  - 日期默认今天；原因必填。
  - 行编辑器：仓库/物料下拉（`systemApi` 或现有 masterdata API），选择后显示 `on_hand`/`avg_cost`（从 `inventoryApi.valuation({warehouse_id,material_id})` 或余额接口读取）；输入新均价，显示 `amount = on_hand*newAvg - on_hand*avg`。
  - 至少一行；防重复仓库+物料；新均价 >=0；提交前用 `ElMessage.warning` 校验。
  - 提交调用 `inventoryApi.createCostAdjustment(input, newIdempotencyKey())`；失败按 `shouldRetainIdempotencyKey` 处理 key；成功后刷新并提示。
- 详情抽屉：表头 + 行快照 + 凭证号。

- [ ] **Step 3: 成本报表页**

三个页签：

1. 存货估值：`inventoryApi.valuation`，筛选仓库/物料/关键字，表格 + 顶部合计。
2. 发货 COGS：`inventoryApi.cogs`，日期范围默认本月，筛选仓库/物料/关键字，表格 + 合计。
3. 存货-GL 对账：`inventoryApi.reconciliation`，按组织表格展示库存估值/GL 余额/差额/状态，顶部总计；差额超 0.01 显示红色标签。
- 加载中/空态/错误提示；`PageHeader`；`el-card`。

- [ ] **Step 4: check-frontend**

增加：

- 路由包含 `/inventory/cost-adjustments`、`/inventory/cost-reports`、`inventory.cost.read`。
- 菜单包含“成本调整”“成本报表”。
- 成本调整页包含 `inventoryApi.costAdjustments`、`createCostAdjustment`、`newIdempotencyKey`。
- 报表页包含 `inventoryApi.valuation`、`inventoryApi.cogs`、`inventoryApi.reconciliation`。
- 不削弱现有断言。

- [ ] **Step 5: 验证/提交**

```bash
pnpm typecheck:web
pnpm test:frontend
pnpm build:web
git add apps/web/src/views/inventory/CostAdjustmentListView.vue apps/web/src/views/inventory/CostReportView.vue apps/web/src/router/index.ts apps/web/src/layouts/DefaultLayout.vue scripts/test/check-frontend.mjs
git commit -m "feat(stage-4c): add cost adjustment and report UI"
```

---

## 9. Task 8：接口测试、脚本、文档、干净库、报告

**Files:**
- Create: `tests/api/stage4c_test.go`
- Create: `scripts/test/stage4c-api.ps1`
- Modify: `package.json`
- Modify: `README.md`
- Modify: `internal/modules/inventory/README.md`
- Modify: `internal/modules/gl/README.md`
- Modify: `docs/superpowers/plans/2026-11-25-audit-follow-up.md`
- Create: `docs/reports/2026-12-01-stage-4c-cost-accounting.md`

- [ ] **Step 1: 专用测试库脚本**

复制 `scripts/test/stage4b-api.ps1`，修改：

- `$testDatabase = 'mlf_erp_stage4c_test'`
- API 端口 `18097`
- 输出文件 `api-stage4c`
- `go test ... -run 'TestStage4C'`

`package.json` 增加：

```json
"test:api:stage4c": "powershell -ExecutionPolicy Bypass -File scripts/test/stage4c-api.ps1"
```

- [ ] **Step 2: `TestStage4C` 子测试**

至少覆盖：

1. `baseline valuation reconciles to GL`：`GET /inventory/valuation` 与 `GET /inventory/reconciliation`，差额 <= 0.01。
2. `increase avg cost posts balanced voucher`：创建调整，验证 `avg_cost`、估值、流水 `adjust`、凭证借 1405/贷 6402、对账平衡。
3. `decrease avg cost posts reverse voucher`。
4. `multi-line adjustment and zero net`：两行一增一减净额 0，均价更新、无凭证、对账平衡。
5. `adjustment validation`：原因空、负均价、库存 0、重复行、无变化、非法日期/仓库/物料。
6. `closed period rolls back`：关闭当期后调整 409 `PERIOD_CLOSED`，库存/调整单/凭证均未变。
7. `cost permissions`：demo_dept 无 `inventory.cost.*` -> 403；admin 正常。
8. `idempotent create`：同 key 重放只调整一次；同 key 不同 payload 409。
9. `valuation report filters`：仓库/物料/关键字筛选与合计。
10. `cogs report matches shipment lines`：发货后 COGS 明细金额与发货行一致。
11. `negative stock rejected`：超卖/超退 409 `INSUFFICIENT_STOCK`，余额不为负。
12. `sales return restores original cost`：退货后对账平衡。
13. `purchase return cost guard`：正常退货对账平衡；构造负价值场景 409 `COST_VALUATION_NEGATIVE`，库存/GL 不变。
14. `tenant and scope isolation`：响应 tenant_id 正确；demo_dept 无权限；对账按组织分组。
15. `adjustment list and detail contract`：`items`、`lines`、金额 4/6 位、凭证号、空数组不为 null。

测试辅助：

- `stage4CPostAdjustment(t, client, body, key)` 使用 `postWithHeaders`。
- `stage4CReconciliation(t, client)`。
- `stage4CValuation(t, client, query)`。
- `stage4CCreateStock(t, ...)` 复用 Stage 3I/3B 的收货/发货辅助，或直接调用采购收货/销售发货 API 建立库存。

- [ ] **Step 3: 运行测试**

```bash
gofmt -w tests/api/stage4c_test.go
go vet -tags=integration ./tests/api
go test -tags=integration ./tests/api -run '^$'
pnpm test:api:stage4c
pnpm test:api:stage4c
```

两次都必须通过。

- [ ] **Step 4: 文档**

- 根 README：Stage 4C-1 状态、命令、权限、端点、对账口径、限制。
- `inventory/README.md`：成本调整、报表、对账、负库存策略、退货成本。
- `gl/README.md`：6402 科目、`cost_adjustment` 凭证类型。
- 路线图：Stage 4C 标记“4C-1 已完成，4C-2 待确认”。

- [ ] **Step 5: 干净库**

```bash
docker exec mlf-erp-dev-postgres-1 psql -U mlf -d postgres -c "DROP DATABASE IF EXISTS mlf_erp_stage4c_clean WITH (FORCE);"
docker exec mlf-erp-dev-postgres-1 psql -U mlf -d postgres -c "CREATE DATABASE mlf_erp_stage4c_clean;"
$env:DATABASE_URL = 'postgres://mlf:mlf@localhost:5432/mlf_erp_stage4c_clean?sslmode=disable'
go run ./cmd/migrate -direction up
go run ./cmd/seed
go run ./cmd/demo
# API on :18098, then:
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

核对：

- `schema_migrations` 版本 29；
- `inventory_cost_adjustments` 行数；
- 6402 科目/映射；
- 对账差额 0；
- 无负库存；
- Stage 4C 全部子测试通过。

- [ ] **Step 6: 报告**

`docs/reports/2026-12-01-stage-4c-cost-accounting.md` 包含：

- 范围/非目标；
- 数据模型与过账；
- API/SDK/前端；
- 测试结果（单测、15 个子测试、干净库、静态检查）；
- 审核结论；
- 已知限制（月结 4C-2、无审批、`as_of` 仅报表时间戳、当前已过账总账对账、GL 只到组织级等）；
- 验收清单。

- [ ] **Step 7: 静态检查/提交/推送**

```bash
gofmt -l ./cmd ./internal ./db ./tests
go test ./... -count=1
go vet ./...
go vet -tags=integration ./tests/api
npx -y yaml@2 valid api/openapi.yaml
pnpm typecheck:web
pnpm test:frontend
pnpm build:web
git diff --check
git add ...
git commit -m "test(stage-4c): add cost accounting API tests and docs"
git push origin stage-4c-cost-accounting
```

---

## 10. 验收清单

- [ ] 成本调整单更新 `avg_cost`、写库存流水、生成平衡 GL 凭证；期间关闭拒绝且回滚。
- [ ] 成本调整 POST 幂等；重复提交不产生第二次调整。
- [ ] 存货估值报表按仓库/物料/关键字正确合计。
- [ ] 发货 COGS 明细与发货行成本一致。
- [ ] 存货估值合计与 GL 库存科目余额对账，差额 <= 0.01；按组织分组。
- [ ] 负库存被拒绝且无副作用；策略文档化。
- [ ] 销售退货按原成本回库；采购退货正常场景对账平衡，负价值场景拒绝。
- [ ] 权限/审计/租户与数据范围正确。
- [ ] SDK/OpenAPI/前端/文档完整。
- [ ] Stage 3B–4C 干净库回归通过。
- [ ] 用户审阅通过。

## 11. 已知限制

- 月结成本冻结/重算/差异结转在 4C-2；当前对账为当前已过账总账口径（含未来日期凭证）。
- 成本调整不接审批；权限 + 原因 + 审计 + 不可变单据控制。
- 不提供允许负库存模式。
- 历史库差异需通过成本调整修复，迁移不自动重算。
- GL 库存科目是租户+组织级，差异只能定位到组织。
- 多行净额为 0 不生成凭证，但会改变物料间成本分布。
