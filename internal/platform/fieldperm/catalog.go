package fieldperm

import (
	"context"
	"regexp"
	"sort"
	"strings"
)

const (
	ReadAllow = "allow"
	ReadMask  = "mask"
	ReadDeny  = "deny"

	MaskedValue = "***"

	SubjectRole = "role"
	SubjectUser = "user"
	SubjectOrg  = "org"
)

// CatalogItem is the public, API-facing representation of a protected field.
type CatalogItem struct {
	Resource            string `json:"resource"`
	Field               string `json:"field"`
	Module              string `json:"module"`
	Label               string `json:"label"`
	DefaultReadMode     string `json:"default_read_mode"`
	DefaultWriteAllowed bool   `json:"default_write_allowed"`
}

type WriteRoute struct {
	Method  string
	Pattern string
	matcher *regexp.Regexp
}

type FieldDef struct {
	Resource    string
	Field       string
	Module      string
	Label       string
	ReadKeys    []string
	WriteKeys   []string
	WriteRoutes []WriteRoute
}

type ResourceDef struct {
	Resource     string
	Module       string
	Label        string
	PathPrefixes []string
	Fields       []FieldDef
}

func route(method, pattern string) WriteRoute {
	return WriteRoute{Method: method, Pattern: pattern, matcher: regexp.MustCompile(pattern)}
}

func issueRoutes() []WriteRoute {
	return []WriteRoute{route("POST", `^/finance/invoices/[^/]+/issue$`)}
}

