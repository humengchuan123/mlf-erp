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

func TestNormalizeUTCTime(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*3600)
	instant := time.Date(2026, 12, 31, 19, 30, 5, 123456000, zone)
	if instant.Location() == time.UTC {
		t.Fatal("test fixture must use a non-UTC location")
	}

	got := normalizeUTCTime(instant)
	if got.Location() != time.UTC {
		t.Fatalf("normalizeUTCTime location = %v, want UTC", got.Location())
	}
	if !got.Equal(instant) {
		t.Fatalf("normalizeUTCTime instant = %s, want %s", got.Format(time.RFC3339Nano), instant.Format(time.RFC3339Nano))
	}
	if got.Hour() != 11 || got.Day() != 31 {
		t.Fatalf("normalizeUTCTime = %s, want 2026-12-31T11:30:05.123456Z", got.Format(time.RFC3339Nano))
	}
	if instant.Location() != zone {
		t.Fatalf("normalizeUTCTime mutated input location = %v, want %v", instant.Location(), zone)
	}

	if normalizeUTCTimePtr(nil) != nil {
		t.Fatal("normalizeUTCTimePtr(nil) != nil")
	}
	converted := normalizeUTCTimePtr(&instant)
	if converted == nil {
		t.Fatal("normalizeUTCTimePtr(&instant) = nil")
	}
	if converted.Location() != time.UTC {
		t.Fatalf("normalizeUTCTimePtr location = %v, want UTC", converted.Location())
	}
	if !converted.Equal(instant) {
		t.Fatalf("normalizeUTCTimePtr instant = %s, want %s", converted.Format(time.RFC3339Nano), instant.Format(time.RFC3339Nano))
	}
	if converted == &instant {
		t.Fatal("normalizeUTCTimePtr must return a new pointer")
	}
	if instant.Location() != zone {
		t.Fatalf("normalizeUTCTimePtr mutated input location = %v, want %v", instant.Location(), zone)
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
