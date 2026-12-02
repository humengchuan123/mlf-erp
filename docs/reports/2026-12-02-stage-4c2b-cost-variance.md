# Stage 4C-2B 报告：成本差异结转与期间重开

> 日期：2026-12-02
> 分支：`stage-4c2b-cost-variance`
> 功能/测试 HEAD：`767cf38`（报告与最终审核提交前）
> 设计：`docs/superpowers/specs/2026-12-02-stage-4c2b-cost-variance-design.md`
> 计划：`docs/superpowers/plans/2026-12-02-stage-4c2b-cost-variance.md`
> 状态：测试、脚本、文档和干净库回归完成；专用库 `TestStage4C2B` 7/7、干净库 Stage 3B–4C2B 全链路通过；最终规格审核 **SPEC COMPLIANT**、质量审核 **APPROVED**。

---

## 1. 完成范围

### 1.1 本期范围

- 迁移 31：成本期间增加 `variance_amount`、`variance_voucher_code`、`reversal_voucher_code`。
- 关闭成本期间时自动结转存货估值与 GL 1405 差异；差异超过 0.01 才生成凭证。
- 差异凭证与期间绑定，记录金额和凭证号；关闭幂等，不重复生成。
- 重开期间自动生成反向差异凭证冲回，记录冲回凭证号，状态恢复 `open`。
- 再次关闭重新计算差异并生成新的差异凭证，清空冲回凭证号。
- API、SDK、OpenAPI、前端展示差异金额、差异凭证号和冲回凭证号。
- 新增 `TestStage4C2B`，覆盖负/正差异方向、重开冲回、再次关闭、幂等、零差异、权限和错误请求。
- 更新根 README、inventory 模块 README、路线图和本报告。

### 1.2 非目标

- COGS 历史重算、改写发货行成本。
- 历史成本修复工具、批量重算。
- 期间快照版本历史；多次关闭/重开只保留凭证历史，期间只记录最近一次差异/冲回凭证号。
- 成本中心、标准成本、差异分析、分步成本。
- 调拨、盘点、预留、批次/序列号（Stage 4D）。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计/计划 | `eb3da8d` |
| 迁移 31、GL 差异过账 | `5ee8545` |
| 仓储 close/reopen、API/SDK/OpenAPI/前端 | `fe3fee3` |
| 接口测试、脚本、文档、干净库、报告 | 本次提交 |

本次提交只修改测试、脚本和文档，不改动生产代码、SDK、OpenAPI 或前端。

## 2. 数据模型与迁移 31

`erp.inventory_cost_periods` 新增：

| 字段 | 类型 | 说明 |
|---|---|---|
| `variance_amount` | `numeric(19,4) NOT NULL DEFAULT 0` | 最近一次结转的差异金额（`closing_value - gl_inventory_value`） |
| `variance_voucher_code` | `text NOT NULL DEFAULT ''` | 最近一次差异凭证号 |
| `reversal_voucher_code` | `text NOT NULL DEFAULT ''` | 最近一次重开冲回凭证号 |

- Down 删除三列；历史差异/冲回凭证保留。
- 期间表头仍为租户级；`UNIQUE (tenant_id, year, month)` 保证同一期间只有一行。

## 3. GL 过账

新增 `PostCostPeriodVariance`：

- 金额 `Amount = closing_value - gl_inventory_value`（即期间 `inventory_difference`）。
- 金额为正：借 `inventory` 1405、贷 `cost_adjustment` 6402。
- 金额为负：借 `cost_adjustment` 6402、贷 `inventory` 1405。
- `Reversal=true` 时整体反向。
- 凭证类型/来源：
  - 结转：`cost_period_variance`，来源单号 `CP-YYYY-MM`。
  - 冲回：`cost_period_variance_reversal`，来源单号 `CP-YYYY-MM-R`。
- 每次关闭/重开使用新 UUID 作为 `source_id`；凭证日期为期间月末；金额 0 不生成凭证。

## 4. 关闭、重开与幂等

### 4.1 关闭

1. 校验 year/month 合法且不晚于当前 UTC 月份。
2. 插入或锁定期间行；已 `closed` 直接返回现有快照，不重建明细、不生成凭证。
3. 校验 GL 期间未关闭。
4. 按库存流水重建期间快照，计算 `closing_value`、`gl_inventory_value`、`inventory_difference`、`cogs_difference`。
5. `abs(inventory_difference) > 0.01` 时生成差异凭证，记录 `variance_amount`/`variance_voucher_code`，清空 `reversal_voucher_code`；否则三项归零/清空。
6. 置 `closed`，记录 `closed_at/by`，写审计。

