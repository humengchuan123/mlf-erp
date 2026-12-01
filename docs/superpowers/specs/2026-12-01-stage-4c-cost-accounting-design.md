# Stage 4C-1 成本调整与存货对账设计

> 日期：2026-12-01
> 分支：`stage-4c-cost-accounting`
> 范围：4C-1（成本调整单、成本报表、存货-总账对账、负库存策略、退货成本校验）
> 关联：`docs/superpowers/plans/2026-11-25-audit-follow-up.md` Stage 4C
> 后续：4C-2 月结成本冻结/重算/差异结转/历史修复

---

## 1. 目标

在现有移动平均成本 + 发货 COGS 基础上，补齐可审计的成本调整与对账能力：

- 成本调整单：按仓库/物料调整库存价值，更新 `avg_cost`，写库存流水，生成平衡 GL 凭证；期间关闭时拒绝，创建幂等。
- 成本报表：存货估值、发货 COGS 明细、成本调整历史。
- 存货-总账对账：库存估值合计与 GL 库存科目余额对比，输出差额与平衡状态。
- 明确负库存策略：禁止负库存，不提供“允许负库存”模式。
- 退货成本校验：销售退货按原发货成本回库，采购退货按原收货成本出库；采购退货不得把库存价值冲成负数。
- 权限、审计、SDK、OpenAPI、前端和接口测试完整交付。

## 2. 非目标（4C-2/后续）

- 月结成本冻结、COGS 重算、成本差异结转、历史成本修复工具（4C-2）。
- 成本调整审批（4B-2）。
- 调拨、盘点、预留、批次/序列号（4D）。
- 标准成本、成本中心、作业成本、landed cost。
- “允许负库存并估算成本”模式。
- 按历史日期重算存货估值/期间快照。

## 3. 现状与缺口

已有：

- 采购收货按本位币净额/数量更新移动平均 `avg_cost`，写 `inventory_transactions`。
- 销售发货按发货时点 `avg_cost` 计算 COGS，并生成 GL 凭证。
- 销售退货按原发货行成本回库；采购退货按原收货行成本出库。
- 库存余额、流水查询；GL 科目映射 `inventory=1405`、`cogs=6401`。
- 数据库约束 `inventory_balances_non_negative`，销售发货/采购退货检查可用量。

缺口：

- 无成本调整工具；历史差异只能手工改库。
- 无存货估值、COGS 明细、成本调整历史报表。
- 无存货-总账对账，无法发现账实差异。
- 采购退货在原成本高于当前库存价值时会把 `avg_cost` 截断为 0，导致库存估值与 GL 不一致。
- 负库存策略未文档化。

## 4. 数据模型（迁移 29）

### 4.1 `erp.inventory_cost_adjustments`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uuid PK | |
| `tenant_id` | uuid NOT NULL | |
| `org_id` | uuid NOT NULL | 调整单组织；同一单所有仓库必须属于该组织 |
| `code` | text NOT NULL | `CA-YYYYMMDD-NNNN` |
| `adjustment_date` | date NOT NULL | 过账日期；GL 期间必须打开 |
| `reason` | text NOT NULL | 必填 |
| `total_amount` | numeric(19,4) NOT NULL | 各行调整额合计，可为 0（仅重分类） |
| `voucher_code` | text NOT NULL DEFAULT '' | 合计为 0 时为空 |
| `created_by` | uuid NOT NULL | |
| `created_at` | timestamptz NOT NULL DEFAULT now() | |

约束/索引：

- `UNIQUE (tenant_id, id)`、`UNIQUE (tenant_id, code)`。
- 索引 `(tenant_id, adjustment_date DESC)`、`(tenant_id, org_id, adjustment_date DESC)`。

### 4.2 `erp.inventory_cost_adjustment_lines`

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | uuid PK | |
| `tenant_id` | uuid NOT NULL | |
| `adjustment_id` | uuid NOT NULL | |
| `line_no` | integer NOT NULL | 从 1 连续 |
| `warehouse_id` | uuid NOT NULL | |
| `material_id` | uuid NOT NULL | |
| `on_hand` | numeric(19,6) NOT NULL | 调整时点数量快照 |
| `old_avg_cost` | numeric(19,6) NOT NULL | 调整前均价 |
| `new_avg_cost` | numeric(19,6) NOT NULL | 调整后均价 |
| `old_value` | numeric(19,4) NOT NULL | 调整前库存价值 |
| `new_value` | numeric(19,4) NOT NULL | 调整后库存价值 |
| `amount` | numeric(19,4) NOT NULL | `new_value - old_value`，非零 |
| `remark` | text NOT NULL DEFAULT '' | |
| `created_at` | timestamptz NOT NULL DEFAULT now() | |

