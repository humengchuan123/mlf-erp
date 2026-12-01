# Stage 4C-1 汇总报告：成本调整与存货对账

> 日期：2026-12-01
> 分支：`stage-4c-cost-accounting`
> 功能/测试 HEAD：`b20a927`（报告提交前）
> 设计：`docs/superpowers/specs/2026-12-01-stage-4c-cost-accounting-design.md`
> 计划：`docs/superpowers/plans/2026-12-01-stage-4c-cost-accounting.md`
> 状态：开发、15 个专项接口子测试（专用库两次）、数据核对和静态检查完成；干净库单命令 Stage 3B–4C 回归发现 Stage 4C 顺序依赖失败（6 个 FAIL、4 个 PASS、5 个未执行），详见 §6.3；最终规格/质量审核 **pending**。

---

## 1. 完成范围

### 1.1 首期范围（4C-1）

- 成本调整单：按仓库/物料调整移动平均成本，更新 `avg_cost`，写库存流水，生成平衡 GL 凭证；期间关闭拒绝，创建幂等。
- 成本报表：存货估值、发货 COGS 明细、成本调整历史。
- 存货-总账对账：库存估值与 GL 库存科目余额对比，按组织分组，输出差额和平衡状态。
- 负库存策略：禁止负库存，不提供“允许负库存”模式。
- 退货成本：销售退货按原发货成本回库；采购退货按原收货成本出库，负价值场景拒绝。
- 权限、审计、SDK、OpenAPI、前端和接口测试。

### 1.2 非目标（4C-2/后续）

- 月结成本冻结、COGS 重算、成本差异结转、历史成本修复工具（4C-2）。
- 成本调整审批（4B-2）。
- 调拨、盘点、预留、批次/序列号（4D）。
- 标准成本、成本中心、作业成本、landed cost。
- “允许负库存并估算成本”模式。
- 按历史日期重算存货估值/期间快照。

### 1.3 提交范围

| 内容 | 提交 |
|---|---|
| 设计/计划 | `b6f81fe`、`b9ff288` |
| 迁移 29、领域模型、应用服务 | `7c15f51`、`cc47119`、`ad98954`、`37f0b97`、`35caec4` |
| 仓储、GL 过账、数据范围/对账 | `398dd81`、`2582999`、`730a89c` |
| 成本调整 HTTP API | `e3794bb`、`dc26477`、`bbdd13a` |
| SDK/OpenAPI/契约 | `f07c8b7`、`175e245`、`b652e1e`、`f53d922` |
| 前端成本调整/报表 | `5bcbdaf`、`9b16b0e` |
| 接口测试/脚本/测试隔离 | `f3b594a`、`6f453a5`、`b20a927` |

## 2. 数据模型与迁移 29

### 2.1 成本调整

- `erp.inventory_cost_adjustments`：`tenant_id`、`org_id`、`code`、`adjustment_date`、`reason`、`total_amount`、`voucher_code`、`created_by`、`created_at`。
  - `UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, code)`。
  - 索引 `(tenant_id, adjustment_date DESC)`、`(tenant_id, org_id, adjustment_date DESC)`。
- `erp.inventory_cost_adjustment_lines`：`adjustment_id`、`line_no`、`warehouse_id`、`material_id`、`on_hand`、`old_avg_cost`、`new_avg_cost`、`old_value`、`new_value`、`amount`、`remark`。
  - 外键 `(tenant_id, adjustment_id)` 级联删除；`line_no` 从 1 连续。
  - `UNIQUE (tenant_id, adjustment_id, line_no)`、`UNIQUE (tenant_id, adjustment_id, warehouse_id, material_id)`。
- 数量/均价 `numeric(19,6)`，金额 `numeric(19,4)`；API 使用字符串。

### 2.2 GL 科目与映射

- 新增 `6402 存货成本调整`：`expense`、`debit`、二级、末级，父科目 `6400`。
- 新增映射 `cost_adjustment -> 6402`；迁移为所有租户插入科目和映射。
- Down 在存在调整单时拒绝回滚；无调整单时删除映射、权限、编码规则和未被凭证引用的 6402。

