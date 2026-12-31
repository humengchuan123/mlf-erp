//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ---------- Stage 4F-2A helpers ----------

func stage4F2DB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Fatal("DATABASE_URL is required for Stage 4F-2A database assertions")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect DATABASE_URL: %v", err)
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		t.Fatalf("ping DATABASE_URL: %v", err)
	}
	var databaseName string
	if err := db.QueryRow(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil {
		db.Close()
		t.Fatalf("read current_database from DATABASE_URL: %v", err)
	}
	if !strings.HasSuffix(databaseName, "_test") && !strings.HasSuffix(databaseName, "_clean") {
		db.Close()
		t.Fatalf("refusing to run Stage 4F-2A integration tests against database %q: DATABASE_URL must point to a dedicated database ending in _test or _clean (for example mlf_erp_stage4f2_test)", databaseName)
	}
	t.Cleanup(db.Close)
	return db
}

func stage4F2QueryTime(t *testing.T, db *pgxpool.Pool, query string, args ...any) time.Time {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var value time.Time
	if err := db.QueryRow(ctx, query, args...).Scan(&value); err != nil {
		t.Fatalf("stage4f2 query time failed: %v\nquery: %s", err, query)
	}
	return value.UTC()
}

func stage4F2SetNextRunAtPast(t *testing.T, db *pgxpool.Pool, tenantID, scheduleID string) time.Time {
	t.Helper()
	return stage4F2QueryTime(t, db, `
UPDATE erp.report_schedules
SET next_run_at = now() - interval '1 minute', updated_at = now()
WHERE tenant_id = $1 AND id = $2::uuid
RETURNING next_run_at`, tenantID, scheduleID)
}

func stage4F2ParseTime(t *testing.T, raw, label string) time.Time {
	t.Helper()
	value, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("%s = %q is not RFC3339: %v", label, raw, err)
	}
	return value
}

func stage4F2RequiredTime(t *testing.T, m map[string]any, key string) time.Time {
	t.Helper()
	raw, ok := m[key].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		t.Fatalf("field %s = %v, want RFC3339 timestamp", key, m[key])
	}
	return stage4F2ParseTime(t, raw, "field "+key)
}

func stage4F2OptionalTime(t *testing.T, m map[string]any, key string) *time.Time {
	t.Helper()
	value, ok := m[key]
	if !ok {
		t.Fatalf("field %s missing in %v", key, m)
	}
	if value == nil {
		return nil
	}
	raw, ok := value.(string)
	if !ok {
		t.Fatalf("field %s = %v, want RFC3339 timestamp or null", key, value)
	}
	parsed := stage4F2ParseTime(t, raw, "field "+key)
	return &parsed
}

func stage4F2JSONInt(t *testing.T, m map[string]any, key string) int {
	t.Helper()
	value, ok := m[key].(float64)
	if !ok {
		t.Fatalf("field %s = %v, want number", key, m[key])
	}
	return int(value)
}

func stage4F2JSONInt64(t *testing.T, m map[string]any, key string) int64 {
	t.Helper()
	value, ok := m[key].(float64)
	if !ok {
		t.Fatalf("field %s = %v, want number", key, m[key])
	}
	return int64(value)
}

func stage4F2OptionalInt(t *testing.T, m map[string]any, key string) *int {
	t.Helper()
	value, ok := m[key]
	if !ok {
		t.Fatalf("field %s missing in %v", key, m)
	}
	if value == nil {
		return nil
	}
	number, ok := value.(float64)
	if !ok {
		t.Fatalf("field %s = %v, want number or null", key, value)
	}
	parsed := int(number)
	return &parsed
}

func stage4F2RequireNilFields(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		value, ok := m[key]
		if !ok {
			t.Fatalf("field %s missing in %v", key, m)
		}
		if value != nil {
			t.Fatalf("field %s = %v, want null", key, value)
		}
	}
}

func stage4F2RequireNonEmptyString(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	value, ok := m[key].(string)
	if !ok || strings.TrimSpace(value) == "" {
		t.Fatalf("field %s = %v, want non-empty string", key, m[key])
	}
	return value
}

func stage4F2ParamsMap(t *testing.T, m map[string]any, key string) map[string]string {
	t.Helper()
	raw, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("field %s = %v, want object", key, m[key])
	}
	out := make(map[string]string, len(raw))
	for name, value := range raw {
		textValue, ok := value.(string)
		if !ok {
			t.Fatalf("field %s.%s = %v, want string", key, name, value)
		}
		out[name] = textValue
	}
	return out
}

func stage4F2IntPtr(value int) *int    { return &value }
func stage4F2BoolPtr(value bool) *bool { return &value }

func stage4F2NextRunExpected(frequency string, hour, minute int, dayOfWeek, dayOfMonth *int, now time.Time) time.Time {
	now = now.UTC()
	switch frequency {
	case "daily":
		candidate := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
		if !candidate.After(now) {
			candidate = time.Date(now.Year(), now.Month(), now.Day()+1, hour, minute, 0, 0, time.UTC)
		}
		return candidate
	case "weekly":
		iso := int(now.Weekday())
		if iso == 0 {
			iso = 7
		}
		daysAhead := *dayOfWeek - iso
		if daysAhead < 0 {
			daysAhead += 7
		}
		candidate := time.Date(now.Year(), now.Month(), now.Day()+daysAhead, hour, minute, 0, 0, time.UTC)
		if !candidate.After(now) {
			candidate = candidate.AddDate(0, 0, 7)
		}
		return candidate
	case "monthly":
		candidate := time.Date(now.Year(), now.Month(), *dayOfMonth, hour, minute, 0, 0, time.UTC)
		if !candidate.After(now) {
			candidate = time.Date(now.Year(), now.Month()+1, *dayOfMonth, hour, minute, 0, 0, time.UTC)
		}
		return candidate
	default:
		return time.Time{}
	}
}

func stage4F2AssertNextRun(
	t *testing.T,
	label string,
	m map[string]any,
	frequency string,
	hour, minute int,
	dayOfWeek, dayOfMonth *int,
	before, after time.Time,
) time.Time {
	t.Helper()
	next := stage4F2RequiredTime(t, m, "next_run_at")
	if _, offset := next.Zone(); offset != 0 {
		t.Fatalf("%s next_run_at = %s, want UTC", label, next.Format(time.RFC3339Nano))
	}
	if next.Second() != 0 || next.Nanosecond() != 0 {
		t.Fatalf("%s next_run_at = %s, want zero seconds/nanoseconds", label, next.Format(time.RFC3339Nano))
	}
	if next.Hour() != hour || next.Minute() != minute {
		t.Fatalf("%s next_run_at time = %02d:%02d, want %02d:%02d", label, next.Hour(), next.Minute(), hour, minute)
	}
	if !next.After(before) {
		t.Fatalf("%s next_run_at = %s, want after %s", label, next.Format(time.RFC3339Nano), before.Format(time.RFC3339Nano))
	}
	wantBefore := stage4F2NextRunExpected(frequency, hour, minute, dayOfWeek, dayOfMonth, before)
	wantAfter := stage4F2NextRunExpected(frequency, hour, minute, dayOfWeek, dayOfMonth, after)
	if !next.Equal(wantBefore) && !next.Equal(wantAfter) {
		t.Fatalf("%s next_run_at = %s, want %s (or %s)",
			label, next.Format(time.RFC3339Nano), wantBefore.Format(time.RFC3339Nano), wantAfter.Format(time.RFC3339Nano))
	}
	switch frequency {
	case "weekly":
		iso := int(next.Weekday())
		if iso == 0 {
			iso = 7
		}
		if dayOfWeek == nil || iso != *dayOfWeek {
			t.Fatalf("%s next_run_at weekday = %d, want ISO %v", label, iso, dayOfWeek)
		}
	case "monthly":
		if dayOfMonth == nil || next.Day() != *dayOfMonth {
			t.Fatalf("%s next_run_at day = %d, want %v", label, next.Day(), dayOfMonth)
		}
	}
	return next
}

// stage4F2RequireFarFutureNextRun guards positive schedule fixtures from ever
// becoming due during a subtest (worker ticks every 200ms), which would add
// unexpected runs and break run-count assertions.
func stage4F2RequireFarFutureNextRun(t *testing.T, label string, m map[string]any, minLead time.Duration) time.Time {
	t.Helper()
	next := stage4F2RequiredTime(t, m, "next_run_at")
	if !next.After(time.Now().UTC().Add(minLead)) {
		t.Fatalf("%s next_run_at = %s, want at least %s in the future",
			label, next.Format(time.RFC3339Nano), minLead)
	}
	return next
}

func stage4F2ViewBody(name, reportKey string, params any, isShared bool) map[string]any {
	body := map[string]any{
		"name":       name,
		"report_key": reportKey,
		"is_shared":  isShared,
	}
	if params != nil {
		body["params"] = params
	}
	return body
}

// stage4F2BaseScheduleBody returns an enabled daily schedule body whose UTC
// time is guaranteed to be at least one hour ahead of the captured now, so the
// external worker cannot pick it up while a subtest is running.
func stage4F2BaseScheduleBody(now time.Time) map[string]any {
	now = now.UTC()
	return map[string]any{
		"name":       "stage4f2-基础方案",
		"report_key": "inventory-transactions",
		"params":     map[string]string{},
		"format":     "csv",
		"frequency":  "daily",
		"hour":       (now.Hour() + 2) % 24,
		"minute":     now.Minute(),
	}
}

func stage4F2WithOverrides(base map[string]any, overrides map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(overrides))
	for key, value := range base {
		out[key] = value
	}
	for key, value := range overrides {
		if value == nil {
			delete(out, key)
			continue
		}
		out[key] = value
	}
	return out
}

type stage4F2SchedulePayload struct {
	Name       string            `json:"name"`
	ReportKey  string            `json:"report_key"`
	Params     map[string]string `json:"params"`
	Format     string            `json:"format"`
	Frequency  string            `json:"frequency"`
	Hour       *int              `json:"hour"`
	Minute     *int              `json:"minute"`
	DayOfWeek  *int              `json:"day_of_week"`
	DayOfMonth *int              `json:"day_of_month"`
	Enabled    *bool             `json:"enabled"`
}

func stage4F2ScheduleBodyFromResponse(t *testing.T, schedule map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(schedule)
	if err != nil {
		t.Fatalf("marshal schedule response: %v", err)
	}
	var payload stage4F2SchedulePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode schedule response into payload: %v", err)
	}
	bodyRaw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal schedule update body: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(bodyRaw, &body); err != nil {
		t.Fatalf("decode schedule update body: %v", err)
	}
	return body
}

func stage4F2WithHeaders(
	t *testing.T,
	c *client,
	method, path string,
	body any,
	headers http.Header,
	wantStatus int,
) (map[string]any, http.Header) {
	t.Helper()
	status, envelope, responseHeaders := stage4ERawWithHeaders(t, c, method, path, body, headers)
	if status != wantStatus {
		t.Fatalf("%s %s status = %d, want %d, code=%s message=%s data=%s",
			method, path, status, wantStatus, envelope.Code, envelope.Message, string(envelope.Data))
	}
	return stage4EMap(t, envelope), responseHeaders
}

func stage4F2ListViews(t *testing.T, c *client, reportKey string) []map[string]any {
	t.Helper()
	path := "/report-views"
	if reportKey != "" {
		path += "?report_key=" + reportKey
	}
	data, _ := stage4EMustDo(t, c, http.MethodGet, path, nil, http.StatusOK)
	return stage4EArrayField(t, data, "items")
}

func stage4F2ListSchedules(t *testing.T, c *client) []map[string]any {
	t.Helper()
	data, _ := stage4EMustDo(t, c, http.MethodGet, "/report-schedules", nil, http.StatusOK)
	return stage4EArrayField(t, data, "items")
}

func stage4F2ListRuns(t *testing.T, c *client, scheduleID string, page, pageSize int) ([]map[string]any, int) {
	t.Helper()
	path := fmt.Sprintf("/report-schedules/%s/runs?page=%d&page_size=%d", scheduleID, page, pageSize)
	data, _ := stage4EMustDo(t, c, http.MethodGet, path, nil, http.StatusOK)
	return stage4EArrayField(t, data, "items"), stage4BInt(t, data, "total")
}

func stage4F2RunIDSet(runs []map[string]any) map[string]bool {
	ids := make(map[string]bool, len(runs))
	for _, run := range runs {
		ids[text(run, "id")] = true
	}
	return ids
}

