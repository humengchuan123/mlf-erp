# Stage 4F-1 核心报表中心 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 交付代码登记式核心报表中心：11 个核心报表（销售/采购/库存/账龄/子账-总账对账）、筛选分页钻取、字段权限/数据范围、CSV/XLSX 导出、报表中心前端、SDK/OpenAPI 1.13.0 与完整测试。

**Architecture:** 新增 `internal/modules/reporting`（domain 定义报表目录/列/参数字段保护元数据；app 负责参数解析、字段权限裁剪/脱敏、合计/导出编排；postgres 为每个报表提供专用 SQL 并复用 `scope.Filter`；http 提供统一目录/元数据/数据/导出/选项接口）。导出使用 `internal/platform/tabular` 内置 CSV/XLSX 生成器；报表中心 Vue 页面基于元数据动态渲染筛选/表格/合计/导出/钻取。迁移 38 仅添加两个系统权限与报表索引。

**Tech Stack:** Go 1.25 / Gin / pgx/v5 / shopspring/decimal；Vue 3 + Element Plus + TypeScript；OpenAPI 3；PowerShell 集成测试脚本；标准库 `encoding/csv`、`archive/zip`、`encoding/xml`（不新增第三方依赖）。

**Spec:** `docs/superpowers/specs/2026-12-31-stage-4f-1-core-reporting-design.md`

---

## 文件结构

- 迁移/权限
  - Create: `db/migrations/000038_reporting_core.up.sql`、`db/migrations/000038_reporting_core.down.sql`
  - Modify: `db/migrations/README.md:last-stage-line`、`cmd/seed/main.go:permissions`、`cmd/demo/main.go:demoViewerPermissions`
- reporting 模块
  - Create: `internal/modules/reporting/domain/report.go`（类型/错误/仓储接口/纯计算函数）
  - Create: `internal/modules/reporting/domain/catalog.go`（11 个目录项定义）
  - Create: `internal/modules/reporting/domain/report_test.go`
  - Create: `internal/platform/tabular/tabular.go`、`internal/platform/tabular/tabular_test.go`
  - Create: `internal/modules/reporting/app/query.go`、`internal/modules/reporting/app/access.go`、`internal/modules/reporting/app/service.go`
  - Create: `internal/modules/reporting/app/query_test.go`、`internal/modules/reporting/app/access_test.go`、`internal/modules/reporting/app/service_test.go`
  - Create: `internal/modules/reporting/app/fake_repository_test.go`
  - Create: `internal/modules/reporting/infra/postgres/repository.go`、`report_sales.go`、`report_purchase.go`、`report_inventory.go`、`report_finance.go`、`options.go`、`scope.go`
  - Create: `internal/modules/reporting/http/handler.go`
  - Modify: `cmd/api/main.go`（构造并注册 reporting handler）
- SDK / OpenAPI / 前端
  - Create: `packages/sdk/src/reporting.ts`
  - Modify: `packages/sdk/src/client.ts`（增加二进制下载能力，共享鉴权/401/版本逻辑）、`packages/sdk/src/index.ts`
  - Modify: `api/openapi.yaml`（1.13.0，新增报表接口与 schema）
  - Create: `apps/web/src/views/reporting/ReportCenterView.vue`
  - Modify: `apps/web/src/router/index.ts`、`apps/web/src/layouts/DefaultLayout.vue`、`scripts/test/check-frontend.mjs`
- 测试/脚本/文档
  - Create: `tests/api/stage4f_test.go`、`scripts/test/stage4f-api.ps1`
  - Modify: `package.json`（`test:api:stage4f`）
  - Modify: `README.md`、`docs/superpowers/plans/2026-11-25-audit-follow-up.md`、`docs/api/README.md`
  - Create: `docs/reports/2026-12-31-stage-4f-1-core-reporting.md`（验证完成后）

---

### Task 1: 迁移 38、权限种子与索引

**Files:**
- Create: `db/migrations/000038_reporting_core.up.sql`
- Create: `db/migrations/000038_reporting_core.down.sql`
- Modify: `db/migrations/README.md`
- Modify: `cmd/seed/main.go`（permissions 列表末尾）
- Modify: `cmd/demo/main.go`（demoViewerPermissions）

- [ ] **Step 1: 写迁移 up**

`db/migrations/000038_reporting_core.up.sql`：

```sql
INSERT INTO erp.permissions (code, name, module, type, description, is_system, owner_tenant_id) VALUES
    ('report.read', '查看报表中心', 'reporting', 'api', '', true, NULL),
    ('report.export', '导出报表', 'reporting', 'api', '', true, NULL)
ON CONFLICT (code) DO UPDATE
SET name = EXCLUDED.name,
    module = EXCLUDED.module,
    type = EXCLUDED.type,
    is_system = true,
    owner_tenant_id = NULL;

INSERT INTO erp.role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM erp.roles r
CROSS JOIN (VALUES ('report.read'), ('report.export')) AS p(code)
WHERE r.code = 'admin'
ON CONFLICT DO NOTHING;

CREATE INDEX IF NOT EXISTS sales_shipments_report_idx
    ON erp.sales_shipments (tenant_id, org_id, shipment_date);
CREATE INDEX IF NOT EXISTS sales_returns_report_idx
    ON erp.sales_returns (tenant_id, org_id, return_date);
CREATE INDEX IF NOT EXISTS purchase_receipts_report_idx
    ON erp.purchase_receipts (tenant_id, org_id, receipt_date);
CREATE INDEX IF NOT EXISTS purchase_returns_report_idx
    ON erp.purchase_returns (tenant_id, org_id, return_date);
CREATE INDEX IF NOT EXISTS finance_invoices_aging_idx
    ON erp.finance_invoices (tenant_id, org_id, invoice_type, due_date);
CREATE INDEX IF NOT EXISTS inventory_transactions_report_idx
    ON erp.inventory_transactions (tenant_id, org_id, occurred_at);
CREATE INDEX IF NOT EXISTS inventory_batch_balances_org_idx
    ON erp.inventory_batch_balances (tenant_id, org_id);
```

- [ ] **Step 2: 写迁移 down**

`db/migrations/000038_reporting_core.down.sql`：

```sql
DROP INDEX IF EXISTS erp.sales_shipments_report_idx;
DROP INDEX IF EXISTS erp.sales_returns_report_idx;
DROP INDEX IF EXISTS erp.purchase_receipts_report_idx;
DROP INDEX IF EXISTS erp.purchase_returns_report_idx;
DROP INDEX IF EXISTS erp.finance_invoices_aging_idx;
DROP INDEX IF EXISTS erp.inventory_transactions_report_idx;
DROP INDEX IF EXISTS erp.inventory_batch_balances_org_idx;

DELETE FROM erp.role_permissions
WHERE permission_code IN ('report.read', 'report.export');

DELETE FROM erp.permissions
WHERE code IN ('report.read', 'report.export');
```

- [ ] **Step 3: 同步 seed / demo / 迁移 README**

`cmd/seed/main.go` 的 `permissions` 切片追加：

```go
	{"report.read", "查看报表中心", "reporting", "api"},
	{"report.export", "导出报表", "reporting", "api"},
```

`cmd/demo/main.go` 的 `demoViewerPermissions` 追加：

```go
	"report.read",
	"report.export",
```

`db/migrations/README.md` 在 `000037_fine_grained_permissions` 条目后追加：

```markdown
- `000038_reporting_core`：新增 `report.read`、`report.export` 两个系统权限并授予 admin，补充销售/采购/库存/财务账龄/总账报表复合索引。Down 删除索引、角色授权与权限；无业务数据需拒绝回滚。
```

- [ ] **Step 4: 验证迁移（空库 up/down/up）**

```powershell
$c = docker compose -f deploy/compose/docker-compose.dev.yml ps -q postgres
docker exec $c psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS mlf_erp_stage4f_migtest WITH (FORCE);" -c "CREATE DATABASE mlf_erp_stage4f_migtest OWNER mlf;"
$env:APP_ENV='test'; $env:DB_ENABLED='true'; $env:DATABASE_URL='postgres://mlf:mlf@localhost:5432/mlf_erp_stage4f_migtest?sslmode=disable'
go run ./cmd/migrate -direction up
docker exec $c psql -U mlf -d mlf_erp_stage4f_migtest -Atc "SELECT version||':'||dirty FROM schema_migrations"
go run ./cmd/migrate -direction down -steps 1
docker exec $c psql -U mlf -d mlf_erp_stage4f_migtest -Atc "SELECT version||':'||dirty FROM schema_migrations; SELECT count(*) FROM erp.permissions WHERE code IN ('report.read','report.export');"
go run ./cmd/migrate -direction up
```

Expected: up 输出 `38:false`；down 输出 `37:false` 与 `0`；再次 up 输出 `38:false`。

- [ ] **Step 5: 提交**

```powershell
git add db/migrations/000038_reporting_core.up.sql db/migrations/000038_reporting_core.down.sql db/migrations/README.md cmd/seed/main.go cmd/demo/main.go
git commit -m "feat(stage-4f-1): add reporting permissions and indexes"
```

---

### Task 2: reporting 领域模型、目录定义与纯函数（TDD）

**Files:**
- Create: `internal/modules/reporting/domain/report.go`
- Create: `internal/modules/reporting/domain/catalog.go`
- Test: `internal/modules/reporting/domain/report_test.go`

- [ ] **Step 1: 写失败测试**

`internal/modules/reporting/domain/report_test.go`：

```go
package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestCatalogKeysAndDefinitions(t *testing.T) {
	items := Catalog()
	if len(items) != 11 {
		t.Fatalf("Catalog() len = %d, want 11", len(items))
	}
	want := []string{
		"sales-detail", "sales-gross-profit", "sales-summary",
		"purchase-detail", "purchase-summary",
		"inventory-aging", "inventory-balance", "inventory-transactions",
		"ap-aging", "ar-aging", "subledger-gl-reconciliation",
	}
	for i, key := range want {
		if items[i].Key != key {
			t.Fatalf("catalog[%d].Key = %q, want %q", i, items[i].Key, key)
		}
		def, ok := Lookup(key)
		if !ok || def.Key != key || len(def.Columns) == 0 {
			t.Fatalf("Lookup(%q) = %+v, %v", key, def, ok)
		}
	}
	if _, ok := Lookup("unknown"); ok {
		t.Fatal("Lookup(unknown) unexpectedly found")
	}
}

func TestColumnProtectionMetadata(t *testing.T) {
	salesDetail, _ := Lookup("sales-detail")
	protections := map[string]FieldRef{}
	for _, col := range salesDetail.Columns {
		if col.ProtectedBy != nil {
			protections[col.Key] = *col.ProtectedBy
		}
	}
	if protections["unit_cost"] != (FieldRef{Resource: "inventory.transaction", Field: "unit_cost"}) {
		t.Fatalf("unit_cost protection = %+v", protections["unit_cost"])
	}
	if protections["cost_amount"] != (FieldRef{Resource: "inventory.transaction", Field: "amount"}) {
		t.Fatalf("cost_amount protection = %+v", protections["cost_amount"])
	}
	recon, _ := Lookup("subledger-gl-reconciliation")
	for _, col := range recon.Columns {
		if col.Key == "subledger_amount" {
			if len(col.RowFields) != 3 {
				t.Fatalf("reconciliation row fields = %+v", col.RowFields)
			}
			if col.RowFields["ar"] != (FieldRef{Resource: "finance.invoice", Field: "total_amount"}) ||
				col.RowFields["inventory"] != (FieldRef{Resource: "inventory.balance", Field: "avg_cost"}) {
				t.Fatalf("reconciliation row fields = %+v", col.RowFields)
			}
			return
		}
	}
	t.Fatal("reconciliation subledger_amount column missing")
}

func TestPureCalculations(t *testing.T) {
	asOf := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		date   string
		days   int
		bucket string
	}{
		{"2027-01-05", 0, "0-30"},
		{"2026-12-01", 30, "0-30"},
		{"2026-11-30", 31, "31-60"},
		{"2026-11-01", 60, "31-60"},
		{"2026-10-31", 61, "61-90"},
		{"2026-10-02", 90, "61-90"},
		{"2026-10-01", 91, "90+"},
	}
	for _, tc := range cases {
		date, _ := time.Parse("2006-01-02", tc.date)
		days, bucket := AgeBucket(asOf, date)
		if days != tc.days || bucket != tc.bucket {
			t.Fatalf("AgeBucket(%s) = %d/%s, want %d/%s", tc.date, days, bucket, tc.days, tc.bucket)
		}
	}
	if got := MarginPercent(decimal.RequireFromString("100"), decimal.RequireFromString("25")); got != "25.00" {
		t.Fatalf("MarginPercent = %q, want 25.00", got)
	}
	if got := MarginPercent(decimal.Zero, decimal.RequireFromString("25")); got != "0.00" {
		t.Fatalf("MarginPercent zero revenue = %q, want 0.00", got)
	}
	if got := MarginPercent(decimal.RequireFromString("-100"), decimal.RequireFromString("-25")); got != "25.00" {
		t.Fatalf("MarginPercent negative = %q, want 25.00", got)
	}
	if ReconciliationStatus(decimal.RequireFromString("0.01")) != "balanced" {
		t.Fatal("0.01 difference should be balanced")
	}
	if ReconciliationStatus(decimal.RequireFromString("-0.02")) != "mismatch" {
		t.Fatal("-0.02 difference should be mismatch")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/modules/reporting/domain -count=1`
Expected: FAIL（未定义符号）。

- [ ] **Step 3: 实现 domain 类型与纯函数**

`internal/modules/reporting/domain/report.go`：

```go
package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrReportNotFound = errors.New("report not found")
	ErrInvalidInput    = errors.New("invalid report input")
	ErrExportTooLarge  = errors.New("report export too large")
)

const (
	ReconciliationTolerance = "0.01"
	ExportRowLimit          = 50000
)

type ParamType string

const (
	ParamTypeDate   ParamType = "date"
	ParamTypeUUID   ParamType = "uuid"
	ParamTypeString ParamType = "string"
	ParamTypeEnum   ParamType = "enum"
)

type ParamOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type ReportParam struct {
	Name         string        `json:"name"`
	Label        string        `json:"label"`
	Type         ParamType     `json:"type"`
	Required     bool          `json:"required"`
	DefaultValue string        `json:"default_value,omitempty"`
	Options      []ParamOption `json:"options,omitempty"`
}

type ColumnType string

const (
	ColumnTypeString   ColumnType = "string"
	ColumnTypeDate     ColumnType = "date"
	ColumnTypeDateTime ColumnType = "datetime"
	ColumnTypeInt      ColumnType = "int"
	ColumnTypeDecimal  ColumnType = "decimal"
	ColumnTypePercent  ColumnType = "percent"
	ColumnTypeStatus   ColumnType = "status"
)

type FieldRef struct {
	Resource string
	Field    string
}

type ColumnDef struct {
	Key         string               `json:"key"`
	Title       string               `json:"title"`
	Type        ColumnType           `json:"type"`
	Align       string               `json:"align"`
	Format      string               `json:"format,omitempty"`
	ProtectedBy *FieldRef            `json:"-"`
	RowFields   map[string]FieldRef  `json:"-"`
	Summable    bool                 `json:"-"`
}

type Drilldown struct {
	ReportKey string            `json:"report_key"`
	Params    map[string]string `json:"params"`
}

type ReportRow struct {
	Values    map[string]any
	Drilldown *Drilldown
}

type ReportData struct {
	Rows   []ReportRow
	Total  int
	Totals map[string]any
}

type ReportDefinition struct {
	Key         string
	Title       string
	Category    string
	Description string
	Params      []ReportParam
	Columns     []ColumnDef
}

type Query struct {
	StartDate  *time.Time
	EndDate    *time.Time
	AsOf       *time.Time
	CustomerID string
	SupplierID string
	PartnerID  string
	WarehouseID string
	MaterialID string
	DocType    string
	Direction  string
	BizType    string
	Keyword    string
	Page       int
	PageSize   int
}

type OptionItem struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type ReportOptions struct {
	Customers  []OptionItem `json:"customers"`
	Suppliers  []OptionItem `json:"suppliers"`
	Warehouses []OptionItem `json:"warehouses"`
	Materials  []OptionItem `json:"materials"`
}

type Repository interface {
	Query(ctx context.Context, filter scope.Filter, tenantID, key string, q Query, limit, offset int) (*ReportData, error)
	Options(ctx context.Context, tenantID, keyword string) (*ReportOptions, error)
}

var reconciliationTolerance = decimal.RequireFromString(ReconciliationTolerance)

// AgeBucket returns non-negative age days and the aging bucket label for date
// relative to asOf.
func AgeBucket(asOf, date time.Time) (int, string) {
	asOfDate := time.Date(asOf.Year(), asOf.Month(), asOf.Day(), 0, 0, 0, 0, time.UTC)
	startDate := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	days := int(asOfDate.Sub(startDate).Hours() / 24)
	if days < 0 {
		days = 0
	}
	switch {
	case days <= 30:
		return days, "0-30"
	case days <= 60:
		return days, "31-60"
	case days <= 90:
		return days, "61-90"
	default:
		return days, "90+"
	}
}

// MarginPercent formats gross margin percent with 2 decimals; zero revenue
// returns "0.00".
func MarginPercent(revenue, profit decimal.Decimal) string {
	if revenue.IsZero() {
		return "0.00"
	}
	return profit.Div(revenue).Mul(decimal.NewFromInt(100)).Round(2).StringFixed(2)
}

func ReconciliationStatus(difference decimal.Decimal) string {
	if difference.Abs().LessThanOrEqual(reconciliationTolerance) {
		return "balanced"
	}
	return "mismatch"
}
```

- [ ] **Step 4: 实现 catalog**

`internal/modules/reporting/domain/catalog.go` 按规格 §3.2 定义 11 个目录项；使用辅助构造器保持紧凑：

