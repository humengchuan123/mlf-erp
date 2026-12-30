# Stage 4E 权限精细化设计

> 日期：2026-12-30
> 分支：`stage-4e-fine-grained-permissions`（基于 `stage-4d2-batch-serial-shelf-life`）
> 范围：字段级权限（读/写/脱敏）、数据范围配置与预览、权限版本即时生效与前端同步、独立权限 CRUD、角色-权限矩阵、管理 UI、SDK/OpenAPI 1.12.0 与测试。
> 非本阶段：ABAC/策略引擎、临时授权/委托、SSO/SCIM、自定义字段、按记录级 ACL、导出/报表中心（Stage 4F）。

---

## 1. 目标与验收映射

| 路线图验收项 | 本阶段实现 |
| --- | --- |
| 无字段权限的角色通过 API 也拿不到该字段（不仅是 UI 隐藏） | 字段授权采用默认拒绝模型；受保护字段在 HTTP 响应写出前由服务端中间件统一过滤（`deny` 删除 key，`mask` 替换为 `"***"`）；`/auth/me` 与登录响应返回 `field_access` 供前端隐藏列 |
| 数据范围变更在约定时间内生效，并有审计 | 新增 `data_scope_rules` 表；认证中间件每请求实时解析生效范围（下一请求立即生效，无需重新登录）；`PUT/DELETE /system/data-scope/rules` 写 `audit_logs`（before/after）并提升权限版本 |
| 权限矩阵/字段策略有管理 UI 和 API | 新增权限目录 CRUD、角色-权限矩阵、字段策略、数据范围页面与对应 API/SDK |
| 关键模块（财务、库存、主数据）有字段级测试 | 受保护字段覆盖 `masterdata.partner`、`masterdata.material`、`finance.invoice`、`finance.payment`、`inventory.balance`、`inventory.transaction`、`inventory.cost_adjustment`、`system.user`；接口测试覆盖隐藏/脱敏/允许/写拒绝/角色-用户-组织优先级 |
| 不存在仅靠前端隐藏的越权路径 | 读取在响应写出前过滤；受保护字段的写请求在进入 handler 前由中间件按路由+方法校验字段写权限并返回 403 `FIELD_WRITE_FORBIDDEN`；权限校验仍在服务端 |
| 权限变更实时生效（token version 或菜单缓存失效） | 租户级 `permission_version` 随角色/权限/用户角色/字段策略/数据范围变更递增；受保护响应头返回 `X-Permission-Version`；登录/`/auth/me`/刷新返回 `permission_version` 与 `field_access`；SDK 发现版本变化自动调用 `/auth/me` 刷新前端权限缓存并提示，无需重新登录 |

## 2. 数据模型（迁移 37）

### 2.1 权限版本与系统权限

- `erp.tenants` 新增 `permission_version bigint NOT NULL DEFAULT 1`。
- `erp.permissions` 新增 `is_system boolean NOT NULL DEFAULT false` 与 `owner_tenant_id uuid NULL REFERENCES erp.tenants(id)`；迁移仅把 `owner_tenant_id IS NULL` 的已有权限标记为系统权限，`cmd/seed` 同步标记；自定义权限写入创建租户的 `owner_tenant_id`，列表/查找/修改/删除及角色授权仅可见本租户与系统权限，重复执行迁移 37 不会把自定义权限提升为系统权限。

### 2.2 字段权限 `erp.field_permissions`

- 列：`id uuid PK`、`tenant_id`、`subject_type in ('role','user','org')`、`subject_id uuid`、`resource text`、`field_key text`、`read_mode in ('allow','mask','deny')`、`write_allowed boolean NOT NULL DEFAULT false`、`updated_by uuid NULL`、`created_at`、`updated_at`。
- 唯一键 `(tenant_id, subject_type, subject_id, resource, field_key)`；索引 `(tenant_id, subject_type, subject_id)`。
- 多态 `subject_id` 由应用层校验目标角色/用户/组织存在。
- 迁移回填：`admin` 角色获得全部字段 `allow + write_allowed=true`；已有角色若拥有某模块任一权限则获得该模块所有受保护字段 `read_mode='allow'`（`write_allowed=false`），保证升级兼容。`cmd/seed` 为 admin 角色补全字段授权（`ON CONFLICT DO NOTHING`）；`cmd/demo` 为 `demo_viewer` 角色补全全部字段 `allow + write_allowed=true`，保持既有演示/回归流程。

