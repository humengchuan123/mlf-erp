# Stage 4D-2 Batch / Serial / Shelf Life Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add material-level batch and serial tracking with expiry dates, FEFO/FIFO allocation on shipment, batch/serial restoration on returns, traceability queries from receipt through shipment to returns, a batch/traceability web page, and full regression coverage without changing legacy untracked flows.

**Architecture:** Migration 36 adds material tracking flags, batch master/balances/transactions, serial master/events, receipt-line batch columns and `inventory.batch.read`. A shared `internal/platform/lottrack` package holds errors and pure date/serial validation helpers. Purchase receipt, sales shipment, sales return, and purchase return repositories extend their existing single transactions to resolve batches/serials, allocate FEFO/FIFO, write batch/serial ledgers, and validate tracked material rules. A new inventory batch module exposes read-only batch/serial/traceability APIs. Tracked-material transfers and non-zero stocktake adjustments are rejected with 409 `TRACKED_MATERIAL_UNSUPPORTED`. SDK/OpenAPI 1.11.0 and Vue UI add batch/traceability page and tracking fields on material/receipt/shipment/return forms.

**Tech Stack:** Go 1.25, Gin, pgx/v5, PostgreSQL, shopspring/decimal, Vue 3 + Element Plus + TypeScript SDK, OpenAPI, PowerShell integration scripts.

---

## File Map

- Migration: `db/migrations/000036_batch_serial_shelf_life.up.sql` / `.down.sql`, `db/migrations/README.md`, `cmd/seed/main.go`.
- Platform: `internal/platform/lottrack/lottrack.go` + tests.
- Masterdata: `internal/modules/masterdata/domain/material.go`, `app/material_service.go`, `http/dto.go`, `http/crud_handler.go` (response mapping/validation), `apps/web/src/views/masterdata/MaterialListView.vue`.
- Purchase: `domain/{receipt,return,errors}.go`, `app/{receipt_service,operation_approval,return_service}.go`, `http/handler.go`, `infra/postgres/{order_repository,return_repository}.go`.
- Sales: `domain/{shipment,return,errors}.go`, `app/{shipment_service,operation_approval,return_service}.go`, `http/handler.go`, `infra/postgres/{repository,return_repository}.go`.
- Inventory:
  - guards: `domain/{transfer,stocktake}.go`, `infra/postgres/{transfer_repository,stocktake_repository,ops_helpers}.go`, `http/operations_handler.go`.
  - batch APIs: `domain/batch.go`, `app/batch_service.go`, `infra/postgres/batch_repository.go`, `http/batch_handler.go`.
  - wiring: `cmd/api/main.go`.
- SDK/OpenAPI/UI: `packages/sdk/src/{inventory,masterdata,purchase,sales}.ts`, `api/openapi.yaml`, `apps/web/src/views/inventory/BatchTraceView.vue`, `apps/web/src/views/masterdata/MaterialListView.vue`, `apps/web/src/views/purchase/OrderListView.vue`, `apps/web/src/views/purchase/PurchaseReturnListView.vue`, `apps/web/src/views/sales/{OrderListView,SalesReturnListView}.vue`, `apps/web/src/router/index.ts`, `apps/web/src/layouts/DefaultLayout.vue`, `scripts/test/check-frontend.mjs`.
- Tests/scripts: `tests/api/stage4d2_test.go`, `scripts/test/stage4d2-api.ps1`, `package.json`.
- Docs/report: module READMEs, roadmap, `docs/reports/2026-12-30-stage-4d2-batch-serial-shelf-life.md`.

---

### Task 1: Migration 36, permission seed, migration README

**Files:** `db/migrations/000036_batch_serial_shelf_life.up.sql`, `.down.sql`, `db/migrations/README.md`, `cmd/seed/main.go`.

- [ ] **Step 1: Write `000036_batch_serial_shelf_life.up.sql`**

