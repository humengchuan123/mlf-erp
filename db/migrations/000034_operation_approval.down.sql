-- Rollback Stage 4B-2C operation approvals. Refuse while any operation
-- approval intents or approval data for the new document types exist.

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM erp.approval_operation_requests
    ) THEN
        RAISE EXCEPTION 'cannot rollback operation approvals while approval_operation_requests rows exist';
    END IF;
    IF EXISTS (
        SELECT 1 FROM erp.approval_flows
        WHERE document_type IN (
            'sales_shipment', 'purchase_receipt', 'sales_return', 'purchase_return',
            'gl_period_reopen', 'cost_period_reopen'
        )
    ) OR EXISTS (
        SELECT 1 FROM erp.approval_requests
        WHERE document_type IN (
            'sales_shipment', 'purchase_receipt', 'sales_return', 'purchase_return',
            'gl_period_reopen', 'cost_period_reopen'
        )
    ) THEN
        RAISE EXCEPTION 'cannot rollback operation approvals while approval data uses new document types';
    END IF;
END $$;

DROP INDEX IF EXISTS erp.approval_operation_requests_pending_idx;
DROP INDEX IF EXISTS erp.approval_operation_requests_source_idx;
DROP TABLE IF EXISTS erp.approval_operation_requests;

ALTER TABLE erp.approval_requests
    DROP CONSTRAINT IF EXISTS approval_requests_document_type_check;
ALTER TABLE erp.approval_requests
    ADD CONSTRAINT approval_requests_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund', 'payment_unallocate'));

ALTER TABLE erp.approval_flows
    DROP CONSTRAINT IF EXISTS approval_flows_document_type_check;
ALTER TABLE erp.approval_flows
    ADD CONSTRAINT approval_flows_document_type_check
    CHECK (document_type IN ('sales_order', 'purchase_order', 'credit_note_refund', 'payment_unallocate'));
