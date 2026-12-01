<template>
  <div>
    <PageHeader title="成本报表" description="查看存货估值、发货 COGS 明细以及存货与总账的对账结果。" />

    <el-card shadow="never">
      <el-alert v-if="optionsError" type="warning" :closable="false" show-icon class="report-alert">
        <span>{{ optionsError }}</span>
        <el-button link type="primary" :disabled="optionsLoading" @click="retryOptions">
          重试加载主数据
        </el-button>
      </el-alert>

      <el-tabs v-model="activeTab" @tab-change="onTabChange">
        <el-tab-pane label="存货估值" name="valuation">
          <div class="toolbar">
            <el-select
              v-model="valuationFilters.warehouse_id"
              filterable
              clearable
              placeholder="全部仓库"
              class="toolbar__filter"
              :loading="optionsLoading"
            >
              <el-option
                v-for="warehouse in warehouses"
                :key="warehouse.id"
                :label="warehouse.name"
                :value="warehouse.id"
              />
            </el-select>
            <el-select
              v-model="valuationFilters.material_id"
              filterable
              clearable
              placeholder="全部物料"
              class="toolbar__filter-wide"
              :loading="optionsLoading"
            >
              <el-option
                v-for="material in materials"
                :key="material.id"
                :label="`${material.code} ${material.name}`"
                :value="material.id"
              />
            </el-select>
            <el-input
              v-model="valuationFilters.keyword"
              placeholder="搜索仓库或物料"
              clearable
              class="toolbar__search"
              @keyup.enter="searchValuation"
            />
            <el-button type="primary" plain :disabled="valuationLoading" @click="searchValuation">
              查询
            </el-button>
            <el-button :disabled="valuationLoading" @click="resetValuation">重置</el-button>
          </div>

          <el-alert v-if="valuationError" type="error" :closable="false" show-icon class="report-alert">
            <span>存货估值加载失败：{{ valuationError }}</span>
            <el-button link type="primary" :disabled="valuationLoading" @click="loadValuation">
              重试
            </el-button>
          </el-alert>

          <template v-else>
            <div class="summary">
              <span>物料行数：{{ valuationTotal }}</span>
              <span>存货估值合计：{{ formatMoney(valuationTotalValue) }}</span>
            </div>

            <el-table
              v-if="valuationLoading || valuationRows.length > 0"
              v-loading="valuationLoading"
              :data="valuationRows"
              border
              stripe
            >
              <el-table-column prop="warehouse_name" label="仓库" min-width="160" />
              <el-table-column label="物料" min-width="220">
                <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
              </el-table-column>
              <el-table-column label="数量" width="130" align="right">
                <template #default="{ row }">{{ formatQty(row.on_hand) }}</template>
              </el-table-column>
              <el-table-column label="均价" width="130" align="right">
                <template #default="{ row }">{{ formatQty(row.avg_cost) }}</template>
              </el-table-column>
              <el-table-column label="价值" width="150" align="right">
                <template #default="{ row }">{{ formatMoney(row.value) }}</template>
              </el-table-column>
              <el-table-column label="更新时间" min-width="180">
                <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
              </el-table-column>
            </el-table>
            <el-empty v-else description="暂无存货估值数据" :image-size="80" />

            <el-pagination
              v-if="valuationTotal > 0"
              v-model:current-page="valuationPage"
              v-model:page-size="valuationPageSize"
              class="pagination"
              :total="valuationTotal"
              :page-sizes="[10, 20, 50]"
              layout="total, sizes, prev, pager, next"
              @current-change="loadValuation"
              @size-change="handleValuationSizeChange"
            />
          </template>
        </el-tab-pane>

        <el-tab-pane label="发货 COGS" name="cogs">
          <div class="toolbar">
            <el-date-picker
              v-model="cogsDateRange"
              type="daterange"
              value-format="YYYY-MM-DD"
              start-placeholder="开始日期"
              end-placeholder="结束日期"
              class="toolbar__range"
            />
            <el-select
              v-model="cogsFilters.warehouse_id"
              filterable
              clearable
              placeholder="全部仓库"
              class="toolbar__filter"
              :loading="optionsLoading"
            >
              <el-option
                v-for="warehouse in warehouses"
                :key="warehouse.id"
                :label="warehouse.name"
                :value="warehouse.id"
              />
            </el-select>
            <el-select
              v-model="cogsFilters.material_id"
              filterable
              clearable
              placeholder="全部物料"
              class="toolbar__filter-wide"
              :loading="optionsLoading"
            >
              <el-option
                v-for="material in materials"
                :key="material.id"
                :label="`${material.code} ${material.name}`"
                :value="material.id"
              />
            </el-select>
            <el-input
              v-model="cogsFilters.keyword"
              placeholder="搜索发货单或物料"
              clearable
              class="toolbar__search"
              @keyup.enter="searchCogs"
            />
            <el-button type="primary" plain :disabled="cogsLoading" @click="searchCogs">查询</el-button>
            <el-button :disabled="cogsLoading" @click="resetCogs">重置</el-button>
          </div>

          <el-alert v-if="cogsError" type="error" :closable="false" show-icon class="report-alert">
            <span>发货 COGS 加载失败：{{ cogsError }}</span>
            <el-button link type="primary" :disabled="cogsLoading" @click="loadCogs">重试</el-button>
          </el-alert>

          <template v-else>
            <div class="summary">
              <span>明细行数：{{ cogsTotal }}</span>
              <span>发货成本合计：{{ formatMoney(cogsTotalCost) }}</span>
            </div>

            <el-table
              v-if="cogsLoading || cogsRows.length > 0"
              v-loading="cogsLoading"
              :data="cogsRows"
              border
              stripe
            >
              <el-table-column prop="shipment_code" label="发货单" min-width="170" />
              <el-table-column prop="shipment_date" label="日期" width="110" />
              <el-table-column prop="warehouse_name" label="仓库" min-width="150" />
              <el-table-column label="物料" min-width="220">
                <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
              </el-table-column>
              <el-table-column label="数量" width="130" align="right">
                <template #default="{ row }">{{ formatQty(row.quantity) }}</template>
              </el-table-column>
              <el-table-column label="单位成本" width="130" align="right">
                <template #default="{ row }">{{ formatQty(row.unit_cost) }}</template>
              </el-table-column>
              <el-table-column label="成本金额" width="150" align="right">
                <template #default="{ row }">{{ formatMoney(row.cost_amount) }}</template>
              </el-table-column>
              <el-table-column label="订单" min-width="170">
                <template #default="{ row }">{{ row.order_code || '-' }}</template>
              </el-table-column>
            </el-table>
            <el-empty v-else description="暂无发货 COGS 数据" :image-size="80" />

            <el-pagination
              v-if="cogsTotal > 0"
              v-model:current-page="cogsPage"
              v-model:page-size="cogsPageSize"
              class="pagination"
              :total="cogsTotal"
              :page-sizes="[10, 20, 50]"
              layout="total, sizes, prev, pager, next"
              @current-change="loadCogs"
              @size-change="handleCogsSizeChange"
            />
          </template>
        </el-tab-pane>

        <el-tab-pane label="存货-GL 对账" name="reconciliation">
          <div class="toolbar">
            <el-button
              type="primary"
              plain
              :loading="reconciliationLoading"
              :disabled="reconciliationLoading"
              @click="loadReconciliation"
            >
              刷新对账
            </el-button>
          </div>

          <el-alert
            v-if="reconciliationError"
            type="error"
            :closable="false"
            show-icon
            class="report-alert"
          >
            <span>存货-GL 对账加载失败：{{ reconciliationError }}</span>
            <el-button link type="primary" :disabled="reconciliationLoading" @click="loadReconciliation">
              重试
            </el-button>
          </el-alert>

          <div v-loading="reconciliationLoading" class="reconciliation-body">
            <template v-if="reconciliation">
              <el-descriptions :column="3" border class="reconciliation-summary">
                <el-descriptions-item label="对账日期">{{ reconciliation.as_of }}</el-descriptions-item>
                <el-descriptions-item label="存货估值合计">
                  {{ formatMoney(reconciliation.inventory_value) }}
                </el-descriptions-item>
                <el-descriptions-item label="GL 库存余额">
                  {{ formatMoney(reconciliation.gl_balance) }}
                </el-descriptions-item>
                <el-descriptions-item label="差额">
                  {{ formatMoney(reconciliation.difference) }}
                </el-descriptions-item>
                <el-descriptions-item label="容忍度">
                  {{ formatMoney(reconciliation.tolerance) }}
                </el-descriptions-item>
                <el-descriptions-item label="对账状态">
                  <el-tag :type="reconciliation.balanced ? 'success' : 'danger'" size="small">
                    {{ reconciliation.balanced ? '平衡' : '不平衡' }}
                  </el-tag>
                </el-descriptions-item>
                <el-descriptions-item label="负库存记录数">
                  <el-tag :type="reconciliation.negative_balances > 0 ? 'danger' : 'success'" size="small">
                    {{ reconciliation.negative_balances }} 条
                  </el-tag>
                </el-descriptions-item>
                <el-descriptions-item label="数据范围">
                  {{ scopeLabel(reconciliation.scope) }}
                </el-descriptions-item>
              </el-descriptions>
              <div class="reconciliation-note">
                存在负库存记录时，即使总差额为 0，对账结果仍视为不平衡。
              </div>

              <el-table :data="reconciliation.items ?? []" border stripe>
                <el-table-column prop="org_name" label="组织" min-width="220" />
                <el-table-column label="存货估值" width="160" align="right">
                  <template #default="{ row }">{{ formatMoney(row.inventory_value) }}</template>
                </el-table-column>
                <el-table-column label="GL 余额" width="160" align="right">
                  <template #default="{ row }">{{ formatMoney(row.gl_balance) }}</template>
                </el-table-column>
                <el-table-column label="差额" width="160" align="right">
                  <template #default="{ row }">{{ formatMoney(row.difference) }}</template>
                </el-table-column>
                <el-table-column label="状态" width="110">
                  <template #default="{ row }">
                    <el-tag :type="row.balanced ? 'success' : 'danger'" size="small">
                      {{ row.balanced ? '平衡' : '不平衡' }}
                    </el-tag>
                  </template>
                </el-table-column>
              </el-table>
              <el-empty
                v-if="(reconciliation.items ?? []).length === 0"
                description="暂无组织对账数据"
                :image-size="80"
              />
            </template>
            <el-empty
              v-else-if="!reconciliationLoading && !reconciliationError"
              description="暂无对账数据"
              :image-size="80"
            />
          </div>
        </el-tab-pane>
      </el-tabs>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { PageHeader } from '@mlf-erp/ui'
