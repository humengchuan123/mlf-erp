-- Stage 4B-2B: payment unallocation approvals.

ALTER TABLE erp.approval_flows
    DROP CONSTRAINT IF EXISTS approval_flows_document_type_check;
ALTER TABLE erp.approval_flows
    ADD CONSTRAINT approval_flows_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund', 'payment_unallocate'));

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_document_type_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund', 'payment_unallocate'));

CREATE TABLE erp.finance_payment_unallocation_requests (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    payment_id uuid NOT NULL,
    payment_code text NOT NULL,
    currency text NOT NULL,
    requested_amount numeric(19,4) NOT NULL,
    requested_base_amount numeric(19,4) NOT NULL,
    reversal_date date NOT NULL,
    reason text NOT NULL,
    invoice_ids uuid[] NOT NULL,
    status text NOT NULL DEFAULT 'pending_approval',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    executed_at timestamptz,
    executed_by uuid,
    CONSTRAINT finance_payment_unallocation_requests_tenant_id_key
        UNIQUE (tenant_id, id),
    CONSTRAINT finance_payment_unallocation_requests_status_check
        CHECK (status IN ('pending_approval', 'executed', 'rejected', 'cancelled')),
    CONSTRAINT finance_payment_unallocation_requests_reason_check
        CHECK (btrim(reason) <> ''),
    CONSTRAINT finance_payment_unallocation_requests_amount_check
        CHECK (requested_amount >= 0 AND requested_base_amount >= 0),
    CONSTRAINT finance_payment_unallocation_requests_invoice_ids_check
        CHECK (cardinality(invoice_ids) > 0),
    CONSTRAINT finance_payment_unallocation_requests_payment_fk
        FOREIGN KEY (tenant_id, payment_id)
        REFERENCES erp.finance_payments (tenant_id, id)
);

CREATE UNIQUE INDEX finance_payment_unallocation_requests_pending_idx
    ON erp.finance_payment_unallocation_requests (tenant_id, payment_id)
    WHERE status = 'pending_approval';
CREATE INDEX finance_payment_unallocation_requests_payment_idx
    ON erp.finance_payment_unallocation_requests (tenant_id, payment_id, status);
