-- Rollback Stage 4D-1. Refuse when inventory operation documents or alert
-- configuration exist because dropping them would orphan stock movements,
-- reservations, or alert events.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM erp.inventory_transfers LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_stocktakes LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_reservations LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_alert_rules LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_stock_alerts LIMIT 1) THEN
        RAISE EXCEPTION 'cannot roll back 000035_inventory_operations while inventory operations data exists';
    END IF;
END $$;

DROP TABLE IF EXISTS erp.inventory_stock_alerts;
DROP TABLE IF EXISTS erp.inventory_alert_rules;
DROP TABLE IF EXISTS erp.inventory_reservation_lines;
DROP TABLE IF EXISTS erp.inventory_reservations;
DROP TABLE IF EXISTS erp.inventory_stocktake_lines;
DROP TABLE IF EXISTS erp.inventory_stocktakes;
DROP TABLE IF EXISTS erp.inventory_transfer_lines;
DROP TABLE IF EXISTS erp.inventory_transfers;

ALTER TABLE erp.inventory_balances
    DROP CONSTRAINT IF EXISTS inventory_balances_available_eq;

DELETE FROM erp.role_permissions
WHERE permission_code IN (
    'inventory.transfer.read', 'inventory.transfer.write',
    'inventory.stocktake.read', 'inventory.stocktake.write',
    'inventory.reservation.read', 'inventory.reservation.write',
    'inventory.alert.read', 'inventory.alert.write'
);
DELETE FROM erp.permissions
WHERE code IN (
    'inventory.transfer.read', 'inventory.transfer.write',
    'inventory.stocktake.read', 'inventory.stocktake.write',
    'inventory.reservation.read', 'inventory.reservation.write',
    'inventory.alert.read', 'inventory.alert.write'
);
DELETE FROM erp.code_rules
WHERE entity IN ('inventory_transfer', 'inventory_stocktake', 'inventory_reservation');
DELETE FROM erp.gl_account_mappings WHERE key = 'inventory_gain_loss';