func stage4F2WaitRun(t *testing.T, admin *client, scheduleID, runID string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		runs, _ := stage4F2ListRuns(t, admin, scheduleID, 1, 100)
		var current map[string]any
		for _, run := range runs {
			if text(run, "id") == runID {
				current = run
				break
			}
		}
		if current == nil {
			t.Fatalf("run %s not found in schedule %s runs (%d listed)", runID, scheduleID, len(runs))
		}
		status := text(current, "status")
		if status == "succeeded" || status == "failed" {
			return current
		}
		if time.Now().After(deadline) {
			summary := make([]string, 0, len(runs))
			for _, run := range runs {
				summary = append(summary, fmt.Sprintf("%s:%s:%s", text(run, "id"), text(run, "trigger"), text(run, "status")))
			}
			t.Fatalf("run %s did not reach terminal status within %s; last status=%s runs=%v", runID, timeout, status, summary)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func stage4F2WaitNewRun(t *testing.T, admin *client, scheduleID string, previousRunIDs map[string]bool, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		runs, _ := stage4F2ListRuns(t, admin, scheduleID, 1, 100)
		for _, run := range runs {
			if !previousRunIDs[text(run, "id")] {
				return run
			}
		}
		if time.Now().After(deadline) {
			summary := make([]string, 0, len(runs))
			for _, run := range runs {
				summary = append(summary, fmt.Sprintf("%s:%s:%s", text(run, "id"), text(run, "trigger"), text(run, "status")))
			}
			t.Fatalf("no new run for schedule %s within %s; runs=%v", scheduleID, timeout, summary)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func stage4F2Download(t *testing.T, c *client, runID string) ([]byte, http.Header, int64) {
	t.Helper()
	path := "/report-runs/" + runID + "/download"
	req, err := http.NewRequest(http.MethodGet, c.baseURL+apiPrefix+path, nil)
	if err != nil {
		t.Fatalf("build download request %s: %v", path, err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s body: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, body = %s", path, resp.StatusCode, string(body))
	}
	return body, resp.Header, resp.ContentLength
}

func stage4F2TrackView(t *testing.T, admin *client, id string) {
	t.Helper()
	t.Cleanup(func() {
		status, _, _ := stage4ERaw(t, admin, http.MethodDelete, "/report-views/"+id, nil)
		_ = status
	})
}

func stage4F2TrackSchedule(t *testing.T, admin *client, id string) {
	t.Helper()
	t.Cleanup(func() {
		status, _, _ := stage4ERaw(t, admin, http.MethodDelete, "/report-schedules/"+id, nil)
		_ = status
	})
}

func stage4F2FindAuditWhere(
	t *testing.T,
	admin *client,
	action, resourceID string,
	pred func(after map[string]any) bool,
) (map[string]any, map[string]any) {
	t.Helper()
	for _, item := range stage4EAuditLogs(t, admin) {
		if text(item, "action") != action || text(item, "resource_id") != resourceID {
			continue
		}
		after := stage4EDecodeJSONField(t, item, "after_data")
		if pred == nil || pred(after) {
			return item, after
		}
	}
	t.Fatalf("audit log not found: action=%s resource_id=%s", action, resourceID)
	return nil, nil
}

// stage4F2WaitReportExportAudit polls for a worker-written report.export audit
// entry. The worker marks a run succeeded before writing its audit record, so
// a single-shot lookup immediately after observing success can race.
func stage4F2WaitReportExportAudit(
	t *testing.T,
	admin *client,
	resourceID, format, userID string,
	match func(after map[string]any) bool,
	timeout time.Duration,
) (map[string]any, map[string]any) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		for _, item := range stage4EAuditLogs(t, admin) {
			if text(item, "action") != "report.export" || text(item, "resource_id") != resourceID {
				continue
			}
			if userID != "" && text(item, "user_id") != userID {
				continue
			}
			after := stage4EDecodeJSONField(t, item, "after_data")
			if text(after, "format") != format {
				continue
			}
			if match != nil && !match(after) {
				continue
			}
			return item, after
		}
		if time.Now().After(deadline) {
			t.Fatalf("report.export audit log not found within %s: resource_id=%s format=%s user_id=%s",
				timeout, resourceID, format, userID)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func stage4F2RequireNoRowData(t *testing.T, after map[string]any, extra ...string) {
	t.Helper()
	serialized, err := json.Marshal(after)
	if err != nil {
		t.Fatalf("marshal audit after_data: %v", err)
	}
	raw := string(serialized)
	for _, forbidden := range []string{`"items"`, `"rows"`} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("audit after_data leaks row data key %s: %s", forbidden, raw)
		}
	}
	for _, value := range extra {
		if strings.TrimSpace(value) != "" && strings.Contains(raw, value) {
			t.Fatalf("audit after_data leaks %q: %s", value, raw)
		}
	}
}

func stage4F2StorageDir() string {
	return strings.TrimSpace(os.Getenv("REPORT_STORAGE_DIR"))
}

func stage4F2ScheduleStorageDir(storageDir, tenantID, scheduleID string) string {
	return filepath.Join(storageDir, "tenant", tenantID, "reports", scheduleID)
}

func stage4F2FileCount(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if !entry.IsDir() {
			count++
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("walk storage dir %s: %v", root, err)
	}
	return count
}

func stage4F2WaitFileCountZero(t *testing.T, root string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if stage4F2FileCount(t, root) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("storage dir %s still contains %d files after %s", root, stage4F2FileCount(t, root), timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func stage4F2CleanupLeftovers(t *testing.T, admin *client) {
	t.Helper()
	for _, view := range stage4F2ListViews(t, admin, "") {
		name := text(view, "name")
		if strings.HasPrefix(name, "stage4f2-") || name == "我的销售视图" {
			status, _, _ := stage4ERaw(t, admin, http.MethodDelete, "/report-views/"+text(view, "id"), nil)
			_ = status
		}
	}
	for _, schedule := range stage4F2ListSchedules(t, admin) {
		if strings.HasPrefix(text(schedule, "name"), "stage4f2-") {
			status, _, _ := stage4ERaw(t, admin, http.MethodDelete, "/report-schedules/"+text(schedule, "id"), nil)
			_ = status
		}
	}
}

func stage4F2AdminID(t *testing.T, admin *client) string {
	t.Helper()
	me, _ := stage4EMustDo(t, admin, http.MethodGet, "/auth/me", nil, http.StatusOK)
	user, ok := me["user"].(map[string]any)
	if !ok {
		t.Fatalf("GET /auth/me missing user object: %v", me)
	}
	return stage4F2RequireNonEmptyString(t, user, "id")
}

// ---------- Dashboard helpers ----------

type stage4F2DashExpected struct {
	SalesCount     int
	SalesTotal     string
	PurchaseCount  int
	PurchaseTotal  string
	InventoryCount int
	InventoryValue string
	AlertCount     int
	AROutstanding  string
	APOutstanding  string
	ReceiptCount   int
	ReceiptsBase   string
	PaymentCount   int
	PaymentsBase   string
}

func stage4F2SQLScopeClause(alias string, argPos int, orgIDs []string) string {
	if orgIDs == nil {
		return ""
	}
	return fmt.Sprintf(" AND %s.org_id::text = ANY($%d::text[])", alias, argPos)
}

func stage4F2SQLExpected(
	t *testing.T,
	db *pgxpool.Pool,
	tenantID, monthStart, nextMonth, today string,
	orgIDs []string,
) stage4F2DashExpected {
	t.Helper()
	var want stage4F2DashExpected

	salesArgs := []any{tenantID, monthStart, nextMonth}
	if orgIDs != nil {
		salesArgs = append(salesArgs, orgIDs)
	}
	salesRow := stage4FQueryRow(t, db, `
SELECT count(*)::int::text,
       round(COALESCE(SUM(o.base_total_amount), 0), 4)::text
FROM erp.sales_orders o
WHERE o.tenant_id = $1 AND o.status <> 'cancelled'
  AND o.order_date >= $2::date AND o.order_date < $3::date`+stage4F2SQLScopeClause("o", 4, orgIDs), salesArgs...)
	want.SalesCount = stage4FAtoi(t, salesRow[0], "expected sales count")
	want.SalesTotal = salesRow[1]

	purchaseRow := stage4FQueryRow(t, db, `
SELECT count(*)::int::text,
       round(COALESCE(SUM(o.base_total_amount), 0), 4)::text
FROM erp.purchase_orders o
WHERE o.tenant_id = $1 AND o.status <> 'cancelled'
  AND o.order_date >= $2::date AND o.order_date < $3::date`+stage4F2SQLScopeClause("o", 4, orgIDs), salesArgs...)
	want.PurchaseCount = stage4FAtoi(t, purchaseRow[0], "expected purchase count")
	want.PurchaseTotal = purchaseRow[1]

	inventoryArgs := []any{tenantID}
	if orgIDs != nil {
		inventoryArgs = append(inventoryArgs, orgIDs)
	}
	inventoryRow := stage4FQueryRow(t, db, `
SELECT (count(DISTINCT ib.material_id) FILTER (WHERE ib.on_hand > 0))::int::text,
       round(COALESCE(SUM(round(ib.on_hand * ib.avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances ib
WHERE ib.tenant_id = $1`+stage4F2SQLScopeClause("ib", 2, orgIDs), inventoryArgs...)
	want.InventoryCount = stage4FAtoi(t, inventoryRow[0], "expected inventory material count")
	want.InventoryValue = inventoryRow[1]

	alertRow := stage4FQueryRow(t, db, `
SELECT count(*)::int::text
FROM erp.inventory_stock_alerts a
JOIN erp.inventory_alert_rules r ON r.tenant_id = a.tenant_id AND r.id = a.rule_id
WHERE a.tenant_id = $1 AND a.status = 'active'`+stage4F2SQLScopeClause("r", 2, orgIDs), inventoryArgs...)
	want.AlertCount = stage4FAtoi(t, alertRow[0], "expected active alert count")

	invoiceArgs := []any{tenantID, today}
	if orgIDs != nil {
		invoiceArgs = append(invoiceArgs, orgIDs)
	}
	invoiceRow := stage4FQueryRow(t, db, `
SELECT round(COALESCE(SUM(CASE WHEN i.invoice_type = 'receivable'
             THEN (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount)
             ELSE 0 END), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN i.invoice_type = 'payable'
             THEN (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount)
             ELSE 0 END), 0), 4)::text
FROM erp.finance_invoices i
WHERE i.tenant_id = $1 AND i.status IN ('open', 'partially_paid')
  AND i.invoice_date <= $2::date
  AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0`+
		stage4F2SQLScopeClause("i", 3, orgIDs), invoiceArgs...)
	want.AROutstanding = invoiceRow[0]
	want.APOutstanding = invoiceRow[1]

	paymentArgs := []any{tenantID, monthStart, nextMonth}
	if orgIDs != nil {
		paymentArgs = append(paymentArgs, orgIDs)
	}
	paymentRow := stage4FQueryRow(t, db, `
SELECT (count(*) FILTER (WHERE p.payment_type = 'receipt'))::int::text,
       round(COALESCE(SUM(CASE WHEN p.payment_type = 'receipt' THEN p.base_amount ELSE 0 END), 0), 4)::text,
       (count(*) FILTER (WHERE p.payment_type = 'payment'))::int::text,
       round(COALESCE(SUM(CASE WHEN p.payment_type = 'payment' THEN p.base_amount ELSE 0 END), 0), 4)::text
FROM erp.finance_payments p
WHERE p.tenant_id = $1
  AND p.payment_date >= $2::date AND p.payment_date < $3::date
  AND p.payment_type IN ('receipt', 'payment')`+stage4F2SQLScopeClause("p", 4, orgIDs), paymentArgs...)
	want.ReceiptCount = stage4FAtoi(t, paymentRow[0], "expected receipt count")
	want.ReceiptsBase = paymentRow[1]
	want.PaymentCount = stage4FAtoi(t, paymentRow[2], "expected payment count")
	want.PaymentsBase = paymentRow[3]
	return want
}

func stage4F2FetchDashboard(t *testing.T, c *client) (map[string]any, time.Time) {
	t.Helper()
	data, headers := stage4EMustDo(t, c, http.MethodGet, "/dashboard/summary", nil, http.StatusOK)
	rawVersion := headers.Get("X-Permission-Version")
	if rawVersion == "" {
		t.Fatal("GET /dashboard/summary missing X-Permission-Version header")
	}
	version, err := strconv.ParseInt(rawVersion, 10, 64)
	if err != nil || version <= 0 {
		t.Fatalf("GET /dashboard/summary X-Permission-Version = %q, want positive integer", rawVersion)
	}
	generatedAt := stage4F2RequiredTime(t, data, "generated_at")
	month := stage4F2RequireNonEmptyString(t, data, "month")
	if month != generatedAt.Format("2006-01") {
		t.Fatalf("dashboard month = %q, want %q from generated_at", month, generatedAt.Format("2006-01"))
	}
	return data, generatedAt
}

func stage4F2Section(t *testing.T, summary map[string]any, key string) map[string]any {
	t.Helper()
	raw, ok := summary[key]
	if !ok {
		t.Fatalf("dashboard summary missing section %s: %v", key, summary)
	}
	if raw == nil {
		return nil
	}
	section, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("dashboard section %s = %v, want object or null", key, raw)
	}
	return section
}

func stage4F2RequireSection(t *testing.T, summary map[string]any, key string) map[string]any {
	t.Helper()
	section := stage4F2Section(t, summary, key)
	if section == nil {
		t.Fatalf("dashboard section %s = null, want object", key)
	}
	return section
}

func stage4F2RequireSectionNil(t *testing.T, summary map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if section := stage4F2Section(t, summary, key); section != nil {
			t.Fatalf("dashboard section %s = %v, want null", key, section)
		}
	}
}

func stage4F2AssertAllDashboardSections(t *testing.T, label string, summary map[string]any, want stage4F2DashExpected) {
	t.Helper()
	sales := stage4F2RequireSection(t, summary, "sales_orders")
	if got := stage4BInt(t, sales, "count"); got != want.SalesCount {
		t.Fatalf("%s sales_orders.count = %d, want %d", label, got, want.SalesCount)
	}
	stage4FRequireDecimalEqual(t, label+" sales_orders.base_total",
		stage4FDecimal(t, sales, "base_total"),
		stage4FParseDecimalString(t, want.SalesTotal, "expected sales total"))

	purchase := stage4F2RequireSection(t, summary, "purchase_orders")
	if got := stage4BInt(t, purchase, "count"); got != want.PurchaseCount {
		t.Fatalf("%s purchase_orders.count = %d, want %d", label, got, want.PurchaseCount)
	}
	stage4FRequireDecimalEqual(t, label+" purchase_orders.base_total",
		stage4FDecimal(t, purchase, "base_total"),
		stage4FParseDecimalString(t, want.PurchaseTotal, "expected purchase total"))

	inventory := stage4F2RequireSection(t, summary, "inventory")
	if got := stage4BInt(t, inventory, "material_count"); got != want.InventoryCount {
		t.Fatalf("%s inventory.material_count = %d, want %d", label, got, want.InventoryCount)
	}
	stage4FRequireDecimalEqual(t, label+" inventory.total_value",
		stage4FDecimal(t, inventory, "total_value"),
		stage4FParseDecimalString(t, want.InventoryValue, "expected inventory value"))

	alerts := stage4F2RequireSection(t, summary, "inventory_alerts")
	if got := stage4BInt(t, alerts, "open_count"); got != want.AlertCount {
		t.Fatalf("%s inventory_alerts.open_count = %d, want %d", label, got, want.AlertCount)
	}

	finance := stage4F2RequireSection(t, summary, "finance")
	stage4F2RequireKeySet(t, finance, "ar_outstanding", "ap_outstanding", "receipt_count", "receipts_base", "payment_count", "payments_base")
	stage4FRequireDecimalEqual(t, label+" finance.ar_outstanding",
		stage4FDecimal(t, finance, "ar_outstanding"),
		stage4FParseDecimalString(t, want.AROutstanding, "expected AR outstanding"))
	stage4FRequireDecimalEqual(t, label+" finance.ap_outstanding",
		stage4FDecimal(t, finance, "ap_outstanding"),
		stage4FParseDecimalString(t, want.APOutstanding, "expected AP outstanding"))
	if got := stage4F2JSONInt(t, finance, "receipt_count"); got != want.ReceiptCount {
		t.Fatalf("%s finance.receipt_count = %d, want %d", label, got, want.ReceiptCount)
	}
	stage4FRequireDecimalEqual(t, label+" finance.receipts_base",
		stage4FDecimal(t, finance, "receipts_base"),
		stage4FParseDecimalString(t, want.ReceiptsBase, "expected receipts base"))
	if got := stage4F2JSONInt(t, finance, "payment_count"); got != want.PaymentCount {
		t.Fatalf("%s finance.payment_count = %d, want %d", label, got, want.PaymentCount)
	}
	stage4FRequireDecimalEqual(t, label+" finance.payments_base",
		stage4FDecimal(t, finance, "payments_base"),
		stage4FParseDecimalString(t, want.PaymentsBase, "expected payments base"))
}

func stage4F2RequireKeySet(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	if len(m) != len(keys) {
		t.Fatalf("key set = %v, want %v", m, keys)
	}
	for _, key := range keys {
		if _, ok := m[key]; !ok {
			t.Fatalf("key %s missing in %v", key, m)
		}
	}
}

// TestStage4F2 exercises saved views, export schedules/runs with the external
// worker process, and the permission/field/scope-aware dashboard summary.
func TestStage4F2(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	db := stage4F2DB(t)
	now := time.Now().UTC()
	today := todayUTC()
	ensureTestYear(t, admin, now.Year())
	stage4D1EnsureGLPeriodOpen(t, admin, now.Year(), int(now.Month()))
	stage4C2EnsurePeriodOpen(t, admin, now.Year(), int(now.Month()))
	stage4B2ADeactivateActiveFlows(t, admin)
	stage4FEnsureEastData(t, admin, today)
	stage4F2CleanupLeftovers(t, admin)

	tenantID := stage4FQueryString(t, db, `SELECT id::text FROM erp.tenants LIMIT 1`)
	orgs := getArray(admin, "/system/orgs", http.StatusOK)
	hq := stage4EFindOrgByCode(orgs, "HQ")
	east := stage4EFindOrgByCode(orgs, "DEPT-EAST")
	south := stage4EFindOrgByCode(orgs, "DEPT-SOUTH")
	if hq == nil || east == nil || south == nil {
		t.Fatal("demo organizations HQ / DEPT-EAST / DEPT-SOUTH not found")
	}
	eastID := text(east, "id")
	adminID := stage4F2AdminID(t, admin)
	customer := stage4FFindMaster(t, admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", "CUS-DEMO-001")
	customerID := text(customer, "id")
	warehouse := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", "WH-SH")
	warehouseID := text(warehouse, "id")

	t.Run("saved_views_crud_sharing_and_validation", func(t *testing.T) {
		const (
			viewerRoleCode   = "stage4f2_viewer_role"
			viewerUsername   = "stage4f2_viewer"
			noReportRoleCode = "stage4f2_noreport_role"
			noReportUsername = "stage4f2_noreport"
			userPassword     = "Demo@123456"
		)
		viewerRoleID := stage4EEnsureRole(t, admin, viewerRoleCode, "Stage 4F2 viewer role")
		viewerID := stage4EEnsureUser(t, admin, viewerUsername, "Stage 4F2 Viewer", eastID, []string{viewerRoleID}, userPassword)
		stage4ESetRolePermissions(t, admin, viewerRoleID, []string{"report.read"})
		noReportRoleID := stage4EEnsureRole(t, admin, noReportRoleCode, "Stage 4F2 no-report role")
		noReportID := stage4EEnsureUser(t, admin, noReportUsername, "Stage 4F2 No Report", eastID, []string{noReportRoleID}, userPassword)
		stage4ESetRolePermissions(t, admin, noReportRoleID, []string{})
		cleanup := func() {
			stage4FCleanupReportingState(t, admin, []string{viewerRoleID, noReportRoleID}, []string{viewerID, noReportID}, nil)
		}
		cleanup()
		t.Cleanup(func() {
			stage4FCleanupReportingState(t, admin, []string{viewerRoleID, noReportRoleID}, []string{viewerID, noReportID}, nil)
			stage4ESetRolePermissions(t, admin, viewerRoleID, []string{})
			stage4ESetRolePermissions(t, admin, noReportRoleID, []string{})
		})
		viewer := newClient(t).login(viewerUsername, userPassword)
		noReport := newClient(t).login(noReportUsername, userPassword)

		monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		customerViewName := "stage4f2-客户视图"

		// Only explicitly supplied params are persisted (no default dates/pages).
		beforeCreate := time.Now().UTC()
		customerView, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-views",
			stage4F2ViewBody(customerViewName, "sales-summary",
				map[string]string{"customer_id": strings.ToUpper(customerID)}, false), nil, http.StatusCreated)
		customerViewID := stage4F2RequireNonEmptyString(t, customerView, "id")
		stage4F2TrackView(t, admin, customerViewID)
		if got := text(customerView, "name"); got != customerViewName {
			t.Fatalf("created view name = %q, want %q", got, customerViewName)
		}
		if got := text(customerView, "report_key"); got != "sales-summary" {
			t.Fatalf("created view report_key = %q, want sales-summary", got)
		}
		if got := text(customerView, "owner_id"); got != adminID {
			t.Fatalf("created view owner_id = %q, want %q", got, adminID)
		}
		stage4F2RequireNonEmptyString(t, customerView, "owner_name")
		if !stage4BBool(t, customerView, "is_owner") || stage4BBool(t, customerView, "is_shared") {
			t.Fatalf("created view owner/shared flags = %v", customerView)
		}
		params := stage4F2ParamsMap(t, customerView, "params")
		if len(params) != 1 || params["customer_id"] != customerID {
			t.Fatalf("created view params = %v, want only normalized customer_id %s", params, customerID)
		}
		createdAt := stage4F2RequiredTime(t, customerView, "created_at")
		updatedAt := stage4F2RequiredTime(t, customerView, "updated_at")
		if _, offset := createdAt.Zone(); offset != 0 {
			t.Fatalf("created view created_at = %s, want UTC", createdAt.Format(time.RFC3339Nano))
		}
		if _, offset := updatedAt.Zone(); offset != 0 {
			t.Fatalf("created view updated_at = %s, want UTC", updatedAt.Format(time.RFC3339Nano))
		}
		if createdAt.Before(beforeCreate.Add(-2 * time.Second)) {
			t.Fatalf("created view created_at = %s, before request time %s", createdAt, beforeCreate)
		}

		// Full sales-summary view (explicit start/end pair).
		fullView, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-views",
			stage4F2ViewBody("我的销售视图", "sales-summary", map[string]string{
				"customer_id": customerID, "start_date": monthStart, "end_date": today,
			}, false), nil, http.StatusCreated)
		fullViewID := stage4F2RequireNonEmptyString(t, fullView, "id")
		stage4F2TrackView(t, admin, fullViewID)
		fullParams := stage4F2ParamsMap(t, fullView, "params")
		if len(fullParams) != 3 || fullParams["customer_id"] != customerID ||
			fullParams["start_date"] != monthStart || fullParams["end_date"] != today {
			t.Fatalf("full view params = %v", fullParams)
		}

		// Params omitted -> {} (non-nil object).
		emptyView, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-views",
			map[string]any{"name": "stage4f2-空参数视图", "report_key": "inventory-balance"}, nil, http.StatusCreated)
		emptyViewID := stage4F2RequireNonEmptyString(t, emptyView, "id")
		stage4F2TrackView(t, admin, emptyViewID)
		if got := stage4F2ParamsMap(t, emptyView, "params"); len(got) != 0 {
			t.Fatalf("empty view params = %v, want {}", got)
		}

		// Duplicate owner+report+name conflict.
		stage4EExpectError(t, admin, http.MethodPost, "/report-views",
			stage4F2ViewBody("我的销售视图", "sales-summary", nil, false), http.StatusConflict, "CONFLICT")

		// Validation matrix (400 + field detail).
		validationCases := []struct {
			name    string
			body    map[string]any
			mention string
		}{
			{"unknown report_key", stage4F2ViewBody("stage4f2-bad", "not-a-report", nil, false), "report_key"},
			{"empty name", stage4F2ViewBody("   ", "sales-summary", nil, false), "name"},
			{"long name", stage4F2ViewBody(strings.Repeat("名", 101), "sales-summary", nil, false), "name"},
			{"page param", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"page": "1"}, false), "page"},
			{"page_size param", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"page_size": "20"}, false), "page_size"},
			{"unknown param", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"unknown_param": "x"}, false), "unknown_param"},
			{"invalid uuid", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"customer_id": "not-a-uuid"}, false), "customer_id"},
			{"invalid date", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"start_date": "2026-13-40"}, false), "start_date"},
			{"invalid enum", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"doc_type": "bogus"}, false), "doc_type"},
			{"long keyword", stage4F2ViewBody("stage4f2-bad", "sales-detail", map[string]string{"keyword": strings.Repeat("k", 101)}, false), "keyword"},
			{"summary single start_date", stage4F2ViewBody("stage4f2-bad", "sales-summary", map[string]string{"start_date": monthStart}, false), "start_date"},
			{"summary single end_date", stage4F2ViewBody("stage4f2-bad", "sales-summary", map[string]string{"end_date": today}, false), "end_date"},
			{"non-string param", stage4F2ViewBody("stage4f2-bad", "sales-summary", map[string]any{"customer_id": 123}, false), "invalid request body"},
		}
		for _, tc := range validationCases {
			stage4EExpectErrorMention(t, admin, http.MethodPost, "/report-views", tc.body, http.StatusBadRequest, "BAD_REQUEST", tc.mention)
		}

		// List filter and unknown report_key -> empty list.
		listed := stage4F2ListViews(t, admin, "sales-summary")
		if findItem(listed, "id", customerViewID) == nil || findItem(listed, "id", fullViewID) == nil {
			t.Fatalf("admin sales-summary views missing created views: %v", listed)
		}
		if findItem(listed, "id", emptyViewID) != nil {
			t.Fatalf("inventory-balance view leaked into sales-summary filter: %v", listed)
		}
		if unknown := stage4F2ListViews(t, admin, "unknown-report"); len(unknown) != 0 {
			t.Fatalf("unknown report_key views = %v, want empty", unknown)
		}

		// Update: rename, params, is_shared=true; created_at preserved.
		beforeUpdate := time.Now().UTC()
		updatedName := "stage4f2-客户视图-更新"
		updatedView, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-views/"+customerViewID,
			stage4F2ViewBody(updatedName, "sales-summary", map[string]string{
				"customer_id": customerID, "start_date": monthStart, "end_date": today,
			}, true), nil, http.StatusOK)
		if text(updatedView, "name") != updatedName || !stage4BBool(t, updatedView, "is_shared") || !stage4BBool(t, updatedView, "is_owner") {
			t.Fatalf("updated view = %v", updatedView)
		}
		updatedParams := stage4F2ParamsMap(t, updatedView, "params")
		if len(updatedParams) != 3 || updatedParams["customer_id"] != customerID {
			t.Fatalf("updated view params = %v", updatedParams)
		}
		updatedCreatedAt := stage4F2RequiredTime(t, updatedView, "created_at")
		if !updatedCreatedAt.Equal(createdAt) {
			t.Fatalf("updated view created_at = %s, want %s", updatedCreatedAt, createdAt)
		}
		updatedAt = stage4F2RequiredTime(t, updatedView, "updated_at")
		if _, offset := updatedAt.Zone(); offset != 0 {
			t.Fatalf("updated view updated_at = %s, want UTC", updatedAt.Format(time.RFC3339Nano))
		}
		if updatedAt.Before(beforeUpdate.Add(-2 * time.Second)) {
			t.Fatalf("updated view updated_at = %s, before update request %s", updatedAt, beforeUpdate)
		}

		// Duplicate name conflict on update.
		stage4EExpectError(t, admin, http.MethodPut, "/report-views/"+fullViewID,
			stage4F2ViewBody(updatedName, "sales-summary", nil, false), http.StatusConflict, "CONFLICT")
		// Unknown/invalid IDs.
		unknownUUID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		stage4EExpectError(t, admin, http.MethodPut, "/report-views/"+unknownUUID,
			stage4F2ViewBody("stage4f2-不存在", "sales-summary", nil, false), http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodPut, "/report-views/not-a-uuid",
			stage4F2ViewBody("stage4f2-非法", "sales-summary", nil, false), http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodDelete, "/report-views/"+unknownUUID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodDelete, "/report-views/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")

		// Audit for create/update (sanitized definition, no data rows).
		createAudit, createAfter := stage4F2FindAuditWhere(t, admin, "report.view.create", customerViewID, nil)
		if text(createAudit, "resource_type") != "report_view" {
			t.Fatalf("view create audit resource_type = %q", text(createAudit, "resource_type"))
		}
		stage4FRequireKeySet(t, createAfter, "id", "name", "report_key", "params", "is_shared")
		if createAfter["id"] != customerViewID || createAfter["name"] != customerViewName ||
			createAfter["report_key"] != "sales-summary" || createAfter["is_shared"] != false {
			t.Fatalf("view create audit after = %v", createAfter)
		}
		stage4F2RequireNoRowData(t, createAfter, "customer_name", text(customer, "name"))
		updateAudit, updateAfter := stage4F2FindAuditWhere(t, admin, "report.view.update", customerViewID, nil)
		if text(updateAudit, "resource_type") != "report_view" {
			t.Fatalf("view update audit resource_type = %q", text(updateAudit, "resource_type"))
		}
		stage4FRequireKeySet(t, updateAfter, "id", "name", "report_key", "params", "is_shared")
		if updateAfter["name"] != updatedName || updateAfter["is_shared"] != true {
			t.Fatalf("view update audit after = %v", updateAfter)
		}
		stage4F2RequireNoRowData(t, updateAfter, "customer_name", text(customer, "name"))

		// Shared view visible (read-only) to another report.read user.
		viewerViews := stage4F2ListViews(t, viewer, "sales-summary")
		sharedForViewer := findItem(viewerViews, "id", customerViewID)
		if sharedForViewer == nil {
			t.Fatalf("viewer cannot see admin shared view: %v", viewerViews)
		}
		if sharedForViewer["is_owner"] != false || sharedForViewer["is_shared"] != true {
			t.Fatalf("shared view flags for viewer = %v", sharedForViewer)
		}
		stage4F2RequireNonEmptyString(t, sharedForViewer, "owner_name")
		if findItem(viewerViews, "id", fullViewID) != nil {
			t.Fatalf("viewer sees admin private view: %v", viewerViews)
		}
		viewerEditBody := stage4F2ViewBody("stage4f2-越权修改", "sales-summary", nil, false)
		stage4EExpectError(t, viewer, http.MethodPut, "/report-views/"+customerViewID, viewerEditBody, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, viewer, http.MethodDelete, "/report-views/"+customerViewID, nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, viewer, http.MethodPut, "/report-views/"+fullViewID, viewerEditBody, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, viewer, http.MethodDelete, "/report-views/"+fullViewID, nil, http.StatusNotFound, "NOT_FOUND")

		// report.read-only user can create and own a private view.
		viewerView, _ := stage4F2WithHeaders(t, viewer, http.MethodPost, "/report-views",
			stage4F2ViewBody("stage4f2-查看者视图", "sales-summary", map[string]string{"customer_id": customerID}, false),
			nil, http.StatusCreated)
		viewerViewID := stage4F2RequireNonEmptyString(t, viewerView, "id")
		stage4F2TrackView(t, admin, viewerViewID)
		if got := text(viewerView, "owner_id"); got != viewerID {
			t.Fatalf("viewer view owner_id = %q, want %q", got, viewerID)
		}
		if !stage4BBool(t, viewerView, "is_owner") || stage4BBool(t, viewerView, "is_shared") {
			t.Fatalf("viewer view flags = %v", viewerView)
		}
		stage4F2RequireNonEmptyString(t, viewerView, "owner_name")
		viewerViewList := stage4F2ListViews(t, viewer, "sales-summary")
		if findItem(viewerViewList, "id", viewerViewID) == nil || findItem(viewerViewList, "id", customerViewID) == nil {
			t.Fatalf("viewer list missing own/shared views: %v", viewerViewList)
		}
		if findItem(viewerViewList, "id", fullViewID) != nil {
			t.Fatalf("viewer list leaked admin private view: %v", viewerViewList)
		}

		// No report.read -> 403.
		stage4EExpectError(t, noReport, http.MethodGet, "/report-views", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, noReport, http.MethodPost, "/report-views",
			stage4F2ViewBody("stage4f2-无权", "sales-summary", nil, false), http.StatusForbidden, "FORBIDDEN")

		// Superadmin sees and manages other users' views.
		adminAll := stage4F2ListViews(t, admin, "sales-summary")
		viewerViewForAdmin := findItem(adminAll, "id", viewerViewID)
		if viewerViewForAdmin == nil {
			t.Fatalf("superadmin list missing viewer view: %v", adminAll)
		}
		if viewerViewForAdmin["is_owner"] != false || text(viewerViewForAdmin, "owner_id") != viewerID {
			t.Fatalf("viewer view seen by superadmin = %v", viewerViewForAdmin)
		}
		adminUpdatedViewer := "stage4f2-查看者视图-共享"
		viewerUpdated, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-views/"+viewerViewID,
			stage4F2ViewBody(adminUpdatedViewer, "sales-summary", map[string]string{"customer_id": customerID}, true), nil, http.StatusOK)
		if text(viewerUpdated, "name") != adminUpdatedViewer || !stage4BBool(t, viewerUpdated, "is_shared") {
			t.Fatalf("superadmin update viewer view = %v", viewerUpdated)
		}
		if text(viewerUpdated, "owner_id") != viewerID || viewerUpdated["is_owner"] != false {
			t.Fatalf("superadmin update changed owner/is_owner: %v", viewerUpdated)
		}
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-views/"+viewerViewID, nil, nil, http.StatusOK)
		if findItem(stage4F2ListViews(t, admin, "sales-summary"), "id", viewerViewID) != nil {
			t.Fatal("viewer view still listed after superadmin delete")
		}
		if findItem(stage4F2ListViews(t, viewer, "sales-summary"), "id", viewerViewID) != nil {
			t.Fatal("viewer still sees deleted own view")
		}

		// Clean remaining views and verify delete audit.
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-views/"+customerViewID, nil, nil, http.StatusOK)
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-views/"+fullViewID, nil, nil, http.StatusOK)
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-views/"+emptyViewID, nil, nil, http.StatusOK)
		if remaining := stage4F2ListViews(t, admin, ""); len(remaining) != 0 {
			t.Fatalf("views remaining after cleanup = %v", remaining)
		}
		deleteAudit, deleteAfter := stage4F2FindAuditWhere(t, admin, "report.view.delete", customerViewID, nil)
		if text(deleteAudit, "resource_type") != "report_view" {
			t.Fatalf("view delete audit resource_type = %q", text(deleteAudit, "resource_type"))
		}
		stage4F2RequireNoRowData(t, deleteAfter)
		if deleteAfter["id"] != customerViewID {
			t.Fatalf("view delete audit after = %v", deleteAfter)
		}
	})

	t.Run("schedules_crud_validation_and_owner_isolation", func(t *testing.T) {
		const userPassword = "Demo@123456"
		makeRoleUser := func(suffix, displayName string, perms []string) (string, string, *client) {
			roleCode := "stage4f2_" + suffix + "_role"
			username := "stage4f2_" + suffix
			roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F2 "+suffix+" role")
			userID := stage4EEnsureUser(t, admin, username, displayName, eastID, []string{roleID}, userPassword)
			stage4ESetRolePermissions(t, admin, roleID, perms)
			cleanup := func() {
				stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
			}
			cleanup()
			t.Cleanup(func() {
				stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
				stage4ESetRolePermissions(t, admin, roleID, []string{})
			})
			return roleID, userID, newClient(t).login(username, userPassword)
		}
		_, ownerID, owner := makeRoleUser("owner", "Stage 4F2 Owner", []string{"report.read", "report.export"})
		readerRoleID, _, reader := makeRoleUser("reader", "Stage 4F2 Reader", []string{"report.read", "report.export"})
		_, _, noReport := makeRoleUser("sched_noreport", "Stage 4F2 Schedule No Report", []string{})

		isoWeekday := int(now.Weekday())
		if isoWeekday == 0 {
			isoWeekday = 7
		}
		createHour := (now.Hour() + 2) % 24
		createMinute := now.Minute()

		// Create daily schedule and verify next_run_at.
		beforeCreate := time.Now().UTC()
		dailyBody := stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
			"name":       "stage4f2-每日库存流水",
			"report_key": "inventory-transactions",
			"params":     map[string]string{"warehouse_id": warehouseID},
			"format":     "csv",
			"frequency":  "daily",
			"hour":       createHour,
			"minute":     createMinute,
			"enabled":    true,
		})
		daily, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules", dailyBody, nil, http.StatusCreated)
		afterCreate := time.Now().UTC()
		dailyID := stage4F2RequireNonEmptyString(t, daily, "id")
		stage4F2TrackSchedule(t, admin, dailyID)
		if text(daily, "name") != "stage4f2-每日库存流水" || text(daily, "report_key") != "inventory-transactions" ||
			text(daily, "format") != "csv" || text(daily, "frequency") != "daily" ||
			text(daily, "owner_id") != adminID || !stage4BBool(t, daily, "enabled") {
			t.Fatalf("daily schedule = %v", daily)
		}
		stage4F2RequireNonEmptyString(t, daily, "owner_name")
		if got := stage4F2JSONInt(t, daily, "hour"); got != createHour {
			t.Fatalf("daily hour = %d, want %d", got, createHour)
		}
		if got := stage4F2JSONInt(t, daily, "minute"); got != createMinute {
			t.Fatalf("daily minute = %d, want %d", got, createMinute)
		}
		if got := stage4F2OptionalInt(t, daily, "day_of_week"); got != nil {
			t.Fatalf("daily day_of_week = %v, want null", *got)
		}
		if got := stage4F2OptionalInt(t, daily, "day_of_month"); got != nil {
			t.Fatalf("daily day_of_month = %v, want null", *got)
		}
		params := stage4F2ParamsMap(t, daily, "params")
		if len(params) != 1 || params["warehouse_id"] != warehouseID {
			t.Fatalf("daily params = %v, want warehouse_id %s", params, warehouseID)
		}
		stage4F2AssertNextRun(t, "daily", daily, "daily", createHour, createMinute, nil, nil, beforeCreate, afterCreate)
		stage4F2RequireFarFutureNextRun(t, "daily schedule", daily, 30*time.Minute)
		stage4F2RequireNilFields(t, daily, "last_run_at")

		createAudit, createAfter := stage4F2FindAuditWhere(t, admin, "report.schedule.create", dailyID, nil)
		if text(createAudit, "resource_type") != "report_schedule" {
			t.Fatalf("schedule create audit resource_type = %q", text(createAudit, "resource_type"))
		}
		stage4FRequireKeySet(t, createAfter,
			"id", "name", "report_key", "params", "format", "frequency",
			"hour", "minute", "day_of_week", "day_of_month", "enabled", "next_run_at")
		if createAfter["name"] != "stage4f2-每日库存流水" || createAfter["format"] != "csv" || createAfter["frequency"] != "daily" {
			t.Fatalf("schedule create audit after = %v", createAfter)
		}

		// Duplicate name conflict.
		stage4EExpectError(t, admin, http.MethodPost, "/report-schedules",
			dailyBody, http.StatusConflict, "CONFLICT")

		// Validation matrix.
		weeklyBase := stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
			"name": "stage4f2-校验", "frequency": "weekly", "day_of_week": 1,
		})
		monthlyBase := stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
			"name": "stage4f2-校验", "frequency": "monthly", "day_of_month": 1,
		})
		validationCases := []struct {
			name    string
			body    map[string]any
			mention string
		}{
			{"empty name", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": " "}), "name"},
			{"long name", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": strings.Repeat("名", 101)}), "name"},
			{"unknown report", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"report_key": "nope"}), "report_key"},
			{"unknown param", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"params": map[string]string{"unknown_param": "x"}}), "unknown_param"},
			{"page param", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"params": map[string]string{"page": "1"}}), "page"},
			{"invalid param value", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"params": map[string]string{"warehouse_id": "bad"}}), "warehouse_id"},
			{"invalid param date", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"params": map[string]string{"start_date": "2026-13-40"}}), "start_date"},
			{"format pdf", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"format": "pdf"}), "format"},
			{"format empty", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"format": ""}), "format"},
			{"frequency hourly", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"frequency": "hourly"}), "frequency"},
			{"hour missing", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"hour": nil}), "hour"},
			{"hour 24", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"hour": 24}), "hour"},
			{"hour -1", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"hour": -1}), "hour"},
			{"minute missing", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"minute": nil}), "minute"},
			{"minute 60", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"minute": 60}), "minute"},
			{"minute -1", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"minute": -1}), "minute"},
			{"weekly missing day", stage4F2WithOverrides(weeklyBase, map[string]any{"day_of_week": nil}), "day_of_week"},
			{"weekly day 0", stage4F2WithOverrides(weeklyBase, map[string]any{"day_of_week": 0}), "day_of_week"},
			{"weekly day 8", stage4F2WithOverrides(weeklyBase, map[string]any{"day_of_week": 8}), "day_of_week"},
			{"weekly with month day", stage4F2WithOverrides(weeklyBase, map[string]any{"day_of_month": 5}), "day_of_month"},
			{"monthly missing day", stage4F2WithOverrides(monthlyBase, map[string]any{"day_of_month": nil}), "day_of_month"},
			{"monthly day 0", stage4F2WithOverrides(monthlyBase, map[string]any{"day_of_month": 0}), "day_of_month"},
			{"monthly day 29", stage4F2WithOverrides(monthlyBase, map[string]any{"day_of_month": 29}), "day_of_month"},
			{"monthly with week day", stage4F2WithOverrides(monthlyBase, map[string]any{"day_of_week": 1}), "day_of_week"},
			{"daily with week day", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"day_of_week": 1}), "day_of_week"},
			{"daily with month day", stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"day_of_month": 1}), "day_of_month"},
		}
		for _, tc := range validationCases {
			stage4EExpectErrorMention(t, admin, http.MethodPost, "/report-schedules", tc.body, http.StatusBadRequest, "BAD_REQUEST", tc.mention)
		}

		// Disabled schedule -> next_run_at null.
		disabled, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
				"name": "stage4f2-禁用方案", "format": "xlsx", "enabled": false,
			}), nil, http.StatusCreated)
		disabledID := stage4F2RequireNonEmptyString(t, disabled, "id")
		stage4F2TrackSchedule(t, admin, disabledID)
		if stage4BBool(t, disabled, "enabled") || text(disabled, "format") != "xlsx" {
			t.Fatalf("disabled schedule = %v", disabled)
		}
		stage4F2RequireNilFields(t, disabled, "next_run_at", "last_run_at")

		// Weekly/monthly creation with normalized format and NextRun semantics.
		weeklyDow := (isoWeekday % 7) + 1
		weeklyHour := (now.Hour() + 5) % 24
		weeklyMinute := (now.Minute() + 11) % 60
		beforeWeekly := time.Now().UTC()
		weekly, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
				"name": "stage4f2-每周方案", "format": " XLSX ", "frequency": "weekly",
				"day_of_week": weeklyDow, "hour": weeklyHour, "minute": weeklyMinute,
			}), nil, http.StatusCreated)
		afterWeekly := time.Now().UTC()
		weeklyID := stage4F2RequireNonEmptyString(t, weekly, "id")
		stage4F2TrackSchedule(t, admin, weeklyID)
		if text(weekly, "format") != "xlsx" || text(weekly, "frequency") != "weekly" {
			t.Fatalf("weekly schedule = %v", weekly)
		}
		if got := stage4F2OptionalInt(t, weekly, "day_of_week"); got == nil || *got != weeklyDow {
			t.Fatalf("weekly day_of_week = %v, want %d", got, weeklyDow)
		}
		if got := stage4F2OptionalInt(t, weekly, "day_of_month"); got != nil {
			t.Fatalf("weekly day_of_month = %v, want null", *got)
		}
		stage4F2AssertNextRun(t, "weekly", weekly, "weekly", weeklyHour, weeklyMinute,
			stage4F2IntPtr(weeklyDow), nil, beforeWeekly, afterWeekly)

		monthlyDay := 28
		monthlyHour := (now.Hour() + 3) % 24
		monthlyMinute := (now.Minute() + 17) % 60
		beforeMonthly := time.Now().UTC()
		monthly, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
				"name": "stage4f2-每月方案", "frequency": "monthly",
				"day_of_month": monthlyDay, "hour": monthlyHour, "minute": monthlyMinute,
			}), nil, http.StatusCreated)
		afterMonthly := time.Now().UTC()
		monthlyID := stage4F2RequireNonEmptyString(t, monthly, "id")
		stage4F2TrackSchedule(t, admin, monthlyID)
		if text(monthly, "frequency") != "monthly" {
			t.Fatalf("monthly schedule = %v", monthly)
		}
		if got := stage4F2OptionalInt(t, monthly, "day_of_week"); got != nil {
			t.Fatalf("monthly day_of_week = %v, want null", *got)
		}
		stage4F2AssertNextRun(t, "monthly", monthly, "monthly", monthlyHour, monthlyMinute,
			nil, stage4F2IntPtr(monthlyDay), beforeMonthly, afterMonthly)

		// List contains all admin schedules.
		adminList := stage4F2ListSchedules(t, admin)
		for _, id := range []string{dailyID, disabledID, weeklyID, monthlyID} {
			if findItem(adminList, "id", id) == nil {
				t.Fatalf("admin schedule list missing %s", id)
			}
		}

		// PUT update: rename/params/format/frequency, recalculated next_run_at.
		dailySnapshot, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+dailyID, nil, http.StatusOK)
		updateName := "stage4f2-每日库存流水-更新"
		updatedWeekHour := (now.Hour() + 2) % 24
		updatedWeekMinute := (now.Minute() + 7) % 60
		beforeUpdate := time.Now().UTC()
		updated, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-schedules/"+dailyID,
			stage4F2WithOverrides(stage4F2ScheduleBodyFromResponse(t, dailySnapshot), map[string]any{
				"name":         updateName,
				"params":       map[string]string{"warehouse_id": warehouseID, "direction": "in"},
				"format":       "xlsx",
				"frequency":    "weekly",
				"day_of_week":  weeklyDow,
				"day_of_month": nil,
				"hour":         updatedWeekHour,
				"minute":       updatedWeekMinute,
				"enabled":      true,
			}), nil, http.StatusOK)
		afterUpdate := time.Now().UTC()
		if text(updated, "name") != updateName || text(updated, "format") != "xlsx" ||
			text(updated, "frequency") != "weekly" || !stage4BBool(t, updated, "enabled") {
			t.Fatalf("updated schedule = %v", updated)
		}
		if got := stage4F2OptionalInt(t, updated, "day_of_week"); got == nil || *got != weeklyDow {
			t.Fatalf("updated day_of_week = %v, want %d", got, weeklyDow)
		}
		if got := stage4F2OptionalInt(t, updated, "day_of_month"); got != nil {
			t.Fatalf("updated day_of_month = %v, want null", *got)
		}
		updatedParams := stage4F2ParamsMap(t, updated, "params")
		if len(updatedParams) != 2 || updatedParams["warehouse_id"] != warehouseID || updatedParams["direction"] != "in" {
			t.Fatalf("updated params = %v", updatedParams)
		}
		stage4F2AssertNextRun(t, "updated weekly", updated, "weekly", updatedWeekHour, updatedWeekMinute,
			stage4F2IntPtr(weeklyDow), nil, beforeUpdate, afterUpdate)
		_, updateAfter := stage4F2FindAuditWhere(t, admin, "report.schedule.update", dailyID, func(after map[string]any) bool {
			return after["name"] == updateName && after["frequency"] == "weekly"
		})
		stage4FRequireKeySet(t, updateAfter,
			"id", "name", "report_key", "params", "format", "frequency",
			"hour", "minute", "day_of_week", "day_of_month", "enabled", "next_run_at")
		if updateAfter["format"] != "xlsx" || updateAfter["next_run_at"] == nil {
			t.Fatalf("schedule update audit after = %v", updateAfter)
		}

		// Duplicate name conflict on PUT + update disable/enable.
		conflictSchedule, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": "stage4f2-冲突方案"}),
			nil, http.StatusCreated)
		conflictID := stage4F2RequireNonEmptyString(t, conflictSchedule, "id")
		stage4F2TrackSchedule(t, admin, conflictID)
		stage4F2RequireFarFutureNextRun(t, "conflict schedule", conflictSchedule, 30*time.Minute)
		stage4EExpectError(t, admin, http.MethodPut, "/report-schedules/"+conflictID,
			stage4F2WithOverrides(stage4F2ScheduleBodyFromResponse(t, conflictSchedule), map[string]any{"name": updateName}),
			http.StatusConflict, "CONFLICT")

		snapshot, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+dailyID, nil, http.StatusOK)
		disabledUpdated, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-schedules/"+dailyID,
			stage4F2WithOverrides(stage4F2ScheduleBodyFromResponse(t, snapshot), map[string]any{"enabled": false}),
			nil, http.StatusOK)
		if stage4BBool(t, disabledUpdated, "enabled") {
			t.Fatalf("disabled schedule after PUT = %v", disabledUpdated)
		}
		stage4F2RequireNilFields(t, disabledUpdated, "next_run_at", "last_run_at")
		beforeReenable := time.Now().UTC()
		reenabled, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-schedules/"+dailyID,
			stage4F2WithOverrides(stage4F2ScheduleBodyFromResponse(t, disabledUpdated), map[string]any{"enabled": true}),
			nil, http.StatusOK)
		afterReenable := time.Now().UTC()
		if !stage4BBool(t, reenabled, "enabled") {
			t.Fatalf("reenabled schedule = %v", reenabled)
		}
		stage4F2AssertNextRun(t, "reenabled weekly", reenabled, "weekly", updatedWeekHour, updatedWeekMinute,
			stage4F2IntPtr(weeklyDow), nil, beforeReenable, afterReenable)

		// Unknown/invalid IDs on GET/PUT/DELETE.
		unknownUUID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+unknownUUID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/report-schedules/"+unknownUUID, dailyBody, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodPut, "/report-schedules/not-a-uuid", dailyBody, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodDelete, "/report-schedules/"+unknownUUID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodDelete, "/report-schedules/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPost, "/report-schedules/"+unknownUUID+"/run-now", nil, http.StatusNotFound, "NOT_FOUND")

		// Runs pagination validation.
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+dailyID+"/runs?page=0", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+dailyID+"/runs?page_size=0", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+dailyID+"/runs?page_size=201", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+dailyID+"/runs?page=abc", nil, http.StatusBadRequest, "BAD_REQUEST")

		// Owner isolation: another report.read+report.export user only sees own schedules.
		ownerSchedule, _ := stage4F2WithHeaders(t, owner, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": "stage4f2-所有者方案"}),
			nil, http.StatusCreated)
		ownerScheduleID := stage4F2RequireNonEmptyString(t, ownerSchedule, "id")
		stage4F2TrackSchedule(t, admin, ownerScheduleID)
		stage4F2RequireFarFutureNextRun(t, "owner schedule", ownerSchedule, 30*time.Minute)
		if text(ownerSchedule, "owner_id") != ownerID {
			t.Fatalf("owner schedule owner_id = %q, want %q", text(ownerSchedule, "owner_id"), ownerID)
		}
		ownerList := stage4F2ListSchedules(t, owner)
		if findItem(ownerList, "id", ownerScheduleID) == nil {
			t.Fatalf("owner list missing own schedule: %v", ownerList)
		}
		if findItem(ownerList, "id", dailyID) != nil || findItem(ownerList, "id", weeklyID) != nil {
			t.Fatalf("owner list leaked admin schedules: %v", ownerList)
		}
		ownerUpdateBody := stage4F2ScheduleBodyFromResponse(t, ownerSchedule)
		stage4EExpectError(t, owner, http.MethodGet, "/report-schedules/"+dailyID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, owner, http.MethodPut, "/report-schedules/"+dailyID, ownerUpdateBody, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, owner, http.MethodDelete, "/report-schedules/"+dailyID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, owner, http.MethodPost, "/report-schedules/"+dailyID+"/run-now", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, owner, http.MethodGet, "/report-schedules/"+dailyID+"/runs", nil, http.StatusNotFound, "NOT_FOUND")

		// Superadmin can read the other user's schedule and runs.
		adminSeesOwner, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+ownerScheduleID, nil, http.StatusOK)
		if text(adminSeesOwner, "owner_id") != ownerID {
			t.Fatalf("superadmin view of owner schedule = %v", adminSeesOwner)
		}
		stage4F2RequireNonEmptyString(t, adminSeesOwner, "owner_name")
		ownerRuns, ownerRunsTotal := stage4F2ListRuns(t, admin, ownerScheduleID, 1, 20)
		if len(ownerRuns) != 0 || ownerRunsTotal != 0 {
			t.Fatalf("new owner schedule runs = %v total=%d, want empty", ownerRuns, ownerRunsTotal)
		}

		// report.read-only user can GET own schedule/runs but not mutate/run/download.
		readerSchedule, _ := stage4F2WithHeaders(t, reader, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": "stage4f2-只读用户方案"}),
			nil, http.StatusCreated)
		readerScheduleID := stage4F2RequireNonEmptyString(t, readerSchedule, "id")
		stage4F2TrackSchedule(t, admin, readerScheduleID)
		stage4F2RequireFarFutureNextRun(t, "reader schedule", readerSchedule, 30*time.Minute)
		readerRunResponse, _ := stage4F2WithHeaders(t, reader, http.MethodPost, "/report-schedules/"+readerScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		readerRunID := stage4F2RequireNonEmptyString(t, readerRunResponse, "id")
		finishedReaderRun := stage4F2WaitRun(t, admin, readerScheduleID, readerRunID, 10*time.Second)
		if text(finishedReaderRun, "status") != "succeeded" {
			t.Fatalf("reader schedule run status = %q, want succeeded (%v)", text(finishedReaderRun, "status"), finishedReaderRun)
		}
		readerSnapshot, _ := stage4EMustDo(t, reader, http.MethodGet, "/report-schedules/"+readerScheduleID, nil, http.StatusOK)
		stage4ESetRolePermissions(t, admin, readerRoleID, []string{"report.read"})
		if findItem(stage4F2ListSchedules(t, reader), "id", readerScheduleID) == nil {
			t.Fatal("reader list missing own schedule after permission downgrade")
		}
		readerDetail, _ := stage4EMustDo(t, reader, http.MethodGet, "/report-schedules/"+readerScheduleID, nil, http.StatusOK)
		if text(readerDetail, "id") != readerScheduleID {
			t.Fatalf("reader schedule detail = %v", readerDetail)
		}
		readerRuns, readerRunsTotal := stage4F2ListRuns(t, reader, readerScheduleID, 1, 20)
		if readerRunsTotal != 1 || findItem(readerRuns, "id", readerRunID) == nil {
			t.Fatalf("reader runs = %v total=%d, want own succeeded run", readerRuns, readerRunsTotal)
		}
		stage4EExpectError(t, reader, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": "stage4f2-只读禁止创建"}),
			http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, reader, http.MethodPut, "/report-schedules/"+readerScheduleID, readerSnapshot, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, reader, http.MethodDelete, "/report-schedules/"+readerScheduleID, nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, reader, http.MethodPost, "/report-schedules/"+readerScheduleID+"/run-now", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, reader, http.MethodGet, "/report-runs/"+readerRunID+"/download", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, owner, http.MethodGet, "/report-runs/"+readerRunID+"/download", nil, http.StatusNotFound, "NOT_FOUND")

		// No report.read -> 403.
		stage4EExpectError(t, noReport, http.MethodGet, "/report-schedules", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, noReport, http.MethodPost, "/report-schedules", dailyBody, http.StatusForbidden, "FORBIDDEN")

		// Idempotency: POST /report-schedules replay.
		idemName := "stage4f2-幂等方案"
		idemBody := stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{"name": idemName})
		idemKey := stage4BUnique("stage4f2-schedule-idem")
		firstIdem, firstHeaders := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules", idemBody,
			http.Header{"Idempotency-Key": []string{idemKey}}, http.StatusCreated)
		idemScheduleID := stage4F2RequireNonEmptyString(t, firstIdem, "id")
		stage4F2TrackSchedule(t, admin, idemScheduleID)
		stage4F2RequireFarFutureNextRun(t, "idempotent schedule", firstIdem, 30*time.Minute)
		if got := firstHeaders.Get("Idempotency-Replayed"); got != "" {
			t.Fatalf("first idempotent schedule response Idempotency-Replayed = %q, want empty", got)
		}
		replayed, replayHeaders := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules", idemBody,
			http.Header{"Idempotency-Key": []string{idemKey}}, http.StatusCreated)
		if got := replayHeaders.Get("Idempotency-Replayed"); got != "true" {
			t.Fatalf("replayed schedule Idempotency-Replayed = %q, want true", got)
		}
		if text(replayed, "id") != idemScheduleID {
			t.Fatalf("replayed schedule id = %q, want %q", text(replayed, "id"), idemScheduleID)
		}
		namedAfterReplay := 0
		for _, item := range stage4F2ListSchedules(t, admin) {
			if text(item, "name") == idemName {
				namedAfterReplay++
			}
		}
		if namedAfterReplay != 1 {
			t.Fatalf("schedules named %q after idempotent replay = %d, want 1", idemName, namedAfterReplay)
		}

		// Idempotency: run-now replay returns the same run id and creates no extra run.
		runNowKey := stage4BUnique("stage4f2-runnow-idem")
		runFirst, runFirstHeaders := stage4F2WithHeaders(t, admin, http.MethodPost,
			"/report-schedules/"+idemScheduleID+"/run-now", nil,
			http.Header{"Idempotency-Key": []string{runNowKey}}, http.StatusAccepted)
		runID := stage4F2RequireNonEmptyString(t, runFirst, "id")
		if got := runFirstHeaders.Get("Idempotency-Replayed"); got != "" {
			t.Fatalf("first idempotent run-now Idempotency-Replayed = %q, want empty", got)
		}
		runReplay, runReplayHeaders := stage4F2WithHeaders(t, admin, http.MethodPost,
			"/report-schedules/"+idemScheduleID+"/run-now", nil,
			http.Header{"Idempotency-Key": []string{runNowKey}}, http.StatusAccepted)
		if got := runReplayHeaders.Get("Idempotency-Replayed"); got != "true" {
			t.Fatalf("replayed run-now Idempotency-Replayed = %q, want true", got)
		}
		if text(runReplay, "id") != runID {
			t.Fatalf("replayed run-now id = %q, want %q", text(runReplay, "id"), runID)
		}
		runs, runsTotal := stage4F2ListRuns(t, admin, idemScheduleID, 1, 100)
		if runsTotal != 1 || len(runs) != 1 || text(runs[0], "id") != runID {
			t.Fatalf("runs after idempotent run-now replay = %v total=%d, want single run %s", runs, runsTotal, runID)
		}

		// Delete lifecycle + audit.
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-schedules/"+conflictID, nil, nil, http.StatusOK)
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+conflictID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+conflictID+"/runs", nil, http.StatusNotFound, "NOT_FOUND")
		deleteAudit, deleteAfter := stage4F2FindAuditWhere(t, admin, "report.schedule.delete", conflictID, nil)
		if text(deleteAudit, "resource_type") != "report_schedule" {
			t.Fatalf("schedule delete audit resource_type = %q", text(deleteAudit, "resource_type"))
		}
		if deleteAfter["id"] != conflictID {
			t.Fatalf("schedule delete audit after = %v", deleteAfter)
		}

		// Superadmin deleting another user's schedule succeeds.
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-schedules/"+ownerScheduleID, nil, nil, http.StatusOK)
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+ownerScheduleID, nil, http.StatusNotFound, "NOT_FOUND")
	})

	t.Run("scheduled_and_manual_export_worker_execution", func(t *testing.T) {
		const userPassword = "Demo@123456"
		subtestStarted := time.Now().UTC()
		makeUser := func(suffix, displayName string, perms []string) (string, string, *client) {
			roleCode := "stage4f2_" + suffix + "_role"
			username := "stage4f2_" + suffix
			roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F2 "+suffix+" role")
			userID := stage4EEnsureUser(t, admin, username, displayName, eastID, []string{roleID}, userPassword)
			stage4ESetRolePermissions(t, admin, roleID, perms)
			cleanup := func() {
				stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
			}
			cleanup()
			t.Cleanup(func() {
				stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
				stage4ESetRolePermissions(t, admin, roleID, []string{})
			})
			return roleID, userID, newClient(t).login(username, userPassword)
		}
		execRoleID, execUserID, execUser := makeUser("exec", "Stage 4F2 Exec User", []string{"report.read", "report.export"})
		_, _, readOnlyUser := makeUser("exec_ro", "Stage 4F2 Exec Read Only", []string{"report.read"})

		// CSV schedule (next_run deliberately in the future so worker does not run it automatically).
		csvBody := stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
			"name":       "stage4f2-库存余额导出",
			"report_key": "inventory-balance",
			"params":     map[string]string{},
			"format":     "csv",
			"frequency":  "daily",
		})
		csvSchedule, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules", csvBody, nil, http.StatusCreated)
		csvScheduleID := stage4F2RequireNonEmptyString(t, csvSchedule, "id")
		stage4F2TrackSchedule(t, admin, csvScheduleID)
		if text(csvSchedule, "frequency") != "daily" || text(csvSchedule, "format") != "csv" {
			t.Fatalf("csv schedule = %v", csvSchedule)
		}
		stage4F2RequireFarFutureNextRun(t, "csv schedule", csvSchedule, 30*time.Minute)
		csvHour := stage4F2JSONInt(t, csvSchedule, "hour")
		csvMinute := stage4F2JSONInt(t, csvSchedule, "minute")

		// run-now -> 202 pending manual run with snapshot.
		runNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+csvScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		manualRunID := stage4F2RequireNonEmptyString(t, runNow, "id")
		if text(runNow, "status") != "pending" || text(runNow, "trigger") != "manual" ||
			text(runNow, "report_key") != "inventory-balance" || text(runNow, "format") != "csv" ||
			text(runNow, "schedule_id") != csvScheduleID || text(runNow, "owner_id") != adminID {
			t.Fatalf("run-now response = %v", runNow)
		}
		stage4F2RequireNilFields(t, runNow, "scheduled_for", "started_at", "finished_at", "row_count", "size_bytes", "filename", "content_type", "error_message")
		if got := stage4F2ParamsMap(t, runNow, "params"); len(got) != 0 {
			t.Fatalf("run-now params = %v, want {}", got)
		}

		manualRun := stage4F2WaitRun(t, admin, csvScheduleID, manualRunID, 10*time.Second)
		if text(manualRun, "status") != "succeeded" || text(manualRun, "trigger") != "manual" {
			t.Fatalf("manual run = %v, want succeeded manual", manualRun)
		}
		stage4F2RequireNilFields(t, manualRun, "scheduled_for", "error_message")
		startedAt := stage4F2RequiredTime(t, manualRun, "started_at")
		finishedAt := stage4F2RequiredTime(t, manualRun, "finished_at")
		if finishedAt.Before(startedAt) {
			t.Fatalf("manual run finished_at %s before started_at %s", finishedAt, startedAt)
		}
		rowCount := stage4BInt(t, manualRun, "row_count")
		if rowCount <= 0 {
			t.Fatalf("manual run row_count = %d, want > 0", rowCount)
		}
		sizeBytes := stage4F2JSONInt64(t, manualRun, "size_bytes")
		if sizeBytes <= 0 {
			t.Fatalf("manual run size_bytes = %d, want > 0", sizeBytes)
		}
		filename := stage4F2RequireNonEmptyString(t, manualRun, "filename")
		if !strings.HasPrefix(filename, "report-inventory-balance-") || !strings.HasSuffix(filename, ".csv") {
			t.Fatalf("manual run filename = %q", filename)
		}
		if got := text(manualRun, "content_type"); got != "text/csv; charset=utf-8" {
			t.Fatalf("manual run content_type = %q, want text/csv; charset=utf-8", got)
		}

		// Download headers + body.
		body, headers, contentLength := stage4F2Download(t, admin, manualRunID)
		if got := headers.Get("Content-Type"); got != "text/csv; charset=utf-8" {
			t.Fatalf("download Content-Type = %q, want text/csv; charset=utf-8", got)
		}
		if got, want := headers.Get("Content-Disposition"), `attachment; filename="`+filename+`"`; got != want {
			t.Fatalf("download Content-Disposition = %q, want %q", got, want)
		}
		if contentLength != int64(len(body)) || contentLength != sizeBytes {
			t.Fatalf("download Content-Length = %d, body=%d size_bytes=%d", contentLength, len(body), sizeBytes)
		}
		if rawHeader := headers.Get("Content-Length"); rawHeader != "" && rawHeader != strconv.Itoa(len(body)) {
			t.Fatalf("download Content-Length header = %q, want %d", rawHeader, len(body))
		}
		versionRaw := headers.Get("X-Permission-Version")
		if version, err := strconv.ParseInt(versionRaw, 10, 64); err != nil || version <= 0 {
			t.Fatalf("download X-Permission-Version = %q, want positive integer", versionRaw)
		}
		workerRecords := stage4FParseCSV(t, body)
		if len(workerRecords) != rowCount+2 {
			t.Fatalf("worker CSV rows = %d, want header + %d data + totals", len(workerRecords), rowCount)
		}
		if workerRecords[len(workerRecords)-1][0] != "合计" {
			t.Fatalf("worker CSV totals row first cell = %q, want 合计", workerRecords[len(workerRecords)-1][0])
		}
		syncCSV, _ := stage4FDownload(t, admin, "/reports/inventory-balance/export?format=csv")
		syncRecords := stage4FParseCSV(t, syncCSV)
		if !reflect.DeepEqual(workerRecords, syncRecords) {
			t.Fatalf("worker CSV does not match synchronous export\nworker: %v\nsync:   %v", workerRecords, syncRecords)
		}

		// Audit: worker report.export and handler report.schedule.run.
		exportAudit, exportAfter := stage4F2WaitReportExportAudit(t, admin, "inventory-balance", "csv", adminID, func(after map[string]any) bool {
			return text(after, "run_id") == manualRunID
		}, 5*time.Second)
		if text(exportAudit, "resource_type") != "report" {
			t.Fatalf("worker export audit resource_type = %q, want report", text(exportAudit, "resource_type"))
		}
		stage4FRequireKeySet(t, exportAfter,
			"report_key", "format", "params", "row_count", "schedule_id", "run_id", "trigger")
		if text(exportAfter, "report_key") != "inventory-balance" || text(exportAfter, "format") != "csv" ||
			text(exportAfter, "schedule_id") != csvScheduleID || text(exportAfter, "run_id") != manualRunID ||
			text(exportAfter, "trigger") != "manual" {
			t.Fatalf("worker export audit after = %v", exportAfter)
		}
		if got := stage4FAtoi(t, stage4FCell(exportAfter["row_count"]), "worker export audit row_count"); got != rowCount {
			t.Fatalf("worker export audit row_count = %d, want %d", got, rowCount)
		}
		stage4F2RequireNoRowData(t, exportAfter, "material_code", "warehouse_code")
		runAudit, runAfter := stage4F2FindAuditWhere(t, admin, "report.schedule.run", csvScheduleID, func(after map[string]any) bool {
			return text(after, "run_id") == manualRunID
		})
		if text(runAudit, "resource_type") != "report_schedule" {
			t.Fatalf("schedule run audit resource_type = %q", text(runAudit, "resource_type"))
		}
		stage4FRequireKeySet(t, runAfter, "run_id", "schedule_id", "trigger")
		if text(runAfter, "run_id") != manualRunID || text(runAfter, "schedule_id") != csvScheduleID || text(runAfter, "trigger") != "manual" {
			t.Fatalf("schedule run audit after = %v", runAfter)
		}

		// XLSX schedule: run-now, download, compare to sync export.
		xlsxBody := stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
			"name":       "stage4f2-库存流水导出",
			"report_key": "inventory-transactions",
			"params":     map[string]string{"direction": "in"},
			"format":     "xlsx",
			"frequency":  "daily",
		})
		xlsxSchedule, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules", xlsxBody, nil, http.StatusCreated)
		xlsxScheduleID := stage4F2RequireNonEmptyString(t, xlsxSchedule, "id")
		stage4F2TrackSchedule(t, admin, xlsxScheduleID)
		stage4F2RequireFarFutureNextRun(t, "xlsx schedule", xlsxSchedule, 30*time.Minute)
		xlsxRunNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+xlsxScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		xlsxRunID := stage4F2RequireNonEmptyString(t, xlsxRunNow, "id")
		xlsxRun := stage4F2WaitRun(t, admin, xlsxScheduleID, xlsxRunID, 10*time.Second)
		if text(xlsxRun, "status") != "succeeded" {
			t.Fatalf("xlsx run = %v, want succeeded", xlsxRun)
		}
		if got := stage4F2ParamsMap(t, xlsxRun, "params"); len(got) != 1 || got["direction"] != "in" {
			t.Fatalf("xlsx run params = %v", got)
		}
		xlsxFilename := stage4F2RequireNonEmptyString(t, xlsxRun, "filename")
		if !strings.HasPrefix(xlsxFilename, "report-inventory-transactions-") || !strings.HasSuffix(xlsxFilename, ".xlsx") {
			t.Fatalf("xlsx run filename = %q", xlsxFilename)
		}
		if got := text(xlsxRun, "content_type"); got != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
			t.Fatalf("xlsx run content_type = %q", got)
		}
		xlsxSize := stage4F2JSONInt64(t, xlsxRun, "size_bytes")
		xlsxRowCount := stage4BInt(t, xlsxRun, "row_count")
		xlsxBodyBytes, xlsxHeaders, xlsxContentLength := stage4F2Download(t, admin, xlsxRunID)
		if got := xlsxHeaders.Get("Content-Type"); got != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
			t.Fatalf("xlsx download Content-Type = %q", got)
		}
		if got, want := xlsxHeaders.Get("Content-Disposition"), `attachment; filename="`+xlsxFilename+`"`; got != want {
			t.Fatalf("xlsx download Content-Disposition = %q, want %q", got, want)
		}
		if xlsxContentLength != int64(len(xlsxBodyBytes)) || xlsxContentLength != xlsxSize {
			t.Fatalf("xlsx download Content-Length = %d body=%d size_bytes=%d", xlsxContentLength, len(xlsxBodyBytes), xlsxSize)
		}
		if xlsxHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("xlsx download missing X-Permission-Version")
		}
		workerXLSX := stage4FParseXLSX(t, xlsxBodyBytes)
		if len(workerXLSX) != xlsxRowCount+2 {
			t.Fatalf("worker XLSX rows = %d, want header + %d data + totals", len(workerXLSX), xlsxRowCount)
		}
		syncXLSXBytes, _ := stage4FDownload(t, admin, "/reports/inventory-transactions/export?format=xlsx&direction=in")
		syncXLSX := stage4FParseXLSX(t, syncXLSXBytes)
		if !reflect.DeepEqual(workerXLSX, syncXLSX) {
			t.Fatalf("worker XLSX does not match synchronous export\nworker rows=%v\nsync rows=%v", workerXLSX, syncXLSX)
		}

		// Scheduled execution: move next_run_at into the past and let the worker enqueue it.
		beforeScheduledRuns, _ := stage4F2ListRuns(t, admin, csvScheduleID, 1, 100)
		previousIDs := stage4F2RunIDSet(beforeScheduledRuns)
		dueAt := stage4F2SetNextRunAtPast(t, db, tenantID, csvScheduleID)
		scheduledNew := stage4F2WaitNewRun(t, admin, csvScheduleID, previousIDs, 10*time.Second)
		scheduledRunID := stage4F2RequireNonEmptyString(t, scheduledNew, "id")
		if text(scheduledNew, "trigger") != "scheduled" {
			t.Fatalf("new due run trigger = %q, want scheduled (%v)", text(scheduledNew, "trigger"), scheduledNew)
		}
		scheduledFor := stage4F2OptionalTime(t, scheduledNew, "scheduled_for")
		if scheduledFor == nil {
			t.Fatalf("scheduled run scheduled_for = null, want %s", dueAt)
		}
		if _, offset := scheduledFor.Zone(); offset != 0 {
			t.Fatalf("scheduled run scheduled_for = %s, want UTC", scheduledFor.Format(time.RFC3339Nano))
		}
		if !scheduledFor.Equal(dueAt) {
			t.Fatalf("scheduled run scheduled_for = %s, want %s", scheduledFor.Format(time.RFC3339Nano), dueAt.Format(time.RFC3339Nano))
		}
		scheduledRun := stage4F2WaitRun(t, admin, csvScheduleID, scheduledRunID, 10*time.Second)
		if text(scheduledRun, "status") != "succeeded" {
			t.Fatalf("scheduled run = %v, want succeeded", scheduledRun)
		}
		if stage4BInt(t, scheduledRun, "row_count") <= 0 || stage4F2JSONInt64(t, scheduledRun, "size_bytes") <= 0 {
			t.Fatalf("scheduled run metadata invalid: %v", scheduledRun)
		}
		scheduleAfterDue, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusOK)
		nextAfterDue := stage4F2RequiredTime(t, scheduleAfterDue, "next_run_at")
		if !nextAfterDue.After(time.Now().UTC()) {
			t.Fatalf("schedule next_run_at after due processing = %s, want future", nextAfterDue.Format(time.RFC3339Nano))
		}
		lastRunAt := stage4F2OptionalTime(t, scheduleAfterDue, "last_run_at")
		if lastRunAt == nil {
			t.Fatal("schedule last_run_at = null after scheduled run, want timestamp")
		}
		if time.Since(*lastRunAt) > 2*time.Minute || lastRunAt.Before(subtestStarted) {
			t.Fatalf("schedule last_run_at = %s, want recent", lastRunAt.Format(time.RFC3339Nano))
		}

		// No duplicate scheduled run and no catch-up storm across several worker ticks.
		time.Sleep(1200 * time.Millisecond)
		runsAfterWait, totalAfterWait := stage4F2ListRuns(t, admin, csvScheduleID, 1, 100)
		scheduledMatches := 0
		for _, run := range runsAfterWait {
			if text(run, "trigger") == "scheduled" {
				scheduledMatches++
			}
		}
		if scheduledMatches != 1 {
			t.Fatalf("scheduled runs after wait = %d, want 1 (%v)", scheduledMatches, runsAfterWait)
		}
		if totalAfterWait != 2 || len(runsAfterWait) != 2 {
			t.Fatalf("csv schedule total runs after scheduled execution = %d (items=%d), want 2", totalAfterWait, len(runsAfterWait))
		}
		scheduleAfterWait, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusOK)
		nextAfterWait := stage4F2RequiredTime(t, scheduleAfterWait, "next_run_at")
		if !nextAfterWait.Equal(nextAfterDue) {
			t.Fatalf("schedule next_run_at changed across idle ticks: %s -> %s", nextAfterDue, nextAfterWait)
		}
		lastRunAfterWait := stage4F2OptionalTime(t, scheduleAfterWait, "last_run_at")
		if lastRunAfterWait == nil || !lastRunAfterWait.Equal(*lastRunAt) {
			t.Fatalf("schedule last_run_at changed across idle ticks: %v -> %v", lastRunAt, lastRunAfterWait)
		}

		// Disabled schedule: next_run_at null; run-now still allowed and does not change next_run_at/last_run_at.
		snapshot, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusOK)
		disabledSchedule, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-schedules/"+csvScheduleID,
			stage4F2WithOverrides(stage4F2ScheduleBodyFromResponse(t, snapshot), map[string]any{"enabled": false}),
			nil, http.StatusOK)
		if stage4BBool(t, disabledSchedule, "enabled") {
			t.Fatalf("disabled schedule = %v", disabledSchedule)
		}
		stage4F2RequireNilFields(t, disabledSchedule, "next_run_at")
		disabledLastRunAt := stage4F2OptionalTime(t, disabledSchedule, "last_run_at")
		if disabledLastRunAt == nil || !disabledLastRunAt.Equal(*lastRunAt) {
			t.Fatalf("disabled schedule last_run_at = %v, want %v", disabledLastRunAt, lastRunAt)
		}
		disabledRunNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+csvScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		disabledRunID := stage4F2RequireNonEmptyString(t, disabledRunNow, "id")
		disabledRun := stage4F2WaitRun(t, admin, csvScheduleID, disabledRunID, 10*time.Second)
		if text(disabledRun, "status") != "succeeded" || text(disabledRun, "trigger") != "manual" {
			t.Fatalf("disabled schedule run-now run = %v, want succeeded manual", disabledRun)
		}
		scheduleAfterDisabledRun, _ := stage4EMustDo(t, admin, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusOK)
		stage4F2RequireNilFields(t, scheduleAfterDisabledRun, "next_run_at")
		lastAfterDisabledRun := stage4F2OptionalTime(t, scheduleAfterDisabledRun, "last_run_at")
		if lastAfterDisabledRun == nil || !lastAfterDisabledRun.Equal(*disabledLastRunAt) {
			t.Fatalf("run-now on disabled schedule changed last_run_at: %v -> %v", disabledLastRunAt, lastAfterDisabledRun)
		}
		beforeReenable := time.Now().UTC()
		reenabledSchedule, _ := stage4F2WithHeaders(t, admin, http.MethodPut, "/report-schedules/"+csvScheduleID,
			stage4F2WithOverrides(stage4F2ScheduleBodyFromResponse(t, scheduleAfterDisabledRun), map[string]any{"enabled": true}),
			nil, http.StatusOK)
		afterReenable := time.Now().UTC()
		if !stage4BBool(t, reenabledSchedule, "enabled") {
			t.Fatalf("reenabled schedule = %v", reenabledSchedule)
		}
		stage4F2AssertNextRun(t, "reenabled csv schedule", reenabledSchedule, "daily", csvHour, csvMinute, nil, nil, beforeReenable, afterReenable)

		// Ownership isolation for downloads/runs/schedules.
		stage4EExpectError(t, execUser, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, execUser, http.MethodGet, "/report-schedules/"+csvScheduleID+"/runs", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, execUser, http.MethodPost, "/report-schedules/"+csvScheduleID+"/run-now", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, execUser, http.MethodGet, "/report-runs/"+manualRunID+"/download", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, readOnlyUser, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, readOnlyUser, http.MethodGet, "/report-runs/"+manualRunID+"/download", nil, http.StatusForbidden, "FORBIDDEN")

		// Restricted user creates a schedule; permission revocation fails later runs with a sanitized error.
		execSchedule, _ := stage4F2WithHeaders(t, execUser, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
				"name": "stage4f2-受限用户方案", "report_key": "inventory-balance",
				"params": map[string]string{}, "format": "csv", "frequency": "daily",
			}), nil, http.StatusCreated)
		execScheduleID := stage4F2RequireNonEmptyString(t, execSchedule, "id")
		stage4F2TrackSchedule(t, admin, execScheduleID)
		stage4F2RequireFarFutureNextRun(t, "exec user schedule", execSchedule, 30*time.Minute)
		if text(execSchedule, "owner_id") != execUserID {
			t.Fatalf("exec schedule owner_id = %q, want %q", text(execSchedule, "owner_id"), execUserID)
		}
		execRunNow, _ := stage4F2WithHeaders(t, execUser, http.MethodPost, "/report-schedules/"+execScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		execRunID := stage4F2RequireNonEmptyString(t, execRunNow, "id")
		execRun := stage4F2WaitRun(t, admin, execScheduleID, execRunID, 10*time.Second)
		if text(execRun, "status") != "succeeded" {
			t.Fatalf("exec user first run = %v, want succeeded", execRun)
		}
		execBody, _, execLength := stage4F2Download(t, execUser, execRunID)
		if execLength != int64(len(execBody)) || len(execBody) == 0 {
			t.Fatalf("exec user download length = %d body=%d", execLength, len(execBody))
		}

		stage4ESetRolePermissions(t, admin, execRoleID, []string{"report.read"})
		revokedRunNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+execScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		revokedRunID := stage4F2RequireNonEmptyString(t, revokedRunNow, "id")
		revokedRun := stage4F2WaitRun(t, admin, execScheduleID, revokedRunID, 10*time.Second)
		if text(revokedRun, "status") != "failed" {
			t.Fatalf("run after report.export revocation = %v, want failed", revokedRun)
		}
		if got := text(revokedRun, "error_message"); got != "owner lacks report permission" {
			t.Fatalf("revoked run error_message = %q, want owner lacks report permission", got)
		}
		stage4F2RequireNilFields(t, revokedRun, "scheduled_for", "row_count", "size_bytes", "filename", "content_type")
		stage4F2RequiredTime(t, revokedRun, "finished_at")
		stage4EExpectError(t, admin, http.MethodGet, "/report-runs/"+revokedRunID+"/download", nil, http.StatusNotFound, "NOT_FOUND")
		if storageDir := stage4F2StorageDir(); storageDir != "" {
			execDir := stage4F2ScheduleStorageDir(storageDir, tenantID, execScheduleID)
			if files := stage4F2FileCount(t, execDir); files != 1 {
				t.Fatalf("storage files for exec schedule after failed run = %d, want 1", files)
			}
		}

		// Restore permission, disable the owner: next run fails with inactive-owner message.
		stage4ESetRolePermissions(t, admin, execRoleID, []string{"report.read", "report.export"})
		stage4EMustDo(t, admin, http.MethodPut, "/system/users/"+execUserID, map[string]any{
			"display_name":   "Stage 4F2 Exec User",
			"org_id":         eastID,
			"status":         "disabled",
			"password":       userPassword,
			"is_super_admin": false,
		}, http.StatusOK)
		inactiveRunNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+execScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		inactiveRunID := stage4F2RequireNonEmptyString(t, inactiveRunNow, "id")
		inactiveRun := stage4F2WaitRun(t, admin, execScheduleID, inactiveRunID, 10*time.Second)
		if text(inactiveRun, "status") != "failed" {
			t.Fatalf("run for disabled owner = %v, want failed", inactiveRun)
		}
		if got := text(inactiveRun, "error_message"); got != "owner unavailable or inactive" {
			t.Fatalf("inactive owner error_message = %q, want owner unavailable or inactive", got)
		}
		stage4F2RequireNilFields(t, inactiveRun, "row_count", "size_bytes", "filename", "content_type")
		stage4EEnsureUser(t, admin, "stage4f2_exec", "Stage 4F2 Exec User", eastID, []string{execRoleID}, userPassword)

		// Delete cleanup: succeeded runs and files are removed with the schedule.
		storageDir := stage4F2StorageDir()
		csvDir := ""
		if storageDir != "" {
			csvDir = stage4F2ScheduleStorageDir(storageDir, tenantID, csvScheduleID)
			if files := stage4F2FileCount(t, csvDir); files == 0 {
				t.Fatalf("expected stored files for schedule %s before delete", csvScheduleID)
			}
		}
		if _, _, length := stage4F2Download(t, admin, manualRunID); length <= 0 {
			t.Fatal("manual run download before schedule delete returned empty body")
		}
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-schedules/"+csvScheduleID, nil, nil, http.StatusOK)
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+csvScheduleID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+csvScheduleID+"/runs", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-runs/"+manualRunID+"/download", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-runs/"+scheduledRunID+"/download", nil, http.StatusNotFound, "NOT_FOUND")
		if ran := stage4FQueryInt(t, db, `SELECT count(*)::int FROM erp.report_schedule_runs WHERE tenant_id = $1 AND schedule_id = $2::uuid`, tenantID, csvScheduleID); ran != 0 {
			t.Fatalf("runs remaining for deleted schedule = %d, want 0", ran)
		}
		if csvDir != "" {
			stage4F2WaitFileCountZero(t, csvDir, 3*time.Second)
		}

		// Delete race: delete immediately after run-now while the worker may be executing.
		raceSchedule, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
				"name": "stage4f2-删除竞态方案", "report_key": "inventory-transactions",
				"params": map[string]string{}, "format": "csv", "frequency": "daily",
			}), nil, http.StatusCreated)
		raceScheduleID := stage4F2RequireNonEmptyString(t, raceSchedule, "id")
		stage4F2RequireFarFutureNextRun(t, "race schedule", raceSchedule, 30*time.Minute)
		raceRunNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+raceScheduleID+"/run-now", nil, nil, http.StatusAccepted)
		raceRunID := stage4F2RequireNonEmptyString(t, raceRunNow, "id")
		stage4F2WithHeaders(t, admin, http.MethodDelete, "/report-schedules/"+raceScheduleID, nil, nil, http.StatusOK)
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+raceScheduleID, nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-schedules/"+raceScheduleID+"/runs", nil, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, admin, http.MethodGet, "/report-runs/"+raceRunID+"/download", nil, http.StatusNotFound, "NOT_FOUND")
		raceDir := ""
		if storageDir != "" {
			raceDir = stage4F2ScheduleStorageDir(storageDir, tenantID, raceScheduleID)
		}
		minWait := time.Now().Add(1200 * time.Millisecond)
		deadline := time.Now().Add(5 * time.Second)
		for {
			files := 0
			if raceDir != "" {
				files = stage4F2FileCount(t, raceDir)
			}
			remaining := stage4FQueryInt(t, db, `SELECT count(*)::int FROM erp.report_schedule_runs WHERE tenant_id = $1 AND schedule_id = $2::uuid`, tenantID, raceScheduleID)
			if files == 0 && remaining == 0 && time.Now().After(minWait) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("delete race did not converge: files=%d runs=%d", files, remaining)
			}
			time.Sleep(100 * time.Millisecond)
		}
	})

	t.Run("worker_applies_current_permissions_field_data_scope", func(t *testing.T) {
		const (
			roleCode     = "stage4f2_worker_role"
			username     = "stage4f2_worker_user"
			userPassword = "Demo@123456"
		)
		roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F2 worker role")
		userID := stage4EEnsureUser(t, admin, username, "Stage 4F2 Worker User", eastID, []string{roleID}, userPassword)
		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read", "report.export"})
		cleanup := func() {
			stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
		}
		cleanup()
		t.Cleanup(func() {
			stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
			stage4ESetRolePermissions(t, admin, roleID, []string{})
		})

		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.balance", "avg_cost", "mask", false)
		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "unit_cost", "mask", false)
		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "amount", "deny", false)
		workerClient := newClient(t).login(username, userPassword)

		schedule, _ := stage4F2WithHeaders(t, workerClient, http.MethodPost, "/report-schedules",
			stage4F2WithOverrides(stage4F2BaseScheduleBody(now), map[string]any{
				"name": "stage4f2-字段范围方案", "report_key": "inventory-balance",
				"params": map[string]string{}, "format": "csv", "frequency": "daily",
			}), nil, http.StatusCreated)
		scheduleID := stage4F2RequireNonEmptyString(t, schedule, "id")
		stage4F2TrackSchedule(t, admin, scheduleID)
		stage4F2RequireFarFutureNextRun(t, "worker schedule", schedule, 30*time.Minute)
		if text(schedule, "owner_id") != userID {
			t.Fatalf("worker schedule owner_id = %q, want %q", text(schedule, "owner_id"), userID)
		}

		runExport := func(label string) (map[string]any, []byte) {
			t.Helper()
			runNow, _ := stage4F2WithHeaders(t, workerClient, http.MethodPost, "/report-schedules/"+scheduleID+"/run-now", nil, nil, http.StatusAccepted)
			runID := stage4F2RequireNonEmptyString(t, runNow, "id")
			run := stage4F2WaitRun(t, admin, scheduleID, runID, 10*time.Second)
			if text(run, "status") != "succeeded" {
				t.Fatalf("%s run = %v, want succeeded", label, run)
			}
			body, _, length := stage4F2Download(t, workerClient, runID)
			if length != int64(len(body)) {
				t.Fatalf("%s download length = %d body=%d", label, length, len(body))
			}
			return run, body
		}

		eastBalanceCount := stage4FQueryInt(t, db, `SELECT count(*)::int FROM erp.inventory_balances WHERE tenant_id = $1 AND org_id = $2::uuid`, tenantID, eastID)
		if eastBalanceCount <= 0 {
			t.Fatal("no DEPT-EAST inventory balances available for worker scope test")
		}

		// Run 1: mask policies + default self scope.
		maskRun, maskCSV := runExport("mask self")
		maskRows := stage4FParseCSV(t, maskCSV)
		if len(maskRows) != eastBalanceCount+2 {
			t.Fatalf("mask worker CSV rows = %d, want %d", len(maskRows), eastBalanceCount+2)
		}
		if got := stage4BInt(t, maskRun, "row_count"); got != eastBalanceCount {
			t.Fatalf("mask run row_count = %d, want %d", got, eastBalanceCount)
		}
		avgCostCol := stage4FHeaderIndex(t, maskRows[0], "平均成本")
		valueCol := stage4FHeaderIndex(t, maskRows[0], "库存价值")
		warehouseCol := stage4FHeaderIndex(t, maskRows[0], "仓库编码")
		for _, row := range maskRows[1 : len(maskRows)-1] {
			if row[avgCostCol] != "***" || row[valueCol] != "***" {
				t.Fatalf("mask worker CSV row not masked: %v", row)
			}
			if row[warehouseCol] != "WH-EAST" {
				t.Fatalf("mask worker CSV row warehouse = %q, want WH-EAST", row[warehouseCol])
			}
		}
		if got := maskRows[len(maskRows)-1][valueCol]; got != "***" {
			t.Fatalf("mask worker CSV totals inventory_value = %q, want ***", got)
		}
		if got := maskRows[len(maskRows)-1][avgCostCol]; got != "" {
			t.Fatalf("mask worker CSV totals avg_cost = %q, want empty", got)
		}
		limitedSyncMask, _ := stage4FDownload(t, workerClient, "/reports/inventory-balance/export?format=csv")
		if !reflect.DeepEqual(maskRows, stage4FParseCSV(t, limitedSyncMask)) {
			t.Fatal("mask worker CSV does not match limited user's synchronous export")
		}
		adminSync, _ := stage4FDownload(t, admin, "/reports/inventory-balance/export?format=csv")
		adminRows := stage4FParseCSV(t, adminSync)
		if len(adminRows) <= len(maskRows) {
			t.Fatalf("admin synchronous export rows = %d, want > masked self rows %d", len(adminRows), len(maskRows))
		}
		_, maskAfter := stage4F2WaitReportExportAudit(t, admin, "inventory-balance", "csv", userID, func(after map[string]any) bool {
			return text(after, "run_id") == text(maskRun, "id")
		}, 5*time.Second)
		stage4FRequireKeySet(t, maskAfter,
			"report_key", "format", "params", "row_count", "schedule_id", "run_id", "trigger")
		if text(maskAfter, "schedule_id") != scheduleID || text(maskAfter, "trigger") != "manual" {
			t.Fatalf("mask worker export audit after = %v", maskAfter)
		}
		stage4F2RequireNoRowData(t, maskAfter, "material_code", "warehouse_code")

		// Run 2: deny avg_cost -> protected columns disappear from worker export.
		stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.balance", "avg_cost", "deny", false)
		_, denyCSV := runExport("deny self")
		denyRows := stage4FParseCSV(t, denyCSV)
		if len(denyRows) != eastBalanceCount+2 {
			t.Fatalf("deny worker CSV rows = %d, want %d", len(denyRows), eastBalanceCount+2)
		}
		for _, title := range denyRows[0] {
			if title == "平均成本" || title == "库存价值" {
				t.Fatalf("deny worker CSV header still contains denied title %q: %v", title, denyRows[0])
			}
		}
		_ = stage4FHeaderIndex(t, denyRows[0], "仓库编码")
		_ = stage4FHeaderIndex(t, denyRows[0], "在库数量")
		for _, row := range denyRows {
			if len(row) != len(denyRows[0]) {
				t.Fatalf("deny worker CSV row width = %d, want %d", len(row), len(denyRows[0]))
			}
		}
		limitedSyncDeny, _ := stage4FDownload(t, workerClient, "/reports/inventory-balance/export?format=csv")
		if !reflect.DeepEqual(denyRows, stage4FParseCSV(t, limitedSyncDeny)) {
			t.Fatal("deny worker CSV does not match limited user's synchronous export")
		}

		// Run 3: data scope role rule -> company; rows match effective accessible organizations.
		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "company",
		}, http.StatusOK)
		effectiveCompany, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effectiveCompany, "effective_scope") != "company" || text(effectiveCompany, "effective_source") != "role" {
			t.Fatalf("worker user company effective scope = %v", effectiveCompany)
		}
		accessibleIDs := make([]string, 0)
		for _, org := range stage4EArrayField(t, effectiveCompany, "accessible_organizations") {
			accessibleIDs = append(accessibleIDs, text(org, "id"))
		}
		if len(accessibleIDs) <= 1 {
			t.Fatalf("company accessible organizations = %v, want more than DEPT-EAST", accessibleIDs)
		}
		companyExpectedCount := stage4FQueryInt(t, db, `
SELECT count(*)::int FROM erp.inventory_balances
WHERE tenant_id = $1 AND org_id::text = ANY($2::text[])`, tenantID, accessibleIDs)
		if companyExpectedCount <= eastBalanceCount {
			t.Fatalf("company inventory balance count = %d, want > self count %d", companyExpectedCount, eastBalanceCount)
		}
		companyRun, companyCSV := runExport("deny company")
		companyRows := stage4FParseCSV(t, companyCSV)
		if len(companyRows) != companyExpectedCount+2 {
			t.Fatalf("company worker CSV rows = %d, want %d", len(companyRows), companyExpectedCount+2)
		}
		if got := stage4BInt(t, companyRun, "row_count"); got != companyExpectedCount {
			t.Fatalf("company run row_count = %d, want %d", got, companyExpectedCount)
		}
		companyWarehouseCol := stage4FHeaderIndex(t, companyRows[0], "仓库编码")
		companyWarehouses := make(map[string]bool)
		for _, row := range companyRows[1 : len(companyRows)-1] {
			companyWarehouses[row[companyWarehouseCol]] = true
		}
		expectedWarehouses := stage4FQueryColumn(t, db, `
SELECT DISTINCT w.code
FROM erp.inventory_balances b
JOIN erp.warehouses w ON w.tenant_id = b.tenant_id AND w.id = b.warehouse_id
WHERE b.tenant_id = $1 AND b.org_id::text = ANY($2::text[])
ORDER BY w.code`, tenantID, accessibleIDs)
		if len(companyWarehouses) != len(expectedWarehouses) {
			t.Fatalf("company worker CSV warehouses = %v, want %v", companyWarehouses, expectedWarehouses)
		}
		for _, code := range expectedWarehouses {
			if !companyWarehouses[code] {
				t.Fatalf("company worker CSV missing warehouse %q (got %v)", code, companyWarehouses)
			}
		}
		limitedSyncCompany, _ := stage4FDownload(t, workerClient, "/reports/inventory-balance/export?format=csv")
		if !reflect.DeepEqual(companyRows, stage4FParseCSV(t, limitedSyncCompany)) {
			t.Fatal("company worker CSV does not match limited user's synchronous export")
		}

		// Revoke report.export: next run fails with sanitized message and no new file.
		storageDir := stage4F2StorageDir()
		scheduleDir := ""
		if storageDir != "" {
			scheduleDir = stage4F2ScheduleStorageDir(storageDir, tenantID, scheduleID)
			if files := stage4F2FileCount(t, scheduleDir); files != 3 {
				t.Fatalf("worker schedule stored files before revocation = %d, want 3", files)
			}
		}
		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read"})
		revokedNow, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/report-schedules/"+scheduleID+"/run-now", nil, nil, http.StatusAccepted)
		revokedID := stage4F2RequireNonEmptyString(t, revokedNow, "id")
		revokedRun := stage4F2WaitRun(t, admin, scheduleID, revokedID, 10*time.Second)
		if text(revokedRun, "status") != "failed" {
			t.Fatalf("worker run after revocation = %v, want failed", revokedRun)
		}
		if got := text(revokedRun, "error_message"); got != "owner lacks report permission" {
			t.Fatalf("worker revoked run error_message = %q, want owner lacks report permission", got)
		}
		stage4F2RequireNilFields(t, revokedRun, "row_count", "size_bytes", "filename", "content_type")
		stage4EExpectError(t, admin, http.MethodGet, "/report-runs/"+revokedID+"/download", nil, http.StatusNotFound, "NOT_FOUND")
		if scheduleDir != "" {
			if files := stage4F2FileCount(t, scheduleDir); files != 3 {
				t.Fatalf("worker schedule stored files after failed run = %d, want 3", files)
			}
		}
		stage4ESetRolePermissions(t, admin, roleID, []string{"report.read", "report.export"})
	})

	t.Run("dashboard_summary_metrics_permissions_fields_and_scope", func(t *testing.T) {
		// Seed active alerts in both HQ and DEPT-EAST so alert scope filtering is observable.
		whEast := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-EAST&page_size=20", "WH-EAST")
		matEast := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-011&page_size=20", "MAT-DEMO-011")
		whHq := stage4FFindMaster(t, admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", "WH-SH")
		matHq := stage4FFindMaster(t, admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", "MAT-DEMO-004")
		for i, pair := range []struct{ warehouseID, materialID string }{
			{text(whEast, "id"), text(matEast, "id")},
			{text(whHq, "id"), text(matHq, "id")},
		} {
			rule, _ := stage4F2WithHeaders(t, admin, http.MethodPost, "/inventory/alert-rules", map[string]any{
				"warehouse_id": pair.warehouseID,
				"material_id":  pair.materialID,
				"min_qty":      "1000000",
			}, http.Header{"Idempotency-Key": []string{stage4BUnique(fmt.Sprintf("stage4f2-alert-rule-%d", i))}}, http.StatusOK)
			ruleID := stage4F2RequireNonEmptyString(t, rule, "id")
			t.Cleanup(func() {
				// No alert-rule delete API exists; clean the dedicated test DB directly.
				stage4FExec(t, db, `DELETE FROM erp.inventory_stock_alerts WHERE tenant_id = $1 AND rule_id = $2::uuid`, tenantID, ruleID)
				stage4FExec(t, db, `DELETE FROM erp.inventory_alert_rules WHERE tenant_id = $1 AND id = $2::uuid`, tenantID, ruleID)
			})
		}
		eastAlertCount := stage4FQueryInt(t, db, `
SELECT count(*)::int
FROM erp.inventory_stock_alerts a
JOIN erp.inventory_alert_rules r ON r.tenant_id = a.tenant_id AND r.id = a.rule_id
WHERE a.tenant_id = $1 AND a.status = 'active' AND r.org_id = $2::uuid`, tenantID, eastID)
		if eastAlertCount <= 0 {
			t.Fatal("east alert fixture did not create an active DEPT-EAST alert")
		}

		// Admin summary matches SQL for every section.
		adminSummary, adminGeneratedAt := stage4F2FetchDashboard(t, admin)
		if got := adminSummary["month"]; got != adminGeneratedAt.Format("2006-01") {
			t.Fatalf("admin dashboard month = %v, want %s", got, adminGeneratedAt.Format("2006-01"))
		}
		if skew := time.Since(adminGeneratedAt); skew < -2*time.Minute || skew > 2*time.Minute {
			t.Fatalf("admin dashboard generated_at = %s, want within 2m of now", adminGeneratedAt.Format(time.RFC3339Nano))
		}
		monthStart := time.Date(adminGeneratedAt.Year(), adminGeneratedAt.Month(), 1, 0, 0, 0, 0, time.UTC)
		nextMonth := monthStart.AddDate(0, 1, 0)
		monthStartText := monthStart.Format("2006-01-02")
		nextMonthText := nextMonth.Format("2006-01-02")
		todayText := adminGeneratedAt.Format("2006-01-02")
		adminWant := stage4F2SQLExpected(t, db, tenantID, monthStartText, nextMonthText, todayText, nil)
		stage4F2AssertAllDashboardSections(t, "admin dashboard", adminSummary, adminWant)
		if adminWant.SalesCount <= 0 || adminWant.PurchaseCount <= 0 || adminWant.InventoryCount <= 0 || adminWant.AlertCount <= 0 {
			t.Fatalf("admin dashboard fixtures unexpectedly empty: %+v", adminWant)
		}
		eastWant := stage4F2SQLExpected(t, db, tenantID, monthStartText, nextMonthText, todayText, []string{eastID})

		// Repeated summary requests are stable (no shared mutable state).
		repeatSummary, _ := stage4F2FetchDashboard(t, admin)
		for _, key := range []string{"sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance"} {
			first, err := json.Marshal(adminSummary[key])
			if err != nil {
				t.Fatalf("marshal repeat %s: %v", key, err)
			}
			second, err := json.Marshal(repeatSummary[key])
			if err != nil {
				t.Fatalf("marshal repeat2 %s: %v", key, err)
			}
			if string(first) != string(second) {
				t.Fatalf("dashboard section %s changed across repeated reads: %s vs %s", key, first, second)
			}
		}

		// Section permission matrix.
		makeDashUser := func(suffix string, perms []string, policies [][3]string) (*client, string, string) {
			t.Helper()
			roleCode := "stage4f2_dash_" + suffix + "_role"
			username := "stage4f2_dash_" + suffix
			roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4F2 dash "+suffix)
			userID := stage4EEnsureUser(t, admin, username, "Stage 4F2 Dash "+suffix, eastID, []string{roleID}, "Demo@123456")
			stage4ESetRolePermissions(t, admin, roleID, perms)
			cleanup := func() {
				stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
			}
			cleanup()
			t.Cleanup(func() {
				stage4FCleanupReportingState(t, admin, []string{roleID}, []string{userID}, nil)
				stage4ESetRolePermissions(t, admin, roleID, []string{})
			})
			for _, policy := range policies {
				stage4EUpsertPolicy(t, admin, "role", roleID, policy[0], policy[1], policy[2], false)
			}
			return newClient(t).login(username, "Demo@123456"), roleID, userID
		}

		salesOnly, _, _ := makeDashUser("sales", []string{"sales.order.read"}, nil)
		salesSummary, _ := stage4F2FetchDashboard(t, salesOnly)
		salesSection := stage4F2RequireSection(t, salesSummary, "sales_orders")
		if got := stage4BInt(t, salesSection, "count"); got <= 0 {
			t.Fatalf("sales-only dashboard count = %d, want > 0", got)
		}
		stage4F2RequireSectionNil(t, salesSummary, "purchase_orders", "inventory", "inventory_alerts", "finance")

		invoiceOnly, _, _ := makeDashUser("invoice", []string{"finance.invoice.read"}, [][3]string{
			{"finance.invoice", "total_amount", "allow"},
		})
		invoiceSummary, _ := stage4F2FetchDashboard(t, invoiceOnly)
		invoiceFinance := stage4F2RequireSection(t, invoiceSummary, "finance")
		stage4F2RequireKeySet(t, invoiceFinance, "ar_outstanding", "ap_outstanding")
		stage4FRequireDecimalEqual(t, "invoice-only finance ar_outstanding",
			stage4FDecimal(t, invoiceFinance, "ar_outstanding"),
			stage4FParseDecimalString(t, eastWant.AROutstanding, "expected AR outstanding"))
		stage4FRequireDecimalEqual(t, "invoice-only finance ap_outstanding",
			stage4FDecimal(t, invoiceFinance, "ap_outstanding"),
			stage4FParseDecimalString(t, eastWant.APOutstanding, "expected AP outstanding"))
		stage4F2RequireSectionNil(t, invoiceSummary, "sales_orders", "purchase_orders", "inventory", "inventory_alerts")

		paymentOnly, _, _ := makeDashUser("payment", []string{"finance.payment.read"}, [][3]string{
			{"finance.payment", "amount", "allow"},
		})
		paymentSummary, _ := stage4F2FetchDashboard(t, paymentOnly)
		paymentFinance := stage4F2RequireSection(t, paymentSummary, "finance")
		stage4F2RequireKeySet(t, paymentFinance, "receipt_count", "receipts_base", "payment_count", "payments_base")
		for _, key := range []string{"receipt_count", "payment_count"} {
			_ = stage4F2JSONInt(t, paymentFinance, key)
		}
		for _, key := range []string{"receipts_base", "payments_base"} {
			_ = stage4FDecimal(t, paymentFinance, key)
		}
		stage4F2RequireSectionNil(t, paymentSummary, "sales_orders", "purchase_orders", "inventory", "inventory_alerts")

		alertOnly, _, _ := makeDashUser("alert", []string{"inventory.alert.read"}, nil)
		alertSummary, _ := stage4F2FetchDashboard(t, alertOnly)
		alertSection := stage4F2RequireSection(t, alertSummary, "inventory_alerts")
		if got := stage4BInt(t, alertSection, "open_count"); got != eastAlertCount {
			t.Fatalf("alert-only dashboard open_count = %d, want east alert count %d", got, eastAlertCount)
		}
		stage4F2RequireSectionNil(t, alertSummary, "sales_orders", "purchase_orders", "inventory", "finance")

		reportReadOnly, _, _ := makeDashUser("reportread", []string{"report.read"}, nil)
		reportReadSummary, _ := stage4F2FetchDashboard(t, reportReadOnly)
		stage4F2RequireSectionNil(t, reportReadSummary, "sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance")

		noPerms, _, _ := makeDashUser("noperms", []string{}, nil)
		noPermsSummary, _ := stage4F2FetchDashboard(t, noPerms)
		stage4F2RequireSectionNil(t, noPermsSummary, "sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance")

		// Field policy matrix: mask -> deny -> default deny; admin unaffected.
		fieldUser, fieldRoleID, _ := makeDashUser("fields", []string{
			"inventory.balance.read", "finance.invoice.read", "finance.payment.read",
		}, [][3]string{
			{"inventory.balance", "avg_cost", "mask"},
			{"finance.invoice", "total_amount", "mask"},
			{"finance.payment", "amount", "mask"},
		})
		maskSummary, _ := stage4F2FetchDashboard(t, fieldUser)
		maskInventory := stage4F2RequireSection(t, maskSummary, "inventory")
		stage4F2RequireKeySet(t, maskInventory, "material_count", "total_value")
		if text(maskInventory, "total_value") != "***" {
			t.Fatalf("mask inventory.total_value = %v, want ***", maskInventory["total_value"])
		}
		_ = stage4F2JSONInt(t, maskInventory, "material_count")
		maskFinance := stage4F2RequireSection(t, maskSummary, "finance")
		stage4F2RequireKeySet(t, maskFinance, "ar_outstanding", "ap_outstanding", "receipt_count", "receipts_base", "payment_count", "payments_base")
		for _, key := range []string{"ar_outstanding", "ap_outstanding", "receipts_base", "payments_base"} {
			if text(maskFinance, key) != "***" {
				t.Fatalf("mask finance.%s = %v, want ***", key, maskFinance[key])
			}
		}
		_ = stage4F2JSONInt(t, maskFinance, "receipt_count")
		_ = stage4F2JSONInt(t, maskFinance, "payment_count")
		stage4F2RequireSectionNil(t, maskSummary, "sales_orders", "purchase_orders", "inventory_alerts")

		for _, ref := range [][2]string{
			{"inventory.balance", "avg_cost"},
			{"finance.invoice", "total_amount"},
			{"finance.payment", "amount"},
		} {
			stage4EUpsertPolicy(t, admin, "role", fieldRoleID, ref[0], ref[1], "deny", false)
		}
		denySummary, _ := stage4F2FetchDashboard(t, fieldUser)
		denyInventory := stage4F2RequireSection(t, denySummary, "inventory")
		stage4F2RequireKeySet(t, denyInventory, "material_count")
		_ = stage4F2JSONInt(t, denyInventory, "material_count")
		denyFinance := stage4F2RequireSection(t, denySummary, "finance")
		stage4F2RequireKeySet(t, denyFinance, "receipt_count", "payment_count")
		_ = stage4F2JSONInt(t, denyFinance, "receipt_count")
		_ = stage4F2JSONInt(t, denyFinance, "payment_count")

		stage4FCleanupReportingState(t, admin, []string{fieldRoleID}, nil, nil)
		defaultDenySummary, _ := stage4F2FetchDashboard(t, fieldUser)
		defaultInventory := stage4F2RequireSection(t, defaultDenySummary, "inventory")
		stage4F2RequireKeySet(t, defaultInventory, "material_count")
		defaultFinance := stage4F2RequireSection(t, defaultDenySummary, "finance")
		stage4F2RequireKeySet(t, defaultFinance, "receipt_count", "payment_count")

		adminAfterPolicies, _ := stage4F2FetchDashboard(t, admin)
		stage4F2AssertAllDashboardSections(t, "admin dashboard after field policies", adminAfterPolicies, adminWant)

		// Data scope matrix: self -> company -> dept compared against scoped SQL.
		scopeClient, scopeRoleID, scopeUserID := makeDashUser("scope", []string{
			"sales.order.read", "purchase.order.read", "inventory.balance.read", "inventory.alert.read",
			"finance.invoice.read", "finance.payment.read",
		}, [][3]string{
			{"inventory.balance", "avg_cost", "allow"},
			{"finance.invoice", "total_amount", "allow"},
			{"finance.payment", "amount", "allow"},
		})
		effectiveSelf, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+scopeUserID, nil, http.StatusOK)
		if text(effectiveSelf, "effective_scope") != "self" {
			t.Fatalf("scope user initial effective_scope = %q, want self", text(effectiveSelf, "effective_scope"))
		}
		selfSummary, _ := stage4F2FetchDashboard(t, scopeClient)
		selfSummaryGenerated := stage4F2RequiredTime(t, selfSummary, "generated_at")
		selfMonthStart := time.Date(selfSummaryGenerated.Year(), selfSummaryGenerated.Month(), 1, 0, 0, 0, 0, time.UTC)
		selfNextMonth := selfMonthStart.AddDate(0, 1, 0)
		selfSQL := stage4F2SQLExpected(t, db, tenantID,
			selfMonthStart.Format("2006-01-02"), selfNextMonth.Format("2006-01-02"),
			selfSummaryGenerated.Format("2006-01-02"), []string{eastID})
		stage4F2AssertAllDashboardSections(t, "self scope dashboard", selfSummary, selfSQL)
		if selfSQL.SalesCount <= 0 || selfSQL.PurchaseCount <= 0 || selfSQL.InventoryCount <= 0 || selfSQL.AlertCount <= 0 {
			t.Fatalf("self scope dashboard fixtures unexpectedly empty: %+v", selfSQL)
		}
		if selfSQL.AROutstanding == "0.0000" && selfSQL.APOutstanding == "0.0000" {
			t.Fatalf("self scope AR/AP empty: %+v", selfSQL)
		}
		if selfSQL.ReceiptCount != 0 || selfSQL.PaymentCount != 0 {
			t.Logf("unexpected east payments in self scope: %+v", selfSQL)
		}

		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": scopeRoleID, "data_scope": "company",
		}, http.StatusOK)
		effectiveCompany, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+scopeUserID, nil, http.StatusOK)
		if text(effectiveCompany, "effective_scope") != "company" || text(effectiveCompany, "effective_source") != "role" {
			t.Fatalf("scope user company effective = %v", effectiveCompany)
		}
		companyIDs := make([]string, 0)
		for _, org := range stage4EArrayField(t, effectiveCompany, "accessible_organizations") {
			companyIDs = append(companyIDs, text(org, "id"))
		}
		if len(companyIDs) <= 1 {
			t.Fatalf("company accessible organizations = %v, want > 1", companyIDs)
		}
		companySummary, companyGeneratedAt := stage4F2FetchDashboard(t, scopeClient)
		companyMonthStart := time.Date(companyGeneratedAt.Year(), companyGeneratedAt.Month(), 1, 0, 0, 0, 0, time.UTC)
		companyNextMonth := companyMonthStart.AddDate(0, 1, 0)
		companySQL := stage4F2SQLExpected(t, db, tenantID,
			companyMonthStart.Format("2006-01-02"), companyNextMonth.Format("2006-01-02"),
			companyGeneratedAt.Format("2006-01-02"), companyIDs)
		stage4F2AssertAllDashboardSections(t, "company scope dashboard", companySummary, companySQL)
		if companySQL.SalesCount <= selfSQL.SalesCount || companySQL.InventoryCount <= selfSQL.InventoryCount || companySQL.AlertCount <= selfSQL.AlertCount {
			t.Fatalf("company scope SQL not wider than self: company=%+v self=%+v", companySQL, selfSQL)
		}
		if companySQL.ReceiptCount <= selfSQL.ReceiptCount || companySQL.PaymentCount <= selfSQL.PaymentCount {
			t.Fatalf("company scope payments not wider than self: company=%+v self=%+v", companySQL, selfSQL)
		}

		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": scopeRoleID, "data_scope": "dept",
		}, http.StatusOK)
		effectiveDept, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+scopeUserID, nil, http.StatusOK)
		if text(effectiveDept, "effective_scope") != "dept" || text(effectiveDept, "effective_source") != "role" {
			t.Fatalf("scope user dept effective = %v", effectiveDept)
		}
		deptIDs := make([]string, 0)
		for _, org := range stage4EArrayField(t, effectiveDept, "accessible_organizations") {
			deptIDs = append(deptIDs, text(org, "id"))
		}
		if len(deptIDs) == 0 {
			t.Fatal("dept accessible organizations empty")
		}
		deptSummary, deptGeneratedAt := stage4F2FetchDashboard(t, scopeClient)
		deptMonthStart := time.Date(deptGeneratedAt.Year(), deptGeneratedAt.Month(), 1, 0, 0, 0, 0, time.UTC)
		deptNextMonth := deptMonthStart.AddDate(0, 1, 0)
		deptSQL := stage4F2SQLExpected(t, db, tenantID,
			deptMonthStart.Format("2006-01-02"), deptNextMonth.Format("2006-01-02"),
			deptGeneratedAt.Format("2006-01-02"), deptIDs)
		stage4F2AssertAllDashboardSections(t, "dept scope dashboard", deptSummary, deptSQL)
		if deptSQL.SalesCount > companySQL.SalesCount || deptSQL.InventoryCount > companySQL.InventoryCount {
			t.Fatalf("dept scope unexpectedly wider than company: dept=%+v company=%+v", deptSQL, companySQL)
		}
	})
}
