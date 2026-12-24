# Stage 4B-2B 报告：收付款反核销审批

> 日期：2026-12-24
> 分支：`stage-4b2b-unallocate-approval`
> 功能 HEAD：`852dee9`（设计/计划 `cf4fda8`；迁移/审批/财务/HTTP `b36ab57`；SDK/OpenAPI/前端 `852dee9`；测试/脚本/文档/报告为本次提交 `test(stage-4b2b): add unallocate approval tests and docs`）
> 设计：`docs/superpowers/specs/2026-12-24-stage-4b2b-unallocate-approval-design.md`
> 计划：`docs/superpowers/plans/2026-12-24-stage-4b2b-unallocate-approval.md`
> 状态：实现、单元测试、专用库接口测试、脚本、文档、干净库回归与数据核对完成；审核 **待审阅**，待用户审阅。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 33：`approval_flows.document_type` / `approval_requests.document_type` 增加 `payment_unallocate`；新增 `erp.finance_payment_unallocation_requests` 反核销意图表及同一收付款最多一个 `pending_approval` 意图的部分唯一索引。
- 匹配 `payment_unallocate` 流程时，`POST /api/v1/finance/payments/:id/unallocate` 先创建 `pending_approval` 意图和审批请求，不删除核销行、不恢复收付款/发票余额、不生成汇兑反核销凭证；返回 202 待审批响应。
- 无匹配流程时保持原有立即反核销行为，返回 200 收付款详情（含 `allocations`/`reversals`）。
- 待审批期间同一收付款重复反核销和对该收付款新增核销均返回 409 `UNALLOCATE_APPROVAL_PENDING`；拒绝/取消后解除阻塞。
- 复用通用审批动作 `POST /api/v1/approvals/requests/:id/approve|reject|execute` 与执行器注册表；`cmd/api` 为 `payment_unallocate` 注册执行器。
- 最终通过执行反核销事务：删除选中发票核销行、恢复收付款与发票余额/状态、按需生成 `fx_settlement_reversal` 凭证，并标记意图 `executed`、记录 `executed_at/by`；重复执行幂等。
- 拒绝仅标记意图 `rejected`，不修改核销/发票/GL；拒绝后可重新申请或继续核销。
- 执行失败（如 GL 期间关闭）：整体回滚，意图保持 `pending_approval` 并继续阻塞，审批请求保持 `approved` 且 `execution_status=failed`、记录 `execution_error`，响应 200；修复后 `/execute` 重试一次且不重复反核销/凭证。
- 并发重复申请由部分唯一索引收敛为一个 202 + 一个 409；并发审批由请求行锁收敛为一个 200 + 一个 409，仅执行一次。
- 权限、禁止自批、请求列表/详情/待办执行字段与审计日志；SDK、OpenAPI 1.8.0、前端流程页/待办页/收付款页与 `check-frontend` 断言同步（前序提交完成）。
- 本次 Task 5 提交新增 `tests/api/stage4b2b_test.go`、`scripts/test/stage4b2b-api.ps1`、`package.json` 脚本 `test:api:stage4b2b`、README/approval/finance 文档、路线图状态和本报告；**不修改生产代码、SDK、OpenAPI 或前端**。

### 1.2 非目标（Stage 4B-2C）

- 销售发货、采购收货、销售/采购退货、期间重开审批。
- 反核销的撤销/反向恢复；部分核销行反核销（沿用按发票整行）。
- 申请人撤回、委托、并行/会签、通知、流程版本历史。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计/计划 | `cf4fda8` |
| 迁移 33、审批类型/流程校验、财务意图/执行/阻塞、HTTP 接入、执行器注册、单元测试 | `b36ab57` |
| SDK/OpenAPI 1.8.0/前端流程页/待办页/收付款页/check-frontend | `852dee9` |
| 接口测试、脚本、文档、路线图、报告 | 本次提交 `test(stage-4b2b): add unallocate approval tests and docs` |

## 2. 数据模型与迁移 33

