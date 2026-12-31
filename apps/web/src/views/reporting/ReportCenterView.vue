<template>
  <div>
    <PageHeader
      title="报表中心"
      description="销售、采购、库存、账龄与对账核心报表；支持筛选、分页、钻取与 CSV/XLSX 导出。"
    >
      <el-button v-if="showFinanceLinks" type="primary" plain @click="router.push('/finance/reports')">
        财务报表 / VAT 汇总
      </el-button>
    </PageHeader>

    <div class="report-center">
      <el-card shadow="never" class="catalog-card">
        <template #header>
          <div class="card-header">
            <span>报表目录</span>
            <small class="muted">{{ catalog.length }} 个报表</small>
          </div>
        </template>
        <div v-loading="catalogLoading" class="catalog-body">
          <el-alert v-if="catalogError" type="error" :closable="false" show-icon class="inline-alert">
            <template #title>加载报表目录失败</template>
            <span>{{ catalogError }}</span>
            <el-button link type="primary" :disabled="catalogLoading" @click="retryCatalog">
              重试
            </el-button>
          </el-alert>
          <el-empty
            v-else-if="!catalogLoading && catalog.length === 0"
            description="暂无可用报表"
            :image-size="64"
          />
          <template v-else>
            <div v-for="group in categories" :key="group.category" class="catalog-group">
              <div class="catalog-group__title">{{ group.category }}</div>
              <button
                v-for="item in group.items"
                :key="item.key"
                type="button"
                class="catalog-item"
                :class="{ 'catalog-item--active': item.key === activeKey }"
                :title="item.description"
                :aria-pressed="item.key === activeKey"
                :aria-label="`查看报表：${item.title}`"
                @click="selectReport(item.key)"
              >
                <span class="catalog-item__title">{{ item.title }}</span>
                <small class="catalog-item__desc">{{ item.description }}</small>
              </button>
            </div>
          </template>
        </div>
      </el-card>

      <el-card v-loading="metadataLoading" shadow="never" class="content-card">
        <template #header>
          <div class="card-header">
            <span>{{ metadata?.title ?? '报表详情' }}</span>
            <small v-if="metadata" class="muted">{{ metadata.category }}</small>
          </div>
        </template>

        <el-alert v-if="metadataError" type="error" :closable="false" show-icon class="block-alert">
          <template #title>加载报表元数据失败</template>
          <span>{{ metadataError }}</span>
          <el-button link type="primary" :disabled="metadataLoading" @click="retryMetadata">
            重试
          </el-button>
        </el-alert>

        <template v-else-if="metadata">
          <p class="report-description">{{ metadata.description }}</p>

          <el-form
            v-if="metadata.params.length > 0"
            :inline="true"
            class="filter-form"
            @submit.prevent
          >
            <el-form-item v-for="param in metadata.params" :key="param.name" :label="param.label">
              <el-date-picker
                v-if="param.type === 'date'"
                v-model="formValues[param.name]"
                type="date"
                value-format="YYYY-MM-DD"
                clearable
                :placeholder="param.label"
                class="filter-date"
              />
              <el-select
                v-else-if="param.type === 'uuid'"
                v-model="formValues[param.name]"
                filterable
                clearable
                :loading="optionsLoading"
                :placeholder="`全部${param.label}`"
                class="filter-select"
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
                v-model="formValues[param.name]"
                clearable
                :placeholder="`全部${param.label}`"
                class="filter-select"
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
                v-model="formValues[param.name]"
                clearable
                :placeholder="param.label"
                class="filter-input"
                @keyup.enter="applyFilters"
              />
            </el-form-item>
            <el-form-item>
              <el-button type="primary" :loading="dataLoading" @click="applyFilters">查询</el-button>
              <el-button :disabled="dataLoading" @click="resetFilters">重置</el-button>
            </el-form-item>
          </el-form>

          <div class="export-toolbar">
            <el-button
              type="primary"
              plain
              :disabled="!metadata.exportable || exporting !== ''"
              :loading="exporting === 'csv'"
              @click="exportReport('csv')"
            >
              导出 CSV
            </el-button>
            <el-button
              type="primary"
              plain
              :disabled="!metadata.exportable || exporting !== ''"
              :loading="exporting === 'xlsx'"
              @click="exportReport('xlsx')"
            >
              导出 XLSX
            </el-button>
            <span v-if="!metadata.exportable" class="permission-hint">
              当前账号无导出权限（需 report.export）
            </span>
          </div>

          <el-alert v-if="optionsError" type="warning" show-icon class="block-alert" @close="optionsError = ''">
            <template #title>筛选选项加载失败</template>
            <span>{{ optionsError }}</span>
            <el-button link type="primary" :disabled="optionsLoading" @click="retryOptions">
              重试
            </el-button>
          </el-alert>

          <div v-loading="dataLoading" class="data-region">
            <el-alert
              v-if="dataError"
              type="error"
              :closable="false"
              show-icon
              class="block-alert"
              :title="dataError"
            >
              <el-button link type="primary" :disabled="dataLoading" @click="loadData">
                重试
              </el-button>
            </el-alert>

            <template v-if="!dataError">
              <el-table
                v-if="result && (result.items.length > 0 || dataLoading)"
                :data="result.items"
                border
                stripe
                show-summary
                :summary-method="summaryMethod"
                class="report-table"
              >
                <el-table-column
                  v-for="col in result.columns"
                  :key="col.key"
                  :prop="col.key"
                  :label="col.title"
                  :align="col.align"
                  min-width="120"
                  show-overflow-tooltip
                >
                  <template #default="{ row }">{{ displayValue(row[col.key], col) }}</template>
                </el-table-column>
                <el-table-column v-if="hasDrilldown" label="操作" width="110" fixed="right">
                  <template #default="{ row }">
                    <el-button
                      v-if="row.drilldown"
                      link
                      type="primary"
                      aria-label="查看明细"
                      @click="openDrilldown(row.drilldown)"
                    >
                      查看明细
                    </el-button>
                  </template>
                </el-table-column>
              </el-table>

              <el-empty
                v-if="result && !dataLoading && result.items.length === 0"
                description="当前筛选条件下无数据"
                :image-size="72"
              />

              <el-pagination
                v-if="result"
                v-model:current-page="page"
                v-model:page-size="pageSize"
                class="pagination"
                :page-sizes="[10, 20, 50, 100, 200]"
                :total="result.total"
                layout="total, sizes, prev, pager, next"
                @current-change="loadData"
                @size-change="onPageSizeChange"
              />
            </template>
          </div>
        </template>

        <el-empty
          v-else-if="!metadataLoading"
          description="请选择左侧报表查看数据"
          :image-size="72"
        />
      </el-card>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  reportingApi,
  type ReportCatalogItem,
  type ReportColumn,
  type ReportDefinition,
  type ReportDrilldown,
  type ReportExportFormat,
  type ReportOptionItem,
  type ReportOptions,
  type ReportParams,
  type ReportResult
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const router = useRouter()
const authStore = useAuthStore()

