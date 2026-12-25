package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

const (
	testUnallocatePaymentID = "33333333-3333-4333-8333-333333333333"
	testUnallocateInvoiceA  = "44444444-4444-4444-8444-444444444444"
	testUnallocateInvoiceB  = "55555555-5555-4555-8555-555555555555"
	testUnallocateInvoiceC  = "77777777-7777-4777-8777-777777777777"
	testUnallocateRequestID = "66666666-6666-4666-8666-666666666666"
)

type stubPaymentRepository struct {
	payment     *domain.Payment
	getErr      error
	allocations []*domain.PaymentAllocation
	listErr     error

	allocationErr error
	unallocateErr error
	created       *domain.PaymentUnallocationRequest
	createErr     error
	request       *domain.PaymentUnallocationRequest
	getRequestErr error
	markErr       error

	getCalls       int
	lastGetFilter  scope.Filter
	unallocCalls   int
	lastUnallocFlt scope.Filter
	lastUnallocTen string
	lastUnallocPay string
	lastUnallocUsr string
	lastUnallocIn  domain.UnallocateInput
	listCalls      int
	lastListFilter scope.Filter

	createCalls     int
	lastCreateFlt   scope.Filter
	lastCreateTen   string
	lastCreatePay   string
	lastCreateUsr   string
	lastCreateInput domain.UnallocateInput
	lastCreateAmt   decimal.Decimal
	lastCreateBase  decimal.Decimal

	getRequestCalls int
	lastGetReqTen   string
	lastGetReqID    string

	markCalls    int
	lastMarkTen  string
	lastMarkID   string
	lastMarkStat string
	lastMarkUsr  string
}

func (r *stubPaymentRepository) Create(context.Context, *domain.Payment) error { return nil }

func (r *stubPaymentRepository) Get(_ context.Context, filter scope.Filter, tenantID, id string) (*domain.Payment, error) {
	r.getCalls++
	r.lastGetFilter = filter
	if r.getErr != nil {
		return nil, r.getErr
	}
	if r.payment == nil {
		return nil, domain.ErrNotFound
	}
	return r.payment, nil
}

func (r *stubPaymentRepository) List(context.Context, scope.Filter, string, string, string, string, string, int, int) ([]*domain.Payment, int, error) {
	return nil, 0, nil
}

func (r *stubPaymentRepository) Allocate(context.Context, scope.Filter, string, string, string, []*domain.AllocationInput) error {
	return nil
}

func (r *stubPaymentRepository) Unallocate(_ context.Context, filter scope.Filter, tenantID, paymentID, userID string, input domain.UnallocateInput) (*domain.Payment, error) {
	r.unallocCalls++
	r.lastUnallocFlt = filter
	r.lastUnallocTen = tenantID
	r.lastUnallocPay = paymentID
	r.lastUnallocUsr = userID
	r.lastUnallocIn = input
	if r.unallocateErr != nil {
		return nil, r.unallocateErr
	}
	return r.payment, nil
}

func (r *stubPaymentRepository) ListAllocations(_ context.Context, filter scope.Filter, tenantID, paymentID string) ([]*domain.PaymentAllocation, error) {
	r.listCalls++
	r.lastListFilter = filter
	if r.listErr != nil {
		return nil, r.listErr
	}
	return r.allocations, nil
}

func (r *stubPaymentRepository) ListReversals(context.Context, scope.Filter, string, string) ([]*domain.PaymentAllocationReversal, error) {
	return nil, nil
}

func (r *stubPaymentRepository) CreateUnallocationRequest(
	_ context.Context,
	filter scope.Filter,
	tenantID, paymentID, userID string,
	input domain.UnallocateInput,
	amount, base decimal.Decimal,
) (*domain.PaymentUnallocationRequest, error) {
	r.createCalls++
	r.lastCreateFlt = filter
	r.lastCreateTen = tenantID
	r.lastCreatePay = paymentID
	r.lastCreateUsr = userID
	r.lastCreateInput = input
	r.lastCreateAmt = amount
	r.lastCreateBase = base
	if r.createErr != nil {
		return nil, r.createErr
	}
	if r.created != nil {
		return r.created, nil
	}
	request := &domain.PaymentUnallocationRequest{
		ID:                  testUnallocateRequestID,
		TenantID:            tenantID,
		PaymentID:           paymentID,
		RequestedAmount:     amount,
		RequestedBaseAmount: base,
		ReversalDate:        input.ReversalDate,
		Reason:              input.Reason,
		InvoiceIDs:          input.InvoiceIDs,
		Status:              domain.PaymentUnallocationStatusPendingApproval,
		CreatedBy:           userID,
	}
	if r.payment != nil {
		request.OrgID = r.payment.OrgID
		request.PaymentCode = r.payment.Code
		request.Currency = r.payment.Currency
	}
	return request, nil
}

