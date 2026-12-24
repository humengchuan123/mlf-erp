package app

import (
	"context"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
)

type fakeExecutor struct {
	approvedErr error
	rejectedErr error
}

func (f *fakeExecutor) ExecuteApproved(context.Context, string, string) error {
	return f.approvedErr
}

func (f *fakeExecutor) ExecuteRejected(context.Context, string, string) error {
	return f.rejectedErr
}

func TestExecutorRegistryRegisterAndGet(t *testing.T) {
	registry := NewExecutorRegistry()
	executor := &fakeExecutor{}

	if _, ok := registry.Get(domain.DocumentCreditNoteRefund); ok {
		t.Fatal("Get() found executor before registration")
	}

	registry.Register(domain.DocumentCreditNoteRefund, executor)
	got, ok := registry.Get(domain.DocumentCreditNoteRefund)
	if !ok || got != executor {
		t.Fatalf("Get() = %v, %v, want registered executor", got, ok)
	}
	if _, ok := registry.Get(domain.DocumentSalesOrder); ok {
		t.Fatal("Get() found executor for unregistered order type")
	}

	var nilRegistry ExecutorRegistry
	if _, ok := nilRegistry.Get(domain.DocumentCreditNoteRefund); ok {
		t.Fatal("nil registry Get() = true, want false")
	}
	nilRegistry.Register(domain.DocumentCreditNoteRefund, executor)
	registry.Register(domain.DocumentSalesOrder, nil)
	if _, ok := registry.Get(domain.DocumentSalesOrder); ok {
		t.Fatal("Register() stored nil executor")
	}
}
