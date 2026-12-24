import { readFileSync, existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const failures = []

function read(path) {
  return readFileSync(resolve(root, path), 'utf8')
}

function assertFile(path, checks) {
  if (!existsSync(resolve(root, path))) {
    failures.push(`missing file: ${path}`)
    return
  }
  const content = read(path)
  for (const check of checks) {
    if (!content.includes(check)) {
      failures.push(`${path} missing: ${check}`)
    }
  }
}

assertFile('apps/web/src/router/index.ts', [
  "path: 'sales/orders'",
  'OrderListView.vue',
  'sales.order.read',
  "path: 'purchase/receipts'",
  'PurchaseReceiptListView.vue',
  'purchase.receipt.read',
  "path: 'purchase/returns'",
  'PurchaseReturnListView.vue',
  'purchase.return.read',
  "path: 'sales/shipments'",
  'ShipmentListView.vue',
  'sales.shipment.read',
  "path: 'sales/returns'",
  'SalesReturnListView.vue',
  'sales.return.read',
  "path: 'finance/invoices'",
  'InvoiceListView.vue',
  'finance.invoice.read',
  "path: 'finance/credit-notes'",
  'CreditNoteListView.vue',
  "path: 'finance/payments'",
  'PaymentListView.vue',
  'finance.payment.read',
  "path: 'finance/accounts'",
  'AccountListView.vue',
  'finance.account.read',
  "path: 'finance/periods'",
  'PeriodListView.vue',
  'finance.period.read',
  "path: 'finance/vouchers'",
  'VoucherListView.vue',
  'finance.voucher.read',
  "path: 'finance/reports'",
  'ReportView.vue',
  'finance.report.read',
  "path: 'finance/exchange-rates'",
  'ExchangeRateListView.vue',
  'finance.exchange_rate.read',
  `      {
        path: 'inventory/cost-adjustments',
        name: 'inventory-cost-adjustments',
        component: () => import('@/views/inventory/CostAdjustmentListView.vue'),
        meta: { title: '成本调整', permission: 'inventory.cost.read' }
      }`,
  `      {
        path: 'inventory/cost-reports',
        name: 'inventory-cost-reports',
        component: () => import('@/views/inventory/CostReportView.vue'),
        meta: { title: '成本报表', permission: 'inventory.cost.read' }
      }`,
  "path: 'system/approval-flows'",
  'system-approval-flows',
  'ApprovalFlowListView.vue',
  "path: 'system/pending-approvals'",
  'system-pending-approvals',
  'PendingApprovalView.vue',
  'system.approval.read'
])

assertFile('apps/web/src/layouts/DefaultLayout.vue', [
  'sales.order.read',
  'sales.shipment.read',
  'sales.return.read',
  'purchase.receipt.read',
  'purchase.return.read',
  'finance.invoice.read',
  'finance.payment.read',
  '销售订单',
  '发货单',
  '销售退货',
  '采购收货',
  '采购退货',
  '应收应付',
  '贷项单',
  'index="/purchase/receipts"',
  'index="/purchase/returns"',
  'index="/sales/returns"',
  'index="/finance/credit-notes"',
  '收付款',
  '会计科目',
  '会计期间',
  '会计凭证',
  '财务报表',
  '汇率管理',
  '成本调整',
  '成本报表',
  'inventory.cost.read',
  'index="/inventory/cost-adjustments"',
  'index="/inventory/cost-reports"',
  '审批流程',
  '待我审批',
  'system.approval.read',
  'index="/system/approval-flows"',
  'index="/system/pending-approvals"'
])

assertFile('apps/web/src/views/system/ApprovalFlowListView.vue', [
  'PageHeader',
  'ApprovalFlowListView',
  'approvalApi.flows',
  'approvalApi.createFlow',
  'approvalApi.updateFlow',
  'approvalApi.removeFlow',
  'approvalApi.setFlowActive',
  'FLOW_IN_USE',
  '审批步骤',
  'credit_note_refund',
  '贷项退款',
  'documentTypeLabel'
])

assertFile('apps/web/src/views/system/PendingApprovalView.vue', [
  'PageHeader',
  'PendingApprovalView',
  'approvalApi.pending',
  'approvalApi.request(',
  'salesApi.approve',
  'purchaseApi.approve',
  'salesApi.reject',
  'purchaseApi.reject',
  '审批动作',
  "action === 'skip'",
  '已跳过',
  'credit_note_refund',
  '贷项退款',
  'system.approval.act',
  'approvalApi.approveRequest',
  'approvalApi.rejectRequest',
  'approvalApi.executeRequest',
  'execution_status',
  'execution_error',
  "execution_status === 'failed'",
  'ElMessage.warning',
  '重试执行'
])

assertFile('apps/web/src/views/finance/ExchangeRateListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'financeApi.exchangeRates.list',
  'financeApi.exchangeRates.upsert',
  'financeApi.exchangeRates.update'
])