- `approval_flows.document_type`、`approval_requests.document_type` CHECK 允许 `sales_order`、`purchase_order`、`credit_note_refund`、`payment_unallocate`。
- 新表 `erp.finance_payment_unallocation_requests`：
  - `id` 主键；`tenant_id`、`org_id`、`payment_id`、`payment_code`、`currency`、`requested_amount`、`requested_base_amount`、`reversal_date`、`reason`、`invoice_ids uuid[]`、`status`、`created_by`、`created_at`、`executed_at`、`executed_by`。
  - 状态 `pending_approval`/`executed`/`rejected`/`cancelled`；`reason` 非空；金额非负；发票 ID 数组非空。
  - `UNIQUE (tenant_id, id)`；FK `(tenant_id, payment_id)` 引用 `erp.finance_payments`。
  - 部分唯一索引 `finance_payment_unallocation_requests_pending_idx (tenant_id, payment_id) WHERE status='pending_approval'`，同一收付款最多一个待审批意图。
- 迁移 Down 在存在待审批意图或 `payment_unallocate` 审批历史时拒绝回滚，并恢复旧 CHECK。

## 3. 流程、接口与事务

### 3.1 反核销申请

`POST /api/v1/finance/payments/:id/unallocate`（权限 `finance.payment.reverse`，受 Stage 4A `Idempotency-Key` 保护）：

1. 校验收付款/发票 UUID、原因非空、至少一张发票、请求内发票不重复、反核销日期不早于收付款日期。
2. `PrepareUnallocate`：按数据范围读取收付款详情，按选中发票核算 `requested_amount/requested_base_amount`；随后在收付款行锁下校验币种/类型/往来单位/核销行存在并插入 `pending_approval` 意图；同一收付款已有 pending 意图时由部分唯一索引映射为 409 `UNALLOCATE_APPROVAL_PENDING`。
3. 创建审批请求：`document_type=payment_unallocate`、`document_id=意图 ID`、`document_code=收付款编号`，金额/本位币金额/币种/组织来自意图与收付款。
4. 无匹配流程：同一请求内执行该意图，返回 200 收付款详情并记审计 `finance.payment.unallocate`；执行失败取消 pending 意图并返回原错误。
5. 匹配流程：返回 202：

```json
{
  "status": "pending_approval",
  "payment_id": "...",
  "payment_code": "...",
  "request_id": "...",
  "amount": "100.0000",
  "currency": "CNY",
  "approval_pending": true
}
```

其中 `request_id` 是 finance 意图 ID（即审批请求 `document_id`），不是审批请求 ID；审批请求 ID 从 `/approvals/pending` 或 `/approvals/requests?document_type=payment_unallocate&document_id=<意图ID>` 获取。申请成功记审计 `finance.payment.unallocate_request`；创建审批请求失败时取消意图。

6. 待审批期间：
   - 同一收付款再次申请反核销：409 `UNALLOCATE_APPROVAL_PENDING`。
   - 对同一收付款 `Allocate`：409 `UNALLOCATE_APPROVAL_PENDING`。
   - 拒绝/取消后解除阻塞，可重新申请或继续核销。

### 3.2 通用审批动作与执行器

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/approvals/requests/:id/approve` | `system.approval.act` | body `{comment?}`；非最后一步保持 pending；最终通过调用 `ExecuteApproved` |
| POST | `/api/v1/approvals/requests/:id/reject` | `system.approval.act` | body `{comment}` 必填；拒绝并调用 `ExecuteRejected` |
| POST | `/api/v1/approvals/requests/:id/execute` | `system.approval.act` | 仅 `approved` 且未执行时重试 `ExecuteApproved`；已执行幂等返回当前请求 |

- 执行器注册表新增 `payment_unallocate` 执行器：`ExecuteApproved -> ExecuteUnallocateForApproval`、`ExecuteRejected -> RejectUnallocateForApproval`；订单类型仍不注册执行器，调用通用端点返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`，退款类型行为不变。
- 最终通过成功：请求 `approved` + `execution_status=executed`，记录 `executed_at/by`（执行人为审批人），`execution_error=""`。
- 执行失败：请求保持 `approved` + `execution_status=failed`、`execution_error` 记录错误，不写 `executed_at/by`，响应仍 200。
- 拒绝成功：请求 `rejected` + `execution_status=executed`，记录 `executed_at/by`；拒绝原因为空 400 `REASON_REQUIRED`。
- 审批引擎自批/步骤审批人/角色成员/超级管理员兜底不变；自批校验先于步骤审批人校验。

