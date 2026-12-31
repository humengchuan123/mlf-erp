# Stage 4F-1 报告：核心报表中心与对账

> 日期：2026-12-31
> 分支：`stage-4f-1-core-reporting`（基于 `stage-4e-fine-grained-permissions`）
> 设计：`docs/superpowers/specs/2026-12-31-stage-4f-1-core-reporting-design.md`
> 计划：`docs/superpowers/plans/2026-12-31-stage-4f-1-core-reporting.md`
> 状态：实现、静态检查、单元测试、SDK 版本/二进制下载测试、专用库接口测试、干净库 Stage 3B–4F 全链路（23 个顶层测试）、数据核对、迁移往返/升级/幂等与 OpenAPI 1.13.0 解析均已在 `443ba17` 验证完成；最终独立复审（基于 `e2f6091`）结论为 **SPEC COMPLIANT** 与 **APPROVED**（见 §5）。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 38：新增系统权限 `report.read`（查看报表中心）与 `report.export`（导出报表），`is_system=true`、`owner_tenant_id IS NULL`，`ON CONFLICT (code) DO UPDATE` 保持系统权限语义；授予所有已有 `roles.code='admin'` 角色。新增 7 个报表复合索引：`sales_shipments_report_idx`、`sales_returns_report_idx`、`purchase_receipts_report_idx`、`purchase_returns_report_idx`、`finance_invoices_aging_idx`、`inventory_transactions_report_idx`、`inventory_batch_balances_org_idx`。`cmd/seed` 追加两个权限，`cmd/demo` 为 `demo_viewer` 追加两个权限。Down 无条件删除索引、角色授权与权限（本迁移无业务数据，无需拒绝回滚）。无新表。
- 新增 `internal/modules/reporting` 模块（`domain`/`app`/`http`/`infra/postgres`）与 `internal/platform/tabular` 导出写入器，代码登记 11 个报表：
  1. `sales-summary` 销售汇总（月 + 客户；发货/退货净额；钻取 `sales-detail`）
  2. `sales-detail` 销售明细（发货/退货行级；成本字段受保护）
  3. `sales-gross-profit` 销售毛利（月 + 客户 + 物料；收入/成本/毛利/毛利率；成本类列受保护；钻取 `sales-detail`）
  4. `purchase-summary` 采购汇总（月 + 供应商；钻取 `purchase-detail`）
  5. `purchase-detail` 采购明细（收货/退货行级；成本字段受保护）
  6. `inventory-balance` 库存余额（均价/价值受保护；钻取 `inventory-transactions`）
  7. `inventory-transactions` 库存流水（单位成本/金额受保护；日期/仓库/物料/业务类型/方向/关键字筛选）
  8. `inventory-aging` 库存库龄（批次行 + 非批次/无批次余额回退行；分桶 `0-30`/`31-60`/`61-90`/`90+`；成本/价值受保护；钻取 `inventory-transactions`）
  9. `ar-aging` 应收账龄（按往来单位、到期日分桶 `current`/`1-30`/`31-60`/`61-90`/`90+`；金额受保护）
  10. `ap-aging` 应付账龄（与 AR 同一实现族，`invoice_type='payable'`）
  11. `subledger-gl-reconciliation` 子账-总账对账（固定 `ap`/`ar`/`inventory` 三行；行级字段保护；钻取 `ap-aging`/`ar-aging`/`inventory-balance`）
- 统一 API（`/api/v1`，注册在 `fieldmw` 之后）：
  - `GET /reports`（`report.read`）：目录 `{items:[{key,title,category,description}]}`，按 category、key 稳定排序。
  - `GET /report-options?keyword=`（`report.read`）：租户内客户/供应商/仓库/物料筛选项。
  - `GET /reports/:key`（`report.read`）：参数与可见列元数据，`exportable` 表示同时具有 `report.read` + `report.export`。
  - `GET /reports/:key/data`（`report.read`）：分页数据、全量筛选结果合计 `totals`、`drilldown`。
  - `GET /reports/:key/export?format=csv|xlsx`（`report.read` + `report.export`）：同步导出全部筛选结果（上限 50,000 数据行），返回二进制文件。
