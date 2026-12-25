package approvalhttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

type fakeActionExecutor struct {
	approvedErr   error
	rejectedErr   error
	approvedCalls []executorCall
	rejectedCalls []executorCall
}

type executorCall struct {
	documentID string
	requestID  string
}

func (f *fakeActionExecutor) ExecuteApproved(_ context.Context, documentID, requestID string) error {
	f.approvedCalls = append(f.approvedCalls, executorCall{documentID: documentID, requestID: requestID})
	return f.approvedErr
}

func (f *fakeActionExecutor) ExecuteRejected(_ context.Context, documentID, requestID string) error {
	f.rejectedCalls = append(f.rejectedCalls, executorCall{documentID: documentID, requestID: requestID})
	return f.rejectedErr
}

type fakeCancelExecutor struct {
	fakeActionExecutor
	cancelledErr   error
	cancelledCalls []executorCall
	validateErr    error
	validateCalls  []executorCall
}

func (f *fakeCancelExecutor) ExecuteCancelled(_ context.Context, documentID, requestID string) error {
	f.cancelledCalls = append(f.cancelledCalls, executorCall{documentID: documentID, requestID: requestID})
	return f.cancelledErr
}

func (f *fakeCancelExecutor) ValidateCancel(_ context.Context, documentID, requestID string) error {
	f.validateCalls = append(f.validateCalls, executorCall{documentID: documentID, requestID: requestID})
	return f.validateErr
}

type actionCall struct {
	tenantID  string
	requestID string
	actor     domain.Actor
	comment   string
}

type markActionCall struct {
	tenantID  string
	requestID string
	status    string
	errMsg    string
	actorID   string
}

type cancelByIDCall struct {
	tenantID  string
	requestID string
	actorID   string
	reason    string
}

type fakeActionRequestRepo struct {
	requests        map[string]*domain.Request
	approveFinal    bool
	approveErr      error
	rejectErr       error
	cancelByIDErr   error
	markErr         error
	approveCalls    []actionCall
	rejectCalls     []actionCall
	cancelByIDCalls []cancelByIDCall
	actionLockCalls []cancelByIDCall
	markCalls       []markActionCall
	actionLockErr   error
}

func newFakeActionRequestRepo(requests ...*domain.Request) *fakeActionRequestRepo {
	repo := &fakeActionRequestRepo{
		requests:     make(map[string]*domain.Request, len(requests)),
		approveFinal: true,
	}
	for _, request := range requests {
		repo.requests[request.ID] = cloneActionRequest(request)
	}
	return repo
}

func cloneActionRequest(request *domain.Request) *domain.Request {
	if request == nil {
		return nil
	}
	copied := *request
	return &copied
}

func (r *fakeActionRequestRepo) Create(context.Context, *domain.Request) error { return nil }

func (r *fakeActionRequestRepo) Get(_ context.Context, _ scope.Filter, tenantID, id string) (*domain.Request, error) {
	request, ok := r.requests[id]
	if !ok || request.TenantID != tenantID {
		return nil, domain.ErrNotFound
	}
	return cloneActionRequest(request), nil
}

func (r *fakeActionRequestRepo) List(context.Context, scope.Filter, string, domain.DocumentType, string, string, int, int) ([]*domain.Request, int, error) {
	return nil, 0, nil
}

func (r *fakeActionRequestRepo) ListPending(context.Context, scope.Filter, string, domain.Actor) ([]*domain.Request, error) {
	return nil, nil
}

