# Stage 4F-1 设计规格：核心报表中心与对账

> 日期：2026-12-31
> 阶段：Stage 4F-1（核心报表中心；4F-2 预留定时导出、报表定义持久化、真实 Dashboard 指标）
> 依赖：Stage 4C/4D（成本、库龄、批次）、Stage 4E（字段权限/数据范围/权限版本）
> 基线分支：`stage-4f-1-core-reporting`（基于 `stage-4e-fine-grained-permissions`）

## 1. 目标与范围

### 1.1 目标

按路线图 Stage 4F 建立核心报表中心与对账能力：代码登记式 `reporting` 模块提供销售/采购/库存/账龄/子账-总账对账等核心报表，统一支持筛选参数、分页、钻取、字段级权限、数据范围与 CSV/XLSX 导出；报表合计与对应子账/GL 对账口径一致，导出文件与页面展示一致；前端新增报表中心页面并复用既有 VAT 汇总/财务报表页面。

### 1.2 范围

- 新增 `internal/modules/reporting` 模块（`domain`、`app`、`http`、`infra/postgres`）。
- 迁移 38：新增 `report.read`、`report.export` 两个系统权限并授予 admin 角色；补充报表查询所需复合索引；`cmd/seed`、`cmd/demo` 同步权限。
- 核心报表（代码内置目录，共 11 个目录项）：
  1. `sales-summary` 销售汇总（按月+客户）
  2. `sales-detail` 销售明细（发货/退货行级）
  3. `sales-gross-profit` 销售毛利（按月+客户+物料）
  4. `purchase-summary` 采购汇总（按月+供应商）
  5. `purchase-detail` 采购明细（收货/退货行级）
  6. `inventory-balance` 库存余额
  7. `inventory-transactions` 库存流水
  8. `inventory-aging` 库存库龄
  9. `ar-aging` 应收账龄
  10. `ap-aging` 应付账龄（与 AR 同一实现族，`invoice_type` 区分）
  11. `subledger-gl-reconciliation` 子账-总账对账（AR/AP/存货）
- 统一 API：目录、元数据、数据查询、CSV/XLSX 导出、筛选选项。
- SDK `reportingApi` 与二进制下载；OpenAPI 1.13.0；报表中心页面 `/reports`、菜单与路由权限、动态筛选/表格/合计/分页/导出/钻取/空态与错误态；`check-frontend` 同步。
- 复用：VAT 汇总（`/finance/reports/vat-summary`）与财务报表（`/finance/reports/*` 与 `ReportView.vue`）继续由现有模块提供，报表中心提供入口链接，不重复实现。Dashboard 真实指标不在 4F-1 范围。

### 1.3 非目标

- 自助 BI/拖拽分析、图表大屏、跨租户合并报表。
- 报表定义持久化 CRUD、保存筛选方案、定时导出任务/worker、导出文件对象存储（属于 4F-2）。
- 发票行级明细/手工开票改造；账龄/对账按现有发票表头金额计算。
- 现有 VAT/财务报表的新增导出；4F-1 导出只覆盖 `reporting` 报表目录。
- ABAC、记录级 ACL。

## 2. 通用约定

- 金额：API 返回字符串，固定 4 位小数（`decimal` 计算，禁止 float）；数量固定 6 位小数；单价（`unit_price`）固定 4 位小数；单位成本/平均成本（`unit_cost`、`avg_cost`）固定 6 位小数；百分比固定 2 位小数（如 `"23.45"`）；计数/天数整数。数据库 `numeric` 列以 SQL `round(...)` 后 `::text` 输出，保证固定小数位。
- 日期：请求参数 `YYYY-MM-DD`；月份列 `YYYY-MM`；响应日期 `YYYY-MM-DD`，时间 `RFC3339` 字符串。
- 本设计所有汇总金额均为**本位币**（`base_*`），以对齐总账；多币种单据金额均已由现有业务表存储本位币金额。
- 数据范围：所有报表 SQL 复用 `scope.Filter`，按各源单据/余额表的 `org_id` 应用与现有模块一致的 `all/self/dept/company` 过滤（`dept/company` 使用组织 `path` 前缀；空路径或未知范围返回空集）。
- 字段权限：报表服务在返回前基于 `fieldperm.AccessFrom(ctx)` 对列/单元格/合计应用保护；上下文缺失时按默认拒绝处理（安全优先）。
  - `ReadAllow`：保留列与值（含合计）。
  - `ReadMask`：保留列，单元格与合计返回 `"***"`；不按隐藏金额排序（见各报表排序）。
  - `ReadDeny`：从元数据列、数据行 key、合计及导出表头/行中完全省略。
- 只使用未被字段权限隐藏的值参与排序；排序键固定为业务键（月份、编码、日期、单据号等），不按受保护金额排序。
- 元数据/数据 response 均不返回被拒绝列的 key 与值；`totals` 只包含可见列。
- 编码：`reporting` 报表 key 为小写短横线；模块目录名称 `reporting`。

## 3. 报表目录与口径

### 3.1 通用参数与校验

