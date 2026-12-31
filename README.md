# MLF ERP

企业级 ERP Monorepo 骨架，支持 **SaaS 订阅** 与 **私有化安装** 两种交付形态。

> 当前状态：Stage 1 平台底座 + Stage 2 主数据/编码规则/数据权限 + Stage 3A 采购/库存 + Stage 3B 销售/应收应付 + Stage 3C 总账/自动凭证/基础报表 + Stage 3D 期末结转/辅助核算 + Stage 3E 税务/发票/价税分离 + Stage 3F 多币种/汇率/汇兑损益 + Stage 3G 现金流量表 + Stage 3H 销售退货/贷项单 + Stage 3I 采购退货/应付贷项单 + Stage 3J 贷项抵用/退款 + Stage 3K 收付款反核销 + Stage 4A 资金操作幂等 + Stage 4B 审批流与职责分离 + Stage 4B-2A 贷项退款审批 + Stage 4B-2B 收付款反核销审批 + Stage 4B-2C 业务操作审批（发货/收货/退货/期间重开）+ Stage 4C-1 成本调整与存货对账 + Stage 4C-2A 月结成本快照与期间锁账 + Stage 4C-2B 成本差异结转与期间重开 + Stage 4D-1 库存作业（调拨/盘点冻结与盘盈亏/订单预留/库存预警）+ Stage 4D-2 批次/序列号/保质期（FEFO/FIFO 分配、销售/采购退货恢复、批次/序列号/追溯查询、跟踪物料调拨与盘点拦截）+ Stage 4E 权限精细化（字段级读/写/脱敏、数据范围规则与预览、权限版本与前端自动刷新、权限目录 CRUD、角色-权限矩阵、字段策略管理）+ Stage 4F-1 核心报表中心（11 个代码登记报表、子账-总账对账、字段/数据范围与 CSV/XLSX 导出审计、报表中心页面与 SDK/OpenAPI 1.13.0）+ Stage 4F-2A 报表运营增强（保存视图、定时导出与 Worker、本地存储与鉴权下载、真实 Dashboard、SDK/OpenAPI 1.14.0）。
> 设计参考：工作区根目录的《企业ERP应用开发指南》。

## 技术栈

| 层次 | 选型 |
|---|---|
| 前端 | Vue 3 + TypeScript + Vite + Element Plus |
| 后端 | Go 1.25 + Gin |
| 数据库 | PostgreSQL 16 |
| 缓存 | Redis 7 |
| 消息 | RabbitMQ 3.13 |
| 文件 | MinIO |
| Monorepo | pnpm workspace + Turborepo |
| 迁移 | golang-migrate + embed SQL |
| 部署 | Docker Compose / Kubernetes + Helm（规划中） |
| CI/CD | GitHub Actions / Jenkins（模板） |

## 目录结构

```text
mlf-erp/
├─ apps/
│  └─ web/                    # Vue 3 前端
├─ cmd/
│  ├─ api/                    # API 服务入口
│  ├─ worker/                 # 计算/定时任务入口
│  └─ migrate/                # 数据库迁移入口
├─ internal/
│  ├─ platform/               # 配置、日志、租户、认证、HTTP、数据库、Outbox
│  └─ modules/                # 业务模块
│     ├─ purchase/            # 采购示例
│     ├─ masterdata/          # 客商/物料/仓库/单位/币种/税率
│     ├─ sales/
│     ├─ inventory/
│     ├─ finance/
│     ├─ manufacturing/
│     ├─ quality/
│     ├─ project/
│     └─ reporting/
├─ packages/
│  ├─ config/                 # 前端共享 TS 配置
│  ├─ shared/                 # 类型、能力码
│  ├─ sdk/                    # API Client
│  └─ ui/                     # 共享 UI 组件
├─ db/
│  └─ migrations/             # SQL 迁移 + embed
├─ deploy/
│  ├─ compose/                # 本地依赖
│  ├─ docker/                 # 镜像构建
│  ├─ helm/                   # Helm 规划
│  ├─ saas/                   # SaaS 部署说明
│  ├─ offline/                # 离线包说明
│  └─ profiles/               # 交付 Profile
├─ tools/                     # 安装器/License/诊断（规划）
├─ api/openapi.yaml           # OpenAPI 契约
├─ docs/                      # 架构、API、交付文档
├─ .github/workflows/         # CI/CD
├─ go.mod
├─ pnpm-workspace.yaml
└─ turbo.json
```

## 环境要求

- Go 1.25.11+（Go 1.25.5 会自动下载所需工具链）
- Node.js 20+
- pnpm 8.6+
- Docker + Docker Compose
- PostgreSQL 16 / Redis 7 / RabbitMQ 3.13 / MinIO（通过 Compose 启动）

## 快速开始

### 1. 准备环境变量

PowerShell：

```powershell
Copy-Item .env.example .env
```

Bash：

```bash
cp .env.example .env
```

### 2. 启动本地依赖

```bash
docker compose -f deploy/compose/docker-compose.dev.yml up -d
```

### 3. 初始化数据库与管理员

```bash
go mod tidy
go run ./cmd/migrate -direction up
go run ./cmd/seed
```

默认管理员：

```text
用户名：admin
密码：Admin@123456
```

需要演示数据时：

```bash
go run ./cmd/demo
# 或
pnpm demo:seed
```

演示账号（仅 dev/test）：

```text
demo_admin   / Demo@123456   数据范围 all
demo_company / Demo@123456   数据范围 company
demo_dept    / Demo@123456   数据范围 dept
```

演示数据包含：4 个计量单位、2 个币种、4 个税率、4 个仓库、12 个客商、20 个物料、2 个部门组织、3 张采购订单、2 张销售订单、发货单、应收/应付发票、收付款、库存余额/流水、自动会计凭证、辅助核算凭证和财务报表数据。

> Stage 1 起 API 要求 PostgreSQL 可用；`DB_REQUIRED=true`。

### 4. 同时启动前端和后端

```bash
pnpm install
pnpm dev
```

`pnpm dev` 使用 `concurrently` 同时启动：

- Go API：`http://localhost:8080`
- Vite 前端：`http://localhost:5273`

按 `Ctrl+C` 会同时停止两个进程。

### 5. 分开启动（可选）

只启动后端：

```bash
pnpm dev:api
```

只启动前端：

```bash
pnpm dev:web
```

需要 Worker 时单独启动：

```bash
pnpm dev:worker
```

默认登录账号：`admin / Admin@123456`。

### 6. 启动 Worker（可选）

```bash
go run ./cmd/worker
```

## 验证 API

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/api/v1/runtime-config

# 登录，获取 access_token / refresh_token
curl -X POST http://localhost:8080/api/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"Admin@123456"}'

# 使用返回的 access_token
curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/auth/me

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/system/users

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/system/code-rules

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/masterdata/partners

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/masterdata/materials

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/purchase/orders

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/sales/orders

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/sales/shipments

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/sales/returns

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/inventory/balances

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/finance/invoices

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/finance/credit-notes

curl -H "Authorization: Bearer <access_token>" \
  "http://localhost:8080/api/v1/finance/payments"

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/finance/accounts

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/finance/vouchers

curl -H "Authorization: Bearer <access_token>" \
  http://localhost:8080/api/v1/finance/reports/trial-balance
```

采购、销售、库存和财务均使用 PostgreSQL 持久化。

## 常用命令

```bash
# Go
go test ./...
go vet ./...
gofmt -w ./cmd ./internal ./db
go run ./cmd/migrate -direction up
go run ./cmd/migrate -direction down -steps 1
go run ./cmd/seed
go run ./cmd/demo
go run ./cmd/glbackfill

# Local development
pnpm install
pnpm dev          # API + Web
pnpm dev:api
pnpm dev:web
pnpm dev:worker

# Frontend checks
pnpm typecheck:web
pnpm build:web
pnpm test:frontend

# Stage 3B API integration test (starts Postgres, migrates, seeds, starts API)
pnpm test:api:stage3b

# Stage 3C API integration test (GL, auto vouchers, reports)
pnpm test:api:stage3c

# Stage 3D API integration test (period close, auxiliary accounting)
pnpm test:api:stage3d

# Stage 3E API integration test (tax, VAT invoices, price-tax separation)
pnpm test:api:stage3e

# Stage 3F API integration test (multi-currency, FX settlement and revaluation)
pnpm test:api:stage3f

# Stage 3G API integration test (cash flow statement)
# Writes to the local dev database and consumes a clean year; use a clean database for full regression.
pnpm test:api:stage3g

# Stage 3H API integration test (sales returns, credit notes)
pnpm test:api:stage3h

# Stage 3I API integration test (purchase returns, payable credit notes)
# Writes to the local dev database and consumes a clean year for FX revaluation; use a clean database for full regression.
pnpm test:api:stage3i

# Stage 3J API integration test (credit note allocation and refunds)
# Writes to the local dev database and consumes two clean future years (period-close rollback and FX revaluation); use a clean database for full regression.
pnpm test:api:stage3j

# Stage 3K API integration test (payment allocation reversals)
# Writes to the local dev database and consumes two clean future years (closed-period rollback with and without FX settlements); use a clean database for full regression.
pnpm test:api:stage3k

# Stage 4A API integration test (idempotency keys for money/stock POST operations)
# Writes to the local dev database; use a clean database for full regression.
pnpm test:api:stage4a

# Stage 4B API integration test (approval workflow and separation of duties)
# Resets its dedicated mlf_erp_stage4b_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4b

# Stage 4B-2A API integration test (credit note refund approval workflow)
# Resets its dedicated mlf_erp_stage4b2a_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4b2a

# Stage 4B-2B API integration test (payment unallocation approval workflow)
# Resets its dedicated mlf_erp_stage4b2b_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4b2b

