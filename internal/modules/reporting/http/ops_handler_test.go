package reportinghttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	systemdomain "github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
)

const (
	testTenantID = "11111111-1111-4111-8111-111111111111"
	testOrgID    = "22222222-2222-4222-8222-222222222222"
	testUserID   = "33333333-3333-4333-8333-333333333333"
	testOtherID  = "44444444-4444-4444-8444-444444444444"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type testEnvelope struct {
	Code      string          `json:"code"`
	Message   string          `json:"message"`
	Data      json.RawMessage `json:"data"`
	RequestID string          `json:"request_id"`
}

func newTestContext(t *testing.T, method, target, body string, ctx context.Context) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if ctx == nil {
		ctx = context.Background()
	}
	c.Request = req.WithContext(ctx)
	return c, rec
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) testEnvelope {
	t.Helper()
	var env testEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response envelope %q: %v", rec.Body.String(), err)
	}
	return env
}

func actorContext(actor auth.Actor) context.Context {
	ctx := context.Background()
	ctx = tenant.With(ctx, tenant.Info{ID: actor.TenantID, OrgID: actor.OrgID})
	ctx = auth.WithActor(ctx, actor)
	return ctx
}

func testActor() auth.Actor {
	return auth.Actor{
		UserID:   testUserID,
		TenantID: testTenantID,
		OrgID:    testOrgID,
		Permissions: []string{
			"report.read", "report.export",
			"sales.order.read", "purchase.order.read",
			"inventory.balance.read", "inventory.alert.read",
			"finance.invoice.read", "finance.payment.read",
		},
	}
}

// ---- fakes ----

type fakeViewRepo struct {
	views      map[string]*domain.ReportView
	listResult []*domain.ReportView
	listErr    error
	listKey    string
	createErr  error
	updateErr  error
	deleteErr  error
}

func (f *fakeViewRepo) ListAccessible(_ context.Context, _, _ string, _ bool, reportKey string) ([]*domain.ReportView, error) {
	f.listKey = reportKey
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listResult, nil
}

func (f *fakeViewRepo) FindByID(_ context.Context, _, id string) (*domain.ReportView, error) {
	if view, ok := f.views[id]; ok {
		copied := *view
		return &copied, nil
	}
	return nil, domain.ErrNotFound
}

func (f *fakeViewRepo) Create(_ context.Context, view *domain.ReportView) (*domain.ReportView, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	copied := *view
	if f.views == nil {
		f.views = make(map[string]*domain.ReportView)
	}
	f.views[copied.ID] = &copied
	return &copied, nil
}

func (f *fakeViewRepo) Update(_ context.Context, view *domain.ReportView) (*domain.ReportView, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	copied := *view
	f.views[copied.ID] = &copied
	return &copied, nil
}

func (f *fakeViewRepo) Delete(_ context.Context, _, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if _, ok := f.views[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.views, id)
	return nil
}

type fakeScheduleRepo struct {
	schedules      map[string]*domain.ReportSchedule
	runs           map[string]*domain.ReportScheduleRun
	findErr        error
	createErr      error
	createRunErr   error
	listRunsResult []*domain.ReportScheduleRun
	listRunsTotal  int
	listRunsErr    error
	listRunsOffset int
	listRunsLimit  int
	deleteKeys     []string
	lastCreateRun  *domain.ReportScheduleRun
}

func (f *fakeScheduleRepo) List(_ context.Context, _, _ string, _ bool) ([]*domain.ReportSchedule, error) {
	return nil, nil
}

func (f *fakeScheduleRepo) FindByID(_ context.Context, _, id string) (*domain.ReportSchedule, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if schedule, ok := f.schedules[id]; ok {
		copied := *schedule
		return &copied, nil
	}
	return nil, domain.ErrNotFound
}

func (f *fakeScheduleRepo) Create(_ context.Context, schedule *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	copied := *schedule
	if f.schedules == nil {
		f.schedules = make(map[string]*domain.ReportSchedule)
	}
	f.schedules[copied.ID] = &copied
	return &copied, nil
}

func (f *fakeScheduleRepo) Update(_ context.Context, schedule *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	copied := *schedule
	f.schedules[copied.ID] = &copied
	return &copied, nil
}

func (f *fakeScheduleRepo) Delete(_ context.Context, _, id string) ([]string, error) {
	if _, ok := f.schedules[id]; !ok {
		return nil, domain.ErrNotFound
	}
	delete(f.schedules, id)
	return f.deleteKeys, nil
}

func (f *fakeScheduleRepo) CreateRun(_ context.Context, run *domain.ReportScheduleRun) (*domain.ReportScheduleRun, error) {
	if f.createRunErr != nil {
		return nil, f.createRunErr
	}
	copied := *run
	f.lastCreateRun = &copied
	if f.runs == nil {
		f.runs = make(map[string]*domain.ReportScheduleRun)
	}
	f.runs[copied.ID] = &copied
	return &copied, nil
}

func (f *fakeScheduleRepo) ListRuns(_ context.Context, _, _ string, offset, limit int) ([]*domain.ReportScheduleRun, int, error) {
	f.listRunsOffset = offset
	f.listRunsLimit = limit
	return f.listRunsResult, f.listRunsTotal, f.listRunsErr
}

func (f *fakeScheduleRepo) FindRunByID(_ context.Context, _, runID string) (*domain.ReportScheduleRun, error) {
	if run, ok := f.runs[runID]; ok {
		copied := *run
		return &copied, nil
	}
	return nil, domain.ErrNotFound
}

func (f *fakeScheduleRepo) EnqueueDueSchedules(context.Context, time.Time, int) (int, error) {
	return 0, nil
}

func (f *fakeScheduleRepo) ClaimPendingRuns(context.Context, time.Time, int) ([]*domain.ReportScheduleRun, error) {
	return nil, nil
}

func (f *fakeScheduleRepo) CompleteRunSuccess(context.Context, string, domain.RunCompletion) error {
	return nil
}

func (f *fakeScheduleRepo) CompleteRunFailure(context.Context, string, string, time.Time) error {
	return nil
}

func (f *fakeScheduleRepo) RecoverStaleRuns(context.Context, time.Time, time.Time) (int, error) {
	return 0, nil
}