- 分页参数：`page`（默认 1，最小 1）、`page_size`（默认 20，范围 1–200）；`page < 1`、`page_size < 1` 或 `page_size > 200` 返回 400 `BAD_REQUEST`。
- 日期/截止日期：非法格式或 `start_date > end_date` 返回 400 `BAD_REQUEST`。
- 可选 UUID 参数（`customer_id`/`supplier_id`/`partner_id`/`warehouse_id`/`material_id`）：非法 UUID 返回 400 `BAD_REQUEST`；大小写规范化；合法但不存在的 UUID 返回空结果/零合计（不返回 404）。
- 未知报表 key 返回 404 `NOT_FOUND`；非法 `doc_type`/`direction`/`format` 返回 400 `BAD_REQUEST`。
- 日期默认值（仅摘要类报表）：`sales-summary`、`sales-gross-profit`、`purchase-summary` 未传日期时默认 `start_date`=当月 1 日、`end_date`=服务器当前日期（与既有财务报表默认一致）；明细/流水/余额/账龄/对账报表日期参数可选，未传则不按日期过滤（账龄/对账 `as_of` 默认当天）。
- 所有报表数据查询均按数据范围过滤后再计算合计与分页；`totals` 为全部筛选结果（非当前页）合计；`total` 为筛选后行数。

### 3.2 报表定义

#### 3.2.1 `sales-summary` 销售汇总

- 分类：销售。参数：`start_date`、`end_date`、`customer_id`（可选）。
- 粒度：按 `month`（发货月份/退货月份）+ 客户；日期分别按 `sales_shipments.shipment_date` 与 `sales_returns.return_date` 落在日期范围过滤，仅 `status='posted'`。
- 列：`month`、`customer_code`、`customer_name`、`shipment_count`、`shipment_base_net`、`shipment_base_tax`、`shipment_base_total`、`return_count`、`return_base_net`、`return_base_tax`、`return_base_total`、`net_sales_base`（= `shipment_base_net - return_base_net`）。（`customer_id` 仅用于内部聚合与钻取参数，不作为展示列。）
- 字段保护：无（销售单据金额不属于 Stage 4E 受保护字段；仅成本/贷项等受保护，汇总不含成本/贷项）。
- 排序：`month ASC, customer_code ASC`。
- 合计：所有金额与计数列求和；`totals.net_sales_base = totals.shipment_base_net - totals.return_base_net`。
- 钻取：每行 `drilldown = {report_key:"sales-detail", params:{start_date: 当月1日, end_date: 当月末日, customer_id}}`。

#### 3.2.2 `sales-detail` 销售明细

- 分类：销售。参数：`start_date`、`end_date`、`customer_id`、`warehouse_id`、`material_id`、`doc_type`（`shipment`/`return`，可选）、`keyword`（按单据号/订单号/客户名称/物料编码名称模糊匹配，不搜索受保护列）、分页。
- 粒度：`sales_shipment_lines`（`doc_type='shipment'`，日期 `sales_shipments.shipment_date`，状态 `posted`）与 `sales_return_lines`（`doc_type='return'`，日期 `sales_returns.return_date`，状态 `posted`）UNION ALL。
- 列：`date`、`doc_type`、`doc_code`、`order_code`、`customer_code`、`customer_name`、`warehouse_code`、`warehouse_name`、`material_code`、`material_name`、`quantity`、`unit_price`、`base_net`（`base_amount`）、`base_tax`（`base_tax_amount`）、`base_gross`（`base_gross_amount`）、`unit_cost`、`cost_amount`。
- 字段保护：`unit_cost → inventory.transaction.unit_cost`；`cost_amount → inventory.transaction.amount`。`unit_price`/收入金额不作为受保护字段。
- 排序：`date DESC, doc_code DESC, material_code ASC, line_id ASC`（发货行无 `line_no`；用物料编码与行 ID 稳定排序，隐藏字段不展示）。
- 合计：`quantity`、`base_net`、`base_tax`、`base_gross`、`cost_amount`（按字段策略处理）；`unit_cost` 不可加总，不出现在 totals。
- 钻取：无。

#### 3.2.3 `sales-gross-profit` 销售毛利

- 分类：销售。参数：`start_date`、`end_date`、`customer_id`、`material_id`。
- 粒度：按 `month` + 客户 + 物料汇总发货行与退货行；仅 posted。
- 列：`month`、`customer_code`、`customer_name`、`material_code`、`material_name`、`net_revenue_base`（发货 `base_amount` - 退货 `base_amount`）、`cost_base`（发货 `cost_amount` - 退货 `cost_amount`）、`gross_profit_base`（`net_revenue_base - cost_base`）、`gross_margin_pct`（`net_revenue_base = 0` 时 `"0.00"`，否则 `round(gross_profit_base / net_revenue_base * 100, 2)`）。
- 字段保护：`cost_base`、`gross_profit_base`、`gross_margin_pct` 均受 `inventory.transaction.amount` 保护（deny 时三列同时省略；mask 时三列均为 `"***"`）。`net_revenue_base` 不受保护。
- 排序：`month ASC, customer_code ASC, material_code ASC`。
- 合计：`net_revenue_base` 求和；`cost_base` 求和（受保护）；`gross_profit_base` 合计 = 合计净收入 - 合计成本（受保护）；`gross_margin_pct` 用合计值计算（受保护）。
- 钻取：每行 `drilldown = {report_key:"sales-detail", params:{start_date: 月首日, end_date: 月末日, customer_id, material_id}}`。

