# Stage 4D-1 Inventory Operations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver Stage 4D-1 inventory operations: same-organization warehouse transfers, stocktake freeze/variance/posting with GL gain/loss vouchers, sales order stock reservations consumed on shipment and released on cancellation, and stock alert rules with Outbox notifications and dedup/suppression.

**Architecture:** Migration 35 adds the transfer/stocktake/reservation/alert tables, the `available = on_hand - reserved` check constraint, permissions, code rules and `inventory_gain_loss -> 6402` GL mapping. New platform packages `stockfreeze` and `stockalert` are invoked inside existing inventory-writing transactions. New inventory module domain/app/postgres/http files follow the existing cost-adjustment layering. Sales shipment consumes the order's active reservation, sales cancellation releases it atomically, and all existing inventory writers gain freeze checks and alert evaluation. SDK, OpenAPI 1.10.0, frontend pages, `check-frontend`, integration tests, clean-database regression and reports follow the established stage workflow.

**Tech Stack:** Go 1.25, Gin, pgx/v5, PostgreSQL, shopspring/decimal, Vue 3 + Element Plus + TypeScript SDK, OpenAPI, PowerShell integration scripts.

---

## File Map

- Migration: `db/migrations/000035_inventory_operations.up.sql`, `.down.sql`, `db/migrations/README.md`, `cmd/seed/main.go`.
- Platform: `internal/platform/stockfreeze/checker.go`, `internal/platform/stockalert/alert.go` (+ unit tests), `internal/platform/idempotency/config.go`.
- GL: `internal/modules/gl/domain/voucher.go`, `internal/modules/gl/infra/postgres/posting_stocktake.go` (+ test).
- Inventory domain/app/repo/http (new):
  - `domain/transfer.go`, `domain/stocktake.go`, `domain/reservation.go`, `domain/alert.go`
  - `app/transfer_service.go`, `app/stocktake_service.go`, `app/reservation_service.go`, `app/alert_service.go`
  - `infra/postgres/transfer_repository.go`, `stocktake_repository.go`, `reservation_repository.go`, `alert_repository.go`, `ops_helpers.go`
  - `http/operations_handler.go` (+ handler tests where useful)
- Inventory existing changes: `infra/postgres/cost_repository.go` (freeze), `http/cost_handler.go` (freeze mapping), `README.md`.
- Sales: `infra/postgres/repository.go` (freeze, reservation consumption, alert evaluation), `infra/postgres/return_repository.go` (freeze, alert), `domain/repository.go` (`CancelOrder`), `app/order_service.go` (transactional cancel), `app/test_helpers_test.go`, `http/handler.go` (freeze mapping), `README.md`.
- Purchase: `infra/postgres/order_repository.go` (receipt freeze + alert), `infra/postgres/return_repository.go` (freeze + alert), `http/handler.go` (freeze mapping), `README.md`.
- Wiring: `cmd/api/main.go`.
- SDK/OpenAPI/Web: `packages/sdk/src/inventory.ts`, `api/openapi.yaml`, `apps/web/src/router/index.ts`, `apps/web/src/layouts/DefaultLayout.vue`, `apps/web/src/views/inventory/{TransferListView,StocktakeListView,ReservationListView,AlertListView,BalanceListView,TransactionListView}.vue`, `apps/web/src/views/sales/OrderListView.vue`, `scripts/test/check-frontend.mjs`.
- Tests/scripts: `tests/api/stage4d1_test.go`, `scripts/test/stage4d1-api.ps1`, `package.json`.
- Docs: module READMEs, `docs/reports/2026-12-30-stage-4d1-inventory-operations.md`, `docs/superpowers/plans/2026-11-25-audit-follow-up.md`.

---

### Task 1: Migration 35 and seed data

**Files:**
- Create: `db/migrations/000035_inventory_operations.up.sql`
- Create: `db/migrations/000035_inventory_operations.down.sql`
- Modify: `db/migrations/README.md` (append line 37 style entry)
- Modify: `cmd/seed/main.go` (permissions, code rules, `inventory_gain_loss` mapping)

- [ ] **Step 1: Write `000035_inventory_operations.up.sql`**

```sql
-- Stage 4D-1: inventory transfers, stocktakes, reservations, stock alerts.

ALTER TABLE erp.inventory_balances
    ADD CONSTRAINT inventory_balances_available_eq
    CHECK (available = on_hand - reserved);

CREATE TABLE erp.inventory_transfers (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    code text NOT NULL,
    transfer_date date NOT NULL,
    from_warehouse_id uuid NOT NULL,
    to_warehouse_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'posted',
    reason text NOT NULL,
    remark text NOT NULL DEFAULT '',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_transfers_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_transfers_code_key UNIQUE (tenant_id, code),
    CONSTRAINT inventory_transfers_status_check CHECK (status = 'posted'),
    CONSTRAINT inventory_transfers_distinct_check CHECK (from_warehouse_id <> to_warehouse_id),
    CONSTRAINT inventory_transfers_reason_check CHECK (btrim(reason) <> '')
);

CREATE INDEX inventory_transfers_date_idx
    ON erp.inventory_transfers (tenant_id, transfer_date DESC, created_at DESC);
CREATE INDEX inventory_transfers_org_idx
    ON erp.inventory_transfers (tenant_id, org_id, transfer_date DESC);

CREATE TABLE erp.inventory_transfer_lines (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    transfer_id uuid NOT NULL,
    line_no integer NOT NULL CHECK (line_no > 0),
    material_id uuid NOT NULL,
    quantity numeric(19,6) NOT NULL CHECK (quantity > 0),
    unit_cost numeric(19,6) NOT NULL CHECK (unit_cost >= 0),
    amount numeric(19,4) NOT NULL CHECK (amount >= 0),
    remark text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_transfer_lines_transfer_fk
        FOREIGN KEY (tenant_id, transfer_id)
        REFERENCES erp.inventory_transfers (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_transfer_lines_line_key UNIQUE (tenant_id, transfer_id, line_no),
    CONSTRAINT inventory_transfer_lines_material_key UNIQUE (tenant_id, transfer_id, material_id)
);

CREATE INDEX inventory_transfer_lines_material_idx
    ON erp.inventory_transfer_lines (tenant_id, material_id);

CREATE TABLE erp.inventory_stocktakes (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    code text NOT NULL,
    warehouse_id uuid NOT NULL,
    stocktake_date date NOT NULL,
    status text NOT NULL DEFAULT 'counting',
    remark text NOT NULL DEFAULT '',
    gain_amount numeric(19,4) NOT NULL DEFAULT 0,
    loss_amount numeric(19,4) NOT NULL DEFAULT 0,
    voucher_code text NOT NULL DEFAULT '',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    posted_at timestamptz,
    posted_by uuid,
    cancelled_at timestamptz,
    cancelled_by uuid,
    CONSTRAINT inventory_stocktakes_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_stocktakes_code_key UNIQUE (tenant_id, code),
    CONSTRAINT inventory_stocktakes_status_check CHECK (status IN ('counting', 'posted', 'cancelled'))
);

CREATE UNIQUE INDEX inventory_stocktakes_counting_idx
    ON erp.inventory_stocktakes (tenant_id, warehouse_id) WHERE status = 'counting';
CREATE INDEX inventory_stocktakes_list_idx
    ON erp.inventory_stocktakes (tenant_id, stocktake_date DESC, created_at DESC);
CREATE INDEX inventory_stocktakes_org_idx
    ON erp.inventory_stocktakes (tenant_id, org_id, stocktake_date DESC);

CREATE TABLE erp.inventory_stocktake_lines (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    stocktake_id uuid NOT NULL,
    line_no integer NOT NULL CHECK (line_no > 0),
    material_id uuid NOT NULL,
    system_qty numeric(19,6) NOT NULL CHECK (system_qty >= 0),
    counted_qty numeric(19,6) NOT NULL CHECK (counted_qty >= 0),
    diff_qty numeric(19,6) NOT NULL,
    unit_cost numeric(19,6) NOT NULL CHECK (unit_cost >= 0),
    diff_amount numeric(19,4) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_stocktake_lines_stocktake_fk
        FOREIGN KEY (tenant_id, stocktake_id)
        REFERENCES erp.inventory_stocktakes (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_stocktake_lines_line_key UNIQUE (tenant_id, stocktake_id, line_no),
    CONSTRAINT inventory_stocktake_lines_material_key UNIQUE (tenant_id, stocktake_id, material_id)
);

CREATE INDEX inventory_stocktake_lines_material_idx
    ON erp.inventory_stocktake_lines (tenant_id, material_id);

CREATE TABLE erp.inventory_reservations (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    code text NOT NULL,
    order_id uuid NOT NULL,
    order_code text NOT NULL DEFAULT '',
    warehouse_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'active',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    released_at timestamptz,
    released_by uuid,
    CONSTRAINT inventory_reservations_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_reservations_code_key UNIQUE (tenant_id, code),
    CONSTRAINT inventory_reservations_status_check CHECK (status IN ('active', 'consumed', 'released')),
    CONSTRAINT inventory_reservations_order_fk
        FOREIGN KEY (tenant_id, order_id) REFERENCES erp.sales_orders (tenant_id, id)
);

CREATE UNIQUE INDEX inventory_reservations_active_idx
    ON erp.inventory_reservations (tenant_id, order_id) WHERE status = 'active';
CREATE INDEX inventory_reservations_list_idx
    ON erp.inventory_reservations (tenant_id, created_at DESC);
CREATE INDEX inventory_reservations_org_idx
    ON erp.inventory_reservations (tenant_id, org_id, created_at DESC);

CREATE TABLE erp.inventory_reservation_lines (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    reservation_id uuid NOT NULL,
    order_line_id uuid NOT NULL,
    material_id uuid NOT NULL,
    quantity numeric(19,6) NOT NULL CHECK (quantity > 0),
    remaining_qty numeric(19,6) NOT NULL CHECK (remaining_qty >= 0),
    consumed_qty numeric(19,6) NOT NULL DEFAULT 0 CHECK (consumed_qty >= 0),
    released_qty numeric(19,6) NOT NULL DEFAULT 0 CHECK (released_qty >= 0),
    CONSTRAINT inventory_reservation_lines_reservation_fk
        FOREIGN KEY (tenant_id, reservation_id)
        REFERENCES erp.inventory_reservations (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_reservation_lines_order_line_fk
        FOREIGN KEY (tenant_id, order_line_id)
        REFERENCES erp.sales_order_lines (tenant_id, id),
    CONSTRAINT inventory_reservation_lines_item_key UNIQUE (tenant_id, reservation_id, order_line_id),
    CONSTRAINT inventory_reservation_lines_qty_check
        CHECK (remaining_qty + consumed_qty + released_qty = quantity)
);

CREATE INDEX inventory_reservation_lines_reservation_idx
    ON erp.inventory_reservation_lines (tenant_id, reservation_id);
CREATE INDEX inventory_reservation_lines_material_idx
    ON erp.inventory_reservation_lines (tenant_id, material_id);

CREATE TABLE erp.inventory_alert_rules (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    warehouse_id uuid NOT NULL,
    material_id uuid NOT NULL,
    min_qty numeric(19,6) NOT NULL DEFAULT 0 CHECK (min_qty >= 0),
    max_qty numeric(19,6) CHECK (max_qty IS NULL OR max_qty >= min_qty),
    active boolean NOT NULL DEFAULT true,
    created_by uuid NOT NULL,
    updated_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_alert_rules_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_alert_rules_item_key UNIQUE (tenant_id, warehouse_id, material_id)
);

CREATE INDEX inventory_alert_rules_org_idx
    ON erp.inventory_alert_rules (tenant_id, org_id);

CREATE TABLE erp.inventory_stock_alerts (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    rule_id uuid NOT NULL,
    warehouse_id uuid NOT NULL,
    material_id uuid NOT NULL,
    alert_type text NOT NULL,
    status text NOT NULL DEFAULT 'active',
    available_qty numeric(19,6) NOT NULL DEFAULT 0,
    triggered_at timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_stock_alerts_rule_fk
        FOREIGN KEY (tenant_id, rule_id)
        REFERENCES erp.inventory_alert_rules (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_stock_alerts_type_check CHECK (alert_type IN ('low', 'high')),
    CONSTRAINT inventory_stock_alerts_status_check CHECK (status IN ('active', 'resolved'))
);

CREATE UNIQUE INDEX inventory_stock_alerts_active_idx
    ON erp.inventory_stock_alerts (tenant_id, rule_id, alert_type) WHERE status = 'active';
CREATE INDEX inventory_stock_alerts_list_idx
    ON erp.inventory_stock_alerts (tenant_id, status, triggered_at DESC);

INSERT INTO erp.permissions (code, name, module, type) VALUES
    ('inventory.transfer.read', '查看库存调拨', 'inventory', 'api'),
    ('inventory.transfer.write', '管理库存调拨', 'inventory', 'api'),
    ('inventory.stocktake.read', '查看库存盘点', 'inventory', 'api'),
    ('inventory.stocktake.write', '管理库存盘点', 'inventory', 'api'),
    ('inventory.reservation.read', '查看库存预留', 'inventory', 'api'),
    ('inventory.reservation.write', '管理库存预留', 'inventory', 'api'),
    ('inventory.alert.read', '查看库存预警', 'inventory', 'api'),
    ('inventory.alert.write', '管理库存预警', 'inventory', 'api')
ON CONFLICT (code) DO NOTHING;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM erp.roles r
JOIN erp.permissions p ON p.code IN (
    'inventory.transfer.read', 'inventory.transfer.write',
    'inventory.stocktake.read', 'inventory.stocktake.write',
    'inventory.reservation.read', 'inventory.reservation.write',
    'inventory.alert.read', 'inventory.alert.write'
)
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;

INSERT INTO erp.code_rules (
    id, tenant_id, entity, prefix, date_pattern, separator,
    sequence_length, reset_policy, status
)
SELECT gen_random_uuid(), t.id, seed.entity, seed.prefix, 'yyyyMMdd', '-', 4, 'day', 'active'
FROM erp.tenants t
CROSS JOIN (VALUES
    ('inventory_transfer', 'TR'),
    ('inventory_stocktake', 'ST'),
    ('inventory_reservation', 'RS')
) AS seed(entity, prefix)
ON CONFLICT (tenant_id, entity) DO NOTHING;

INSERT INTO erp.gl_account_mappings (tenant_id, key, account_code)
SELECT t.id, 'inventory_gain_loss', '6402'
FROM erp.tenants t
ON CONFLICT DO NOTHING;
```

