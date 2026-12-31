# Stage 4F-2A 设计规格：报表运营增强（保存视图、定时导出、真实 Dashboard）

> 日期：2026-12-31
> 阶段：Stage 4F-2A（4F-2 第一批；4F-2B 预留 VAT/财务报表导出、AR/AP 发票行级/手工开票、缓存/异步同步导出优化）
> 依赖：Stage 4F-1（reporting 报表引擎/导出/字段与数据范围）、Stage 4E（字段权限/数据范围/权限版本）、Stage 4A（幂等）
> 基线分支：`stage-4f-2a-reporting-operations`（基于 `stage-4f-1-core-reporting`）

## 1. 目标与范围

### 1.1 目标

补全报表中心的运营闭环：
1. **报表保存视图**：把当前筛选参数保存为可复用视图（私有/共享只读），可应用、更新、删除。
2. **定时导出与立即执行**：保存固定频率（每日/每周/每月，UTC）导出方案，由独立 `cmd/worker` 轮询到期方案/排队运行，按创建者当前权限与数据范围生成 CSV/XLSX 文件写入本地存储，提供运行记录与鉴权下载、失败原因、卡死恢复与保留清理。
3. **真实 Dashboard 摘要**：工作台显示本月销售/采购订单数与本位币金额、库存摘要（在库物料数/库存价值/未处理预警数）、财务摘要（未结应收/应付、本月收款/付款笔数及金额），按模块读权限显隐、按数据范围过滤、受保护金额按字段权限省略或 `***`。

### 1.2 范围

- 迁移 39：`report_views`、`report_schedules`、`report_schedule_runs` 三张表及相关索引/唯一约束；无新权限码。
- `internal/platform/storage/localfs`：基于本地文件系统的 `storage.Store` 适配器；`storage.ErrNotFound` 哨兵错误。
- `internal/platform/config`：新增 `REPORT_STORAGE_DIR`、`REPORT_WORKER_INTERVAL`、`REPORT_WORKER_BATCH_SIZE`、`REPORT_RUN_RETENTION`、`REPORT_RUN_STALE_AFTER`。
- `internal/modules/reporting`：domain/app/infra/http 扩展保存视图、定时方案、运行与下载、Dashboard 摘要；`cmd/worker` 接入真实轮询；`cmd/api` 接入新路由与本地存储；共享的 actor 加载逻辑供 HTTP 鉴权与 Worker 复用。
- SDK：`reportingApi` 增加视图/方案/运行/下载方法；新增 `dashboardApi.summary()`；OpenAPI 1.14.0。
- 前端：`ReportCenterView` 增加保存视图（保存/应用/共享/更新/删除）；新增 `/report-schedules` 页面（列表、新建/编辑动态参数、启用/禁用、立即执行、运行记录、下载、删除）与菜单；`DashboardView` 接真实指标（分区显示/脱敏/空态/错误重试/交付模式）。
- 测试：单测（本地存储、NextRun、参数校验、Worker 执行/失败/清理、Dashboard 权限与字段遮蔽、视图/方案服务）、Stage 4F-2A 接口测试与脚本（API+Worker 双进程）、迁移 39 往返/升级/幂等、干净库 Stage 3B–4F2 回归、OpenAPI 解析、数据核对、文档与报告、独立复审。

### 1.3 非目标（留 4F-2B / 4G / 4H）

- S3/MinIO 对象存储适配、对象存储生命周期/多主机共享存储；4F-2A 仅本地文件系统（API 与 Worker 必须使用同一 `REPORT_STORAGE_DIR`）。
- Cron 表达式调度、任意相对日期模板（如“上月/昨日”）——4F-2A 保存静态筛选参数，未传日期时由报表默认值在执行时按当前 UTC 计算（摘要类=当月至今；`as_of`=执行当天；明细/流水未传日期=全量）。
- 报表目录/列的数据库自定义定义、自助 BI/拖拽、图表大屏。
- VAT 汇总/财务报表导出扩展、AR/AP 发票行级明细/手工开票改造。
- 同步导出异步化、报表缓存、并发导出限流/队列优化。
- 新权限码：复用 `report.read`、`report.export` 及各模块既有读权限。

## 2. 通用约定

- **时间**：调度计算、`next_run_at`、`last_run_at`、`scheduled_for`、Dashboard 月份与 `generated_at` 全部使用 UTC；API 时间字段 RFC3339，日期 `YYYY-MM-DD`。
- **金额/数量格式**：沿用 4F-1（金额 4 位、数量 6 位、单价 4 位、单位成本/均价 6 位、百分比 2 位；金额字符串）。Dashboard 金额返回 4 位小数字符串。
- **ID**：UUID 输入接受大写/无连字符并规范化为小写带连字符；未知 ID 按资源语义返回 404。
- **所有者与超管**：`owner_id` 为创建者用户 ID；创建者/更新者只能以当前 actor 的 `TenantID`/`UserID` 写入。超级管理员（`actor.IsSuperAdmin`）可查看/管理同租户所有视图、方案、运行与下载；普通用户仅本人（共享视图可只读）。
- **参数字典**：视图/方案 `params` 为 `map[string]string`（JSON object，值必须为字符串；非字符串/非对象 400）。只允许该报表 `ReportParam` 声明的参数名；`page`/`page_size`/未知 key 一律 400（message 指出参数名）。保存/更新时用 `resolveParams` 校验类型并通过后，**只保留显式传入的非空参数**并按 4F-1 规范化（UUID 小写、trim、枚举/日期校验）；空字符串省略；未传参数不在存储中固化，执行时按当前时间应用报表默认值。`params` 缺省/null 视为 `{}`。**滚动默认日期规则**：对使用当月默认日期的摘要类报表（`sales-summary`、`sales-gross-profit`、`purchase-summary`），保存视图/方案时 `start_date` 与 `end_date` 必须同时提供或同时省略（仅提供一个返回 400 `BAD_REQUEST`，message 指出 `start_date`/`end_date`），避免固化 `end_date` 与后续月份滚动默认 `start_date` 冲突导致永久失败；其他报表的日期参数/日期截止参数仍可单边提供。
- **名称**：视图/方案 `name` trim 后 1–100 个 rune；为空/超长 400。
- **错误信封**：沿用 `{code,message,data,request_id}`；错误码 `BAD_REQUEST`(400)、`UNAUTHORIZED`(401)、`FORBIDDEN`(403)、`NOT_FOUND`(404)、`CONFLICT`(409)、`REPORT_EXPORT_TOO_LARGE`(400)、`INTERNAL`(500)。
- **数据/字段权限**：视图/方案/运行 API 不承载报表数据行；Worker 生成文件与 Dashboard 摘要均在服务层基于当前 `fieldperm.Access` 与 `scope.Filter` 过滤；`/dashboard/summary`、`/report-views*`、`/report-schedules*`、`/report-runs/:id/download` 不注册到 `fieldperm` 路径映射（不依赖 `fieldmw` 二次过滤），但仍在 `fieldmw` 之后以注入访问上下文与 `X-Permission-Version`。