- 参数校验与错误映射：`page` 默认 1、`page_size` 默认 20（范围 1–200）；日期格式/范围、UUID、枚举、`format` 非法返回 400 `BAD_REQUEST`；未知报表 404 `NOT_FOUND`；缺少权限 403 `FORBIDDEN`；导出超限 400 `REPORT_EXPORT_TOO_LARGE`；内部错误 500 `INTERNAL`。
- 字段权限应用：列（`deny` 隐藏列，`mask` 保留列）、行值、合计（按字段策略省略或 `"***"`）、导出表头/行/合计四层统一应用；对账报表按行（`ar`/`ap` 用 `finance.invoice.total_amount`，`inventory` 用 `inventory.balance.avg_cost`）应用 `RowFields`；上下文缺失时默认拒绝。
- 数据范围：所有报表 SQL 按调用者 `all/company/dept/self`（组织 `path` 前缀等既有语义）过滤后再计算合计、分页与导出。
- 导出与审计：CSV（UTF-8 BOM + RFC4180 + 公式注入防护）与 XLSX（单工作表 `数据` 的最小 OOXML，inline string）；文件名 `report-<key>-<YYYYMMDD-HHMMSS>.csv|xlsx`；`Content-Type`/`Content-Disposition` 正确，经 `fieldmw` 保留 `X-Permission-Version`；成功后审计 `action='report.export'`、`resource_type='report'`、`resource_id=<key>`、`after_data={report_key,format,params,row_count}`（不含数据行）。
- SDK / OpenAPI / 前端：`reportingApi`（目录/元数据/数据/选项/二进制导出）与 `ApiClient` 二进制下载（鉴权、权限版本、401 刷新一次、会话隔离、错误 JSON 信封解析）；OpenAPI 1.13.0 新增 5 个路径与 `Report*` schema；`/reports` 报表中心页面与菜单（`report.read`）、动态筛选、合计行、分页、钻取、导出按钮、空态/错误态/重试、请求序号、权限版本刷新重载、`finance.report.read` 时展示财务报表/VAT 入口；`check-frontend` 与 SDK 测试同步。
- 测试与文档：reporting domain/app/infra 与 `platform/tabular` 单测；`tests/api/stage4f_test.go`（`TestStage4F` 6 个子测试）与 `scripts/test/stage4f-api.ps1`（专用库 `mlf_erp_stage4f_test`、端口 18107）；`package.json` `test:api:stage4f`；README、路线图、`docs/api/README.md`、`db/migrations/README.md`、模块 README 与 OpenAPI 同步。

### 1.2 非目标

- 自助 BI/拖拽分析、图表大屏、跨租户合并报表。
- 报表定义持久化 CRUD/保存筛选方案、定时导出任务/worker、导出文件对象存储、真实 Dashboard 指标（归 Stage 4F-2）。
- AR/AP 发票行级明细/手工开票改造；账龄与对账按发票表头金额计算。
- VAT 汇总与既有财务报表新增导出（4F-1 仅提供入口，导出只覆盖 `reporting` 报表目录；VAT/财务报表导出扩展归 4F-2）。
- ABAC/记录级 ACL。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计与实现计划 | `6241a96`、`8463f5d`、`99cd12a` |
| Task 1：迁移 38、seed/demo 权限、迁移 README | `a24409f` |
| Task 2：reporting domain 报表目录/类型/计算与单测 | `4709321`、`3c29169` |
| Task 3：tabular CSV/XLSX 写入器、公式注入防护、OOXML 覆盖与规格说明 | `26b1c25`、`e86f624`、`31f27f9` |
| Task 4：app 参数校验与字段权限过滤 | `73ad1be` |
| Task 5：app 报表服务与导出管线/审计数据 | `a7e1c84` |
| Task 6：repo 销售/采购查询 | `72c205c` |
| Task 7：repo 库存/财务/对账/筛选项查询与优化 | `2f95e26`、`070e1b2` |
| Task 8：HTTP handler、路由、二进制导出与装配 | `12e7fe6` |
| Task 9：SDK `reportingApi`/二进制下载、OpenAPI 1.13.0、SDK/契约测试 | `c87a020` |
| Task 10：报表中心页面、路由/菜单、`check-frontend` 与刷新/查询状态修复 | `cf7f4ff`、`325620a` |
| Task 11：Stage 4F 接口集成测试、脚本、`package.json` 及覆盖/夹具加固 | `0003ea8`、`e03e00d`、`b53d0f1` |
| Task 12：干净库回归日期/隔离断言加固 | `443ba17` |
| 本报告与文档同步 | 本次文档提交 |

---

## 2. 权限、口径与实现要点

### 2.1 权限与审计