```sql
-- Stage 4D-2: inventory batches, serial numbers, shelf life tracking.

ALTER TABLE erp.materials
    ADD COLUMN batch_managed boolean NOT NULL DEFAULT false,
    ADD COLUMN serial_managed boolean NOT NULL DEFAULT false,
    ADD COLUMN shelf_life_days integer NOT NULL DEFAULT 0,
    ADD CONSTRAINT materials_shelf_life_days_check CHECK (shelf_life_days >= 0);

CREATE TABLE erp.inventory_batches (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    material_id uuid NOT NULL,
    batch_no text NOT NULL,
    production_date date,
    expiry_date date,
    status text NOT NULL DEFAULT 'active',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_batches_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_batches_material_batch_key UNIQUE (tenant_id, material_id, batch_no),
    CONSTRAINT inventory_batches_batch_no_check CHECK (btrim(batch_no) <> ''),
    CONSTRAINT inventory_batches_status_check CHECK (status IN ('active', 'blocked')),
    CONSTRAINT inventory_batches_dates_check CHECK (production_date IS NULL OR expiry_date IS NULL OR expiry_date >= production_date)
);
CREATE INDEX inventory_batches_material_idx ON erp.inventory_batches (tenant_id, material_id);
CREATE INDEX inventory_batches_expiry_idx ON erp.inventory_batches (tenant_id, expiry_date);

CREATE TABLE erp.inventory_batch_balances (
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    warehouse_id uuid NOT NULL,
    material_id uuid NOT NULL,
    batch_id uuid NOT NULL,
    on_hand numeric(19,6) NOT NULL DEFAULT 0 CHECK (on_hand >= 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, warehouse_id, material_id, batch_id),
    CONSTRAINT inventory_batch_balances_batch_fk
        FOREIGN KEY (tenant_id, batch_id) REFERENCES erp.inventory_batches (tenant_id, id)
);
CREATE INDEX inventory_batch_balances_material_idx ON erp.inventory_batch_balances (tenant_id, material_id);
CREATE INDEX inventory_batch_balances_batch_idx ON erp.inventory_batch_balances (tenant_id, batch_id);

CREATE TABLE erp.inventory_batch_transactions (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    warehouse_id uuid NOT NULL,
    material_id uuid NOT NULL,
    batch_id uuid NOT NULL,
    batch_no text NOT NULL,
    expiry_date date,
    direction text NOT NULL,
    biz_type text NOT NULL,
    biz_id uuid NOT NULL,
    biz_code text NOT NULL DEFAULT '',
    biz_date date NOT NULL,
    line_id uuid NOT NULL,
    original_line_id uuid NOT NULL,
    quantity numeric(19,6) NOT NULL CHECK (quantity > 0),
    occurred_at timestamptz NOT NULL DEFAULT now(),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_batch_transactions_batch_fk
        FOREIGN KEY (tenant_id, batch_id) REFERENCES erp.inventory_batches (tenant_id, id),
    CONSTRAINT inventory_batch_transactions_direction_check CHECK (direction IN ('in', 'out')),
    CONSTRAINT inventory_batch_transactions_biz_type_check
        CHECK (biz_type IN ('purchase_receipt', 'sales_shipment', 'sales_return', 'purchase_return'))
);
CREATE INDEX inventory_batch_transactions_batch_idx
    ON erp.inventory_batch_transactions (tenant_id, batch_id, occurred_at);
CREATE INDEX inventory_batch_transactions_line_idx
    ON erp.inventory_batch_transactions (tenant_id, line_id);
CREATE INDEX inventory_batch_transactions_original_idx
    ON erp.inventory_batch_transactions (tenant_id, original_line_id, biz_type);
CREATE INDEX inventory_batch_transactions_biz_idx
    ON erp.inventory_batch_transactions (tenant_id, biz_id);

CREATE TABLE erp.inventory_serials (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    material_id uuid NOT NULL,
    batch_id uuid,
    serial_no text NOT NULL,
    status text NOT NULL DEFAULT 'in_stock',
    warehouse_id uuid,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_serials_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_serials_material_serial_key UNIQUE (tenant_id, material_id, serial_no),
    CONSTRAINT inventory_serials_serial_no_check CHECK (btrim(serial_no) <> ''),
    CONSTRAINT inventory_serials_status_check
        CHECK (status IN ('in_stock', 'shipped', 'returned_to_supplier')),
    CONSTRAINT inventory_serials_batch_fk
        FOREIGN KEY (tenant_id, batch_id) REFERENCES erp.inventory_batches (tenant_id, id)
);
CREATE INDEX inventory_serials_lookup_idx ON erp.inventory_serials (tenant_id, material_id, status);
CREATE INDEX inventory_serials_warehouse_idx ON erp.inventory_serials (tenant_id, warehouse_id, material_id, status);
CREATE INDEX inventory_serials_batch_idx ON erp.inventory_serials (tenant_id, batch_id);

CREATE TABLE erp.inventory_serial_events (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    serial_id uuid NOT NULL,
    serial_no text NOT NULL,
    material_id uuid NOT NULL,
    batch_id uuid,
    warehouse_id uuid NOT NULL,
    event_type text NOT NULL,
    biz_id uuid NOT NULL,
    biz_code text NOT NULL DEFAULT '',
    biz_date date NOT NULL,
    line_id uuid NOT NULL,
    original_line_id uuid NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_serial_events_serial_fk
        FOREIGN KEY (tenant_id, serial_id) REFERENCES erp.inventory_serials (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_serial_events_type_check
        CHECK (event_type IN ('purchase_receipt', 'sales_shipment', 'sales_return', 'purchase_return'))
);
CREATE INDEX inventory_serial_events_serial_idx ON erp.inventory_serial_events (tenant_id, serial_id, occurred_at);
CREATE INDEX inventory_serial_events_line_idx ON erp.inventory_serial_events (tenant_id, line_id);
CREATE INDEX inventory_serial_events_biz_idx ON erp.inventory_serial_events (tenant_id, biz_id);

ALTER TABLE erp.purchase_receipt_lines
    ADD COLUMN batch_id uuid,
    ADD COLUMN batch_no text NOT NULL DEFAULT '',
    ADD COLUMN production_date date,
    ADD COLUMN expiry_date date,
    ADD CONSTRAINT purchase_receipt_lines_batch_fk
        FOREIGN KEY (tenant_id, batch_id) REFERENCES erp.inventory_batches (tenant_id, id);
CREATE INDEX purchase_receipt_lines_batch_idx ON erp.purchase_receipt_lines (tenant_id, batch_id);

INSERT INTO erp.permissions (code, name, module, type) VALUES
    ('inventory.batch.read', '查看批次与序列号', 'inventory', 'api')
ON CONFLICT (code) DO NOTHING;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.batch.read'
FROM erp.roles r
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
```

