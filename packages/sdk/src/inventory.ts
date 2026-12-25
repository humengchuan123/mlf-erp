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

function queryString(params: Record<string, string | number | undefined>): string {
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
  }
}
