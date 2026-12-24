DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM erp.approval_requests WHERE execution_status <> 'none'
    ) THEN
        RAISE EXCEPTION 'cannot rollback refund approval while approval requests have execution status';
    END IF;
    IF EXISTS (
        SELECT 1 FROM erp.finance_credit_note_refunds
        WHERE status IN ('pending_approval', 'rejected', 'cancelled')
    ) THEN
        RAISE EXCEPTION 'cannot rollback refund approval while refunds are pending, rejected or cancelled';
    END IF;
    IF EXISTS (
        SELECT 1 FROM erp.approval_flows WHERE document_type = 'credit_note_refund'
    ) OR EXISTS (
        SELECT 1 FROM erp.approval_requests WHERE document_type = 'credit_note_refund'
    ) THEN
        RAISE EXCEPTION 'cannot rollback refund approval while approval data uses credit_note_refund';
    END IF;
END $$;

DROP INDEX IF EXISTS erp.finance_credit_note_refunds_pending_idx;

ALTER TABLE erp.finance_credit_note_refunds
    DROP CONSTRAINT IF EXISTS finance_credit_note_refunds_status_check;
ALTER TABLE erp.finance_credit_note_refunds
    ADD CONSTRAINT finance_credit_note_refunds_status_check
    CHECK (status IN ('posted'));

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_execution_status_check;
ALTER TABLE erp.approval_requests
    DROP COLUMN IF EXISTS executed_by,
    DROP COLUMN IF EXISTS executed_at,
    DROP COLUMN IF EXISTS execution_error,
    DROP COLUMN IF EXISTS execution_status;

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_document_type_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order'));

ALTER TABLE erp.approval_flows
    DROP CONSTRAINT IF EXISTS approval_flows_document_type_check;
ALTER TABLE erp.approval_flows
    ADD CONSTRAINT approval_flows_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order'));