# Stage 4B-2C API integration test (shipment/receipt/return/period reopen approval workflows)
# Resets its dedicated mlf_erp_stage4b2c_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4b2c

# Stage 4C API integration test (cost adjustments, valuation, COGS, reconciliation)
# Resets its dedicated mlf_erp_stage4c_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4c

# Stage 4C-2A/4C-2B API integration test (monthly cost close, period lock, variance carry-forward)
# Resets its dedicated mlf_erp_stage4c2_test database and runs Stage 4C + 4C2 + 4C2B in one pass.
pnpm test:api:stage4c2

# Stage 4D-1 API integration test (transfers, stocktakes, reservations, stock alerts)
# Resets its dedicated mlf_erp_stage4d1_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4d1

# Stage 4D-2 API integration test (batches, serials, shelf life, FEFO/FIFO, traceability)
# Resets its dedicated mlf_erp_stage4d2_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4d2

# Stage 4E API integration test (field permissions, data scope rules, permission versions, permission CRUD/matrix)
# Resets its dedicated mlf_erp_stage4e_test database; full clean regression uses a separate clean database.
pnpm test:api:stage4e

# Stage 4F-1 API integration test (core reporting center, filters, field/data scope, CSV/XLSX export)
# Resets its dedicated mlf_erp_stage4f_test database on port 18107; full clean regression uses a separate clean database.
pnpm test:api:stage4f

# Stage 4F-2A API integration test (saved report views, scheduled exports + worker, live dashboard summary)
# Resets its dedicated mlf_erp_stage4f2_test database on port 18109 and starts worker-stage4f2.
pnpm test:api:stage4f2