- [ ] **Step 2: Write `.down.sql`** — guard with `EXISTS` on any of the five new tables; drop `inventory_serial_events`, `inventory_serials`, `inventory_batch_transactions`, `inventory_batch_balances`, `inventory_batches`; drop receipt-line batch columns/index/FK; delete role permissions/permission; `ALTER TABLE erp.materials DROP CONSTRAINT IF EXISTS materials_shelf_life_days_check, DROP COLUMN IF EXISTS shelf_life_days, DROP COLUMN IF EXISTS serial_managed, DROP COLUMN IF EXISTS batch_managed`.
- [ ] **Step 3:** Add `inventory.batch.read` to `cmd/seed/main.go` permission list; document migration 36 in `db/migrations/README.md`.
- [ ] **Step 4:** Commit `feat(stage-4d2): add batch serial shelf-life schema`.

---

### Task 2: `internal/platform/lottrack`

**Files:** `internal/platform/lottrack/lottrack.go`, `lottrack_test.go`.

- [ ] Implement error sentinels (`ErrBatchInvalid`, `ErrBatchConflict`, `ErrBatchExpired`, `ErrSerialInvalid`, `ErrSerialExists`, `ErrSerialUnavailable`, `ErrInsufficientBatchStock`, `ErrTrackedMaterialUnsupported`).
- [ ] Implement `ResolveBatchDates(productionDate, expiryDate *time.Time, shelfLifeDays int) (*time.Time, *time.Time, error)`:
  - Normalize non-nil dates to UTC midnight; nil stays nil.
  - If `shelfLifeDays < 0` -> `ErrBatchInvalid`.
  - If production != nil && expiry == nil && shelfLifeDays > 0 -> expiry = production.AddDate(0,0,shelfLifeDays).
  - If expiry != nil && production != nil && expiry.Before(production) -> `ErrBatchInvalid`.
  - If shelfLifeDays > 0 && expiry == nil -> `ErrBatchInvalid`.
  - Return dates.
