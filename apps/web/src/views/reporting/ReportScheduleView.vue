<template>
  <div>
    <PageHeader
      title="定时导出"
      description="按固定频率（UTC）自动执行报表导出，支持立即执行、运行记录查看与文件下载。"
    >
      <el-button type="primary" :disabled="!canExport" @click="openCreateDialog">新建方案</el-button>
    </PageHeader>

    <el-alert v-if="!canExport" type="warning" :closable="false" show-icon class="page-alert">
      当前账号无导出权限（需要 report.export），仅可查看定时方案与运行记录；新建、编辑、立即执行、下载与删除均不可用。
    </el-alert>

    <el-card shadow="never">
      <template #header>
        <div class="card-header">
          <div class="card-header__title">
            <span>定时导出方案</span>
            <small class="muted">共 {{ schedules.length }} 个方案</small>
          </div>
          <el-button size="small" :loading="listLoading" @click="loadSchedules">刷新</el-button>
        </div>
      </template>

      <el-alert v-if="listError" type="error" :closable="false" show-icon class="page-alert">
        <template #title>加载定时导出方案失败</template>
        <span>{{ listError }}</span>
        <el-button link type="primary" :disabled="listLoading" @click="loadSchedules">
          重试
        </el-button>
      </el-alert>

      <template v-else>
        <el-table
          v-if="listLoading || schedules.length > 0"
          v-loading="listLoading"
          :data="schedules"
          border
          stripe
          class="schedule-table"
        >
          <el-table-column prop="name" label="方案名称" min-width="160" show-overflow-tooltip />
          <el-table-column label="报表" min-width="180">
            <template #default="{ row }">
              <div>{{ reportTitle(row.report_key) }}</div>
              <small class="muted">{{ row.report_key }}</small>
            </template>
          </el-table-column>
          <el-table-column label="格式" width="80">
            <template #default="{ row }">{{ String(row.format).toUpperCase() }}</template>
          </el-table-column>
          <el-table-column label="频率与时间" min-width="180">
            <template #default="{ row }">{{ scheduleFrequencyDescription(row) }}</template>
          </el-table-column>
          <el-table-column label="状态" width="86">
            <template #default="{ row }">
              <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
                {{ row.enabled ? '启用' : '禁用' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="下次执行（本地时间）" width="190">
            <template #default="{ row }">{{ formatDateTime(row.next_run_at) }}</template>
          </el-table-column>
          <el-table-column label="最近执行（本地时间）" width="190">
            <template #default="{ row }">{{ formatDateTime(row.last_run_at) }}</template>
          </el-table-column>
          <el-table-column label="操作" width="310" fixed="right">
            <template #default="{ row }">
              <el-button
                v-if="canExport"
                link
                type="primary"
                size="small"
                :disabled="!!togglingId || !!deletingId"
                @click="openEditDialog(row)"
              >
                编辑
              </el-button>
              <el-button
                v-if="canExport"
                link
                type="primary"
                size="small"
                :loading="togglingId === row.id"
                :disabled="!!togglingId || !!deletingId"
                @click="toggleSchedule(row)"
              >
                {{ row.enabled ? '禁用' : '启用' }}
              </el-button>
              <el-button
                v-if="canExport"
                link
                type="primary"
                size="small"
                :loading="runningId === row.id"
                :disabled="!!runningId || !!deletingId"
                @click="runScheduleNow(row)"
              >
                立即执行
              </el-button>
              <el-button link type="primary" size="small" @click="openRunsDialog(row)">
                运行记录
              </el-button>
              <el-button
                v-if="canExport"
                link
                type="danger"
                size="small"
                :loading="deletingId === row.id"
                :disabled="!!deletingId || !!togglingId"
                @click="removeSchedule(row)"
              >
                删除
              </el-button>
            </template>
          </el-table-column>
        </el-table>
        <el-empty v-else description="暂无定时导出方案" :image-size="80" />
      </template>
    </el-card>

    <el-dialog
      v-model="dialogVisible"
      :title="dialogMode === 'create' ? '新建定时导出方案' : '编辑定时导出方案'"
      width="760px"
      :show-close="!saving"
      :close-on-click-modal="false"
      :close-on-press-escape="!saving"
    >
      <el-form :model="form" label-width="110px" :disabled="saving">
        <el-form-item label="方案名称" required>
          <el-input v-model="form.name" maxlength="100" show-word-limit placeholder="输入方案名称" />
        </el-form-item>
        <el-form-item label="报表" required>
          <el-select
            v-model="form.report_key"
            filterable
            placeholder="选择报表"
            :loading="catalogLoading"
            style="width: 100%"
            @change="onFormReportChange"
          >
            <el-option
              v-for="item in catalog"
              :key="item.key"
              :label="`${item.title}（${item.key}）`"
              :value="item.key"
            />
          </el-select>
          <el-alert
            v-if="catalogError"
            type="warning"
            :closable="false"
            show-icon
            class="inline-alert"
          >
            <template #title>加载报表目录失败</template>
            <span>{{ catalogError }}</span>
            <el-button
              link
              type="primary"
              :disabled="catalogLoading || saving"
              @click="retryCatalogForForm"
            >
              重试
            </el-button>
          </el-alert>
        </el-form-item>

        <el-row :gutter="16">
          <el-col :xs="24" :sm="12">
            <el-form-item label="导出格式" required>
              <el-radio-group v-model="form.format">
                <el-radio-button value="csv">CSV</el-radio-button>
                <el-radio-button value="xlsx">XLSX</el-radio-button>
              </el-radio-group>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item label="执行频率" required>
              <el-select v-model="form.frequency" style="width: 100%">
                <el-option label="每日" value="daily" />
                <el-option label="每周" value="weekly" />
                <el-option label="每月" value="monthly" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="16">
          <el-col :xs="24" :sm="8">
            <el-form-item label="小时" required>
              <el-select v-model="form.hour" style="width: 100%">
                <el-option v-for="hour in HOURS" :key="hour" :label="pad2(hour)" :value="hour" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="8">
            <el-form-item label="分钟" required>
              <el-select v-model="form.minute" style="width: 100%">
                <el-option
                  v-for="minute in MINUTES"
                  :key="minute"
                  :label="pad2(minute)"
                  :value="minute"
                />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col v-if="form.frequency === 'weekly'" :xs="24" :sm="8">
            <el-form-item label="星期" required>
              <el-select v-model="form.day_of_week" style="width: 100%">
                <el-option
                  v-for="day in WEEKDAY_OPTIONS"
                  :key="day.value"
                  :label="day.label"
                  :value="day.value"
                />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col v-if="form.frequency === 'monthly'" :xs="24" :sm="8">
            <el-form-item label="日期" required>
              <el-select v-model="form.day_of_month" style="width: 100%">
                <el-option v-for="day in MONTH_DAYS" :key="day" :label="`${day} 日`" :value="day" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-form-item label="启用">
          <el-switch v-model="form.enabled" />
          <span class="muted form-hint">停用后不会自动执行，仍可手动立即执行或再次启用。</span>
        </el-form-item>

        <el-divider content-position="left">报表筛选参数（UTC 调度，未填写的日期按执行时默认值计算）</el-divider>

        <el-alert v-if="isSummaryReport" type="info" :closable="false" show-icon class="inline-alert">
          摘要类报表的开始日期与结束日期必须同时填写或同时留空；留空时按执行时当月自动计算。
        </el-alert>

        <el-alert
          v-if="formMetadataError"
          type="warning"
          :closable="false"
          show-icon
          class="inline-alert"
        >
          <template #title>加载报表参数失败</template>
          <span>{{ formMetadataError }}</span>
          <el-button
            link
            type="primary"
            :disabled="formMetadataLoading || saving || !form.report_key"
            @click="retryFormMetadata"
          >
            重试
          </el-button>
        </el-alert>

        <div v-else-if="formMetadataLoading" v-loading="formMetadataLoading" class="params-loading">
          正在加载报表参数...
        </div>

        <template v-else-if="formDefinition">
          <el-alert
            v-if="optionsError"
            type="warning"
            :closable="false"
            show-icon
            class="inline-alert"
          >
            <template #title>筛选选项加载失败</template>
            <span>{{ optionsError }}</span>
            <el-button
              link
              type="primary"
              :disabled="optionsLoading || saving"
              @click="loadOptionsForForm"
            >
              重试
            </el-button>
          </el-alert>

          <template v-if="formDefinition.params.length > 0">
            <el-form-item v-for="param in formDefinition.params" :key="param.name" :label="param.label">
              <el-date-picker
                v-if="param.type === 'date'"
                v-model="formParams[param.name]"
                type="date"
                value-format="YYYY-MM-DD"
                clearable
                :placeholder="paramPlaceholder(param)"
                style="width: 100%"
              />
              <el-select
                v-else-if="param.type === 'uuid'"
                v-model="formParams[param.name]"
                filterable
                clearable
                :loading="optionsLoading"
                :placeholder="paramPlaceholder(param, `全部${param.label}`)"
                style="width: 100%"
              >
                <el-option
                  v-for="option in optionListFor(param.name)"
                  :key="option.id"
                  :label="`${option.code} ${option.name}`"
                  :value="option.id"
                />
              </el-select>
              <el-select
                v-else-if="param.type === 'enum'"
                v-model="formParams[param.name]"
                clearable
                :placeholder="paramPlaceholder(param, `全部${param.label}`)"
                style="width: 100%"
              >
                <el-option
                  v-for="option in param.options ?? []"
                  :key="option.value"
                  :label="option.label"
                  :value="option.value"
                />
              </el-select>
              <el-input
                v-else
                v-model="formParams[param.name]"
                clearable
                :placeholder="paramPlaceholder(param, param.label)"
              />
            </el-form-item>
          </template>
          <p v-else class="muted form-hint">该报表没有可配置的筛选参数。</p>
        </template>

        <p v-else-if="!form.report_key" class="muted form-hint">请选择报表以加载筛选参数。</p>
      </el-form>

      <template #footer>
        <el-button :disabled="saving" @click="dialogVisible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="saving"
          :disabled="saving || formMetadataLoading || !formDefinition"
          @click="submitSchedule"
        >
          保存方案
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="runsDialogVisible"
      :title="`运行记录${activeRunsScheduleName ? ` - ${activeRunsScheduleName}` : ''}`"
      width="1000px"
      :close-on-click-modal="false"
    >
      <div class="runs-toolbar">
        <span class="muted">
          方案：{{ activeRunsScheduleName || activeRunsScheduleId }}；时间按本地时区显示，调度按 UTC 执行。
        </span>
        <el-button :loading="runsLoading" @click="loadRuns">刷新</el-button>
      </div>

      <el-alert v-if="!canExport" type="warning" :closable="false" show-icon class="dialog-alert">
        需要导出权限（report.export）才能下载导出文件；当前仍可查看运行记录。
      </el-alert>

      <el-alert v-if="runsError" type="error" :closable="false" show-icon class="dialog-alert">
        <template #title>加载运行记录失败</template>
        <span>{{ runsError }}</span>
        <el-button link type="primary" :disabled="runsLoading" @click="loadRuns">重试</el-button>
      </el-alert>

      <template v-if="!runsError">
        <el-table
          v-if="runs.length > 0 || runsLoading"
          v-loading="runsLoading"
          :data="runs"
          border
          stripe
          class="runs-table"
        >
          <el-table-column label="状态" width="96">
            <template #default="{ row }">
              <el-tag :type="runStatusType(row.status)" size="small">
                {{ runStatusLabel(row.status) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="触发" width="76">
            <template #default="{ row }">{{ triggerLabel(row.trigger) }}</template>
          </el-table-column>
          <el-table-column label="创建时间" width="160">
            <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
          </el-table-column>
          <el-table-column label="开始时间" width="160">
            <template #default="{ row }">{{ formatDateTime(row.started_at) }}</template>
          </el-table-column>
          <el-table-column label="结束时间" width="160">
            <template #default="{ row }">{{ formatDateTime(row.finished_at) }}</template>
          </el-table-column>
          <el-table-column label="行数" width="88" align="right">
            <template #default="{ row }">{{ row.row_count === null ? '-' : row.row_count }}</template>
          </el-table-column>
          <el-table-column label="大小" width="100" align="right">
            <template #default="{ row }">{{ formatBytes(row.size_bytes) }}</template>
          </el-table-column>
          <el-table-column label="错误信息" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">{{ row.error_message || '-' }}</template>
          </el-table-column>
          <el-table-column v-if="canExport" label="操作" width="86" fixed="right">
            <template #default="{ row }">
              <el-button
                v-if="row.status === 'succeeded'"
                link
                type="primary"
                :loading="downloadingRunId === row.id"
                :disabled="!!downloadingRunId"
                @click="downloadRunFile(row)"
              >
                下载
              </el-button>
              <span v-else class="muted">-</span>
            </template>
          </el-table-column>
        </el-table>
        <el-empty v-else-if="!runsLoading" description="暂无运行记录" :image-size="72" />

        <el-pagination
          v-if="runsTotal > 0"
          v-model:current-page="runsPage"
          v-model:page-size="runsPageSize"
          class="pagination"
          :total="runsTotal"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
          @current-change="loadRuns"
          @size-change="onRunsPageSizeChange"
        />
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  reportingApi,
  type ReportCatalogItem,
  type ReportDefinition,
  type ReportExportFormat,
  type ReportOptionItem,
  type ReportOptions,
  type ReportParameter,
  type ReportRunStatus,
  type ReportSchedule,
  type ReportScheduleInput,
  type ReportScheduleRun,
  type ScheduleFrequency
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'
import { newIdempotencyKey, shouldRetainIdempotencyKey } from '@/utils/idempotency'

const SUMMARY_REPORT_KEYS = new Set(['sales-summary', 'sales-gross-profit', 'purchase-summary'])
const HOURS = Array.from({ length: 24 }, (_, index) => index)
const MINUTES = Array.from({ length: 60 }, (_, index) => index)
const MONTH_DAYS = Array.from({ length: 28 }, (_, index) => index + 1)
const WEEKDAY_OPTIONS = [
  { value: 1, label: '周一' },
  { value: 2, label: '周二' },
  { value: 3, label: '周三' },
  { value: 4, label: '周四' },
  { value: 5, label: '周五' },
  { value: 6, label: '周六' },
  { value: 7, label: '周日' }
]

interface ScheduleFormState {
  name: string
  report_key: string
  format: ReportExportFormat
  frequency: ScheduleFrequency
  hour: number
  minute: number
  day_of_week: number
  day_of_month: number
  enabled: boolean
}

const authStore = useAuthStore()
const canExport = computed(() => authStore.hasPermission('report.export'))

const schedules = ref<ReportSchedule[]>([])
const listLoading = ref(false)
const listError = ref('')
const catalog = ref<ReportCatalogItem[]>([])
const catalogLoading = ref(false)
const catalogError = ref('')
const togglingId = ref('')
const runningId = ref('')
const deletingId = ref('')
const pendingRunKeys = new Map<string, string>()

let scheduleSeq = 0
let catalogSeq = 0
let metadataSeq = 0
let optionsSeq = 0
let runsSeq = 0
let downloadSeq = 0

const dialogVisible = ref(false)
const dialogMode = ref<'create' | 'edit'>('create')
const editingId = ref('')
const saving = ref(false)
const createIdempotencyKey = ref('')
const form = reactive<ScheduleFormState>({
  name: '',
  report_key: '',
  format: 'csv',
  frequency: 'daily',
  hour: 8,
  minute: 0,
  day_of_week: 1,
  day_of_month: 1,
  enabled: true
})
const formParams = reactive<Record<string, string>>({})
const formDefinition = ref<ReportDefinition | null>(null)
const formMetadataLoading = ref(false)
const formMetadataError = ref('')
const options = ref<ReportOptions | null>(null)
const optionsLoading = ref(false)
const optionsError = ref('')
const isSummaryReport = computed(() => SUMMARY_REPORT_KEYS.has(form.report_key))

const runsDialogVisible = ref(false)
const activeRunsScheduleId = ref('')
const activeRunsScheduleName = ref('')
const runs = ref<ReportScheduleRun[]>([])
const runsTotal = ref(0)
const runsPage = ref(1)
const runsPageSize = ref(20)
const runsLoading = ref(false)
const runsError = ref('')
const downloadingRunId = ref('')

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function formatDateTime(value: string | null | undefined): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`
}

function formatBytes(value: number | null | undefined): string {
  if (value === null || value === undefined) return '-'
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`
  return `${(value / (1024 * 1024)).toFixed(2)} MB`
}

function reportTitle(key: string): string {
  const item = catalog.value.find((entry) => entry.key === key)
  return item ? item.title : key
}

function weekdayLabel(day: number | null): string {
  const option = WEEKDAY_OPTIONS.find((entry) => entry.value === day)
  return option?.label ?? '-'
}

function scheduleFrequencyDescription(schedule: ReportSchedule): string {
  const time = `${pad2(schedule.hour)}:${pad2(schedule.minute)}`
  if (schedule.frequency === 'weekly') {
    return `每周 ${weekdayLabel(schedule.day_of_week)} ${time}`
  }
  if (schedule.frequency === 'monthly') {
    return `每月 ${schedule.day_of_month ?? '-'} 日 ${time}`
  }
  return `每日 ${time}`
}

function runStatusLabel(status: ReportRunStatus): string {
  if (status === 'pending') return '待执行'
  if (status === 'running') return '执行中'
  if (status === 'succeeded') return '成功'
  return '失败'
}

function runStatusType(status: ReportRunStatus): 'warning' | 'primary' | 'success' | 'danger' {
  if (status === 'pending') return 'warning'
  if (status === 'running') return 'primary'
  if (status === 'succeeded') return 'success'
  return 'danger'
}

function triggerLabel(trigger: ReportScheduleRun['trigger']): string {
  return trigger === 'manual' ? '手动' : '定时'
}

async function loadSchedules() {
  const request = ++scheduleSeq
  listLoading.value = true
  listError.value = ''
  try {
    const items = await reportingApi.schedules()
    if (request !== scheduleSeq) return
    schedules.value = items
  } catch (error) {
    if (request !== scheduleSeq) return
    listError.value = error instanceof Error ? error.message : '加载定时导出方案失败'
    schedules.value = []
  } finally {
    if (request === scheduleSeq) {
      listLoading.value = false
    }
  }
}

async function loadCatalog() {
  const request = ++catalogSeq
  catalogLoading.value = true
  catalogError.value = ''
  try {
    const items = await reportingApi.catalog()
    if (request !== catalogSeq) return
    catalog.value = items
  } catch (error) {
    if (request !== catalogSeq) return
    catalogError.value = error instanceof Error ? error.message : '加载报表目录失败'
  } finally {
    if (request === catalogSeq) {
      catalogLoading.value = false
    }
  }
}

function clearFormParams() {
  for (const key of Object.keys(formParams)) {
    delete formParams[key]
  }
}

function paramPlaceholder(param: ReportParameter, fallback?: string): string {
  const defaultValue = String(param.default_value ?? '').trim()
  if (defaultValue) return `默认 ${defaultValue}，留空按执行时计算`
  return fallback ?? `${param.label}（留空按执行时计算）`
}

function optionListFor(paramName: string): ReportOptionItem[] {
  const data = options.value
  if (!data) return []
  if (paramName === 'customer_id') return data.customers
  if (paramName === 'supplier_id') return data.suppliers
  if (paramName === 'partner_id') {
    return form.report_key === 'ap-aging' ? data.suppliers : data.customers
  }
  if (paramName === 'warehouse_id') return data.warehouses
  if (paramName === 'material_id') return data.materials
  return []
}

async function loadOptionsForForm() {
  const request = ++optionsSeq
  optionsLoading.value = true
  optionsError.value = ''
  try {
    const data = await reportingApi.options()
    if (request !== optionsSeq) return
    options.value = data
  } catch (error) {
    if (request !== optionsSeq) return
    optionsError.value = error instanceof Error ? error.message : '加载筛选选项失败'
  } finally {
    if (request === optionsSeq) {
      optionsLoading.value = false
    }
  }
}

async function loadFormMetadata(key: string) {
  const request = ++metadataSeq
  formMetadataError.value = ''
  formDefinition.value = null
  if (!key) {
    formMetadataLoading.value = false
    return
  }
  formMetadataLoading.value = true
  try {
    const def = await reportingApi.get(key)
    if (request !== metadataSeq || form.report_key !== key) return
    const allowed = new Set(def.params.map((param) => param.name))
    for (const existing of Object.keys(formParams)) {
      if (!allowed.has(existing)) {
        delete formParams[existing]
      }
    }
    for (const param of def.params) {
      const existing = formParams[param.name]
      // Metadata default_value is only a hint/placeholder; never persist it as
      // an explicit schedule param, otherwise rolling dates (month/today) get pinned.
      formParams[param.name] =
        existing === undefined || existing === null ? '' : String(existing)
    }
    formDefinition.value = def
  } catch (error) {
    if (request !== metadataSeq || form.report_key !== key) return
    formDefinition.value = null
    formMetadataError.value = error instanceof Error ? error.message : '加载报表参数失败'
  } finally {
    if (request === metadataSeq) {
      formMetadataLoading.value = false
    }
  }
}

function retryFormMetadata() {
  if (!form.report_key) return
  void loadFormMetadata(form.report_key)
}

function onFormReportChange() {
  clearFormParams()
  formDefinition.value = null
  formMetadataError.value = ''
  void loadFormMetadata(form.report_key)
}

async function retryCatalogForForm() {
  await loadCatalog()
  if (
    dialogVisible.value &&
    dialogMode.value === 'create' &&
    !form.report_key &&
    catalog.value.length > 0
  ) {
    form.report_key = catalog.value[0].key
    await loadFormMetadata(form.report_key)
  }
}

async function openCreateDialog() {
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  if (saving.value) return
  dialogMode.value = 'create'
  editingId.value = ''
  createIdempotencyKey.value = newIdempotencyKey()
  form.name = ''
  form.report_key = ''
  form.format = 'csv'
  form.frequency = 'daily'
  form.hour = 8
  form.minute = 0
  form.day_of_week = 1
  form.day_of_month = 1
  form.enabled = true
  clearFormParams()
  formDefinition.value = null
  formMetadataError.value = ''
  dialogVisible.value = true
  void loadOptionsForForm()
  if (catalog.value.length === 0) {
    await loadCatalog()
  }
  if (!dialogVisible.value) return
  if (!form.report_key && catalog.value.length > 0) {
    form.report_key = catalog.value[0].key
    await loadFormMetadata(form.report_key)
  }
}

async function openEditDialog(schedule: ReportSchedule) {
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  if (saving.value) return
  dialogMode.value = 'edit'
  editingId.value = schedule.id
  form.name = schedule.name
  form.report_key = schedule.report_key
  form.format = schedule.format
  form.frequency = schedule.frequency
  form.hour = schedule.hour
  form.minute = schedule.minute
  form.day_of_week = schedule.day_of_week ?? 1
  form.day_of_month = schedule.day_of_month ?? 1
  form.enabled = schedule.enabled
  clearFormParams()
  for (const [key, value] of Object.entries(schedule.params ?? {})) {
    formParams[key] = value
  }
  formDefinition.value = null
  formMetadataError.value = ''
  dialogVisible.value = true
  void loadOptionsForForm()
  if (catalog.value.length === 0) {
    void loadCatalog()
  }
  await loadFormMetadata(schedule.report_key)
}

function formSnapshotParams(): Record<string, string> {
  const params: Record<string, string> = {}
  const def = formDefinition.value
  if (!def || def.key !== form.report_key) return params
  for (const param of def.params) {
    const value = String(formParams[param.name] ?? '').trim()
    if (value) {
      params[param.name] = value
    }
  }
  return params
}

function validateSummaryDatePair(reportKey: string, params: Record<string, string>): boolean {
  if (!SUMMARY_REPORT_KEYS.has(reportKey)) return true
  const hasStart = Boolean(params.start_date)
  const hasEnd = Boolean(params.end_date)
  if (hasStart !== hasEnd) {
    ElMessage.warning('开始日期和结束日期必须同时填写或同时留空')
    return false
  }
  if (hasStart && hasEnd && params.start_date > params.end_date) {
    ElMessage.warning('开始日期不能晚于结束日期')
    return false
  }
  return true
}

function toScheduleInput(
  schedule: ReportSchedule,
  overrides: Partial<ReportScheduleInput> = {}
): ReportScheduleInput {
  return {
    name: schedule.name,
    report_key: schedule.report_key,
    params: { ...(schedule.params ?? {}) },
    format: schedule.format,
    frequency: schedule.frequency,
    hour: schedule.hour,
    minute: schedule.minute,
    day_of_week: schedule.frequency === 'weekly' ? schedule.day_of_week : null,
    day_of_month: schedule.frequency === 'monthly' ? schedule.day_of_month : null,
    enabled: schedule.enabled,
    ...overrides
  }
}

async function submitSchedule() {
  if (saving.value) return
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  const name = form.name.trim()
  if (!name) {
    ElMessage.warning('请输入方案名称')
    return
  }
  if (Array.from(name).length > 100) {
    ElMessage.warning('方案名称不能超过 100 个字符')
    return
  }
  if (!form.report_key) {
    ElMessage.warning('请选择报表')
    return
  }
  const def = formDefinition.value
  if (formMetadataLoading.value || !def || def.key !== form.report_key) {
    ElMessage.warning('报表参数尚未加载完成，请稍后重试')
    return
  }
  const hour = Number(form.hour)
  if (!Number.isInteger(hour) || hour < 0 || hour > 23) {
    ElMessage.warning('小时必须在 0-23 之间')
    return
  }
  const minute = Number(form.minute)
  if (!Number.isInteger(minute) || minute < 0 || minute > 59) {
    ElMessage.warning('分钟必须在 0-59 之间')
    return
  }
  let dayOfWeek: number | null = null
  let dayOfMonth: number | null = null
  if (form.frequency === 'weekly') {
    const day = Number(form.day_of_week)
    if (!Number.isInteger(day) || day < 1 || day > 7) {
      ElMessage.warning('星期必须在 1-7 之间')
      return
    }
    dayOfWeek = day
  } else if (form.frequency === 'monthly') {
    const day = Number(form.day_of_month)
    if (!Number.isInteger(day) || day < 1 || day > 28) {
      ElMessage.warning('日期必须在 1-28 之间')
      return
    }
    dayOfMonth = day
  }
  const params = formSnapshotParams()
  if (!validateSummaryDatePair(form.report_key, params)) return

  const input: ReportScheduleInput = {
    name,
    report_key: form.report_key,
    params,
    format: form.format,
    frequency: form.frequency,
    hour,
    minute,
    day_of_week: dayOfWeek,
    day_of_month: dayOfMonth,
    enabled: form.enabled
  }
  const mode = dialogMode.value
  const id = editingId.value
  saving.value = true
  try {
    if (mode === 'edit') {
      await reportingApi.updateSchedule(id, input)
      ElMessage.success('定时导出方案已更新')
    } else {
      if (!createIdempotencyKey.value) {
        createIdempotencyKey.value = newIdempotencyKey()
      }
      await reportingApi.createSchedule(input, { idempotencyKey: createIdempotencyKey.value })
      ElMessage.success('定时导出方案已创建')
    }
    dialogVisible.value = false
    await loadSchedules()
  } catch (error) {
    if (mode === 'create' && !shouldRetainIdempotencyKey(error)) {
      createIdempotencyKey.value = newIdempotencyKey()
    }
    ElMessage.error(
      error instanceof Error
        ? error.message
        : mode === 'edit'
          ? '更新定时导出方案失败'
          : '创建定时导出方案失败'
    )
  } finally {
    saving.value = false
  }
}

async function toggleSchedule(schedule: ReportSchedule) {
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  if (togglingId.value) return
  const nextEnabled = !schedule.enabled
  togglingId.value = schedule.id
  try {
    await reportingApi.updateSchedule(
      schedule.id,
      toScheduleInput(schedule, { enabled: nextEnabled })
    )
    ElMessage.success(nextEnabled ? '方案已启用' : '方案已禁用')
    await loadSchedules()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '更新方案状态失败')
  } finally {
    if (togglingId.value === schedule.id) {
      togglingId.value = ''
    }
  }
}

async function runScheduleNow(schedule: ReportSchedule) {
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  if (runningId.value) return
  runningId.value = schedule.id
  const key = pendingRunKeys.get(schedule.id) ?? newIdempotencyKey()
  pendingRunKeys.set(schedule.id, key)
  try {
    await reportingApi.runSchedule(schedule.id, { idempotencyKey: key })
    pendingRunKeys.delete(schedule.id)
    ElMessage.success('已提交执行，稍后可在运行记录中查看结果')
    await loadSchedules()
    if (runsDialogVisible.value && activeRunsScheduleId.value === schedule.id) {
      await loadRuns()
    }
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) {
      pendingRunKeys.delete(schedule.id)
    }
    ElMessage.error(error instanceof Error ? error.message : '提交立即执行失败')
  } finally {
    if (runningId.value === schedule.id) {
      runningId.value = ''
    }
  }
}

async function removeSchedule(schedule: ReportSchedule) {
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  if (deletingId.value) return
  try {
    await ElMessageBox.confirm(
      `确认删除定时导出方案“${schedule.name}”？删除后其运行记录与导出文件也将清除。`,
      '删除定时方案',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  deletingId.value = schedule.id
  try {
    await reportingApi.deleteSchedule(schedule.id)
    ElMessage.success('定时导出方案已删除')
    if (activeRunsScheduleId.value === schedule.id) {
      runsDialogVisible.value = false
    }
    await loadSchedules()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '删除定时导出方案失败')
  } finally {
    if (deletingId.value === schedule.id) {
      deletingId.value = ''
    }
  }
}

function openRunsDialog(schedule: ReportSchedule) {
  activeRunsScheduleId.value = schedule.id
  activeRunsScheduleName.value = schedule.name
  runsPage.value = 1
  runsPageSize.value = 20
  runs.value = []
  runsTotal.value = 0
  runsError.value = ''
  downloadingRunId.value = ''
  runsDialogVisible.value = true
  void loadRuns()
}

async function loadRuns() {
  const scheduleId = activeRunsScheduleId.value
  if (!scheduleId || !authStore.hasPermission('report.read')) return
  const request = ++runsSeq
  runsLoading.value = true
  runsError.value = ''
  try {
    const res = await reportingApi.scheduleRuns(scheduleId, {
      page: runsPage.value,
      page_size: runsPageSize.value
    })
    if (
      request !== runsSeq ||
      activeRunsScheduleId.value !== scheduleId ||
      !runsDialogVisible.value
    ) {
      return
    }
    runs.value = res.items ?? []
    runsTotal.value = res.total ?? 0
  } catch (error) {
    if (
      request !== runsSeq ||
      activeRunsScheduleId.value !== scheduleId ||
      !runsDialogVisible.value
    ) {
      return
    }
    runsError.value = error instanceof Error ? error.message : '加载运行记录失败'
    runs.value = []
    runsTotal.value = 0
  } finally {
    if (request === runsSeq) {
      runsLoading.value = false
    }
  }
}

async function onRunsPageSizeChange() {
  runsPage.value = 1
  await loadRuns()
}

async function downloadRunFile(run: ReportScheduleRun) {
  if (!canExport.value) {
    ElMessage.warning('需要导出权限（report.export）')
    return
  }
  if (run.status !== 'succeeded' || downloadingRunId.value) return
  const scheduleId = activeRunsScheduleId.value
  const request = ++downloadSeq
  downloadingRunId.value = run.id
  try {
    const file = await reportingApi.downloadRun(run.id)
    if (
      request !== downloadSeq ||
      activeRunsScheduleId.value !== scheduleId ||
      !runsDialogVisible.value
    ) {
      return
    }
    const url = URL.createObjectURL(file.blob)
    const link = document.createElement('a')
    link.href = url
    link.download = file.filename
    document.body.appendChild(link)
    link.click()
    link.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
    ElMessage.success('下载已开始')
  } catch (error) {
    if (
      request !== downloadSeq ||
      activeRunsScheduleId.value !== scheduleId ||
      !runsDialogVisible.value
    ) {
      return
    }
    ElMessage.error(error instanceof Error ? error.message : '下载运行文件失败')
  } finally {
    if (request === downloadSeq) {
      downloadingRunId.value = ''
    }
  }
}

watch(dialogVisible, (visible) => {
  if (!visible) {
    metadataSeq += 1
    optionsSeq += 1
    formMetadataLoading.value = false
    optionsLoading.value = false
  }
})

watch(runsDialogVisible, (visible) => {
  if (!visible) {
    runsSeq += 1
    downloadSeq += 1
    runsLoading.value = false
    downloadingRunId.value = ''
  }
})

async function refreshOnPermissionChange() {
  if (!authStore.hasPermission('report.read')) {
    dialogVisible.value = false
    runsDialogVisible.value = false
    scheduleSeq += 1
    catalogSeq += 1
    metadataSeq += 1
    optionsSeq += 1
    runsSeq += 1
    downloadSeq += 1
    listLoading.value = false
    catalogLoading.value = false
    formMetadataLoading.value = false
    optionsLoading.value = false
    runsLoading.value = false
    downloadingRunId.value = ''
    togglingId.value = ''
    runningId.value = ''
    deletingId.value = ''
    schedules.value = []
    catalog.value = []
    return
  }
  if (!canExport.value) {
    dialogVisible.value = false
    metadataSeq += 1
    optionsSeq += 1
    downloadSeq += 1
    downloadingRunId.value = ''
    formMetadataLoading.value = false
    optionsLoading.value = false
  }
  await Promise.all([loadSchedules(), loadCatalog()])
  if (!authStore.hasPermission('report.read')) return
  if (runsDialogVisible.value) {
    await loadRuns()
  }
}

watch(
  () => authStore.permissionVersion,
  () => {
    void refreshOnPermissionChange()
  }
)

onMounted(() => {
  void loadCatalog()
  void loadSchedules()
})
</script>

<style scoped>
.page-alert,
.dialog-alert,
.inline-alert {
  margin-bottom: 12px;
}

.inline-alert {
  width: 100%;
}

.card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.card-header__title {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.muted {
  color: #64748b;
  font-size: 12px;
}

.schedule-table,
.runs-table {
  width: 100%;
}

.form-hint {
  margin-left: 10px;
}

.params-loading {
  min-height: 64px;
  color: #64748b;
  font-size: 13px;
}

.runs-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.pagination {
  justify-content: flex-end;
  margin-top: 12px;
}
</style>
