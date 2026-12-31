# API 契约

- OpenAPI 文件：`api/openapi.yaml`
- 当前 `packages/sdk` 为手写的最小客户端。
- 后续通过 OpenAPI 生成 TypeScript SDK，确保前后端类型一致。

约定：

- 金额、数量使用字符串传输。
- 响应统一为 `{ code, message, data, request_id }`。
- 租户通过 `X-Tenant-ID` 传递；开发环境省略时使用默认租户。
- 错误码包含 `BAD_REQUEST`、`UNAUTHORIZED`、`FORBIDDEN`、`FIELD_WRITE_FORBIDDEN`、`SYSTEM_PERMISSION`、`PERMISSION_IN_USE`、`REPORT_EXPORT_TOO_LARGE`、`CAPABILITY_REQUIRED`、`LIMIT_EXCEEDED`、`LICENSE_EXPIRED`。
- Stage 4E 起受保护响应返回 `X-Permission-Version`；登录/刷新/`/auth/me` 返回 `permission_version` 与 `field_access`。字段级读策略在服务端响应写出前执行（隐藏删除字段、脱敏返回 `***`），字段写越权在进入业务处理前返回 403 `FIELD_WRITE_FORBIDDEN`。

## 报表中心 API（Stage 4F-1，OpenAPI 1.13.0）

- 权限：`report.read` 可访问目录/元数据/数据/筛选项；`report.export` 仅在导出时叠加校验（`GET /reports/:key/export` 同时要求 `report.read` 与 `report.export`）；缺少权限返回 403 `FORBIDDEN`。
- 端点（前缀 `/api/v1`）：
  - `GET /reports`：11 个内置报表目录 `{items:[{key,title,category,description}]}`（按 category、key 稳定排序）。
  - `GET /report-options?keyword=`：筛选项 `{customers,suppliers,warehouses,materials}`，按租户返回，`keyword` 按编码/名称过滤。
  - `GET /reports/:key`：元数据 `{key,title,category,description,params,columns,exportable}`；`columns` 已按字段权限剔除 `deny` 列，`exportable` 表示当前用户同时具备 `report.read` 与 `report.export`。
  - `GET /reports/:key/data`：JSON 信封 `{report_key,columns,items,total,page,page_size,totals,generated_at}`；`page` 默认 1，`page_size` 默认 20（范围 1–200）；`totals` 为全部筛选结果合计；`items[].drilldown` 为 `{report_key,params}`。
  - `GET /reports/:key/export?format=csv|xlsx`：同步导出全部筛选结果（不受分页限制，按报表默认排序），成功返回文件二进制而非 JSON 信封；错误仍返回标准 JSON 信封与 4xx 状态码。需同时具备 `report.read` 与 `report.export`。
- 参数与错误：非法日期/日期范围、UUID、枚举（`doc_type`/`direction`）、`format`、`page`/`page_size` 返回 400 `BAD_REQUEST`（message 指出参数）；未知报表 404 `NOT_FOUND`；导出数据行（不含表头/合计）超过 50,000 返回 400 `REPORT_EXPORT_TOO_LARGE`；内部查询失败 500 `INTERNAL`（不泄露 SQL/数据）。
- 权限与口径：所有报表按调用者数据范围（`all/company/dept/self`）过滤后计算；字段权限统一作用于元数据列、行值、合计与导出（`deny` 省略、`mask` 返回 `"***"`），对账报表 `subledger-gl-reconciliation` 按行（`ar`/`ap`/`inventory`）应用对应字段策略；排序仅使用业务键，不按受保护金额排序。
- 二进制导出响应：`Content-Type: text/csv; charset=utf-8` 或 `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`；`Content-Disposition: attachment; filename="report-<key>-<YYYYMMDD-HHMMSS>.csv|xlsx"`；响应经 `fieldmw` 保留 `X-Permission-Version`（CORS 已暴露）并受 `Authorization` 保护。CSV 为 UTF-8 BOM + RFC4180，对以 `=`、`+`、`@`、Tab、CR 开头或以 `-` 开头的非纯数字文本前置 `'` 防公式注入（负数金额/数量保持原样）；XLSX 为单工作表 `数据` 的最小 OOXML，单元格使用 inline string（与 API 字符串一致，含 `"***"`）。
- 审计：导出成功后写 `audit_logs`：`action='report.export'`、`resource_type='report'`、`resource_id=<report key>`、`after_data={report_key,format,params,row_count}`（不包含数据行）；审计写入失败仅记录日志，不回滚已生成文件。
- SDK：`@mlf-erp/sdk` 的 `reportingApi` 提供 `catalog()`、`get(key)`、`data(key, params)`、`options(params?)`、`export(key, params, format)`；二进制下载与 JSON 请求共享鉴权、权限版本处理、401 刷新一次与会话隔离逻辑，导出错误按 JSON 信封解析为 `ApiError`。

