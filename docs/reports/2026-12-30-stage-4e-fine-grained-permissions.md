# Stage 4E 报告：权限精细化

> 日期：2026-12-30
> 分支：`stage-4e-fine-grained-permissions`（基于 `stage-4d2-batch-serial-shelf-life`）
> 设计：`docs/superpowers/specs/2026-12-30-stage-4e-fine-grained-permissions-design.md`
> 计划：`docs/superpowers/plans/2026-12-30-stage-4e-fine-grained-permissions.md`
> 状态：实现、静态检查、单元测试、SDK 版本刷新测试、专用库接口测试（连续两次）、干净库 Stage 3B–4E 全链路（22 个顶层测试）与数据核对、迁移往返/拒绝回滚/升级回填与 OpenAPI 解析均已在 `cb8b14c` 验证完成；独立规格复审与代码质量复审在 `cb8b14c` 分别返回 **SPEC COMPLIANT** 与 **APPROVED**（见 §6.2）。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 37：`erp.tenants.permission_version`、`erp.permissions.is_system`、`erp.permissions.owner_tenant_id`（自定义权限归属租户，系统权限 NULL）、字段策略表 `erp.field_permissions`（唯一键 `(tenant_id, subject_type, subject_id, resource, field_key)`）与数据范围规则表 `erp.data_scope_rules`（主键 `(tenant_id, subject_type, subject_id)`）；新增 `system.permission.read/write`、`system.field_policy.read/write`、`system.data_scope.read/write` 六个系统权限并授予 admin；回填 admin 全 17 字段读写策略与已有模块权限角色只读策略；legacy 权限转系统权限仅限 `owner_tenant_id IS NULL` 的行，重复执行不吞并自定义权限。Down 在存在自定义权限、字段策略或数据范围规则时拒绝回滚，否则删除新权限/表/列。
- 平台字段权限 `internal/platform/fieldperm`：内置 17 个受保护字段目录（客商电话/邮箱/税号、物料条码、发票不含税/税额/含税及结算金额与增值税号/购方/销方税号、收付款金额/参考号、库存余额与估值平均成本、库存流水/出库成本/库存作业的单位成本与金额、成本调整/对账/成本期间金额、用户邮箱）；派生/等价金额字段（本位币金额、已核销/未核销/已抵扣、汇率、分配/反核销金额、贷项单抵用/退款/剩余与现金/汇兑调整、成本行旧/新均价与价值、估值/COGS/对账/期间金额、库存作业成本金额）归并到对应受保护字段统一过滤；默认拒绝的生效策略解析（超级管理员 > 用户 > 角色合并取最宽 `allow > mask > deny` 且写任一允许 > 组织 > 默认隐藏）；JSON 信封递归过滤（`deny` 删除 key、`mask` 替换 `"***"`）、审计快照按 `resource_type` 过滤、`SearchColumnAllowed/FilterSearchColumns` 搜索列侧信道保护、写入路由/方法匹配与 `WriteForbiddenError`。
- 限定 key 过滤：销售发货/退货与采购退货路径（`/sales/shipments`、`/sales/orders/:id/ship`、`/sales/returns`、`/purchase/returns`、`/purchase/receipts/:id/returns`）仅过滤 `unit_cost`、`cost_amount`/`total_cost`、`credit_note_amount`/`credit_note_applied_amount`/`credit_note_remaining_amount`，不误伤销售/采购单据自身金额；`/approvals/*` 按 `document_type` 将 `amount`/`base_amount` 动态映射到 `finance.invoice.total_amount`（`credit_note_refund`）或 `finance.payment.amount`（`payment_unallocate`）；审计快照 `sales_shipment`/`sales_return`/`purchase_return` 使用相同限定 key，`approval_request` 按快照内 `document_type` 动态过滤；贷项单退款 `reference` 复用 `finance.payment.reference` 策略（含审计）。
- 字段权限中间件 `internal/platform/fieldmw`：受保护路由组每请求加载生效字段访问与租户权限版本，写入上下文/Actor 并设置 `X-Permission-Version`；对受保护写路由（含收付款创建的金额与参考号）在进入 handler 前执行字段写校验（403 `FIELD_WRITE_FORBIDDEN`）；以缓冲 Writer 包裹处理并在写出前过滤 2xx JSON 响应（位于幂等中间件外层，幂等重放同样按当前权限过滤；修正 body-less 响应状态码保留，保留响应头并移除失效 Content-Length）。
- 认证与数据范围：`auth.Actor` 增加 `RoleIDs` 与 `PermissionVersion`；`authmw.Auth` 每请求加载角色 ID，并通过 `DataScopeRepository` 实时解析生效数据范围（超级管理员 > 用户规则 > 角色规则取最宽 > 主组织规则 > 主组织成员关系回退（仅主组织）> 默认 self）；`RequireAnyPermission` 支持权限矩阵/主体选项任选其一权限；预览与生效范围元数据应用与中间件相同的组织回退（无主组织或公司祖先不可解析时 `dept/company → self`，显式 `all` 保持 `all`）。
- 系统模块：
  - 权限目录 CRUD：自定义权限按 `owner_tenant_id` 租户隔离（列表/查找/更新/删除仅见本租户与系统权限；角色授权校验可见权限码；`cmd/seed` 仅将系统权限分配给 admin）；系统权限禁止更新/删除（409 `SYSTEM_PERMISSION`），被引用删除返回 409 `PERMISSION_IN_USE`，重复 409；更新省略 `type` 时保留原类型；`RoleRepository.SetPermissions` 去重并校验权限码存在（不存在 400 且旧权限保留）。
  - 角色-权限矩阵 `GET /system/role-permission-matrix` 与主体选项 `GET /system/permission-subjects`（`system.field_policy.read` 或 `system.data_scope.read` 任一即可，返回角色/用户/组织精简选项，解除管理页对 `system.role/user/org.read` 的耦合）；`GET /system/permissions` 与矩阵允许 `system.role.read` 或 `system.permission.read`。
  - 字段策略服务/仓储/API：目录、列表、按主体+字段 upsert、删除；统一规范化 UUID；审计 `field_policy.upsert/delete`（before/after）。
  - 数据范围服务/仓储/API：规则列表、upsert/删除、预览（受影响用户当前/预览范围）、用户生效范围（生效范围/来源、角色列表、主组织 `primary_org_id`/`primary_org`、可访问组织）；统一规范化 UUID，非法 UUID 返回 400；审计 `data_scope.rule.upsert/delete`（before/after）。
  - 权限版本：角色创建/更新/删除/设置权限、用户创建/更新/禁用/设置角色、权限目录 CRUD、字段策略、数据范围规则变更均递增 `permission_version`；登录/刷新/`/auth/me` 返回 `permission_version`、`field_access`（含 `write_protected`）。
