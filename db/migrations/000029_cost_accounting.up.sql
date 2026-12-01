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
