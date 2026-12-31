# Stage 4F-2A 报告：报表运营增强（保存视图、定时导出与真实 Dashboard）

> 日期：2026-12-31
> 分支：`stage-4f-2a-reporting-operations`（基于 `stage-4f-1-core-reporting`）
> 设计：`docs/superpowers/specs/2026-12-31-stage-4f-2a-reporting-operations-design.md`
> 计划：`docs/superpowers/plans/2026-12-31-stage-4f-2a-reporting-operations.md`
> 状态：实现、静态检查、单元测试、SDK 版本/二进制下载测试、专用库接口测试、干净库 Stage 3B–4F2 全链路（24 个顶层测试）、数据核对、迁移 39 往返/升级/幂等与 OpenAPI 1.14.0 解析均已在 `93d4b14` 验证完成（`pnpm test:api:stage4f` 的测试过滤修复见 §3.6）；最终独立复审（基于 `26bdf05`）结论为 **SPEC COMPLIANT** 与 **APPROVED**（见 §5）。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 39：新增 `erp.report_views`、`erp.report_schedules`、`erp.report_schedule_runs` 三表及检查约束、唯一约束、`(tenant_id, schedule_id)` 复合外键（`ON DELETE CASCADE`）、`(schedule_id, scheduled_for) WHERE trigger='scheduled'` 部分唯一索引与查询索引；**无新权限码**。Down 仅删除三张新表，不触碰迁移 38 对象与既有业务数据；000039 Up 可重复执行（`CREATE TABLE/INDEX IF NOT EXISTS`）。
- 平台能力：`internal/platform/storage/localfs` 本地文件系统 `storage.Store`（原子写、key 防路径穿越、`Delete` 幂等、`storage.ErrNotFound`）；`config.ReportingConfig` 五项环境变量；`authmw` 抽取 HTTP 与 Worker 共用的 actor 加载 helper（权限/角色/组织路径/数据范围/字段访问语义一致）；`idempotency.DefaultProtectedPaths` 增加 `POST /api/v1/report-schedules` 与 `POST /api/v1/report-schedules/:id/run-now`。
- `internal/modules/reporting` 扩展：
  - `domain`：保存视图、定时方案、运行、`ScheduleFrequency`/`RunTrigger`/`RunStatus`、`NextRun` 纯函数、Dashboard 摘要 DTO。
  - `app`：视图服务、方案服务、Dashboard 服务、Export Worker；参数白名单/类型/规范化与摘要类报表日期成对规则；所有权/共享只读/超管语义；Worker 执行、失败分类脱敏、审计、保留清理、卡死恢复与删除清理。
  - `infra/postgres`：视图/方案/运行仓储、`FOR UPDATE SKIP LOCKED` 认领、部分唯一索引冲突处理、删除锁顺序（先方案行后运行行）、Dashboard 单只读 `REPEATABLE READ` 事务聚合查询。
  - `http`：`ops_handler.go` 注册 `/report-views*`、`/report-schedules*`、`/report-runs/:id/download`、`/dashboard/summary`，负责请求解析、错误映射、审计与二进制下载响应头。
- `cmd/api` 装配本地存储、视图/方案/运行/Dashboard 服务与路由；`cmd/worker` 替换空转 ticker 为真实 Worker 循环（`DB_ENABLED=false` 报错退出，SIGINT/SIGTERM 等待当前 tick 后优雅退出）。
- 保存视图：私有/共享只读；`params` 只保留显式传入的非空参数并按 4F-1 规范化；`sales-summary`/`sales-gross-profit`/`purchase-summary` 保存时 `start_date` 与 `end_date` 必须同时提供或同时省略（仅单边 400），未保存的日期在执行时按当前 UTC 计算滚动默认值。
- 定时方案与运行：固定频率 `daily`/`weekly`/`monthly`（UTC，1–28 日/ISO 1–7 星期）；`next_run_at` 服务端计算、禁用为 `null`；`run-now` 202 入队 manual 运行且不改 `next_run_at`；运行历史分页；鉴权二进制下载；删除方案级联清理运行与文件。
- Worker：到期方案认领并推进 `next_run_at`（不补跑错过周期）；`pending` 运行认领执行；每次执行实时加载创建者当前权限/字段策略/数据范围；导出成功写本地存储与元数据、写 `report.export` 审计（附 `schedule_id/run_id/trigger`，不含数据行）；失败写脱敏 `error_message`；卡死运行恢复；每方案保留最近 N 条运行。
- 真实 Dashboard：`GET /api/v1/dashboard/summary` 仅需登录；五个分区（销售订单/采购订单/库存/库存预警/财务）按权限返回对象或 `null`；财务按发票/收付款读权限返回子集；受保护金额按字段权限省略/`***`/4 位字符串；按数据范围过滤；单只读快照事务。
- SDK / OpenAPI：`reportingApi` 新增视图/方案/运行/下载方法，新增 `dashboardApi.summary()`；`ApiClient.download` 复用既有鉴权/401 刷新/会话隔离/权限版本/错误信封；OpenAPI 升至 1.14.0（+8 路径、+12 schema、全部受保护响应带 `X-Permission-Version`）。
- 前端：`ReportCenterView` 增加保存视图交互；新增 `/report-schedules` 定时导出页面与菜单；`DashboardView` 接真实摘要（分区渲染、字段隐藏/`***` 提示、空态、错误重试、刷新、请求序号）；`check-frontend` 静态断言同步。
- 测试与文档：localfs/config/authmw/idempotency/reporting domain/app/infra 单测；`tests/api/stage4f2_test.go`（`TestStage4F2` 5 子测试）与 `scripts/test/stage4f2-api.ps1`（专用库 `mlf_erp_stage4f2_test`、端口 18109、Worker 进程 `worker-stage4f2`）；干净库 Stage 3B–4F2 回归 24 个顶层测试；迁移/数据/OpenAPI 核对；README、路线图、`docs/api/README.md` 与本报告同步。

### 1.2 非目标（留 4F-2B / 4G / 4H）