- 写回保护：客商/物料/用户更新接口在字段读取策略为 mask/deny 时，对提交的空值或 `"***"` 保留原值，避免脱敏值回写或隐藏字段被全量替换清空；前端编辑表单不把脱敏值载入输入框（留空保持）。
- SDK/OpenAPI 1.12.0/前端：
  - SDK 客户端维护权限版本并监听 `X-Permission-Version`（CORS 已暴露），版本升高时回调（可重入、重入立即返回由外层循环处理；失败保留 pending 供后续响应重试；并发版本串行；登出/重置/新会话替换递增 reset epoch 取消旧回调；`commitPermissionVersion` 保留更高的 pending 版本；`setAuthSession`/session generation 区分同会话 token 刷新与会话切换，同会话并发 401 使用已刷新 token 重试一次，会话切换后忽略旧响应头、401 刷新和登出回调；刷新失败清空会话仍触发 `unauthorizedHandler`）。保留既有 `authApi.logout(refreshToken)` 与 `authApi.changePassword({old_password,new_password})` 签名兼容；`LoginResponse/MeResponse` 追加 `permission_version`、`field_access`；系统 API 增加权限 CRUD、矩阵、主体选项、字段策略、数据范围方法与类型。
  - 前端权限 store 增加 `permissionVersion`、`fieldAccess`、`fieldMode`、`canReadField`、`canWriteField`、`canWriteAllFields`；`loadMe` 捕获会话 epoch 与请求序号并校验版本单调性（过期/乱序/低版本响应与错误丢弃）；登录切换清理在途 refreshPromise；`restoreFromStorage` 在 token 变化时重置状态并切换 SDK 会话；`applySession` 同会话刷新不覆盖更高版本的权限/字段快照（仍轮换 token）；`main.ts` 注册版本回调调用 `/auth/me` 刷新并提示“权限已更新，菜单与字段权限已刷新”，非 401 失败继续抛错以重试，当前路由 `permission` 或 `permissionsAny` 失效跳 403。
  - 新增页面：权限目录、角色-权限矩阵、字段策略（使用主体选项接口）、数据范围（规则 CRUD + 预览影响 + 用户生效范围/角色/主组织；预览/生效范围请求带序号并丢弃过期响应/清空前一个用户数据）；`check-frontend` 同步。
  - 字段感知视图：客商/物料（列与表单项隐藏、脱敏占位、物料列随权限刷新响应式更新）、发票（金额/派生字段/税号列与详情、开票按钮/输入/对话框要求金额 `allow` 及写权限并在失权时关闭）、收付款（金额/汇率/参考号列与详情、新建入口、核销/反核销入口与对话框按读/写权限控制并在失权时关闭）、贷项单（金额列/详情、抵用/退款入口与对话框门控、状态标签降级中性）、销售发货/销售退货/采购退货（成本与贷项金额列/详情门控，发货退货预估成本按读取模式处理）、库存余额/流水/调拨/盘点、成本调整（列表/详情/估值/创建预览/依赖平均成本的新建入口）、成本报表（估值/COGS/对账/期间报表列与汇总；脱敏值原样显示）、用户管理（邮箱列/表单/编辑入口与安全空值处理）。
