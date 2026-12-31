INSERT INTO erp.permissions (code, name, module, type, description, is_system, owner_tenant_id) VALUES
    ('report.read', '查看报表中心', 'reporting', 'api', '', true, NULL),
    ('report.export', '导出报表', 'reporting', 'api', '', true, NULL)
ON CONFLICT (code) DO UPDATE
SET name = EXCLUDED.name,
    module = EXCLUDED.module,
    type = EXCLUDED.type,
    is_system = true,
    owner_tenant_id = NULL;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM erp.roles r
CROSS JOIN (VALUES ('report.read'), ('report.export')) AS p(code)
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;

CREATE INDEX IF NOT EXISTS sales_shipments_report_idx
    ON erp.sales_shipments (tenant_id, org_id, shipment_date);
CREATE INDEX IF NOT EXISTS sales_returns_report_idx
    ON erp.sales_returns (tenant_id, org_id, return_date);
CREATE INDEX IF NOT EXISTS purchase_receipts_report_idx
    ON erp.purchase_receipts (tenant_id, org_id, receipt_date);
CREATE INDEX IF NOT EXISTS purchase_returns_report_idx
    ON erp.purchase_returns (tenant_id, org_id, return_date);
CREATE INDEX IF NOT EXISTS finance_invoices_aging_idx
    ON erp.finance_invoices (tenant_id, org_id, invoice_type, due_date);
CREATE INDEX IF NOT EXISTS inventory_transactions_report_idx
    ON erp.inventory_transactions (tenant_id, org_id, occurred_at);
CREATE INDEX IF NOT EXISTS inventory_batch_balances_org_idx
    ON erp.inventory_batch_balances (tenant_id, org_id);