### 2.3 数据范围规则 `erp.data_scope_rules`

- 列：`tenant_id`、`subject_type in ('role','user','org')`、`subject_id uuid`、`data_scope in ('all','company','dept','self')`、`updated_by uuid NULL`、`created_at`、`updated_at`。
- 主键 `(tenant_id, subject_type, subject_id)`。

### 2.4 新权限码

新增系统权限（迁移 37 写入并授予已有 `admin` 角色；`cmd/seed` 同步）：`system.permission.read`、`system.permission.write`、`system.field_policy.read`、`system.field_policy.write`、`system.data_scope.read`、`system.data_scope.write`。

### 2.5 Down

- 存在非系统权限（`is_system=false`）、任一字段策略或任一数据范围规则时拒绝回滚。
- 否则删除新增权限码及角色授权，删除两张新表，移除 `permissions.is_system`、`permissions.owner_tenant_id` 与 `tenants.permission_version`。

## 3. 字段级权限

### 3.1 受保护字段目录（代码内置 `internal/platform/fieldperm`）

| resource | field | 标签 | 读取 JSON key | 写入 JSON key / 路由 |
| --- | --- | --- | --- | --- |
| `masterdata.partner` | `phone` | 联系电话 | `phone` | `phone`：`POST /masterdata/partners`、`PUT /masterdata/partners/:id` |
| `masterdata.partner` | `email` | 联系邮箱 | `email` | `email`：同上 |
| `masterdata.partner` | `tax_no` | 税号 | `tax_no` | `tax_no`：同上 |
| `masterdata.material` | `barcode` | 条码 | `barcode` | `barcode`：`POST /masterdata/materials`、`PUT /masterdata/materials/:id` |
| `finance.invoice` | `net_amount` | 不含税金额 | `net_amount` | — |
| `finance.invoice` | `tax_amount` | 税额 | `tax_amount` | — |
| `finance.invoice` | `total_amount` | 含税总额 | `total_amount` | — |
| `finance.invoice` | `vat_invoice_no` | 增值税发票号 | `vat_invoice_no` | `vat_invoice_no`：`POST /finance/invoices/:id/issue` |
| `finance.invoice` | `buyer_tax_no` | 购方税号 | `buyer_tax_no` | `buyer_tax_no`：同上 |
| `finance.invoice` | `seller_tax_no` | 销方税号 | `seller_tax_no` | `seller_tax_no`：同上 |
| `finance.payment` | `amount` | 金额 | `amount` | `amount`：`POST /finance/payments`（与 `reference` 同时校验） |
| `finance.payment` | `reference` | 参考号 | `reference` | `reference`：`POST /finance/payments` |
| `inventory.balance` | `avg_cost` | 平均成本 | `avg_cost` | — |
| `inventory.transaction` | `unit_cost` | 单位成本 | `unit_cost` | — |
| `inventory.transaction` | `amount` | 金额 | `amount` | — |
| `inventory.cost_adjustment` | `total_amount` | 调整总额 | `total_amount` | — |
| `system.user` | `email` | 邮箱 | `email` | `email`：`POST /system/users`、`PUT /system/users/:id` |

目录共 17 个受保护字段。派生/等价 key 归并到对应字段统一过滤：

- `finance.invoice.net_amount`：`base_net_amount`；`tax_amount`：`base_tax_amount`。
- `finance.invoice.total_amount`：`base_total_amount`、`base_revalued_amount`、`paid_amount`、`base_paid_amount`、`outstanding_amount`、`credited_amount`、`base_credited_amount`、`exchange_rate`、嵌套 `amount`/`base_amount`/`invoice_base_amount`，以及贷项单金额 `applied_amount`/`applied_base_amount`/`refunded_amount`/`refunded_base_amount`/`remaining_amount`/`remaining_base_amount`/`cash_base_amount`/`fx_adjustment`。
- `finance.payment.amount`：`base_amount`、`allocated_amount`、`base_allocated_amount`、`unallocated_amount`、`exchange_rate`、`invoice_base_amount`。
- `inventory.balance.avg_cost`：估值 `value` 与汇总 `total_value`。
- `inventory.transaction.amount`：`cost_amount`、`total_cost`、`diff_amount`、`gain_amount`、`loss_amount`；`unit_cost` 同步覆盖 COGS/作业单位成本。
- `inventory.cost_adjustment.total_amount`：调整行 `old_avg_cost`/`new_avg_cost`/`old_value`/`new_value`/`amount`，对账 `inventory_value`/`gl_balance`/`difference`，成本期间 `opening_value`/`inbound_value`/`outbound_value`/`adjustment_value`/`closing_value`/`cogs_amount`/`gl_inventory_value`/`gl_cogs_amount`/`inventory_difference`/`cogs_difference`/`variance_amount`。