#### 3.2.4 `purchase-summary` 采购汇总

- 分类：采购。参数：`start_date`、`end_date`、`supplier_id`。
- 粒度：按 `month` + 供应商，`purchase_receipts.receipt_date`（status='posted'）与 `purchase_returns.return_date`（status='posted'）。
- 列：`month`、`supplier_code`、`supplier_name`、`receipt_count`、`receipt_base_net`、`receipt_base_tax`、`receipt_base_total`、`return_count`、`return_base_net`、`return_base_tax`、`return_base_total`、`net_purchase_base`（= `receipt_base_net - return_base_net`）。
- 字段保护：无。
- 排序：`month ASC, supplier_code ASC`。
- 合计：各计数/金额求和；`net_purchase_base` 按合计重算。
- 钻取：`purchase-detail`，参数 `start_date/end_date=自然月, supplier_id`。

#### 3.2.5 `purchase-detail` 采购明细

- 分类：采购。参数：`start_date`、`end_date`、`supplier_id`、`warehouse_id`、`material_id`、`doc_type`（`receipt`/`return`）、`keyword`、分页。
- 粒度：`purchase_receipt_lines`（`doc_type='receipt'`，`purchase_receipts.receipt_date`）与 `purchase_return_lines`（`doc_type='return'`，`purchase_returns.return_date`）UNION ALL，仅 posted。
- 列：`date`、`doc_type`、`doc_code`、`order_code`、`supplier_code`、`supplier_name`、`warehouse_code`、`warehouse_name`、`material_code`、`material_name`、`quantity`、`unit_price`、`base_net`、`base_tax`、`base_gross`、`unit_cost`、`cost_amount`。
- 字段保护：`unit_cost → inventory.transaction.unit_cost`；`cost_amount → inventory.transaction.amount`。
- 采购收货行不存储成本列，收货行 `unit_cost = round(base_amount / NULLIF(quantity,0), 6)`、`cost_amount = base_amount`（与收货时库存流水单位成本/金额口径一致）；退货行取 `purchase_return_lines.unit_cost` / `cost_amount`。
- 排序：`date DESC, doc_code DESC, material_code ASC, line_id ASC`（收货行无 `line_no`；用物料编码与行 ID 稳定排序）。
- 合计：`quantity`、`base_net`、`base_tax`、`base_gross`、`cost_amount`（受保护）；`unit_cost` 不可加总。
- 钻取：无。

#### 3.2.6 `inventory-balance` 库存余额

- 分类：库存。参数：`warehouse_id`、`material_id`、`keyword`（仓库/物料编码名称）、分页。
- 粒度：`inventory_balances` 按仓库+物料。
- 列：`warehouse_code`、`warehouse_name`、`material_code`、`material_name`、`on_hand`、`reserved`、`available`、`avg_cost`、`inventory_value`（= `round(on_hand * avg_cost, 4)`）。
- 字段保护：`avg_cost`、`inventory_value` 受 `inventory.balance.avg_cost` 保护（deny 同时省略；mask 均返回 `"***"`；`on_hand`/`reserved`/`available` 不受保护）。
- 排序：`warehouse_code ASC, material_code ASC`。
- 合计：`on_hand`、`reserved`、`available` 求和；`inventory_value` 求和（受保护）。
- 钻取：`inventory-transactions`，参数 `warehouse_id`、`material_id`。

#### 3.2.7 `inventory-transactions` 库存流水

- 分类：库存。参数：`start_date`、`end_date`、`warehouse_id`、`material_id`、`biz_type`、`direction`（`in`/`out`）、`keyword`（仓库/物料/单据号）、分页。
- 粒度：`inventory_transactions`；日期按 `occurred_at::date`（数据库日期）过滤。
- 列：`date`（`occurred_at` 日期或完整时间？展示日期 `YYYY-MM-DD`，排序按 `occurred_at DESC`）、`biz_type`、`biz_code`、`direction`、`warehouse_code`、`warehouse_name`、`material_code`、`material_name`、`quantity`、`unit_cost`、`amount`。
- 字段保护：`unit_cost → inventory.transaction.unit_cost`；`amount → inventory.transaction.amount`。
- 排序：`occurred_at DESC, id DESC`。
- 合计：`quantity`、`amount`（受保护）；`unit_cost` 不可加总。
- 钻取：无（可由 `inventory-balance`/`inventory-aging` 钻取进入）。

#### 3.2.8 `inventory-aging` 库存库龄

