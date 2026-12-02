-- Stage 4C-2A: monthly inventory cost periods, snapshot lines and close permission.

CREATE TABLE erp.inventory_cost_periods (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    year integer NOT NULL,
    month integer NOT NULL,
    period_start date NOT NULL,
    period_end date NOT NULL,
    status text NOT NULL DEFAULT 'open',
    opening_value numeric(19,4) NOT NULL DEFAULT 0,
    inbound_value numeric(19,4) NOT NULL DEFAULT 0,
    outbound_value numeric(19,4) NOT NULL DEFAULT 0,
    adjustment_value numeric(19,4) NOT NULL DEFAULT 0,
    closing_value numeric(19,4) NOT NULL DEFAULT 0,
    cogs_amount numeric(19,4) NOT NULL DEFAULT 0,
    gl_inventory_value numeric(19,4) NOT NULL DEFAULT 0,
    gl_cogs_amount numeric(19,4) NOT NULL DEFAULT 0,
    inventory_difference numeric(19,4) NOT NULL DEFAULT 0,
    cogs_difference numeric(19,4) NOT NULL DEFAULT 0,
    closed_at timestamptz,
    closed_by uuid,
    reopened_at timestamptz,
    reopened_by uuid,
    reopen_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_cost_periods_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT inventory_cost_periods_year_month_key UNIQUE (tenant_id, year, month),
    CONSTRAINT inventory_cost_periods_month_check CHECK (month BETWEEN 1 AND 12),
    CONSTRAINT inventory_cost_periods_status_check CHECK (status IN ('open', 'closed'))
);

CREATE INDEX inventory_cost_periods_year_month_idx
    ON erp.inventory_cost_periods (tenant_id, year DESC, month DESC);

CREATE TABLE erp.inventory_cost_period_lines (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    period_id uuid NOT NULL,
    warehouse_id uuid NOT NULL,
    material_id uuid NOT NULL,
    opening_qty numeric(19,6) NOT NULL DEFAULT 0,
    opening_value numeric(19,4) NOT NULL DEFAULT 0,
    inbound_qty numeric(19,6) NOT NULL DEFAULT 0,
    inbound_value numeric(19,4) NOT NULL DEFAULT 0,
    outbound_qty numeric(19,6) NOT NULL DEFAULT 0,
    outbound_value numeric(19,4) NOT NULL DEFAULT 0,
    adjustment_value numeric(19,4) NOT NULL DEFAULT 0,
    closing_qty numeric(19,6) NOT NULL DEFAULT 0,
    closing_value numeric(19,4) NOT NULL DEFAULT 0,
    cogs_amount numeric(19,4) NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inventory_cost_period_lines_period_fk
        FOREIGN KEY (tenant_id, period_id)
        REFERENCES erp.inventory_cost_periods (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT inventory_cost_period_lines_item_key
        UNIQUE (tenant_id, period_id, warehouse_id, material_id)
);

INSERT INTO erp.permissions (code, name, module, type) VALUES
    ('inventory.cost.close', '关闭成本期间', 'inventory', 'api')
ON CONFLICT (code) DO NOTHING;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.cost.close'
FROM erp.roles r
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;