```go
package domain

import "sort"

var (
	refInvUnitCost = &FieldRef{Resource: "inventory.transaction", Field: "unit_cost"}
	refInvAmount   = &FieldRef{Resource: "inventory.transaction", Field: "amount"}
	refInvBalance  = &FieldRef{Resource: "inventory.balance", Field: "avg_cost"}
	refInvoiceAmt  = &FieldRef{Resource: "finance.invoice", Field: "total_amount"}
	reconFields    = map[string]FieldRef{
		"ar":        *refInvoiceAmt,
		"ap":        *refInvoiceAmt,
		"inventory": *refInvBalance,
	}
)

func col(key, title string, typ ColumnType, align string, summable bool, protected *FieldRef) ColumnDef {
	return ColumnDef{Key: key, Title: title, Type: typ, Align: align, Summable: summable, ProtectedBy: protected}
}

func textCol(key, title string) ColumnDef {
	return col(key, title, ColumnTypeString, "left", false, nil)
}

func dateCol(key, title string) ColumnDef {
	return col(key, title, ColumnTypeDate, "left", false, nil)
}

func intCol(key, title string) ColumnDef {
	return col(key, title, ColumnTypeInt, "right", true, nil)
}

func moneyCol(key, title string, protected *FieldRef) ColumnDef {
	return col(key, title, ColumnTypeDecimal, "right", true, protected)
}

func qtyCol(key, title string) ColumnDef {
	return col(key, title, ColumnTypeDecimal, "right", true, nil)
}

func enumParam(name, label string, options ...string) ReportParam {
	opts := make([]ParamOption, 0, len(options))
	for _, option := range options {
		opts = append(opts, ParamOption{Value: option, Label: option})
	}
	return ReportParam{Name: name, Label: label, Type: ParamTypeEnum, Options: opts}
}

func dateParam(name, label string) ReportParam {
	return ReportParam{Name: name, Label: label, Type: ParamTypeDate}
}

func uuidParam(name, label string) ReportParam {
	return ReportParam{Name: name, Label: label, Type: ParamTypeUUID}
}

func stringParam(name, label string) ReportParam {
	return ReportParam{Name: name, Label: label, Type: ParamTypeString}
}

func commonPageParams() []ReportParam {
	return nil
}

func definitions() []ReportDefinition {
	return []ReportDefinition{
		{
			Key: "sales-summary", Title: "销售汇总", Category: "销售",
			Description: "按月份与客户汇总销售发货与退货金额（本位币）。",
			Params: []ReportParam{
				dateParam("start_date", "开始日期"), dateParam("end_date", "结束日期"), uuidParam("customer_id", "客户"),
			},
			Columns: []ColumnDef{
				textCol("month", "月份"), textCol("customer_code", "客户编码"), textCol("customer_name", "客户名称"),
				intCol("shipment_count", "发货次数"),
				moneyCol("shipment_base_net", "发货不含税", nil), moneyCol("shipment_base_tax", "发货税额", nil), moneyCol("shipment_base_total", "发货含税", nil),
				intCol("return_count", "退货次数"),
				moneyCol("return_base_net", "退货不含税", nil), moneyCol("return_base_tax", "退货税额", nil), moneyCol("return_base_total", "退货含税", nil),
				moneyCol("net_sales_base", "净销售额", nil),
			},
		},
		{
			Key: "sales-detail", Title: "销售明细", Category: "销售",
			Description: "发货与退货行级明细，成本列受字段权限保护。",
			Params: []ReportParam{
				dateParam("start_date", "开始日期"), dateParam("end_date", "结束日期"),
				uuidParam("customer_id", "客户"), uuidParam("warehouse_id", "仓库"), uuidParam("material_id", "物料"),
				enumParam("doc_type", "单据类型", "shipment", "return"), stringParam("keyword", "关键字"),
			},
			Columns: []ColumnDef{
				dateCol("date", "日期"), textCol("doc_type", "类型"), textCol("doc_code", "单据号"), textCol("order_code", "订单号"),
				textCol("customer_code", "客户编码"), textCol("customer_name", "客户名称"),
				textCol("warehouse_code", "仓库编码"), textCol("warehouse_name", "仓库名称"),
				textCol("material_code", "物料编码"), textCol("material_name", "物料名称"),
				qtyCol("quantity", "数量"), moneyCol("unit_price", "单价", nil),
				moneyCol("base_net", "不含税金额", nil), moneyCol("base_tax", "税额", nil), moneyCol("base_gross", "含税金额", nil),
				col("unit_cost", "单位成本", ColumnTypeDecimal, "right", false, refInvUnitCost),
				moneyCol("cost_amount", "成本金额", refInvAmount),
			},
		},
		{
			Key: "sales-gross-profit", Title: "销售毛利", Category: "销售",
			Description: "按月份、客户、物料汇总净收入、成本、毛利与毛利率（本位币）。",
			Params: []ReportParam{
				dateParam("start_date", "开始日期"), dateParam("end_date", "结束日期"),
				uuidParam("customer_id", "客户"), uuidParam("material_id", "物料"),
			},
			Columns: []ColumnDef{
				textCol("month", "月份"), textCol("customer_code", "客户编码"), textCol("customer_name", "客户名称"),
				textCol("material_code", "物料编码"), textCol("material_name", "物料名称"),
				moneyCol("net_revenue_base", "净收入", nil),
				moneyCol("cost_base", "成本", refInvAmount),
				moneyCol("gross_profit_base", "毛利", refInvAmount),
				{Key: "gross_margin_pct", Title: "毛利率(%)", Type: ColumnTypePercent, Align: "right", Summable: true, ProtectedBy: refInvAmount},
			},
		},
		{
			Key: "purchase-summary", Title: "采购汇总", Category: "采购",
			Description: "按月份与供应商汇总采购收货与退货金额（本位币）。",
			Params: []ReportParam{
				dateParam("start_date", "开始日期"), dateParam("end_date", "结束日期"), uuidParam("supplier_id", "供应商"),
			},
			Columns: []ColumnDef{
				textCol("month", "月份"), textCol("supplier_code", "供应商编码"), textCol("supplier_name", "供应商名称"),
				intCol("receipt_count", "收货次数"),
				moneyCol("receipt_base_net", "收货不含税", nil), moneyCol("receipt_base_tax", "收货税额", nil), moneyCol("receipt_base_total", "收货含税", nil),
				intCol("return_count", "退货次数"),
				moneyCol("return_base_net", "退货不含税", nil), moneyCol("return_base_tax", "退货税额", nil), moneyCol("return_base_total", "退货含税", nil),
				moneyCol("net_purchase_base", "净采购额", nil),
			},
		},
		{
			Key: "purchase-detail", Title: "采购明细", Category: "采购",
			Description: "采购收货与退货行级明细，成本列受字段权限保护。",
			Params: []ReportParam{
				dateParam("start_date", "开始日期"), dateParam("end_date", "结束日期"),
				uuidParam("supplier_id", "供应商"), uuidParam("warehouse_id", "仓库"), uuidParam("material_id", "物料"),
				enumParam("doc_type", "单据类型", "receipt", "return"), stringParam("keyword", "关键字"),
			},
			Columns: []ColumnDef{
				dateCol("date", "日期"), textCol("doc_type", "类型"), textCol("doc_code", "单据号"), textCol("order_code", "订单号"),
				textCol("supplier_code", "供应商编码"), textCol("supplier_name", "供应商名称"),
				textCol("warehouse_code", "仓库编码"), textCol("warehouse_name", "仓库名称"),
				textCol("material_code", "物料编码"), textCol("material_name", "物料名称"),
				qtyCol("quantity", "数量"), moneyCol("unit_price", "单价", nil),
				moneyCol("base_net", "不含税金额", nil), moneyCol("base_tax", "税额", nil), moneyCol("base_gross", "含税金额", nil),
				col("unit_cost", "单位成本", ColumnTypeDecimal, "right", false, refInvUnitCost),
				moneyCol("cost_amount", "成本金额", refInvAmount),
			},
		},
		{
			Key: "inventory-balance", Title: "库存余额", Category: "库存",
			Description: "按仓库与物料展示当前库存数量、平均成本与库存价值。",
			Params: []ReportParam{
				uuidParam("warehouse_id", "仓库"), uuidParam("material_id", "物料"), stringParam("keyword", "关键字"),
			},
			Columns: []ColumnDef{
				textCol("warehouse_code", "仓库编码"), textCol("warehouse_name", "仓库名称"),
				textCol("material_code", "物料编码"), textCol("material_name", "物料名称"),
				qtyCol("on_hand", "在库数量"), qtyCol("reserved", "预留数量"), qtyCol("available", "可用数量"),
				moneyCol("avg_cost", "平均成本", refInvBalance),
				moneyCol("inventory_value", "库存价值", refInvBalance),
			},
		},
		{
			Key: "inventory-transactions", Title: "库存流水", Category: "库存",
			Description: "库存出入库流水明细，单位成本与金额受字段权限保护。",
			Params: []ReportParam{
				dateParam("start_date", "开始日期"), dateParam("end_date", "结束日期"),
				uuidParam("warehouse_id", "仓库"), uuidParam("material_id", "物料"),
				stringParam("biz_type", "业务类型"),
				enumParam("direction", "方向", "in", "out"), stringParam("keyword", "关键字"),
			},
			Columns: []ColumnDef{
				dateCol("date", "日期"), textCol("biz_type", "业务类型"), textCol("biz_code", "业务单号"), textCol("direction", "方向"),
				textCol("warehouse_code", "仓库编码"), textCol("warehouse_name", "仓库名称"),
				textCol("material_code", "物料编码"), textCol("material_name", "物料名称"),
				qtyCol("quantity", "数量"),
				col("unit_cost", "单位成本", ColumnTypeDecimal, "right", false, refInvUnitCost),
				moneyCol("amount", "金额", refInvAmount),
			},
		},
		{
			Key: "inventory-aging", Title: "库存库龄", Category: "库存",
			Description: "按仓库/物料/批次统计库龄分桶；非批次或缺少批次余额时按最近入库日回退。",
			Params: []ReportParam{
				dateParam("as_of", "截止日期"), uuidParam("warehouse_id", "仓库"), uuidParam("material_id", "物料"), stringParam("keyword", "关键字"),
			},
			Columns: []ColumnDef{
				textCol("warehouse_code", "仓库编码"), textCol("warehouse_name", "仓库名称"),
				textCol("material_code", "物料编码"), textCol("material_name", "物料名称"),
				textCol("batch_no", "批次号"), dateCol("receipt_date", "入库/起算日"), intCol("age_days", "库龄(天)"), textCol("bucket", "库龄区间"),
				qtyCol("on_hand", "在库数量"),
				moneyCol("avg_cost", "平均成本", refInvBalance),
				moneyCol("inventory_value", "库存价值", refInvBalance),
			},
		},
		{
			Key: "ar-aging", Title: "应收账龄", Category: "财务",
			Description: "按客户汇总未结清应收发票的账龄分桶（本位币）。",
			Params: []ReportParam{dateParam("as_of", "截止日期"), uuidParam("partner_id", "客户")},
			Columns: []ColumnDef{
				textCol("partner_code", "客户编码"), textCol("partner_name", "客户名称"), intCol("invoice_count", "发票数"),
				moneyCol("current", "未到期", refInvoiceAmt),
				moneyCol("days_1_30", "1-30天", refInvoiceAmt), moneyCol("days_31_60", "31-60天", refInvoiceAmt),
				moneyCol("days_61_90", "61-90天", refInvoiceAmt), moneyCol("days_90_plus", "90天以上", refInvoiceAmt),
				moneyCol("total_outstanding", "合计未结", refInvoiceAmt),
			},
		},
		{
			Key: "ap-aging", Title: "应付账龄", Category: "财务",
			Description: "按供应商汇总未结清应付发票的账龄分桶（本位币）。",
			Params: []ReportParam{dateParam("as_of", "截止日期"), uuidParam("partner_id", "供应商")},
			Columns: []ColumnDef{
				textCol("partner_code", "供应商编码"), textCol("partner_name", "供应商名称"), intCol("invoice_count", "发票数"),
				moneyCol("current", "未到期", refInvoiceAmt),
				moneyCol("days_1_30", "1-30天", refInvoiceAmt), moneyCol("days_31_60", "31-60天", refInvoiceAmt),
				moneyCol("days_61_90", "61-90天", refInvoiceAmt), moneyCol("days_90_plus", "90天以上", refInvoiceAmt),
				moneyCol("total_outstanding", "合计未结", refInvoiceAmt),
			},
		},
		{
			Key: "subledger-gl-reconciliation", Title: "子账-总账对账", Category: "对账",
			Description: "应收/应付/存货子账与总账科目余额对账；手工凭证与汇兑调整会以差额列示。",
			Params:   []ReportParam{dateParam("as_of", "截止日期")},
			Columns: []ColumnDef{
				textCol("account", "科目"), textCol("account_code", "科目编码"), textCol("account_name", "科目名称"),
				{Key: "subledger_amount", Title: "子账金额", Type: ColumnTypeDecimal, Align: "right", RowFields: reconFields},
				{Key: "gl_amount", Title: "总账金额", Type: ColumnTypeDecimal, Align: "right", RowFields: reconFields},
				{Key: "difference", Title: "差额", Type: ColumnTypeDecimal, Align: "right", RowFields: reconFields},
				{Key: "status", Title: "状态", Type: ColumnTypeStatus, Align: "left", RowFields: reconFields},
			},
		},
	}
}

var (
	catalogByKey map[string]ReportDefinition
	catalogOrder []ReportDefinition
)

func init() {
	items := definitions()
	categoryRank := map[string]int{"销售": 1, "采购": 2, "库存": 3, "财务": 4, "对账": 5}
	sort.SliceStable(items, func(i, j int) bool {
		if categoryRank[items[i].Category] != categoryRank[items[j].Category] {
			return categoryRank[items[i].Category] < categoryRank[items[j].Category]
		}
		return items[i].Key < items[j].Key
	})
	catalogOrder = items
	catalogByKey = make(map[string]ReportDefinition, len(items))
	for _, item := range items {
		catalogByKey[item.Key] = item
	}
}

func Catalog() []ReportDefinition {
	result := make([]ReportDefinition, len(catalogOrder))
	copy(result, catalogOrder)
	return result
}

func Lookup(key string) (ReportDefinition, bool) {
	def, ok := catalogByKey[key]
	return def, ok
}
```

- [ ] **Step 5: 运行 domain 测试**

Run: `go test ./internal/modules/reporting/domain -count=1`
Expected: PASS。

- [ ] **Step 6: 提交**

```powershell
git add internal/modules/reporting/domain
git commit -m "feat(stage-4f-1): add reporting domain catalog and calculations"
```

---

### Task 3: 通用 CSV/XLSX 表格导出器（TDD）

**Files:**
- Create: `internal/platform/tabular/tabular.go`
- Test: `internal/platform/tabular/tabular_test.go`

- [ ] **Step 1: 写失败测试**

`internal/platform/tabular/tabular_test.go`：

```go
package tabular

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"io"
	"strings"
	"testing"
)

func sampleTable() Table {
	return Table{
		Headers: []string{"单据号", "金额", "备注"},
		Rows: [][]string{
			{"SO-1", "12.3400", "含,逗号\"与换行\n"},
			{"SO-2", "***", "<tag>&"},
		},
		Totals: []string{"合计", "12.3400", ""},
	}
}

func TestWriteCSV(t *testing.T) {
	data, err := WriteCSV(sampleTable())
	if err != nil {
		t.Fatalf("WriteCSV error = %v", err)
	}
	if !bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV missing UTF-8 BOM")
	}
	reader := csv.NewReader(bytes.NewReader(data[3:]))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(records) != 4 {
		t.Fatalf("CSV records = %d, want 4", len(records))
	}
	if records[0][0] != "单据号" || records[1][2] != "含,逗号\"与换行\n" || records[3][0] != "合计" {
		t.Fatalf("CSV records = %#v", records)
	}
}

func TestWriteXLSX(t *testing.T) {
	data, err := WriteXLSX(sampleTable())
	if err != nil {
		t.Fatalf("WriteXLSX error = %v", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open xlsx zip: %v", err)
	}
	names := map[string]bool{}
	for _, file := range archive.File {
		names[file.Name] = true
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		if !names[name] {
			t.Fatalf("xlsx missing %s", name)
		}
	}
	for _, file := range archive.File {
		if file.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatalf("open sheet: %v", err)
		}
		raw, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatalf("read sheet: %v", err)
		}
		content := string(raw)
		if !strings.Contains(content, "单据号") || !strings.Contains(content, "12.3400") ||
			!strings.Contains(content, "合计") || !strings.Contains(content, "***") ||
			!strings.Contains(content, "&lt;tag&gt;&amp;") || !strings.Contains(content, `t="inlineStr"`) {
			t.Fatalf("sheet content missing expected inline strings: %s", content)
		}
		return
	}
	t.Fatal("sheet1.xml not found")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/platform/tabular -count=1`
Expected: FAIL（`Table`/`WriteCSV` 未定义）。

- [ ] **Step 3: 实现表格导出器**

`internal/platform/tabular/tabular.go`：

```go
package tabular

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"strings"
)

type Table struct {
	Headers []string
	Rows    [][]string
	Totals  []string
}

func WriteCSV(table Table) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	writer := csv.NewWriter(&buf)
	if err := writer.Write(table.Headers); err != nil {
		return nil, err
	}
	for _, row := range table.Rows {
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}
	if len(table.Totals) > 0 {
		if err := writer.Write(table.Totals); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func WriteXLSX(table Table) ([]byte, error) {
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)

	files := []struct {
		name    string
		content string
	}{
		{"[Content_Types].xml", contentTypesXML},
		{"_rels/.rels", rootRelsXML},
		{"xl/workbook.xml", workbookXML},
		{"xl/_rels/workbook.xml.rels", workbookRelsXML},
		{"xl/worksheets/sheet1.xml", buildSheetXML(table)},
	}
	for _, file := range files {
		writer, err := archive.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := writer.Write([]byte(file.content)); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildSheetXML(table Table) string {
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	rowIndex := 1
	writeRow := func(cells []string) {
		sheet.WriteString(fmt.Sprintf(`<row r="%d">`, rowIndex))
		for colIndex, cell := range cells {
			ref := fmt.Sprintf("%s%d", columnName(colIndex), rowIndex)
			sheet.WriteString(fmt.Sprintf(`<c r="%s" t="inlineStr"><is><t xml:space="preserve">`, ref))
			var escaped bytes.Buffer
			_ = xml.EscapeText(&escaped, []byte(cell))
			sheet.WriteString(escaped.String())
			sheet.WriteString(`</t></is></c>`)
		}
		sheet.WriteString(`</row>`)
		rowIndex++
	}
	writeRow(table.Headers)
	for _, row := range table.Rows {
		writeRow(row)
	}
	if len(table.Totals) > 0 {
		writeRow(table.Totals)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	return sheet.String()
}

func columnName(index int) string {
	index++
	var result strings.Builder
	for index > 0 {
		index--
		result.WriteByte(byte('A' + index%26))
		index /= 26
	}
	bytes := []byte(result.String())
	for i, j := 0, len(bytes)-1; i < j; i, j = i+1, j-1 {
		bytes[i], bytes[j] = bytes[j], bytes[i]
	}
	return string(bytes)
}

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`

const rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`

const workbookXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="数据" sheetId="1" r:id="rId1"/></sheets></workbook>`

const workbookRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
```

- [ ] **Step 4: 运行测试**

Run: `go test ./internal/platform/tabular -count=1`
Expected: PASS。

- [ ] **Step 5: 提交**

```powershell
git add internal/platform/tabular
git commit -m "feat(stage-4f-1): add csv and xlsx table writer"
```

---

### Task 4: 参数解析与字段权限过滤（TDD）

**Files:**
- Create: `internal/modules/reporting/app/query.go`
- Create: `internal/modules/reporting/app/access.go`
- Test: `internal/modules/reporting/app/query_test.go`
- Test: `internal/modules/reporting/app/access_test.go`

- [ ] **Step 1: 写 query 失败测试**

`internal/modules/reporting/app/query_test.go`：

```go
package app

