# 数据库迁移

- `000001_init`：租户、组织、用户、角色、成员关系、Outbox 事件基础表。
- `000002_platform_auth_rbac_audit`：权限、角色权限、refresh token、登录日志、审计日志。
- `000003_masterdata_code_rules`：主数据表、编码规则表、Stage 2 权限。
- `000004_fix_org_root_path`：修正根组织 path 为 `/<id>`。
- `000005_rebuild_org_paths`：递归重建全部组织 path，并给现有 admin 角色补授 Stage 2 权限。Down 为 no-op，路径修复不可安全回滚。
- `000006_purchase_inventory`：采购订单/行、收货单/行、库存余额/流水、采购/库存权限和收货编码规则。
- `000007_purchase_inventory_guards`：收货行唯一约束、订单行收货数量检查约束。
- `000008_sales_finance`：销售订单/行、发货单/行、应收应付发票、收付款与核销、库存平均成本、销售/财务权限和编码规则。
- `000009_inventory_org_repair`：把库存余额/流水的 `org_id` 修正为仓库所属组织。Down 为 no-op，数据修复不可安全回滚。
- `000010_legacy_payables`：为 Stage 3B 之前的采购收货单补建应付发票（`AP-LEGACY-*`）。Down 为 no-op。
- `000011_sales_finance_permission_backfill`：把旧 `sales.read/write`、`finance.read/write` 授权映射到新的销售/财务权限。Down 为 no-op。
- `000012_order_line_guards`：订单/发货/收货行数量必须为正、单价/成本非负的数据库检查约束。
- `000013_general_ledger`：会计科目、期间、科目映射、凭证/分录、总账权限、`gl_voucher` 编码规则，并为现有租户初始化标准科目、映射和当前年度期间。
- `000014_general_ledger_indexes`：总账报表和期间关账查询索引。
- `000015_period_close_auxiliary`：凭证行项目辅助、期末关账/年度关账记录、损益结转和利润分配科目映射。
- `000016_period_close_integrity`：关账记录唯一索引、辅助核算外键和项目编码长度约束。
- `000017_tax_invoice`：单据价税分离字段、增值税发票状态、进项/销项税科目和映射、发票开具权限。
- `000018_repair_tax_headers`：回填 Stage 3E 历史发货/收货表头的净额、税额和含税总额。
- `000019_multi_currency`：汇率表、单据/发票/收付款本位币字段、已实现汇兑损益、期末外币重估和汇兑科目。
- `000020_sales_returns`：销售退货单/行、发货行已退数量、贷项单、发票已冲贷项金额和退货权限/编码规则。
- `000021_purchase_returns`：采购退货单/行、收货行已退数量、复用贷项单和采购退货权限/编码规则。Down 在仍存在采购退货数据（`purchase_returns`）时会直接拒绝执行，需先归档或冲销采购退货单；它只删除本迁移新增的采购退货表、`returned_qty` 列和相关权限/编码规则，不会删除 Stage 3H 销售退货的表或列。
- `000022_credit_note_usage`：贷项已退金额、抵用明细、贷项退款单、退款凭证和贷项抵用/退款权限/编码规则。Down 在存在退款单、非初始抵用明细或已退余额时拒绝执行。
- `000023_credit_note_status_repair`：把 `remaining_amount = 0` 但仍为 `open` 的贷项单修正为 `applied`。Down 为 no-op，只修复状态，无法可靠还原修复前的展示状态。
- `000024_payment_reversals`：收付款反核销记录、汇兑结算反核销字段和 `finance.payment.reverse` 权限。Down 在有反核销数据或已反核销汇兑结算时拒绝执行；如被拒绝，需在核对 schema 后把迁移记录恢复为 version 24 / dirty=false，或走归档/已反核销数据恢复路径。
- `000025_payment_base_allocation_repair`：把收付款已核销本位币金额回填为有效核销明细 `base_amount` 之和，修正历史按总额一次性四舍五入造成的差异。Down 为 no-op，数据修复不可安全回滚。
- `000026_idempotency_keys`：资金/库存 POST 操作的幂等键、请求哈希、响应回放和过期清理；Down 直接删除该表。
- `000027_approval_workflow`：审批流程、步骤、请求、动作四表；新增 `system.approval.read/write/act` 权限并为 admin 授权。Down 在存在审批请求或动作数据时拒绝执行。
- `000028_approval_skip_actions`：审批动作新增 `skip` 类型及跳过步骤唯一索引，用于记录申请人自审批步骤被自动跳过。Down 在存在跳过动作时拒绝执行。
- `000029_cost_accounting`：库存成本调整表头/行、GL 科目 `6402` 与 `cost_adjustment` 映射、`inventory.cost.read/write` 权限、`cost_adjustment` 编码规则。Down 在存在调整单时拒绝执行。
- `000030_cost_period_close`：月度库存成本期间表头/明细、期间唯一键与状态约束、`inventory.cost.close` 权限及 admin 授权。Down 在存在已关闭期间时拒绝执行。
- `000031_cost_period_variance`：月结成本期间增加差异金额、差异凭证号和冲回凭证号。Down 删除三列，历史差异/冲回凭证保留。
- `000032_refund_approval`：审批流程/请求文档类型增加 `credit_note_refund`，审批请求增加执行状态/错误/执行时间与执行人；贷项退款状态扩展为待审批/已过账/已拒绝/已取消，并为同一贷项单最多一个待审批退款增加部分唯一索引。Down 在存在非 `none` 执行状态、待审批/已拒绝/已取消退款或 `credit_note_refund` 审批数据时拒绝执行。
- `000033_payment_unallocate_approval`：审批流程/请求文档类型增加 `payment_unallocate`；新增收付款反核销审批意图表 `finance_payment_unallocation_requests`（待审批/已执行/已拒绝/已取消、同收付款最多一个待审批部分唯一索引、收付款外键）。Down 在存在待审批意图或 `payment_unallocate` 审批流程/审批请求数据时拒绝执行。
- `000034_operation_approval`：审批流程/请求文档类型增加 `sales_shipment`、`purchase_receipt`、`sales_return`、`purchase_return`、`gl_period_reopen`、`cost_period_reopen`；新增通用审批操作意图表 `approval_operation_requests`（payload/金额/原因、状态 `pending_approval/executed/rejected/cancelled`、同一 `(tenant_id, document_type, source_id)` 最多一个待审批意图的部分唯一索引）。Down 在存在操作意图行或新 6 类型审批流程/审批请求数据时拒绝执行，否则删除表并恢复迁移 33 的文档类型 CHECK。
- `000035_inventory_operations`：库存余额增加 `available = on_hand - reserved` 检查约束；新增调拨头/行、盘点头/行（同仓最多一个 `counting` 部分唯一索引）、销售订单预留头/行（同订单最多一个 `active` 部分唯一索引）、预警规则和库存预警（同规则/方向最多一个 `active` 部分唯一索引）表；新增 `inventory.transfer/stocktake/reservation/alert.read/write` 权限、`inventory_transfer/inventory_stocktake/inventory_reservation` 编码规则及 `inventory_gain_loss -> 6402` 科目映射。Down 在存在任一库存作业或预警数据时拒绝执行。
- `000036_batch_serial_shelf_life`：物料增加 `batch_managed/serial_managed/shelf_life_days`；新增批次主数据、库存批次余额、批次流水（收货/发货/销售退货/采购退货，记录业务行/原始行 ID 与 `allocation_seq` 批次分配顺序）、序列号主档与序列号事件表（`serial_seq` 序列号顺序）；`purchase_receipt_lines` 增加批次与生产/到期日列；新增 `inventory.batch.read` 权限并授权 admin。Down 在存在任一新的批次/序列号数据时拒绝执行。
- `000037_fine_grained_permissions`：`tenants` 增加 `permission_version`，`permissions` 增加 `is_system` 与 `owner_tenant_id`（自定义权限归属租户，系统权限为 NULL）；新增字段策略表 `field_permissions` 与数据范围规则表 `data_scope_rules`；新增 `system.permission/field_policy/data_scope.read/write` 六个权限并授予 admin；回填 admin 全字段读写策略，以及已有模块权限角色的只读字段策略。Down 在存在自定义权限、字段策略或数据范围规则时拒绝执行，否则删除新表/新权限及新增列。
- `000038_reporting_core`：新增 `report.read`、`report.export` 两个系统权限并授予 admin，补充销售/采购/库存/财务账龄/总账报表复合索引。Down 删除索引、角色授权与权限；本迁移无业务数据，无需拒绝回滚。
- `000039_reporting_operations`：新增 `report_views`（保存视图）、`report_schedules`（固定频率定时导出方案）、`report_schedule_runs`（运行/文件元数据）及索引/唯一约束；不新增权限码。Down 删除三张表（`REPORT_STORAGE_DIR` 下的本地导出文件不在数据库内，回滚后需手工清理）。本迁移不修改既有业务数据，无需拒绝回滚。
- 迁移由 `cmd/migrate` 执行，使用 `golang-migrate`，SQL 文件通过 `embed` 打进二进制。
- 所有业务表遵循 `tenant_id` 非空、唯一键带租户、外键尽量带租户的原则。

## 常用命令

```bash
go run ./cmd/migrate -direction up
go run ./cmd/migrate -direction down -steps 1
```

## 后续

- 增加 RLS 策略迁移，并在事务内设置 `app.tenant_id`。
- 增加采购、销售、库存、财务模块表。
- 对长耗时迁移采用 expand/contract，保证 SaaS 滚动发布兼容。