## 3. 保存视图

### 3.1 数据模型（`erp.report_views`）

| 列 | 类型/约束 |
|---|---|
| `id` | `uuid PRIMARY KEY` |
| `tenant_id` | `uuid NOT NULL REFERENCES erp.tenants(id)` |
| `owner_id` | `uuid NOT NULL` |
| `name` | `text NOT NULL CHECK (btrim(name) <> '')` |
| `report_key` | `text NOT NULL` |
| `params` | `jsonb NOT NULL DEFAULT '{}'::jsonb` |
| `is_shared` | `boolean NOT NULL DEFAULT false` |
| `created_at` / `updated_at` | `timestamptz NOT NULL DEFAULT now()` |

约束/索引：`UNIQUE (tenant_id, owner_id, report_key, name)`；`INDEX (tenant_id, report_key, is_shared)`；`INDEX (tenant_id, owner_id)`。无数据库外键到用户（与业务表一致），`owner_id` 用户缺失时 `owner_name` 返回空字符串。

### 3.2 API

- `GET /api/v1/report-views?report_key=`（`report.read`）
  - 返回 `{items:[ReportView...]}`：当前用户自己的全部视图 + 同租户其他用户的 `is_shared=true` 视图（可按 `report_key` 过滤；未知 `report_key` 仅返回空列表，不报 404；超管返回同租户全部视图）。
  - `ReportView` JSON：`{id,name,report_key,params,is_shared,is_owner,owner_id,owner_name,created_at,updated_at}`；`is_owner = (owner_id == actor.UserID)`；`params` 为对象（无则 `{}`）。
  - 排序：`report_key ASC, is_owner DESC, name ASC, id ASC`。
- `POST /api/v1/report-views`（`report.read`）
  - 请求：`{name, report_key, params?, is_shared?}`；`report_key` 必须存在于代码目录（否则 400 `BAD_REQUEST`）；`params` 按 §2 校验；`is_shared` 默认 false。
  - 201 返回新建 `ReportView`；同 owner+report+name 冲突 409 `CONFLICT`。
- `PUT /api/v1/report-views/:id`（`report.read`）
  - 请求同 POST（全量替换；`report_key` 可改但需存在；`is_shared` 缺省 false）；仅所有者或超管，否则：视图不可见→404 `NOT_FOUND`；他人共享视图可见→403 `FORBIDDEN`（超管除外）。
  - 200 返回更新后 `ReportView`；重名 409 `CONFLICT`；不存在 404。
- `DELETE /api/v1/report-views/:id`（`report.read`）
  - 仅所有者或超管；不可见/不存在 404，他人共享 403；成功 200 `{id}`。
- 审计：`report.view.create` / `report.view.update` / `report.view.delete`；`resource_type="report_view"`、`resource_id=view.id`；create/update 的 `after` 含 `{id,name,report_key,params,is_shared}`，delete 的 `after` 含 `{id}`（均不含报表数据行）。

## 4. 定时导出方案与运行

### 4.1 数据模型（迁移 39）

**`erp.report_schedules`**

| 列 | 类型/约束 |
|---|---|
| `id` | `uuid PRIMARY KEY` |
| `tenant_id` | `uuid NOT NULL REFERENCES erp.tenants(id)` |
| `owner_id` | `uuid NOT NULL` |
| `name` | `text NOT NULL CHECK (btrim(name) <> '')` |
| `report_key` / `params` | `text NOT NULL` / `jsonb NOT NULL DEFAULT '{}'::jsonb` |
| `format` | `text NOT NULL CHECK (format IN ('csv','xlsx'))` |
| `frequency` | `text NOT NULL CHECK (frequency IN ('daily','weekly','monthly'))` |
| `hour` / `minute` | `smallint NOT NULL CHECK (hour BETWEEN 0 AND 23)` / `minute BETWEEN 0 AND 59` |
| `day_of_week` | `smallint NULL CHECK (day_of_week BETWEEN 1 AND 7)`（ISO：1=周一…7=周日，仅 weekly） |
| `day_of_month` | `smallint NULL CHECK (day_of_month BETWEEN 1 AND 28)`（仅 monthly） |
| `enabled` | `boolean NOT NULL DEFAULT true` |
| `next_run_at` | `timestamptz NULL`（禁用时为 NULL） |
| `last_run_at` | `timestamptz NULL`（最近一次入队 scheduled run 的时间） |
| `created_at` / `updated_at` | `timestamptz NOT NULL DEFAULT now()` |

约束/索引：`UNIQUE (tenant_id, owner_id, name)`；`UNIQUE (tenant_id, id)`（供运行表按租户复合外键引用）；`INDEX (enabled, next_run_at)`（可加 `WHERE enabled`）；`INDEX (tenant_id, owner_id)`；`INDEX (tenant_id, report_key)`。检查约束保证 weekly 时 `day_of_week IS NOT NULL AND day_of_month IS NULL`、monthly 时 `day_of_month IS NOT NULL AND day_of_week IS NULL`、daily 时两者均为 NULL。

**`erp.report_schedule_runs`**