### 4.2 重开

1. `SELECT ... FOR UPDATE` 锁定期间；仅 `closed` 可重开。
2. 原因 trim 后必填，空原因 400 `REASON_REQUIRED`；非 closed 409 `CONFLICT`。
3. 若最新差异凭证存在且尚未冲回，生成反向凭证并记录 `reversal_voucher_code`。
4. 置 `open`，记录 `reopened_at/by/reason`；保留快照行和差异字段。
5. 已 open 期间再次重开返回 409，不重复冲回。

### 4.3 再次关闭

- 重开后 GL 已冲回，快照保留；关闭时重新计算 GL 和差异，生成新差异凭证。
- `variance_voucher_code` 更新，`reversal_voucher_code` 清空；同一期间历史上可存在多组差异/冲回凭证。

## 5. API、SDK 与前端

- `CostPeriod` 返回 `variance_amount`、`variance_voucher_code`、`reversal_voucher_code`；列表、详情、关闭、重开响应一致。
- 金额 4 位字符串；空凭证号为 `""`。
- SDK `inventoryApi` 类型和 OpenAPI schema 已同步。
- 成本报表“月结成本”页签展示差异金额/差异凭证号/冲回凭证号，关闭/重开提示结转或冲回。
- 权限沿用 `inventory.cost.read`（读取）和 `inventory.cost.close`（关闭/重开）。

## 6. 测试结果

### 6.1 专用库接口测试

`pnpm test:api:stage4c2`（专用库 `mlf_erp_stage4c2_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18099，运行 `TestStage4C|TestStage4C2|TestStage4C2B`）连续两次通过：

| 运行 | TestStage4C2 | TestStage4C2B | TestStage4C | 包耗时 |
|---|---|---|---|---|
| 第一次 | 10/10 PASS（2.15s） | 7/7 PASS（0.79s） | 15/15 PASS | 6.597s |
| 第二次 | 10/10 PASS（2.11s） | 7/7 PASS（0.84s） | 15/15 PASS（3.84s） | 6.887s |

`TestStage4C2B` 子测试：

1. `close carries inventory variance`：手工凭证借 1405 50 / 贷 6402 50，关闭当前月；`variance_amount=-50.0000`，差异凭证非空；按来源 `CP-YYYY-MM` 找到凭证，6402 借 50、1405 贷 50，借贷平衡；试算平衡 1405 `closing` 等于期间 `closing_value`；`inventory_difference=-50.0000`。
2. `reopen reverses variance`：重开生成 `CP-YYYY-MM-R` 冲回凭证，1405 借 50、6402 贷 50；GL 1405 恢复到关闭前金额；状态 `open`，`reversal_voucher_code` 非空且保留原差异凭证号。
3. `reclose posts new variance`：再次关闭生成新的差异凭证（凭证号与首次不同），`reversal_voucher_code` 为空，同一期间仍只有一行。
4. `close is idempotent`：重复关闭返回同一期间 ID 和差异凭证号，凭证总数不变。
5. `zero difference no voucher`：关闭无流水的 2020-01，`variance_amount=0.0000`、两个凭证号为空、`lines=[]`。
6. `permissions and errors`：`demo_dept` 列表/关闭 403；非法月份和未来月份 400；非法 ID 400、不存在 ID 404；空白重开原因 400 `REASON_REQUIRED`。
7. `variance direction positive`：在 GL 1405 制造净贷方 20 差异后关闭，`variance_amount=20.0000`，差异凭证 1405 借 20、6402 贷 20；重开冲回并恢复手工 GL 后，对账差额回到容差内。

### 6.2 干净库 Stage 3B–4C2B 全链路

数据库 `mlf_erp_stage4c2b_clean`；迁移 31、seed、demo、API（端口 18098）：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**PASS**，包耗时 `48.189s`。

- Stage 3B、3BAnonymous、3C、3D、3E、3F、3G、3H、3I、3J、3K、4A、4B、4C2、4C2B、4C 全部通过。
- `TestStage4C2B` 7/7 PASS（0.79s）；`TestStage4C2` 10/10 PASS（2.37s）；`TestStage4C` 15/15 PASS（3.70s）。
- 全链路结束后通过 API 重新关闭当前成本期间，用于期间/GL 数据核对。

### 6.3 数据核对

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 31，`dirty = false` |
| 成本期间 | 2 行：2020-01 `open`（0 行明细）；2026-12 `closed`（10 行明细） |
| 期间明细行 | 10 |
| 重复 `(tenant_id, year, month)` 期间 | 0 |
| 表头 vs 明细合计差异 | 0 |
| 明细行数学不一致 | 0 |
| 差异/冲回凭证 | 6 张（3 张 `cost_period_variance` + 3 张 `cost_period_variance_reversal`） |
| 借贷不平衡的差异/冲回凭证 | 0 |
| 期间差异/冲回对 1405、6402 的净额 | 每个科目均为 `0.0000` |
| 重复 `(source_type, source_id)` | 0 |
| 未冲回的重复差异来源 | 0 |
| 负库存余额 | 0 |
| 期间关闭后 1405 | 期间 `closing_value=12998.0674`；试算平衡 1405 `closing=12998.0674` |
| 期间关闭后差异 | `variance_amount=0.0000`、凭证号为空（最终零差异关闭） |
| 当前库存 vs GL 1405 对账 | 13829.9957 vs 13829.9964，差额 `-0.0007`，`balanced=true`，负余额 0 |

> 关于“重复来源”：`CP-2026-12` 在测试中经历 3 次关闭（首次、再次关闭、正差异关闭），因此存在 3 张同来源差异凭证和 3 张对应冲回凭证。这是设计允许的多次关闭/重开历史，不是幂等失效；幂等关闭测试已断言重复关闭不新增凭证。数据核对以“重复 `source_id` = 0、未冲回的重复差异来源 = 0、每期间净额 = 0”为准。
>
> 对账为当前口径（含未来日期凭证），期间试算为期间截止口径，因此总库存/GL 对账金额与 2026-12 期间 `closing_value` 不同；期间截止口径下 1405 已与 `closing_value` 完全一致。

## 7. 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go test ./... -count=1` | 全部包通过 |
| `go vet ./...` | 通过 |
| `go vet -tags=integration ./tests/api` | 通过 |
| `npx -y yaml@2 valid api/openapi.yaml` | 通过 |
| `pnpm typecheck:web` | 通过 |
| `pnpm test:frontend` | `Frontend completeness check passed.` |
| `pnpm build:web` | 通过（仅既有 chunk-size 警告） |
| `git diff --check` | 通过（仅 Git LF→CRLF 提示） |