import {
  ApiError,
  inventoryApi,
  masterDataApi,
  type InventoryCOGS,
  type InventoryReconciliation,
  type InventoryValuation,
  type Material,
  type Warehouse
} from '@mlf-erp/sdk'

interface ValuationFilters {
  warehouse_id: string
  material_id: string
  keyword: string
}

interface CogsFilters {
  warehouse_id: string
  material_id: string
  keyword: string
}

const activeTab = ref('valuation')

const warehouses = ref<Warehouse[]>([])
const materials = ref<Material[]>([])
const optionsLoading = ref(false)
const optionsError = ref('')
let optionsRequested = false

const valuationFilters = reactive<ValuationFilters>({
  warehouse_id: '',
  material_id: '',
  keyword: ''
})
const valuationRows = ref<InventoryValuation[]>([])
const valuationLoading = ref(false)
const valuationLoaded = ref(false)
const valuationError = ref('')
const valuationPage = ref(1)
const valuationPageSize = ref(20)
const valuationTotal = ref(0)
const valuationTotalValue = ref('0')
let valuationRequest = 0

const cogsFilters = reactive<CogsFilters>({
  warehouse_id: '',
  material_id: '',
  keyword: ''
})
const cogsDateRange = ref<[string, string] | null>(currentMonthRange())
const cogsRows = ref<InventoryCOGS[]>([])
const cogsLoading = ref(false)
const cogsLoaded = ref(false)
const cogsError = ref('')
const cogsPage = ref(1)
const cogsPageSize = ref(20)
const cogsTotal = ref(0)
const cogsTotalCost = ref('0')
let cogsRequest = 0