assertFile('apps/web/src/views/sales/OrderListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'el-drawer',
  'salesApi.ship',
  'sales.order.write',
  'price_includes_tax',
  'tax_rate_id',
  'tax_amount',
  'gross_amount',
  'exchange_rate',
  'base_total_amount',
  'shipIdempotencyKey',
  'newIdempotencyKey',
  '发货',
  'approvalApi.requests',
  '审批历史',
  'canReadApproval',
  'system.approval.read',
  'v-if="canReadApproval"',
  'if (canReadApproval.value)',
  "action === 'skip'",
  '已跳过'
])

assertFile('apps/web/src/views/purchase/OrderListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'purchaseApi.receive',
  'price_includes_tax',
  'tax_rate_id',
  'tax_amount',
  'gross_amount',
  'exchange_rate',
  'base_total_amount',
  'receiveIdempotencyKey',
  'newIdempotencyKey',
  'approvalApi.requests',
  '审批历史',
  'canReadApproval',
  'system.approval.read',
  'v-if="canReadApproval"',
  'if (canReadApproval.value)',
  "action === 'skip'",
  '已跳过'
])

assertFile('apps/web/src/views/purchase/PurchaseReceiptListView.vue', [
  'PageHeader',
  'el-table',
  'purchaseApi.receipts(',
  'purchaseApi.returns.create',
  'returned_qty',
  'returnable_qty',
  'return_qty',
  'returnIdempotencyKey',
  'newIdempotencyKey'
])

assertFile('apps/web/src/views/purchase/PurchaseReturnListView.vue', [
  'PageHeader',
  'el-table',
  'purchaseApi.returns.list',
  'purchaseApi.returns.get',
  'credit_note_remaining_amount',
  'voucher_code'
])

assertFile('apps/web/src/views/sales/ShipmentListView.vue', [
  'PageHeader',
  'el-table',
  'el-drawer',
  'salesApi.shipments',
  'salesApi.returns.create',
  'returnable_qty',
  'net_amount',
  'tax_amount',
  'total_cost',
  'returnIdempotencyKey',
  'newIdempotencyKey'
])

assertFile('apps/web/src/views/sales/SalesReturnListView.vue', [
  'PageHeader',
  'el-table',
  'el-drawer',
  'salesApi.returns.list',
  'salesApi.returns.get',
  'credit_note'
])

assertFile('apps/web/src/views/finance/CreditNoteListView.vue', [
  'PageHeader',
  'el-table',
  'el-drawer',
  'financeApi.creditNotes.list',
  'financeApi.creditNotes.get',
  'credit_type',
  'creditTypeLabel',
  'purchase_return',
  'creditNotes.allocate',
  'creditNotes.refund',
  'creditNotes.allocationCandidates',
  'refunded_amount',
  'prop="refunded_amount"',
  'detail.allocations',
  'detail.refunds',
  'canAllocateNote',
  'refundCreditBase',
  'refundCashBase',
  'refundFxAdjustment',
  'el-dialog',
  'finance.credit_note.apply',
  'finance.credit_note.refund',
  'applyIdempotencyKey',
  'refundIdempotencyKey',
  'newIdempotencyKey',
  'RefundPendingResponse',
  'pending_approval',
  'approval_pending',
  'isPendingRefund',
  '已提交退款审批，审批通过后执行退款',
  'refundStatusLabel',
  '待审批',
  '已过账',
  '已拒绝',
  '已取消',
  '如配置退款审批流，提交后需审批通过才执行'
])

