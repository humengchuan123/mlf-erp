# Stage 4C-2B 成本差异结转 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development or executing-plans.

**Goal:** 月结关闭时自动结转存货估值与 GL 1405 差异，重开时自动冲回。

**Architecture:** 迁移 31 增加差异字段；GL 新增 `cost_period_variance` 过账；`CostPeriodRepository` 在 close/reopen 事务内生成差异/冲回凭证；API/SDK/UI 展示凭证号与金额。

**Design:** `docs/superpowers/specs/2026-12-02-stage-4c2b-cost-variance-design.md`

---

## 1. 文件

**Create:**
- `db/migrations/000031_cost_period_variance.up.sql` / `.down.sql`
- `internal/modules/gl/infra/postgres/posting_cost_period.go`
- `tests/api/stage4c2b_test.go`
- `scripts/test/stage4c2b-api.ps1`
- `docs/reports/2026-12-02-stage-4c2b-cost-variance.md`

**Modify:**
- `internal/modules/gl/domain/voucher.go`
- `internal/modules/inventory/domain/cost_period.go`
- `internal/modules/inventory/infra/postgres/cost_period_repository.go`
- `internal/modules/inventory/http/cost_period_handler.go`
- `cmd/api/main.go`（repository 注入 CodeGenerator）
- `packages/sdk/src/inventory.ts`
- `api/openapi.yaml`
- `apps/web/src/views/inventory/CostReportView.vue`
- `scripts/test/check-frontend.mjs`
- `package.json`
- `README.md`、`internal/modules/inventory/README.md`、路线图、报告

## 2. Task 1：迁移 + GL 过账

- 迁移 31 加 3 列。
- voucher/source type `cost_period_variance` / `cost_period_variance_reversal`。
- `PostCostPeriodVariance` 正/负/反向凭证；单测。
- 提交 `feat(stage-4c2b): add cost period variance columns and posting`。

## 3. Task 2：仓储 close/reopen 差异结转

- `CostPeriodRepository` 注入 `CodeGenerator`（`NewCostPeriodRepository(db, codes)`）。
- Close：计算差异后，若 abs>0.01 生成 `gl_voucher` 号并 `PostCostPeriodVariance`；记录 variance 字段；清空 reversal。幂等已关闭直接返回。
- Reopen：若 variance 凭证存在且未冲回，生成冲回凭证；记录 reversal；状态 open。
- 详情/列表返回新字段。
- HTTP DTO 增加字段；SDK/OpenAPI。
- 单测：正/负/零差异、重开冲回、幂等。
- 提交 `feat(stage-4c2b): post cost period variance on close/reopen`。

## 4. Task 3：前端 + 测试 + 干净库 + 报告

- CostReportView 显示 variance_amount/voucher/reversal；关闭/重开提示。
- `TestStage4C2B`：
  1. 手工 1405 借 50，关闭 -> variance -50，凭证 1405 贷/6402 借；GL 1405 = closing。
  2. 重开 -> 冲回；GL 恢复。
  3. 再关闭 -> 新差异凭证。
  4. 幂等关闭不新增凭证。
  5. 差异 <=0.01 无凭证。
  6. 权限/404/period closed。
- 脚本 `stage4c2b-api.ps1` DB `mlf_erp_stage4c2b_test` 端口 18100；运行 `TestStage4C|TestStage4C2|TestStage4C2B`。
- 干净库 `mlf_erp_stage4c2b_clean` Stage 3B–4C2B。
- 数据核对：差异凭证平衡、1405=closing、冲回净额 0、重复凭证 0。
- 文档/报告；审核后回填。

## 5. 验收

- [ ] 关闭差异自动结转，凭证平衡。
- [ ] 重开自动冲回；再次关闭重新结转。
- [ ] 幂等关闭不重复。
- [ ] 差异 <=0.01 无凭证。
- [ ] API/SDK/前端/文档。
- [ ] Stage 3B–4C2B 干净库。
- [ ] 用户审阅。
