<template>
  <div>
    <PageHeader title="成本调整" description="按仓库和物料调整库存价值，系统自动更新移动平均成本并生成会计凭证。">
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建成本调整</el-button>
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
          placeholder="搜索编号或原因"
          clearable
          class="toolbar__search"
          @keyup.enter="search"
        />
        <el-button type="primary" plain @click="search">查询</el-button>
        <el-button @click="resetSearch">重置</el-button>
      </div>

      <el-table v-if="loading || rows.length > 0" v-loading="loading" :data="rows" border stripe>
        <el-table-column prop="code" label="编号" min-width="170" />
        <el-table-column prop="adjustment_date" label="调整日期" width="120" />
        <el-table-column prop="line_count" label="行数" width="80" align="right" />
        <el-table-column label="合计金额" width="140" align="right">
          <template #default="{ row }">{{ formatMoney(row.total_amount) }}</template>
        </el-table-column>
        <el-table-column prop="reason" label="原因" min-width="200" show-overflow-tooltip />
        <el-table-column label="凭证号" min-width="160">
          <template #default="{ row }">{{ row.voucher_code || '-' }}</template>
        </el-table-column>
        <el-table-column prop="created_by" label="创建人" min-width="200" show-overflow-tooltip />
        <el-table-column label="创建时间" width="180">
          <template #default="{ row }">{{ formatDateTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openDetail(row)">详情</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-else description="暂无成本调整单" :image-size="80" />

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

    <el-drawer v-model="detailVisible" title="成本调整详情" size="1080px" @closed="handleDetailClosed">
      <div v-loading="detailLoading" class="detail-body">
        <template v-if="detail">
          <el-descriptions :column="3" border>
            <el-descriptions-item label="编号">{{ detail.code }}</el-descriptions-item>
            <el-descriptions-item label="调整日期">{{ detail.adjustment_date }}</el-descriptions-item>
            <el-descriptions-item label="行数">{{ detail.line_count }}</el-descriptions-item>
            <el-descriptions-item label="合计金额">{{ formatMoney(detail.total_amount) }}</el-descriptions-item>
            <el-descriptions-item label="凭证号">{{ detail.voucher_code || '-' }}</el-descriptions-item>
            <el-descriptions-item label="创建人">{{ detail.created_by || '-' }}</el-descriptions-item>
            <el-descriptions-item label="创建时间" :span="3">{{ formatDateTime(detail.created_at) }}</el-descriptions-item>
            <el-descriptions-item label="原因" :span="3">{{ detail.reason }}</el-descriptions-item>
          </el-descriptions>

          <el-divider content-position="left">调整明细</el-divider>
          <el-table :data="detail.lines ?? []" border stripe>
            <el-table-column prop="warehouse_name" label="仓库" min-width="150" />
            <el-table-column label="物料" min-width="200">
              <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
            </el-table-column>
            <el-table-column label="数量" width="120" align="right">
              <template #default="{ row }">{{ formatQty(row.on_hand) }}</template>
            </el-table-column>
            <el-table-column label="原均价" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.old_avg_cost) }}</template>
            </el-table-column>
            <el-table-column label="新均价" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.new_avg_cost) }}</template>
            </el-table-column>
            <el-table-column label="原价值" width="140" align="right">
              <template #default="{ row }">{{ formatMoney(row.old_value) }}</template>
            </el-table-column>
            <el-table-column label="新价值" width="140" align="right">
              <template #default="{ row }">{{ formatMoney(row.new_value) }}</template>
            </el-table-column>
            <el-table-column label="调整额" width="140" align="right">
              <template #default="{ row }">{{ formatMoney(row.amount) }}</template>
            </el-table-column>
            <el-table-column prop="remark" label="备注" min-width="160" show-overflow-tooltip />
          </el-table>
          <el-empty
            v-if="(detail.lines ?? []).length === 0"
            description="暂无调整明细"
            :image-size="80"
          />
        </template>
        <el-empty v-else-if="!detailLoading" description="暂无成本调整详情" :image-size="80" />
      </div>
    </el-drawer>

    <el-dialog
      v-model="createVisible"
      title="新建成本调整"
      width="1200px"
      :close-on-click-modal="false"
      :close-on-press-escape="!saving"
    >
      <el-alert
        v-if="optionsError"
        type="warning"
        :title="optionsError"
        :closable="false"
        show-icon
        class="dialog-alert"
      />

      <el-form :model="form" label-width="80px">
        <el-row :gutter="12">
          <el-col :span="8">
            <el-form-item label="调整日期" required>
              <el-date-picker
                v-model="form.adjustment_date"
                type="date"
                value-format="YYYY-MM-DD"
                style="width: 100%"
              />
            </el-form-item>
          </el-col>
          <el-col :span="16">
            <el-form-item label="原因" required>
              <el-input
                v-model="form.reason"
                type="textarea"
                :rows="2"
                maxlength="200"
                show-word-limit
                placeholder="填写成本调整原因"
              />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>

      <div class="lines-header">
        <span>调整明细</span>
        <el-button type="primary" plain size="small" @click="addLine">添加行</el-button>
      </div>

      <el-table :data="form.lines" border stripe row-key="key">
        <el-table-column label="仓库" min-width="170">
          <template #default="{ row }">
            <el-select
              v-model="row.warehouse_id"
              filterable
              placeholder="选择仓库"
              style="width: 100%"
              :loading="optionsLoading"
              @change="handleLineChange(row)"
            >
              <el-option
                v-for="warehouse in warehouses"
                :key="warehouse.id"
                :label="warehouse.name"
                :value="warehouse.id"
              />
            </el-select>
          </template>
        </el-table-column>
        <el-table-column label="物料" min-width="210">
          <template #default="{ row }">
            <el-select
              v-model="row.material_id"
              filterable
              placeholder="选择物料"
              style="width: 100%"
              :loading="optionsLoading"
              @change="handleLineChange(row)"
            >
              <el-option
                v-for="material in materials"
                :key="material.id"
                :label="`${material.code} ${material.name}`"
                :value="material.id"
              />
            </el-select>
          </template>
        </el-table-column>
        <el-table-column label="当前数量" width="125" align="right">
          <template #default="{ row }">
            <span v-if="row.loading">加载中…</span>
            <span v-else-if="row.loaded">{{ formatQty(row.on_hand) }}</span>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="当前均价" width="125" align="right">
          <template #default="{ row }">
            <span v-if="row.loading">加载中…</span>
            <span v-else-if="row.loaded">{{ formatQty(row.avg_cost) }}</span>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="当前价值" width="130" align="right">
          <template #default="{ row }">
            <span v-if="row.loading">加载中…</span>
            <span v-else-if="row.loaded">{{ formatMoney(row.value) }}</span>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="新均价" width="140">
          <template #default="{ row }">
            <el-input v-model="row.new_avg_cost" placeholder="0.000000" />
          </template>
        </el-table-column>
        <el-table-column label="调整额" width="140" align="right">
          <template #default="{ row }">{{ lineAmountText(row) }}</template>
        </el-table-column>
        <el-table-column label="备注" min-width="150">
          <template #default="{ row }">
            <el-input v-model="row.remark" placeholder="可选" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="80" fixed="right">
          <template #default="{ $index }">
            <el-button
              link
              type="danger"
              :disabled="form.lines.length <= 1"
              @click="removeLine($index)"
            >
              删除
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <template #footer>
        <el-button :disabled="saving" @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="saveAdjustment">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  inventoryApi,
  masterDataApi,
  type CostAdjustment,
  type Material,
  type Warehouse
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'
import { newIdempotencyKey, shouldRetainIdempotencyKey } from '@/utils/idempotency'

