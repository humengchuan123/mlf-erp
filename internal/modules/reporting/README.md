# reporting 模块

报表中心与运营增强模块：Stage 4F-1 代码登记 11 个内置报表（销售汇总/明细/毛利、采购汇总/明细、库存余额/流水/库龄、应收/应付账龄、子账-总账对账），统一提供目录/元数据/分页数据/筛选项与同步 CSV/XLSX 导出；Stage 4F-2A 增加保存视图、定时导出方案/运行与 Worker 执行、本地文件存储下载与真实 Dashboard 摘要。

- `domain`：报表定义与目录（列/参数/字段保护引用/行级保护/钻取）、`Query`、`ReportRow`/`ReportData`、`ReportOptions`、账龄分桶/毛利率/对账状态纯函数；`ReportView`、`ReportSchedule`、`ReportScheduleRun`、`NextRun` 与 Dashboard 摘要 DTO。
- `app`：参数解析与校验（日期/UUID/枚举/分页/格式）、字段权限裁剪/脱敏（列、行、合计、行级 `RowFields`）、钻取生成、导出上限（50,000 行）与审计参数组装；视图/方案服务（显式参数白名单、规范化、摘要类报表日期成对规则、所有权/共享只读/超管）；Worker（`FOR UPDATE SKIP LOCKED` 认领、创建者当前权限/字段/数据范围执行、脱敏失败、卡死恢复、保留与删除清理）；Dashboard 服务（分区权限、字段 allow/mask/deny、字段上下文缺失默认拒绝）。
- `infra/postgres`：各报表专用 SQL、组织数据范围过滤（`scope.Filter` 等价语义）、筛选项查询；视图/方案/运行仓储、认领与推进 `next_run_at`、删除锁顺序（先方案行后运行行）、Dashboard 单只读 `REPEATABLE READ` 事务聚合。
- `http`：`/reports`、`/report-options`、`/reports/:key`、`/reports/:key/data`、`/reports/:key/export`（4F-1）；`/report-views*`、`/report-schedules*`、`/report-runs/:id/download`、`/dashboard/summary`（4F-2A，注册在 `fieldmw` 之后并保留 `X-Permission-Version`）；错误映射、审计与二进制下载响应头。
- 导出文件由 `internal/platform/tabular` 生成（CSV：UTF-8 BOM/RFC4180/公式注入防护；XLSX：单工作表最小 OOXML inline string），Worker/下载使用 `internal/platform/storage/localfs` 本地存储（API 与 Worker 必须共享同一 `REPORT_STORAGE_DIR`）。
- 权限：读取 `report.read`；导出/下载、方案写操作与 `run-now` 需同时具备 `report.read` + `report.export`；`/dashboard/summary` 仅需登录；无新权限码。VAT 汇总与 `/finance/reports/*` 仍由既有财务/总账模块提供；S3/对象存储、cron/相对日期模板、VAT/财务报表导出扩展留待 4F-2B/4G。
