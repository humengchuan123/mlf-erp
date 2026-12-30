<template>
  <div>
    <PageHeader title="库存预留" description="为已审核或部分发货的销售订单预留剩余库存；发货自动消耗预留，取消或释放时归还可用量。">
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建预留</el-button>
    </PageHeader>

    <el-card shadow="never">
      <div class="toolbar">
        <el-select v-model="statusFilter" clearable placeholder="全部状态" class="toolbar__select">
          <el-option label="有效" value="active" />
          <el-option label="已消耗" value="consumed" />
          <el-option label="已释放" value="released" />
        </el-select>
        <el-input
          v-model="keyword"
          placeholder="搜索预留号、订单号、仓库或物料"
          clearable
          class="toolbar__search"
          @keyup.enter="search"
        />
        <el-button type="primary" plain :disabled="loading" @click="search">查询</el-button>
        <el-button :disabled="loading" @click="resetSearch">重置</el-button>
      </div>

      <el-alert v-if="listError" type="error" :closable="false" show-icon class="page-alert">
        <span>加载预留单失败：{{ listError }}</span>
        <el-button link type="primary" :disabled="loading" @click="load">重试</el-button>
      </el-alert>

      <el-table v-if="loading || rows.length > 0" v-loading="loading" :data="rows" border stripe>
        <el-table-column prop="code" label="预留编号" min-width="170" />
        <el-table-column prop="order_code" label="销售订单" min-width="170" />
        <el-table-column prop="warehouse_name" label="仓库" min-width="160" />
        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <el-tag :type="statusType(row.status)" size="small">{{ statusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="line_count" label="行数" width="80" align="right" />
        <el-table-column label="创建时间" width="180">
          <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="释放时间" width="180">
          <template #default="{ row }">{{ formatDateTime(row.released_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openDetail(row)">详情</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-else description="暂无预留单" :image-size="80" />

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

    <el-drawer v-model="detailVisible" title="预留单详情" size="960px" @closed="handleDetailClosed">
      <div v-loading="detailLoading" class="detail-body">
        <el-alert v-if="detailError" type="error" :closable="false" show-icon class="page-alert">
          <span>加载预留单详情失败：{{ detailError }}</span>
          <el-button link type="primary" :disabled="detailLoading" @click="retryDetail">重试</el-button>
        </el-alert>
        <template v-if="detail">
          <div v-if="detail.status === 'active' && canWrite" class="detail-actions">
            <el-alert type="info" :closable="false" show-icon class="detail-alert">
              <span>释放后剩余预留数量将归还可用库存，且不可撤销。</span>
            </el-alert>
            <el-button type="danger" plain :loading="releasing" @click="submitRelease">释放预留</el-button>
          </div>
          <el-descriptions :column="3" border>
            <el-descriptions-item label="预留编号">{{ detail.code }}</el-descriptions-item>
            <el-descriptions-item label="销售订单">{{ detail.order_code }}</el-descriptions-item>
            <el-descriptions-item label="状态">
              <el-tag :type="statusType(detail.status)" size="small">{{ statusLabel(detail.status) }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item label="仓库">{{ detail.warehouse_name }}</el-descriptions-item>
            <el-descriptions-item label="行数">{{ detail.line_count }}</el-descriptions-item>
            <el-descriptions-item label="创建时间">{{ formatDateTime(detail.created_at) }}</el-descriptions-item>
            <el-descriptions-item label="释放人ID">{{ detail.released_by || '-' }}</el-descriptions-item>
            <el-descriptions-item label="释放时间" :span="2">{{ formatDateTime(detail.released_at) }}</el-descriptions-item>
          </el-descriptions>

          <el-divider content-position="left">预留明细</el-divider>
          <el-table :data="detail.lines ?? []" border stripe>
            <el-table-column label="物料" min-width="220">
              <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
            </el-table-column>
            <el-table-column label="预留数量" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.quantity) }}</template>
            </el-table-column>
            <el-table-column label="剩余数量" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.remaining_qty) }}</template>
            </el-table-column>
            <el-table-column label="已消耗" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.consumed_qty) }}</template>
            </el-table-column>
            <el-table-column label="已释放" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.released_qty) }}</template>
            </el-table-column>
          </el-table>
        </template>
        <el-empty v-else-if="!detailLoading && !detailError" description="暂无预留单详情" :image-size="80" />
      </div>
    </el-drawer>

    <el-dialog
      v-model="createVisible"
      title="新建预留"
      width="640px"
      :show-close="!saving"
      :close-on-click-modal="false"
      :close-on-press-escape="false"
      :before-close="handleCreateBeforeClose"
    >
      <el-alert v-if="ordersError" type="warning" :closable="false" show-icon class="dialog-alert">
        <span>{{ ordersError }}</span>
        <el-button link type="primary" :disabled="ordersLoading || saving" @click="loadOrders">重试加载销售订单</el-button>
      </el-alert>
      <el-form label-width="90px" :disabled="saving">
        <el-form-item label="销售订单" required>
          <el-select
            v-model="form.order_id"
            filterable
            :loading="ordersLoading"
            placeholder="选择已审核或部分发货的销售订单"
            :disabled="saving"
            style="width: 100%"
          >
            <el-option
              v-for="order in orders"
              :key="order.id"
              :label="`${order.code} · ${order.customer_name} · ${order.warehouse_name}`"
              :value="order.id"
            />
          </el-select>
        </el-form-item>
      </el-form>
      <el-descriptions v-if="selectedOrder" :column="2" border>
        <el-descriptions-item label="订单编号">{{ selectedOrder.code }}</el-descriptions-item>
        <el-descriptions-item label="状态">{{ orderStatusLabel(selectedOrder.status) }}</el-descriptions-item>
        <el-descriptions-item label="客户">{{ selectedOrder.customer_name }}</el-descriptions-item>
        <el-descriptions-item label="仓库">{{ selectedOrder.warehouse_name }}</el-descriptions-item>
      </el-descriptions>
      <el-alert type="info" :closable="false" show-icon class="dialog-hint">
        预留将按订单行剩余未发数量创建；同一订单最多存在一个有效预留。无可用库存时创建会失败且不产生任何预留。
      </el-alert>
      <template #footer>
        <el-button :disabled="saving" @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submitCreate">创建预留</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  inventoryApi,
  salesApi,
  type InventoryReservation,
  type SalesOrder
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'
import { newIdempotencyKey, shouldRetainIdempotencyKey } from '@/utils/idempotency'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('inventory.reservation.write'))

