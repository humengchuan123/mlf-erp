# Stage 4B-2C 业务操作审批 Implementation Plan

**Goal:** 为销售发货、采购收货、销售/采购退货、总账/成本期间重开接入通用审批：匹配流程先生成 pending 操作意图/审批请求（202，无副作用），审批通过后执行一次原事务；无流程保持原 201/200 行为；拒绝/取消无副作用；执行失败可重试/取消；待审批阻塞同源重复操作。

**Architecture:** 迁移 34 扩展审批文档类型并新增通用 `erp.approval_operation_requests` 意图表；`approval` 模块新增 `OperationIntent` 领域/仓储/`IntentService`/`OperationExecutor`/`MatchFlow` 与事务内意图守卫 `internal/platform/approvalintent`；6 个业务模块（sales/purchase/gl/inventory）提取 prepare、接入 202/阻塞/审批执行（事务内锁定并标记 executed）；SDK/OpenAPI 1.9.0/前端页面同步；专用库/干净库接口测试与文档报告。

---

## 1. 文件

**Create**
- `db/migrations/000034_operation_approval.up.sql` / `.down.sql`
- `internal/platform/approvalintent/guard.go`（maybe test）
- `internal/modules/approval/domain/operation_intent.go`
- `internal/modules/approval/app/intent_service.go`, `operation_executor.go`, `intent_service_test.go`, `operation_executor_test.go`
- `internal/modules/approval/infra/postgres/operation_intent_repository.go`
- 各模块 prepare/approval 相关新文件或改造：`internal/modules/sales/{app,domain,http,infra/postgres}`、`internal/modules/purchase/...`、`internal/modules/gl/...`、`internal/modules/inventory/...`
- `tests/api/stage4b2c_test.go`
- `scripts/test/stage4b2c-api.ps1`
- `docs/reports/2026-12-25-stage-4b2c-operation-approvals.md`

**Modify**
- `db/migrations/README.md`
- `internal/modules/approval/{domain/flow.go,domain/repositories.go,app/flow_service.go,app/request_service.go,README.md}`
- `internal/modules/sales/README.md`、`internal/modules/purchase/README.md`、`internal/modules/gl/README.md`、`internal/modules/inventory/README.md`
- `cmd/api/main.go`（IntentService/OperationExecutor/6 类型注册/新 handler 依赖）
- `internal/platform/idempotency/config.go`（reopen 路径）
- `packages/sdk/src/{approval,sales,purchase,gl,inventory}.ts`
- `api/openapi.yaml`（1.9.0）
- `apps/web/src/views/system/{ApprovalFlowListView,PendingApprovalView}.vue`
- `apps/web/src/views/sales/{OrderListView,ShipmentListView}.vue`
- `apps/web/src/views/purchase/{OrderListView,PurchaseReceiptListView}.vue`
- `apps/web/src/views/finance/PeriodListView.vue`
- `apps/web/src/views/inventory/CostReportView.vue`
- `scripts/test/check-frontend.mjs`
- `package.json` (`test:api:stage4b2c`)
- `README.md`、`docs/superpowers/plans/2026-11-25-audit-follow-up.md`

## 2. Task 1：迁移 34 + 审批基础（commit `feat(stage-4b2c): add operation approval intents`）

- 迁移 34：两个 document_type CHECK 加 6 类型；建 `erp.approval_operation_requests`（设计 §3）；部分唯一 pending 索引；Down guard；README。
- approval domain：`DocumentSalesShipment`、`DocumentPurchaseReceipt`、`DocumentSalesReturn`、`DocumentPurchaseReturn`、`DocumentGLPeriodReopen`、`DocumentCostPeriodReopen`；FlowService 白名单/单测；`OperationIntent`/错误/仓储接口；`IntentService`/`OperationExecutor`/`MatchFlow`；postgres repo + 唯一冲突映射；`internal/platform/approvalintent` 事务守卫；`cmd/api` 注入 IntentService（不注册执行器前先编译）。
- 单测：MatchFlow、IntentService 状态机/唯一冲突、OperationExecutor、ValidateCancel。

## 3. Task 2：业务模块接入（commit 可按模块拆分）
- **sales**：`ShipmentService` prepare/`ShipForApproval`；`OrderRepository.Ship` 意图守卫/标注/阻塞；`ReturnService` PrepareApproval/CreateForApproval；`ReturnRepository` prepare/create 守卫；domain errors `ErrShipmentApprovalPending`/`ErrReturnApprovalPending`；`sales/http/handler.go` 202/legacy/阻塞错误映射/审计，`Register` 接收 IntentService。
- **purchase**：ReceiptService prepare/ReceiveForApproval；Repository.Receive 守卫；ReturnService/Repo Prepare/CreateForApproval 守卫；domain errors；handler 202/legacy/错误/审计。
- **gl**：PeriodService PrepareReopen/ReopenForApproval；PeriodRepository.Reopen 守卫/标注（approvalRequestID 参数）；domain error；handler 202/legacy/审计/理由可选。
- **inventory**：CostPeriodService ReopenForApproval；CostPeriodRepository.Reopen 守卫/标注；domain error；CostPeriodHandler 202/legacy/审计；`RegisterCostPeriod` 接收 approvals/intents。
- **cmd/api**：handler 注册参数更新；为 6 类型注册 `OperationExecutor`（闭包调用各模块 `Execute...ForApproval`），`Idempotency` 新 reopen 路径。
- 模块单测 + 确保既有单元通过 + `go build/vet/test`。

## 4. Task 3：SDK / OpenAPI / 前端（commit `feat(stage-4b2c): add approval SDK and UI`）
- SDK 6 类型、通用 `ApprovalPendingResponse`、5 个返回联合/类型。
- OpenAPI 1.9.0：6 端点 202/409 pending codes/schema；文档类型枚举 5 处；reopen 路径与幂等；generic approval 描述。
- UI：6 页面 pending 处理+提示；ApprovalFlowListView/PendingApprovalView 类型；check-frontend 精确断言（含 package.json script）。
- 验证 `yaml valid`、typecheck、test:frontend、build:web。

## 5. Task 4：接口测试/脚本/文档/干净库/报告
- `tests/api/stage4b2c_test.go`（覆盖设计 §7.2）、`scripts/test/stage4b2c-api.ps1`（DB `mlf_erp_stage4b2c_test`、端口 18102）、package.json。
- 模块 README/approval/README.md、主 README 状态/命令/阶段说明、路线图（4B-2C 完成、4C 剩余/4D 待开始）、迁移 README、报告。
- 运行 gofmt/build/vet/test、专库测试两次、OpenAPI/typecheck/test:frontend/build:web、干净库 `mlf_erp_stage4b2c_clean` Stage 3B–4B2C 全链路 + 数据核对。
- 最终规格/质量审核，修复缺口；更新报告复审结论并推送分支。

## 6. 验收

- [ ] 迁移 34 + 6 doc types + 通用意图表/服务/执行器/事务守卫。
- [ ] 6 端点匹配流程 202 无副作用、无流程原 201/200 兼容、待审批阻塞 409 对应错误。
- [ ] 审批通过执行一次原事务；拒绝/取消无副作用；失败重试/取消；取消预检/并发串行正确。
- [ ] SDK/OpenAPI/前端/check-frontend 同步。
- [ ] 单元、专用库测试两次、干净库全链路与数据核对、静态检查全部通过。
- [ ] 最终规格/质量审核通过，用户审阅。