# Docker
docker build -f deploy/docker/api.Dockerfile -t mlf-erp/api:dev .
docker build -f deploy/docker/worker.Dockerfile -t mlf-erp/worker:dev .
docker build -f deploy/docker/web.Dockerfile -t mlf-erp/web:dev .
```

## 架构约定

1. **一套核心代码，两种交付**：SaaS 与私有化共用领域代码、前端和数据库迁移；差异收敛到配置、`deploy/` 和平台适配器。
2. **模块化单体**：`internal/modules` 按业务域拆分，模块内部按 `domain / app / infra / http` 分层。
3. **依赖方向**：`http → app → domain`，`infra → domain`，`domain` 不依赖框架和数据库。
4. **金额精度**：API 使用字符串，领域使用 `shopspring/decimal`，数据库使用 `numeric`，禁止 float。
5. **租户隔离**：业务表带 `tenant_id`；唯一键和外键尽量带租户；后续接入 PostgreSQL RLS。
6. **能力控制**：业务代码判断 capability，不判断 `edition == "saas"`。
7. **构建一次，多环境晋级**：镜像使用 `sha-<commit>` 或版本标签，不使用 `latest`。

## 当前已完成

### Stage 1 平台底座

- JWT 登录、refresh token 轮换、退出、改密。
- 用户、角色、权限、组织 CRUD。
- RBAC 路由权限、登录日志、操作审计。
- 真实前端登录、401 自动刷新、权限路由/菜单。
- 用户/角色/组织/审计日志页面。

### Stage 2 主数据与数据权限

- 客商、物料、仓库、计量单位、币种、税率 CRUD。
- 编码规则：前缀、日期模式、流水号、重置策略、事务内并发生成。
- 数据权限：`all` / `company` / `dept` / `self`。
- 主数据前端页面和编码规则页面。
- 物料联动计量单位/税率。

### Stage 3A 采购与库存闭环

- 采购订单头/行、提交、审批、取消。
- 采购收货、部分收货、超收校验。
- 收货事务内更新订单行、库存余额和库存流水。
- 库存余额、库存流水查询。
- 采购订单、库存余额、库存流水前端页面。
- Demo 数据包含 2 张采购订单和对应库存。

### Stage 3B 销售、发货与应收应付

- 销售订单头/行、提交、审批、取消。
- 部分发货、全部发货、超发校验、重复行校验、库存不足校验。
- 发货事务内扣减库存、写库存流水、生成应收发票。
- 库存移动平均成本 `avg_cost`，发货按平均成本记出库成本。
- 采购收货自动生成应付发票。
- 统一应收/应付发票、收款/付款、部分核销、重复/超额/类型/往来单位/币种校验。
- 销售订单、发货单、应收应付、收付款前端页面。
- Stage 3B 真实 HTTP API 集成测试和前端完整度检查。

### Stage 3C 总账与基础报表

- 会计科目表、会计期间、关账/反关账。
- 手工凭证录入、过账、反过账。
- 销售发货、采购收货、客户收款、供应商付款自动生成凭证。
- 自动凭证按来源幂等，业务事务内同步入账。
- 科目余额表、总账/明细账、资产负债表、利润表。
- 科目、期间、凭证、报表前端页面。
- `cmd/glbackfill` 为历史业务单据补生成凭证。
- Stage 3C 真实 HTTP API 集成测试和前端完整度检查。

### Stage 3D 期末结转与辅助核算

- 关账自动生成损益结转凭证，收入/费用结转到本年利润 4103。
- 反关账生成反向结转凭证，期间恢复 open；再次关账生成新结转凭证。
- 年度结转：本年利润 4103 结转到利润分配 4104；要求 12 个期间全部关账且有关账记录，按年度顺序执行，结转后不可反关账。
- 凭证行支持客商、部门、项目辅助核算。
- 辅助余额表按客商/部门/项目汇总。
- 报表严格应用组织数据范围，部门用户不显示公司级结转凭证。
- 期间页面增加创建年度期间、年度结转状态；凭证页面增加辅助字段；报表增加辅助余额表。
- Stage 3D 真实 HTTP API 集成测试和前端完整度检查。

### Stage 3E 税务/发票与价税分离

- 销售订单、销售发货、采购订单、采购收货支持含税/不含税录入和行级税率，默认取物料税率。
- 单据行保存不含税金额、税额、含税金额和税率快照；表头保存净额、税额、含税总额。
- 销售发货自动凭证拆分收入与销项税；采购收货拆分库存与进项税。
- 应收/应付发票增加净额、税额、增值税发票号、开票状态和购销方税号，支持开票/作废。
- 新增增值税汇总表（按月销项、进项、应纳税额）。
- 前端订单/发货/发票/报表增加税务字段和操作；SDK/OpenAPI 同步。
- Stage 3E 真实 HTTP API 集成测试和前端完整度检查。

### Stage 3F 多币种/汇率/汇兑损益

- 新增汇率表，按币种和生效日期维护；单据默认取最近汇率并可覆盖。
- 销售/采购订单、发货、收货、应收应付发票、收付款保存原币金额、汇率快照和 CNY 本位币金额。
- 销售发货、采购收货自动凭证按本位币入账。
- 收付款核销按付款汇率与发票汇率差额生成已实现汇兑损益凭证。
- 期末关账自动重估未核销外币应收应付，次期初反向；反关账撤销重估。
- 新增 660301 汇兑损失、660302 汇兑收益科目和映射。
- 前端增加汇率管理、本位币金额和汇率字段；SDK/OpenAPI 同步。
- Stage 3F 真实 HTTP API 集成测试和前端完整度检查。

### Stage 3G 现金流量表

- 直接法现金流量表：经营活动、投资活动、筹资活动的现金流入、流出和净额。
- 18 个标准现金流项目，按对方科目编码前缀自动归类，现金/银行映射支持子科目。
- 无法归类的现金凭证进入“其他经营活动现金流”，并返回未分类凭证明细和原因。
- 简化间接法附表：净利润、非付现费用、经营性应收/存货/应付/税费/职工薪酬变动、间接法经营净额、直接法经营净额和差额。
- 期初现金、期末现金和现金净增加额，按现金/银行科目总账余额计算。
- API、SDK、OpenAPI 和财务报表前端页签同步；权限沿用 `finance.report.read`。
- Stage 3G 真实 HTTP API 集成测试和前端完整度检查。
- API 测试命令：`pnpm test:api:stage3g`（写入本地开发库并消耗一个干净年度，完整回归请使用干净数据库）。

### Stage 3H 销售退货与贷项单

- 按原发货行部分/全部退货，累计退货数量校验，超退返回 `OVER_RETURN`。
- 库存按原发货成本回库并重算移动平均成本，写入 `sales_return` 库存流水。
- 冲收入/销项税/应收，同时回库存/冲成本，生成 `sales_return` 自动凭证。
- 贷项单自动冲原发票未收金额，超出部分保留为客户贷项（`open`）。
- 发票增加已冲贷项金额，未收金额和状态扣减 credited（`paid` 前端显示“已结清”）。
- 期间外币重估按扣减 credited 后的未收金额计算，已全额冲减的发票不再重估。
- 退货/贷项单 API、SDK、OpenAPI 和前端页面同步；权限 `sales.return.read/write`。
- Stage 3H 真实 HTTP API 集成测试和前端完整度检查。
- API 测试命令：`pnpm test:api:stage3h`（写入本地开发库并消耗数据，完整回归请使用干净数据库）。

### Stage 3I 采购退货与应付贷项单

- 按原收货行部分/全部退货，累计退货数量校验，超退返回 `OVER_RETURN`。
- 库存按原采购成本出库并重算移动平均成本，写入 `purchase_return` 库存流水。
- 冲应付/进项税/库存，生成 `purchase_return` 自动凭证。
- 贷项单自动冲原应付发票未付金额，超出部分保留为供应商贷项（`open`）；已付款发票退货不减少 `credited_amount`。
- 发票增加已冲贷项金额，未付金额和状态扣减 credited（`paid` 前端显示“已结清”）。
- 期间外币重估按扣减 credited 后的未付金额计算，已全额冲减的发票不再重估。
- 退货/贷项单 API、SDK、OpenAPI 和前端页面同步；权限 `purchase.return.read/write`。
- Stage 3I 真实 HTTP API 集成测试和前端完整度检查。
- API 测试命令：`pnpm test:api:stage3i`（写入本地开发库并消耗一个干净年度，完整回归请使用干净数据库）。

### Stage 3J 贷项抵用与退款

- 销售退货贷项可手工抵同客户其他应收发票，采购退货贷项可抵同供应商应付发票，支持部分/多次/多张抵用。
- 抵用按贷项剩余原币/本位币比例计算，更新发票 `credited_amount`、未收金额和状态；抵用为子账操作，不生成凭证。
- 贷项单增加 `refunded_amount`、`refunded_base_amount`，余额口径为 `amount - applied - refunded`。
- 客户/供应商退款支持银行/现金、部分/多次退款；外币退款按退款日汇率确认现金本位币和汇兑损益，生成 `credit_note_refund` 凭证。
- 退款受期间关账控制，关账期间返回 `PERIOD_CLOSED` 并整体回滚；退款不修改发票 `credited_amount`。
- 贷项详情返回抵用/退款历史，发票详情返回 `credit_note_allocations`；候选发票按同组织/往来单位/币种/未结清过滤。
- 新增权限 `finance.credit_note.apply`、`finance.credit_note.refund`；API、SDK、OpenAPI 和前端同步。
- 抵用/退款并发通过贷项行锁串行化，余额和本位币不变量不被破坏。
- Stage 3J 真实 HTTP API 集成测试和前端完整度检查。
- API 测试命令：`pnpm test:api:stage3j`（写入本地开发库并消耗两个干净未来年度：关账回滚 + 汇兑重估，完整回归请使用干净数据库）。

### Stage 3K 收付款反核销

- 对已核销/部分核销的收付款按发票整行反核销，支持一次选择一张或多张发票；反核销后删除原核销行并恢复收付款已核销金额、状态和发票已收/已付金额、未结清金额、状态。
- 反核销记录保留原核销行 ID、原币金额、收付款本位币金额、发票本位币金额、反核销日期、原因和创建人；收付款详情返回 `allocations` 与 `reversals`，发票详情返回 `payment_allocation_reversals`。
- 发票状态按 `paid_amount + credited_amount` 重算：贷项已冲减的发票反核销后可能从 `paid` 回到 `partially_paid`；反核销不修改贷项单、贷项金额或贷项抵用记录。
- 该核销行对应的已实现汇兑结算逐笔生成反方向 `fx_settlement_reversal` 凭证，原汇兑结算和原凭证保留；反核销记录返回 `fx_reversal_voucher_codes`，每个已反核销汇兑结算凭证一项。无汇兑结算时只做子账反核销，不生成凭证。
- 反核销日期默认当天，不能早于收付款日期，且必须落在 open 期间；原因必填；请求内发票不能重复。关账期间返回 `PERIOD_CLOSED` 并整体回滚，收付款、发票、核销和凭证均不产生部分变更。
- 新增权限 `finance.payment.reverse`；API、SDK、OpenAPI 和前端同步。并发反核销通过收付款行锁串行化，同一发票只会成功一次。
- Stage 3K 真实 HTTP API 集成测试和前端完整度检查。
- API 测试命令：`pnpm test:api:stage3k`（写入本地开发库并消耗两个干净未来年度：有/无汇兑结算的关账回滚，完整回归请使用干净数据库）。

### Stage 4A 资金操作幂等

- 对会产生资金/库存副作用的 POST 接口支持 `Idempotency-Key`：同一租户 + 用户 + key + method + path + 相同请求体只执行一次，重复请求回放首次响应并返回 `Idempotency-Replayed: true`。
- 受保护的 9 个端点：
  - `POST /api/v1/finance/credit-notes/:id/allocations`
  - `POST /api/v1/finance/credit-notes/:id/refunds`
  - `POST /api/v1/finance/payments`
  - `POST /api/v1/finance/payments/:id/allocate`
  - `POST /api/v1/finance/payments/:id/unallocate`
  - `POST /api/v1/sales/orders/:id/ship`
  - `POST /api/v1/purchase/orders/:id/receive`
  - `POST /api/v1/sales/shipments/:id/returns`
  - `POST /api/v1/purchase/receipts/:id/returns`
- Key 去空白后 8–128 字符，允许 `A-Z a-z 0-9 . _ : -`；作用域含实际请求路径（资源 ID 不同即视为不同操作）。
- 默认 TTL 24 小时，过期 key 可重新使用；API 进程每小时清理过期记录（`IDEMPOTENCY_CLEANUP_INTERVAL`）。
- Header 默认可选（`IDEMPOTENCY_REQUIRED=false`），旧客户端不带 key 仍可提交；强制模式（`true`）下缺少 key 返回 400 `IDEMPOTENCY_KEY_REQUIRED`。
- 错误码：400 `IDEMPOTENCY_KEY_REQUIRED` / `IDEMPOTENCY_KEY_INVALID`；409 `IDEMPOTENCY_CONFLICT`（已完成记录 + 同 key 不同请求）、`IDEMPOTENCY_IN_PROGRESS`（同 key 请求仍在执行，含不同 payload）、`IDEMPOTENCY_RESPONSE_UNAVAILABLE`（首次响应超过 4 MB 未保存）；5xx/401/403/408/429 标记失败，允许同 key 修正后重试。
- 前端 6 个视图（收付款、贷项单、销售订单、采购订单、发货、采购收货）打开提交弹窗时用 `newIdempotencyKey()` 生成 key（优先 `crypto.randomUUID`，非 HTTPS 环境回退 `getRandomValues`），通过 SDK 传递；成功后清空；网络/5xx/401/403/408/429 及幂等冲突/进行中保留 key，其余 4xx 旋转新 key；关闭弹窗时重新生成。
- API 测试命令：`pnpm test:api:stage4a`（写入本地开发库，完整回归请使用干净数据库）。
- 已知限制：key 默认可选；幂等记录明文保存响应体并保留 24 小时；超过 4 MB 的响应无法回放；清理任务运行在 API 进程内；不覆盖消息队列/Outbox 重试、GET 查询和客户端自动重试 UI。

### Stage 4B 审批流与职责分离

- 首期覆盖销售订单和采购订单：按单据类型、组织、金额阈值（本位币）和优先级匹配审批流程，支持 `always` / `amount_gte` 条件。
- 流程包含顺序步骤，每步指定角色或用户审批人；审批动作 append-only，记录步骤、审批人、意见和时间。
- 提交时匹配流程则创建 `pending` 请求，订单保持 `submitted`；最后一步通过后订单进入 `approved`；拒绝后订单回到 `draft`；取消订单会同时取消 pending 请求。
- 无匹配流程时保持原有直审行为：提交后由有权限用户直接审批，不受审批流影响。
- 禁止自批：申请人的用户步骤在创建/推进时自动跳过并写入 `skip` 审计，审批时服务端再次校验；若所有步骤均为申请人本人，提交返回 409 `APPROVAL_NO_APPROVER` 并将订单补偿回 `draft`。超级管理员可越过步骤审批人限制（角色或指定用户），但仍不能审批自己的申请。
- 角色步骤按 `erp.user_roles` 校验；角色下无其他可用用户时请求可能无人可批，需要管理员调整角色或流程。
- 新增权限：`system.approval.read`（流程/待办/历史）、`system.approval.write`（流程配置）、`system.approval.act`（预留）。订单审批仍要求 `sales.order.approve` / `purchase.order.approve`。
- 端点：
  - `GET/POST /api/v1/system/approval-flows`、`GET/PUT/DELETE /api/v1/system/approval-flows/:id`、`POST /api/v1/system/approval-flows/:id/active`
  - `GET /api/v1/approvals/pending`、`GET /api/v1/approvals/requests`、`GET /api/v1/approvals/requests/:id`
  - `POST /api/v1/sales/orders/:id/approve|reject`、`POST /api/v1/purchase/orders/:id/approve|reject`
- 流程已有审批请求（含历史）时禁止编辑/删除，返回 409 `FLOW_IN_USE`；需要调整时新建流程替代。待办只返回当前步骤匹配当前用户/角色或超级管理员的请求，并排除申请人本人。
- API 测试命令：`pnpm test:api:stage4b`。脚本会先 DROP/CREATE 专用库 `mlf_erp_stage4b_test` 并执行 migrate/seed/demo，因此可重复运行；不要与开发库混用，完整干净库回归请使用独立的干净数据库。
- 已知限制：首期仅订单；跨模块提交/审批/拒绝不是单事务，使用补偿和错误日志，极端情况需人工核对；不支持并行/会签/委托/升级/通知/流程版本；角色步骤可能无人可批；无审批 SLA。

### Stage 4B-2A 贷项退款审批

- 贷项退款可匹配 `credit_note_refund` 审批流：先创建 `pending_approval` 退款行和审批请求，审批通过前不改变贷项余额、不生成 GL 凭证；无匹配流程时保持原有立即退款（200 贷项详情）行为。
- 匹配流程的退款请求返回 202：
  `{status:"pending_approval", credit_note_id, credit_note_code, refund_id, refund_code, amount, currency, approval_pending:true}`；贷项详情 `refunds` 显示待审批行（`voucher_code` 为空）。
- 同一贷项单同一时间最多一个待审批退款（部分唯一索引），重复申请返回 409 `REFUND_APPROVAL_PENDING`；拒绝后同一贷项单可重新申请。
- 新增通用审批动作端点（权限 `system.approval.act`，仅对已注册执行器的单据类型生效）：
  - `POST /api/v1/approvals/requests/:id/approve`：body `{comment?}`；非最后一步保持 `pending` 不执行；最终通过后执行退款。
  - `POST /api/v1/approvals/requests/:id/reject`：body `{comment}`（必填）；执行拒绝执行器。
  - `POST /api/v1/approvals/requests/:id/execute`：仅 `approved` 且未执行时重试执行；已执行重复调用幂等返回当前请求。
  - `POST /api/v1/approvals/requests/:id/cancel`：body `{comment}`（必填）；取消 `pending`、审批通过但执行失败（`approved + execution_status=failed`）或取消失败（`cancelled + execution_status=failed`，重试不重复写 `cancel` 动作）的请求，请求转 `cancelled` 并记录 `cancel` 动作，执行器将退款行/反核销意图置 `cancelled`（无财务副作用）；其他状态返回 409 `INVALID_STATUS`。通用动作在请求级数据库锁内串行执行（含执行器），并发 `/execute` 与 `/cancel` 只有一个生效。
  - 未注册执行器的类型（订单）调用通用端点返回 400 `APPROVAL_EXECUTOR_NOT_FOUND`；订单仍使用 `/sales|purchase/orders/:id/approve|reject`。
- 退款执行：最终通过或立即退款时在事务内锁定退款/贷项单，按执行时点剩余金额重算本位币分摊，更新退款为 `posted`、写入 `voucher_code`、更新贷项余额并生成 `credit_note_refund` GL 凭证；执行失败整体回滚，退款保持 `pending_approval`，审批请求为 `approved` 且 `execution_status=failed`、`execution_error` 非空，HTTP 返回 200（不返回 5xx），之后调用 `/execute` 重试。
- 拒绝：退款行标记 `rejected`，贷项余额与 GL 不变；无凭证。执行失败可重试且不重复退款/凭证；`/execute` 幂等。
- 禁止自批：申请人不能审批自己的请求（403 `SELF_APPROVAL`）；仅申请人用户步骤时申请阶段返回 409 `APPROVAL_NO_APPROVER`；非当前步骤审批人返回 403 `NOT_APPROVER`；超级管理员可越过步骤审批人限制但不能自批。
- 审批请求 DTO 增加 `execution_status`（`none`/`executed`/`failed`）、`execution_error`、`executed_at`、`executed_by`；列表、详情、待办一致。流程配置支持单据类型“贷项退款”；SDK/OpenAPI 1.7.0/前端待办和贷项页同步。
- 典型错误：400 `APPROVAL_EXECUTOR_NOT_FOUND` / `REASON_REQUIRED`；403 `FORBIDDEN` / `NOT_APPROVER` / `SELF_APPROVAL`；409 `REFUND_APPROVAL_PENDING` / `REFUND_NOT_PENDING` / `NO_PENDING_APPROVAL` / `INVALID_STATUS` / `APPROVAL_NO_APPROVER`；401/404 沿用通用错误。
- API 测试命令：`pnpm test:api:stage4b2a`。脚本会 DROP/CREATE 专用库 `mlf_erp_stage4b2a_test`，执行 migrate/seed/demo 并在端口 18100 启动 API；完整干净库回归使用独立数据库运行 Stage 3B–4B2A。
- 已知限制：本阶段仅覆盖贷项退款；反核销、销售发货、采购收货、销售/采购退货和期间重开审批已分别由 Stage 4B-2B/4B-2C 接入。无申请人自行撤回/委托/并行/会签/通知/流程版本历史；审批通过后的执行是独立事务，失败可 `/execute` 重试或 `/cancel` 取消释放阻塞，余额不足/期间关闭时审批可先通过但执行失败；待审批预览金额可能因执行时余额变化而不同；退款仍为一次性终态，不支持反冲；通用审批动作仅单级顺序流程。

### Stage 4B-2B 收付款反核销审批

- 收付款反核销可匹配 `payment_unallocate` 审批流：先创建 `pending_approval` 反核销意图和审批请求，审批通过前不删除核销行、不恢复收付款/发票余额、不生成汇兑反核销凭证；无匹配流程时保持原有立即反核销（200 收付款详情）行为。
- 匹配流程的申请返回 202：
  `{status:"pending_approval", payment_id, payment_code, request_id, amount, currency, approval_pending:true}`；其中 `request_id` 是反核销意图 ID（审批请求 `document_id`），审批请求 `document_code` 为收付款编号。
- 同一收付款同一时间最多一个待审批反核销意图（部分唯一索引），重复反核销返回 409 `UNALLOCATE_APPROVAL_PENDING`；待审批期间对该收付款新增核销也返回 409 `UNALLOCATE_APPROVAL_PENDING`。拒绝/取消后解除阻塞，可重新申请或核销。
- 通用审批动作复用 `/approvals/requests/:id/approve|reject|execute|cancel` 与执行器注册表（`payment_unallocate`）：最终通过执行反核销事务，删除选中发票核销行、恢复收付款已核销金额/状态与发票已付金额/状态、按需生成 `fx_settlement_reversal` 凭证并标记意图 `executed`（记录 `executed_at/by`）；重复执行幂等。
- 拒绝将意图标记 `rejected`，不修改核销/发票/GL；拒绝后可重新申请或继续核销。
- 取消 `pending` 请求、审批通过但执行失败的请求，或取消执行器失败的请求（`POST /approvals/requests/:id/cancel`，body `{comment}` 必填）：请求转 `cancelled` 并记录 `cancel` 动作，意图标记 `cancelled`，不修改核销/发票/GL，解除收付款阻塞，可重新申请/核销；`approved/executed` 等状态取消返回 409 `INVALID_STATUS`。取消失败时请求保持 `cancelled/failed`，可再次 `/cancel` 重试（不重复写 `cancel` 动作、不改 `completed_at`）。
- 取消预检 `CancelGuard`：handler 在动作锁内、状态转换前调用执行器 `ValidateCancel`；反核销意图已 `executed`/`rejected` 或退款已 `posted`/`rejected` 时返回 409 `INVALID_STATUS` 且不改变请求，避免已执行财务数据对应的请求被取消。
- 执行失败（如 GL 期间关闭）整体回滚，核销/发票/凭证不变、意图保持 pending 并继续阻塞，审批请求为 `approved` 且 `execution_status=failed`、`execution_error` 非空，HTTP 返回 200；修复后调用 `/execute` 重试一次且不重复反核销/凭证，或通过 `/cancel` 放弃并释放阻塞。
- 串行化：通用审批动作在请求级 PostgreSQL 会话锁内执行（独立于应用主连接池的专用锁连接、进程内最多 8 个并行锁连接，关闭连接释放），锁内重读/校验请求；反核销事务内对审批意图行加锁并再次校验 `pending_approval`、在同一事务写入 `executed` 并读取收付款结果，提交后无额外状态写入/读取；并发 `/execute` 与 `/cancel` 只有一个成功，`cancelled` 请求绝不产生反核销或凭证。
- 202 待审批申请受 `Idempotency-Key` 保护：同 key 同体重放 202 且不新增意图/审批请求，同 key 异体返回 409 `IDEMPOTENCY_CONFLICT`。
- 禁止自批：申请人不能审批自己的请求（403 `SELF_APPROVAL`）；仅申请人用户步骤时申请阶段返回 409 `APPROVAL_NO_APPROVER`；非当前步骤审批人返回 403 `NOT_APPROVER`；超级管理员可越过步骤审批人限制但不能自批。
- 审批请求 DTO 的 `execution_status`（`none`/`executed`/`failed`）、`execution_error`、`executed_at`、`executed_by` 在列表、详情、待办一致；流程配置、待办页（含撤回申请/放弃执行/重试取消，取消失败提示“取消执行失败：...，请在详情中重试取消”）和收付款页支持 `payment_unallocate`，反核销返回 202 时提示“已提交反核销审批，审批通过后执行”；SDK/OpenAPI 1.8.0 同步。
- 典型错误：400 `REASON_REQUIRED` / `APPROVAL_EXECUTOR_NOT_FOUND`；403 `FORBIDDEN` / `NOT_APPROVER` / `SELF_APPROVAL`；409 `UNALLOCATE_APPROVAL_PENDING` / `UNALLOCATE_NOT_PENDING` / `NO_PENDING_APPROVAL` / `INVALID_STATUS` / `APPROVAL_NO_APPROVER` / `PERIOD_CLOSED` / `ALLOCATION_NOT_FOUND` / `IDEMPOTENCY_CONFLICT`；401/404 沿用通用错误。
- API 测试命令：`pnpm test:api:stage4b2b`。脚本会 DROP/CREATE 专用库 `mlf_erp_stage4b2b_test`，执行 migrate/seed/demo 并在端口 18101 启动 API（`TestStage4B2B` 共 19 个子测试）；完整干净库回归使用独立数据库运行 Stage 3B–4B2B。
- 已知限制：本阶段仅覆盖收付款反核销审批；销售发货、采购收货、销售/采购退货和期间重开审批已由 Stage 4B-2C 接入。反核销仍为按发票整行、不支持部分金额，不支持撤销/反向恢复；已反核销只能重新核销；审批通过后的执行是独立事务，失败可 `/execute` 重试或 `/cancel` 取消释放阻塞，取消失败可重试 `/cancel`；待审批期间阻塞该收付款新增核销，可能影响并行操作；通用审批动作仅单级顺序流程，无申请人自行撤回，审批动作串行化使用独立锁连接（进程内最多 8 个并行锁）直至执行完成。

### Stage 4B-2C 业务操作审批（发货/收货/退货/期间重开）

- 迁移 34：`approval_flows.document_type` / `approval_requests.document_type` 增加 `sales_shipment`、`purchase_receipt`、`sales_return`、`purchase_return`、`gl_period_reopen`、`cost_period_reopen`；新增通用操作意图表 `erp.approval_operation_requests`（payload、金额/本位币、原因、状态 `pending_approval/executed/rejected/cancelled`、同一 `(tenant_id, document_type, source_id)` 最多一个待审批意图的部分唯一索引）。Down 在存在意图行或 6 新类型审批数据时拒绝回滚。
- 6 类业务操作匹配启用流程时，先执行只读准备校验并创建 `pending_approval` 操作意图与审批请求，不产生任何业务/库存/发票/GL/期间副作用，返回 202 通用待审批响应：
  `{status:"pending_approval", document_type, document_code, source_id, request_id, amount, base_amount, currency, approval_pending:true}`。
  `request_id` 是操作意图 ID（审批请求 `document_id`），不是审批请求 ID。期间重开金额/本位币为 `0.0000`、币种 `CNY`、`document_code` 为 `YYYY-MM`。
- 无匹配流程保持原 201（发货/收货/退货）或 200（期间重开）行为与错误码，且不创建操作意图；GL 期间已 open 时保持 legacy 200 no-op 不创建意图，成本期间非 closed 保持 409 `CONFLICT`（原因/UUID 校验先于审批门）。
- 待审批期间同一源单据同类型再次申请返回 409 `SALES_SHIPMENT_APPROVAL_PENDING` / `PURCHASE_RECEIPT_APPROVAL_PENDING` / `SALES_RETURN_APPROVAL_PENDING` / `PURCHASE_RETURN_APPROVAL_PENDING` / `GL_PERIOD_REOPEN_APPROVAL_PENDING` / `COST_PERIOD_REOPEN_APPROVAL_PENDING`（无意图直接路径也由事务守卫阻塞）；拒绝/取消后解除阻塞并可重新申请。
- 通用审批 `/approvals/requests/:id/approve|reject|execute|cancel` 执行器以申请人身份/数据范围重放保存的 payload 执行一次原业务事务：发货（库存扣减、库存流水、应收发票、凭证、订单 `shipped`）、收货（库存增加/移动平均、应付发票、凭证、订单 `received`）、销售退货（`returned_qty`、库存回库、贷项单、发票冲减、凭证）、采购退货（`returned_qty`、库存出库/成本校验、贷项单、应付冲减、凭证）、GL 期间重开（期间 open、`reopened_by` 为申请人、反关账/FX 冲回凭证）、成本期间重开（期间 open、`reopened_by/reopen_reason`、差异冲回凭证）。业务仓储在同一事务内锁定并校验意图仍 pending、完成后置 `executed`；已执行重复 `/execute` 幂等。
- 拒绝/取消仅更新意图为 `rejected`/`cancelled`，无业务/库存/发票/GL/期间副作用；取消预检阻止取消已 executed/rejected 意图；`approved/failed` 请求可 `/cancel` 放弃并解除阻塞，取消失败重试机制沿用通用审批。
- 执行失败（如成本期间关闭导致发货/收货失败、GL 期间关闭导致成本差异冲回失败）整体回滚，意图保持 pending 并继续阻塞，审批请求为 `approved` + `execution_status=failed`、记录 `execution_error`、不写执行时间/人，HTTP 200；修复（重开成本/GL 期间）后 `/execute` 重试成功一次且不重复副作用，或 `/cancel` 取消。
- 幂等：6 个端点（含 `/finance/periods/:id/reopen`、`/inventory/cost-periods/:id/reopen`）均纳入 `Idempotency-Key` 保护；202 待审批同 key 同体重放不新增意图/审批请求，同 key 异体 409 `IDEMPOTENCY_CONFLICT`。
- 审计：申请写 `sales.shipment.create_request`、`purchase.receipt.create_request`、`sales.return.create_request`、`purchase.return.create_request`、`finance.period.reopen_request`、`inventory.cost_period.reopen_request`；无流程保留原 `*.create`/`finance.period.reopen`/`inventory.cost_period.reopen` 动作；审批动作写 `approval.request.approve/reject/execute/cancel`。
- 权限不变：发货 `sales.order.write`、收货 `purchase.order.write`、销售退货 `sales.return.write`、采购退货 `purchase.return.write`、GL 期间重开 `finance.period.close`、成本期间重开 `inventory.cost.close`；通用审批动作要求 `system.approval.act`。流程配置/待办、SDK/OpenAPI 1.9.0/前端 6 个相关页面同步：202 待审批时提示“已提交发货/收货/销售退货/采购退货/反关账/成本期间重开审批，审批通过后执行”并刷新，待办页支持新类型及重试/取消。
- 典型错误：400 `REASON_REQUIRED`/`BAD_REQUEST`/`APPROVAL_NO_APPROVER`（仅申请人步骤）；403 `FORBIDDEN`/`SELF_APPROVAL`/`NOT_APPROVER`；404 `NOT_FOUND`；409 6 个 `*_APPROVAL_PENDING`、`INVALID_STATUS`、`COST_PERIOD_CLOSED`、`PERIOD_CLOSED`、`IDEMPOTENCY_CONFLICT` 等。
- API 测试命令：`pnpm test:api:stage4b2c`。脚本 DROP/CREATE 专用库 `mlf_erp_stage4b2c_test`，migrate/seed/demo 后在端口 18102 启动 API，运行 `TestStage4B2C` 16 个顶层子测试；完整干净库回归使用独立数据库。
- 已知限制：仅支持单级顺序通用审批；无申请人自行撤回、委托、并行/会签、通知、流程版本、超时处理；整单申请不支持按行部分审批；已执行操作不可撤销/反冲；审批通过后执行是独立事务，准备时金额/成本/日期/汇率为快照、执行以事务内重算与校验为准，执行期间期间关闭/库存不足/成本或期间异常会使执行 `failed`（需修复后重试或取消）；待审批期间阻塞同源单据同类型操作，其他源单据/订单取消不受阻塞；通用审批动作在请求级数据库会话锁内串行（独立锁连接，进程内最多 8 并行），审批请求列表 N+1 既有性能限制未处理。

### Stage 4C-1 成本调整与存货对账

- 成本调整单：按仓库/物料调整移动平均成本，更新 `avg_cost`，写库存流水（`direction=adjust`、`biz_type=cost_adjustment`、数量 0），并在同一事务生成 GL 凭证。
- 调整单创建即过账，不提供编辑/删除/草稿；错误通过反向调整更正。调整日期不能晚于当天，原因必填，最多 100 行；库存为 0、负均价、无变化、重复仓库/物料返回 400 `ADJUSTMENT_INVALID`。
- 成本调整合计非零时生成平衡凭证：调增借 `inventory` 1405、贷 `cost_adjustment` 6402；调减反向。凭证类型/来源均为 `cost_adjustment`，来源为调整单。
- 合计为 0 的重分类不生成凭证，但仍校验调整日期所在期间；期间关闭返回 409 `PERIOD_CLOSED`，库存、流水、调整单和凭证整体回滚。
- `POST /api/v1/inventory/cost-adjustments` 支持 `Idempotency-Key`；重复提交回放首次响应，不重复调整或过账。创建写审计 `inventory.cost_adjustment.create`。
- 新增权限：`inventory.cost.read`（调整单/成本报表/对账）、`inventory.cost.write`（创建调整单）；迁移和 seed 为 admin 授权。
- 端点：
  - `GET/POST /api/v1/inventory/cost-adjustments`、`GET /api/v1/inventory/cost-adjustments/:id`
  - `GET /api/v1/inventory/valuation`：存货估值，金额 4 位、数量/均价 6 位，`total_value` 为筛选后全部行合计。
  - `GET /api/v1/inventory/cogs`：发货 COGS 明细，来源销售发货行，`total_cost` 为筛选后合计。
  - `GET /api/v1/inventory/reconciliation`：按组织返回库存估值、GL 1405 余额、差额和平衡状态，并返回总计。
- 对账口径：库存估值 = `Σ round(on_hand * avg_cost, 4)`；GL 余额 = 科目映射 `inventory` 的借-贷，统计 `posted`/`reversed` 的当前已过账总账（含未来日期凭证）；按调用者数据范围过滤。容差 0.01；存在负余额（`on_hand/reserved/available/avg_cost < 0`）时标记不平衡。
- 负库存策略：禁止负库存；`inventory_balances_non_negative` 约束保留，销售发货/采购退货可用量不足返回 409 `INSUFFICIENT_STOCK`，不提供“允许负库存”模式。
- 退货成本：销售退货按原发货行成本回库；采购退货按原收货成本出库。采购退货会使库存价值为负时返回 409 `COST_VALUATION_NEGATIVE`，不再把 `avg_cost` 静默截断为 0。全部退回后仍有正成本残差时返回 409 `COST_VARIANCE_RESIDUAL`，需先把剩余单位成本调整到原收货成本；否则库存数量为 0 但 GL 1405 保留残差。
- 接口测试：`pnpm test:api:stage4c`。脚本会 DROP/CREATE 专用库 `mlf_erp_stage4c_test` 并执行 migrate/seed/demo，可重复运行；不要与开发库混用，完整干净库回归请使用独立数据库。
- 已知限制：月结成本快照/期间锁账在 4C-2A，COGS 重算、差异结转和历史成本修复在 4C-2B；成本调整不接审批；GL 库存科目为租户+组织级，差异只能定位到组织；对账 `as_of` 只是报表时间戳，不支持历史期间快照；库存余额和 GL 当前已过账总账（含未来日期凭证）均纳入比较；测试库为单租户，租户隔离通过 `tenant_id` 和部门用户断言覆盖。

### Stage 4C-2A 月结成本快照与期间锁账

- 新增 `erp.inventory_cost_periods` / `inventory_cost_period_lines`（迁移 30），按月冻结租户级库存成本快照：期初、入库、出库、成本调整、期末数量/价值、净 COGS、GL 1405 期末余额、GL 6401 期间净发生额和存货/COGS 差异。
- `POST /api/v1/inventory/cost-periods/close` 幂等关闭当前或历史月份；同一期间重复关闭返回同一快照和明细，不重复写入。关闭前校验 GL 期间未关闭，GL 关闭返回 409 `PERIOD_CLOSED`；未来月份返回 400。
- 关闭后期间锁账：销售发货、采购收货、销售退货、采购退货、成本调整在事务内先检查成本期间，命中已关闭期间返回 409 `COST_PERIOD_CLOSED`，库存余额、流水、退货单、调整单和凭证均无副作用。
- `POST /api/v1/inventory/cost-periods/:id/reopen` 带原因重开（空原因 400 `REASON_REQUIRED`），重开后恢复库存反写；再次关闭按最新流水重建快照，不保留历史版本，不生成差异结转凭证。
- 库存流水日期口径统一为单据日期当天 12:00：销售发货 `shipment_date`、采购收货 `receipt_date`、销售/采购退货 `return_date`、成本调整 `adjustment_date`；历史 `now()` 流水不重算。
- 成本期间按 `occurred_at` 重建；行金额 4 位、数量 6 位；快照行满足 `closing_qty = opening_qty + inbound_qty - outbound_qty`、`closing_value = opening_value + inbound_value - outbound_value + adjustment_value`，表头为行合计。
- 新增权限 `inventory.cost.close`（关闭/重开）；读取期间快照沿用 `inventory.cost.read`。关闭/重开写审计 `inventory.cost_period.close/reopen`。
- 端点：
  - `GET /api/v1/inventory/cost-periods`：按年/状态列出期间，返回 `{items,total}`。
  - `GET /api/v1/inventory/cost-periods/:id`：表头 + 明细行。
  - `POST /api/v1/inventory/cost-periods/close`、`POST /api/v1/inventory/cost-periods/:id/reopen`。
- SDK `inventoryApi`、OpenAPI 1.5.0 和成本报表页“月结成本”页签同步；页面支持关闭、查看详情/明细、带原因重开和锁账提示。
- 接口测试：`pnpm test:api:stage4c2`。脚本 DROP/CREATE 专用库 `mlf_erp_stage4c2_test`，端口 18099，一次重置后运行 Stage 4C + 4C2 + 4C2B 三个套件。
- 已知限制：COGS 历史重算、历史成本修复和期间快照版本历史仍在后续阶段；需按月份顺序关闭成本期间，关闭较晚月份不会冻结较早的 open 月份（回填写入仍可发生）；关闭事务与已开始的库存写入之间没有共享锁，并发窗口内可能漏记快照；GL 库存科目仍为租户/组织级，期间明细按仓库/物料。

### Stage 4C-2B 成本差异结转与期间重开

- 迁移 31 为 `erp.inventory_cost_periods` 增加 `variance_amount`、`variance_voucher_code`、`reversal_voucher_code`。
- 关闭成本期间时，若 `|closing_value - gl_inventory_value| > 0.01`，在同一事务内自动生成平衡凭证并绑定期间：差额为负（GL 1405 高于库存估值）借 `cost_adjustment` 6402、贷 `inventory` 1405；差额为正时借贷相反。
- 差异凭证类型/来源为 `cost_period_variance`，来源单号 `CP-YYYY-MM`，凭证日期为期间月末；期间记录最近一次差异金额和凭证号。金额在 0.01 以内不生成凭证。
- 重开已关闭期间自动生成反向差异凭证：类型/来源 `cost_period_variance_reversal`，来源单号 `CP-YYYY-MM-R`，记录 `reversal_voucher_code`，同时把状态恢复为 `open`；原差异凭证保留。
- 再次关闭重新计算差异并生成新的差异凭证，清空 `reversal_voucher_code`；同一期间可保留多次关闭/重开的历史凭证，但当前仅暴露最近一次差异/冲回凭证号。
- 关闭幂等：已关闭期间重复关闭返回同一快照和差异凭证，不新增凭证或期间行。
- 差异结转后 GL 1405 与期间 `closing_value` 一致；重开后差异凭证与冲回凭证对 1405 的净影响为 0。
- API/SDK/OpenAPI/前端同步新增差异金额、差异凭证号和冲回凭证号；成本报表“月结成本”页签展示并提示结转/冲回。
- 接口测试：`TestStage4C2B` 7 个子测试覆盖负/正差异方向、重开冲回、再次关闭、幂等、零差异、权限和错误请求；脚本继续使用 `pnpm test:api:stage4c2`。
- 已知限制：COGS 差异仍只报告、不自动调整；差异凭证为租户级汇总，GL 库存科目仍为组织级；重开只冲回最近一次差异，历史差异/冲回凭证保留但不提供版本对比；历史 `now()` 库存流水不修复。

### Stage 4E 权限精细化

- 迁移 37：`tenants.permission_version`、`permissions.is_system`、`permissions.owner_tenant_id`（自定义权限归属租户，系统权限为 NULL）、字段策略表 `field_permissions` 与数据范围规则表 `data_scope_rules`；新增 `system.permission.read/write`、`system.field_policy.read/write`、`system.data_scope.read/write` 六个系统权限并授予 admin；回填 admin 全字段读写和已有模块权限角色的只读字段策略。Down 在存在自定义权限、字段策略或数据范围规则时拒绝回滚。
- 字段级权限：`internal/platform/fieldperm` 内置 17 个受保护字段（客商电话/邮箱/税号、物料条码、发票不含税/税额/含税及结算金额与增值税号/购方税号/销方税号、收付款金额/参考号、库存余额与估值平均成本、库存流水/出库成本/库存作业的单位成本与金额、成本调整/对账/成本期间金额、用户邮箱）；派生金额字段（本位币、已核销/未核销、已抵扣、汇率、成本行旧/新均价与价值、估值/COGS/对账/期间金额、库存作业成本金额、贷项单金额/抵用退款剩余及候选发票字段）归并到对应受保护字段一并过滤；默认拒绝，优先级为超级管理员 > 用户策略 > 角色策略（多角色取最宽 allow > mask > deny，写任一允许）> 组织策略 > 默认隐藏。
- 服务端执行 `internal/platform/fieldmw`：受保护 API 的 2xx JSON 响应在写出前过滤（`deny` 删除字段、`mask` 返回 `"***"`），幂等重放同样过滤，状态码/响应头保留；销售发货/退货与采购退货按限定 key 过滤成本与贷项金额（不误伤单据自身金额），审批请求响应与 `approval_request` 审计快照按 `document_type` 动态映射财务金额（`credit_note_refund`→发票含税金额、`payment_unallocate`→收付款金额）；受保护字段写路由（含收付款创建的金额与参考号）在进入 handler 前校验 `write_allowed`，未授权返回 403 `FIELD_WRITE_FORBIDDEN`（整单替换接口要求该资源全部受保护可写字段授权，避免省略清空敏感字段）；客商/物料/用户更新对不可见（mask/deny）字段的空值或 `"***"` 保持原值，避免脱敏值回写或隐藏字段被清空。
- 防侧信道：列表 `keyword` 搜索仅在字段读取策略为 `allow` 时匹配受保护列（客商电话/邮箱/税号、物料条码、发票增值税号、收付款参考号、用户邮箱），`mask/deny` 不参与匹配，避免 match/no-match 探测；`/system/audit-logs` 按 `resource_type`（含 `finance_credit_note`、`sales_shipment`/`sales_return`/`purchase_return`、`approval_request`）对应的字段访问策略过滤 `before_data`/`after_data` 快照；贷项单列表/详情/候选发票金额按 `finance.invoice` 字段策略过滤，贷项单退款参考号按 `finance.payment.reference` 策略过滤。
- 数据范围：`data_scope_rules` 支持按角色/用户/组织配置 `all/company/dept/self`，优先级为超级管理员 > 用户规则 > 角色规则（取最宽）> 主组织规则 > 主组织成员关系回退 > 默认 self；认证中间件每请求实时解析，变更下一次请求即生效（无需重新登录）。规则/预览/删除路径统一规范化 UUID；无主组织或公司祖先无法解析时 `dept/company` 回退 `self`（显式 `all` 保持 `all`），预览/生效范围与中间件执行结果一致；`POST /system/data-scope/preview` 返回受影响用户当前/预览范围，`GET /system/data-scope/users/:id` 返回生效范围、来源、角色、主组织与可访问组织；规则 upsert/delete 写审计日志（before/after）并提升权限版本。
- SDK 兼容性：`@mlf-erp/sdk` 保留既有 `authApi.logout(refreshToken)` 与 `authApi.changePassword({ old_password, new_password })` 签名，仅追加 `permission_version`/`field_access` 字段、权限版本状态机与新管理 API。
- 权限版本与前端同步：角色/用户/权限/字段策略/数据范围变更后递增租户 `permission_version`；受保护响应返回 `X-Permission-Version`（CORS 暴露该响应头），登录/刷新/`/auth/me` 返回 `permission_version` 与 `field_access`（每项含 `write_protected` 标记）。SDK 检测到版本变化自动调用 `/auth/me` 刷新权限、菜单与字段访问并提示“权限已更新”，无需重新登录；刷新回调可重入且失败保留待刷新版本重试，当前路由权限失效时跳转 403。
- 权限目录 CRUD 与角色-权限矩阵：自定义权限按 `owner_tenant_id` 租户隔离（列表/查找/更新/删除仅可见本租户与系统权限，角色授权校验可见权限码）；`POST/PUT/DELETE /system/permissions`（系统权限受保护返回 409 `SYSTEM_PERMISSION`，被引用删除返回 409 `PERMISSION_IN_USE`），`GET /system/role-permission-matrix`；新增 `GET /system/permission-subjects` 供字段策略/数据范围页面获取角色/用户/组织选项（任一 `system.field_policy.read`/`system.data_scope.read` 即可），不再依赖 `system.role/user/org.read`；权限矩阵路由与菜单支持 `system.role.read` 或 `system.permission.read`。
- 管理页面：权限目录、权限矩阵、字段策略、数据范围（规则 CRUD + 预览影响 + 用户生效范围/角色/主组织）；客商/物料/发票/收付款/贷项单/销售发货/销售退货/采购退货/库存余额/库存流水/调拨/盘点/成本调整/成本报表/用户页按 `field_access` 隐藏列与表单项，掩码值原样显示（`***`）且编辑时留空保持不变，物料列随权限刷新响应式更新，缺少受保护字段写权限时隐藏创建/编辑入口，缺少精确金额读取权限时禁用/隐藏创建、核销、抵用、退款及成本调整入口并说明原因（贷项单权限变化时关闭已打开的抵用/退款对话框，状态标签不依赖不可读金额）；`MasterDataCrud` 的禁用/启用仅需模块写权限，不受字段写权限影响。
- 新增错误码：403 `FIELD_WRITE_FORBIDDEN`、409 `SYSTEM_PERMISSION`、409 `PERMISSION_IN_USE`；SDK/OpenAPI 1.12.0 同步。
- 接口测试：`pnpm test:api:stage4e`（专用库 `mlf_erp_stage4e_test`、端口 18105）；覆盖字段目录/策略校验、默认隐藏与 allow/mask/deny、派生字段与审计快照过滤、关键字侧信道、用户/组织覆盖、写拒绝与授权、掩码/空值写回保持、真实幂等重放过滤、权限 CRUD/租户隔离/系统与引用保护/矩阵/类型保留、权限变更同 token 立即生效、数据范围预览/生效/回退/UUID 规范化/元数据/审计/版本、非法 UUID 400、仅数据范围读权限角色使用主体选项，及财务/库存/主数据/用户/审计字段级断言；`pnpm test:sdk:permission-version` 覆盖 SDK 版本刷新重入、失败重试、并发、重置/新会话切换（含高/低/相同版本替换、旧会话处理器失败后的新会话 pending 排空、应用内 `/auth/me` 回写版本）；前端 store 在 `loadMe` 校验会话 epoch、请求序号与版本单调性（含错误丢弃），在 token 切换时清空旧状态，登录切换清理在途 refresh；SDK 用 session generation 区分同会话刷新与会话切换：同会话并发 401 使用已刷新 token 重试一次，会话切换后忽略旧响应头/401 登出回调，`commitPermissionVersion` 保留刷新期间到达的更高 pending 版本；收付款核销/反核销与发票开票对话框在对应字段权限丢失时自动关闭并阻止提交（开票同时要求发票金额字段 `allow`），数据范围预览/生效范围查询丢弃过期响应。接口测试另覆盖销售发货/退货与采购退货的 API/审计限定 key 过滤，以及审批只读/操作和仅审计角色在默认拒绝与 mask 下的审批响应、动作响应与审计快照；迁移 37 另在预置 36 版角色/权限数据的临时库上验证仅通过迁移回填 admin 17 字段（含 `seller_tax_no`）与模块角色字段权限。
- 已知限制：字段目录为代码内置而非可视化自定义；受保护字段写校验针对整资源写路由，整单替换接口需授予全部受保护可写字段；自定义权限编码全局唯一（跨租户可见性隔离但同码冲突返回 409）；数据范围规则与字段策略每请求查询数据库（无缓存）；`fieldmw` 仅覆盖已登记资源的 API 响应；报表中心元数据/数据/导出由 Stage 4F-1 reporting 服务自行显式应用同一套字段策略（不依赖 `fieldmw` 路径映射）。非目标仍不含 ABAC/策略引擎、临时授权/委托、SSO/SCIM。

### Stage 4F-1 核心报表中心

- 迁移 38：新增系统权限 `report.read`（查看报表中心）与 `report.export`（导出报表）并授予已有 `admin` 角色；新增 7 个报表复合索引（销售发货/退货、采购收货/退货、应收应付账龄、库存流水、批次余额组织维度）。`cmd/seed` 与 `cmd/demo` 同步权限（`demo_viewer` 保持可用报表中心）。Down 无条件删除索引、角色授权与权限；本迁移无业务数据，无需拒绝回滚。
- 代码登记式 `internal/modules/reporting`（`domain`/`app`/`http`/`infra/postgres`），共 11 个报表 key：
  - 销售：`sales-summary` 销售汇总（月+客户，发货/退货净额）、`sales-detail` 销售明细（发货/退货行级）、`sales-gross-profit` 销售毛利（收入/成本/毛利/毛利率）。
  - 采购：`purchase-summary` 采购汇总（月+供应商）、`purchase-detail` 采购明细（收货/退货行级）。
  - 库存：`inventory-balance` 库存余额、`inventory-transactions` 库存流水、`inventory-aging` 库存库龄（批次行 + 非批次/无批次余额回退行，数量与价值合计与库存余额一致）。
  - 财务/对账：`ar-aging` 应收账龄、`ap-aging` 应付账龄（账龄桶 `current`/`1-30`/`31-60`/`61-90`/`90+`，按到期日）、`subledger-gl-reconciliation` 子账-总账对账（`ar`/`ap`/`inventory` 三行，容差 0.01 判定 `balanced`/`mismatch`）。
- 统一 API（`/api/v1`）：
  - `GET /reports` 目录、`GET /report-options` 筛选项（客户/供应商/仓库/物料，租户内 `keyword` 过滤）。
  - `GET /reports/:key` 元数据（参数、按字段权限过滤后的可见列、`exportable`）。
  - `GET /reports/:key/data` 分页数据（`page`/`page_size` 默认 1/20、上限 200；`totals` 为全部筛选结果合计；`items[].drilldown` 提供钻取）。
  - `GET /reports/:key/export?format=csv|xlsx` 同步导出全部筛选结果；需同时具备 `report.read` 与 `report.export`。
- 权限与口径：所有报表 SQL 按调用者数据范围（`all/company/dept/self`）过滤后再计算合计与分页；字段权限在元数据列、行值、合计与导出表头/行中统一应用（`deny` 完全省略、`mask` 返回 `"***"`），`sales-gross-profit` 成本/毛利/毛利率受 `inventory.transaction.amount` 保护，库存余额/库龄成本与价值受 `inventory.balance.avg_cost` 保护，流水/明细成本受 `inventory.transaction.unit_cost`/`amount` 保护，账龄金额受 `finance.invoice.total_amount` 保护，对账行按 `ar`/`ap`/`inventory` 分别保护。参数/日期/UUID/枚举/分页/格式非法返回 400 `BAD_REQUEST`，未知报表 404 `NOT_FOUND`，缺少权限 403 `FORBIDDEN`。
- 导出与审计：响应直接返回文件二进制（错误仍为标准 JSON 信封），带 `Content-Type`、`Content-Disposition: attachment; filename="report-<key>-<YYYYMMDD-HHMMSS>.*"`，经 `fieldmw` 保留 `X-Permission-Version`。数据行（不含表头/合计）上限 50,000，超出返回 400 `REPORT_EXPORT_TOO_LARGE`。CSV 为 UTF-8 BOM + RFC4180，并对以 `=`、`+`、`@`、Tab、CR 开头或以 `-` 开头的非纯数字文本前置 `'` 防公式注入（负数保持原样）；XLSX 为单工作表 `数据` 的最小 OOXML，使用 inline string 与 API 字符串一致。导出成功后写审计 `action=report.export`、`resource_type=report`、`resource_id=<report key>`、`after_data={report_key,format,params,row_count}`（不含数据行）。
- 前端与入口：新增 `/reports` 报表中心页面与菜单（`report.read`），支持分类/报表切换、动态筛选（日期/UUID 下拉/enum/关键字）、合计行、分页、钻取、导出按钮 loading 与无 `report.export` 禁用提示、空态/错误态/重试、请求序号丢弃过期响应、监听权限版本刷新目录/元数据/数据；具备 `finance.report.read` 时显示“财务报表 / VAT 汇总”复用入口（VAT 汇总与 `/finance/reports/*` 继续由既有模块提供，不在 4F-1 重复实现或新增导出）。`check-frontend` 同步静态断言。
- SDK 与契约：`@mlf-erp/sdk` 新增 `reportingApi.catalog/get/data/options/export` 与二进制下载（共享鉴权、401 刷新一次、会话 generation 隔离、权限版本头处理、导出错误按 JSON 信封解析为 `ApiError`）；OpenAPI 升至 1.13.0，新增 `/reports`、`/report-options`、`/reports/{key}`、`/reports/{key}/data`、`/reports/{key}/export` 路径与 `Report*` schema，全部受保护响应带 `X-Permission-Version`。
- 测试：`internal/modules/reporting/{domain,app,infra/postgres}` 与 `internal/platform/tabular` 单测；`pnpm test:api:stage4f`（专用库 `mlf_erp_stage4f_test`、端口 18107、`TestStage4F` 6 个子测试，含 2,000 条库存流水性能烟测与 `STAGE4F-PERF-%` 清理）；`pnpm test:sdk:permission-version` 覆盖二进制下载。干净库运行 `TestStage3|TestStage4` 共 23 个顶层测试全部通过。
- 已知限制（4F-2B / 4G 待后续）：保存视图、定时导出与 Worker、本地导出文件存储/下载、真实 Dashboard 指标已由 Stage 4F-2A 交付（见下节）；仍待后续的包括 VAT 汇总/财务报表导出扩展、AR/AP 发票行级明细与手工开票改造、S3/MinIO 对象存储与多主机共享存储、报表缓存/同步导出异步化优化。4F-1 口径限制保持：VAT 汇总/财务报表仅提供入口；账龄 `as_of` 仅按发票日期过滤并计算逾期天数，已付/已抵/重估金额使用当前发票表头状态，不回溯历史核销时点；对账 GL 中手工凭证与汇兑调整不进入业务子账公式，会以 `difference`/`mismatch` 显式呈现，且存货 GL 为全部已过账/已冲回凭证累计（不按日期截止）；CSV 公式防护会改变以危险字符开头的文本单元格（前加 `'`），XLSX/API 字符串保持原样；导出同步执行且最多 50,000 行，分页使用 OFFSET；`/report-options` 按租户返回，不额外按数据范围过滤。

