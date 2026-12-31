<template>
  <div>
    <PageHeader
      title="工作台"
      description="订单、库存与财务摘要（按当前权限与数据范围实时计算）"
    >
      <el-button :loading="loading" @click="loadSummary">刷新</el-button>
    </PageHeader>

    <el-alert v-if="error" type="error" :closable="false" show-icon class="dashboard-alert">
      <template #title>加载经营指标失败</template>
      <span>{{ error }}</span>
      <el-button link type="primary" :disabled="loading" @click="loadSummary">重试</el-button>
    </el-alert>

    <template v-else>
      <div v-if="summary" class="dashboard__meta">
        统计月份：{{ summary.month }} · 数据更新时间：{{ formatDateTime(summary.generated_at) }}
      </div>

      <div v-loading="loading" class="dashboard">
        <el-empty
          v-if="summary && !hasBusinessCards && !loading"
          description="暂无可查看的经营指标"
          :image-size="80"
        />

        <el-row v-if="summary" :gutter="16">
          <el-col v-if="summary.sales_orders" :xs="24" :sm="12" :lg="6">
            <el-card shadow="never" class="metric">
              <p class="metric__label">销售订单（本月）</p>
              <p class="metric__value">
                {{ summary.sales_orders.count }} <small>单</small>
              </p>
              <p class="metric__hint">
                含税金额（本位币） {{ formatAmount(summary.sales_orders.base_total) }}
              </p>
            </el-card>
          </el-col>

          <el-col v-if="summary.purchase_orders" :xs="24" :sm="12" :lg="6">
            <el-card shadow="never" class="metric">
              <p class="metric__label">采购订单（本月）</p>
              <p class="metric__value">
                {{ summary.purchase_orders.count }} <small>单</small>
              </p>
              <p class="metric__hint">
                含税金额（本位币） {{ formatAmount(summary.purchase_orders.base_total) }}
              </p>
            </el-card>
          </el-col>

          <el-col v-if="summary.inventory" :xs="24" :sm="12" :lg="6">
            <el-card shadow="never" class="metric">
              <p class="metric__label">库存</p>
              <p class="metric__value">
                {{ summary.inventory.material_count }} <small>种在库物料</small>
              </p>
              <p class="metric__hint">
                库存价值（本位币） {{ formatAmount(summary.inventory.total_value) }}
              </p>
            </el-card>
          </el-col>

          <el-col v-if="summary.inventory_alerts" :xs="24" :sm="12" :lg="6">
            <el-card shadow="never" class="metric">
              <p class="metric__label">库存预警</p>
              <p class="metric__value">
                {{ summary.inventory_alerts.open_count }} <small>条</small>
              </p>
              <p class="metric__hint">当前未处理预警</p>
            </el-card>
          </el-col>

          <el-col v-if="finance" :xs="24" :lg="24">
            <el-card shadow="never" class="finance-card">
              <template #header>
                <div class="finance-card__header">
                  <span>财务</span>
                  <small class="muted">未结应收/应付与本月收付款（本位币）</small>
                </div>
              </template>

              <p v-if="financeEmpty" class="metric__hint metric__hint--hidden">
                金额按字段权限隐藏
              </p>

              <div v-else class="finance-grid">
                <template v-if="showInvoiceMetrics">
                  <div class="finance-item">
                    <p class="finance-item__label">未结应收</p>
                    <p class="finance-item__value">{{ formatAmount(finance.ar_outstanding) }}</p>
                  </div>
                  <div class="finance-item">
                    <p class="finance-item__label">未结应付</p>
                    <p class="finance-item__value">{{ formatAmount(finance.ap_outstanding) }}</p>
                  </div>
                </template>

                <template v-if="showPaymentMetrics">
                  <div class="finance-item">
                    <p class="finance-item__label">本月收款</p>
                    <p class="finance-item__value">
                      {{ displayMetric(finance.receipt_count) }} <small>笔</small>
                    </p>
                    <p class="finance-item__hint">
                      金额 {{ formatAmount(finance.receipts_base) }}
                    </p>
                  </div>
                  <div class="finance-item">
                    <p class="finance-item__label">本月付款</p>
                    <p class="finance-item__value">
                      {{ displayMetric(finance.payment_count) }} <small>笔</small>
                    </p>
                    <p class="finance-item__hint">
                      金额 {{ formatAmount(finance.payments_base) }}
                    </p>
                  </div>
                </template>
              </div>
            </el-card>
          </el-col>
        </el-row>
      </div>
    </template>

    <el-row :gutter="16" class="delivery-row">
      <el-col :xs="24" :sm="12" :lg="6">
        <el-card shadow="never" class="metric">
          <p class="metric__label">交付模式</p>
          <p class="metric__value">{{ appStore.deliveryModeLabel }}</p>
          <p class="metric__hint">同一套核心代码，SaaS / 私有化一致体验</p>
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { PageHeader } from '@mlf-erp/ui'
import { dashboardApi, type DashboardSummary } from '@mlf-erp/sdk'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'