- `report.read` / `report.export` 为系统权限（module `reporting`，type `api`，`is_system=true`，owner NULL）；迁移授予已有 admin 角色，`cmd/seed` 追加权限定义，`cmd/demo` 为 `demo_viewer` 授权以保持演示/回归可用。
- 路由权限：读取类端点要求 `report.read`；导出链式要求 `report.read` 后 `report.export`；`reporting` 路由不注册到 `fieldperm` 通用资源映射（避免按任意列 key 错误过滤），但仍在 `fieldmw` 之后以注入字段访问上下文与权限版本头。
- 权限版本：受保护响应带 `X-Permission-Version`；报表查询每次请求读取字段策略与数据范围，权限刷新后下一次请求生效。
- 审计：导出成功后写 `report.export`，`after_data` 仅含 `report_key`、`format`、`params`、`row_count`，不包含数据行；审计写入失败记录错误日志但不影响文件返回。

### 2.2 报表口径与字段保护

- 金额为字符串固定 4 位小数（数量 6 位、单价 4 位、单位成本/均价 6 位、百分比 2 位）；汇总金额全部使用本位币 `base_*` 以对齐总账。
- `sales-summary` / `purchase-summary`：按自然月与客户/供应商汇总已过账发货/退货、收货/退货，净额 = 发货/收货净额 − 退货净额；日期缺省时为当月 1 日至服务器当天（摘要类报表）。
- `sales-detail` / `purchase-detail`：发货/退货、收货/退货行 `UNION ALL`；`unit_cost` 受 `inventory.transaction.unit_cost` 保护，`cost_amount` 受 `inventory.transaction.amount` 保护；采购收货行成本按 `base_amount` 口径，退货行取退货行成本；`unit_cost` 不参与合计。
- `sales-gross-profit`：收入 `net_revenue_base` 不受保护；`cost_base`、`gross_profit_base`、`gross_margin_pct` 受 `inventory.transaction.amount` 保护（deny 三列省略，mask 三列 `"***"`）；毛利率收入为 0 时为 `"0.00"`。
- `inventory-balance` / `inventory-aging`：`avg_cost`、`inventory_value` 受 `inventory.balance.avg_cost` 保护；库龄按批次余额（`batch_date=inventory_batches.created_at::date`）或回退行（最近入库流水日期，无入库则余额 `updated_at::date`）生成，同一仓库+物料最后批次行吸收 4 位小数尾差，保证数量/价值合计与库存余额一致。
- `inventory-transactions`：`unit_cost`/`amount` 受 `inventory.transaction.unit_cost`/`inventory.transaction.amount` 保护；日期按 `occurred_at::date`，排序 `occurred_at DESC, id DESC`。
- `ar-aging` / `ap-aging`：`invoice_date <= as_of` 且状态 `open`/`partially_paid` 且未结清余额 `base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount > 0`；账龄按 `as_of - due_date` 分桶；金额桶与 `total_outstanding` 受 `finance.invoice.total_amount` 保护；`invoice_count` 不受保护。
- `subledger-gl-reconciliation`：`ar`/`ap` 的 GL 为 `posted`/`reversed` 且 `voucher_date <= as_of`（AR 借-贷，AP 贷-借），子账按发票、贷项、已过账退款与收付款公式计算；`inventory` 的子账为当前 `Σ round(on_hand*avg_cost,4)`，GL 为全部 `posted`/`reversed` 凭证累计（不按日期截止，与既有 `/inventory/reconciliation` 一致）；`difference = subledger - gl`，`|difference| <= 0.01` 为 `balanced` 否则 `mismatch`。手工凭证与 FX 调整不在业务子账公式内，差异按预期显式呈现。

### 2.3 导出与 CSV 公式注入防护

- 导出查询使用 `limit=50001` 检查超限，`total > 50000` 或返回行数超限返回 `REPORT_EXPORT_TOO_LARGE`；错误响应不包含行数据。
- CSV：UTF-8 BOM + `encoding/csv`（RFC4180 转义）；表头为可见列中文标题，数据行含 `"***"` 掩码值，末尾 `"合计"` 行（可合计列填合计值，被 mask 列填 `"***"`，清单外列留空）。
- 公式防护：CSV 单元格若以 `=`、`+`、`@`、Tab（`\t`）、CR（`\r`）开头，或虽以 `-` 开头但不符合纯有符号十进制数字（`^-?[0-9]+(\.[0-9]+)?$`），前置单引号 `'`；负数金额/数量保持原样。XLSX 使用 inline string，不做该前缀改写，保持与 API 字符串完全一致。
- XLSX：单工作表 `数据`，最小 OOXML 结构（`[Content_Types].xml`、`_rels/.rels`、`xl/workbook.xml`、`xl/_rels/workbook.xml.rels`、`xl/worksheets/sheet1.xml`），仅依赖标准库。

### 2.4 前端与 SDK

