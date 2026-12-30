import { api } from './client'
import type { ApprovalPendingResponse } from './approval'
import type { Paged } from './system'

export interface InventoryBalance {
  tenant_id: string
  org_id: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_name: string
  on_hand: string
  reserved: string
  available: string
  avg_cost: string
  updated_at: string
}

export interface InventoryTransaction {
  id: string
  tenant_id: string
  org_id: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_name: string
  direction: string
  biz_type: string
  biz_id: string
  biz_code: string
  quantity: string
  unit_cost: string
  amount: string
  occurred_at: string
  created_by: string
}

export interface InventoryBatchBalance {
  batch_id: string
  tenant_id: string
  material_id: string
  material_code: string
  material_name: string
  batch_no: string
  production_date: string | null
  expiry_date: string | null
  status: string
  warehouse_id: string
  warehouse_name: string
  on_hand: string
  expired: boolean
  created_at: string
  updated_at: string
}

export interface InventorySerial {
  id: string
  tenant_id: string
  material_id: string
  material_code: string
  material_name: string
  batch_id: string | null
  batch_no: string | null
  serial_no: string
  status: 'in_stock' | 'shipped' | 'returned_to_supplier' | string
  warehouse_id: string | null
  warehouse_name: string
  created_at: string
  updated_at: string
}

export interface InventoryTraceBatch {
  batch_id: string
  material_id: string
  material_code: string
  material_name: string
  batch_no: string
  production_date: string | null
  expiry_date: string | null
  status: string
  created_at: string
}

export interface InventoryTraceSerial {
  id: string
  material_id: string
  material_code: string
  material_name: string
  batch_id: string | null
  batch_no: string | null
  serial_no: string
  status: string
  warehouse_id: string | null
  warehouse_name: string
  created_at: string
  updated_at: string
}

export interface InventoryTraceMovement {
  source: 'batch' | 'serial' | string
  event_type: string
  direction: 'in' | 'out' | string
  warehouse_id: string
  warehouse_name: string
  quantity: string
  batch_id: string | null
  batch_no: string | null
  expiry_date: string | null
  serial_no: string
  biz_id: string
  biz_code: string
  biz_date: string
  line_id: string
  original_line_id: string
  occurred_at: string
}

export interface InventoryTraceability {
  batch: InventoryTraceBatch | null
  serial: InventoryTraceSerial | null
  movements: InventoryTraceMovement[]
}

export interface CostAdjustmentLine {
  id: string
  line_no: number
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  on_hand: string
  old_avg_cost: string
  new_avg_cost: string
  old_value: string
  new_value: string
  amount: string
  remark: string
  created_at: string
}

export interface CostAdjustment {
  id: string
  tenant_id: string
  org_id: string
  code: string
  adjustment_date: string
  reason: string
  total_amount: string
  voucher_code: string
  created_by: string
  created_at: string
  line_count: number
  lines?: CostAdjustmentLine[]
}

export interface CreateCostAdjustmentLineInput {
  warehouse_id: string
  material_id: string
  new_avg_cost: string
  remark?: string
}

export interface CreateCostAdjustmentInput {
  adjustment_date: string
  reason: string
  lines: CreateCostAdjustmentLineInput[]
}

export interface InventoryValuation {
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  on_hand: string
  avg_cost: string
  value: string
  updated_at: string
}

export interface InventoryCOGS {
  shipment_id: string
  shipment_code: string
  shipment_date: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  quantity: string
  unit_cost: string
  cost_amount: string
  order_id: string
  order_code: string
}

export interface OrganizationReconciliation {
  org_id: string
  org_name: string
  inventory_value: string
  gl_balance: string
  difference: string
  balanced: boolean
}

export interface InventoryReconciliation {
  as_of: string
  inventory_value: string
  gl_balance: string
  difference: string
  tolerance: string
  balanced: boolean
  negative_balances: number
  scope: string
  items: OrganizationReconciliation[]
}