const reconciliation = ref<InventoryReconciliation | null>(null)
const reconciliationLoading = ref(false)
const reconciliationLoaded = ref(false)
const reconciliationError = ref('')
let reconciliationRequest = 0

function currentMonthRange(): [string, string] {
  const now = new Date()
  const monthStart = new Date(now.getFullYear(), now.getMonth(), 1)
  return [localDate(monthStart), localDate(now)]
}

function localDate(value: Date) {
  const local = new Date(value.getTime() - value.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, 10)
}

function formatMoney(value: string | number | null | undefined) {
  if (value === null || value === undefined || value === '') return '-'
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed.toFixed(4) : '-'
}

function formatQty(value: string | number | null | undefined) {
  if (value === null || value === undefined || value === '') return '-'
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed.toFixed(6) : '-'
}

function formatDateTime(value: string) {
  return value ? new Date(value).toLocaleString() : '-'
}

function scopeLabel(scope: string) {
  const labels: Record<string, string> = {
    all: '全部数据',
    tenant: '全租户',
    company: '公司',
    dept: '部门',
    self: '个人'
  }
  return labels[scope] ?? (scope || '-')
}

function optionsFailureMessage(reason: unknown) {
  if (reason instanceof ApiError && reason.status === 403) {
    return '无法加载仓库/物料选项：缺少主数据读取权限（masterdata.warehouse.read / masterdata.material.read）。'
  }
  return reason instanceof Error ? reason.message : '加载仓库或物料选项失败'
}