读取过滤路由映射（路径前缀，去除 `/api/v1`）：`/masterdata/partners → masterdata.partner`、`/masterdata/materials → masterdata.material`、`/finance/invoices` 与 `/finance/credit-notes → finance.invoice`（含 `/finance/credit-notes/:id/allocation-candidates` 返回的发票候选字段）、`/finance/payments → finance.payment`、`/inventory/balances` 与 `/inventory/valuation → inventory.balance`、`/inventory/transactions` 与 `/inventory/cogs`/`/inventory/transfers`/`/inventory/stocktakes → inventory.transaction`、`/inventory/cost-adjustments`/`/inventory/reconciliation`/`/inventory/cost-periods → inventory.cost_adjustment`、`/system/users → system.user`。`/system/audit-logs` 按 `resource_type`（含 `finance_credit_note`）映射资源过滤 `before_data`/`after_data` 快照。贷项单退款中的银行参考号 `reference` 复用 `finance.payment.reference` 的读取策略过滤（含审计快照）。未映射路径不应用字段过滤。

销售/采购单据与审批请求采用限定 key 过滤（仅过滤受保护字段，不把销售/采购单据金额整包套用财务资源）：
- `/sales/shipments`、`/sales/orders/:id/ship`、`/sales/returns`、`/purchase/returns`、`/purchase/receipts/:id/returns`：`unit_cost → inventory.transaction.unit_cost`，`cost_amount`/`total_cost → inventory.transaction.amount`，`credit_note_amount`/`credit_note_applied_amount`/`credit_note_remaining_amount → finance.invoice.total_amount`；单据自身 `total_amount`/`net_amount`/`tax_amount` 等不在此列。
- `/approvals/*`：按每个响应对象的 `document_type` 动态映射 `amount`/`base_amount`：`credit_note_refund → finance.invoice.total_amount`，`payment_unallocate → finance.payment.amount`，其他审批单据金额不套用财务字段策略。
- 审计快照：`sales_shipment`/`sales_return`/`purchase_return` 使用上述限定 key 映射；`approval_request` 按 `before_data`/`after_data` 内的 `document_type` 动态过滤金额。

列表 `keyword` 搜索：仅当受保护列对应字段读取策略为 `allow` 时才将该列纳入 SQL 匹配；`mask/deny` 排除，避免 match/no-match 探测隐藏值（无可搜索列时返回空集）。

### 3.2 生效规则（默认拒绝 + 显式授权）

- 超级管理员绕过全部字段策略（读取允许、写入允许）。
- 对每个受保护字段，按主体优先级解析：
  1. 用户策略（`subject_type='user'`）存在则直接采用；
  2. 否则合并该用户所有角色策略：读取取最宽（`allow > mask > deny`），写入任一 `write_allowed=true` 即允许；
  3. 否则采用用户主组织策略（`subject_type='org'`）；
  4. 否则默认 `read_mode='deny'`、`write_allowed=false`。
- 因此：未获任何字段授权的角色通过 API 拿不到受保护字段；新增角色默认看不到受保护字段，需管理员显式配置。

### 3.3 服务端执行点 `internal/platform/fieldmw`

