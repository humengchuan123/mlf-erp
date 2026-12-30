package inventoryhttp

import (
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/shopspring/decimal"
)

func TestParseRequiredUUID(t *testing.T) {
	valid := "11111111-1111-4111-8111-111111111111"
	got, err := parseRequiredUUID(" " + valid + " ")
	if err != nil || got != valid {
		t.Fatalf("parseRequiredUUID() = %q, %v", got, err)
	}
	upper, err := parseRequiredUUID("AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA")
	if err != nil || upper != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" {
		t.Fatalf("parseRequiredUUID(upper) = %q, %v", upper, err)
	}
	normalized, err := parseUUID("11111111-1111-4111-8111-AAAAAAAAAAAA")
	if err != nil || normalized != "11111111-1111-4111-8111-aaaaaaaaaaaa" {
		t.Fatalf("parseUUID(uppercase) = %q, %v", normalized, err)
	}
	for _, value := range []string{"", " ", "not-a-uuid"} {
		if _, err := parseRequiredUUID(value); err == nil {
			t.Fatalf("parseRequiredUUID(%q) expected error", value)
		}
	}
}

func TestParseDecimal(t *testing.T) {
	got, err := parseDecimal(" 12.500000 ")
	if err != nil || !got.Equal(decimal.RequireFromString("12.5")) {
		t.Fatalf("parseDecimal() = %s, %v", got, err)
	}
	if _, err := parseDecimal(""); err == nil {
		t.Fatal("parseDecimal(empty) expected error")
	}
	if _, err := parseDecimal("abc"); err == nil {
		t.Fatal("parseDecimal(abc) expected error")
	}
}

func TestOperationResponsesFormatDecimals(t *testing.T) {
	now := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	transfer := toTransferResponse(&domain.Transfer{
		ID: "t-1", TransferDate: now, CreatedAt: now,
		Lines: []*domain.TransferLine{{
			ID: "l-1", LineNo: 1, Quantity: decimal.RequireFromString("2.5"),
			UnitCost: decimal.RequireFromString("3.25"), Amount: decimal.RequireFromString("8.125"),
		}},
	}, true)
	if transfer.TransferDate != "2026-12-30" || transfer.Lines[0].Quantity != "2.500000" ||
		transfer.Lines[0].UnitCost != "3.250000" || transfer.Lines[0].Amount != "8.1250" {
		t.Fatalf("transfer response = %+v", transfer)
	}

	maxQty := decimal.RequireFromString("10")
	alert := toStockAlertResponse(&domain.StockAlert{
		ID: "a-1", AvailableQty: decimal.RequireFromString("2.5"),
		MinQty: decimal.NewFromInt(5), MaxQty: &maxQty,
	})
	if alert.AvailableQty != "2.500000" || alert.MinQty != "5.000000" || alert.MaxQty == nil || *alert.MaxQty != "10.000000" {
		t.Fatalf("stock alert response = %+v", alert)
	}

	stocktake := toStocktakeResponse(&domain.Stocktake{
		ID: "s-1", StocktakeDate: now, CreatedAt: now,
		GainAmount: decimal.RequireFromString("1.2"), LossAmount: decimal.RequireFromString("0.3"),
	}, false)
	if stocktake.GainAmount != "1.2000" || stocktake.LossAmount != "0.3000" || stocktake.Lines != nil {
		t.Fatalf("stocktake response = %+v", stocktake)
	}
}
