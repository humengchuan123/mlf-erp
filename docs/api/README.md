# API 契约

- OpenAPI 文件：`api/openapi.yaml`
- 当前 `packages/sdk` 为手写的最小客户端。
- 后续通过 OpenAPI 生成 TypeScript SDK，确保前后端类型一致。

约定：

- 金额、数量使用字符串传输。
- 响应统一为 `{ code, message, data, request_id }`。
- 租户通过 `X-Tenant-ID` 传递；开发环境省略时使用默认租户。
- 错误码包含 `BAD_REQUEST`、`UNAUTHORIZED`、`FORBIDDEN`、`FIELD_WRITE_FORBIDDEN`、`SYSTEM_PERMISSION`、`PERMISSION_IN_USE`、`CAPABILITY_REQUIRED`、`LIMIT_EXCEEDED`、`LICENSE_EXPIRED`。
- Stage 4E 起受保护响应返回 `X-Permission-Version`；登录/刷新/`/auth/me` 返回 `permission_version` 与 `field_access`。字段级读策略在服务端响应写出前执行（隐藏删除字段、脱敏返回 `***`），字段写越权在进入业务处理前返回 403 `FIELD_WRITE_FORBIDDEN`。