- [ ] **Step 2: Write `000035_inventory_operations.down.sql`**

Guard with `EXISTS` on `inventory_transfers`, `inventory_stocktakes`, `inventory_reservations`, `inventory_alert_rules`, `inventory_stock_alerts`, raising an exception. Then drop `inventory_stock_alerts`, `inventory_alert_rules`, `inventory_reservation_lines`, `inventory_reservations`, `inventory_stocktake_lines`, `inventory_stocktakes`, `inventory_transfer_lines`, `inventory_transfers`; `ALTER TABLE erp.inventory_balances DROP CONSTRAINT IF EXISTS inventory_balances_available_eq`; delete the 8 new role permissions/permissions, the 3 code rules (`entity IN ('inventory_transfer','inventory_stocktake','inventory_reservation')`), and `inventory_gain_loss` mapping. Do not delete `6402` account (owned by migration 29).

- [ ] **Step 3: Update `cmd/seed/main.go`**

Add the 8 permissions to `permissions`, the 3 code rules to `defaultCodeRules`, and `('inventory_gain_loss', '6402')` to the `gl_account_mappings` VALUES list in `seedGL`.

- [ ] **Step 4: Update `db/migrations/README.md`**

Add `000035_inventory_operations` entry describing tables, constraint, permissions, code rules, mapping, and Down guard.

- [ ] **Step 5: Verify migration SQL compiles on the scratch database**

Run: `powershell -ExecutionPolicy Bypass -File ./scripts/test/stage4d1-api.ps1` after tasks 1-9 exist; for immediate smoke use `go run ./cmd/migrate -direction up` / `-direction down -steps 1` against a disposable database if available. Expected: up applies through 35; down rolls back only when new tables are empty.
- [ ] **Step 6: Commit**

```bash
git add db/migrations/000035_inventory_operations.up.sql db/migrations/000035_inventory_operations.down.sql db/migrations/README.md cmd/seed/main.go
git commit -m "feat(stage-4d1): add inventory operations schema and seeds"
```

---

### Task 2: Platform helpers `stockfreeze` and `stockalert`

**Files:**
- Create: `internal/platform/stockfreeze/checker.go`
- Create: `internal/platform/stockfreeze/checker_test.go`
- Create: `internal/platform/stockalert/alert.go`
- Create: `internal/platform/stockalert/alert_test.go`
- Modify: `internal/platform/idempotency/config.go` (paths)

- [ ] **Step 1: Implement `stockfreeze`**

```go
// Package stockfreeze prevents inventory writes while a warehouse stocktake is counting.
package stockfreeze

import (
    "context"
    "errors"

    "github.com/jackc/pgx/v5"
)

var ErrFrozen = errors.New("warehouse is frozen for stocktake")

type Querier interface {
    QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func EnsureUnfrozen(ctx context.Context, q Querier, tenantID, warehouseID string) error {
    if tenantID == "" || warehouseID == "" {
        return nil
    }
    var frozen bool
    if err := q.QueryRow(ctx, `
        SELECT EXISTS (
            SELECT 1 FROM erp.inventory_stocktakes
            WHERE tenant_id = $1 AND warehouse_id = $2 AND status = 'counting'
        )`, tenantID, warehouseID).Scan(&frozen); err != nil {
        return err
    }
    if frozen {
        return ErrFrozen
    }
    return nil
}
```

Unit test `checker_test.go` uses a tiny fake `pgx.Row` (implement `Scan`) or tests error identity for frozen/unfrozen. Add `scanRow` fake implementing `Scan(dest ...any) error` setting bool.

- [ ] **Step 2: Implement `stockalert`**

```go
package stockalert

import (
    "context"
    "encoding/json"
    "fmt"
    "sort"
    "time"

    "github.com/google/uuid"
    "github.com/jackc/pgx/v5"
    "github.com/shopspring/decimal"
)
```

Constants: `AlertTypeLow = "low"`, `AlertTypeHigh = "high"`, `StatusActive = "active"`, `StatusResolved = "resolved"`, event types `inventory.stock_alert.triggered`, `inventory.stock_alert.resolved`.

Pure helper:

```go
type Threshold struct {
    MinQty decimal.Decimal
    MaxQty *decimal.Decimal
}
func Condition(threshold Threshold, available decimal.Decimal) (low, high bool) {
    low = threshold.MinQty.IsPositive() && available.LessThan(threshold.MinQty)
    high = threshold.MaxQty != nil && available.GreaterThan(*threshold.MaxQty)
    return
}
```

`Evaluate(ctx context.Context, tx pgx.Tx, tenantID, warehouseID string, materialIDs []string) error`:
- dedupe + sort materialIDs; return nil if tenant/warehouse empty or no materials.
- for each material:
  - query balance available: `SELECT COALESCE((SELECT available::text FROM erp.inventory_balances WHERE tenant_id=$1 AND warehouse_id=$2 AND material_id=$3), '0')`.
  - query rules for `(tenant, warehouse, material)` `ORDER BY id FOR UPDATE` scanning `id, min_qty::text, max_qty::text (nullable), active`.
  - for each rule: compute conditions; low/high desired states. For inactive rule desired false for both.
  - query existing active alert ids for `(tenant, rule_id)` `SELECT id::text, alert_type FROM erp.inventory_stock_alerts WHERE tenant_id=$1 AND rule_id=$2 AND status='active' FOR UPDATE`. Build map type->id.
  - For each alert type (`low`, `high`): if desired and no active: generate new alert ID, insert `inventory_stock_alerts` (id, tenant_id, rule_id, warehouse_id, material_id, alert_type, status='active', available_qty) and append event with payload `{"alert_id","rule_id","warehouse_id","material_id","alert_type","available_qty","threshold","status":"active"}` (threshold = min_qty for low, max_qty for high; numeric strings via `StringFixed(6)`), `aggregate_type='inventory_alert'`, `aggregate_id=alertID`, `event_type=inventory.stock_alert.triggered`.
  - if desired and active exists: `UPDATE ... SET available_qty=$..., updated_at=now() WHERE id=...`; no event.
  - if !desired and active exists: `UPDATE ... SET status='resolved', resolved_at=now(), available_qty=..., updated_at=now() WHERE id=...`; append resolved event (payload includes status resolved).
  - Insert outbox events: `INSERT INTO erp.outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload) VALUES ($1,$2,'inventory_alert',$3,$4,$5::jsonb)` with `json.Marshal` payload.

Unit test helpers: `Condition` for low/high/boundaries/zero min/nil max; payload builder maybe.

- [ ] **Step 3: Add idempotency protected paths**

Add to `DefaultProtectedPaths`:
`/api/v1/inventory/transfers`, `/api/v1/inventory/stocktakes`, `/api/v1/inventory/stocktakes/:id/post`, `/api/v1/inventory/stocktakes/:id/cancel`, `/api/v1/inventory/reservations`, `/api/v1/inventory/reservations/:id/release`, `/api/v1/inventory/alert-rules`.

- [ ] **Step 4: Run unit tests**

Run: `go test ./internal/platform/stockfreeze/... ./internal/platform/stockalert/... ./internal/platform/idempotency/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/platform/stockfreeze internal/platform/stockalert internal/platform/idempotency/config.go
git commit -m "feat(stage-4d1): add stock freeze and alert platform helpers"
```

---

### Task 3: GL stocktake posting

**Files:**
- Modify: `internal/modules/gl/domain/voucher.go`
- Create: `internal/modules/gl/infra/postgres/posting_stocktake.go`
- Create: `internal/modules/gl/infra/postgres/posting_stocktake_test.go`

- [ ] **Step 1: Add constants**

`VoucherTypeStocktake = "stocktake"`, `SourceTypeStocktake = "stocktake"` in the const block.

- [ ] **Step 2: Implement posting helper**

```go
type StocktakePosting struct {
    TenantID    string
    OrgID       string
    VoucherCode string
    SourceID    string
    SourceCode  string
    CreatedBy   string
    VoucherDate time.Time
    GainAmount  decimal.Decimal
    LossAmount  decimal.Decimal
}
```

