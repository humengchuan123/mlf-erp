DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM erp.permissions WHERE is_system = false) THEN
        RAISE EXCEPTION 'cannot roll back stage 4E while custom permissions exist';
    END IF;
    IF EXISTS (SELECT 1 FROM erp.field_permissions) THEN
        RAISE EXCEPTION 'cannot roll back stage 4E while field permission policies exist';
    END IF;
    IF EXISTS (SELECT 1 FROM erp.data_scope_rules) THEN
        RAISE EXCEPTION 'cannot roll back stage 4E while data scope rules exist';
    END IF;
END $$;

DELETE FROM erp.role_permissions
WHERE permission_code IN (
    'system.permission.read',
    'system.permission.write',
    'system.field_policy.read',
    'system.field_policy.write',
    'system.data_scope.read',
    'system.data_scope.write'
);

DELETE FROM erp.permissions
WHERE code IN (
    'system.permission.read',
    'system.permission.write',
    'system.field_policy.read',
    'system.field_policy.write',
    'system.data_scope.read',
    'system.data_scope.write'
);

DROP TABLE IF EXISTS erp.field_permissions;
DROP TABLE IF EXISTS erp.data_scope_rules;

ALTER TABLE erp.permissions DROP COLUMN IF EXISTS owner_tenant_id;
ALTER TABLE erp.permissions DROP COLUMN IF EXISTS is_system;
ALTER TABLE erp.tenants DROP COLUMN IF EXISTS permission_version;