- 受保护路由组在认证中间件之后挂载 `fieldmw.Middleware`：
  - 通过 `fieldperm.AccessLoader` 加载当前用户生效字段访问表与租户权限版本；写入上下文、更新 Actor 的 `PermissionVersion`、设置响应头 `X-Permission-Version`。
  - **写入校验**：对非 `GET/HEAD/OPTIONS` 请求，匹配目录中声明了写路由的字段；若匹配的受保护写字段 `write_allowed=false`，在进入 handler 前返回 `403 FIELD_WRITE_FORBIDDEN`（`message` 含 `resource.field`）。对整单替换式接口，未获全部受保护可写字段授权的请求一律拒绝，避免通过省略字段清空敏感值。收付款创建同时要求 `amount` 与 `reference` 写授权；发票开票同时要求 `vat_invoice_no`/`buyer_tax_no`/`seller_tax_no`。
  - **写回保护**：客商/物料/用户全量更新接口中，若受保护字段读取策略非 `allow` 且提交值为空或 `"***"`，服务端保留原值，避免脱敏值回写或隐藏字段被清空。
  - **响应过滤**：用缓冲 Writer 包裹请求处理（位于幂等中间件外层），`c.Next()` 后解析 2xx JSON 响应信封的 `data`，递归遍历对象/数组；`deny` 删除 key，`mask` 将值替换为字符串 `"***"`，`allow` 保留；超级管理员或无受限字段的资源直接原样写出。因此幂等重放响应同样按当前权限过滤；无 body 的状态响应（如 204）保留原状态码。
- `X-Permission-Version` 由认证/字段中间件在请求开始时读取数据库写入；变更请求本身响应可能仍是旧版本，下一次请求即返回新版本并触发前端刷新。
- 字段策略、数据范围规则与权限数据每请求从数据库加载（无进程内缓存），保证一致性与即时生效；仅按用户与字段做小结果集查询。

### 3.4 API

均返回统一 `{code,message,data,request_id}`：

- `GET /system/field-policies/catalog`（`system.field_policy.read`）：返回字段目录数组（`resource, field, module, label, default_read_mode='deny', default_write_allowed=false`）。
- `GET /system/field-policies`（`system.field_policy.read`）：返回策略数组（`id, subject_type, subject_id, subject_code, subject_name, resource, field, read_mode, write_allowed, updated_at`）。
- `PUT /system/field-policies`（`system.field_policy.write`）：`{subject_type, subject_id, resource, field, read_mode, write_allowed}` 按唯一键 upsert；校验主体存在、字段在目录中、`read_mode in (allow,mask,deny)`；写审计 `field_policy.upsert`（before/after，`resource_type='field_policy'`）并提升权限版本。
- `DELETE /system/field-policies/:id`（`system.field_policy.write`）：删除策略；写审计 `field_policy.delete`；提升权限版本。
- 错误：非法输入 400 `BAD_REQUEST`；主体不存在 404 `NOT_FOUND`；字段写越权 403 `FIELD_WRITE_FORBIDDEN`。
- `/auth/login`、`/auth/refresh` 响应与 `/auth/me` 增加 `permission_version`（number）与 `field_access` 数组（目录全量字段当前生效的 `resource/field/read_mode/write_allowed/write_protected`，超级管理员全为 `allow/true`）。

## 4. 数据范围管理

### 4.1 生效优先级

- 超级管理员强制 `all`（`source='super_admin'`）。
- 用户规则（`subject_type='user'`，`source='user'`）>
- 角色规则（该用户所有角色规则中取最宽：`all > company > dept > self`，`source='role'`）>
- 主组织规则（`subject_type='org'` 且 `subject_id = 用户 primary_org_id`，`source='org'`）>
- 主组织成员关系 `org_memberships.data_scope` 回退（仅匹配用户主组织 `org_id = primary_org_id`，`source='membership'`）>
- 默认 `self`（`source='default'`）。
- 认证中间件每请求通过 `DataScopeRepository.Resolve` 计算并写入 `Actor.DataScope`；`company/dept` 仍沿用组织 path 解析与既有各模块过滤逻辑，因此规则变更下一请求立即生效。
- 当用户无主组织或主组织/公司祖先无法解析时，`dept/company` 回退 `self`；显式 `all` 规则保持 `all`。`POST /system/data-scope/preview` 与 `GET /system/data-scope/users/:id` 报告的范围与中间件执行结果一致（应用相同回退，回退时保留触发规则来源）。

### 4.2 API