- S3/MinIO 对象存储适配、对象存储生命周期与多主机共享存储（4F-2A 仅本地文件系统，API 与 Worker 必须共享同一 `REPORT_STORAGE_DIR`）。
- Cron 表达式调度、任意相对日期模板（如“上月/昨日”）、按方案自定义时区（全部 UTC）。
- 报表目录/列的数据库自定义定义、自助 BI/拖拽、图表大屏。
- VAT 汇总/财务报表导出扩展、AR/AP 发票行级明细/手工开票改造。
- 报表缓存、同步导出异步化、并发导出限流/队列优化。
- 新权限码（复用 `report.read`、`report.export` 与各模块既有读权限）。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计 | `df7c362` |
| 实现计划 | `8851ea1` |
| 规格/计划修订（租户复合 FK、方案锁顺序、Dashboard 预警范围、日期成对规则、显式参数与滚动默认、下载媒体类型、审计载荷与下载缓冲限制） | `847048a`、`762148d`、`fdf3dc6`、`1c0b029`、`0d46fd0`、`91f5e82`、`db78707` |
| Task 1：迁移 39 视图/定时方案/运行表及租户复合外键修复 | `1e575c3`、`4dd82d5` |
| Task 2：平台配置/本地存储/共享 actor 加载/幂等路径及 actor 错误分类修复 | `72f76a2`、`597f657` |
| Task 3：reporting domain 视图/方案/运行/NextRun/Dashboard 类型与单测 | `a9b1560` |
| Task 4：PostgreSQL 仓储视图/方案/运行/认领/Dashboard 及删除锁竞态修复 | `9a4d0ee`、`6f2d1f2` |
| Task 5：app 保存视图/定时方案服务与参数规则（含摘要日期成对修复） | `4e61ede`、`ad21b9a` |
| Task 6：app Worker/Dashboard 与优雅退出/独立上下文修复 | `e74e27e`、`0953cdd`、`d291e64` |
| Task 7：HTTP 路由/下载/Dashboard、API 与 Worker 装配 | `2c49cd7` |
| Task 8：SDK 扩展、Dashboard API、OpenAPI 1.14.0 及下载媒体类型/选项修复 | `f360cf0`、`d071568` |
| Task 9：前端保存视图、定时导出页面、真实 Dashboard 与修复 | `dc41a46`、`c819913`、`e3dc357` |
| Task 10：接口集成测试、脚本、`package.json` 与 UTC 时间/时序稳健性修复 | `8095d98`、`a2f838a`、`bdf1a23` |
| Task 11：验证与 `pnpm test:api:stage4f` 过滤正则锚定修复 | `93d4b14` |
| 本报告与文档同步 | 本次文档提交 |

---

## 2. 权限、口径与实现要点

### 2.1 权限与审计

- **无新权限码**：迁移 39 不插入权限、不改变角色授权；`cmd/seed`/`cmd/demo` 无需追加权限。`report.read` / `report.export` 沿用 4F-1 定义与 admin/`demo_viewer` 授权。
- 路由权限：`/report-views*` 全部仅 `report.read`；方案列表/详情/运行列表仅 `report.read`；方案 `POST`/`PUT`/`DELETE`、`run-now` 与 `/report-runs/:id/download` 需要 `report.read` + `report.export`；`/dashboard/summary` 仅需登录（挂在受保护组）。缺少权限 403 `FORBIDDEN`。
- 所有者/超管：`owner_id` 恒为当前 actor 用户；普通用户仅本人视图/方案/运行；同租户共享视图对其他具备 `report.read` 的用户只读可见（PUT/DELETE 403），不可见视图/他人方案与运行返回 404；超级管理员可查看/管理同租户全部。
- 中间件位置：新增路由注册在 `fieldmw` 之后的受保护组，响应携带 `X-Permission-Version`；不注册到 `fieldperm` 路径映射（数据/字段过滤由 reporting 服务/Worker/Dashboard 服务显式执行）。
- 幂等：`POST /report-schedules` 与 `POST /report-schedules/:id/run-now` 加入 `idempotency.DefaultProtectedPaths`；重放与冲突规则沿用 Stage 4A。
- 审计（均不含报表数据行/文件内容）：
  - 视图：`report.view.create` / `report.view.update` / `report.view.delete`，`resource_type="report_view"`，create/update `after={id,name,report_key,params,is_shared}`，delete `after={id}`。
  - 方案：`report.schedule.create/update/delete/run`，`resource_type="report_schedule"`，create/update `after` 为脱敏方案定义（`id,name,report_key,params,format,frequency,hour,minute,day_of_week,day_of_month,enabled,next_run_at`），delete `after={id}`，run `after={run_id,schedule_id,trigger}`。
  - Worker 导出：`report.export`，`resource_type="report"`、`resource_id=<report_key>`、`after_data={report_key,format,params,row_count,schedule_id,run_id,trigger}`；审计失败仅记日志，不回滚已成功运行。

### 2.2 迁移 39 数据模型

- `erp.report_views`：`id` PK、`tenant_id` FK→`erp.tenants`、`owner_id`（无用户 FK，用户缺失 `owner_name=""`）、`name`/`report_key` 非空检查、`params jsonb DEFAULT '{}'`、`is_shared bool DEFAULT false`、时间戳；`UNIQUE (tenant_id, owner_id, report_key, name)`；索引 `(tenant_id, report_key, is_shared)`、`(tenant_id, owner_id)`。
- `erp.report_schedules`：同租户/owner 字段；`format IN ('csv','xlsx')`、`frequency IN ('daily','weekly','monthly')`、`hour 0–23`、`minute 0–59`、`day_of_week 1–7`、`day_of_month 1–28`；检查约束保证 daily 两者为空、weekly 仅 `day_of_week` 非空、monthly 仅 `day_of_month` 非空、`enabled=false` 时 `next_run_at IS NULL` 且启用时非空；`UNIQUE (tenant_id, owner_id, name)`、`UNIQUE (tenant_id, id)`；索引 `(next_run_at) WHERE enabled=true`、`(tenant_id, owner_id)`、`(tenant_id, report_key)`。
- `erp.report_schedule_runs`：运行快照（`report_key/format/params/owner_id`）、`trigger IN ('scheduled','manual')`、`status IN ('pending','running','succeeded','failed')`、`scheduled_for`（scheduled 非空、manual 为空检查）、`storage_key/filename/content_type/size_bytes/row_count/error_message/started_at/finished_at/created_at`；复合外键 `(tenant_id, schedule_id) REFERENCES erp.report_schedules(tenant_id, id) ON DELETE CASCADE`；部分唯一索引 `(schedule_id, scheduled_for) WHERE trigger='scheduled'`；索引 `(tenant_id, schedule_id, created_at DESC)`、`(status, created_at)`、`(tenant_id, owner_id)`。
- `storage_key` 仅内部使用，不出现在 API。