- 测试与文档：`fieldperm`/`fieldmw`/system app/domain/masterdata app 单测；SDK 版本刷新/会话测试 `scripts/test/check-sdk-permission-version.mjs`；`tests/api/stage4e_test.go` 与 `scripts/test/stage4e-api.ps1`（专用库 `mlf_erp_stage4e_test`、端口 18105）；`package.json` `test:api:stage4e`、`test:sdk:permission-version`；`check-frontend.mjs`；README/路线图/`docs/api/README.md`/迁移 README/OpenAPI 同步。

### 1.2 非目标

- ABAC/策略引擎、临时授权/委托、SSO/SCIM、自定义字段、记录级 ACL。
- 导出/报表中心（Stage 4F）及未登记资源的接口；字段目录可视化自定义（目录代码内置，策略按租户配置）。
- 非目标下不改变既有业务金额计算、库存/财务单据流程与超级管理员/演示账号可见性。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计与实现计划 | `ec40725` |
| 迁移 37、字段权限引擎/中间件、数据范围/权限 CRUD/矩阵后端、seed/demo 与单测 | `de18bb7` |
| SDK / OpenAPI 1.12.0 / 前端管理页与字段感知视图 / check-frontend | `e2d0a2a` |
| Stage 4E 接口测试、脚本、`package.json` | `44234a9` |
| README、API 文档、路线图 | `a9a4f40` |
| 首轮复审修复：派生/审计/搜索过滤、支付金额写校验、租户隔离权限、UUID 规范化、SDK 并发/重试、主体选项解耦、写回保护与 UI/测试补强 | `a22ac4d` |
| 第二轮复审修复：迁移回填 `seller_tax_no`、贷项单映射/退款参考号、主体选项/类型保留/`permissionsAny`、成本与支付/贷项 UI、OpenAPI 响应头、真实幂等重放 | `f36efe8` |
| 第三轮复审修复：SDK 低/同版本会话替换、`/auth/me` 过期响应、迁移重放安全、贷项单退款参考号/UI、调拨盘点脱敏展示、贷项单真实 API/审计测试 | `65aa324` |
| 第四轮复审修复：贷项单退款参考号快速路径旁路、token 切换后旧 401 回调、`loadMe` 请求序号/版本保护、对话框权限丢失关闭、数据范围查询请求序号 | `abb0808` |
| 第五轮复审修复：SDK session generation/同会话并发 401、`commitPermissionVersion`、恢复 SDK 兼容签名、数据范围旧数据清理、SDK 测试补充 | `ce95098` |
| 第六轮复审修复：销售/采购单据限定 key 与审计过滤、审批请求/审计按 `document_type` 过滤、刷新失败登出回调、会话快照版本单调保护、数据范围预览/生效回退一致性、开票对话框金额读取门控与测试/文档 | `cb8b14c` |
| 本报告与复审结论回填 | 报告提交 |

---

## 2. 数据模型与迁移 37

- `erp.tenants.permission_version bigint NOT NULL DEFAULT 1`。
- `erp.permissions.is_system boolean NOT NULL DEFAULT false`、`owner_tenant_id uuid NULL REFERENCES erp.tenants (id)`；迁移仅将 `is_system = false AND owner_tenant_id IS NULL` 的已有权限标记为系统权限并保持 owner NULL，seed 创建的权限均为系统权限，自定义权限写入调用租户 owner；重复执行迁移不改变已有自定义权限归属。
- `erp.field_permissions`：`id uuid PK`、`tenant_id FK`、`subject_type in ('role','user','org')`、`subject_id uuid`、`resource/field_key` 非空 CHECK、`read_mode in ('allow','mask','deny')`、`write_allowed`、`updated_by`、时间戳；唯一 `(tenant_id, subject_type, subject_id, resource, field_key)` 与主体索引。
- `erp.data_scope_rules`：`tenant_id FK`、`subject_type`、`subject_id`、`data_scope in ('all','company','dept','self')`、`updated_by`、时间戳；复合主键。
- 新权限六个（模块 system、`is_system=true`、owner NULL）并授予已有 admin 角色；回填 admin 全 17 字段 `allow + write_allowed=true`（含 `finance.invoice.seller_tax_no`），其余已有模块权限角色获得对应模块字段只读 `allow`。
- `cmd/seed` 为 admin 角色补全 17 字段策略（`ON CONFLICT DO NOTHING`）且仅分配系统权限；`cmd/demo` 为 demo_viewer 补全 17 字段 `allow + write_allowed=true`（upsert），保持既有演示/回归流程可见性。
- Down 守卫：存在非系统权限/字段策略/数据范围规则时 `RAISE EXCEPTION`；否则删除新角色权限/权限、表与新增列。

## 3. 字段权限目录与执行语义

