package lottrack

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func date(year int, month time.Month, day int) *time.Time {
	value := time.Date(year, month, day, 15, 0, 0, 0, time.FixedZone("X", 8*3600))
	return &value
}

func TestResolveBatchDates(t *testing.T) {
	prod := date(2026, 12, 1)
	exp := date(2026, 12, 31)

	gotProd, gotExp, err := ResolveBatchDates(prod, nil, 30)
	if err != nil {
		t.Fatalf("ResolveBatchDates() error = %v", err)
	}
	if gotProd == nil || gotProd.Format("2006-01-02") != "2026-12-01" || gotProd.Location() != time.UTC {
		t.Fatalf("production date = %v", gotProd)
	}
	if gotExp == nil || gotExp.Format("2006-01-02") != "2026-12-31" {
		t.Fatalf("computed expiry = %v", gotExp)
	}

	_, gotExp, err = ResolveBatchDates(nil, exp, 0)
	if err != nil || gotExp == nil || gotExp.Format("2006-01-02") != "2026-12-31" {
		t.Fatalf("explicit expiry = %v, %v", gotExp, err)
	}
	gotProd, gotExp, err = ResolveBatchDates(nil, nil, 0)
	if err != nil || gotProd != nil || gotExp != nil {
		t.Fatalf("nil dates = %v, %v, %v", gotProd, gotExp, err)
	}

	if _, _, err := ResolveBatchDates(prod, exp, 0); err != nil {
		t.Fatalf("valid explicit range error = %v", err)
	}
	if _, _, err := ResolveBatchDates(exp, prod, 0); !errors.Is(err, ErrBatchInvalid) {
		t.Fatalf("reversed range error = %v, want ErrBatchInvalid", err)
	}
	if _, _, err := ResolveBatchDates(nil, nil, 30); !errors.Is(err, ErrBatchInvalid) {
		t.Fatalf("missing expiry with shelf life error = %v, want ErrBatchInvalid", err)
	}
	if _, _, err := ResolveBatchDates(nil, nil, -1); !errors.Is(err, ErrBatchInvalid) {
		t.Fatalf("negative shelf life error = %v, want ErrBatchInvalid", err)
	}
}

func TestNormalizeSerials(t *testing.T) {
	got, err := NormalizeSerials([]string{" SN-1 ", "SN-2"})
	if err != nil || len(got) != 2 || got[0] != "SN-1" || got[1] != "SN-2" {
		t.Fatalf("NormalizeSerials() = %v, %v", got, err)
	}
	empty, err := NormalizeSerials(nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("NormalizeSerials(nil) = %v, %v", empty, err)
	}
	if _, err := NormalizeSerials([]string{"SN-1", " SN-1 "}); !errors.Is(err, ErrSerialInvalid) {
		t.Fatalf("duplicate error = %v, want ErrSerialInvalid", err)
	}
	if _, err := NormalizeSerials([]string{" "}); !errors.Is(err, ErrSerialInvalid) {
		t.Fatalf("blank error = %v, want ErrSerialInvalid", err)
	}
}

func TestQuantityMatchesSerialCount(t *testing.T) {
	tests := []struct {
		qty   string
		count int
		want  bool
	}{
		{"3", 3, true},
		{"3.000000", 3, true},
		{"2.5", 3, false},
		{"-1", 0, false},
		{"0", 0, true},
		{"3", 2, false},
	}
	for _, tt := range tests {
		if got := QuantityMatchesSerialCount(decimal.RequireFromString(tt.qty), tt.count); got != tt.want {
			t.Fatalf("QuantityMatchesSerialCount(%s, %d) = %v, want %v", tt.qty, tt.count, got, tt.want)
		}
	}
	if IsIntegerQuantity(decimal.RequireFromString("2.5")) || !IsIntegerQuantity(decimal.RequireFromString("2.000000")) {
		t.Fatal("IsIntegerQuantity() unexpected result")
	}
}