async function loadOptions() {
  if (optionsRequested) return
  optionsRequested = true
  optionsLoading.value = true
  optionsError.value = ''
  try {
    const [warehouseResult, materialResult] = await Promise.allSettled([
      masterDataApi.warehouses.list({ page_size: 200 }),
      masterDataApi.materials.list({ page_size: 200 })
    ])
    if (warehouseResult.status === 'fulfilled') {
      warehouses.value = warehouseResult.value.items
    }
    if (materialResult.status === 'fulfilled') {
      materials.value = materialResult.value.items
    }
    if (warehouseResult.status === 'rejected' || materialResult.status === 'rejected') {
      const reason =
        warehouseResult.status === 'rejected'
          ? warehouseResult.reason
          : materialResult.status === 'rejected'
            ? materialResult.reason
            : null
      optionsRequested = false
      optionsError.value = optionsFailureMessage(reason)
    }
  } catch (error) {
    optionsRequested = false
    optionsError.value = optionsFailureMessage(error)
  } finally {
    optionsLoading.value = false
  }
}

function retryOptions() {
  optionsRequested = false
  optionsError.value = ''
  loadOptions()
}

async function loadValuation() {
  const request = ++valuationRequest
  valuationLoading.value = true
  valuationError.value = ''
  try {
    const result = await inventoryApi.valuation({
      warehouse_id: valuationFilters.warehouse_id || undefined,
      material_id: valuationFilters.material_id || undefined,
      keyword: valuationFilters.keyword || undefined,
      page: valuationPage.value,
      page_size: valuationPageSize.value
    })
    if (request !== valuationRequest) return
    valuationRows.value = result.items
    valuationTotal.value = result.total
    valuationTotalValue.value = result.total_value
    valuationLoaded.value = true
  } catch (error) {
    if (request !== valuationRequest) return
    valuationError.value = error instanceof Error ? error.message : '加载存货估值失败'
  } finally {
    if (request === valuationRequest) {
      valuationLoading.value = false
    }
  }
}