func (f *fakeScheduleRepo) PruneRuns(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}

type fakeReadCloser struct {
	*bytes.Reader
	closed bool
}

func (r *fakeReadCloser) Close() error {
	r.closed = true
	return nil
}

type fakeStore struct {
	objects    map[string][]byte
	getErr     error
	lastReader *fakeReadCloser
}

func (s *fakeStore) Put(_ context.Context, key string, reader io.Reader, _ int64, _ string) error {
	data, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	if s.objects == nil {
		s.objects = make(map[string][]byte)
	}
	s.objects[key] = data
	return nil
}

func (s *fakeStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	data, ok := s.objects[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", storage.ErrNotFound, key)
	}
	reader := &fakeReadCloser{Reader: bytes.NewReader(data)}
	s.lastReader = reader
	return reader, nil
}

func (s *fakeStore) Delete(_ context.Context, key string) error {
	delete(s.objects, key)
	return nil
}

type fakeAuditRepo struct {
	entries []*systemdomain.AuditLog
	err     error
}

func (r *fakeAuditRepo) Create(_ context.Context, entry *systemdomain.AuditLog) error {
	if r.err != nil {
		return r.err
	}
	r.entries = append(r.entries, entry)
	return nil
}

func (r *fakeAuditRepo) List(context.Context, string, int, int) ([]*systemdomain.AuditLog, int, error) {
	return nil, 0, nil
}

type fakeDashboardRepo struct {
	metrics  *domain.DashboardMetrics
	err      error
	called   bool
	query    domain.DashboardQuery
	tenantID string
}

func (r *fakeDashboardRepo) DashboardMetrics(
	_ context.Context,
	_ scope.Filter,
	tenantID string,
	query domain.DashboardQuery,
	_ time.Time,
) (*domain.DashboardMetrics, error) {
	r.called = true
	r.query = query
	r.tenantID = tenantID
	if r.err != nil {
		return nil, r.err
	}
	return r.metrics, nil
}

// ---- tests ----

func TestRegisterOperationsRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterOperations(engine.Group("/api/v1"), nil, nil, nil, nil, nil, nil)

	got := make(map[string]bool)
	for _, route := range engine.Routes() {
		got[route.Method+" "+route.Path] = true
	}
	expected := []string{
		"GET /api/v1/report-views",
		"POST /api/v1/report-views",
		"PUT /api/v1/report-views/:id",
		"DELETE /api/v1/report-views/:id",
		"GET /api/v1/report-schedules",
		"POST /api/v1/report-schedules",
		"GET /api/v1/report-schedules/:id",
		"PUT /api/v1/report-schedules/:id",
		"DELETE /api/v1/report-schedules/:id",
		"POST /api/v1/report-schedules/:id/run-now",
		"GET /api/v1/report-schedules/:id/runs",
		"GET /api/v1/report-runs/:id/download",
		"GET /api/v1/dashboard/summary",
	}
	for _, route := range expected {
		if !got[route] {
			t.Errorf("missing route %s", route)
		}
	}
	if len(got) != len(expected) {
		t.Errorf("registered %d routes, want %d: %v", len(got), len(expected), got)
	}
}

func TestRegisterOperationsRoutePermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v1")
	RegisterOperations(group, nil, nil, nil, nil, nil, nil)

	// No actor context: routes requiring report.read reject with 401 before
	// touching the (nil) services.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/report-views"},
		{http.MethodPost, "/api/v1/report-schedules"},
		{http.MethodGet, "/api/v1/report-schedules/" + testUserID + "/runs"},
		{http.MethodGet, "/api/v1/report-runs/" + testUserID + "/download"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, nil)
		engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// Actor without report.read/report.export: read-only user can list views
	// (service is nil so skip authorized execution) but cannot POST schedules.
	noPermEngine := gin.New()
	noPermEngine.Use(func(c *gin.Context) {
		actor := auth.Actor{UserID: testUserID, TenantID: testTenantID}
		ctx := auth.WithActor(c.Request.Context(), actor)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	RegisterOperations(noPermEngine.Group("/api/v1"), nil, nil, nil, nil, nil, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/report-views"},
		{http.MethodPost, "/api/v1/report-schedules"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, nil)
		noPermEngine.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s status = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
}

func TestHandleReportingErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name       string
		err        error
		status     int
		code       string
		message    string
		msgContain bool
	}{
		{name: "invalid input", err: fmt.Errorf("%w: name", domain.ErrInvalidInput), status: http.StatusBadRequest, code: httpx.CodeBadRequest, message: "invalid report input: name"},
		{name: "report not found", err: domain.ErrReportNotFound, status: http.StatusNotFound, code: httpx.CodeNotFound, message: "report not found"},
		{name: "resource not found", err: domain.ErrNotFound, status: http.StatusNotFound, code: httpx.CodeNotFound, message: "resource not found"},
		{name: "forbidden", err: domain.ErrForbidden, status: http.StatusForbidden, code: httpx.CodeForbidden, message: "forbidden"},
		{name: "conflict", err: fmt.Errorf("%w: duplicate name", domain.ErrConflict), status: http.StatusConflict, code: "CONFLICT", message: "report conflict: duplicate name"},
		{name: "export too large", err: domain.ErrExportTooLarge, status: http.StatusBadRequest, code: "REPORT_EXPORT_TOO_LARGE", message: "report export exceeds 50000 rows"},
		{name: "internal", err: errors.New("secret sql failure"), status: http.StatusInternalServerError, code: httpx.CodeInternal, message: "internal server error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newTestContext(t, http.MethodGet, "/api/v1/test", "", nil)
			h := &Handler{log: discardLogger()}
			h.handleError(c, tc.err)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body.String())
			}
			env := decodeEnvelope(t, rec)
			if env.Code != tc.code {
				t.Errorf("code = %q, want %q", env.Code, tc.code)
			}
			if env.Message != tc.message {
				t.Errorf("message = %q, want %q", env.Message, tc.message)
			}
			if tc.name == "internal" && strings.Contains(rec.Body.String(), "secret sql failure") {
				t.Errorf("internal error leaked details: %s", rec.Body.String())
			}
		})
	}

	// OpsHandler uses the same mapping.
	c, rec := newTestContext(t, http.MethodGet, "/api/v1/test", "", nil)
	ops := &OpsHandler{log: discardLogger()}
	ops.handleError(c, fmt.Errorf("%w: duplicate", domain.ErrConflict))
	if rec.Code != http.StatusConflict {
		t.Fatalf("ops conflict status = %d, want 409", rec.Code)
	}
	if env := decodeEnvelope(t, rec); env.Code != "CONFLICT" {
		t.Errorf("ops conflict code = %q, want CONFLICT", env.Code)
	}
}

