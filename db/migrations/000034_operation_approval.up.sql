-- Stage 4B-2C: operation approvals for shipments, receipts, returns and period reopen.

ALTER TABLE erp.approval_flows
    DROP CONSTRAINT IF EXISTS approval_flows_document_type_check;
ALTER TABLE erp.approval_flows
    ADD CONSTRAINT approval_flows_document_type_check
    CHECK (document_type IN (
        'sales_order', 'purchase_order', 'credit_note_refund', 'payment_unallocate',
        'sales_shipment', 'purchase_receipt', 'sales_return', 'purchase_return',
        'gl_period_reopen', 'cost_period_reopen'
    ));

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_document_type_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_document_type_check
    CHECK (document_type IN (
        'sales_order', 'purchase_order', 'credit_note_refund', 'payment_unallocate',
        'sales_shipment', 'purchase_receipt', 'sales_return', 'purchase_return',
        'gl_period_reopen', 'cost_period_reopen'
    ));

CREATE TABLE erp.approval_operation_requests (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL,
    org_id uuid NOT NULL,
    document_type text NOT NULL,
    source_id uuid NOT NULL,
    document_code text NOT NULL,
    currency text NOT NULL,
    requested_amount numeric(19,4) NOT NULL DEFAULT 0,
    requested_base_amount numeric(19,4) NOT NULL DEFAULT 0,
    reason text NOT NULL DEFAULT '',
    payload jsonb NOT NULL DEFAULT '{}',
    status text NOT NULL DEFAULT 'pending_approval',
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    executed_at timestamptz,
    executed_by uuid,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT approval_operation_requests_tenant_id_key
        UNIQUE (tenant_id, id),
    CONSTRAINT approval_operation_requests_document_type_check
        CHECK (document_type IN (
            'sales_shipment', 'purchase_receipt', 'sales_return', 'purchase_return',
            'gl_period_reopen', 'cost_period_reopen'
        )),
    CONSTRAINT approval_operation_requests_status_check
        CHECK (status IN ('pending_approval', 'executed', 'rejected', 'cancelled')),
    CONSTRAINT approval_operation_requests_amount_check
        CHECK (requested_amount >= 0 AND requested_base_amount >= 0),
    CONSTRAINT approval_operation_requests_code_currency_check
        CHECK (document_code <> '' AND currency <> '')
);

CREATE UNIQUE INDEX approval_operation_requests_pending_idx
    ON erp.approval_operation_requests (tenant_id, document_type, source_id)
    WHERE status = 'pending_approval';
CREATE INDEX approval_operation_requests_source_idx
    ON erp.approval_operation_requests (tenant_id, document_type, source_id, status);