export type CostPeriodStatus = 'open' | 'closed'

export interface CostPeriodLine {
  id: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  opening_qty: string
  opening_value: string
  inbound_qty: string
  inbound_value: string
  outbound_qty: string
  outbound_value: string
  adjustment_value: string
  closing_qty: string
  closing_value: string
  cogs_amount: string
}

export interface CostPeriod {
  id: string
  tenant_id: string
  year: number
  month: number
  period_start: string
  period_end: string
  status: CostPeriodStatus
  opening_value: string
  inbound_value: string
  outbound_value: string
  adjustment_value: string
  closing_value: string
  cogs_amount: string
  gl_inventory_value: string
  gl_cogs_amount: string
  inventory_difference: string
  cogs_difference: string
  variance_amount: string
  variance_voucher_code: string
  reversal_voucher_code: string
  closed_at: string | null
  closed_by: string
  reopened_at: string | null
  reopened_by: string
  reopen_reason: string
  created_at: string
  updated_at: string
  lines: CostPeriodLine[]
}

export interface CloseCostPeriodInput {
  year: number
  month: number
}

export interface ReopenCostPeriodInput {
  reason: string
}

export type InventoryTransferStatus = 'posted'

export interface InventoryTransferLine {
  id: string
  line_no: number
  material_id: string
  material_code: string
  material_name: string
  quantity: string
  unit_cost: string
  amount: string
  remark: string
}

export interface InventoryTransfer {
  id: string
  tenant_id: string
  org_id: string
  code: string
  transfer_date: string
  from_warehouse_id: string
  from_warehouse_name: string
  to_warehouse_id: string
  to_warehouse_name: string
  status: InventoryTransferStatus
  reason: string
  remark: string
  created_by: string
  created_at: string
  line_count: number
  lines?: InventoryTransferLine[]
}

export interface CreateInventoryTransferLineInput {
  material_id: string
  quantity: string
  remark?: string
}

export interface CreateInventoryTransferInput {
  transfer_date: string
  from_warehouse_id: string
  to_warehouse_id: string
  reason: string
  remark?: string
  lines: CreateInventoryTransferLineInput[]
}

export type InventoryStocktakeStatus = 'counting' | 'posted' | 'cancelled'

export interface InventoryStocktakeLine {
  id: string
  line_no: number
  material_id: string
  material_code: string
  material_name: string
  system_qty: string
  counted_qty: string
  diff_qty: string
  unit_cost: string
  diff_amount: string
}

export interface InventoryStocktake {
  id: string
  tenant_id: string
  org_id: string
  code: string
  warehouse_id: string
  warehouse_name: string
  stocktake_date: string
  status: InventoryStocktakeStatus
  remark: string
  gain_amount: string
  loss_amount: string
  voucher_code: string
  created_by: string
  created_at: string
  posted_at: string | null
  posted_by: string
  cancelled_at: string | null
  cancelled_by: string
  line_count: number
  lines?: InventoryStocktakeLine[]
}

export interface CreateInventoryStocktakeInput {
  warehouse_id: string
  stocktake_date: string
  remark?: string
}

export interface PostInventoryStocktakeLineInput {
  material_id: string
  counted_qty: string
}

export interface PostInventoryStocktakeInput {
  lines: PostInventoryStocktakeLineInput[]
}

export type InventoryReservationStatus = 'active' | 'consumed' | 'released'

export interface InventoryReservationLine {
  id: string
  order_line_id: string
  material_id: string
  material_code: string
  material_name: string
  quantity: string
  remaining_qty: string
  consumed_qty: string
  released_qty: string
}

export interface InventoryReservation {
  id: string
  tenant_id: string
  org_id: string
  code: string
  order_id: string
  order_code: string
  warehouse_id: string
  warehouse_name: string
  status: InventoryReservationStatus
  created_by: string
  created_at: string
  released_at: string | null
  released_by: string
  line_count: number
  lines?: InventoryReservationLine[]
}