const rows = ref<InventoryReservation[]>([])
const loading = ref(false)
const listError = ref('')
const statusFilter = ref('')
const keyword = ref('')
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
let listRequest = 0

const detailVisible = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const detail = ref<InventoryReservation | null>(null)
const detailTargetID = ref('')
let detailRequest = 0
const releasing = ref(false)
const releaseIdempotencyKey = ref('')

const createVisible = ref(false)
const saving = ref(false)
const createIdempotencyKey = ref('')
const orders = ref<SalesOrder[]>([])
const ordersLoading = ref(false)
const ordersError = ref('')
const form = reactive({ order_id: '' })
const selectedOrder = computed(() => orders.value.find((order) => order.id === form.order_id) ?? null)

function statusLabel(status: string) {
  if (status === 'active') return '有效'
  if (status === 'consumed') return '已消耗'
  if (status === 'released') return '已释放'
  return status
}

function statusType(status: string) {
  if (status === 'active') return 'warning'
  if (status === 'consumed') return 'success'
  return 'info'
}

function orderStatusLabel(status: string) {
  if (status === 'approved') return '已审核'
  if (status === 'partially_shipped') return '部分发货'
  return status
}

function formatQty(value: string | number | null | undefined) {
  if (value === null || value === undefined || value === '') return '-'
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
    const result = await inventoryApi.reservations({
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
    listError.value = error instanceof Error ? error.message : '加载预留单失败'
  } finally {
    if (request === listRequest) loading.value = false
  }
}

function search() {
  page.value = 1
  load()
}

function resetSearch() {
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
    const result = await inventoryApi.reservation(id)
    if (request !== detailRequest) return
    detail.value = result
  } catch (error) {
    if (request !== detailRequest) return
    detail.value = null
    detailError.value = error instanceof Error ? error.message : '加载预留单详情失败'
  } finally {
    if (request === detailRequest) detailLoading.value = false
  }
}

function openDetail(row: InventoryReservation) {
  detailTargetID.value = row.id
  detailVisible.value = true
  detail.value = null
  releaseIdempotencyKey.value = newIdempotencyKey()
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

async function submitRelease() {
  if (!detail.value || releasing.value) return
  try {
    await ElMessageBox.confirm('释放后剩余预留数量将归还可用库存，确认继续？', '释放预留', {
      type: 'warning',
      confirmButtonText: '确认释放'
    })
  } catch {
    return
  }
  releasing.value = true
  try {
    const key = releaseIdempotencyKey.value
    const result = await inventoryApi.releaseReservation(detail.value.id, key)
    if (releaseIdempotencyKey.value === key) releaseIdempotencyKey.value = newIdempotencyKey()
    detail.value = result
    ElMessage.success('预留已释放')
    await load()
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) releaseIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '释放预留失败')
  } finally {
    releasing.value = false
  }
}

function openCreate() {
  createIdempotencyKey.value = newIdempotencyKey()
  form.order_id = ''
  createVisible.value = true
  loadOrders()
}

function handleCreateBeforeClose(done: () => void) {
  if (saving.value) return
  done()
}

async function loadOrders() {
  ordersLoading.value = true
  ordersError.value = ''
  try {
    const [approved, partial] = await Promise.all([
      salesApi.list({ status: 'approved', page_size: 200 }),
      salesApi.list({ status: 'partially_shipped', page_size: 200 })
    ])
    const merged = new Map<string, SalesOrder>()
    for (const order of [...approved.items, ...partial.items]) {
      merged.set(order.id, order)
    }
    orders.value = Array.from(merged.values())
  } catch (error) {
    ordersError.value = error instanceof Error ? error.message : '加载销售订单失败'
  } finally {
    ordersLoading.value = false
  }
}

async function submitCreate() {
  if (saving.value) return
  if (!form.order_id) {
    ElMessage.warning('请选择销售订单')
    return
  }
  saving.value = true
  try {
    const key = createIdempotencyKey.value
    const created = await inventoryApi.createReservation({ order_id: form.order_id }, key)
    if (createIdempotencyKey.value === key) createIdempotencyKey.value = ''
    ElMessage.success('预留创建成功')
    createVisible.value = false
    await load()
    openDetail(created)
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) createIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '创建预留失败')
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
  width: 320px;
}

.toolbar__select {
  width: 160px;
}

.pagination {
  margin-top: 16px;
  justify-content: flex-end;
}

.page-alert,
.dialog-alert {
  margin-bottom: 12px;
}

.dialog-hint {
  margin-top: 12px;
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
}

.detail-alert {
  flex: 1;
}
</style>