assertFile('apps/web/src/views/finance/InvoiceListView.vue', [
  'PageHeader',
  'el-table',
  'el-drawer',
  'el-dialog',
  'financeApi.invoices',
  'financeApi.invoice',
  'financeApi.issueInvoice',
  'financeApi.voidInvoice',
  'vat_invoice_status',
  'net_amount',
  'tax_amount',
  'exchange_rate',
  'base_total_amount',
  'credited_amount',
  'base_credited_amount',
  'outstanding_amount',
  'detail.allocations',
  'detail.credit_note_allocations',
  'credit_note_code',
  '贷项抵用',
  'payment_allocation_reversals',
  '付款反核销',
  'fx_reversal_voucher_codes',
  '收付款反核销记录'
])

assertFile('apps/web/src/views/finance/PaymentListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'financeApi.payments',
  'financeApi.createPayment',
  'financeApi.allocate',
  'unallocated_amount',
  'payments.unallocate',
  'finance.payment.reverse',
  'PaymentAllocationReversal',
  'reversals',
  'fx_reversal_voucher_codes',
  '反核销',
  'reversal_date',
  '@click="openReversal(row)"',
  'reverseSelected',
  'invoice_ids',
  'createIdempotencyKey',
  'allocateIdempotencyKey',
  'reverseIdempotencyKey',
  'shouldRetainIdempotencyKey',
  'newIdempotencyKey'
])

assertFile('apps/web/src/views/inventory/CostAdjustmentListView.vue', [
  'PageHeader',
  '<el-table ',
  '<el-drawer ',
  '<el-dialog',
  'inventoryApi.costAdjustments',
  'inventoryApi.costAdjustment(',
  'createCostAdjustment',
  'inventoryApi.valuation',
  'newIdempotencyKey',
  'shouldRetainIdempotencyKey',
  "const canWrite = computed(() => authStore.hasPermission('inventory.cost.write'))",
  '<el-button v-if="canWrite" type="primary" @click="openCreate">新建成本调整</el-button>',
  ':show-close="!saving"',
  ':close-on-press-escape="false"',
  ':before-close="handleCreateBeforeClose"',
  'if (saving.value) return',
  'isFutureDate',
  'toISOString().slice(0, 10)',
  'ElMessageBox.confirm',
  'const key = createIdempotencyKey.value',
  'createIdempotencyKey.value === key',
  '库存为 0，不能调整成本',
  '最多添加 100 行调整明细'
])

assertFile('apps/web/src/views/inventory/CostReportView.vue', [
  'PageHeader',
  '<el-tabs',
  'inventoryApi.valuation',
  'inventoryApi.cogs',
  'inventoryApi.reconciliation',
  'valuationRequest',
  'cogsRequest',
  'reconciliationRequest',
  'total_value',
  'total_cost',
  'reconciliation',
  'negative_balances',
  '负库存记录数',
  '即使总差额为 0，对账结果仍视为不平衡',
  'const cogsDateRange = ref<[string, string] | null>',
  '重试加载主数据',
  '月结成本',
  'inventoryApi.costPeriods',
  'inventoryApi.costPeriod(',
  'inventoryApi.closeCostPeriod',
  'inventoryApi.reopenCostPeriod',
  'inventory.cost.close',
  'costPeriodsRequest',
  'closeMonth',
  'reopenReason',
  'COST_PERIOD_CLOSED',
  'PERIOD_CLOSED',
  '该期间已锁账',
  '已幂等返回现有成本快照',
  '差异金额',
  '差异凭证',
  '冲回凭证',
  'variance_amount',
  'variance_voucher_code',
  'reversal_voucher_code',
  '已生成差异凭证',
  '差异在容差内，无凭证',
  '已冲回差异凭证',
  '正数表示存货价值高于 GL'
])