- 路由 `/reports`（`name: report-center`，权限 `report.read`），`DefaultLayout` 菜单“报表中心”；`ReportCenterView.vue` 支持分类/报表切换、动态筛选（日期/UUID 下拉/enum/关键字）、表格列按元数据与字段权限渲染、合计行、分页（10/20/50/100/200）、行内钻取跳转、导出 CSV/XLSX（loading、无权限禁用提示）、空态/错误态/重试、请求序号丢弃过期响应、监听权限版本变化重载目录/元数据/数据（保持当前参数）；存在 `finance.report.read` 时显示“财务报表 / VAT 汇总”入口。
- SDK `reportingApi`：`catalog()`、`get(key)`、`data(key, params)`、`options(params?)`、`export(key, params, format)`；`ApiClient.download` 与 JSON 请求共享 Authorization、`X-Permission-Version` 处理、401 刷新一次与会话 generation 隔离，返回 `{blob, filename, contentType}`，错误响应按标准 JSON 信封解析为 `ApiError`；`scripts/test/check-sdk-permission-version.mjs` 覆盖二进制下载的鉴权、刷新、版本与会话切换行为。
- OpenAPI 1.13.0：新增 `/reports`、`/report-options`、`/reports/{key}`、`/reports/{key}/data`、`/reports/{key}/export` 路径与 `ReportCatalogItem`/`ReportCatalogData`/`ReportParam`/`ReportColumn`/`ReportDefinition`/`ReportRow`/`ReportData`/`ReportOptions` 等 schema；导出响应声明 CSV 与 XLSX 二进制、错误 `ApiResponse`；新增 5 个受保护响应头 `X-Permission-Version` 引用。

---

## 3. 测试与验证结果

### 3.1 静态检查、单元测试与前端/SDK 检查（`443ba17`）

| 命令 | 结果 | 耗时/备注 |
|---|---|---|
| `go vet ./...` | 通过（exit 0） | 4.50s |
| `go test ./... -count=1` | 全部 PASS（exit 0） | 7.95s；`reporting/domain` 0.324s、`reporting/app` 0.393s、`reporting/infra/postgres` 0.103s、`platform/tabular` 0.135s（`reporting/http` 无测试文件） |
| `pnpm typecheck:web` | 通过（exit 0） | 12.21s |
| `pnpm test:frontend` | 通过（`Frontend completeness check passed.`） | 0.67s |
| `pnpm test:sdk:permission-version` | 通过（`SDK permission-version check passed.`） | 2.93s |
| `pnpm build:web` | 通过（exit 0） | 23.60s（Vite built in 10.29s；仅有 >500 kB chunk 大小提示） |
| `pnpm test:api:stage4f` | 通过（exit 0） | 32.94s；`TestStage4F` PASS 7.17s，包 `ok 7.240s` |

`pnpm test:api:stage4f` 子测试耗时：`catalog_permissions_and_parameter_validation` 0.79s、`core_reports_reconcile_with_subledger_and_gl` 0.89s、`field_permissions_mask_and_deny_api_and_exports` 0.78s、`data_scope_filters_reports_and_exports` 0.65s、`pagination_export_drilldown_empty_and_errors` 0.41s、`large_dataset_pagination_performance_smoke` 0.43s。

### 3.2 干净库 Stage 3B–4F 回归（`mlf_erp_stage4f_clean`，端口 18108）

流程：重建数据库 → `migrate up`（38）→ `seed` → `demo` → `go build -o dist/api-stage4f-clean.exe ./cmd/api` → 启动 API（`HTTP_ADDR=:18108`，`/readyz` 返回 `code=OK`）→ `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v`。

首次执行发现 2 个失败（非 4F 运行时回归，均为测试断言/日期问题），定位修复并提交 `443ba17` 后重建干净库重跑；最终结果：

- **23 个顶层测试全部 PASS**，包 `ok github.com/mlf-erp/mlf-erp/tests/api 131.301s`，命令墙钟耗时 `133.431s`。
- `TestStage4F` 用时 `8.07s`；其 6 个子测试：catalog 0.66s、core 1.52s、field 1.14s、scope 0.64s、pagination 0.93s、perf smoke 0.53s。
- 性能烟测输出：`keyword inventory-transactions page_size=50 took 29.6284ms`；`FetchAll 2000 rows across page_size=200 pages took 380.6961ms`；`EXPLAIN` 为 `Seq Scan on inventory_transactions t`（测试库数据量小，规划器选择顺序扫描；复合索引已建立）。
- 通过列表及耗时：Stage3B 2.55s、Stage3BAnonymous 0.00s、Stage3C 1.23s、Stage3D 4.37s、Stage3E 0.80s、Stage3F 1.90s、Stage3G 0.98s、Stage3H 2.70s、Stage3I 4.10s、Stage3J 15.20s、Stage3K 8.42s、Stage4A 1.78s、Stage4B2A 7.31s、Stage4B2B 9.38s、Stage4B2C 15.20s、Stage4B 3.84s、Stage4C2 2.47s、Stage4C2B 0.96s、Stage4C 4.68s、Stage4D1 9.03s、Stage4D2 13.02s、Stage4E 13.23s、Stage4F 8.07s。

