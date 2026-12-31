# reporting 模块

核心报表中心模块（Stage 4F-1）：代码登记 11 个内置报表（销售汇总/明细/毛利、采购汇总/明细、库存余额/流水/库龄、应收/应付账龄、子账-总账对账），统一提供目录/元数据/分页数据/筛选项与同步 CSV/XLSX 导出。

- `domain`：报表定义与目录（列/参数/字段保护引用/行级保护/钻取）、`Query`、`ReportRow`/`ReportData`、`ReportOptions`，以及账龄分桶、毛利率、对账状态等纯函数。
- `app`：参数解析与校验（日期/UUID/枚举/分页/格式）、字段权限裁剪/脱敏（列、行、合计、行级 `RowFields`）、钻取生成、导出上限（50,000 行）与审计参数组装。
- `infra/postgres`：各报表专用 SQL、组织数据范围过滤（`scope.Filter` 等价语义）、筛选项查询。
- `http`：`/reports`、`/report-options`、`/reports/:key`、`/reports/:key/data`、`/reports/:key/export` 路由与错误映射；导出写 `report.export` 审计并返回二进制文件。
- 导出文件由 `internal/platform/tabular` 生成（CSV：UTF-8 BOM/RFC4180/公式注入防护；XLSX：单工作表最小 OOXML inline string）。

权限：读取 `report.read`；导出同时要求 `report.read` + `report.export`。VAT 汇总与 `/finance/reports/*` 仍由既有财务/总账模块提供，本模块不重复实现。报表定义持久化、保存筛选方案、定时导出与真实 Dashboard 指标留待 Stage 4F-2。
