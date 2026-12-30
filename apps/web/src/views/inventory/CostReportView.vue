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
              <span v-if="authStore.canReadField('inventory.balance', 'avg_cost')">
                存货估值合计：{{ formatMoney(valuationTotalValue) }}
              </span>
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
              <el-table-column
                v-if="authStore.canReadField('inventory.balance', 'avg_cost')"
                label="均价"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatQty(row.avg_cost) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.balance', 'avg_cost')"
                label="价值"
                width="150"
                align="right"
              >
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
              <span v-if="authStore.canReadField('inventory.transaction', 'amount')">
                发货成本合计：{{ formatMoney(cogsTotalCost) }}
              </span>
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
                label="成本金额"
                width="150"
                align="right"
              >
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
                <el-descriptions-item
                  v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                  label="存货估值合计"
                >
                  {{ formatMoney(reconciliation.inventory_value) }}
                </el-descriptions-item>
                <el-descriptions-item
                  v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                  label="GL 库存余额"
                >
                  {{ formatMoney(reconciliation.gl_balance) }}
                </el-descriptions-item>
                <el-descriptions-item
                  v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                  label="差额"
                >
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
                <el-table-column
                  v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                  label="存货估值"
                  width="160"
                  align="right"
                >
                  <template #default="{ row }">{{ formatMoney(row.inventory_value) }}</template>
                </el-table-column>
                <el-table-column
                  v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                  label="GL 余额"
                  width="160"
                  align="right"
                >
                  <template #default="{ row }">{{ formatMoney(row.gl_balance) }}</template>
                </el-table-column>
                <el-table-column
                  v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                  label="差额"
                  width="160"
                  align="right"
                >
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

        <el-tab-pane label="月结成本" name="periods">
          <div class="toolbar">
            <el-select v-model="costPeriodYear" class="toolbar__filter" @change="loadCostPeriods">
              <el-option
                v-for="year in costPeriodYears"
                :key="year"
                :label="`${year} 年`"
                :value="year"
              />
            </el-select>
            <el-button type="primary" plain :disabled="costPeriodsLoading" @click="loadCostPeriods">
              刷新期间
            </el-button>
            <template v-if="canCloseCostPeriod">
              <el-select v-model="closeMonth" class="toolbar__filter" placeholder="选择月份">
                <el-option v-for="month in 12" :key="month" :label="`${month} 月`" :value="month" />
              </el-select>
              <el-button type="warning" :loading="closing" :disabled="closing" @click="closeCostPeriod()">
                关闭 {{ costPeriodYear }} 年 {{ closeMonth }} 月
              </el-button>
            </template>
          </div>

          <el-alert type="info" :closable="false" show-icon class="report-alert">
            <span>
              月结成本按库存流水重建；已关闭期间将锁账，期间内发货、收货、退货和成本调整会被拒绝，需先重开。
            </span>
          </el-alert>

          <el-alert v-if="costPeriodsError" type="error" :closable="false" show-icon class="report-alert">
            <span>月结成本加载失败：{{ costPeriodsError }}</span>
            <el-button link type="primary" :disabled="costPeriodsLoading" @click="loadCostPeriods">
              重试
            </el-button>
          </el-alert>

          <template v-else>
            <div class="summary">
              <span>期间数：{{ costPeriodRows.length }}</span>
              <span>已关闭：{{ closedPeriodCount }}</span>
            </div>

            <el-table
              v-if="costPeriodsLoading || costPeriodRows.length > 0"
              v-loading="costPeriodsLoading"
              :data="costPeriodRows"
              border
              stripe
            >
              <el-table-column label="月份" width="90">
                <template #default="{ row }">
                  {{ row.year }}-{{ String(row.month).padStart(2, '0') }}
                </template>
              </el-table-column>
              <el-table-column label="状态" width="90">
                <template #default="{ row }">
                  <el-tag :type="row.status === 'closed' ? 'success' : 'warning'" size="small">
                    {{ row.status === 'closed' ? '已关闭' : '开放' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="期初"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.opening_value) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="入库"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.inbound_value) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="出库"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.outbound_value) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="调整"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.adjustment_value) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="期末"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.closing_value) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="COGS"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.cogs_amount) }}</template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="库存差异"
                width="130"
                align="right"
              >
                <template #default="{ row }">
                  <el-tag :type="differenceTag(row.inventory_difference)" size="small">
                    {{ formatMoney(row.inventory_difference) }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="COGS 差异"
                width="130"
                align="right"
              >
                <template #default="{ row }">
                  <el-tag :type="differenceTag(row.cogs_difference)" size="small">
                    {{ formatMoney(row.cogs_difference) }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column
                v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                label="差异金额"
                width="130"
                align="right"
              >
                <template #default="{ row }">{{ formatMoney(row.variance_amount) }}</template>
              </el-table-column>
              <el-table-column label="差异凭证" width="170">
                <template #default="{ row }">{{ row.variance_voucher_code || '-' }}</template>
              </el-table-column>
              <el-table-column label="冲回凭证" width="170">
                <template #default="{ row }">{{ row.reversal_voucher_code || '-' }}</template>
              </el-table-column>
              <el-table-column label="关闭时间" min-width="180">
                <template #default="{ row }">{{ formatDateTime(row.closed_at) }}</template>
              </el-table-column>
              <el-table-column label="操作" width="150" fixed="right">
                <template #default="{ row }">
                  <el-button link type="primary" @click="openCostPeriodDetail(row)">详情</el-button>
                  <el-button
                    v-if="canCloseCostPeriod && row.status === 'open'"
                    link
                    type="warning"
                    @click="closeCostPeriod(row.year, row.month)"
                  >
                    关闭
                  </el-button>
                </template>
              </el-table-column>
            </el-table>
            <el-empty v-else description="暂无月结成本数据" :image-size="80" />
          </template>

          <el-drawer v-model="costPeriodDetailVisible" title="月结成本详情" size="75%" destroy-on-close>
            <div v-loading="costPeriodDetailLoading" class="period-detail">
              <el-alert
                v-if="costPeriodDetailError"
                type="error"
                :closable="false"
                show-icon
                class="report-alert"
              >
                <span>月结成本详情加载失败：{{ costPeriodDetailError }}</span>
              </el-alert>

              <template v-if="costPeriodDetail">
                <div class="period-detail__header">
                  <div class="period-detail__title">
                    {{ costPeriodDetail.year }} 年 {{ costPeriodDetail.month }} 月
                    <el-tag
                      :type="costPeriodDetail.status === 'closed' ? 'success' : 'warning'"
                      size="small"
                    >
                      {{ costPeriodDetail.status === 'closed' ? '已关闭' : '开放' }}
                    </el-tag>
                  </div>
                  <el-button
                    v-if="canCloseCostPeriod && costPeriodDetail.status === 'closed'"
                    type="warning"
                    plain
                    @click="openReopenDialog(costPeriodDetail)"
                  >
                    重开期间
                  </el-button>
                </div>

                <el-alert
                  v-if="costPeriodDetail.status === 'closed'"
                  type="warning"
                  :closable="false"
                  show-icon
                  class="report-alert"
                  title="该期间已锁账，库存反写（发货、收货、退货、成本调整）将被拒绝，需先重开。"
                />

                <el-descriptions :column="3" border class="period-detail__summary">
                  <el-descriptions-item label="期间">
                    {{ costPeriodDetail.period_start }} ~ {{ costPeriodDetail.period_end }}
                  </el-descriptions-item>
                  <el-descriptions-item label="关闭时间">
                    {{ formatDateTime(costPeriodDetail.closed_at) }}
                  </el-descriptions-item>
                  <el-descriptions-item label="关闭人">
                    {{ costPeriodDetail.closed_by || '-' }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="期初价值"
                  >
                    {{ formatMoney(costPeriodDetail.opening_value) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="入库价值"
                  >
                    {{ formatMoney(costPeriodDetail.inbound_value) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="出库价值"
                  >
                    {{ formatMoney(costPeriodDetail.outbound_value) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="调整价值"
                  >
                    {{ formatMoney(costPeriodDetail.adjustment_value) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="期末价值"
                  >
                    {{ formatMoney(costPeriodDetail.closing_value) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="COGS"
                  >
                    {{ formatMoney(costPeriodDetail.cogs_amount) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="GL 库存余额"
                  >
                    {{ formatMoney(costPeriodDetail.gl_inventory_value) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="GL COGS"
                  >
                    {{ formatMoney(costPeriodDetail.gl_cogs_amount) }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="库存差异"
                  >
                    <el-tag :type="differenceTag(costPeriodDetail.inventory_difference)" size="small">
                      {{ formatMoney(costPeriodDetail.inventory_difference) }}
                    </el-tag>
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="COGS 差异"
                  >
                    <el-tag :type="differenceTag(costPeriodDetail.cogs_difference)" size="small">
                      {{ formatMoney(costPeriodDetail.cogs_difference) }}
                    </el-tag>
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="差异金额"
                  >
                    {{ formatMoney(costPeriodDetail.variance_amount) }}
                  </el-descriptions-item>
                  <el-descriptions-item label="差异凭证">
                    {{ costPeriodDetail.variance_voucher_code || '-' }}
                  </el-descriptions-item>
                  <el-descriptions-item label="冲回凭证">
                    {{ costPeriodDetail.reversal_voucher_code || '-' }}
                  </el-descriptions-item>
                  <el-descriptions-item
                    v-if="costPeriodDetail.reopen_reason"
                    label="重开原因"
                    :span="2"
                  >
                    {{ costPeriodDetail.reopen_reason }}
                  </el-descriptions-item>
                </el-descriptions>

                <div class="period-detail__note">
                  差异金额为期末存货价值与 GL 库存余额之差：正数表示存货价值高于 GL，关闭时补记存货（借记 1405）并贷记成本调整；负数表示存货价值低于 GL，关闭时冲减存货（贷记 1405）并借记成本调整。重开期间会生成冲回凭证，方向与关闭时相反。
                </div>

                <el-table :data="costPeriodDetail.lines ?? []" border stripe show-overflow-tooltip>
                  <el-table-column prop="warehouse_name" label="仓库" min-width="140" />
                  <el-table-column label="物料" min-width="200">
                    <template #default="{ row }">
                      {{ row.material_code }} {{ row.material_name }}
                    </template>
                  </el-table-column>
                  <el-table-column label="期初数量" width="120" align="right">
                    <template #default="{ row }">{{ formatQty(row.opening_qty) }}</template>
                  </el-table-column>
                  <el-table-column
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="期初价值"
                    width="120"
                    align="right"
                  >
                    <template #default="{ row }">{{ formatMoney(row.opening_value) }}</template>
                  </el-table-column>
                  <el-table-column label="入库数量" width="120" align="right">
                    <template #default="{ row }">{{ formatQty(row.inbound_qty) }}</template>
                  </el-table-column>
                  <el-table-column
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="入库价值"
                    width="120"
                    align="right"
                  >
                    <template #default="{ row }">{{ formatMoney(row.inbound_value) }}</template>
                  </el-table-column>
                  <el-table-column label="出库数量" width="120" align="right">
                    <template #default="{ row }">{{ formatQty(row.outbound_qty) }}</template>
                  </el-table-column>
                  <el-table-column
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="出库价值"
                    width="120"
                    align="right"
                  >
                    <template #default="{ row }">{{ formatMoney(row.outbound_value) }}</template>
                  </el-table-column>
                  <el-table-column
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="调整"
                    width="120"
                    align="right"
                  >
                    <template #default="{ row }">{{ formatMoney(row.adjustment_value) }}</template>
                  </el-table-column>
                  <el-table-column label="期末数量" width="120" align="right">
                    <template #default="{ row }">{{ formatQty(row.closing_qty) }}</template>
                  </el-table-column>
                  <el-table-column
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="期末价值"
                    width="120"
                    align="right"
                  >
                    <template #default="{ row }">{{ formatMoney(row.closing_value) }}</template>
                  </el-table-column>
                  <el-table-column
                    v-if="authStore.canReadField('inventory.cost_adjustment', 'total_amount')"
                    label="COGS"
                    width="120"
                    align="right"
                  >
                    <template #default="{ row }">{{ formatMoney(row.cogs_amount) }}</template>
                  </el-table-column>
                </el-table>
                <el-empty
                  v-if="(costPeriodDetail.lines ?? []).length === 0"
                  description="暂无期间明细"
                  :image-size="80"
                />
              </template>
              <el-empty
                v-else-if="!costPeriodDetailLoading && !costPeriodDetailError"
                description="暂无期间数据"
                :image-size="80"
              />
            </div>
          </el-drawer>

          <el-dialog
            v-model="reopenDialogVisible"
            title="重开成本期间"
            width="480px"
            :show-close="!reopening"
            :close-on-click-modal="!reopening"
          >
            <el-form label-width="90px">
              <el-form-item label="期间">
                {{ reopenTarget ? `${reopenTarget.year} 年 ${reopenTarget.month} 月` : '-' }}
              </el-form-item>
              <el-form-item label="重开原因" required>
                <el-input
                  v-model="reopenReason"
                  type="textarea"
                  :rows="4"
                  maxlength="500"
                  show-word-limit
                  placeholder="请输入重开原因（必填）"
                />
              </el-form-item>
            </el-form>
            <template #footer>
              <el-button :disabled="reopening" @click="reopenDialogVisible = false">取消</el-button>
              <el-button
                type="warning"
                :loading="reopening"
                :disabled="reopening || !reopenReason.trim()"
                @click="submitReopen"
              >
                确认重开
              </el-button>
            </template>
          </el-dialog>
        </el-tab-pane>
      </el-tabs>
    </el-card>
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
  type ApprovalPendingResponse,
  type CostPeriod,
  type InventoryCOGS,
  type InventoryReconciliation,
  type InventoryValuation,
  type Material,
  type Warehouse
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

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

const authStore = useAuthStore()
const canCloseCostPeriod = computed(() => authStore.hasPermission('inventory.cost.close'))

const costPeriodNow = new Date()
const costPeriodYear = ref(costPeriodNow.getUTCFullYear())
const costPeriodYears = Array.from(
  { length: 11 },
  (_, index) => costPeriodNow.getUTCFullYear() - 5 + index
)
const closeMonth = ref(costPeriodNow.getUTCMonth() + 1)
const costPeriodRows = ref<CostPeriod[]>([])
const costPeriodsLoading = ref(false)
const costPeriodsLoaded = ref(false)
const costPeriodsError = ref('')
const closedPeriodCount = computed(
  () => costPeriodRows.value.filter((item) => item.status === 'closed').length
)
const closing = ref(false)
let costPeriodsRequest = 0

const costPeriodDetailVisible = ref(false)
const costPeriodDetail = ref<CostPeriod | null>(null)
const costPeriodDetailLoading = ref(false)
const costPeriodDetailError = ref('')
let costPeriodDetailRequest = 0

const reopenDialogVisible = ref(false)
const reopenTarget = ref<CostPeriod | null>(null)
const reopenReason = ref('')
const reopening = ref(false)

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

function padMonth(value: number) {
  return String(value).padStart(2, '0')
}

function costPeriodErrorMessage(reason: unknown, fallback: string) {
  if (
    reason instanceof ApiError &&
    (reason.code === 'COST_PERIOD_CLOSED' || reason.code === 'PERIOD_CLOSED')
  ) {
    return `${reason.message || '期间已关闭'}（成本或 GL 期间已关闭，请先重开期间；库存反写已被拒绝）`
  }
  return reason instanceof Error ? reason.message : fallback
}

function differenceTag(value: string): 'success' | 'danger' | 'info' {
  if (value === '***') return 'info'
  return Number(value) === 0 ? 'success' : 'danger'
}

function isPendingApproval(
  result: CostPeriod | ApprovalPendingResponse
): result is ApprovalPendingResponse {
  return (
    'approval_pending' in result &&
    result.approval_pending === true &&
    result.status === 'pending_approval'
  )
}

async function loadCostPeriods() {
  const request = ++costPeriodsRequest
  costPeriodsLoading.value = true
  costPeriodsError.value = ''
  try {
    const result = await inventoryApi.costPeriods({ year: costPeriodYear.value })
    if (request !== costPeriodsRequest) return
    costPeriodRows.value = result.items
    costPeriodsLoaded.value = true
  } catch (error) {
    if (request !== costPeriodsRequest) return
    costPeriodsError.value = costPeriodErrorMessage(error, '加载月结成本失败')
  } finally {
    if (request === costPeriodsRequest) {
      costPeriodsLoading.value = false
    }
  }
}

async function openCostPeriodDetail(period: CostPeriod) {
  costPeriodDetailVisible.value = true
  const request = ++costPeriodDetailRequest
  costPeriodDetailLoading.value = true
  costPeriodDetailError.value = ''
  costPeriodDetail.value = null
  try {
    const result = await inventoryApi.costPeriod(period.id)
    if (request !== costPeriodDetailRequest) return
    costPeriodDetail.value = result
  } catch (error) {
    if (request !== costPeriodDetailRequest) return
    costPeriodDetailError.value = costPeriodErrorMessage(error, '加载月结成本详情失败')
  } finally {
    if (request === costPeriodDetailRequest) {
      costPeriodDetailLoading.value = false
    }
  }
}

async function reloadCostPeriodDetail(periodID: string) {
  if (!costPeriodDetailVisible.value || costPeriodDetail.value?.id !== periodID) return
  const request = ++costPeriodDetailRequest
  costPeriodDetailLoading.value = true
  costPeriodDetailError.value = ''
  try {
    const result = await inventoryApi.costPeriod(periodID)
    if (request !== costPeriodDetailRequest) return
    costPeriodDetail.value = result
  } catch (error) {
    if (request !== costPeriodDetailRequest) return
    costPeriodDetailError.value = costPeriodErrorMessage(error, '加载月结成本详情失败')
  } finally {
    if (request === costPeriodDetailRequest) {
      costPeriodDetailLoading.value = false
    }
  }
}

async function closeCostPeriod(year = costPeriodYear.value, month = closeMonth.value) {
  const existing = costPeriodRows.value.find(
    (item) => item.year === year && item.month === month
  )
  const wasClosed = existing?.status === 'closed'
  try {
    await ElMessageBox.confirm(
      `确认关闭 ${year}-${padMonth(month)} 成本期间？关闭后该期间库存反写将被拒绝；重复关闭会幂等返回现有快照。`,
      '关闭成本期间',
      { type: 'warning' }
    )
  } catch {
    return
  }
  closing.value = true
  try {
    const result = await inventoryApi.closeCostPeriod({ year, month })
    const varianceMessage = result.variance_voucher_code
      ? `已生成差异凭证 ${result.variance_voucher_code}`
      : '差异在容差内，无凭证'
    ElMessage.success(
      wasClosed
        ? `${year}-${padMonth(month)} 已关闭，已幂等返回现有成本快照；${varianceMessage}`
        : `${year}-${padMonth(month)} 成本期间已关闭，期间已锁账；${varianceMessage}`
    )
    if (costPeriodDetail.value?.id === result.id) {
      costPeriodDetail.value = result
    }
    await loadCostPeriods()
  } catch (error) {
    ElMessage.error(costPeriodErrorMessage(error, '关闭成本期间失败'))
  } finally {
    closing.value = false
  }
}

function openReopenDialog(period: CostPeriod | null) {
  if (!period) return
  reopenTarget.value = period
  reopenReason.value = ''
  reopenDialogVisible.value = true
}

async function submitReopen() {
  if (!reopenTarget.value) return
  const reason = reopenReason.value.trim()
  if (!reason) {
    ElMessage.warning('重开原因必填')
    return
  }
  reopening.value = true
  const targetID = reopenTarget.value.id
  try {
    const result = await inventoryApi.reopenCostPeriod(targetID, { reason })
    if (isPendingApproval(result)) {
      reopenDialogVisible.value = false
      reopenTarget.value = null
      reopenReason.value = ''
      ElMessage.success('已提交成本期间重开审批，审批通过后执行')
      await reloadCostPeriodDetail(targetID)
      await loadCostPeriods()
      return
    }
    if (costPeriodDetail.value?.id === result.id) {
      costPeriodDetail.value = result
    }
    reopenDialogVisible.value = false
    reopenTarget.value = null
    reopenReason.value = ''
    ElMessage.success(
      result.reversal_voucher_code
        ? `成本期间已重开，期间库存反写已恢复；已冲回差异凭证 ${result.reversal_voucher_code}`
        : '成本期间已重开，期间库存反写已恢复'
    )
    await loadCostPeriods()
  } catch (error) {
    ElMessage.error(costPeriodErrorMessage(error, '重开成本期间失败'))
  } finally {
    reopening.value = false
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
  if (name === 'periods' && !costPeriodsLoaded.value && !costPeriodsLoading.value) {
    loadCostPeriods()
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

.period-detail {
  min-height: 140px;
}

.period-detail__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.period-detail__title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 16px;
  font-weight: 600;
}

.period-detail__summary {
  margin-bottom: 16px;
}

.period-detail__note {
  margin-bottom: 16px;
  color: #b45309;
  font-size: 13px;
}
</style>
