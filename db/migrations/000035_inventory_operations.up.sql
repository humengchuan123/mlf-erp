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
