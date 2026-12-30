package postgres

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestStocktakePostingLines(t *testing.T) {
	dec := func(value string) decimal.Decimal { return decimal.RequireFromString(value) }

	tests := []struct {
		name      string
		gain      decimal.Decimal
		loss      decimal.Decimal
		wantLines int
		wantDebit decimal.Decimal
		wantCred  decimal.Decimal
	}{
		{name: "zero", gain: decimal.Zero, loss: decimal.Zero, wantLines: 0},
		{name: "gain only", gain: dec("12.3456"), loss: decimal.Zero, wantLines: 2, wantDebit: dec("12.3456"), wantCred: dec("12.3456")},
		{name: "loss only", gain: decimal.Zero, loss: dec("3.2"), wantLines: 2, wantDebit: dec("3.2000"), wantCred: dec("3.2000")},
		{name: "combined", gain: dec("10"), loss: dec("4"), wantLines: 4, wantDebit: dec("14"), wantCred: dec("14")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := stocktakePostingLines(tt.gain, tt.loss)
			if len(lines) != tt.wantLines {
				t.Fatalf("lines = %d, want %d", len(lines), tt.wantLines)
			}
			debit, credit := decimal.Zero, decimal.Zero
			for _, line := range lines {
				debit = debit.Add(line.Debit)
				credit = credit.Add(line.Credit)
				if line.Debit.IsNegative() || line.Credit.IsNegative() || line.Debit.IsPositive() == line.Credit.IsPositive() {
					t.Fatalf("invalid line %+v", line)
				}
			}
			if !debit.Equal(tt.wantDebit) || !credit.Equal(tt.wantCred) {
				t.Fatalf("debit/credit = %s/%s, want %s/%s", debit, credit, tt.wantDebit, tt.wantCred)
			}
		})
	}
}

func TestStocktakePostingLinesAccounts(t *testing.T) {
	lines := stocktakePostingLines(decimal.RequireFromString("10"), decimal.RequireFromString("4"))
	want := []struct {
		key          string
		debit, creds string
	}{
		{"inventory", "10", "0"},
		{"inventory_gain_loss", "0", "10"},
		{"inventory_gain_loss", "4", "0"},
		{"inventory", "0", "4"},
	}
	for i, expected := range want {
		line := lines[i]
		if line.AccountKey != expected.key ||
			!line.Debit.Equal(decimal.RequireFromString(expected.debit)) ||
			!line.Credit.Equal(decimal.RequireFromString(expected.creds)) {
			t.Fatalf("line %d = %+v, want %+v", i, line, expected)
		}
	}
}
