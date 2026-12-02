package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/shopspring/decimal"
)

type CostPeriodVariancePosting struct {
	TenantID    string
	OrgID       string
	VoucherCode string
	SourceID    string
	SourceCode  string
	CreatedBy   string
	VoucherDate time.Time
	Amount      decimal.Decimal
	Reversal    bool
}

// PostCostPeriodVariance posts the inventory-GL difference carried forward when
// an inventory cost period is closed, or its reversal when the period is
// reopened. A positive amount increases inventory (debit 1405) and credits the
// cost adjustment account; a negative amount posts the opposite.
func PostCostPeriodVariance(ctx context.Context, tx pgx.Tx, input CostPeriodVariancePosting) error {
	lines := costPeriodVariancePostingLines(input)
	if len(lines) == 0 {
		return nil
	}

	voucherType := domain.VoucherTypeCostPeriodVariance
	sourceType := domain.SourceTypeCostPeriodVariance
	memo := "成本期间差异 " + input.SourceCode
	if input.Reversal {
		voucherType = domain.VoucherTypeCostPeriodVarianceReversal
		sourceType = domain.SourceTypeCostPeriodVarianceReversal
		memo = "成本期间差异冲回 " + input.SourceCode
	}

	return postVoucherTx(ctx, tx, voucherPostingInput{
		TenantID:    input.TenantID,
		OrgID:       input.OrgID,
		VoucherCode: input.VoucherCode,
		VoucherDate: input.VoucherDate,
		VoucherType: voucherType,
		SourceType:  sourceType,
		SourceID:    input.SourceID,
		SourceCode:  input.SourceCode,
		Memo:        memo,
		CreatedBy:   input.CreatedBy,
		Lines:       lines,
	})
}

func costPeriodVariancePostingLines(input CostPeriodVariancePosting) []postingLine {
	amount := input.Amount.Round(4)
	if input.Reversal {
		amount = amount.Neg()
	}
	if amount.IsZero() {
		return nil
	}

	summary := "存货成本期间差异"
	if input.Reversal {
		summary = "存货成本期间差异冲回"
	}

	lines := make([]postingLine, 0, 2)
	if amount.IsPositive() {
		lines = append(lines,
			postingLine{AccountKey: "inventory", Summary: summary, Debit: amount},
			postingLine{AccountKey: "cost_adjustment", Summary: summary, Credit: amount},
		)
	} else {
		absolute := amount.Abs()
		lines = append(lines,
			postingLine{AccountKey: "cost_adjustment", Summary: summary, Debit: absolute},
			postingLine{AccountKey: "inventory", Summary: summary, Credit: absolute},
		)
	}
	return lines
}