| resource | field | 读取 key / 派生 alias | 写入路由 |
|---|---|---|---|
| `masterdata.partner` | `phone`,`email`,`tax_no` | 同名 key | `POST /masterdata/partners`、`PUT /masterdata/partners/:id` |
| `masterdata.material` | `barcode` | `barcode` | `POST /masterdata/materials`、`PUT /masterdata/materials/:id` |
| `finance.invoice` | `net_amount`,`tax_amount` | 加 `base_net_amount` / `base_tax_amount` | 只读 |
| `finance.invoice` | `total_amount` | `total_amount`,`base_total_amount`,`base_revalued_amount`,`paid_amount`,`base_paid_amount`,`outstanding_amount`,`credited_amount`,`base_credited_amount`,`exchange_rate`, 嵌套 `amount`/`base_amount`/`invoice_base_amount`，贷项单 `applied_amount`/`applied_base_amount`/`refunded_amount`/`refunded_base_amount`/`remaining_amount`/`remaining_base_amount`/`cash_base_amount`/`fx_adjustment` | 只读 |
| `finance.invoice` | `vat_invoice_no`,`buyer_tax_no`,`seller_tax_no` | 同名 key | `POST /finance/invoices/:id/issue`（三者均需写授权） |
| `finance.payment` | `amount` | `amount`,`base_amount`,`allocated_amount`,`base_allocated_amount`,`unallocated_amount`,`exchange_rate`,`invoice_base_amount` | `POST /finance/payments`（与 reference 一起需写授权） |
| `finance.payment` | `reference` | `reference`；贷项单退款 `refunds[].reference` 复用本字段策略（含审计） | `POST /finance/payments` |
| `inventory.balance` | `avg_cost` | `avg_cost`,`value`,`total_value`（余额与 `/inventory/valuation`） | 只读 |
| `inventory.transaction` | `unit_cost`,`amount` | `unit_cost`; `amount`,`cost_amount`,`total_cost`,`diff_amount`,`gain_amount`,`loss_amount`（流水、COGS、调拨/盘点成本及销售/采购单据限定 key） | 只读 |
| `inventory.cost_adjustment` | `total_amount` | `total_amount`, 调整行 `old_avg_cost`/`new_avg_cost`/`old_value`/`new_value`/`amount`, 对账 `inventory_value`/`gl_balance`/`difference`, 成本期间 `opening_value`/`inbound_value`/`outbound_value`/`adjustment_value`/`closing_value`/`cogs_amount`/`gl_inventory_value`/`gl_cogs_amount`/`inventory_difference`/`cogs_difference`/`variance_amount` | 只读 |
| `system.user` | `email` | `email` | `POST /system/users`、`PUT /system/users/:id` |

- 读取过滤路由映射（去除 `/api/v1`）：`/masterdata/partners`、`/masterdata/materials`、`/finance/invoices`、`/finance/credit-notes`（含 `/allocation-candidates` 返回的发票候选字段）、`/finance/payments`、`/inventory/balances`、`/inventory/valuation`、`/inventory/transactions`、`/inventory/cogs`、`/inventory/transfers`、`/inventory/stocktakes`、`/inventory/cost-adjustments`、`/inventory/reconciliation`、`/inventory/cost-periods`、`/system/users` 按资源 key 过滤。
- 限定 key 映射：`/sales/shipments`、`/sales/orders/:id/ship`、`/sales/returns`、`/purchase/returns`、`/purchase/receipts/:id/returns` 仅过滤 `unit_cost`、`cost_amount`/`total_cost`、`credit_note_amount`/`credit_note_applied_amount`/`credit_note_remaining_amount`；`/approvals/*` 按对象 `document_type` 映射 `amount`/`base_amount`（`credit_note_refund` → 发票含税金额；`payment_unallocate` → 收付款金额），其他单据金额不套用财务策略。
- 审计日志 `/system/audit-logs` 按 `resource_type` 过滤 `before_data`/`after_data`：`finance_credit_note` → `finance.invoice`；`sales_shipment`/`sales_return`/`purchase_return` 使用限定 key；`approval_request` 按快照内 `document_type` 动态映射金额；其余资源按对应字段目录过滤。
- 写校验对非 GET/HEAD/OPTIONS 按“方法 + 路径正则”匹配字段写路由；整单替换/全量更新接口要求该资源全部受保护可写字段 `write_allowed=true`，否则在 handler 前返回 403 `FIELD_WRITE_FORBIDDEN`（消息含首个未授权 `resource.field`）；写回保护使 mask/deny 字段的空值或 `"***"` 保持原值。
- 搜索侧信道：列表 `keyword` 仅在字段读取策略为 `allow` 时匹配受保护 SQL 列（客商电话/邮箱/税号、物料条码、发票增值税号、收付款参考号、用户邮箱），`mask/deny` 不参与匹配（无可搜索列时返回空集）。
- 字段权限解析顺序：超级管理员 > 用户策略（单行覆盖）> 角色策略合并（读最宽、写任一允许）> 组织策略 > 默认 `deny/false`。