### 3.3 执行、拒绝、重试与并发

- `ExecuteUnallocateRequest`：读取意图；已 `executed` 直接返回 nil；仅 `pending_approval` 可执行，其他状态 409 `UNALLOCATE_NOT_PENDING`。以审批授权范围（`scope.Filter{DataScope:"all"}` + tenant）调用现有 `PaymentRepository.Unallocate`，沿用收付款/发票/核销行锁、余额更新、反核销记录与 FX `fx_settlement_reversal` 凭证逻辑；成功后 `MarkUnallocationStatus(executed)` 写 `executed_at/by`。
- 防御性恢复：若选中的发票已无核销行且反核销报告 `ALLOCATION_NOT_FOUND`/`PAYMENT_NOT_ALLOCATED`，识别为已执行并补记 `executed`，避免重复执行。
- 执行失败（如 GL 期间关闭）由 `Unallocate` 事务整体回滚：核销行、收付款/发票余额、凭证不变；意图保持 `pending_approval` 并继续阻塞；审批请求记录 `execution_status=failed`/`execution_error`，修复后 `/execute` 重试一次。
- `RejectUnallocateRequest`/`CancelUnallocateRequest`：仅 `pending_approval` -> `rejected`/`cancelled`，不修改收付款、发票、核销或 GL；非 pending 返回 409 `UNALLOCATE_NOT_PENDING`。
- 并发：同一收付款并发申请由部分唯一索引保证仅一个 pending 意图；并发审批由审批请求行锁保证仅一次执行，反核销行只写入一次、凭证不重复。

### 3.4 权限、SDK、OpenAPI、前端

- 权限：反核销申请 `finance.payment.reverse`；通用审批动作 `system.approval.act`；审批流程/待办/历史读取 `system.approval.read`，流程配置 `system.approval.write`。
- SDK `approvalApi` 文档类型/执行字段同步；`financeApi.payments.unallocate` 返回 `PaymentDetail | UnallocatePendingResponse`。
- OpenAPI 1.8.0 增加 `payment_unallocate` 枚举、202 待审批响应及 409 `UNALLOCATE_APPROVAL_PENDING`/`UNALLOCATE_NOT_PENDING`。
- 前端流程配置/待办页支持“收付款反核销”及通用动作/执行失败重试；收付款页处理 202 待审批提示“已提交反核销审批，审批通过后执行”并刷新列表/详情；`check-frontend` 断言同步。

## 4. 测试结果

### 4.1 单元测试

- `go test ./... -count=1` 全部通过（包含 approval 与 finance 的既有及本阶段单元测试，如 `internal/modules/approval/app`、`domain`、`http`、`infra/postgres` 与 `internal/modules/finance/app`、`domain`、`infra/postgres`）。

### 4.2 专用库接口测试