- 分类：库存。参数：`as_of`（默认当天）、`warehouse_id`、`material_id`、`keyword`、分页。
- 粒度与口径：
  - 批次管理物料（`materials.batch_managed=true` 且该仓库+物料存在正数批次余额）：`inventory_batch_balances` 中 `on_hand > 0` 的每个仓库+物料+批次一行；库龄起算日 `batch_date = inventory_batches.created_at::date`；批次号 `batch_no`。行价值 `round(batch_on_hand * avg_cost, 4)`，同一仓库+物料的最后一个批次行吸收与 `round(inventory_balances.on_hand * avg_cost, 4)` 的四舍五入尾差，保证行价值合计与库存余额价值完全一致。
  - 回退规则（保证与 `inventory-balance` 合计一致）：凡 `inventory_balances.on_hand > 0` 的仓库+物料，若物料非批次管理，或虽为批次管理但该仓库+物料没有正数批次余额行，则按库存余额生成一行：`batch_no=""`，起算日取该仓库+物料最近一次 `inventory_transactions` 中 `direction='in'` 的 `occurred_at::date`，若无入库流水则回退 `inventory_balances.updated_at::date`。批次管理物料满足数据完整性不变量（批次余额合计 = 库存余额 `on_hand`），因此批次行合计与余额一致。
  - `age_days = greatest(0, as_of - batch_date)`；分桶：`bucket_0_30`（0–30）、`bucket_31_60`（31–60）、`bucket_61_90`（61–90）、`bucket_90_plus`（>90）。
- 列：`warehouse_code`、`warehouse_name`、`material_code`、`material_name`、`batch_no`、`receipt_date`（起算日）、`age_days`、`bucket`（`0-30`/`31-60`/`61-90`/`90+`，展示用）、`on_hand`、`avg_cost`、`inventory_value`（= `round(on_hand * avg_cost, 4)`，avg_cost 取 `inventory_balances.avg_cost`）。
- 字段保护：`avg_cost`、`inventory_value` 受 `inventory.balance.avg_cost` 保护。
- 排序：`warehouse_code ASC, material_code ASC, batch_no ASC, receipt_date ASC`。
- 合计：`on_hand` 求和、`inventory_value` 求和（受保护）；合计 `on_hand` 与 `inventory_value`（允许时）必须与同筛选下 `inventory-balance` 完全一致（单据/仓库/物料维度）。
- 钻取：`inventory-transactions`，参数 `warehouse_id`、`material_id`。
- 边界：`as_of < receipt_date` 时 `age_days=0` 落 `0-30`；批次已无余额（`on_hand=0`）不返回；批次管理物料无正数批次余额时按上述回退规则以库存余额行展示（`batch_no=""`）。测试数据覆盖批次与非批次两类。

#### 3.2.9 `ar-aging` / `ap-aging` 应收/应付账龄

- 分类：财务。参数：`as_of`（默认当天）、`partner_id`、分页。
- 口径：`invoice_type='receivable'`（AR）/`'payable'`（AP）；`invoice_date <= as_of`；`status IN ('open','partially_paid')`；`outstanding_base = base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount`；仅 `outstanding_base > 0` 的发票参与。按 `partner_id` 分组（客户/供应商名称取 `partners`）。说明：`as_of` 用于过滤发票日期与计算逾期天数；发票的已付/已抵/重估金额取当前表头状态，不回溯历史日期的付款/核销时点（4F-1 已知限制）。
- 账龄：`days_overdue = as_of - due_date`；`current`（`<=0`）、`days_1_30`（1–30）、`days_31_60`（31–60）、`days_61_90`（61–90）、`days_90_plus`（>90）。
- 列：`partner_code`、`partner_name`、`invoice_count`、`current`、`days_1_30`、`days_31_60`、`days_61_90`、`days_90_plus`、`total_outstanding`（桶合计）。
- 字段保护：`current`、`days_1_30`、`days_31_60`、`days_61_90`、`days_90_plus`、`total_outstanding` 均受 `finance.invoice.total_amount` 保护；`invoice_count` 不受保护。
- 排序：`partner_code ASC`（禁止按受保护金额排序）。
- 合计：`invoice_count` 求和；金额桶及 `total_outstanding` 求和（受保护）。
- 钻取：无（后续可跳转发票列表；4F-1 不要求）。

#### 3.2.10 `subledger-gl-reconciliation` 子账-总账对账

- 分类：对账。参数：`as_of`（默认当天）。
- 固定 3 行（即使金额为 0 也返回，用于展示状态）：
  - `ar`：科目映射 `ar`（1122），`gl_amount = SUM(debit - credit)`（`gl_vouchers.status IN ('posted','reversed') AND voucher_date <= as_of`）。
    - `subledger_amount`（业务单据口径，日期 `<= as_of`，按 scope 过滤）：`SUM(receivable invoices.base_total_amount)` - `SUM(sales_return credit_notes.base_amount WHERE note_date <= as_of)` + `SUM(posted refunds of sales_return credit_notes.base_amount WHERE refund_date <= as_of)` - `SUM(receipt payments.base_amount WHERE payment_date <= as_of)`。
  - `ap`：科目映射 `ap`（2202），`gl_amount = SUM(credit - debit)`（方向为贷方余额正数，`voucher_date <= as_of`）。
    - `subledger_amount`：`SUM(payable invoices.base_total_amount)` - `SUM(purchase_return credit_notes.base_amount WHERE note_date <= as_of)` + `SUM(posted refunds of purchase_return credit_notes.base_amount WHERE refund_date <= as_of)` - `SUM(supplier payment payments.base_amount WHERE payment_date <= as_of)`。
  - `inventory`：科目映射 `inventory`（1405），`gl_amount = SUM(debit - credit)`（所有 `posted/reversed` 凭证，不做日期截止，与既有 `/inventory/reconciliation` 一致）；`subledger_amount = SUM(round(inventory_balances.on_hand * avg_cost, 4))` 当前余额（按 scope 过滤）。
