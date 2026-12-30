<template>
  <div>
    <PageHeader title="成本调整" description="按仓库和物料调整库存价值，系统自动更新移动平均成本并生成会计凭证。">
      <el-button v-if="canCreateAdjustment" type="primary" @click="openCreate">新建成本调整</el-button>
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
        <el-button type="primary" plain :disabled="loading" @click="search">查询</el-button>
        <el-button :disabled="loading" @click="resetSearch">重置</el-button>
      </div>

      <el-alert
        v-if="canWrite && !canReadCostBasis"
        type="info"
        :closable="false"
        show-icon
        class="page-alert"
        title="当前角色缺少库存平均成本的读取权限，无法计算调整金额，因此不能新建成本调整。"
      />

      <el-alert v-if="listError" type="error" :closable="false" show-icon class="page-alert">
        <span>加载成本调整失败：{{ listError }}</span>
        <el-button link type="primary" :disabled="loading" @click="load">重试</el-button>
      </el-alert>

      <el-table v-if="loading || rows.length > 0" v-loading="loading" :data="rows" border stripe>
        <el-table-column prop="code" label="编号" min-width="170" />
        <el-table-column prop="adjustment_date" label="调整日期" width="120" />
        <el-table-column prop="line_count" label="行数" width="80" align="right" />
        <el-table-column
          v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
          label="合计金额"
          width="140"
          align="right"
        >
          <template #default="{ row }">{{ formatMoney(row.total_amount) }}</template>
        </el-table-column>
        <el-table-column prop="reason" label="原因" min-width="200" show-overflow-tooltip />
        <el-table-column label="凭证号" min-width="160">
          <template #default="{ row }">{{ row.voucher_code || '-' }}</template>
        </el-table-column>
        <el-table-column prop="created_by" label="创建人ID" min-width="200" show-overflow-tooltip />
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
        <el-alert v-if="detailError" type="error" :closable="false" show-icon class="page-alert">
          <span>加载成本调整详情失败：{{ detailError }}</span>
          <el-button link type="primary" :disabled="detailLoading" @click="retryDetail">重试</el-button>
        </el-alert>

        <template v-if="detail">
          <el-descriptions :column="3" border>
            <el-descriptions-item label="编号">{{ detail.code }}</el-descriptions-item>
            <el-descriptions-item label="调整日期">{{ detail.adjustment_date }}</el-descriptions-item>
            <el-descriptions-item label="行数">{{ detail.line_count }}</el-descriptions-item>
            <el-descriptions-item
              v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
              label="合计金额"
            >
              {{ formatMoney(detail.total_amount) }}
            </el-descriptions-item>
            <el-descriptions-item label="凭证号">{{ detail.voucher_code || '-' }}</el-descriptions-item>
            <el-descriptions-item label="创建人ID">{{ detail.created_by || '-' }}</el-descriptions-item>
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
            <el-table-column
              v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
              label="原均价"
              width="130"
              align="right"
            >
              <template #default="{ row }">{{ formatQty(row.old_avg_cost) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
              label="新均价"
              width="130"
              align="right"
            >
              <template #default="{ row }">{{ formatQty(row.new_avg_cost) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
              label="原价值"
              width="140"
              align="right"
            >
              <template #default="{ row }">{{ formatMoney(row.old_value) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
              label="新价值"
              width="140"
              align="right"
            >
              <template #default="{ row }">{{ formatMoney(row.new_value) }}</template>
            </el-table-column>
            <el-table-column
              v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
              label="调整额"
              width="140"
              align="right"
            >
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
        <el-empty v-else-if="!detailLoading && !detailError" description="暂无成本调整详情" :image-size="80" />
      </div>
    </el-drawer>

    <el-dialog
      v-model="createVisible"
      title="新建成本调整"
      width="1200px"
      :show-close="!saving"
      :close-on-click-modal="false"
      :close-on-press-escape="false"
      :before-close="handleCreateBeforeClose"
    >
      <el-alert v-if="optionsError" type="warning" :closable="false" show-icon class="dialog-alert">
        <span>{{ optionsError }}</span>
        <el-button link type="primary" :disabled="optionsLoading || saving" @click="retryOptions">
          重试加载主数据
        </el-button>
      </el-alert>

      <el-form :model="form" label-width="80px" :disabled="saving">
        <el-row :gutter="12">
          <el-col :span="8">
            <el-form-item label="调整日期" required>
              <el-date-picker
                v-model="form.adjustment_date"
                type="date"
                value-format="YYYY-MM-DD"
                :disabled-date="isFutureDate"
                :disabled="saving"
                style="width: 100%"
              />
              <div class="form-hint">按 UTC 日期</div>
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
                :disabled="saving"
                placeholder="填写成本调整原因"
              />
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>

      <div class="lines-header">
        <span>调整明细</span>
        <div class="lines-actions">
          <span
            v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
            class="net-total"
          >调整合计（预估）：{{ formatMoney(netTotal) }}</span>
          <el-button type="primary" plain size="small" :disabled="saving" @click="addLine">
            添加行
          </el-button>
        </div>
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
              :disabled="saving"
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
              :disabled="saving"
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
        <el-table-column
          v-if="authStore.canReadField('inventory.balance', 'avg_cost')"
          label="当前均价"
          width="125"
          align="right"
        >
          <template #default="{ row }">
            <span v-if="row.loading">加载中…</span>
            <span v-else-if="row.loaded">{{ formatQty(row.avg_cost) }}</span>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column
          v-if="authStore.canReadField('inventory.balance', 'avg_cost')"
          label="当前价值"
          width="130"
          align="right"
        >
          <template #default="{ row }">
            <span v-if="row.loading">加载中…</span>
            <span v-else-if="row.loaded">{{ formatMoney(row.value) }}</span>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="新均价" width="140">
          <template #default="{ row }">
            <el-input v-model="row.new_avg_cost" placeholder="0.000000" :disabled="saving" />
          </template>
        </el-table-column>
        <el-table-column
          v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
          label="调整额"
          width="140"
          align="right"
        >
          <template #default="{ row }">{{ lineAmountText(row) }}</template>
        </el-table-column>
        <el-table-column label="状态" width="180">
          <template #default="{ row }">
            <span v-if="row.error" class="line-error">{{ row.error }}</span>
            <span v-else-if="row.loading">加载中…</span>
            <span v-else-if="row.loaded" class="line-ok">就绪</span>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column label="备注" min-width="150">
          <template #default="{ row }">
            <el-input v-model="row.remark" placeholder="可选" :disabled="saving" />
          </template>
        </el-table-column>
        <el-table-column label="操作" width="80" fixed="right">
          <template #default="{ $index }">
            <el-button
              link
              type="danger"
              :disabled="saving || form.lines.length <= 1"
              @click="removeLine($index)"
            >
              删除
            </el-button>
          </template>
        </el-table-column>
      </el-table>

      <template #footer>
        <el-button :disabled="saving" @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="saving" @click="saveAdjustment">
          保存
        </el-button>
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
  error: string
  requestId: number
}

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('inventory.cost.write'))
const canReadCostBasis = computed(
  () => authStore.fieldMode('inventory.balance', 'avg_cost') === 'allow'
)
const canCreateAdjustment = computed(() => canWrite.value && canReadCostBasis.value)

