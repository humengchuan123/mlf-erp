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
		wantErr    error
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
			name:       "six decimal average cost accepted",
			onHand:     dec("10"),
			oldAvgCost: dec("1"),
			newAvgCost: dec("1.123456"),
			wantOld:    dec("10"),
			wantNew:    dec("11.2346"),
			wantAmount: dec("1.2346"),
		},
		{
			name:       "zero change",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("100"),
			wantErr:    ErrNoChange,
		},
		{
			name:       "sub-cent change collapses to zero",
			onHand:     dec("1"),
			oldAvgCost: dec("1.000001"),
			newAvgCost: dec("1"),
			wantErr:    ErrNoChange,
		},
		{
			name:       "zero on hand",
			onHand:     dec("0"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("120"),
			wantErr:    ErrLineInvalid,
		},
		{
			name:       "negative on hand",
			onHand:     dec("-5"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("120"),
			wantErr:    ErrLineInvalid,
		},
		{
			name:       "negative old average cost",
			onHand:     dec("10"),
			oldAvgCost: dec("-1"),
			newAvgCost: dec("120"),
			wantErr:    ErrLineInvalid,
		},
		{
			name:       "negative new average cost",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("-1"),
			wantErr:    ErrLineInvalid,
		},
		{
			name:       "new average cost exceeds six decimals",
			onHand:     dec("10"),
			oldAvgCost: dec("100"),
			newAvgCost: dec("1.1234567"),
			wantErr:    ErrLineInvalid,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldValue, newValue, amount, err := ComputeAdjustment(tt.onHand, tt.oldAvgCost, tt.newAvgCost)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ComputeAdjustment() error = %v, want %v", err, tt.wantErr)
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