## 4. 数据范围、权限版本与前端同步

- 数据范围解析顺序：超级管理员 `all/super_admin` > 用户规则 > 角色规则（最宽）> 主组织规则 > 主组织成员关系回退（仅匹配主组织）> 默认 `self`；认证中间件每请求查询规则与成员关系，变更下一请求即生效（无需重新登录）。无主组织、主组织不存在或 `company` 找不到公司祖先时 `dept/company` 回退 `self`（显式 `all` 保持 `all`），预览/生效范围接口应用相同回退并保留触发来源。
- `POST /system/data-scope/preview` 不落库，按“假设规则已保存”计算每个受影响用户当前/预览范围与来源；`GET /system/data-scope/users/:id` 返回生效范围/来源、角色编码、主组织（`primary_org_id`/`primary_org`）与可访问组织；路径/请求 UUID 统一规范化（大写 UUID 正常生效，非法 UUID 400）。
- 权限版本变更点：角色 CRUD/设置权限、用户 CRUD/禁用/设置角色、权限目录 CRUD、字段策略 upsert/delete、数据范围规则 upsert/delete。受保护响应头 `X-Permission-Version` 返回当前租户版本，CORS 暴露该头；登录/刷新/`/auth/me` 返回 `permission_version` 与 `field_access`（含 `write_protected`）。
- SDK 读取每个响应头；版本高于本地时更新 pending 并触发刷新回调，重入调用立即返回由外层循环处理更新版本，失败保留 pending 供后续响应重试，登出/重置/新会话替换递增 epoch 取消旧回调；同会话刷新完成用 `commitPermissionVersion` 单调提交版本并保留更高 pending；`setAuthSession`/session generation 区分同会话 token 刷新与会话切换（同会话并发 401 用当前 token 重试一次；切换后忽略旧响应头/401 刷新/登出回调）；刷新失败清空会话仍调用 `unauthorizedHandler`；`shouldApplyPermissionSnapshot` 阻止低版本快照覆盖新权限。前端回调调用 `/auth/me` 刷新 user/roles/permissions/field_access/version，提示权限已更新并检查当前路由 `permission`/`permissionsAny`；`loadMe` 校验会话 epoch/请求序号/版本单调性；`applySession` 同会话刷新不覆盖更高版本快照但轮换 token；`restoreFromStorage` 在 token 变化时重置旧会话状态。

## 5. 测试结果

### 5.1 静态检查与单元测试（`cb8b14c`）

- `gofmt -l ./cmd ./internal ./db ./tests`：无输出。
- `go vet ./...`：通过。
- `go test ./... -count=1`：通过（含 `fieldperm` 扩展：贷项单映射、销售/采购限定 key、审批 `document_type` 映射与审计、搜索/写校验；`fieldmw` 过滤/写拒绝/bodyless 204/幂等直写重放；system app/domain：权限 CRUD/租户隔离/字段策略/UUID/自角色保护/数据范围预览与生效回退一致性；masterdata app 写回保护；httpmw CORS）。
- `pnpm test:sdk:permission-version`：通过（重入刷新、失败重试、并发版本串行、重置、新会话高/低/相同版本替换、旧会话处理器失败后新会话 pending 排空、应用内 `/auth/me` 回写版本、同会话并发 401、旧会话 401 静默、失败清空会话触发登出回调、快照版本单调保护与低版本 commit 不降级）。
- OpenAPI 使用 `goccy/go-yaml` 解析成功：`info.version=1.12.0`、paths=111、schemas=193、headers=1、`X-Permission-Version` 引用 142。
- `pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`：通过。

### 5.2 专用库接口测试（`pnpm test:api:stage4e`，库 `mlf_erp_stage4e_test`，端口 18105）

`TestStage4E` 8 个顶层子测试：`initial_data_scope_and_field_catalog_validation`、`management_subject_options_decoupled_from_unrelated_read_permissions`、`default_deny_hides_fields_from_API_responses`、`allow_mask_deny_and_write_enforcement`、`credit_note_reference_follows_payment_reference_policy_even_when_all_invoice_fields_are_allowed`、`permission_crud_matrix_and_immediate_permission_change`、`data_scope_rules_preview_audit_and_immediate_effect`、`approval_requests_and_audit_snapshots_filter_finance_amounts_by_document_type`。

连续两次结果（最终验证，提交 `cb8b14c`）：

- 第 1 次：`TestStage4E` `PASS`（`6.00s`），包 `ok`（`6.069s`）。
- 第 2 次：`TestStage4E` `PASS`（`5.99s`），包 `ok`（`6.058s`）。

