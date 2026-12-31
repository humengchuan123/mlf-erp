package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

func utc(year int, month time.Month, day, hour, minute, second, nano int) time.Time {
	return time.Date(year, month, day, hour, minute, second, nano, time.UTC)
}

func intPtr(v int) *int              { return &v }
func int64Ptr(v int64) *int64        { return &v }
func stringPtr(v string) *string     { return &v }
func timePtr(v time.Time) *time.Time { return &v }

func TestNextRunDaily(t *testing.T) {
	now := utc(2026, time.December, 31, 10, 0, 0, 0)
	cases := []struct {
		name         string
		now          time.Time
		hour, minute int
		want         time.Time
	}{
		{"future time today", now, 10, 1, utc(2026, time.December, 31, 10, 1, 0, 0)},
		{"past time rolls to tomorrow", now, 9, 30, utc(2027, time.January, 1, 9, 30, 0, 0)},
		{"equal time rolls to tomorrow", now, 10, 0, utc(2027, time.January, 1, 10, 0, 0, 0)},
		{"midnight already passed", now, 0, 0, utc(2027, time.January, 1, 0, 0, 0, 0)},
		{"last minute today", now, 23, 59, utc(2026, time.December, 31, 23, 59, 0, 0)},
		{"midnight future same day", utc(2026, time.December, 31, 0, 0, 0, 0), 0, 1, utc(2026, time.December, 31, 0, 1, 0, 0)},
		{"equal with nonzero seconds rolls to tomorrow", utc(2026, time.December, 31, 10, 0, 30, 0), 10, 0, utc(2027, time.January, 1, 10, 0, 0, 0)},
		{"equal with nonzero nanos rolls to tomorrow", utc(2026, time.December, 31, 10, 0, 0, 1), 10, 0, utc(2027, time.January, 1, 10, 0, 0, 0)},
		{"later minute after nonzero seconds stays today", utc(2026, time.December, 31, 10, 0, 30, 0), 10, 1, utc(2026, time.December, 31, 10, 1, 0, 0)},
		{"year rollover", utc(2026, time.December, 31, 23, 59, 0, 0), 23, 59, utc(2027, time.January, 1, 23, 59, 0, 0)},
		{"year rollover midnight", utc(2026, time.December, 31, 23, 59, 59, 999999999), 0, 0, utc(2027, time.January, 1, 0, 0, 0, 0)},
		{"non-UTC now converted before date math", time.Date(2027, time.January, 1, 6, 0, 0, 0, time.FixedZone("UTC+8", 8*3600)), 23, 0, utc(2026, time.December, 31, 23, 0, 0, 0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRun(FrequencyDaily, tc.hour, tc.minute, nil, nil, tc.now)
			if err != nil {
				t.Fatalf("NextRun: %v", err)
			}
			assertNextRun(t, got, tc.want, tc.now, tc.hour, tc.minute)
			if prev := got.AddDate(0, 0, -1); prev.After(tc.now) {
				t.Fatalf("previous daily candidate %s is still after now %s", prev, tc.now)
			}
		})
	}
}

