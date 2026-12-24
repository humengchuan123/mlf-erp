-- Rollback Stage 4B-2B. Refuse while pending unallocation requests or
-- payment_unallocate approval data exist; executed requests without approval
-- history can be dropped with the table.

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM erp.finance_payment_unallocation_requests
        WHERE status = 'pending_approval'
    ) THEN
        RAISE EXCEPTION 'cannot rollback payment unallocation approval while pending unallocation requests exist';
    END IF;
    IF EXISTS (
        SELECT 1 FROM erp.approval_flows WHERE document_type = 'payment_unallocate'
    ) OR EXISTS (
        SELECT 1 FROM erp.approval_requests WHERE document_type = 'payment_unallocate'
    ) THEN
        RAISE EXCEPTION 'cannot rollback payment unallocation approval while approval data uses payment_unallocate';
    END IF;
END $$;

DROP INDEX IF EXISTS erp.finance_payment_unallocation_requests_pending_idx;
DROP INDEX IF EXISTS erp.finance_payment_unallocation_requests_payment_idx;
DROP TABLE IF EXISTS erp.finance_payment_unallocation_requests;

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_document_type_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund'));

ALTER TABLE erp.approval_flows
    DROP CONSTRAINT IF EXISTS approval_flows_document_type_check;
ALTER TABLE erp.approval_flows
    ADD CONSTRAINT approval_flows_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund'));