| 列 | 类型/约束 |
|---|---|
| `id` | `uuid PRIMARY KEY` |
| `tenant_id` | `uuid NOT NULL REFERENCES erp.tenants(id)` |
| `schedule_id` | `uuid NOT NULL`；与 `tenant_id` 组成复合外键 `FOREIGN KEY (tenant_id, schedule_id) REFERENCES erp.report_schedules(tenant_id, id) ON DELETE CASCADE` |
| `owner_id` | `uuid NOT NULL` |
| `report_key` / `format` / `params` | 运行创建时快照（`text`/`text`/`jsonb`） |
| `trigger` | `text NOT NULL CHECK (trigger IN ('scheduled','manual'))` |
| `scheduled_for` | `timestamptz NULL`（scheduled 为认领时原 `next_run_at`；manual 为 NULL） |
| `status` | `text NOT NULL CHECK (status IN ('pending','running','succeeded','failed'))` |
| `storage_key` / `filename` / `content_type` | `text NULL`（`storage_key` 仅内部使用，不出现在 API） |
| `size_bytes` | `bigint NULL` |
| `row_count` | `integer NULL` |
| `error_message` | `text NULL`（脱敏后的失败原因） |
| `started_at` / `finished_at` / `created_at` | `timestamptz NULL` / `timestamptz NULL` / `timestamptz NOT NULL DEFAULT now()` |

索引/约束：`UNIQUE (schedule_id, scheduled_for) WHERE trigger='scheduled'`（部分唯一索引，防重复定时运行）；`INDEX (tenant_id, schedule_id, created_at DESC)`；`INDEX (status, created_at)`（Worker 认领 pending/恢复 running）；`INDEX (tenant_id, owner_id)`。

### 4.2 频率与 `NextRun`

纯函数 `NextRun(frequency, hour, minute, dayOfWeek, dayOfMonth, now) (time.Time, error)`（UTC）：
- **daily**：今日 `hour:minute` 严格大于 `now` 则为今日，否则次日；秒/纳秒为 0。
- **weekly**：从 `now` 起找到下一个 ISO 星期 `day_of_week`（1=周一..7=周日）的 `hour:minute`，必须严格大于 `now`；若今天同星期但时间已过/相等则取 7 天后。
- **monthly**：本月 `day_of_month`（1–28）的 `hour:minute` 严格大于 `now` 则为本月，否则下月同一天（1–28 恒存在）。
- 非法参数返回错误（由服务层 400 校验兜底）。
- 创建/更新时：`next_run_at = enabled ? NextRun(..., now) : NULL`。Worker 认领到期方案后使用 `NextRun(..., now)`（当前认领时刻）推进 `next_run_at`，不补跑错过周期；`scheduled_for = 原 next_run_at`；`last_run_at = now`。

### 4.3 API

- `GET /api/v1/report-schedules`（`report.read`）
  - 返回 `{items:[ReportSchedule...]}`；普通用户仅本人，超管为同租户全部；排序 `created_at DESC, id DESC`。
  - `ReportSchedule` JSON：`{id,name,report_key,params,format,frequency,hour,minute,day_of_week,day_of_month,enabled,next_run_at,last_run_at,owner_id,owner_name,created_at,updated_at}`（`owner_name` 用户缺失时 `""`；`day_of_week`/`day_of_month`/`next_run_at`/`last_run_at` 可 null）。
- `POST /api/v1/report-schedules`（`report.read` + `report.export`）
  - 请求：`{name, report_key, params?, format, frequency, hour, minute, day_of_week?, day_of_month?, enabled?}`；`enabled` 缺省 true；校验规则：
    - `report_key` 存在；`params` 按 §2；
    - `format` 必须 `csv`/`xlsx`（trim/lower 后规范化）；
    - `frequency` 必须 `daily`/`weekly`/`monthly`；
    - `hour` 0–23、`minute` 0–59 整数（缺省/非法 400）；
    - weekly 必须 `day_of_week` 1–7 且 `day_of_month` 缺省/null；monthly 必须 `day_of_month` 1–28 且 `day_of_week` 缺省/null；daily 两者都必须缺省/null；
    - 名称 1–100 rune；同 owner 重名 409 `CONFLICT`。
  - 201 返回 `ReportSchedule`（含服务端计算的 `next_run_at`）。
- `GET /api/v1/report-schedules/:id`（`report.read`）：本人或超管，否则 404 `NOT_FOUND`。
- `PUT /api/v1/report-schedules/:id`（`report.read` + `report.export`）：全量替换请求同 POST（`enabled` 缺省 true）；仅本人或超管（否则 404）；重名 409；重新计算 `next_run_at`（禁用 → null）。更新不影响已存在 pending/running 运行的快照。
- `DELETE /api/v1/report-schedules/:id`（`report.read` + `report.export`）：仅本人或超管；事务内先 `FOR UPDATE` 锁定方案行再锁定该方案全部运行行（含尚未写入 storage_key 的 running/pending 运行，避免与 Worker 完成写入竞态），收集非空 `storage_key` 后级联删除运行与方案，提交后 best-effort 删除存储文件；被并发删除的运行在 Worker 完成更新时返回未找到，Worker 负责清理自己刚写入的文件；200 `{id}`。
- `POST /api/v1/report-schedules/:id/run-now`（`report.read` + `report.export`）：仅本人或超管；以方案当前 `report_key/format/params` 快照插入 `trigger='manual'`、`status='pending'`、`scheduled_for=NULL` 的运行；不修改 `next_run_at`；即使方案 `enabled=false` 也允许；202 返回运行对象（`status:"pending"`）。
- `GET /api/v1/report-schedules/:id/runs?page=&page_size=`（`report.read`）：仅本人或超管（否则 404）；分页（默认 page=1、page_size=20、范围 1–200，非法 400），按 `created_at DESC, id DESC`；返回 `{items:[ReportRun...], total, page, page_size}`。
- `GET /api/v1/report-runs/:id/download`（`report.read` + `report.export`）：仅运行所有者或超管（否则 404）；要求 `status='succeeded'` 且文件存在，否则 404 `NOT_FOUND`（不泄露文件缺失细节）；成功直接返回文件二进制：`Content-Type=run.content_type`、`Content-Disposition: attachment; filename="<run.filename>"`、`Content-Length=run.size_bytes`，经 `fieldmw` 保留 `X-Permission-Version`；错误返回 JSON 信封。
- `ReportRun` JSON（不含 `storage_key`）：`{id,schedule_id,owner_id,report_key,format,params,trigger,status,scheduled_for,started_at,finished_at,row_count,size_bytes,filename,content_type,error_message,created_at}`；未产生的字段为 `null`。
- 幂等：将 `/api/v1/report-schedules` 与 `/api/v1/report-schedules/:id/run-now` 加入 `idempotency.DefaultProtectedPaths`。
- 审计：
  - `report.schedule.create` / `report.schedule.update` / `report.schedule.delete` / `report.schedule.run`；`resource_type="report_schedule"`、`resource_id=schedule.id`；create/update 的 `after` 含脱敏后的方案定义（`id,name,report_key,params,format,frequency,hour,minute,day_of_week,day_of_month,enabled,next_run_at`），delete 的 `after` 含 `{id}`，`report.schedule.run` 的 `after` 含 `{run_id,schedule_id,trigger}`（均不含文件内容/数据行）。
