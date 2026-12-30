package stockalert

import (
	"reflect"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func dec(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}

func TestCondition(t *testing.T) {
	max10 := dec("10")
	max0 := dec("0")
	tests := []struct {
		name      string
		threshold Threshold
		available decimal.Decimal
		wantLow   bool
		wantHigh  bool
	}{
		{name: "below min", threshold: Threshold{MinQty: dec("5")}, available: dec("4.999999"), wantLow: true},
		{name: "at min", threshold: Threshold{MinQty: dec("5")}, available: dec("5"), wantLow: false},
		{name: "zero min never low", threshold: Threshold{MinQty: decimal.Zero}, available: decimal.Zero, wantLow: false},
		{name: "above max", threshold: Threshold{MinQty: dec("5"), MaxQty: &max10}, available: dec("10.000001"), wantHigh: true},
		{name: "at max", threshold: Threshold{MinQty: dec("5"), MaxQty: &max10}, available: dec("10"), wantHigh: false},
		{name: "zero max triggers positive", threshold: Threshold{MinQty: decimal.Zero, MaxQty: &max0}, available: dec("1"), wantHigh: true},
		{name: "inside range", threshold: Threshold{MinQty: dec("5"), MaxQty: &max10}, available: dec("7")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			low, high := Condition(tt.threshold, tt.available)
			if low != tt.wantLow || high != tt.wantHigh {
				t.Fatalf("Condition() = (%v, %v), want (%v, %v)", low, high, tt.wantLow, tt.wantHigh)
			}
		})
	}
}

func TestUniqueSorted(t *testing.T) {
	got := uniqueSorted([]string{"b", "a", "", "b", "c", "a"})
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uniqueSorted() = %v, want %v", got, want)
	}
}

func TestMaterialLockKeyCanonicalizesUUIDs(t *testing.T) {
	tenantID := "11111111-1111-4111-8111-111111111111"
	warehouseID := "22222222-2222-4222-8222-222222222222"
	materialID := "33333333-3333-4333-8333-333333333333"
	upper := materialLockKey(strings.ToUpper(tenantID), strings.ToUpper(warehouseID), strings.ToUpper(materialID))
	lower := materialLockKey(tenantID, warehouseID, materialID)
	if upper != lower {
		t.Fatalf("materialLockKey(upper) = %q, want %q", upper, lower)
	}
	if !strings.Contains(lower, warehouseID) || !strings.HasPrefix(lower, "stockalert:") {
		t.Fatalf("materialLockKey(lower) = %q", lower)
	}
}