func (r *stubPaymentRepository) GetUnallocationRequest(_ context.Context, tenantID, id string) (*domain.PaymentUnallocationRequest, error) {
	r.getRequestCalls++
	r.lastGetReqTen = tenantID
	r.lastGetReqID = id
	if r.getRequestErr != nil {
		return nil, r.getRequestErr
	}
	if r.request == nil {
		return nil, domain.ErrNotFound
	}
	return r.request, nil
}

func (r *stubPaymentRepository) MarkUnallocationStatus(_ context.Context, tenantID, id, status, userID string) error {
	r.markCalls++
	r.lastMarkTen = tenantID
	r.lastMarkID = id
	r.lastMarkStat = status
	r.lastMarkUsr = userID
	return r.markErr
}

func unallocateTestContext() context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})
	return auth.WithActor(ctx, auth.Actor{
		UserID:    "user-1",
		TenantID:  "tenant-1",
		OrgID:     "org-1",
		DataScope: "all",
	})
}

func unallocateTestPayment() *domain.Payment {
	return &domain.Payment{
		ID:          testUnallocatePaymentID,
		TenantID:    "tenant-1",
		OrgID:       "org-1",
		Code:        "PAY-001",
		PaymentType: domain.PaymentTypeReceipt,
		PaymentDate: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
		Currency:    "CNY",
		Status:      domain.PaymentStatusPartiallyAllocated,
	}
}

func unallocateTestAllocations() []*domain.PaymentAllocation {
	return []*domain.PaymentAllocation{
		{
			ID:         "alloc-a",
			TenantID:   "tenant-1",
			PaymentID:  testUnallocatePaymentID,
			InvoiceID:  testUnallocateInvoiceA,
			Amount:     decimal.RequireFromString("60.1234"),
			BaseAmount: decimal.RequireFromString("60.1234"),
		},
		{
			ID:         "alloc-b",
			TenantID:   "tenant-1",
			PaymentID:  testUnallocatePaymentID,
			InvoiceID:  testUnallocateInvoiceB,
			Amount:     decimal.RequireFromString("40.0000"),
			BaseAmount: decimal.RequireFromString("40.0000"),
		},
		{
			ID:         "alloc-c",
			TenantID:   "tenant-1",
			PaymentID:  testUnallocatePaymentID,
			InvoiceID:  testUnallocateInvoiceC,
			Amount:     decimal.RequireFromString("5.0000"),
			BaseAmount: decimal.RequireFromString("5.0000"),
		},
	}
}

func pendingUnallocateRequest() *domain.PaymentUnallocationRequest {
	return &domain.PaymentUnallocationRequest{
		ID:                  testUnallocateRequestID,
		TenantID:            "tenant-1",
		OrgID:               "org-1",
		PaymentID:           testUnallocatePaymentID,
		PaymentCode:         "PAY-001",
		Currency:            "CNY",
		RequestedAmount:     decimal.RequireFromString("100.1234"),
		RequestedBaseAmount: decimal.RequireFromString("100.1234"),
		ReversalDate:        time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
		Reason:              "wrong allocation",
		InvoiceIDs:          []string{testUnallocateInvoiceA, testUnallocateInvoiceB},
		Status:              domain.PaymentUnallocationStatusPendingApproval,
		CreatedBy:           "user-1",
	}
}