func TestNextRunWeekly(t *testing.T) {
	thursday := utc(2026, time.December, 31, 10, 0, 0, 0)
	sunday := utc(2027, time.January, 3, 10, 0, 0, 0)
	cases := []struct {
		name         string
		now          time.Time
		dayOfWeek    int
		hour, minute int
		want         time.Time
	}{
		{"same day future time", thursday, 4, 10, 1, utc(2026, time.December, 31, 10, 1, 0, 0)},
		{"same day past time rolls one week", thursday, 4, 9, 59, utc(2027, time.January, 7, 9, 59, 0, 0)},
		{"same day equal time rolls one week", thursday, 4, 10, 0, utc(2027, time.January, 7, 10, 0, 0, 0)},
		{"same day equal with seconds rolls one week", utc(2026, time.December, 31, 10, 0, 30, 0), 4, 10, 0, utc(2027, time.January, 7, 10, 0, 0, 0)},
		{"same day later minute with seconds stays today", utc(2026, time.December, 31, 10, 0, 30, 0), 4, 10, 1, utc(2026, time.December, 31, 10, 1, 0, 0)},
		{"last second of scheduled minute rolls one week", utc(2026, time.December, 31, 23, 59, 59, 999999999), 4, 23, 59, utc(2027, time.January, 7, 23, 59, 0, 0)},
		{"wrap to Monday", thursday, 1, 9, 0, utc(2027, time.January, 4, 9, 0, 0, 0)},
		{"next Tuesday midnight", thursday, 2, 0, 0, utc(2027, time.January, 5, 0, 0, 0, 0)},
		{"next Wednesday late", thursday, 3, 23, 59, utc(2027, time.January, 6, 23, 59, 0, 0)},
		{"next Saturday", thursday, 6, 8, 30, utc(2027, time.January, 2, 8, 30, 0, 0)},
		{"ISO Sunday from Thursday", thursday, 7, 8, 15, utc(2027, time.January, 3, 8, 15, 0, 0)},
		{"Sunday same day future", sunday, 7, 11, 0, utc(2027, time.January, 3, 11, 0, 0, 0)},
		{"Sunday same day past rolls one week", sunday, 7, 9, 0, utc(2027, time.January, 10, 9, 0, 0, 0)},
		{"Sunday wraps to Monday", sunday, 1, 9, 0, utc(2027, time.January, 4, 9, 0, 0, 0)},
		{"non-UTC now uses UTC weekday", time.Date(2027, time.January, 1, 6, 0, 0, 0, time.FixedZone("UTC+8", 8*3600)), 4, 23, 0, utc(2026, time.December, 31, 23, 0, 0, 0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRun(FrequencyWeekly, tc.hour, tc.minute, intPtr(tc.dayOfWeek), nil, tc.now)
			if err != nil {
				t.Fatalf("NextRun: %v", err)
			}
			assertNextRun(t, got, tc.want, tc.now, tc.hour, tc.minute)
			if wantWeekday := time.Weekday(tc.dayOfWeek % 7); got.Weekday() != wantWeekday {
				t.Fatalf("weekday = %s, want %s (ISO %d)", got.Weekday(), wantWeekday, tc.dayOfWeek)
			}
			if prev := got.AddDate(0, 0, -7); prev.After(tc.now) {
				t.Fatalf("previous weekly candidate %s is still after now %s", prev, tc.now)
			}
		})
	}
}

