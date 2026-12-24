# Stage 4B-2A 贷项退款审批 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development or executing-plans.

**Goal:** 匹配审批流的贷项退款先生成待审批退款，不产生资金/GL 副作用；最终通过后执行，拒绝无副作用，执行失败可重试。

**Architecture:** 迁移 32 扩展审批/退款状态与执行字段；审批 HTTP 增加通用 approve/reject/execute 与执行器注册表；finance 拆分 Prepare/Execute/Reject 退款；SDK/OpenAPI/前端同步。

**Design:** `docs/superpowers/specs/2026-12-24-stage-4b2a-refund-approval-design.md`

---

## 1. 文件结构

**Create:**
- `db/migrations/000032_refund_approval.up.sql` / `.down.sql`
- `internal/modules/approval/app/executor.go`（接口/注册表）
- `internal/modules/approval/http/action_handler.go` + tests
- `internal/modules/finance/app/refund_approval_test.go`
- `tests/api/stage4b2a_test.go`
- `scripts/test/stage4b2a-api.ps1`
- `docs/reports/2026-12-24-stage-4b2a-refund-approval.md`

**Modify:**
- `db/migrations/README.md`
- `internal/modules/approval/domain/flow.go`, `request.go`
- `internal/modules/approval/app/flow_service.go`, `request_service.go`
- `internal/modules/approval/infra/postgres/request_repository.go`
- `internal/modules/approval/http/handler.go`
- `internal/modules/finance/domain/credit_note.go`, `errors.go`, `repository.go`
- `internal/modules/finance/app/credit_note_service.go`
- `internal/modules/finance/infra/postgres/credit_note_repository.go`
- `internal/modules/finance/http/handler.go`
- `cmd/api/main.go`
- `packages/sdk/src/{approval,finance}.ts`
- `api/openapi.yaml`
- `apps/web/src/views/finance/CreditNoteListView.vue`
- `apps/web/src/views/system/ApprovalFlowListView.vue`, `PendingApprovalView.vue`
- `scripts/test/check-frontend.mjs`
- `package.json`、README、inventory? no；modules finance/approval README、roadmap

## 2. Task 1：迁移 32 + 审批领域/仓储

- 迁移：approval_flows/requests document_type 加 `credit_note_refund`；approval_requests 加 execution_status/error/executed_at/by；refund status 加 pending_approval/rejected/cancelled；partial unique pending index。
- Approval 常量 `DocumentCreditNoteRefund`；`FlowService` 允许；`Request` 执行字段；RequestRepository 查询/scan 与 `MarkExecution`；`RequestService.MarkExecution`。
- 单测：flow 校验接受新类型；MarkExecution 委托。
- 提交 `feat(stage-4b2a): extend approval model for refund approvals`。

## 3. Task 2：通用审批动作与执行器

- `approval/app/executor.go`：`Executor` 接口、`ExecutorRegistry`（map）。
- `approval/http/action_handler.go`：
  - `POST /approvals/requests/:id/approve`、`/reject`、`/execute` 权限 `system.approval.act`。
  - 校验请求存在/执行器存在；approve/reject 通过引擎；最终执行；成功/失败写执行状态；响应含请求字段及 execution。
  - reject 需要 comment；execute 仅 approved 未 executed。
- `Register` 增加 registry 参数；`cmd/api` 创建 registry，稍后注册 finance executor。
- 单测用 fake executor + fake services 覆盖：无执行器 400、最终成功/失败、非最终不执行、拒绝执行器、execute 重试幂等。
- 提交 `feat(stage-4b2a): add approval executor actions`。

## 4. Task 3：财务退款准备/执行/拒绝

