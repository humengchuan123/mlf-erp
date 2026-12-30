<template>
  <div>
    <PageHeader
      title="批次与追溯"
      description="查看批次库存、序列号状态，并按批次或序列号追溯采购收货、销售发货与退货时间线。"
    />

    <el-card shadow="never">
      <el-tabs v-model="activeTab">
        <el-tab-pane label="批次库存" name="batches">
          <div class="toolbar">
            <el-select v-model="batchFilters.material_id" filterable clearable placeholder="物料" class="toolbar__select">
              <el-option
                v-for="material in materials"
                :key="material.id"
                :label="`${material.name}（${material.code}）`"
                :value="material.id"
              />
            </el-select>
            <el-select v-model="batchFilters.warehouse_id" filterable clearable placeholder="仓库" class="toolbar__select">
              <el-option
                v-for="warehouse in warehouses"
                :key="warehouse.id"
                :label="`${warehouse.name}（${warehouse.code}）`"
                :value="warehouse.id"
              />
            </el-select>
            <el-input
              v-model="batchFilters.keyword"
              placeholder="批次号、物料编码/名称、仓库"
              clearable
              class="toolbar__search"
              @keyup.enter="searchBatches"
            />
            <el-select v-model="batchFilters.expired" clearable placeholder="是否过期" class="toolbar__small">
              <el-option label="已过期" value="true" />
              <el-option label="未过期" value="false" />
            </el-select>
            <el-date-picker
              v-model="batchFilters.expiry_before"
              type="date"
              value-format="YYYY-MM-DD"
              placeholder="到期日不晚于"
              class="toolbar__date"
            />
            <el-button type="primary" plain @click="searchBatches">查询</el-button>
            <el-button @click="resetBatchFilters">重置</el-button>
          </div>

          <el-table v-loading="batchLoading" :data="batches" border stripe>
            <el-table-column prop="batch_no" label="批次号" min-width="140" />
            <el-table-column prop="material_code" label="物料编码" min-width="120" />
            <el-table-column prop="material_name" label="物料" min-width="160" />
            <el-table-column prop="warehouse_name" label="仓库" min-width="140" />
            <el-table-column prop="on_hand" label="在手数量" width="120" align="right" />
            <el-table-column prop="production_date" label="生产日期" width="120">
              <template #default="{ row }">{{ row.production_date ?? '-' }}</template>
            </el-table-column>
            <el-table-column prop="expiry_date" label="到期日" width="140">
              <template #default="{ row }">
                <span>{{ row.expiry_date ?? '-' }}</span>
                <el-tag v-if="row.expired" type="danger" size="small" class="status-tag">已过期</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="status" label="状态" width="90">
              <template #default="{ row }">{{ row.status === 'active' ? '启用' : row.status }}</template>
            </el-table-column>
            <el-table-column prop="updated_at" label="更新时间" min-width="170">
              <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="100" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" @click="traceBatch(row)">追溯</el-button>
              </template>
            </el-table-column>
          </el-table>

          <el-pagination
            v-model:current-page="batchPage"
            v-model:page-size="batchPageSize"
            class="pagination"
            :total="batchTotal"
            :page-sizes="[10, 20, 50]"
            layout="total, sizes, prev, pager, next"
            @current-change="loadBatches"
            @size-change="handleBatchSizeChange"
          />
        </el-tab-pane>

        <el-tab-pane label="序列号" name="serials">
          <div class="toolbar">
            <el-select v-model="serialFilters.material_id" filterable clearable placeholder="物料" class="toolbar__select">
              <el-option
                v-for="material in materials"
                :key="material.id"
                :label="`${material.name}（${material.code}）`"
                :value="material.id"
              />
            </el-select>
            <el-select v-model="serialFilters.warehouse_id" filterable clearable placeholder="仓库" class="toolbar__select">
              <el-option
                v-for="warehouse in warehouses"
                :key="warehouse.id"
                :label="`${warehouse.name}（${warehouse.code}）`"
                :value="warehouse.id"
              />
            </el-select>
            <el-select v-model="serialFilters.status" clearable placeholder="状态" class="toolbar__small">
              <el-option label="在库" value="in_stock" />
              <el-option label="已出库" value="shipped" />
              <el-option label="已退供应商" value="returned_to_supplier" />
            </el-select>
            <el-input
              v-model="serialFilters.keyword"
              placeholder="序列号、物料编码/名称、批次号"
              clearable
              class="toolbar__search"
              @keyup.enter="searchSerials"
            />
            <el-button type="primary" plain @click="searchSerials">查询</el-button>
            <el-button @click="resetSerialFilters">重置</el-button>
          </div>

          <el-table v-loading="serialLoading" :data="serials" border stripe>
            <el-table-column prop="serial_no" label="序列号" min-width="160" />
            <el-table-column prop="material_code" label="物料编码" min-width="120" />
            <el-table-column prop="material_name" label="物料" min-width="160" />
            <el-table-column prop="batch_no" label="批次号" min-width="130">
              <template #default="{ row }">{{ row.batch_no ?? '-' }}</template>
            </el-table-column>
            <el-table-column prop="status" label="状态" width="110">
              <template #default="{ row }">
                <el-tag :type="serialStatusTagType(row.status)" size="small">
                  {{ serialStatusLabel(row.status) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="warehouse_name" label="所在仓库" min-width="140">
              <template #default="{ row }">{{ row.warehouse_name || '-' }}</template>
            </el-table-column>
            <el-table-column prop="updated_at" label="更新时间" min-width="170">
              <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="100" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" @click="traceSerial(row)">追溯</el-button>
              </template>
            </el-table-column>
          </el-table>

          <el-pagination
            v-model:current-page="serialPage"
            v-model:page-size="serialPageSize"
            class="pagination"
            :total="serialTotal"
            :page-sizes="[10, 20, 50]"
            layout="total, sizes, prev, pager, next"
            @current-change="loadSerials"
            @size-change="handleSerialSizeChange"
          />
        </el-tab-pane>

        <el-tab-pane label="追溯查询" name="trace">
          <div class="toolbar">
            <el-radio-group v-model="traceMode">
              <el-radio-button label="batch">按批次</el-radio-button>
              <el-radio-button label="serial">按序列号</el-radio-button>
            </el-radio-group>
            <el-input
              v-if="traceMode === 'batch'"
              v-model="traceBatchID"
              placeholder="批次 ID（可从批次库存列表点击追溯）"
              clearable
              class="toolbar__search"
              @keyup.enter="loadTrace"
            />
            <template v-else>
              <el-select
                v-model="traceMaterialID"
                filterable
                clearable
                placeholder="物料（消歧，可选）"
                class="toolbar__select"
              >
                <el-option
                  v-for="material in materials"
                  :key="material.id"
                  :label="`${material.name}（${material.code}）`"
                  :value="material.id"
                />
              </el-select>
              <el-input
                v-model="traceSerialNo"
                placeholder="序列号"
                clearable
                class="toolbar__search"
                @keyup.enter="loadTrace"
              />
            </template>
            <el-button type="primary" :loading="traceLoading" @click="loadTrace">查询追溯</el-button>
          </div>

          <template v-if="traceResult">
            <el-descriptions v-if="traceResult.batch" title="批次信息" :column="3" border class="trace-summary">
              <el-descriptions-item label="批次号">{{ traceResult.batch.batch_no }}</el-descriptions-item>
              <el-descriptions-item label="物料">{{ traceResult.batch.material_name }}（{{ traceResult.batch.material_code }}）</el-descriptions-item>
              <el-descriptions-item label="状态">{{ traceResult.batch.status }}</el-descriptions-item>
              <el-descriptions-item label="生产日期">{{ traceResult.batch.production_date ?? '-' }}</el-descriptions-item>
              <el-descriptions-item label="到期日">{{ traceResult.batch.expiry_date ?? '-' }}</el-descriptions-item>
              <el-descriptions-item label="批次 ID">{{ traceResult.batch.batch_id }}</el-descriptions-item>
            </el-descriptions>

            <el-descriptions v-if="traceResult.serial" title="序列号信息" :column="3" border class="trace-summary">
              <el-descriptions-item label="序列号">{{ traceResult.serial.serial_no }}</el-descriptions-item>
              <el-descriptions-item label="物料">{{ traceResult.serial.material_name }}（{{ traceResult.serial.material_code }}）</el-descriptions-item>
              <el-descriptions-item label="状态">{{ serialStatusLabel(traceResult.serial.status) }}</el-descriptions-item>
              <el-descriptions-item label="批次号">{{ traceResult.serial.batch_no ?? '-' }}</el-descriptions-item>
              <el-descriptions-item label="所在仓库">{{ traceResult.serial.warehouse_name || '-' }}</el-descriptions-item>
              <el-descriptions-item label="更新时间">{{ formatDateTime(traceResult.serial.updated_at) }}</el-descriptions-item>
            </el-descriptions>

            <el-table :data="traceResult.movements" border stripe>
              <el-table-column prop="occurred_at" label="时间" min-width="170">
                <template #default="{ row }">{{ formatDateTime(row.occurred_at) }}</template>
              </el-table-column>
              <el-table-column prop="event_type" label="事件" width="120">
                <template #default="{ row }">{{ eventTypeLabel(row.event_type) }}</template>
              </el-table-column>
              <el-table-column prop="direction" label="方向" width="80">
                <template #default="{ row }">
                  <el-tag :type="row.direction === 'in' ? 'success' : 'warning'" size="small">
                    {{ row.direction === 'in' ? '入库' : '出库' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="warehouse_name" label="仓库" min-width="130" />
              <el-table-column prop="quantity" label="数量" width="110" align="right" />
              <el-table-column prop="batch_no" label="批次号" min-width="120">
                <template #default="{ row }">{{ row.batch_no ?? '-' }}</template>
              </el-table-column>
              <el-table-column prop="expiry_date" label="到期日" width="110">
                <template #default="{ row }">{{ row.expiry_date ?? '-' }}</template>
              </el-table-column>
              <el-table-column prop="serial_no" label="序列号" min-width="140">
                <template #default="{ row }">{{ row.serial_no || '-' }}</template>
              </el-table-column>
              <el-table-column prop="biz_code" label="业务单号" min-width="150" />
              <el-table-column prop="biz_date" label="业务日期" width="110" />
            </el-table>
          </template>
          <el-empty v-else description="输入批次 ID 或序列号后查询追溯时间线" />
        </el-tab-pane>
      </el-tabs>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  inventoryApi,
  masterDataApi,
  type InventoryBatchBalance,
  type InventorySerial,
  type InventoryTraceability,
  type Material,
  type Warehouse
} from '@mlf-erp/sdk'

const activeTab = ref('batches')
const materials = ref<Material[]>([])
const warehouses = ref<Warehouse[]>([])

const batches = ref<InventoryBatchBalance[]>([])
const batchLoading = ref(false)
const batchPage = ref(1)
const batchPageSize = ref(20)
const batchTotal = ref(0)
const batchFilters = reactive({
  material_id: '',
  warehouse_id: '',
  keyword: '',
  expired: '',
  expiry_before: ''
})

const serials = ref<InventorySerial[]>([])
const serialLoading = ref(false)
const serialPage = ref(1)
const serialPageSize = ref(20)
const serialTotal = ref(0)
const serialFilters = reactive({
  material_id: '',
  warehouse_id: '',
  status: '',
  keyword: ''
})

const traceMode = ref<'batch' | 'serial'>('batch')
const traceBatchID = ref('')
const traceSerialNo = ref('')
const traceMaterialID = ref('')
const traceLoading = ref(false)
const traceResult = ref<InventoryTraceability | null>(null)

async function loadOptions() {
  try {
    const [materialResult, warehouseResult] = await Promise.all([
      masterDataApi.materials.list({ page_size: 200 }),
      masterDataApi.warehouses.list({ page_size: 200 })
    ])
    materials.value = materialResult.items.filter((item) => item.status === 'active')
    warehouses.value = warehouseResult.items.filter((item) => item.status === 'active')
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载物料或仓库失败')
  }
}

async function loadBatches() {
  batchLoading.value = true
  try {
    const result = await inventoryApi.batches({
      material_id: batchFilters.material_id || undefined,
      warehouse_id: batchFilters.warehouse_id || undefined,
      keyword: batchFilters.keyword || undefined,
      expired: batchFilters.expired === '' ? undefined : batchFilters.expired === 'true',
      expiry_before: batchFilters.expiry_before || undefined,
      page: batchPage.value,
      page_size: batchPageSize.value
    })
    batches.value = result.items
    batchTotal.value = result.total
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载批次库存失败')
  } finally {
    batchLoading.value = false
  }
}

function searchBatches() {
  batchPage.value = 1
  loadBatches()
}

function resetBatchFilters() {
  batchFilters.material_id = ''
  batchFilters.warehouse_id = ''
  batchFilters.keyword = ''
  batchFilters.expired = ''
  batchFilters.expiry_before = ''
  batchPage.value = 1
  loadBatches()
}

function handleBatchSizeChange() {
  batchPage.value = 1
  loadBatches()
}

async function loadSerials() {
  serialLoading.value = true
  try {
    const result = await inventoryApi.serials({
      material_id: serialFilters.material_id || undefined,
      warehouse_id: serialFilters.warehouse_id || undefined,
      status: serialFilters.status || undefined,
      keyword: serialFilters.keyword || undefined,
      page: serialPage.value,
      page_size: serialPageSize.value
    })
    serials.value = result.items
    serialTotal.value = result.total
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载序列号失败')
  } finally {
    serialLoading.value = false
  }
}

function searchSerials() {
  serialPage.value = 1
  loadSerials()
}

function resetSerialFilters() {
  serialFilters.material_id = ''
  serialFilters.warehouse_id = ''
  serialFilters.status = ''
  serialFilters.keyword = ''
  serialPage.value = 1
  loadSerials()
}

function handleSerialSizeChange() {
  serialPage.value = 1
  loadSerials()
}

function traceBatch(row: InventoryBatchBalance) {
  traceMode.value = 'batch'
  traceBatchID.value = row.batch_id
  traceMaterialID.value = ''
  activeTab.value = 'trace'
  loadTrace()
}

function traceSerial(row: InventorySerial) {
  traceMode.value = 'serial'
  traceSerialNo.value = row.serial_no
  traceMaterialID.value = row.material_id
  activeTab.value = 'trace'
  loadTrace()
}

async function loadTrace() {
  const batchID = traceBatchID.value.trim()
  const serialNo = traceSerialNo.value.trim()
  if (traceMode.value === 'batch' && !batchID) {
    ElMessage.warning('请输入或选择批次 ID')
    return
  }
  if (traceMode.value === 'serial' && !serialNo) {
    ElMessage.warning('请输入序列号')
    return
  }
  traceLoading.value = true
  try {
    traceResult.value = await inventoryApi.traceability(
      traceMode.value === 'batch'
        ? { batch_id: batchID }
        : { serial_no: serialNo, material_id: traceMaterialID.value || undefined }
    )
  } catch (error) {
    traceResult.value = null
    ElMessage.error(error instanceof Error ? error.message : '查询追溯失败')
  } finally {
    traceLoading.value = false
  }
}

function formatDateTime(value: string) {
  return value ? new Date(value).toLocaleString() : '-'
}

function serialStatusLabel(status: string) {
  const labels: Record<string, string> = {
    in_stock: '在库',
    shipped: '已出库',
    returned_to_supplier: '已退供应商'
  }
  return labels[status] ?? status
}

function serialStatusTagType(status: string) {
  if (status === 'in_stock') return 'success'
  if (status === 'shipped') return 'warning'
  return 'info'
}

function eventTypeLabel(value: string) {
  const labels: Record<string, string> = {
    purchase_receipt: '采购收货',
    sales_shipment: '销售发货',
    sales_return: '销售退货',
    purchase_return: '采购退货'
  }
  return labels[value] ?? value
}

onMounted(async () => {
  await loadOptions()
  await Promise.all([loadBatches(), loadSerials()])
})
</script>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 16px;
}

.toolbar__search {
  width: 260px;
}

.toolbar__select {
  width: 180px;
}

.toolbar__small {
  width: 120px;
}

.toolbar__date {
  width: 170px;
}

.pagination {
  margin-top: 16px;
  justify-content: flex-end;
}

.status-tag {
  margin-left: 6px;
}

.trace-summary {
  margin-bottom: 16px;
}
</style>