- `GET /system/data-scope/rules`（`system.data_scope.read`）：规则数组（`subject_type, subject_id, subject_code, subject_name, data_scope, updated_at`）。
- `PUT /system/data-scope/rules`（`system.data_scope.write`）：`{subject_type, subject_id, data_scope}` 校验主体存在与范围合法后 upsert；审计 `data_scope.rule.upsert`（before/after，`resource_type='data_scope_rule'`，`resource_id='<type>:<id>'`）；提升权限版本。
- `DELETE /system/data-scope/rules/:subject_type/:subject_id`（`system.data_scope.write`）：删除规则；审计 `data_scope.rule.delete`（before）；提升权限版本。
- `POST /system/data-scope/preview`（`system.data_scope.read`）：`{subject_type, subject_id, data_scope}`；按“假设该规则已保存、其他规则不变”计算每个受影响用户（用户主体：本人；角色主体：拥有该角色的用户；组织主体：主组织为该组织的用户）的 `current_scope/current_source` 与 `preview_scope/preview_source`，返回 `affected_users` 与 `total`。
- `GET /system/data-scope/users/:id`（`system.data_scope.read`）：返回用户生效范围 `effective_scope/effective_source`、角色编码 `roles`、主组织 `primary_org_id`/`primary_org` 与可访问组织列表 `accessible_organizations`（按 `all/company/dept/self` 计算供预览影响）。
- 路径与请求中的 UUID 统一规范化为小写标准格式；非法 UUID 返回 400，主体不存在返回 404；无权限 403。
- `GET /system/permission-subjects`（`system.field_policy.read` 或 `system.data_scope.read`）：返回角色/用户/组织精简选项，供字段策略与数据范围管理页使用，避免依赖 `system.role/user/org.read`。

## 5. 权限版本与前端同步

- 权限版本写入 `erp.tenants.permission_version`；下列操作成功后递增：角色创建/更新/删除/设置权限、用户创建/更新/禁用/设置角色、权限目录创建/更新/删除、字段策略 upsert/删除、数据范围规则 upsert/删除。
- 受保护 API 响应头持续返回 `X-Permission-Version`；登录/刷新/`/auth/me` 响应体返回 `permission_version`。
- SDK 客户端：
  - 记录当前 `permission_version`；响应头版本更高时记录 pending 并触发注册的刷新回调（并发串行、重入立即返回由外层循环处理、失败保留 pending 等待后续响应重试）。
  - 回调调用 `/auth/me` 更新 Pinia 中的 `user/roles/permissions/field_access/permission_version`，随后提示“权限已更新”，并按当前路由 `permission` 或 `permissionsAny` 判断是否跳转 403；回调非 401 失败继续抛错以触发重试。无需重新登录。
  - 清除会话或登录切换（`setPermissionVersion(null)` 或非空版本替换）递增 reset epoch，阻止旧会话在途刷新回写。
- 会话隔离：`loadMe` 捕获会话 epoch 与请求序号，过期/乱序或低版本响应（含错误）直接丢弃；登录切换清理在途 refreshPromise；`restoreFromStorage` 在 token 变化时重置用户/权限/字段访问与 SDK 版本；SDK 用 session generation 区分同会话 token 刷新与登录/登出切换：同会话并发 401 且 token 已被其他请求刷新时直接用当前 token 重试一次，会话切换则跳过版本同步/401 刷新/登出回调；同会话刷新完成通过 `commitPermissionVersion` 单调提交版本而不清除更高的 pending 版本。
- 由于后端每请求实时从数据库组装权限和数据范围，角色/权限/数据范围变更天然在下一请求生效；版本号只用于客户端菜单/按钮/列缓存失效。

## 6. 权限目录 CRUD 与角色-权限矩阵

- 权限目录：
  - 既有 `GET /system/permissions` 保持路径，返回增加 `is_system`；鉴权扩展为 `system.role.read` 或 `system.permission.read`；自定义权限按 `owner_tenant_id` 租户隔离（系统权限为 NULL，所有租户可见）。
  - `POST /system/permissions`、`PUT /system/permissions/:code`、`DELETE /system/permissions/:code` 需要 `system.permission.write`。
  - 创建校验：`code` 匹配 `^[a-z][a-z0-9_.-]{1,99}$`，`name/module` 非空，`type in (api,menu,button,field)`（缺省 `api`）；更新省略 `type` 时保留原类型；重复返回 409 `CONFLICT`。
  - 系统权限禁止更新/删除，返回 409 `SYSTEM_PERMISSION`；被角色引用的自定义权限禁止删除，返回 409 `PERMISSION_IN_USE`。
  - 角色 `SetPermissions` 校验权限码全部存在（否则 400 `BAD_REQUEST` 且事务回滚），去重。
- 角色-权限矩阵：
  - `GET /system/role-permission-matrix`（`system.role.read` 或 `system.permission.read`）返回 `{roles:[{...permissions}], permissions:[{...}]}`。
  - 单元格修改仍通过 `PUT /system/roles/:id/permissions`（含既有系统角色/越权保护与 4E 审计/版本递增）。

