<template>
  <div>
    <PageHeader title="库存调拨" description="同组织仓库间调拨库存，按源仓移动平均成本计入目标仓，不生成总账凭证。">
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建调拨</el-button>
    </PageHeader>

    <el-card shadow="never">
      <div class="toolbar">
        <el-date-picker
          v-model="dateRange"
          type="daterange"
          value-format="YYYY-MM-DD"
          start-placeholder="开始日期"
          end-placeholder="结束日期"
          class="toolbar__range"
        />
        <el-input
          v-model="keyword"
          placeholder="搜索编号、原因或仓库"
          clearable
          class="toolbar__search"
          @keyup.enter="search"
        />
        <el-button type="primary" plain :disabled="loading" @click="search">查询</el-button>
        <el-button :disabled="loading" @click="resetSearch">重置</el-button>
      </div>

      <el-alert v-if="listError" type="error" :closable="false" show-icon class="page-alert">
        <span>加载调拨单失败：{{ listError }}</span>
        <el-button link type="primary" :disabled="loading" @click="load">重试</el-button>
      </el-alert>

      <el-table v-if="loading || rows.length > 0" v-loading="loading" :data="rows" border stripe>
        <el-table-column prop="code" label="编号" min-width="170" />
        <el-table-column prop="transfer_date" label="调拨日期" width="120" />
        <el-table-column label="源仓 → 目标仓" min-width="260">
          <template #default="{ row }">{{ row.from_warehouse_name }} → {{ row.to_warehouse_name }}</template>
        </el-table-column>
        <el-table-column prop="line_count" label="行数" width="80" align="right" />
        <el-table-column prop="reason" label="原因" min-width="180" show-overflow-tooltip />
        <el-table-column label="状态" width="100">
          <template #default>
            <el-tag type="success" size="small">已过账</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="创建时间" width="180">
          <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openDetail(row)">详情</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-else description="暂无调拨单" :image-size="80" />

      <el-pagination
        v-if="total > 0"
        v-model:current-page="page"
        v-model:page-size="pageSize"
        class="pagination"
        :total="total"
        :page-sizes="[10, 20, 50]"
        layout="total, sizes, prev, pager, next"
        @current-change="load"
        @size-change="handleSizeChange"
      />
    </el-card>

    <el-drawer v-model="detailVisible" title="调拨单详情" size="960px" @closed="handleDetailClosed">
      <div v-loading="detailLoading" class="detail-body">
        <el-alert v-if="detailError" type="error" :closable="false" show-icon class="page-alert">
          <span>加载调拨单详情失败：{{ detailError }}</span>
          <el-button link type="primary" :disabled="detailLoading" @click="retryDetail">重试</el-button>
        </el-alert>
        <template v-if="detail">
          <el-descriptions :column="3" border>
            <el-descriptions-item label="编号">{{ detail.code }}</el-descriptions-item>
            <el-descriptions-item label="调拨日期">{{ detail.transfer_date }}</el-descriptions-item>
            <el-descriptions-item label="行数">{{ detail.line_count }}</el-descriptions-item>
            <el-descriptions-item label="源仓库">{{ detail.from_warehouse_name }}</el-descriptions-item>
            <el-descriptions-item label="目标仓库">{{ detail.to_warehouse_name }}</el-descriptions-item>
            <el-descriptions-item label="状态">{{ detail.status }}</el-descriptions-item>
            <el-descriptions-item label="创建人ID">{{ detail.created_by || '-' }}</el-descriptions-item>
            <el-descriptions-item label="创建时间" :span="2">{{ formatDateTime(detail.created_at) }}</el-descriptions-item>
            <el-descriptions-item label="原因" :span="3">{{ detail.reason }}</el-descriptions-item>
            <el-descriptions-item label="备注" :span="3">{{ detail.remark || '-' }}</el-descriptions-item>
          </el-descriptions>

          <el-divider content-position="left">调拨明细</el-divider>
          <el-table :data="detail.lines ?? []" border stripe>
            <el-table-column prop="line_no" label="行号" width="70" />
            <el-table-column label="物料" min-width="200">
              <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
            </el-table-column>
            <el-table-column label="数量" width="120" align="right">
              <template #default="{ row }">{{ formatQty(row.quantity) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.transaction', 'unit_cost')"
              label="单位成本"
              width="130"
              align="right"
            >
              <template #default="{ row }">{{ formatQty(row.unit_cost) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.transaction', 'amount')"
              label="金额"
              width="140"
              align="right"
            >
              <template #default="{ row }">{{ formatMoney(row.amount) }}</template>
            </el-table-column>
            <el-table-column prop="remark" label="备注" min-width="140" show-overflow-tooltip />
          </el-table>
        </template>
        <el-empty v-else-if="!detailLoading && !detailError" description="暂无调拨单详情" :image-size="80" />
      </div>
    </el-drawer>

    <el-dialog
      v-model="createVisible"
      title="新建调拨"
      width="1080px"
      :show-close="!saving"
      :close-on-click-modal="false"
      :close-on-press-escape="false"
      :before-close="handleCreateBeforeClose"
    >
      <el-alert v-if="optionsError" type="warning" :closable="false" show-icon class="dialog-alert">
        <span>{{ optionsError }}</span>
        <el-button link type="primary" :disabled="optionsLoading || saving" @click="retryOptions">重试加载主数据</el-button>
      </el-alert>

      <el-form :model="form" label-width="90px" :disabled="saving">
        <el-row :gutter="12">
          <el-col :span="8">
            <el-form-item label="调拨日期" required>
              <el-date-picker
                v-model="form.transfer_date"
                type="date"
                value-format="YYYY-MM-DD"
                :disabled-date="isFutureDate"
                :disabled="saving"
                style="width: 100%"
              />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="源仓库" required>
              <el-select
                v-model="form.from_warehouse_id"
                filterable
                placeholder="选择源仓库"
                :disabled="saving"
                style="width: 100%"
                @change="refreshAllLineAvailability"
              >
                <el-option v-for="item in warehouses" :key="item.id" :label="`${item.name} (${item.code})`" :value="item.id" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="目标仓库" required>
              <el-select v-model="form.to_warehouse_id" filterable placeholder="选择目标仓库" :disabled="saving" style="width: 100%">
                <el-option v-for="item in warehouses" :key="item.id" :label="`${item.name} (${item.code})`" :value="item.id" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="12">
          <el-col :span="16">
            <el-form-item label="原因" required>
              <el-input v-model="form.reason" maxlength="500" show-word-limit placeholder="填写调拨原因" :disabled="saving" />
            </el-form-item>
          </el-col>
          <el-col :span="8">
            <el-form-item label="备注">
              <el-input v-model="form.remark" maxlength="500" placeholder="可选备注" :disabled="saving" />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>

      <div class="lines-header">
        <span>调拨明细</span>
        <el-button type="primary" plain size="small" :disabled="saving || form.lines.length >= 100" @click="addLine">添加行</el-button>
      </div>
      <el-table :data="form.lines" border>
        <el-table-column label="物料" min-width="240">
          <template #default="{ row }">
            <el-select
              v-model="row.material_id"
              filterable
              placeholder="选择物料"
              :disabled="saving"
              style="width: 100%"
              @change="refreshLineAvailable(row)"
            >
              <el-option v-for="item in materials" :key="item.id" :label="`${item.code} ${item.name}`" :value="item.id" />
            </el-select>
          </template>
        </el-table-column>
        <el-table-column label="源仓可用量" width="150" align="right">
          <template #default="{ row }">
            <span v-if="row.loading">加载中...</span>
            <span v-else>{{ row.available === '' ? '-' : formatQty(row.available) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="调拨数量" width="160">
          <template #default="{ row }">
            <el-input v-model="row.quantity" placeholder="例如 2.5" :disabled="saving" />
          </template>
        </el-table-column>
        <el-table-column label="备注" min-width="160">
          <template #default="{ row }">
            <el-input v-model="row.remark" :disabled="saving" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="80">
          <template #default="{ $index }">
            <el-button link type="danger" :disabled="saving || form.lines.length <= 1" @click="removeLine($index)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>

      <template #footer>
        <el-button :disabled="saving" @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submitCreate">提交调拨</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  ApiError,
  inventoryApi,
  masterDataApi,
  type InventoryTransfer,
  type Material,
  type Warehouse
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'
import { newIdempotencyKey, shouldRetainIdempotencyKey } from '@/utils/idempotency'

interface TransferLineForm {
  key: number
  material_id: string
  quantity: string
  remark: string
  available: string
  loading: boolean
  availableRequest: number
}

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('inventory.transfer.write'))

const rows = ref<InventoryTransfer[]>([])
const loading = ref(false)
const listError = ref('')
const keyword = ref('')
const dateRange = ref<[string, string] | null>(null)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
let listRequest = 0

const detailVisible = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const detail = ref<InventoryTransfer | null>(null)
const detailTargetID = ref('')
let detailRequest = 0

const createVisible = ref(false)
const saving = ref(false)
const createIdempotencyKey = ref('')
const form = reactive({
  transfer_date: today(),
  from_warehouse_id: '',
  to_warehouse_id: '',
  reason: '',
  remark: '',
  lines: [] as TransferLineForm[]
})

const warehouses = ref<Warehouse[]>([])
const materials = ref<Material[]>([])
const optionsLoading = ref(false)
const optionsLoaded = ref(false)
const optionsError = ref('')
let lineSequence = 0

function today() {
  return new Date().toISOString().slice(0, 10)
}

function isFutureDate(date: Date) {
  const value = `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
  return value > today()
}

function formatMoney(value: string | number | null | undefined) {
  if (value === null || value === undefined || value === '') return '-'
  if (value === '***') return value
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed.toFixed(4) : '-'
}

function formatQty(value: string | number | null | undefined) {
  if (value === null || value === undefined || value === '') return '-'
  if (value === '***') return value
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed.toFixed(6) : '-'
}

function formatDateTime(value: string | null | undefined) {
  return value ? new Date(value).toLocaleString() : '-'
}

async function load() {
  const request = ++listRequest
  loading.value = true
  listError.value = ''
  try {
    const result = await inventoryApi.transfers({
      date_from: dateRange.value?.[0],
      date_to: dateRange.value?.[1],
      keyword: keyword.value,
      page: page.value,
      page_size: pageSize.value
    })
    if (request !== listRequest) return
    rows.value = result.items
    total.value = result.total
  } catch (error) {
    if (request !== listRequest) return
    listError.value = error instanceof Error ? error.message : '加载调拨单失败'
  } finally {
    if (request === listRequest) loading.value = false
  }
}

function search() {
  page.value = 1
  load()
}

function resetSearch() {
  dateRange.value = null
  keyword.value = ''
  page.value = 1
  load()
}

function handleSizeChange() {
  page.value = 1
  load()
}

async function loadDetail(id: string) {
  if (!id) return
  const request = ++detailRequest
  detailLoading.value = true
  detailError.value = ''
  try {
    const result = await inventoryApi.transfer(id)
    if (request !== detailRequest) return
    detail.value = result
  } catch (error) {
    if (request !== detailRequest) return
    detail.value = null
    detailError.value = error instanceof Error ? error.message : '加载调拨单详情失败'
  } finally {
    if (request === detailRequest) detailLoading.value = false
  }
}

function openDetail(row: InventoryTransfer) {
  detailTargetID.value = row.id
  detailVisible.value = true
  detail.value = null
  loadDetail(row.id)
}

function retryDetail() {
  if (detailTargetID.value) loadDetail(detailTargetID.value)
}

function handleDetailClosed() {
  detailRequest += 1
  detailLoading.value = false
  detail.value = null
  detailError.value = ''
  detailTargetID.value = ''
}

function createLine(): TransferLineForm {
  lineSequence += 1
  return { key: lineSequence, material_id: '', quantity: '', remark: '', available: '', loading: false, availableRequest: 0 }
}

function resetForm() {
  form.transfer_date = today()
  form.from_warehouse_id = ''
  form.to_warehouse_id = ''
  form.reason = ''
  form.remark = ''
  form.lines = [createLine()]
}

function openCreate() {
  createIdempotencyKey.value = newIdempotencyKey()
  resetForm()
  createVisible.value = true
  loadOptions()
}

function handleCreateBeforeClose(done: () => void) {
  if (saving.value) return
  done()
}

function addLine() {
  if (form.lines.length >= 100) {
    ElMessage.warning('最多添加 100 行调拨明细')
    return
  }
  form.lines.push(createLine())
}

function removeLine(index: number) {
  if (form.lines.length <= 1) return
  form.lines.splice(index, 1)
}

async function refreshLineAvailable(line: TransferLineForm) {
  const requestId = line.availableRequest + 1
  line.availableRequest = requestId
  const warehouseID = form.from_warehouse_id
  const materialID = line.material_id
  line.available = ''
  if (!warehouseID || !materialID) {
    line.loading = false
    return
  }
  line.loading = true
  try {
    const result = await inventoryApi.balances({
      warehouse_id: warehouseID,
      material_id: materialID,
      page_size: 1
    })
    if (line.availableRequest !== requestId || form.from_warehouse_id !== warehouseID || line.material_id !== materialID) {
      return
    }
    line.available = result.items[0]?.available ?? '0'
  } catch {
    if (line.availableRequest === requestId) {
      line.available = ''
    }
  } finally {
    if (line.availableRequest === requestId) {
      line.loading = false
    }
  }
}

function refreshAllLineAvailability() {
  for (const line of form.lines) {
    void refreshLineAvailable(line)
  }
}

function optionsFailureMessage(reason: unknown) {
  if (reason instanceof ApiError && reason.status === 403) {
    return '加载仓库或物料失败：缺少主数据读取权限（masterdata.warehouse.read / masterdata.material.read）。'
  }
  return reason instanceof Error ? reason.message : '加载仓库或物料选项失败'
}

async function loadOptions() {
  if (optionsLoaded.value || optionsLoading.value) return
  optionsLoading.value = true
  optionsError.value = ''
  try {
    const [warehouseResult, materialResult] = await Promise.allSettled([
      masterDataApi.warehouses.list({ page_size: 200 }),
      masterDataApi.materials.list({ page_size: 200 })
    ])
    if (warehouseResult.status === 'fulfilled') warehouses.value = warehouseResult.value.items
    if (materialResult.status === 'fulfilled') materials.value = materialResult.value.items
    const failed = warehouseResult.status === 'rejected' || materialResult.status === 'rejected'
    if (failed) {
      const reason =
        warehouseResult.status === 'rejected'
          ? warehouseResult.reason
          : materialResult.status === 'rejected'
            ? materialResult.reason
            : null
      optionsLoaded.value = false
      optionsError.value = optionsFailureMessage(reason)
    } else {
      optionsLoaded.value = true
    }
  } finally {
    optionsLoading.value = false
  }
}

function retryOptions() {
  optionsLoaded.value = false
  loadOptions()
}

async function submitCreate() {
  if (saving.value) return
  if (!form.transfer_date) {
    ElMessage.warning('请选择调拨日期')
    return
  }
  if (!form.from_warehouse_id || !form.to_warehouse_id) {
    ElMessage.warning('请选择源仓库和目标仓库')
    return
  }
  if (form.from_warehouse_id === form.to_warehouse_id) {
    ElMessage.warning('源仓库和目标仓库不能相同')
    return
  }
  if (!form.reason.trim()) {
    ElMessage.warning('请填写调拨原因')
    return
  }
  if (form.lines.length === 0 || form.lines.length > 100) {
    ElMessage.warning('调拨明细需为 1 到 100 行')
    return
  }
  const seen = new Set<string>()
  const lines = []
  for (const line of form.lines) {
    if (!line.material_id) {
      ElMessage.warning('请选择调拨物料')
      return
    }
    if (seen.has(line.material_id)) {
      ElMessage.warning('同一物料只能出现一次')
      return
    }
    seen.add(line.material_id)
    const quantityText = line.quantity.trim()
    const quantity = Number(quantityText)
    if (!quantityText || !Number.isFinite(quantity) || quantity <= 0 || !/^\d+(\.\d{1,6})?$/.test(quantityText)) {
      ElMessage.warning('调拨数量必须大于 0 且最多 6 位小数')
      return
    }
    if (line.available !== '' && quantity > Number(line.available)) {
      ElMessage.warning(`物料可用量不足（可用 ${formatQty(line.available)}）`)
      return
    }
    lines.push({ material_id: line.material_id, quantity: line.quantity.trim(), remark: line.remark.trim() })
  }

  try {
    await ElMessageBox.confirm('调拨提交后立即过账并更新库存，确认继续？', '确认调拨', { type: 'warning' })
  } catch {
    return
  }

  saving.value = true
  try {
    const key = createIdempotencyKey.value
    await inventoryApi.createTransfer(
      {
        transfer_date: form.transfer_date,
        from_warehouse_id: form.from_warehouse_id,
        to_warehouse_id: form.to_warehouse_id,
        reason: form.reason.trim(),
        remark: form.remark.trim(),
        lines
      },
      key
    )
    if (createIdempotencyKey.value === key) createIdempotencyKey.value = ''
    ElMessage.success('调拨成功')
    createVisible.value = false
    await load()
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) createIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '提交调拨失败')
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.toolbar {
  display: flex;
  gap: 8px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.toolbar__search {
  width: 260px;
}

.toolbar__range {
  width: 260px;
}

.pagination {
  margin-top: 16px;
  justify-content: flex-end;
}

.page-alert {
  margin-bottom: 12px;
}

.dialog-alert {
  margin-bottom: 12px;
}

.detail-body {
  min-height: 180px;
}

.lines-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: 12px 0 8px;
  font-weight: 600;
}
</style>