func TestNextRunMonthly(t *testing.T) {
	cases := []struct {
		name         string
		now          time.Time
		dayOfMonth   int
		hour, minute int
		want         time.Time
	}{
		{"current month later day", utc(2026, time.December, 10, 10, 0, 0, 0), 28, 10, 0, utc(2026, time.December, 28, 10, 0, 0, 0)},
		{"same day future time", utc(2026, time.December, 28, 10, 0, 0, 0), 28, 10, 1, utc(2026, time.December, 28, 10, 1, 0, 0)},
		{"same day equal time rolls to next month", utc(2026, time.December, 28, 10, 0, 0, 0), 28, 10, 0, utc(2027, time.January, 28, 10, 0, 0, 0)},
		{"same day past time rolls to next month", utc(2026, time.December, 28, 10, 0, 0, 0), 28, 9, 59, utc(2027, time.January, 28, 9, 59, 0, 0)},
		{"same day equal with seconds rolls to next month", utc(2026, time.December, 28, 10, 0, 30, 0), 28, 10, 0, utc(2027, time.January, 28, 10, 0, 0, 0)},
		{"same day later minute with seconds stays today", utc(2026, time.December, 28, 10, 0, 30, 0), 28, 10, 1, utc(2026, time.December, 28, 10, 1, 0, 0)},
		{"day one crossed month boundary", utc(2026, time.November, 30, 23, 59, 0, 0), 1, 0, 0, utc(2026, time.December, 1, 0, 0, 0, 0)},
		{"day one passed rolls to next month and year", utc(2026, time.December, 31, 10, 0, 0, 0), 1, 0, 0, utc(2027, time.January, 1, 0, 0, 0, 0)},
		{"day 28 passed in December rolls to next year", utc(2026, time.December, 31, 10, 0, 0, 0), 28, 9, 0, utc(2027, time.January, 28, 9, 0, 0, 0)},
		{"within-year month rollover", utc(2026, time.June, 20, 10, 0, 0, 0), 15, 10, 0, utc(2026, time.July, 15, 10, 0, 0, 0)},
		{"leap year February 28 current month", utc(2028, time.February, 1, 0, 0, 0, 0), 28, 6, 0, utc(2028, time.February, 28, 6, 0, 0, 0)},
		{"leap year February 28 same day future", utc(2028, time.February, 28, 10, 0, 0, 0), 28, 10, 30, utc(2028, time.February, 28, 10, 30, 0, 0)},
		{"leap year February 28 equal rolls to March", utc(2028, time.February, 28, 10, 0, 0, 0), 28, 10, 0, utc(2028, time.March, 28, 10, 0, 0, 0)},
		{"leap day February 29 rolls to March 28", utc(2028, time.February, 29, 10, 0, 0, 0), 28, 10, 0, utc(2028, time.March, 28, 10, 0, 0, 0)},
		{"non-leap February 28 same day future", utc(2026, time.February, 28, 10, 0, 0, 0), 28, 10, 1, utc(2026, time.February, 28, 10, 1, 0, 0)},
		{"non-leap February 28 equal rolls to March", utc(2026, time.February, 28, 10, 0, 0, 0), 28, 10, 0, utc(2026, time.March, 28, 10, 0, 0, 0)},
		{"non-UTC now converted before month math", time.Date(2027, time.January, 1, 6, 0, 0, 0, time.FixedZone("UTC+8", 8*3600)), 28, 10, 0, utc(2027, time.January, 28, 10, 0, 0, 0)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRun(FrequencyMonthly, tc.hour, tc.minute, nil, intPtr(tc.dayOfMonth), tc.now)
			if err != nil {
				t.Fatalf("NextRun: %v", err)
			}
			assertNextRun(t, got, tc.want, tc.now, tc.hour, tc.minute)
			if got.Day() != tc.dayOfMonth {
				t.Fatalf("day = %d, want %d", got.Day(), tc.dayOfMonth)
			}
			if prev := got.AddDate(0, -1, 0); prev.After(tc.now) {
				t.Fatalf("previous monthly candidate %s is still after now %s", prev, tc.now)
			}
		})
	}
}

func TestNextRunBoundaryValuesAccepted(t *testing.T) {
	now := utc(2026, time.December, 31, 10, 0, 0, 0)
	cases := []struct {
		name       string
		frequency  ScheduleFrequency
		hour       int
		minute     int
		dayOfWeek  *int
		dayOfMonth *int
	}{
		{"daily midnight", FrequencyDaily, 0, 0, nil, nil},
		{"daily last minute", FrequencyDaily, 23, 59, nil, nil},
		{"weekly Monday midnight", FrequencyWeekly, 0, 0, intPtr(1), nil},
		{"weekly Sunday last minute", FrequencyWeekly, 23, 59, intPtr(7), nil},
		{"monthly first day midnight", FrequencyMonthly, 0, 0, nil, intPtr(1)},
		{"monthly day 28 last minute", FrequencyMonthly, 23, 59, nil, intPtr(28)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRun(tc.frequency, tc.hour, tc.minute, tc.dayOfWeek, tc.dayOfMonth, now)
			if err != nil {
				t.Fatalf("NextRun: %v", err)
			}
			if got.Location() != time.UTC || !got.After(now) {
				t.Fatalf("NextRun = %s (%v), want UTC time after %s", got, got.Location(), now)
			}
			if got.Second() != 0 || got.Nanosecond() != 0 {
				t.Fatalf("seconds/nanos = %d/%d, want 0/0", got.Second(), got.Nanosecond())
			}
		})
	}
}

