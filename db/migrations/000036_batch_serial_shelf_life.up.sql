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
    CONSTRAINT inventory_batches_dates_check CHECK (
        production_date IS NULL OR expiry_date IS NULL OR expiry_date >= production_date
    )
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

CREATE INDEX inventory_batch_balances_material_idx
    ON erp.inventory_batch_balances (tenant_id, material_id);
CREATE INDEX inventory_batch_balances_batch_idx
    ON erp.inventory_batch_balances (tenant_id, batch_id);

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
    allocation_seq integer NOT NULL DEFAULT 0 CHECK (allocation_seq >= 0),
    quantity numeric(19,6) NOT NULL CHECK (quantity > 0),
    occurred_at timestamptz NOT NULL DEFAULT now(),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_batch_transactions_batch_fk
        FOREIGN KEY (tenant_id, batch_id) REFERENCES erp.inventory_batches (tenant_id, id),
    CONSTRAINT inventory_batch_transactions_direction_check CHECK (direction IN ('in', 'out')),
    CONSTRAINT inventory_batch_transactions_biz_type_check CHECK (
        biz_type IN ('purchase_receipt', 'sales_shipment', 'sales_return', 'purchase_return')
    )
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
    CONSTRAINT inventory_serials_status_check CHECK (status IN ('in_stock', 'shipped', 'returned_to_supplier')),
    CONSTRAINT inventory_serials_batch_fk
        FOREIGN KEY (tenant_id, batch_id) REFERENCES erp.inventory_batches (tenant_id, id)
);

CREATE INDEX inventory_serials_lookup_idx ON erp.inventory_serials (tenant_id, material_id, status);
CREATE INDEX inventory_serials_warehouse_idx
    ON erp.inventory_serials (tenant_id, warehouse_id, material_id, status);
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
    serial_seq integer NOT NULL DEFAULT 0 CHECK (serial_seq >= 0),
    occurred_at timestamptz NOT NULL DEFAULT now(),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_serial_events_serial_fk
        FOREIGN KEY (tenant_id, serial_id) REFERENCES erp.inventory_serials (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_serial_events_type_check CHECK (
        event_type IN ('purchase_receipt', 'sales_shipment', 'sales_return', 'purchase_return')
    )
);

CREATE INDEX inventory_serial_events_serial_idx
    ON erp.inventory_serial_events (tenant_id, serial_id, occurred_at);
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