const catalog = ref<ReportCatalogItem[]>([])
const catalogLoading = ref(false)
const catalogError = ref('')
const activeKey = ref('')
const metadata = ref<ReportDefinition | null>(null)
const metadataLoading = ref(false)
const metadataError = ref('')
const options = ref<ReportOptions | null>(null)
const optionsLoading = ref(false)
const optionsError = ref('')
const result = ref<ReportResult | null>(null)
const dataLoading = ref(false)
const dataError = ref('')
const formValues = reactive<Record<string, string>>({})
const appliedParams = ref<ReportParams>({})
const page = ref(1)
const pageSize = ref(20)
const exporting = ref<'' | ReportExportFormat>('')

let catalogSequence = 0
let metadataSequence = 0
let optionsSequence = 0
let dataSequence = 0
let exportSequence = 0
let permissionRefreshSequence = 0

const categories = computed(() => {
  const groups: Array<{ category: string; items: ReportCatalogItem[] }> = []
  for (const item of catalog.value) {
    let group = groups.find((entry) => entry.category === item.category)
    if (!group) {
      group = { category: item.category, items: [] }
      groups.push(group)
    }
    group.items.push(item)
  }
  return groups
})

const hasDrilldown = computed(() => Boolean(result.value?.items.some((row) => row.drilldown)))
const showFinanceLinks = computed(() => authStore.hasPermission('finance.report.read'))