const rows = ref<CostAdjustment[]>([])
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
const detail = ref<CostAdjustment | null>(null)
const detailTargetID = ref('')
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

function formatDateTime(value: string) {
  return value ? new Date(value).toLocaleString() : '-'
}

async function load() {
  const request = ++listRequest
  loading.value = true
  listError.value = ''
  try {
    const result = await inventoryApi.costAdjustments({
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
    listError.value = error instanceof Error ? error.message : '加载成本调整失败'
  } finally {
    if (request === listRequest) {
      loading.value = false
    }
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
    const result = await inventoryApi.costAdjustment(id)
    if (request !== detailRequest) return
    detail.value = result
  } catch (error) {
    if (request !== detailRequest) return
    detail.value = null
    detailError.value = error instanceof Error ? error.message : '加载成本调整详情失败'
  } finally {
    if (request === detailRequest) {
      detailLoading.value = false
    }
  }
}

function openDetail(row: CostAdjustment) {
  detailTargetID.value = row.id
  detailVisible.value = true
  detail.value = null
  loadDetail(row.id)
}

function retryDetail() {
  if (detailTargetID.value) {
    loadDetail(detailTargetID.value)
  }
}

function handleDetailClosed() {
  detailRequest += 1
  detailLoading.value = false
  detail.value = null
  detailError.value = ''
  detailTargetID.value = ''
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
    error: '',
    requestId: 0
  }
}

function resetForm() {
  form.adjustment_date = today()
  form.reason = ''
  form.lines = [createLine()]
}

function openCreate() {
  if (!canCreateAdjustment.value) {
    ElMessage.warning('缺少库存平均成本读取权限，无法计算成本调整金额')
    return
  }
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
    ElMessage.warning('最多添加 100 行调整明细')
    return
  }
  form.lines.push(createLine())
}

function removeLine(index: number) {
  if (form.lines.length <= 1) return
  form.lines.splice(index, 1)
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
    if (warehouseResult.status === 'fulfilled') {
      warehouses.value = warehouseResult.value.items
    }
    if (materialResult.status === 'fulfilled') {
      materials.value = materialResult.value.items
    }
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
  } catch (error) {
    optionsLoaded.value = false
    optionsError.value = optionsFailureMessage(error)
  } finally {
    optionsLoading.value = false
  }
}

function retryOptions() {
  optionsLoaded.value = false
  optionsError.value = ''
  loadOptions()
}