### Stage 4F-2A 报表运营增强

- 迁移 39：新增 `erp.report_views`（保存视图）、`erp.report_schedules`（定时导出方案）、`erp.report_schedule_runs`（运行与文件元数据）三表及检查约束、唯一约束、`(tenant_id, schedule_id)` 复合外键（`ON DELETE CASCADE`）、`(schedule_id, scheduled_for) WHERE trigger='scheduled'` 部分唯一索引与查询索引；**无新权限码**（复用 `report.read`、`report.export` 及各模块读权限）。Down 仅删除三张新表，不触碰迁移 38 及既有业务数据；000039 Up 可重复执行。
- 保存视图：`/api/v1/report-views*`（`report.read`）只保存显式传入的非空参数，按报表参数白名单/类型/UUID/枚举/日期校验与规范化（`page`/`page_size`/未知参数 400）；摘要类报表（`sales-summary`、`sales-gross-profit`、`purchase-summary`）的 `start_date`/`end_date` 必须同时提供或同时省略（单边 400），未保存的日期在执行时按当前 UTC 应用滚动默认值。视图私有或共享只读：本人可见自己的全部视图与同租户共享视图，超管可管理同租户全部；共享视图其他用户 PUT/DELETE 返回 403，不可见/不存在 404；同 owner+report+name 重名 409。审计 `report.view.create/update/delete`。
- 定时方案与运行：`/api/v1/report-schedules*` 保存固定频率 `daily`/`weekly`/`monthly`（全部 UTC，`NextRun` 纯函数计算 `next_run_at`；`hour` 0–23、`minute` 0–59、weekly `day_of_week` 1–7、monthly `day_of_month` 1–28；禁用时 `next_run_at=null`），格式 `csv`/`xlsx`；仅所有者或超管可管理（其他用户 404）。写操作与 `run-now` 要求 `report.read` + `report.export`；`POST /report-schedules` 与 `POST /report-schedules/:id/run-now` 受 `Idempotency-Key` 保护。`run-now` 以当前方案快照入队 `trigger=manual`、`status=pending` 运行（202，不改 `next_run_at`，禁用方案也可执行）；运行历史分页；`GET /report-runs/:id/download` 仅运行所有者或超管，要求 `succeeded` 且文件存在，成功返回 `Content-Type`/`Content-Disposition`/`Content-Length` 二进制并经 `fieldmw` 保留 `X-Permission-Version`，错误返回 JSON 信封。审计 `report.schedule.create/update/delete/run`。
- Worker（`cmd/worker`）：独立进程按 `REPORT_WORKER_INTERVAL` 轮询、每批上限 `REPORT_WORKER_BATCH_SIZE`；事务内 `FOR UPDATE SKIP LOCKED` 认领到期方案与 `pending` 运行，认领时推进 `next_run_at`（不补跑错过周期，部分唯一索引防同一 `scheduled_for` 重复），并写入 `scheduled` 运行快照。执行时实时加载创建者的当前角色/权限/字段策略/数据范围（撤销 `report.read`/`report.export`、用户禁用/缺失/删除会失败并保留脱敏 `error_message`）；导出成功写入本地存储并记录 `storage_key`/文件名/类型/大小/行数，审计 `report.export` 在 `after_data` 中附加 `schedule_id`/`run_id`/`trigger`（不含数据行，审计失败不回滚）；失败按类别映射脱敏原因且不写文件。卡死 `running` 超过 `REPORT_RUN_STALE_AFTER` 标记为 `failed`；每方案仅保留最近 `REPORT_RUN_RETENTION` 条运行（`pending`/`running` 永不清理）；删除方案时先锁方案行再锁运行行并收集 `storage_key`，级联删除记录后 best-effort 清理文件（与 Worker 完成写入的竞态由 Worker 清理刚写入的文件）。Worker 收到 SIGINT/SIGTERM 时等待当前 tick 优雅退出；`DB_ENABLED=false` 报错退出。
- 本地存储与配置：新增 `internal/platform/storage/localfs`（原子写、key 防路径穿越、`Delete` 幂等、`storage.ErrNotFound`）与配置项：`REPORT_STORAGE_DIR`（默认 `dist/report-exports`，**API 与 Worker 必须指向同一共享目录**）、`REPORT_WORKER_INTERVAL`（默认 `30s`）、`REPORT_WORKER_BATCH_SIZE`（默认 `20`）、`REPORT_RUN_RETENTION`（默认 `30`）、`REPORT_RUN_STALE_AFTER`（默认 `15m`）。S3/MinIO 对象存储与多主机共享存储留待 4G。
- 真实 Dashboard：`GET /api/v1/dashboard/summary` 仅需登录（不新增权限码），在单个只读 `REPEATABLE READ` 事务中按租户与调用者数据范围（源表 `org_id`；库存预警经规则 `org_id` 关联）计算 UTC 当月销售订单/采购订单（非 cancelled 数量与本位币金额）、库存摘要（在库物料数/库存价值）、未处理库存预警数、财务摘要（未结应收/应付；本月收款/付款笔数及本位币金额）。无权限分区返回 `null`（有权限无数据返回 0/`"0.0000"` 对象）；`finance` 按 `finance.invoice.read` 与 `finance.payment.read` 返回对应子集；受保护金额按字段权限 `deny` 省略、`mask` 返回 `"***"`、`allow` 返回 4 位小数字符串（字段上下文缺失默认拒绝），计数不受字段策略影响。
- 前端与 SDK/OpenAPI：`ReportCenterView` 增加保存视图（列出/应用/保存/更新/切换共享/重命名/删除，共享只读，权限刷新重载，请求序号防过期响应）；新增 `/report-schedules`“定时导出”页面与菜单（`report.read`；列表、新建/编辑动态参数、启用/禁用、立即执行、运行记录分页与刷新、鉴权下载、删除；缺 `report.export` 时仅可读并提示）；`DashboardView` 接 `dashboardApi.summary()`（按返回分区渲染、隐藏/`***` 提示、空态、错误重试、刷新、请求序号）。SDK `reportingApi` 新增 `views/createView/updateView/deleteView/schedules/schedule/createSchedule/updateSchedule/deleteSchedule/runSchedule/scheduleRuns/downloadRun`，新增 `dashboardApi.summary()`；OpenAPI 升至 1.14.0（新增 8 个路径与 12 个 schema，全部受保护响应声明 `X-Permission-Version`，下载声明二进制媒体类型与 `Content-Disposition`，`Idempotency-Key` 头同步）。
- 测试：新增 localfs、NextRun、参数配对日期、视图/方案服务、Worker 执行/失败/恢复/保留/删除清理、Dashboard 权限/字段/范围、authmw actor 加载与幂等路径单测；`pnpm test:api:stage4f2`（专用库 `mlf_erp_stage4f2_test`、端口 18109、Worker 进程 `worker-stage4f2`、本地存储 `dist/stage4f2-exports`、`TestStage4F2` 5 个子测试）；干净库运行 `TestStage3|TestStage4` 共 24 个顶层测试全部通过；`pnpm test:api:stage4f` 锚定 `^TestStage4F$` 运行 4F-1 回归（6 个子测试）保持通过。
- 已知限制：Stage 4F-2B 仍待后续（VAT 汇总/财务报表导出扩展、AR/AP 发票行级明细/手工开票改造、报表目录/列数据库自定义、报表缓存/同步导出异步化/并发限流）；4G/4H 对象存储、多主机共享存储与运维加固留待后续。仅本地文件系统存储且 API 与 Worker 必须共享同一 `REPORT_STORAGE_DIR`，无 S3/MinIO、无 cron 表达式、无“上月/昨日”等相对日期模板、无按方案自定义时区（全部 UTC，不补跑错过周期，调度在认领时刻重算下次时间）；`fieldmw` 对受保护 2xx 响应统一内存缓冲，`/report-runs/:id/download` 响应体经其缓冲（受 50,000 行上限约束，单文件有界）；下载仅支持已成功且文件仍被保留的运行；`/report-options` 语义、报表口径/账龄/对账限制与 CSV 公式防护沿用 4F-1 不变；无新权限码。

### 工程与交付

- Monorepo 工作区与共享包。
- PostgreSQL 迁移、seed、Docker Compose。
- Dockerfile、GitHub Actions CI、SaaS/私有化发布模板。
- CI 包含单元测试、构建、Stage 3B/3C/3D/3E/3F/3G/3H/3I/3J/3K/4A/4B/4B-2A/4B-2B/4B-2C/4C/4C2/4C2B/4D1/4D2/4E 真实 PostgreSQL API 集成测试。
- OpenAPI 契约与模块文档。

## 下一步

- 银行/现金外币重估、跨币种核销、多本位币/合并报表折算。
- 价格协议、客户信用。
- 反核销的反向恢复、红字发票、账龄分析。
- 审批流扩展（并行审批、会签/或签、委托、超时提醒）、导入导出、附件。
- 登录限流、httpOnly Cookie 评估。
- Redis、MinIO、RabbitMQ 适配器。
- Outbox Worker、MRP/COGS 重算服务。
- 报表引擎、离线 License/安装器。
- OpenAPI 生成 SDK、前端 ESLint/Prettier、单元/E2E 测试。