覆盖点：字段目录与策略校验/非法主体/未知字段；主数据/财务/库存/成本/收付款/贷项单/销售发货与退货/采购退货/用户默认隐藏与 allow/mask/deny；派生金额、贷项单金额/候选发票/退款参考号、成本行、估值/COGS/对账隐藏或脱敏；销售发货/退货与采购退货的限定 key（含单据自身金额保留）与对应审计快照；审批只读/操作角色在默认拒绝、发票 allow+收付款 deny、双 mask 下的 `/approvals/requests`、`/approvals/pending`、详情与 reject 动作响应，及仅审计角色在默认拒绝与 mask 下的 `approval_request` 审计快照；列表关键字侧信道（主数据电话与用户邮箱，allow 可搜索、mask/deny 不可搜索）；用户/组织覆盖；写请求 403 `FIELD_WRITE_FORBIDDEN`（含收付款金额专项与用户更新）与授权后可写；脱敏/隐藏字段写回保持；真实幂等重放按当前字段策略过滤；权限 CRUD（重复/非法/系统/引用保护/租户归属/类型保留）与矩阵；角色非法权限码回滚；同 token 权限变更立即 200↔403；数据范围规则预览（角色/组织/用户覆盖）、下一请求生效、降级回退、主组织成员回退、大写 UUID 规范化、非法 UUID 400、角色/主组织元数据、审计 before/after、版本递增；登录/刷新/`/auth/me` 元数据；仅 `system.data_scope.read` 角色可使用主体选项与数据范围列表但访问用户/角色/字段策略返回 403；非授权角色管理接口 403。

### 5.3 干净库回归（`mlf_erp_stage4e_clean`，端口 18106）

- 重建数据库 → `migrate up`（迁移 37）→ `seed` → `demo` → 启动 API → `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v`。
- **22 个顶层测试全部通过**，包总用时 `123.365s`；`TestStage4E` 用时 `12.84s`。
- 通过列表：Stage3B、Stage3BAnonymous、Stage3C、Stage3D、Stage3E、Stage3F、Stage3G、Stage3H、Stage3I、Stage3J、Stage3K、Stage4A、Stage4B2A、Stage4B2B、Stage4B2C、Stage4B、Stage4C2、Stage4C2B、Stage4C、Stage4D1、Stage4D2、Stage4E。

### 5.4 干净库数据核对

| 核对项 | 结果 |
|---|---|
| `schema_migrations` 版本 / dirty | `37` / `f` |
| 新增系统权限（6 个，`is_system=true` 且 owner NULL） | 6 |
| 非系统自定义权限 | 0 |
| `permissions.owner_tenant_id` 列 | 1 |
| 字段策略（admin / demo_viewer / stage4e_approval_reader / stage4e_audit_reader / stage4e_field_role） | 17 / 17 / 2 / 2 / 17 |
| admin `seller_tax_no` 读写授权 | 1 |
| 字段策略孤儿主体（角色/用户/组织） | 0 |
| 数据范围规则数 / 非法范围 / 孤儿主体 | 0 / 0 / 0 |
| 审计日志：field_policy upsert / delete；data_scope.rule upsert / delete | 47 / 3；4 / 3 |
| 数据范围 upsert 审计缺少 after_data | 0 |
| 租户权限版本样例 | 101 |
| 库存负值 / `available <> on_hand - reserved` | 0 / 0 |
| GL 借贷不平衡凭证 | 0 |
| 遗留 counting 盘点 | 0 |
| 批次跟踪余额不一致 | 0 |
| 审批请求样例总数 | 86 |

迁移往返、拒绝回滚与升级回填：

- 空库 `mlf_erp_stage4e_migtest`：up → `37:false`；down 1 步 → `36:false`，新增 2 表/新增 4 列/新增 6 权限均为 0；再次 up → `37:false`，新增表 2 张。
- 有数据/策略库 `mlf_erp_stage4e_test`：`migrate down -steps 1` 退出码 1，报错 `cannot roll back stage 4E while field permission policies exist`；随后将 golang-migrate 标记的 `36:true` 恢复为 `37:false`。
- 升级库 `mlf_erp_stage4e_upgrade`：预置 36 版租户/角色/模块权限数据后仅执行迁移 → `37:false`，admin 17 字段（含 `seller_tax_no` 读写），finance 模块角色 8 字段（含 `seller_tax_no` 只读），6 个系统权限；插入自定义权限并将 `schema_migrations` 置回 36 后重放迁移 → `37:false`，自定义权限保持 `is_system=false` 且 owner 不变，admin 字段仍为 17。

## 6. 复审结论

### 6.1 首轮复审发现与修复（提交 `a22ac4d`）

首轮独立复审结论：规格复审 **SPEC NOT COMPLIANT**、质量复审 **NOT APPROVED**。全部问题及修复如下：

