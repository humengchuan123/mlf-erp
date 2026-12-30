-- Stage 4E: fine-grained field permissions, data scope rules and permission versions.

ALTER TABLE erp.tenants
    ADD COLUMN IF NOT EXISTS permission_version bigint NOT NULL DEFAULT 1;

ALTER TABLE erp.permissions
    ADD COLUMN IF NOT EXISTS is_system boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS owner_tenant_id uuid REFERENCES erp.tenants (id);

UPDATE erp.permissions
SET is_system = true, owner_tenant_id = NULL
WHERE is_system = false AND owner_tenant_id IS NULL;

CREATE TABLE IF NOT EXISTS erp.field_permissions (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES erp.tenants (id),
    subject_type text NOT NULL,
    subject_id uuid NOT NULL,
    resource text NOT NULL,
    field_key text NOT NULL,
    read_mode text NOT NULL,
    write_allowed boolean NOT NULL DEFAULT false,
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT field_permissions_subject_type_check CHECK (subject_type IN ('role', 'user', 'org')),
    CONSTRAINT field_permissions_read_mode_check CHECK (read_mode IN ('allow', 'mask', 'deny')),
    CONSTRAINT field_permissions_resource_check CHECK (btrim(resource) <> ''),
    CONSTRAINT field_permissions_field_key_check CHECK (btrim(field_key) <> ''),
    CONSTRAINT field_permissions_subject_key UNIQUE (tenant_id, subject_type, subject_id, resource, field_key)
);

CREATE INDEX IF NOT EXISTS field_permissions_subject_idx
    ON erp.field_permissions (tenant_id, subject_type, subject_id);

CREATE TABLE IF NOT EXISTS erp.data_scope_rules (
    tenant_id uuid NOT NULL REFERENCES erp.tenants (id),
    subject_type text NOT NULL,
    subject_id uuid NOT NULL,
    data_scope text NOT NULL,
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, subject_type, subject_id),
    CONSTRAINT data_scope_rules_subject_type_check CHECK (subject_type IN ('role', 'user', 'org')),
    CONSTRAINT data_scope_rules_data_scope_check CHECK (data_scope IN ('all', 'company', 'dept', 'self'))
);

INSERT INTO erp.permissions (code, name, module, type, description, is_system) VALUES
    ('system.permission.read', '查看权限目录', 'system', 'api', '', true),
    ('system.permission.write', '管理权限目录', 'system', 'api', '', true),
    ('system.field_policy.read', '查看字段策略', 'system', 'api', '', true),
    ('system.field_policy.write', '管理字段策略', 'system', 'api', '', true),
    ('system.data_scope.read', '查看数据范围', 'system', 'api', '', true),
    ('system.data_scope.write', '管理数据范围', 'system', 'api', '', true)
ON CONFLICT (code) DO UPDATE
SET name = EXCLUDED.name,
    module = EXCLUDED.module,
    type = EXCLUDED.type,
    is_system = true;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM erp.roles r
CROSS JOIN (
    VALUES
        ('system.permission.read'),
        ('system.permission.write'),
        ('system.field_policy.read'),
        ('system.field_policy.write'),
        ('system.data_scope.read'),
        ('system.data_scope.write')
) AS p(code)
WHERE r.code = 'admin'
ON CONFLICT (tenant_id, role_id, permission_code) DO NOTHING;

-- Backfill: admin sees/writes all protected fields; existing roles with any
-- permission in a module keep read-only access to that module's fields.
INSERT INTO erp.field_permissions (
    id, tenant_id, subject_type, subject_id, resource, field_key, read_mode, write_allowed, updated_by
)
SELECT
    gen_random_uuid(),
    r.tenant_id,
    'role',
    r.id,
    c.resource,
    c.field_key,
    'allow',
    (r.code = 'admin'),
    NULL
FROM erp.roles r
CROSS JOIN (
    VALUES
        ('masterdata.partner', 'phone'),
        ('masterdata.partner', 'email'),
        ('masterdata.partner', 'tax_no'),
        ('masterdata.material', 'barcode'),
        ('finance.invoice', 'net_amount'),
        ('finance.invoice', 'tax_amount'),
        ('finance.invoice', 'total_amount'),
        ('finance.invoice', 'vat_invoice_no'),
        ('finance.invoice', 'buyer_tax_no'),
        ('finance.invoice', 'seller_tax_no'),
        ('finance.payment', 'amount'),
        ('finance.payment', 'reference'),
        ('inventory.balance', 'avg_cost'),
        ('inventory.transaction', 'unit_cost'),
        ('inventory.transaction', 'amount'),
        ('inventory.cost_adjustment', 'total_amount'),
        ('system.user', 'email')
) AS c(resource, field_key)
WHERE r.code = 'admin'
   OR EXISTS (
       SELECT 1
       FROM erp.role_permissions rp
       JOIN erp.permissions p ON p.code = rp.permission_code
       WHERE rp.tenant_id = r.tenant_id
         AND rp.role_id = r.id
         AND p.module = split_part(c.resource, '.', 1)
   )
ON CONFLICT (tenant_id, subject_type, subject_id, resource, field_key) DO NOTHING;
