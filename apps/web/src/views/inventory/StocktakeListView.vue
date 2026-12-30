<template>
  <div>
    <PageHeader title="库存盘点" description="创建盘点单会冻结仓库库存写操作；提交盘点按实盘数量调整库存并生成盘盈盘亏凭证。">
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建盘点</el-button>
    </PageHeader>

    <el-card shadow="never">
      <div class="toolbar">
        <el-select v-model="warehouseFilter" clearable filterable placeholder="全部仓库" class="toolbar__select">
          <el-option v-for="item in warehouses" :key="item.id" :label="`${item.name} (${item.code})`" :value="item.id" />
        </el-select>
        <el-select v-model="statusFilter" clearable placeholder="全部状态" class="toolbar__select">
          <el-option label="盘点中" value="counting" />
          <el-option label="已提交" value="posted" />
          <el-option label="已取消" value="cancelled" />
        </el-select>
        <el-input
          v-model="keyword"
          placeholder="搜索编号、备注或仓库"
          clearable
          class="toolbar__search"
          @keyup.enter="search"
        />
        <el-button type="primary" plain :disabled="loading" @click="search">查询</el-button>
        <el-button :disabled="loading" @click="resetSearch">重置</el-button>
      </div>

      <el-alert v-if="listError" type="error" :closable="false" show-icon class="page-alert">
        <span>加载盘点单失败：{{ listError }}</span>
        <el-button link type="primary" :disabled="loading" @click="load">重试</el-button>
      </el-alert>

      <el-table v-if="loading || rows.length > 0" v-loading="loading" :data="rows" border stripe>
        <el-table-column prop="code" label="编号" min-width="170" />
        <el-table-column prop="warehouse_name" label="仓库" min-width="170" />
        <el-table-column prop="stocktake_date" label="盘点日期" width="120" />
        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <el-tag :type="statusType(row.status)" size="small">{{ statusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column
          v-if="authStore.canReadField('inventory.transaction', 'amount')"
          label="盘盈金额"
          width="130"
          align="right"
        >
          <template #default="{ row }">{{ formatMoney(row.gain_amount) }}</template>
        </el-table-column>
        <el-table-column
          v-if="authStore.canReadField('inventory.transaction', 'amount')"
          label="盘亏金额"
          width="130"
          align="right"
        >
          <template #default="{ row }">{{ formatMoney(row.loss_amount) }}</template>
        </el-table-column>
        <el-table-column label="凭证号" min-width="150">
          <template #default="{ row }">{{ row.voucher_code || '-' }}</template>
        </el-table-column>
        <el-table-column prop="line_count" label="行数" width="80" align="right" />
        <el-table-column label="创建时间" width="180">
          <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openDetail(row)">详情</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-else description="暂无盘点单" :image-size="80" />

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

    <el-drawer v-model="detailVisible" title="盘点单详情" size="1080px" @closed="handleDetailClosed">
      <div v-loading="detailLoading" class="detail-body">
        <el-alert v-if="detailError" type="error" :closable="false" show-icon class="page-alert">
          <span>加载盘点单详情失败：{{ detailError }}</span>
          <el-button link type="primary" :disabled="detailLoading" @click="retryDetail">重试</el-button>
        </el-alert>
        <template v-if="detail">
          <div v-if="detail.status === 'counting'" class="detail-actions">
            <el-alert type="warning" :closable="false" show-icon class="detail-alert">
              <span>盘点进行中：该仓库的库存写操作已冻结。录入实盘数量后提交盘点，或取消盘点释放冻结。</span>
            </el-alert>
            <div v-if="canWrite" class="detail-buttons">
              <el-button type="primary" :loading="posting" :disabled="cancelling" @click="submitPost">提交盘点</el-button>
              <el-button type="danger" plain :loading="cancelling" :disabled="posting" @click="submitCancel">取消盘点</el-button>
            </div>
          </div>

          <el-descriptions :column="3" border>
            <el-descriptions-item label="编号">{{ detail.code }}</el-descriptions-item>
            <el-descriptions-item label="仓库">{{ detail.warehouse_name }}</el-descriptions-item>
            <el-descriptions-item label="盘点日期">{{ detail.stocktake_date }}</el-descriptions-item>
            <el-descriptions-item label="状态">
              <el-tag :type="statusType(detail.status)" size="small">{{ statusLabel(detail.status) }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item
              v-if="authStore.canReadField('inventory.transaction', 'amount')"
              label="盘盈金额"
            >
              {{ formatMoney(detail.gain_amount) }}
            </el-descriptions-item>
            <el-descriptions-item
              v-if="authStore.canReadField('inventory.transaction', 'amount')"
              label="盘亏金额"
            >
              {{ formatMoney(detail.loss_amount) }}
            </el-descriptions-item>
            <el-descriptions-item label="凭证号">{{ detail.voucher_code || '-' }}</el-descriptions-item>
            <el-descriptions-item label="行数">{{ detail.line_count }}</el-descriptions-item>
            <el-descriptions-item label="创建时间">{{ formatDateTime(detail.created_at) }}</el-descriptions-item>
            <el-descriptions-item label="提交人ID">{{ detail.posted_by || '-' }}</el-descriptions-item>
            <el-descriptions-item label="提交时间">{{ formatDateTime(detail.posted_at) }}</el-descriptions-item>
            <el-descriptions-item label="取消时间">{{ formatDateTime(detail.cancelled_at) }}</el-descriptions-item>
            <el-descriptions-item label="备注" :span="3">{{ detail.remark || '-' }}</el-descriptions-item>
          </el-descriptions>

          <el-divider content-position="left">盘点明细</el-divider>
          <el-table :data="detail.lines ?? []" border stripe>
            <el-table-column prop="line_no" label="行号" width="70" />
            <el-table-column label="物料" min-width="200">
              <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
            </el-table-column>
            <el-table-column label="账面数量" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.system_qty) }}</template>
            </el-table-column>
            <el-table-column label="实盘数量" width="170">
              <template #default="{ row }">
                <el-input
                  v-if="detail.status === 'counting' && canWrite"
                  v-model="row.counted_qty"
                  :disabled="posting || cancelling"
                  placeholder="实盘数量"
                />
                <span v-else class="detail-number">{{ formatQty(row.counted_qty) }}</span>
              </template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.transaction', 'unit_cost')"
              label="单位成本"
              width="130"
              align="right"
            >
              <template #default="{ row }">{{ formatQty(row.unit_cost) }}</template>
            </el-table-column>
            <el-table-column label="差异数量" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.diff_qty) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.transaction', 'amount')"
              label="差异金额"
              width="140"
              align="right"
            >
              <template #default="{ row }">{{ formatMoney(row.diff_amount) }}</template>
            </el-table-column>
          </el-table>
        </template>
        <el-empty v-else-if="!detailLoading && !detailError" description="暂无盘点单详情" :image-size="80" />
      </div>
    </el-drawer>

    <el-dialog
      v-model="createVisible"
      title="新建盘点"
      width="620px"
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
        <el-form-item label="盘点仓库" required>
          <el-select v-model="form.warehouse_id" filterable placeholder="选择仓库" :disabled="saving" style="width: 100%">
            <el-option v-for="item in warehouses" :key="item.id" :label="`${item.name} (${item.code})`" :value="item.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="盘点日期" required>
          <el-date-picker
            v-model="form.stocktake_date"
            type="date"
            value-format="YYYY-MM-DD"
            :disabled-date="isFutureDate"
            :disabled="saving"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="form.remark" type="textarea" :rows="2" maxlength="500" show-word-limit :disabled="saving" />
        </el-form-item>
      </el-form>
      <el-alert type="info" :closable="false" show-icon>
        创建后该仓库进入盘点冻结状态，请尽快提交或取消盘点。
      </el-alert>
      <template #footer>
        <el-button :disabled="saving" @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submitCreate">创建盘点</el-button>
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
  type InventoryStocktake,
  type Warehouse
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'
import { newIdempotencyKey, shouldRetainIdempotencyKey } from '@/utils/idempotency'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('inventory.stocktake.write'))

