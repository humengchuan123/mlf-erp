package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type stubBatchRepo struct {
	lastBatchQuery   domain.BatchQuery
	lastSerialQuery  domain.SerialQuery
	traceBatchCalls  int
	traceSerialCalls int
	lastBatchID      string
	lastSerialNo     string
	lastMaterialID   string
}

func (r *stubBatchRepo) ListBatches(
	_ context.Context, _ scope.Filter, _ string, query domain.BatchQuery,
) ([]*domain.BatchBalance, int, error) {
	r.lastBatchQuery = query
	return nil, 0, nil
}

func (r *stubBatchRepo) ListSerials(
	_ context.Context, _ scope.Filter, _ string, query domain.SerialQuery,
) ([]*domain.SerialRecord, int, error) {
	r.lastSerialQuery = query
	return nil, 0, nil
}

func (r *stubBatchRepo) TraceBatch(
	_ context.Context, _ scope.Filter, _ string, batchID string,
) (*domain.Traceability, error) {
	r.traceBatchCalls++
	r.lastBatchID = batchID
	return &domain.Traceability{}, nil
}

func (r *stubBatchRepo) TraceSerial(
	_ context.Context, _ scope.Filter, _ string, serialNo, materialID string,
) (*domain.Traceability, error) {
	r.traceSerialCalls++
	r.lastSerialNo = serialNo
	r.lastMaterialID = materialID
	return &domain.Traceability{}, nil
}

func TestBatchServiceTraceabilitySelectorValidation(t *testing.T) {
	repo := &stubBatchRepo{}
	svc := NewBatchService(repo)
	ctx := inventoryOpsTestContext()
	batchID := "11111111-1111-1111-1111-111111111111"
	materialID := "22222222-2222-2222-2222-222222222222"

	invalid := []struct {
		batchID, serialNo, materialID string
	}{
		{"", "", ""},
		{"not-a-uuid", "", ""},
		{batchID, "SN-1", ""},
		{"", "SN-1", "bad-material"},
	}
	for _, tt := range invalid {
		if _, err := svc.Traceability(ctx, tt.batchID, tt.serialNo, tt.materialID); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("Traceability(%q, %q, %q) error = %v, want ErrInvalidInput", tt.batchID, tt.serialNo, tt.materialID, err)
		}
	}
	if repo.traceBatchCalls != 0 || repo.traceSerialCalls != 0 {
		t.Fatalf("repo called on invalid selector: batch=%d serial=%d", repo.traceBatchCalls, repo.traceSerialCalls)
	}

	if _, err := svc.Traceability(ctx, " "+batchID+" ", "", ""); err != nil {
		t.Fatalf("TraceBatch error = %v", err)
	}
	if repo.traceBatchCalls != 1 || repo.lastBatchID != batchID {
		t.Fatalf("TraceBatch calls=%d id=%q", repo.traceBatchCalls, repo.lastBatchID)
	}
	if _, err := svc.Traceability(ctx, "", " SN-1 ", materialID); err != nil {
		t.Fatalf("TraceSerial error = %v", err)
	}
	if repo.traceSerialCalls != 1 || repo.lastSerialNo != "SN-1" || repo.lastMaterialID != materialID {
		t.Fatalf("TraceSerial calls=%d serial=%q material=%q", repo.traceSerialCalls, repo.lastSerialNo, repo.lastMaterialID)
	}
}

func TestBatchServiceListValidation(t *testing.T) {
	repo := &stubBatchRepo{}
	svc := NewBatchService(repo)
	ctx := inventoryOpsTestContext()
	expired := true
	before := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

	if _, _, err := svc.ListBatches(ctx, "bad", "", "", &expired, &before, 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ListBatches bad material error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := svc.ListBatches(ctx, "", "", " kw ", &expired, &before, 2, 10); err != nil {
		t.Fatalf("ListBatches error = %v", err)
	}
	got := repo.lastBatchQuery
	if got.Keyword != "kw" || got.Expired == nil || !*got.Expired || got.ExpiryBefore == nil ||
		got.ExpiryBefore.Format("2006-01-02") != "2026-12-31" || got.Offset != 10 || got.Limit != 10 {
		t.Fatalf("ListBatches query = %+v", got)
	}

	if _, _, err := svc.ListSerials(ctx, "", "", "", "bad", "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ListSerials bad status error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := svc.ListSerials(ctx, "bad-id", "", "", "", "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ListSerials bad material error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := svc.ListSerials(ctx, "", "", "", "shipped", " kw ", 2, 20); err != nil {
		t.Fatalf("ListSerials error = %v", err)
	}
	gotSerial := repo.lastSerialQuery
	if gotSerial.Status != "shipped" || gotSerial.Keyword != "kw" || gotSerial.Offset != 20 || gotSerial.Limit != 20 {
		t.Fatalf("ListSerials query = %+v", gotSerial)
	}
}