约束/索引：

- `FOREIGN KEY (tenant_id, adjustment_id) REFERENCES inventory_cost_adjustments (tenant_id, id) ON DELETE CASCADE`。
- `UNIQUE (tenant_id, adjustment_id, line_no)`。
- `UNIQUE (tenant_id, adjustment_id, warehouse_id, material_id)`，禁止同一单重复物料/仓库。
- 索引 `(tenant_id, material_id)`；按日期查询通过表头索引 + 明细关联。

### 4.3 GL 科目与映射

- 新增科目 `6402 存货成本调整`（expense/debit/level 2/leaf），父科目 `6400`。
- 新增映射 `cost_adjustment -> 6402`。
- 迁移为所有租户插入科目与映射；Down 在无调整单时删除映射和未被凭证引用的 6402。

### 4.4 权限与编码规则

- 新增权限：`inventory.cost.read`（查看成本调整/成本报表/对账）、`inventory.cost.write`（创建成本调整）。
- 迁移为 admin 角色授权；`cmd/seed` 同步。
- 编码规则：`cost_adjustment` -> `CA`，日期 `yyyyMMdd`，4 位日重置；seed 增加。GL 凭证继续使用 `gl_voucher`。

## 5. 成本调整单

### 5.1 输入

```json
{
  "adjustment_date": "2026-12-01",
  "reason": "修正期初成本",
  "lines": [
    {
      "warehouse_id": "uuid",
      "material_id": "uuid",
      "new_avg_cost": "123.456789",
      "remark": "按最近采购价修正"
    }
  ]
}
```

### 5.2 校验

- 日期必填且合法；原因 trim 后非空。
- 至少一行；`line_no` 由服务端生成。
- 同一 `warehouse_id + material_id` 不可重复。
- `new_avg_cost >= 0`，最多 6 位小数。
- 仓库和物料必须存在、属于当前租户；所有仓库属于同一组织。
- 调整时点 `on_hand > 0`；库存为 0 时不能调整单位成本（应先入库/盘点）。
- 计算后 `amount != 0`；`new_avg_cost` 与当前均价相同视为无变化，返回 400。
- 期间关闭/不存在：GL 过账失败，整单回滚，返回 409 `PERIOD_CLOSED`。

### 5.3 过账事务

单事务内：

1. 按 `warehouse_id, material_id` 排序，降低多行并发死锁风险。
2. 逐行 `SELECT ... FOR UPDATE` 锁定 `inventory_balances`。
3. 计算：
   - `old_value = round(on_hand * old_avg_cost, 4)`
   - `new_value = round(on_hand * new_avg_cost, 4)`
   - `amount = new_value - old_value`
4. 更新 `inventory_balances.avg_cost = new_avg_cost`（数量不变）。
5. 写 `inventory_transactions`：
   - `direction = 'adjust'`
   - `biz_type = 'cost_adjustment'`
   - `quantity = 0`
   - `unit_cost = new_avg_cost`
   - `amount = amount`（可为负）
   - `occurred_at = adjustment_date 12:00`（数据库时区）
6. 插入调整单表头和行。
7. 合计 `total_amount = Σ amount`。
8. 若合计非零，调用 GL `PostCostAdjustment` 生成凭证：
   - 合计 > 0：借 `inventory`，贷 `cost_adjustment`
   - 合计 < 0：借 `cost_adjustment`，贷 `inventory`
   - `voucher_type/source_type = cost_adjustment`，来源为调整单 ID/编号。
9. 提交。

任一步失败全部回滚，包括库存余额、流水、调整单和凭证。

### 5.4 不可变与更正

- 调整单创建即过账，不提供编辑/删除/草稿。
- 错误通过反向成本调整更正；历史保留。
- 创建写审计：`inventory.cost_adjustment.create`，资源 `inventory_cost_adjustment`，记录表头和行快照。

### 5.5 幂等