const appStore = useAppStore()
const authStore = useAuthStore()

const summary = ref<DashboardSummary | null>(null)
const loading = ref(false)
const error = ref('')
let requestSeq = 0

const finance = computed(() => summary.value?.finance ?? null)
const hasInvoiceKeys = computed(() => {
  const data = finance.value
  if (!data) return false
  return data.ar_outstanding !== undefined || data.ap_outstanding !== undefined
})
const hasPaymentKeys = computed(() => {
  const data = finance.value
  if (!data) return false
  return (
    data.receipt_count !== undefined ||
    data.receipts_base !== undefined ||
    data.payment_count !== undefined ||
    data.payments_base !== undefined
  )
})
const financeEmpty = computed(
  () => finance.value !== null && !hasInvoiceKeys.value && !hasPaymentKeys.value
)
const showInvoiceMetrics = computed(
  () => finance.value !== null && authStore.hasPermission('finance.invoice.read')
)
const showPaymentMetrics = computed(
  () => finance.value !== null && authStore.hasPermission('finance.payment.read')
)
const hasBusinessCards = computed(() => {
  const data = summary.value
  if (!data) return false
  return Boolean(
    data.sales_orders ||
      data.purchase_orders ||
      data.inventory ||
      data.inventory_alerts ||
      data.finance
  )
})

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function formatDateTime(value: string | null | undefined): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`
}

function displayMetric(value: string | number | undefined | null): string {
  if (value === undefined || value === null) return '按字段权限隐藏'
  return String(value)
}

function formatAmount(value: string | undefined | null): string {
  if (value === undefined || value === null) return '按字段权限隐藏'
  if (value === '***') return '***'
  const trimmed = value.trim()
  const match = /^(-?)(\d+)(\.\d+)?$/.exec(trimmed)
  if (!match) return trimmed
  const grouped = match[2].replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  return `${match[1]}${grouped}${match[3] ?? ''}`
}

async function loadSummary() {
  const request = ++requestSeq
  loading.value = true
  error.value = ''
  try {
    const data = await dashboardApi.summary()
    if (request !== requestSeq) return
    summary.value = data
  } catch (err) {
    if (request !== requestSeq) return
    error.value = err instanceof Error ? err.message : '加载经营指标失败'
    summary.value = null
  } finally {
    if (request === requestSeq) {
      loading.value = false
    }
  }
}

watch(
  () => authStore.permissionVersion,
  () => {
    void loadSummary()
  }
)

onMounted(() => {
  void loadSummary()
})
</script>

<style scoped>
.dashboard-alert {
  margin-bottom: 16px;
}

.dashboard__meta {
  margin: 0 0 12px;
  color: #64748b;
  font-size: 12px;
}

.dashboard {
  min-height: 180px;
}

.metric {
  height: 100%;
  margin-bottom: 16px;
}

.metric__label {
  margin: 0;
  color: #64748b;
  font-size: 13px;
}

.metric__value {
  margin: 10px 0 4px;
  color: #0f172a;
  font-size: 26px;
  font-weight: 600;
}

.metric__value small {
  color: #64748b;
  font-size: 13px;
  font-weight: 400;
}

.metric__hint {
  margin: 0;
  color: #94a3b8;
  font-size: 12px;
}

.metric__hint--hidden {
  color: #b45309;
}

.finance-card {
  margin-bottom: 16px;
}

.finance-card__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.muted {
  color: #64748b;
  font-size: 12px;
}

.finance-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 12px;
}

.finance-item {
  padding: 10px 12px;
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  background: #f8fafc;
}

.finance-item__label {
  margin: 0;
  color: #64748b;
  font-size: 12px;
}

.finance-item__value {
  margin: 8px 0 4px;
  color: #0f172a;
  font-size: 20px;
  font-weight: 600;
  word-break: break-all;
}

.finance-item__value small {
  color: #64748b;
  font-size: 12px;
  font-weight: 400;
}

.finance-item__hint {
  margin: 0;
  color: #94a3b8;
  font-size: 12px;
  word-break: break-all;
}

.delivery-row {
  margin-top: 4px;
}
</style>