function optionListFor(paramName: string): ReportOptionItem[] {
  const data = options.value
  if (!data) return []
  if (paramName === 'customer_id') return data.customers
  if (paramName === 'supplier_id') return data.suppliers
  if (paramName === 'partner_id') {
    // 应付账龄使用供应商，其余（应收账龄等）使用客户
    return activeKey.value === 'ap-aging' ? data.suppliers : data.customers
  }
  if (paramName === 'warehouse_id') return data.warehouses
  if (paramName === 'material_id') return data.materials
  return []
}

function resetFormValues() {
  for (const key of Object.keys(formValues)) {
    delete formValues[key]
  }
}

function defaultFormValues(def: ReportDefinition) {
  resetFormValues()
  for (const param of def.params) {
    formValues[param.name] = param.default_value ?? ''
  }
}

function snapshotParams(): ReportParams {
  const params: ReportParams = {}
  for (const param of metadata.value?.params ?? []) {
    const value = String(formValues[param.name] ?? '').trim()
    if (value) {
      params[param.name] = value
    }
  }
  return params
}

function loadedMetadata(key: string): ReportDefinition | null {
  const def = metadata.value
  if (!def || def.key !== key) return null
  return def
}

function clearSelection() {
  metadataSequence += 1
  dataSequence += 1
  exportSequence += 1
  activeKey.value = ''
  metadata.value = null
  metadataLoading.value = false
  metadataError.value = ''
  result.value = null
  dataLoading.value = false
  dataError.value = ''
  exporting.value = ''
  page.value = 1
  resetFormValues()
  appliedParams.value = {}
}

async function loadCatalog(keepSelection = false): Promise<boolean> {
  const request = ++catalogSequence
  catalogLoading.value = true
  catalogError.value = ''
  try {
    const items = await reportingApi.catalog()
    if (request !== catalogSequence) return false
    catalog.value = items
    if (!keepSelection && activeKey.value && !items.some((item) => item.key === activeKey.value)) {
      clearSelection()
    }
  } catch (error) {
    if (request !== catalogSequence) return false
    if (!keepSelection) {
      catalog.value = []
    }
    catalogError.value = error instanceof Error ? error.message : '加载报表目录失败'
  } finally {
    if (request === catalogSequence) {
      catalogLoading.value = false
    }
  }
  if (request !== catalogSequence) return false
  if (!catalogError.value && !activeKey.value && catalog.value.length > 0) {
    await selectReport(catalog.value[0].key)
  }
  return true
}

async function selectReport(key: string) {
  if (!key) return
  if (key === activeKey.value && metadata.value) return
  activeKey.value = key
  metadata.value = null
  metadataError.value = ''
  metadataLoading.value = false
  result.value = null
  dataError.value = ''
  dataLoading.value = false
  exporting.value = ''
  exportSequence += 1
  dataSequence += 1
  page.value = 1
  resetFormValues()
  appliedParams.value = {}
  await loadMetadata(key, false)
  if (activeKey.value !== key || !loadedMetadata(key)) return
  appliedParams.value = snapshotParams()
  void loadOptions()
  await loadData()
}

async function loadMetadata(key: string, keepParams: boolean) {
  const request = ++metadataSequence
  metadataLoading.value = true
  metadataError.value = ''
  try {
    const def = await reportingApi.get(key)
    if (request !== metadataSequence || activeKey.value !== key) return
    metadata.value = def
    if (keepParams) {
      const allowed = new Set(def.params.map((param) => param.name))
      for (const existing of Object.keys(formValues)) {
        if (!allowed.has(existing)) {
          delete formValues[existing]
        }
      }
      for (const param of def.params) {
        if (!(param.name in formValues)) {
          formValues[param.name] = param.default_value ?? ''
        }
      }
    } else {
      defaultFormValues(def)
    }
  } catch (error) {
    if (request !== metadataSequence || activeKey.value !== key) return
    metadata.value = null
    result.value = null
    dataError.value = ''
    resetFormValues()
    appliedParams.value = {}
    metadataError.value = error instanceof Error ? error.message : '加载报表元数据失败'
  } finally {
    if (request === metadataSequence) {
      metadataLoading.value = false
    }
  }
}