- `POST /api/v1/inventory/cost-adjustments` 加入 `idempotency.DefaultProtectedPaths`。
- 同一 tenant + key + path + 相同 payload 返回首次响应，不重复调整/过账。
- 同 key 不同 payload -> 409 `IDEMPOTENCY_CONFLICT`；并发 -> 409 `IDEMPOTENCY_IN_PROGRESS` 或回放。
- 前端提交生成 UUID；重复点击禁用；超时重试复用同一 key。

## 6. 成本报表与对账

### 6.1 存货估值 `GET /api/v1/inventory/valuation`

字段：`warehouse_id/name`、`material_id/code/name`、`on_hand`、`avg_cost`、`value`（`round(on_hand*avg_cost,4)`）、`updated_at`。

筛选：`warehouse_id`、`material_id`、`keyword`（仓库/物料编码或名称）、分页。返回 `items`、`total`、`total_value`（当前筛选条件下全部行合计，非仅当前页）。

### 6.2 发货 COGS 明细 `GET /api/v1/inventory/cogs`

来源：`sales_shipment_lines` + `sales_shipments` + 物料/仓库。

字段：`shipment_id/code/date`、`warehouse_id/name`、`material_id/code/name`、`quantity`、`unit_cost`、`cost_amount`、`order_id/code`。

筛选：`date_from`、`date_to`、`warehouse_id`、`material_id`、`keyword`、分页。返回 `items`、`total`、`total_cost`。

### 6.3 成本调整历史

- `GET /api/v1/inventory/cost-adjustments`：表头分页列表；筛选日期范围、关键字（编号/原因）、分页。
- `GET /api/v1/inventory/cost-adjustments/:id`：表头 + 行（含仓库/物料名称、快照和调整额）。
- 列表行包含行数、合计金额、凭证号。

### 6.4 存货-总账对账 `GET /api/v1/inventory/reconciliation`

当前已过账总账口径：

- `inventory_value = Σ round(on_hand * avg_cost, 4)`（全部余额）。
- `gl_balance = Σ(debit - credit)`，科目映射 `inventory`，统计 `status IN ('posted','reversed')` 的当前已过账总账，包含未来日期凭证。
- `difference = inventory_value - gl_balance`。
- `balanced = abs(difference) <= 0.01`。
- 返回 `as_of`（报表时间戳，不作为凭证日期截止）、`inventory_value`、`gl_balance`、`difference`、`tolerance=0.01`、`balanced`。
- 数据范围：租户内合计；若调用者数据范围不是 all，是否按组织过滤？GL 凭证有 org_id，库存余额有 org_id。首期对账按当前用户数据范围过滤双方；`all` 为全租户。响应附加 `scope` 说明。为避免跨组织抵消，可按 `org_id` 分组返回 `items`，并给出合计。首期实现：按 `org_id` 分组返回 `items`（org_id/name、inventory_value、gl_balance、difference、balanced），并返回总计。这样差异可以定位到组织。
- 历史期间快照留到 4C-2；本接口比较当前库存余额和当前已过账总账。

## 7. 负库存策略

- **禁止负库存**：`on_hand`、`reserved`、`available` 均不得为负；数据库约束保留。
- 销售发货、采购退货可用量不足返回 409 `INSUFFICIENT_STOCK`，不产生任何库存/GL 副作用。
- 不提供“允许负库存”配置；如未来需要，单独阶段设计估价与会计处理。
- 报表/对账包含负库存检查：若存在负余额（历史数据异常），对账返回 `negative_balances` 数量并标记不平衡。

## 8. 退货成本

### 8.1 销售退货

- 按原发货行 `unit_cost/cost_amount` 比例回库。
- 库存价值增加 = 退货成本；GL 借 `inventory`、贷 `cogs`。
- 退货后均价按 `(old_value + return_cost) / new_on_hand` 重算。
- 测试覆盖部分/全部退货后估值与 GL 对账平衡。

### 8.2 采购退货

- 按原收货行本位币净额/数量计算单位成本和退货成本。
- 出库成本 = 原收货成本；GL 贷 `inventory` 同等金额。
- 若 `old_value - return_cost < -0.0001`（按原成本出库会把库存价值冲成负数）：
  - 拒绝退货，返回 409 `COST_VALUATION_NEGATIVE`。
  - 提示先做成本调整或按当前成本处理；不静默把 `avg_cost` 截断为 0。
- 若全部退回（`new_on_hand == 0`）且仍有正残差（`old_value - return_cost > 0.0001`）：
  - 拒绝退货，返回 409 `COST_VARIANCE_RESIDUAL`。
  - 提示先把剩余单位成本调整到原收货成本，再退货；否则库存数量为 0 但 GL `inventory` 仍保留残差。