命令：`pnpm test:api:stage4b2b`（专用库 `mlf_erp_stage4b2b_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18101，运行 `TestStage4B2B`）。连续两次通过：

| 运行 | TestStage4B2B | 包耗时 | 结果 |
|---|---|---|---|
| 第一次 | 3.92s | 5.051s | PASS |
| 第二次 | 4.37s | 4.461s | PASS |

`TestStage4B2B` 共 10 个顶层子测试，全部通过：

1. `no flow unallocate is immediate`：无匹配流程时反核销立即返回 200 收付款详情（`allocated_amount=0.0000`、`status=unallocated`、核销行删除、反核销记录 1 条、发票 `paid_amount=0.0000`/`open`、发票反核销记录 1 条）；无审批请求/待办，凭证总数不变。
2. `flow creates pending unallocate without side effects`：admin 审批步骤流程下 demo_admin 申请返回 202，校验 `status/payment_id/payment_code/request_id/amount/currency/approval_pending`；收付款/发票/GL 不变、无反核销记录；待办包含 `payment_unallocate`；请求详情 `document_type=payment_unallocate`、金额/本位币 100.0000、`execution_status=none`、无动作。
3. `approve executes unallocate`：demo_admin 自批 403 `SELF_APPROVAL` 且无副作用；admin 通用 approve 返回 200 `approved/executed`、`executed_by/executed_at` 记录、核销行删除、收付款 `unallocated`、发票 `open`、唯一反核销记录（`created_by=admin`）；待办消失；重复 `/execute` 幂等不新增反核销。
4. `reject leaves allocation intact`：空拒绝意见 400 `REASON_REQUIRED`；admin 拒绝返回 200 `rejected/executed`，收付款/发票仍全额核销、无 GL 变化、待办消失；拒绝后再 approve 409 `INVALID_STATUS`；同一收付款可重新发起 pending 反核销并可再次拒绝。
5. `pending blocks allocation and duplicate unallocate`：收付款 200 已核销 100 到发票 A 后申请反核销 A；再次反核销 A 409 `UNALLOCATE_APPROVAL_PENDING`；对发票 B 新增核销 100 同样 409 `UNALLOCATE_APPROVAL_PENDING`，收付款/发票 B 无变化；拒绝后新增核销成功，收付款 `allocated_amount=200.0000`/`allocated`、发票 B `paid`。
6. `self approval blocked`：仅 demo_admin 用户步骤的流程在申请阶段返回 409 `APPROVAL_NO_APPROVER` 且无 pending 请求/副作用；高优先级两步流程（admin 步骤 1 + demo_admin 步骤 2）申请成功并记录步骤 2 `skip`，demo_admin 通用 approve 返回 403 `SELF_APPROVAL`，admin 拒绝清理后核销/凭证不变。
7. `concurrent duplicate requests and approvals`：两个 goroutine 并发申请反核销，结果恰好一个 202 pending + 一个 409 `UNALLOCATE_APPROVAL_PENDING`；仅一个审批请求与一个对应待办项；从待办取请求 ID 后两个 goroutine 并发审批，结果恰好一个 200 `approved/executed` + 一个 409；收付款仅反核销一次、唯一反核销记录、发票恢复 `open`、待办消失。
8. `execution failure can be retried`：USD 100 发票（汇率 7.2，本位币 720）与 USD 100 收款（汇率 7.3，本位币 730）核销生成 `fx_settlement` 凭证（借 1122 10 / 贷 660302 10）；pending 反核销请求 `base_amount=730.0000`。关闭当前 GL 期间后 admin approve 返回 200 `approved/failed`、`execution_error` 含期间关闭信息、无 `executed_at/by`；收付款/发票/原结算凭证不变、无 `fx_settlement_reversal` 凭证；意图仍 pending 且再次申请返回 409 `UNALLOCATE_APPROVAL_PENDING`。重开期间后 `/execute` 返回 200 `approved/executed`、生成唯一 `fx_settlement_reversal` 凭证（借 660301 10 / 贷 1122 10，与原凭证反向、来源 ID 一致、备注“汇兑结算反核销”）、收付款 `unallocated`、发票 `open`、唯一反核销记录含 1 个 FX 凭证号；再次 `/execute` 幂等、`executed_at` 不变、凭证/反核销不重复。
9. `permissions and contract`：demo_dept 反核销、审批流程列表、待办、请求列表/详情及通用 approve/reject/execute 均 403 `FORBIDDEN` 且无副作用；admin 流程列表含 `payment_unallocate` 流程；请求详情/列表包含执行字段与 `steps/actions` 数组，approved/rejected 过滤与按 `document_id` 查询正确；审计日志包含 `finance.payment.unallocate`、`finance.payment.unallocate_request`、`approval.request.approve`、`approval.request.reject`、`approval.request.execute`。
10. `cleanup`：所有创建的 `payment_unallocate` 流程停用且 `active=false`；无 pending `payment_unallocate` 待办/审批请求；当前期间恢复 `open`。

### 4.3 干净库 Stage 3B–4B2B

数据库：`mlf_erp_stage4b2b_clean`；迁移 33 + seed + demo；独立 API 端口 18098：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，包耗时 `59.440s`，18 个顶层测试全部通过：

- Stage3B（2.41s）、Stage3BAnonymous（0.00s）、Stage3C（1.12s）、Stage3D（4.01s）、Stage3E（0.68s）、Stage3F（1.68s）、Stage3G（0.87s）、Stage3H（2.29s）、Stage3I（3.61s）、Stage3J（13.65s）、Stage3K（7.64s）
- Stage4A（1.72s）、Stage4B2A（5.90s）、Stage4B2B（3.83s）、Stage4B（3.11s）、Stage4C2（2.10s）、Stage4C2B（0.79s）、Stage4C（3.94s）

### 4.4 数据核对

以下为干净库全链路测试结束后的数据库查询结果：

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 33，`dirty = false` |
| 反核销意图状态分布 | `executed` 26、`rejected` 4、`cancelled` 3、`pending_approval` 0（合计 33） |
| 同一收付款重复 `pending_approval` | 0 |
| 遗留 pending 意图 | 0 |
| `executed` 意图缺少 `executed_at/executed_by` | 0 |
| 意图字段违反（金额/编码/原因） | 0 |
| 收付款核销不变量（已核销=核销行合计、状态/余额边界）违反 | 0 |
| 发票核销不变量（已付=核销行合计、状态/金额边界）违反 | 0 |
| `executed` 意图缺少对应发票反核销记录 | 0 |
| 反核销记录总数 / 缺失字段或金额非法 | 27 / 0 |
| 孤儿反核销记录（收付款/发票缺失） | 0 |
| 同一 `allocation_id` 重复反核销记录 | 0 |
| 反核销记录仍关联有效核销行（应为 0） | 0 |
| 重复 GL 来源 `(tenant_id, source_type, source_id)` | 0 |
| FX 凭证数量（`fx_settlement` / `fx_settlement_reversal`） | 12 / 8 |
| `approval_requests`（`payment_unallocate`） | `approved/executed` 3、`rejected/executed` 4；`failed` 0、`pending` 0 |
| 审批请求执行元数据缺失或 `executed` 却带错误 | 0 / 0 |
| `payment_unallocate` 审批请求与意图/收付款字段不一致 | 0 |
| 审批请求状态与意图状态对应 | `approved -> executed` 3、`rejected -> rejected` 4 |
| 审计日志 | `finance.payment.unallocate` 23、`finance.payment.unallocate_request` 7、`approval.request.approve` 11、`approval.request.reject` 9、`approval.request.execute` 2 |
| 负库存余额 | 0 |
| 负发票/负收付款金额 | 0 / 0 |
| GL 期间（2026 年 1–12 月） | 全部 `open`（当前 2026-12 为 `open`） |

说明：

- 3 条 `cancelled` 意图由“无流程但期间关闭导致立即执行失败后取消”产生：Stage 3K 的 2 个关闭期间回滚用例 + Stage 4B-2B 仅申请人步骤流程在申请阶段返回 `APPROVAL_NO_APPROVER` 的 1 个用例。
- 4 条 `rejected` 意图对应 Stage 4B-2B 的拒绝、重新申请后拒绝、阻塞解除拒绝和自发两步流程清理拒绝；均无对应反核销记录。
- 3 条 `approved/executed` 审批请求对应 Stage 4B-2B 的通过执行、并发生效审批和失败重试成功；均带 `executed_at/by` 且无执行错误。
- 3 张 `total_amount=0` 的历史零金额发票状态为 `paid`（零金额结清），修正状态判定后发票不变量违反为 0。
- 干净库全链路测试包含 Stage 3K 的 2 个关闭期间回滚用例与 Stage 4B-2B 的关闭期间执行失败重试用例，最终期间均为 `open`。

## 5. 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go test ./... -count=1` | 全部通过 |
| `go vet ./...` | 通过 |
| `go vet -tags=integration ./tests/api` | 通过 |
| `go test -tags=integration ./tests/api -run '^$'` | 编译通过 |
| `npx -y yaml@2 valid api/openapi.yaml` | 通过 |
| `pnpm typecheck:web` | 通过 |
| `pnpm test:frontend` | `Frontend completeness check passed.` |
| `pnpm build:web` | 通过（仅既有 chunk-size 警告） |
| `git diff --check` | 无空白错误 |