`PostStocktake(ctx, tx, input)`:
- `gain := input.GainAmount.Round(4)`, `loss := input.LossAmount.Round(4)`; if both zero return nil.
- Call `postVoucherTx` with `VoucherType: domain.VoucherTypeStocktake`, `SourceType: domain.SourceTypeStocktake`, `SourceID`, `SourceCode`, `Memo: "库存盘点 " + input.SourceCode`, lines from `stocktakePostingLines`.
- Lines:
  - if gain > 0: `postingLine{AccountKey: "inventory", Summary: "盘点盘盈", Debit: gain}` and `postingLine{AccountKey: "inventory_gain_loss", Summary: "盘点盘盈", Credit: gain}`.
  - if loss > 0: `postingLine{AccountKey: "inventory_gain_loss", Summary: "盘点盘亏", Debit: loss}` and `postingLine{AccountKey: "inventory", Summary: "盘点盘亏", Credit: loss}`.
- Keep pure `stocktakePostingLines(gain, loss decimal.Decimal) []postingLine` testable.

- [ ] **Step 3: Unit test** balanced lines for gain only, loss only, combined, zero. Run `go test ./internal/modules/gl/...` — PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/modules/gl
git commit -m "feat(stage-4d1): add stocktake gain/loss GL posting"
```

---

### Task 4: Inventory transfer module

**Files:**
- Create: `internal/modules/inventory/domain/transfer.go`
- Create: `internal/modules/inventory/app/transfer_service.go`
- Create: `internal/modules/inventory/infra/postgres/ops_helpers.go`
- Create: `internal/modules/inventory/infra/postgres/transfer_repository.go`
- Create: `internal/modules/inventory/app/transfer_service_test.go`

- [ ] **Step 1: Domain types/errors** (`domain/transfer.go`)

Errors: `ErrTransferInvalid`, `ErrCrossOrgTransfer`, `ErrInsufficientStock`. Types as in File Map: `Transfer`, `TransferLine`, `TransferInput`, `TransferLineInput`, `TransferRepository` with `CreateTransfer(ctx, filter, tenantID, userID string, transfer *Transfer) error`, `GetTransfer(ctx, filter, tenantID, id string) (*Transfer, error)`, `ListTransfers(ctx, filter, tenantID, warehouseID, materialID, keyword string, dateFrom, dateTo time.Time, offset, limit int) ([]*Transfer, int, error)`.

- [ ] **Step 2: App service** (`app/transfer_service.go`)

`TransferService{repo, codes, now}`. `Create`:
- require tenant+user; trim reason: empty -> `ErrReasonRequired`; >500 runes -> `ErrInvalidInput`.
- date non-zero, normalize UTC date, reject future UTC day -> `ErrInvalidInput`.
- warehouse IDs non-empty and different -> `ErrTransferInvalid`.
- 1..100 lines; each material ID non-empty, quantity positive and `== Round(6)`, duplicate material -> `ErrTransferInvalid`; remark trim.
- generate `inventory_transfer` code via `codes.Next`.
- build `Transfer{ID: uuid.NewString(), TenantID, Code, TransferDate, FromWarehouseID, ToWarehouseID, Reason, Remark: trim, CreatedBy: userID, Status: "posted", Lines: ...}` with `LineNo = i+1`.
- call repo `CreateTransfer(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, transfer)`.
`Get`/`List` same tenant/scope/normalizePage pattern; validate date range order -> `ErrInvalidInput`.

- [ ] **Step 3: Ops helpers** (`infra/postgres/ops_helpers.go`)

- `mapOpsDBError(err error) error`: inspect `*pgconn.PgError`; 23505 -> `domain.ErrConflict` unless caller handles; 23503/23514/22P02/22003/23502 -> `domain.ErrInvalidInput`; default err.
- `pgConstraintName(err) string` helper reading PgError.ConstraintName.
- `isUniqueViolation(err, constraint) bool`.
- `lockBalance(ctx, tx, tenantID, warehouseID, materialID) (onHand, reserved, available, avgCost decimal.Decimal, found bool, err error)` does `SELECT on_hand::text, reserved::text, available::text, avg_cost::text FROM erp.inventory_balances WHERE tenant_id=$1 AND warehouse_id=$2 AND material_id=$3 FOR UPDATE`; returns found=false on `pgx.ErrNoRows`.
- `uniqueMaterials(ids []string) []string` sort+dedupe (used for alert evaluate calls).

Reuse existing `appendOrgScope` from `cost_repository.go` (same package).

- [ ] **Step 4: Transfer repository** (`transfer_repository.go`)

`CreateTransfer` single tx:
1. Begin; defer Rollback; `costperiod.EnsureOpen(ctx, tx, tenantID, transfer.TransferDate)`.
2. Load from/to warehouses with scope: query `SELECT id::text, org_id::text, name FROM erp.warehouses WHERE tenant_id=$1 AND id=$2 AND status='active'` + `appendOrgScope(..., "w"?)` — note existing appendOrgScope expects alias columns `org_id` and joins organizations when dept/company? Check cost_repository's `appendOrgScope`: it uses EXISTS on erp.organizations path by alias.org_id. Use alias `w`. If either not found -> `domain.ErrNotFound`. If `fromOrg != toOrg` -> `domain.ErrCrossOrgTransfer`. Set `transfer.OrgID = fromOrg`, `FromWarehouseName`, `ToWarehouseName`.
3. `stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, fromID)` and for toID.
4. Sort lines by `MaterialID`; for each load material `SELECT code, name FROM erp.materials WHERE tenant_id=$1 AND id=$2 AND status='active'` missing -> `ErrNotFound`. Set names.
5. Sort all balance keys `(FromWarehouseID, MaterialID)` and `(ToWarehouseID, MaterialID)` lexicographically and lock via `SELECT ... FOR UPDATE` in that order; source missing -> `ErrInsufficientStock`; destination missing -> create zero balance row `INSERT ... (id, tenant_id, org_id, warehouse_id, material_id, on_hand, reserved, available, avg_cost) VALUES (gen_random_uuid(), $1,$2,$3,$4,0,0,0,0) ON CONFLICT DO NOTHING` then lock/select (need avg=0). Simpler: first pass lock source balances sorted and destination balances sorted combined: build map key->state by looping sorted keys, select FOR UPDATE; if missing and key is destination, insert zero row then select FOR UPDATE; if missing source return insufficient.
6. For each line (sorted by material): source state: check `onHand >= qty` and `available >= qty` else `ErrInsufficientStock`; `unitCost = source.avgCost`, `amount = qty*unitCost` rounded 4; update source `on_hand = on_hand - q, available = available - q, updated_at=now() WHERE tenant/warehouse/material AND on_hand >= q AND available >= q` (rows affected 1 else insufficient). Update destination weighted avg: `oldDestOnHand`, `oldDestAvg`, `newOnHand = oldDestOnHand + q`, `newAvg = (oldDestOnHand*oldDestAvg + q*unitCost).Div(newOnHand).Round(6)` (newOnHand > 0), update `on_hand=on_hand+q, available=available+q, avg_cost=newAvg`. Since destinations unique per material (duplicate rejected), we can compute from locked state and write once; update in-memory states to handle safety.
   - insert transactions: source `direction='out'`, destination `direction='in'`, both `biz_type='inventory_transfer'`, `biz_id=transfer.ID`, `biz_code=transfer.Code`, quantity q, unit_cost, amount, `occurred_at = ($date::date + time '12:00')`, org_id per warehouse (same org), created_by user.
   - collect materialIDs.
7. Insert header `inventory_transfers` returning created_at; insert lines with IDs/created_at. Need header insert before lines (FK); can insert header after computing line amounts? Lines need unit_cost/amount computed from source balance; can insert header first with status posted then compute and update lines rows. Simpler: compute all in memory after locking then insert header + lines before applying updates? Better: lock/validate/compute all line values, insert header + lines, then apply balance updates and ledger rows. All in one tx.
8. Evaluate alerts for both warehouses with unique materialIDs: `stockalert.Evaluate(ctx, tx, tenantID, fromID, materials)` and toID.
9. Commit. Hydrate transfer lines names/codes/amounts/ids/createdAt and header.

`GetTransfer`: select header join warehouses names, line_count, then load lines join materials ordered by line_no; `appendOrgScope` on `t` alias; missing -> `ErrNotFound`.
`ListTransfers`: count + page query filters: warehouseID matches `from_warehouse_id = $ OR to_warehouse_id = $`; materialID `EXISTS (SELECT 1 FROM inventory_transfer_lines l WHERE l.tenant_id=t.tenant_id AND l.transfer_id=t.id AND l.material_id=$)`; keyword ILIKE code/reason/from/to warehouse names; date_from/date_to on transfer_date; org scope; order by transfer_date DESC, created_at DESC; return headers with LineCount (lines omitted or loaded? list response can include lines? Simpler list without lines; detail with lines, consistent cost adjustments list omits lines).

- [ ] **Step 5: Service unit tests** using stub repo + fake code generator: validation errors (reason, future date, same warehouse, duplicate material, qty precision/positive, line count), successful create builds code/lines/date. Run `go test ./internal/modules/inventory/...`.

- [ ] **Step 6: Commit** (after handler task or now) — commit domain/app/repo.

```bash
git add internal/modules/inventory/domain/transfer.go internal/modules/inventory/app/transfer_service.go internal/modules/inventory/app/transfer_service_test.go internal/modules/inventory/infra/postgres/ops_helpers.go internal/modules/inventory/infra/postgres/transfer_repository.go
git commit -m "feat(stage-4d1): implement inventory transfers"
```

---

### Task 5: Inventory stocktake module

**Files:**
- Create: `internal/modules/inventory/domain/stocktake.go`
- Create: `internal/modules/inventory/app/stocktake_service.go`
- Create: `internal/modules/inventory/app/stocktake_service_test.go`
- Create: `internal/modules/inventory/infra/postgres/stocktake_repository.go`

- [ ] **Step 1: Domain** (`stocktake.go`)

Errors: `ErrStocktakeInvalid`, `ErrStocktakeInProgress`, `ErrStocktakeStale`, `ErrInvalidStatus`. Statuses `StocktakeStatusCounting = "counting"`, `Posted`, `Cancelled`. Types: `Stocktake`, `StocktakeLine`, `StocktakeInput{WarehouseID string; StocktakeDate time.Time; Remark string}`, `StocktakeCountInput{MaterialID string; CountedQty decimal.Decimal}`, `StocktakeRepository`:
- `CreateStocktake(ctx, filter, tenantID, userID string, stocktake *Stocktake) error`
- `GetStocktake(ctx, filter, tenantID, id string) (*Stocktake, error)`
- `ListStocktakes(ctx, filter, tenantID, warehouseID, status, keyword string, dateFrom, dateTo time.Time, offset, limit int) ([]*Stocktake, int, error)`
- `PostStocktake(ctx, filter, tenantID, userID, id string, counts []StocktakeCountInput, voucherCode string) (*Stocktake, error)`
- `CancelStocktake(ctx, filter, tenantID, userID, id string) (*Stocktake, error)`

- [ ] **Step 2: App service** (`stocktake_service.go`)

`StocktakeService{repo, codes, now}`.
`Create(ctx, input)`: tenant/user check; date non-zero and not future UTC day -> `ErrInvalidInput`; warehouseID non-empty else `ErrStocktakeInvalid`; remark trim <=500 -> `ErrInvalidInput`; code `inventory_stocktake`; call repo with `Stocktake{ID, TenantID, Code, WarehouseID, StocktakeDate, Remark, CreatedBy, Status: counting}`; return hydrated.
`Get/List` standard; status filter if provided must be in counting/posted/cancelled else `ErrInvalidInput`.
`Post(ctx, id string, input PostStocktakeInput)`: tenant/user; id non-empty; validate counts: unique materialID, countedQty >=0 and scale <=6 (equal round 6) else `ErrStocktakeInvalid`; generate `gl_voucher` code via `codes.Next(ctx, tenantID, "gl_voucher")`; call repo.PostStocktake.
`Cancel(ctx, id)`: tenant/user; call repo.CancelStocktake.

- [ ] **Step 3: Repository** (`stocktake_repository.go`)

`CreateStocktake` tx:
1. `costperiod.EnsureOpen(stocktake.StocktakeDate)`.
2. Load warehouse `SELECT org_id::text, name FROM erp.warehouses w WHERE tenant_id=$1 AND id=$2 AND status='active'` + org scope; missing -> `ErrNotFound`. Set `OrgID`, `WarehouseName`.
3. Insert header; catch unique violation on `inventory_stocktakes_counting_idx` -> `ErrStocktakeInProgress`; other mapOps.
4. Snapshot balances: `SELECT material_id::text, on_hand::text, avg_cost::text FROM erp.inventory_balances WHERE tenant_id=$1 AND warehouse_id=$2 AND (on_hand > 0 OR reserved > 0) ORDER BY material_id FOR UPDATE`? We are in create; should we lock balances? Locking them during create briefly okay; not necessary since snapshot is just read; but alert evaluation isn't called. Use plain select; lines inserted from rows. If no rows -> return `ErrStocktakeInvalid` (rolls back header). For each row build line with `LineNo=i+1`, `SystemQty=on_hand`, `CountedQty=on_hand`, `DiffQty=0`, `UnitCost=avg_cost`, `DiffAmount=0`, insert `inventory_stocktake_lines`, load material code/name via join in select `JOIN erp.materials m ...` returning code/name. Hydrate and commit.
   - Note: materials list ordering by material_id stable.
5. No freeze check on self; header inserted means frozen once committed.

`PostStocktake` tx:
1. Lock header `FOR UPDATE` with scope (join warehouse maybe) where tenant/id. If no rows -> `ErrNotFound`; if status != counting -> `ErrInvalidStatus`.
2. `costperiod.EnsureOpen(stocktake.StocktakeDate)`.
3. Load lines `SELECT id, line_no, material_id, system_qty, counted_qty, diff_qty, unit_cost, diff_amount FROM erp.inventory_stocktake_lines WHERE tenant_id=$1 AND stocktake_id=$2 ORDER BY material_id FOR UPDATE` + material names. Build map by material; if counts contains unknown material -> `ErrStocktakeInvalid` (validate before writes; also duplicate counts already rejected by service but recheck).
4. Apply counts into `counted` map (defaults system). Build sorted material list.
5. Lock current balances for these materials sorted with `lockBalance`; missing -> `ErrStocktakeStale`; if `onHand != line.SystemQty` -> `ErrStocktakeStale` (compare decimal). Also maybe if `avgCost != line.UnitCost`? Not required; use snapshot unit_cost for amounts. Since freeze blocks writes, normally equal. Use snapshot.
6. For each line compute:
   - `diff = counted - system`.
   - `oldValue = system.Mul(unitCost).Round(4)`; `newValue = counted.Mul(unitCost).Round(4)`; `diffAmount = newValue.Sub(oldValue)` (exact valuation delta).
   - if diff > 0: update balance `on_hand = on_hand + diff, available = available + diff, updated_at=now()` (avg unchanged) guarded `on_hand = system_qty`? Already locked; simple update with rows 1. Insert transaction direction `in`, biz_type `stocktake_gain`, quantity diff, unit_cost, amount diffAmount (positive), occurred_at date+12:00, org_id=stocktake.OrgID, biz_id/id/code, created_by user. gain += diffAmount.
   - if diff < 0: lossQty = diff.Abs(); check balance available >= lossQty && onHand >= lossQty else `ErrInsufficientStock`; update `on_hand = on_hand - lossQty, available = available - lossQty`; insert transaction direction `out`, biz_type `stocktake_loss`, quantity lossQty, unit_cost, amount lossQty*unitCost rounded 4? Should equal `diffAmount.Abs()` which computed from values; use `diffAmount.Abs()` to match GL/valuation. Wait transaction `amount` for out cost period snapshot uses amount; for valuation reconciliation the balance change in value = oldValue - newValue = |diffAmount|. Using |diffAmount| ensures snapshot closing value matches. For in use diffAmount. loss += |diffAmount|. Good.
   - update line `counted_qty, diff_qty, diff_amount` in DB (and struct fields). zero diff update counted (same) maybe skip.
7. Compute gainAmount/lossAmount rounded 4. Update header `gain_amount, loss_amount, voucher_code='', status='posted', posted_at=now(), posted_by=user`.
8. GL: if gain+loss > 0 -> `glpost.PostStocktake` with `GainAmount: gain`, `LossAmount: loss`, voucherCode, VoucherDate=stocktake.StocktakeDate; update header `voucher_code=$voucher`, set struct field. Else `glpost.CheckPeriodOpen(ctx, tx, tenantID, stocktake.StocktakeDate)`; voucher remains "".
   - Note: if gain and loss both nonzero, voucher total = gain+loss; good.
9. `stockalert.Evaluate(ctx, tx, tenantID, stocktake.WarehouseID, changedMaterialIDs)` (all materials with lines? changed only if diff !=0; but evaluating all lines is harmless; use diff != 0).
10. Commit; reload/hydrate lines names and header fields; return.

`CancelStocktake` tx: lock header FOR UPDATE with scope; missing -> ErrNotFound; status must counting else `ErrInvalidStatus`; update status cancelled, cancelled_at now, cancelled_by user returning cancelled_at; commit; load/hydrate and return.

`GetStocktake`: header select join warehouses, scope on org_id (header alias s); load lines join materials ordered line_no; line_count. `ListStocktakes`: filters warehouse_id, status, keyword (code/warehouse name/remark), date range, pagination, order stocktake_date DESC, created_at DESC; header summaries.

- [ ] **Step 4: Unit tests** for service validation (future date, status filter, counts duplicate/negative/scale, code gen, post generates gl voucher, cancel passes). Run `go test ./internal/modules/inventory/...`.

- [ ] **Step 5: Commit**

```bash
git add internal/modules/inventory/domain/stocktake.go internal/modules/inventory/app/stocktake_service.go internal/modules/inventory/app/stocktake_service_test.go internal/modules/inventory/infra/postgres/stocktake_repository.go
git commit -m "feat(stage-4d1): implement stocktake lifecycle and GL posting"
```

---

### Task 6: Inventory reservation module + sales integration

**Files:**
- Create: `internal/modules/inventory/domain/reservation.go`
- Create: `internal/modules/inventory/app/reservation_service.go`
- Create: `internal/modules/inventory/app/reservation_service_test.go`
- Create: `internal/modules/inventory/infra/postgres/reservation_repository.go`
- Modify: `internal/modules/sales/infra/postgres/repository.go`
- Modify: `internal/modules/sales/domain/repository.go`
- Modify: `internal/modules/sales/app/order_service.go`
- Modify: `internal/modules/sales/app/test_helpers_test.go` and order service tests for Cancel

- [ ] **Step 1: Inventory reservation domain/service/repo**

Domain errors: `ErrReservationInvalid`, `ErrReservationExists`. Statuses `active/consumed/released`. Types `Reservation`, `ReservationLine`, `ReservationRepository`: `CreateReservation(ctx, filter, tenantID, userID string, reservation *Reservation) error` (reservation pre-populated with ID, TenantID, Code, OrderID, CreatedBy), `GetReservation`, `ListReservations(ctx, filter, tenantID, orderID, status, warehouseID, keyword string, offset, limit int)`, `ReleaseReservation(ctx, filter, tenantID, userID, id string) (*Reservation, error)`.

Service: `ReservationService{repo, codes, now}`. `Create(ctx, orderID string)`: tenant/user check; trim orderID non-empty -> else `ErrReservationInvalid`; generate `inventory_reservation` code; repo.CreateReservation. `Get/List` standard; status filter only active/consumed/released else ErrInvalidInput. `Release(ctx, id)`: tenant/user, non-empty id -> repo.ReleaseReservation.

Repo `CreateReservation` tx:
1. Lock sales order `SELECT o.id::text, o.code, o.org_id::text, o.warehouse_id::text, o.status, w.name FROM erp.sales_orders o JOIN erp.warehouses w ON w.tenant_id=o.tenant_id AND w.id=o.warehouse_id WHERE o.tenant_id=$1 AND o.id=$2` + org scope on `o` + `FOR UPDATE OF o`. Missing -> `domain.ErrNotFound`; status must `approved` or `partially_shipped` else `ErrReservationInvalid`.
2. Check active exists `SELECT EXISTS (SELECT 1 FROM erp.inventory_reservations WHERE tenant_id=$1 AND order_id=$2 AND status='active')` -> if true `ErrReservationExists` (also catch unique violation `inventory_reservations_active_idx` -> ErrReservationExists).
3. Lock order lines `SELECT l.id::text, l.material_id::text, m.code, m.name, (l.quantity - l.shipped_qty)::text FROM erp.sales_order_lines l JOIN erp.materials m ... WHERE l.tenant_id=$1 AND l.order_id=$2 ORDER BY l.material_id, l.id FOR UPDATE OF l`. Filter remaining > 0. If none -> `ErrReservationInvalid`. Aggregate per material.
4. `stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, warehouseID)`.
5. Lock balances per material sorted (`lockBalance`); missing or available < agg -> `ErrInsufficientStock`. Update `reserved = reserved + agg, available = available - agg, updated_at=now() WHERE tenant_id/warehouse/material AND available >= agg AND reserved + agg <= on_hand` rows 1 else insufficient.
6. Insert header `inventory_reservations(id, tenant_id, org_id, code, order_id, order_code, warehouse_id, status='active', created_by)` returning created_at; insert lines for each order line remaining >0: `quantity=remaining, remaining_qty=remaining, consumed_qty=0, released_qty=0`.
7. `stockalert.Evaluate(ctx, tx, tenantID, warehouseID, materialIDs)` (available decreased).
8. Commit; hydrate names/code/line_count.

`ReleaseReservation` tx:
1. Lock header with scope `SELECT ... FOR UPDATE` where tenant/id; missing -> ErrNotFound; status must active else `ErrInvalidStatus`.
2. Load lines `FOR UPDATE` where remaining_qty > 0; if any: `stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, warehouseID)`; lock/ aggregate balances by material sorted; for each material guarded update `reserved = reserved - rel, available = available + rel WHERE reserved >= rel` rows 1 else `ErrConflict`; update each line `released_qty = released_qty + remaining_qty, remaining_qty = 0`; evaluate alerts for materials.
3. Update header `status='released', released_at=now(), released_by=$user`; commit; reload detail and return.

`GetReservation`: header join warehouses, org scope (`r`), lines join materials; line_count. `ListReservations`: filters order_id, status, warehouse_id, keyword (code/order_code/warehouse/material names via EXISTS lines join materials), order created_at DESC; org scope; pagination.

- [ ] **Step 2: Sales shipment reservation consumption + freeze + alerts** in `sales/infra/postgres/repository.go`

Imports add `stockalert`, `stockfreeze`. In `Ship`:
- after costperiod check (or after order/lines validation) call `stockfreeze.EnsureUnfrozen(ctx, tx, shipment.TenantID, shipment.WarehouseID)` before locking reservations/balances. Put after order line validation (line 272) so invalid order status still returns its error.
- After `sort.Slice(shipment.Lines, ...)`, query active reservation:
```sql
SELECT id::text FROM erp.inventory_reservations
WHERE tenant_id=$1 AND order_id=$2 AND status='active' FOR UPDATE
```
(no rows -> reservationID empty). If found, load lines `SELECT id::text, order_line_id::text, remaining_qty::text FROM erp.inventory_reservation_lines WHERE tenant_id=$1 AND reservation_id=$2 ORDER BY order_line_id FOR UPDATE` into map orderLineID -> {id, remaining}. Track whether any remaining >0.
- Balance locking loop: remove `available < line.Quantity` precheck (keep missing row -> ErrInsufficientStock); still cache avg_cost per key. Ensure balance locks proceed sorted by material (shipment lines sorted by material).
- In line loop: compute `reserveConsume = min(line.Quantity, resLine.remaining)`; `unreserved = line.Quantity - reserveConsume`.
  - update order line shipped qty as before.
  - balance update:
```sql
UPDATE erp.inventory_balances
SET on_hand = on_hand - $4,
    reserved = reserved - $5,
    available = available - $6,
    updated_at = now()