## 报表运营 API（Stage 4F-2A，OpenAPI 1.14.0）

- 权限（无新权限码）：
  - `/report-views*` 全部仅需 `report.read`（保存视图不要求 `report.export`）。
  - `/report-schedules` 的 `GET` 列表/详情与 `GET /report-schedules/:id/runs` 需要 `report.read`；`POST/PUT/DELETE /report-schedules*`、`POST /report-schedules/:id/run-now` 与 `GET /report-runs/:id/download` 需要同时具备 `report.read` 与 `report.export`。缺少权限返回 403 `FORBIDDEN`。
  - `GET /dashboard/summary` 仅需登录（挂在受保护组，不要求额外权限码）。
  - 所有者隔离：普通用户仅能访问本人视图/方案/运行；同租户共享视图对其他具备 `report.read` 的用户只读可见；方案/运行对其他用户按不存在处理返回 404 `NOT_FOUND`（共享视图他人 PUT/DELETE 返回 403 `FORBIDDEN`）；超级管理员可查看/管理同租户全部视图、方案、运行与下载。
- 保存视图（前缀 `/api/v1`）：
  - `GET /report-views?report_key=`：`{items:[ReportView...]}`，含本人全部视图与同租户 `is_shared=true` 视图（超管为同租户全部），按 `report_key ASC, is_owner DESC, name ASC, id ASC` 排序；未知 `report_key` 返回空列表。
  - `POST /report-views`：请求 `{name, report_key, params?, is_shared?}`，201 返回 `ReportView`；同 `(tenant_id, owner_id, report_key, name)` 冲突返回 409 `CONFLICT`。
  - `PUT /report-views/:id`：全量替换（`report_key` 可改但必须存在，`is_shared` 缺省 false），200 返回更新后 `ReportView`；重名 409，不可见/不存在 404。
  - `DELETE /report-views/:id`：成功 200 `{id}`。
  - `ReportView`：`{id,name,report_key,params,is_shared,is_owner,owner_name,owner_id,created_at,updated_at}`；`params` 为对象（无则 `{}`）；`owner_name` 在用户缺失时为 `""`。
- 定时导出方案与运行（前缀 `/api/v1`）：
  - `GET /report-schedules`：`{items:[ReportSchedule...]}`，普通用户仅本人、超管同租户全部，按 `created_at DESC, id DESC` 排序；`GET /report-schedules/:id` 返回单个方案（不存在/非本人 404）。
  - `POST /report-schedules`：请求 `{name, report_key, params?, format, frequency, hour, minute, day_of_week?, day_of_month?, enabled?}`，201 返回含服务端 UTC `next_run_at` 的 `ReportSchedule`；`PUT /report-schedules/:id` 全量替换并重算 `next_run_at`（禁用为 `null`），不影响已存在运行的快照；`DELETE /report-schedules/:id` 级联删除运行并清理本地文件，返回 `{id}`。重名 409 `CONFLICT`。
  - `POST /report-schedules/:id/run-now`：返回 202 及新建的 `ReportScheduleRun`（`trigger="manual"`、`status="pending"`、`scheduled_for=null`），不修改 `next_run_at`，方案禁用时也允许。
  - `GET /report-schedules/:id/runs?page=&page_size=`：分页 `{items:[ReportScheduleRun...], total, page, page_size}`，默认 `page=1`、`page_size=20`、范围 1–200，按 `created_at DESC, id DESC` 排序。
  - `ReportSchedule`：`{id,name,report_key,params,format,frequency,hour,minute,day_of_week,day_of_month,enabled,next_run_at,last_run_at,owner_id,owner_name,created_at,updated_at}`（`day_of_week`/`day_of_month`/`next_run_at`/`last_run_at` 可 `null`，`owner_name` 缺失时 `""`）。
  - `ReportScheduleRun`（**不含 `storage_key`**）：`{id,schedule_id,owner_id,report_key,format,params,trigger,status,scheduled_for,started_at,finished_at,row_count,size_bytes,filename,content_type,error_message,created_at}`，未产生字段为 `null`。