export interface CreateInventoryReservationInput {
  order_id: string
}

export interface InventoryAlertRule {
  id: string
  tenant_id: string
  org_id: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  min_qty: string
  max_qty: string | null
  active: boolean
  created_by: string
  updated_by: string
  created_at: string
  updated_at: string
}

export interface SaveInventoryAlertRuleInput {
  warehouse_id: string
  material_id: string
  min_qty: string
  max_qty?: string | null
  active?: boolean
}

export interface InventoryStockAlert {
  id: string
  tenant_id: string
  rule_id: string
  warehouse_id: string
  warehouse_name: string
  material_id: string
  material_code: string
  material_name: string
  alert_type: 'low' | 'high'
  status: 'active' | 'resolved'
  available_qty: string
  min_qty: string
  max_qty: string | null
  triggered_at: string
  resolved_at: string | null
  updated_at: string
}

function queryString(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') {
      search.set(key, String(value))
    }
  }
  const query = search.toString()
  return query ? `?${query}` : ''
}

export const inventoryApi = {
  balances(params: { warehouse_id?: string; material_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryBalance>> {
    return api.get<Paged<InventoryBalance>>(`/inventory/balances${queryString(params)}`)
  },
  transactions(params: { warehouse_id?: string; material_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryTransaction>> {
    return api.get<Paged<InventoryTransaction>>(`/inventory/transactions${queryString(params)}`)
  },
  batches(params: { material_id?: string; warehouse_id?: string; keyword?: string; expired?: boolean; expiry_before?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryBatchBalance>> {
    return api.get<Paged<InventoryBatchBalance>>(`/inventory/batches${queryString(params)}`)
  },
  serials(params: { material_id?: string; warehouse_id?: string; batch_id?: string; status?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventorySerial>> {
    return api.get<Paged<InventorySerial>>(`/inventory/serials${queryString(params)}`)
  },
  traceability(params: { batch_id?: string; serial_no?: string; material_id?: string }): Promise<InventoryTraceability> {
    return api.get<InventoryTraceability>(`/inventory/traceability${queryString(params)}`)
  },
  costAdjustments(params: { date_from?: string; date_to?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<CostAdjustment>> {
    return api.get<Paged<CostAdjustment>>(`/inventory/cost-adjustments${queryString(params)}`)
  },
  costAdjustment(id: string): Promise<CostAdjustment> {
    return api.get<CostAdjustment>(`/inventory/cost-adjustments/${id}`)
  },
  createCostAdjustment(input: CreateCostAdjustmentInput, idempotencyKey?: string): Promise<CostAdjustment> {
    return api.post<CostAdjustment>('/inventory/cost-adjustments', input, { idempotencyKey })
  },
  valuation(params: { warehouse_id?: string; material_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryValuation> & { total_value: string }> {
    return api.get<Paged<InventoryValuation> & { total_value: string }>(`/inventory/valuation${queryString(params)}`)
  },
  cogs(params: { date_from?: string; date_to?: string; warehouse_id?: string; material_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryCOGS> & { total_cost: string }> {
    return api.get<Paged<InventoryCOGS> & { total_cost: string }>(`/inventory/cogs${queryString(params)}`)
  },
  reconciliation(): Promise<InventoryReconciliation> {
    return api.get<InventoryReconciliation>('/inventory/reconciliation')
  },
  costPeriods(params: { year?: number; status?: string; page?: number; page_size?: number } = {}): Promise<Paged<CostPeriod>> {
    return api.get<Paged<CostPeriod>>(`/inventory/cost-periods${queryString(params)}`)
  },
  costPeriod(id: string): Promise<CostPeriod> {
    return api.get<CostPeriod>(`/inventory/cost-periods/${id}`)
  },
  closeCostPeriod(input: CloseCostPeriodInput): Promise<CostPeriod> {
    return api.post<CostPeriod>('/inventory/cost-periods/close', input)
  },
  reopenCostPeriod(
    id: string,
    input: ReopenCostPeriodInput,
    idempotencyKey?: string
  ): Promise<CostPeriod | ApprovalPendingResponse> {
    return api.post<CostPeriod | ApprovalPendingResponse>(
      `/inventory/cost-periods/${id}/reopen`,
      input,
      { idempotencyKey }
    )
  },
  transfers(params: { warehouse_id?: string; material_id?: string; keyword?: string; date_from?: string; date_to?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryTransfer>> {
    return api.get<Paged<InventoryTransfer>>(`/inventory/transfers${queryString(params)}`)
  },
  transfer(id: string): Promise<InventoryTransfer> {
    return api.get<InventoryTransfer>(`/inventory/transfers/${id}`)
  },
  createTransfer(input: CreateInventoryTransferInput, idempotencyKey?: string): Promise<InventoryTransfer> {
    return api.post<InventoryTransfer>('/inventory/transfers', input, { idempotencyKey })
  },
  stocktakes(params: { warehouse_id?: string; status?: string; keyword?: string; date_from?: string; date_to?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryStocktake>> {
    return api.get<Paged<InventoryStocktake>>(`/inventory/stocktakes${queryString(params)}`)
  },
  stocktake(id: string): Promise<InventoryStocktake> {
    return api.get<InventoryStocktake>(`/inventory/stocktakes/${id}`)
  },
  createStocktake(input: CreateInventoryStocktakeInput, idempotencyKey?: string): Promise<InventoryStocktake> {
    return api.post<InventoryStocktake>('/inventory/stocktakes', input, { idempotencyKey })
  },
  postStocktake(id: string, input: PostInventoryStocktakeInput, idempotencyKey?: string): Promise<InventoryStocktake> {
    return api.post<InventoryStocktake>(`/inventory/stocktakes/${id}/post`, input, { idempotencyKey })
  },
  cancelStocktake(id: string, idempotencyKey?: string): Promise<InventoryStocktake> {
    return api.post<InventoryStocktake>(`/inventory/stocktakes/${id}/cancel`, undefined, { idempotencyKey })
  },
  reservations(params: { order_id?: string; status?: string; warehouse_id?: string; keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryReservation>> {
    return api.get<Paged<InventoryReservation>>(`/inventory/reservations${queryString(params)}`)
  },
  reservation(id: string): Promise<InventoryReservation> {
    return api.get<InventoryReservation>(`/inventory/reservations/${id}`)
  },
  createReservation(input: CreateInventoryReservationInput, idempotencyKey?: string): Promise<InventoryReservation> {
    return api.post<InventoryReservation>('/inventory/reservations', input, { idempotencyKey })
  },
  releaseReservation(id: string, idempotencyKey?: string): Promise<InventoryReservation> {
    return api.post<InventoryReservation>(`/inventory/reservations/${id}/release`, undefined, { idempotencyKey })
  },
  alertRules(params: { warehouse_id?: string; material_id?: string; active?: boolean; page?: number; page_size?: number } = {}): Promise<Paged<InventoryAlertRule>> {
    return api.get<Paged<InventoryAlertRule>>(`/inventory/alert-rules${queryString(params)}`)
  },
  saveAlertRule(input: SaveInventoryAlertRuleInput, idempotencyKey?: string): Promise<InventoryAlertRule> {
    return api.post<InventoryAlertRule>('/inventory/alert-rules', input, { idempotencyKey })
  },
  stockAlerts(params: { status?: string; alert_type?: string; warehouse_id?: string; material_id?: string; page?: number; page_size?: number } = {}): Promise<Paged<InventoryStockAlert>> {
    return api.get<Paged<InventoryStockAlert>>(`/inventory/alerts${queryString(params)}`)
  }
}