func TestPrepareUnallocateComputesTotalsAndCreatesPendingRequest(t *testing.T) {
	repo := &stubPaymentRepository{
		payment:     unallocateTestPayment(),
		allocations: unallocateTestAllocations(),
	}
	service := NewPaymentService(repo, nil, nil, nil)
	reversalDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	request, payment, err := service.PrepareUnallocate(unallocateTestContext(), testUnallocatePaymentID, domain.UnallocateInput{
		InvoiceIDs:   []string{testUnallocateInvoiceB, testUnallocateInvoiceA},
		ReversalDate: reversalDate,
		Reason:       "  wrong allocation  ",
	})
	if err != nil {
		t.Fatalf("PrepareUnallocate() error = %v", err)
	}
	if payment != repo.payment {
		t.Fatalf("PrepareUnallocate() payment = %#v, want repository payment", payment)
	}
	if request == nil || request.Status != domain.PaymentUnallocationStatusPendingApproval {
		t.Fatalf("PrepareUnallocate() request = %#v, want pending request", request)
	}
	if repo.createCalls != 1 {
		t.Fatalf("PrepareUnallocate() create calls = %d, want 1", repo.createCalls)
	}
	if repo.lastCreateFlt.DataScope != "all" || repo.lastCreateTen != "tenant-1" ||
		repo.lastCreatePay != testUnallocatePaymentID || repo.lastCreateUsr != "user-1" {
		t.Fatalf("PrepareUnallocate() repo args = filter=%+v tenant=%q payment=%q user=%q",
			repo.lastCreateFlt, repo.lastCreateTen, repo.lastCreatePay, repo.lastCreateUsr)
	}
	if !repo.lastCreateAmt.Equal(decimal.RequireFromString("100.1234")) {
		t.Fatalf("PrepareUnallocate() amount = %s, want 100.1234", repo.lastCreateAmt)
	}
	if !repo.lastCreateBase.Equal(decimal.RequireFromString("100.1234")) {
		t.Fatalf("PrepareUnallocate() base = %s, want 100.1234", repo.lastCreateBase)
	}
	input := repo.lastCreateInput
	if input.Reason != "wrong allocation" {
		t.Fatalf("PrepareUnallocate() reason = %q, want trimmed reason", input.Reason)
	}
	if !input.ReversalDate.Equal(reversalDate) {
		t.Fatalf("PrepareUnallocate() reversal date = %s, want %s", input.ReversalDate, reversalDate)
	}
	if len(input.InvoiceIDs) != 2 || input.InvoiceIDs[0] != testUnallocateInvoiceA || input.InvoiceIDs[1] != testUnallocateInvoiceB {
		t.Fatalf("PrepareUnallocate() invoice IDs = %v, want sorted [%s %s]", input.InvoiceIDs, testUnallocateInvoiceA, testUnallocateInvoiceB)
	}
	if repo.listCalls != 1 || repo.listCalls < 1 {
		t.Fatalf("PrepareUnallocate() ListAllocations calls = %d, want at least 1", repo.listCalls)
	}
}

