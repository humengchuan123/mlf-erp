-- Rollback Stage 4C-2B. Historical variance/reversal vouchers are kept.

ALTER TABLE erp.inventory_cost_periods
    DROP COLUMN IF EXISTS reversal_voucher_code,
    DROP COLUMN IF EXISTS variance_voucher_code,
    DROP COLUMN IF EXISTS variance_amount;
