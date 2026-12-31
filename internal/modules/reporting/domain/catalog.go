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
				qtyCol("quantity", "数量"), col("unit_price", "单价", ColumnTypeDecimal, "right", false, nil),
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
				qtyCol("quantity", "数量"), col("unit_price", "单价", ColumnTypeDecimal, "right", false, nil),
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
				col("avg_cost", "平均成本", ColumnTypeDecimal, "right", false, refInvBalance),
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
				textCol("batch_no", "批次号"), dateCol("receipt_date", "入库/起算日"), col("age_days", "库龄(天)", ColumnTypeInt, "right", false, nil), textCol("bucket", "库龄区间"),
				qtyCol("on_hand", "在库数量"),
				col("avg_cost", "平均成本", ColumnTypeDecimal, "right", false, refInvBalance),
				moneyCol("inventory_value", "库存价值", refInvBalance),
			},
		},
		{
			Key: "ar-aging", Title: "应收账龄", Category: "财务",
			Description: "按客户汇总未结清应收发票的账龄分桶（本位币）。",
			Params:      []ReportParam{dateParam("as_of", "截止日期"), uuidParam("partner_id", "客户")},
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
			Params:      []ReportParam{dateParam("as_of", "截止日期"), uuidParam("partner_id", "供应商")},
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
			Params:      []ReportParam{dateParam("as_of", "截止日期")},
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
	rank := func(category string) int {
		if value, ok := categoryRank[category]; ok {
			return value
		}
		// Unknown categories sort deterministically after all known categories.
		return len(categoryRank) + 1
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := rank(items[i].Category), rank(items[j].Category)
		if ri != rj {
			return ri < rj
		}
		return items[i].Key < items[j].Key
	})
	catalogOrder = items
	catalogByKey = make(map[string]ReportDefinition, len(items))
	for _, item := range items {
		if _, exists := catalogByKey[item.Key]; exists {
			panic("reporting/domain: duplicate report key " + item.Key)
		}
		catalogByKey[item.Key] = item
	}
}

// Catalog returns all report definitions in catalog order. The returned slice
// is a copy, but each definition's Params, Columns, ProtectedBy pointers and
// RowFields maps are shared and read-only; callers must copy them before
// mutating.
func Catalog() []ReportDefinition {
	result := make([]ReportDefinition, len(catalogOrder))
	copy(result, catalogOrder)
	return result
}

// Lookup returns the report definition for key and whether it exists. The
// returned definition's Params, Columns, ProtectedBy pointers and RowFields
// maps are shared and read-only; callers must copy them before mutating.
func Lookup(key string) (ReportDefinition, bool) {
	def, ok := catalogByKey[key]
	return def, ok
}