- 列：`account`（`ar`/`ap`/`inventory`）、`account_code`、`account_name`、`subledger_amount`、`gl_amount`、`difference`（=`subledger_amount - gl_amount`，4 位小数）、`status`（`balanced` 若 `|difference| <= 0.01`，否则 `mismatch`）。
- 字段保护（按行）：
  - `ar`/`ap` 行的 `subledger_amount`、`gl_amount`、`difference`、`status` 受 `finance.invoice.total_amount` 保护；
  - `inventory` 行同样四列受 `inventory.balance.avg_cost` 保护；
  - 某行对应字段为 `deny` 时：该行这四列 key 全部省略；`mask` 时四列（含 `status`）返回 `"***"`；`account`/`account_code`/`account_name` 始终返回。若列在至少一行可见，则列保留，行级缺省该 key。
- 排序：`account ASC`（`ap, ar, inventory`）。
- 钻取：`ar` → `ar-aging`（params `{as_of}`）；`ap` → `ap-aging`；`inventory` → `inventory-balance`。
- 说明：GL 中的手工凭证与汇兑调整（FX revaluation/settlement）不在业务单据子账公式中，会以 `difference` 与 `mismatch` 显式呈现；这是对账报表的预期语义，测试按该公式验证。
- 报表返回的 `items` 无分页需求时按统一分页默认 page=1/page_size=20；三行均在首页。

### 3.3 报表返回结构

- `GET /api/v1/reports`：`{items:[{key,title,category,description}]}`（按 category、key 稳定排序）。
- `GET /api/v1/reports/:key`：`{key,title,category,description,params:[{name,label,type,required,default_value,options?}],columns:[{key,title,type,align,format}],exportable:boolean}`；`columns` 已按字段权限过滤（deny 列不含）。
  - `type`：`date`/`uuid`/`string`/`enum`；`columns.type`：`string`/`date`/`datetime`/`int`/`decimal`/`percent`/`status`；`align`：`left`/`right`。`exportable` 表示当前用户是否同时有 `report.read` + `report.export`（前端亦可按权限判断）。
  - 参数 `options` 用于 `enum`（如 `doc_type`：`shipment/return`、`receipt/return`；`direction`：`in/out`）。
- `GET /api/v1/reports/:key/data`：`{report_key, columns, items, total, page, page_size, totals, generated_at}`；`items` 每项为 `{...column_key: value, drilldown?: {report_key, params}}`；`totals` 为 `{...column_key: value}`（仅可见且可合计列）。
- `GET /api/v1/reports/:key/export?format=csv|xlsx`：直接返回文件二进制（非 JSON 信封）；错误时返回标准 JSON 错误信封与 4xx 状态码。导出内容：
  - 表头行：可见列的 `title`（中文）；列顺序同 metadata。
  - 数据行：全部筛选结果（不受分页限制，按报表默认排序），单元格文本与 API 返回字符串一致（包含 `"***"` 掩码值；被拒绝列不出现在表头/行中）。
  - 合计行：`"合计"` + 各可合计列合计值；若该列合计被 mask 则为 `"***"`；清单外列留空。没有合计列的报表仍输出合计行（仅第一列 `"合计"`）。
  - CSV：UTF-8 BOM + RFC4180 风格转义（`encoding/csv`），文件名 `report-<key>-<YYYYMMDD-HHMMSS>.csv`。安全防护：CSV 单元格若以 `=`、`+`、`@`、Tab、CR 开头，或以 `-` 开头但非纯有符号十进制数字（`^-?[0-9]+(\.[0-9]+)?$`），则前置单引号 `'` 以防电子表格公式注入；负数金额/数量保持原样。XLSX 单元格使用 inline string 不受公式注入影响，保持与 API 字符串完全一致。
  - XLSX：单工作表 `数据`，最小 OOXML（`[Content_Types].xml`、`_rels/.rels`、`xl/workbook.xml`、`xl/_rels/workbook.xml.rels`、`xl/worksheets/sheet1.xml`），单元格使用 inline string（与 API 字符串一致，含 `"***"`），文件名 `report-<key>-<YYYYMMDD-HHMMSS>.xlsx`。
  - 响应头：`Content-Type: text/csv; charset=utf-8` 或 `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`；`Content-Disposition: attachment; filename="..."`；响应经 `fieldmw` 保留 `X-Permission-Version` 头。
  - 行数上限：导出数据行（不含表头/合计）最多 50,000；超出返回 400 `REPORT_EXPORT_TOO_LARGE`；错误信息不得包含行数据。
- `GET /api/v1/report-options`：`{customers:[{id,code,name}],suppliers:[...],warehouses:[{id,code,name}],materials:[{id,code,name}]}`，需要 `report.read`；按租户返回，支持 `keyword` 可选过滤（按 code/name，仅未受保护列）；用于前端筛选项（独立路径避免与 `/reports/:key` 路由冲突）。

