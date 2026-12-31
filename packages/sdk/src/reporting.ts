import { api } from './client'
import type { DownloadFile } from './client'

export type ReportParamType = 'date' | 'uuid' | 'string' | 'enum'
export type ReportColumnType =
  | 'string'
  | 'date'
  | 'datetime'
  | 'int'
  | 'decimal'
  | 'percent'
  | 'status'
export type ReportExportFormat = 'csv' | 'xlsx'

export interface ReportCatalogItem {
  key: string
  title: string
  category: string
  description: string
}

export interface ReportParamOption {
  value: string
  label: string
}

export interface ReportParameter {
  name: string
  label: string
  type: ReportParamType
  required: boolean
  default_value?: string
  options?: ReportParamOption[]
}

export interface ReportColumn {
  key: string
  title: string
  type: ReportColumnType
  align: 'left' | 'right'
  format?: string
}

export interface ReportDefinition extends ReportCatalogItem {
  params: ReportParameter[]
  columns: ReportColumn[]
  exportable: boolean
}

export interface ReportDrilldown {
  report_key: string
  params: Record<string, string>
}

export type ReportRow = Record<string, string | number | ReportDrilldown | undefined>

export interface ReportResult {
  report_key: string
  columns: ReportColumn[]
  items: ReportRow[]
  total: number
  page: number
  page_size: number
  totals: Record<string, string | number>
  generated_at: string
}

export interface ReportOptionItem {
  id: string
  code: string
  name: string
}

export interface ReportOptions {
  customers: ReportOptionItem[]
  suppliers: ReportOptionItem[]
  warehouses: ReportOptionItem[]
  materials: ReportOptionItem[]
}

export type ReportParams = Record<string, string | number | undefined | null>

function buildQuery(params: ReportParams = {}): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || String(value) === '') {
      continue
    }
    search.set(key, String(value))
  }
  const encoded = search.toString()
  return encoded ? `?${encoded}` : ''
}

function reportPath(key: string): string {
  return `/reports/${encodeURIComponent(key)}`
}

export const reportingApi = {
  async catalog(): Promise<ReportCatalogItem[]> {
    const result = await api.get<{ items: ReportCatalogItem[] }>('/reports')
    return result.items ?? []
  },
  get(key: string): Promise<ReportDefinition> {
    return api.get<ReportDefinition>(reportPath(key))
  },
  data(key: string, params?: ReportParams): Promise<ReportResult> {
    return api.get<ReportResult>(`${reportPath(key)}/data${buildQuery(params)}`)
  },
  options(params?: { keyword?: string }): Promise<ReportOptions> {
    return api.get<ReportOptions>(`/report-options${buildQuery(params)}`)
  },
  export(
    key: string,
    params: ReportParams | undefined,
    format: ReportExportFormat
  ): Promise<DownloadFile> {
    return api.download(`${reportPath(key)}/export${buildQuery({ ...params, format })}`)
  }
}