- [ ] Implement `NormalizeSerials(values []string) ([]string, error)` (trim, reject empty/duplicate -> `ErrSerialInvalid`, preserve order) and `QuantityMatchesSerialCount(quantity decimal.Decimal, serialCount int) bool` (quantity >=0, integer, equals count).
- [ ] Unit tests for date computations, invalid ranges, normalization, count matching. Run `go test ./internal/platform/lottrack/...`. Commit `feat(stage-4d2): add lot tracking validation helpers`.

---

### Task 3: Material tracking fields (backend)

**Files:** `internal/modules/masterdata/domain/material.go`, `app/material_service.go`, `http/dto.go`, `http/crud_handler.go` (or custom material response mapper).

- [ ] Add `BatchManaged bool`, `SerialManaged bool`, `ShelfLifeDays int` to `Material` with JSON/db tags; extend `SelectColumns`, `InsertColumns/Values`, `UpdateColumns/Values`.
- [ ] Update `materialRequest`, `decodeMaterial`, `MaterialInput` and material response mapping (add JSON fields `batch_managed`, `serial_managed`, `shelf_life_days`). Locate existing material response construction in `masterdata/http`; include fields.
- [ ] `MaterialService.Create`: validate `ShelfLifeDays >= 0`; `ShelfLifeDays > 0 && !BatchManaged` -> `ErrInvalidInput`; set fields.
- [ ] `MaterialService.Update`: reject changing `BatchManaged`/`SerialManaged` vs existing (`ErrInvalidInput`); validate shelf life >=0 and `>0` requires existing `BatchManaged`; persist `ShelfLifeDays`.
- [ ] Run masterdata unit/API compile tests (`go test ./internal/modules/masterdata/...`). Commit `feat(stage-4d2): add material batch and serial tracking flags`.

---

### Task 4: Purchase receipt batch/serial flow

**Files:** `internal/modules/purchase/domain/{receipt,errors}.go` (errors may live in `domain/errors.go`), `app/{receipt_service,operation_approval}.go`, `http/handler.go`, `infra/postgres/order_repository.go`.

- [ ] Domain `ReceiptLine` add `BatchID`, `BatchNo string`, `ProductionDate *time.Time`, `ExpiryDate *time.Time`, `Serials []string`.
- [ ] `app.ReceiveLineInput` add `BatchNo string`, `ProductionDate *time.Time`, `ExpiryDate *time.Time`, `Serials []string`; propagate to domain `ReceiptLine` in `computeReceipt` (and trim batch no; serials normalized/validated in repo or compute; keep input order). Approval payload `receiptApprovalLine` add `BatchNo`, `ProductionDate` (`YYYY-MM-DD` string), `ExpiryDate`, `Serials` with `omitempty`; parse in `operation_approval.go`.
- [ ] HTTP `receiveLineRequest` add `BatchNo string`, `ProductionDate string`, `ExpiryDate string`, `Serials []string`; `parseReceiveInput` parse optional dates (`2006-01-02`) and pass. Response `receiptLineResponse` add `batch_id`, `batch_no`, `production_date` (nullable string), `expiry_date` (nullable), `serials` (`omitempty`); map domain fields.
- [ ] Repository `Receive`:
  - After line validation/freeze check and before/around line processing, load material tracking flags (`SELECT batch_managed, serial_managed, shelf_life_days FROM erp.materials WHERE tenant_id=$1 AND id=$2`) into map by material.
  - For each line (sorted by material/order line): validate batch/serial rules (untracked + batch/serial -> `ErrBatchInvalid`/`ErrSerialInvalid`; batch_managed requires batch_no; serial_managed requires serials and `QuantityMatchesSerialCount`); resolve batch dates via `lottrack.ResolveBatchDates`; lock/find/insert `inventory_batches` (existing: fill missing dates, conflicts -> `ErrBatchConflict`, non-active -> conflict; new: insert with `uuid.NewString()`); set line `BatchID/BatchNo/ProductionDate/ExpiryDate`; normalize serials and set line.Serials.
  - During line insertion/balance loop: after receipt line insert, if batch-managed upsert `inventory_batch_balances` (`on_hand += qty`, `org_id=receipt.OrgID`, `warehouse_id`, `material_id`, `batch_id`) and insert `inventory_batch_transactions` `in purchase_receipt` (`line_id=original_line_id=line.ID`, batch snapshot, `biz_date=receipt.ReceiptDate`, `occurred_at=(receipt.ReceiptDate + 12h)`, `created_by=receipt.CreatedBy`, `biz_id=receipt.ID`, `biz_code=receipt.Code`). If serial-managed insert each serial into `inventory_serials` (`status in_stock`, `warehouse_id=receipt.WarehouseID`, `batch_id` nullable) and `inventory_serial_events` `purchase_receipt` (`line_id=original_line_id=line.ID`); map unique violation on `inventory_serials_material_serial_key` -> `ErrSerialExists`.
  - Update `loadReceiptLines`/list-detail select to include new columns and load serials from `inventory_serial_events` (`event_type='purchase_receipt'`, `biz_id=receipt.ID`) grouped by `line_id`; set line fields.
