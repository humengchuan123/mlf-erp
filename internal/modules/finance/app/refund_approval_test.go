package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

const (
	testCreditNoteID = "11111111-1111-4111-8111-111111111111"
	testRefundID     = "22222222-2222-4222-8222-222222222222"
)

type stubCreditNoteRepo struct {
	note       *domain.CreditNote
	getErr     error
	prepared   *domain.CreditNoteRefund
	prepareErr error
	executed   *domain.CreditNoteRefund
	executeErr error
	statusErr  error

	prepareCalls        int
	lastFilter          scope.Filter
	lastPrepareTenantID string
	lastPrepareNoteID   string
	lastPrepareUserID   string
	lastPrepareInput    domain.RefundInput
	lastPrepareCode     string

	executeCalls           int
	lastExecuteTenantID    string
	lastExecuteRefundID    string
	lastExecuteUserID      string
	lastExecuteVoucherCode string

	statusCalls        int
	lastStatusTenantID string
	lastStatusRefundID string
	lastStatus         string

	refundStatus    string
	refundStatusErr error
	getStatusCalls  int
}

func (r *stubCreditNoteRepo) List(
	ctx context.Context,
	filter scope.Filter,
	tenantID, creditType, status, partnerID, keyword string,
	offset, limit int,
) ([]*domain.CreditNote, int, error) {
	return nil, 0, nil
}

func (r *stubCreditNoteRepo) Get(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id string,
) (*domain.CreditNote, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.note, nil
}

func (r *stubCreditNoteRepo) Allocate(
	ctx context.Context,
	filter scope.Filter,
	tenantID, creditNoteID, userID string,
	allocationDate time.Time,
	allocations []*domain.AllocationInput,
) (*domain.CreditNote, error) {
	return nil, nil
}

func (r *stubCreditNoteRepo) AllocationCandidates(
	ctx context.Context,
	filter scope.Filter,
	tenantID, creditNoteID string,
) ([]*domain.Invoice, error) {
	return nil, nil
}

func (r *stubCreditNoteRepo) Refund(
	ctx context.Context,
	filter scope.Filter,
	tenantID, creditNoteID, userID string,
	input domain.RefundInput,
	code, voucherCode string,
) (*domain.CreditNote, error) {
	return nil, nil
}

func (r *stubCreditNoteRepo) PrepareRefund(
	ctx context.Context,
	filter scope.Filter,
	tenantID, creditNoteID, userID string,
	input domain.RefundInput,
	code string,
) (*domain.CreditNoteRefund, error) {
	r.prepareCalls++
	r.lastFilter = filter
	r.lastPrepareTenantID = tenantID
	r.lastPrepareNoteID = creditNoteID
	r.lastPrepareUserID = userID
	r.lastPrepareInput = input
	r.lastPrepareCode = code
	if r.prepareErr != nil {
		return nil, r.prepareErr
	}
	return r.prepared, nil
}

func (r *stubCreditNoteRepo) ExecutePendingRefund(
	ctx context.Context,
	tenantID, refundID, userID, voucherCode string,
) (*domain.CreditNoteRefund, error) {
	r.executeCalls++
	r.lastExecuteTenantID = tenantID
	r.lastExecuteRefundID = refundID
	r.lastExecuteUserID = userID
	r.lastExecuteVoucherCode = voucherCode
	if r.executeErr != nil {
		return nil, r.executeErr
	}
	return r.executed, nil
}

func (r *stubCreditNoteRepo) SetRefundStatus(ctx context.Context, tenantID, refundID, status string) error {
	r.statusCalls++
	r.lastStatusTenantID = tenantID
	r.lastStatusRefundID = refundID
	r.lastStatus = status
	return r.statusErr
}

func (r *stubCreditNoteRepo) GetRefundStatus(ctx context.Context, tenantID, refundID string) (string, error) {
	r.getStatusCalls++
	if r.refundStatusErr != nil {
		return "", r.refundStatusErr
	}
	return r.refundStatus, nil
}

type stubCodeGenerator struct {
	codes    map[string]string
	err      error
	entities []string
}

func (g *stubCodeGenerator) Next(ctx context.Context, tenantID, entity string) (string, error) {
	g.entities = append(g.entities, entity)
	if g.err != nil {
		return "", g.err
	}
	return g.codes[entity], nil
}

func refundTestContext() context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})
	return auth.WithActor(ctx, auth.Actor{
		UserID:    "user-1",
		TenantID:  "tenant-1",
		OrgID:     "org-1",
		DataScope: "all",
	})
}