func TestNextRunRejectsInvalidInput(t *testing.T) {
	now := utc(2026, time.December, 31, 10, 0, 0, 0)
	cases := []struct {
		name       string
		frequency  ScheduleFrequency
		hour       int
		minute     int
		dayOfWeek  *int
		dayOfMonth *int
	}{
		{"empty frequency", "", 10, 0, nil, nil},
		{"unknown frequency", "hourly", 10, 0, nil, nil},
		{"frequency is case sensitive", "Daily", 10, 0, nil, nil},
		{"hour negative", FrequencyDaily, -1, 0, nil, nil},
		{"hour too large", FrequencyDaily, 24, 0, nil, nil},
		{"minute negative", FrequencyDaily, 10, -1, nil, nil},
		{"minute too large", FrequencyDaily, 10, 60, nil, nil},
		{"daily with day_of_week", FrequencyDaily, 10, 0, intPtr(1), nil},
		{"daily with day_of_month", FrequencyDaily, 10, 0, nil, intPtr(1)},
		{"daily with both day fields", FrequencyDaily, 10, 0, intPtr(1), intPtr(1)},
		{"weekly missing day_of_week", FrequencyWeekly, 10, 0, nil, nil},
		{"weekly day_of_week zero", FrequencyWeekly, 10, 0, intPtr(0), nil},
		{"weekly day_of_week too large", FrequencyWeekly, 10, 0, intPtr(8), nil},
		{"weekly with day_of_month", FrequencyWeekly, 10, 0, intPtr(1), intPtr(1)},
		{"monthly missing day_of_month", FrequencyMonthly, 10, 0, nil, nil},
		{"monthly day_of_month zero", FrequencyMonthly, 10, 0, nil, intPtr(0)},
		{"monthly day_of_month negative", FrequencyMonthly, 10, 0, nil, intPtr(-1)},
		{"monthly day_of_month 29", FrequencyMonthly, 10, 0, nil, intPtr(29)},
		{"monthly day_of_month 31", FrequencyMonthly, 10, 0, nil, intPtr(31)},
		{"monthly with day_of_week", FrequencyMonthly, 10, 0, intPtr(1), intPtr(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRun(tc.frequency, tc.hour, tc.minute, tc.dayOfWeek, tc.dayOfMonth, now)
			if err == nil {
				t.Fatalf("NextRun = %s, want error", got)
			}
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
			if !got.IsZero() {
				t.Fatalf("got = %s, want zero time", got)
			}
		})
	}
}

func assertNextRun(t *testing.T, got, want, now time.Time, hour, minute int) {
	t.Helper()
	if got.Location() != time.UTC {
		t.Fatalf("location = %v, want UTC", got.Location())
	}
	if !got.Equal(want) {
		t.Fatalf("NextRun = %s, want %s", got.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}
	if !got.After(now) {
		t.Fatalf("NextRun %s is not strictly after now %s", got, now)
	}
	if got.Hour() != hour || got.Minute() != minute {
		t.Fatalf("time = %02d:%02d, want %02d:%02d", got.Hour(), got.Minute(), hour, minute)
	}
	if got.Second() != 0 || got.Nanosecond() != 0 {
		t.Fatalf("seconds/nanos = %d/%d, want 0/0", got.Second(), got.Nanosecond())
	}
}

func TestReportViewJSON(t *testing.T) {
	created := utc(2026, time.December, 31, 8, 0, 0, 0)
	updated := utc(2026, time.December, 31, 9, 30, 0, 0)
	view := ReportView{
		ID:        "view-1",
		TenantID:  "tenant-should-not-appear",
		OwnerID:   "user-1",
		OwnerName: "Alice",
		Name:      "My view",
		ReportKey: "sales-detail",
		Params:    map[string]string{},
		IsShared:  true,
		IsOwner:   true,
		CreatedAt: created,
		UpdatedAt: updated,
	}

	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	obj := marshalJSONObject(t, view)
	assertJSONKeys(t, obj,
		"id", "name", "report_key", "params", "is_shared", "is_owner",
		"owner_id", "owner_name", "created_at", "updated_at",
	)
	if obj["id"] != "view-1" || obj["owner_id"] != "user-1" || obj["owner_name"] != "Alice" {
		t.Fatalf("identity fields = %v", obj)
	}
	if obj["report_key"] != "sales-detail" || obj["name"] != "My view" {
		t.Fatalf("name/report_key fields = %v", obj)
	}
	if obj["is_shared"] != true || obj["is_owner"] != true {
		t.Fatalf("sharing flags = %v/%v, want true/true", obj["is_shared"], obj["is_owner"])
	}
	if params, ok := obj["params"].(map[string]any); !ok || len(params) != 0 {
		t.Fatalf("params = %#v, want empty object", obj["params"])
	}
	if obj["created_at"] != "2026-12-31T08:00:00Z" || obj["updated_at"] != "2026-12-31T09:30:00Z" {
		t.Fatalf("timestamps = %v/%v", obj["created_at"], obj["updated_at"])
	}
	if strings.Contains(string(raw), "tenant-should-not-appear") {
		t.Fatalf("tenant_id leaked into JSON: %s", raw)
	}

	var decoded ReportView
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	want := view
	want.TenantID = ""
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("unmarshal round trip = %+v, want %+v", decoded, want)
	}
}