## 7. 前端

- SDK `packages/sdk/src/{client,auth,system}.ts`：
  - 权限版本状态/回调、响应头读取；`LoginResponse/MeResponse` 增加 `permission_version`、`field_access`；保持既有 `authApi.logout(refreshToken)` 与 `authApi.changePassword({old_password,new_password})` 签名兼容（仅追加字段与 API）。
  - 新类型与 API：`systemApi.permissions.create/update/remove`、`rolePermissionMatrix()`、`systemApi.fieldPolicies.*`、`systemApi.dataScope.*`。
- `apps/web/src/stores/auth.ts`：保存 `permissionVersion`、`fieldAccess`；`fieldMode(resource, field)`、`canReadField`、`canWriteField`；登录/刷新/`loadMe` 同步；`clear` 重置；`main.ts` 注册版本刷新回调（`ElMessage.info('权限已更新...')` + 当前路由权限失效时跳 403）。
- 新增页面：
  - `system/PermissionListView.vue`：权限目录 CRUD。
  - `system/PermissionMatrixView.vue`：角色-权限矩阵（权限为行、角色为列，切换复选框即时保存，系统角色仅超管可编辑）。
  - `system/FieldPolicyView.vue`：字段策略管理（目录展示 + 策略列表 + 新建/编辑/删除，支持角色/用户/组织主体与 allow/mask/deny/写开关）。
  - `system/DataScopeView.vue`：数据范围规则列表/编辑/删除、预览影响（受影响用户当前/预览范围）、按用户查看生效范围与可访问组织。
- 受保护字段的列/控件按 `field_access` 隐藏：`PartnerListView`（电话/邮箱/税号）、`MaterialListView`（条码）、`InvoiceListView`（金额/派生金额/税号/发票号列与详情项，写入控件禁用，开票入口与对话框要求金额字段 `allow`）、`PaymentListView`（金额/派生金额/汇率/参考号列与详情，创建/核销入口按写/读权限控制）、`CreditNoteListView`（金额列/详情及抵用/退款入口）、`ShipmentListView`（出库成本/单位成本/成本金额列、详情及退货预估成本）、`SalesReturnListView`/`PurchaseReturnListView`（退货成本、单位成本/成本金额与贷项金额列及详情）、`BalanceListView`（平均成本）、`TransactionListView`（单位成本/金额）、`CostAdjustmentListView`（调整总额与依赖平均成本的新建入口）、`CostReportView`（估值/COGS/对账/成本期间/期间明细列与汇总）、`TransferListView`/`StocktakeListView`（单位成本与金额/差异列）、`UserListView`（邮箱）。脱敏值 `"***"` 原样展示；读取非 `allow` 时新建/编辑/核销/抵用/退款等依赖精确金额的操作被禁用并给出原因提示，贷项单/收付款在权限刷新离开 `allow` 时关闭已打开的抵用/退款/核销对话框；贷项单退款记录状态在金额不可读时使用中性“已核销”标签。
- 路由/菜单新增 `system/permissions`、`system/permission-matrix`、`system/field-policies`、`system/data-scope`；权限矩阵路由/菜单允许 `system.role.read` 或 `system.permission.read`；`scripts/test/check-frontend.mjs` 增加检查项。
- 异步竞态：字段策略/权限刷新导致金额读取权限丧失时，收付款核销/反核销与发票开票对话框关闭并禁用提交（发票开票还要求 `finance.invoice.total_amount` 为 `allow`）；数据范围预览与用户生效范围查询带请求序号并在输入/选择变化时丢弃过期响应、清空预览。

## 8. 错误与兼容性

- 新增系统错误码：`FIELD_WRITE_FORBIDDEN`、`SYSTEM_PERMISSION`、`PERMISSION_IN_USE`；HTTP 状态分别 403/409/409。
- 既有接口默认响应保持兼容：超级管理员与已回填/演示角色不受字段过滤影响；新增响应字段仅追加。
- 既有数据范围回退逻辑保留：没有规则时沿用 `org_memberships.data_scope` 读取，仅按用户主组织匹配成员关系，找不到时回退 `self`（不跨其他成员关系放大范围）。找不到用户/组织等既有行为不变。
- 写字段越权对整单替换接口更严格：受限用户必须被授予该资源全部受保护可写字段权限才能调用对应更新/创建接口；这是为避免隐藏字段被省略清空或改写。受保护读取非 `allow` 时，全量更新提交空值或 `"***"` 保留原值；未授权 `masterdata.*.write` 的禁用/启用接口不受字段写校验影响。
- 既有用户/角色路径 UUID 统一规范化；非法 UUID 映射为 400 而非 500，自角色修改保护使用规范化 ID 比较。