func refundTestNote() *domain.CreditNote {
	return &domain.CreditNote{
		ID:                  testCreditNoteID,
		TenantID:            "tenant-1",
		OrgID:               "org-1",
		Code:                "CN-001",
		Currency:            "CNY",
		Status:              domain.CreditNoteStatusOpen,
		Amount:              decimal.RequireFromString("100.0000"),
		RemainingAmount:     decimal.RequireFromString("100.0000"),
		RemainingBaseAmount: decimal.RequireFromString("100.0000"),
	}
}

func TestPrepareRefundCreatesPendingRefundWithDefaults(t *testing.T) {
	repo := &stubCreditNoteRepo{note: refundTestNote()}
	prepared := &domain.CreditNoteRefund{
		ID:           testRefundID,
		CreditNoteID: testCreditNoteID,
		Code:         "CNR-001",
		Status:       domain.CreditNoteRefundStatusPendingApproval,
		Amount:       decimal.RequireFromString("12.3457"),
		BaseAmount:   decimal.RequireFromString("12.3457"),
		Currency:     "CNY",
		ExchangeRate: decimal.NewFromInt(1),
		VoucherCode:  "",
		CreatedBy:    "user-1",
	}
	repo.prepared = prepared
	codes := &stubCodeGenerator{codes: map[string]string{"credit_note_refund": "CNR-001"}}
	service := NewCreditNoteService(repo, codes, nil)
	refundDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	refund, note, err := service.PrepareRefund(refundTestContext(), testCreditNoteID, domain.RefundInput{
		RefundDate: refundDate,
		Amount:     decimal.RequireFromString("12.34567"),
		Method:     "",
		Reference:  " REF ",
		Remark:     " NOTE ",
	})
	if err != nil {
		t.Fatalf("PrepareRefund() error = %v", err)
	}
	if refund != prepared {
		t.Fatalf("PrepareRefund() refund = %#v, want prepared refund", refund)
	}
	if note != repo.note {
		t.Fatalf("PrepareRefund() note = %#v, want note", note)
	}
	if repo.prepareCalls != 1 {
		t.Fatalf("PrepareRefund() repo calls = %d, want 1", repo.prepareCalls)
	}
	if repo.lastFilter.DataScope != "all" || repo.lastPrepareTenantID != "tenant-1" ||
		repo.lastPrepareNoteID != testCreditNoteID || repo.lastPrepareUserID != "user-1" ||
		repo.lastPrepareCode != "CNR-001" {
		t.Fatalf("PrepareRefund() repo args = filter=%+v tenant=%q note=%q user=%q code=%q",
			repo.lastFilter, repo.lastPrepareTenantID, repo.lastPrepareNoteID,
			repo.lastPrepareUserID, repo.lastPrepareCode)
	}
	input := repo.lastPrepareInput
	if input.Method != "bank" {
		t.Fatalf("PrepareRefund() method = %q, want bank", input.Method)
	}
	if !input.Amount.Equal(decimal.RequireFromString("12.3457")) {
		t.Fatalf("PrepareRefund() amount = %s, want 12.3457", input.Amount)
	}
	if !input.ExchangeRate.Equal(decimal.NewFromInt(1)) {
		t.Fatalf("PrepareRefund() exchange rate = %s, want 1", input.ExchangeRate)
	}
	if !input.RefundDate.Equal(refundDate) {
		t.Fatalf("PrepareRefund() refund date = %s, want %s", input.RefundDate, refundDate)
	}
	if input.Reference != "REF" || input.Remark != "NOTE" {
		t.Fatalf("PrepareRefund() reference/remark = %q/%q, want REF/NOTE", input.Reference, input.Remark)
	}
	if len(codes.entities) != 1 || codes.entities[0] != "credit_note_refund" {
		t.Fatalf("PrepareRefund() code entities = %v, want [credit_note_refund]", codes.entities)
	}
}