- 错误消息：参数校验 400 指明字段；非本人/不存在 404；重名 409 `CONFLICT`。

### 4.4 Worker 执行与存储

- **本地存储** `internal/platform/storage/localfs`：
  - `New(root string) (*LocalStore, error)`：`MkdirAll(root, 0o750)`；`storage.Store` 实现 `Put/Get/Delete`。
  - key 校验：相对路径、`path.Clean` 后不得为 `.`/`..`/绝对路径/包含 `..` 段或 `\`；非法 key 返回错误（防路径穿越）。
  - `Put`：在目标目录创建临时文件写入、`Sync` 可选、关闭后 `os.Rename` 原子替换；目录权限 `0o750`、文件 `0o640`。`Get` 返回 `*os.File`；不存在返回包裹 `storage.ErrNotFound` 的错误；`Delete` 不存在视为成功（幂等）。
  - `storage` 包新增 `var ErrNotFound = errors.New("storage object not found")`（`errors.Is` 判定）。
- **配置**（`config.ReportingConfig`，env 均带默认值并在 `Load` 校验 >0）：
  - `REPORT_STORAGE_DIR` 默认 `dist/report-exports`（API 与 Worker 必须同目录；相对路径相对进程工作目录）；
  - `REPORT_WORKER_INTERVAL` 默认 `30s`（Worker 轮询 tick）；
  - `REPORT_WORKER_BATCH_SIZE` 默认 `20`（每类每次认领上限）；
  - `REPORT_RUN_RETENTION` 默认 `30`（每方案保留最近 N 条运行/文件；>0）；
  - `REPORT_RUN_STALE_AFTER` 默认 `15m`（running 超过该时长视为卡死，标失败）。
- **`cmd/worker`**：
  - 启动加载 config；若 `DB_ENABLED=false` 报错退出（Worker 依赖数据库）；建立 pgxpool、local store、system/reporting 仓储与服务；替换原空转 ticker 为真实 Worker 循环；收到 SIGINT/SIGTERM 取消 context 并优雅退出（等待当前 tick 结束）。
  - 每 tick：
    1. **恢复卡死运行**：将 `status='running' AND started_at < now() - staleAfter` 的更新为 `failed`、`finished_at=now()`、`error_message='worker interrupted'`。
    2. **认领到期方案**（单事务）：`SELECT ... FROM erp.report_schedules WHERE enabled AND next_run_at IS NOT NULL AND next_run_at <= now() ORDER BY next_run_at LIMIT batch FOR UPDATE SKIP LOCKED`；对每个方案插入 `report_schedule_runs`（`trigger='scheduled'`, `status='pending'`, `scheduled_for=next_run_at`, 快照 report_key/format/params/owner_id），更新 `next_run_at = NextRun(..., now())`、`last_run_at = now()`、`updated_at = now()`；提交。
    3. **认领 pending 运行**（单事务）：`SELECT ... FROM erp.report_schedule_runs WHERE status='pending' ORDER BY created_at ASC, id ASC LIMIT batch FOR UPDATE SKIP LOCKED`；更新 `status='running'`、`started_at=now()`；提交并返回认领列表。
    4. 对每个已认领运行按顺序执行（不同 Worker 可并行）：
       - 加载运行所属租户/owner 用户（`UserRepository.FindByID`）；不存在/未激活 → 失败 `owner unavailable or inactive`。
       - 构造与 HTTP 鉴权一致的 actor 上下文：解析组织 path、公司 path（`authmw` 共享 helper，含现有 fallback 语义）、角色 ID/角色码、权限码、`DataScopeResolver.Resolve`（`scope` 语义与 HTTP 相同）、`FieldPolicyRepository.EffectiveFieldAccess` 得到 `fieldperm.Access`；写入 `tenant.With`、`auth.WithActor`、`fieldperm.WithAccess`。
       - 权限检查：非超管要求 `actor.HasPermission("report.read") && actor.HasPermission("report.export")`；缺失 → 失败 `owner lacks report permission`（不生成文件）。
       - 调用 `ReportService.Export(ctx, run.ReportKey, run.Format, run.Params)`（自动应用当前字段脱敏与数据范围；参数/格式在创建时已校验，运行快照仍可能因报表 key 移除/参数失效失败）。
       - 失败分类映射为脱敏消息：`ErrReportNotFound` → `report not found`；`ErrInvalidInput` → `invalid report params`；`ErrExportTooLarge` → `report export exceeds 50000 rows`；其它 → `export failed`（详细错误只记日志，不写文件、不暴露 SQL/数据）。更新 run `failed` + `finished_at`。
       - 成功：`storage_key = tenant/<tenant_id>/reports/<schedule_id>/<run_id>.<format>`；`LocalStore.Put(ctx, key, bytes.NewReader(file.Body), int64(len(file.Body)), file.ContentType)`；写失败 → `failed` + `storage write failed`。成功后更新 run：`status='succeeded'`, `storage_key`, `filename=file.Filename`, `content_type=file.ContentType`, `size_bytes=len`, `row_count=file.RowCount`, `finished_at=now()`, `error_message=NULL`。
       - 写审计 `report.export`（actor 上下文；`resource_type='report'`, `resource_id=run.ReportKey`, `after={report_key,format,params,row_count,schedule_id,run_id,trigger}`，不含数据行）；审计失败仅记日志，不回滚运行。
       - **保留清理**：对该 `schedule_id` 按 `created_at DESC, id DESC` 保留最新 `retention` 条运行（`pending`/`running` 永不清理）；对超出的已结束运行删除数据库记录并 best-effort 删除其 `storage_key` 文件（单个删除失败只记日志）。
  - 运行执行权限每次实时读取数据库：创建者角色/权限/字段策略/数据范围变化在下一次执行生效；撤销 `report.read`/`report.export`、用户禁用、删除等导致该次运行失败并保留可读错误信息。
- **度量/可观测**：Worker 日志记录 tick 认领数量、运行成功/失败（run_id/schedule_id，不打印报表行数据）；失败原因存 `error_message` 供所有者查看。

## 5. 真实 Dashboard

### 5.1 接口

`GET /api/v1/dashboard/summary`（仅需登录，挂在 `protected` 组；不新增权限码）→ 200：

```json
{
  "generated_at": "2026-12-31T08:00:00Z",
  "month": "2026-12",
  "sales_orders": { "count": 3, "base_total": "1200.0000" },
  "purchase_orders": { "count": 2, "base_total": "800.0000" },
  "inventory": { "material_count": 12, "total_value": "***" },
  "inventory_alerts": { "open_count": 2 },
  "finance": {
    "ar_outstanding": "1234.0000",
    "ap_outstanding": "***",
    "receipt_count": 4,
    "receipts_base": "***",
    "payment_count": 2,
    "payments_base": "560.0000"
  }
}
```

- 无权限的分区返回 `null`（`sales_orders`/`purchase_orders`/`inventory`/`inventory_alerts`/`finance` 均如此）；有权限但无数据返回 0/`"0.0000"` 对象，不返回 null。
- 受保护字段 `deny` 时该 key 从对象中省略；`mask` 时值为 `"***"`；`allow` 为 4 位小数字符串。字段权限上下文缺失时按默认拒绝（省略）。
- `finance` 分区：若用户既无 `finance.invoice.read` 也无 `finance.payment.read` → `null`；否则返回对象，并仅包含其有权限模块的键：
  - `finance.invoice.read`：`ar_outstanding`、`ap_outstanding`（受 `finance.invoice.total_amount` 保护）；
  - `finance.payment.read`：`receipt_count`、`receipts_base`、`payment_count`、`payments_base`（金额键受 `finance.payment.amount` 保护；计数不受保护）。
- 查询在单个只读 `REPEATABLE READ` 事务中完成；所有查询按租户与 `scope.FromActor` 对源表 `org_id` 过滤（使用与 reporting 相同的 `appendOrgScope` 语义）。`inventory_stock_alerts` 本身无 `org_id` 列，预警统计通过 `JOIN inventory_alert_rules r ON r.tenant_id=a.tenant_id AND r.id=a.rule_id` 并对 `r.org_id` 应用数据范围（与既有库存预警列表语义一致）。无权限的分区不执行 SQL。
- 口径（全部 UTC）：
  - `month` = `now` 的 `YYYY-MM`；月区间 `[当月1日 00:00 UTC, 下月1日 00:00 UTC)`。
  - `sales_orders`（`sales.order.read`）：`sales_orders` 中 `order_date` 落在本月区间且 `status <> 'cancelled'`；`count(*)` 与 `round(COALESCE(SUM(base_total_amount),0),4)::text`。
  - `purchase_orders`（`purchase.order.read`）：`purchase_orders` 同理。
  - `inventory`（`inventory.balance.read`）：`inventory_balances` 中 `on_hand > 0` 的不同 `material_id` 数为 `material_count`（无则 0）；`total_value = round(COALESCE(SUM(round(on_hand*avg_cost,4)),0),4)::text`（对所有余额行求和，受 `inventory.balance.avg_cost` 保护）。
  - `inventory_alerts`（`inventory.alert.read`）：`inventory_stock_alerts` 中 `status='active'` 的 `count(*)`。
  - 未结应收/应付（`finance.invoice.read`）：`finance_invoices` 中 `invoice_type='receivable'`/`'payable'`、`status IN ('open','partially_paid')`、`invoice_date <= 当天 UTC`、`base_total_amount - base_paid_amount - base_credited_amount + base_revalued_amount > 0`；分别 `round(COALESCE(SUM(outstanding),0),4)::text`（与账龄报表同口径/时点限制）。
  - 本月收款/付款（`finance.payment.read`）：`finance_payments` 中 `payment_type='receipt'`/`'payment'` 且 `payment_date` 在本月区间；计数 `count(*)` 与 `round(COALESCE(SUM(base_amount),0),4)::text`。

## 6. 架构与代码边界

- `internal/modules/reporting/domain`：
  - `view.go`：`ReportView` 类型；`schedule.go`：`ReportSchedule`、`ReportScheduleRun`、`ScheduleFrequency`/`RunTrigger`/`RunStatus` 常量、`NextRun(...)` 纯函数及参数/频率校验 helper；`dashboard.go`：`DashboardSummary` 及分区 DTO（含字段遗漏语义由 app 层构建，domain 只定义数据形状）；无框架/DB 依赖。
  - 视图/方案仓储接口 `ViewRepository`、`ScheduleRepository`（含保存、查询、按 ID、更新、删除、运行列表/创建/认领/更新/保留清理、Dashboard 聚合查询）等，命名将在计划中固定。
- `internal/modules/reporting/app`：
  - `view_service.go`：创建/列表/更新/删除视图；参数校验复用 `resolveParams` 并执行 §2 白名单与规范化；所有权/共享判定（审计由 HTTP handler 写入）。
  - `schedule_service.go`：方案 CRUD/列表/详情/立即执行/运行列表/下载元数据；参数与频率校验、`NextRun` 计算、所有权检查；删除时先取 storage keys 后删除（审计由 HTTP handler 写入）。
  - `dashboard_service.go`：调用 Dashboard 仓储并在 app 层应用 `fieldperm.Access` 的 allow/mask/deny（缺失上下文默认拒绝）与分区权限判定。
  - `worker.go`（或 `export_worker.go`）：Worker 循环/单 tick 逻辑（恢复卡死、认领、执行、审计、保留清理），依赖接口便于单测（schedule repo、report exporter、storage、actor loader、audit，logger）；复用 `ReportService.Export`。
- `internal/modules/reporting/infra/postgres`：
  - `view_repository.go`、`schedule_repository.go`（含 claim SQL、`FOR UPDATE SKIP LOCKED`、部分唯一索引冲突处理、清理查询）、`dashboard_repository.go`（单只读事务多查询）；复用 `appendOrgScope`/`appendKeyword`/`scanMapRows`。
  - `report_schedule_runs` 快照 JSON 序列化 `params`。
- `internal/modules/reporting/http`：
  - 新增 `ops_handler.go`（或拆分文件）：注册 `/report-views*`、`/report-schedules*`、`/report-runs/:id/download`、`/dashboard/summary`；权限链、请求解析、错误映射、审计（视图/方案 CRUD、run-now）、二进制下载流式响应；保持现有 `/reports*` 路由与行为不变。
- `internal/platform/storage`：`ErrNotFound`；`internal/platform/storage/localfs`：本地实现与测试。
- `internal/platform/config`：`ReportingConfig` 及 env 解析/校验。
- `internal/platform/authmw`：抽取可复用的 actor 构建 helper（HTTP 中间件与 Worker 共用同一加载/回退逻辑，保证 `scope`/字段权限上下文一致）；保持现有中间件行为不变。
- `internal/platform/idempotency/config.go`：`DefaultProtectedPaths` 增加两个新路径，并更新配置测试。
- `cmd/api/main.go`：构造 file store、视图/方案/运行服务、Dashboard 服务并注册新 handler；确保 `REPORT_STORAGE_DIR` 目录初始化。
- `cmd/worker/main.go`：构造相同依赖并运行 Worker 循环；`DB_ENABLED=false` 退出。
- 审计资源：`report_view`、`report_schedule`；Worker 导出使用既有 `report`/`report.export` 并追加 `schedule_id/run_id/trigger`。

## 7. SDK、OpenAPI 与前端

### 7.1 SDK（`packages/sdk`）

- `reporting.ts` 新增类型：`ReportView`、`ReportViewInput`、`ReportSchedule`、`ReportScheduleInput`、`ReportScheduleRun`、`ReportScheduleRunList`、`ScheduleFrequency`、`ReportRunTrigger`、`ReportRunStatus` 等；`reportingApi` 新增：
  - `views(params?: { report_key?: string }): Promise<ReportView[]>`
  - `createView(input)`, `updateView(id, input)`, `deleteView(id)`
  - `schedules(): Promise<ReportSchedule[]>`, `schedule(id)`, `createSchedule(input)`, `updateSchedule(id, input)`, `deleteSchedule(id)`
  - `runSchedule(id): Promise<ReportScheduleRun>`（202）
  - `scheduleRuns(id, params?: { page?: number; page_size?: number }): Promise<ReportScheduleRunList>`
  - `downloadRun(id): Promise<DownloadFile>`（复用 `api.download`）
- 新增 `packages/sdk/src/dashboard.ts`（`index.ts` 导出）：`DashboardSummary`、`SalesOrderMetric`、`PurchaseOrderMetric`、`InventoryMetric`、`InventoryAlertMetric`、`FinanceMetric` 类型与 `dashboardApi.summary()`。
- 二进制下载 `ApiClient.download` 复用现有逻辑（401 刷新一次/会话隔离/权限版本/错误信封）。

### 7.2 OpenAPI 1.14.0

- `info.version: 1.14.0`，补充 Stage 4F-2A 描述。
- 新增路径：`/report-views`（GET/POST）、`/report-views/{id}`（PUT/DELETE）、`/report-schedules`（GET/POST）、`/report-schedules/{id}`（GET/PUT/DELETE）、`/report-schedules/{id}/run-now`（POST）、`/report-schedules/{id}/runs`（GET）、`/report-runs/{id}/download`（GET，200 为 `application/octet-stream` 等二进制 + `Content-Disposition` + `X-Permission-Version`）、`/dashboard/summary`（GET）。错误响应 400/401/403/404/409 `ApiResponse`；写请求声明可选 `Idempotency-Key` 头（`/report-schedules` 与 `run-now`）。
- 新增 schemas：`ReportView`、`ReportViewInput`、`ReportSchedule`、`ReportScheduleInput`、`ReportScheduleRun`、`ReportScheduleRunList`、`DashboardSummary`、`SalesOrderMetric`、`PurchaseOrderMetric`、`InventoryMetric`、`InventoryAlertMetric`、`FinanceMetric` 等，字段与 Go JSON tag 严格一致（可空字段可 `null`）。
- `scripts/test/check-frontend.mjs` 更新版本与静态断言；`docs/api/README.md`、README、`docs/superpowers/plans/2026-11-25-audit-follow-up.md` 同步。

### 7.3 前端

- **ReportCenterView.vue**：在当前报表筛选区增加“保存视图”交互：
  - 列出当前报表的本人视图 + 共享视图（加载状态/空态/错误重试）；点击应用将视图 `params` 写入表单并立即以该参数查询（重置到第 1 页）；共享视图标记“共享”，非本人只读；本人视图可“更新为当前筛选”“重命名/切换共享”“删除”；提供“保存为视图”对话框（名称必填、是否共享），409/校验错误显示 `ElMessage`/表单错误；全部请求使用递增序号丢弃过期响应，权限刷新时重载视图列表。
  - 所有写操作仍要求 `report.read`（保存视图不要求 `report.export`）；保持现有导出/钻取/请求序号/权限刷新逻辑不回退。
- **新增 `apps/web/src/views/reporting/ReportScheduleView.vue`** 与路由 `/report-schedules`（`name: report-schedules`，`meta: {title:'定时导出', permission:'report.read'}`），菜单项“定时导出”（`report.read`，位于“报表中心”之后）：
  - 列表展示本人（超管全部）方案：名称、报表、格式、频率与时间（含 weekly/monthly 说明）、启用状态、`next_run_at`/`last_run_at`；操作：编辑、启用/禁用（通过 PUT 全量更新）、立即执行（`report.export` 缺失时禁用并提示）、查看运行记录、删除。
  - 新建/编辑对话框：名称；选择报表（调用 `reportingApi.catalog()`）；按所选报表元数据动态渲染参数表单（复用与报表中心相同的 date/uuid/enum/string 控件与 `reportingApi.options()` 选项映射）；格式 CSV/XLSX；频率 daily/weekly/monthly；时/分（0–23/0–59）；weekly 显示星期 1–7，monthly 显示日期 1–28；启用开关；提交校验并处理 400/409 错误。
  - 运行记录面板/对话框：分页列表（状态标签 pending/running/succeeded/failed、trigger、时间、row_count、size_bytes、error_message 脱敏展示）；succeeded 且文件存在时“下载”按钮调用 `reportingApi.downloadRun` 触发浏览器下载；失败行显示 error_message；轮询或手动刷新可更新状态（不要求实时推送）；请求序号防过期响应。
  - 无 `report.export` 时仍可查看列表/运行记录（`report.read`），但隐藏/禁用新建、编辑、立即执行、下载、删除并提示需要导出权限。
- **DashboardView.vue**：改为调用 `dashboardApi.summary()`；顶部 PageHeader + 刷新按钮；保留交付模式卡片（来自 `appStore`）；按返回对象渲染卡片：
  - 销售订单（本月）：`count` + `base_total`；采购订单：`count` + `base_total`；
  - 库存：在库物料数 + 库存价值（若 `total_value` 缺失显示“按字段权限隐藏”，`***` 原样显示）；库存预警：未处理数；
  - 财务：未结应收/应付（缺失显示隐藏提示/`***` 原样）、本月收款/付款（笔数 + 金额，金额缺失显示隐藏提示）；
  - 分区为 `null` 时不渲染对应卡片；全部无权可见时显示空态“暂无可查看的经营指标”；加载中 skeleton/loading，错误态 `el-alert` + 重试；`generated_at`/`month` 显示为数据更新时间；请求序号防过期响应。
- `scripts/test/check-frontend.mjs` 增加上述路由/菜单/页面/SDK/OpenAPI 静态断言。

## 8. 测试计划

### 8.1 单元测试

- `internal/platform/storage/localfs`：Put/Get/Delete 往返、覆盖写、原子写（写后文件可读）、`ErrNotFound`、路径穿越 key（`../`、绝对路径、`.`、`\`）拒绝、自动创建目录；`storage.ErrNotFound` `errors.Is`。
- `internal/modules/reporting/domain`：`NextRun` 日/周/月边界（时间已过/未到/等于、星期回绕、月末 28 日、跨年/闰年 2 月、UTC 秒归零）；频率参数校验；`DashboardSummary` JSON 形状（可选/null 字段）。
- `internal/modules/reporting/app`（fake repo/export/storage）：
  - 视图参数白名单/规范化/校验错误、名称校验、重名冲突映射、所有权（owner/共享只读/超管）、审计参数不含数据。
  - 方案校验（report/format/frequency/hour/minute/weekly/monthly 组合/params/name）、NextRun 计算、enabled=false 时 next_run_at null、run-now 不改变 next_run_at、所有者隔离、删除时取文件 keys 并删除。
  - Worker：tick 认领到期方案生成 scheduled run 并推进 next_run_at（不补跑）、认领 pending run → running → 成功保存文件/更新元数据/审计（含 schedule_id/run_id/trigger 且无数据行）、导出失败错误分类与脱敏、owner 缺失/禁用/权限撤销失败、存储写入失败失败、卡死 running 恢复、保留 N 条清理旧运行/文件（保留 pending/running）、审计失败不回滚成功、删除清理；权限上下文加载结果被用于字段/范围。
  - Dashboard：allow/mask/deny 对 `total_value`、`ar_outstanding`、`ap_outstanding`、`receipts_base`、`payments_base` 的省略/`***`；权限分区 null；部分 finance 权限字段子集；缺失 fieldperm 上下文默认拒绝；计数不受字段策略影响。
- `internal/modules/reporting/infra/postgres`：NextRun/scope helper 等纯 helper；SQL 行为由接口测试覆盖。
- `internal/platform/authmw`：actor 构建 helper 单测（权限/角色/组织路径/数据范围/字段访问一致，HTTP 与 Worker 共用；现有中间件测试不回退）。
- `internal/platform/idempotency`：DefaultProtectedPaths 新路径断言。
- `internal/modules/reporting/http`：handler 单元测试（如可行）覆盖 400/404/409/403/202/二进制下载响应头与错误映射；集成测试覆盖端到端。

### 8.2 接口集成测试

新增 `tests/api/stage4f2_test.go`（`TestStage4F2`）与 `scripts/test/stage4f2-api.ps1`：
- 专用库 `mlf_erp_stage4f2_test`、API 端口 `18109`、Worker 进程名 `worker-stage4f2`、本地存储目录 `dist/stage4f2-exports`（脚本清理）；`package.json` `test:api:stage4f2`。
- 脚本：重置库 → migrate up（39）→ seed → demo → 构建 API 与 Worker → 启动 API 与 Worker（`REPORT_WORKER_INTERVAL=200ms`、`REPORT_WORKER_BATCH_SIZE=10`、`REPORT_RUN_RETENTION=5`、`REPORT_STORAGE_DIR=<临时目录>`、相同 `DATABASE_URL`）→ 等 API readyz → `go test -tags=integration ./tests/api -run 'TestStage4F2' -count=1 -v` → finally 结束 API 与 Worker、清理日志/二进制/存储目录（可按需保留测试库）。
- 子测试（暂定 5 个）：
  1. `saved_views_crud_sharing_and_validation`：创建/列表/更新/删除；非法 name/report_key/params（含 page/page_size/未知 key/非法枚举/UUID/日期）400；重名 409；共享视图对具备 `report.read` 的其他用户可见但只读（PUT/DELETE 403/不可见 404），私有视图不可见；超管可管理全部；无权用户 403；参数规范化/仅存显式参数（未传参数执行时按默认）；审计记录。
  2. `schedules_crud_validation_and_owner_isolation`：创建/列表/详情/更新/删除；frequency 规则（daily/weekly/monthly 组合、hour/minute/day 边界）400；format/params/report_key 校验；重名 409；`next_run_at` 按 UTC 计算、禁用为 null、更新重算；仅所有者与超管可见/可操作（其他用户 404，列表不含他人）；缺 `report.export` 用户可 GET 但 POST/PUT/DELETE/run-now 403；幂等保护（`Idempotency-Key` 重放同响应）。
  3. `scheduled_and_manual_export_worker_execution`：`run-now` 202 → 等待 Worker 执行（轮询 `GET /report-schedules/:id/runs` 至终态，超时上限）→ `succeeded`、`row_count>0`、文件元数据；下载校验 `Content-Type`/`Content-Disposition`/`Content-Length`/`X-Permission-Version`，文件为有效 CSV/XLSX 且与同参数同步导出内容一致（或数据列/合计一致；CSV 公式防护保持）；审计 `report.export` 含 `schedule_id/run_id/trigger` 且无数据行；`report.schedule.run` 审计；通过 SQL 将方案 `next_run_at` 置为过去 → 等待 Worker 自动生成 `trigger=scheduled` 运行、`scheduled_for` 为原 next_run_at、`next_run_at` 推进到未来、`last_run_at` 非空；验证不会重复生成同一 scheduled run；再次轮询无补跑风暴；非所有者下载/运行列表 404；`report.export` 撤销或用户禁用后 Worker 运行失败且 `error_message` 为脱敏原因、无文件；`schedule` 禁用后到期不被认领；删除方案后运行记录与文件清理（下载 404/存储目录无残留）。
  4. `worker_applies_current_permissions_field_data_scope`：为定时/立即导出创建受限用户（自有角色/字段策略/数据范围，具备 report.read/export）的方案：字段 mask/deny 反映在下载文件（如 inventory-balance 的库存价值 `***` 或省略、行字段一致）；数据范围 self/dept/company 反映在下载数据行（与同步导出/ SQL 范围一致）；随后修改字段策略（新增 deny/mask）或数据范围规则或撤销 report.export → 下一次运行时文件/结果按新权限生效（成功则内容变化，权限撤销则失败）；验证创建者超管/普通用户场景。
  5. `dashboard_summary_metrics_permissions_fields_and_scope`：管理员返回全部非 null 分区且数值与 SQL 口径一致（订单本月非 cancelled 数/金额、库存物料数/价值 SQL `SUM(round(on_hand*avg_cost,4))`、active 预警数、AR/AP 未结 SQL、本月收付款笔数/金额）；无模块权限用户分区为 null；不同模块读权限组合返回字段子集（如仅 sales.order.read；仅 finance.invoice.read → finance 仅 ar/ap 无 payments 键）；字段策略 mask/deny 对 `inventory.balance.avg_cost`、`finance.invoice.total_amount`、`finance.payment.amount` 的 `***`/省略；非超管默认字段拒绝（无策略 → 金额键省略）；数据范围受限用户（self/company/dept）各分区与 SQL scoped 合计一致；`X-Permission-Version` 存在；校验单只读快照无共享状态副作用。
- 回归：干净库运行 `TestStage3|TestStage4`（预期 24 个顶层测试：原 23 + `TestStage4F2`）；干净库同样需以同一 `DATABASE_URL` 与共享 `REPORT_STORAGE_DIR` 启动 API（如端口 18108）与 Worker（`REPORT_WORKER_INTERVAL=200ms` 等短轮询配置）后再运行测试；`go vet ./...`、`go test ./...`、前端三项、`pnpm test:sdk:permission-version`、`pnpm test:api:stage4f` 保持通过。
- 迁移：空库 up/down/up（39↔38）、升级库（已 38/seed/demo 后升级到 39，数据保留）、重复执行幂等、Down 删除三表与索引；无新权限码。
- OpenAPI：1.14.0，新增路径/schema 数量，`$ref` 全部可解析，`X-Permission-Version` 头声明。
- 数据核对：迁移表/索引/约束存在；Worker 运行记录/文件/审计样例；Dashboard SQL 对照；旧阶段数据未破坏。

## 9. 风险与缓解

- **定时导出权限漂移/数据泄露**：Worker 每次按创建者当前权限/字段策略/数据范围执行；方案与文件仅所有者/超管可下载；失败原因脱敏，不写数据行到审计；参数快照与报表校验复用 4F-1。
- **多 Worker 重复执行**：数据库事务 + `FOR UPDATE SKIP LOCKED` 认领方案/运行；部分唯一索引防同一 scheduled_for 重复；`next_run_at` 认领时推进避免风暴；卡死 running 超时标失败。
- **本地存储**：key 仅由服务端 UUID/格式生成，localfs 仍校验 key 防穿越；原子写/删除幂等；API 与 Worker 必须共享目录（部署说明/单机约束，S3 留 4G）。
- **Dashboard 口径/权限**：复用 SQL 公式与 `appendOrgScope`，单只读快照；分区权限/字段策略矩阵单测 + 接口测试覆盖。
- **范围蔓延**：4F-2A 严格不含对象存储、cron、VAT/财务报表导出、发票行级、缓存/异步同步导出；留 4F-2B/4G/4H。
- **已知平台限制**：`fieldmw` 对受保护 2xx 响应统一在内存缓冲后写出（既有中间件行为），因此 `/report-runs/:id/download` 的响应体会经 `fieldmw` 缓冲（与 4F-1 同步导出相同，受 50,000 行上限约束，单文件有界）；后续 4G 可为无字段映射的二进制下载路径增加旁路/流式直写以降低大文件并发内存占用。
