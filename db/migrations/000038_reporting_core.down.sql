DROP INDEX IF EXISTS erp.sales_shipments_report_idx;
DROP INDEX IF EXISTS erp.sales_returns_report_idx;
DROP INDEX IF EXISTS erp.purchase_receipts_report_idx;
DROP INDEX IF EXISTS erp.purchase_returns_report_idx;
DROP INDEX IF EXISTS erp.finance_invoices_aging_idx;
DROP INDEX IF EXISTS erp.inventory_transactions_report_idx;
DROP INDEX IF EXISTS erp.inventory_batch_balances_org_idx;

DELETE FROM erp.role_permissions
WHERE permission_code IN ('report.read', 'report.export');

DELETE FROM erp.permissions
WHERE code IN ('report.read', 'report.export');
