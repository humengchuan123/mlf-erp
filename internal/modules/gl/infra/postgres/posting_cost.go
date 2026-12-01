package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/shopspring/decimal"
)

type CostAdjustmentPosting struct {
	TenantID    string
	OrgID       string
	VoucherCode string
	SourceID    string
	SourceCode  string
	CreatedBy   string
	VoucherDate time.Time
	Amount      decimal.Decimal
}

func PostCostAdjustment(ctx context.Context, tx pgx.Tx, input CostAdjustmentPosting) error {
	lines := costAdjustmentPostingLines(input)
	if len(lines) == 0 {
		return nil
	}
	return postVoucherTx(ctx, tx, voucherPostingInput{
		TenantID:    input.TenantID,
		OrgID:       input.OrgID,
		VoucherCode: input.VoucherCode,
		VoucherDate: input.VoucherDate,
		VoucherType: domain.VoucherTypeCostAdjustment,
		SourceType:  domain.SourceTypeCostAdjustment,
		SourceID:    input.SourceID,
		SourceCode:  input.SourceCode,
		Memo:        "成本调整 " + input.SourceCode,
		CreatedBy:   input.CreatedBy,
		Lines:       lines,
	})
}

func costAdjustmentPostingLines(input CostAdjustmentPosting) []postingLine {
	amount := input.Amount.Round(4)
	if amount.IsZero() {
		return nil
	}

	const summary = "存货成本调整"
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