### 3.4 权限、审计与错误

- 路由权限：
  - `GET /reports`、`GET /report-options`、`GET /reports/:key`、`GET /reports/:key/data`：`report.read`。
  - `GET /reports/:key/export`：同时需要 `report.read` 与 `report.export`（中间件链式校验）；`exportable` 字段据此计算。
- 权限版本：受保护路由在 `fieldmw` 之后，响应带 `X-Permission-Version`；报表查询每请求读取字段/数据范围，权限刷新后下一次请求生效。
- 审计：导出成功后写 `audit_logs`：`action='report.export'`、`resource_type='report'`、`resource_id=report key`、`after_data={report_key,format,params,row_count}`（不包含数据行）。
- 错误映射：
  - 参数/日期/UUID/format 非法：400 `BAD_REQUEST`（message 指出参数）；
  - 导出超限：400 `REPORT_EXPORT_TOO_LARGE`；
  - 未知报表：404 `NOT_FOUND`；
  - 缺少权限：403 `FORBIDDEN`；
  - 内部查询失败：500 `INTERNAL`（日志记录，不泄露 SQL/数据）。

## 4. 架构与代码边界

- `internal/modules/reporting/domain`：
  - 具体类型：`ReportDefinition`、`ReportParam`、`ColumnDef`（含字段保护引用 `ProtectedBy`、行级映射 `RowFields`、合计标记 `Summable`）、`Query`（过滤参数 + 分页）、`ReportRow`（含 `Drilldown`）、`ReportData`（行、总数、合计 map）、`ReportOptions`、`Repository`（`Query`/`Options`）。
  - 纯函数：账龄分桶 `AgeBucket`、毛利率 `MarginPercent`、对账状态判定 `ReconciliationStatus`（`|difference| <= 0.01`）；参数解析/日期/分页/枚举校验在 `app` 层 `resolveParams`。
- `internal/modules/reporting/app`：
  - `ReportService`：目录/元数据/查询/导出；根据注册的 `ReportDefinition` 调用仓储查询；应用字段权限裁剪/脱敏（列、行、合计）、计算 drilldown、写入导出审计；导出调用通用 tabular writer。
  - `OptionService`（或同服务方法）：筛选项查询。
- `internal/modules/reporting/infra/postgres`：
  - `ReportRepository`：每个报表专用 SQL（CTE/UNION ALL/窗口/条件聚合），统一 `appendOrgScope`（与库存/财务/GL 现有 scope 语义一致），参数化查询（禁止拼接用户输入），计数与分页查询；`Options` 查询。
  - 对账查询：`LedgerBalance` 按 `gl_account_mappings` + `gl_accounts` + `gl_vouchers/lines` 汇总；子账公式按 3.2.10。
- `internal/modules/reporting/http`：
  - `Handler` 注册 `/reports` 路由，解析 query 参数（分页/日期/UUID/枚举/关键字），调用服务，输出 JSON 或文件；错误映射；导出审计通过 `systemapp.AuditService`（与现有模块一致）。
- `internal/platform/tabular`（或 `internal/modules/reporting/export`）：
  - 通用表格导出：`Table{Headers []string, Rows [][]string, Totals []string}` → `WriteCSV`、`WriteXLSX`；仅依赖标准库（`encoding/csv`、`archive/zip`、`encoding/xml`）。
- `cmd/api/main.go`：构造 reporting repository/service/handler 并注册到 `protected`（在 `fieldmw` 之后）。
- `cmd/seed/main.go`：权限列表追加 `report.read`、`report.export`（module `reporting`，type `api`）。
- `cmd/demo/main.go`：`demoViewerPermissions` 追加 `report.read`、`report.export`（保持演示账号可用报表中心）。
- 迁移 38：权限、角色授权、复合索引；无新表。
  - 索引：
    - `sales_shipments_report_idx (tenant_id, org_id, shipment_date)`
    - `sales_returns_report_idx (tenant_id, org_id, return_date)`
    - `purchase_receipts_report_idx (tenant_id, org_id, receipt_date)`
    - `purchase_returns_report_idx (tenant_id, org_id, return_date)`
    - `finance_invoices_aging_idx (tenant_id, org_id, invoice_type, due_date)`
    - `inventory_transactions_report_idx (tenant_id, org_id, occurred_at)`
    - `inventory_batch_balances_org_idx (tenant_id, org_id)`
  - 权限写入 `is_system=true, owner_tenant_id=NULL`，`ON CONFLICT (code) DO UPDATE` 保持系统权限；授予所有 `roles.code='admin'`。Down 无条件删除上述索引、角色授权与权限（本迁移不新增业务表/业务数据，无需拒绝回滚）。
- 与 `fieldmw` 关系：`/reports` 路径不注册到 `fieldperm` 的通用资源映射（避免对任意列 key 做错误过滤）；字段权限由 reporting 服务显式应用；二进制导出不经过 JSON 信封过滤。`/reports` 仍受 `fieldmw` 中间件保护以注入字段访问上下文与权限版本头。

