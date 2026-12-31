import { api } from './client'

export interface SalesOrderMetric {
  count: number
  base_total: string
}

export interface PurchaseOrderMetric {
  count: number
  base_total: string
}

export interface InventoryMetric {
  material_count: number
  total_value?: string
}

export interface InventoryAlertMetric {
  open_count: number
}

export interface FinanceMetric {
  ar_outstanding?: string
  ap_outstanding?: string
  receipt_count?: number
  receipts_base?: string
  payment_count?: number
  payments_base?: string
}

export interface DashboardSummary {
  generated_at: string
  month: string
  sales_orders: SalesOrderMetric | null
  purchase_orders: PurchaseOrderMetric | null
  inventory: InventoryMetric | null
  inventory_alerts: InventoryAlertMetric | null
  finance: FinanceMetric | null
}

export const dashboardApi = {
  summary: (): Promise<DashboardSummary> => api.get<DashboardSummary>('/dashboard/summary')
}