var resources = []ResourceDef{
	{
		Resource:     "masterdata.partner",
		Module:       "masterdata",
		Label:        "客商",
		PathPrefixes: []string{"/masterdata/partners"},
		Fields: []FieldDef{
			{
				Resource: "masterdata.partner", Field: "phone", Module: "masterdata", Label: "联系电话",
				ReadKeys: []string{"phone"}, WriteKeys: []string{"phone"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/masterdata/partners$`),
					route("PUT", `^/masterdata/partners/[^/]+$`),
				},
			},
			{
				Resource: "masterdata.partner", Field: "email", Module: "masterdata", Label: "联系邮箱",
				ReadKeys: []string{"email"}, WriteKeys: []string{"email"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/masterdata/partners$`),
					route("PUT", `^/masterdata/partners/[^/]+$`),
				},
			},
			{
				Resource: "masterdata.partner", Field: "tax_no", Module: "masterdata", Label: "税号",
				ReadKeys: []string{"tax_no"}, WriteKeys: []string{"tax_no"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/masterdata/partners$`),
					route("PUT", `^/masterdata/partners/[^/]+$`),
				},
			},
		},
	},
	{
		Resource:     "masterdata.material",
		Module:       "masterdata",
		Label:        "物料",
		PathPrefixes: []string{"/masterdata/materials"},
		Fields: []FieldDef{
			{
				Resource: "masterdata.material", Field: "barcode", Module: "masterdata", Label: "条码",
				ReadKeys: []string{"barcode"}, WriteKeys: []string{"barcode"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/masterdata/materials$`),
					route("PUT", `^/masterdata/materials/[^/]+$`),
				},
			},
		},
	},
	{
		Resource:     "finance.invoice",
		Module:       "finance",
		Label:        "应收应付发票与贷项单",
		PathPrefixes: []string{"/finance/invoices", "/finance/credit-notes"},
		Fields: []FieldDef{
			{
				Resource: "finance.invoice", Field: "net_amount", Module: "finance", Label: "不含税金额",
				ReadKeys: []string{"net_amount", "base_net_amount"},
			},
			{
				Resource: "finance.invoice", Field: "tax_amount", Module: "finance", Label: "税额",
				ReadKeys: []string{"tax_amount", "base_tax_amount"},
			},
			{
				Resource: "finance.invoice", Field: "total_amount", Module: "finance", Label: "含税及结算金额",
				ReadKeys: []string{
					"total_amount", "base_total_amount", "base_revalued_amount",
					"paid_amount", "base_paid_amount", "outstanding_amount",
					"credited_amount", "base_credited_amount", "exchange_rate",
					"amount", "base_amount", "invoice_base_amount",
					"applied_amount", "applied_base_amount", "refunded_amount",
					"refunded_base_amount", "remaining_amount", "remaining_base_amount",
					"cash_base_amount", "fx_adjustment",
				},
			},
			{
				Resource: "finance.invoice", Field: "vat_invoice_no", Module: "finance", Label: "增值税发票号",
				ReadKeys: []string{"vat_invoice_no"}, WriteKeys: []string{"vat_invoice_no"},
				WriteRoutes: issueRoutes(),
			},
			{
				Resource: "finance.invoice", Field: "buyer_tax_no", Module: "finance", Label: "购方税号",
				ReadKeys: []string{"buyer_tax_no"}, WriteKeys: []string{"buyer_tax_no"},
				WriteRoutes: issueRoutes(),
			},
			{
				Resource: "finance.invoice", Field: "seller_tax_no", Module: "finance", Label: "销方税号",
				ReadKeys: []string{"seller_tax_no"}, WriteKeys: []string{"seller_tax_no"},
				WriteRoutes: issueRoutes(),
			},
		},
	},
	{
		Resource:     "finance.payment",
		Module:       "finance",
		Label:        "收付款",
		PathPrefixes: []string{"/finance/payments"},
		Fields: []FieldDef{
			{
				Resource: "finance.payment", Field: "amount", Module: "finance", Label: "金额",
				ReadKeys: []string{
					"amount", "base_amount", "allocated_amount", "base_allocated_amount",
					"unallocated_amount", "invoice_base_amount", "exchange_rate",
				},
				WriteKeys: []string{"amount"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/finance/payments$`),
				},
			},
			{
				Resource: "finance.payment", Field: "reference", Module: "finance", Label: "参考号",
				ReadKeys: []string{"reference"}, WriteKeys: []string{"reference"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/finance/payments$`),
				},
			},
		},
	},
	{
		Resource:     "inventory.balance",
		Module:       "inventory",
		Label:        "库存余额与估值",
		PathPrefixes: []string{"/inventory/balances", "/inventory/valuation"},
		Fields: []FieldDef{
			{
				Resource: "inventory.balance", Field: "avg_cost", Module: "inventory", Label: "平均成本与估值",
				ReadKeys: []string{"avg_cost", "value", "total_value"},
			},
		},
	},
	{
		Resource:     "inventory.transaction",
		Module:       "inventory",
		Label:        "库存流水、作业与出库成本",
		PathPrefixes: []string{"/inventory/transactions", "/inventory/cogs", "/inventory/transfers", "/inventory/stocktakes"},
		Fields: []FieldDef{
			{
				Resource: "inventory.transaction", Field: "unit_cost", Module: "inventory", Label: "单位成本",
				ReadKeys: []string{"unit_cost"},
			},
			{
				Resource: "inventory.transaction", Field: "amount", Module: "inventory", Label: "金额与出库成本",
				ReadKeys: []string{"amount", "cost_amount", "total_cost", "diff_amount", "gain_amount", "loss_amount"},
			},
		},
	},
	{
		Resource:     "inventory.cost_adjustment",
		Module:       "inventory",
		Label:        "库存成本调整、对账与期间",
		PathPrefixes: []string{"/inventory/cost-adjustments", "/inventory/reconciliation", "/inventory/cost-periods"},
		Fields: []FieldDef{
			{
				Resource: "inventory.cost_adjustment", Field: "total_amount", Module: "inventory", Label: "库存成本金额",
				ReadKeys: []string{
					"total_amount", "old_avg_cost", "new_avg_cost", "old_value", "new_value",
					"amount", "inventory_value", "gl_balance", "difference",
					"opening_value", "inbound_value", "outbound_value", "adjustment_value", "closing_value",
					"cogs_amount", "gl_inventory_value", "gl_cogs_amount", "inventory_difference",
					"cogs_difference", "variance_amount",
				},
			},
		},
	},
	{
		Resource:     "system.user",
		Module:       "system",
		Label:        "用户",
		PathPrefixes: []string{"/system/users"},
		Fields: []FieldDef{
			{
				Resource: "system.user", Field: "email", Module: "system", Label: "邮箱",
				ReadKeys: []string{"email"}, WriteKeys: []string{"email"},
				WriteRoutes: []WriteRoute{
					route("POST", `^/system/users$`),
					route("PUT", `^/system/users/[^/]+$`),
				},
			},
		},
	},
}

var (
	catalogItems  []CatalogItem
	fieldByKey    map[string]FieldDef
	resourceByKey map[string]ResourceDef
	// readKeyIndex maps resource -> JSON key -> field definition.
	readKeyIndex map[string]map[string]FieldDef
)