func TestParsePathID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	valid := "12345678-1234-4123-8123-1234567890ab"
	cases := []struct {
		name  string
		raw   string
		want  string
		valid bool
	}{
		{name: "lowercase", raw: valid, want: valid, valid: true},
		{name: "uppercase with spaces", raw: "  " + strings.ToUpper(valid) + " ", want: valid, valid: true},
		{name: "no hyphens", raw: strings.ReplaceAll(valid, "-", ""), want: valid, valid: true},
		{name: "invalid text", raw: "not-a-uuid", valid: false},
		{name: "empty", raw: "", valid: false},
		{name: "traversal", raw: "../../etc/passwd", valid: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newTestContext(t, http.MethodGet, "/x", "", nil)
			c.Params = gin.Params{{Key: "id", Value: tc.raw}}
			got, ok := parsePathID(c)
			if ok != tc.valid {
				t.Fatalf("parsePathID(%q) ok = %v, want %v", tc.raw, ok, tc.valid)
			}
			if tc.valid {
				if got != tc.want {
					t.Fatalf("parsePathID(%q) = %q, want %q", tc.raw, got, tc.want)
				}
				return
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			env := decodeEnvelope(t, rec)
			if env.Code != httpx.CodeBadRequest || env.Message != "invalid id" {
				t.Fatalf("envelope = %+v, want BAD_REQUEST/invalid id", env)
			}
		})
	}
}

func TestPathIDHandlersRejectInvalidUUIDBeforeService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &OpsHandler{log: discardLogger()}
	handlers := map[string]func(*gin.Context){
		"updateView":     h.updateView,
		"deleteView":     h.deleteView,
		"getSchedule":    h.getSchedule,
		"updateSchedule": h.updateSchedule,
		"deleteSchedule": h.deleteSchedule,
		"runSchedule":    h.runSchedule,
		"listRuns":       h.listRuns,
		"downloadRun":    h.downloadRun,
	}
	for name, handler := range handlers {
		t.Run(name, func(t *testing.T) {
			c, rec := newTestContext(t, http.MethodPost, "/api/v1/x/bad-id?page_size=bad", `{"name":"x"}`, nil)
			c.Params = gin.Params{{Key: "id", Value: "bad-id"}}
			handler(c)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			env := decodeEnvelope(t, rec)
			if env.Code != httpx.CodeBadRequest || env.Message != "invalid id" {
				t.Fatalf("envelope = %+v, want BAD_REQUEST/invalid id", env)
			}
		})
	}
}

func TestDecodeJSONBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("valid view request", func(t *testing.T) {
		c, _ := newTestContext(t, http.MethodPost, "/", `{
			"name": "My view",
			"report_key": "sales-summary",
			"params": {"customer_id": "abc"},
			"is_shared": true
		}`, nil)
		var req viewRequest
		if err := decodeJSONBody(c, &req); err != nil {
			t.Fatalf("decodeJSONBody() error = %v", err)
		}
		if req.Name != "My view" || req.ReportKey != "sales-summary" || req.Params["customer_id"] != "abc" || !req.IsShared {
			t.Fatalf("decoded request = %+v", req)
		}
		input := req.input()
		if input.Name != req.Name || input.ReportKey != req.ReportKey || input.Params["customer_id"] != "abc" || !input.IsShared {
			t.Fatalf("viewRequest.input() = %+v", input)
		}
	})

	t.Run("schedule pointer fields", func(t *testing.T) {
		c, _ := newTestContext(t, http.MethodPost, "/", `{
			"name": "Daily",
			"report_key": "inventory-transactions",
			"params": {"warehouse_id": "w-1"},
			"format": "csv",
			"frequency": "weekly",
			"hour": 8,
			"minute": 30,
			"day_of_week": 2,
			"enabled": false
		}`, nil)
		var req scheduleRequest
		if err := decodeJSONBody(c, &req); err != nil {
			t.Fatalf("decodeJSONBody() error = %v", err)
		}
		if req.Hour == nil || *req.Hour != 8 || req.Minute == nil || *req.Minute != 30 {
			t.Fatalf("hour/minute = %v/%v, want 8/30", req.Hour, req.Minute)
		}
		if req.DayOfWeek == nil || *req.DayOfWeek != 2 || req.DayOfMonth != nil {
			t.Fatalf("day fields = %v/%v, want 2/nil", req.DayOfWeek, req.DayOfMonth)
		}
		if req.Enabled == nil || *req.Enabled {
			t.Fatalf("enabled = %v, want false", req.Enabled)
		}
		input := req.input()
		if input.Hour == nil || *input.Hour != 8 || input.DayOfWeek == nil || *input.DayOfWeek != 2 || input.Enabled == nil || *input.Enabled {
			t.Fatalf("scheduleRequest.input() = %+v", input)
		}
	})

	t.Run("missing hour stays nil", func(t *testing.T) {
		c, _ := newTestContext(t, http.MethodPost, "/", `{"name":"n","report_key":"inventory-transactions","format":"csv","frequency":"daily","minute":0}`, nil)
		var req scheduleRequest
		if err := decodeJSONBody(c, &req); err != nil {
			t.Fatalf("decodeJSONBody() error = %v", err)
		}
		if req.Hour != nil {
			t.Fatalf("hour = %v, want nil", *req.Hour)
		}
	})

	failures := map[string]string{
		"unknown field":     `{"name":"x","report_key":"sales-summary","extra":1}`,
		"invalid json":      `{`,
		"params not object": `{"name":"x","report_key":"sales-summary","params":["a"]}`,
		"params non-string": `{"name":"x","report_key":"sales-summary","params":{"customer_id":123}}`,
		"trailing value":    `{"name":"x"}{"name":"y"}`,
		"wrong type":        `{"name":123}`,
	}
	for name, body := range failures {
		t.Run(name, func(t *testing.T) {
			c, _ := newTestContext(t, http.MethodPost, "/", body, nil)
			var req viewRequest
			if err := decodeJSONBody(c, &req); err == nil {
				t.Fatalf("decodeJSONBody(%s) expected error", body)
			}
		})
	}
}

