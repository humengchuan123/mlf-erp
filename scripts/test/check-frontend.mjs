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

function assertSection(path, startMarker, endMarker, checks) {
  if (!existsSync(resolve(root, path))) {
    failures.push(`missing file: ${path}`)
    return
  }
  const content = read(path)
  const start = content.indexOf(startMarker)
  const end = start < 0 ? -1 : content.indexOf(endMarker, start + startMarker.length)
  if (start < 0 || end < 0) {
    failures.push(`${path} missing section: ${startMarker}`)
    return
  }
  const section = content.slice(start, end)
  for (const check of checks) {
    if (!section.includes(check)) {
      failures.push(`${path} [${startMarker.trim()}] missing: ${check}`)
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
        path: 'inventory/batches',
        name: 'inventory-batches',
        component: () => import('@/views/inventory/BatchTraceView.vue'),
        meta: { title: '批次与追溯', permission: 'inventory.batch.read' }
      }`,
  `      {
        path: 'inventory/transfers',
        name: 'inventory-transfers',
        component: () => import('@/views/inventory/TransferListView.vue'),
        meta: { title: '库存调拨', permission: 'inventory.transfer.read' }
      }`,
  `      {
        path: 'inventory/stocktakes',
        name: 'inventory-stocktakes',
        component: () => import('@/views/inventory/StocktakeListView.vue'),
        meta: { title: '库存盘点', permission: 'inventory.stocktake.read' }
      }`,
  `      {
        path: 'inventory/reservations',
        name: 'inventory-reservations',
        component: () => import('@/views/inventory/ReservationListView.vue'),
        meta: { title: '库存预留', permission: 'inventory.reservation.read' }
      }`,
  `      {
        path: 'inventory/alerts',
        name: 'inventory-alerts',
        component: () => import('@/views/inventory/AlertListView.vue'),
        meta: { title: '库存预警', permission: 'inventory.alert.read' }
      }`,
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
  'inventory.transfer.read',
  'inventory.stocktake.read',
  'inventory.reservation.read',
  'inventory.alert.read',
  'inventory.batch.read',
  'index="/inventory/batches"',
  '批次追溯',
  '库存调拨',
  '库存盘点',
  '库存预留',
  '库存预警',
  'index="/inventory/transfers"',
  'index="/inventory/stocktakes"',
  'index="/inventory/reservations"',
  'index="/inventory/alerts"',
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
  'payment_unallocate',
  '收付款反核销',
  'sales_shipment',
  'purchase_receipt',
  'sales_return',
  'purchase_return',
  'gl_period_reopen',
  'cost_period_reopen',
  '销售发货',
  '采购收货',
  '销售退货',
  '采购退货',
  '总账期间重开',
  '成本期间重开',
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
  'payment_unallocate',
  '收付款反核销',
  'usesGenericApproval',
  'system.approval.act',
  'approvalApi.approveRequest',
  'approvalApi.rejectRequest',
  'approvalApi.executeRequest',
  'execution_status',
  'execution_error',
  "execution_status === 'failed'",
  'canRetryExecution',
  'ElMessage.warning',
  '重试执行',
  'canCancel',
  'approvalApi.cancelRequest',
  'openCancel',
  'submitCancel',
  'cancelActionLabel',
  '重试取消',
  '放弃执行',
  '撤回申请',
  "取消执行失败：${result.execution_error || '未知错误'}，请在详情中重试取消",
  '取消后申请终止，不执行任何业务或财务处理',
  'sales_shipment',
  'purchase_receipt',
  'sales_return',
  'purchase_return',
  'gl_period_reopen',
  'cost_period_reopen',
  "documentType === 'sales_shipment'",
  "documentType === 'purchase_receipt'",
  "documentType === 'sales_return'",
  "documentType === 'purchase_return'",
  "documentType === 'gl_period_reopen'",
  "documentType === 'cost_period_reopen'",
  '销售发货',
  '采购收货',
  '销售退货',
  '采购退货',
  '总账期间重开',
  '成本期间重开'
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
  'salesApi.ship(',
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
  '已跳过',
  'ApprovalPendingResponse',
  'Shipment | ApprovalPendingResponse',
  'isPendingApproval',
  'pending_approval',
  'approval_pending',
  '已提交发货审批，审批通过后执行',
  'inventoryApi.reservations',
  'inventoryApi.reservation(',
  "status: 'active'",
  'loadOrderActiveReservation',
  'ActiveReservationLookup',
  'shipAvailabilityUnverified',
  'ownReservedByMaterial',
  "error instanceof ApiError && error.status === 403",
  'ShipLineInput',
  'serials',
  'row.serials',
  'parseSerials',
  'materialTrackingLabel',
  '序列号（可选，逗号分隔）'
])

assertFile('apps/web/src/views/purchase/OrderListView.vue', [
  'PageHeader',
  'el-table',
  'el-dialog',
  'purchaseApi.receive',
  'purchaseApi.receive(',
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
  '已跳过',
  'ApprovalPendingResponse',
  'PurchaseReceipt | ApprovalPendingResponse',
  'isPendingApproval',
  'pending_approval',
  'approval_pending',
  '已提交收货审批，审批通过后执行',
  'ReceiveLineInput',
  'batch_no',
  'production_date',
  'expiry_date',
  'serials',
  'row.serials',
  'parseSerials',
  'materialTrackingLabel',
  '批次号（批次管理必填）',
  '序列号（逗号分隔）'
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
  'newIdempotencyKey',
  'ApprovalPendingResponse',
  'PurchaseReturn | ApprovalPendingResponse',
  'isPendingApproval',
  'pending_approval',
  'approval_pending',
  '已提交采购退货审批，审批通过后执行',
  'serials',
  'row.serials',
  'parseSerials',
  'CreatePurchaseReturnLineInput'
])

assertFile('apps/web/src/views/purchase/PurchaseReturnListView.vue', [
  'PageHeader',
  'el-table',
  'purchaseApi.returns.list',
  'purchaseApi.returns.get',
  'credit_note_remaining_amount',
  'voucher_code',
  'useAuthStore',
  'canReadUnitCost',
  'canReadCostAmount',
  'canReadCreditNoteAmounts',
  "canReadField('inventory.transaction', 'amount')",
  "canReadField('finance.invoice', 'total_amount')"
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
  'canReadUnitCost',
  'canReadCostAmount',
  "fieldMode('inventory.transaction', 'amount')",
  'returnIdempotencyKey',
  'newIdempotencyKey',
  'ApprovalPendingResponse',
  'SalesReturn | ApprovalPendingResponse',
  'isPendingApproval',
  'pending_approval',
  'approval_pending',
  '已提交销售退货审批，审批通过后执行',
  'serials',
  'row.serials',
  'parseSerials',
  'CreateSalesReturnLineInput'
])

assertFile('apps/web/src/views/sales/SalesReturnListView.vue', [
  'PageHeader',
  'el-table',
  'el-drawer',
  'salesApi.returns.list',
  'salesApi.returns.get',
  'credit_note',
  'useAuthStore',
  'canReadUnitCost',
  'canReadCostAmount',
  'canReadCreditNoteAmounts'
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
  'newIdempotencyKey',
  'UnallocatePendingResponse',
  'pending_approval',
  'approval_pending',
  'isPendingUnallocate',
  '已提交反核销审批，审批通过后执行',
  '如配置反核销审批流，提交后需审批通过才执行'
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
  'const canCreateAdjustment = computed',
  '<el-button v-if="canCreateAdjustment" type="primary" @click="openCreate">新建成本调整</el-button>',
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
  '正数表示存货价值高于 GL',
  'ApprovalPendingResponse',
  'CostPeriod | ApprovalPendingResponse',
  'isPendingApproval',
  'reloadCostPeriodDetail',
  'pending_approval',
  'approval_pending',
  '已提交成本期间重开审批，审批通过后执行'
])

assertFile('apps/web/src/views/inventory/TransferListView.vue', [
  'PageHeader',
  'inventoryApi.transfers',
  'inventoryApi.transfer(',
  'inventoryApi.createTransfer',
  'inventoryApi.balances',
  'newIdempotencyKey',
  'shouldRetainIdempotencyKey',
  "const canWrite = computed(() => authStore.hasPermission('inventory.transfer.write'))",
  ':show-close="!saving"',
  'if (saving.value) return',
  'ElMessageBox.confirm',
  'createIdempotencyKey',
  'isFutureDate',
  '源仓可用量',
  'refreshAllLineAvailability',
  'availableRequest',
  '提交调拨'
])

assertFile('apps/web/src/views/inventory/StocktakeListView.vue', [
  'PageHeader',
  'inventoryApi.stocktakes',
  'inventoryApi.stocktake(',
  'inventoryApi.createStocktake',
  'inventoryApi.postStocktake',
  'inventoryApi.cancelStocktake',
  'newIdempotencyKey',
  'shouldRetainIdempotencyKey',
  "const canWrite = computed(() => authStore.hasPermission('inventory.stocktake.write'))",
  'postIdempotencyKey',
  'cancelIdempotencyKey',
  'posting.value || cancelling.value',
  '确认提交',
  '提交盘点',
  '取消盘点'
])

assertFile('apps/web/src/views/inventory/ReservationListView.vue', [
  'PageHeader',
  'inventoryApi.reservations',
  'inventoryApi.reservation(',
  'inventoryApi.createReservation',
  'inventoryApi.releaseReservation',
  'salesApi.list',
  "status: 'approved'",
  "status: 'partially_shipped'",
  'newIdempotencyKey',
  'shouldRetainIdempotencyKey',
  "const canWrite = computed(() => authStore.hasPermission('inventory.reservation.write'))",
  'releaseIdempotencyKey',
  '释放预留',
  '创建预留'
])

assertFile('apps/web/src/views/inventory/AlertListView.vue', [
  'PageHeader',
  'inventoryApi.stockAlerts',
  'inventoryApi.alertRules',
  'inventoryApi.saveAlertRule',
  'masterDataApi.warehouses',
  'masterDataApi.materials',
  'newIdempotencyKey',
  'shouldRetainIdempotencyKey',
  "const canWrite = computed(() => authStore.hasPermission('inventory.alert.write'))",
  'saveIdempotencyKey',
  '最低阈值',
  '最高阈值',
  '预警规则'
])

assertFile('apps/web/src/views/inventory/TransactionListView.vue', [
  'directionLabel',
  'directionType',
  'bizTypeLabel',
  "direction === 'adjust'",
  "inventory_transfer: '库存调拨'",
  "stocktake_gain: '盘点盘盈'",
  "stocktake_loss: '盘点盘亏'"
])

assertFile('apps/web/src/views/inventory/BalanceListView.vue', [
  'on_hand',
  'reserved',
  'available',
  'avg_cost',
  'inventoryApi.balances'
])

assertFile('apps/web/src/views/inventory/BatchTraceView.vue', [
  'PageHeader',
  'el-tabs',
  'inventoryApi.batches',
  'inventoryApi.serials',
  'inventoryApi.traceability',
  '批次库存',
  '序列号',
  '追溯查询',
  '批次与追溯',
  'material_id',
  'warehouse_id',
  'keyword',
  'expired',
  'expiry_before',
  'status',
  'batch_id',
  'serial_no',
  'traceMode',
  'traceBatchID',
  'traceSerialNo',
  'traceMaterialID',
  'traceResult',
  'movements',
  'eventTypeLabel',
  'purchase_receipt',
  'sales_shipment',
  'sales_return',
  'purchase_return'
])

assertFile('apps/web/src/views/masterdata/MaterialListView.vue', [
  'batch_managed',
  'serial_managed',
  'shelf_life_days',
  'batch_managed: false',
  'serial_managed: false',
  'disabledOnEdit: true',
  '批次管理',
  '序列号管理',
  '保质期天数',
  '保质期(天)'
])

assertFile('packages/sdk/src/masterdata.ts', [
  'batch_managed: boolean',
  'serial_managed: boolean',
  'shelf_life_days: number',
  'batch_managed?: boolean',
  'serial_managed?: boolean',
  'shelf_life_days?: number'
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
  'payment_unallocate',
  'sales_shipment',
  'purchase_receipt',
  'sales_return',
  'purchase_return',
  'gl_period_reopen',
  'cost_period_reopen',
  'ApprovalPendingResponse',
  'ApprovalDocumentType',
  "status: 'pending_approval'",
  'document_type: ApprovalDocumentType',
  'document_code: string',
  'source_id: string',
  'request_id: string',
  'base_amount: string',
  'approval_pending: true',
  'ApprovalExecutionStatus',
  'ApprovalExecutionResponse',
  'execution_status',
  'execution_error',
  'executed_at',
  'executed_by',
  'approveRequest',
  'rejectRequest',
  'cancelRequest',
  'executeRequest',
  '/approvals/requests/${id}/approve',
  '/approvals/requests/${id}/reject',
  '/approvals/requests/${id}/cancel',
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
  'glApi.periods.yearCloseStatus',
  'ApprovalPendingResponse',
  'GlPeriodReopenResult | ApprovalPendingResponse',
  'isPendingApproval',
  'pending_approval',
  'approval_pending',
  '已提交反关账审批，审批通过后执行'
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
  'idempotencyKey',
  'ApprovalPendingResponse',
  'ship(id: string, input: ShipInput)',
  'Promise<Shipment | ApprovalPendingResponse>',
  'Promise<SalesReturn | ApprovalPendingResponse>',
  'BatchAllocation',
  'batches?: BatchAllocation[]',
  'serials?: string[]'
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
  'UnallocatePendingResponse',
  'pending_approval',
  'approval_pending',
  'Promise<CreditNote | RefundPendingResponse>',
  'Promise<PaymentDetail | UnallocatePendingResponse>'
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
  'idempotencyKey',
  'ApprovalPendingResponse',
  'receive(',
  'Promise<PurchaseReceipt | ApprovalPendingResponse>',
  'Promise<PurchaseReturn | ApprovalPendingResponse>',
  'batch_id: string',
  'batch_no?: string',
  'production_date?: string',
  'expiry_date?: string',
  'serials?: string[]'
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
  'idempotencyKey',
  'ApprovalPendingResponse',
  'Promise<CostPeriod | ApprovalPendingResponse>',
  'InventoryTransfer',
  'InventoryTransferLine',
  'CreateInventoryTransferInput',
  'InventoryStocktake',
  'InventoryStocktakeLine',
  'CreateInventoryStocktakeInput',
  'PostInventoryStocktakeInput',
  'InventoryReservation',
  'InventoryReservationLine',
  'CreateInventoryReservationInput',
  'InventoryAlertRule',
  'SaveInventoryAlertRuleInput',
  'InventoryStockAlert',
  'createTransfer(',
  'stocktakes(',
  'stocktake(',
  'createStocktake(',
  'postStocktake(',
  'cancelStocktake(',
  'reservations(',
  'reservation(',
  'createReservation(',
  'releaseReservation(',
  'alertRules(',
  'saveAlertRule(',
  'stockAlerts(',
  '/inventory/transfers',
  '/inventory/stocktakes',
  '/inventory/reservations',
  '/inventory/alert-rules',
  '/inventory/alerts',
  'InventoryBatchBalance',
  'InventorySerial',
  'InventoryTraceBatch',
  'InventoryTraceSerial',
  'InventoryTraceMovement',
  'InventoryTraceability',
  'batches(params',
  'serials(params',
  'traceability(params',
  '/inventory/batches',
  '/inventory/serials',
  '/inventory/traceability',
  'idempotencyKey'
])

assertFile('api/openapi.yaml', [
  '/system/approval-flows:',
  '/system/approval-flows/{id}/active:',
  '/approvals/pending:',
  '/approvals/requests:',
  '/approvals/requests/{id}/approve:',
  '/approvals/requests/{id}/reject:',
  '/approvals/requests/{id}/cancel:',
  '/approvals/requests/{id}/execute:',
  'ApprovalFlow:',
  'ApprovalFlowActiveInput:',
  'ApprovalActionInput:',
  'ApprovalRejectInput:',
  'ApprovalCancelInput:',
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
  'UnallocatePendingResponse:',
  'pending_approval',
  'REFUND_APPROVAL_PENDING',
  'REFUND_NOT_PENDING',
  'UNALLOCATE_APPROVAL_PENDING',
  'UNALLOCATE_NOT_PENDING',
  'Accepted for approval — a matching `payment_unallocate` approval flow exists',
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
  'Stage 4B-2B adds payment unallocation approval flows',
  'Stage 4B-2C adds operation approval flows for sales shipments',
  'Stage 4D-1 adds inventory operations',
  'Stage 4D-2 adds material batch/serial/shelf-life tracking',
  'version: 1.14.0',
  '/inventory/batches:',
  '/inventory/serials:',
  '/inventory/traceability:',
  'InventoryBatchBalance:',
  'InventorySerial:',
  'InventoryTraceBatch:',
  'InventoryTraceSerial:',
  'InventoryTraceMovement:',
  'InventoryTraceability:',
  'BatchAllocation:',
  'MaterialInput:',
  'Material:',
  'batch_managed:',
  'serial_managed:',
  'shelf_life_days:',
  'inventory.batch.read',
  'BATCH_INVALID',
  'BATCH_CONFLICT',
  'BATCH_EXPIRED',
  'SERIAL_INVALID',
  'SERIAL_EXISTS',
  'SERIAL_UNAVAILABLE',
  'INSUFFICIENT_BATCH_STOCK',
  'TRACKED_MATERIAL_UNSUPPORTED',
  '/inventory/transfers:',
  '/inventory/transfers/{id}:',
  '/inventory/stocktakes:',
  '/inventory/stocktakes/{id}:',
  '/inventory/stocktakes/{id}/post:',
  '/inventory/stocktakes/{id}/cancel:',
  '/inventory/reservations:',
  '/inventory/reservations/{id}:',
  '/inventory/reservations/{id}/release:',
  '/inventory/alert-rules:',
  '/inventory/alerts:',
  'InventoryTransferLine:',
  'InventoryTransfer:',
  'CreateInventoryTransferInput:',
  'InventoryStocktakeLine:',
  'InventoryStocktake:',
  'CreateInventoryStocktakeInput:',
  'PostInventoryStocktakeInput:',
  'InventoryReservationLine:',
  'InventoryReservation:',
  'CreateInventoryReservationInput:',
  'InventoryAlertRule:',
  'SaveInventoryAlertRuleInput:',
  'InventoryStockAlert:',
  'InventoryTransferResponse:',
  'InventoryStocktakeResponse:',
  'InventoryReservationResponse:',
  'InventoryAlertRuleResponse:',
  'InventoryStockAlertListResponse:',
  'inventory.transfer.read',
  'inventory.transfer.write',
  'inventory.stocktake.read',
  'inventory.stocktake.write',
  'inventory.reservation.read',
  'inventory.reservation.write',
  'inventory.alert.read',
  'inventory.alert.write',
  'CROSS_ORG_TRANSFER',
  'WAREHOUSE_FROZEN',
  'STOCKTAKE_IN_PROGRESS',
  'STOCKTAKE_STALE',
  'RESERVATION_EXISTS',
  'inventory_transfer',
  'stocktake_gain',
  'stocktake_loss',
  'avg_cost:',
  'enum: [in, out, adjust]',
  'ApprovalPendingResponse:',
  'ApprovalPendingListResponse:',
  'GlPeriodReopenResult:',
  'SALES_SHIPMENT_APPROVAL_PENDING',
  'PURCHASE_RECEIPT_APPROVAL_PENDING',
  'SALES_RETURN_APPROVAL_PENDING',
  'PURCHASE_RETURN_APPROVAL_PENDING',
  'GL_PERIOD_REOPEN_APPROVAL_PENDING',
  'COST_PERIOD_REOPEN_APPROVAL_PENDING',
  'enum: [sales_order, purchase_order, credit_note_refund, payment_unallocate, sales_shipment, purchase_receipt, sales_return, purchase_return, gl_period_reopen, cost_period_reopen]',
  'Accepted for approval — a matching `sales_shipment` approval flow exists',
  'Accepted for approval — a matching `purchase_receipt` approval flow exists',
  'Accepted for approval — a matching `sales_return` approval flow exists',
  'Accepted for approval — a matching `purchase_return` approval flow exists',
  'Accepted for approval — a matching `gl_period_reopen` approval flow exists',
  'Accepted for approval — a matching `cost_period_reopen` approval flow exists',
  'source_id:',
  'request_id:',
  'document_code:',
  'base_amount:',
  'YEAR_CLOSED',
  '/finance/periods/{id}/reopen:',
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
  '/finance/reports/cash-flow',
  'GlPeriodReopenResult',
  'ApprovalPendingResponse',
  'reopen(',
  '/finance/periods/${id}/reopen',
  'Promise<GlPeriodReopenResult | ApprovalPendingResponse>'
])

assertFile('apps/web/src/router/index.ts', [
  "path: 'system/permissions'",
  'PermissionListView.vue',
  'system.permission.read',
  "path: 'system/permission-matrix'",
  'PermissionMatrixView.vue',
  "path: 'system/field-policies'",
  'FieldPolicyView.vue',
  'system.field_policy.read',
  "path: 'system/data-scope'",
  'DataScopeView.vue',
  'system.data_scope.read'
])

assertFile('apps/web/src/layouts/DefaultLayout.vue', [
  'index="/system/permissions"',
  'index="/system/permission-matrix"',
  'index="/system/field-policies"',
  'index="/system/data-scope"',
  'system.permission.read',
  'system.field_policy.read',
  'system.data_scope.read'
])

assertFile('apps/web/src/stores/auth.ts', [
  'permissionVersion',
  'fieldAccess',
  'canReadField',
  'canWriteField',
  'canWriteAllFields',
  'setPermissionVersion',
  'resetSessionState',
  'sessionEpoch !== epoch',
  'loadMeSequence',
  'shouldApplyPermissionSnapshot',
  'refreshPromise = null',
  'commitPermissionVersion',
  'setAuthSession',
  'field_access',
  'function canReadField'
])

assertFile('apps/web/src/components/MasterDataCrud.vue', [
  'canWriteAllFields',
  'canWriteFields',
  'fieldMode',
  'fieldPlaceholder'
])

assertFile('apps/web/src/main.ts', [
  'setPermissionVersionHandler',
  '权限已更新',
  'authStore.loadMe()',
  'if (!applied)',
  'permissionsAny',
  'throw error'
])

assertFile('apps/web/src/views/finance/CreditNoteListView.vue', [
  'canReadAmounts',
  'canUseAmounts',
  "row.status === 'open'",
  'watch(canUseAmounts',
  'if (!canUseAmounts.value)',
  'finance.invoice'
])

assertFile('apps/web/src/views/inventory/TransferListView.vue', [
  "canReadField('inventory.transaction', 'unit_cost')",
  "canReadField('inventory.transaction', 'amount')",
  "value === '***'"
])

assertFile('apps/web/src/views/inventory/StocktakeListView.vue', [
  "canReadField('inventory.transaction', 'unit_cost')",
  "canReadField('inventory.transaction', 'amount')",
  "value === '***'"
])

assertFile('apps/web/src/views/finance/PaymentListView.vue', [
  'canAllocate',
  'canReadPaymentAmount',
  'watch(canAllocate',
  'watch(canReadPaymentAmount',
  'if (!canAllocate.value)',
  'fieldMode',
  'finance.invoice'
])

assertFile('apps/web/src/views/finance/InvoiceListView.vue', [
  "fieldMode('finance.invoice', 'total_amount') === 'allow'",
  'watch(canIssueInvoice',
  'if (!canIssueInvoice.value)'
])

assertFile('apps/web/src/views/system/DataScopeView.vue', [
  'previewSequence',
  'effectiveSequence',
  'request !== previewSequence',
  'request !== effectiveSequence'
])

assertFile('apps/web/src/views/system/PermissionListView.vue', [
  'PageHeader',
  'systemApi.permissions.list',
  'systemApi.permissions.create',
  'systemApi.permissions.update',
  'systemApi.permissions.remove',
  'is_system',
  '系统权限'
])

assertFile('apps/web/src/views/system/PermissionMatrixView.vue', [
  'PageHeader',
  'systemApi.rolePermissionMatrix',
  'systemApi.roles.setPermissions',
  'canEditRole',
  '系统'
])

assertFile('apps/web/src/views/system/FieldPolicyView.vue', [
  'PageHeader',
  'systemApi.fieldPolicies.catalog',
  'systemApi.fieldPolicies.list',
  'systemApi.fieldPolicies.upsert',
  'systemApi.fieldPolicies.remove',
  'systemApi.permissionSubjects',
  'subject_type',
  'read_mode',
  'write_allowed',
  '默认隐藏'
])

assertFile('apps/web/src/views/system/DataScopeView.vue', [
  'PageHeader',
  'systemApi.dataScope.rules',
  'systemApi.dataScope.upsertRule',
  'systemApi.dataScope.removeRule',
  'systemApi.dataScope.preview',
  'systemApi.dataScope.userEffective',
  'systemApi.permissionSubjects',
  '预览影响',
  '可访问组织'
])

assertFile('apps/web/src/views/masterdata/PartnerListView.vue', [
  'canReadField',
  "masterdata.partner",
  "'phone'",
  "'email'",
  "'tax_no'"
])

assertFile('apps/web/src/views/masterdata/MaterialListView.vue', [
  'canReadField',
  'masterdata.material',
  'barcode'
])

assertFile('apps/web/src/views/finance/InvoiceListView.vue', [
  'canReadField',
  "finance.invoice",
  'net_amount',
  'tax_amount',
  'total_amount',
  'vat_invoice_no',
  'buyer_tax_no',
  'canWriteField',
  'canIssueInvoice'
])

assertFile('apps/web/src/views/inventory/BalanceListView.vue', [
  'canReadField',
  'inventory.balance',
  'avg_cost'
])

assertFile('apps/web/src/views/inventory/TransactionListView.vue', [
  'canReadField',
  'inventory.transaction',
  'unit_cost'
])

assertFile('apps/web/src/views/inventory/CostAdjustmentListView.vue', [
  'canReadField',
  'inventory.cost_adjustment',
  'canReadCostBasis',
  'total_amount'
])

assertFile('apps/web/src/views/inventory/CostReportView.vue', [
  "canReadField('inventory.cost_adjustment', 'total_amount')",
  "value === '***'"
])

assertFile('apps/web/src/views/system/UserListView.vue', [
  'canReadField',
  'system.user',
  'canWriteField'
])

assertFile('packages/sdk/src/client.ts', [
  'X-Permission-Version',
  'setPermissionVersionHandler',
  'setPermissionVersion',
  'commitPermissionVersion',
  'shouldApplyPermissionSnapshot',
  'setAuthSession',
  'authSessionGeneration',
  'accessToken !== requestAccessToken',
  'getPermissionVersion'
])

assertFile('packages/sdk/src/auth.ts', [
  'permission_version',
  'field_access',
  'FieldAccess',
  'write_protected',
  'logout(refreshToken',
  'changePassword(input',
  'old_password'
])

assertFile('packages/sdk/src/system.ts', [
  'rolePermissionMatrix',
  'permissionSubjects',
  'permission-subjects',
  'fieldPolicies',
  'dataScope',
  'FieldCatalogItem',
  'DataScopePreview',
  'DataScopeUserEffective',
  'is_system',
  'system.permission.read',
  'system.field_policy.read',
  'system.data_scope.read'
])

assertFile('scripts/test/check-sdk-permission-version.mjs', [
  'X-Permission-Version',
  'reentrant',
  'transient failure',
  'concurrent',
  'new-session',
  'lower-version',
  'equal-version',
  'old session refresh failed',
  'app-like refresh probe',
  'commitPermissionVersion(me.permission_version)',
  'stale 401 probe',
  'staleUnauthorizedCalls',
  'same-session race',
  'commit pending probe',
  'cleared session 401 probe',
  'snapshot guard should reject lower version'
])

assertFile('api/openapi.yaml', [
  'version: 1.14.0',
  'Stage 4E adds fine-grained field permissions',
  '/system/permissions:',
  '/system/permissions/{code}:',
  '/system/role-permission-matrix:',
  '/system/permission-subjects:',
  '/system/field-policies/catalog:',
  '/system/field-policies:',
  '/system/field-policies/{id}:',
  '/system/data-scope/rules:',
  '/system/data-scope/rules/{subject_type}/{subject_id}:',
  '/system/data-scope/preview:',
  '/system/data-scope/users/{id}:',
  'FieldAccess:',
  'FieldCatalogItem:',
  'FieldPolicy:',
  'FieldPolicyInput:',
  'DataScopeRule:',
  'DataScopePreview:',
  'DataScopeUserEffective:',
  'X-Permission-Version',
  'FIELD_WRITE_FORBIDDEN',
  'SYSTEM_PERMISSION',
  'PERMISSION_IN_USE',
  'permission_version:',
  'field_access:',
  'write_protected:',
  'permission-subjects:',
  'PermissionSubjects:',
  'system.field_policy.write',
  'system.data_scope.write'
])

assertFile('packages/sdk/src/index.ts', ['./reporting'])

assertFile('packages/sdk/src/client.ts', [
  'DownloadFile',
  'filenameFromDisposition',
  'async download(',
  'Content-Disposition',
  'response.blob()',
  "response.headers.get('X-Permission-Version')"
])

assertFile('packages/sdk/src/reporting.ts', [
  'reportingApi',
  'ReportCatalogItem',
  'ReportParamOption',
  'ReportParameter',
  'ReportColumn',
  'ReportDefinition',
  'ReportDrilldown',
  'ReportRow',
  'ReportResult',
  'ReportOptionItem',
  'ReportOptions',
  'ReportExportFormat',
  'buildQuery(',
  'encodeURIComponent(key)',
  'catalog(',
  'get(key: string)',
  'data(key: string',
  'options(params',
  'export(',
  '/reports',
  '/report-options',
  '/export',
  'api.download(',
  'result.items ?? []'
])

assertFile('scripts/test/check-sdk-permission-version.mjs', [
  'REPORT_EXPORT_TOO_LARGE',
  'report-sales-summary-20261231-100000.csv',
  'report-sales-summary-20261231-100000.xlsx',
  'downloadRefreshCalls',
  'binary download',
  'download error envelope',
  'stale download 401 probe'
])

assertFile('api/openapi.yaml', [
  'Stage 4F-1 adds the core reporting center',
  '/reports:',
  '/report-options:',
  '/reports/{key}:',
  '/reports/{key}/data:',
  '/reports/{key}/export:',
  'ReportCatalogItem:',
  'ReportCatalogData:',
  'ReportParamOption:',
  'ReportParam:',
  'ReportColumn:',
  'ReportDefinition:',
  'ReportDrilldown:',
  'ReportRow:',
  'ReportData:',
  'ReportOptionItem:',
  'ReportOptions:',
  'report_key:',
  'generated_at:',
  'default_value:',
  'exportable:',
  'REPORT_EXPORT_TOO_LARGE',
  'Content-Disposition',
  'text/csv',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  'report.read',
  'report.export'
])

assertFile('apps/web/src/router/index.ts', [
  "path: 'reports'",
  'ReportCenterView.vue',
  'report.read',
  'report-center'
])

assertFile('apps/web/src/layouts/DefaultLayout.vue', [
  'report.read',
  'DataAnalysis',
  'index="/reports"',
  '报表中心'
])

assertFile('apps/web/src/views/reporting/ReportCenterView.vue', [
  'PageHeader',
  '报表中心',
  'reportingApi.catalog',
  'reportingApi.get',
  'reportingApi.data',
  'reportingApi.options',
  'reportingApi.export',
  'show-summary',
  'summaryMethod',
  'v-for="col in',
  'row.drilldown',
  '查看明细',
  'openDrilldown',
  'catalogSequence',
  'metadataSequence',
  'optionsSequence',
  'dataSequence',
  'exportSequence',
  'permissionRefreshSequence',
  'permissionVersion',
  'appliedParams',
  'data-region',
  'el-empty',
  'el-alert',
  'report.export',
  ':disabled="!metadata.exportable',
  '导出 CSV',
  '导出 XLSX',
  'finance.report.read',
  "router.push('/finance/reports'",
  '/finance/reports',
  "activeKey.value === 'ap-aging' ? data.suppliers : data.customers"
])

assertFile('packages/sdk/src/index.ts', ['./reporting', './dashboard'])

assertFile('packages/sdk/src/dashboard.ts', [
  'dashboardApi',
  '/dashboard/summary',
  'DashboardSummary',
  'SalesOrderMetric',
  'PurchaseOrderMetric',
  'InventoryMetric',
  'InventoryAlertMetric',
  'FinanceMetric',
  'generated_at',
  'base_total',
  'material_count',
  'total_value',
  'open_count',
  'ar_outstanding',
  'ap_outstanding',
  'receipt_count',
  'receipts_base',
  'payment_count',
  'payments_base',
  'SalesOrderMetric | null',
  'PurchaseOrderMetric | null',
  'InventoryMetric | null',
  'InventoryAlertMetric | null',
  'FinanceMetric | null',
  "api.get<DashboardSummary>('/dashboard/summary')"
])

assertFile('packages/sdk/src/reporting.ts', [
  "import type { DownloadFile, RequestOptions } from './client'",
  'ReportView',
  'ReportViewInput',
  'ReportSchedule',
  'ReportScheduleInput',
  'ReportScheduleRun',
  'ReportScheduleRunList',
  'ScheduleFrequency',
  'ReportRunTrigger',
  'ReportRunStatus',
  "type ScheduleFrequency = 'daily' | 'weekly' | 'monthly'",
  "type ReportRunTrigger = 'scheduled' | 'manual'",
  "type ReportRunStatus = 'pending' | 'running' | 'succeeded' | 'failed'",
  'params?: Record<string, string> | null',
  'day_of_week: number | null',
  'day_of_month: number | null',
  'next_run_at: string | null',
  'last_run_at: string | null',
  'row_count: number | null',
  'size_bytes: number | null',
  'error_message: string | null',
  'views(params?: { report_key?: string }): Promise<ReportView[]>',
  'createView(input: ReportViewInput): Promise<ReportView>',
  'updateView(id: string, input: ReportViewInput): Promise<ReportView>',
  'deleteView(id: string): Promise<{ id: string }>',
  'schedules(): Promise<ReportSchedule[]>',
  'schedule(id: string): Promise<ReportSchedule>',
  'createSchedule(input: ReportScheduleInput, options?: RequestOptions): Promise<ReportSchedule>',
  'updateSchedule(id: string, input: ReportScheduleInput): Promise<ReportSchedule>',
  'deleteSchedule(id: string): Promise<{ id: string }>',
  'runSchedule(id: string, options?: RequestOptions): Promise<ReportScheduleRun>',
  'scheduleRuns(',
  'downloadRun(id: string): Promise<DownloadFile>',
  '/report-views${buildQuery(params)}',
  '/report-schedules',
  '/run-now',
  '/runs${buildQuery(params)}',
  '/report-runs/${encodeURIComponent(id)}/download',
  'result.items ?? []'
])

assertFile('api/openapi.yaml', [
  'version: 1.14.0',
  'Stage 4F-2A adds reporting operations',
  '/report-views:',
  '/report-views/{id}:',
  '/report-schedules:',
  '/report-schedules/{id}:',
  '/report-schedules/{id}/run-now:',
  '/report-schedules/{id}/runs:',
  '/report-runs/{id}/download:',
  '/dashboard/summary:',
  'ReportView:',
  'ReportViewInput:',
  'ReportSchedule:',
  'ReportScheduleInput:',
  'ReportScheduleRun:',
  'ReportScheduleRunList:',
  'DashboardSummary:',
  'SalesOrderMetric:',
  'PurchaseOrderMetric:',
  'InventoryMetric:',
  'InventoryAlertMetric:',
  'FinanceMetric:',
  "type: [string, 'null']",
  "type: [integer, 'null']",
  "type: 'null'",
  'enum: [csv, xlsx]',
  'enum: [daily, weekly, monthly]',
  'enum: [scheduled, manual]',
  'enum: [pending, running, succeeded, failed]',
  "additionalProperties:\n            type: string",
  'application/octet-stream',
  'Content-Disposition',
  "components/parameters/IdempotencyKey",
  "components/headers/PermissionVersion",
  "X-Permission-Version:"
])

assertSection('api/openapi.yaml', '  /report-views:', '  /report-views/{id}:', [
  'X-Permission-Version:',
  'components/headers/PermissionVersion',
  'ReportViewInput',
  'ReportView'
])

assertSection('api/openapi.yaml', '  /report-views/{id}:', '  /report-schedules:', [
  'X-Permission-Version:',
  'ReportViewInput',
  "'400':",
  "'404':",
  "'409':"
])

assertSection('api/openapi.yaml', '  /report-schedules:', '  /report-schedules/{id}:', [
  'X-Permission-Version:',
  'components/parameters/IdempotencyKey',
  'ReportScheduleInput',
  "'201':"
])

assertSection('api/openapi.yaml', '  /report-schedules/{id}/run-now:', '  /report-schedules/{id}/runs:', [
  'X-Permission-Version:',
  'components/parameters/IdempotencyKey',
  'ReportScheduleRun',
  "'202':"
])

assertSection('api/openapi.yaml', '  /report-runs/{id}/download:', '  /dashboard/summary:', [
  'X-Permission-Version:',
  'components/headers/PermissionVersion',
  'Content-Disposition',
  'Content-Length',
  'text/csv:',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet:',
  'application/octet-stream:',
  "'400':",
  "'404':"
])

assertSection('api/openapi.yaml', '  /dashboard/summary:', 'components:', [
  'X-Permission-Version:',
  'components/headers/PermissionVersion',
  'DashboardSummary'
])

assertSection('api/openapi.yaml', '    ReportViewInput:', '    ReportSchedule:', [
  "type: [object, 'null']",
  'additionalProperties:'
])

assertSection('api/openapi.yaml', '    ReportScheduleInput:', '    ReportScheduleRun:', [
  "type: [object, 'null']",
  'additionalProperties:'
])

assertSection('api/openapi.yaml', '    ReportSchedule:', '    ReportScheduleInput:', [
  "type: [integer, 'null']",
  "type: [string, 'null']"
])

assertSection('api/openapi.yaml', '    ReportScheduleRun:', '    ReportScheduleRunList:', [
  "type: [string, 'null']",
  "type: [integer, 'null']"
])

assertSection('apps/web/src/router/index.ts', "path: 'report-schedules'", '},', [
  "name: 'report-schedules'",
  'ReportScheduleView.vue',
  "title: '定时导出'",
  "permission: 'report.read'"
])

assertSection(
  'apps/web/src/layouts/DefaultLayout.vue',
  `<el-menu-item v-if="authStore.hasPermission('report.read')" index="/report-schedules">`,
  '</el-menu-item>',
  ['report.read', 'index="/report-schedules"', '<Timer />', '定时导出']
)

assertFile('apps/web/src/views/reporting/ReportCenterView.vue', [
  'reportingApi.views',
  'viewSequence',
  'selectedViewId',
  'explicitParamKeys',
  'explicitSnapshotParams',
  'onParamChange',
  'reportingApi.createView',
  'reportingApi.updateView',
  'reportingApi.deleteView',
  '保存视图',
  '共享',
  '更新为当前筛选',
  '重命名/共享',
  '他人视图（只读）',
  'SUMMARY_REPORT_KEYS'
])

assertFile('apps/web/src/views/reporting/ReportScheduleView.vue', [
  'PageHeader',
  '定时导出',
  'reportingApi.schedules',
  'reportingApi.catalog',
  'reportingApi.get',
  'reportingApi.options',
  'reportingApi.createSchedule',
  'reportingApi.updateSchedule',
  'reportingApi.deleteSchedule',
  'reportingApi.runSchedule',
  'reportingApi.scheduleRuns',
  'reportingApi.downloadRun',
  '立即执行',
  '运行记录',
  'report.export',
  'canExport',
  'el-empty',
  'el-alert',
  'scheduleSeq',
  'catalogSeq',
  'optionsSeq',
  'runsSeq',
  'downloadSeq',
  'isSummaryReport',
  'sales-summary',
  'sales-gross-profit',
  'purchase-summary',
  'day_of_week',
  'day_of_month',
  'paramPlaceholder',
  '留空按执行时计算',
  '下次执行（本地时间）',
  '最近执行（本地时间）',
  'URL.revokeObjectURL',
  'setTimeout'
])

assertFile('apps/web/src/views/DashboardView.vue', [
  'dashboardApi.summary',
  'sales_orders',
  'purchase_orders',
  'inventory',
  'inventory_alerts',
  'finance',
  '经营指标',
  '暂无可查看的经营指标',
  '按字段权限隐藏',
  '***',
  'el-alert',
  'el-empty',
  'deliveryModeLabel',
  'requestSeq',
  'generated_at',
  'summary.month',
  'showInvoiceMetrics',
  'showPaymentMetrics',
  'finance.invoice.read',
  'finance.payment.read',
  'v-loading'
])

assertFile('tests/api/stage4e_test.go', ['TestStage4E', 'FIELD_WRITE_FORBIDDEN', 'data_scope', 'field_policy'])

assertFile('package.json', ['test:api:stage3b', 'test:api:stage3e', 'test:api:stage3f', 'test:api:stage3g', 'test:api:stage3h', 'test:api:stage4b2c', 'test:api:stage4d1', 'test:api:stage4d2', 'test:api:stage4e', 'test:api:stage4f', 'test:api:stage4f2', 'test:sdk:permission-version', 'test:frontend'])

if (failures.length > 0) {
  console.error('Frontend completeness check failed:')
  for (const failure of failures) {
    console.error(`- ${failure}`)
  }
  process.exit(1)
}

console.log('Frontend completeness check passed.')