## 8. 代码审核

- 最终规格审核：**SPEC COMPLIANT**。审核确认迁移 31、差异/冲回凭证方向、关闭/重开事务、幂等、容差、API/SDK/前端和测试均符合设计。
- 最终质量审核：**APPROVED**，无阻塞问题。审核确认：凭证平衡、行锁与状态幂等防重复、重开只冲回未冲回差异、再次关闭重新结转、来源类型/编号唯一、测试覆盖正负差异/重开/重关/幂等/零差异/权限。
- 本次测试/文档提交未修改生产代码、SDK、OpenAPI、前端；功能代码在 `5ee8545`、`fe3fee3`。

## 9. 已知限制

- COGS 差异仍只作为报表值，不自动调整。
- 差异结转按租户净额生成一张凭证；GL 库存科目为租户/组织级，不能按仓库/物料直接拆分差异。
- 同一期间多次关闭/重开会保留历史差异/冲回凭证，但期间只记录最近一次差异金额、差异凭证号和冲回凭证号，不提供版本对比。
- 重开只冲回最近一次差异；历史差异/冲回凭证保留。
- 历史 `now()` 库存流水日期不回填；期间快照按现有 `occurred_at` 重建。
- 关闭较晚月份不会自动冻结较早的 open 月份；需按月份顺序关闭。
- 关闭事务与已开始的库存写入之间没有共享锁，并发窗口内可能漏记快照。
- 测试库为单租户；租户隔离通过 `tenant_id` 和部门用户权限断言覆盖，不是双租户端到端测试。
- 专用脚本和干净库依赖本地 Docker PostgreSQL；干净库全链路约 50 秒。

## 10. 验收清单

- [x] 关闭时差异自动结转，凭证平衡且与期间绑定。
- [x] 重开自动冲回；再次关闭重新结转。
- [x] 幂等关闭不重复凭证。
- [x] 差异 <= 0.01 不生成凭证。
- [x] 负/正差异方向、权限、非法请求和零差异有接口测试。
- [x] API/SDK/OpenAPI/前端已同步（功能提交 `fe3fee3`）。
- [x] Stage 3B–4C2B 干净库通过。
- [x] 数据核对、静态检查通过。
- [x] 最终规格审核 **SPEC COMPLIANT**；质量审核 **APPROVED**。
- [ ] 用户审阅。