- 二进制下载 `GET /report-runs/:id/download`：仅运行所有者或超管；要求 `status="succeeded"` 且本地文件存在，否则返回 404 `NOT_FOUND`（不泄露文件缺失细节）；成功直接返回文件二进制：`Content-Type=run.content_type`（缺失时 `application/octet-stream`）、`Content-Disposition: attachment; filename="<run.filename>"`、`Content-Length=run.size_bytes`，经 `fieldmw` 保留 `X-Permission-Version`；失败路径仍返回标准 JSON 错误信封。
- 参数与校验：
  - 视图/方案 `params` 必须为字符串键值对象（非对象/非字符串值 400 `BAD_REQUEST`）；仅允许该报表 `ReportParam` 声明的参数名，`page`/`page_size`/未知 key 一律 400；保存时只保留显式传入的非空参数并按 4F-1 规则规范化（trim、UUID 小写、枚举/日期校验），空串省略。缺省/null `params` 视为 `{}`。
  - 滚动默认日期规则：对 `sales-summary`、`sales-gross-profit`、`purchase-summary`，保存视图/方案时 `start_date` 与 `end_date` 必须同时提供或同时省略（仅提供一个返回 400，message 指出参数名）；其他报表日期参数仍可单边提供。未保存的日期参数在执行时按当前 UTC 应用报表默认值（摘要类=当月至今；`as_of`=执行当天；明细/流水未传日期=全量）。
  - 名称 trim 后 1–100 rune；`format` 规范化为 `csv`/`xlsx`；`frequency` 为 `daily`/`weekly`/`monthly`；`hour` 0–23、`minute` 0–59；weekly 必须提供 `day_of_week`（1–7，ISO 周一=1）且 `day_of_month` 必须缺省/null；monthly 必须提供 `day_of_month`（1–28）且 `day_of_week` 必须缺省/null；daily 两者必须缺省/null。
  - 错误：校验失败 400 `BAD_REQUEST`（message 指明字段）、未认证 401 `UNAUTHORIZED`、无权限 403 `FORBIDDEN`、不可见/不存在 404 `NOT_FOUND`、重名 409 `CONFLICT`、内部错误 500 `INTERNAL`（不泄露 SQL/数据）。
