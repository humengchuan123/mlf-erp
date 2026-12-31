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