func TestReportScheduleJSON(t *testing.T) {
	created := utc(2026, time.December, 31, 8, 0, 0, 0)
	updated := utc(2026, time.December, 31, 9, 0, 0, 0)
	nextRun := utc(2027, time.January, 7, 8, 30, 0, 0)
	schedule := ReportSchedule{
		ID:         "sched-1",
		TenantID:   "tenant-should-not-appear",
		OwnerID:    "user-1",
		OwnerName:  "Alice",
		Name:       "Weekly sales",
		ReportKey:  "sales-detail",
		Params:     map[string]string{"start_date": "2026-12-01"},
		Format:     "xlsx",
		Frequency:  FrequencyWeekly,
		Hour:       8,
		Minute:     30,
		DayOfWeek:  intPtr(4),
		DayOfMonth: nil,
		Enabled:    true,
		NextRunAt:  timePtr(nextRun),
		LastRunAt:  nil,
		CreatedAt:  created,
		UpdatedAt:  updated,
	}

	raw, err := json.Marshal(schedule)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	obj := marshalJSONObject(t, schedule)
	assertJSONKeys(t, obj,
		"id", "name", "report_key", "params", "format", "frequency", "hour", "minute",
		"day_of_week", "day_of_month", "enabled", "next_run_at", "last_run_at",
		"owner_id", "owner_name", "created_at", "updated_at",
	)
	if obj["format"] != "xlsx" || obj["frequency"] != "weekly" {
		t.Fatalf("format/frequency = %v/%v", obj["format"], obj["frequency"])
	}
	if obj["hour"] != float64(8) || obj["minute"] != float64(30) {
		t.Fatalf("hour/minute = %v/%v", obj["hour"], obj["minute"])
	}
	if obj["day_of_week"] != float64(4) {
		t.Fatalf("day_of_week = %v, want 4", obj["day_of_week"])
	}
	if value, present := obj["day_of_month"]; !present || value != nil {
		t.Fatalf("day_of_month = %v (present=%v), want explicit null", value, present)
	}
	if value, present := obj["last_run_at"]; !present || value != nil {
		t.Fatalf("last_run_at = %v (present=%v), want explicit null", value, present)
	}
	if obj["next_run_at"] != "2027-01-07T08:30:00Z" {
		t.Fatalf("next_run_at = %v", obj["next_run_at"])
	}
	if obj["enabled"] != true {
		t.Fatalf("enabled = %v, want true", obj["enabled"])
	}
	if strings.Contains(string(raw), "tenant-should-not-appear") {
		t.Fatalf("tenant_id leaked into JSON: %s", raw)
	}

	var decoded ReportSchedule
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	want := schedule
	want.TenantID = ""
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("unmarshal round trip = %+v, want %+v", decoded, want)
	}

	daily := ReportSchedule{
		ID:        "sched-2",
		OwnerID:   "user-1",
		Name:      "Daily sales",
		ReportKey: "sales-summary",
		Params:    map[string]string{},
		Format:    "csv",
		Frequency: FrequencyDaily,
		Hour:      0,
		Minute:    0,
		Enabled:   false,
		CreatedAt: created,
		UpdatedAt: updated,
	}
	dailyObj := marshalJSONObject(t, daily)
	assertJSONKeys(t, dailyObj,
		"id", "name", "report_key", "params", "format", "frequency", "hour", "minute",
		"day_of_week", "day_of_month", "enabled", "next_run_at", "last_run_at",
		"owner_id", "owner_name", "created_at", "updated_at",
	)
	for _, key := range []string{"day_of_week", "day_of_month", "next_run_at", "last_run_at"} {
		if value, present := dailyObj[key]; !present || value != nil {
			t.Fatalf("%s = %v (present=%v), want explicit null", key, value, present)
		}
	}
}