func TestPrepareUnallocateValidation(t *testing.T) {
	validReversalDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name  string
		setup func(*stubPaymentRepository)
		id    string
		input domain.UnallocateInput
		want  error
	}{
		{
			name:  "invalid payment id",
			id:    "not-a-uuid",
			input: domain.UnallocateInput{InvoiceIDs: []string{testUnallocateInvoiceA}, Reason: "x"},
			want:  domain.ErrInvalidInput,
		},
		{
			name:  "missing reason",
			id:    testUnallocatePaymentID,
			input: domain.UnallocateInput{InvoiceIDs: []string{testUnallocateInvoiceA}, Reason: "  "},
			want:  domain.ErrReasonRequired,
		},
		{
			name:  "no invoices",
			id:    testUnallocatePaymentID,
			input: domain.UnallocateInput{Reason: "x"},
			want:  domain.ErrInvalidInput,
		},
		{
			name:  "invalid invoice id",
			id:    testUnallocatePaymentID,
			input: domain.UnallocateInput{InvoiceIDs: []string{"nope"}, Reason: "x"},
			want:  domain.ErrInvalidInput,
		},
		{
			name: "duplicate canonical invoice id",
			id:   testUnallocatePaymentID,
			input: domain.UnallocateInput{
				InvoiceIDs: []string{testUnallocateInvoiceA, strings.ToUpper(testUnallocateInvoiceA)},
				Reason:     "x",
			},
			want: domain.ErrDuplicateInvoice,
		},
		{
			name: "reversal date before payment date",
			id:   testUnallocatePaymentID,
			input: domain.UnallocateInput{
				InvoiceIDs:   []string{testUnallocateInvoiceA},
				ReversalDate: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC),
				Reason:       "x",
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "payment lookup error",
			setup: func(repo *stubPaymentRepository) {
				repo.getErr = domain.ErrNotFound
			},
			id: testUnallocatePaymentID,
			input: domain.UnallocateInput{
				InvoiceIDs: []string{testUnallocateInvoiceA}, ReversalDate: validReversalDate, Reason: "x",
			},
			want: domain.ErrNotFound,
		},
		{
			name: "repo create error propagates",
			setup: func(repo *stubPaymentRepository) {
				repo.createErr = domain.ErrUnallocateApprovalPending
			},
			id: testUnallocatePaymentID,
			input: domain.UnallocateInput{
				InvoiceIDs: []string{testUnallocateInvoiceA}, ReversalDate: validReversalDate, Reason: "x",
			},
			want: domain.ErrUnallocateApprovalPending,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubPaymentRepository{
				payment:     unallocateTestPayment(),
				allocations: unallocateTestAllocations(),
			}
			if tt.setup != nil {
				tt.setup(repo)
			}
			service := NewPaymentService(repo, nil, nil, nil)

			request, payment, err := service.PrepareUnallocate(unallocateTestContext(), tt.id, tt.input)
			if !errors.Is(err, tt.want) {
				t.Fatalf("PrepareUnallocate() error = %v, want %v", err, tt.want)
			}
			if request != nil || payment != nil {
				t.Fatalf("PrepareUnallocate() = %#v, %#v, want nils", request, payment)
			}
		})
	}
}

func TestPrepareUnallocateDelegatesMissingAllocationToRepository(t *testing.T) {
	repo := &stubPaymentRepository{
		payment:     unallocateTestPayment(),
		allocations: unallocateTestAllocations(),
		createErr:   domain.ErrAllocationNotFound,
	}
	service := NewPaymentService(repo, nil, nil, nil)

	_, _, err := service.PrepareUnallocate(unallocateTestContext(), testUnallocatePaymentID, domain.UnallocateInput{
		InvoiceIDs:   []string{testUnallocateInvoiceA, testUnallocateInvoiceB},
		ReversalDate: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC),
		Reason:       "missing",
	})
	if !errors.Is(err, domain.ErrAllocationNotFound) {
		t.Fatalf("PrepareUnallocate() error = %v, want ErrAllocationNotFound", err)
	}
	if repo.createCalls != 1 {
		t.Fatalf("PrepareUnallocate() create calls = %d, want 1", repo.createCalls)
	}
}

func TestExecuteUnallocateRequestSuccess(t *testing.T) {
	repo := &stubPaymentRepository{
		payment: unallocateTestPayment(),
		request: pendingUnallocateRequest(),
	}
	service := NewPaymentService(repo, nil, nil, nil)

	if err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); err != nil {
		t.Fatalf("ExecuteUnallocateRequest() error = %v", err)
	}
	if repo.unallocCalls != 1 {
		t.Fatalf("ExecuteUnallocateRequest() unallocate calls = %d, want 1", repo.unallocCalls)
	}
	if repo.lastUnallocFlt.DataScope != "all" || repo.lastUnallocFlt.TenantID != "tenant-1" {
		t.Fatalf("ExecuteUnallocateRequest() filter = %+v, want all scope for tenant-1", repo.lastUnallocFlt)
	}
	if repo.lastUnallocTen != "tenant-1" || repo.lastUnallocPay != testUnallocatePaymentID || repo.lastUnallocUsr != "user-1" {
		t.Fatalf("ExecuteUnallocateRequest() args = tenant=%q payment=%q user=%q",
			repo.lastUnallocTen, repo.lastUnallocPay, repo.lastUnallocUsr)
	}
	if repo.lastUnallocIn.Reason != "wrong allocation" ||
		repo.lastUnallocIn.ApprovalRequestID != testUnallocateRequestID ||
		!repo.lastUnallocIn.ReversalDate.Equal(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)) ||
		len(repo.lastUnallocIn.InvoiceIDs) != 2 ||
		repo.lastUnallocIn.InvoiceIDs[0] != testUnallocateInvoiceA ||
		repo.lastUnallocIn.InvoiceIDs[1] != testUnallocateInvoiceB {
		t.Fatalf("ExecuteUnallocateRequest() input = %+v, want stored request fields with approval request id", repo.lastUnallocIn)
	}
	if repo.markCalls != 0 {
		t.Fatalf("ExecuteUnallocateRequest() mark = calls=%d, want 0 (executed mark is atomic in Unallocate)", repo.markCalls)
	}
}