WHERE tenant_id=$1 AND warehouse_id=$2 AND material_id=$3
  AND on_hand >= $4 AND reserved >= $5 AND available >= $6
```
with args q, reserveConsume, unreserved; 0 rows -> ErrInsufficientStock.
  - if reserveConsume > 0: update reservation line `remaining_qty = remaining_qty - $2, consumed_qty = consumed_qty + $2 WHERE tenant_id=$1 AND id=$3 AND remaining_qty >= $2` rows 1 else return ErrInsufficientStock; update local map remaining (note multiple shipment lines same material but different order lines; okay).
  - keep transaction insert.
- After shipment lines loop (before/after invoice/GL): if reservationID != "" and no remaining >0 across reservation lines (including those not shipped—they remain >0) then `UPDATE erp.inventory_reservations SET status='consumed' WHERE tenant_id=$1 AND id=$2 AND status='active'`; determine after loop by checking all loaded reservation lines' local remaining==0.
- Alert evaluate after balance updates before commit: collect material IDs from shipment lines and call `stockalert.Evaluate(ctx, tx, shipment.TenantID, shipment.WarehouseID, materials)` (after GL or before status update; any error rolls back).
- Note: order line shipped_qty update guard unchanged.

- [ ] **Step 3: Transactional order cancellation** 

Add `CancelOrder(ctx context.Context, filter scope.Filter, tenantID, userID, id string) error` to `sales/domain/repository.go OrderRepository` and implement in `sales/infra/postgres/repository.go`:
- tx; lock order using `orderSelectSQL` + scope + `FOR UPDATE OF o`; missing -> ErrNotFound. Check `order.Status.CanCancel()` else ErrInvalidStatus; load lines FOR UPDATE; any `ShippedQty > 0` -> ErrInvalidStatus.
- Query active reservation header FOR UPDATE (id); if found:
  - load lines `FOR UPDATE` with remaining_qty > 0; aggregate by material sorted.
  - if any remaining > 0: `stockfreeze.EnsureUnfrozen(tenant, order.WarehouseID)`; lock balances per material sorted (missing -> ErrConflict? balanced guarded update rows 1 else ErrConflict); update `reserved = reserved - rel, available = available + rel WHERE reserved >= rel`; update lines `released_qty = released_qty + remaining_qty, remaining_qty = 0`; `stockalert.Evaluate(tenant, warehouse, materials)`.
  - update reservation header `status='released', released_at=now(), released_by=$user` (even if no remaining; defensive).
- Update order `UPDATE erp.sales_orders SET status='cancelled', updated_by=$4, updated_at=now() WHERE tenant_id=$1 AND id=$2 AND status=$3`; 0 rows -> ErrConflict; commit.

Modify `OrderService.Cancel` to call `s.orders.CancelOrder(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, id)` after tenant/user validation (remove Get/UpdateStatus path). Update `stubOrderRepo` with `CancelOrder` method and add fields/calls; update existing Cancel tests in `order_service_test.go` to assert CancelOrder called with expected args (search `Cancel(`). Ensure no leftover UpdateStatus expectation for cancel.

- [ ] **Step 4: Unit tests** for ReservationService validation; run `go test ./internal/modules/inventory/... ./internal/modules/sales/...`.

- [ ] **Step 5: Commit**

```bash
git add internal/modules/inventory internal/modules/sales
git commit -m "feat(stage-4d1): add sales order reservations with shipment consumption"
```

---

### Task 7: Inventory alerts module

**Files:**
- Create: `internal/modules/inventory/domain/alert.go`
- Create: `internal/modules/inventory/app/alert_service.go`
- Create: `internal/modules/inventory/app/alert_service_test.go`
- Create: `internal/modules/inventory/infra/postgres/alert_repository.go`

- [ ] **Step 1: Domain** (`alert.go`)

Error `ErrAlertRuleInvalid`. Types `AlertRule`, `AlertRuleInput{WarehouseID, MaterialID string; MinQty decimal.Decimal; MaxQty *decimal.Decimal; Active *bool}`, `StockAlert` (IDs, rule/warehouse/material identifiers + names, alert_type, status, available_qty, triggered_at, resolved_at, updated_at, plus rule thresholds `MinQty decimal.Decimal`, `MaxQty *decimal.Decimal`). `AlertRepository`:
- `SaveAlertRule(ctx, filter, tenantID, userID string, rule *AlertRule) error`
- `ListAlertRules(ctx, filter, tenantID, warehouseID, materialID string, active *bool, offset, limit int) ([]*AlertRule, int, error)`
- `ListAlerts(ctx, filter, tenantID, status, alertType, warehouseID, materialID string, offset, limit int) ([]*StockAlert, int, error)`

- [ ] **Step 2: Service** (`alert_service.go`)

`AlertService{repo, now}`. `SaveRule(ctx, input)`:
- tenant/user; warehouse/material IDs non-empty else `ErrAlertRuleInvalid`; minQty >=0 and `== Round(6)` else invalid; maxQty if non-nil: >= minQty and == Round(6) else invalid; active default true if nil.
- build rule `{ID: uuid.NewString(), TenantID, WarehouseID, MaterialID, MinQty, MaxQty, Active, CreatedBy: userID, UpdatedBy: userID}`; repo.SaveAlertRule (repo sets OrgID/names/id existing on upsert).
- `ListRules`, `ListAlerts` normalizePage, validate status in active/resolved (empty allowed), alert type in low/high (empty allowed); else ErrInvalidInput.

- [ ] **Step 3: Repo** (`alert_repository.go`)

`SaveAlertRule` tx:
1. Load warehouse `SELECT org_id::text, name FROM erp.warehouses w WHERE tenant_id=$1 AND id=$2 AND status='active'` + scope; missing -> ErrNotFound. Load material `SELECT code, name FROM erp.materials WHERE tenant_id=$1 AND id=$2 AND status='active'`; missing -> ErrNotFound. Set OrgID, names.
2. Upsert:
```sql
INSERT INTO erp.inventory_alert_rules (
  id, tenant_id, org_id, warehouse_id, material_id,
  min_qty, max_qty, active, created_by, updated_by
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)
ON CONFLICT (tenant_id, warehouse_id, material_id) DO UPDATE
SET min_qty = EXCLUDED.min_qty,
    max_qty = EXCLUDED.max_qty,
    active = EXCLUDED.active,
    updated_by = EXCLUDED.updated_by,
    updated_at = now()
RETURNING id::text, org_id::text, created_by::text, updated_by::text, created_at, updated_at
```
scan into rule (ID may replace requested UUID on conflict; created_by preserved). `max_qty` pass nullable: `nil` when MaxQty nil else `MaxQty.String()`.
3. `stockalert.Evaluate(ctx, tx, tenantID, rule.WarehouseID, []string{rule.MaterialID})` (handles inactive resolving active alerts and thresholds triggering).
4. Commit.

`ListAlertRules`: join warehouses/materials, scope on `r.org_id` via appendOrgScope alias `r` (note appendOrgScope expects alias with org_id; works), filters warehouse, material, active (if non-nil), order by warehouse code, material code; total + page; return.

`ListAlerts`: join rules `r`, warehouses `w`, materials `m`; scope on `w.org_id` (or `r.org_id`? alerts table has no org_id; use `r.org_id`); filters a.status, a.alert_type, a.warehouse_id, a.material_id; order by `(a.status='active') DESC, a.triggered_at DESC, a.id DESC`; scan thresholds from rule. total+page.

- [ ] **Step 4: Unit tests** for AlertService validation/default active/pagination errors; run `go test ./internal/modules/inventory/...`.

- [ ] **Step 5: Commit**

```bash
git add internal/modules/inventory/domain/alert.go internal/modules/inventory/app/alert_service.go internal/modules/inventory/app/alert_service_test.go internal/modules/inventory/infra/postgres/alert_repository.go
git commit -m "feat(stage-4d1): add stock alert rules and alert queries"
```

---

### Task 8: Freeze checks and alert evaluation in existing writers

**Files:**
- Modify: `internal/modules/purchase/infra/postgres/order_repository.go` (Receive)
- Modify: `internal/modules/purchase/infra/postgres/return_repository.go` (Create return)
- Modify: `internal/modules/sales/infra/postgres/return_repository.go` (Create return)
- Modify: `internal/modules/inventory/infra/postgres/cost_repository.go` (CreateCostAdjustment)
- Modify: `internal/modules/inventory/http/cost_handler.go` (error mapping)
- Modify: `internal/modules/sales/http/handler.go` (error mapping)
- Modify: `internal/modules/purchase/http/handler.go` (error mapping)

- [ ] **Step 1: Purchase receipt**

In `purchase/infra/postgres/order_repository.go` `Receive`: import `stockfreeze`, `stockalert`. After line validation/sort and before inserting receipt/balance writes call `stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, warehouseID)` (warehouse = order warehouse). After balance upsert loop (all lines processed) call `stockalert.Evaluate(ctx, tx, tenantID, warehouseID, materialIDs)` before invoice/GL or after GL before commit (all same tx; put after balance/txn loop).

- [ ] **Step 2: Purchase return**

In `purchase/infra/postgres/return_repository.go`: after lock/validation and before balance mutation call `stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, warehouseID)`; after balance updates call `stockalert.Evaluate(ctx, tx, tenantID, warehouseID, materialIDs)`.

- [ ] **Step 3: Sales return**

In `sales/infra/postgres/return_repository.go`: same freeze check before balance upsert/update (warehouse from shipment); alert evaluate after balance updates.

- [ ] **Step 4: Cost adjustment freeze**

In `inventory/infra/postgres/cost_repository.go` `CreateCostAdjustment`: after costperiod check and before locking balances, loop over lines and call `stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, line.WarehouseID)`.

- [ ] **Step 5: HTTP error mapping**

Import `stockfreeze` and add case before default:
```go
case errors.Is(err, stockfreeze.ErrFrozen):
    httpx.Error(c, http.StatusConflict, "WAREHOUSE_FROZEN", "warehouse is frozen for stocktake")