func TestPrepareRefundValidations(t *testing.T) {
	t.Run("closed note", func(t *testing.T) {
		note := refundTestNote()
		note.Status = domain.CreditNoteStatusApplied
		repo := &stubCreditNoteRepo{note: note}
		codes := &stubCodeGenerator{codes: map[string]string{}}
		service := NewCreditNoteService(repo, codes, nil)

		_, _, err := service.PrepareRefund(refundTestContext(), testCreditNoteID, domain.RefundInput{
			Amount: decimal.NewFromInt(10),
		})
		if !errors.Is(err, domain.ErrCreditNoteClosed) {
			t.Fatalf("PrepareRefund() error = %v, want ErrCreditNoteClosed", err)
		}
		if repo.prepareCalls != 0 {
			t.Fatalf("PrepareRefund() repo calls = %d, want 0", repo.prepareCalls)
		}
	})

	t.Run("cash base rounds to zero", func(t *testing.T) {
		note := refundTestNote()
		note.Currency = "USD"
		repo := &stubCreditNoteRepo{note: note}
		codes := &stubCodeGenerator{codes: map[string]string{}}
		service := NewCreditNoteService(repo, codes, nil)

		_, _, err := service.PrepareRefund(refundTestContext(), testCreditNoteID, domain.RefundInput{
			Amount:       decimal.RequireFromString("0.0010"),
			ExchangeRate: decimal.RequireFromString("0.0001"),
		})
		if !errors.Is(err, domain.ErrRefundAmountTooSmall) {
			t.Fatalf("PrepareRefund() error = %v, want ErrRefundAmountTooSmall", err)
		}
		if repo.prepareCalls != 0 || len(codes.entities) != 0 {
			t.Fatalf("PrepareRefund() calls repo=%d codes=%v, want none", repo.prepareCalls, codes.entities)
		}
	})

	t.Run("invalid note id", func(t *testing.T) {
		repo := &stubCreditNoteRepo{note: refundTestNote()}
		service := NewCreditNoteService(repo, &stubCodeGenerator{}, nil)

		_, _, err := service.PrepareRefund(refundTestContext(), "not-a-uuid", domain.RefundInput{
			Amount: decimal.NewFromInt(10),
		})
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("PrepareRefund() error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestExecuteRefundGeneratesVoucherCode(t *testing.T) {
	executed := &domain.CreditNoteRefund{
		ID:     testRefundID,
		Status: domain.CreditNoteRefundStatusPosted,
	}
	repo := &stubCreditNoteRepo{executed: executed}
	codes := &stubCodeGenerator{codes: map[string]string{"gl_voucher": "GL-001"}}
	service := NewCreditNoteService(repo, codes, nil)

	refund, err := service.ExecuteRefund(refundTestContext(), testRefundID)
	if err != nil {
		t.Fatalf("ExecuteRefund() error = %v", err)
	}
	if refund != executed {
		t.Fatalf("ExecuteRefund() refund = %#v, want executed refund", refund)
	}
	if repo.executeCalls != 1 {
		t.Fatalf("ExecuteRefund() repo calls = %d, want 1", repo.executeCalls)
	}
	if repo.lastExecuteTenantID != "tenant-1" || repo.lastExecuteRefundID != testRefundID ||
		repo.lastExecuteUserID != "user-1" || repo.lastExecuteVoucherCode != "GL-001" {
		t.Fatalf("ExecuteRefund() repo args = tenant=%q refund=%q user=%q voucher=%q",
			repo.lastExecuteTenantID, repo.lastExecuteRefundID,
			repo.lastExecuteUserID, repo.lastExecuteVoucherCode)
	}
	if len(codes.entities) != 1 || codes.entities[0] != "gl_voucher" {
		t.Fatalf("ExecuteRefund() code entities = %v, want [gl_voucher]", codes.entities)
	}
}

func TestExecuteRefundErrors(t *testing.T) {
	t.Run("repo error propagates", func(t *testing.T) {
		repo := &stubCreditNoteRepo{executeErr: domain.ErrCreditNoteClosed}
		codes := &stubCodeGenerator{codes: map[string]string{"gl_voucher": "GL-002"}}
		service := NewCreditNoteService(repo, codes, nil)

		_, err := service.ExecuteRefund(refundTestContext(), testRefundID)
		if !errors.Is(err, domain.ErrCreditNoteClosed) {
			t.Fatalf("ExecuteRefund() error = %v, want ErrCreditNoteClosed", err)
		}
	})

	t.Run("invalid refund id", func(t *testing.T) {
		repo := &stubCreditNoteRepo{}
		codes := &stubCodeGenerator{codes: map[string]string{"gl_voucher": "GL-003"}}
		service := NewCreditNoteService(repo, codes, nil)

		_, err := service.ExecuteRefund(refundTestContext(), "not-a-uuid")
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ExecuteRefund() error = %v, want ErrInvalidInput", err)
		}
		if repo.executeCalls != 0 || len(codes.entities) != 0 {
			t.Fatalf("ExecuteRefund() calls repo=%d codes=%v, want none", repo.executeCalls, codes.entities)
		}
	})
}

func TestValidateCancelRefund(t *testing.T) {
	tests := []struct {
		name   string
		status string
		want   error
	}{
		{name: "pending can cancel", status: domain.CreditNoteRefundStatusPendingApproval},
		{name: "cancelled can retry", status: domain.CreditNoteRefundStatusCancelled},
		{name: "posted cannot cancel", status: domain.CreditNoteRefundStatusPosted, want: domain.ErrRefundNotPending},
		{name: "rejected cannot cancel", status: domain.CreditNoteRefundStatusRejected, want: domain.ErrRefundNotPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubCreditNoteRepo{refundStatus: tt.status}
			service := NewCreditNoteService(repo, nil, nil)
			err := service.ValidateCancelRefund(refundTestContext(), testRefundID)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("ValidateCancelRefund() error = %v, want nil", err)
				}
			} else if !errors.Is(err, tt.want) {
				t.Fatalf("ValidateCancelRefund() error = %v, want %v", err, tt.want)
			}
			if repo.getStatusCalls != 1 {
				t.Fatalf("GetRefundStatus calls = %d, want 1", repo.getStatusCalls)
			}
		})
	}

	t.Run("invalid id", func(t *testing.T) {
		repo := &stubCreditNoteRepo{}
		service := NewCreditNoteService(repo, nil, nil)
		if err := service.ValidateCancelRefund(refundTestContext(), "not-a-uuid"); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ValidateCancelRefund() error = %v, want ErrInvalidInput", err)
		}
		if repo.getStatusCalls != 0 {
			t.Fatalf("GetRefundStatus calls = %d, want 0", repo.getStatusCalls)
		}
	})

	t.Run("lookup error propagates", func(t *testing.T) {
		repo := &stubCreditNoteRepo{refundStatusErr: domain.ErrNotFound}
		service := NewCreditNoteService(repo, nil, nil)
		if err := service.ValidateCancelRefund(refundTestContext(), testRefundID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ValidateCancelRefund() error = %v, want ErrNotFound", err)
		}
	})
}