assertFile('packages/sdk/src/index.ts', ["./sales", "./finance", "./gl", "./approval"])

assertFile('packages/sdk/src/approval.ts', [
  'ApprovalFlow',
  'ApprovalRequest',
  'ApprovalFlowStep',
  'ApprovalAction',
  'approvalApi',
  '/system/approval-flows',
  'createFlow',
  'updateFlow',
  'removeFlow',
  'setFlowActive',
  '/system/approval-flows/${id}/active',
  '/approvals/pending',
  '/approvals/requests',
  'pending(',
  'requests(',
  'request(',
  'completed_at?: string | null',
  'tenant-level',
  "'skip'",
  'credit_note_refund',
  'ApprovalExecutionStatus',
  'ApprovalExecutionResponse',
  'execution_status',
  'execution_error',
  'executed_at',
  'executed_by',
  'approveRequest',
  'rejectRequest',
  'executeRequest',
  '/approvals/requests/${id}/approve',
  '/approvals/requests/${id}/reject',
  '/approvals/requests/${id}/execute'
])

assertFile('packages/sdk/src/client.ts', [
  'RequestOptions',
  'idempotencyKey',
  'Idempotency-Key'
])

assertFile('apps/web/src/utils/idempotency.ts', [
  'shouldRetainIdempotencyKey',
  'newIdempotencyKey',
  'randomUUID',
  'getRandomValues',
  'IDEMPOTENCY_CONFLICT',
  'IDEMPOTENCY_IN_PROGRESS',
  'IDEMPOTENCY_RESPONSE_UNAVAILABLE'
])

assertFile('apps/web/src/views/finance/AccountListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'glApi.accounts.list',
  'glApi.accounts.create',
  'glApi.accounts.update'
])

assertFile('apps/web/src/views/finance/PeriodListView.vue', [
  'PageHeader',
  'el-table',
  'glApi.periods.list',
  'glApi.periods.close',
  'glApi.periods.reopen',
  'glApi.periods.ensureYear',
  'glApi.periods.closeYear',
  'glApi.periods.yearCloseStatus'
])

assertFile('apps/web/src/views/finance/VoucherListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'el-drawer',
  'glApi.vouchers.list',
  'glApi.vouchers.create',
  'glApi.vouchers.post',
  'glApi.vouchers.reverse',
  'glApi.dimensions',
  'project_code'
])

assertFile('apps/web/src/views/finance/ReportView.vue', [
  'PageHeader',
  'el-tabs',
  'glApi.reports.trialBalance',
  'glApi.reports.generalLedger',
  'glApi.reports.balanceSheet',
  'glApi.reports.incomeStatement',
  'glApi.reports.auxiliaryBalance',
  'glApi.reports.vatSummary',
  'glApi.reports.cashFlow',
  'cashRange',
  'loadCashFlow',
  'name="cash"',
  '现金流量表',
  'unclassified',
  'indirect'
])

assertFile('packages/sdk/src/sales.ts', [
  'salesApi',
  'list(',
  'get(',
  'create(',
  'update(',
  'submit(',
  'approve(',
  'reject(',
  '/reject',
  'cancel(',
  'ship(',
  'shipments(',
  'returns',
  '/sales/returns',
  '/sales/shipments/${shipmentID}/returns',
  'SalesReturn',
  'CreateSalesReturnInput',
  'returned_qty',
  'returnable_qty',
  'tax_rate_id',
  'gross_amount',
  'exchange_rate',
  'base_total_amount',
  'idempotencyKey'
])