const rows = ref<InventoryStocktake[]>([])
const loading = ref(false)
const listError = ref('')
const warehouseFilter = ref('')
const statusFilter = ref('')
const keyword = ref('')
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
let listRequest = 0

const warehouses = ref<Warehouse[]>([])
const optionsLoading = ref(false)
const optionsLoaded = ref(false)
const optionsError = ref('')

const detailVisible = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const detail = ref<InventoryStocktake | null>(null)
const detailTargetID = ref('')
let detailRequest = 0
const posting = ref(false)
const cancelling = ref(false)
const postIdempotencyKey = ref('')
const cancelIdempotencyKey = ref('')

const createVisible = ref(false)
const saving = ref(false)
const createIdempotencyKey = ref('')
const form = reactive({
  warehouse_id: '',
  stocktake_date: today(),
  remark: ''
})

function today() {
  return new Date().toISOString().slice(0, 10)
}

function isFutureDate(date: Date) {
  const value = `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
  return value > today()
}

function statusLabel(status: string) {
  if (status === 'counting') return '盘点中'
  if (status === 'posted') return '已提交'
  if (status === 'cancelled') return '已取消'
  return status
}

function statusType(status: string) {
  if (status === 'counting') return 'warning'
  if (status === 'posted') return 'success'
  return 'info'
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
    const result = await inventoryApi.stocktakes({
      warehouse_id: warehouseFilter.value || undefined,
      status: statusFilter.value || undefined,
      keyword: keyword.value,
      page: page.value,
      page_size: pageSize.value
    })
    if (request !== listRequest) return
    rows.value = result.items
    total.value = result.total
  } catch (error) {
    if (request !== listRequest) return
    listError.value = error instanceof Error ? error.message : '加载盘点单失败'
  } finally {
    if (request === listRequest) loading.value = false
  }
}

function search() {
  page.value = 1
  load()
}

function resetSearch() {
  warehouseFilter.value = ''
  statusFilter.value = ''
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
    const result = await inventoryApi.stocktake(id)
    if (request !== detailRequest) return
    detail.value = result
  } catch (error) {
    if (request !== detailRequest) return
    detail.value = null
    detailError.value = error instanceof Error ? error.message : '加载盘点单详情失败'
  } finally {
    if (request === detailRequest) detailLoading.value = false
  }
}

function openDetail(row: InventoryStocktake) {
  detailTargetID.value = row.id
  detailVisible.value = true
  detail.value = null
  postIdempotencyKey.value = newIdempotencyKey()
  cancelIdempotencyKey.value = newIdempotencyKey()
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

async function submitPost() {
  if (!detail.value || posting.value || cancelling.value) return
  const lines = []
  for (const line of detail.value.lines ?? []) {
    const counted = line.counted_qty.trim()
    const parsed = Number(counted)
    if (!counted || !Number.isFinite(parsed) || parsed < 0) {
      ElMessage.warning(`物料 ${line.material_name} 的实盘数量必须是非负数`)
      return
    }
    lines.push({ material_id: line.material_id, counted_qty: counted })
  }
  try {
    await ElMessageBox.confirm('提交盘点后将调整库存并生成盘盈盘亏凭证，且不可撤销，确认继续？', '提交盘点', {
      type: 'warning',
      confirmButtonText: '确认提交'
    })
  } catch {
    return
  }
  posting.value = true
  try {
    const key = postIdempotencyKey.value
    const result = await inventoryApi.postStocktake(detail.value.id, { lines }, key)
    if (postIdempotencyKey.value === key) postIdempotencyKey.value = newIdempotencyKey()
    detail.value = result
    ElMessage.success(result.voucher_code ? `盘点已提交，凭证号 ${result.voucher_code}` : '盘点已提交，无差异未生成凭证')
    await load()
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) postIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '提交盘点失败')
  } finally {
    posting.value = false
  }
}

async function submitCancel() {
  if (!detail.value || posting.value || cancelling.value) return
  try {
    await ElMessageBox.confirm('取消盘点将释放仓库冻结，且不产生库存或凭证变动，确认继续？', '取消盘点', {
      type: 'warning',
      confirmButtonText: '确认取消盘点'
    })
  } catch {
    return
  }
  cancelling.value = true
  try {
    const key = cancelIdempotencyKey.value
    const result = await inventoryApi.cancelStocktake(detail.value.id, key)
    if (cancelIdempotencyKey.value === key) cancelIdempotencyKey.value = newIdempotencyKey()
    detail.value = result
    ElMessage.success('盘点已取消，仓库冻结已释放')
    await load()
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) cancelIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '取消盘点失败')
  } finally {
    cancelling.value = false
  }
}

function openCreate() {
  createIdempotencyKey.value = newIdempotencyKey()
  form.warehouse_id = ''
  form.stocktake_date = today()
  form.remark = ''
  createVisible.value = true
  loadOptions()
}

function handleCreateBeforeClose(done: () => void) {
  if (saving.value) return
  done()
}

function optionsFailureMessage(reason: unknown) {
  if (reason instanceof ApiError && reason.status === 403) {
    return '加载仓库失败：缺少主数据读取权限（masterdata.warehouse.read）。'
  }
  return reason instanceof Error ? reason.message : '加载仓库选项失败'
}

async function loadOptions() {
  if (optionsLoaded.value || optionsLoading.value) return
  optionsLoading.value = true
  optionsError.value = ''
  try {
    const result = await masterDataApi.warehouses.list({ page_size: 200 })
    warehouses.value = result.items
    optionsLoaded.value = true
  } catch (error) {
    optionsError.value = optionsFailureMessage(error)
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
  if (!form.warehouse_id) {
    ElMessage.warning('请选择盘点仓库')
    return
  }
  if (!form.stocktake_date) {
    ElMessage.warning('请选择盘点日期')
    return
  }
  try {
    await ElMessageBox.confirm('创建盘点后该仓库将冻结库存写操作，确认继续？', '新建盘点', { type: 'warning' })
  } catch {
    return
  }
  saving.value = true
  try {
    const key = createIdempotencyKey.value
    const created = await inventoryApi.createStocktake(
      { warehouse_id: form.warehouse_id, stocktake_date: form.stocktake_date, remark: form.remark.trim() },
      key
    )
    if (createIdempotencyKey.value === key) createIdempotencyKey.value = ''
    ElMessage.success('盘点单已创建，仓库已冻结')
    createVisible.value = false
    await load()
    openDetail(created)
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) createIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '创建盘点单失败')
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  await Promise.all([load(), loadOptions()])
})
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

.toolbar__select {
  width: 200px;
}

.pagination {
  margin-top: 16px;
  justify-content: flex-end;
}

.page-alert,
.dialog-alert {
  margin-bottom: 12px;
}

.detail-body {
  min-height: 180px;
}

.detail-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}

.detail-alert {
  flex: 1;
  min-width: 280px;
}

.detail-buttons {
  display: flex;
  gap: 8px;
}

.detail-number {
  font-variant-numeric: tabular-nums;
}
</style>