- [ ] HTTP handler error mapping for lottrack errors (batch invalid/serial invalid 400; batch conflict/serial exists/expired/insufficient batch/unsupported 409).
- [ ] Unit tests where useful (e.g. approval payload marshal/unmarshal). Commit `feat(stage-4d2): track batches and serials on purchase receipts`.

---

### Task 5: Sales shipment FEFO/FIFO and serial allocation

**Files:** `internal/modules/sales/domain/{shipment,errors}.go`, `app/{shipment_service,operation_approval}.go`, `http/handler.go`, `infra/postgres/repository.go`.

- [ ] Domain `ShipmentLine` add `BatchAllocations []BatchAllocation` and `Serials []string`; define `BatchAllocation { BatchID string; BatchNo string; ExpiryDate *time.Time; Quantity decimal.Decimal }`.
- [ ] `app.ShipLineInput` add `Serials []string`; `parseShipInput` trim/pass; `shipmentApprovalLinePayload` add `Serials []string` `json:"serials,omitempty"`; parse in operation approval payload; shipment plan lines carry Serials (normalize via lottrack in `prepare` if provided, invalid -> error).
- [ ] HTTP `shipLineRequest` add `Serials []string`; `shipmentLineResponse` add `Batches []batchAllocationResponse json:"batches,omitempty"` and `Serials []string json:"serials,omitempty"`.
- [ ] Repository `Ship`:
  - After loading materials/flags for shipment lines (inside tx), validate serials presence rules (non-serial + serials -> ErrSerialInvalid; serial-managed requires integer count match). Allocate in line loop after aggregate balance lock:
    - Serial selection as design (explicit validate/lock; auto select FEFO/FIFO with batch expiry ordering and `FOR UPDATE`), group by batch for batch allocation.
    - Batch allocation for batch-managed: explicit serial batch counts or FEFO query excluding expired (`expiry_date IS NULL OR expiry_date >= shipmentDate`), lock `inventory_batch_balances JOIN inventory_batches FOR UPDATE OF bb`, consume; expired-only fallback -> ErrBatchExpired; insufficient -> ErrInsufficientBatchStock.
    - Apply batch balance decrement + batch transaction out (line_id=original_line_id=shipment line ID, biz_id=shipment.ID, biz_code, shipmentDate); serial updates + events; assign line.BatchAllocations/Serials.
  - Keep existing aggregate/reservation/cost/GL/status/alert logic unchanged.
  - Hydrate shipment line allocations/serials in `loadShipmentLines` (query batch txns/serial events for shipment ID grouped by line ID); used by detail/list.
- [ ] Sales HTTP handler lottrack error mapping. Commit `feat(stage-4d2): allocate batches and serials on sales shipments`.

---

### Task 6: Sales return restoration

**Files:** `internal/modules/sales/domain/return.go`, `app/{return_service,operation_approval}.go`, `http/handler.go`, `infra/postgres/return_repository.go`.