function handleLineChange(line: AdjustmentLineForm) {
  line.on_hand = ''
  line.avg_cost = ''
  line.value = ''
  line.loaded = false
  line.loading = false
  line.error = ''
  line.requestId += 1
  if (line.warehouse_id && line.material_id) {
    void refreshLineValuation(line, true)
  }
}

async function refreshLineValuation(line: AdjustmentLineForm, notifyError: boolean): Promise<boolean> {
  line.requestId += 1
  const request = line.requestId
  line.loading = true
  line.loaded = false
  line.error = ''
  try {
    const result = await inventoryApi.valuation({
      warehouse_id: line.warehouse_id,
      material_id: line.material_id,
      page_size: 1
    })
    if (request !== line.requestId) return false
    const item = result.items[0]
    line.on_hand = item?.on_hand ?? ''
    line.avg_cost = item?.avg_cost ?? ''
    line.value = item?.value ?? ''
    const onHand = Number(line.on_hand)
    if (!item || !Number.isFinite(onHand) || onHand <= 0) {
      line.error = '库存为 0，不能调整成本'
      return false
    }
    if (
      !canReadCostBasis.value ||
      line.avg_cost === '' ||
      line.avg_cost === '***' ||
      line.value === '' ||
      line.value === '***' ||
      !Number.isFinite(Number(line.avg_cost)) ||
      !Number.isFinite(Number(line.value))
    ) {
      line.error = '平均成本不可读，无法计算调整金额'
      return false
    }
    line.loaded = true
    return true
  } catch (error) {
    if (request !== line.requestId) return false
    line.error = '当前库存加载失败'
    if (notifyError) {
      ElMessage.error(error instanceof Error ? error.message : '加载当前库存估值失败')
    }
    return false
  } finally {
    if (request === line.requestId) {
      line.loading = false
    }
  }
}

async function refreshAllLineValuations(): Promise<string | null> {
  for (let index = 0; index < form.lines.length; index += 1) {
    const line = form.lines[index]
    const ok = await refreshLineValuation(line, false)
    if (!ok) {
      return `第 ${index + 1} 行：${line.error || '当前库存信息刷新失败'}`
    }
  }
  return null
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

const netTotal = computed(() =>
  form.lines.reduce((sum, line) => sum + (lineAmountValue(line) ?? 0), 0)
)

function validateForm(): string | null {
  if (!form.adjustment_date) {
    return '请选择调整日期'
  }
  if (form.adjustment_date > today()) {
    return '调整日期不能晚于今天（UTC）'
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
    if (line.error) {
      return `${label}：${line.error}`
    }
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
  if (saving.value) return

  const validationMessage = validateForm()
  if (validationMessage) {
    ElMessage.warning(validationMessage)
    return
  }

  saving.value = true
  try {
    const refreshError = await refreshAllLineValuations()
    if (refreshError) {
      ElMessage.warning(refreshError)
      return
    }

    const refreshedValidation = validateForm()
    if (refreshedValidation) {
      ElMessage.warning(refreshedValidation)
      return
    }

    try {
      await ElMessageBox.confirm(
        `本次调整共 ${form.lines.length} 行，预计合计 ${formatMoney(netTotal.value)}。提交后将立即过账且不可修改，是否继续？`,
        '确认成本调整',
        {
          type: 'warning',
          confirmButtonText: '确认提交',
          cancelButtonText: '取消'
        }
      )
    } catch {
      return
    }

    const key = createIdempotencyKey.value
    const payload = {
      adjustment_date: form.adjustment_date,
      reason: form.reason.trim(),
      lines: form.lines.map((line) => ({
        warehouse_id: line.warehouse_id,
        material_id: line.material_id,
        new_avg_cost: line.new_avg_cost.trim(),
        remark: line.remark.trim()
      }))
    }

    try {
      await inventoryApi.createCostAdjustment(payload, key)
      if (createIdempotencyKey.value === key) {
        createIdempotencyKey.value = ''
        createVisible.value = false
      }
      ElMessage.success('成本调整单已创建')
      await load()
    } catch (error) {
      if (createIdempotencyKey.value === key && !shouldRetainIdempotencyKey(error)) {
        createIdempotencyKey.value = newIdempotencyKey()
      }
      ElMessage.error(error instanceof Error ? error.message : '创建成本调整失败')
    }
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

.page-alert {
  margin-bottom: 12px;
}

.detail-body {
  min-height: 160px;
}

.dialog-alert {
  margin-bottom: 12px;
}

.form-hint {
  margin-top: 4px;
  color: #64748b;
  font-size: 12px;
}

.lines-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
  color: #1e293b;
  font-weight: 600;
}

.lines-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.net-total {
  color: #475569;
  font-weight: 400;
}

.line-error {
  color: #dc2626;
}

.line-ok {
  color: #16a34a;
}
</style>