func TestParsePagination(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		query      string
		wantPage   int
		wantSize   int
		wantErrMsg string
	}{
		{query: "", wantPage: 1, wantSize: 20},
		{query: "page=3&page_size=50", wantPage: 3, wantSize: 50},
		{query: "page=1&page_size=200", wantPage: 1, wantSize: 200},
		{query: "page=0", wantErrMsg: "invalid page"},
		{query: "page=-1", wantErrMsg: "invalid page"},
		{query: "page=abc", wantErrMsg: "invalid page"},
		{query: "page_size=0", wantErrMsg: "invalid page_size"},
		{query: "page_size=-5", wantErrMsg: "invalid page_size"},
		{query: "page_size=201", wantErrMsg: "invalid page_size"},
		{query: "page_size=abc", wantErrMsg: "invalid page_size"},
		{query: "page_size=", wantErrMsg: "invalid page_size"},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			c, _ := newTestContext(t, http.MethodGet, "/x?"+tc.query, "", nil)
			page, pageSize, err := parsePagination(c)
			if tc.wantErrMsg != "" {
				if err == nil || err.Error() != tc.wantErrMsg {
					t.Fatalf("parsePagination() error = %v, want %q", err, tc.wantErrMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("parsePagination() error = %v", err)
			}
			if page != tc.wantPage || pageSize != tc.wantSize {
				t.Fatalf("parsePagination() = %d/%d, want %d/%d", page, pageSize, tc.wantPage, tc.wantSize)
			}
		})
	}
}

func TestRequestParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := newTestContext(t, http.MethodGet, "/api/v1/reports/x/data?a=1&a=2&b=", "", nil)
	params := requestParams(c)
	if len(params) != 2 || params["a"] != "1" || params["b"] != "" {
		t.Fatalf("requestParams() = %v", params)
	}
}

func TestListRunsHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	scheduleID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	repo := &fakeScheduleRepo{schedules: map[string]*domain.ReportSchedule{
		scheduleID: {
			ID: scheduleID, TenantID: testTenantID, OwnerID: testUserID,
			Name: "s", ReportKey: "inventory-transactions", Format: "csv", Enabled: true,
		},
	}}
	h := &OpsHandler{
		schedules: app.NewScheduleService(repo, nil, discardLogger()),
		log:       discardLogger(),
	}
	ctx := actorContext(testActor())

	t.Run("empty items encode as array and pagination is forwarded", func(t *testing.T) {
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/report-schedules/"+scheduleID+"/runs?page=2&page_size=5", "", ctx)
		c.Params = gin.Params{{Key: "id", Value: strings.ToUpper(scheduleID)}}
		h.listRuns(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		env := decodeEnvelope(t, rec)
		if env.Code != "OK" {
			t.Fatalf("code = %q, want OK", env.Code)
		}
		if !strings.Contains(string(env.Data), `"items":[]`) {
			t.Fatalf("response items must be [], got %s", env.Data)
		}
		var data struct {
			Items    []json.RawMessage `json:"items"`
			Total    int               `json:"total"`
			Page     int               `json:"page"`
			PageSize int               `json:"page_size"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if data.Items == nil || len(data.Items) != 0 || data.Total != 0 || data.Page != 2 || data.PageSize != 5 {
			t.Fatalf("data = %+v", data)
		}
		if repo.listRunsOffset != 5 || repo.listRunsLimit != 5 {
			t.Fatalf("repo pagination = offset %d limit %d, want 5/5", repo.listRunsOffset, repo.listRunsLimit)
		}
	})

	t.Run("invalid page size returns 400 before service", func(t *testing.T) {
		repo.listRunsOffset, repo.listRunsLimit = -1, -1
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/report-schedules/"+scheduleID+"/runs?page_size=201", "", ctx)
		c.Params = gin.Params{{Key: "id", Value: scheduleID}}
		h.listRuns(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeBadRequest || env.Message != "invalid page_size" {
			t.Fatalf("envelope = %+v", env)
		}
		if repo.listRunsOffset != -1 || repo.listRunsLimit != -1 {
			t.Fatal("service was called for invalid pagination")
		}
	})

	t.Run("unknown schedule returns 404 NOT_FOUND", func(t *testing.T) {
		unknownID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/report-schedules/"+unknownID+"/runs", "", ctx)
		c.Params = gin.Params{{Key: "id", Value: unknownID}}
		h.listRuns(c)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeNotFound || env.Message != "resource not found" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("repository error maps to 500", func(t *testing.T) {
		repo.listRunsErr = errors.New("db unavailable")
		defer func() { repo.listRunsErr = nil }()
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/report-schedules/"+scheduleID+"/runs", "", ctx)
		c.Params = gin.Params{{Key: "id", Value: scheduleID}}
		h.listRuns(c)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeInternal {
			t.Fatalf("envelope = %+v", env)
		}
	})
}

func TestDownloadRunHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	runID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	scheduleID := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	storageKey := "tenant/" + testTenantID + "/reports/" + scheduleID + "/" + runID + ".csv"
	content := []byte("material_code,quantity\nMAT-001,5.000000\n")
	contentType := "text/csv; charset=utf-8"
	filename := "report-inventory-balance-20261231.csv"
	size := int64(len(content))

	makeRun := func() *domain.ReportScheduleRun {
		contentTypeCopy := contentType
		filenameCopy := filename
		sizeCopy := size
		return &domain.ReportScheduleRun{
			ID: runID, TenantID: testTenantID, ScheduleID: scheduleID, OwnerID: testUserID,
			ReportKey: "inventory-balance", Format: "csv",
			Trigger: domain.TriggerManual, Status: domain.RunSucceeded,
			StorageKey: storageKey, ContentType: &contentTypeCopy, Filename: &filenameCopy, SizeBytes: &sizeCopy,
		}
	}
	newHandler := func(run *domain.ReportScheduleRun, store *fakeStore) *OpsHandler {
		repo := &fakeScheduleRepo{runs: map[string]*domain.ReportScheduleRun{}}
		if run != nil {
			repo.runs[runID] = run
		}
		return &OpsHandler{
			schedules: app.NewScheduleService(repo, store, discardLogger()),
			store:     store,
			log:       discardLogger(),
		}
	}
	runRequest := func(t *testing.T, h *OpsHandler, id string) *httptest.ResponseRecorder {
		t.Helper()
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/report-runs/"+id+"/download", "", actorContext(testActor()))
		c.Params = gin.Params{{Key: "id", Value: id}}
		h.downloadRun(c)
		return rec
	}

	t.Run("streams file with download headers and normalizes id", func(t *testing.T) {
		store := &fakeStore{objects: map[string][]byte{storageKey: content}}
		h := newHandler(makeRun(), store)
		rec := runRequest(t, h, strings.ToUpper(runID))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != contentType {
			t.Errorf("Content-Type = %q, want %q", got, contentType)
		}
		wantDisposition := `attachment; filename="` + filename + `"`
		if got := rec.Header().Get("Content-Disposition"); got != wantDisposition {
			t.Errorf("Content-Disposition = %q, want %q", got, wantDisposition)
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(content)) {
			t.Errorf("Content-Length = %q, want %d", got, len(content))
		}
		if !bytes.Equal(rec.Body.Bytes(), content) {
			t.Errorf("body = %q, want %q", rec.Body.Bytes(), content)
		}
		if store.lastReader == nil || !store.lastReader.closed {
			t.Error("storage reader was not closed")
		}
	})

	t.Run("missing storage object returns 404 JSON envelope", func(t *testing.T) {
		store := &fakeStore{}
		h := newHandler(makeRun(), store)
		rec := runRequest(t, h, runID)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		if env.Code != httpx.CodeNotFound || env.Message != "report file not available" {
			t.Fatalf("envelope = %+v", env)
		}
		if rec.Header().Get("Content-Disposition") != "" {
			t.Errorf("Content-Disposition must not be set on error: %q", rec.Header().Get("Content-Disposition"))
		}
	})

	t.Run("storage failure returns 500 without leaking details", func(t *testing.T) {
		store := &fakeStore{getErr: errors.New("disk read failure")}
		h := newHandler(makeRun(), store)
		rec := runRequest(t, h, runID)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		if env.Code != httpx.CodeInternal || env.Message != "internal server error" {
			t.Fatalf("envelope = %+v", env)
		}
		if strings.Contains(rec.Body.String(), "disk read failure") {
			t.Errorf("response leaked storage error: %s", rec.Body.String())
		}
	})

	t.Run("unknown run returns 404", func(t *testing.T) {
		store := &fakeStore{}
		h := newHandler(makeRun(), store)
		unknownID := "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
		rec := runRequest(t, h, unknownID)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeNotFound || env.Message != "resource not found" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("non-owner run returns 404", func(t *testing.T) {
		run := makeRun()
		run.OwnerID = testOtherID
		store := &fakeStore{objects: map[string][]byte{storageKey: content}}
		h := newHandler(run, store)
		rec := runRequest(t, h, runID)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeNotFound || env.Message != "resource not found" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("falls back to octet-stream and report format filename", func(t *testing.T) {
		run := makeRun()
		run.ContentType = nil
		run.Filename = nil
		run.SizeBytes = nil
		store := &fakeStore{objects: map[string][]byte{storageKey: content}}
		h := newHandler(run, store)
		rec := runRequest(t, h, runID)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("Content-Type = %q, want application/octet-stream", got)
		}
		if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="report.csv"` {
			t.Errorf("Content-Disposition = %q", got)
		}
		if got := rec.Header().Get("Content-Length"); got != "" {
			t.Errorf("Content-Length = %q, want empty", got)
		}
	})
}

func TestViewHandlersAndAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	actor := testActor()

	t.Run("create view returns 201 and records sanitized audit", func(t *testing.T) {
		repo := &fakeViewRepo{}
		auditRepo := &fakeAuditRepo{}
		h := &OpsHandler{
			views: app.NewViewService(repo),
			audit: systemapp.NewAuditService(auditRepo),
			log:   discardLogger(),
		}
		body := `{"name":" 我的销售视图 ","report_key":"sales-summary","params":{"customer_id":" AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA "},"is_shared":true}`
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-views", body, actorContext(actor))
		c.Request.Header.Set("User-Agent", "handler-test")
		c.Set(httpmw.RequestIDKey, "req-123")
		h.createView(c)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", rec.Code, rec.Body.String())
		}
		env := decodeEnvelope(t, rec)
		if env.Code != "OK" {
			t.Fatalf("code = %q, want OK", env.Code)
		}
		var view domain.ReportView
		if err := json.Unmarshal(env.Data, &view); err != nil {
			t.Fatalf("decode view: %v", err)
		}
		if view.ID == "" || view.Name != "我的销售视图" || view.ReportKey != "sales-summary" ||
			view.Params["customer_id"] != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" || len(view.Params) != 1 ||
			!view.IsShared || !view.IsOwner || view.OwnerID != testUserID {
			t.Fatalf("view = %+v", view)
		}
		if len(auditRepo.entries) != 1 {
			t.Fatalf("audit entries = %d, want 1", len(auditRepo.entries))
		}
		entry := auditRepo.entries[0]
		if entry.Action != "report.view.create" || entry.ResourceType != "report_view" || entry.ResourceID != view.ID {
			t.Errorf("audit entry = %+v", entry)
		}
		if entry.TenantID != testTenantID || entry.UserID != testUserID || entry.RequestID != "req-123" || entry.UserAgent != "handler-test" {
			t.Errorf("audit metadata = %+v", entry)
		}
		var after map[string]any
		if err := json.Unmarshal(entry.AfterData, &after); err != nil {
			t.Fatalf("decode audit after: %v", err)
		}
		for _, key := range []string{"id", "name", "report_key", "params", "is_shared"} {
			if _, ok := after[key]; !ok {
				t.Errorf("audit after missing key %q: %v", key, after)
			}
		}
		if len(after) != 5 {
			t.Errorf("audit after keys = %v, want exactly the sanitized view fields", after)
		}
		if after["id"] != view.ID || after["name"] != "我的销售视图" || after["report_key"] != "sales-summary" || after["is_shared"] != true {
			t.Errorf("audit after = %v", after)
		}
		params, ok := after["params"].(map[string]any)
		if !ok || params["customer_id"] != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" || len(params) != 1 {
			t.Errorf("audit params = %v", after["params"])
		}
	})

	t.Run("list views encodes empty slice as array and passes report_key filter", func(t *testing.T) {
		repo := &fakeViewRepo{listResult: nil}
		h := &OpsHandler{views: app.NewViewService(repo), log: discardLogger()}
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/report-views?report_key=sales-summary", "", actorContext(actor))
		h.listViews(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		if !strings.Contains(string(env.Data), `"items":[]`) {
			t.Fatalf("items must be [], got %s", env.Data)
		}
		if repo.listKey != "sales-summary" {
			t.Errorf("repo report_key = %q, want sales-summary", repo.listKey)
		}
	})

	t.Run("duplicate view returns 409 CONFLICT", func(t *testing.T) {
		repo := &fakeViewRepo{createErr: fmt.Errorf("%w: duplicate name", domain.ErrConflict)}
		h := &OpsHandler{views: app.NewViewService(repo), log: discardLogger()}
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-views", `{"name":"v","report_key":"sales-summary"}`, actorContext(actor))
		h.createView(c)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		if env.Code != "CONFLICT" || !strings.Contains(env.Message, "duplicate name") {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("invalid report key and invalid body return 400", func(t *testing.T) {
		repo := &fakeViewRepo{}
		h := &OpsHandler{views: app.NewViewService(repo), log: discardLogger()}
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-views", `{"name":"v","report_key":"unknown-report"}`, actorContext(actor))
		h.createView(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("unknown report_key status = %d, want 400", rec.Code)
		}
		if env := decodeEnvelope(t, rec); !strings.Contains(env.Message, "report_key") {
			t.Fatalf("message = %q, want report_key detail", env.Message)
		}

		c, rec = newTestContext(t, http.MethodPost, "/api/v1/report-views", `{"name":"v","report_key":"sales-summary","bogus":1}`, actorContext(actor))
		h.createView(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("unknown field status = %d, want 400", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeBadRequest || env.Message != "invalid request body" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("shared view update by non-owner returns 403 and private returns 404", func(t *testing.T) {
		shared := &domain.ReportView{
			ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", TenantID: testTenantID, OwnerID: testOtherID,
			Name: "shared", ReportKey: "sales-summary", Params: map[string]string{}, IsShared: true,
		}
		private := &domain.ReportView{
			ID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", TenantID: testTenantID, OwnerID: testOtherID,
			Name: "private", ReportKey: "sales-summary", Params: map[string]string{}, IsShared: false,
		}
		repo := &fakeViewRepo{views: map[string]*domain.ReportView{shared.ID: shared, private.ID: private}}
		h := &OpsHandler{views: app.NewViewService(repo), log: discardLogger()}
		body := `{"name":"changed","report_key":"sales-summary"}`

		c, rec := newTestContext(t, http.MethodPut, "/api/v1/report-views/"+shared.ID, body, actorContext(actor))
		c.Params = gin.Params{{Key: "id", Value: shared.ID}}
		h.updateView(c)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("shared update status = %d, want 403", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeForbidden || env.Message != "forbidden" {
			t.Fatalf("envelope = %+v", env)
		}

		c, rec = newTestContext(t, http.MethodDelete, "/api/v1/report-views/"+private.ID, "", actorContext(actor))
		c.Params = gin.Params{{Key: "id", Value: private.ID}}
		h.deleteView(c)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("private delete status = %d, want 404", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeNotFound || env.Message != "resource not found" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("audit failures do not fail create or delete responses", func(t *testing.T) {
		repo := &fakeViewRepo{}
		h := &OpsHandler{
			views: app.NewViewService(repo),
			audit: systemapp.NewAuditService(&fakeAuditRepo{err: errors.New("audit down")}),
			log:   discardLogger(),
		}
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-views", `{"name":"v","report_key":"sales-summary"}`, actorContext(actor))
		h.createView(c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create status = %d, want 201 despite audit failure", rec.Code)
		}
		var view domain.ReportView
		if err := json.Unmarshal(decodeEnvelope(t, rec).Data, &view); err != nil {
			t.Fatalf("decode view: %v", err)
		}

		c, rec = newTestContext(t, http.MethodDelete, "/api/v1/report-views/"+view.ID, "", actorContext(actor))
		c.Params = gin.Params{{Key: "id", Value: view.ID}}
		h.deleteView(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("delete status = %d, want 200", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		var data map[string]string
		if err := json.Unmarshal(env.Data, &data); err != nil || data["id"] != view.ID {
			t.Fatalf("delete data = %s, err = %v", env.Data, err)
		}
	})
}

func TestScheduleHandlersAndAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	actor := testActor()

	t.Run("create schedule returns 201 with computed next run and audit", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		auditRepo := &fakeAuditRepo{}
		h := &OpsHandler{
			schedules: app.NewScheduleService(repo, nil, discardLogger()),
			audit:     systemapp.NewAuditService(auditRepo),
			log:       discardLogger(),
		}
		body := `{"name":"每日库存流水","report_key":"inventory-transactions","format":"CSV ","frequency":"daily","hour":8,"minute":30}`
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-schedules", body, actorContext(actor))
		c.Set(httpmw.RequestIDKey, "req-sched")
		h.createSchedule(c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201 (body %s)", rec.Code, rec.Body.String())
		}
		env := decodeEnvelope(t, rec)
		if env.Code != "OK" {
			t.Fatalf("code = %q, want OK", env.Code)
		}
		var schedule domain.ReportSchedule
		if err := json.Unmarshal(env.Data, &schedule); err != nil {
			t.Fatalf("decode schedule: %v", err)
		}
		if schedule.ID == "" || schedule.Name != "每日库存流水" || schedule.ReportKey != "inventory-transactions" ||
			schedule.Format != "csv" || schedule.Frequency != domain.FrequencyDaily ||
			schedule.Hour != 8 || schedule.Minute != 30 || !schedule.Enabled ||
			schedule.DayOfWeek != nil || schedule.DayOfMonth != nil || schedule.NextRunAt == nil ||
			schedule.OwnerID != testUserID || schedule.Params == nil {
			t.Fatalf("schedule = %+v", schedule)
		}
		if len(auditRepo.entries) != 1 {
			t.Fatalf("audit entries = %d, want 1", len(auditRepo.entries))
		}
		entry := auditRepo.entries[0]
		if entry.Action != "report.schedule.create" || entry.ResourceType != "report_schedule" || entry.ResourceID != schedule.ID {
			t.Errorf("audit entry = %+v", entry)
		}
		var after map[string]any
		if err := json.Unmarshal(entry.AfterData, &after); err != nil {
			t.Fatalf("decode audit after: %v", err)
		}
		for _, key := range []string{
			"id", "name", "report_key", "params", "format", "frequency",
			"hour", "minute", "day_of_week", "day_of_month", "enabled", "next_run_at",
		} {
			if _, ok := after[key]; !ok {
				t.Errorf("audit after missing key %q: %v", key, after)
			}
		}
		if len(after) != 12 {
			t.Errorf("audit after keys = %v, want 12 schedule fields", after)
		}
		if after["format"] != "csv" || after["frequency"] != "daily" || after["enabled"] != true ||
			after["hour"] != float64(8) || after["minute"] != float64(30) ||
			after["day_of_week"] != nil || after["day_of_month"] != nil || after["next_run_at"] == nil {
			t.Errorf("audit after = %v", after)
		}
	})

	t.Run("missing hour returns 400 with field detail and no audit", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		auditRepo := &fakeAuditRepo{}
		h := &OpsHandler{
			schedules: app.NewScheduleService(repo, nil, discardLogger()),
			audit:     systemapp.NewAuditService(auditRepo),
			log:       discardLogger(),
		}
		body := `{"name":"n","report_key":"inventory-transactions","format":"csv","frequency":"daily","minute":0}`
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-schedules", body, actorContext(actor))
		h.createSchedule(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		if env.Code != httpx.CodeBadRequest || !strings.Contains(env.Message, "hour") {
			t.Fatalf("envelope = %+v", env)
		}
		if len(auditRepo.entries) != 0 {
			t.Fatalf("audit entries = %d, want 0", len(auditRepo.entries))
		}
	})

	t.Run("run now returns 202 and records run audit", func(t *testing.T) {
		scheduleID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		repo := &fakeScheduleRepo{schedules: map[string]*domain.ReportSchedule{
			scheduleID: {
				ID: scheduleID, TenantID: testTenantID, OwnerID: testUserID,
				Name: "s", ReportKey: "inventory-transactions", Format: "csv",
				Frequency: domain.FrequencyDaily, Hour: 8, Minute: 30, Enabled: false,
				Params: map[string]string{},
			},
		}}
		auditRepo := &fakeAuditRepo{}
		h := &OpsHandler{
			schedules: app.NewScheduleService(repo, nil, discardLogger()),
			audit:     systemapp.NewAuditService(auditRepo),
			log:       discardLogger(),
		}
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-schedules/"+scheduleID+"/run-now", "", actorContext(actor))
		c.Params = gin.Params{{Key: "id", Value: strings.ToUpper(scheduleID)}}
		h.runSchedule(c)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202 (body %s)", rec.Code, rec.Body.String())
		}
		env := decodeEnvelope(t, rec)
		if env.Code != "OK" || env.Message != "accepted" {
			t.Fatalf("envelope = %+v", env)
		}
		var run domain.ReportScheduleRun
		if err := json.Unmarshal(env.Data, &run); err != nil {
			t.Fatalf("decode run: %v", err)
		}
		if run.ID == "" || run.ScheduleID != scheduleID || run.Trigger != domain.TriggerManual ||
			run.Status != domain.RunPending || run.Format != "csv" || run.ReportKey != "inventory-transactions" ||
			run.ScheduledFor != nil || run.OwnerID != testUserID {
			t.Fatalf("run = %+v", run)
		}
		if repo.lastCreateRun == nil || repo.lastCreateRun.ID != run.ID {
			t.Fatalf("repo CreateRun not called with run: %+v", repo.lastCreateRun)
		}
		if len(auditRepo.entries) != 1 {
			t.Fatalf("audit entries = %d, want 1", len(auditRepo.entries))
		}
		entry := auditRepo.entries[0]
		if entry.Action != "report.schedule.run" || entry.ResourceType != "report_schedule" || entry.ResourceID != scheduleID {
			t.Errorf("audit entry = %+v", entry)
		}
		var after map[string]any
		if err := json.Unmarshal(entry.AfterData, &after); err != nil {
			t.Fatalf("decode audit after: %v", err)
		}
		if len(after) != 3 || after["run_id"] != run.ID || after["schedule_id"] != scheduleID || after["trigger"] != "manual" {
			t.Errorf("audit after = %v", after)
		}
	})

	t.Run("run now for unknown schedule returns 404", func(t *testing.T) {
		unknownID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		h := &OpsHandler{
			schedules: app.NewScheduleService(&fakeScheduleRepo{}, nil, discardLogger()),
			log:       discardLogger(),
		}
		c, rec := newTestContext(t, http.MethodPost, "/api/v1/report-schedules/"+unknownID+"/run-now", "", actorContext(actor))
		c.Params = gin.Params{{Key: "id", Value: unknownID}}
		h.runSchedule(c)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		if env := decodeEnvelope(t, rec); env.Code != httpx.CodeNotFound || env.Message != "resource not found" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("delete schedule returns id and records audit", func(t *testing.T) {
		scheduleID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
		repo := &fakeScheduleRepo{schedules: map[string]*domain.ReportSchedule{
			scheduleID: {ID: scheduleID, TenantID: testTenantID, OwnerID: testUserID, Name: "s"},
		}}
		auditRepo := &fakeAuditRepo{}
		h := &OpsHandler{
			schedules: app.NewScheduleService(repo, &fakeStore{}, discardLogger()),
			audit:     systemapp.NewAuditService(auditRepo),
			log:       discardLogger(),
		}
		c, rec := newTestContext(t, http.MethodDelete, "/api/v1/report-schedules/"+scheduleID, "", actorContext(actor))
		c.Params = gin.Params{{Key: "id", Value: scheduleID}}
		h.deleteSchedule(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		env := decodeEnvelope(t, rec)
		var data map[string]string
		if err := json.Unmarshal(env.Data, &data); err != nil || data["id"] != scheduleID {
			t.Fatalf("data = %s, err = %v", env.Data, err)
		}
		if len(auditRepo.entries) != 1 {
			t.Fatalf("audit entries = %d, want 1", len(auditRepo.entries))
		}
		entry := auditRepo.entries[0]
		if entry.Action != "report.schedule.delete" || entry.ResourceType != "report_schedule" || entry.ResourceID != scheduleID {
			t.Errorf("audit entry = %+v", entry)
		}
		var after map[string]any
		if err := json.Unmarshal(entry.AfterData, &after); err != nil || len(after) != 1 || after["id"] != scheduleID {
			t.Errorf("audit after = %s, err = %v", entry.AfterData, err)
		}
	})
}

func TestDashboardSummaryHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	metrics := &domain.DashboardMetrics{
		SalesOrderCount: 3, SalesOrderBaseTotal: "1200.0000",
		PurchaseOrderCount: 2, PurchaseOrderBaseTotal: "800.0000",
		InventoryMaterialCount: 12, InventoryTotalValue: "345.6789",
		AlertOpenCount: 2,
		AROutstanding:  "100.0000",
		APOutstanding:  "50.0000",
		ReceiptCount:   4,
		ReceiptsBase:   "560.0000",
		PaymentCount:   1,
		PaymentsBase:   "20.0000",
	}

	t.Run("returns only permitted sections and nulls the rest", func(t *testing.T) {
		repo := &fakeDashboardRepo{metrics: metrics}
		h := &OpsHandler{dashboard: app.NewDashboardService(repo), log: discardLogger()}
		actor := auth.Actor{
			UserID: testUserID, TenantID: testTenantID, OrgID: testOrgID,
			Permissions: []string{"report.read", "sales.order.read"},
		}
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/dashboard/summary", "", actorContext(actor))
		h.dashboardSummary(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		env := decodeEnvelope(t, rec)
		if env.Code != "OK" {
			t.Fatalf("code = %q, want OK", env.Code)
		}
		var data map[string]any
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		sales, ok := data["sales_orders"].(map[string]any)
		if !ok || sales["count"] != float64(3) || sales["base_total"] != "1200.0000" {
			t.Fatalf("sales_orders = %v", data["sales_orders"])
		}
		for _, key := range []string{"purchase_orders", "inventory", "inventory_alerts", "finance"} {
			if value, exists := data[key]; !exists || value != nil {
				t.Errorf("%s = %v (exists=%v), want null", key, value, exists)
			}
		}
		if data["month"] == "" || data["generated_at"] == "" {
			t.Errorf("month/generated_at missing: %v", data)
		}
		if !repo.called || repo.tenantID != testTenantID || !repo.query.SalesOrders || repo.query.PurchaseOrders {
			t.Errorf("repo call = called:%v tenant:%s query:%+v", repo.called, repo.tenantID, repo.query)
		}
	})

	t.Run("super admin with allow-all field access gets every section", func(t *testing.T) {
		repo := &fakeDashboardRepo{metrics: metrics}
		h := &OpsHandler{dashboard: app.NewDashboardService(repo), log: discardLogger()}
		actor := auth.Actor{UserID: testUserID, TenantID: testTenantID, OrgID: testOrgID, IsSuperAdmin: true}
		ctx := fieldperm.WithAccess(actorContext(actor), fieldperm.AllowAll())
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/dashboard/summary", "", ctx)
		h.dashboardSummary(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var data map[string]any
		if err := json.Unmarshal(decodeEnvelope(t, rec).Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		for _, key := range []string{"sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance"} {
			if value, ok := data[key].(map[string]any); !ok || value == nil {
				t.Errorf("%s = %v, want object", key, data[key])
			}
		}
		inventory := data["inventory"].(map[string]any)
		if inventory["total_value"] != "345.6789" || inventory["material_count"] != float64(12) {
			t.Errorf("inventory = %v", inventory)
		}
		finance := data["finance"].(map[string]any)
		for _, key := range []string{"ar_outstanding", "ap_outstanding", "receipt_count", "receipts_base", "payment_count", "payments_base"} {
			if _, ok := finance[key]; !ok {
				t.Errorf("finance missing %s: %v", key, finance)
			}
		}
	})

	t.Run("actor with no module permissions returns all sections null without repository call", func(t *testing.T) {
		repo := &fakeDashboardRepo{metrics: metrics}
		h := &OpsHandler{dashboard: app.NewDashboardService(repo), log: discardLogger()}
		actor := auth.Actor{UserID: testUserID, TenantID: testTenantID, Permissions: []string{"report.read"}}
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/dashboard/summary", "", actorContext(actor))
		h.dashboardSummary(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var data map[string]any
		if err := json.Unmarshal(decodeEnvelope(t, rec).Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		for _, key := range []string{"sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance"} {
			if value := data[key]; value != nil {
				t.Errorf("%s = %v, want null", key, value)
			}
		}
		if repo.called {
			t.Error("repository must not be called when no module read permission is granted")
		}
	})

	t.Run("repository error maps to 500", func(t *testing.T) {
		repo := &fakeDashboardRepo{err: errors.New("dashboard sql failed")}
		h := &OpsHandler{dashboard: app.NewDashboardService(repo), log: discardLogger()}
		c, rec := newTestContext(t, http.MethodGet, "/api/v1/dashboard/summary", "", actorContext(testActor()))
		h.dashboardSummary(c)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		env := decodeEnvelope(t, rec)
		if env.Code != httpx.CodeInternal || env.Message != "internal server error" {
			t.Fatalf("envelope = %+v", env)
		}
		if strings.Contains(rec.Body.String(), "dashboard sql failed") {
			t.Errorf("response leaked internal error: %s", rec.Body.String())
		}
	})
}