## 5. 前端与 SDK

- SDK `packages/sdk/src/reporting.ts`（通过 `index.ts` 导出）：
  - 类型：`ReportDefinition`、`ReportParameter`、`ReportColumn`、`ReportResult`、`ReportRow`、`ReportExportFormat`、`ReportOptions`。
  - `reportingApi.catalog()`、`reportingApi.get(key)`、`reportingApi.data(key, params)`、`reportingApi.options(params?)`、`reportingApi.export(key, params, format)`。
  - `ApiClient` 增加二进制下载方法（与 JSON 请求共享 Authorization、`X-Permission-Version` 处理、401 刷新一次、会话 generation 隔离逻辑）；返回 `{blob, filename, contentType}`；导出错误响应按标准 JSON 信封解析为 `ApiError`。
- 前端路由：`/reports`，`name: 'report-center'`，`meta: {title:'报表中心', permission:'report.read'}`；`DefaultLayout` 菜单项“报表中心”（`report.read`），财务/供应链等既有菜单不变。
- `apps/web/src/views/reporting/ReportCenterView.vue`（或 `views/ReportCenterView.vue`）：
  - 加载 `reportingApi.catalog()` 展示报表分类/标签；选择报表后加载 `get(key)` 元数据与 `options()`。
  - 动态筛选表单：`date`（日期选择）、`uuid`（可清空可搜索下拉，来自 options；`customer_id`/`supplier_id`/`partner_id` 共用 customers/suppliers，`warehouse_id`/`material_id` 对应仓库/物料）、`enum`（下拉）、`string`（输入框/关键字）；“查询”/“重置”按钮；日期范围校验错误提示。
  - 动态表格：列按 metadata `columns` 渲染（右对齐金额/数量，日期格式化；`"***"` 原样显示；不展示被拒绝列）；加载/空态（`el-empty`）/错误（`el-alert` + 重试）。
  - 合计行：表格底部固定汇总行（使用 API `totals`）；分页（`page`/`page_size`，默认 20，尺寸 10/20/50/100/200）。
  - 导出：`导出 CSV`/`导出 XLSX` 按钮（无 `report.export` 时禁用并提示）；成功后触发浏览器下载（使用返回的 filename），失败 `ElMessage.error`；导出期间按钮 loading。
  - 钻取：行内 `drilldown` 存在时显示“查看明细”按钮/链接，切换目标报表并自动填充/应用其参数后加载数据；目标报表不在目录时忽略。
  - 权限刷新：监听 `authStore.permissionVersion` 变化，重新加载目录、当前元数据与数据（保持当前参数），确保字段列/脱敏即时更新；权限撤销由全局路由权限处理。
  - 请求序号：catalog/metadata/options/data/export 各自使用递增序号丢弃过期响应（参考 DataScopeView）。
  - 复用入口：如果当前用户有 `finance.report.read`，页面顶部提供“财务报表 / VAT 汇总”入口跳转 `/finance/reports`。
- `check-frontend.mjs` 增加：SDK reporting API/二进制下载、路由/菜单权限、ReportCenterView 动态列/导出/钻取/空态/请求序号/权限刷新等静态断言；`apps/web/src/views/finance/ReportView.vue` 保持现有。
- OpenAPI 1.13.0：新增 `/reports`、`/report-options`、`/reports/{key}`、`/reports/{key}/data`、`/reports/{key}/export` 路径、参数/响应 schema（导出为 `text/csv` 与 XLSX MIME 二进制，错误为 `ApiResponse`）；所有受保护响应带 `X-Permission-Version` 头（沿用现有 header 引用插入规则）；更新 README/路线图/`docs/api/README.md`。

## 6. 测试计划

### 6.1 单元测试

- `internal/modules/reporting/domain`：参数解析/默认值/日期范围/UUID/分页/枚举校验；账龄分桶边界（0、1、30、31、60、61、90、91 天）；毛利率（负毛利、收入 0）；对账容差（0.01 内/外）。
- `internal/modules/reporting/app`：字段权限应用（allow/mask/deny 对列/行/合计/行级保护的影响；`subledger-gl-reconciliation` 分资源行）；totals 计算与遮蔽；drilldown 生成；导出上限错误；审计参数不包含数据。
- `internal/modules/reporting/export`：CSV BOM/转义/表头/合计行；XLSX zip 结构可解压、XML 可解析、单元格值与表头/合计一致。

### 6.2 接口集成测试