- Domain：状态常量、`ErrRefundApprovalPending`、`ErrRefundNotPending`；仓库接口 `PrepareRefund`、`ExecutePendingRefund`、`SetRefundStatus`。
- Repository：
  - `PrepareRefund` tx 锁贷项、校验、重算预览 base/cash/fx、插入 pending_approval（voucher_code ''）。unique pending -> ErrRefundApprovalPending。
  - `ExecutePendingRefund` tx 锁退款+贷项、revalidate、重算 base/cash/fx、更新退款 posted/voucher_code、更新贷项、PostCreditNoteRefund；幂等/冲突处理。
  - `SetRefundStatus` pending -> rejected/cancelled。
  - 保留旧 `Refund` 或复用。
- Service：
  - `PrepareRefund`：现有校验 + 生成退款编码 + repo；返回 refund+note。
  - `ExecuteRefund`：生成 voucher code + repo.ExecutePendingRefund；返回 posted refund。
  - `ExecuteRefundForApproval(ctx, refundID)`（无 scope，tenant from ctx）；`RejectRefundForApproval`、`CancelRefund`。
- 单测 service/fake；提交 `feat(stage-4b2a): prepare and execute approved refunds`。

## 5. Task 4：Finance HTTP 接入审批 + 装配

- `financehttp.Handler` 加 `approvals *approvalapp.RequestService`；Register 增加参数。
- `refundCreditNote`：
  - Prepare；Start(credit_note_refund)；Start 失败取消 pending；
  - started=false：Execute 立即，失败取消；返回原 creditNoteResponse 200；
  - started=true：202 `RefundPendingResponse`；审计 `finance.credit_note.refund_request`。
- 错误映射：ErrRefundApprovalPending -> 409 REFUND_APPROVAL_PENDING；approval pending 409；其它沿用。
- `cmd/api`：构造 finance registry 适配器（实现 approvalapp.Executor），注册 `credit_note_refund`；调整 `approvalhttp.Register` 调用顺序/参数；finance Register 传 approvals。
- 验证现有 Stage3J/3H/3I 无流程兼容。
- 提交 `feat(stage-4b2a): integrate refund approvals`。

## 6. Task 5：SDK/OpenAPI/前端

- SDK：ApprovalDocumentType 加 `credit_note_refund`；ApprovalRequest 执行字段；`approvalApi.approveRequest/rejectRequest/executeRequest`；`financeApi.creditNotes.refund` 返回 `CreditNote | RefundPendingResponse`。
- OpenAPI 1.7.0：新审批端点、执行字段、文档类型枚举、退款 202/409、refund status enum。
- 前端：
  - 流程页增加“贷项退款”。
  - 待办页：`credit_note_refund` 标签；canApprove 用 `system.approval.act`；批准/拒绝调用通用 API；详情展示执行状态/错误与重试执行。
  - 贷项页：退款返回 pending 时提示并刷新；状态标签支持 pending_approval/rejected/cancelled；详情退款表状态显示。
- check-frontend 断言。
- 验证 typecheck/test/build。
- 提交 `feat(stage-4b2a): add refund approval SDK and UI`。

## 7. Task 6：测试、脚本、文档、干净库、报告

- `TestStage4B2A` 独立库 `mlf_erp_stage4b2a_test`，端口 180...；脚本文档。
- 覆盖设计 §10.2 全部场景（无流程、pending 无副作用、审批执行、拒绝、自批、重复 pending、执行失败重试、无执行器订单、权限、幂等/审计/列表执行字段）。
- 干净库 Stage 3B–4B2A；数据核对。
- README、finance/approval README、roadmap、报告；审核后回填。
- 静态检查；提交/推送。

## 8. 验收清单

- [ ] 匹配流程退款不立即执行；待办可见；最终通过执行一次；拒绝无副作用。
- [ ] 无流程立即退款兼容。
- [ ] 重复 pending 拒绝；执行失败可重试；无重复凭证。
- [ ] 通用审批接口权限/执行器限制；订单端点不变。
- [ ] SDK/OpenAPI/流程页/待办/贷项页同步。
- [ ] Stage 3B–4B2A 干净库通过。
- [ ] 用户审阅。