func TestReportScheduleRunJSON(t *testing.T) {
	created := utc(2026, time.December, 31, 8, 0, 0, 0)
	scheduledFor := utc(2026, time.December, 31, 8, 0, 0, 0)
	startedAt := utc(2026, time.December, 31, 8, 0, 1, 0)
	finishedAt := utc(2026, time.December, 31, 8, 0, 2, 0)
	run := ReportScheduleRun{
		ID:           "run-1",
		TenantID:     "tenant-should-not-appear",
		ScheduleID:   "sched-1",
		OwnerID:      "user-1",
		ReportKey:    "sales-detail",
		Format:       "csv",
		Params:       map[string]string{"keyword": "abc"},
		Trigger:      TriggerScheduled,
		Status:       RunSucceeded,
		ScheduledFor: timePtr(scheduledFor),
		StartedAt:    timePtr(startedAt),
		FinishedAt:   timePtr(finishedAt),
		RowCount:     intPtr(12),
		SizeBytes:    int64Ptr(3456),
		Filename:     stringPtr("sales-detail.csv"),
		ContentType:  stringPtr("text/csv"),
		ErrorMessage: nil,
		StorageKey:   "tenant/tenant-should-not-appear/reports/sched-1/run-1.csv",
		CreatedAt:    created,
	}

	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), "storage_key") {
		t.Fatalf("storage_key leaked into JSON: %s", raw)
	}
	if strings.Contains(string(raw), "tenant-should-not-appear") {
		t.Fatalf("storage key or tenant_id leaked into JSON: %s", raw)
	}
	obj := marshalJSONObject(t, run)
	assertJSONKeys(t, obj,
		"id", "schedule_id", "owner_id", "report_key", "format", "params",
		"trigger", "status", "scheduled_for", "started_at", "finished_at",
		"row_count", "size_bytes", "filename", "content_type", "error_message", "created_at",
	)
	if obj["id"] != "run-1" || obj["schedule_id"] != "sched-1" || obj["owner_id"] != "user-1" {
		t.Fatalf("identity fields = %v", obj)
	}
	if obj["report_key"] != "sales-detail" || obj["format"] != "csv" {
		t.Fatalf("report/format fields = %v", obj)
	}
	if obj["trigger"] != "scheduled" || obj["status"] != "succeeded" {
		t.Fatalf("trigger/status = %v/%v", obj["trigger"], obj["status"])
	}
	if params, ok := obj["params"].(map[string]any); !ok || params["keyword"] != "abc" {
		t.Fatalf("params = %#v, want keyword=abc", obj["params"])
	}
	if obj["scheduled_for"] != "2026-12-31T08:00:00Z" || obj["started_at"] != "2026-12-31T08:00:01Z" || obj["finished_at"] != "2026-12-31T08:00:02Z" {
		t.Fatalf("run timestamps = %v/%v/%v", obj["scheduled_for"], obj["started_at"], obj["finished_at"])
	}
	if obj["row_count"] != float64(12) || obj["size_bytes"] != float64(3456) {
		t.Fatalf("row_count/size_bytes = %v/%v", obj["row_count"], obj["size_bytes"])
	}
	if obj["filename"] != "sales-detail.csv" || obj["content_type"] != "text/csv" {
		t.Fatalf("filename/content_type = %v/%v", obj["filename"], obj["content_type"])
	}
	if value, present := obj["error_message"]; !present || value != nil {
		t.Fatalf("error_message = %v (present=%v), want explicit null", value, present)
	}

	var decoded ReportScheduleRun
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	want := run
	want.TenantID = ""
	want.StorageKey = ""
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("unmarshal round trip = %+v, want %+v", decoded, want)
	}

	manual := ReportScheduleRun{
		ID:         "run-2",
		TenantID:   "tenant-should-not-appear",
		ScheduleID: "sched-1",
		OwnerID:    "user-1",
		ReportKey:  "sales-summary",
		Format:     "xlsx",
		Params:     map[string]string{},
		Trigger:    TriggerManual,
		Status:     RunPending,
		StorageKey: "tenant/tenant-should-not-appear/reports/sched-1/run-2.xlsx",
		CreatedAt:  created,
	}
	manualRaw, err := json.Marshal(manual)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(manualRaw), "storage_key") || strings.Contains(string(manualRaw), "tenant-should-not-appear") {
		t.Fatalf("storage_key or tenant_id leaked into JSON: %s", manualRaw)
	}
	manualObj := marshalJSONObject(t, manual)
	assertJSONKeys(t, manualObj,
		"id", "schedule_id", "owner_id", "report_key", "format", "params",
		"trigger", "status", "scheduled_for", "started_at", "finished_at",
		"row_count", "size_bytes", "filename", "content_type", "error_message", "created_at",
	)
	for _, key := range []string{"scheduled_for", "started_at", "finished_at", "row_count", "size_bytes", "filename", "content_type", "error_message"} {
		if value, present := manualObj[key]; !present || value != nil {
			t.Fatalf("%s = %v (present=%v), want explicit null", key, value, present)
		}
	}
	if manualObj["trigger"] != "manual" || manualObj["status"] != "pending" {
		t.Fatalf("trigger/status = %v/%v", manualObj["trigger"], manualObj["status"])
	}
}