func TestRefundApprovalCallbacks(t *testing.T) {
	t.Run("execute approved", func(t *testing.T) {
		repo := &stubCreditNoteRepo{executed: &domain.CreditNoteRefund{ID: testRefundID}}
		codes := &stubCodeGenerator{codes: map[string]string{"gl_voucher": "GL-004"}}
		service := NewCreditNoteService(repo, codes, nil)

		if err := service.ExecuteRefundForApproval(refundTestContext(), testRefundID); err != nil {
			t.Fatalf("ExecuteRefundForApproval() error = %v", err)
		}
		if repo.executeCalls != 1 || repo.lastExecuteVoucherCode != "GL-004" {
			t.Fatalf("ExecuteRefundForApproval() calls=%d voucher=%q", repo.executeCalls, repo.lastExecuteVoucherCode)
		}
	})

	t.Run("execute approved propagates error", func(t *testing.T) {
		repo := &stubCreditNoteRepo{executeErr: domain.ErrRefundNotPending}
		codes := &stubCodeGenerator{codes: map[string]string{"gl_voucher": "GL-005"}}
		service := NewCreditNoteService(repo, codes, nil)

		err := service.ExecuteRefundForApproval(refundTestContext(), testRefundID)
		if !errors.Is(err, domain.ErrRefundNotPending) {
			t.Fatalf("ExecuteRefundForApproval() error = %v, want ErrRefundNotPending", err)
		}
	})

	t.Run("reject marks rejected", func(t *testing.T) {
		repo := &stubCreditNoteRepo{}
		service := NewCreditNoteService(repo, &stubCodeGenerator{}, nil)

		if err := service.RejectRefundForApproval(refundTestContext(), testRefundID); err != nil {
			t.Fatalf("RejectRefundForApproval() error = %v", err)
		}
		if repo.statusCalls != 1 || repo.lastStatusTenantID != "tenant-1" ||
			repo.lastStatusRefundID != testRefundID || repo.lastStatus != domain.CreditNoteRefundStatusRejected {
			t.Fatalf("RejectRefundForApproval() args = calls=%d tenant=%q refund=%q status=%q",
				repo.statusCalls, repo.lastStatusTenantID, repo.lastStatusRefundID, repo.lastStatus)
		}
	})

	t.Run("cancel marks cancelled", func(t *testing.T) {
		repo := &stubCreditNoteRepo{}
		service := NewCreditNoteService(repo, &stubCodeGenerator{}, nil)

		if err := service.CancelRefund(refundTestContext(), testRefundID); err != nil {
			t.Fatalf("CancelRefund() error = %v", err)
		}
		if repo.statusCalls != 1 || repo.lastStatus != domain.CreditNoteRefundStatusCancelled {
			t.Fatalf("CancelRefund() args = calls=%d status=%q", repo.statusCalls, repo.lastStatus)
		}
	})

	t.Run("invalid refund id", func(t *testing.T) {
		repo := &stubCreditNoteRepo{}
		service := NewCreditNoteService(repo, &stubCodeGenerator{}, nil)

		if err := service.RejectRefundForApproval(refundTestContext(), "not-a-uuid"); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("RejectRefundForApproval() error = %v, want ErrInvalidInput", err)
		}
		if repo.statusCalls != 0 {
			t.Fatalf("RejectRefundForApproval() repo calls = %d, want 0", repo.statusCalls)
		}
	})
}
