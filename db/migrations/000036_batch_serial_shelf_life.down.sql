-- Rollback Stage 4D-2. Refuse while batch or serial tracking data exists.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM erp.inventory_batches LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_batch_balances LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_batch_transactions LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_serials LIMIT 1)
       OR EXISTS (SELECT 1 FROM erp.inventory_serial_events LIMIT 1) THEN
        RAISE EXCEPTION 'cannot roll back 000036_batch_serial_shelf_life while batch or serial data exists';
    END IF;
END $$;

DROP TABLE IF EXISTS erp.inventory_serial_events;
DROP TABLE IF EXISTS erp.inventory_serials;
DROP TABLE IF EXISTS erp.inventory_batch_transactions;
DROP TABLE IF EXISTS erp.inventory_batch_balances;

ALTER TABLE erp.purchase_receipt_lines
    DROP CONSTRAINT IF EXISTS purchase_receipt_lines_batch_fk,
    DROP COLUMN IF EXISTS expiry_date,
    DROP COLUMN IF EXISTS production_date,
    DROP COLUMN IF EXISTS batch_no,
    DROP COLUMN IF EXISTS batch_id;

DROP TABLE IF EXISTS erp.inventory_batches;

DELETE FROM erp.role_permissions WHERE permission_code = 'inventory.batch.read';
DELETE FROM erp.permissions WHERE code = 'inventory.batch.read';

ALTER TABLE erp.materials
    DROP CONSTRAINT IF EXISTS materials_shelf_life_days_check,
    DROP COLUMN IF EXISTS shelf_life_days,
    DROP COLUMN IF EXISTS serial_managed,
    DROP COLUMN IF EXISTS batch_managed;