- [ ] `ReturnLineInput` add `Serials []string`; `SalesReturnLine` add `Serials []string`; BuildReturnLines carry normalized serials (validate duplicates format via lottrack; count checked in repo with material flags). Return approval payload line add `Serials` with `omitempty` and parse back.
- [ ] HTTP `returnLineRequest` add `Serials []string`; parse passthrough; `salesReturnLineResponse` add `serials,omitempty` (and map).
- [ ] Repository `ReturnRepository.Create`:
  - Load material flags for return line materials inside tx; validate serial rules.
  - After aggregate balance update per line: restore batch balances and serials per design:
    - Query original shipment line batch out txns and prior sales_return in txns by `original_line_id`; compute per-batch remaining returnable.
    - For serial-managed: validate/lock serials (`status='shipped'`, material match, latest event is `sales_shipment` with `line_id=line.ShipmentLineID`), aggregate by batch, ensure <= remaining per batch; update serials (`in_stock`, `warehouse_id=ret.WarehouseID`), insert events `sales_return` (`line_id=return line ID`, `original_line_id=shipment line ID`).
    - For batch-managed non-serial: consume original batch remaining in allocation order equal return quantity; error if insufficient.
    - Upsert batch balances `on_hand += qty`; insert `inventory_batch_transactions` `in sales_return` with original_line_id=shipment line ID.
  - Keep existing cost/GL/invoice/credit note logic.
- [ ] Error mapping in sales handler. Commit `feat(stage-4d2): restore batches and serials on sales returns`.

---

### Task 7: Purchase return decrement and serial return

**Files:** `internal/modules/purchase/domain/return.go`, `app/{return_service,operation_approval}.go`, `http/handler.go`, `infra/postgres/return_repository.go`.

- [ ] `ReturnLineInput` add `Serials []string`; `PurchaseReturnLine` add `Serials []string`; BuildReturnLines carry serials; approval payload line add `Serials` `omitempty` and parse.
- [ ] HTTP request line add `serials`; optionally response line `serials,omitempty`.
- [ ] Repository Create: load material flags; validate serial rules; for batch-managed: resolve original receipt line batch via `purchase_receipt_lines.batch_id` (verify non-null), lock batch balance and guard `on_hand >= qty` else `ErrInsufficientBatchStock`, decrement, insert batch txn `out purchase_return` (`line_id=return line ID`, `original_line_id=receipt line ID`, batch snapshot); serial-managed validate/lock serials (`in_stock`, warehouse matches `ret.WarehouseID`, material match, latest event `purchase_receipt` with line_id = receipt line ID), update `returned_to_supplier`, `warehouse_id=NULL`, insert event `purchase_return`. Map errors in purchase handler.
- [ ] Commit `feat(stage-4d2): return batches and serials on purchase returns`.

---

### Task 8: Inventory batch / serial / traceability APIs

**Files:** `internal/modules/inventory/domain/batch.go`, `app/batch_service.go`, `infra/postgres/batch_repository.go`, `http/batch_handler.go`, `cmd/api/main.go`.

- [ ] Domain structs: `BatchBalance`, `BatchInfo`, `SerialInfo`, `TraceMovement`, `Traceability`, `BatchQuery`, `SerialQuery`, `BatchRepository` interface with `ListBatches`, `ListSerials`, `TraceabilityByBatch`, `TraceabilityBySerial`.
- [ ] App `BatchService`: `ListBatches(ctx, filters...)`, `ListSerials(...)`, `Traceability(ctx, batchID, serialNo string)` validating exactly one selector (invalid -> `ErrInvalidInput`), tenant/scope, pagination.
- [ ] HTTP `BatchHandler` registered via `RegisterBatches(protected, service, log)`:
  - `GET /inventory/batches` (`inventory.batch.read`): material_id, warehouse_id, keyword, expired bool, expiry_before date, page/page_size;
  - `GET /inventory/serials` (`inventory.batch.read`): material_id, warehouse_id, batch_id, status, keyword, page/page_size;
  - `GET /inventory/traceability` (`inventory.batch.read`): exactly one of batch_id/serial_no else 400; not found 404; response DTOs with fixed decimal strings/dates.