import (
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

func TestResolveParamsDefaultsAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	def, _ := domain.Lookup("sales-summary")
	params, query, err := resolveParams(def, nil, now)
	if err != nil {
		t.Fatalf("resolveParams error = %v", err)
	}
	if params["start_date"] != "2026-12-01" || params["end_date"] != "2026-12-31" {
		t.Fatalf("default params = %v", params)
	}
	if query.Page != 1 || query.PageSize != 20 || query.StartDate == nil || query.EndDate == nil {
		t.Fatalf("default query = %+v", query)
	}

	if _, _, err := resolveParams(def, map[string]string{"start_date": "2026-12-31", "end_date": "2026-12-01"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("reversed range error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := resolveParams(def, map[string]string{"start_date": "bad"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad date error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := resolveParams(def, map[string]string{"customer_id": "not-a-uuid"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad uuid error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := resolveParams(def, map[string]string{"page_size": "201"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad page_size error = %v, want ErrInvalidInput", err)
	}
	upper := "11111111-2222-3333-4444-555555555555"
	params, query, err = resolveParams(def, map[string]string{"customer_id": " 11111111-2222-3333-4444-555555555555 "}, now)
	if err != nil || params["customer_id"] != upper || query.CustomerID != upper {
		t.Fatalf("uuid normalize params=%v query=%+v err=%v", params, query, err)
	}
}

func TestResolveParamsEnumsAndOptionalDates(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	detail, _ := domain.Lookup("sales-detail")
	_, query, err := resolveParams(detail, map[string]string{"doc_type": "shipment"}, now)
	if err != nil || query.DocType != "shipment" || query.StartDate != nil || query.EndDate != nil {
		t.Fatalf("sales detail query=%+v err=%v", query, err)
	}
	if _, _, err := resolveParams(detail, map[string]string{"doc_type": "receipt"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid sales doc_type error = %v", err)
	}
	purchaseDetail, _ := domain.Lookup("purchase-detail")
	_, query, err = resolveParams(purchaseDetail, map[string]string{"doc_type": "receipt", "direction": "in"}, now)
	if err != nil || query.DocType != "receipt" {
		t.Fatalf("purchase detail query=%+v err=%v", query, err)
	}
	transactions, _ := domain.Lookup("inventory-transactions")
	if _, _, err := resolveParams(transactions, map[string]string{"direction": "sideways"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid direction error = %v", err)
	}
	aging, _ := domain.Lookup("ar-aging")
	params, query, err := resolveParams(aging, nil, now)
	if err != nil || params["as_of"] != "2026-12-31" || query.AsOf == nil {
		t.Fatalf("aging defaults params=%v query=%+v err=%v", params, query, err)
	}
}
```

- [ ] **Step 2: 运行 query 测试确认失败**

Run: `go test ./internal/modules/reporting/app -run TestResolveParams -count=1`
Expected: FAIL（未定义 `resolveParams`）。

- [ ] **Step 3: 实现 query.go**

```go
package app

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

var defaultSummaryDateReports = map[string]bool{
	"sales-summary": true, "sales-gross-profit": true, "purchase-summary": true,
}

func resolveParams(def domain.ReportDefinition, raw map[string]string, now time.Time) (map[string]string, domain.Query, error) {
	now = now.UTC()
	today := now.Format("2006-01-02")
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	page, pageSize := 1, 20
	if value := strings.TrimSpace(raw["page"]); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 {
			return nil, domain.Query{}, domain.ErrInvalidInput
		}
		page = parsed
	}
	if value := strings.TrimSpace(raw["page_size"]); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 200 {
			return nil, domain.Query{}, domain.ErrInvalidInput
		}
		pageSize = parsed
	}

	normalized := make(map[string]string, len(def.Params)+2)
	normalized["page"] = strconv.Itoa(page)
	normalized["page_size"] = strconv.Itoa(pageSize)

	for _, param := range def.Params {
		value := strings.TrimSpace(raw[param.Name])
		switch param.Name {
		case "start_date", "end_date", "as_of":
			if value == "" {
				if param.Name == "as_of" {
					value = today
				} else if defaultSummaryDateReports[def.Key] {
					if param.Name == "start_date" {
						value = monthStart
					} else {
						value = today
					}
				}
			}
			if value != "" {
				if _, err := time.Parse("2006-01-02", value); err != nil {
					return nil, domain.Query{}, domain.ErrInvalidInput
				}
			}
			normalized[param.Name] = value
		case "customer_id", "supplier_id", "partner_id", "warehouse_id", "material_id":
			if value != "" {
				parsed, err := uuid.Parse(value)
				if err != nil {
					return nil, domain.Query{}, domain.ErrInvalidInput
				}
				value = parsed.String()
			}
			normalized[param.Name] = value
		case "doc_type":
			if value != "" {
				allowed := (def.Key == "sales-detail" && (value == "shipment" || value == "return")) ||
					(def.Key == "purchase-detail" && (value == "receipt" || value == "return"))
				if !allowed {
					return nil, domain.Query{}, domain.ErrInvalidInput
				}
			}
			normalized[param.Name] = value
		case "direction":
			if value != "" && value != "in" && value != "out" {
				return nil, domain.Query{}, domain.ErrInvalidInput
			}
			normalized[param.Name] = value
		case "keyword", "biz_type":
			if utf8.RuneCountInString(value) > 100 {
				return nil, domain.Query{}, domain.ErrInvalidInput
			}
			normalized[param.Name] = value
		default:
			normalized[param.Name] = value
		}
	}

	start, err := parseOptionalDate(normalized["start_date"])
	if err != nil {
		return nil, domain.Query{}, domain.ErrInvalidInput
	}
	end, err := parseOptionalDate(normalized["end_date"])
	if err != nil {
		return nil, domain.Query{}, domain.ErrInvalidInput
	}
	if start != nil && end != nil && start.After(*end) {
		return nil, domain.Query{}, domain.ErrInvalidInput
	}
	asOf, err := parseOptionalDate(normalized["as_of"])
	if err != nil {
		return nil, domain.Query{}, domain.ErrInvalidInput
	}

	query := domain.Query{
		StartDate: start, EndDate: end, AsOf: asOf,
		CustomerID: normalized["customer_id"], SupplierID: normalized["supplier_id"],
		PartnerID: normalized["partner_id"], WarehouseID: normalized["warehouse_id"],
		MaterialID: normalized["material_id"], DocType: normalized["doc_type"],
		Direction: normalized["direction"], BizType: normalized["biz_type"],
		Keyword: normalized["keyword"], Page: page, PageSize: pageSize,
	}
	return normalized, query, nil
}

func parseOptionalDate(value string) (*time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}
```

- [ ] **Step 4: 写 access 失败测试**

`internal/modules/reporting/app/access_test.go`：

```go
package app

import (
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

func TestVisibleColumnsAndFiltering(t *testing.T) {
	denyAll := fieldperm.BuildAccess(nil, fieldperm.Subject{UserID: "u1"})
	def, _ := domain.Lookup("sales-detail")
	columns := visibleColumns(denyAll, def)
	for _, col := range columns {
		if col.Key == "unit_cost" || col.Key == "cost_amount" {
			t.Fatalf("deny-all columns still contain %s", col.Key)
		}
	}
	if len(columns) == 0 {
		t.Fatal("deny-all should keep unprotected columns")
	}

	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: fieldperm.ReadDeny},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	row := domain.ReportRow{Values: map[string]any{
		"date": "2026-12-31", "doc_code": "SO-1", "unit_cost": "5.0000", "cost_amount": "10.0000",
	}}
	item := buildItem(access, columns, row)
	if item["doc_code"] != "SO-1" || item["unit_cost"] != fieldperm.MaskedValue {
		t.Fatalf("filtered item = %v", item)
	}
	if _, ok := item["cost_amount"]; ok {
		t.Fatalf("denied cost_amount still present: %v", item)
	}

	reconDef, _ := domain.Lookup("subledger-gl-reconciliation")
	reconColumns := visibleColumns(access, reconDef)
	reconRow := domain.ReportRow{Values: map[string]any{
		"account": "ar", "account_code": "1122", "account_name": "应收账款",
		"subledger_amount": "100.0000", "gl_amount": "100.0000", "difference": "0.0000", "status": "balanced",
	}}
	reconItem := buildItem(access, reconColumns, reconRow)
	if reconItem["subledger_amount"] != fieldperm.MaskedValue || reconItem["status"] != fieldperm.MaskedValue {
		t.Fatalf("masked reconciliation item = %v", reconItem)
	}
	inventoryRow := domain.ReportRow{Values: map[string]any{
		"account": "inventory", "account_code": "1405", "account_name": "库存商品",
		"subledger_amount": "100.0000", "gl_amount": "100.0000", "difference": "0.0000", "status": "balanced",
	}}
	inventoryItem := buildItem(access, reconColumns, inventoryRow)
	if inventoryItem["subledger_amount"] != fieldperm.MaskedValue || inventoryItem["status"] != fieldperm.MaskedValue {
		t.Fatalf("masked inventory reconciliation item = %v", inventoryItem)
	}

	totals := filterTotals(access, columns, map[string]any{
		"quantity": "2.000000", "base_net": "20.0000", "cost_amount": "10.0000", "unit_price": "10.0000",
	})
	if totals["quantity"] != "2.000000" || totals["base_net"] != "20.0000" {
		t.Fatalf("allowed totals = %v", totals)
	}
	if _, ok := totals["cost_amount"]; ok {
		t.Fatalf("denied cost_amount total still present: %v", totals)
	}
	if _, ok := totals["unit_price"]; ok {
		t.Fatalf("non-summable unit_price total present: %v", totals)
	}
}
```

- [ ] **Step 5: 运行 access 测试确认失败**

Run: `go test ./internal/modules/reporting/app -run TestVisibleColumnsAndFiltering -count=1`
Expected: FAIL（未定义 `visibleColumns`/`buildItem`/`filterTotals`）。

- [ ] **Step 6: 实现 access.go**

```go
package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

func requestAccess(ctx context.Context) fieldperm.Access {
	if access, ok := fieldperm.AccessFrom(ctx); ok {
		return access
	}
	return fieldperm.BuildAccess(nil, fieldperm.Subject{})
}

func visibleColumns(access fieldperm.Access, def domain.ReportDefinition) []domain.ColumnDef {
	result := make([]domain.ColumnDef, 0, len(def.Columns))
	for _, col := range def.Columns {
		if columnVisible(access, col) {
			result = append(result, col)
		}
	}
	return result
}

func columnVisible(access fieldperm.Access, col domain.ColumnDef) bool {
	if col.ProtectedBy != nil {
		return access.ReadMode(col.ProtectedBy.Resource, col.ProtectedBy.Field) != fieldperm.ReadDeny
	}
	if len(col.RowFields) > 0 {
		for _, ref := range col.RowFields {
			if access.ReadMode(ref.Resource, ref.Field) != fieldperm.ReadDeny {
				return true
			}
		}
		return false
	}
	return true
}

func rowGroupKey(row domain.ReportRow) string {
	value, _ := row.Values["account"].(string)
	return value
}

func columnFieldRef(col domain.ColumnDef, rowKey string) (domain.FieldRef, bool) {
	if col.ProtectedBy != nil {
		return *col.ProtectedBy, true
	}
	if len(col.RowFields) > 0 {
		ref, ok := col.RowFields[rowKey]
		return ref, ok
	}
	return domain.FieldRef{}, false
}

func buildItem(access fieldperm.Access, columns []domain.ColumnDef, row domain.ReportRow) map[string]any {
	item := make(map[string]any, len(columns)+1)
	rowKey := rowGroupKey(row)
	for _, col := range columns {
		value, ok := row.Values[col.Key]
		if !ok {
			continue
		}
		ref, protected := columnFieldRef(col, rowKey)
		if protected {
			switch access.ReadMode(ref.Resource, ref.Field) {
			case fieldperm.ReadDeny:
				continue
			case fieldperm.ReadMask:
				item[col.Key] = fieldperm.MaskedValue
				continue
			}
		}
		item[col.Key] = value
	}
	if row.Drilldown != nil {
		item["drilldown"] = row.Drilldown
	}
	return item
}

func filterTotals(access fieldperm.Access, columns []domain.ColumnDef, totals map[string]any) map[string]any {
	result := make(map[string]any)
	for _, col := range columns {
		if !col.Summable {
			continue
		}
		value, ok := totals[col.Key]
		if !ok {
			continue
		}
		if col.ProtectedBy != nil {
			switch access.ReadMode(col.ProtectedBy.Resource, col.ProtectedBy.Field) {
			case fieldperm.ReadAllow:
				result[col.Key] = value
			case fieldperm.ReadMask:
				result[col.Key] = fieldperm.MaskedValue
			}
			continue
		}
		if len(col.RowFields) > 0 {
			anyDeny, anyMask := false, false
			for _, ref := range col.RowFields {
				switch access.ReadMode(ref.Resource, ref.Field) {
				case fieldperm.ReadDeny:
					anyDeny = true
				case fieldperm.ReadMask:
					anyMask = true
				}
			}
			if anyDeny {
				continue
			}
			if anyMask {
				result[col.Key] = fieldperm.MaskedValue
				continue
			}
		}
		result[col.Key] = value
	}
	return result
}
```

- [ ] **Step 7: 运行 app 测试**

Run: `go test ./internal/modules/reporting/app -run 'TestResolveParams|TestVisibleColumns' -count=1`
Expected: PASS。

- [ ] **Step 8: 提交**

```powershell
git add internal/modules/reporting/app/query.go internal/modules/reporting/app/access.go internal/modules/reporting/app/query_test.go internal/modules/reporting/app/access_test.go
git commit -m "feat(stage-4f-1): add report parameter validation and field filtering"
```

---

### Task 5: 报表服务与导出编排（TDD）

**Files:**
- Create: `internal/modules/reporting/app/service.go`
- Create: `internal/modules/reporting/app/fake_repository_test.go`
- Test: `internal/modules/reporting/app/service_test.go`

- [ ] **Step 1: 写 fake repository 与 service 失败测试**

`internal/modules/reporting/app/fake_repository_test.go`：

```go
package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type fakeReportRepo struct {
	data     *domain.ReportData
	options  *domain.ReportOptions
	lastKey  string
	lastQ    domain.Query
	lastLim  int
	lastOff  int
}

func (f *fakeReportRepo) Query(_ context.Context, _ scope.Filter, _, key string, q domain.Query, limit, offset int) (*domain.ReportData, error) {
	f.lastKey, f.lastQ, f.lastLim, f.lastOff = key, q, limit, offset
	if f.data == nil {
		return &domain.ReportData{}, nil
	}
	return f.data, nil
}

func (f *fakeReportRepo) Options(_ context.Context, _, _ string) (*domain.ReportOptions, error) {
	if f.options == nil {
		return &domain.ReportOptions{}, nil
	}
	return f.options, nil
}
```

`internal/modules/reporting/app/service_test.go`：

```go
package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

func reportTestContext(access fieldperm.Access, permissions ...string) context.Context {
	ctx := auth.WithActor(context.Background(), auth.Actor{
		UserID: "u1", TenantID: "t1", Permissions: permissions,
	})
	return fieldperm.WithAccess(ctx, access)
}

func TestServiceDataAppliesPermissionsAndPagination(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"date": "2026-12-31", "doc_type": "shipment", "doc_code": "DN-1", "order_code": "SO-1",
				"customer_code": "CUS", "customer_name": "客户", "warehouse_code": "WH", "warehouse_name": "主仓",
				"material_code": "MAT", "material_name": "物料", "quantity": "2.000000", "unit_price": "10.0000",
				"base_net": "20.0000", "base_tax": "2.6000", "base_gross": "22.6000",
				"unit_cost": "5.0000", "cost_amount": "10.0000",
			},
		}},
		Total: 1,
		Totals: map[string]any{
			"quantity": "2.000000", "base_net": "20.0000", "base_tax": "2.6000",
			"base_gross": "22.6000", "cost_amount": "10.0000", "unit_price": "10.0000",
		},
	}}
	service := NewReportService(repo)
	service.now = func() time.Time { return now }
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: fieldperm.ReadDeny},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	ctx := reportTestContext(access, "report.read", "report.export")

	response, err := service.Data(ctx, "sales-detail", map[string]string{"page": "2", "page_size": "2"})
	if err != nil {
		t.Fatalf("Data error = %v", err)
	}
	if repo.lastKey != "sales-detail" || repo.lastLim != 2 || repo.lastOff != 2 {
		t.Fatalf("repo call key=%s limit=%d offset=%d", repo.lastKey, repo.lastLim, repo.lastOff)
	}
	if response.Total != 1 || response.Page != 2 || response.PageSize != 2 {
		t.Fatalf("response pagination = %+v", response)
	}
	if len(response.Items) != 1 || response.Items[0]["unit_cost"] != "***" {
		t.Fatalf("items = %v", response.Items)
	}
	if _, ok := response.Items[0]["cost_amount"]; ok {
		t.Fatalf("denied cost_amount present: %v", response.Items[0])
	}
	if response.Totals["cost_amount"] != nil {
		t.Fatalf("denied cost total present: %v", response.Totals)
	}
	for _, col := range response.Columns {
		if col.Key == "cost_amount" {
			t.Fatalf("denied column present: %+v", response.Columns)
		}
	}
	if response.Totals["quantity"] != "2.000000" {
		t.Fatalf("quantity total = %v", response.Totals)
	}
}

func TestServiceMetadataAndExport(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"warehouse_code": "WH", "warehouse_name": "主仓", "material_code": "MAT", "material_name": "物料",
				"on_hand": "10.000000", "reserved": "0.000000", "available": "10.000000",
				"avg_cost": "12.500000", "inventory_value": "125.0000",
			},
		}},
		Total: 1,
		Totals: map[string]any{
			"on_hand": "10.000000", "reserved": "0.000000", "available": "10.000000", "inventory_value": "125.0000",
		},
	}}
	service := NewReportService(repo)
	service.now = func() time.Time { return now }
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	ctx := reportTestContext(access, "report.read", "report.export")

	meta, err := service.Metadata(ctx, "inventory-balance")
	if err != nil || !meta.Exportable {
		t.Fatalf("Metadata = %+v, err=%v", meta, err)
	}
	if meta.Columns[0].Key == "" || len(meta.Columns) == 0 {
		t.Fatalf("metadata columns = %+v", meta.Columns)
	}
	for _, col := range meta.Columns {
		if col.Key == "avg_cost" || col.Key == "inventory_value" {
			// mask keeps column; ensure both remain
			goto found
		}
	}
	t.Fatal("masked avg_cost/inventory_value columns missing")
found:
	file, err := service.Export(ctx, "inventory-balance", "csv", nil)
	if err != nil {
		t.Fatalf("Export csv error = %v", err)
	}
	body := string(file.Body)
	if !strings.Contains(body, "库存价值") || !strings.Contains(body, "***") || strings.Contains(body, "125.0000") {
		t.Fatalf("masked CSV body = %s", body)
	}
	if file.RowCount != 1 || file.ContentType != "text/csv; charset=utf-8" || !strings.HasPrefix(file.Filename, "report-inventory-balance-") {
		t.Fatalf("export file = %+v", file)
	}
	xlsx, err := service.Export(ctx, "inventory-balance", "xlsx", nil)
	if err != nil || len(xlsx.Body) < 4 || !bytes.Equal(xlsx.Body[:2], []byte("PK")) {
		t.Fatalf("Export xlsx len=%d err=%v", len(xlsx.Body), err)
	}
	if _, err := service.Export(ctx, "inventory-balance", "pdf", nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid format error = %v", err)
	}
}

func TestServiceExportTooLarge(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{Total: domain.ExportRowLimit + 1}}
	service := NewReportService(repo)
	service.now = func() time.Time { return now }
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")
	_, err := service.Export(ctx, "sales-detail", "csv", nil)
	if !errors.Is(err, domain.ErrExportTooLarge) {
		t.Fatalf("Export over limit error = %v, want ErrExportTooLarge", err)
	}
}
```

- [ ] **Step 2: 运行 service 测试确认失败**

Run: `go test ./internal/modules/reporting/app -run TestService -count=1`
Expected: FAIL（未定义 `ReportService` 等）。

- [ ] **Step 3: 实现 service.go**

```go
package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tabular"
)

type CatalogItem struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

type Metadata struct {
	Key         string                `json:"key"`
	Title       string                `json:"title"`
	Category    string                `json:"category"`
	Description string                `json:"description"`
	Params      []domain.ReportParam  `json:"params"`
	Columns     []domain.ColumnDef    `json:"columns"`
	Exportable  bool                  `json:"exportable"`
}

type DataResponse struct {
	ReportKey   string               `json:"report_key"`
	Columns     []domain.ColumnDef   `json:"columns"`
	Items       []map[string]any     `json:"items"`
	Total       int                  `json:"total"`
	Page        int                  `json:"page"`
	PageSize    int                  `json:"page_size"`
	Totals      map[string]any       `json:"totals"`
	GeneratedAt time.Time            `json:"generated_at"`
}

type ExportFile struct {
	Filename    string
	ContentType string
	Body        []byte
	RowCount    int
	Params      map[string]string
	Format      string
}

type ReportService struct {
	repo domain.Repository
	now  func() time.Time
}

func NewReportService(repo domain.Repository) *ReportService {
	return &ReportService{repo: repo, now: time.Now}
}

func (s *ReportService) currentTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func (s *ReportService) Catalog() []CatalogItem {
	defs := domain.Catalog()
	items := make([]CatalogItem, 0, len(defs))
	for _, def := range defs {
		items = append(items, CatalogItem{Key: def.Key, Title: def.Title, Category: def.Category, Description: def.Description})
	}
	return items
}

func (s *ReportService) Metadata(ctx context.Context, key string) (*Metadata, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	def, ok := domain.Lookup(key)
	if !ok {
		return nil, domain.ErrReportNotFound
	}
	normalized, _, err := resolveParams(def, nil, s.currentTime())
	if err != nil {
		return nil, err
	}
	params := make([]domain.ReportParam, len(def.Params))
	copy(params, def.Params)
	for i := range params {
		params[i].DefaultValue = normalized[params[i].Name]
	}
	access := requestAccess(ctx)
	exportable := actor.IsSuperAdmin || actor.HasPermission("report.export")
	return &Metadata{
		Key: def.Key, Title: def.Title, Category: def.Category, Description: def.Description,
		Params: params, Columns: visibleColumns(access, def), Exportable: exportable,
	}, nil
}

func (s *ReportService) Data(ctx context.Context, key string, raw map[string]string) (*DataResponse, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	def, ok := domain.Lookup(key)
	if !ok {
		return nil, domain.ErrReportNotFound
	}
	now := s.currentTime().UTC()
	_, query, err := resolveParams(def, raw, now)
	if err != nil {
		return nil, err
	}
	data, err := s.repo.Query(ctx, scope.FromActor(ctx, actor.TenantID), actor.TenantID, key, query, query.PageSize, (query.Page-1)*query.PageSize)
	if err != nil {
		return nil, err
	}
	access := requestAccess(ctx)
	columns := visibleColumns(access, def)
	items := make([]map[string]any, 0, len(data.Rows))
	for _, row := range data.Rows {
		items = append(items, buildItem(access, columns, row))
	}
	totals := filterTotals(access, columns, data.Totals)
	if totals == nil {
		totals = map[string]any{}
	}
	return &DataResponse{
		ReportKey: key, Columns: columns, Items: items, Total: data.Total,
		Page: query.Page, PageSize: query.PageSize, Totals: totals, GeneratedAt: now,
	}, nil
}