### 2.3 权限与编码规则

- 新增权限：
  - `inventory.cost.read`：查看成本调整、成本报表、对账。
  - `inventory.cost.write`：创建成本调整。
- 迁移和 `cmd/seed` 为 admin 角色授权。
- 编码规则：`cost_adjustment -> CA`，日期 `yyyyMMdd`，4 位日重置；GL 凭证继续使用 `gl_voucher`。
- 创建审计：`inventory.cost_adjustment.create`，资源 `inventory_cost_adjustment`，记录表头和行快照。

## 3. 成本调整过账

### 3.1 校验

- 调整日期必填、合法、不能晚于当天；原因 trim 后非空，最长 500 字符。
- 至少一行、最多 100 行；同一 `warehouse_id + material_id` 不可重复。
- `new_avg_cost >= 0` 且最多 6 位小数；调整时点 `on_hand > 0`。
- 新均价与当前均价相同、调整额为 0、库存为 0 返回 400 `ADJUSTMENT_INVALID`；原因空返回 400 `REASON_REQUIRED`。
- 仓库/物料不存在返回 404；仓库不属于当前租户或同一单跨组织返回 400/404。
- 期间关闭返回 409 `PERIOD_CLOSED`，整单回滚。

### 3.2 过账事务

单事务内：

1. 按 `warehouse_id, material_id` 排序，逐行 `SELECT ... FOR UPDATE` 锁定 `inventory_balances`。
2. `old_value = round(on_hand * old_avg_cost, 4)`、`new_value = round(on_hand * new_avg_cost, 4)`、`amount = new_value - old_value`。
3. 更新 `inventory_balances.avg_cost`，数量不变。
4. 写 `inventory_transactions`：`direction=adjust`、`biz_type=cost_adjustment`、`quantity=0`、`unit_cost=new_avg_cost`、`amount=amount`、`occurred_at=adjustment_date 12:00`。
5. 插入调整单表头和行，汇总 `total_amount`。
6. 合计非零时生成 GL 凭证；合计为 0 时不生成凭证，但仍校验期间。
7. 提交；任一步失败全部回滚。

GL 凭证：

- 凭证类型/来源均为 `cost_adjustment`，来源为调整单 ID/编号，摘要“成本调整 <调整单号>”。
- 合计 > 0：借 `inventory` 1405、贷 `cost_adjustment` 6402。
- 合计 < 0：借 `cost_adjustment` 6402、贷 `inventory` 1405。
- 按 `(tenant_id, source_type, source_id)` 幂等；与库存更新同事务。

### 3.3 零净额与期间校验

- 多行调整可以净额为 0（物料间重分类）：不生成凭证，但 `voucher_code` 为空。
- 零净额仍执行 `CheckPeriodOpen`；期间关闭同样返回 409 `PERIOD_CLOSED`，不写调整单、不更新余额/流水。
- 集成测试 `multi-line adjustment` 断言净额 0、`voucher_code` 空、无凭证；`closed period rolls back` 同时覆盖普通和零净额调整的回滚。

### 3.4 幂等与不可变

- `POST /api/v1/inventory/cost-adjustments` 纳入 `idempotency.DefaultProtectedPaths`。
- 同一 tenant + key + method + path + 相同 payload：回放首次响应，不重复调整/过账；同 key 不同 payload：409 `IDEMPOTENCY_CONFLICT`；并发：409 `IDEMPOTENCY_IN_PROGRESS` 或回放。
- 前端提交生成 UUID，重复点击禁用，超时重试复用同一 key。
- 调整单创建即过账，不提供编辑/删除/草稿；错误通过反向调整更正，历史保留。

## 4. 成本报表、对账、负库存与退货

### 4.1 存货估值

`GET /api/v1/inventory/valuation`：