func TestExecuteUnallocateRequestStateHandling(t *testing.T) {
	t.Run("already executed is idempotent", func(t *testing.T) {
		request := pendingUnallocateRequest()
		request.Status = domain.PaymentUnallocationStatusExecuted
		repo := &stubPaymentRepository{request: request}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("ExecuteUnallocateRequest() error = %v", err)
		}
		if repo.unallocCalls != 0 || repo.markCalls != 0 {
			t.Fatalf("ExecuteUnallocateRequest() calls unalloc=%d mark=%d, want none", repo.unallocCalls, repo.markCalls)
		}
	})

	t.Run("rejected is not pending", func(t *testing.T) {
		request := pendingUnallocateRequest()
		request.Status = domain.PaymentUnallocationStatusRejected
		repo := &stubPaymentRepository{request: request}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, domain.ErrUnallocateNotPending) {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want ErrUnallocateNotPending", err)
		}
		if repo.unallocCalls != 0 || repo.markCalls != 0 {
			t.Fatalf("ExecuteUnallocateRequest() calls unalloc=%d mark=%d, want none", repo.unallocCalls, repo.markCalls)
		}
	})

	t.Run("invalid request id", func(t *testing.T) {
		repo := &stubPaymentRepository{}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateRequest(unallocateTestContext(), "not-a-uuid")
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want ErrInvalidInput", err)
		}
		if repo.getRequestCalls != 0 {
			t.Fatalf("ExecuteUnallocateRequest() get request calls = %d, want 0", repo.getRequestCalls)
		}
	})

	t.Run("request lookup error", func(t *testing.T) {
		repo := &stubPaymentRepository{getRequestErr: domain.ErrNotFound}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want ErrNotFound", err)
		}
	})

	t.Run("unallocate error propagates", func(t *testing.T) {
		boom := errors.New("boom")
		repo := &stubPaymentRepository{
			request:       pendingUnallocateRequest(),
			unallocateErr: boom,
		}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, boom) {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want boom", err)
		}
		if repo.markCalls != 0 {
			t.Fatalf("ExecuteUnallocateRequest() mark calls = %d, want 0", repo.markCalls)
		}
	})

	t.Run("success does not run a separate mark call", func(t *testing.T) {
		repo := &stubPaymentRepository{
			payment: unallocateTestPayment(),
			request: pendingUnallocateRequest(),
			markErr: errors.New("mark should not be called"),
		}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("ExecuteUnallocateRequest() error = %v", err)
		}
		if repo.markCalls != 0 {
			t.Fatalf("ExecuteUnallocateRequest() mark calls = %d, want 0", repo.markCalls)
		}
	})
}