// protectedSearchColumns maps resource -> SQL search column -> protected field.
var protectedSearchColumns = map[string]map[string]string{
	"masterdata.partner":  {"phone": "phone", "email": "email", "tax_no": "tax_no"},
	"masterdata.material": {"barcode": "barcode"},
	"finance.invoice":     {"vat_invoice_no": "vat_invoice_no"},
	"finance.payment":     {"reference": "reference"},
	"system.user":         {"email": "email"},
}

func init() {
	catalogItems = make([]CatalogItem, 0)
	fieldByKey = make(map[string]FieldDef)
	resourceByKey = make(map[string]ResourceDef, len(resources))
	readKeyIndex = make(map[string]map[string]FieldDef, len(resources))
	for _, resource := range resources {
		resourceByKey[resource.Resource] = resource
		keys := make(map[string]FieldDef)
		for _, field := range resource.Fields {
			fieldByKey[FieldKey(field.Resource, field.Field)] = field
			for _, key := range field.ReadKeys {
				keys[key] = field
			}
			catalogItems = append(catalogItems, CatalogItem{
				Resource:            field.Resource,
				Field:               field.Field,
				Module:              field.Module,
				Label:               field.Label,
				DefaultReadMode:     ReadDeny,
				DefaultWriteAllowed: false,
			})
		}
		readKeyIndex[resource.Resource] = keys
	}
}

// FieldKey returns the canonical "<resource>.<field>" identifier.
func FieldKey(resource, field string) string {
	return resource + "." + field
}

// Catalog returns all protected fields in deterministic catalog order.
func Catalog() []CatalogItem {
	result := make([]CatalogItem, len(catalogItems))
	copy(result, catalogItems)
	return result
}

// Lookup finds a protected field definition.
func Lookup(resource, field string) (FieldDef, bool) {
	def, ok := fieldByKey[FieldKey(resource, field)]
	return def, ok
}

// WritesProtectedField reports whether the catalog field has write keys.
func WritesProtectedField(resource, field string) bool {
	def, ok := fieldByKey[FieldKey(resource, field)]
	return ok && len(def.WriteKeys) > 0
}

func normalizePath(path string) string {
	p := path
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if strings.HasPrefix(p, "/api/v1") {
		p = strings.TrimPrefix(p, "/api/v1")
	}
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func hasPathPrefix(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// ResourceForPath maps an API request path to its protected field resource.
func ResourceForPath(path string) string {
	p := normalizePath(path)
	for _, resource := range resources {
		for _, prefix := range resource.PathPrefixes {
			if hasPathPrefix(p, prefix) {
				return resource.Resource
			}
		}
	}
	return ""
}

// WriteRequirements returns protected fields whose write routes match the
// method and path.
func WriteRequirements(method, path string) []FieldDef {
	method = strings.ToUpper(strings.TrimSpace(method))
	p := normalizePath(path)
	if method == "" || method == "GET" || method == "HEAD" || method == "OPTIONS" {
		return nil
	}
	result := make([]FieldDef, 0)
	for _, resource := range resources {
		for _, field := range resource.Fields {
			if len(field.WriteKeys) == 0 {
				continue
			}
			matched := false
			for _, route := range field.WriteRoutes {
				if route.Method == method && route.matcher.MatchString(p) {
					matched = true
					break
				}
			}
			if matched {
				result = append(result, field)
			}
		}
	}
	return result
}

// SearchColumnAllowed reports whether a list keyword search may reference a
// protected SQL column for the current request. Only allow (never mask) field
// access permits searching on protected columns, preventing match/no-match
// oracles. Internal calls without field access context (seeds/tests) are
// treated as trusted.
func SearchColumnAllowed(ctx context.Context, resource, column string) bool {
	columns, ok := protectedSearchColumns[resource]
	if !ok {
		return true
	}
	field, protected := columns[column]
	if !protected {
		return true
	}
	access, ok := AccessFrom(ctx)
	if !ok {
		return true
	}
	return access.ReadMode(resource, field) == ReadAllow
}

// FilterSearchColumns removes protected search columns unless the current
// request may read them with allow mode.
func FilterSearchColumns(ctx context.Context, resource string, columns []string) []string {
	result := make([]string, 0, len(columns))
	for _, column := range columns {
		if SearchColumnAllowed(ctx, resource, column) {
			result = append(result, column)
		}
	}
	return result
}

// RouteResources returns the resources with their read prefix paths in a
// stable order (diagnostics and tests).
func RouteResources() []string {
	result := make([]string, 0, len(resources))
	for _, resource := range resources {
		result = append(result, resource.Resource)
	}
	sort.Strings(result)
	return result
}