- [ ] Repository queries:
  - List batches: join `inventory_batch_balances bb` + `inventory_batches b` + `warehouses w` + `materials m`, org scope on warehouse `w`, filters, `EXISTS`/`expired` computed in Go from expiry date vs current UTC date, ordering `b.expiry_date ASC NULLS LAST, b.batch_no, w.code`, pagination; total count.
  - List serials: join `inventory_serials s` + `materials m` left join batches b + warehouses w, scope on material `m` (appendOrgScope alias `m`), filters, order `serial_no`.
  - Trace batch: load batch+material (with org scope on material), movements from batch transactions join warehouses ordered occurred_at/id. Trace serial: load serial+material+batch+warehouse (scope on material), movements from serial events join warehouses/batches ordered occurred_at/id; map direction/quantity/event type.
- [ ] Wire in `cmd/api/main.go` with `inventorypostgres.NewBatchRepository(db)` → `inventoryapp.NewBatchService(repo)` → `inventoryhttp.RegisterBatches`.
- [ ] Unit tests for service argument validation (exactly one selector, status filter). Commit `feat(stage-4d2): add inventory batch serial and traceability APIs`.

---

### Task 9: Tracked-material transfer/stocktake guards

**Files:** `internal/modules/inventory/infra/postgres/{ops_helpers,transfer_repository,stocktake_repository}.go`, `domain/{transfer,stocktake}.go`, `http/operations_handler.go`.

- [ ] Extend `loadActiveMaterial` or add `loadMaterialTracking` returning `(batchManaged, serialManaged bool, shelfLifeDays int)`; in `TransferRepository.CreateTransfer` after loading material check if tracked -> `lottrack.ErrTrackedMaterialUnsupported`.
- [ ] Stocktake: snapshot lines include material tracking flags? Add `BatchManaged`/`SerialManaged` fields to domain `StocktakeLine` (HTTP response optional fields maybe `batch_managed`/`serial_managed` not required; could omit from response); load via query in `loadStocktakeLines`/Post; in `PostStocktake` before applying updates, if any line where tracked and `!counted.Equal(system)` -> `lottrack.ErrTrackedMaterialUnsupported` (rollback stays counting). Zero-diff tracked allowed.
- [ ] Map `lottrack.ErrTrackedMaterialUnsupported` -> 409 `TRACKED_MATERIAL_UNSUPPORTED` in `operations_handler.go` (also add other lottrack codes for completeness).
- [ ] Commit `feat(stage-4d2): reject tracked material transfers and nonzero stocktake adjustments`.

---

### Task 10: SDK, OpenAPI 1.11.0, frontend, check-frontend

**Files:** SDK (`inventory.ts`, `masterdata.ts`, `purchase.ts`, `sales.ts`), `api/openapi.yaml`, Vue views/router/layout, `scripts/test/check-frontend.mjs`.

- [ ] SDK:
  - `masterdata.ts`: Material/MaterialInput tracking fields.
  - `purchase.ts`: receipt line input/response fields (`batch_no`, `production_date`, `expiry_date`, `serials`, `batch_id`), purchase return line input `serials`; shipment line input `serials`, ShipmentLine response `batches?`/`serials?`; sales return line input `serials`, response optional.
  - `inventory.ts`: `InventoryBatchBalance`, `InventorySerial`, `InventoryTraceMovement`, `InventoryTraceability`, `inventoryApi.batches`, `serials`, `traceability`.
- [ ] OpenAPI 1.11.0: update Material/MaterialInput schemas, receipt/shipment/return line schemas, add 3 paths + schemas, errors, permission; description Stage 4D-2.
- [ ] Frontend:
  - New `BatchTraceView.vue` at `/inventory/batches` (title 批次与追溯, permission `inventory.batch.read`) with tabs 批次库存/序列号/追溯查询; API filters/pagination; trace selector batch_id (from batch list selection or input) / serial_no input; timeline table; route/menu (`DefaultLayout` icon, canSupplyChain include `inventory.batch.read`).
  - MaterialListView: add batch_managed/serial_managed switches + shelf_life_days input in create/edit dialog, table columns/tags/details. Preserve flags on edit.
  - Purchase OrderListView receive dialog lines: optional inputs batch_no, production_date, expiry_date, serials (comma-separated); include in receive payload only when non-empty; reset on dialog open.
  - Sales OrderListView ship dialog lines: optional serials input (comma-separated), include when non-empty.
  - SalesReturnListView / PurchaseReturnListView return dialog lines: optional serials input include when non-empty.