async function loadOptions() {
  const request = ++optionsSequence
  optionsLoading.value = true
  optionsError.value = ''
  try {
    const data = await reportingApi.options()
    if (request !== optionsSequence) return
    options.value = data
  } catch (error) {
    if (request !== optionsSequence) return
    optionsError.value = error instanceof Error ? error.message : '加载筛选选项失败'
  } finally {
    if (request === optionsSequence) {
      optionsLoading.value = false
    }
  }
}

async function loadData() {
  if (!activeKey.value || !metadata.value || metadata.value.key !== activeKey.value) return
  const key = activeKey.value
  const request = ++dataSequence
  dataLoading.value = true
  dataError.value = ''
  try {
    const res = await reportingApi.data(key, {
      ...appliedParams.value,
      page: page.value,
      page_size: pageSize.value
    })
    if (request !== dataSequence || activeKey.value !== key) return
    result.value = res
  } catch (error) {
    if (request !== dataSequence || activeKey.value !== key) return
    dataError.value = error instanceof Error ? error.message : '加载报表数据失败'
    result.value = null
  } finally {
    if (request === dataSequence) {
      dataLoading.value = false
    }
  }
}

async function applyFilters() {
  const startDate = String(formValues.start_date ?? '').trim()
  const endDate = String(formValues.end_date ?? '').trim()
  if (startDate && endDate && startDate > endDate) {
    ElMessage.warning('开始日期不能晚于结束日期')
    return
  }
  if (!activeKey.value || !metadata.value || metadata.value.key !== activeKey.value) return
  appliedParams.value = snapshotParams()
  page.value = 1
  await loadData()
}

async function resetFilters() {
  if (!activeKey.value || !metadata.value || metadata.value.key !== activeKey.value) return
  defaultFormValues(metadata.value)
  appliedParams.value = snapshotParams()
  page.value = 1
  await loadData()
}

async function onPageSizeChange() {
  page.value = 1
  await loadData()
}

async function retryMetadata() {
  const key = activeKey.value
  if (!key) return
  metadata.value = null
  metadataError.value = ''
  result.value = null
  dataError.value = ''
  await loadMetadata(key, true)
  if (activeKey.value !== key || !loadedMetadata(key)) return
  appliedParams.value = snapshotParams()
  void loadOptions()
  await loadData()
}

async function retryOptions() {
  if (!activeKey.value) return
  await loadOptions()
}

async function reloadSelectedReport(key: string, isStale?: () => boolean): Promise<void> {
  if (!catalog.value.some((item) => item.key === key)) {
    clearSelection()
    if (isStale?.()) return
    if (catalog.value.length > 0) {
      await selectReport(catalog.value[0].key)
    }
    return
  }
  await loadMetadata(key, true)
  if (isStale?.() || activeKey.value !== key) return
  if (!loadedMetadata(key)) return
  appliedParams.value = snapshotParams()
  void loadOptions()
  await loadData()
}

async function retryCatalog() {
  const key = activeKey.value
  const applied = await loadCatalog(false)
  if (!applied || catalogError.value) return
  if (!key || activeKey.value !== key) return
  await reloadSelectedReport(key)
}

function displayValue(value: unknown, _col: ReportColumn): string {
  if (value === null || value === undefined) return ''
  return String(value)
}

function summaryMethod({ columns }: { columns: Array<{ property?: string }> }): string[] {
  const totals = result.value?.totals ?? {}
  return columns.map((column, index) => {
    if (index === 0) return '合计'
    const property = column.property
    if (property && property in totals) {
      return String(totals[property])
    }
    return ''
  })
}

