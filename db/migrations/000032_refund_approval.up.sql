-- Stage 4B-2A: credit note refund approvals and approval execution tracking.

ALTER TABLE erp.approval_flows
    DROP CONSTRAINT IF EXISTS approval_flows_document_type_check;
ALTER TABLE erp.approval_flows
    ADD CONSTRAINT approval_flows_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund'));

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_document_type_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund'));

ALTER TABLE erp.approval_requests
    ADD COLUMN IF NOT EXISTS execution_status text NOT NULL DEFAULT 'none',
    ADD COLUMN IF NOT EXISTS execution_error text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS executed_at timestamptz,
    ADD COLUMN IF NOT EXISTS executed_by uuid;

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_execution_status_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_execution_status_check
    CHECK (execution_status IN ('none', 'executed', 'failed'));

ALTER TABLE erp.finance_credit_note_refunds
    DROP CONSTRAINT IF EXISTS finance_credit_note_refunds_status_check;
ALTER TABLE erp.finance_credit_note_refunds
    ADD CONSTRAINT finance_credit_note_refunds_status_check
    CHECK (status IN ('pending_approval', 'posted', 'rejected', 'cancelled'));

CREATE UNIQUE INDEX IF NOT EXISTS finance_credit_note_refunds_pending_idx
    ON erp.finance_credit_note_refunds (tenant_id, credit_note_id)
    WHERE status = 'pending_approval';
