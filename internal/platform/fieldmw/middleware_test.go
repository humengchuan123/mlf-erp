package fieldmw

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

type staticLoader struct {
	access  fieldperm.Access
	version int64
}

func (l *staticLoader) EffectiveFieldAccess(
	context.Context, string, string, string, []string, bool,
) (fieldperm.Access, error) {
	return l.access, nil
}

func (l *staticLoader) PermissionVersion(context.Context, string) (int64, error) {
	return l.version, nil
}

func testRouter(loader fieldperm.AccessLoader, actor auth.Actor, handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithActor(c.Request.Context(), actor))
		c.Next()
	})
	group := router.Group("/api/v1")
	group.Use(Middleware(loader, slog.New(slog.NewTextHandler(io.Discard, nil))))
	group.Any("/masterdata/partners", handler)
	group.Any("/masterdata/partners/:id", handler)
	group.GET("/finance/invoices", handler)
	group.GET("/finance/credit-notes/:id/allocation-candidates", handler)
	return router
}

func TestMiddlewareFiltersCreditNoteAllocationCandidates(t *testing.T) {
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "vat_invoice_no", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	loader := &staticLoader{access: access, version: 12}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", RoleIDs: []string{"r1"}}
	router := testRouter(loader, actor, func(c *gin.Context) {
		httpx.OK(c, []gin.H{{
			"id": "inv-1", "status": "open", "total_amount": "120.00",
			"net_amount": "100.00", "vat_invoice_no": "VAT-1",
		}})
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/finance/credit-notes/cn-1/allocation-candidates", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v; body=%s", err, recorder.Body.String())
	}
	if len(payload.Data) != 1 || payload.Data[0]["id"] != "inv-1" {
		t.Fatalf("candidate data = %v, want inv-1", payload.Data)
	}
	if payload.Data[0]["total_amount"] != fieldperm.MaskedValue || payload.Data[0]["vat_invoice_no"] != fieldperm.MaskedValue {
		t.Fatalf("protected candidate fields not masked: %v", payload.Data[0])
	}
	if _, ok := payload.Data[0]["net_amount"]; ok {
		t.Fatalf("denied net_amount still present: %v", payload.Data[0])
	}
}

func TestMiddlewareFiltersResponseAndSetsVersionHeader(t *testing.T) {
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: fieldperm.ReadAllow},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	loader := &staticLoader{access: access, version: 7}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", RoleIDs: []string{"r1"}}
	router := testRouter(loader, actor, func(c *gin.Context) {
		httpx.OK(c, gin.H{
			"code": "C1", "phone": "13800000000", "email": "a@example.com", "tax_no": "TAX-1",
		})
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/masterdata/partners", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("X-Permission-Version"); got != "7" {
		t.Fatalf("X-Permission-Version = %q, want 7", got)
	}
	var payload struct {
		Code string         `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
	}
	if payload.Code != "OK" || payload.Data["code"] != "C1" {
		t.Fatalf("response envelope = %+v", payload)
	}
	if payload.Data["phone"] != "13800000000" {
		t.Fatalf("phone = %v, want allowed value", payload.Data["phone"])
	}
	if payload.Data["email"] != fieldperm.MaskedValue {
		t.Fatalf("email = %v, want %q", payload.Data["email"], fieldperm.MaskedValue)
	}
	if _, ok := payload.Data["tax_no"]; ok {
		t.Fatalf("tax_no still present: %v", payload.Data["tax_no"])
	}
}

func TestMiddlewareBlocksWriteAndSkipsHandler(t *testing.T) {
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: fieldperm.ReadAllow, WriteAllowed: true},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	loader := &staticLoader{access: access, version: 3}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", RoleIDs: []string{"r1"}}
	handlerCalled := false
	router := testRouter(loader, actor, func(c *gin.Context) {
		handlerCalled = true
		httpx.OK(c, gin.H{"updated": true})
	})

	request := httptest.NewRequest(http.MethodPut, "/api/v1/masterdata/partners/p1", strings.NewReader(`{"name":"x"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", recorder.Code, recorder.Body.String())
	}
	if handlerCalled {
		t.Fatal("handler was called despite forbidden field write")
	}
	var payload struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Code != "FIELD_WRITE_FORBIDDEN" {
		t.Fatalf("code = %q, want FIELD_WRITE_FORBIDDEN", payload.Code)
	}
	if got := recorder.Header().Get("X-Permission-Version"); got != "3" {
		t.Fatalf("X-Permission-Version = %q, want 3", got)
	}
}

func TestMiddlewarePreservesBodylessStatus(t *testing.T) {
	access := fieldperm.BuildAccess(nil, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	loader := &staticLoader{access: access, version: 11}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", RoleIDs: []string{"r1"}}
	router := testRouter(loader, actor, func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/masterdata/partners", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("X-Permission-Version"); got != "11" {
		t.Fatalf("X-Permission-Version = %q, want 11", got)
	}
}

func TestMiddlewareFiltersDirectWriterReplay(t *testing.T) {
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: fieldperm.ReadAllow},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	loader := &staticLoader{access: access, version: 5}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", RoleIDs: []string{"r1"}}
	router := testRouter(loader, actor, func(c *gin.Context) {
		// Simulate an idempotency replay writing a stored envelope directly.
		c.Writer.WriteHeader(http.StatusOK)
		c.Writer.WriteHeaderNow()
		_, _ = c.Writer.Write([]byte(`{"code":"OK","message":"ok","data":{"phone":"13800000000","email":"a@example.com","tax_no":"TAX-1"}}`))
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/masterdata/partners", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"phone":"13800000000"`) || !strings.Contains(body, `"email":"***"`) ||
		strings.Contains(body, `"tax_no"`) {
		t.Fatalf("replayed envelope was not filtered: %s", body)
	}
	if got := recorder.Header().Get("X-Permission-Version"); got != "5" {
		t.Fatalf("X-Permission-Version = %q, want 5", got)
	}
}

func TestMiddlewareAllowsUnmappedAndSuperAdminResponses(t *testing.T) {
	access := fieldperm.BuildAccess(nil, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	loader := &staticLoader{access: access, version: 2}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", RoleIDs: []string{"r1"}}
	router := testRouter(loader, actor, func(c *gin.Context) {
		httpx.OK(c, gin.H{"total_amount": "100.00", "email": "keep@example.com"})
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/finance/invoices", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var payload struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// finance.invoice total_amount is denied; email is not a field of that resource.
	if _, ok := payload.Data["total_amount"]; ok {
		t.Fatalf("total_amount should be removed for denied access: %v", payload.Data)
	}
	if payload.Data["email"] != "keep@example.com" {
		t.Fatalf("email = %v, want untouched", payload.Data["email"])
	}

	super := auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true}
	superRouter := testRouter(&staticLoader{access: fieldperm.AllowAll(), version: 9}, super, func(c *gin.Context) {
		httpx.OK(c, gin.H{"total_amount": "100.00"})
	})
	request = httptest.NewRequest(http.MethodGet, "/api/v1/finance/invoices", nil)
	recorder = httptest.NewRecorder()
	superRouter.ServeHTTP(recorder, request)
	if !strings.Contains(recorder.Body.String(), `"total_amount":"100.00"`) {
		t.Fatalf("super admin response was filtered: %s", recorder.Body.String())
	}
}
