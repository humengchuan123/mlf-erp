# Stage 4B-2B 收付款反核销审批 Implementation Plan

**Goal:** 匹配流程的反核销先生成待审批意图，审批通过后执行，拒绝无副作用；待审批期间阻止同收付款核销/再次反核销。

**Architecture:** 迁移 33 增 `finance_payment_unallocation_requests` 与审批类型 `payment_unallocate`；复用通用审批执行器；finance 增加 Prepare/Execute/Reject；SDK/OpenAPI/UI 同步。

---

## 1. 文件

**Create**
- `db/migrations/000033_payment_unallocate_approval.up.sql` / `.down.sql`
- `internal/modules/finance/app/unallocate_approval_test.go`
- `tests/api/stage4b2b_test.go`
- `scripts/test/stage4b2b-api.ps1`
- `docs/reports/2026-12-24-stage-4b2b-unallocate-approval.md`

**Modify**
- `db/migrations/README.md`
- `internal/modules/approval/domain/flow.go`（`DocumentPaymentUnallocate`）
- `internal/modules/approval/app/flow_service.go`（允许新类型）
- `internal/modules/finance/domain/{payment_reversal.go,errors.go,repository.go}`
- `internal/modules/finance/app/payment_service.go`
- `internal/modules/finance/infra/postgres/payment_repository.go`
- `internal/modules/finance/http/handler.go`
- `cmd/api/main.go`（注册 executor）
- `packages/sdk/src/{approval,finance}.ts`
- `api/openapi.yaml`
- `apps/web/src/views/system/{ApprovalFlowListView,PendingApprovalView}.vue`
- `apps/web/src/views/finance/PaymentListView.vue`
- `scripts/test/check-frontend.mjs`
- `package.json`、README、finance/approval README、roadmap

## 2. Task 1：迁移 33 + 审批类型

- approval_flows/requests document_type 加 `payment_unallocate`。
- 新表 `finance_payment_unallocation_requests` 字段/约束/索引按设计 §3.2；部分唯一 pending 索引；FK payment。
- Down guard：存在 pending 意图或 `payment_unallocate` 审批/意图时拒绝；删除表、恢复 CHECK。
- approval 常量 `DocumentPaymentUnallocate="payment_unallocate"`；FlowService 校验允许。
- 单测 flow 校验。
- 提交 `feat(stage-4b2b): add payment unallocation approval schema`。

## 3. Task 2：反核销意图与执行

- Domain：`PaymentUnallocationRequest`（ID/TenantID/OrgID/PaymentID/PaymentCode/Currency/RequestedAmount/RequestedBaseAmount/ReversalDate/Reason/InvoiceIDs/Status/CreatedBy/CreatedAt/ExecutedAt/ExecutedBy）；状态常量；错误 `ErrUnallocateApprovalPending`、`ErrUnallocateNotPending`。
- Repository：
  - `CreateUnallocationRequest(ctx, filter, tenantID, paymentID, userID, amount, base, input) (*PaymentUnallocationRequest, error)`：锁 payment（scope），检查 reversal_date、selected invoice allocations; insert pending; unique pending -> ErrUnallocateApprovalPending。
  - 或 service 先 GetDetail 算金额，repo 插入；需保证并发安全（unique index）。
  - `GetUnallocationRequest(ctx, tenantID, id)`（无 scope，审批执行）/`MarkUnallocationStatus(ctx, tenantID, id, status, userID)`（pending -> executed/rejected/cancelled，executed 幂等）。
  - `HasPendingUnallocation(ctx, tx/querier, tenantID, paymentID)` 供 Allocate 阻塞。
  - PaymentRepository.Allocate：锁 payment 后检查 pending 意图，存在返回 ErrUnallocateApprovalPending。