1. **字段读取旁路（阻断/主要）**：仅过滤 `total_amount` 等主字段仍返回 `base_*`/已核销/汇率等派生字段，成本调整行与估值/COGS/对账/成本期间/库存作业成本未覆盖，审计快照直接返回受保护字段，收付款 `amount` 缺少写路由。→ 17 字段目录加入派生 key 归并与 COGS/估值/对账/成本期间/调拨盘点路径映射；`/system/audit-logs` 按资源类型过滤 before/after；收付款创建同时校验 `amount` 与 `reference` 写权限。
2. **关键字搜索侧信道（主要）**：列表按受保护列（客商电话/邮箱/税号、物料条码、发票增值税号、收付款参考号、用户邮箱）做匹配可推断隐藏值。→ 仅在字段读取为 `allow` 时纳入 SQL 搜索，`mask/deny` 排除（无可搜索列返回空集）。
3. **脱敏/隐藏字段写回与编辑崩溃（主要）**：前端把 `"***"` 写回真实字段、隐藏字段空值清空数据、用户编辑 `undefined.trim()` 崩溃、物料列不随权限刷新。→ 后端客商/物料/用户更新对非 allow 读取字段的空值/`"***"` 保留原值；前端编辑不加载脱敏值并留空保持；`fieldMode` 对非目录字段返回 allow；`UserList` 空值安全并限制编辑入口；`MaterialList` 列改 computed；各页按 `write_protected/write_allowed` 控制写入入口。
4. **SDK 权限版本刷新死锁与失败不重试（主要）**：刷新回调内再请求更高版本会互相等待，失败后版本已推进不再重试。→ 重入立即返回由外层循环处理 pending 版本；成功后才推进版本，失败保留 pending 重试；epoch 防止重置后在途回调回写；新增 `check-sdk-permission-version.mjs` 覆盖重入、失败重试、并发与重置。
5. **权限目录跨租户共享（主要）**：全局 permissions 表允许租户管理员修改/删除其他租户自定义权限。→ 迁移 37 增加 `owner_tenant_id`，列表/查找/更新/删除/角色授权均按本租户或系统权限过滤；seed 仅分配系统权限；版本仅提升所属租户；单测覆盖跨租户不可见/不可改/同码冲突。
6. **主体元数据与非法 UUID（次要）**：`/system/data-scope/users/:id` 缺少角色/主组织，非法 UUID 500；大写 UUID 造成 upsert 后 404 且审计缺失。→ 返回 `roles`/`primary_org_id`/`primary_org`；所有主体/规则/策略路径统一 `uuid.Parse` 规范化（大写输入正常，非法 400）；仓库比较改 UUID 列直接比较。
7. **管理页权限耦合与矩阵路由（次要）**：字段策略/数据范围页依赖 `system.role/user/org.read`；矩阵路由/菜单仅认 `system.role.read`。→ 新增 `/system/permission-subjects`（任一字段策略/数据范围读权限可访问），两页改用该接口；矩阵路由/菜单支持 `system.role.read` 或 `system.permission.read`。
8. **body-less 响应状态（次要）**：中间件缓冲后仅写 header 未写 body 的 204 状态被还原为 200。→ 缓冲 Writer 区分 headerSet 并在无 body 时仍写回原状态码，新增单测。
9. **SDK/CORS/OpenAPI/文档（次要）**：CORS 未暴露 `X-Permission-Version`；OpenAPI 空 `org_id` 误标 uuid、删除路径缺 400、缺 `permission-subjects`/`write_protected`/响应头 schema；测试未覆盖支付/成本调整/用户/审计/侧信道/大写 UUID/并发 SDK。→ 上述均已补全并有对应单测/接口测试。

### 6.2 后续复审轮次与最终结论

