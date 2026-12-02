-- Stage 4C-2B: inventory-GL cost variance carry-forward fields.

ALTER TABLE erp.inventory_cost_periods
    ADD COLUMN variance_amount numeric(19,4) NOT NULL DEFAULT 0,
    ADD COLUMN variance_voucher_code text NOT NULL DEFAULT '',
    ADD COLUMN reversal_voucher_code text NOT NULL DEFAULT '';