### 2.3 保存视图、定时方案与规则

- `params`：必须为 JSON 字符串键值对象；只允许该报表 `ReportParam` 声明参数名，`page`/`page_size`/未知 key 400；保存时经 `resolveParams` 校验与规范化后只保留显式传入的非空值（trim、UUID 小写、枚举/日期校验，空串省略）；未保存参数不固化，执行时按当前 UTC 应用报表默认值。`params` 缺省/null 视为 `{}`。
- 滚动默认日期规则：`sales-summary`、`sales-gross-profit`、`purchase-summary` 保存视图/方案时 `start_date` 与 `end_date` 必须同时提供或同时省略，仅提供一个返回 400 `BAD_REQUEST`（message 指出参数名）；其他报表日期/截止日期参数仍可单边提供。
- 名称 trim 后 1–100 rune；`report_key` 必须存在代码目录；`is_shared` 缺省 false；同 owner+report+name 重名 409 `CONFLICT`。
- `NextRun(frequency, hour, minute, dayOfWeek, dayOfMonth, now)` 纯函数（UTC）：daily 今日 `hour:minute` 严格大于 now 取今日否则次日；weekly 下一个 ISO 星期严格大于 now（同日已过/相等取 7 天后）；monthly 本月 `day_of_month`（1–28）严格大于 now 取本月否则下月同日；秒/纳秒归零。
- 方案创建/更新时 `next_run_at = enabled ? NextRun(..., now) : NULL`；更新不影响已存在 pending/running 运行快照；`run-now` 以方案当前 `report_key/format/params` 快照插入 manual pending 运行，202 返回运行对象，不修改 `next_run_at`，禁用方案也可执行。
- 删除方案：事务内先 `FOR UPDATE` 锁方案行、再锁该方案全部运行行（含尚未写入 `storage_key` 的 running/pending），收集非空 `storage_key` 后级联删除运行与方案，提交后 best-effort 删除文件；与 Worker 完成写入的并发竞态下，Worker 更新运行未命中时负责清理自己刚写入的文件。
- 下载：仅运行所有者或超管；要求 `status='succeeded'` 且 `storage_key` 对应文件存在，否则 404 `NOT_FOUND`（不泄露细节）；成功返回 `Content-Type=run.content_type`（缺失回退 `application/octet-stream`）、`Content-Disposition: attachment; filename="<run.filename>"`、`Content-Length=run.size_bytes`，经 `fieldmw` 保留 `X-Permission-Version`，错误为 JSON 信封。

### 2.4 Worker 执行与本地存储

- `cmd/worker` 启动加载配置，`DB_ENABLED=false` 报错退出；建立 pgxpool、`localfs`、system/reporting 仓储与服务；收到 SIGINT/SIGTERM 取消 ctx 并等待当前 tick 结束。
- 每 tick：
  1. 恢复卡死运行：`status='running' AND started_at < now() - staleAfter` → `failed`、`finished_at=now()`、`error_message='worker interrupted'`。
  2. 单事务认领到期方案：`enabled AND next_run_at IS NOT NULL AND next_run_at <= now() ORDER BY next_run_at LIMIT batch FOR UPDATE SKIP LOCKED`；插入 `scheduled`/`pending` 运行（`scheduled_for=原 next_run_at`、快照 report_key/format/params/owner_id），更新 `next_run_at=NextRun(..., now())`、`last_run_at=now()`、`updated_at=now()`；部分唯一索引防同一 `scheduled_for` 重复。
  3. 单事务认领 `pending` 运行：`ORDER BY created_at ASC, id ASC LIMIT batch FOR UPDATE SKIP LOCKED`，置 `running` 与 `started_at=now()`。
  4. 对每个认领运行：实时加载所属租户/owner 用户（缺失/未激活 → 失败 `owner unavailable or inactive`）；用共享 actor helper 构造与 HTTP 一致的 actor/字段/数据范围上下文；非超管要求 `report.read` + `report.export`（否则失败 `owner lacks report permission`，不生成文件）；调用 `ReportService.Export`（应用当前字段脱敏与数据范围）。