interface AdjustmentLineForm {
  key: number
  warehouse_id: string
  material_id: string
  on_hand: string
  avg_cost: string
  value: string
  new_avg_cost: string
  remark: string
  loading: boolean
  loaded: boolean
  requestId: number
}

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('inventory.cost.write'))

const rows = ref<CostAdjustment[]>([])
const loading = ref(false)
const keyword = ref('')
const dateRange = ref<[string, string] | null>(null)
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)

const detailVisible = ref(false)
const detailLoading = ref(false)
const detail = ref<CostAdjustment | null>(null)
let detailRequest = 0

const createVisible = ref(false)
const saving = ref(false)
const createIdempotencyKey = ref('')
const form = reactive({
  adjustment_date: today(),
  reason: '',
  lines: [] as AdjustmentLineForm[]
})

const warehouses = ref<Warehouse[]>([])
const materials = ref<Material[]>([])
const optionsLoading = ref(false)
const optionsLoaded = ref(false)
const optionsError = ref('')
let lineSequence = 0

function today() {
  const now = new Date()
  const local = new Date(now.getTime() - now.getTimezoneOffset() * 60_000)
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

async function load() {
  loading.value = true
  try {
    const result = await inventoryApi.costAdjustments({
      date_from: dateRange.value?.[0],
      date_to: dateRange.value?.[1],
      keyword: keyword.value,
      page: page.value,
      page_size: pageSize.value
    })
    rows.value = result.items
    total.value = result.total
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载成本调整失败')
  } finally {
    loading.value = false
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

async function openDetail(row: CostAdjustment) {
  const request = ++detailRequest
  detailVisible.value = true
  detailLoading.value = true
  detail.value = null
  try {
    const result = await inventoryApi.costAdjustment(row.id)
    if (request !== detailRequest) return
    detail.value = result
  } catch (error) {
    if (request !== detailRequest) return
    ElMessage.error(error instanceof Error ? error.message : '加载成本调整详情失败')
  } finally {
    if (request === detailRequest) {
      detailLoading.value = false
    }
  }
}

function handleDetailClosed() {
  detailRequest += 1
  detailLoading.value = false
  detail.value = null
}

function createLine(): AdjustmentLineForm {
  lineSequence += 1
  return {
    key: lineSequence,
    warehouse_id: '',
    material_id: '',
    on_hand: '',
    avg_cost: '',
    value: '',
    new_avg_cost: '',
    remark: '',
    loading: false,
    loaded: false,
    requestId: 0
  }
}

function resetForm() {
  form.adjustment_date = today()
  form.reason = ''
  form.lines = [createLine()]
}

function openCreate() {
  createIdempotencyKey.value = newIdempotencyKey()
  resetForm()
  createVisible.value = true
  loadOptions()
}

function addLine() {
  form.lines.push(createLine())
}

function removeLine(index: number) {
  if (form.lines.length <= 1) return
  form.lines.splice(index, 1)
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
    if (warehouseResult.status === 'fulfilled') {
      warehouses.value = warehouseResult.value.items
    }
    if (materialResult.status === 'fulfilled') {
      materials.value = materialResult.value.items
    }
    const failed = warehouseResult.status === 'rejected' || materialResult.status === 'rejected'
    if (failed) {
      optionsError.value = '仓库或物料选项加载失败，请关闭后重新打开重试。'
    } else {
      optionsLoaded.value = true
    }
  } catch (error) {
    optionsError.value = error instanceof Error ? error.message : '加载仓库或物料选项失败'
  } finally {
    optionsLoading.value = false
  }
}

async function handleLineChange(line: AdjustmentLineForm) {
  line.requestId += 1
  const request = line.requestId
  line.on_hand = ''
  line.avg_cost = ''
  line.value = ''
  line.loaded = false
  line.loading = false

  if (!line.warehouse_id || !line.material_id) {
    return
  }

  line.loading = true
  try {
    const result = await inventoryApi.valuation({
      warehouse_id: line.warehouse_id,
      material_id: line.material_id,
      page_size: 1
    })
    if (request !== line.requestId) return
    const item = result.items[0]
    line.on_hand = item?.on_hand ?? '0'
    line.avg_cost = item?.avg_cost ?? '0'
    line.value = item?.value ?? '0'
    line.loaded = true
  } catch (error) {
    if (request !== line.requestId) return
    ElMessage.error(error instanceof Error ? error.message : '加载当前库存估值失败')
  } finally {
    if (request === line.requestId) {
      line.loading = false
    }
  }
}

function lineAmountValue(line: AdjustmentLineForm): number | null {
  if (!line.loaded || line.new_avg_cost.trim() === '') return null
  const newAvgCost = Number(line.new_avg_cost)
  if (!Number.isFinite(newAvgCost)) return null
  const onHand = Number(line.on_hand || '0')
  const value = Number(line.value || '0')
  if (!Number.isFinite(onHand) || !Number.isFinite(value)) return null
  return Number((onHand * newAvgCost - value).toFixed(4))
}

function lineAmountText(line: AdjustmentLineForm) {
  const amount = lineAmountValue(line)
  return amount === null ? '-' : formatMoney(amount)
}

function validateForm(): string | null {
  if (!form.adjustment_date) {
    return '请选择调整日期'
  }
  if (!form.reason.trim()) {
    return '请填写调整原因'
  }
  if (form.lines.length === 0) {
    return '请至少添加一行调整明细'
  }

  const seen = new Set<string>()
  for (let index = 0; index < form.lines.length; index += 1) {
    const line = form.lines[index]
    const label = `第 ${index + 1} 行`
    if (!line.warehouse_id) {
      return `${label}请选择仓库`
    }
    if (!line.material_id) {
      return `${label}请选择物料`
    }
    const key = `${line.warehouse_id}:${line.material_id}`
    if (seen.has(key)) {
      return `${label}的仓库和物料重复`
    }
    seen.add(key)
    if (!line.loaded) {
      return `${label}的当前库存信息未加载，请重新选择仓库和物料`
    }
    const newAvgCost = line.new_avg_cost.trim()
    if (newAvgCost === '') {
      return `${label}请填写新均价`
    }
    if (!/^\d+(\.\d{1,6})?$/.test(newAvgCost)) {
      return `${label}新均价格式不正确，最多 6 位小数`
    }
    const avgCost = Number(newAvgCost)
    if (!Number.isFinite(avgCost) || avgCost < 0) {
      return `${label}新均价必须大于等于 0`
    }
    const amount = lineAmountValue(line)
    if (amount === null || amount === 0) {
      return `${label}的调整额为 0，请修改新均价`
    }
  }

  return null
}

async function saveAdjustment() {
  const validationMessage = validateForm()
  if (validationMessage) {
    ElMessage.warning(validationMessage)
    return
  }

  saving.value = true
  try {
    await inventoryApi.createCostAdjustment(
      {
        adjustment_date: form.adjustment_date,
        reason: form.reason.trim(),
        lines: form.lines.map((line) => ({
          warehouse_id: line.warehouse_id,
          material_id: line.material_id,
          new_avg_cost: line.new_avg_cost.trim(),
          remark: line.remark.trim()
        }))
      },
      createIdempotencyKey.value
    )
    createIdempotencyKey.value = ''
    createVisible.value = false
    ElMessage.success('成本调整单已创建')
    await load()
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) {
      createIdempotencyKey.value = newIdempotencyKey()
    }
    ElMessage.error(error instanceof Error ? error.message : '创建成本调整失败')
  } finally {
    saving.value = false
  }
}

onMounted(load)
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
  width: 280px;
}

.pagination {
  margin-top: 16px;
  justify-content: flex-end;
}

.detail-body {
  min-height: 160px;
}

.dialog-alert {
  margin-bottom: 12px;
}

.lines-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
  color: #1e293b;
  font-weight: 600;
}
</style>