- 字段：`warehouse_id/name`、`material_id/code/name`、`on_hand`、`avg_cost`、`value`、`updated_at`。
- `value = round(on_hand * avg_cost, 4)`。
- 筛选：`warehouse_id`、`material_id`、`keyword`；分页。
- `total_value` 为当前筛选条件下全部行合计，不是当前页合计。
- 数量/均价 6 位小数，金额 4 位小数。

### 4.2 发货 COGS

`GET /api/v1/inventory/cogs`：

- 来源：`sales_shipment_lines` + `sales_shipments` + 销售订单 + 物料/仓库。
- 字段：发货单 ID/编号/日期、仓库/物料、数量、单位成本、成本金额、订单 ID/编号。
- 筛选：`date_from`、`date_to`、`warehouse_id`、`material_id`、`keyword`；分页。
- `total_cost` 为筛选后合计，与发货行 `cost_amount` 一致。

### 4.3 成本调整历史

- `GET /api/v1/inventory/cost-adjustments`：表头分页列表，筛选日期范围、关键字（编号/原因）；返回行数、合计金额、凭证号。
- `GET /api/v1/inventory/cost-adjustments/:id`：表头 + 行快照（仓库/物料名称、原/新均价、原/新价值、调整额、备注）。
- 空数组返回 `[]`；金额 4 位、数量/均价 6 位。

### 4.4 存货-总账对账

`GET /api/v1/inventory/reconciliation`：

- 库存估值 = `Σ round(on_hand * avg_cost, 4)`（当前全部余额）。
- GL 余额 = 科目映射 `inventory`（1405）的 `Σ(debit - credit)`，凭证 `status IN ('posted','reversed')` 且 `voucher_date <= today`。
- `difference = inventory_value - gl_balance`；`balanced = abs(difference) <= 0.01` 且不存在负余额。
- 返回 `as_of`（今天）、`inventory_value`、`gl_balance`、`difference`、`tolerance=0.01`、`balanced`、`negative_balances`、`scope`。
- 按 `org_id` 分组返回 `items`（组织、库存估值、GL 余额、差额、平衡状态）和总计，差异可定位到组织。
- 按调用者数据范围过滤库存余额和 GL 凭证；`all` 为全租户。
- 当前只做当前日期口径，不支持历史期间快照。

### 4.5 负库存

- 禁止负库存；`inventory_balances_non_negative` 约束保留，`on_hand`、`reserved`、`available` 不得为负。
- 销售发货、采购退货可用量不足返回 409 `INSUFFICIENT_STOCK`，无库存/GL 副作用。
- 不提供“允许负库存”配置。
- 对账检查 `on_hand/reserved/available/avg_cost < 0`；存在时 `negative_balances > 0` 且总体不平衡。

### 4.6 退货成本

- 销售退货：按原发货行 `unit_cost` / `cost_amount` 比例回库；库存价值增加退货成本，GL 借 `inventory`、贷 `cogs`；退货后均价按 `(old_value + return_cost) / new_on_hand` 重算。
- 采购退货：按原收货行本位币净额/数量计算单位成本和退货成本；GL 贷 `inventory` 同等金额；正常退货后均价按 `(old_value - return_cost) / new_on_hand` 重算。
- 采购退货若使库存价值为负（超出 0.0001 舍入容差），返回 409 `COST_VALUATION_NEGATIVE`，不静默把 `avg_cost` 截断为 0。

## 5. API、SDK 与前端