async function exportReport(format: ReportExportFormat) {
  if (!metadata.value?.exportable || !activeKey.value || metadata.value.key !== activeKey.value) return
  if (exporting.value) return
  const request = ++exportSequence
  const key = activeKey.value
  const params: ReportParams = { ...appliedParams.value }
  exporting.value = format
  try {
    const file = await reportingApi.export(key, params, format)
    if (request !== exportSequence || activeKey.value !== key) return
    const url = URL.createObjectURL(file.blob)
    const link = document.createElement('a')
    link.href = url
    link.download = file.filename
    document.body.appendChild(link)
    link.click()
    link.remove()
    setTimeout(() => URL.revokeObjectURL(url), 0)
    ElMessage.success('导出已开始')
  } catch (error) {
    if (request !== exportSequence || activeKey.value !== key || !exporting.value) return
    ElMessage.error(error instanceof Error ? error.message : '导出失败')
  } finally {
    if (request === exportSequence) {
      exporting.value = ''
    }
  }
}

async function openDrilldown(target: ReportDrilldown) {
  if (!target || !catalog.value.some((item) => item.key === target.report_key)) return
  const key = target.report_key
  exportSequence += 1
  dataSequence += 1
  exporting.value = ''
  activeKey.value = key
  metadata.value = null
  metadataError.value = ''
  metadataLoading.value = false
  page.value = 1
  result.value = null
  dataError.value = ''
  dataLoading.value = false
  resetFormValues()
  appliedParams.value = {}
  await loadMetadata(key, false)
  const def = loadedMetadata(key)
  if (activeKey.value !== key || !def) return
  for (const [name, value] of Object.entries(target.params ?? {})) {
    if (def.params.some((param) => param.name === name)) {
      formValues[name] = value
    }
  }
  appliedParams.value = snapshotParams()
  if (!options.value) {
    void loadOptions()
  }
  await loadData()
}

watch(
  () => authStore.permissionVersion,
  async () => {
    const refresh = ++permissionRefreshSequence
    const isStale = () => refresh !== permissionRefreshSequence
    metadataSequence += 1
    optionsSequence += 1
    dataSequence += 1
    exportSequence += 1
    metadataLoading.value = false
    optionsLoading.value = false
    dataLoading.value = false
    exporting.value = ''

    const keyBefore = activeKey.value
    const applied = await loadCatalog(true)
    if (isStale() || !applied) return
    if (catalogError.value) return
    if (!activeKey.value) {
      if (catalog.value.length > 0) {
        await selectReport(catalog.value[0].key)
      } else {
        clearSelection()
      }
      return
    }
    if (activeKey.value !== keyBefore) return
    await reloadSelectedReport(activeKey.value, isStale)
  }
)

onMounted(() => loadCatalog())
</script>

<style scoped>
.report-center {
  display: flex;
  align-items: flex-start;
  gap: 16px;
}

.catalog-card {
  width: 280px;
  flex: 0 0 280px;
}

.content-card {
  flex: 1;
  min-width: 0;
}

.card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.muted {
  color: #64748b;
  font-size: 12px;
}

.catalog-body {
  min-height: 120px;
}

.catalog-group + .catalog-group {
  margin-top: 14px;
}

.catalog-group__title {
  margin-bottom: 6px;
  color: #64748b;
  font-size: 12px;
  font-weight: 600;
}

.catalog-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
  margin-bottom: 6px;
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #ffffff;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.catalog-item:hover {
  border-color: #93c5fd;
  background: #f8fafc;
}

.catalog-item--active {
  border-color: #2563eb;
  background: #eff6ff;
}

.catalog-item__title {
  color: #1e293b;
  font-size: 14px;
  font-weight: 600;
}

.catalog-item--active .catalog-item__title {
  color: #1d4ed8;
}

.catalog-item__desc {
  color: #64748b;
  font-size: 12px;
  line-height: 1.4;
}

.inline-alert,
.block-alert {
  margin-bottom: 12px;
}

.report-description {
  margin: 0 0 12px;
  color: #475569;
  font-size: 13px;
}

.filter-form {
  margin-bottom: 4px;
}

.filter-date,
.filter-select,
.filter-input {
  width: 180px;
}

.export-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.permission-hint {
  color: #b45309;
  font-size: 12px;
}

.data-region {
  min-height: 220px;
}

.report-table {
  width: 100%;
}

.pagination {
  justify-content: flex-end;
  margin-top: 12px;
}

@media (max-width: 960px) {
  .report-center {
    flex-direction: column;
  }

  .catalog-card {
    width: 100%;
    flex: 1 1 auto;
  }

  .content-card {
    width: 100%;
  }
}
</style>