function searchValuation() {
  valuationPage.value = 1
  loadValuation()
}

function resetValuation() {
  valuationFilters.warehouse_id = ''
  valuationFilters.material_id = ''
  valuationFilters.keyword = ''
  valuationPage.value = 1
  loadValuation()
}

function handleValuationSizeChange() {
  valuationPage.value = 1
  loadValuation()
}

async function loadCogs() {
  const request = ++cogsRequest
  cogsLoading.value = true
  cogsError.value = ''
  try {
    const result = await inventoryApi.cogs({
      date_from: cogsDateRange.value?.[0],
      date_to: cogsDateRange.value?.[1],
      warehouse_id: cogsFilters.warehouse_id || undefined,
      material_id: cogsFilters.material_id || undefined,
      keyword: cogsFilters.keyword || undefined,
      page: cogsPage.value,
      page_size: cogsPageSize.value
    })
    if (request !== cogsRequest) return
    cogsRows.value = result.items
    cogsTotal.value = result.total
    cogsTotalCost.value = result.total_cost
    cogsLoaded.value = true
  } catch (error) {
    if (request !== cogsRequest) return
    cogsError.value = error instanceof Error ? error.message : '加载发货 COGS 失败'
  } finally {
    if (request === cogsRequest) {
      cogsLoading.value = false
    }
  }
}

function searchCogs() {
  cogsPage.value = 1
  loadCogs()
}

function resetCogs() {
  cogsDateRange.value = currentMonthRange()
  cogsFilters.warehouse_id = ''
  cogsFilters.material_id = ''
  cogsFilters.keyword = ''
  cogsPage.value = 1
  loadCogs()
}

function handleCogsSizeChange() {
  cogsPage.value = 1
  loadCogs()
}

async function loadReconciliation() {
  const request = ++reconciliationRequest
  reconciliationLoading.value = true
  reconciliationError.value = ''
  try {
    const result = await inventoryApi.reconciliation()
    if (request !== reconciliationRequest) return
    reconciliation.value = result
    reconciliationLoaded.value = true
  } catch (error) {
    if (request !== reconciliationRequest) return
    reconciliation.value = null
    reconciliationError.value = error instanceof Error ? error.message : '加载存货-GL 对账失败'
  } finally {
    if (request === reconciliationRequest) {
      reconciliationLoading.value = false
    }
  }
}

function onTabChange(tab: string | number) {
  const name = String(tab)
  if (name === 'valuation' && !valuationLoaded.value && !valuationLoading.value) {
    loadValuation()
  }
  if (name === 'cogs' && !cogsLoaded.value && !cogsLoading.value) {
    loadCogs()
  }
  if (name === 'reconciliation' && !reconciliationLoaded.value && !reconciliationLoading.value) {
    loadReconciliation()
  }
}

onMounted(() => {
  loadOptions()
  loadValuation()
})
</script>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 16px;
}

.toolbar__range {
  width: 260px;
}

.toolbar__search {
  width: 260px;
}

.toolbar__filter {
  width: 170px;
}

.toolbar__filter-wide {
  width: 230px;
}

.summary {
  display: flex;
  flex-wrap: wrap;
  gap: 24px;
  margin-bottom: 12px;
  color: #475569;
}

.report-alert {
  margin-bottom: 12px;
}

.pagination {
  margin-top: 16px;
  justify-content: flex-end;
}

.reconciliation-body {
  min-height: 140px;
}

.reconciliation-summary {
  margin-bottom: 8px;
}

.reconciliation-note {
  margin-bottom: 16px;
  color: #b45309;
  font-size: 13px;
}
</style>