- 失败分类脱敏映射：`ErrReportNotFound` → `report not found`；`ErrInvalidInput` → `invalid report params`；`ErrExportTooLarge` → `report export exceeds 50000 rows`；存储写入失败 → `storage write failed`；其他 → `export failed`（详细错误只记日志，不写文件、不暴露 SQL/数据）。
- 成功：`storage_key = tenant/<tenant_id>/reports/<schedule_id>/<run_id>.<format>`；`LocalStore.Put` 原子写入；更新运行 `succeeded`、`storage_key`/`filename`/`content_type`/`size_bytes`/`row_count`/`finished_at`/`error_message=NULL`；写 `report.export` 审计（失败仅记日志）。
- 保留清理：按 `schedule_id` `created_at DESC, id DESC` 保留最新 `retention` 条运行（`pending`/`running` 永不清理）；超出的已结束运行删除记录并 best-effort 删除文件，单个删除失败仅记日志。
- `localfs`：`New(root)` 创建 `0o750` 目录；key 拒绝绝对路径、`.`/`..`、`..` 段与 `\`；`Put` 目标目录临时文件写入后 `os.Rename` 原子替换（目录 `0o750`/文件 `0o640`）；`Get` 不存在返回包裹 `storage.ErrNotFound` 的错误；`Delete` 不存在视为成功。
- 配置（`config.ReportingConfig`，`Load` 校验目录非空且其余项 >0）：

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `REPORT_STORAGE_DIR` | `dist/report-exports` | 本地导出根目录；API 与 Worker 必须共享同一目录（相对路径相对各自进程工作目录） |
| `REPORT_WORKER_INTERVAL` | `30s` | Worker 轮询 tick |
| `REPORT_WORKER_BATCH_SIZE` | `20` | 每类每次认领上限 |
| `REPORT_RUN_RETENTION` | `30` | 每方案保留最近 N 条运行/文件 |
| `REPORT_RUN_STALE_AFTER` | `15m` | `running` 超过该时长视为卡死并标失败 |

### 2.5 Dashboard 口径

- `GET /api/v1/dashboard/summary` 仅需登录（无新权限码）；单个只读 `REPEATABLE READ` 事务内完成；全部时间按 UTC：`month=YYYY-MM`，月区间 `[当月 1 日 00:00 UTC, 下月 1 日 00:00 UTC)`，`generated_at` RFC3339 UTC。
- 分区与权限：
  - `sales_orders`（`sales.order.read`）：本月 `order_date` 且 `status <> 'cancelled'` 的 `count` 与 `round(COALESCE(SUM(base_total_amount),0),4)::text`。
  - `purchase_orders`（`purchase.order.read`）：同上，源表 `purchase_orders`。
  - `inventory`（`inventory.balance.read`）：`inventory_balances` 中 `on_hand > 0` 的不同 `material_id` 数；`total_value = round(COALESCE(SUM(round(on_hand*avg_cost,4)),0),4)::text`（受 `inventory.balance.avg_cost` 保护）。
  - `inventory_alerts`（`inventory.alert.read`）：`inventory_stock_alerts` 中 `status='active'` 的 `count(*)`；无 `org_id` 列，经 `JOIN inventory_alert_rules r ON r.tenant_id=a.tenant_id AND r.id=a.rule_id` 对 `r.org_id` 应用数据范围。
  - `finance`：具备 `finance.invoice.read` 或 `finance.payment.read` 时非 `null`，仅含对应模块键。`finance.invoice.read` → `ar_outstanding`/`ap_outstanding`（`invoice_type='receivable'/'payable'`、`status IN ('open','partially_paid')`、`invoice_date <= 当天 UTC`、`base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount > 0`，受 `finance.invoice.total_amount` 保护）；`finance.payment.read` → `receipt_count`/`receipts_base`/`payment_count`/`payments_base`（本月 `payment_date`，金额受 `finance.payment.amount` 保护，计数不受保护）。
- 无权限分区返回 `null`；有权限但无数据返回 0/`"0.0000"` 对象。受保护金额：`allow` → 4 位小数字符串，`mask` → `"***"`，`deny` → 从对象省略；字段权限上下文缺失默认拒绝（省略）；计数不受字段策略影响。所有查询按租户与 `scope.FromActor` 对源表 `org_id` 过滤，无权限分区不执行 SQL。

### 2.6 SDK、OpenAPI 与前端

- SDK：`reportingApi` 新增 `views(params?)`、`createView`、`updateView`、`deleteView`、`schedules`、`schedule`、`createSchedule(input, options?)`、`updateSchedule`、`deleteSchedule`、`runSchedule(id, options?)`、`scheduleRuns`、`downloadRun(id)`；`downloadRun` 复用 `ApiClient.download`（鉴权、401 刷新一次、会话隔离、权限版本、错误 JSON 信封解析）。新增 `dashboardApi.summary()` 与 `DashboardSummary`/`SalesOrderMetric`/`PurchaseOrderMetric`/`InventoryMetric`/`InventoryAlertMetric`/`FinanceMetric` 类型。
- OpenAPI 1.14.0：新增 `/report-views`（GET/POST）、`/report-views/{id}`（PUT/DELETE）、`/report-schedules`（GET/POST）、`/report-schedules/{id}`（GET/PUT/DELETE）、`/report-schedules/{id}/run-now`（POST）、`/report-schedules/{id}/runs`（GET）、`/report-runs/{id}/download`（GET；200 声明 CSV/XLSX/octet-stream 二进制、`Content-Disposition`、`X-Permission-Version`）、`/dashboard/summary`（GET）；新增 12 个 schema（`ReportView`、`ReportViewInput`、`ReportSchedule`、`ReportScheduleInput`、`ReportScheduleRun`、`ReportScheduleRunList`、`DashboardSummary`、`SalesOrderMetric`、`PurchaseOrderMetric`、`InventoryMetric`、`InventoryAlertMetric`、`FinanceMetric`）；`/report-schedules` POST 与 `/report-schedules/{id}/run-now` 声明可选 `Idempotency-Key` 头。
- 前端：`ReportCenterView.vue` 在当前报表筛选区增加保存视图（列表/应用/保存/更新为当前筛选/重命名与共享切换/删除；共享视图标记“共享”且非本人只读；409/校验错误提示；递增请求序号丢弃过期响应；权限刷新重载视图列表；保留既有导出/钻取/权限刷新逻辑）。新增 `apps/web/src/views/reporting/ReportScheduleView.vue` 与路由 `/report-schedules`（`name: report-schedules`，`meta: {title:'定时导出', permission:'report.read'}`）及菜单“定时导出”：列表、新建/编辑动态参数、启用/禁用、立即执行（缺 `report.export` 禁用并提示）、运行记录分页/刷新、下载、删除；缺 `report.export` 时仅可读。`DashboardView.vue` 改用 `dashboardApi.summary()`：保留交付模式卡片，按分区渲染指标、字段隐藏/`***` 提示、全无权空态、loading、错误重试、刷新与请求序号。`scripts/test/check-frontend.mjs` 增加路由/菜单/页面/SDK/OpenAPI 静态断言。

---

## 3. 测试与验证结果

### 3.1 静态检查、单元测试与前端/SDK 检查（`93d4b14`）

| 命令 | 结果 | 耗时/备注 |
|---|---|---|
| `go vet ./...` | 通过（exit 0） | 4.25s |
| `go test ./... -count=1` | 全部 PASS（exit 0） | 9.24s；`reporting/domain` 0.081s、`reporting/app` 0.283s、`reporting/http` 0.399s、`reporting/infra/postgres` 0.119s、`platform/storage/localfs` 0.270s、`platform/authmw` 0.190s、`platform/idempotency` 0.207s、`platform/tabular` 0.337s |
| `pnpm typecheck:web` | 通过（exit 0） | 12.73s |
| `pnpm test:frontend` | 通过（`Frontend completeness check passed.`） | 0.65s |
| `pnpm test:sdk:permission-version` | 通过（`SDK permission-version check passed.`） | 2.95s |
| `pnpm build:web` | 通过（exit 0） | 23.29s（Vite built in 10.42s；仅有 >500 kB chunk 大小提示，`index` 978.52 kB） |

### 3.2 干净库 Stage 3B–4F2 回归（`mlf_erp_stage4f2_clean`，端口 18108）

流程：重建数据库 `mlf_erp_stage4f2_clean` → `migrate up`（39:false）→ `seed` → `demo` → `go build -o dist/api-stage4f2-clean.exe ./cmd/api` / `dist/worker-stage4f2-clean.exe ./cmd/worker` → 启动 API（`HTTP_ADDR=:18108`，`APP_ENV=test`，`DB_ENABLED=true`，`LOG_LEVEL=error`，`DATABASE_URL` 指向干净库，`REPORT_STORAGE_DIR=E:\project\work-tool\mlf-erp\dist\stage4f2-clean-exports`，`REPORT_WORKER_INTERVAL=200ms`，`REPORT_WORKER_BATCH_SIZE=10`，`REPORT_RUN_RETENTION=5`，`REPORT_RUN_STALE_AFTER=1m`）→ `/readyz` 返回 `code=OK` → 以同一环境启动 Worker → `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v`。

- **24 个顶层测试全部 PASS**，包 `ok github.com/mlf-erp/mlf-erp/tests/api 148.857s`，命令墙钟耗时 `151s`；测试结束时 API 与 Worker 均存活，随后停止并清理日志/二进制/存储目录。
- `TestStage4F2` 用时 `15.15s`；5 个子测试：`saved_views_crud_sharing_and_validation` 1.74s、`schedules_crud_validation_and_owner_isolation` 2.83s、`scheduled_and_manual_export_worker_execution` 5.44s、`worker_applies_current_permissions_field_data_scope` 1.62s、`dashboard_summary_metrics_permissions_fields_and_scope` 3.03s。
- 通过列表及耗时：Stage3B 2.69s、Stage3BAnonymous 0.00s、Stage3C 1.30s、Stage3D 4.45s、Stage3E 0.79s、Stage3F 1.96s、Stage3G 0.99s、Stage3H 2.74s、Stage3I 4.20s、Stage3J 15.51s、Stage3K 8.44s、Stage4A 1.78s、Stage4B2A 7.49s、Stage4B2B 9.45s、Stage4B2C 15.39s、Stage4B 3.90s、Stage4C2 2.60s、Stage4C2B 1.01s、Stage4C 4.77s、Stage4D1 9.19s、Stage4D2 13.18s、Stage4E 13.16s、TestStage4F2 15.15s、TestStage4F 8.64s。
- 未出现测试失败，未修改实现或测试逻辑。Worker 日志有一条 `ERROR report worker complete run success failed ... run <id> is not running`（删除方案与 Worker 完成写入并发竞态用例的预期清理路径，对应子测试通过）；测试日志另有一条 `stage4f2_test.go:2459: unexpected east payments in self scope: {...}`：共享干净库下其他套件数据命中该 `t.Logf` 诊断分支（非失败断言），该子测试的 Dashboard 与 SQL 对照仍全部通过。
- 性能烟测（`TestStage4F/large_dataset_pagination_performance_smoke`）：`keyword inventory-transactions page_size=50 took 34.3377ms`；`FetchAll 2000 rows across page_size=200 pages took 350.5805ms`；`EXPLAIN` 为 `Seq Scan on inventory_transactions t`（干净库数据量下规划器选择顺序扫描）。

### 3.3 迁移 39 验证

**空库往返（`mlf_erp_stage4f2_mig`）**

| 步骤 | `schema_migrations` | 三张新表 | 约束/索引 |
|---|---|---|---|
| `migrate up` | `39:false` | 3 | — |
| `migrate down -steps 1` | `38:false` | 0 | — |
| 再次 `migrate up` | `39:false` | 3 | 约束 26、索引 15、复合外键 `report_schedule_runs_schedule_fk` 1、部分唯一索引 `report_schedule_runs_scheduled_key` 1 |

**升级库（`mlf_erp_stage4f2_upgrade`：完整 up(39) + seed + demo 后）**

| 步骤 | version | 新表 | `permissions` | `role_permissions` | `field_permissions` | `finance_invoices` | `inventory_transactions` | `inventory_balances` | `sales_orders` | `purchase_orders` | `finance_payments` |
|---|---|---|---|---|---|---|---|---|---|---|---|
| up(39)+seed+demo | `39:false` | 3（0 行） | 84（`report.*` 2） | 108 | 34 | 5 | 5 | 3 | 2 | 3 | 2 |
| `down -steps 1` | `38:false` | 0 | 84 | 108 | 34 | 5 | 5 | 3 | 2 | 3 | 2 |
| `up` | `39:false` | 3（`views=0 schedules=0 runs=0`） | 84 | 108 | 34 | 5 | 5 | 3 | 2 | 3 | 2 |

（另：`data_scope_rules=0`、`audit_logs=0`、`users=4`、`tenants=1`。）Down 仅删除三张新表，既有迁移 38 对象与业务数据全部保留。

- **幂等**：对已升级库用 `psql -v ON_ERROR_STOP=1` 重复执行 `000039_reporting_operations.up.sql` 两次，两次退出码均 0（出现 `relation ... already exists, skipping` 通知，无错误）；执行后 `version=39:false`、新表 3、数据计数保持不变（permissions=84、field_permissions=34、finance_invoices=5、inventory_transactions=5、inventory_balances=3、sales_orders=2、purchase_orders=3、finance_payments=2、role_permissions=108）、`views=0 schedules=0 runs=0`、`constraints=26`、`indexes=15`、`composite_fk=1`、`partial_unique=1`。

### 3.4 干净库数据核对（`mlf_erp_stage4f2_clean`）

| 核对项 | 结果 |
|---|---|
| 新表/约束/索引 | `tables=3 constraints=26 indexes=15 tenant_fk=1 partial_unique=1` |
| 测试留下视图/方案/运行行 | `views=0 schedules=0 runs=0`（各状态均为 0，测试已清理） |
| `report.export` 审计总数 | 28 |
| 其中含 `schedule_id`/`run_id`/`trigger` | 10（Worker 定时/手动运行导出） |
| 其中含数据行（`items`/`rows`/`data`） | 0 |
| Worker 审计样例（`after_data`） | `{"format":"csv","params":{"keyword":"","material_id":"","warehouse_id":""},"run_id":"027e0382-a2be-4de1-aa70-feea49ccd2f8","trigger":"manual","row_count":56,"report_key":"inventory-balance","schedule_id":"e014e4ea-7398-46db-8157-ba708a2e3e12"}` |
| 审计动作计数 | `report.export` 28、`report.schedule.create` 13、`report.schedule.delete` 13、`report.schedule.run` 13、`report.schedule.update` 5、`report.view.create` 4、`report.view.delete` 4、`report.view.update` 2 |
| 方案/视图审计样例 | `report.schedule.create` `after_data` 含脱敏方案定义（`id/name/hour/format/minute/params/enabled/frequency/report_key/day_of_week/next_run_at/day_of_month`）；`report.schedule.run` 含 `{run_id,schedule_id,trigger:"manual"}`；delete 仅 `{id}`；均无数据行 |
| 孤儿检查 | `orphan_runs=0`（含运行引用不存在的方案）、`orphan_schedule_tenant=0`、`orphan_view_tenant=0`、`orphan_run_tenant=0`、`orphan_run_owner=0`、`orphan_schedule_owner=0`、`orphan_view_owner=0` |
| 4F-1/4E 既有核对 | `report.*` 系统权限 2、7 个报表索引全部存在、`field_permissions=55`、`data_scope_rules=0`、权限孤儿授权 0、`pending/running` 运行 0、`failed` 运行 0 |
| Dashboard 响应头 | `X-Permission-Version: 236` |

Dashboard 管理员摘要（登录 `admin` 调用 `GET /api/v1/dashboard/summary`，`generated_at=2026-12-31T12:02:54.6231555Z`，`month=2026-12`）与 SQL 对照：

| 指标 | API 值 | SQL 值 | 差额/判定 |
|---|---|---|---|
| 本月销售订单 `count` / `base_total` | 219 / `43612.1001` | 219 / `43612.1001` | 0，一致 |
| 本月采购订单 `count` / `base_total` | 132 / `26542.2941` | 132 / `26542.2941` | 0，一致 |
| 库存 `material_count` / `total_value` | 45 / `12844.3833` | 45 / `12844.3833` | 0，一致 |
| 未处理库存预警 `open_count` | 2 | 2 | 0，一致 |
| `ar_outstanding` | `14830.0000` | `14830.0000` | 0，一致 |
| `ap_outstanding` | `20754.2940` | `20754.2940` | 0，一致 |
| 本月收款 `receipt_count` / `receipts_base` | 94 / `20815.3401` | 94 / `20815.3401` | 0，一致 |
| 本月付款 `payment_count` / `payments_base` | 18 / `5075.4939` | 18 / `5075.4939` | 0，一致 |

（SQL 口径：`sales_orders`/`purchase_orders` 本月 UTC 且非 cancelled；库存为全租户 `inventory_balances` `on_hand>0` 物料数与 `SUM(round(on_hand*avg_cost,4))`；未结应收/应付按 `base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount > 0` 且 `invoice_date <= 当天 UTC`；收付款按本月 `payment_date`。）

### 3.5 OpenAPI 解析校验

临时 Go 程序使用 `github.com/goccy/go-yaml` 解析 `api/openapi.yaml` 后删除，输出：

```text
info.version=1.14.0
paths=124 schemas=216 headers=1 parameters=6 requestBodies=0 responses=0
path /report-views=true methods=GET,POST
path /report-views/{id}=true methods=DELETE,PUT
path /report-schedules=true methods=GET,POST
path /report-schedules/{id}=true methods=DELETE,GET,PUT
path /report-schedules/{id}/run-now=true methods=POST
path /report-schedules/{id}/runs=true methods=GET
path /report-runs/{id}/download=true methods=GET
path /dashboard/summary=true methods=GET
schema ReportView=true
schema ReportViewInput=true
schema ReportSchedule=true
schema ReportScheduleInput=true
schema ReportScheduleRun=true
schema ReportScheduleRunList=true
schema DashboardSummary=true
schema SalesOrderMetric=true
schema PurchaseOrderMetric=true
schema InventoryMetric=true
schema InventoryAlertMetric=true
schema FinanceMetric=true
refs=1031 unresolved_refs=0 permission_version_header_refs=160 permission_version_inline_headers=160
OPENAPI_OK
```

- 版本 `1.14.0`；paths 由 4F-1 的 116 增至 124（+8），schemas 由 204 增至 216（+12），headers 仍为 1。
- 全部 `$ref` 共 1031 处全部可解析（较 4F-1 的 929 增加 102），0 未解析；`X-Permission-Version` 响应头引用由 147 增至 160（+13 个新增受保护操作响应头）。

### 3.6 全量回归中的测试脚本修复与 `pnpm test:api:stage4f` / `stage4f2`

- 首次运行 `pnpm test:api:stage4f`（71.81s）失败：`scripts/test/stage4f-api.ps1` 的 `-run 'TestStage4F'` 为未锚定正则，新增 `TestStage4F2` 后同时匹配两者；该脚本只启动 API、不启动 Worker，导致 `TestStage4F2` 的 3 个依赖 Worker 的子测试轮询 10s 超时（`last status=pending`），`TestStage4F` 本身 6 个子测试全部通过。修复提交 `93d4b14` 将过滤改为 `-run '^TestStage4F$'`（仅测试脚本 1 行，无运行时代码改动）。
- 修复后重跑 `pnpm test:api:stage4f`：通过（exit 0），墙钟耗时 28.11s，包 `ok ... 7.045s`，`TestStage4F` 6.97s；子测试：`catalog_permissions_and_parameter_validation` 0.71s、`core_reports_reconcile_with_subledger_and_gl` 0.83s、`field_permissions_mask_and_deny_api_and_exports` 0.81s、`data_scope_filters_reports_and_exports` 0.65s、`pagination_export_drilldown_empty_and_errors` 0.42s、`large_dataset_pagination_performance_smoke` 0.44s；性能输出：keyword page 24.0549ms、FetchAll 2000 rows 317.5014ms、`EXPLAIN` 为 `Index Scan using inventory_transactions_report_idx on inventory_transactions t`。
- `pnpm test:api:stage4f2`（最终 HEAD `93d4b14` 重跑一次）：通过（exit 0），墙钟耗时 39.85s，包 `ok ... 13.052s`，`TestStage4F2` 12.98s；子测试：`saved_views_crud_sharing_and_validation` 1.02s、`schedules_crud_validation_and_owner_isolation` 1.92s、`scheduled_and_manual_export_worker_execution` 5.04s、`worker_applies_current_permissions_field_data_scope` 1.39s、`dashboard_summary_metrics_permissions_fields_and_scope` 2.92s。

---

## 4. 任务复审与修复记录

### 4.1 任务级复审/修复

| 任务 | 提交 | 复审结果与后续修复 |
|---|---|---|
| Task 1 迁移 39 三表/约束/索引 | `1e575c3`、`4dd82d5` | 规格合规 + 复审通过；首轮发现运行表跨租户引用缺口，修复为 `(tenant_id, schedule_id)` 租户复合外键后通过 |
| Task 2 平台配置/本地存储/共享 actor/幂等路径 | `72f76a2`、`597f657` | 复审通过（修复 actor 加载错误分类后） |
| Task 3 reporting domain 类型/NextRun/Dashboard DTO | `a9b1560` | 通过 |
| Task 4 PostgreSQL 仓储/认领/删除/Dashboard 查询 | `9a4d0ee`、`6f2d1f2` | 复审通过（修复方案删除与 Worker 完成写入锁竞态后） |
| Task 5 app 视图/方案服务与参数规则 | `4e61ede`、`ad21b9a` | 复审通过（补充摘要类报表日期成对规则后） |
| Task 6 app Worker 与 Dashboard 服务 | `e74e27e`、`0953cdd`、`d291e64` | 复审通过（修复 Worker 关闭取消安全与提交后独立上下文预算后） |
| Task 7 HTTP 路由/下载/Dashboard、API/Worker 装配 | `2c49cd7` | 通过（`fieldmw` 缓冲二进制下载记录为已知限制） |
| Task 8 SDK、Dashboard API、OpenAPI 1.14.0 | `f360cf0`、`d071568` | 复审通过（修正 OpenAPI 下载媒体类型与 SDK 方案选项后） |
| Task 9 前端保存视图/定时导出/真实 Dashboard | `dc41a46`、`c819913`、`e3dc357` | 复审通过（修复滚动默认日期固化与摘要日期成对快照后） |
| Task 10 接口集成测试/脚本/`package.json` | `8095d98`、`a2f838a`、`bdf1a23` | 复审通过（统一 UTC 时间戳并加固测试时序/审计轮询后） |
| Task 11 验证与文档 | `93d4b14` + 本次文档提交 | 验证完成；修复 `pnpm test:api:stage4f` 过滤正则误匹配 `TestStage4F2`（仅脚本 1 行）；最终复审待回填 |

### 4.2 Task 11 验证修复（`93d4b14`）

- `scripts/test/stage4f-api.ps1`：`go test ... -run 'TestStage4F'` 未锚定，Go 正则前缀匹配会同时选中 `TestStage4F2`；脚本不启动 Worker 时 3 个 Worker 相关子测试超时。改为 `-run '^TestStage4F$'` 后 `pnpm test:api:stage4f` 6 个 4F-1 子测试与包均通过，`pnpm test:api:stage4f2` 独立脚本继续覆盖 4F-2A 5 子测试。
- 干净库 Stage 3B–4F2 回归一次通过（24/24），迁移 39、数据核对与 OpenAPI 解析均未暴露实现问题；未修改任何运行时实现代码。

---

## 5. 独立复审

最终独立复审在实现/文档提交 `26bdf05` 上执行（范围 `1662432..26bdf05`，59 个文件），由两名未参与实现的独立子代理分别执行规格合规复审与代码质量复审；无需修改运行时实现代码，仅在回填提交中更新本报告并修正 README 一处陈旧限制说明。

### 5.1 独立规格合规复审

- **结论：SPEC COMPLIANT**（Critical / Important 均无）。
- 复核范围：迁移 39 三表/约束/租户复合外键/部分唯一索引/down/README、配置与 localfs/authmw 共享 actor/幂等路径、domain `NextRun`/JSON 类型/仓储接口、app 参数白名单/显式参数/摘要日期成对规则/视图与方案所有权/Worker 认领执行/权限实时加载/失败脱敏/审计/卡死恢复/保留清理/删除锁竞态/优雅取消、Dashboard 分区权限/字段 allow-mask-deny/数据范围/单只读快照 SQL、HTTP 路由/权限链/UUID/严格 JSON/错误映射/审计/下载响应头、`cmd/api` 与 `cmd/worker` 装配、SDK/OpenAPI 1.14.0/前端三个页面/静态检查、测试脚本与 24 个顶层测试证据、文档一致性。
- 复审只读核验：`go vet ./...`、`go test ./... -count=1`、`go vet -tags=integration ./tests/api`、`go test -tags=integration ./tests/api -list 'TestStage3|TestStage4'`（24 个）、`node scripts/test/check-frontend.mjs`、`node scripts/test/check-sdk-permission-version.mjs`、`pnpm typecheck:web` 均通过；OpenAPI 统计与报告一致（1.14.0、paths=124、schemas=216）。
- 非阻塞备注：`params` 值为 JSON `null` 时被当作空值省略（数字/布尔/对象等非字符串仍 400）；保留清理仅在成功运行后触发；`size_bytes` 为 0/null 时下载省略 `Content-Length`。均为边界输入/低概率情形，与计划一致，不构成规格违反。

### 5.2 独立代码质量复审

- **结论：APPROVED**（无 Critical / Important 缺陷）。
- 质量亮点：仓储/服务/Handler 的租户与所有者隔离一致、UUID 规范化；Worker 认领/推进/部分唯一索引冲突处理/删除锁顺序与完成写入竞态清理/优雅取消与独立后置上下文；Dashboard 单只读快照与字段/权限矩阵；localfs 防穿越与原子写；前端显式参数跟踪与滚动默认值不回写；OpenAPI 下载媒体类型与 SDK 幂等选项；集成测试具备专用库名防护、非空断言、时间边界处理与审计轮询。
- 复审只读核验：`go vet ./...`、`go test ./... -count=1`、`go vet -tags=integration ./tests/api`、`pnpm typecheck:web`、`pnpm test:frontend`、`gofmt -l` 均通过。
- 非阻塞备注与处置：
  1. `params` 值 JSON `null` 被接受为省略（与 5.1 同项）——记录为已知边界，不阻塞。
  2. Worker 在 `Put` 完成与 `CompleteRunSuccess` 之间硬崩溃可能留下未记录 `storage_key` 的孤儿文件（确定性 key，当前无 GC）——记录为后续 4G/清理任务改进项。
  3. `README.md` 4F-1 已知限制仍写“报表定义/保存筛选/定时导出/真实 Dashboard 待后续”——**本次回填已更新**为 4F-2B/4G 剩余范围。
  4. `scripts/test/stage4f2-api.ps1` 使用 `-run 'TestStage4F2'` 未锚定——无同名前缀测试，运行正确；可后续统一为 `^TestStage4F2$`。
  5. 集成测试中一处非失败诊断日志与零认领 Info 日志偏噪、前端两页存在少量参数映射/校验重复——均为非阻塞可维护性建议。

### 5.3 最终结论

Stage 4F-2A 通过独立规格与代码质量复审（**SPEC COMPLIANT / APPROVED**），验收项满足；无遗留阻塞问题，分支可推送并按流程收尾。4F-2B（VAT/财务报表导出扩展、AR/AP 发票行级/手工开票、缓存/异步导出优化等）及 4G/4H 留待后续阶段。

---

## 6. 已知限制

- **4F-2B / 4G / 4H 待后续**：VAT 汇总/财务报表导出扩展、AR/AP 发票行级明细与手工开票改造、报表目录/列数据库自定义、自助 BI/图表大屏；S3/MinIO 对象存储与多主机共享存储；报表缓存、同步导出异步化、并发限流/队列优化；性能/安全/可观测性/灾备加固与质量体验。
- **本地存储单机约束**：仅实现本地文件系统 `localfs`；API 与 Worker 必须指向同一共享 `REPORT_STORAGE_DIR`（相对路径相对各自进程工作目录），多主机部署不适用；`Delete` 幂等、原子写，但文件删除为 best-effort（失败仅记日志）；方案删除后存储残留需人工清理。
- **调度能力边界**：仅固定 `daily`/`weekly`/`monthly`（UTC），无 cron 表达式、无相对日期模板（“上月/昨日”）、无按方案自定义时区；不补跑错过周期，Worker 在认领时刻以当前时间重新计算 `next_run_at`；`run-now` 仅入队不取消/重试；删除方案不影响已写入存储但被并发清理路径覆盖的运行（由 Worker 清理刚写文件）。
- **滚动默认日期**：保存视图/方案不固化未显式传入的日期；摘要类报表（`sales-summary`、`sales-gross-profit`、`purchase-summary`）必须成对保存/省略 `start_date`/`end_date`；执行时默认日期按执行时刻 UTC 计算，跨月后同一方案可能产生不同日期区间。
- **下载缓冲**：`fieldmw` 对受保护 2xx 响应统一在内存缓冲后写出（既有中间件行为），`/report-runs/:id/download` 的响应体会经 `fieldmw` 缓冲（与 4F-1 同步导出一致，受 50,000 行上限约束，单文件有界）；后续 4G 可为二进制下载路径增加旁路/流式直写以降低大文件并发内存占用。下载要求运行 `succeeded` 且文件仍存在（不在保留范围内的旧运行文件已删除，返回 404）。
- **Worker 限制**：Worker 依赖数据库（`DB_ENABLED=false` 直接退出）；每 tick 串行处理认领运行（不同运行可跨 Worker 并行，单 Worker 内顺序执行）；失败原因脱敏后不暴露底层 SQL/数据；卡死运行按 `started_at` 判定并标记 `worker interrupted`，长时间导出可能被误判（取决于 `REPORT_RUN_STALE_AFTER` 配置）；保留清理仅在成功运行后触发且仅按条数，不按磁盘容量；若 Worker 在写文件成功后、更新运行成功前硬崩溃，确定性 storage key 文件可能成为无数据库记录的孤儿文件（需后续孤儿清理/GC）。
- **参数边界**：`params` 中值为 JSON `null` 时按省略处理（数字/布尔/数组/对象等非字符串值返回 400）；视图/方案仅保存显式参数，摘要类报表日期必须成对提供或省略。
- **权限与审计**：无新权限码；保存视图仅需 `report.read`（共享视图对其他用户只读）；`owner_id` 无用户外键，用户缺失时 `owner_name=""` 且 Worker 运行失败 `owner unavailable or inactive`；审计写失败仅记日志不回滚；`report.export` 审计不含数据行；`report-views`/`report-schedules`/`dashboard/summary` 不注册到 `fieldperm` 路径映射，由服务层显式应用字段与数据范围。
- **Dashboard 口径**：全部按 UTC 当月/当天；财务为发票表头口径（不含行级明细、不回溯历史核销/重估时点）；库存价值为全余额行 `SUM(round(on_hand*avg_cost,4))`，预警经规则 `org_id` 过滤；有权限无数据返回 0 对象、无权限返回 `null`；字段权限上下文缺失默认拒绝（金额键省略）；字段权限策略变更下一次请求生效（无缓存）。
- **沿用 4F-1 的限制**：`/report-options` 按租户返回且 `keyword` 未限长/无返回上限；报表 `self` 数据范围按 `org_id` 过滤；账龄/对账/对账 GL 时点语义、CSV 公式防护（危险前缀加 `'`）、XLSX 最小 OOXML inline string、导出 50,000 行上限与 OFFSET 分页、摘要类默认日期 UTC 与销售/采购汇总 `partners` 内连接均保持不变。
- **测试覆盖边界**：`internal/modules/reporting/http` 已有 handler 单测但端到端错误映射/下载响应头主要由 `TestStage4F2` 接口测试覆盖；README、`docs/api/README.md`、路线图与 `internal/modules/reporting/README.md` 已同步 4F-2A。