- [ ] `check-frontend.mjs` assertions for new page/route/menu/SDK/OpenAPI/package script/material fields/receipt/shipment/return fields; `package.json` add `test:api:stage4d2`.
- [ ] Run `pnpm typecheck:web`, `pnpm test:frontend`, `pnpm build:web`; commit `feat(stage-4d2): add batch traceability SDK OpenAPI and UI`.

---

### Task 11: Integration tests and runner script

**Files:** `tests/api/stage4d2_test.go`, `scripts/test/stage4d2-api.ps1`, `package.json`.

- [ ] Runner script copy `stage4d1-api.ps1`: DB `mlf_erp_stage4d2_test`, port `18104`, process `api-stage4d2`, run `TestStage4D2`.
- [ ] `TestStage4D2` with subtests from design §8.2:
  1. `material tracking flags validation`
  2. `batch receipt dates balances and queries`
  3. `batch FEFO shipment and expired guard`
  4. `serial lifecycle shipment return purchase return and trace`
  5. `batch sales return and purchase return restoration`
  6. `traceability batch and serial timelines and permissions`
  7. `tracked material transfer and stocktake guards`
  8. `freeze period concurrency idempotency regression` (include concurrent batch/serial shipment only one succeeds; freeze/period rejects; idempotent receipt/shipment replays; outbox/alerts not disturbed)
  Use isolated warehouses/materials per subtest (unique codes), stage helpers from existing files; response assertions numeric/strings; verify DB messages via API only.
- [ ] Run `pnpm test:api:stage4d2` twice; record durations. Commit `test(stage-4d2): add batch serial shelf-life API coverage`.

---

### Task 12: Docs, report, clean DB, data verification, reviews

**Files:** inventory/purchase/sales/masterdata READMEs, roadmap `docs/superpowers/plans/2026-11-25-audit-follow-up.md`, report `docs/reports/2026-12-30-stage-4d2-batch-serial-shelf-life.md`.

- [ ] Update READMEs: material tracking fields; receipt/shipment/return batch/serial rules; FEFO/FIFO and expired rules; batch/serial/trace APIs and permissions; tracked material transfer/stocktake limitation; migration 36; test script; known limitations.
- [ ] Roadmap Stage 4D progress note update to 4D-1 + 4D-2 completed, remaining acceptance all met.
- [ ] Run static checks: `gofmt -l ./cmd ./internal ./db`, `go vet ./...`, `go test ./... -count=1`, `pnpm typecheck:web`, `pnpm test:frontend`, `pnpm build:web`; OpenAPI YAML parse check with goccy/go-yaml.
- [ ] Clean DB `mlf_erp_stage4d2_clean`: drop/create, migrate (verify 36), seed, demo, build/run API on 18098, `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v` (21 top-level tests); record wall/package durations. Data verification SQL:
  - migration version 36 dirty false; balance invariant 0; for batch-managed materials per warehouse/material `SUM(batch_balances.on_hand)=inventory_balances.on_hand` mismatch 0; batch balances negative 0; batch transactions mismatched to batch balance deltas? At least per batch `opening + in - out = balance` (no opening; all txns from receipts) mismatch 0; receipt line batch fields consistency; serial status counts, duplicate serials 0; serial events latest state consistency (in_stock event last purchase_receipt/sales_return; shipped last sales_shipment; returned_to_supplier last purchase_return) mismatch 0; orphan batch txn/serial events 0; outbox/alerts/GL/period invariants unchanged; cost period open / current GL open; code rules/permissions.
- [ ] Write report with scope, schema, flows, tests (unit/API twice/clean), data checks, known limitations, commit list, review sections.
- [ ] Independent spec & quality reviews; fix findings; re-run affected tests; update report verdicts; commit; push branch `stage-4d2-batch-serial-shelf-life` to origin; final user summary.