## 9. 测试计划

- Go 单元测试：
  - `internal/platform/fieldperm`：目录/路由映射（含贷项单/估值/COGS/对账/成本期间/库存作业/销售发货与采购退货限定 key/审批按 document_type 映射）、优先级（超管、用户覆盖、角色合并、组织、默认拒绝）、响应过滤（嵌套/数组、派生别名、删除/脱敏/允许、审计快照映射）、搜索列侧信道保护、写路由匹配与严格写校验。
  - `internal/platform/fieldmw`：响应过滤、写拒绝、无 body 状态保留、幂等直写重放过滤。
  - `internal/modules/system/app`：字段策略/数据范围/权限服务校验、租户隔离、类型保留、UUID 规范化/自角色保护与版本递增、数据范围解析纯函数与预览/生效范围的组织回退一致性；更新既有 fake 与授权测试。
  - `internal/modules/masterdata/app`：受保护字段空值/`"***"` 写回保护。
  - `scripts/test/check-sdk-permission-version.mjs`：SDK 版本刷新重入、失败重试、并发、重置/新会话切换（高/低/相同版本）、失败清空会话触发登出回调、快照版本单调保护。
- 接口测试 `tests/api/stage4e_test.go`（专用库 `mlf_erp_stage4e_test`、端口 18105、脚本 `scripts/test/stage4e-api.ps1`）：
  - 字段目录与策略 CRUD、非法输入/主体/权限校验、审计日志与版本递增。
  - 无字段授权自定义角色的主数据/财务/库存/成本调整/估值/COGS/对账/收付款/贷项单/销售发货与退货/采购退货/用户列表与详情字段缺失或脱敏；派生字段、限定 key 与审批按 document_type 过滤、审计快照过滤与关键字侧信道；allow/mask/deny 与用户/组织覆盖优先级；写请求 403 `FIELD_WRITE_FORBIDDEN`（含收付款金额专项与用户更新）、授权后可写、脱敏/空值写回保持、幂等重放过滤；无权限角色调用管理 API 403；权限版本头与 `/auth/me`/登录/刷新响应同步；审批只读/操作与仅审计角色在默认拒绝与 mask 下的审批响应/动作响应/审计快照字段断言。
  - 数据范围规则 CRUD/预览/生效（无需重新登录、下一请求生效）、用户>角色>组织>主组织成员回退优先级、UUID 规范化/非法 400、角色/主组织元数据、审计与版本递增、受影响用户/可访问组织。
  - 权限目录 CRUD、租户隔离、系统权限保护、引用保护、类型保留、角色权限矩阵、角色非法权限码回滚、权限变更同 token 立即生效（200↔403）；仅字段策略/数据范围读权限角色可使用 `/system/permission-subjects` 而不具备无关用户/角色/字段策略权限；贷项单退款参考号过滤按 `finance.payment.reference` 策略验证。
  - 迁移 37 在预置 36 版角色/权限数据的临时库上仅通过迁移验证 17 字段回填（含 `seller_tax_no`）与模块角色只读策略；重复执行不覆盖自定义权限归属（单测/手工 SQL 核对）。
- 回归：既有 Stage 3B–4D-2 全量集成回归（干净库）、`go test ./...`、`go vet ./...`、`pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`、OpenAPI YAML 解析、空库迁移 up→down→up、有数据 Down 拒绝、数据核对 SQL（新增表约束/审计/版本）。

## 10. 非目标与风险

- 非目标：ABAC/策略引擎、临时授权/委托、SSO/SCIM、记录级 ACL、自定义字段目录（目录代码内置，策略按租户配置）、导出文件脱敏（无导出模块）。
- 风险与缓解：字段过滤遗漏新接口——目录与路由集中登记、关键模块接口测试；每请求 DB 查询增加负载——仅小结果集+索引，必要时后续缓存；历史角色兼容——迁移按模块读权限回填、demo/seed 授权；整单替换清空敏感字段——写路由严格拒绝未授权写。
