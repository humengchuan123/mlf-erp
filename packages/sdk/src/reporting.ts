import { api } from './client'
import type { DownloadFile, RequestOptions } from './client'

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

export interface ReportView {
  id: string
  owner_id: string
  owner_name: string
  name: string
  report_key: string
  params: Record<string, string>
  is_shared: boolean
  is_owner: boolean
  created_at: string
  updated_at: string
}

export interface ReportViewInput {
  name: string
  report_key: string
  params?: Record<string, string> | null
  is_shared?: boolean
}

export type ScheduleFrequency = 'daily' | 'weekly' | 'monthly'
export type ReportRunTrigger = 'scheduled' | 'manual'
export type ReportRunStatus = 'pending' | 'running' | 'succeeded' | 'failed'

export interface ReportSchedule {
  id: string
  owner_id: string
  owner_name: string
  name: string
  report_key: string
  params: Record<string, string>
  format: ReportExportFormat
  frequency: ScheduleFrequency
  hour: number
  minute: number
  day_of_week: number | null
  day_of_month: number | null
  enabled: boolean
  next_run_at: string | null
  last_run_at: string | null
  created_at: string
  updated_at: string
}

export interface ReportScheduleInput {
  name: string
  report_key: string
  params?: Record<string, string> | null
  format: ReportExportFormat
  frequency: ScheduleFrequency
  hour: number
  minute: number
  day_of_week?: number | null
  day_of_month?: number | null
  enabled?: boolean
}

export interface ReportScheduleRun {
  id: string
  schedule_id: string
  owner_id: string
  report_key: string
  format: ReportExportFormat
  params: Record<string, string>
  trigger: ReportRunTrigger
  status: ReportRunStatus
  scheduled_for: string | null
  started_at: string | null
  finished_at: string | null
  row_count: number | null
  size_bytes: number | null
  filename: string | null
  content_type: string | null
  error_message: string | null
  created_at: string
}

export interface ReportScheduleRunList {
  items: ReportScheduleRun[]
  total: number
  page: number
  page_size: number
}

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
  },
  async views(params?: { report_key?: string }): Promise<ReportView[]> {
    const result = await api.get<{ items: ReportView[] }>(`/report-views${buildQuery(params)}`)
    return result.items ?? []
  },
  createView(input: ReportViewInput): Promise<ReportView> {
    return api.post<ReportView>('/report-views', input)
  },
  updateView(id: string, input: ReportViewInput): Promise<ReportView> {
    return api.put<ReportView>(`/report-views/${encodeURIComponent(id)}`, input)
  },
  deleteView(id: string): Promise<{ id: string }> {
    return api.delete<{ id: string }>(`/report-views/${encodeURIComponent(id)}`)
  },
  async schedules(): Promise<ReportSchedule[]> {
    const result = await api.get<{ items: ReportSchedule[] }>('/report-schedules')
    return result.items ?? []
  },
  schedule(id: string): Promise<ReportSchedule> {
    return api.get<ReportSchedule>(`/report-schedules/${encodeURIComponent(id)}`)
  },
  createSchedule(input: ReportScheduleInput, options?: RequestOptions): Promise<ReportSchedule> {
    return api.post<ReportSchedule>('/report-schedules', input, options)
  },
  updateSchedule(id: string, input: ReportScheduleInput): Promise<ReportSchedule> {
    return api.put<ReportSchedule>(`/report-schedules/${encodeURIComponent(id)}`, input)
  },
  deleteSchedule(id: string): Promise<{ id: string }> {
    return api.delete<{ id: string }>(`/report-schedules/${encodeURIComponent(id)}`)
  },
  runSchedule(id: string, options?: RequestOptions): Promise<ReportScheduleRun> {
    return api.post<ReportScheduleRun>(
      `/report-schedules/${encodeURIComponent(id)}/run-now`,
      undefined,
      options
    )
  },
  scheduleRuns(
    id: string,
    params?: { page?: number; page_size?: number }
  ): Promise<ReportScheduleRunList> {
    return api.get<ReportScheduleRunList>(
      `/report-schedules/${encodeURIComponent(id)}/runs${buildQuery(params)}`
    )
  },
  downloadRun(id: string): Promise<DownloadFile> {
    return api.download(`/report-runs/${encodeURIComponent(id)}/download`)
  }
}