## 6. 审核状态与重点关注

- **审核状态：待审阅（未执行规格/质量审核结论）。** 本任务仅新增测试、脚本、文档与报告，未修改生产代码、SDK、OpenAPI 或前端。
- 建议审阅重点关注：
  - 202 待审批响应中的 `request_id` 是 finance 意图 ID（审批请求 `document_id`），不是审批请求 ID；测试按此从待办/请求列表取审批请求 ID，并在 README/报告中说明。
  - 禁止自批：仅申请人用户步骤的流程在申请阶段按既有 `ResolveApprovalSteps` 返回 409 `APPROVAL_NO_APPROVER` 并取消意图；两步混合流程覆盖跳过申请人步骤及通用 approve 返回 403 `SELF_APPROVAL`。
  - 执行失败后的恢复路径：审批请求保持 `approved` + `failed`，意图保持 `pending_approval` 并继续阻塞；当前实现通过修复原因后调用 `/execute` 重试恢复。通用 `/reject` 对已 `approved` 的请求返回 409 `INVALID_STATUS`，即执行失败后没有单独的“拒绝意图”端点（设计 §5.1 “可重试或拒绝”中的拒绝路径未单独暴露）；如需支持失败后拒绝释放阻塞，需后续评估补充。
  - 同一收付款待审批期间阻塞新增核销：这是设计中的一致性保障，但会影响并行核销/反核销操作，拒绝/通过执行后解除。
  - FX 反核销在关闭期间执行失败时由 `Unallocate` 事务整体回滚，重开期间后重试只生成一张 `fx_settlement_reversal` 凭证，原 `fx_settlement` 凭证保留。
  - 并发申请依赖数据库部分唯一索引；同一进程内另有收付款互斥锁，跨进程仍由唯一索引与行锁兜底。