- PaymentService：
  - `PrepareUnallocate(ctx,id,input) (*PaymentUnallocationRequest, *Payment, error)`：现有校验；读取 PaymentDetail 找选中 invoices allocations；计算 amount/base；调用 repo 创建意图；返回意图+payment。
  - `ExecuteUnallocateRequest(ctx, requestID) error`：load intent tenant；executed -> nil；必须 pending；调用 payments.Unallocate with `scope.Filter{DataScope:"all"}` + tenant/user from ctx(input invoiceIDs/reversalDate/reason)；成功后 mark executed。若 Unallocate 返回 ErrAllocationNotFound/ErrPaymentNotAllocated 且当前选中发票无核销行，视为已执行并补记 executed；否则返回错误。
  - `RejectUnallocateRequest`、`CancelUnallocateRequest`。
  - `ExecuteUnallocateForApproval`/`RejectUnallocateForApproval` wrappers。
- 测试 service/repo helpers。
- 提交 `feat(stage-4b2b): prepare and execute unallocation approvals`。

## 4. Task 3：HTTP 接入 + 装配

- finance Handler 已有 approvals；`unallocatePayment` 改为：
  - Prepare -> Start(`payment_unallocate`, documentID=intent.ID, documentCode=payment.Code, amount/base/currency, org)；
  - Start err 取消意图；
  - started=false 立即 Execute -> GetDetail 200（兼容）；
  - started=true 202 `UnallocatePendingResponse{status,payment_id,payment_code,request_id,amount,currency,approval_pending}`；
  - 审计 `finance.payment.unallocate_request`/`finance.payment.unallocate`。
- 错误映射：ErrUnallocateApprovalPending -> 409 `UNALLOCATE_APPROVAL_PENDING`；ErrUnallocateNotPending -> 409 `UNALLOCATE_NOT_PENDING`；approval errors 沿用。
- cmd/api 注册 executor `payment_unallocate`（adapter 调 Execute/Reject）。
- 验证 Stage3K 无流程兼容。
- 提交 `feat(stage-4b2b): integrate unallocation approvals`。

## 5. Task 4：SDK/OpenAPI/前端

- 文档类型 `payment_unallocate`；OpenAPI 1.8.0；`UnallocatePendingResponse`；支付列表/详情 202 处理。
- SDK：approval doc type union；`financeApi.payments.unallocate` 返回 `PaymentDetail | UnallocatePendingResponse`。
- 前端：流程页/待办页类型；待办 `payment_unallocate` 用 `system.approval.act` 调通用审批；待办详情对 `pending` / `approved + failed` 提供“撤回申请/放弃执行”取消入口（必填原因）；收付款页处理 202 提示，反核销状态/记录。
- check-frontend 断言。

## 6. Task 5：测试/脚本/文档/干净库/报告

- `TestStage4B2B` 独立库 `mlf_erp_stage4b2b_test`，端口 18101；覆盖设计 §8.2（含审核补充：202 幂等重放/冲突、取消 pending、取消 `approved/failed`、取消退款、并发 execute/cancel、取消失败重试、取消预检拒绝已执行意图、12 并发取消池压力、订单无执行器通用动作拒绝）。
- 审批通用动作请求级会话锁（独立锁连接/进程内 8 并行）/锁内重读与反核销事务内意图状态复核、退款行锁/取消预检与取消重试路径。
- 干净库 `mlf_erp_stage4b2b_clean`，Stage 3B–4B2B；数据核对。
- README/finance/approval/roadmap/报告。

## 7. 验收

- [ ] 待审批反核销无核销/发票/GL 副作用。
- [ ] 通过执行一次；拒绝无副作用；失败可重试。
- [ ] `pending` 或 `approved + execution_status=failed` 可通过通用 `/cancel` 取消并释放阻塞，无财务副作用；`credit_note_refund` 同步支持；取消失败可重试；并发 `/execute` 与 `/cancel` 只有一个生效。
- [ ] 待审批阻止同收付款核销/再次反核销。
- [ ] 无流程 200 兼容；通用端点/权限/自批/无执行器拒绝正确；202 路径 `Idempotency-Key` 重放/冲突覆盖。
- [ ] SDK/OpenAPI/前端/文档。
- [ ] Stage 3B–4B2B 干净库。
- [ ] 用户审阅。