- 残差在 ±0.0001 以内视为 0；负残差仍返回 409 `COST_VALUATION_NEGATIVE`。
- 正常退货后均价按 `(old_value - return_cost) / new_on_hand` 重算。
- 测试覆盖正常退货对账平衡、负价值拒绝和全退正残差拒绝/调整后恢复。

## 9. API 汇总

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/v1/inventory/cost-adjustments` | `inventory.cost.read` | 调整单列表 |
| POST | `/api/v1/inventory/cost-adjustments` | `inventory.cost.write` | 创建并过账；支持 `Idempotency-Key` |
| GET | `/api/v1/inventory/cost-adjustments/:id` | `inventory.cost.read` | 调整单详情 |
| GET | `/api/v1/inventory/valuation` | `inventory.cost.read` | 存货估值 |
| GET | `/api/v1/inventory/cogs` | `inventory.cost.read` | 发货 COGS 明细 |
| GET | `/api/v1/inventory/reconciliation` | `inventory.cost.read` | 存货-GL 对账 |

金额 4 位小数，均价/数量 6 位小数，日期 `YYYY-MM-DD`，时间 RFC3339。

## 10. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 400 | `BAD_REQUEST` | 日期/金额格式错误 |
| 400 | `REASON_REQUIRED` | 原因为空 |
| 400 | `ADJUSTMENT_INVALID` | 无行、重复行、负均价、无变化、库存为 0 |
| 403 | 权限不足 | 缺少 `inventory.cost.read/write` |
| 404 | `NOT_FOUND` | 调整单/仓库/物料不存在 |
| 409 | `PERIOD_CLOSED` | 调整日期所在 GL 期间关闭或不存在 |
| 409 | `COST_VALUATION_NEGATIVE` | 采购退货会使库存价值为负 |
| 409 | `COST_VARIANCE_RESIDUAL` | 采购退货全部退回后仍有正成本残差 |
| 409 | `INSUFFICIENT_STOCK` | 负库存/可用量不足 |
| 409 | `IDEMPOTENCY_CONFLICT` / `IDEMPOTENCY_IN_PROGRESS` | 幂等冲突/进行中 |
| 500 | `INTERNAL` | 未预期错误 |

## 11. 并发与数据范围

- 成本调整事务按仓库+物料排序加锁；同一余额的并发调整串行化。
- 与销售发货/采购收货/退货并发时，锁定同一 `inventory_balances` 行，保证均价和数量一致。
- 调整单列表/详情/报表按租户隔离；对账按数据范围（all/company/dept/self）过滤库存与 GL。成本调整创建要求仓库属于当前用户可访问组织？首期按权限 + 租户校验；仓库组织写入表头，数据范围过滤读取。
- 期间关闭与库存更新同事务：GL 过账失败会回滚库存更新。

## 12. SDK / OpenAPI / 前端

### 12.1 SDK

`packages/sdk/src/inventory.ts` 增加：

- 类型：`CostAdjustment`、`CostAdjustmentLine`、`CreateCostAdjustmentInput`、`InventoryValuation`、`InventoryCOGS`、`InventoryReconciliation`。
- `inventoryApi.costAdjustments(params)`、`costAdjustment(id)`、`createCostAdjustment(input, idempotencyKey?)`、`valuation(params)`、`cogs(params)`、`reconciliation()`。

`createCostAdjustment` 通过 `Idempotency-Key` header 传递 key；client 已支持自定义 headers。

### 12.2 OpenAPI

- 版本升至 `1.4.0`，描述加入 Stage 4C-1。
- 新增上述 6 个路径和 schema；POST 记录 `Idempotency-Key` header、429/409 幂等错误。
- 补充 `inventory.cost.read/write` 权限说明。

### 12.3 前端

- 路由/菜单（库存组）：
  - `/inventory/cost-adjustments`：成本调整，权限 `inventory.cost.read`。
  - `/inventory/cost-reports`：成本报表，权限 `inventory.cost.read`。
- 成本调整页：
  - 列表：编号、日期、行数、合计金额、原因、凭证号、创建人/时间。
  - 新建弹窗：日期、原因、多行编辑器；选择仓库/物料后显示当前数量/均价/价值；输入新均价，实时计算调整额；支持增删行；提交带幂等 key。
  - 详情抽屉：表头、行快照、调整额、凭证号。
- 成本报表页：
  - 页签 1 存货估值：筛选仓库/物料/关键字，表格 + 合计。
  - 页签 2 发货 COGS：日期范围、仓库/物料/关键字，表格 + 合计。
  - 页签 3 存货-GL 对账：按组织展示库存估值、GL 余额、差额、状态；顶部总计；空态/错误提示。
- 无 `inventory.cost.write` 时隐藏新建按钮；无 `inventory.cost.read` 时路由不可见。

## 13. 测试

### 13.1 单元测试

- 调整额计算：增加/减少/四舍五入/多行合计。
- 行校验：空行、重复、负均价、无变化、库存为 0。
- 对账：差额/容忍度/负余额标记。
- 退货负价值边界。

### 13.2 接口测试（`TestStage4C`）

专用库 `mlf_erp_stage4c_test`，每次 DROP/CREATE + migrate/seed/demo，端口 18097。

1. 基线：库存估值 = GL 1405，差额 0。
2. 成本上调：新均价 > 原均价 -> 调整额、库存价值、GL 借 inventory/贷 6402、流水 `adjust`、对账平衡。
3. 成本下调：反向凭证、对账平衡。
4. 多行调整（含净额 0 的重分类）：各行均价更新、无凭证或凭证合计 0、对账平衡。
5. 校验：原因必填、负均价、库存为 0、重复行、无变化、非法日期/仓库/物料。
6. 期间关闭：关闭当期后调整 -> 409 `PERIOD_CLOSED`，库存/流水/调整单均未变。
7. 权限：无 `inventory.cost.write` 不能创建；无 `inventory.cost.read` 不能看列表/报表/对账。
8. 幂等：同 key 重放返回首次响应且只调整一次；同 key 不同 payload -> 409。
9. 估值报表：按仓库/物料/关键字筛选，合计正确。
10. COGS 报表：与发货行 `cost_amount` 一致，日期/仓库/物料筛选正确。
11. 负库存：超卖/超退 -> 409 `INSUFFICIENT_STOCK`，无负余额。
12. 销售退货：按原成本回库，对账平衡。
13. 采购退货：正常退货对账平衡；构造负价值场景 -> 409 `COST_VALUATION_NEGATIVE`，库存/GL 不变。
14. 数据隔离：不同租户/数据范围不可见；对账按组织分组。
15. 调整单列表/详情契约：数组、金额格式、快照字段、凭证号。

### 13.3 干净库

- `mlf_erp_stage4c_clean`：迁移 29、seed、demo、API；Stage 3B–4C 全链路；新增权限/科目/编码规则；对账差额 0；无负库存。

### 13.4 静态检查

`gofmt`、`go test ./...`、`go vet ./...`、集成测试 vet、OpenAPI 校验、前端 typecheck/完整度检查/构建。

## 14. 验收标准

- [ ] 成本调整单更新 `avg_cost`、写库存流水、生成平衡 GL 凭证；期间关闭拒绝且回滚。
- [ ] 成本调整 POST 幂等；重复提交不产生第二次调整。
- [ ] 存货估值报表按仓库/物料/关键字正确合计。
- [ ] 发货 COGS 明细与发货行成本一致。
- [ ] 存货估值合计与 GL 库存科目余额对账，差额在 0.01 容忍内；按组织分组。
- [ ] 负库存被拒绝且无副作用；策略文档化。
- [ ] 销售退货按原成本回库；采购退货正常场景对账平衡，负价值场景拒绝。
- [ ] 权限/审计/租户与数据范围正确。
- [ ] SDK/OpenAPI/前端/文档完整。
- [ ] Stage 3B–4C 干净库回归通过。
- [ ] 用户审阅通过。

## 15. 已知限制

- 月结成本冻结/重算/差异结转在 4C-2；当前对账为当前已过账总账口径（含未来日期凭证），不支持历史期间快照。
- 成本调整不接审批；通过权限、原因、审计和不可变单据控制。
- 不提供允许负库存模式。
- 历史库若已有账实差异，需要用成本调整修复；迁移不做自动重算。
- GL 库存科目是租户+组织级，不能按仓库/物料直接对账；差异只能定位到组织，再通过估值明细分析。
- 多行调整净额为 0 时不生成凭证，但会改变物料间成本分布；这是有意行为。