首次失败与修复（提交 `443ba17`，仅测试代码）：

1. `TestStage3C/historical_reversal_semantics`：`GET /finance/reports/trial-balance?start_date=2026-12-01&end_date=2026-11-30` 返回 400。原因是 Stage 3C 既有测试用 `now.AddDate(0, -1, 0)` 计算上月，在 12 月 31 日归一化为 12 月 1 日；改为由“当月 1 日”回退一个月与前一日，属日期相关测试缺陷，与 4F 实现无关。
2. `TestStage4F/core_reports_reconcile_with_subledger_and_gl`：`purchase-detail doc_type=return cost_amount = 0, want >0`。干净库全量回归中此前 Stage 3I 的零金额采购退货行（`cost_amount=0`）落在同一租户日期范围；报告返回的 0 与 SQL 一致，测试原先错误要求所有退货行成本都 >0。改为逐行校验非负且至少存在一行正成本夹具行（合计仍与 SQL 精确对比）。
3. 继续运行后暴露两处同类隔离断言：库存流水 SQL 与 API 行比较使用“集合”而非多重集，且 key 未含 `direction`/`warehouse_code`，被 Stage 4D 调拨双边与同一发货多行同物料重复元组影响（SQL 429 唯一 vs API 438 行）；改为 multiset 计数并纳入 `direction`/`warehouse_code`。对账 `inventory` 的 GL 为累计全部已过账/已冲回凭证（不按日期截止），测试却与 `as_of=今天` 的试算平衡对比，被其它套件遗留的 2080+ 未来日期凭证影响；改为对 `inventory` 行使 `2099-12-31` 的试算平衡对照，AR/AP 仍按 `as_of=今天`。
4. 修复后重建干净库，全量 23 个顶层测试一次通过。

### 3.3 迁移 38 验证

**空库往返（`mlf_erp_stage4f_mig`）**

| 步骤 | `schema_migrations` | `report.*` 权限 | admin 授权 | 7 个报表索引 |
|---|---|---|---|---|
| `migrate up` | `38:false` | 2 | 0（空库尚未 `seed`，无 admin 角色） | 7 |
| `migrate down -steps 1` | `37:false` | 0 | — | 0 |
| 再次 `migrate up` | `38:false` | 2 | — | 7 |

**升级库（`mlf_erp_stage4f_upgrade`：完整 up + seed + demo 后）**

| 步骤 | version | `report.*` 权限 | admin 授权 | `field_permissions` | `finance_invoices` | `inventory_transactions` |
|---|---|---|---|---|---|---|
| `down -steps 1` | `37:false` | 0 | — | 34 | 5 | 5 |
| `up` | `38:false` | 2 | 2 | 34 | 5 | 5 |

- 幂等：对已升级库将 `000038_reporting_core.up.sql` 通过 `psql -v ON_ERROR_STOP=1` 重复执行两次，两次均退出码 0（`INSERT 0 2` / `INSERT 0 0`，索引 `already exists, skipping`），最终断言 `version=38:false`、`perm=2`、`admin_grants=2`、`indexes=7`、`policies=34`、`invoices=5`、`transactions=5` 不变。

### 3.4 干净库数据核对（`mlf_erp_stage4f_clean`）