### 5.1 API

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/cost-adjustments` | `inventory.cost.read` | 调整单列表 |
| POST | `/api/v1/inventory/cost-adjustments` | `inventory.cost.write` | 创建并过账；支持 `Idempotency-Key` |
| GET | `/api/v1/inventory/cost-adjustments/:id` | `inventory.cost.read` | 调整单详情 |
| GET | `/api/v1/inventory/valuation` | `inventory.cost.read` | 存货估值 |
| GET | `/api/v1/inventory/cogs` | `inventory.cost.read` | 发货 COGS 明细 |
| GET | `/api/v1/inventory/reconciliation` | `inventory.cost.read` | 存货-GL 对账 |

错误码：400 `BAD_REQUEST` / `REASON_REQUIRED` / `ADJUSTMENT_INVALID`；403 权限不足；404 `NOT_FOUND`；409 `PERIOD_CLOSED` / `COST_VALUATION_NEGATIVE` / `INSUFFICIENT_STOCK` / 幂等冲突；500 `INTERNAL`。

### 5.2 SDK/OpenAPI

- SDK `packages/sdk/src/inventory.ts` 新增：`CostAdjustment`、`CostAdjustmentLine`、`CreateCostAdjustmentInput`、`InventoryValuation`、`InventoryCOGS`、`InventoryReconciliation`。
- `inventoryApi` 新增：`costAdjustments`、`costAdjustment`、`createCostAdjustment(input, idempotencyKey?)`、`valuation`、`cogs`、`reconciliation`。
- OpenAPI 版本 `1.4.0`，新增 5 个路径、6 个操作、响应模型、`Idempotency-Key` 和成本权限说明。

### 5.3 前端

- `/inventory/cost-adjustments`：成本调整列表、新建弹窗、详情抽屉；权限 `inventory.cost.read`，无 `inventory.cost.write` 时隐藏新建按钮。
- `/inventory/cost-reports`：三个页签：
  - 存货估值：仓库/物料/关键字筛选，表格 + 合计。
  - 发货 COGS：日期范围、仓库/物料/关键字筛选，表格 + 合计。
  - 存货-GL 对账：按组织展示库存估值、GL 余额、差额、状态；顶部总计、负余额和 scope。
- 新建弹窗选择仓库/物料后显示当前数量/均价/价值，输入新均价实时计算调整额；提交带幂等 key，失败时按既有幂等策略旋转/保留 key。

## 6. 测试结果

### 6.1 专项接口测试（专用库）

`pnpm test:api:stage4c`（专用库 `mlf_erp_stage4c_test`，每次 DROP/CREATE + migrate/seed/demo，API 端口 18097）连续两次运行均 **15/15 PASS**：

- 第一次：`TestStage4C` 3.26s，包 `3.324s`，脚本总耗时约 23.2s。
- 第二次：`TestStage4C` 3.29s，包 `3.358s`，脚本总耗时约 21.9s。

15 个子测试：

1. `baseline valuation reconciles to GL`
2. `increase avg cost posts balanced voucher`
3. `decrease avg cost posts reverse voucher`
4. `multi-line adjustment`
5. `adjustment validation`
6. `closed period rolls back`
7. `cost permissions`
8. `idempotent create`
9. `valuation report filters`
10. `cogs report matches shipment`
11. `negative stock rejected`
12. `sales return restores original cost`
13. `purchase return cost guard`
14. `tenant and scope isolation`
15. `adjustment list and detail contract`

### 6.2 干净库 Stage 4C 专项

数据库 `mlf_erp_stage4c_clean`；迁移 29、seed、demo、最终代码 API（端口 18098）。

```bash
go test -tags=integration ./tests/api -run 'TestStage4C' -count=1 -v
```

结果：**15/15 PASS**，`TestStage4C` 3.27s，包 `3.338s`，总耗时约 4.9s。数据核对见 §6.4。

> 说明：`TestStage4C` 假定数据库是刚重置的；在同一数据库上连续运行第二次而不重置时，`tenant and scope isolation` 会因上一轮遗留的 demo_dept 调整单使列表 `total` 为 2（期望 1）而失败。专用脚本每次重置数据库，因此两次运行均通过。

### 6.3 干净库 Stage 3B–4C 单命令回归（发现问题）

数据库 `mlf_erp_stage4c_clean`（迁移 29、seed、demo），API 端口 18098，使用最终代码 `b20a927`：

```bash
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
```

结果：**FAIL**，包耗时 `39.532s`，总耗时约 41.3s。

- Stage 3B、3BAnonymous、3C、3D、3E、3F、3G、3H、3I、3J、3K、4A、4B 全部通过。
- Stage 4C 在 `TestStage4C` 1.45s 后失败：
  - FAIL：`baseline valuation reconciles to GL`
  - FAIL：`increase avg cost posts balanced voucher`
  - FAIL：`decrease avg cost posts reverse voucher`
  - FAIL：`multi-line adjustment`
  - PASS：`adjustment validation`
  - PASS：`closed period rolls back`
  - PASS：`cost permissions`
  - FAIL：`idempotent create`
  - PASS：`valuation report filters`
  - FAIL：`cogs report matches shipment`
  - 未执行（父测试被 `FailNow` 中止）：`negative stock rejected`、`sales return restores original cost`、`purchase return cost guard`、`tenant and scope isolation`、`adjustment list and detail contract`
- 该单命令与 CI 的 `api-integration` job 完全一致；在问题修复前 CI 会失败。

根因一：当前日期对账口径与既有未来日期测试数据冲突。

- 前面的 Stage 3D/3F/3J/3K 测试会创建 2080–2089 年的未来凭证和库存流水（含 2082 年手工凭证借记 1405 20.00）。
- 对账的库存侧汇总当前全部余额，GL 侧只统计 `voucher_date <= today`；因此 `inventory_value = 11576.0722`、`gl_balance = 10744.1439`、`difference = 831.9283`。
- 这不是成本调整数据损坏：该失败库中成本调整的 6402 映射、零净额/非零凭证、重复来源、负余额、流水/行数一致性均通过；只是当前日期对账口径在未来日期数据下不成立。Stage 4C 专项库没有这些未来数据，所以 15/15 通过。
- 影响：对账 API 的当前日期语义需要与库存估值 as-of 口径统一，或在 4C-2/数据修复中明确排除未来日期流水；否则生产环境存在未来日期单据时对账会显示差异。

根因二：跨测试审批流残留。

- Stage 4B 测试创建并保留了租户级销售/采购审批流，未在结束时停用。
- Stage 4C 的 `cogs report matches shipment` 复用 Stage 3H 的 `createShippedOrder` 辅助函数，由 admin 提交并审批销售订单；匹配到 4B 留下的审批流后，服务端按禁止自批返回 403 `SELF_APPROVAL`。
- 辅助函数使用父测试 `t` 调用 `t.Fatalf`，导致父测试 `Goexit`，后续 5 个 Stage 4C 子测试未执行。
- 这是测试夹具隔离问题：Stage 4B 结束后应停用流程，或 Stage 4C 使用独立租户/订单并避免父测试 FailNow；不是成本调整业务逻辑回归。

### 6.4 数据核对

干净库 Stage 4C 专项（`mlf_erp_stage4c_clean`，15/15 PASS 后）：

| 指标 | 结果 |
|---|---|
| `schema_migrations` | 版本 29，`dirty = false` |
| `6402` 科目 | `存货成本调整`，expense / debit / level 2 / leaf / active |
| `cost_adjustment` 映射 | `6402` |
| 成本调整单 / 行 / 成本调整库存流水 | 9 / 10 / 10 |
| 零净额但 `voucher_code <> ''` | 0（零净额 1 张，均无凭证） |
| 非零净额但 `voucher_code = ''` | 0（非零 8 张，均有凭证） |
| 负库存余额 | 0 |
| 库存估值 vs GL 1405 | 7880.0000 vs 7880.0000，差额 0.0000 |
| 重复 `cost_adjustment` 凭证来源 | 0 |
| 成本调整库存流水数 == 调整行数 | 10 == 10 |

同一批检查在 Stage 3B–4C 单命令失败库中：迁移 29、6402/映射、零净额/非零凭证、负余额、重复来源、流水/行数（6 == 6）全部通过；仅库存估值 vs GL 1405 差额为 `831.9283`，原因见 §6.3 根因一。

### 6.5 静态检查

| 命令 | 结果 |
|---|---|
| `gofmt -l ./cmd ./internal ./db ./tests` | 无输出 |
| `go test ./... -count=1` | 全部包通过（约 6.5s） |
| `go vet ./...` | 通过（约 3.8s） |
| `go vet -tags=integration ./tests/api` | 通过（约 1.3s） |
| `npx -y yaml@2 valid api/openapi.yaml` | 通过（约 3.2s） |
| `pnpm typecheck:web` | 通过（约 10.6s） |
| `pnpm test:frontend` | `Frontend completeness check passed.` |
| `pnpm build:web` | 通过（约 20.4s，仅既有 chunk-size 警告） |
| `git diff --check` | 通过（提交前复核） |

## 7. 代码审核

- 本报告由 Task 8B 文档任务生成，不代替最终代码审核。
- 最终规格审核：**pending**。
- 最终质量审核：**pending**。
- 建议审核重点：
  - 当前日期对账与未来日期库存流水的口径（§6.3 根因一）。
  - Stage 4B 审批流残留与 Stage 4C 测试夹具隔离（§6.3 根因二）。
  - 成本调整零净额仍校验期间、幂等和审计。
  - 对账按组织分组、数据范围和负余额语义。

## 8. 已知限制

- 月结成本冻结、COGS 重算、成本差异结转、历史成本修复在 4C-2；当前对账只做当前日期，无历史期间快照。
- 成本调整不接审批；通过权限、原因、审计和不可变单据控制。
- GL 库存科目是租户+组织级，不能按仓库/物料直接对账；差异只能定位到组织。
- 库存侧取当前全部余额，GL 侧只取不晚于今天；存在未来日期库存流水/凭证时会对账不平（已在 §6.3 复现）。
- 成本调整不提供编辑/删除/草稿；更正需要反向调整。
- 多行净额为 0 时不生成凭证，但会改变物料间成本分布；这是有意行为。
- 测试库为单租户；租户隔离通过 `tenant_id` 和部门用户断言覆盖，不是双租户端到端测试。
- `TestStage4C` 假定数据库刚重置；同一数据库连续运行需重置，专用脚本已处理。
- 调拨、盘点、预留、批次/序列号/保质期在 Stage 4D。

## 9. 验收清单

- [x] 成本调整单更新 `avg_cost`、写库存流水、生成平衡 GL 凭证；期间关闭拒绝且回滚。
- [x] 成本调整 POST 幂等；重复提交不产生第二次调整。
- [x] 零净额调整不生成凭证，但仍校验期间。
- [x] 存货估值报表按仓库/物料/关键字正确合计。
- [x] 发货 COGS 明细与发货行成本一致。
- [x] 存货估值合计与 GL 库存科目余额在 0.01 容差内对账，按组织分组（当前日期口径、无未来日期数据时）。
- [x] 负库存被拒绝且无副作用；策略文档化。
- [x] 销售退货按原成本回库；采购退货正常场景对账平衡，负价值场景拒绝。
- [x] 权限/审计/租户与数据范围正确。
- [x] SDK/OpenAPI/前端/模块文档完整。
- [ ] Stage 3B–4C 单命令干净库回归通过：当前 **FAIL**（6 个 Stage4C 子测试失败、5 个未执行），原因见 §6.3；专项库 15/15 通过。
- [ ] 最终规格审核 / 质量审核（pending）。
- [ ] 用户审阅通过。

## 10. 后续

1. 修复干净库/CI 回归：
   - 统一对账的库存 as-of 口径（排除未来日期流水，或按 as-of 从流水重算），并补充未来日期数据测试；或明确在存在未来数据时对账不平并调整测试基线。
   - Stage 4B 结束时停用其审批流，或让 Stage 4C 使用独立夹具；避免辅助函数用父测试 `t` 触发父级 `FailNow`。
2. 4C-2：月结成本冻结、COGS 重算、成本差异结转、历史期间快照和历史成本修复工具。
3. 评估成本调整审批（4B-2）和 GL 组织/仓库维度对账。
4. 用户审阅本报告和验收清单。
