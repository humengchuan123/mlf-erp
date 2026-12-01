-- Rollback Stage 4C-1. Refuse when cost adjustment documents exist because
-- dropping them would leave inventory valuation and GL out of sync.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM erp.inventory_cost_adjustments LIMIT 1) THEN
        RAISE EXCEPTION 'cannot roll back 000029_cost_accounting while cost adjustments exist; reverse them first';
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