| 核对项 | 结果 |
|---|---|
| `report.read` / `report.export` 系统权限 | 2 行：`report.export` / `report.read`，module 均为 `reporting`，`is_system=t`，owner NULL（global=t） |
| 角色授权分布 | `admin` 2、`demo_viewer` 2、`stage4f_field_role` 2、`stage4f_perm_role` 2、`stage4f_scope_role` 2 |
| 权限孤儿授权 | 0 |
| 7 个报表索引 | 全部存在：`sales_shipments_report_idx`、`sales_returns_report_idx`、`purchase_receipts_report_idx`、`purchase_returns_report_idx`、`finance_invoices_aging_idx`、`inventory_transactions_report_idx`、`inventory_batch_balances_org_idx` |
| `report.export` 审计总数 / 含数据行数 | 12 / 0（`after_data` 不含 `items`/`rows`） |
| 审计样例（最近 5 条） | `sales-detail` csv row_count=0；`inventory-transactions` csv row_count=6；`inventory-transactions` xlsx row_count=439；`inventory-transactions` csv row_count=439；`inventory-balance` csv row_count=1 |
| `STAGE4F-PERF-%` 遗留库存流水 | 0 |
| 租户数 / 租户权限版本 | 1（`default`）/ 133 |
| 字段策略总数 / admin 字段策略 / 孤儿主体 | 55 / 17 / 0 |
| 数据范围规则 / 非法范围 / 孤儿主体（4E 核对项） | 0 / 0 / 0（Stage 4E 测试已清理规则） |
| 审计：`field_policy.upsert` / `data_scope.rule.upsert` | 57 / 6 |
| GL 借贷不平衡凭证 / 负库存或可用量不一致 / 遗留 counting 盘点 / 批次跟踪余额不一致 | 0 / 0 / 0 / 0 |

核心口径（全租户合计 = 唯一租户 `default` 的分租户结果）：

| 指标 | 值 | 对照 | 差额 | 判定 |
|---|---|---|---|---|
| `inventory_sub` | 12649.3136 | `gl_1405` 12649.3140 | -0.0004 | balanced（≤0.01） |
| `ar_sub` | 8515.8600 | `gl_1122` 8478.8600 | 37.0000 | mismatch（手工/FX 凭证差异） |
| `ap_sub` | 19072.8002 | `gl_2202` 19052.8002 | 20.0000 | mismatch（手工/FX 凭证差异） |

`ar`/`ap` 差额与 `subledger-gl-reconciliation` 报表 `difference`/`status` 语义一致（手工凭证/FX 调整不进入业务子账公式），`inventory` 差额在容差内为 `balanced`。

### 3.5 OpenAPI 解析校验

临时 Go 程序使用 `github.com/goccy/go-yaml` 解析 `api/openapi.yaml` 后删除：

```text
info.version=1.13.0
paths=116 schemas=204 headers=1 parameters=6 requestBodies=0 responses=0
path /reports=true
path /report-options=true
path /reports/{key}=true
path /reports/{key}/data=true
path /reports/{key}/export=true
schema ReportCatalogItem=true
schema ReportCatalogData=true
schema ReportParam=true
schema ReportColumn=true
schema ReportDefinition=true
schema ReportRow=true
schema ReportData=true
schema ReportOptions=true
refs=929 unresolved_refs=0 permission_version_header_refs=147 permission_version_inline_headers=147
OPENAPI_OK
```

- 版本 `1.13.0`；paths 由 1.12.0 的 111 增至 116（+5），schemas 由 193 增至 204（+11），headers 仍为 1。
- 全部 `$ref`（含数组/`allOf` 内递归遍历）共 929 处全部可解析，0 未解析；`X-Permission-Version` 响应头引用由 142 增至 147（+5 个新受保护操作响应头）。

---

## 4. 任务复审与修复记录

### 4.1 任务级复审/修复

| 任务 | 提交 | 复审结果与后续修复 |
|---|---|---|
| Task 1 迁移/权限/索引 | `a24409f` | 通过；后续随规格更新确认 Down 无条件回滚并修正迁移 README 措辞 |
| Task 2 domain 目录/计算 | `4709321`、`3c29169` | 首轮后补强 domain 契约测试（`3c29169`） |
| Task 3 tabular CSV/XLSX | `26b1c25`、`e86f624`、`31f27f9` | 复审后加固导出与 OOXML 测试覆盖（`e86f624`），并同步 CSV 公式注入防护/命名规格说明（`31f27f9`） |
| Task 4 app 参数/字段过滤 | `73ad1be` | 通过 |
| Task 5 app 服务/导出 | `a7e1c84` | 通过（含少量复审跟进） |
| Task 6 repo 销售/采购 | `72c205c` | 通过 |
| Task 7 repo 库存/财务/对账/选项 | `2f95e26`、`070e1b2` | 复审后优化库存日期过滤与库龄 join（`070e1b2`） |
| Task 8 HTTP handler/装配 | `12e7fe6` | 通过（含复审小项跟进） |
| Task 9 SDK/OpenAPI | `c87a020` | 通过（含复审小项跟进） |
| Task 10 前端报表中心 | `cf7f4ff`、`325620a` | 首轮 **NOT APPROVED**；修复刷新/查询状态竞争与序号处理（`325620a`）后 **APPROVED** |
| Task 11 接口测试/脚本 | `0003ea8`、`e03e00d`、`b53d0f1` | 规格复审发现覆盖缺口，补强夹具与断言（`e03e00d`）、安全与覆盖加固（`b53d0f1`）后通过 |
| Task 12 迁移/数据/回归/文档 | `443ba17` + 本报告提交 | 干净库回归暴露的测试断言/日期问题已修复（`443ba17`）；最终 23/23 通过 |