func TestExecuteUnallocateRequestDefensiveRecovery(t *testing.T) {
	t.Run("missing allocations recovers as executed", func(t *testing.T) {
		repo := &stubPaymentRepository{
			payment:       unallocateTestPayment(),
			request:       pendingUnallocateRequest(),
			unallocateErr: domain.ErrAllocationNotFound,
			allocations: []*domain.PaymentAllocation{
				{ID: "alloc-c", PaymentID: testUnallocatePaymentID, InvoiceID: testUnallocateInvoiceC},
			},
		}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want nil recovery", err)
		}
		if repo.listCalls != 1 || repo.lastListFilter.DataScope != "all" {
			t.Fatalf("ExecuteUnallocateRequest() recovery list calls=%d filter=%+v, want all scope", repo.listCalls, repo.lastListFilter)
		}
		if repo.markCalls != 1 || repo.lastMarkStat != domain.PaymentUnallocationStatusExecuted {
			t.Fatalf("ExecuteUnallocateRequest() recovery mark = calls=%d status=%q, want executed", repo.markCalls, repo.lastMarkStat)
		}
	})

	t.Run("payment not allocated error also recovers when allocations gone", func(t *testing.T) {
		repo := &stubPaymentRepository{
			payment:       unallocateTestPayment(),
			request:       pendingUnallocateRequest(),
			unallocateErr: domain.ErrPaymentNotAllocated,
			allocations:   []*domain.PaymentAllocation{},
		}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want nil recovery", err)
		}
		if repo.markCalls != 1 || repo.lastMarkStat != domain.PaymentUnallocationStatusExecuted {
			t.Fatalf("ExecuteUnallocateRequest() recovery mark = calls=%d status=%q, want executed", repo.markCalls, repo.lastMarkStat)
		}
	})

	t.Run("remaining selected allocation is not recovered", func(t *testing.T) {
		repo := &stubPaymentRepository{
			payment:       unallocateTestPayment(),
			request:       pendingUnallocateRequest(),
			unallocateErr: domain.ErrAllocationNotFound,
			allocations: []*domain.PaymentAllocation{
				{ID: "alloc-a", PaymentID: testUnallocatePaymentID, InvoiceID: testUnallocateInvoiceA},
			},
		}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, domain.ErrAllocationNotFound) {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want ErrAllocationNotFound", err)
		}
		if repo.markCalls != 0 {
			t.Fatalf("ExecuteUnallocateRequest() mark calls = %d, want 0", repo.markCalls)
		}
	})

	t.Run("recovery mark error propagates", func(t *testing.T) {
		boom := errors.New("mark recovery failed")
		repo := &stubPaymentRepository{
			payment:       unallocateTestPayment(),
			request:       pendingUnallocateRequest(),
			unallocateErr: domain.ErrAllocationNotFound,
			allocations:   []*domain.PaymentAllocation{},
			markErr:       boom,
		}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, boom) {
			t.Fatalf("ExecuteUnallocateRequest() error = %v, want mark recovery failed", err)
		}
	})
}

func TestValidateCancelUnallocateRequest(t *testing.T) {
	tests := []struct {
		name   string
		status string
		want   error
	}{
		{name: "pending can cancel", status: domain.PaymentUnallocationStatusPendingApproval},
		{name: "cancelled can retry", status: domain.PaymentUnallocationStatusCancelled},
		{name: "executed cannot cancel", status: domain.PaymentUnallocationStatusExecuted, want: domain.ErrUnallocateNotPending},
		{name: "rejected cannot cancel", status: domain.PaymentUnallocationStatusRejected, want: domain.ErrUnallocateNotPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := pendingUnallocateRequest()
			request.Status = tt.status
			repo := &stubPaymentRepository{request: request}
			service := NewPaymentService(repo, nil, nil, nil)

			err := service.ValidateCancelUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("ValidateCancelUnallocateRequest() error = %v, want nil", err)
				}
			} else if !errors.Is(err, tt.want) {
				t.Fatalf("ValidateCancelUnallocateRequest() error = %v, want %v", err, tt.want)
			}
			if repo.getRequestCalls != 1 {
				t.Fatalf("GetUnallocationRequest calls = %d, want 1", repo.getRequestCalls)
			}
		})
	}

	t.Run("invalid id", func(t *testing.T) {
		repo := &stubPaymentRepository{}
		service := NewPaymentService(repo, nil, nil, nil)
		if err := service.ValidateCancelUnallocateRequest(unallocateTestContext(), "not-a-uuid"); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ValidateCancelUnallocateRequest() error = %v, want ErrInvalidInput", err)
		}
		if repo.getRequestCalls != 0 {
			t.Fatalf("GetUnallocationRequest calls = %d, want 0", repo.getRequestCalls)
		}
	})

	t.Run("lookup error propagates", func(t *testing.T) {
		repo := &stubPaymentRepository{getRequestErr: domain.ErrNotFound}
		service := NewPaymentService(repo, nil, nil, nil)
		if err := service.ValidateCancelUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ValidateCancelUnallocateRequest() error = %v, want ErrNotFound", err)
		}
	})
}