```
in inventory `cost_handler.go` `handleError`, sales `handler.go` error handler, purchase `handler.go` error handler (find each switch on costperiod.ErrClosed and add adjacent case).

- [ ] **Step 6: Run Go tests**

Run: `go vet ./...` and `go test ./internal/modules/...` — PASS (update unit tests only if freeze query stubbing needed; existing unit tests use sql mocks? integration covers SQL).

- [ ] **Step 7: Commit**

```bash
git add internal/modules/purchase internal/modules/sales internal/modules/inventory/infra/postgres/cost_repository.go internal/modules/inventory/http/cost_handler.go
git commit -m "feat(stage-4d1): enforce stocktake freeze and evaluate alerts in inventory writers"
```

---

### Task 9: Inventory operations HTTP handlers and API wiring

**Files:**
- Create: `internal/modules/inventory/http/operations_handler.go`
- Create: `internal/modules/inventory/http/operations_handler_test.go` (error mapping/parse tests if practical)
- Modify: `cmd/api/main.go`

- [ ] **Step 1: Handler routes** (`RegisterOperations`)

Register on `/inventory` group:
- `GET /transfers` (`inventory.transfer.read`) -> listTransfers
- `POST /transfers` (`inventory.transfer.write`) -> createTransfer
- `GET /transfers/:id` (`inventory.transfer.read`) -> getTransfer
- `GET /stocktakes`, `POST /stocktakes`, `GET /stocktakes/:id` (`stocktake.read/write`), `POST /stocktakes/:id/post`, `POST /stocktakes/:id/cancel` (`inventory.stocktake.write`)
- `GET /reservations` (`inventory.reservation.read`), `POST /reservations` (`inventory.reservation.write`), `GET /reservations/:id` (`read`), `POST /reservations/:id/release` (`write`)
- `POST /alert-rules`, `GET /alert-rules` (`inventory.alert.write/read`), `GET /alerts` (`inventory.alert.read`)

Request DTOs:
- `createTransferRequest{TransferDate string; FromWarehouseID string; ToWarehouseID string; Reason string; Remark string; Lines []struct{MaterialID, Quantity, Remark string}}` — parse date `2006-01-02`, decimal quantity `decimal.NewFromString(strings.TrimSpace(...))`; invalid -> 400 BAD_REQUEST.
- `createStocktakeRequest{WarehouseID, StocktakeDate, Remark string}`.
- `postStocktakeRequest{Lines []struct{MaterialID, CountedQty string}}` — parse decimals; invalid -> 400 STOCKTAKE_INVALID/BAD_REQUEST (decode failure -> BAD_REQUEST).
- `createReservationRequest{OrderID string}`.
- `saveAlertRuleRequest{WarehouseID, MaterialID, MinQty string; MaxQty *string; Active *bool}` — parse min required decimal; max optional (nil or empty string? empty -> nil? Use pointer string: nil means omitted; if pointer and trimmed empty -> nil), 400 ALERT_RULE_INVALID on parse errors.

Response DTOs (all numeric strings via `StringFixed(6)` for qty/cost, `StringFixed(4)` for amounts; dates `2006-01-02`; timestamps RFC3339 default `time.Time`):
- `transferResponse{ID, TenantID, OrgID, Code, TransferDate, FromWarehouseID, FromWarehouseName, ToWarehouseID, ToWarehouseName, Status, Reason, Remark, CreatedBy, CreatedAt, LineCount, Lines []transferLineResponse,omitempty}`; line `{ID, LineNo, MaterialID, MaterialCode, MaterialName, Quantity, UnitCost, Amount, Remark}`.
- `stocktakeResponse{ID, TenantID, OrgID, Code, WarehouseID, WarehouseName, StocktakeDate, Status, Remark, GainAmount, LossAmount, VoucherCode, CreatedBy, CreatedAt, PostedBy, PostedAt *time.Time, CancelledBy, CancelledAt *time.Time, LineCount, Lines []stocktakeLineResponse,omitempty}`; line `{ID, LineNo, MaterialID, MaterialCode, MaterialName, SystemQty, CountedQty, DiffQty, UnitCost, DiffAmount}`.
- `reservationResponse{ID, TenantID, OrgID, Code, OrderID, OrderCode, WarehouseID, WarehouseName, Status, CreatedBy, CreatedAt, ReleasedAt *time.Time, ReleasedBy, LineCount, Lines []reservationLineResponse,omitempty}`; line `{ID, OrderLineID, MaterialID, MaterialCode, MaterialName, Quantity, RemainingQty, ConsumedQty, ReleasedQty}`.
- `alertRuleResponse{ID, TenantID, OrgID, WarehouseID, WarehouseName, MaterialID, MaterialCode, MaterialName, MinQty string, MaxQty *string, Active bool, CreatedBy, UpdatedBy, CreatedAt, UpdatedAt}`.
- `stockAlertResponse{ID, TenantID, RuleID, WarehouseID, WarehouseName, MaterialID, MaterialCode, MaterialName, AlertType, Status, AvailableQty, MinQty, MaxQty *string, TriggeredAt, ResolvedAt *time.Time, UpdatedAt}`.

Handlers:
- createTransfer -> `httpx.Created(c, response)`; audit `inventory.transfer.create` resource `inventory_transfer`.
- listTransfers filters `warehouse_id`, `material_id`, `keyword`, `date_from`, `date_to` parse optional dates/UUIDs.
- createStocktake -> 201, audit `inventory.stocktake.create`; get/list; postStocktake -> 200, audit `inventory.stocktake.post`; cancelStocktake -> 200, audit `inventory.stocktake.cancel`.
- createReservation -> 201, audit `inventory.reservation.create`; release -> 200, audit `inventory.reservation.release`; get/list with filters.
- saveAlertRule -> 200, audit `inventory.alert_rule.save` resource `inventory_alert_rule`, before nil after response; list rules (filters `warehouse_id`, `material_id`, `active` query "true"/"false"); list alerts (filters `status`, `alert_type`, `warehouse_id`, `material_id`).

Error mapping `handleError`:
- `domain.ErrNotFound`, `gldomain.ErrNotFound` -> 404 NOT_FOUND
- `domain.ErrReasonRequired` -> 400 REASON_REQUIRED
- `domain.ErrCrossOrgTransfer` -> 400 CROSS_ORG_TRANSFER
- `domain.ErrTransferInvalid` -> 400 TRANSFER_INVALID
- `domain.ErrStocktakeInvalid` -> 400 STOCKTAKE_INVALID
- `domain.ErrReservationInvalid` -> 400 RESERVATION_INVALID
- `domain.ErrAlertRuleInvalid` -> 400 ALERT_RULE_INVALID
- `domain.ErrInvalidInput` -> 400 BAD_REQUEST
- `domain.ErrInsufficientStock` -> 409 INSUFFICIENT_STOCK
- `stockfreeze.ErrFrozen` -> 409 WAREHOUSE_FROZEN
- `domain.ErrStocktakeInProgress` -> 409 STOCKTAKE_IN_PROGRESS
- `domain.ErrStocktakeStale` -> 409 STOCKTAKE_STALE
- `domain.ErrInvalidStatus` -> 409 INVALID_STATUS
- `domain.ErrReservationExists` -> 409 RESERVATION_EXISTS
- `domain.ErrConflict` -> 409 CONFLICT
- `costperiod.ErrClosed` -> 409 COST_PERIOD_CLOSED
- `gldomain.ErrPeriodClosed` -> 409 PERIOD_CLOSED
- `gldomain.ErrConflict`, `gldomain.ErrDuplicateSource` -> 409 GL_CONFLICT
- `gldomain.ErrUnbalanced` -> 400 UNBALANCED; `ErrAccountNotLeaf` -> 400 ACCOUNT_NOT_LEAF; `ErrAccountDisabled` -> 400 ACCOUNT_DISABLED; `gldomain.ErrInvalidInput` -> 400 BAD_REQUEST
- default log + 500.

- [ ] **Step 2: Wire in `cmd/api/main.go`**

After cost period registration:
```go
inventoryTransferService := inventoryapp.NewTransferService(inventorypostgres.NewTransferRepository(db), codeRuleService)
inventoryStocktakeService := inventoryapp.NewStocktakeService(inventorypostgres.NewStocktakeRepository(db), codeRuleService)
inventoryReservationService := inventoryapp.NewReservationService(inventorypostgres.NewReservationRepository(db), codeRuleService)
inventoryAlertService := inventoryapp.NewAlertService(inventorypostgres.NewAlertRepository(db))
inventoryhttp.RegisterOperations(protected, inventoryTransferService, inventoryStocktakeService, inventoryReservationService, inventoryAlertService, auditService, log)
```

- [ ] **Step 3: Build/check**

Run: `go build ./...` and `go vet ./...`; resolve compile errors. Commit.

```bash
git add internal/modules/inventory/http/operations_handler.go internal/modules/inventory/http/operations_handler_test.go cmd/api/main.go
git commit -m "feat(stage-4d1): expose inventory operations API"
```

---

### Task 10: SDK, OpenAPI 1.10.0, frontend, check-frontend

**Files:**
- Modify: `packages/sdk/src/inventory.ts`
- Modify: `api/openapi.yaml`
- Modify: `apps/web/src/router/index.ts`, `apps/web/src/layouts/DefaultLayout.vue`
- Create: `apps/web/src/views/inventory/TransferListView.vue`, `StocktakeListView.vue`, `ReservationListView.vue`, `AlertListView.vue`
- Modify: `apps/web/src/views/inventory/BalanceListView.vue`, `TransactionListView.vue`
- Modify: `apps/web/src/views/sales/OrderListView.vue` (ship dialog own reservation handling)
- Modify: `scripts/test/check-frontend.mjs`

- [ ] **Step 1: SDK** (`packages/sdk/src/inventory.ts`)

Add interfaces matching handler responses (strings for numbers, `status` string unions):
`InventoryTransferLine`, `InventoryTransfer`, `CreateInventoryTransferInput{transfer_date, from_warehouse_id, to_warehouse_id, reason, remark?, lines:[{material_id, quantity, remark?}]}`, `InventoryStocktakeLine`, `InventoryStocktake`, `CreateInventoryStocktakeInput`, `PostInventoryStocktakeInput{lines:[{material_id, counted_qty}]}`, `InventoryReservationLine`, `InventoryReservation`, `CreateInventoryReservationInput{order_id}`, `InventoryAlertRule`, `SaveInventoryAlertRuleInput`, `InventoryStockAlert`.
Add `inventoryApi` methods:
- `transfers(params?, signal?)` GET `/inventory/transfers?...`, `transfer(id)`, `createTransfer(input, idempotencyKey)` POST (pass `{ idempotencyKey }`), `stocktakes`, `stocktake`, `createStocktake(input, idempotencyKey)`, `postStocktake(id, input, idempotencyKey)`, `cancelStocktake(id, idempotencyKey)`, `reservations`, `reservation`, `createReservation(input, idempotencyKey)`, `releaseReservation(id, idempotencyKey)`, `alertRules(params?)`, `saveAlertRule(input, idempotencyKey)`, `stockAlerts(params?)`.
Use existing `queryString` helper and `api.get/post` style.

- [ ] **Step 2: OpenAPI** (`api/openapi.yaml`)

Bump `version: 1.10.0` and description mention Stage 4D-1. Add paths for transfers (GET/POST, GET `{id}`), stocktakes (GET/POST, GET `{id}`, POST `{id}/post`, POST `{id}/cancel`), reservations (GET/POST, GET `{id}`, POST `{id}/release`), alert-rules (GET/POST), alerts (GET). Each POST includes `Idempotency-Key` header parameter (`$ref` to existing component if present; check naming, otherwise inline `IdempotencyKey`), 200/201 and 400/403/404/409 error responses consistent with cost adjustment docs. Add schemas (`InventoryTransfer`, `InventoryTransferLine`, `CreateInventoryTransferInput`, `InventoryStocktake`, `InventoryStocktakeLine`, `CreateInventoryStocktakeInput`, `PostInventoryStocktakeInput`, `InventoryReservation`, `InventoryReservationLine`, `CreateInventoryReservationInput`, `InventoryAlertRule`, `SaveInventoryAlertRuleInput`, `InventoryStockAlert`, paged wrappers if pattern uses generic or inline). Fix existing `InventoryBalance` schema add `avg_cost`; `InventoryTransaction.direction` enum add `adjust`. Add permissions in descriptions.

- [ ] **Step 3: Frontend routes/menu**

`router/index.ts` add routes under inventory:
- `/inventory/transfers` name `inventory-transfers`, meta title 库存调拨, permission `inventory.transfer.read`, component TransferListView.
- `/inventory/stocktakes` `inventory-stocktakes`, 库存盘点, `inventory.stocktake.read`, StocktakeListView.
- `/inventory/reservations` `inventory-reservations`, 库存预留, `inventory.reservation.read`, ReservationListView.
- `/inventory/alerts` `inventory-alerts`, 库存预警, `inventory.alert.read`, AlertListView.
`DefaultLayout.vue` add menu items under inventory menu gated by read permissions; update computed `canInventory` group visibility flags to include new read permissions.

- [ ] **Step 4: Frontend views**

Follow `CostAdjustmentListView.vue` patterns (PageHeader, filters, table, pagination, drawer/dialog, `createIdempotencyKey`/`newIdempotencyKey` helpers from `@/utils/idempotency`, `shouldRetainIdempotencyKey`, `ElMessage`).
- TransferListView: list with filters (warehouse select via `masterDataApi.warehouses`, keyword, date range maybe); create dialog with from/to warehouse selects (same options, validate distinct), date (default today), reason, remark, line rows material select + quantity; refresh balances via `inventoryApi.balances({warehouse_id, material_id, page_size:1})` to display available; submit with idempotency key, disable saving, confirm dialog; detail drawer shows lines with unit_cost/amount.
- StocktakeListView: list filters warehouse/status; create dialog warehouse/date/remark; detail drawer loads stocktake lines, allows editing counted_qty rows when `status==='counting'`; submit post with idempotency key calling `postStocktake`, shows gain/loss/voucher; cancel action confirm calling `cancelStocktake`; refresh detail/list.
- ReservationListView: list filters status/order maybe; create dialog selecting approved/partially_shipped sales orders (`salesApi.orders({status:'approved'})` and also partially_shipped; combine two calls) showing order code/warehouse; detail drawer lines; release button for active with confirm + idempotency key.
- AlertListView: tabs/sections: stock alerts table (filters status/alert_type, columns warehouse/material/type/status/available/min/max/triggered/resolved) and rules table + save dialog (warehouse/material/min_qty/max_qty/active), upsert with idempotency key.
- BalanceListView: unchanged fields; maybe no change needed; TransactionListView: direction tag helper include `adjust` -> "调整", and add/display biz_type mapping including new biz types (`inventory_transfer`, `stocktake_gain`, `stocktake_loss`); add biz_type display text.
- OrderListView ship dialog: when loading ship balances in `openShipDialog`/`loadShipBalances`, also fetch active reservation for order via `inventoryApi.reservations({order_id, status:'active', page_size:1})`; compute per-material own reserved remaining from reservation lines and set `available_qty = available + ownReserved` for display/validation so own reserved stock is shippable; ensure validation totals per material handle multiple lines. Backend authoritative.

- [ ] **Step 5: Update `scripts/test/check-frontend.mjs`**

Add router assertions for 4 routes/permissions, layout assertions for menu labels/permission gates, inventory views checks (files contain expected API calls/permission computed/buttons), SDK assertions for new types/methods/endpoints/idempotency, OpenAPI assertions: version 1.10.0, new paths, schemas, permissions, `InventoryBalance.avg_cost`, `InventoryTransaction.direction` includes adjust. Keep existing assertions intact.

- [ ] **Step 6: Verify**

Run: `pnpm typecheck:web`, `pnpm test:frontend`, `pnpm build:web` — all PASS. Commit.

```bash
git add packages/sdk/src/inventory.ts api/openapi.yaml apps/web scripts/test/check-frontend.mjs
git commit -m "feat(stage-4d1): add inventory operations SDK, OpenAPI, and web UI"
```

---

### Task 11: Integration tests, runner script, package command

**Files:**
- Create: `tests/api/stage4d1_test.go`
- Create: `scripts/test/stage4d1-api.ps1`
- Modify: `package.json` add `"test:api:stage4d1": "powershell -ExecutionPolicy Bypass -File ./scripts/test/stage4d1-api.ps1"`

- [ ] **Step 1: Runner script**

Copy `scripts/test/stage4c2-api.ps1` to `stage4d1-api.ps1` with: `$testDatabase = 'mlf_erp_stage4d1_test'`, `$apiPort = 18103`, `$apiProcessName = 'api-stage4d1'`, messages 'Stage 4D1', test run `go test -tags=integration ./tests/api -run 'TestStage4D1' -count=1 -v`. Keep reset/migrate/seed/demo/build/run/finally cleanup identical.

- [ ] **Step 2: Integration test file** `tests/api/stage4d1_test.go`

Package `api_test`, build tag `//go:build integration`. `TestStage4D1(t *testing.T)` with `env := setupEnv(t)` style copied from `stage4c_test.go`/`stage4c2_test.go`: creates admin client, login, deactivate approval flows (`stage4CDeactivateApprovalFlows` or equivalent helper), fetch demo warehouse/material or create own via existing helpers, ensure supplier/customer via existing stage helpers or demo IDs. Use unique materials per subtest or dedicated warehouses to avoid cross-test interference; create warehouses via `POST /api/v1/warehouses`? Use helpers from existing tests if present (`stage4CCreateMaterial`, etc.). Check existing helper names before coding and reuse `mustPost`, `expectError`, `inventoryBalance`, `stage3ICreatePurchaseReceipt`, `stage4CPostAdjustment`, `stage4CVoucherLines`, `stage4C2EnsurePeriodOpen`, etc. Add local helpers in stage4d1_test.go for creating warehouses, creating + approving + optionally reserving sales orders, posting transfers/stocktakes/alert rules, querying balances/transactions by biz_id, querying outbox via a test-only SQL? Tests are HTTP-only (no DB connection) — outbox verification via? Existing tests likely only HTTP. We can verify outbox events via `GET /inventory/alerts`? Outbox not exposed. Design says data verification in clean DB uses psql; for API test, maybe query outbox through a test helper using DB? Existing tests are pure HTTP (client to API). Check whether any test opens DB directly. If not, outbox assertions can only be in clean DB SQL verification. But test plan item 7 says outbox data check; we can perform psql queries after clean run. For dedicated integration test, assert alert API behavior. Possibly add a debug endpoint? No. So outbox verification via psql in clean verification step.