assertFile('packages/sdk/src/finance.ts', [
  'financeApi',
  'invoices(',
  'invoice(',
  'issueInvoice(',
  'voidInvoice(',
  'creditNotes',
  '/finance/credit-notes/${id}/allocations',
  '/finance/credit-notes/${id}/allocation-candidates',
  '/finance/credit-notes/${id}/refunds',
  'allocationCandidates(id: string)',
  'refund(id: string, input: RefundCreditNoteInput)',
  'CreditNote',
  'CreditNoteSummary',
  'CreditNoteAllocation',
  'CreditNoteRefund',
  'AllocateCreditNoteInput',
  'RefundCreditNoteInput',
  'InvoiceCreditNoteAllocation',
  'credit_type',
  '/finance/credit-notes',
  'credit_note_allocations',
  'remaining_amount',
  'exchangeRates',
  'exchange_rate',
  'base_total_amount',
  'vat_invoice_status',
  'payments(',
  'payments.get',
  'payment(',
  'createPayment(',
  'unallocate(id: string, input: UnallocatePaymentInput)',
  '/finance/payments/${id}/unallocate',
  'PaymentAllocationReversal',
  'UnallocatePaymentInput',
  'payment_allocation_reversals',
  'fx_reversal_voucher_codes',
  'idempotencyKey',
  'RefundPendingResponse',
  'pending_approval',
  'approval_pending',
  'Promise<CreditNote | RefundPendingResponse>'
])

assertFile('packages/sdk/src/purchase.ts', [
  'purchaseApi',
  'reject(',
  '/reject',
  'returns',
  '/purchase/returns',
  '/purchase/receipts/${receiptID}/returns',
  'PurchaseReturn',
  'CreatePurchaseReturnInput',
  'returned_qty',
  'returnable_qty',
  'tax_rate_id',
  'gross_amount',
  'exchange_rate',
  'base_total_amount',
  'idempotencyKey'
])

assertFile('packages/sdk/src/inventory.ts', [
  'CostAdjustment',
  'CostAdjustmentLine',
  'CreateCostAdjustmentInput',
  'CreateCostAdjustmentLineInput',
  'InventoryValuation',
  'InventoryCOGS',
  'InventoryReconciliation',
  'OrganizationReconciliation',
  'export interface CostPeriodLine {',
  'export interface CostPeriod {',
  'lines: CostPeriodLine[]',
  'variance_amount',
  'variance_voucher_code',
  'reversal_voucher_code',
  'export interface CloseCostPeriodInput {',
  'export interface ReopenCostPeriodInput {',
  "export type CostPeriodStatus = 'open' | 'closed'",
  'costAdjustments',
  'costAdjustment(',
  'createCostAdjustment',
  'valuation(',
  'cogs(',
  'reconciliation(',
  'costPeriods(',
  'costPeriod(',
  'closeCostPeriod(',
  'reopenCostPeriod(',
  '/inventory/cost-adjustments',
  '/inventory/valuation',
  '/inventory/cogs',
  '/inventory/reconciliation',
  '/inventory/cost-periods',
  '/inventory/cost-periods/close',
  '/inventory/cost-periods/${id}/reopen',
  'idempotencyKey'
])