- 新增 `tests/api/stage4f_test.go`（`TestStage4F`）与 `scripts/test/stage4f-api.ps1`：专用库 `mlf_erp_stage4f_test`、端口 `18107`、进程名 `api-stage4f`、`package.json` `test:api:stage4f`；脚本重置库 → migrate up → seed → demo → build/start API → 运行 `-run 'TestStage4F'`；设置 `DATABASE_URL` 供数据核对/性能烟测 SQL 使用。
- 子测试设计：
  1. `catalog_permissions_and_parameter_validation`：管理员目录 11 项、按分类排序；新角色仅 `report.read` 可拉目录/元数据/数据、导出 403；授予 `report.export` 后可导出；无权限角色 403；未知 key 404；非法日期/UUID/枚举/format/分页 400；缺省日期默认；`X-Permission-Version` 头存在；`/report-options` 返回选项。
  2. `core_reports_reconcile_with_subledger_and_gl`：使用 demo + 创建已知销售/采购/库存业务数据，断言 sales-summary/detail/gross-profit、purchase-summary/detail、inventory-balance/transactions/aging、ar-aging/ap-aging、subledger-gl-reconciliation 的合计/行值满足口径：
     - sales-summary 合计 = 发货/退货 base 金额差；sales-detail 行/合计与 summary 同期一致；sales-gross-profit 收入/成本/毛利/毛利率公式正确；
     - purchase-summary/detail 与收货/退货汇总一致；
     - inventory-balance 合计 = 余额表汇总；inventory-aging 在库数量/价值合计 = inventory-balance（仓库/物料过滤相同）；inventory-transactions 行与流水数据一致；
     - ar-aging/ap-aging 按发票未结清余额分桶并合计一致（用测试数据/接口/DATABASE_URL SQL 核对）；
     - reconciliation 的 `gl_amount` 与 `/finance/reports/trial-balance` 对应科目余额一致，`subledger_amount` 与 SQL 公式/账龄余额一致，`difference`/`status` 正确；测试允许 FX/手工凭证差异存在但必须等于公式差额。
  3. `field_permissions_mask_and_deny_api_and_exports`：创建受限角色（`report.read`+`report.export`）并配置 `inventory.balance.avg_cost=mask`、`inventory.transaction.unit_cost=mask`、`inventory.transaction.amount=deny`、`finance.invoice.total_amount=mask`：验证元数据列剔除/保留、API 行与 `totals` 的 `"***"`/省略、reconciliation 行级保护；CSV/XLSX 表头/行/合计同样省略/脱敏；响应 JSON 不包含被拒绝列 key；再切换 deny 验证列完全消失。
  4. `data_scope_filters_reports_and_exports`：创建受组织限制的报表用户（非 `all` 范围）+ 在两个组织下准备数据，断言列表/合计/导出仅包含可访问组织数据且与同范围余额/流水/GL 一致；`all` 管理员看到全量；`self/dept/company` 规则下一请求生效。
  5. `pagination_export_drilldown_empty_and_errors`：page_size=2 翻页无重复/漏行，`total`/`totals` 不随页变化；导出包含全量筛选行且与分页数据一致；CSV 解析（BOM/表头/行/合计/掩码）；XLSX 解压并解析 XML 校验表头/行/合计/掩码；`Content-Type`/`Content-Disposition`/`X-Permission-Version`；导出写 `report.export` 审计；钻取元数据正确（summary→detail、gross-profit→detail、balance/aging→transactions、reconciliation→aging/balance）；空结果返回空 items 与零/空 totals 且 200；导出非法 format 400；导出超限错误单测由 app 覆盖。
  6. `large_dataset_pagination_performance_smoke`：通过 `DATABASE_URL` 在测试租户插入 2,000 条库存流水（保留原数据，测试内事务/清理可选）；调用 `inventory-transactions?page=1&page_size=50` 并断言单次响应 < 2s（宽松阈值防 CI 抖动），分页总数正确；验证 `inventory_transactions_report_idx` 生效（可 EXPLAIN）。测试结束时清理插入数据避免影响后续断言/数据核对。
- 回归：干净库运行 `TestStage3|TestStage4` 全部顶层测试（预期 23 个：原 22 + `TestStage4F`）；`go vet ./...`、`go test ./...`、前端三项（typecheck/test:frontend/build）、`pnpm test:sdk:permission-version`。
- 数据核对 SQL（干净库）：迁移 38、两个新权限及 admin 授权、新索引存在、无孤儿、既有 4E 核对项保持；报表导出审计样例。
- 迁移验证：空库 up→down→up（38:false→37:false→38:false；权限/索引移除/重建）；升级库（预置 37 版 admin/数据）仅迁移后 admin 获得两个新权限且原有数据/策略保留；重复执行幂等。
- OpenAPI 解析：`1.13.0`、paths 数增加、新 schema/导出响应/响应头引用有效。

## 7. 风险与缓解

- 报表口径与 GL/子账不一致：每个报表用专用 SQL 与明确公式；对账报表显式披露差额（含 FX/手工凭证）；集成测试按 SQL/总账接口双向核对。
- 字段权限泄露：报表服务在元数据、行、合计、导出四层统一应用字段访问；单元/接口测试覆盖 mask/deny 与混合行保护，导出与 API 一致性校验；禁止按隐藏列排序。
- 大数据量性能：复合索引 + COUNT + LIMIT/OFFSET 分页；导出上限 50,000；2,000 行性能烟测；后续 4F-2 可加缓存/异步导出。
- 导出安全/兼容：仅带鉴权下载、文件名固定规则、不包含隐藏列；CSV BOM 兼容中文；XLSX 使用标准库最小 OOXML 避免外部依赖。
- 范围膨胀：4F-1 严格只做核心目录/导出/前端；报表定义持久化、定时任务、Dashboard、BI 留待 4F-2/4H。