- **第二轮（复审 `a22ac4d`）**：规格复审 NOT COMPLIANT、质量复审 NOT APPROVED。修复提交 `f36efe8`：迁移回填补 `seller_tax_no`（17 字段）；`/finance/credit-notes`（含 allocation-candidates）映射 `finance.invoice`、贷项单金额 key 与 `finance_credit_note` 审计；主体选项 `/system/permission-subjects`、权限更新保留 `type`、`permissionsAny` 路由重校验；成本报表期间页签字段感知与 `"***"` 展示；支付核销/成本调整新建在金额不可读时的门控；`MasterDataCrud` 禁用/启用仅需模块写权限；用户/角色 UUID 规范化与自角色保护；OpenAPI 400/404 与 `X-Permission-Version` 响应头（142 处保护响应）；真实幂等重放 API 测试。
- **第三轮（复审 `f36efe8`）**：规格复审 SPEC COMPLIANT、质量复审 NOT APPROVED（7 项）。修复提交 `65aa324`：SDK `setPermissionVersion` 对任意版本替换权威处理（含低/相同版本、旧处理器失败后新会话 pending 排空）；前端 `loadMe` epoch 守卫、token 切换重置 store/SDK 状态、SDK 请求 token 变化守卫；调拨/盘点 `"***"` 展示与列门控；贷项单退款 `reference` 复用 `finance.payment.reference` 与真实贷项单/退款/候选/审计 API 测试；贷项单状态中性标签/按钮原因/权限失权关闭对话框与列门控；迁移 37 legacy 转换仅处理 `owner_tenant_id IS NULL`；测试与文档同步。
- **第四轮（复审 `65aa324`）**：规格复审 NOT COMPLIANT（贷项单参考号快速路径旁路、降级后状态标签）、质量复审 NOT APPROVED（同 blocker + 5 项）。修复提交 `abb0808`：`hasRestrictedRead("finance.invoice")` 计入 `finance.payment.reference`（全发票字段 allow 时仍过滤/脱敏退款参考号，含审计；新增真实 API 子测试）；`login()` 清理 refreshPromise、`loadMe` 请求序号/版本单调守卫、数据范围预览/生效范围请求序号与旧数据清理；支付核销/反核销与开票对话框在权限丢失时关闭并阻止提交。
- **第五轮（复审 `abb0808`）**：规格复审 NOT COMPLIANT（SDK 旧会话刷新 await 期间切换会话后仍触发登出/同步旧版本头、SDK 认证 API 破坏性签名）、质量复审 NOT APPROVED（并发同会话 401 不重试、刷新后 stale 401、更高 pending 版本被丢弃、`loadMe` 错误序号、DataScope 旧生效数据、SDK 兼容签名）。修复提交 `ce95098`：新增 `setAuthSession`/session generation 与同会话并发 401 重试、会话切换隔离；`commitPermissionVersion` 单调提交并保留更高 pending；`loadMe` 错误也校验请求序号；恢复 `authApi.logout(refreshToken)` 与 `changePassword({old_password,new_password})`；补充并发 401、旧会话 401、pending 版本、低/同/高版本替换、旧处理器失败/app-like 测试。
- **第六轮（复审 `ce95098`）**：规格复审 NOT COMPLIANT（数据范围预览/生效未应用无主组织/公司祖先回退；发票开票对话框未随金额读取权限丢失关闭）、质量复审 NOT APPROVED（销售/采购单据 API/审计旁路；审批请求/动作/审计旁路；刷新失败未触发登出回调；refreshSession 旧版本回写）。修复提交 `cb8b14c`：限定 key 过滤销售发货/退货/采购退货及相关路径与审计快照；审批 `/approvals/*` 与 `approval_request` 审计按 `document_type` 动态过滤；刷新失败清空会话仍调用 `unauthorizedHandler`；`shouldApplyPermissionSnapshot` 版本单调保护；数据范围预览/生效与 authmw 一致回退；开票要求金额字段 `allow`；补充对应单元/接口/SDK 测试与文档。
- **最终复审（`cb8b14c`）**：规格复审 **SPEC COMPLIANT**（仅 WIP 报告文档待回填，现已回填）；质量复审 **APPROVED**（无遗留 blocker/major/minor；只读复核 `go vet ./...`、`go test ./... -count=1`、`pnpm typecheck:web`、`pnpm test:frontend`、`pnpm test:sdk:permission-version` 与 OpenAPI 1.12.0 解析均通过）。
- **最终结论**：Stage 4E 通过独立规格与代码质量复审，验收项满足，可关闭。

## 7. 已知限制

- 字段目录代码内置（17 个字段及其派生别名覆盖主数据/财务/库存成本与系统用户核心敏感字段），不含可视化字段目录 CRUD；新增资源需代码登记并同步迁移/seed 回填。
- 受保护字段写校验按整资源写路由严格校验全部受保护可写字段，整单替换式创建/更新需要全部字段写权限；尚无字段级 PATCH 语义。
- 销售/采购单据与审批请求采用白名单限定 key/`document_type` 映射；新增类似单据类型或字段别名时需同步登记，否则不会自动过滤。
- 自定义权限 code 仍为全局唯一键（租户仅能查看/修改自己拥有的自定义权限，不能使用其他租户已占用的 code 创建）；系统权限由全局 seed/迁移维护。
- 字段策略/数据范围规则与权限每请求从数据库加载，未加缓存；租户策略行数增长时需观察查询开销。
- 仅对已登记资源的 API 响应过滤；报表/导出（Stage 4F）尚未实现，需后续接入。
- 权限版本递增在业务写入提交后单独执行；若版本更新语句失败会返回错误但原变更已提交（与既有服务无事务编排一致），建议后续将版本递增并入各写入事务。
- 数据范围无主组织/公司祖先回退时保留触发规则来源（如 role），仅改变生效范围；前端不展示额外回退原因字段。
- 迁移 37 Down 在全新空库可回滚；已有 seed/策略数据的库会按设计拒绝回滚，需要先清理策略/规则或归档。
- 前端自动刷新在下次受保护 API 响应到达时触发（无轮询/推送）；服务端权限与数据范围每请求实时生效，前端字段/菜单缓存仅依赖 `/auth/me` 刷新；`check-frontend` 仍为静态完整度检查，无浏览器 E2E；SDK 版本快照守卫通过 `shouldApplyPermissionSnapshot` 单元测试与前端静态断言验证，未运行浏览器级 store 集成测试。