func TestRejectAndCancelUnallocateRequest(t *testing.T) {
	t.Run("reject marks rejected", func(t *testing.T) {
		repo := &stubPaymentRepository{}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.RejectUnallocateRequest(unallocateTestContext(), strings.ToUpper(testUnallocateRequestID)); err != nil {
			t.Fatalf("RejectUnallocateRequest() error = %v", err)
		}
		if repo.markCalls != 1 || repo.lastMarkTen != "tenant-1" || repo.lastMarkID != testUnallocateRequestID ||
			repo.lastMarkStat != domain.PaymentUnallocationStatusRejected {
			t.Fatalf("RejectUnallocateRequest() mark = calls=%d tenant=%q id=%q status=%q",
				repo.markCalls, repo.lastMarkTen, repo.lastMarkID, repo.lastMarkStat)
		}
	})

	t.Run("cancel marks cancelled", func(t *testing.T) {
		repo := &stubPaymentRepository{}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.CancelUnallocateRequest(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("CancelUnallocateRequest() error = %v", err)
		}
		if repo.markCalls != 1 || repo.lastMarkStat != domain.PaymentUnallocationStatusCancelled {
			t.Fatalf("CancelUnallocateRequest() mark = calls=%d status=%q", repo.markCalls, repo.lastMarkStat)
		}
	})

	t.Run("invalid request id", func(t *testing.T) {
		repo := &stubPaymentRepository{}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.RejectUnallocateRequest(unallocateTestContext(), "not-a-uuid")
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("RejectUnallocateRequest() error = %v, want ErrInvalidInput", err)
		}
		if repo.markCalls != 0 {
			t.Fatalf("RejectUnallocateRequest() mark calls = %d, want 0", repo.markCalls)
		}
	})

	t.Run("mark error propagates", func(t *testing.T) {
		boom := errors.New("not pending")
		repo := &stubPaymentRepository{markErr: boom}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.CancelUnallocateRequest(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, boom) {
			t.Fatalf("CancelUnallocateRequest() error = %v, want not pending", err)
		}
	})
}

func TestUnallocateApprovalWrappers(t *testing.T) {
	t.Run("execute approved delegates", func(t *testing.T) {
		repo := &stubPaymentRepository{
			payment: unallocateTestPayment(),
			request: pendingUnallocateRequest(),
		}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.ExecuteUnallocateForApproval(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("ExecuteUnallocateForApproval() error = %v", err)
		}
		if repo.unallocCalls != 1 || repo.markCalls != 0 ||
			repo.lastUnallocIn.ApprovalRequestID != testUnallocateRequestID {
			t.Fatalf("ExecuteUnallocateForApproval() calls unalloc=%d mark=%d approval_request_id=%q",
				repo.unallocCalls, repo.markCalls, repo.lastUnallocIn.ApprovalRequestID)
		}
	})

	t.Run("reject delegates", func(t *testing.T) {
		repo := &stubPaymentRepository{}
		service := NewPaymentService(repo, nil, nil, nil)

		if err := service.RejectUnallocateForApproval(unallocateTestContext(), testUnallocateRequestID); err != nil {
			t.Fatalf("RejectUnallocateForApproval() error = %v", err)
		}
		if repo.markCalls != 1 || repo.lastMarkStat != domain.PaymentUnallocationStatusRejected {
			t.Fatalf("RejectUnallocateForApproval() calls mark=%d status=%q",
				repo.markCalls, repo.lastMarkStat)
		}
	})

	t.Run("execute approved propagates error", func(t *testing.T) {
		request := pendingUnallocateRequest()
		request.Status = domain.PaymentUnallocationStatusRejected
		repo := &stubPaymentRepository{request: request}
		service := NewPaymentService(repo, nil, nil, nil)

		err := service.ExecuteUnallocateForApproval(unallocateTestContext(), testUnallocateRequestID)
		if !errors.Is(err, domain.ErrUnallocateNotPending) {
			t.Fatalf("ExecuteUnallocateForApproval() error = %v, want ErrUnallocateNotPending", err)
		}
	})
}