func TestDashboardSummaryJSON(t *testing.T) {
	generatedAt := utc(2026, time.December, 31, 8, 0, 0, 0)

	empty := DashboardSummary{GeneratedAt: generatedAt, Month: "2026-12"}
	emptyObj := marshalJSONObject(t, empty)
	assertJSONKeys(t, emptyObj,
		"generated_at", "month", "sales_orders", "purchase_orders",
		"inventory", "inventory_alerts", "finance",
	)
	if emptyObj["generated_at"] != "2026-12-31T08:00:00Z" || emptyObj["month"] != "2026-12" {
		t.Fatalf("generated_at/month = %v/%v", emptyObj["generated_at"], emptyObj["month"])
	}
	for _, key := range []string{"sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance"} {
		if value, present := emptyObj[key]; !present || value != nil {
			t.Fatalf("%s = %v (present=%v), want explicit null", key, value, present)
		}
	}

	full := DashboardSummary{
		GeneratedAt:     generatedAt,
		Month:           "2026-12",
		SalesOrders:     &SalesOrderMetric{Count: 3, BaseTotal: "1200.0000"},
		PurchaseOrders:  &PurchaseOrderMetric{Count: 2, BaseTotal: "800.0000"},
		Inventory:       &InventoryMetric{MaterialCount: 12, TotalValue: stringPtr("***")},
		InventoryAlerts: &InventoryAlertMetric{OpenCount: 2},
		Finance: &FinanceMetric{
			AROutstanding: stringPtr("1234.0000"),
			APOutstanding: stringPtr("***"),
			ReceiptCount:  intPtr(4),
			ReceiptsBase:  stringPtr("***"),
			PaymentCount:  intPtr(2),
			PaymentsBase:  stringPtr("560.0000"),
		},
	}
	fullRaw, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	fullObj := marshalJSONObject(t, full)
	assertJSONKeys(t, fullObj,
		"generated_at", "month", "sales_orders", "purchase_orders",
		"inventory", "inventory_alerts", "finance",
	)

	sales := jsonSection(t, fullObj, "sales_orders")
	assertJSONKeys(t, sales, "count", "base_total")
	if sales["count"] != float64(3) || sales["base_total"] != "1200.0000" {
		t.Fatalf("sales_orders = %v", sales)
	}
	purchase := jsonSection(t, fullObj, "purchase_orders")
	assertJSONKeys(t, purchase, "count", "base_total")
	if purchase["count"] != float64(2) || purchase["base_total"] != "800.0000" {
		t.Fatalf("purchase_orders = %v", purchase)
	}
	inventory := jsonSection(t, fullObj, "inventory")
	assertJSONKeys(t, inventory, "material_count", "total_value")
	if inventory["material_count"] != float64(12) || inventory["total_value"] != "***" {
		t.Fatalf("inventory = %v", inventory)
	}
	alerts := jsonSection(t, fullObj, "inventory_alerts")
	assertJSONKeys(t, alerts, "open_count")
	if alerts["open_count"] != float64(2) {
		t.Fatalf("inventory_alerts = %v", alerts)
	}
	finance := jsonSection(t, fullObj, "finance")
	assertJSONKeys(t, finance,
		"ar_outstanding", "ap_outstanding", "receipt_count",
		"receipts_base", "payment_count", "payments_base",
	)
	if finance["ar_outstanding"] != "1234.0000" || finance["ap_outstanding"] != "***" ||
		finance["receipt_count"] != float64(4) || finance["receipts_base"] != "***" ||
		finance["payment_count"] != float64(2) || finance["payments_base"] != "560.0000" {
		t.Fatalf("finance = %v", finance)
	}

	var decoded DashboardSummary
	if err := json.Unmarshal(fullRaw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(decoded, full) {
		t.Fatalf("unmarshal round trip = %+v, want %+v", decoded, full)
	}

	// omitempty semantics: absent optional fields are omitted rather than null.
	partial := DashboardSummary{
		GeneratedAt: generatedAt,
		Month:       "2026-12",
		Inventory:   &InventoryMetric{MaterialCount: 0},
		Finance: &FinanceMetric{
			ReceiptCount: intPtr(0),
			PaymentCount: intPtr(1),
		},
	}
	partialRaw, err := json.Marshal(partial)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	partialObj := marshalJSONObject(t, partial)
	partialInventory := jsonSection(t, partialObj, "inventory")
	assertJSONKeys(t, partialInventory, "material_count")
	if partialInventory["material_count"] != float64(0) {
		t.Fatalf("material_count = %v, want 0", partialInventory["material_count"])
	}
	if strings.Contains(string(partialRaw), "total_value") {
		t.Fatalf("omitted total_value present in JSON: %s", partialRaw)
	}
	partialFinance := jsonSection(t, partialObj, "finance")
	assertJSONKeys(t, partialFinance, "receipt_count", "payment_count")
	if partialFinance["receipt_count"] != float64(0) || partialFinance["payment_count"] != float64(1) {
		t.Fatalf("partial finance = %v", partialFinance)
	}
	for _, key := range []string{"ar_outstanding", "ap_outstanding", "receipts_base", "payments_base"} {
		if _, present := partialFinance[key]; present {
			t.Fatalf("%s present in partial finance JSON: %s", key, partialRaw)
		}
	}

	emptyFinanceObj := marshalJSONObject(t, &FinanceMetric{})
	if len(emptyFinanceObj) != 0 {
		t.Fatalf("empty FinanceMetric JSON = %v, want {}", emptyFinanceObj)
	}
	emptyInventoryObj := marshalJSONObject(t, &InventoryMetric{MaterialCount: 5})
	assertJSONKeys(t, emptyInventoryObj, "material_count")
}

func TestOperationErrorSentinels(t *testing.T) {
	sentinels := []error{ErrNotFound, ErrForbidden, ErrConflict}
	for _, err := range sentinels {
		if err == nil || err.Error() == "" {
			t.Fatal("operation error sentinel must have a message")
		}
	}
	if ErrNotFound == ErrForbidden || ErrNotFound == ErrConflict || ErrForbidden == ErrConflict {
		t.Fatal("operation error sentinels must be distinct")
	}
}

func marshalJSONObject(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	return obj
}

func jsonSection(t *testing.T, obj map[string]any, key string) map[string]any {
	t.Helper()
	section, ok := obj[key].(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v, want JSON object", key, obj[key])
	}
	return section
}

func assertJSONKeys(t *testing.T, obj map[string]any, want ...string) {
	t.Helper()
	got := make([]string, 0, len(obj))
	for key := range obj {
		got = append(got, key)
	}
	sort.Strings(got)
	expected := append([]string(nil), want...)
	sort.Strings(expected)
	if !slices.Equal(got, expected) {
		t.Fatalf("json keys = %v, want %v", got, expected)
	}
}
