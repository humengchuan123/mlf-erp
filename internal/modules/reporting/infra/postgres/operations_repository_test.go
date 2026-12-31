package postgres

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

func TestEncodeDecodeParams(t *testing.T) {
	t.Run("nil params encode as empty object", func(t *testing.T) {
		raw, err := encodeParams(nil)
		if err != nil {
			t.Fatalf("encodeParams(nil) error = %v", err)
		}
		if raw != "{}" {
			t.Fatalf("encodeParams(nil) = %q, want {}", raw)
		}
	})

	t.Run("empty and null decode to non-nil empty map", func(t *testing.T) {
		for _, raw := range []string{"", "  ", "null", "{}"} {
			params, err := decodeParams(raw)
			if err != nil {
				t.Fatalf("decodeParams(%q) error = %v", raw, err)
			}
			if params == nil || len(params) != 0 {
				t.Fatalf("decodeParams(%q) = %#v, want non-nil empty map", raw, params)
			}
		}
	})

	t.Run("round trip preserves string map", func(t *testing.T) {
		want := map[string]string{"customer_id": "abc", "keyword": "电机"}
		raw, err := encodeParams(want)
		if err != nil {
			t.Fatalf("encodeParams error = %v", err)
		}
		got, err := decodeParams(raw)
		if err != nil {
			t.Fatalf("decodeParams error = %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("decoded = %#v, want %#v", got, want)
		}
	})

	t.Run("invalid json and non-string values are rejected", func(t *testing.T) {
		for _, raw := range []string{"not-json", `{"a": 1}`, `[]`} {
			if _, err := decodeParams(raw); err == nil {
				t.Fatalf("decodeParams(%q) accepted invalid params", raw)
			}
		}
	})
}

func TestMapUniqueViolation(t *testing.T) {
	unique := &pgconn.PgError{Code: "23505", ConstraintName: "report_views_owner_key"}
	mapped := mapUniqueViolation(unique, "duplicate name")
	if !errors.Is(mapped, domain.ErrConflict) {
		t.Fatalf("mapped error = %v, want ErrConflict", mapped)
	}
	if !strings.Contains(mapped.Error(), "duplicate name") {
		t.Fatalf("mapped error = %q, want detail", mapped.Error())
	}

	other := &pgconn.PgError{Code: "23503"}
	if got := mapUniqueViolation(other, "duplicate name"); got != other {
		t.Fatalf("non-unique pg error = %v, want original error", got)
	}
	plain := errors.New("boom")
	if got := mapUniqueViolation(plain, "duplicate name"); got != plain {
		t.Fatalf("plain error = %v, want original error", got)
	}
}

func TestDashboardPeriod(t *testing.T) {
	cases := []struct {
		name       string
		now        time.Time
		monthStart string
		nextMonth  string
		today      string
	}{
		{
			name:       "december rolls over to next year",
			now:        time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC),
			monthStart: "2026-12-01",
			nextMonth:  "2027-01-01",
			today:      "2026-12-31",
		},
		{
			name:       "non-UTC input converts to UTC date and month",
			now:        time.Date(2026, 12, 31, 23, 30, 0, 0, time.FixedZone("UTC-5", -5*3600)),
			monthStart: "2027-01-01",
			nextMonth:  "2027-02-01",
			today:      "2027-01-01",
		},
		{
			name:       "leap february",
			now:        time.Date(2024, 2, 29, 23, 59, 59, 0, time.UTC),
			monthStart: "2024-02-01",
			nextMonth:  "2024-03-01",
			today:      "2024-02-29",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			monthStart, nextMonth, today := dashboardPeriod(tc.now)
			if monthStart != tc.monthStart || nextMonth != tc.nextMonth || today != tc.today {
				t.Fatalf("dashboardPeriod(%v) = %q, %q, %q; want %q, %q, %q",
					tc.now, monthStart, nextMonth, today, tc.monthStart, tc.nextMonth, tc.today)
			}
		})
	}
}
