package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

const (
	VoucherStatusDraft    = "draft"
	VoucherStatusPosted   = "posted"
	VoucherStatusReversed = "reversed"

	VoucherTypeManual                      = "manual"
	VoucherTypeSalesShipment               = "sales_shipment"
	VoucherTypeSalesReturn                 = "sales_return"
	VoucherTypePurchaseReceipt             = "purchase_receipt"
	VoucherTypePurchaseReturn              = "purchase_return"
	VoucherTypeReceiptPayment              = "receipt_payment"
	VoucherTypeSupplierPayment             = "supplier_payment"
	VoucherTypeReversal                    = "reversal"
	VoucherTypePeriodClose                 = "period_close"
	VoucherTypePeriodCloseReversal         = "period_close_reversal"
	VoucherTypeYearClose                   = "year_close"
	VoucherTypeFXSettlement                = "fx_settlement"
	VoucherTypeFXSettlementReversal        = "fx_settlement_reversal"
	VoucherTypeFXRevaluation               = "fx_revaluation"
	VoucherTypeFXRevaluationReversal       = "fx_revaluation_reversal"
	VoucherTypeFXRevaluationReopen         = "fx_revaluation_reopen"
	VoucherTypeFXRevaluationReopenReversal = "fx_revaluation_reversal_reopen"
	VoucherTypeCreditNoteRefund            = "credit_note_refund"
	VoucherTypeCostAdjustment              = "cost_adjustment"
	VoucherTypeCostPeriodVariance          = "cost_period_variance"
	VoucherTypeCostPeriodVarianceReversal  = "cost_period_variance_reversal"
	VoucherTypeStocktake                   = "stocktake"

	SourceTypeManual                      = "manual"
	SourceTypeSalesShipment               = "sales_shipment"
	SourceTypeSalesReturn                 = "sales_return"
	SourceTypePurchaseReceipt             = "purchase_receipt"
	SourceTypePurchaseReturn              = "purchase_return"
	SourceTypeReceiptPayment              = "receipt_payment"
	SourceTypeSupplierPayment             = "supplier_payment"
	SourceTypeReversal                    = "reversal"
	SourceTypePeriodClose                 = "period_close"
	SourceTypePeriodCloseReversal         = "period_close_reversal"
	SourceTypeYearClose                   = "year_close"
	SourceTypeFXSettlement                = "fx_settlement"
	SourceTypeFXSettlementReversal        = "fx_settlement_reversal"
	SourceTypeFXRevaluation               = "fx_revaluation"
	SourceTypeFXRevaluationReversal       = "fx_revaluation_reversal"
	SourceTypeFXRevaluationReopen         = "fx_revaluation_reopen"
	SourceTypeFXRevaluationReopenReversal = "fx_revaluation_reversal_reopen"
	SourceTypeCreditNoteRefund            = "credit_note_refund"
	SourceTypeCostAdjustment              = "cost_adjustment"
	SourceTypeCostPeriodVariance          = "cost_period_variance"
	SourceTypeCostPeriodVarianceReversal  = "cost_period_variance_reversal"
	SourceTypeStocktake                   = "stocktake"
)

type Voucher struct {
	ID                  string
	TenantID            string
	OrgID               string
	Code                string
	VoucherDate         time.Time
	PeriodID            string
	VoucherType         string
	SourceType          string
	SourceID            string
	SourceCode          string
	Status              string
	Memo                string
	CreatedBy           string
	PostedBy            string
	PostedAt            *time.Time
	ReversalOfVoucherID string
	CreatedAt           time.Time
	UpdatedAt           time.Time
	TotalAmount         decimal.Decimal
	Lines               []*VoucherLine
	InputLines          []VoucherLineInput
}

type VoucherLine struct {
	ID           string
	TenantID     string
	VoucherID    string
	LineNo       int
	AccountID    string
	AccountCode  string
	AccountName  string
	Summary      string
	Debit        decimal.Decimal
	Credit       decimal.Decimal
	PartnerID    string
	DepartmentID string
	ProjectCode  string
}

type VoucherLineInput struct {
	AccountID    string
	Summary      string
	Debit        decimal.Decimal
	Credit       decimal.Decimal
	PartnerID    string
	DepartmentID string
	ProjectCode  string
}

type VoucherInput struct {
	VoucherDate time.Time
	Memo        string
	Lines       []VoucherLineInput
}

func (v *Voucher) TotalDebit() decimal.Decimal {
	total := decimal.Zero
	for _, line := range v.Lines {
		total = total.Add(line.Debit)
	}
	return total
}

func (v *Voucher) TotalCredit() decimal.Decimal {
	total := decimal.Zero
	for _, line := range v.Lines {
		total = total.Add(line.Credit)
	}
	return total
}
