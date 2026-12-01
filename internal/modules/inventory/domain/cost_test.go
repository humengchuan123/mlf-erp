package domain

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func dec(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}

func TestComputeAdjustment(t *testing.T) {
	tests := []struct {
		name       string
		onHand     decimal.Decimal
		oldAvgCost decimal.Decimal
		newAvgCost decimal.Decimal
		wantOld    decimal.Decimal
		wantNew    decimal.Decimal
		wantAmount decimal.Decimal
		wantErr    bool
	}{
		{
			name:       "increase",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("120"),
			wantOld:    dec("1000"),
			wantNew:    dec("1200"),
			wantAmount: dec("200"),
		},
		{
			name:       "decrease",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("80"),
			wantOld:    dec("1000"),
			wantNew:    dec("800"),
			wantAmount: dec("-200"),
		},
		{
			name:       "rounding to four decimals",
			onHand:     dec("3"),
			oldAvgCost: dec("1.234567"),
			newAvgCost: dec("1.2347"),
			wantOld:    dec("3.7037"),
			wantNew:    dec("3.7041"),
			wantAmount: dec("0.0004"),
		},
		{
			name:       "zero change",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("100"),
			wantErr:    true,
		},
		{
			name:       "zero on hand",
			onHand:     dec("0"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("120"),
			wantErr:    true,
		},
		{
			name:       "negative on hand",
			onHand:     dec("-5"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("120"),
			wantErr:    true,
		},
		{
			name:       "negative new average cost",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("-1"),
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldValue, newValue, amount, err := ComputeAdjustment(tt.onHand, tt.oldAvgCost, tt.newAvgCost)
			if tt.wantErr {
				if !errors.Is(err, ErrAdjustmentInvalid) {
					t.Fatalf("ComputeAdjustment() error = %v, want ErrAdjustmentInvalid", err)
				}
				if !oldValue.IsZero() || !newValue.IsZero() || !amount.IsZero() {
					t.Fatalf("ComputeAdjustment() returned values on error: %s/%s/%s", oldValue, newValue, amount)
				}
				return
			}
			if err != nil {
				t.Fatalf("ComputeAdjustment() error = %v", err)
			}
			if !oldValue.Equal(tt.wantOld) {
				t.Fatalf("oldValue = %s, want %s", oldValue, tt.wantOld)
			}
			if !newValue.Equal(tt.wantNew) {
				t.Fatalf("newValue = %s, want %s", newValue, tt.wantNew)
			}
			if !amount.Equal(tt.wantAmount) {
				t.Fatalf("amount = %s, want %s", amount, tt.wantAmount)
			}
		})
	}
}