func (r *fakeActionRequestRepo) GetPendingByDocument(_ context.Context, tenantID string, documentType domain.DocumentType, documentID string) (*domain.Request, error) {
	for _, request := range r.requests {
		if request.TenantID == tenantID && request.DocumentType == documentType &&
			request.DocumentID == documentID && request.Status == domain.RequestPending {
			return cloneActionRequest(request), nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeActionRequestRepo) Approve(_ context.Context, tenantID, requestID string, actor domain.Actor, comment string) (bool, error) {
	r.approveCalls = append(r.approveCalls, actionCall{
		tenantID: tenantID, requestID: requestID, actor: actor, comment: comment,
	})
	if r.approveErr != nil {
		return false, r.approveErr
	}
	request, ok := r.requests[requestID]
	if !ok || request.TenantID != tenantID {
		return false, domain.ErrNotFound
	}
	if request.Status != domain.RequestPending {
		return false, domain.ErrInvalidStatus
	}
	if r.approveFinal {
		request.Status = domain.RequestApproved
		now := time.Now()
		request.CompletedAt = &now
	} else {
		request.CurrentStep++
	}
	return r.approveFinal, nil
}

func (r *fakeActionRequestRepo) Reject(_ context.Context, tenantID, requestID string, actor domain.Actor, comment string) error {
	r.rejectCalls = append(r.rejectCalls, actionCall{
		tenantID: tenantID, requestID: requestID, actor: actor, comment: comment,
	})
	if r.rejectErr != nil {
		return r.rejectErr
	}
	request, ok := r.requests[requestID]
	if !ok || request.TenantID != tenantID {
		return domain.ErrNotFound
	}
	if request.Status != domain.RequestPending {
		return domain.ErrInvalidStatus
	}
	request.Status = domain.RequestRejected
	now := time.Now()
	request.CompletedAt = &now
	return nil
}

func (r *fakeActionRequestRepo) CancelByDocument(context.Context, string, domain.DocumentType, string, string, string) error {
	return nil
}

func (r *fakeActionRequestRepo) WithActionLock(_ context.Context, tenantID, requestID string, fn func() error) error {
	r.actionLockCalls = append(r.actionLockCalls, cancelByIDCall{
		tenantID: tenantID, requestID: requestID,
	})
	if r.actionLockErr != nil {
		return r.actionLockErr
	}
	return fn()
}

func (r *fakeActionRequestRepo) CancelByID(_ context.Context, tenantID, requestID, actorID, reason string) error {
	r.cancelByIDCalls = append(r.cancelByIDCalls, cancelByIDCall{
		tenantID: tenantID, requestID: requestID, actorID: actorID, reason: reason,
	})
	if r.cancelByIDErr != nil {
		return r.cancelByIDErr
	}
	request, ok := r.requests[requestID]
	if !ok || request.TenantID != tenantID {
		return domain.ErrNotFound
	}
	if request.Status == domain.RequestCancelled && request.ExecutionStatus == domain.ExecutionFailed {
		// Retry a failed cancellation executor without recording a duplicate
		// cancel action.
		return nil
	}
	allowed := request.Status == domain.RequestPending ||
		(request.Status == domain.RequestApproved && request.ExecutionStatus == domain.ExecutionFailed)
	if !allowed {
		return domain.ErrInvalidStatus
	}
	request.Status = domain.RequestCancelled
	now := time.Now()
	request.CompletedAt = &now
	request.Actions = append(request.Actions, domain.Action{
		ID:        "cancel-action",
		TenantID:  tenantID,
		RequestID: request.ID,
		StepNo:    request.CurrentStep,
		Action:    domain.ActionCancel,
		ActorID:   actorID,
		Comment:   reason,
		CreatedAt: now,
	})
	return nil
}

func (r *fakeActionRequestRepo) MarkExecution(_ context.Context, tenantID, requestID, status, errMsg, actorID string) error {
	r.markCalls = append(r.markCalls, markActionCall{
		tenantID: tenantID, requestID: requestID, status: status, errMsg: errMsg, actorID: actorID,
	})
	if r.markErr != nil {
		return r.markErr
	}
	request, ok := r.requests[requestID]
	if !ok || request.TenantID != tenantID {
		return domain.ErrNotFound
	}
	request.ExecutionStatus = status
	request.ExecutionError = errMsg
	if status == domain.ExecutionExecuted {
		now := time.Now()
		request.ExecutedAt = &now
		request.ExecutedBy = actorID
	}
	return nil
}

func actionTestRequest() *domain.Request {
	return &domain.Request{
		ID:              "req-1",
		TenantID:        "tenant-1",
		OrgID:           "org-1",
		DocumentType:    domain.DocumentCreditNoteRefund,
		DocumentID:      "refund-1",
		DocumentCode:    "RF-001",
		FlowID:          "flow-1",
		Status:          domain.RequestPending,
		CurrentStep:     1,
		RequestedBy:     "requester-1",
		RequestedAt:     time.Unix(1700000000, 0),
		ExecutionStatus: domain.ExecutionNone,
		Amount:          decimal.RequireFromString("100.0000"),
		BaseAmount:      decimal.RequireFromString("100.0000"),
		Currency:        "CNY",
		CreatedAt:       time.Unix(1700000000, 0),
		UpdatedAt:       time.Unix(1700000000, 0),
	}
}

func newActionTestHandler(repo *fakeActionRequestRepo, executors app.ExecutorRegistry) *Handler {
	return &Handler{
		requests:  app.NewRequestService(nil, repo),
		executors: executors,
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func creditNoteExecutorRegistry(executor app.Executor) app.ExecutorRegistry {
	return app.ExecutorRegistry{domain.DocumentCreditNoteRefund: executor}
}

func callActionHandler(t *testing.T, h *Handler, handler gin.HandlerFunc, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/approvals/requests/"+id+"/action", reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	ctx := tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})
	ctx = auth.WithActor(ctx, auth.Actor{
		UserID:    "user-1",
		TenantID:  "tenant-1",
		OrgID:     "org-1",
		DataScope: "all",
	})
	c.Request = req.WithContext(ctx)
	c.Params = gin.Params{{Key: "id", Value: id}}
	handler(c)
	return rec
}

func decodeActionResponse(t *testing.T, rec *httptest.ResponseRecorder) requestResponse {
	t.Helper()
	var envelope struct {
		Code string          `json:"code"`
		Data requestResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return envelope.Data
}

func decodeActionCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return envelope.Code
}

func TestActionHandlerRejectsUnregisteredDocumentType(t *testing.T) {
	tests := []struct {
		name    string
		handler func(*Handler) gin.HandlerFunc
		body    string
	}{
		{name: "approve", handler: func(h *Handler) gin.HandlerFunc { return h.approveRequest }, body: `{"comment":"ok"}`},
		{name: "reject", handler: func(h *Handler) gin.HandlerFunc { return h.rejectRequest }, body: `{"comment":"no"}`},
		{name: "execute", handler: func(h *Handler) gin.HandlerFunc { return h.executeRequest }},
		{name: "cancel", handler: func(h *Handler) gin.HandlerFunc { return h.cancelRequest }, body: `{"comment":"cancel"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := actionTestRequest()
			request.DocumentType = domain.DocumentSalesOrder
			repo := newFakeActionRequestRepo(request)
			executor := &fakeActionExecutor{}
			h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

			rec := callActionHandler(t, h, tt.handler(h), request.ID, tt.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if code := decodeActionCode(t, rec); code != codeExecutorNotFound {
				t.Fatalf("code = %q, want %q", code, codeExecutorNotFound)
			}
			if len(repo.approveCalls) != 0 || len(repo.rejectCalls) != 0 || len(repo.cancelByIDCalls) != 0 || len(repo.markCalls) != 0 {
				t.Fatalf("repository actions = approve:%d reject:%d cancel:%d mark:%d, want none",
					len(repo.approveCalls), len(repo.rejectCalls), len(repo.cancelByIDCalls), len(repo.markCalls))
			}
			if len(executor.approvedCalls) != 0 || len(executor.rejectedCalls) != 0 {
				t.Fatal("executor was called for unregistered document type")
			}
		})
	}
}

func TestActionHandlerApproveFinalExecutesAndRecordsSuccess(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	repo.approveFinal = true
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.approveRequest, request.ID, `{"comment":"  looks good  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestApproved) {
		t.Fatalf("status = %q, want approved", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("execution_status = %q, want executed", data.ExecutionStatus)
	}
	if data.ExecutionError != "" {
		t.Fatalf("execution_error = %q, want empty", data.ExecutionError)
	}
	if data.ExecutedBy != "user-1" {
		t.Fatalf("executed_by = %q, want user-1", data.ExecutedBy)
	}
	if data.ExecutedAt == nil {
		t.Fatal("executed_at is nil, want timestamp")
	}

	if len(repo.approveCalls) != 1 {
		t.Fatalf("approve calls = %d, want 1", len(repo.approveCalls))
	}
	if repo.approveCalls[0].comment != "looks good" {
		t.Fatalf("approve comment = %q, want trimmed", repo.approveCalls[0].comment)
	}
	if repo.approveCalls[0].actor.UserID != "user-1" || repo.approveCalls[0].requestID != "req-1" {
		t.Fatalf("unexpected approve call: %+v", repo.approveCalls[0])
	}
	if len(executor.approvedCalls) != 1 {
		t.Fatalf("ExecuteApproved calls = %d, want 1", len(executor.approvedCalls))
	}
	if executor.approvedCalls[0].documentID != "refund-1" || executor.approvedCalls[0].requestID != "req-1" {
		t.Fatalf("unexpected ExecuteApproved call: %+v", executor.approvedCalls[0])
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionExecuted {
		t.Fatalf("mark execution calls = %+v, want one executed", repo.markCalls)
	}
	if repo.markCalls[0].actorID != "user-1" || repo.markCalls[0].errMsg != "" {
		t.Fatalf("unexpected mark execution payload: %+v", repo.markCalls[0])
	}
}

func TestActionHandlerApproveNonFinalDoesNotExecute(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	repo.approveFinal = false
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.approveRequest, request.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestPending) {
		t.Fatalf("status = %q, want pending", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionNone {
		t.Fatalf("execution_status = %q, want none", data.ExecutionStatus)
	}
	if data.CurrentStep != 2 {
		t.Fatalf("current_step = %d, want 2", data.CurrentStep)
	}
	if len(executor.approvedCalls) != 0 {
		t.Fatalf("ExecuteApproved calls = %d, want 0", len(executor.approvedCalls))
	}
	if len(repo.markCalls) != 0 {
		t.Fatalf("mark execution calls = %d, want 0", len(repo.markCalls))
	}
	if len(repo.approveCalls) != 1 || repo.approveCalls[0].comment != "" {
		t.Fatalf("approve calls = %+v, want one empty comment", repo.approveCalls)
	}
}

func TestActionHandlerApproveExecutionFailureAndExecuteRetry(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	repo.approveFinal = true
	executor := &fakeActionExecutor{approvedErr: errors.New("period closed")}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.approveRequest, request.ID, `{"comment":"ok"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestApproved) {
		t.Fatalf("approve status = %q, want approved", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionFailed {
		t.Fatalf("approve execution_status = %q, want failed", data.ExecutionStatus)
	}
	if data.ExecutionError != "period closed" {
		t.Fatalf("approve execution_error = %q, want period closed", data.ExecutionError)
	}
	if data.ExecutedAt != nil || data.ExecutedBy != "" {
		t.Fatalf("failed execution recorded executed_at/by: %v/%q", data.ExecutedAt, data.ExecutedBy)
	}
	if len(executor.approvedCalls) != 1 {
		t.Fatalf("ExecuteApproved calls = %d, want 1", len(executor.approvedCalls))
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionFailed || repo.markCalls[0].errMsg != "period closed" {
		t.Fatalf("mark calls = %+v, want failed with error", repo.markCalls)
	}

	executor.approvedErr = nil
	rec = callActionHandler(t, h, h.executeRequest, request.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("retry status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data = decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestApproved) || data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("retry response status/execution = %q/%q, want approved/executed", data.Status, data.ExecutionStatus)
	}
	if data.ExecutionError != "" {
		t.Fatalf("retry execution_error = %q, want cleared", data.ExecutionError)
	}
	if data.ExecutedAt == nil || data.ExecutedBy != "user-1" {
		t.Fatalf("retry executed_at/by = %v/%q, want timestamp/user-1", data.ExecutedAt, data.ExecutedBy)
	}
	if len(executor.approvedCalls) != 2 {
		t.Fatalf("ExecuteApproved calls after retry = %d, want 2", len(executor.approvedCalls))
	}
	if len(repo.markCalls) != 2 || repo.markCalls[1].status != domain.ExecutionExecuted || repo.markCalls[1].errMsg != "" {
		t.Fatalf("mark calls after retry = %+v, want executed", repo.markCalls)
	}

	rec = callActionHandler(t, h, h.executeRequest, request.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent execute status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data = decodeActionResponse(t, rec)
	if data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("idempotent execution_status = %q, want executed", data.ExecutionStatus)
	}
	if len(executor.approvedCalls) != 2 {
		t.Fatalf("ExecuteApproved calls after idempotent execute = %d, want 2", len(executor.approvedCalls))
	}
	if len(repo.markCalls) != 2 {
		t.Fatalf("mark calls after idempotent execute = %d, want 2", len(repo.markCalls))
	}
}

func TestActionHandlerRejectRequiresReasonAndExecutes(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.rejectRequest, request.ID, `{"comment":"   "}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty reason status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeActionCode(t, rec); code != "REASON_REQUIRED" {
		t.Fatalf("empty reason code = %q, want REASON_REQUIRED", code)
	}
	if len(repo.rejectCalls) != 0 || len(executor.rejectedCalls) != 0 {
		t.Fatal("empty rejection reason still called repository or executor")
	}

	rec = callActionHandler(t, h, h.rejectRequest, request.ID, `{"comment":"  wrong amount  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reject status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestRejected) {
		t.Fatalf("reject status = %q, want rejected", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("reject execution_status = %q, want executed", data.ExecutionStatus)
	}
	if len(repo.rejectCalls) != 1 || repo.rejectCalls[0].comment != "wrong amount" {
		t.Fatalf("reject calls = %+v, want one trimmed comment", repo.rejectCalls)
	}
	if len(executor.rejectedCalls) != 1 {
		t.Fatalf("ExecuteRejected calls = %d, want 1", len(executor.rejectedCalls))
	}
	if executor.rejectedCalls[0].documentID != "refund-1" || executor.rejectedCalls[0].requestID != "req-1" {
		t.Fatalf("unexpected ExecuteRejected call: %+v", executor.rejectedCalls[0])
	}
	if len(executor.approvedCalls) != 0 {
		t.Fatal("ExecuteApproved called on rejection")
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionExecuted {
		t.Fatalf("mark calls = %+v, want one executed", repo.markCalls)
	}
}

func TestActionHandlerRejectExecutionFailureRecordsFailed(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	executor := &fakeActionExecutor{rejectedErr: errors.New("refund not pending")}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.rejectRequest, request.ID, `{"comment":"reject"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestRejected) {
		t.Fatalf("status = %q, want rejected", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionFailed || data.ExecutionError != "refund not pending" {
		t.Fatalf("execution = %q/%q, want failed/refund not pending", data.ExecutionStatus, data.ExecutionError)
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionFailed {
		t.Fatalf("mark calls = %+v, want one failed", repo.markCalls)
	}
}

func TestActionHandlerExecuteRequiresApprovedStatus(t *testing.T) {
	statuses := []domain.RequestStatus{domain.RequestPending, domain.RequestRejected, domain.RequestCancelled}
	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			request := actionTestRequest()
			request.Status = status
			repo := newFakeActionRequestRepo(request)
			executor := &fakeActionExecutor{}
			h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

			rec := callActionHandler(t, h, h.executeRequest, request.ID, "")
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body=%s", rec.Code, rec.Body.String())
			}
			if code := decodeActionCode(t, rec); code != "INVALID_STATUS" {
				t.Fatalf("code = %q, want INVALID_STATUS", code)
			}
			if len(executor.approvedCalls) != 0 {
				t.Fatalf("ExecuteApproved calls = %d, want 0", len(executor.approvedCalls))
			}
		})
	}
}

func TestActionHandlerApproveClosedRequestReturnsInvalidStatus(t *testing.T) {
	request := actionTestRequest()
	request.Status = domain.RequestApproved
	repo := newFakeActionRequestRepo(request)
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.approveRequest, request.ID, `{"comment":"ok"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeActionCode(t, rec); code != "INVALID_STATUS" {
		t.Fatalf("code = %q, want INVALID_STATUS", code)
	}
	if len(executor.approvedCalls) != 0 {
		t.Fatal("executor called without a pending approval")
	}
}

func TestActionHandlerStaleRequestIDDoesNotActOnNewerPending(t *testing.T) {
	stale := actionTestRequest()
	stale.ID = "req-old"
	stale.Status = domain.RequestRejected
	current := actionTestRequest()
	current.ID = "req-new"
	current.Status = domain.RequestPending

	repo := newFakeActionRequestRepo(stale, current)
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.approveRequest, stale.ID, `{"comment":"stale approve"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale approve status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeActionCode(t, rec); code != "INVALID_STATUS" {
		t.Fatalf("stale approve code = %q, want INVALID_STATUS", code)
	}
	if len(repo.approveCalls) != 1 || repo.approveCalls[0].requestID != stale.ID {
		t.Fatalf("approve calls = %+v, want action bound to stale id %q", repo.approveCalls, stale.ID)
	}
	if got := repo.requests[current.ID].Status; got != domain.RequestPending {
		t.Fatalf("newer request status after stale approve = %q, want pending", got)
	}
	if len(repo.markCalls) != 0 || len(executor.approvedCalls) != 0 {
		t.Fatalf("stale approve marked/executed: mark=%d execute=%d", len(repo.markCalls), len(executor.approvedCalls))
	}

	rec = callActionHandler(t, h, h.rejectRequest, stale.ID, `{"comment":"stale reject"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale reject status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeActionCode(t, rec); code != "INVALID_STATUS" {
		t.Fatalf("stale reject code = %q, want INVALID_STATUS", code)
	}
	if len(repo.rejectCalls) != 1 || repo.rejectCalls[0].requestID != stale.ID {
		t.Fatalf("reject calls = %+v, want action bound to stale id %q", repo.rejectCalls, stale.ID)
	}
	if got := repo.requests[current.ID].Status; got != domain.RequestPending {
		t.Fatalf("newer request status after stale reject = %q, want pending", got)
	}
	if len(executor.rejectedCalls) != 0 || len(repo.markCalls) != 0 {
		t.Fatalf("stale reject executed/marked: reject=%d mark=%d", len(executor.rejectedCalls), len(repo.markCalls))
	}

	rec = callActionHandler(t, h, h.approveRequest, current.ID, `{"comment":"ok"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("current approve status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.ID != current.ID || data.Status != string(domain.RequestApproved) || data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("current approve response = %+v, want approved/executed for %s", data, current.ID)
	}
	if len(repo.approveCalls) != 2 || repo.approveCalls[1].requestID != current.ID {
		t.Fatalf("approve calls = %+v, want second call bound to %q", repo.approveCalls, current.ID)
	}
	if len(executor.approvedCalls) != 1 || executor.approvedCalls[0].requestID != current.ID {
		t.Fatalf("executor calls = %+v, want current request %q", executor.approvedCalls, current.ID)
	}
}

func TestActionHandlerMapsApproverErrors(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	repo.approveErr = domain.ErrNotApprover
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.approveRequest, request.ID, `{"comment":"ok"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeActionCode(t, rec); code != "NOT_APPROVER" {
		t.Fatalf("code = %q, want NOT_APPROVER", code)
	}
	if len(executor.approvedCalls) != 0 || len(repo.markCalls) != 0 {
		t.Fatal("executor or mark called after approver error")
	}
}

func TestActionHandlerCancelPendingExecutesCancelExecutor(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	executor := &fakeCancelExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"  no longer needed  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestCancelled) {
		t.Fatalf("status = %q, want cancelled", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("execution_status = %q, want executed", data.ExecutionStatus)
	}
	if data.ExecutionError != "" {
		t.Fatalf("execution_error = %q, want empty", data.ExecutionError)
	}
	if data.CompletedAt == nil {
		t.Fatal("completed_at is nil, want timestamp")
	}
	if data.ExecutedAt == nil || data.ExecutedBy != "user-1" {
		t.Fatalf("executed_at/by = %v/%q, want timestamp/user-1", data.ExecutedAt, data.ExecutedBy)
	}
	if len(data.Actions) != 1 {
		t.Fatalf("actions = %+v, want one cancel action", data.Actions)
	}
	action := data.Actions[0]
	if action.Action != string(domain.ActionCancel) || action.ActorID != "user-1" ||
		action.Comment != "no longer needed" || action.StepNo != 1 {
		t.Fatalf("unexpected cancel action: %+v", action)
	}

	if len(repo.cancelByIDCalls) != 1 {
		t.Fatalf("CancelByID calls = %d, want 1", len(repo.cancelByIDCalls))
	}
	call := repo.cancelByIDCalls[0]
	if call.tenantID != "tenant-1" || call.requestID != "req-1" ||
		call.actorID != "user-1" || call.reason != "no longer needed" {
		t.Fatalf("unexpected CancelByID call: %+v", call)
	}
	if len(executor.cancelledCalls) != 1 {
		t.Fatalf("ExecuteCancelled calls = %d, want 1", len(executor.cancelledCalls))
	}
	if executor.cancelledCalls[0].documentID != "refund-1" || executor.cancelledCalls[0].requestID != "req-1" {
		t.Fatalf("unexpected ExecuteCancelled call: %+v", executor.cancelledCalls[0])
	}
	if len(executor.rejectedCalls) != 0 || len(executor.approvedCalls) != 0 {
		t.Fatalf("unexpected fallback calls: rejected=%d approved=%d", len(executor.rejectedCalls), len(executor.approvedCalls))
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionExecuted || repo.markCalls[0].actorID != "user-1" {
		t.Fatalf("mark calls = %+v, want one executed by user-1", repo.markCalls)
	}
}

func TestActionHandlerCancelApprovedFailedExecutesCancelExecutor(t *testing.T) {
	request := actionTestRequest()
	request.Status = domain.RequestApproved
	request.ExecutionStatus = domain.ExecutionFailed
	request.ExecutionError = "period closed"
	repo := newFakeActionRequestRepo(request)
	executor := &fakeCancelExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"abandon failed execution"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestCancelled) {
		t.Fatalf("status = %q, want cancelled", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("execution_status = %q, want executed", data.ExecutionStatus)
	}
	if data.ExecutionError != "" {
		t.Fatalf("execution_error = %q, want cleared", data.ExecutionError)
	}
	if data.ExecutedAt == nil || data.ExecutedBy != "user-1" {
		t.Fatalf("executed_at/by = %v/%q, want timestamp/user-1", data.ExecutedAt, data.ExecutedBy)
	}
	if len(executor.cancelledCalls) != 1 {
		t.Fatalf("ExecuteCancelled calls = %d, want 1", len(executor.cancelledCalls))
	}
	if len(executor.approvedCalls) != 0 || len(executor.rejectedCalls) != 0 {
		t.Fatalf("unexpected executor calls: approved=%d rejected=%d", len(executor.approvedCalls), len(executor.rejectedCalls))
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionExecuted || repo.markCalls[0].errMsg != "" {
		t.Fatalf("mark calls = %+v, want one executed with cleared error", repo.markCalls)
	}
}

func TestActionHandlerCancelFallsBackToRejectedExecutor(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	executor := &fakeActionExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"cancel pending"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestCancelled) || data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("cancel response status/execution = %q/%q, want cancelled/executed", data.Status, data.ExecutionStatus)
	}
	if len(executor.rejectedCalls) != 1 {
		t.Fatalf("ExecuteRejected fallback calls = %d, want 1", len(executor.rejectedCalls))
	}
	if executor.rejectedCalls[0].documentID != "refund-1" || executor.rejectedCalls[0].requestID != "req-1" {
		t.Fatalf("unexpected ExecuteRejected fallback call: %+v", executor.rejectedCalls[0])
	}
	if len(executor.approvedCalls) != 0 {
		t.Fatalf("ExecuteApproved calls = %d, want 0", len(executor.approvedCalls))
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionExecuted {
		t.Fatalf("mark calls = %+v, want one executed", repo.markCalls)
	}
}

func TestActionHandlerCancelExecutionFailureRecordsFailed(t *testing.T) {
	request := actionTestRequest()
	repo := newFakeActionRequestRepo(request)
	executor := &fakeCancelExecutor{cancelledErr: errors.New("cancel upstream failed")}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"cancel"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestCancelled) {
		t.Fatalf("status = %q, want cancelled", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionFailed || data.ExecutionError != "cancel upstream failed" {
		t.Fatalf("execution = %q/%q, want failed/cancel upstream failed", data.ExecutionStatus, data.ExecutionError)
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionFailed || repo.markCalls[0].errMsg != "cancel upstream failed" {
		t.Fatalf("mark calls = %+v, want one failed with error", repo.markCalls)
	}
}

func TestActionHandlerCancelRetriesCancelledFailedRequest(t *testing.T) {
	request := actionTestRequest()
	request.Status = domain.RequestCancelled
	request.ExecutionStatus = domain.ExecutionFailed
	request.ExecutionError = "cancel upstream failed"
	now := time.Unix(1700000100, 0)
	request.CompletedAt = &now
	request.Actions = []domain.Action{{
		ID:        "cancel-action",
		TenantID:  "tenant-1",
		RequestID: request.ID,
		StepNo:    1,
		Action:    domain.ActionCancel,
		ActorID:   "user-1",
		Comment:   "original cancel",
		CreatedAt: now,
	}}
	repo := newFakeActionRequestRepo(request)
	executor := &fakeCancelExecutor{}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"retry cancel"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	data := decodeActionResponse(t, rec)
	if data.Status != string(domain.RequestCancelled) {
		t.Fatalf("status = %q, want cancelled", data.Status)
	}
	if data.ExecutionStatus != domain.ExecutionExecuted {
		t.Fatalf("execution_status = %q, want executed", data.ExecutionStatus)
	}
	if data.ExecutionError != "" {
		t.Fatalf("execution_error = %q, want cleared", data.ExecutionError)
	}
	if data.ExecutedAt == nil || data.ExecutedBy != "user-1" {
		t.Fatalf("executed_at/by = %v/%q, want timestamp/user-1", data.ExecutedAt, data.ExecutedBy)
	}
	if data.CompletedAt == nil || !data.CompletedAt.Equal(now) {
		t.Fatalf("completed_at = %v, want original %v", data.CompletedAt, now)
	}
	if len(data.Actions) != 1 {
		t.Fatalf("actions = %+v, want the original single cancel action", data.Actions)
	}
	if action := data.Actions[0]; action.Comment != "original cancel" || action.Action != string(domain.ActionCancel) {
		t.Fatalf("unexpected cancel action after retry: %+v", action)
	}
	if len(repo.actionLockCalls) != 1 || repo.actionLockCalls[0].requestID != request.ID {
		t.Fatalf("action lock calls = %+v, want one for request", repo.actionLockCalls)
	}
	if len(repo.cancelByIDCalls) != 1 || len(executor.cancelledCalls) != 1 {
		t.Fatalf("cancel calls = repo:%d executor:%d, want 1/1", len(repo.cancelByIDCalls), len(executor.cancelledCalls))
	}
	if len(repo.markCalls) != 1 || repo.markCalls[0].status != domain.ExecutionExecuted || repo.markCalls[0].errMsg != "" {
		t.Fatalf("mark calls = %+v, want one executed with cleared error", repo.markCalls)
	}
}

func TestActionHandlerCancelGuardRefusesBeforeTransition(t *testing.T) {
	request := actionTestRequest()
	request.Status = domain.RequestApproved
	request.ExecutionStatus = domain.ExecutionFailed
	request.ExecutionError = "period closed"
	repo := newFakeActionRequestRepo(request)
	executor := &fakeCancelExecutor{validateErr: domain.ErrInvalidStatus}
	h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

	rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"try cancel executed intent"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeActionCode(t, rec); code != "INVALID_STATUS" {
		t.Fatalf("code = %q, want INVALID_STATUS", code)
	}
	if len(executor.validateCalls) != 1 || executor.validateCalls[0].documentID != "refund-1" {
		t.Fatalf("ValidateCancel calls = %+v, want one for document", executor.validateCalls)
	}
	if len(repo.cancelByIDCalls) != 0 {
		t.Fatalf("CancelByID calls = %d, want 0 when guard refuses", len(repo.cancelByIDCalls))
	}
	if len(executor.cancelledCalls) != 0 {
		t.Fatalf("ExecuteCancelled calls = %d, want 0 when guard refuses", len(executor.cancelledCalls))
	}
	if len(repo.markCalls) != 0 {
		t.Fatalf("mark calls = %d, want 0 when guard refuses", len(repo.markCalls))
	}
	still := repo.requests[request.ID]
	if still == nil || still.Status != domain.RequestApproved || still.ExecutionStatus != domain.ExecutionFailed {
		t.Fatalf("request after guard refusal = %+v, want approved/failed", still)
	}
}

func TestActionHandlerCancelRejectsIneligibleStatuses(t *testing.T) {
	tests := []struct {
		name            string
		status          domain.RequestStatus
		executionStatus string
	}{
		{name: "approved executed", status: domain.RequestApproved, executionStatus: domain.ExecutionExecuted},
		{name: "approved none", status: domain.RequestApproved, executionStatus: domain.ExecutionNone},
		{name: "rejected executed", status: domain.RequestRejected, executionStatus: domain.ExecutionExecuted},
		{name: "cancelled executed", status: domain.RequestCancelled, executionStatus: domain.ExecutionExecuted},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := actionTestRequest()
			request.Status = tt.status
			request.ExecutionStatus = tt.executionStatus
			repo := newFakeActionRequestRepo(request)
			executor := &fakeCancelExecutor{}
			h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

			rec := callActionHandler(t, h, h.cancelRequest, request.ID, `{"comment":"cancel"}`)
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body=%s", rec.Code, rec.Body.String())
			}
			if code := decodeActionCode(t, rec); code != "INVALID_STATUS" {
				t.Fatalf("code = %q, want INVALID_STATUS", code)
			}
			if len(executor.cancelledCalls) != 0 || len(executor.rejectedCalls) != 0 || len(executor.approvedCalls) != 0 {
				t.Fatal("executor called for ineligible cancellation status")
			}
			if len(repo.markCalls) != 0 {
				t.Fatalf("mark execution calls = %d, want 0", len(repo.markCalls))
			}
		})
	}
}

func TestActionHandlerCancelRequiresReason(t *testing.T) {
	for _, body := range []string{"", `{"comment":""}`, `{"comment":"   "}`} {
		t.Run("body="+body, func(t *testing.T) {
			request := actionTestRequest()
			repo := newFakeActionRequestRepo(request)
			executor := &fakeCancelExecutor{}
			h := newActionTestHandler(repo, creditNoteExecutorRegistry(executor))

			rec := callActionHandler(t, h, h.cancelRequest, request.ID, body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if code := decodeActionCode(t, rec); code != "REASON_REQUIRED" {
				t.Fatalf("code = %q, want REASON_REQUIRED", code)
			}
			if len(repo.cancelByIDCalls) != 0 {
				t.Fatalf("CancelByID calls = %d, want 0", len(repo.cancelByIDCalls))
			}
			if len(executor.cancelledCalls) != 0 || len(executor.rejectedCalls) != 0 || len(executor.approvedCalls) != 0 {
				t.Fatal("executor called without a cancellation reason")
			}
		})
	}
}