### 4.2 Task 12 干净库回归修复（`443ba17`）

- 修复 `tests/api/stage3c_test.go` 上月起始日期的 `AddDate` 月末归一化问题（12 月 31 日回归暴露）。
- 修复 `tests/api/stage4f_test.go` 在共享干净库下的三处隔离假设：采购退货行成本要求至少一行为正且全部非负；库存流水对比改为含 `direction`/`warehouse_code` 的多重集计数；对账 `inventory` 行使用远期试算平衡对照累计 GL。未改动任何运行时实现代码。

---

## 5. 独立复审

最终独立复审在报告与实现提交 `e2f6091` 上执行（范围 `0afb5d3..e2f6091`，50 个文件、23 个实现/验证提交），由两名未参与实现的独立子代理分别执行规格合规复审与代码质量复审；无需修改运行时实现代码，仅回填本报告并修正两处文档表述（见下）。

### 5.1 独立规格合规复审

- **结论：SPEC COMPLIANT**（Critical / Important / Minor 均无影响规格合规的问题）。
- 复核范围：迁移 38 权限/索引/seed/demo、11 个报表目录与口径/排序/分页/钻取、字段权限四层应用、数据范围 `all/company/dept/self`、导出上限/CSV 公式防护/XLSX OOXML/响应头/审计、SDK `reportingApi` 与二进制下载、OpenAPI 1.13.0（独立解析 `paths=116`、`schemas=204`、`refs=929`、`unresolved=0`、`X-Permission-Version` 引用 147）、前端报表中心行为、Stage 4F 六个集成子测试与非空夹具、脚本/`package.json`、23 个顶层测试与文档证据；并运行 `go vet ./...`、`go build ./...`、`go test ./... -count=1`、`pnpm --filter @mlf-erp/web typecheck`、`pnpm test:frontend`、`pnpm test:sdk:permission-version` 均通过。
- 非阻塞备注与处置：
  1. 列元数据 `format` 未填充（可选项，数值格式已由 SQL 固定小数位保证）——保持现状。
  2. 默认日期按 UTC 计算（与计划/测试一致；既有财务报表用服务器本地时间）——按规格保留并在已知限制说明。
  3. 报表 `self` 数据范围按 `org_id` 过滤（规格 §2/计划明确选择，与库存既有语义一致，不同于旧销售/采购模块按 `created_by` 的 `self`）——按规格保留。
  4. `README.md` Stage 4E 已知限制仍写“报表/导出路径需后续接入”——**本次回填已更新**为 reporting 服务显式应用字段策略。
  5. 非 `all` 数据范围集成断言覆盖 `inventory-balance` 的 `self/dept/company` 及 self 范围的 `inventory-transactions`/`ar-aging`/对账/导出，其余报表 SQL 通过共享 `appendOrgScope` 与单测覆盖——符合 §6.2 要求。

### 5.2 独立代码质量复审

- **结论：APPROVED**（无 Critical / Important 缺陷；仅 Minor 建议，不阻塞合并）。
- 质量亮点：SQL 全参数化且所有源表按租户/组织范围过滤、权限分层与导出审计无数据行泄漏、`runReport`/对账在只读 `REPEATABLE READ` 事务中保证 count/totals/rows 快照一致、CSV 公式注入防护与 XLSX 最小 OOXML/XML 转义正确、SDK 下载复用鉴权/401 刷新一次/会话隔离/权限版本同步、前端请求序号与权限刷新无陈旧响应覆盖、集成测试具专用库名防护与清理/非空断言；单测覆盖率 reporting/app 95.3%、domain 96.2%、tabular 83.3%。
- 复审运行 `go vet ./...`、`go test ./... -count=1`、`pnpm typecheck:web`、`pnpm test:frontend`、`pnpm test:sdk:permission-version` 均通过。
- 非阻塞备注与处置：
  1. `README.md:655` 陈旧表述——**本次回填已更新**。
  2. 本报告状态行原引用“§6”与章节编号不一致——**本次回填已修正为 §5 并重排章节**。
  3. `domain.AgeBucket`/`MarginPercent` 为契约参考纯函数，生产 SQL 使用等价表达式（已由集成测试与 SQL 对照锁定）；`RowFields` 合计分支当前无 `Summable` 列使用（保留为契约防御路径）。
  4. `runReport` 只读事务成功路径通过 `defer tx.Rollback` 结束（无行为影响）。
  5. `/report-options` 的 `keyword` 未限长且四个选项查询未设 LIMIT（当前租户主数据规模可接受，后续 4F-2 可加分页/上限）。
  6. 销售/采购汇总的 `partners` 采用内连接（主数据当前仅软删除，缺失伙伴会从合计排除；后续可统一为 `LEFT JOIN`+`COALESCE`）。
  7. `internal/modules/reporting/http` 无独立单测（handler 错误映射/参数收集由集成测试覆盖）；字段权限集成子测试未逐一覆盖 `purchase-detail`/`inventory-aging` 列保护（由共享实现与元数据单测覆盖）。

