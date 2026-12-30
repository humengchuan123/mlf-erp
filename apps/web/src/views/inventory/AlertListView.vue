<template>
  <div>
    <PageHeader title="库存预警" description="按仓库和物料配置最低/最高库存阈值，库存或预留变动时自动评估并生成 Outbox 事件。">
      <el-button v-if="canWrite" type="primary" @click="openCreateRule">新建预警规则</el-button>
    </PageHeader>

    <el-card shadow="never">
      <el-tabs v-model="activeTab">
        <el-tab-pane label="预警列表" name="alerts">
          <div class="toolbar">
            <el-select v-model="alertStatus" clearable placeholder="全部状态" class="toolbar__select">
              <el-option label="活动" value="active" />
              <el-option label="已解决" value="resolved" />
            </el-select>
            <el-select v-model="alertType" clearable placeholder="全部类型" class="toolbar__select">
              <el-option label="低库存" value="low" />
              <el-option label="高库存" value="high" />
            </el-select>
            <el-select v-model="alertWarehouse" clearable filterable placeholder="全部仓库" class="toolbar__select toolbar__select--wide">
              <el-option v-for="item in warehouses" :key="item.id" :label="item.name" :value="item.id" />
            </el-select>
            <el-select v-model="alertMaterial" clearable filterable placeholder="全部物料" class="toolbar__select toolbar__select--wide">
              <el-option v-for="item in materials" :key="item.id" :label="`${item.code} ${item.name}`" :value="item.id" />
            </el-select>
            <el-button type="primary" plain :disabled="alertsLoading" @click="searchAlerts">查询</el-button>
            <el-button :disabled="alertsLoading" @click="resetAlertSearch">重置</el-button>
          </div>

          <el-alert v-if="alertsError" type="error" :closable="false" show-icon class="page-alert">
            <span>加载库存预警失败：{{ alertsError }}</span>
            <el-button link type="primary" :disabled="alertsLoading" @click="loadAlerts">重试</el-button>
          </el-alert>

          <el-table v-if="alertsLoading || alerts.length > 0" v-loading="alertsLoading" :data="alerts" border stripe>
            <el-table-column label="状态" width="100">
              <template #default="{ row }">
                <el-tag :type="row.status === 'active' ? 'danger' : 'success'" size="small">
                  {{ row.status === 'active' ? '活动' : '已解决' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="类型" width="100">
              <template #default="{ row }">
                <el-tag :type="row.alert_type === 'low' ? 'warning' : 'info'" size="small">
                  {{ row.alert_type === 'low' ? '低库存' : '高库存' }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="warehouse_name" label="仓库" min-width="150" />
            <el-table-column label="物料" min-width="200">
              <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
            </el-table-column>
            <el-table-column label="可用量" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.available_qty) }}</template>
            </el-table-column>
            <el-table-column label="最低阈值" width="120" align="right">
              <template #default="{ row }">{{ formatQty(row.min_qty) }}</template>
            </el-table-column>
            <el-table-column label="最高阈值" width="120" align="right">
              <template #default="{ row }">{{ row.max_qty === null ? '-' : formatQty(row.max_qty) }}</template>
            </el-table-column>
            <el-table-column label="触发时间" width="180">
              <template #default="{ row }">{{ formatDateTime(row.triggered_at) }}</template>
            </el-table-column>
            <el-table-column label="解决时间" width="180">
              <template #default="{ row }">{{ formatDateTime(row.resolved_at) }}</template>
            </el-table-column>
          </el-table>
          <el-empty v-else description="暂无库存预警" :image-size="80" />

          <el-pagination
            v-if="alertsTotal > 0"
            v-model:current-page="alertsPage"
            v-model:page-size="alertsPageSize"
            class="pagination"
            :total="alertsTotal"
            :page-sizes="[10, 20, 50]"
            layout="total, sizes, prev, pager, next"
            @current-change="loadAlerts"
            @size-change="handleAlertsSizeChange"
          />
        </el-tab-pane>

        <el-tab-pane label="预警规则" name="rules">
          <div class="toolbar">
            <el-select v-model="ruleWarehouse" clearable filterable placeholder="全部仓库" class="toolbar__select toolbar__select--wide">
              <el-option v-for="item in warehouses" :key="item.id" :label="item.name" :value="item.id" />
            </el-select>
            <el-select v-model="ruleMaterial" clearable filterable placeholder="全部物料" class="toolbar__select toolbar__select--wide">
              <el-option v-for="item in materials" :key="item.id" :label="`${item.code} ${item.name}`" :value="item.id" />
            </el-select>
            <el-select v-model="ruleActive" clearable placeholder="全部状态" class="toolbar__select">
              <el-option label="启用" value="true" />
              <el-option label="停用" value="false" />
            </el-select>
            <el-button type="primary" plain :disabled="rulesLoading" @click="searchRules">查询</el-button>
            <el-button :disabled="rulesLoading" @click="resetRuleSearch">重置</el-button>
          </div>

          <el-alert v-if="rulesError" type="error" :closable="false" show-icon class="page-alert">
            <span>加载预警规则失败：{{ rulesError }}</span>
            <el-button link type="primary" :disabled="rulesLoading" @click="loadRules">重试</el-button>
          </el-alert>

          <el-table v-if="rulesLoading || rules.length > 0" v-loading="rulesLoading" :data="rules" border stripe>
            <el-table-column prop="warehouse_name" label="仓库" min-width="150" />
            <el-table-column label="物料" min-width="200">
              <template #default="{ row }">{{ row.material_code }} {{ row.material_name }}</template>
            </el-table-column>
            <el-table-column label="最低阈值" width="130" align="right">
              <template #default="{ row }">{{ formatQty(row.min_qty) }}</template>
            </el-table-column>
            <el-table-column label="最高阈值" width="130" align="right">
              <template #default="{ row }">{{ row.max_qty === null ? '-' : formatQty(row.max_qty) }}</template>
            </el-table-column>
            <el-table-column label="状态" width="100">
              <template #default="{ row }">
                <el-tag :type="row.active ? 'success' : 'info'" size="small">{{ row.active ? '启用' : '停用' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="更新时间" width="180">
              <template #default="{ row }">{{ formatDateTime(row.updated_at) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="90" fixed="right">
              <template #default="{ row }">
                <el-button v-if="canWrite" link type="primary" @click="openEditRule(row)">编辑</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-else description="暂无预警规则" :image-size="80" />

          <el-pagination
            v-if="rulesTotal > 0"
            v-model:current-page="rulesPage"
            v-model:page-size="rulesPageSize"
            class="pagination"
            :total="rulesTotal"
            :page-sizes="[10, 20, 50]"
            layout="total, sizes, prev, pager, next"
            @current-change="loadRules"
            @size-change="handleRulesSizeChange"
          />
        </el-tab-pane>
      </el-tabs>
    </el-card>

    <el-dialog
      v-model="dialogVisible"
      :title="editingRule ? '编辑预警规则' : '新建预警规则'"
      width="560px"
      :show-close="!saving"
      :close-on-click-modal="false"
      :close-on-press-escape="false"
      :before-close="handleDialogBeforeClose"
    >
      <el-alert v-if="optionsError" type="warning" :closable="false" show-icon class="dialog-alert">
        <span>{{ optionsError }}</span>
        <el-button link type="primary" :disabled="optionsLoading || saving" @click="retryOptions">重试加载主数据</el-button>
      </el-alert>
      <el-form :model="form" label-width="100px" :disabled="saving">
        <el-form-item label="仓库" required>
          <el-select v-model="form.warehouse_id" filterable placeholder="选择仓库" :disabled="saving || !!editingRule" style="width: 100%">
            <el-option v-for="item in warehouses" :key="item.id" :label="`${item.name} (${item.code})`" :value="item.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="物料" required>
          <el-select v-model="form.material_id" filterable placeholder="选择物料" :disabled="saving || !!editingRule" style="width: 100%">
            <el-option v-for="item in materials" :key="item.id" :label="`${item.code} ${item.name}`" :value="item.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="最低阈值" required>
          <el-input v-model="form.min_qty" placeholder="例如 5（0 表示不触发低库存）" :disabled="saving" />
        </el-form-item>
        <el-form-item label="最高阈值">
          <el-input v-model="form.max_qty" placeholder="留空表示不触发高库存" :disabled="saving" />
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="form.active" :disabled="saving" />
        </el-form-item>
      </el-form>
      <el-alert type="info" :closable="false" show-icon>
        保存后立即按当前可用库存评估该规则；停用规则会解决其活动预警。
      </el-alert>
      <template #footer>
        <el-button :disabled="saving" @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submitRule">保存规则</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  ApiError,
  inventoryApi,
  masterDataApi,
  type InventoryAlertRule,
  type InventoryStockAlert,
  type Material,
  type Warehouse
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'
import { newIdempotencyKey, shouldRetainIdempotencyKey } from '@/utils/idempotency'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('inventory.alert.write'))

const activeTab = ref<'alerts' | 'rules'>('alerts')
const warehouses = ref<Warehouse[]>([])
const materials = ref<Material[]>([])
const optionsLoading = ref(false)
const optionsLoaded = ref(false)
const optionsError = ref('')

const alerts = ref<InventoryStockAlert[]>([])
const alertsLoading = ref(false)
const alertsError = ref('')
const alertStatus = ref('')
const alertType = ref('')
const alertWarehouse = ref('')
const alertMaterial = ref('')
const alertsPage = ref(1)
const alertsPageSize = ref(20)
const alertsTotal = ref(0)
let alertsRequest = 0

const rules = ref<InventoryAlertRule[]>([])
const rulesLoading = ref(false)
const rulesError = ref('')
const ruleWarehouse = ref('')
const ruleMaterial = ref('')
const ruleActive = ref('')
const rulesPage = ref(1)
const rulesPageSize = ref(20)
const rulesTotal = ref(0)
let rulesRequest = 0

const dialogVisible = ref(false)
const saving = ref(false)
const editingRule = ref<InventoryAlertRule | null>(null)
const saveIdempotencyKey = ref('')
const form = reactive({
  warehouse_id: '',
  material_id: '',
  min_qty: '',
  max_qty: '',
  active: true
})

function formatQty(value: string | number | null | undefined) {
  if (value === null || value === undefined || value === '') return '-'
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed.toFixed(6) : '-'
}

function formatDateTime(value: string | null | undefined) {
  return value ? new Date(value).toLocaleString() : '-'
}

async function loadAlerts() {
  const request = ++alertsRequest
  alertsLoading.value = true
  alertsError.value = ''
  try {
    const result = await inventoryApi.stockAlerts({
      status: alertStatus.value || undefined,
      alert_type: alertType.value || undefined,
      warehouse_id: alertWarehouse.value || undefined,
      material_id: alertMaterial.value || undefined,
      page: alertsPage.value,
      page_size: alertsPageSize.value
    })
    if (request !== alertsRequest) return
    alerts.value = result.items
    alertsTotal.value = result.total
  } catch (error) {
    if (request !== alertsRequest) return
    alertsError.value = error instanceof Error ? error.message : '加载库存预警失败'
  } finally {
    if (request === alertsRequest) alertsLoading.value = false
  }
}

function searchAlerts() {
  alertsPage.value = 1
  loadAlerts()
}

function resetAlertSearch() {
  alertStatus.value = ''
  alertType.value = ''
  alertWarehouse.value = ''
  alertMaterial.value = ''
  alertsPage.value = 1
  loadAlerts()
}

function handleAlertsSizeChange() {
  alertsPage.value = 1
  loadAlerts()
}

async function loadRules() {
  const request = ++rulesRequest
  rulesLoading.value = true
  rulesError.value = ''
  try {
    const result = await inventoryApi.alertRules({
      warehouse_id: ruleWarehouse.value || undefined,
      material_id: ruleMaterial.value || undefined,
      active: ruleActive.value === '' ? undefined : ruleActive.value === 'true',
      page: rulesPage.value,
      page_size: rulesPageSize.value
    })
    if (request !== rulesRequest) return
    rules.value = result.items
    rulesTotal.value = result.total
  } catch (error) {
    if (request !== rulesRequest) return
    rulesError.value = error instanceof Error ? error.message : '加载预警规则失败'
  } finally {
    if (request === rulesRequest) rulesLoading.value = false
  }
}

function searchRules() {
  rulesPage.value = 1
  loadRules()
}

function resetRuleSearch() {
  ruleWarehouse.value = ''
  ruleMaterial.value = ''
  ruleActive.value = ''
  rulesPage.value = 1
  loadRules()
}

function handleRulesSizeChange() {
  rulesPage.value = 1
  loadRules()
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

function openCreateRule() {
  editingRule.value = null
  form.warehouse_id = ''
  form.material_id = ''
  form.min_qty = ''
  form.max_qty = ''
  form.active = true
  saveIdempotencyKey.value = newIdempotencyKey()
  dialogVisible.value = true
  loadOptions()
}

function openEditRule(rule: InventoryAlertRule) {
  editingRule.value = rule
  form.warehouse_id = rule.warehouse_id
  form.material_id = rule.material_id
  form.min_qty = rule.min_qty
  form.max_qty = rule.max_qty ?? ''
  form.active = rule.active
  saveIdempotencyKey.value = newIdempotencyKey()
  dialogVisible.value = true
  loadOptions()
}

function handleDialogBeforeClose(done: () => void) {
  if (saving.value) return
  done()
}

async function submitRule() {
  if (saving.value) return
  if (!form.warehouse_id || !form.material_id) {
    ElMessage.warning('请选择仓库和物料')
    return
  }
  const minText = form.min_qty.trim()
  const min = Number(minText)
  if (!minText || !Number.isFinite(min) || min < 0) {
    ElMessage.warning('最低阈值必须是不小于 0 的数字')
    return
  }
  const maxText = form.max_qty.trim()
  let max: number | null = null
  if (maxText) {
    max = Number(maxText)
    if (!Number.isFinite(max) || max < 0) {
      ElMessage.warning('最高阈值必须是不小于 0 的数字')
      return
    }
    if (max < min) {
      ElMessage.warning('最高阈值不能小于最低阈值')
      return
    }
  }
  saving.value = true
  try {
    const key = saveIdempotencyKey.value
    await inventoryApi.saveAlertRule(
      {
        warehouse_id: form.warehouse_id,
        material_id: form.material_id,
        min_qty: minText,
        max_qty: maxText ? maxText : null,
        active: form.active
      },
      key
    )
    if (saveIdempotencyKey.value === key) saveIdempotencyKey.value = ''
    ElMessage.success('预警规则已保存')
    dialogVisible.value = false
    await Promise.all([loadRules(), loadAlerts()])
  } catch (error) {
    if (!shouldRetainIdempotencyKey(error)) saveIdempotencyKey.value = newIdempotencyKey()
    ElMessage.error(error instanceof Error ? error.message : '保存预警规则失败')
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadAlerts(), loadRules(), loadOptions()])
})
</script>

<style scoped>
.toolbar {
  display: flex;
  gap: 8px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.toolbar__select {
  width: 150px;
}

.toolbar__select--wide {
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
</style>