func (s *ReportService) Export(ctx context.Context, key, format string, raw map[string]string) (*ExportFile, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	def, ok := domain.Lookup(key)
	if !ok {
		return nil, domain.ErrReportNotFound
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "csv" && format != "xlsx" {
		return nil, domain.ErrInvalidInput
	}
	now := s.currentTime().UTC()
	normalized, query, err := resolveParams(def, raw, now)
	if err != nil {
		return nil, err
	}
	data, err := s.repo.Query(ctx, scope.FromActor(ctx, actor.TenantID), actor.TenantID, key, query, domain.ExportRowLimit+1, 0)
	if err != nil {
		return nil, err
	}
	if data.Total > domain.ExportRowLimit || len(data.Rows) > domain.ExportRowLimit {
		return nil, domain.ErrExportTooLarge
	}
	access := requestAccess(ctx)
	columns := visibleColumns(access, def)
	items := make([]map[string]any, 0, len(data.Rows))
	for _, row := range data.Rows {
		items = append(items, buildItem(access, columns, row))
	}
	headers := make([]string, len(columns))
	for i, col := range columns {
		headers[i] = col.Title
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		row := make([]string, len(columns))
		for i, col := range columns {
			if value, ok := item[col.Key]; ok {
				row[i] = fmt.Sprint(value)
			}
		}
		rows = append(rows, row)
	}
	totalsMap := filterTotals(access, columns, data.Totals)
	totalsRow := make([]string, len(columns))
	for i, col := range columns {
		if i == 0 {
			totalsRow[i] = "合计"
			continue
		}
		if !col.Summable {
			continue
		}
		if value, ok := totalsMap[col.Key]; ok {
			totalsRow[i] = fmt.Sprint(value)
		}
	}
	table := tabular.Table{Headers: headers, Rows: rows, Totals: totalsRow}
	var body []byte
	var contentType string
	if format == "csv" {
		body, err = tabular.WriteCSV(table)
		contentType = "text/csv; charset=utf-8"
	} else {
		body, err = tabular.WriteXLSX(table)
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	if err != nil {
		return nil, err
	}
	filename := fmt.Sprintf("report-%s-%s.%s", key, now.Format("20060102-150405"), format)
	return &ExportFile{
		Filename: filename, ContentType: contentType, Body: body,
		RowCount: len(rows), Params: normalized, Format: format,
	}, nil
}

func (s *ReportService) Options(ctx context.Context, keyword string) (*domain.ReportOptions, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.Options(ctx, actor.TenantID, strings.TrimSpace(keyword))
}
```

- [ ] **Step 4: 运行 service 测试**

Run: `go test ./internal/modules/reporting/app -count=1`
Expected: PASS。

- [ ] **Step 5: 提交**

```powershell
git add internal/modules/reporting/app/service.go internal/modules/reporting/app/fake_repository_test.go internal/modules/reporting/app/service_test.go
git commit -m "feat(stage-4f-1): add report service and export pipeline"
```

> **实施注意（Task 4/5 回填）**：
> 1. `resolveParams` 非法参数分支应返回 `fmt.Errorf("%w: <参数名>", domain.ErrInvalidInput)`（如 `invalid report input: start_date`），Handler 透传 `err.Error()`，满足规格“message 指出参数”。
> 2. `service.Export` 写入 `ExportFile.Params` 时只保留 `def.Params` 中声明的参数名（去掉 `page`/`page_size`），用于审计 `after_data.params`。
> 3. `Metadata` 中 `Exportable` 按 `actor.IsSuperAdmin || actor.HasPermission("report.export")`；路由层已保证调用者具有 `report.read`。

---

### Task 6: reporting PostgreSQL 仓储（基础 + 销售/采购报表）

**Files:**
- Create: `internal/modules/reporting/infra/postgres/repository.go`
- Create: `internal/modules/reporting/infra/postgres/helpers.go`
- Create: `internal/modules/reporting/infra/postgres/scope.go`
- Create: `internal/modules/reporting/infra/postgres/report_sales.go`
- Create: `internal/modules/reporting/infra/postgres/report_purchase.go`
- Create（临时桩，Task 7 删除）: `internal/modules/reporting/infra/postgres/stubs.go`

- [ ] **Step 1: 基础仓储与分发（repository.go）**

同时创建 `stubs.go`，为 Task 7 将实现的方法提供临时桩以便本任务提交可独立编译：
```go
package postgres

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func (r *ReportRepository) inventoryBalance(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) inventoryTransactions(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) inventoryAging(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) invoiceAging(context.Context, scope.Filter, string, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) reconciliation(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) Options(context.Context, string, string) (*domain.ReportOptions, error) {
	return nil, domain.ErrReportNotFound
}
```

```go
package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type ReportRepository struct {
	db *pgxpool.Pool
}

func NewReportRepository(db *pgxpool.Pool) *ReportRepository {
	return &ReportRepository{db: db}
}

func (r *ReportRepository) Query(
	ctx context.Context,
	filter scope.Filter,
	tenantID, key string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	switch key {
	case "sales-summary":
		return r.salesSummary(ctx, filter, tenantID, q, limit, offset)
	case "sales-detail":
		return r.salesDetail(ctx, filter, tenantID, q, limit, offset)
	case "sales-gross-profit":
		return r.salesGrossProfit(ctx, filter, tenantID, q, limit, offset)
	case "purchase-summary":
		return r.purchaseSummary(ctx, filter, tenantID, q, limit, offset)
	case "purchase-detail":
		return r.purchaseDetail(ctx, filter, tenantID, q, limit, offset)
	case "inventory-balance":
		return r.inventoryBalance(ctx, filter, tenantID, q, limit, offset)
	case "inventory-transactions":
		return r.inventoryTransactions(ctx, filter, tenantID, q, limit, offset)
	case "inventory-aging":
		return r.inventoryAging(ctx, filter, tenantID, q, limit, offset)
	case "ar-aging":
		return r.invoiceAging(ctx, filter, tenantID, "receivable", q, limit, offset)
	case "ap-aging":
		return r.invoiceAging(ctx, filter, tenantID, "payable", q, limit, offset)
	case "subledger-gl-reconciliation":
		return r.reconciliation(ctx, filter, tenantID, q, limit, offset)
	default:
		return nil, domain.ErrReportNotFound
	}
}
```

- [ ] **Step 2: 通用辅助（helpers.go）与 scope（scope.go）**

`helpers.go` 实现：

```go
package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

type reportQueries struct {
	count  string
	totals string // 可为空，表示该报表无合计查询
	rows   string // 不包含 LIMIT/OFFSET
}

func (r *ReportRepository) runReport(
	ctx context.Context,
	query reportQueries,
	args []any,
	limit, offset int,
) (*domain.ReportData, error) {
	var total int
	if err := r.db.QueryRow(ctx, query.count, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("count report rows: %w", err)
	}
	totals := map[string]any{}
	if query.totals != "" {
		rows, err := r.db.Query(ctx, query.totals, args...)
		if err != nil {
			return nil, fmt.Errorf("aggregate report totals: %w", err)
		}
		maps, scanErr := scanMapRows(rows)
		rows.Close()
		if scanErr != nil {
			return nil, fmt.Errorf("scan report totals: %w", scanErr)
		}
		if len(maps) > 0 {
			totals = maps[0]
		}
	}
	pageArgs := append(append([]any{}, args...), limit, offset)
	pageSQL := fmt.Sprintf("%s LIMIT $%d OFFSET $%d", query.rows, len(args)+1, len(args)+2)
	rows, err := r.db.Query(ctx, pageSQL, pageArgs...)
	if err != nil {
		return nil, fmt.Errorf("query report rows: %w", err)
	}
	maps, scanErr := scanMapRows(rows)
	rows.Close()
	if scanErr != nil {
		return nil, fmt.Errorf("scan report rows: %w", scanErr)
	}
	resultRows := make([]domain.ReportRow, 0, len(maps))
	for _, item := range maps {
		resultRows = append(resultRows, domain.ReportRow{Values: item})
	}
	return &domain.ReportData{Rows: resultRows, Total: total, Totals: totals}, nil
}

func scanMapRows(rows pgx.Rows) ([]map[string]any, error) {
	fields := rows.FieldDescriptions()
	result := make([]map[string]any, 0)
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return nil, err
		}
		item := make(map[string]any, len(fields))
		for i, field := range fields {
			switch v := values[i].(type) {
			case nil:
				item[field.Name] = ""
			case string:
				item[field.Name] = v
			case []byte:
				item[field.Name] = string(v)
			case int16:
				item[field.Name] = int(v)
			case int32:
				item[field.Name] = int(v)
			case int64:
				item[field.Name] = int(v)
			default:
				item[field.Name] = fmt.Sprint(v)
			}
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func addArg(args []any, value any) ([]any, string) {
	args = append(args, value)
	return args, fmt.Sprintf("$%d", len(args))
}

func appendDateLower(where string, args []any, column string, value *time.Time) (string, []any) {
	if value == nil {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value.Format("2006-01-02"))
	return where + fmt.Sprintf(" AND %s >= %s::date", column, ph), args
}

func appendDateUpper(where string, args []any, column string, value *time.Time) (string, []any) {
	if value == nil {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value.Format("2006-01-02"))
	return where + fmt.Sprintf(" AND %s <= %s::date", column, ph), args
}

func appendEqual(where string, args []any, column, value string) (string, []any) {
	if value == "" {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value)
	return where + fmt.Sprintf(" AND %s = %s", column, ph), args
}

func appendKeyword(where string, args []any, keyword string, columns ...string) (string, []any) {
	if keyword == "" {
		return where, args
	}
	var ph string
	args, ph = addArg(args, "%"+keyword+"%")
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, fmt.Sprintf("%s ILIKE %s", column, ph))
	}
	return where + " AND (" + strings.Join(parts, " OR ") + ")", args
}

func monthRange(month string) (string, string, bool) {
	parsed, err := time.Parse("2006-01", month)
	if err != nil {
		return "", "", false
	}
	start := time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, -1)
	return start.Format("2006-01-02"), end.Format("2006-01-02"), true
}
```

`scope.go` 直接复制 `internal/modules/inventory/infra/postgres/cost_repository.go` 的 `appendOrgScope(where string, args []any, alias string, filter scope.Filter) (string, []any)`（保持 `all/self/dept/company` 与空 scope 默认 `self` 语义完全一致；`dept`/`company` 用 `erp.organizations.path = path OR LIKE path || '/%'`）。

- [ ] **Step 3: 销售报表 SQL（report_sales.go）**

所有 SQL 中的金额/数量列用 `round(expr, scale)::text` 输出（金额 4、数量 6、单价 4、单位成本 6、百分比 2），计数/天数为 `::int`。

**(a) `salesSummary`**

参数：`args = [tenantID, start_date, end_date]`；`shipWhere = "s.tenant_id = $1 AND s.status = 'posted' AND s.shipment_date BETWEEN $2::date AND $3::date"`，`returnWhere` 对 `r` 对称（`return_date`）。若 `q.CustomerID != ""` 追加 `s.customer_id = $n` / `r.customer_id = $n`（同一参数占位符可复用，或分别 append 两个同值参数均可）。分别对 `shipWhere`（alias `s`）与 `returnWhere`（alias `r`）调用 `appendOrgScope`。

共享 CTE `salesSummaryCTE`：

```sql
WITH shipments AS (
    SELECT to_char(s.shipment_date, 'YYYY-MM') AS month, s.customer_id,
           count(DISTINCT s.id)::int AS shipment_count,
           SUM(l.base_amount) AS shipment_base_net,
           SUM(l.base_tax_amount) AS shipment_base_tax,
           SUM(l.base_gross_amount) AS shipment_base_total
    FROM erp.sales_shipments s
    JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
    WHERE <shipWhere>
    GROUP BY 1, 2
), returns AS (
    SELECT to_char(r.return_date, 'YYYY-MM') AS month, r.customer_id,
           count(DISTINCT r.id)::int AS return_count,
           SUM(l.base_amount) AS return_base_net,
           SUM(l.base_tax_amount) AS return_base_tax,
           SUM(l.base_gross_amount) AS return_base_total
    FROM erp.sales_returns r
    JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
    WHERE <returnWhere>
    GROUP BY 1, 2
), keys AS (
    SELECT month, customer_id FROM shipments
    UNION
    SELECT month, customer_id FROM returns
)
```

- `rows`：`<salesSummaryCTE> SELECT k.month, p.code AS customer_code, p.name AS customer_name, k.customer_id::text AS customer_id, COALESCE(sh.shipment_count,0)::int AS shipment_count, round(COALESCE(sh.shipment_base_net,0),4)::text AS shipment_base_net, round(COALESCE(sh.shipment_base_tax,0),4)::text AS shipment_base_tax, round(COALESCE(sh.shipment_base_total,0),4)::text AS shipment_base_total, COALESCE(rt.return_count,0)::int AS return_count, round(COALESCE(rt.return_base_net,0),4)::text AS return_base_net, round(COALESCE(rt.return_base_tax,0),4)::text AS return_base_tax, round(COALESCE(rt.return_base_total,0),4)::text AS return_base_total, round(COALESCE(sh.shipment_base_net,0)-COALESCE(rt.return_base_net,0),4)::text AS net_sales_base FROM keys k JOIN erp.partners p ON p.tenant_id = $1 AND p.id = k.customer_id LEFT JOIN shipments sh ON sh.month = k.month AND sh.customer_id = k.customer_id LEFT JOIN returns rt ON rt.month = k.month AND rt.customer_id = k.customer_id ORDER BY k.month ASC, p.code ASC, k.customer_id ASC`
- `count`：`<salesSummaryCTE> SELECT count(*)::int FROM keys k JOIN erp.partners p ON p.tenant_id = $1 AND p.id = k.customer_id`
- `totals`：`<salesSummaryCTE> SELECT COALESCE(SUM(COALESCE(sh.shipment_count,0)),0)::int AS shipment_count, round(COALESCE(SUM(COALESCE(sh.shipment_base_net,0)),0),4)::text AS shipment_base_net, round(COALESCE(SUM(COALESCE(sh.shipment_base_tax,0)),0),4)::text AS shipment_base_tax, round(COALESCE(SUM(COALESCE(sh.shipment_base_total,0)),0),4)::text AS shipment_base_total, COALESCE(SUM(COALESCE(rt.return_count,0)),0)::int AS return_count, round(COALESCE(SUM(COALESCE(rt.return_base_net,0)),0),4)::text AS return_base_net, round(COALESCE(SUM(COALESCE(rt.return_base_tax,0)),0),4)::text AS return_base_tax, round(COALESCE(SUM(COALESCE(rt.return_base_total,0)),0),4)::text AS return_base_total, round(COALESCE(SUM(COALESCE(sh.shipment_base_net,0)),0)-COALESCE(SUM(COALESCE(rt.return_base_net,0)),0),4)::text AS net_sales_base FROM keys k JOIN erp.partners p ON p.tenant_id = $1 AND p.id = k.customer_id LEFT JOIN shipments sh ON sh.month = k.month AND sh.customer_id = k.customer_id LEFT JOIN returns rt ON rt.month = k.month AND rt.customer_id = k.customer_id`
- 查询后为每条行设置钻取：`month` 用 `monthRange` 得到自然月首末日，`customer_id` 取行内隐藏值 → `{report_key:"sales-detail", params:{start_date, end_date, customer_id}}`。

**(b) `salesDetail`**

- 两个 UNION ALL 分支各自构建 where：
  - 发货：`s.tenant_id = $1 AND s.status = 'posted'` + scope `s` + 可选 `s.shipment_date` 范围 + `s.customer_id` + `s.warehouse_id` + `l.material_id` + keyword `(s.code, o.code, p.name, m.code, m.name)`。
  - 退货：`r.tenant_id = $1 AND r.status = 'posted'` + scope `r` + 可选 `r.return_date` 范围 + `r.customer_id` + `r.warehouse_id` + `l.material_id` + keyword `(r.code, r.order_code, p.name, m.code, m.name)`。
- 每个分支的 SELECT 列顺序与别名必须一致：`date`（`s.shipment_date::text` / `r.return_date::text`）、`doc_type`（字面量 `'shipment'` / `'return'`）、`doc_code`、`order_code`、`customer_code`、`customer_name`、`warehouse_code`、`warehouse_name`、`material_code`、`material_name`、`customer_id`（隐藏）、`warehouse_id`（隐藏）、`material_id`（隐藏）、`line_id`（隐藏，`l.id::text`）、`quantity`、`unit_price`、`base_net`（`l.base_amount`）、`base_tax`、`base_gross`、`unit_cost`、`cost_amount`。
  - 发货：`JOIN sales_orders o`、`JOIN partners p ON p.id = s.customer_id`、`JOIN warehouses w ON w.id = s.warehouse_id`、`JOIN materials m ON m.id = l.material_id`。
  - 退货：`r.customer_id`、`r.warehouse_id`、`w`、`m`；无订单 JOIN（`r.order_code` 直接取）。
- `filtered` 之后按 `q.DocType` 追加 `AND doc_type = $n`（动态构建，同一外层占位符供 count/totals/rows 复用）。最终行查询：
  ```sql
  SELECT date, doc_type, doc_code, order_code, customer_code, customer_name,
         warehouse_code, warehouse_name, material_code, material_name,
         round(quantity,6)::text AS quantity, round(unit_price,4)::text AS unit_price,
         round(base_net,4)::text AS base_net, round(base_tax,4)::text AS base_tax,
         round(base_gross,4)::text AS base_gross, round(unit_cost,6)::text AS unit_cost,
         round(cost_amount,4)::text AS cost_amount
  FROM filtered
  WHERE 1=1 <docTypeCond>
  ORDER BY date DESC, doc_code DESC, material_code ASC, line_id ASC
  ```
- `count`：`<salesDetailCTE> SELECT count(*)::int FROM filtered WHERE 1=1 <docTypeCond>`。
- `totals`：`<salesDetailCTE> SELECT round(COALESCE(SUM(quantity),0),6)::text AS quantity, round(COALESCE(SUM(base_net),0),4)::text AS base_net, round(COALESCE(SUM(base_tax),0),4)::text AS base_tax, round(COALESCE(SUM(base_gross),0),4)::text AS base_gross, round(COALESCE(SUM(cost_amount),0),4)::text AS cost_amount FROM filtered WHERE 1=1 <docTypeCond>`（注意 `filtered` 中数值列应保持 numeric，不要在 CTE 内先转 text 再加总；只在最终 SELECT 中 `round(...)::text`；`to_char` 仅用于 `date`）。
- 无钻取。

**(c) `salesGrossProfit`**

- 参数/日期/客户过滤与 `salesSummary` 相同，另加 `l.material_id = q.MaterialID`（发货/退货分支各自追加）。
- 发货 CTE 按 `month, customer_id, material_id` 聚合 `SUM(l.base_amount) AS revenue`、`SUM(l.cost_amount) AS cost`；退货 CTE 对称；`keys` 取两者 `month, customer_id, material_id` 并集。
- 行 SELECT：连接 `partners p`、`materials m`，计算
  - `net_revenue = COALESCE(sh.revenue,0) - COALESCE(rt.revenue,0)`
  - `cost = COALESCE(sh.cost,0) - COALESCE(rt.cost,0)`
  - `gross = net_revenue - cost`
  - SQL 中可用子查询/重复表达式；输出 `round(net_revenue,4)::text AS net_revenue_base`、`round(cost,4)::text AS cost_base`、`round(gross,4)::text AS gross_profit_base`、`CASE WHEN net_revenue = 0 THEN '0.00' ELSE round(gross / net_revenue * 100, 2)::text END AS gross_margin_pct`，隐藏列 `customer_id`、`material_id` 供钻取。
  - 排序 `month ASC, customer_code ASC, material_code ASC, customer_id ASC, material_id ASC`。
- 合计：`SUM(sh.revenue)-SUM(rt.revenue)`、`SUM(sh.cost)-SUM(rt.cost)`、gross = revenue - cost、margin 用合计值同公式（`CASE WHEN revenue=0 THEN '0.00' ELSE round(gross/revenue*100,2)`）。
- 钻取 `sales-detail`：`{start_date: 月首日, end_date: 月末日, customer_id, material_id}`。

- [ ] **Step 4: 采购报表 SQL（report_purchase.go）**

**(a) `purchaseSummary`**

- 参数：`supplier_id` 可选；日期默认同销售汇总。收货分支从 `erp.purchase_receipts pr JOIN erp.purchase_orders po ON po.tenant_id = pr.tenant_id AND po.id = pr.order_id JOIN erp.partners p ON p.tenant_id = po.tenant_id AND p.id = po.supplier_id JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id`；`pr.status='posted'`，日期 `pr.receipt_date`，供应商过滤/分组键 `po.supplier_id`。
- 退货分支：`erp.purchase_returns r JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id JOIN erp.partners p ON p.tenant_id = r.tenant_id AND p.id = r.supplier_id`；`r.status='posted'`，日期 `r.return_date`，`r.supplier_id`。
- 列别名与 `salesSummary` 对称：`month`、`supplier_code`、`supplier_name`、`receipt_count`、`receipt_base_net`、`receipt_base_tax`、`receipt_base_total`、`return_count`、`return_base_net`、`return_base_tax`、`return_base_total`、`net_purchase_base`；隐藏 `supplier_id`；金额取 `l.base_amount/base_tax_amount/base_gross_amount`。
- 合计与排序同销售汇总（`month ASC, supplier_code ASC, supplier_id ASC`）；钻取 `purchase-detail`，params `{start_date: 月首日, end_date: 月末日, supplier_id}`。

**(b) `purchaseDetail`**

- 收货分支：`pr.receipt_date::text AS date`、`'receipt'`、`pr.code AS doc_code`、`po.code AS order_code`、`p.code AS supplier_code`、`p.name AS supplier_name`、`w.code/name`、`m.code/name`、`po.supplier_id`/`pr.warehouse_id`/`l.material_id`/`l.id::text` 隐藏列、`l.quantity`、`l.unit_price`、`l.base_amount AS base_net`、`l.base_tax_amount`、`l.base_gross_amount`、`round(l.base_amount / NULLIF(l.quantity,0), 6) AS unit_cost`、`l.base_amount AS cost_amount`；JOIN `purchase_orders po`、`partners p ON p.id = po.supplier_id`、`warehouses w`、`materials m`；where：`pr.tenant_id=$1 AND pr.status='posted'` + scope `pr` + 可选日期/`po.supplier_id`/`pr.warehouse_id`/`l.material_id`/keyword `(pr.code, po.code, p.name, m.code, m.name)`。
- 退货分支：`erp.purchase_returns r JOIN erp.purchase_return_lines l`（`r.supplier_id`、`r.warehouse_id`、`r.order_code`、`l.unit_cost`、`l.cost_amount`）JOIN `partners p ON p.id=r.supplier_id`、`warehouses w`、`materials m`；where：`r.tenant_id=$1 AND r.status='posted'` + scope `r` + 日期 `r.return_date` + `r.supplier_id`/`r.warehouse_id`/`l.material_id` + keyword `(r.code, r.order_code, p.name, m.code, m.name)`。
- 外层列、`doc_type` 过滤、排序、合计与 `salesDetail` 完全相同（`doc_type` 合法值 `receipt/return`，已在 Task 4 校验）。

- [ ] **Step 5: 编译检查**

Run: `go build ./internal/modules/reporting/...`
Expected: PASS（`stubs.go` 提供 Task 7 方法的临时候选签名）。
Run: `go test ./internal/modules/reporting/... -count=1`
Expected: PASS（domain/app 既有测试，新增 repository 包无单测）。

- [ ] **Step 6: 提交**

```powershell
git add internal/modules/reporting/infra/postgres
git commit -m "feat(stage-4f-1): add reporting repository sales and purchase queries"
```

---

### Task 7: reporting PostgreSQL 仓储（库存/账龄/对账/选项）

**Files:**
- Create: `internal/modules/reporting/infra/postgres/report_inventory.go`
- Create: `internal/modules/reporting/infra/postgres/report_finance.go`
- Create: `internal/modules/reporting/infra/postgres/options.go`
- Delete: `internal/modules/reporting/infra/postgres/stubs.go`（Task 7 实现完成后移除临时桩，避免重复定义；若某方法签名需要调整，以本任务实现为准）

- [ ] **Step 1: 库存余额（inventoryBalance）**

where：`b.tenant_id = $1` + `appendOrgScope(b)` + warehouse/material 等值过滤 + keyword `(w.code, w.name, m.code, m.name)`。
- `rows`：
  ```sql
  SELECT w.code AS warehouse_code, w.name AS warehouse_name,
         m.code AS material_code, m.name AS material_name,
         b.warehouse_id::text AS warehouse_id, b.material_id::text AS material_id,
         round(b.on_hand, 6)::text AS on_hand, round(b.reserved, 6)::text AS reserved,
         round(b.available, 6)::text AS available, round(b.avg_cost, 6)::text AS avg_cost,
         round(b.on_hand * b.avg_cost, 4)::text AS inventory_value
  FROM erp.inventory_balances b
  JOIN erp.warehouses w ON w.tenant_id = b.tenant_id AND w.id = b.warehouse_id
  JOIN erp.materials m ON m.tenant_id = b.tenant_id AND m.id = b.material_id
  WHERE <where>
  ORDER BY w.code ASC, m.code ASC, b.warehouse_id ASC, b.material_id ASC
  ```
- `count`：同 FROM/WHERE 的 `count(*)::int`。
- `totals`：同 FROM/WHERE 的 `round(COALESCE(SUM(b.on_hand),0),6)::text AS on_hand`、`reserved`、`available`、`round(COALESCE(SUM(round(b.on_hand * b.avg_cost, 4)),0),4)::text AS inventory_value`。
- 钻取：`inventory-transactions`，params `{warehouse_id, material_id}`。

- [ ] **Step 2: 库存流水（inventoryTransactions）**

where：`t.tenant_id = $1` + `appendOrgScope(t)` + 日期（`t.occurred_at::date >= $n::date` / `<=`，用 `appendDateLower/Upper` 传入的列名分别为 `t.occurred_at::date` 可正常工作，或在 SQL 中显式写） + `t.warehouse_id`/`t.material_id`/`t.biz_type`/`t.direction` 等值 + keyword `(t.biz_code, w.code, w.name, m.code, m.name)`。
- `rows`：
  ```sql
  SELECT to_char(t.occurred_at, 'YYYY-MM-DD') AS date,
         t.biz_type, t.biz_code, t.direction,
         w.code AS warehouse_code, w.name AS warehouse_name,
         m.code AS material_code, m.name AS material_name,
         round(t.quantity, 6)::text AS quantity,
         round(t.unit_cost, 6)::text AS unit_cost,
         round(t.amount, 4)::text AS amount
  FROM erp.inventory_transactions t
  JOIN erp.warehouses w ON w.tenant_id = t.tenant_id AND w.id = t.warehouse_id
  JOIN erp.materials m ON m.tenant_id = t.tenant_id AND m.id = t.material_id
  WHERE <where>
  ORDER BY t.occurred_at DESC, t.id DESC
  ```
- `count`：同 FROM/WHERE 的 `count(*)::int`。
- `totals`：`round(COALESCE(SUM(t.quantity),0),6)::text AS quantity`、`round(COALESCE(SUM(t.amount),0),4)::text AS amount`。
- 无钻取（由其他报表钻取进入）。

- [ ] **Step 3: 库存库龄（inventoryAging）**

参数 `args := []any{tenantID, q.AsOf.Format("2006-01-02")}`（`$1` 租户、`$2` as_of）。批次分支与回退分支分别追加自己的过滤参数与 `appendOrgScope`（参数占位符各自递增；不要混用）。SQL 使用以下 CTE（`<batchWhere>` 包含 `bb.tenant_id = $1 AND m.batch_managed = true AND bb.on_hand > 0` + warehouse/material/keyword + scope `bb`；`<fallbackWhere>` 包含 `ib.tenant_id = $1 AND ib.on_hand > 0` + 非批次或不存在正数批次余额的 `NOT EXISTS` 子查询 + warehouse/material/keyword + scope `ib`）：

```sql
WITH batch_base AS (
    SELECT bb.warehouse_id, bb.material_id, b.id AS batch_id, b.batch_no,
           b.created_at::date AS receipt_date, bb.on_hand, ib.avg_cost,
           round(ib.on_hand * ib.avg_cost, 4) AS balance_value,
           round(bb.on_hand * ib.avg_cost, 4) AS row_value,
           ROW_NUMBER() OVER (PARTITION BY bb.warehouse_id, bb.material_id ORDER BY b.created_at, b.id) AS rn,
           COUNT(*) OVER (PARTITION BY bb.warehouse_id, bb.material_id) AS cnt,
           COALESCE(SUM(round(bb.on_hand * ib.avg_cost, 4)) OVER (
               PARTITION BY bb.warehouse_id, bb.material_id ORDER BY b.created_at, b.id
               ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0) AS prev_value,
           w.code AS warehouse_code, w.name AS warehouse_name,
           m.code AS material_code, m.name AS material_name
    FROM erp.inventory_batch_balances bb
    JOIN erp.inventory_batches b ON b.tenant_id = bb.tenant_id AND b.id = bb.batch_id
    JOIN erp.inventory_balances ib ON ib.tenant_id = bb.tenant_id
         AND ib.warehouse_id = bb.warehouse_id AND ib.material_id = bb.material_id
    JOIN erp.warehouses w ON w.tenant_id = bb.tenant_id AND w.id = bb.warehouse_id
    JOIN erp.materials m ON m.tenant_id = bb.tenant_id AND m.id = bb.material_id
    WHERE <batchWhere>
), batch_rows AS (
    SELECT warehouse_id, material_id, warehouse_code, warehouse_name, material_code, material_name,
           batch_no, batch_id, receipt_date, on_hand, avg_cost,
           CASE WHEN rn = cnt THEN balance_value - prev_value ELSE row_value END AS inventory_value
    FROM batch_base
), fallback_rows AS (
    SELECT ib.warehouse_id, ib.material_id, w.code AS warehouse_code, w.name AS warehouse_name,
           m.code AS material_code, m.name AS material_name,
           ''::text AS batch_no, NULL::uuid AS batch_id,
           COALESCE((SELECT MAX(t.occurred_at) FROM erp.inventory_transactions t
                     WHERE t.tenant_id = ib.tenant_id AND t.warehouse_id = ib.warehouse_id
                       AND t.material_id = ib.material_id AND t.direction = 'in'), ib.updated_at)::date AS receipt_date,
           ib.on_hand, ib.avg_cost, round(ib.on_hand * ib.avg_cost, 4) AS inventory_value
    FROM erp.inventory_balances ib
    JOIN erp.warehouses w ON w.tenant_id = ib.tenant_id AND w.id = ib.warehouse_id
    JOIN erp.materials m ON m.tenant_id = ib.tenant_id AND m.id = ib.material_id
    WHERE <fallbackWhere>
), aging AS (
    SELECT u.*, GREATEST(0, ($2::date - u.receipt_date))::int AS age_days
    FROM (SELECT * FROM batch_rows UNION ALL SELECT * FROM fallback_rows) u
)
```

`<fallbackWhere>` 中必须包含：
```sql
AND (m.batch_managed = false OR NOT EXISTS (
    SELECT 1 FROM erp.inventory_batch_balances bb
    WHERE bb.tenant_id = ib.tenant_id AND bb.warehouse_id = ib.warehouse_id
      AND bb.material_id = ib.material_id AND bb.on_hand > 0))
```

- `rows`：
  ```sql
  <agingCTE>
  SELECT warehouse_code, warehouse_name, material_code, material_name, batch_no,
         to_char(receipt_date, 'YYYY-MM-DD') AS receipt_date, age_days,
         CASE WHEN age_days <= 30 THEN '0-30' WHEN age_days <= 60 THEN '31-60'
              WHEN age_days <= 90 THEN '61-90' ELSE '90+' END AS bucket,
         round(on_hand, 6)::text AS on_hand, round(avg_cost, 6)::text AS avg_cost,
         round(inventory_value, 4)::text AS inventory_value,
         warehouse_id::text AS warehouse_id, material_id::text AS material_id
  FROM aging
  ORDER BY warehouse_code ASC, material_code ASC, batch_no ASC, receipt_date ASC, batch_id ASC NULLS LAST
  ```
- `count`：`<agingCTE> SELECT count(*)::int FROM aging`。
- `totals`：`<agingCTE> SELECT round(COALESCE(SUM(on_hand),0),6)::text AS on_hand, round(COALESCE(SUM(inventory_value),0),4)::text AS inventory_value FROM aging`。
- 钻取：`inventory-transactions`，params `{warehouse_id, material_id}`。

- [ ] **Step 4: 应收/应付账龄（report_finance.go → invoiceAging）**

`invoiceAging(ctx, filter, tenantID, invoiceType string, q, limit, offset)`，`args := []any{tenantID, invoiceType, q.AsOf.Format("2006-01-02")}`；where：`i.tenant_id = $1 AND i.invoice_type = $2 AND i.status IN ('open', 'partially_paid') AND i.invoice_date <= $3::date AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0` + `appendOrgScope(i)` + `i.partner_id = q.PartnerID`（可选）。

共享 CTE：
```sql
WITH filtered AS (
    SELECT i.partner_id,
           (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) AS outstanding,
           ($3::date - i.due_date) AS overdue_days
    FROM erp.finance_invoices i
    WHERE <where>
), agg AS (
    SELECT partner_id, count(*)::int AS invoice_count,
           COALESCE(SUM(CASE WHEN overdue_days <= 0 THEN outstanding ELSE 0 END), 0) AS current,
           COALESCE(SUM(CASE WHEN overdue_days BETWEEN 1 AND 30 THEN outstanding ELSE 0 END), 0) AS days_1_30,
           COALESCE(SUM(CASE WHEN overdue_days BETWEEN 31 AND 60 THEN outstanding ELSE 0 END), 0) AS days_31_60,
           COALESCE(SUM(CASE WHEN overdue_days BETWEEN 61 AND 90 THEN outstanding ELSE 0 END), 0) AS days_61_90,
           COALESCE(SUM(CASE WHEN overdue_days > 90 THEN outstanding ELSE 0 END), 0) AS days_90_plus
    FROM filtered
    GROUP BY partner_id
)
```
- `rows`：`<agingCTE> SELECT p.code AS partner_code, p.name AS partner_name, a.invoice_count, round(a.current,4)::text AS current, round(a.days_1_30,4)::text AS days_1_30, round(a.days_31_60,4)::text AS days_31_60, round(a.days_61_90,4)::text AS days_61_90, round(a.days_90_plus,4)::text AS days_90_plus, round(a.current + a.days_1_30 + a.days_31_60 + a.days_61_90 + a.days_90_plus,4)::text AS total_outstanding FROM agg a JOIN erp.partners p ON p.tenant_id = $1 AND p.id = a.partner_id ORDER BY p.code ASC, a.partner_id ASC`
- `count`：`<agingCTE> SELECT count(*)::int FROM agg a JOIN erp.partners p ON p.tenant_id = $1 AND p.id = a.partner_id`
- `totals`：`<agingCTE> SELECT COALESCE(SUM(a.invoice_count),0)::int AS invoice_count, round(COALESCE(SUM(a.current),0),4)::text AS current, round(COALESCE(SUM(a.days_1_30),0),4)::text AS days_1_30, round(COALESCE(SUM(a.days_31_60),0),4)::text AS days_31_60, round(COALESCE(SUM(a.days_61_90),0),4)::text AS days_61_90, round(COALESCE(SUM(a.days_90_plus),0),4)::text AS days_90_plus, round(COALESCE(SUM(a.current + a.days_1_30 + a.days_31_60 + a.days_61_90 + a.days_90_plus),0),4)::text AS total_outstanding FROM agg a JOIN erp.partners p ON p.tenant_id = $1 AND p.id = a.partner_id`
- 注意：`args` 中占位符按 `invoiceAging` 的 where 顺序追加，CTE 里使用 `$3::date` 的前提是 `args[2]` 为 as_of 且后续可选过滤参数从 `$4` 开始。

- [ ] **Step 5: 子账-总账对账（reconciliation）**

`reconciliation(ctx, filter, tenantID, q, limit, offset) (*domain.ReportData, error)`：
1. 查询映射：
   ```sql
   SELECT m.key, m.account_code, COALESCE(a.name, '') AS account_name
   FROM erp.gl_account_mappings m
   LEFT JOIN erp.gl_accounts a ON a.tenant_id = m.tenant_id AND a.code = m.account_code
   WHERE m.tenant_id = $1 AND m.key IN ('ar', 'ap', 'inventory')
   ```
   存入 `map[string]mapping`。若某 key 缺失，使用空 `account_code`/`account_name`、GL 金额 0（仍输出 3 行）。
2. GL 金额（`$1=tenantID, $2=as_of, $3=key, $4=accountCode`；`appendOrgScope` 对别名 `v` 追加参数到 `$4` 之后）：
   ```sql
   SELECT COALESCE((
       SELECT SUM(CASE WHEN $3 = 'ap' THEN l.credit - l.debit ELSE l.debit - l.credit END)
       FROM erp.gl_accounts a
       JOIN erp.gl_voucher_lines l ON l.tenant_id = a.tenant_id AND l.account_id = a.id
       JOIN erp.gl_vouchers v ON v.tenant_id = l.tenant_id AND v.id = l.voucher_id
       WHERE a.tenant_id = $1 AND a.code = $4 AND v.status IN ('posted', 'reversed')
         AND ($3 = 'inventory' OR v.voucher_date <= $2::date)
         AND <scope v>
   ), 0)::text
   ```
   空 `account_code` 时直接返回 `"0"`，不执行查询。
3. 子账金额（AP、AR 各一条查询；`$1=tenantID, $2=as_of`，每个子查询独立拼接 scope 条件并按 SQL 出现顺序追加 args）：
   ```sql
   -- AR
   SELECT (
     COALESCE((SELECT SUM(i.base_total_amount) FROM erp.finance_invoices i
               WHERE i.tenant_id = $1 AND i.invoice_type = 'receivable' AND i.invoice_date <= $2::date AND <scope i>), 0)
     - COALESCE((SELECT SUM(c.base_amount) FROM erp.finance_credit_notes c
               WHERE c.tenant_id = $1 AND c.credit_type = 'sales_return' AND c.note_date <= $2::date AND <scope c>), 0)
     + COALESCE((SELECT SUM(rf.base_amount) FROM erp.finance_credit_note_refunds rf
               JOIN erp.finance_credit_notes c ON c.tenant_id = rf.tenant_id AND c.id = rf.credit_note_id
               WHERE rf.tenant_id = $1 AND rf.status = 'posted' AND rf.refund_date <= $2::date
                 AND c.credit_type = 'sales_return' AND <scope rf>), 0)
     - COALESCE((SELECT SUM(p.base_amount) FROM erp.finance_payments p
               WHERE p.tenant_id = $1 AND p.payment_type = 'receipt' AND p.payment_date <= $2::date AND <scope p>), 0)
   )::text
   ```
   - AP 将 `receivable→payable`、`sales_return→purchase_return`、`receipt→payment`。
   - 子查询内 scope 别名：`i`、`c`、`rf`、`p`。
4. 存货子账：
   ```sql
   SELECT round(COALESCE(SUM(round(ib.on_hand * ib.avg_cost, 4)), 0), 4)::text
   FROM erp.inventory_balances ib
   WHERE ib.tenant_id = $1 AND <scope ib>
   ```
5. 按固定顺序 `ap, ar, inventory` 构造行；使用 `shopspring/decimal`：
   ```go
   sub := parseDecimal(subRaw)
   gl := parseDecimal(glRaw)
   diff := sub.Sub(gl)
   row := domain.ReportRow{
       Values: map[string]any{
           "account": accountKey,
           "account_code": mapping.AccountCode,
           "account_name": mapping.AccountName,
           "subledger_amount": sub.StringFixed(4),
           "gl_amount": gl.StringFixed(4),
           "difference": diff.StringFixed(4),
           "status": domain.ReconciliationStatus(diff),
       },
       Drilldown: reconDrilldown(accountKey, asOf),
   }
   ```
   - `ar` drilldown：`{report_key:"ar-aging", params:{"as_of": asOfText}}`；`ap` → `ap-aging`；`inventory` → `{report_key:"inventory-balance", params:{}}`（空 map 非 nil）。
   - 分页：`sliceRows(rows, limit, offset)` 并设置 `Total=3`、`Totals=map[string]any{}`。`sliceRows` 处理 `offset >= len(rows)` 时返回空切片、`limit <= 0` 时按 0 处理。

- [ ] **Step 6: 选项查询（options.go）**

```go
func (r *ReportRepository) Options(ctx context.Context, tenantID, keyword string) (*domain.ReportOptions, error)
```
对 customers/suppliers/warehouses/materials 各查询一次并返回非 nil 切片（空结果 `[]domain.OptionItem{}`，JSON 序列化为 `[]` 而不是 `null`）：
- customers：`SELECT id::text, code, name FROM erp.partners WHERE tenant_id = $1 AND status = 'active' AND type IN ('customer', 'both') [AND (code ILIKE $2 OR name ILIKE $2)] ORDER BY code, id`
- suppliers：同上 `type IN ('supplier', 'both')`
- warehouses：`SELECT id::text, code, name FROM erp.warehouses WHERE tenant_id = $1 AND status = 'active' ... ORDER BY code, id`
- materials：`SELECT id::text, code, name FROM erp.materials WHERE tenant_id = $1 AND status = 'active' ... ORDER BY code, id`
- keyword 参数用 `"%" + keyword + "%"`；不按数据范围过滤（规格：按租户返回）；只返回 `id/code/name` 未受保护字段。

- [ ] **Step 7: 编译与提交**

Run: `go build ./...`
Expected: PASS。
Run: `go test ./internal/modules/reporting/... -count=1`
Expected: PASS。

```powershell
git add internal/modules/reporting/infra/postgres
git commit -m "feat(stage-4f-1): add inventory aging finance and reconciliation queries"
```

---

### Task 8: HTTP Handler、CORS 头与 cmd/api 接线

**Files:**
- Create: `internal/modules/reporting/http/handler.go`
- Modify: `internal/platform/httpmw/cors.go`（暴露 `Content-Disposition`）
- Modify: `internal/platform/httpmw/cors_test.go`（同步断言）
- Modify: `cmd/api/main.go`

- [ ] **Step 1: 实现 handler.go**

```go
package reportinghttp

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

type Handler struct {
	service *app.ReportService
	audit   *systemapp.AuditService
	log     *slog.Logger
}

func Register(
	group *gin.RouterGroup,
	service *app.ReportService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	h := &Handler{service: service, audit: audit, log: log}
	read := authmw.RequirePermission("report.read")
	group.GET("/report-options", read, h.options)
	group.GET("/reports", read, h.catalog)
	reports := group.Group("/reports")
	reports.GET("/:key", read, h.metadata)
	reports.GET("/:key/data", read, h.data)
	reports.GET("/:key/export", read, authmw.RequirePermission("report.export"), h.export)
}

func (h *Handler) catalog(c *gin.Context) {
	httpx.OK(c, gin.H{"items": h.service.Catalog()})
}

func (h *Handler) metadata(c *gin.Context) {
	meta, err := h.service.Metadata(c.Request.Context(), c.Param("key"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, meta)
}

func (h *Handler) data(c *gin.Context) {
	result, err := h.service.Data(c.Request.Context(), c.Param("key"), requestParams(c))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) options(c *gin.Context) {
	result, err := h.service.Options(c.Request.Context(), c.Query("keyword"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) export(c *gin.Context) {
	key := c.Param("key")
	file, err := h.service.Export(c.Request.Context(), key, c.Query("format"), requestParams(c))
	if err != nil {
		h.handleError(c, err)
		return
	}
	if h.audit != nil {
		if auditErr := h.audit.Record(c.Request.Context(), systemapp.AuditInput{
			Action:       "report.export",
			ResourceType: "report",
			ResourceID:   key,
			RequestID:    c.GetString(httpmw.RequestIDKey),
			IP:           c.ClientIP(),
			UserAgent:    c.Request.UserAgent(),
			After: map[string]any{
				"report_key": key,
				"format":     file.Format,
				"params":     file.Params,
				"row_count":  file.RowCount,
			},
		}); auditErr != nil {
			h.log.Error("record report export audit failed", "error", auditErr, "report_key", key)
		}
	}
	c.Header("Content-Disposition", `attachment; filename="`+file.Filename+`"`)
	c.Header("Content-Length", strconv.Itoa(len(file.Body)))
	c.Data(http.StatusOK, file.ContentType, file.Body)
}

func requestParams(c *gin.Context) map[string]string {
	query := c.Request.URL.Query()
	params := make(map[string]string, len(query))
	for key, values := range query {
		if len(values) > 0 {
			params[key] = values[0]
		}
	}
	return params
}

func (h *Handler) handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
	case errors.Is(err, domain.ErrReportNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "report not found")
	case errors.Is(err, domain.ErrExportTooLarge):
		httpx.Error(c, http.StatusBadRequest, "REPORT_EXPORT_TOO_LARGE", "report export exceeds 50000 rows")
	default:
		h.log.Error("reporting request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}
```
（记得 import `strconv`。）

- [ ] **Step 2: CORS 暴露文件名头**

`internal/platform/httpmw/cors.go` 的 `Access-Control-Expose-Headers` 改为：
```go
c.Header("Access-Control-Expose-Headers", "Idempotency-Replayed, X-Permission-Version, Content-Disposition")
```
同步修改 `internal/platform/httpmw/cors_test.go` 中对 `Access-Control-Expose-Headers` 的断言，增加 `Content-Disposition`。

- [ ] **Step 3: cmd/api 接线**

在 `cmd/api/main.go` 增加 imports：
```go
reportingapp "github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
reportinghttp "github.com/mlf-erp/mlf-erp/internal/modules/reporting/http"
reportingpostgres "github.com/mlf-erp/mlf-erp/internal/modules/reporting/infra/postgres"
```
在错误处理中间件与 `glhttp.Register` 附近完成报告模块注册（`protected` 组已挂载 `authmw.Auth`、`fieldmw.Middleware`、`idempotency.Middleware`）：
```go
reportRepository := reportingpostgres.NewReportRepository(db)
reportService := reportingapp.NewReportService(reportRepository)
reportinghttp.Register(protected, reportService, auditService, log)
```
注意：`fieldmw` 的 `FilterEnvelope` 对 `/reports` 路径返回 `changed=false`（`fieldperm.ResourceForPath` 无 `/reports` 前缀），因此导出二进制和自定义字段过滤不受干扰，同时 `fieldmw` 仍注入 `fieldperm.AccessFrom` 上下文并写出 `X-Permission-Version` 响应头。

- [ ] **Step 4: 编译/测试**

Run: `go build ./...`
Expected: PASS。
Run: `go test ./internal/platform/httpmw ./internal/modules/reporting/... -count=1`
Expected: PASS。

- [ ] **Step 5: 提交**

```powershell
git add internal/modules/reporting/http internal/platform/httpmw cmd/api/main.go
git commit -m "feat(stage-4f-1): expose reporting report APIs and export endpoint"
```

---

### Task 9: SDK reportingApi、二进制下载与 OpenAPI 1.13.0

**Files:**
- Modify: `packages/sdk/src/client.ts`
- Create: `packages/sdk/src/reporting.ts`
- Modify: `packages/sdk/src/index.ts`
- Modify: `scripts/test/check-sdk-permission-version.mjs`
- Modify: `api/openapi.yaml`

- [ ] **Step 1: ApiClient 增加二进制下载**

在 `packages/sdk/src/client.ts` 顶层增加：
```ts
export interface DownloadFile {
  blob: Blob
  filename: string
  contentType: string
}

function filenameFromDisposition(header: string | null): string {
  if (!header) {
    return 'report-export'
  }
  const utf8 = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (utf8?.[1]) {
    try {
      return decodeURIComponent(utf8[1].trim().replace(/^"|"$/g, ''))
    } catch {
      // fall through to plain filename
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain?.[1]?.trim() || 'report-export'
}
```
在 `ApiClient` 类中新增 `download` 方法；它必须与 `request` 共享同一套鉴权/刷新/会话 generation/权限版本逻辑（不要修改 `request` 行为）：
```ts
async download(path: string, init: RequestInit = {}, retried = false): Promise<DownloadFile> {
  const headers = new Headers(init.headers)
  const requestAccessToken = accessToken
  const requestSessionGeneration = authSessionGeneration
  if (requestAccessToken) {
    headers.set('Authorization', `Bearer ${requestAccessToken}`)
  }
  const response = await fetch(`${this.baseUrl}${path}`, { ...init, headers })
  const sameSession = authSessionGeneration === requestSessionGeneration

  if (response.status === 401 && !retried && sameSession) {
    if (accessToken && accessToken !== requestAccessToken) {
      return this.download(path, init, true)
    }
    if (refreshHandler && accessToken === requestAccessToken) {
      const newAccessToken = await refreshHandler()
      if (authSessionGeneration === requestSessionGeneration) {
        if (newAccessToken) {
          return this.download(path, init, true)
        }
        unauthorizedHandler?.()
      } else if (!accessToken) {
        unauthorizedHandler?.()
      }
    } else if (!refreshHandler) {
      unauthorizedHandler?.()
    }
  }

  if (authSessionGeneration === requestSessionGeneration) {
    await syncPermissionVersionFromHeader(response.headers.get('X-Permission-Version'))
  }

  if (!response.ok) {
    let code = 'HTTP_ERROR'
    let message = response.statusText || 'request failed'
    try {
      const body = (await response.json()) as ApiResponse<unknown>
      if (body?.code) code = body.code
      if (body?.message) message = body.message
    } catch {
      // non-JSON error body
    }
    throw new ApiError(code, message, response.status)
  }

  const blob = await response.blob()
  return {
    blob,
    filename: filenameFromDisposition(response.headers.get('Content-Disposition')),
    contentType: response.headers.get('Content-Type') ?? blob.type ?? 'application/octet-stream'
  }
}
```

- [ ] **Step 2: 新建 reporting.ts 并从 index.ts 导出**

```ts
import { api } from './client'
import type { DownloadFile } from './client'

export type ReportParamType = 'date' | 'uuid' | 'string' | 'enum'
export type ReportColumnType =
  | 'string'
  | 'date'
  | 'datetime'
  | 'int'
  | 'decimal'
  | 'percent'
  | 'status'
export type ReportExportFormat = 'csv' | 'xlsx'

export interface ReportCatalogItem {
  key: string
  title: string
  category: string
  description: string
}

export interface ReportParamOption {
  value: string
  label: string
}

export interface ReportParameter {
  name: string
  label: string
  type: ReportParamType
  required: boolean
  default_value?: string
  options?: ReportParamOption[]
}

export interface ReportColumn {
  key: string
  title: string
  type: ReportColumnType
  align: 'left' | 'right'
  format?: string
}

export interface ReportDefinition extends ReportCatalogItem {
  params: ReportParameter[]
  columns: ReportColumn[]
  exportable: boolean
}

export interface ReportDrilldown {
  report_key: string
  params: Record<string, string>
}

export type ReportRow = Record<string, string | number | ReportDrilldown | undefined>

export interface ReportResult {
  report_key: string
  columns: ReportColumn[]
  items: ReportRow[]
  total: number
  page: number
  page_size: number
  totals: Record<string, string | number>
  generated_at: string
}

export interface ReportOptionItem {
  id: string
  code: string
  name: string
}

export interface ReportOptions {
  customers: ReportOptionItem[]
  suppliers: ReportOptionItem[]
  warehouses: ReportOptionItem[]
  materials: ReportOptionItem[]
}

export type ReportParams = Record<string, string | number | undefined | null>

function buildQuery(params: ReportParams = {}): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || String(value) === '') {
      continue
    }
    search.set(key, String(value))
  }
  const encoded = search.toString()
  return encoded ? `?${encoded}` : ''
}

function reportPath(key: string): string {
  return `/reports/${encodeURIComponent(key)}`
}

export const reportingApi = {
  async catalog(): Promise<ReportCatalogItem[]> {
    const result = await api.get<{ items: ReportCatalogItem[] }>('/reports')
    return result.items ?? []
  },
  get(key: string): Promise<ReportDefinition> {
    return api.get<ReportDefinition>(reportPath(key))
  },
  data(key: string, params?: ReportParams): Promise<ReportResult> {
    return api.get<ReportResult>(`${reportPath(key)}/data${buildQuery(params)}`)
  },
  options(params?: { keyword?: string }): Promise<ReportOptions> {
    return api.get<ReportOptions>(`/report-options${buildQuery(params)}`)
  },
  export(
    key: string,
    params: ReportParams | undefined,
    format: ReportExportFormat
  ): Promise<DownloadFile> {
    return api.download(`${reportPath(key)}/export${buildQuery({ ...params, format })}`)
  }
}
```
`packages/sdk/src/index.ts` 追加 `export * from './reporting'`。

- [ ] **Step 3: 扩展 SDK 行为测试**

在 `scripts/test/check-sdk-permission-version.mjs` 末尾（清理 handler 之前）新增：
1. 成功下载：`pendingResponses.push` 返回 `new Response(new Uint8Array([0xEF, 0xBB, 0xBF, 0x61]), {status: 200, headers: {'Content-Type': 'text/csv; charset=utf-8', 'Content-Disposition': 'attachment; filename="report-sales-summary-20261231-100000.csv"', 'X-Permission-Version': '42'}})`；调用 `sdk.api.download('/reports/sales-summary/export?format=csv')`；断言 `filename` 精确匹配、`contentType` 以 `text/csv` 开头、`blob.size === 4`、`sdk.getPermissionVersion() === 42`。
2. 错误信封：返回 `new Response(JSON.stringify({code:'REPORT_EXPORT_TOO_LARGE',message:'report export exceeds 50000 rows'}), {status:400, headers:{'Content-Type':'application/json'}})`；断言抛出的错误 `code === 'REPORT_EXPORT_TOO_LARGE'`、`status === 400`。
3. 401 刷新一次：参照脚本现有 401 刷新用例，设置 `sdk.setRefreshHandler` + `setAuthSession` + 队列中先 401 后 200 二进制响应，断言只刷新一次并返回文件，且 `X-Permission-Version` 被同步。
4. 会话切换隔离：401 后刷新期间 `setAuthSession` 切换会话且新会话 token 存在时，不重试旧下载、不误触发 unauthorized（参照现有会话隔离用例）。

Run: `pnpm test:sdk:permission-version`
Expected: `SDK permission-version check passed.`

- [ ] **Step 4: OpenAPI 1.13.0**

修改 `api/openapi.yaml`：
- `info.version: 1.13.0`；`info.description` 追加 Stage 4F-1 说明（11 个核心报表、`report.read`/`report.export`、筛选/分页/字段权限/数据范围、CSV/XLSX 同步导出、`REPORT_EXPORT_TOO_LARGE`、`/report-options`、`X-Permission-Version` 与 `Content-Disposition`）。
- 在 `paths` 末尾（`components:` 之前）新增：
  - `GET /reports`：200 `data: $ref ReportCatalogData`，headers 含 `X-Permission-Version`；401/403 `ApiResponse`。
  - `GET /report-options`：可选 query `keyword`；200 `data: $ref ReportOptions`，headers 同上；401/403。
  - `GET /reports/{key}`：path 参数 `key`（string）；200 `data: $ref ReportDefinition`；400/403/404。
  - `GET /reports/{key}/data`：path `key` + query 参数（`page`/`page_size` 引用现有 `Page`/`PageSize`；`start_date`/`end_date`/`as_of` date；`customer_id`/`supplier_id`/`partner_id`/`warehouse_id`/`material_id` uuid；`doc_type` string enum [shipment, return, receipt]；`direction` enum [in, out]；`biz_type`、`keyword` string）；200 `data: $ref ReportData`；400/403/404。
  - `GET /reports/{key}/export`：path `key` + query `format` required enum [csv, xlsx] + 与 data 相同的筛选参数（除 page/page_size）；200 带 `X-Permission-Version` 与 `Content-Disposition` 响应头（后者用 inline header `schema: {type: string}`），content 同时声明 `text/csv`（`schema: {type: string, format: binary}`）与 `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`（binary）；400/403/404 `ApiResponse`。
  - 所有受保护路径响应包含 401。
- 在 `components.schemas` 增加：`ReportCatalogItem`、`ReportCatalogData`、`ReportParamOption`、`ReportParam`、`ReportColumn`、`ReportDefinition`、`ReportDrilldown`、`ReportRow`（`type: object, additionalProperties: true`）、`ReportData`、`ReportOptionItem`、`ReportOptions`。字段名/类型严格对齐 `internal/modules/reporting/domain/report.go` 与 `app/service.go` JSON tag（注意 `default_value`、`report_key`、`generated_at`、`params`、`columns`、`items`、`total`、`page`、`page_size`、`totals`、`exportable`、`param.options[].value/label`、`column.type/align/format`、`drilldown.report_key/params`、`options.customers/suppliers/warehouses/materials` 及 `{id,code,name}`）。
- 同时更新 `scripts/test/check-frontend.mjs` 中已有 OpenAPI 断言 `version: 1.12.0` → `version: 1.13.0`（其余新断言在 Task 10 添加）。

- [ ] **Step 5: 验证**

Run: `pnpm test:sdk:permission-version`
Expected: PASS。
Run: `node -e "..."` 或 Go 解析检查见 Task 12；本任务可先用一个临时 Go 程序 `yaml.Unmarshal`（`github.com/goccy/go-yaml`，已在 go.mod）解析 `api/openapi.yaml` 并断言 `info.version == "1.13.0"`。

- [ ] **Step 6: 提交**

```powershell
git add packages/sdk/src/client.ts packages/sdk/src/reporting.ts packages/sdk/src/index.ts scripts/test/check-sdk-permission-version.mjs api/openapi.yaml scripts/test/check-frontend.mjs
git commit -m "feat(stage-4f-1): add reporting SDK binary download and OpenAPI 1.13.0"
```

---

### Task 10: 前端报表中心页面、路由菜单与静态检查

**Files:**
- Create: `apps/web/src/views/reporting/ReportCenterView.vue`
- Modify: `apps/web/src/router/index.ts`
- Modify: `apps/web/src/layouts/DefaultLayout.vue`
- Modify: `scripts/test/check-frontend.mjs`

- [ ] **Step 1: 路由与菜单**

`apps/web/src/router/index.ts` 在财务路由之前增加：
```ts
{
  path: 'reports',
  name: 'report-center',
  component: () => import('@/views/reporting/ReportCenterView.vue'),
  meta: { title: '报表中心', permission: 'report.read' }
},
```
`apps/web/src/layouts/DefaultLayout.vue`：
- 图标 import 增加 `DataAnalysis`（或 `PieChart` 等已存在于 `@element-plus/icons-vue` 的图标；使用 `DataAnalysis`）。
- 在 `工作台` 菜单项之后增加一级菜单（或新分组，`v-if="authStore.hasPermission('report.read')"`）：
  ```vue
  <el-menu-item v-if="authStore.hasPermission('report.read')" index="/reports">
    <el-icon><DataAnalysis /></el-icon>
    <span>报表中心</span>
  </el-menu-item>
  ```
- 不改动既有财务/供应链/主数据/平台菜单权限。

- [ ] **Step 2: 实现 ReportCenterView.vue**

页面结构与状态机如下（完整 Vue 3 `<script setup lang="ts">`）：

**模板：**
- `PageHeader title="报表中心" description="销售、采购、库存、账龄与对账核心报表；支持筛选、分页、钻取与 CSV/XLSX 导出。"`；右上角当 `authStore.hasPermission('finance.report.read')` 时显示按钮“财务报表 / VAT 汇总”，点击 `router.push('/finance/reports')`。
- 左侧报表目录卡片：`catalogLoading` 时 `v-loading`；`catalogError` 时 `el-alert type="error"` + “重试”按钮调用 `loadCatalog()`；空目录显示 `<el-empty description="暂无可用报表" />`；否则按 `categories`（由 catalog 按 `category` 分组并保持目录顺序）渲染分类标题与报表按钮，当前 `activeKey` 高亮，点击调用 `selectReport(item.key)`。
- 右侧内容卡片：
  - `metadataError` 时 `el-alert` + 重试；加载中 `v-loading="metadataLoading"`。
  - 元数据存在时显示 `metadata.description`。
  - 动态筛选 `el-form`（`:inline="true"`）：遍历 `metadata.params`，按 `param.type` 渲染：
    - `date`：`el-date-picker type="date" value-format="YYYY-MM-DD" clearable`，`v-model="formValues[param.name]"`；
    - `uuid`：`el-select filterable clearable :loading="optionsLoading"`，选项来自 `optionListFor(param.name)`（`customer_id`→customers、`supplier_id`→suppliers、`partner_id`→当前 `activeKey === 'ar-aging' ? customers : suppliers`、`warehouse_id`→warehouses、`material_id`→materials），label 为 `${code} ${name}`；
    - `enum`：`el-select clearable`，选项 `param.options`；
    - 其它：`el-input clearable`（回车触发 `applyFilters`）。
  - 表单按钮：`查询`（`@click="applyFilters"`，loading=dataLoading）、`重置`（`@click="resetFilters"`）。
  - 导出按钮：`导出 CSV`、`导出 XLSX`，`:disabled="!metadata.exportable"`，`:loading="exporting === 'csv'/'xlsx'"`，点击 `exportReport('csv'|'xlsx')`；`!metadata.exportable` 时显示提示“当前账号无导出权限（需 report.export）”。
  - 数据区：
    - `optionsError` 时显示可关闭的 `el-alert type="warning"`；
    - `dataError` 时显示 `el-alert type="error"`（标题 `dataError`，含“重试”按钮调用 `loadData()`），不显示表格错误数据；
    - `el-table v-loading="dataLoading" :data="result?.items ?? []" border stripe show-summary :summary-method="summaryMethod"`：
      - 动态列 `v-for="col in result?.columns ?? []"`：`:prop="col.key"`、`:label="col.title"`、`:align="col.align"`、`min-width="120"`、`show-overflow-tooltip`；默认插槽 `{{ displayValue(row[col.key], col) }}`（`"***"` 原样显示、空值空串、其余 `String(value)`；不渲染未返回的被拒绝列）；
      - 若 `hasDrilldown`（`result?.items.some((row) => row.drilldown)`）渲染“操作”列，行 `row.drilldown` 存在时显示 `el-button link type="primary"` 文案“查看明细”，点击 `openDrilldown(row.drilldown)`；
    - `!dataLoading && result && result.items.length === 0` 显示 `<el-empty description="当前筛选条件下无数据" :image-size="72" />`；
    - `el-pagination v-if="result" v-model:current-page="page" v-model:page-size="pageSize" :page-sizes="[10, 20, 50, 100, 200]" :total="result.total" layout="total, sizes, prev, pager, next" @current-change="loadData" @size-change="onPageSizeChange"`。

**脚本状态：**
```ts
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import {
  reportingApi,
  type ReportCatalogItem,
  type ReportColumn,
  type ReportDefinition,
  type ReportDrilldown,
  type ReportExportFormat,
  type ReportOptions,
  type ReportParamOption,
  type ReportParams,
  type ReportResult
} from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const router = useRouter()
const authStore = useAuthStore()

const catalog = ref<ReportCatalogItem[]>([])
const catalogLoading = ref(false)
const catalogError = ref('')
const activeKey = ref('')
const metadata = ref<ReportDefinition | null>(null)
const metadataLoading = ref(false)
const metadataError = ref('')
const options = ref<ReportOptions | null>(null)
const optionsLoading = ref(false)
const optionsError = ref('')
const result = ref<ReportResult | null>(null)
const dataLoading = ref(false)
const dataError = ref('')
const formValues = reactive<Record<string, string>>({})
const page = ref(1)
const pageSize = ref(20)
const exporting = ref<'' | ReportExportFormat>('')

let catalogSequence = 0
let metadataSequence = 0
let optionsSequence = 0
let dataSequence = 0
let exportSequence = 0
```
- `categories = computed(...)`：遍历 `catalog.value` 按首次出现顺序分组 `{category, items}`。
- `hasDrilldown = computed(() => Boolean(result.value?.items.some((row) => row.drilldown)))`。
- `showFinanceLinks = computed(() => authStore.hasPermission('finance.report.read'))`。
- `optionListFor(paramName)` 按上述映射返回 `ReportOptions` 对应数组；`param.partner_id` 且 `activeKey === 'ap-aging'` 时为 suppliers，其余（ar-aging / 其它）customers。
- `defaultFormValues(def)`: 对每个 `param` 写入 `param.default_value ?? ''`（不保留旧 key），用于切换/重置。
- `loadCatalog(keepSelection = false)`：`const request = ++catalogSequence`；`catalogLoading=true`；`catalogError=''`；try `items = await reportingApi.catalog()`；`if (request !== catalogSequence) return`；`catalog.value = items`；若 `!keepSelection`：若 `activeKey` 不在目录中则选择第一项并 `await selectReport(first.key)`（注意 selectReport 内部再次自增其他 sequence，catalogSequence 不受影响）；若 `items` 为空则清空 `activeKey/metadata/result`。catch 时检查序号后设置 `catalogError = message`，`catalog=[]`；finally 若序号一致 `catalogLoading=false`。
- `selectReport(key)`：若 `key === activeKey.value && metadata.value` 可不重复加载直接 return；设置 `activeKey.value = key`、`page.value = 1`、`result.value = null`、`dataError.value = ''`；先 `await loadMetadata(key, false)` 与 `await loadOptions()`，再 `await loadData()`（若 metadata 加载失败则不调用 data）。`loadMetadata(key, false)` 会重置 `formValues` 为元数据默认值。
- `loadMetadata(key, keepParams)`：`const request = ++metadataSequence`；`metadataLoading=true`；`metadataError=''`；try `def = await reportingApi.get(key)`；`if (request !== metadataSequence || activeKey.value !== key) return`；`metadata.value = def`；若 `keepParams`：只保留/补齐 `def.params`（已有值保留，新参数用 `default_value ?? ''`，删除目标报表不再存在的 key）；否则 `defaultFormValues(def)`；catch 检查序号与 activeKey 后设置 `metadataError`、`metadata.value = null`；finally 若序号一致 `metadataLoading=false`。**注意**：`loadMetadata` 自身不调用 `loadData`，由调用方保证顺序或并发。
- `loadOptions()`：`const request = ++optionsSequence`；`optionsLoading=true`；`optionsError=''`；try `data = await reportingApi.options()`；检查序号后 `options.value=data`；catch 检查序号后 `optionsError=message`；finally 若序号一致 `optionsLoading=false`。
- `currentParams(includePaging: boolean): ReportParams`：仅遍历 `metadata.value?.params ?? []`，`value = String(formValues[param.name] ?? '').trim()`，非空才写入；`includePaging` 为 true 时写入 `page: page.value, page_size: pageSize.value`。导出传 `false`（导出当前筛选全量行，不带分页）。
- `loadData()`：若 `!activeKey.value || !metadata.value` 直接 return；`const request = ++dataSequence`；`dataLoading=true`；`dataError=''`；try `res = await reportingApi.data(activeKey.value, currentParams(true))`；`if (request !== dataSequence) return`；`result.value = res`；catch：若序号过期直接 return，否则 `dataError.value = message`、`result.value = null`；finally 若序号一致 `dataLoading=false`。
- `applyFilters()`：`page.value = 1`；`await loadData()`。
- `resetFilters()`：`if (metadata.value) defaultFormValues(metadata.value)`；`page.value = 1`；`await loadData()`。
- `onPageSizeChange()`：`page.value = 1`；`await loadData()`。
- `displayValue(value, col)`: 空返回 `''`；否则 `String(value)`（`***` 原样）。
- `summaryMethod({ columns })`: 返回列数组；`const totals = result.value?.totals ?? {}`；第一列（index 0）返回 `'合计'`；其余列若 `col.property && col.property in totals` 返回 `String(totals[col.property])`，否则 `''`。
- `exportReport(format: ReportExportFormat)`：`if (!metadata.value?.exportable || !activeKey.value) return`；`const request = ++exportSequence`；`const key = activeKey.value`；`exporting.value = format`；try `{ const file = await reportingApi.export(key, currentParams(false), format); if (request !== exportSequence) return; const url = URL.createObjectURL(file.blob); const link = document.createElement('a'); link.href = url; link.download = file.filename; document.body.appendChild(link); link.click(); link.remove(); URL.revokeObjectURL(url); ElMessage.success('导出已开始') }` catch：检查序号与 `exporting` 后 `ElMessage.error(error instanceof Error ? error.message : '导出失败')`；finally 若序号一致 `exporting.value = ''`。
- `openDrilldown(target: ReportDrilldown)`：
  ```ts
  if (!target || !catalog.value.some((item) => item.key === target.report_key)) return
  activeKey.value = target.report_key
  page.value = 1
  result.value = null
  dataError.value = ''
  await loadMetadata(target.report_key, false)
  if (!metadata.value || metadata.value.key !== target.report_key) return
  for (const [name, value] of Object.entries(target.params ?? {})) {
    if (metadata.value.params.some((param) => param.name === name)) {
      formValues[name] = value
    }
  }
  await loadData()
  ```
  （目标报表不在目录时静默忽略。）
- 权限刷新：
  ```ts
  watch(
    () => authStore.permissionVersion,
    async () => {
      await loadCatalog(true)
      if (!activeKey.value) return
      if (!catalog.value.some((item) => item.key === activeKey.value)) {
        activeKey.value = ''
        metadata.value = null
        result.value = null
        return
      }
      await loadMetadata(activeKey.value, true)
      await loadOptions()
      await loadData()
    }
  )
  ```
  保持当前筛选参数（`keepParams=true`），字段/脱敏即时更新；权限撤销导致的页面不可见由全局路由守卫处理。
- `onMounted(() => loadCatalog())`。

- [ ] **Step 3: 更新 check-frontend.mjs**

在 `scripts/test/check-frontend.mjs` 末尾新增断言：
- 路由：`apps/web/src/router/index.ts` 含 `"path: 'reports'"`、`ReportCenterView.vue`、`report.read`、`report-center`。
- 菜单：`DefaultLayout.vue` 含 `report.read`、`index="/reports"`、`报表中心`。
- SDK：`packages/sdk/src/reporting.ts` 含 `reportingApi`、`catalog(`、`options(`、`/report-options`、`export(`、`ReportResult`、`ReportOptions`、`ReportExportFormat`；`packages/sdk/src/client.ts` 含 `download(`、`Content-Disposition`、`DownloadFile`；`packages/sdk/src/index.ts` 含 `./reporting`。
- 页面：`apps/web/src/views/reporting/ReportCenterView.vue` 含 `reportingApi.catalog`、`reportingApi.options`、`reportingApi.export`、`show-summary`、`summaryMethod`、`row.drilldown`、`查看明细`、`catalogSequence`、`metadataSequence`、`optionsSequence`、`dataSequence`、`exportSequence`、`permissionVersion`、`el-empty`、`el-alert`、`report.export`、`导出 CSV`、`导出 XLSX`、`finance.report.read`。
- OpenAPI：版本 1.13.0（替换旧断言）并含 `/reports:`、`/report-options:`、`/reports/{key}:`、`/reports/{key}/data:`、`/reports/{key}/export:`、`ReportDefinition`、`ReportData`、`ReportOptions`、`REPORT_EXPORT_TOO_LARGE`、`Content-Disposition`。
- 既有断言中 `packages/sdk/src/index.ts` 的 `.includes` 检查可追加 `./reporting`。

- [ ] **Step 4: 验证**

Run: `pnpm typecheck:web`
Expected: PASS。
Run: `pnpm test:frontend`
Expected: `Frontend completeness check passed.`
Run: `pnpm build:web`
Expected: PASS。

- [ ] **Step 5: 提交**

```powershell
git add apps/web/src/views/reporting/ReportCenterView.vue apps/web/src/router/index.ts apps/web/src/layouts/DefaultLayout.vue scripts/test/check-frontend.mjs
git commit -m "feat(stage-4f-1): add report center page and navigation"
```

---

### Task 11: Stage 4F 接口集成测试、脚本与 package.json

**Files:**
- Create: `tests/api/stage4f_test.go`
- Create: `scripts/test/stage4f-api.ps1`
- Modify: `package.json`（scripts 增加 `"test:api:stage4f"`）
- Modify: `scripts/test/check-frontend.mjs`（package.json 断言追加 `test:api:stage4f`）

- [ ] **Step 1: 测试文件骨架与公共助手（`tests/api/stage4f_test.go`）**

文件头：
```go
//go:build integration

package api_test
```
可复用同包测试助手（同 `-tags=integration` 编译）：`newClient/login`、`admin.mustGet/mustPost/expectError`、`listItems/findItem/text/getArray`、`stage4ERaw`/`stage4ERawWithHeaders`/`stage4EMustDo`/`stage4EMustArray`/`stage4EExpectError`/`stage4ERequireAbsent`/`stage4ERequirePresent`、`stage4EArrayField`、`stage4EFindAudit`、`stage4EVersion`、`stage4EEnsureRole`/`stage4ESetRolePermissions`/`stage4EEnsureUser`、`stage4EUpsertPolicy`/`stage4EListPolicies`/`stage4EDeletePolicy`、`stage4EFindOrgByCode`、`stage4BInt`、`stage4BUnique`、`todayUTC`、`stage4CStringArray`、`stage4B2ADeactivateActiveFlows`（或 `stage4CDeactivateApprovalFlows`）。

新增助手（全部放本文件）：
```go
func stage4FDB(t *testing.T) *pgxpool.Pool          // 读取 DATABASE_URL（缺失则 t.Fatal），pgxpool.New，t.Cleanup 关闭
func stage4FQueryString(t *testing.T, db *pgxpool.Pool, query string, args ...any) string
func stage4FQueryInt(t *testing.T, db *pgxpool.Pool, query string, args ...any) int
func stage4FDecimal(t *testing.T, m map[string]any, key string) decimal.Decimal // 解析字符串/数字
func stage4FMustData(t *testing.T, c *client, key string, params url.Values) map[string]any
    // GET /reports/<key>/data?...；status 200；调用 stage4EMustDo 或 stage4ERaw + stage4EMap
func stage4FFetchAll(t *testing.T, c *client, key string, params url.Values) ([]map[string]any, map[string]any)
    // page_size=200 循环翻页直到取完；每页断言 total/page/page_size 一致且 totals 全等；返回 items 与最后一页结果
func stage4FDownload(t *testing.T, c *client, path string) ([]byte, http.Header)
    // http.NewRequest(GET, c.baseURL+apiPrefix+path)，Bearer token；读取全部 body 与 headers
func stage4FParseCSV(t *testing.T, body []byte) [][]string
    // 断言 UTF-8 BOM；去掉 BOM 后用 encoding/csv 解析全部记录
func stage4FParseXLSX(t *testing.T, body []byte) [][]string
    // archive/zip 打开，读取 xl/worksheets/sheet1.xml，encoding/xml 解析 <row>/<c t="inlineStr"><is><t>；返回每行单元格文本
func stage4FCell(v any) string
    // nil→""；string→原样；float64 且为整数→strconv.FormatInt；JSON number 非整数用 strconv.FormatFloat('f', -1, 64)；其他 fmt.Sprint
func stage4FDrilldown(t *testing.T, row map[string]any) (string, map[string]string)
func stage4FCleanupReportingState(t *testing.T, admin *client, roleIDs []string, userIDs []string, orgIDs []string)
    // 删除这些主体的 field_policies 与 data-scope rules（复用 stage4EListPolicies、mustRawArray("/system/data-scope/rules")、stage4EDeletePolicy、DELETE /system/data-scope/rules/{subject_type}/{subject_id}）
func stage4FFindTrialBalanceClosing(t *testing.T, admin *client, asOf, code string) decimal.Decimal
    // GET /finance/reports/trial-balance?start_date=2000-01-01&end_date=<asOf>，在 data.rows 找到 code 返回 closing
```
`test` 主函数 `TestStage4F(t *testing.T)`：admin 登录，`db := stage4FDB(t)`，`now := time.Now().UTC()`、`today := todayUTC()`；执行 `ensureTestYear(t, admin, now.Year())`、`stage4D1EnsureGLPeriodOpen`、`stage4C2EnsurePeriodOpen`（与 4E 相同，测试结束 defer 恢复），`stage4B2ADeactivateActiveFlows(t, admin)`（避免审批干扰，虽然本阶段只读）；获取组织 `HQ`、`DEPT-EAST`、`DEPT-SOUTH` 的 ID；设置 `tenantID` 查询自 DB 或使用默认租户常量（`SELECT id::text FROM erp.tenants LIMIT 1`）；依次执行下面 6 个 `t.Run`。

- [ ] **Step 2: 子测试 1 `catalog_permissions_and_parameter_validation`**

1. 管理员 `GET /reports` → `items` 长度 11，key 顺序为：
   `sales-detail, sales-gross-profit, sales-summary, purchase-detail, purchase-summary, inventory-aging, inventory-balance, inventory-transactions, ap-aging, ar-aging, subledger-gl-reconciliation`；每个含 `key/title/category/description` 且非空。
2. 管理员 `GET /reports/sales-detail` → `key/title/category/description/params/columns/exportable=true`；metadata 中 `params` 包含 `doc_type` 且其 `options` 含 `shipment`/`return`；`columns` 含 `unit_cost`、`cost_amount`。`GET /reports/inventory-balance/data?page_size=1` → 200，响应含 `report_key="inventory-balance"`、`columns/items/total/page=1/page_size=1/totals/generated_at`，`total>0`，`items` 长度 1；`X-Permission-Version` 头为非空正整数；`GET /reports/unknown` 与 `/reports/unknown/data`、`/reports/unknown/export?format=csv` → 404 `NOT_FOUND`。
3. `/report-options` 管理员 200：`customers`、`suppliers`、`warehouses`、`materials` 均为非空数组且元素含 `id/code/name`；`/report-options?keyword=CUS-DEMO-001` 的 customers 包含 `CUS-DEMO-001`、数量 ≤ 全量且不包含明显无关项（如 `SUP-DEMO-001`）。
4. 创建角色 `stage4f_perm_role` / 用户 `stage4f_perm_user`（org = DEPT-EAST，密码 `Demo@123456`）；`stage4FCleanupReportingState`。权限 `[]` 时：`GET /reports`、`/reports/sales-summary`、`/reports/sales-summary/data`、`/report-options`、`GET /reports/sales-summary/export?format=csv` 全部 403 `FORBIDDEN`。
5. 授予 `["report.read"]`：catalog/metadata/data/options 均 200；metadata `exportable=false`；导出（`/reports/inventory-balance/export?format=csv`）403 `FORBIDDEN`。再授予 `["report.read","report.export"]`：metadata `exportable=true`；导出 `inventory-balance` CSV 200 且 `Content-Type` 以 `text/csv` 开头、`Content-Disposition` 含 `report-inventory-balance-` 与 `.csv`、`X-Permission-Version` 存在。权限变更后 `stage4EVersion(t, user)` 递增（可选断言）。
6. 参数校验（管理员，均 400 `BAD_REQUEST`，且 `message` 包含对应参数名）：
   - `/reports/sales-summary/data?start_date=bad`
   - `/reports/sales-summary/data?start_date=2026-12-31&end_date=2026-12-01`（message 含 `start_date` 或 `end_date`）
   - `/reports/sales-summary/data?customer_id=not-a-uuid`
   - `/reports/sales-detail/data?doc_type=receipt`
   - `/reports/purchase-detail/data?doc_type=shipment`
   - `/reports/inventory-transactions/data?direction=sideways`
   - `/reports/ar-aging/data?as_of=2026-13-01`
   - `/reports/inventory-balance/data?page=0`、`?page_size=0`、`?page_size=201`、`?page=abc`
   - `/reports/inventory-balance/export?format=pdf`、无 `format`
7. 默认值：`GET /reports/sales-summary` 的 `params` 中 `start_date` = 当月 1 日（UTC）、`end_date` = 今天；`GET /reports/ar-aging` 的 `as_of` 默认今天；`GET /reports/sales-summary/data`（不带参数）200。

- [ ] **Step 3: 子测试 2 `core_reports_reconcile_with_subledger_and_gl`**

使用管理员 + SQL 计算期望值。**批次库龄夹具**：demo 初始物料均为非批次管理，先通过现有助手创建至少 1 个批次管理物料与正数批次库存，确保库龄报表覆盖批次行与非批次回退行：
```go
unit := findItem(listItems(admin, "/masterdata/units?keyword=PCS&page_size=20", http.StatusOK), "code", "PCS")
supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
warehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
batchMaterial := stage4D2CreateMaterial(t, admin, text(unit, "id"), text(vat0, "id"), "4F-AGE", true, false, 0)
batchNo := stage4BUnique("4F-BATCH")
stage4D2CreateBatchStock(t, admin, text(supplier, "id"), text(warehouse, "id"), text(batchMaterial, "id"), text(vat0, "id"), "3", "10", batchNo, "", "")
```
（若调用时审批流处于激活状态，先执行 `stage4B2ADeactivateActiveFlows(t, admin)`；夹具产生的收货/发票/凭证会同时被后续 SQL 期望值自然纳入核对。）

先查数据日期范围：
```sql
SELECT to_char(LEAST(
  (SELECT min(shipment_date) FROM erp.sales_shipments WHERE tenant_id=$1),
  (SELECT min(return_date) FROM erp.sales_returns WHERE tenant_id=$1)), 'YYYY-MM-DD'),
 to_char(GREATEST(
  (SELECT max(shipment_date) FROM erp.sales_shipments WHERE tenant_id=$1),
  (SELECT max(return_date) FROM erp.sales_returns WHERE tenant_id=$1)), 'YYYY-MM-DD')
```
记为 `salesStart/salesEnd`（也可直接使用 `2026-01-01` 到 `today`；若 demo 数据跨日期，用实际范围保证非空）。采购同理 `purchaseStart/purchaseEnd`。

**(a) 销售**
- `sales-summary?start_date=salesStart&end_date=salesEnd&page_size=200`：`stage4FFetchAll`；断言 `total == len(items)`，样例行数 >0。
  - SQL 期望（发货）：`SELECT count(DISTINCT s.id), COALESCE(SUM(l.base_amount),0), COALESCE(SUM(l.base_tax_amount),0), COALESCE(SUM(l.base_gross_amount),0) FROM erp.sales_shipments s JOIN erp.sales_shipment_lines l ON ... WHERE s.tenant_id=$1 AND s.status='posted' AND s.shipment_date BETWEEN $2::date AND $3::date`；退货同理。
  - `totals.shipment_count` / `shipment_base_net` / `shipment_base_tax` / `shipment_base_total` / `return_count` / `return_base_*` 与 SQL 一致（decimal 比较，计数 `stage4BInt` 或 helper）；`totals.net_sales_base = shipment_base_net - return_base_net`。并把各行对应字段相加检查与 totals 一致。
  - 每行 `drilldown.report_key == "sales-detail"`，params 含 `start_date` = 该月 `YYYY-MM-01`、`end_date` = 该月最后一天、`customer_id` 非空；用该 params 调 `sales-detail`（不带分页时用 `stage4FFetchAll`）并断言：该客户该月明细中 `doc_type=shipment` 的 `base_net` 合计 = 行 `shipment_base_net`，`doc_type=return` 的 `base_net` 合计 = 行 `return_base_net`（decimal 4 位）。
- `sales-detail?start_date=salesStart&end_date=salesEnd`：`items, res := stage4FFetchAll`；断言 `total == len(items)` 且 = SQL `count(*)`（发货行 + 退货行，仅 posted）；按 SQL 求和 `quantity/base_net/base_tax/base_gross/cost_amount` 与 `res.totals` 一致（字段可能是字符串）；每行无 `drilldown`；`doc_type` 仅 `shipment/return`。
  - `doc_type=return` 过滤：`total` = SQL 退货行数，所有 item `doc_type == "return"`；`doc_type=shipment` 同理。
  - 指定客户筛选：`customer_id` 取 summary 第一行的 drilldown 值，断言 detail 所有返回行属于该客户（按 `customer_name` 与 summary 行一致即可）且只覆盖该月（`date` 前缀月份）。
- `sales-gross-profit?start_date=salesStart&end_date=salesEnd`：`items, res := stage4FFetchAll`；SQL 期望净收入 = 发货 `SUM(base_amount)` - 退货 `SUM(base_amount)`，成本 = 发货 `SUM(cost_amount)` - 退货 `SUM(cost_amount)`；断言 `res.totals.net_revenue_base`、`cost_base`、`gross_profit_base`、`gross_margin_pct` 与公式一致（毛利率用 `gross/revenue*100` 四舍五入 2 位；收入 0 为 `0.00`）；逐行检查 `gross_profit_base = net_revenue_base - cost_base` 且 `gross_margin_pct` 公式一致；每行 drilldown 指向 `sales-detail` 且 params 含 `customer_id/material_id/start_date/end_date`。

**(b) 采购**
- `purchase-summary?start_date=purchaseStart&end_date=purchaseEnd` 与 `purchase-detail?start_date=purchaseStart&end_date=purchaseEnd` 按销售相同方式核对：
  - 收货：`purchase_receipts pr JOIN purchase_receipt_lines l JOIN purchase_orders po`（`pr.status='posted'`），`count(DISTINCT pr.id)`、`SUM(l.base_amount/base_tax_amount/base_gross_amount)`；
  - 退货：`purchase_returns r JOIN purchase_return_lines l`（`r.status='posted'`）同列求和；
  - summary totals 与 SQL 一致，net = receipt - return；summary 行 drilldown → `purchase-detail` 带 `supplier_id` 与月份首末日，调用 drilldown 后该供应商当月收货/退货 `base_net` 合计分别等于 summary 行；
  - detail total 与行数 = 收货行 + 退货行；totals 的 `quantity/base_net/base_tax/base_gross/cost_amount` 与 SQL 一致，其中 `cost_amount` 收货 = `SUM(l.base_amount)`、退货 = `SUM(l.cost_amount)`，`quantity` 两分支 `SUM(l.quantity)`。`doc_type=receipt`/`return` 过滤与服务端返回类型一致。

**(c) 库存**
- `inventory-balance` 全量：`totals.on_hand/reserved/available/inventory_value` 与 SQL 一致（`inventory_value = SUM(round(on_hand*avg_cost,4))`），`total = count(*)`（tenant）；逐行检查 `inventory_value == round(on_hand*avg_cost,4)`。
- `inventory-transactions` 全量：`total = count(*)`；`totals.quantity = SUM(quantity)`（6 位）、`totals.amount = SUM(amount)`（4 位）；每行 `unit_cost/amount` 与 SQL 筛选某个 `biz_code` 一致（抽样/全量 SQL 对照）。
- `inventory-aging?as_of=today`：`items, res := stage4FFetchAll`；断言 `res.totals.on_hand == inventory-balance totals.on_hand` 且 `res.totals.inventory_value == inventory-balance totals.inventory_value`；存在至少一行 `batch_no != ""`（批次行）与至少一行 `batch_no == ""`（非批次/回退行）；每行 `bucket` 与 `age_days` 阈值一致、`age_days >= 0`；用同一 `warehouse_id`/`material_id` 筛选 `inventory-aging` 与 `inventory-balance`，两者 `totals.on_hand` 与 `totals.inventory_value` 相等；选一个 `batch_no != ""` 行断言其 `receipt_date` 等于 SQL `inventory_batches.created_at::date`。验证 aging 行 drilldown 指向 `inventory-transactions`。

**(d) 账龄**
- `ar-aging?as_of=today` 与 `ap-aging?as_of=today`：`items, res := stage4FFetchAll`。
  - SQL 过滤：`tenant_id=$1 AND invoice_type='receivable'/'payable' AND status IN ('open','partially_paid') AND invoice_date <= $today::date AND (base_total_amount-base_paid_amount-base_credited_amount+base_revalued_amount) > 0`。
  - 断言 `res.totals.invoice_count = count(*)`；`res.totals.total_outstanding = SUM(outstanding)`；各桶合计与 SQL `SUM(CASE WHEN ($today::date - due_date) <= 0 / BETWEEN 1 AND 30 / 31 AND 60 / 61 AND 90 / > 90 THEN outstanding ELSE 0 END)` 一致；逐行检查各桶之和 = `total_outstanding` 且行 bucket 值之和等于 totals；`stage4FFetchAll` 行数 = 按 partner 分组数；`ar-aging` 不包含 `supplier` 类型数据由 org 查询自然区分。
- 触发字段保护前置：管理员不受影响；字段权限测试在子测试 3 单独验证。

**(e) 子账-总账对账**
- `subledger-gl-reconciliation?as_of=today` → items 长度 3，顺序 `ap, ar, inventory`，每行含 `account/account_code/account_name/subledger_amount/gl_amount/difference/status`。
- 映射编码断言 `ap → 2202`、`ar → 1122`、`inventory → 1405`。
- 断言 `difference = subledger_amount - gl_amount`（decimal 4 位），`status == "balanced"` 当且仅当 `|difference| <= 0.01` 否则 `"mismatch"`。
- GL 金额与既有试算平衡表一致：`stage4FFindTrialBalanceClosing(t, admin, today, code)` 取 1122/2202/1405 的 `closing`；期望：`ar.gl_amount == closing(1122)`、`ap.gl_amount == -closing(2202)`、`inventory.gl_amount == closing(1405)`（试算平衡为 debit-credit 余额；AP 方向取反）。
- 子账金额与 SQL 公式一致（管理员 all 范围）：
  - `ar`：`SUM(finance_invoices.base_total_amount WHERE invoice_type='receivable' AND invoice_date<=today)` - `SUM(finance_credit_notes.base_amount WHERE credit_type='sales_return' AND note_date<=today)` + `SUM(finance_credit_note_refunds.base_amount JOIN credit_notes WHERE refunds.status='posted' AND refund_date<=today AND credit_type='sales_return')` - `SUM(finance_payments.base_amount WHERE payment_type='receipt' AND payment_date<=today)`；
  - `ap` 将类型替换为 `payable/purchase_return/payment`；
  - `inventory`：`SUM(round(on_hand*avg_cost,4))`（当前余额）。
- 钻取：`ar` → `ar-aging` 且 params `{as_of: today}`；`ap` → `ap-aging`；`inventory` → `inventory-balance`。用 drilldown params 调目标报表返回 200。

- [ ] **Step 4: 子测试 3 `field_permissions_mask_and_deny_api_and_exports`**

准备：角色 `stage4f_field_role`、用户 `stage4f_field_user`（org DEPT-EAST，密码同上），权限 `["report.read","report.export"]`；清理该角色/用户/组织相关 policies 与 rules；设置角色策略：
- `inventory.balance.avg_cost = mask`（write_allowed false）
- `inventory.transaction.unit_cost = mask`
- `inventory.transaction.amount = deny`
- `finance.invoice.total_amount = mask`
（其它受保护字段保持默认 deny。）

登录 `limited := newClient(t).login("stage4f_field_user", password)`，断言：
1. 元数据：
   - `/reports/inventory-balance` columns 含 `avg_cost`、`inventory_value`；`exportable=true`。
   - `/reports/sales-detail` columns 含 `unit_cost`、**不含** `cost_amount`。
   - `/reports/sales-gross-profit` columns **不含** `cost_base`、`gross_profit_base`、`gross_margin_pct`，仍含 `net_revenue_base`。
   - `/reports/inventory-transactions` columns 含 `unit_cost`、不含 `amount`。
   - `/reports/ar-aging` columns 含金额桶与 `total_outstanding`；`/reports/subledger-gl-reconciliation` columns 含 4 个保护列（因 ar/ap 与 inventory 行 mask）。
2. API 行/合计：
   - `inventory-balance` data：每个 item `avg_cost=="***"`、`inventory_value=="***"`、`on_hand` 为数字字符串；`totals["inventory_value"]=="***"`、`totals` 不含 `avg_cost`（不可合计）；`totals["on_hand"]` 可解析。
   - `inventory-transactions` data：每个 item `unit_cost=="***"` 且 `amount` key 不存在；`totals` 含 `unit_cost` 不存在、含 `amount` 不存在、含 `quantity`。
   - `sales-detail` data：每个 item `unit_cost=="***"` 且 `cost_amount` 不存在；`totals` 不含 `cost_amount`。
   - `sales-gross-profit` data：item 不含 `cost_base/gross_profit_base/gross_margin_pct`；`totals` 不含三者，含 `net_revenue_base`。
   - `ar-aging` data：每项 `current/days_1_30/days_31_60/days_61_90/days_90_plus/total_outstanding` 均为 `"***"`，`invoice_count` 为数字；`totals` 六个金额键均为 `"***"`、`invoice_count` 为数字。
   - `subledger-gl-reconciliation` data：3 行均存在且 `subledger_amount/gl_amount/difference/status` 均为 `"***"`（`account/account_code/account_name` 原样）。
3. 导出：
   - CSV `inventory-balance`：200；`Content-Type` 以 `text/csv` 开头；`Content-Disposition` 含 `report-inventory-balance-`、`.csv`；`X-Permission-Version` 存在；解析 CSV：表头含“平均成本”“库存价值”，所有数据行对应列值 `"***"`，合计行对应列 `"***"`，表头不含被拒绝列。
   - CSV `sales-detail`：表头不含“成本金额”，含“单位成本”，数据行单位成本列全为 `"***"`，合计行该列为空（不可合计）。
   - CSV `sales-gross-profit`：表头只有 6 列（月份、客户编码、客户名称、物料编码、物料名称、净收入），不含“成本/毛利/毛利率”。
   - XLSX `inventory-balance`：200；`Content-Type` 为 `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`；文件名 `.xlsx`；`stage4FParseXLSX` 行数 = data 行数 + 表头 1 + 合计 1；库存价值列数据行与合计行均为 `"***"`；不存在任何未脱敏的库存价值原始数字（可用 API 管理员值对比或断言该列全部 `"***"`）。
   - 审计：遍历 `stage4EAuditLogs(t, admin)` 查找 `action=="report.export"`、`resource_id=="inventory-balance"` 且 `after_data.format=="csv"` 的记录（因为随后还会执行 xlsx 导出，不能只取最新一条）；断言 `resource_type=="report"`、`after_data` 含 `report_key/format/params/row_count` 四个键（且键集合恰为这 4 个）、`row_count == 数据行数`、`params` 为对象；断言 `after_data` 序列化后不含数据行内容（不含 `material_code` 字段/材料编码，也不含报表数据行数组）。
4. 切换 deny 行级：管理员 `stage4EUpsertPolicy(t, admin, "role", fieldRoleID, "finance.invoice", "total_amount", "deny", false)`；重新请求：
   - `/reports/subledger-gl-reconciliation` metadata 仍含 4 个保护列（inventory 行 mask 仍可见）；
   - data：`ar` 与 `ap` 行不含 `subledger_amount/gl_amount/difference/status`；`inventory` 行四列仍为 `"***"`；3 行顺序不变；
   - CSV 导出 reconciliation：表头含 4 个保护列标题；`ar`/`ap` 行对应单元格为空字符串；`inventory` 行对应单元格为 `"***"`；合计行（仅第一列 `合计`）其余列为空。
   - 再将 `inventory.balance.avg_cost` 设为 `deny`：`/reports/subledger-gl-reconciliation` metadata 与 data 中 4 个保护列完全消失；`inventory-balance` metadata 中 `avg_cost`/`inventory_value` 列消失、data item 不含这两个 key、CSV 表头不含“平均成本/库存价值”。
5. 清理：`t.Cleanup` 删除该角色/用户/组织相关 policies。用 `stage4EListPolicies` 按 subject 删除。

- [ ] **Step 5: 子测试 4 `data_scope_filters_reports_and_exports`**

准备：角色 `stage4f_scope_role`、用户 `stage4f_scope_user`（org = DEPT-EAST，密码同上），权限 `["report.read","report.export"]`；`stage4FCleanupReportingState` 清理 rules/policies；设置角色 allow 策略：`inventory.balance.avg_cost`、`inventory.transaction.unit_cost`、`inventory.transaction.amount`、`finance.invoice.total_amount` 均为 `allow`（仅读，write_allowed false）。登录 `scoped`。默认数据范围为 `self`（先查询 `GET /system/data-scope/users/:id` 断言 `effective_scope=="self"`）。
- 计算 east 组织 scope 期望：`orgFilter` 为 `org_id = $eastID`（self 语义）。
  - `inventory-balance`（scoped 用户，fetch all）：`total = SQL count(tenant + org_id=east)`；`totals.on_hand/inventory_value` 与 SQL 一致；所有返回仓库编码属于 SQL `SELECT DISTINCT w.code FROM inventory_balances b JOIN warehouses w ... WHERE org_id=east` 的集合；断言 `scopedTotal <= adminTotal`（且若 SQL 显示 south 有数据则严格小于）。
  - `inventory-transactions`：`total` 与 `totals.quantity/amount` 与 SQL `org_id=east` 一致；数据行都能在 east 的仓库集合中。
  - `ar-aging?as_of=today`：`totals.total_outstanding` 与 SQL `finance_invoices` 限定 `org_id=east` 的未结清余额一致。
  - `subledger-gl-reconciliation?as_of=today`：三行 `subledger_amount`/`gl_amount` 与限定 `org_id=east` 的 SQL 公式（GL 用 `v.org_id=east`）一致；`difference/status` 与公式一致。
  - CSV 导出 `inventory-balance`：数据行数 = scoped `total`；每行仓库编码在 east 集合；合计行与 API `totals` 一致。
- 规则即时生效：管理员 `PUT /system/data-scope/rules` body `{"subject_type":"role","subject_id":roleID,"data_scope":"company"}` → 200；同一 `scoped` token 下一请求：
  - `GET /system/data-scope/users/:id` 断言 `effective_scope=="company"`、`effective_source=="role"`；取 `accessible_organizations` 的 ID 集合；
  - `inventory-balance` total 等于 SQL 以 `org_id = ANY(accessibleIDs)` 统计（或 `EXISTS` 按 path，见下）；且与 self 的结果不同（若数据存在多层组织，则 total 更大）。
  - 再 `PUT` 规则为 `dept`；下一请求断言 `effective_scope=="dept"`，inventory-balance total 与 SQL 按组织 path 前缀（`EXISTS (SELECT 1 FROM organizations o WHERE o.id=b.org_id AND (o.path = eastPath OR o.path LIKE eastPath || '/%'))`）一致。
  - 注意：由于 authmw 的 company 路径基于用户组织向上找 `type='company'` 的祖先，测试使用 effective API 返回的 `accessible_organizations` 与 SQL 对照，避免硬编码组织层级。
- 清理：`t.Cleanup` 删除该角色/用户/组织相关 rules（`DELETE /system/data-scope/rules/{subject_type}/{subject_id}`）与 policies。

- [ ] **Step 6: 子测试 5 `pagination_export_drilldown_empty_and_errors`**

1. **分页**：管理员请求 `inventory-transactions?page=1&page_size=2` 与 `page=2&page_size=2`：`total > 2`（demo 数据保证）；两页各 2 条（或末页 ≤2），无重复行（用 `date+biz_code+material_code+quantity` 元组去重）；两页 `total` 与 `totals` 完全一致；`page` 回显正确。`stage4FFetchAll` 默认按页遍历收集的行应等于导出 CSV 数据行顺序。
2. **CSV 导出一致性**：`inventory-transactions/export?format=csv&page=2&page_size=2`（确认导出忽略分页返回全量）：解析 CSV：
   - 第 1 行表头 = metadata columns 的 `title` 顺序；
   - 数据行数 = API `total`；每行每列 = `stage4FCell(item[col.Key])`；
   - 最后一行合计行：第一列 `"合计"`，其余列按 API `totals`（不在 totals 的列空字符串）；
   - 200 响应头：`Content-Type` 含 `text/csv`、`Content-Disposition` 匹配 `attachment; filename="report-inventory-transactions-\d{8}-\d{6}\.csv"`、`X-Permission-Version` 非空。
3. **XLSX 导出一致性**：同报表 `format=xlsx`；解析 `stage4FParseXLSX`：行数 = 数据行数 + 2；第 1 行 = 表头；数据行与 CSV 数据行逐格相等；最后一行合计行相等；`Content-Type` 为 XLSX MIME、`Content-Disposition` `.xlsx`、`X-Permission-Version` 非空。另对 `inventory-balance`（带 mask 角色）已有子测试 3 覆盖掩码导出，这里用管理员校验数值一致。
4. **过滤一致性**：选一个 `warehouse_id`（来自 inventory-balance 行），请求 `inventory-transactions?warehouse_id=<id>&page_size=200` 得到 `filteredTotal/totals`，导出 CSV 同参数的数据行数 = `filteredTotal` 且合计行 = `totals`；所有行仓库编码一致。
5. **钻取**：
   - `sales-summary` 首行 drilldown → 目标 `sales-detail`，params 含 `start_date/end_date/customer_id`；调用目标报表 `stage4FFetchAll` 返回 200 且行数 >0（若该月无明细则至少 200 且 total 一致；demo 数据应 >0）。
   - `sales-gross-profit` 首行 drilldown → `sales-detail`，params 含 `customer_id/material_id/start_date/end_date`。
   - `inventory-balance` 首行 drilldown → `inventory-transactions`，params 含 `warehouse_id/material_id`；调用目标返回 200 且 total>0。
   - `inventory-aging` 首行 drilldown → `inventory-transactions`。
   - `subledger-gl-reconciliation` 三行 drilldown 分别 `ar-aging`（params.as_of=today）、`ap-aging`（as_of）、`inventory-balance`；逐一点击目标报表 200。
6. **空态与错误**：
   - `sales-detail?start_date=1990-01-01&end_date=1990-01-02` → 200，`items==[]`，`total==0`，`totals` 为 0 值（decimal 字段 "0.0000"/"0.000000" 或全为 0；按实现断言每个 summable 字段可解析且为 0）。
   - CSV 导出同空筛选：仅 2 行（表头 + 合计行），合计行第一列 `"合计"`。
   - `ar-aging?as_of=1990-01-01` → 200，`items==[]`、`total==0`。
   - 错误：`GET /reports/unknown/export?format=csv` 404 `NOT_FOUND`；`GET /reports/inventory-balance/export?format=pdf` 400 `BAD_REQUEST`；`GET /reports/inventory-balance/data?page_size=201` 400；非法日期 400。
7. **审计**：管理员导出后遍历 `stage4EAuditLogs(t, admin)`，查找 `action=="report.export"`、`resource_id=="inventory-transactions"` 且 `after_data.format=="csv"` 的记录；断言 `after_data.report_key=="inventory-transactions"`、`after_data.row_count == total`、`after_data.params` 存在且为对象（含 `format` 之外的筛选参数）。

- [ ] **Step 7: 子测试 6 `large_dataset_pagination_performance_smoke`**

1. 取一个现有仓库+物料（SQL `SELECT tenant_id, org_id, warehouse_id, material_id FROM erp.inventory_balances LIMIT 1`）与创建人（`SELECT id FROM erp.users LIMIT 1`）。
2. 插入 2,000 条流水（幂等先删除旧测试数据）：
   ```sql
   DELETE FROM erp.inventory_transactions WHERE tenant_id = $1 AND biz_code LIKE 'STAGE4F-PERF-%';
   INSERT INTO erp.inventory_transactions
     (id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type, biz_id, biz_code,
      quantity, unit_cost, amount, occurred_at, created_by)
   SELECT gen_random_uuid(), $1, $2, $3, $4, 'in', 'purchase_receipt', gen_random_uuid(),
          'STAGE4F-PERF-' || g, 1.000000, 1.000000, 1.0000,
          timestamptz '2026-12-31 12:00:00+00' - (g || ' seconds')::interval, $5
   FROM generate_series(1, 2000) AS g;
   ```
   `t.Cleanup` 删除 `biz_code LIKE 'STAGE4F-PERF-%'`（tenant 条件）。
3. 先发一次预热请求，再计时请求 `GET /reports/inventory-transactions/data?keyword=STAGE4F-PERF&page=1&page_size=50`（使用 `stage4ERaw` 或 `stage4EMustDo`，`time.Since(start)`）：断言 status 200、`total == 2000`、`items` 长度 50、耗时 `< 2*time.Second`（记录耗时 `t.Logf`）。可再请求 `page=2&page_size=50` 断言两页无重复、`total` 仍 2000。
4. 断言索引存在：SQL `SELECT count(*) FROM pg_indexes WHERE schemaname='erp' AND indexname='inventory_transactions_report_idx'` 返回 1；可额外执行 `EXPLAIN` 仅记录日志（不断言计划节点，避免小表统计信息导致 seq scan）。
5. 删除插入数据并断言 `total` 恢复（可选）。

- [ ] **Step 8: 集成脚本与 package.json**

复制 `scripts/test/stage4e-api.ps1` 为 `scripts/test/stage4f-api.ps1`，替换：
- `$testDatabase = 'mlf_erp_stage4f_test'`
- `$apiPort = 18107`
- `$apiProcessName = 'api-stage4f'`
- 输出文案 `Stage 4F`（数据库重置/失败提示/测试运行）
- 测试命令 `go test -tags=integration ./tests/api -run 'TestStage4F' -count=1 -v`
- 其余流程（端口检查、Docker/Postgres 等待、重置库、migrate up、seed、demo、构建/启动 API、等待 readyz、设置 `TEST_API_BASE_URL`、finally 清理进程与日志）保持不变。`DATABASE_URL` 在脚本开头已设置为测试库，`go test` 子进程会继承，供 `stage4FDB` 使用。

`package.json` scripts 在 `test:api:stage4e` 后追加：
```json
"test:api:stage4f": "powershell -ExecutionPolicy Bypass -File ./scripts/test/stage4f-api.ps1",
```
`scripts/test/check-frontend.mjs` 的 `package.json` 断言数组追加 `'test:api:stage4f'`。

- [ ] **Step 9: 运行 Stage 4F 集成测试**

Run: `pnpm test:api:stage4f`
Expected: `TestStage4F` 6 个子测试全部 PASS；记录耗时与性能烟测耗时。
Run（连跑第二次验证可重复）: `pnpm test:api:stage4f`
Expected: 再次全部 PASS（测试数据清理生效，无残留依赖）。

- [ ] **Step 10: 提交**

```powershell
git add tests/api/stage4f_test.go scripts/test/stage4f-api.ps1 package.json scripts/test/check-frontend.mjs
git commit -m "test(stage-4f-1): add stage 4f reporting API integration tests"
```

---

### Task 12: 迁移/数据/OpenAPI/干净库回归、文档与最终交付

**Files:**
- Modify: `README.md`
- Modify: `docs/superpowers/plans/2026-11-25-audit-follow-up.md`
- Modify: `docs/api/README.md`
- Create: `docs/reports/2026-12-31-stage-4f-1-core-reporting.md`

- [ ] **Step 1: 迁移 38 验证（空库往返 + 升级 + 幂等）**

空库 up/down/up：
```powershell
$c = docker compose -f deploy/compose/docker-compose.dev.yml ps -q postgres
docker exec $c psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS mlf_erp_stage4f_mig WITH (FORCE);" -c "CREATE DATABASE mlf_erp_stage4f_mig OWNER mlf;"
$env:APP_ENV='test'; $env:DB_ENABLED='true'; $env:DATABASE_URL='postgres://mlf:mlf@localhost:5432/mlf_erp_stage4f_mig?sslmode=disable'
go run ./cmd/migrate -direction up
docker exec $c psql -U mlf -d mlf_erp_stage4f_mig -Atc "SELECT version||':'||dirty FROM schema_migrations; SELECT count(*) FROM erp.permissions WHERE code IN ('report.read','report.export'); SELECT count(*) FROM erp.role_permissions rp JOIN erp.roles r ON r.id=rp.role_id AND r.tenant_id=rp.tenant_id WHERE r.code='admin' AND rp.permission_code IN ('report.read','report.export'); SELECT count(*) FROM pg_indexes WHERE schemaname='erp' AND indexname IN ('sales_shipments_report_idx','sales_returns_report_idx','purchase_receipts_report_idx','purchase_returns_report_idx','finance_invoices_aging_idx','inventory_transactions_report_idx','inventory_batch_balances_org_idx');"
go run ./cmd/migrate -direction down -steps 1
docker exec $c psql -U mlf -d mlf_erp_stage4f_mig -Atc "SELECT version||':'||dirty FROM schema_migrations; SELECT count(*) FROM erp.permissions WHERE code IN ('report.read','report.export'); SELECT count(*) FROM pg_indexes WHERE schemaname='erp' AND indexname IN ('sales_shipments_report_idx','sales_returns_report_idx','purchase_receipts_report_idx','purchase_returns_report_idx','finance_invoices_aging_idx','inventory_transactions_report_idx','inventory_batch_balances_org_idx');"
go run ./cmd/migrate -direction up
docker exec $c psql -U mlf -d mlf_erp_stage4f_mig -Atc "SELECT version||':'||dirty FROM schema_migrations;"
```
Expected：up `38:false`、权限 2、admin 授权数 = admin 角色数×2（每租户至少 1 → 期望 ≥2）、索引 7；down `37:false`、权限 0、索引 0；再 up `38:false` 且权限/索引恢复。

升级库验证（已有 37 版数据/策略）：
```powershell
docker exec $c psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS mlf_erp_stage4f_upgrade WITH (FORCE);" -c "CREATE DATABASE mlf_erp_stage4f_upgrade OWNER mlf;"
$env:DATABASE_URL='postgres://mlf:mlf@localhost:5432/mlf_erp_stage4f_upgrade?sslmode=disable'
go run ./cmd/migrate -direction up; go run ./cmd/seed; go run ./cmd/demo
go run ./cmd/migrate -direction down -steps 1
docker exec $c psql -U mlf -d mlf_erp_stage4f_upgrade -Atc "SELECT 'version='||version||':'||dirty FROM schema_migrations; SELECT 'perm='||count(*) FROM erp.permissions WHERE code LIKE 'report.%'; SELECT 'policies='||count(*) FROM erp.field_permissions; SELECT 'invoices='||count(*) FROM erp.finance_invoices; SELECT 'transactions='||count(*) FROM erp.inventory_transactions;"
go run ./cmd/migrate -direction up
docker exec $c psql -U mlf -d mlf_erp_stage4f_upgrade -Atc "SELECT 'version='||version||':'||dirty FROM schema_migrations; SELECT 'perm='||count(*) FROM erp.permissions WHERE code LIKE 'report.%'; SELECT 'admin_grants='||count(*) FROM erp.role_permissions rp JOIN erp.roles r ON r.id=rp.role_id AND r.tenant_id=rp.tenant_id WHERE r.code='admin' AND rp.permission_code LIKE 'report.%'; SELECT 'policies='||count(*) FROM erp.field_permissions; SELECT 'invoices='||count(*) FROM erp.finance_invoices; SELECT 'transactions='||count(*) FROM erp.inventory_transactions;"
```
Expected：down 后 37:false、report 权限 0、既有 policies/invoices/transactions 计数保留；up 后 38:false、report 权限 2、admin 授权恢复、既有数据与策略计数不变。
幂等：对已升级库重复执行 up 迁移 SQL 两次（`Get-Content -Raw db/migrations/000038_reporting_core.up.sql | docker exec -i $c psql -U mlf -d mlf_erp_stage4f_upgrade -v ON_ERROR_STOP=1`），断言无报错且权限仍为 2、索引 7。

- [ ] **Step 2: 干净库 Stage 3B–4F 回归**

```powershell
docker exec $c psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS mlf_erp_stage4f_clean WITH (FORCE);" -c "CREATE DATABASE mlf_erp_stage4f_clean OWNER mlf;"
$env:APP_ENV='test'; $env:DB_ENABLED='true'; $env:DATABASE_URL='postgres://mlf:mlf@localhost:5432/mlf_erp_stage4f_clean?sslmode=disable'
go run ./cmd/migrate -direction up; go run ./cmd/seed; go run ./cmd/demo
go build -o dist/api-stage4f-clean.exe ./cmd/api
$env:HTTP_ADDR=':18108'; $env:LOG_LEVEL='error'
Start-Process -FilePath dist/api-stage4f-clean.exe -WorkingDirectory (Get-Location) -PassThru -NoNewWindow -RedirectStandardOutput dist/api-stage4f-clean.log -RedirectStandardError dist/api-stage4f-clean.err
# 等待 http://localhost:18108/readyz 返回 code=OK
$env:TEST_API_BASE_URL='http://localhost:18108'
go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v
# 结束后 taskkill 该进程并清理日志/exe（或复用 stage4e clean 脚本流程）
```
Expected：23 个顶层测试全部 PASS（Stage 3B–3K、4A、4B、4B-2A/2B/2C、4C、4C-2A/2B、4D-1/2、4E、4F），记录总耗时与 `TestStage4F` 耗时；失败需定位修复并全部重跑。`DATABASE_URL` 保持指向干净库供 `TestStage4F` 数据库断言使用。

- [ ] **Step 3: 数据核对 SQL（干净库）**

```sql
-- 权限/索引/孤儿
SELECT code, module, is_system, owner_tenant_id IS NULL AS global FROM erp.permissions WHERE code IN ('report.read','report.export') ORDER BY code;
SELECT r.code, count(*) FROM erp.role_permissions rp JOIN erp.roles r ON r.id=rp.role_id AND r.tenant_id=rp.tenant_id WHERE rp.permission_code IN ('report.read','report.export') GROUP BY r.code ORDER BY r.code;
SELECT count(*) AS orphan_role_permissions FROM erp.role_permissions rp LEFT JOIN erp.permissions p ON p.code=rp.permission_code WHERE p.code IS NULL;
SELECT indexname FROM pg_indexes WHERE schemaname='erp' AND indexname IN ('sales_shipments_report_idx','sales_returns_report_idx','purchase_receipts_report_idx','purchase_returns_report_idx','finance_invoices_aging_idx','inventory_transactions_report_idx','inventory_batch_balances_org_idx') ORDER BY indexname;
-- 报表审计样例（Stage4F 测试执行后）
SELECT action, resource_type, resource_id, after_data->>'format' AS format, after_data->>'row_count' AS row_count FROM erp.audit_logs WHERE action='report.export' ORDER BY created_at DESC LIMIT 5;
-- 核心口径（与 GET /reports/subledger-gl-reconciliation 对照）
SELECT 'inventory_sub' AS metric, COALESCE(SUM(round(on_hand*avg_cost,4)),0)::text AS value FROM erp.inventory_balances
UNION ALL SELECT 'gl_1405', COALESCE(SUM(l.debit-l.credit),0)::text FROM erp.gl_voucher_lines l JOIN erp.gl_vouchers v ON v.tenant_id=l.tenant_id AND v.id=l.voucher_id JOIN erp.gl_accounts a ON a.tenant_id=l.tenant_id AND a.id=l.account_id WHERE a.code='1405' AND v.status IN ('posted','reversed')
UNION ALL SELECT 'ar_sub', (COALESCE((SELECT SUM(base_total_amount) FROM erp.finance_invoices WHERE invoice_type='receivable'),0) - COALESCE((SELECT SUM(base_amount) FROM erp.finance_credit_notes WHERE credit_type='sales_return'),0) + COALESCE((SELECT SUM(rf.base_amount) FROM erp.finance_credit_note_refunds rf JOIN erp.finance_credit_notes c ON c.tenant_id=rf.tenant_id AND c.id=rf.credit_note_id WHERE rf.status='posted' AND c.credit_type='sales_return'),0) - COALESCE((SELECT SUM(base_amount) FROM erp.finance_payments WHERE payment_type='receipt'),0))::text
UNION ALL SELECT 'gl_1122', COALESCE(SUM(l.debit-l.credit),0)::text FROM erp.gl_voucher_lines l JOIN erp.gl_vouchers v ON v.tenant_id=l.tenant_id AND v.id=l.voucher_id JOIN erp.gl_accounts a ON a.tenant_id=l.tenant_id AND a.id=l.account_id WHERE a.code='1122' AND v.status IN ('posted','reversed')
UNION ALL SELECT 'ap_sub', (COALESCE((SELECT SUM(base_total_amount) FROM erp.finance_invoices WHERE invoice_type='payable'),0) - COALESCE((SELECT SUM(base_amount) FROM erp.finance_credit_notes WHERE credit_type='purchase_return'),0) + COALESCE((SELECT SUM(rf.base_amount) FROM erp.finance_credit_note_refunds rf JOIN erp.finance_credit_notes c ON c.tenant_id=rf.tenant_id AND c.id=rf.credit_note_id WHERE rf.status='posted' AND c.credit_type='purchase_return'),0) - COALESCE((SELECT SUM(base_amount) FROM erp.finance_payments WHERE payment_type='payment'),0))::text
UNION ALL SELECT 'gl_2202', COALESCE(SUM(l.credit-l.debit),0)::text FROM erp.gl_voucher_lines l JOIN erp.gl_vouchers v ON v.tenant_id=l.tenant_id AND v.id=l.voucher_id JOIN erp.gl_accounts a ON a.tenant_id=l.tenant_id AND a.id=l.account_id WHERE a.code='2202' AND v.status IN ('posted','reversed');
```
记录结果（子账/GL 差额可因手工/FX 凭证非零，与报表 difference/mismatch 一致）；检查无权限孤儿、7 个索引存在、审计行存在且 after_data 不含数据行。确认既有 Stage 4E 核对项（字段策略/数据范围规则/权限版本）未破坏。

- [ ] **Step 4: OpenAPI 解析校验**

用 `goccy/go-yaml` 临时 Go 程序（放临时目录、校验后删除）解析 `api/openapi.yaml`：
```go
var doc struct {
    Info struct{ Version string `yaml:"version"` } `yaml:"info"`
    Paths map[string]any `yaml:"paths"`
    Components struct {
        Schemas map[string]any `yaml:"schemas"`
        Headers map[string]any `yaml:"headers"`
    } `yaml:"components"`
}
```
断言：`Info.Version == "1.13.0"`；`Paths` 同时包含 `/reports`、`/report-options`、`/reports/{key}`、`/reports/{key}/data`、`/reports/{key}/export`；`Components.Schemas` 含 `ReportCatalogItem`、`ReportCatalogData`、`ReportParam`、`ReportColumn`、`ReportDefinition`、`ReportRow`、`ReportData`、`ReportOptions` 等；统计 `X-Permission-Version` 引用数 = 原 142 + 5（新增 5 个受保护 200 响应头，或按实际统计记录）；所有 `$ref` 指向的 schema/header 存在（可遍历字符串 `$ref` 验证）。记录 paths/schemas 总数。

- [ ] **Step 5: 文档与报告**

1. `README.md`：
   - 顶部状态行追加 `Stage 4F-1 核心报表中心`。
   - “当前能力”新增 `### Stage 4F-1 核心报表中心` 小节：11 个报表 key、`/reports*` 与 `/report-options` API、`report.read`/`report.export` 权限、字段/数据范围与导出审计、CSV/XLSX（50,000 行上限、`REPORT_EXPORT_TOO_LARGE`）、前端 `/reports` 报表中心与财务报表/VAT 复用入口、SDK `reportingApi`/OpenAPI 1.13.0、测试命令 `pnpm test:api:stage4f`（库 `mlf_erp_stage4f_test`、端口 18107）、已知限制（4F-2 定时导出/定义持久化/Dashboard；账龄时点限制；手工/FX 差异）。
2. `docs/superpowers/plans/2026-11-25-audit-follow-up.md`：Stage 4F 标题/状态注明 4F-1 已完成（报告链接），4F-2（定时导出/报表定义持久化/真实 Dashboard 指标）待后续；勾选 4F-1 已覆盖的验收项并标注剩余项归属 4F-2。
3. `docs/api/README.md`：补充报表 API 列表、二进制导出响应、`REPORT_EXPORT_TOO_LARGE`、`report.read`/`report.export`、`X-Permission-Version`/`Content-Disposition`。
4. 新建 `docs/reports/2026-12-31-stage-4f-1-core-reporting.md`：参考 Stage 4E 报告结构（目标/范围/非目标、实现摘要、权限与口径、提交流水表、验证证据含实际命令输出/耗时/测试数量/OpenAPI 统计/迁移结果/数据核对结果、独立复审轮次与最终结论、已知限制）。验证数据必须来自实际执行结果，禁止编造。

- [ ] **Step 6: 最终全量验证**

依次运行并记录输出：
```powershell
go vet ./...
go test ./... -count=1
pnpm typecheck:web
pnpm test:frontend
pnpm test:sdk:permission-version
pnpm build:web
pnpm test:api:stage4f   # 连续两次通过
```
Expected：全部 PASS；`go test ./...` 中 reporting domain/app/tabular 单测通过。

- [ ] **Step 7: 提交并推送**

```powershell
git add README.md docs/superpowers/plans/2026-11-25-audit-follow-up.md docs/api/README.md docs/reports/2026-12-31-stage-4f-1-core-reporting.md
git commit -m "docs(stage-4f-1): add reporting center report and roadmap status"
git status -sb
git push -u origin stage-4f-1-core-reporting
```

- [ ] **Step 8: 独立复审与修复回填**

按项目阶段流程发起独立规格复审与代码质量复审（使用 requesting-code-review 技能/独立子代理），每次修复提交后对最新 HEAD 重新发起复审，直到规格 **SPEC COMPLIANT** 且质量 **APPROVED**。将复审轮次、提交、修复内容与最终核验写入 `docs/reports/2026-12-31-stage-4f-1-core-reporting.md` 并提交/推送；若修复影响运行时代码，重新执行对应单测/接口测试及相关回归后再复审。

---

## 自检清单（planning 完成后核对）

- [ ] 规格 §1–§5 的每个报表 key、列、参数、权限、字段保护、数据范围、导出格式/上限、错误码、前端行为均映射到 Task 1–12。
- [ ] reconciliation key 全计划统一为 `subledger-gl-reconciliation`。
- [ ] 关键函数签名/类型名在 Task 2/4/5/6/7/8/9/10 之间一致（`domain.Query`、`ReportData`、`ReportRow`、`Repository`、`resolveParams`、`Metadata`、`DataResponse`、`ExportFile`、`ReportService`、`ReportRepository`、`reportingApi`）。
- [ ] 无 TBD/TODO/占位符；命令均可在 Windows PowerShell 执行；数据库名/端口/进程名与规格一致（`mlf_erp_stage4f_test`、18107、`api-stage4f`）。
- [ ] 导出审计 `report.export`、`X-Permission-Version`/CORS `Content-Disposition`、`fieldmw` 兼容、前端请求序号/权限刷新/空态错误态均已覆盖。