## 7. 已知限制

- 仅覆盖 `payment_unallocate`；销售发货、采购收货、销售/采购退货、期间重开审批留到 4B-2C。
- 反核销仅支持按发票整行，不支持部分金额；不支持反核销撤销/反向恢复，已反核销只能重新核销。
- 审批通过后的反核销执行是独立事务：期间关闭等执行失败会使审批已通过但执行 `failed`，需修复后 `/execute` 重试；执行失败后意图保持 pending 并继续阻塞。
- 待审批期间阻塞该收付款新增核销，可能影响并行操作；拒绝/通过执行后恢复。
- 仅单级顺序通用审批动作；无申请人撤回、委托、并行/会签、通知、流程版本历史。
- 审批请求列表 N+1 加载步骤/动作等既有性能限制未处理。
- 专用接口测试库为单租户；跨租户/复杂组织数据范围沿用既有测试与断言覆盖。
- 干净库全链路回归依赖本地 Docker PostgreSQL，本次约 59 秒。

## 8. 验收清单

- [x] 匹配流程反核销先生成 pending 意图/审批请求，不产生核销/发票/GL 副作用，202 响应与待办可见。
- [x] 无流程保持 200 立即反核销兼容行为。
- [x] 最终通过执行一次反核销（含 FX 反核销凭证）；拒绝无副作用；重复执行幂等。
- [x] 执行失败记录错误并可 `/execute` 重试，仅反核销/凭证一次。
- [x] 待审批期间阻止同收付款新增核销和再次反核销（409 `UNALLOCATE_APPROVAL_PENDING`），拒绝后恢复。
- [x] 并发重复申请与并发审批均仅成功一次。
- [x] 权限、自批/非审批人、审计、请求列表/详情执行字段覆盖。
- [x] README、approval/finance 模块 README、路线图（4B-2B 完成、4B-2C 待开始）、OpenAPI/前端同步（前序提交完成）。
- [x] 专用库接口测试与 Stage 3B–4B2B 干净库全链路通过，数据核对通过。
- [x] 静态检查全部通过。
- [ ] 最终规格审核（待审阅）。
- [ ] 最终质量审核（待审阅）。
- [ ] 用户审阅。