assertFile('api/openapi.yaml', [
  '/system/approval-flows:',
  '/system/approval-flows/{id}/active:',
  '/approvals/pending:',
  '/approvals/requests:',
  '/approvals/requests/{id}/approve:',
  '/approvals/requests/{id}/reject:',
  '/approvals/requests/{id}/execute:',
  'ApprovalFlow:',
  'ApprovalFlowActiveInput:',
  'ApprovalActionInput:',
  'ApprovalRejectInput:',
  'ApprovalRequest:',
  'credit_note_refund',
  'execution_status:',
  'execution_error:',
  'executed_at:',
  'executed_by:',
  'system.approval.act',
  'APPROVAL_EXECUTOR_NOT_FOUND',
  'REASON_REQUIRED',
  'RefundPendingResponse:',
  'pending_approval',
  'REFUND_APPROVAL_PENDING',
  'REFUND_NOT_PENDING',
  'ApprovalFlowInput:',
  'completed_at:',
  "type: [string, 'null']",
  'approval_pending:',
  'current_step:',
  '空字符串表示租户级',
  '/purchase/receipts/{id}/returns:',
  '/purchase/returns:',
  '/purchase/returns/{id}:',
  '/sales/shipments/{id}/returns:',
  '/sales/returns:',
  '/sales/returns/{id}:',
  '/finance/credit-notes:',
  '/finance/credit-notes/{id}:',
  '/finance/credit-notes/{id}/allocations:',
  '/finance/credit-notes/{id}/allocation-candidates:',
  '/finance/credit-notes/{id}/refunds:',
  '/finance/payments/{id}/unallocate:',
  'CreatePurchaseReturnInput',
  'PurchaseReturn',
  'CreateSalesReturnInput',
  'SalesReturn',
  'CreditNoteSummary',
  'CreditNoteAllocation',
  'CreditNoteRefund',
  'AllocateCreditNoteInput',
  'RefundCreditNoteInput',
  'credit_note_allocations',
  'PaymentDetailResponse',
  'PaymentDetail:',
  'PaymentAllocation:',
  'PaymentAllocationReversal:',
  'UnallocatePaymentInput',
  'payment_allocation_reversals',
  'fx_reversal_voucher_codes',
  'IdempotencyKey',
  'IDEMPOTENCY_CONFLICT',
  'IDEMPOTENCY_IN_PROGRESS',
  'enum: [approve, reject, cancel, skip]',
  '/inventory/cost-adjustments:',
  '/inventory/cost-adjustments/{id}:',
  '/inventory/valuation:',
  '/inventory/cogs:',
  '/inventory/reconciliation:',
  'CostAdjustment:',
  'CostAdjustmentLine:',
  'CreateCostAdjustmentInput:',
  'CreateCostAdjustmentLineInput:',
  'InventoryValuation:',
  'InventoryCOGS:',
  'OrganizationReconciliation:',
  'InventoryReconciliation:',
  'ADJUSTMENT_INVALID',
  'GL_CONFLICT',
  'Stage 4C-2B adds cost period variance carryforward',
  'Stage 4B-2A adds credit note refund approval flows',
  'version: 1.7.0',
  'variance_amount:',
  'variance_voucher_code:',
  'reversal_voucher_code:',
  '/inventory/cost-periods:',
  '/inventory/cost-periods/{id}:',
  '/inventory/cost-periods/close:',
  '/inventory/cost-periods/{id}/reopen:',
  'CostPeriodLine:',
  'CostPeriod:',
  'required: [lines]',
  'Always present; `[]` when the period has no snapshot lines.',
  'CloseCostPeriodInput:',
  'ReopenCostPeriodInput:',
  'CostPeriodListResponse:',
  'CostPeriodResponse:',
  'inventory.cost.close',
  'PERIOD_CLOSED',
  'CONFLICT'
])

assertFile('packages/sdk/src/gl.ts', [
  'glApi',
  'accounts',
  'periods',
  'vouchers',
  'dimensions(',
  'trialBalance(',
  'generalLedger(',
  'balanceSheet(',
  'incomeStatement(',
  'auxiliaryBalance(',
  'vatSummary(',
  'CashFlowStatement',
  'cashFlow',
  '/finance/reports/cash-flow'
])

assertFile('package.json', ['test:api:stage3b', 'test:api:stage3e', 'test:api:stage3f', 'test:api:stage3g', 'test:api:stage3h', 'test:frontend'])

if (failures.length > 0) {
  console.error('Frontend completeness check failed:')
  for (const failure of failures) {
    console.error(`- ${failure}`)
  }
  process.exit(1)
}

console.log('Frontend completeness check passed.')
