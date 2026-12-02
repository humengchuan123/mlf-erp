-- Rollback Stage 4C-2A. Refuse when any closed cost period exists because
-- dropping it would silently reopen a locked period.

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM erp.inventory_cost_periods WHERE status = 'closed' LIMIT 1
    ) THEN
        RAISE EXCEPTION 'cannot roll back 000030_cost_period_close while closed cost periods exist; reopen them first';
    END IF;
END $$;

DROP TABLE IF EXISTS erp.inventory_cost_period_lines;
DROP TABLE IF EXISTS erp.inventory_cost_periods;

DELETE FROM erp.role_permissions WHERE permission_code = 'inventory.cost.close';
DELETE FROM erp.permissions WHERE code = 'inventory.cost.close';