### 5.3 最终结论

Stage 4F-1 通过独立规格与代码质量复审（**SPEC COMPLIANT / APPROVED**），验收项满足；无遗留阻塞问题，分支可推送并按流程收尾。4F-2（定时导出、报表定义持久化、真实 Dashboard 指标等）留待后续阶段。

---

## 6. 已知限制

- **4F-2 待后续**：报表定义持久化 CRUD/保存筛选方案、定时导出任务与 worker、导出文件对象存储、真实 Dashboard 指标、VAT 汇总/财务报表导出扩展、发票行级明细/手工开票改造、报表缓存/异步导出优化均不在 4F-1 范围。
- **账龄时点限制**：`ar-aging`/`ap-aging` 的 `as_of` 仅用于过滤 `invoice_date <= as_of` 与计算逾期天数；已付/已抵/重估金额使用当前发票表头状态，不回溯历史日期的付款/核销/重估时点。仅按发票表头金额，不含行级明细。
- **对账差异**：GL 中手工凭证、汇兑结算/重估不进入业务子账公式，`difference`/`mismatch` 为预期语义；`inventory` 的 GL 为全部 `posted`/`reversed` 凭证累计（含未来日期凭证，与既有 `/inventory/reconciliation` 一致），不提供按历史时点快照。
- **导出**：同步在请求内完成，受 50,000 数据行上限与 OFFSET 分页约束；CSV 公式防护会给以 `=`、`+`、`@`、Tab、CR 开头或以 `-` 开头的非纯数字文本单元格加 `'` 前缀（与 API/XLSX 原始字符串不同）；XLSX 为最小 OOXML inline string，无样式/数值类型；导出仅覆盖 `reporting` 报表目录，VAT 汇总与既有财务报表只提供入口。
- **筛选项**：`/report-options` 按租户返回客户/供应商/仓库/物料，不按调用者数据范围预过滤（报表数据与合计仍严格按数据范围过滤）；`keyword` 未限长且查询未设返回上限（后续 4F-2 可加分页/上限）。
- **时间与范围语义**：摘要类报表默认日期按 UTC（当月 1 日至服务器当前 UTC 日期），非 UTC 服务器在跨日边界可能与本地日期相差一天；报表 `self` 数据范围按源单据/余额的 `org_id` 过滤（与库存既有语义一致，区别于旧销售/采购模块按 `created_by` 的 `self`）；销售/采购汇总报表对 `partners` 使用内连接，若主数据缺失则对应单据不计入汇总（当前主数据仅软删除）。
- **测试覆盖边界**：`internal/modules/reporting/http` 无独立 handler 单测（错误映射/参数收集由集成测试覆盖）；字段权限集成测试直接覆盖 `sales-detail`、`inventory-balance`、`inventory-transactions`、`sales-gross-profit`、`ar-aging` 与对账，未逐一覆盖 `purchase-detail`/`inventory-aging` 的列保护（与前者共用同一过滤实现与元数据单测）。
- **字段权限**：仅对 `reporting` 报表元数据/行/合计/导出显式应用；对账行级保护按 `account` 分组，未知行分组默认隐藏（拒绝）。报表列排序固定为业务键，不支持按金额排序。
- **性能**：2,000 行性能烟测满足阈值，`EXPLAIN` 在小数据量下可能仍为顺序扫描；大数据量/并发导出性能、缓存与异步任务留待 4F-2/4G。
- **测试隔离**：干净库全量回归对历史套件遗留数据敏感，Stage 4F 测试已按共享库语义加固（`443ba17`）；其余阶段测试未做系统性隔离改造，新增断言应避免假设租户内仅存在本套件数据。