- 幂等：`POST /api/v1/report-schedules` 与 `POST /api/v1/report-schedules/:id/run-now` 加入 `idempotency.DefaultProtectedPaths`，沿用 Stage 4A 规则（`Idempotency-Key` 默认可选；同租户+用户+key+method+path+同请求体重放首次响应并带 `Idempotency-Replayed: true`，异体 409 `IDEMPOTENCY_CONFLICT`）。
- 审计（均不含数据行/文件内容）：视图 `report.view.create/update/delete`（`resource_type="report_view"`，create/update `after` 含 `{id,name,report_key,params,is_shared}`，delete 含 `{id}`）；方案 `report.schedule.create/update/delete/run`（`resource_type="report_schedule"`，create/update `after` 含脱敏方案定义，delete 含 `{id}`，run 含 `{run_id,schedule_id,trigger}`）；Worker 导出写 `report.export`（`resource_type="report"`、`resource_id=<report_key>`，`after_data={report_key,format,params,row_count,schedule_id,run_id,trigger}`）。
- Worker 与存储配置：`cmd/worker` 独立进程按 `REPORT_WORKER_INTERVAL`（默认 `30s`）轮询、每批 `REPORT_WORKER_BATCH_SIZE`（默认 `20`），`FOR UPDATE SKIP LOCKED` 认领到期方案与 `pending` 运行；每次执行实时加载创建者当前权限/字段策略/数据范围；卡死 `running` 超过 `REPORT_RUN_STALE_AFTER`（默认 `15m`）标记 `failed`；每方案保留最近 `REPORT_RUN_RETENTION`（默认 `30`）条运行（`pending`/`running` 不清理）；`REPORT_STORAGE_DIR` 默认 `dist/report-exports`，**API 与 Worker 必须共享同一目录**；`DB_ENABLED=false` 时 Worker 报错退出。不补跑错过周期（认领时以当前时刻计算下一次 `next_run_at`）。
- Dashboard `GET /dashboard/summary`：返回 `{generated_at, month, sales_orders, purchase_orders, inventory, inventory_alerts, finance}`。`generated_at` 为 UTC RFC3339，`month` 为 UTC `YYYY-MM`；无权限分区（`sales_orders`/`purchase_orders`/`inventory`/`inventory_alerts`/`finance`）为 `null`，有权限无数据返回 0/`"0.0000"` 对象。`finance` 仅当具备 `finance.invoice.read` 或 `finance.payment.read` 时非 `null`，并只包含有权限模块的键：`finance.invoice.read` → `ar_outstanding`/`ap_outstanding`（受 `finance.invoice.total_amount` 保护）；`finance.payment.read` → `receipt_count`/`receipts_base`/`payment_count`/`payments_base`（金额键受 `finance.payment.amount` 保护，计数不受保护）。`inventory.total_value` 受 `inventory.balance.avg_cost` 保护。金额字段：`allow` 返回 4 位小数字符串，`mask` 返回 `"***"`，`deny` 从对象中省略；字段权限上下文缺失默认拒绝（省略）。查询在单个只读 `REPEATABLE READ` 事务内完成，按租户与调用者数据范围（源表 `org_id`；库存预警经 `inventory_alert_rules.org_id`）过滤。响应带 `X-Permission-Version`。
- SDK：`reportingApi` 新增 `views(params?)`、`createView(input)`、`updateView(id, input)`、`deleteView(id)`、`schedules()`、`schedule(id)`、`createSchedule(input, options?)`、`updateSchedule(id, input)`、`deleteSchedule(id)`、`runSchedule(id, options?)`、`scheduleRuns(id, params?)`、`downloadRun(id)`（复用 `ApiClient.download`，401 刷新一次/会话隔离/权限版本/错误信封）；新增 `dashboardApi.summary()`（类型 `DashboardSummary`/`SalesOrderMetric`/`PurchaseOrderMetric`/`InventoryMetric`/`InventoryAlertMetric`/`FinanceMetric`）。
- OpenAPI 1.14.0：新增 `/report-views`（GET/POST）、`/report-views/{id}`（PUT/DELETE）、`/report-schedules`（GET/POST）、`/report-schedules/{id}`（GET/PUT/DELETE）、`/report-schedules/{id}/run-now`（POST）、`/report-schedules/{id}/runs`（GET）、`/report-runs/{id}/download`（GET，200 为二进制 + `Content-Disposition` + `X-Permission-Version`）、`/dashboard/summary`（GET）；新增 `ReportView`、`ReportViewInput`、`ReportSchedule`、`ReportScheduleInput`、`ReportScheduleRun`、`ReportScheduleRunList`、`DashboardSummary`、`SalesOrderMetric`、`PurchaseOrderMetric`、`InventoryMetric`、`InventoryAlertMetric`、`FinanceMetric` 等 schema。
