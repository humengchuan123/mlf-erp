# Stage 4C-2B 成本差异结转与期间重开设计

> 日期：2026-12-02
> 分支：`stage-4c2b-cost-variance`
> 范围：4C-2B（月结存货-GL 差异自动结转、重开自动冲回、期间重算）
> 关联：`docs/superpowers/specs/2026-12-02-stage-4c2-cost-period-close-design.md`

---

## 1. 目标

在 4C-2A 月结快照基础上补齐成本差异结转：

- 关闭成本期间时，若存货估值与 GL 1405 差额超过 0.01，自动生成平衡凭证：借/贷库存 1405，贷/借存货成本调整 6402。
- 差异凭证与期间绑定，记录金额和凭证号；关闭幂等不重复生成。
- 重开期间时，自动生成反向差异凭证，冲回原结转；状态回 open。
- 再次关闭时重新计算差额并生成新的差异凭证；保留最近一次差异/冲回凭证号。
- COGS 差异继续作为报表值（不做自动调整）。
- API/SDK/前端/测试/文档完整。

## 2. 非目标

- COGS 历史重算/改写发货成本。
- 历史 `now()` 流水的日期回填。
- 成本期间快照版本历史。
- 自动调整应付/应收/税务。
- 成本中心/标准成本/差异分析。

## 3. 数据模型（迁移 31）

在 `erp.inventory_cost_periods` 增加：

| 字段 | 类型 | 说明 |
|---|---|---|
| `variance_amount` | numeric(19,4) NOT NULL DEFAULT 0 | 最近一次结转的差异金额（`closing - gl`） |
| `variance_voucher_code` | text NOT NULL DEFAULT '' | 最近一次差异凭证号 |
| `reversal_voucher_code` | text NOT NULL DEFAULT '' | 最近一次重开冲回凭证号 |

Down：删除三列（无需 guard；历史凭证保留）。

## 4. GL 过账

新增 `internal/modules/gl/infra/postgres/posting_cost_period.go`：

```go
type CostPeriodVariancePosting struct {
    TenantID, OrgID, VoucherCode, SourceID, SourceCode, CreatedBy string
    VoucherDate time.Time
    Amount decimal.Decimal
    Reversal bool
}
func PostCostPeriodVariance(ctx, tx, input) error
```

- `Amount = closing_value - gl_inventory_value`。
- 正：借 `inventory`、贷 `cost_adjustment`；负：借 `cost_adjustment`、贷 `inventory`。
- `Reversal=true` 时反向；凭证/来源类型：
  - `cost_period_variance`
  - `cost_period_variance_reversal`
- SourceID 使用新 UUID（同一期间可多次关闭/重开），SourceCode `CP-YYYY-MM` / `CP-YYYY-MM-R`；Memo 含期间。
- 金额 0 不生成。

## 5. 关闭/重开语义

### 5.1 关闭

在 4C-2A 计算完 `closing_value/gl_inventory_value/inventory_difference` 后：

1. 若已 `closed`：直接返回现有快照（幂等），不生成凭证。
2. 若 `abs(inventory_difference) > 0.01`：
   - 通过 `CodeGenerator.Next(tenant,"gl_voucher")` 生成凭证号。
   - 调用 `PostCostPeriodVariance`（Amount=inventory_difference）。
   - 记录 `variance_amount`、`variance_voucher_code`；清空 `reversal_voucher_code`。
3. 否则 `variance_amount=0`、`variance_voucher_code=''`、清空 `reversal_voucher_code`。
4. 状态 closed。

GL 期间必须未关闭；差异凭证日期为期间月末。

### 5.2 重开

1. `SELECT ... FOR UPDATE`；必须 closed；原因必填。
2. 若 `variance_voucher_code != ''` 且 `reversal_voucher_code == ''`：
   - 生成 `gl_voucher` 编号。
   - `PostCostPeriodVariance` Reversal=true，Amount=variance_amount。
   - 记录 `reversal_voucher_code`。
3. 状态 open，记录 reopened_at/by/reason；保留快照和差异字段。
4. 若已重开（open）：409 `CONFLICT`（不重复冲回）。

### 5.3 再次关闭

- 重开后 GL 已冲回，快照保留；关闭时重新计算 `gl_inventory_value` 和差异，生成新差异凭证。
- `variance_voucher_code` 更新，`reversal_voucher_code` 清空。

## 6. API/SDK/前端

- `CostPeriod` 增加 `variance_amount`、`variance_voucher_code`、`reversal_voucher_code`。
- 关闭/详情/重开响应返回新字段；列表同样。
- 前端“月结成本”页签：
  - 表格/详情显示差异金额、差异凭证号、冲回凭证号。
  - 关闭成功提示是否生成差异凭证；重开提示冲回。
  - 差异说明：正数表示库存估值高于 GL，结转会借库存/贷 6402。
- OpenAPI 1.5.1（或 1.6.0）。

## 7. 测试

- 单测：正/负/零差异凭证行方向、金额、来源类型；重开反向。
- 接口 `TestStage4C2B`：
  1. 手工 GL 仅 1405 差额（借方 50），关闭期间 -> `variance_amount=-50`，凭证 1405 贷 50/6402 借 50；GL 1405 与 closing 一致；期间/对账平衡。
  2. 重开 -> 冲回凭证 1405 借 50/6402 贷 50；GL 恢复；`reversal_voucher_code` 记录。
  3. 再次关闭 -> 新差异凭证，`reversal_voucher_code=''`。
  4. 关闭幂等 -> 不新增凭证/行。
  5. 差异 <= 0.01 -> 不生成凭证。
  6. 权限/期间关闭/404/非法请求。
- 干净库 Stage 3B–4C2B；数据核对：差异凭证借贷平衡、期间结转后 GL 1405=closing、重复凭证 0、重开冲回净额 0。

## 8. 验收

- [ ] 关闭时差异自动结转，凭证平衡且与期间绑定。
- [ ] 重开自动冲回；再次关闭重新结转。
- [ ] 幂等关闭不重复凭证。
- [ ] 差异 <= 0.01 不生成凭证。
- [ ] API/SDK/前端/文档完整。
- [ ] Stage 3B–4C2B 干净库通过。
- [ ] 用户审阅。

## 9. 已知限制

- COGS 差异仍只报告，不自动调整。
- 差异结转后若期间重开并反写，快照/凭证以再次关闭为准。
- 历史 `now()` 流水日期不修复。
- GL 库存科目组织级；差异凭证为租户级汇总。