Subtest list (each named):
1. `transfer_success_and_idempotency`: create two warehouses same org; stock warehouse A via purchase receipt (or use existing stage3ICreatePurchaseReceipt); create transfer A->B with idempotency key; assert 201, code prefix TR, unit_cost=source avg_cost, amount, source balance decreased (on_hand/available), destination increased and weighted avg (seed B with existing stock via earlier receipt to test weighted avg); transactions two rows biz_type inventory_transfer with directions out/in and matching biz_id; no GL voucher for source_type inventory_transfer (use GL voucher list endpoint filter? existing helper find voucher by source maybe API `/finance/vouchers?source_type=...` or query? Use API list if supports source_type filter; else check GL list total unchanged or trial balance? Simpler check `GET /finance/vouchers?source_type=inventory_transfer` empty if filter exists; inspect handler support. Or rely on reconciliation unchanged: create transfer and verify inventory valuation total unchanged and GL inventory total unchanged / reconciliation balanced. Do idempotent replay same key + body returns same ID/code and counts unchanged; same key different body 409 IDEMPOTENCY_CONFLICT.
2. `transfer_validation_and_rollback`: same warehouse 400 TRANSFER_INVALID/400; duplicate material 400; cross-org warehouse 400 CROSS_ORG_TRANSFER (create warehouse in another org via API as admin? existing tests create org fixture in stage3b etc.; create org via API or use demo? Need org2; create org with parent HQ via POST /system/orgs or existing helper; create warehouse bound to org2); insufficient stock 409 INSUFFICIENT_STOCK and no transfer/transactions; reason missing 400 REASON_REQUIRED; future date 400; closed cost period (close current month? careful all subsequent tests same period. Use a dedicated earlier open period date? Cost period close only allows year/month <= current; use previous month? Transactions in previous month would affect reports maybe but okay. Better ensure period open for current month and create stock in current; to test closed, close previous month and attempt transfer dated previous month; then reopen via `stage4C2EnsurePeriodOpen` helper. Need stock in that month? Transfer dated previous month requires stock available current (balance not date dependent) and costperiod check on transfer date; GL not involved. Do close previous month via inventory cost period close API; attempt transfer dated prev month -> 409 COST_PERIOD_CLOSED; reopen; no side effects. Also frozen warehouse -> 409 WAREHOUSE_FROZEN tested in stocktake subtest.
3. `stocktake_freeze_and_post_gl`: pick warehouse with stock (two materials with known avg/qty); create stocktake -> 201 counting with snapshot lines system_qty/avg cost; second create same warehouse -> 409 STOCKTAKE_IN_PROGRESS; while counting: sales ship from that warehouse -> 409 WAREHOUSE_FROZEN; purchase receipt into it -> 409 WAREHOUSE_FROZEN; transfer out/in -> 409 WAREHOUSE_FROZEN; cost adjustment -> 409 WAREHOUSE_FROZEN; reservation create for ordered warehouse -> 409 WAREHOUSE_FROZEN; other warehouse ops still succeed. Post stocktake with counted qty: material1 gain (+5), material2 loss (-2, ensure available enough). Assert 200 posted, gain/loss amounts = expected (snapshot avg cost per material), voucher_code prefix GL, lines diff; balances on_hand/available updated, avg_cost unchanged, available=on_hand-reserved; transactions stocktake_gain in / stocktake_loss out with amounts; GL voucher exists source_type/source id with type stocktake lines: Dr inventory (gain), Cr inventory_gain_loss (6402 gain), Dr inventory_gain_loss (loss), Cr inventory (loss), balanced; reconciliation balanced (and org inventory valuation change equals gain-loss); post again -> 409 INVALID_STATUS; cancel after post -> 409 INVALID_STATUS. Freeze lifted: after post, shipment/receipt works.
4. `stocktake_cancel_and_errors`: new counting on warehouse; cancel -> 200 cancelled; freeze lifted (post/cancel/receipt succeeds); cancel again 409 INVALID_STATUS; create stocktake on empty warehouse/material -> 400 STOCKTAKE_INVALID (warehouse with no balances); unknown/duplicate/negative counted lines -> 400 STOCKTAKE_INVALID (duplicate material in lines, unknown material); stale: hard to simulate via API because freeze blocks writers; could test stale via SQL? skip direct or use SQL not available. Loss exceeding available (especially with reservation) -> 409 INSUFFICIENT_STOCK and stocktake remains counting (detail still counting, no txn/voucher), then cancel cleans up. Closed cost period: close prev month, create stocktake dated prev month -> 409 COST_PERIOD_CLOSED? Actually create stocktake check EnsureOpen; yes. reopen. Closed GL period test: close GL period then post stocktake (with diff) -> 409 PERIOD_CLOSED rollback still counting; reopen GL period (existing helper stage3? find helper for GL period close/reopen; may use API `/finance/periods` close/reopen; existing stage4b2c or stage3 tests helpers). If complex, test at create/post and reopen via existing API calls; keep.
5. `reservation_lifecycle_and_ship`: stock warehouse 10 units material; create/approve sales order A qty 6; create reservation -> 201 active code RS, balance reserved=6 available=4 on_hand=10; duplicate reservation 409 RESERVATION_EXISTS; create/approve order B qty 5; ship B qty 5 -> 409 INSUFFICIENT_STOCK (only 4 available) no shipment; ship A qty 2 -> 201 (uses own reserved 2): balance on_hand=8, reserved=4, available=4; reservation line remaining 4 consumed 2; transactions; ship A remaining 4 -> on_hand=4, reserved=0, available=4; reservation status consumed; order A shipped; B can now ship 4? B needed 5 -> still insufficient (4 available) confirm. Also no-reservation order C legacy ship uses available normally.
6. `reservation_release_cancel_and_validation`: stock 10, order approved qty 4, reserve -> reserved4 available6; explicit release -> 200 released, reserved0 available10; release again 409 INVALID_STATUS; create another reservation; cancel order -> 200 order cancelled, reservation released, balances restored; cancel releases even partially shipped? partially shipped with reservation remaining: ship 1 then cancel order -> 409 INVALID_STATUS (existing semantics) reservation stays active; explicit release remaining works. Validation: draft order reservation -> 400 RESERVATION_INVALID; shipped order -> 400; unknown order 404; insufficient available (reserve qty>available) 409 INSUFFICIENT_STOCK no reservation/balance change; reservation list/detail filters; is order cancellation with freeze and active reservation -> 409 WAREHOUSE_FROZEN and order stays approved; cancel order without reservation while frozen succeeds (design).
7. `alerts_rules_evaluation_dedup_outbox_effect`: choose dedicated material+warehouse (to avoid other alerts); save rule min=5 max=10 active true -> 200 rule; current available 0 <5 -> rule save evaluation creates active low alert; GET /alerts?status=active&warehouse_id&material_id returns low active available 0; available_qty changes (receive stock 3) keep active low no duplicate active count; receive more to 12 -> old low resolved + active high triggered; GET alerts status active shows high only, status resolved contains low; decrease to 4 (ship 8 via order) -> high resolved, new low active (new alert id); update rule min=2 max=nil -> low active resolved (no active alerts); invalid rules: negative min 400 ALERT_RULE_INVALID; max<min 400; unknown warehouse/material 404; inactive rule save resolves active; list filters; alert evaluated on transfer/stocktake/reservation etc. at least covered via receive/ship and maybe reservation lowering available triggers low. Outbox event counts verified in clean DB data check (psql) and maybe via dedicated test if DB connection helper exists (avoid).
8. `concurrency_and_authorization`: concurrent transfer from same source stock qty 10 with two concurrent qty 8 transfers -> exactly one 201 one 409, source balance non-negative (no oversell) and single transfer persisted; concurrent create stocktake same warehouse -> exactly one 201 one 409 STOCKTAKE_IN_PROGRESS; concurrent reservations for same order -> one 201 one 409 RESERVATION_EXISTS (or conflict); idempotency replay/conflict for stocktake post/cancel/reservation release/alert rule/transfer; permission: `demo_dept` login gets 403 on new endpoints (list/create/post/release/alert-rules/alerts); cleanup: cancel any counting stocktakes, release active reservations, reopen cost/GL periods, ensure no counting left.
9. `scope_audit_and_contracts` maybe merged into above: `demo_dept` user data scope? Check 403 sufficient per design. Audit entries: query `/system/audit-logs`? Existing audit endpoint path? Find helper or use `GET /api/v1/audit/logs`? Inspect stage tests for audit assertions. Add audit checks for create actions if easy.

Note: In tests, each subtest should isolate using its own warehouse(s) and materials to keep alerts/balances independent. Creating warehouses/materials via masterdata API; need org IDs. Use default org from `/auth/me` or `/system/orgs`. Existing helpers may exist (`stage3BCreateWarehouse` etc.). Check before coding and write local helpers as needed.

- [ ] **Step 3: Run focused tests twice**

Run: `pnpm test:api:stage4d1` twice. Expected: all TestStage4D1 subtests PASS both runs (script recreates dedicated DB each run), record durations.

- [ ] **Step 4: Commit**

```bash
git add tests/api/stage4d1_test.go scripts/test/stage4d1-api.ps1 package.json
git commit -m "test(stage-4d1): add inventory operations API integration coverage"
```

---

### Task 12: Documentation, clean-database regression, data verification, reviews

**Files:**
- Modify: `internal/modules/inventory/README.md`, `sales/README.md`, `purchase/README.md`
- Modify: `docs/superpowers/plans/2026-11-25-audit-follow-up.md` (mark 4D-1 items with progress/notes consistent with prior stages)
- Create: `docs/reports/2026-12-30-stage-4d1-inventory-operations.md`

- [ ] **Step 1: README updates**

Inventory README: permission list incl. 8 new, new endpoints, business rules (transfers same org no GL, stocktake freeze/post/cancel + GL mapping `inventory_gain_loss->6402`, reservation semantics incl. no auto reserve at approval + ship consumption/cancel release, alert thresholds/evaluation/outbox/known limits), biz types (`inventory_transfer`, `stocktake_gain`, `stocktake_loss`), migration 35, test script DB/port, known limitations.
Sales README: shipment consumes active reservation, cancellation transactional release, freeze/alerts, error `WAREHOUSE_FROZEN`.
Purchase README: receipt/return freeze + alert evaluation + error.

- [ ] **Step 2: Clean database Stage 3B–4D1**

Create clean DB `mlf_erp_stage4d1_clean`, migrate up (verify migration 35), seed, demo, run API on port (use existing pattern from previous clean run: likely manual powershell commands or script copied with regex `TestStage3|TestStage4`; port 18098 per design). Run `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v`. Expected: all stage tests Stage 3B–4D1 pass. Record duration/top-level test count.

- [ ] **Step 3: Data verification SQL**

Run psql queries against clean DB and record results in report:
- `SELECT version, dirty FROM schema_migrations;` (35/false)
- `SELECT count(*) FROM erp.inventory_balances WHERE available <> on_hand - reserved OR on_hand < 0 OR reserved < 0 OR available < 0;` = 0
- `SELECT count(*) FROM erp.inventory_transfers t WHERE NOT EXISTS (...out...) OR NOT EXISTS (...in...) OR out.amount <> in.amount OR out.quantity <> in.quantity;` = 0
- `SELECT count(*) FROM erp.inventory_stocktakes WHERE status='counting';` = 0 (cleanup)
- stocktake posted totals vs transactions sum gain/loss and vouchers: check count posted where gain/loss mismatch transactions; count stocktake vouchers with unbalanced lines = 0.
- `SELECT count(*) FROM erp.inventory_reservations WHERE status='active';` = 0 after cleanup; balance reserved vs sum active reservation remaining per warehouse/material mismatch = 0.
- active alerts duplicate per `(rule_id, alert_type)` = 0; outbox event counts by event_type (`inventory.stock_alert.triggered/resolved`) > 0; alerts active/resolved consistent.
- GL/reconciliation: inventory reconciliation balanced via API or SQL; `gl_vouchers` duplicate `(tenant_id, source_type, source_id)` = 0; closed periods none (`inventory_cost_periods status='closed'` = 0, `gl_periods status='closed'` = 0).
- existing invariants: negative stock 0, unbalanced vouchers 0, orphan lines 0, code rules present for 3 new entities.
Record raw outputs/numbers in report.

- [ ] **Step 4: Report**

Write `docs/reports/2026-12-30-stage-4d1-inventory-operations.md` following prior reports: scope/decisions, schema/migration 35, API list/error codes/permissions, implementation details, tests (unit counts, Stage4D1 subtest list/results/two runs, clean DB results, static checks), data verification outputs, known limitations, review status/verdict placeholders updated after review, commit list.

- [ ] **Step 5: Static checks**

Run `gofmt -l ./cmd ./internal ./db` (ensure clean; run `pnpm fmt:go` if needed), `go vet ./...`, `go test ./...`, `pnpm typecheck:web`, `pnpm test:frontend`, `pnpm build:web`. Expected all PASS.

- [ ] **Step 6: Commit docs/report; dispatch independent spec review and quality review subagents**

Review prompts must cover: spec/design coverage, migration/constraint/GL/reconciliation correctness, reservation consumption/cancel atomicity/edge cases, freeze coverage all write paths, alert dedup/suppression/outbox, idempotency/permissions/scope, frontend/OpenAPI/SDK consistency, test coverage/concurrency, docs accuracy. Fix findings with focused commits/tests; re-run affected checks; update report with final verdicts; push branch `git push -u origin stage-4d1-inventory-operations` and report to user.

---

## Self-Review Notes

- Spec coverage: migration 35 (§3), stockfreeze/stockalert (§4), transfers (§5.1), stocktakes/GL (§5.2), reservations and sales integration (§5.3), alerts API (§5.4), API/errors/idempotency/audit/scope (§6), SDK/OpenAPI/UI (§7), tests/clean DB (§8), docs/acceptance (§9), limitations (§10) all mapped to Tasks 1–12.
- Conventions: all new money/qty responses use fixed decimal strings; all new write transactions check cost period where valuation changes and lock balances stably by `(warehouse_id, material_id)`; new POST routes are idempotency-protected; new permissions are granted to admin and checked by `RequirePermission`.
- Stocktake diff amount uses `Round(counted*unit_cost,4) - Round(system_qty*unit_cost,4)` so inventory valuation delta exactly matches GL gain/loss and reconciliation remains within tolerance.
