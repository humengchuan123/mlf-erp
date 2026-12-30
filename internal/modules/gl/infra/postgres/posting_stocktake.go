package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/shopspring/decimal"
)

type StocktakePosting struct {
	TenantID    string
	OrgID       string
	VoucherCode string
	SourceID    string
	SourceCode  string
	CreatedBy   string
	VoucherDate time.Time
	GainAmount  decimal.Decimal
	LossAmount  decimal.Decimal
}

func PostStocktake(ctx context.Context, tx pgx.Tx, input StocktakePosting) error {
	lines := stocktakePostingLines(input.GainAmount, input.LossAmount)
	if len(lines) == 0 {
		return nil
	}
	return postVoucherTx(ctx, tx, voucherPostingInput{
		TenantID:    input.TenantID,
		OrgID:       input.OrgID,
		VoucherCode: input.VoucherCode,
		VoucherDate: input.VoucherDate,
		VoucherType: domain.VoucherTypeStocktake,
		SourceType:  domain.SourceTypeStocktake,
		SourceID:    input.SourceID,
		SourceCode:  input.SourceCode,
		Memo:        "库存盘点 " + input.SourceCode,
		CreatedBy:   input.CreatedBy,
		Lines:       lines,
	})
}

func stocktakePostingLines(gainAmount, lossAmount decimal.Decimal) []postingLine {
	gain := gainAmount.Round(4)
	loss := lossAmount.Round(4)
	lines := make([]postingLine, 0, 4)
	if gain.IsPositive() {
		lines = append(lines,
			postingLine{AccountKey: "inventory", Summary: "盘点盘盈", Debit: gain},
			postingLine{AccountKey: "inventory_gain_loss", Summary: "盘点盘盈", Credit: gain},
		)
	}
	if loss.IsPositive() {
		lines = append(lines,
			postingLine{AccountKey: "inventory_gain_loss", Summary: "盘点盘亏", Debit: loss},
			postingLine{AccountKey: "inventory", Summary: "盘点盘亏", Credit: loss},
		)
	}
	return lines
}
