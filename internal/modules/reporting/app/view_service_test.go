package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
)

type fakeViewRepo struct {
	views   []*domain.ReportView
	byID    map[string]*domain.ReportView
	listErr error

	listCalls     int
	listTenant    string
	listActor     string
	listSuper     bool
	listReportKey string
	listResult    []*domain.ReportView

	findCalls  int
	findTenant string
	findID     string
	findResult *domain.ReportView
	findErr    error

	createCalls  int
	createdInput *domain.ReportView
	createResult *domain.ReportView
	createErr    error

	updateCalls  int
	updatedInput *domain.ReportView
	updateResult *domain.ReportView
	updateErr    error

	deleteCalls  int
	deleteTenant string
	deleteID     string
	deleteErr    error
}

func (f *fakeViewRepo) ListAccessible(_ context.Context, tenantID, actorUserID string, isSuperAdmin bool, reportKey string) ([]*domain.ReportView, error) {
	f.listCalls++
	f.listTenant, f.listActor, f.listSuper, f.listReportKey = tenantID, actorUserID, isSuperAdmin, reportKey
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.listResult != nil {
		return f.listResult, nil
	}
	return f.views, nil
}

func (f *fakeViewRepo) FindByID(_ context.Context, tenantID, id string) (*domain.ReportView, error) {
	f.findCalls++
	f.findTenant, f.findID = tenantID, id
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.findResult != nil {
		return f.findResult, nil
	}
	if f.byID != nil {
		if view, ok := f.byID[id]; ok {
			return view, nil
		}
	}
	for _, view := range f.views {
		if view != nil && view.ID == id && (view.TenantID == "" || view.TenantID == tenantID) {
			return view, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (f *fakeViewRepo) Create(_ context.Context, view *domain.ReportView) (*domain.ReportView, error) {
	f.createCalls++
	f.createdInput = view
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.createResult != nil {
		return f.createResult, nil
	}
	return view, nil
}

func (f *fakeViewRepo) Update(_ context.Context, view *domain.ReportView) (*domain.ReportView, error) {
	f.updateCalls++
	f.updatedInput = view
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	if f.updateResult != nil {
		return f.updateResult, nil
	}
	return view, nil
}

func (f *fakeViewRepo) Delete(_ context.Context, tenantID, id string) error {
	f.deleteCalls++
	f.deleteTenant, f.deleteID = tenantID, id
	return f.deleteErr
}

func opsActorCtx(actor auth.Actor) context.Context {
	return auth.WithActor(context.Background(), actor)
}

func newViewFixture(ownerID string, shared bool) *domain.ReportView {
	return &domain.ReportView{
		ID:        "v1",
		TenantID:  "t1",
		OwnerID:   ownerID,
		OwnerName: "Owner",
		Name:      "Old View",
		ReportKey: "inventory-balance",
		Params:    map[string]string{"keyword": "old"},
		IsShared:  shared,
		CreatedAt: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC),
	}
}

func TestViewServiceCreate(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	lower := strings.ToLower(upper)
	ctx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})

	t.Run("creates normalized view with owner fields", func(t *testing.T) {
		repo := &fakeViewRepo{}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }

		created, err := service.Create(ctx, ViewInput{
			Name:      "  My Sales View  ",
			ReportKey: " sales-summary ",
			Params: map[string]string{
				"customer_id": " " + upper + " ",
				"start_date":  " 2026-12-01 ",
				"end_date":    "2026-12-31",
			},
			IsShared: true,
		})
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if repo.createCalls != 1 || repo.createdInput == nil {
			t.Fatalf("repo.Create calls = %d, input = %v", repo.createCalls, repo.createdInput)
		}
		stored := repo.createdInput
		if _, err := uuid.Parse(stored.ID); err != nil {
			t.Fatalf("view ID %q is not a UUID: %v", stored.ID, err)
		}
		if stored.TenantID != "t1" || stored.OwnerID != "u1" {
			t.Fatalf("stored tenant/owner = %q/%q, want t1/u1", stored.TenantID, stored.OwnerID)
		}
		if stored.Name != "My Sales View" || stored.ReportKey != "sales-summary" {
			t.Fatalf("stored name/report_key = %q/%q", stored.Name, stored.ReportKey)
		}
		wantParams := map[string]string{"customer_id": lower, "start_date": "2026-12-01", "end_date": "2026-12-31"}
		if !reflect.DeepEqual(stored.Params, wantParams) {
			t.Fatalf("stored params = %v, want %v", stored.Params, wantParams)
		}
		if !stored.IsShared || !stored.IsOwner {
			t.Fatalf("stored shared/owner = %v/%v, want true/true", stored.IsShared, stored.IsOwner)
		}
		if !stored.CreatedAt.Equal(now) || !stored.UpdatedAt.Equal(now) || stored.CreatedAt.Location() != time.UTC || stored.UpdatedAt.Location() != time.UTC {
			t.Fatalf("stored timestamps = %v/%v, want %v UTC", stored.CreatedAt, stored.UpdatedAt, now)
		}
		if created == nil || created.ID != stored.ID || !created.IsOwner || created.Params == nil {
			t.Fatalf("created = %+v", created)
		}
	})

	t.Run("only explicit params are stored", func(t *testing.T) {
		repo := &fakeViewRepo{}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		created, err := service.Create(ctx, ViewInput{
			Name:      "Only Customer",
			ReportKey: "sales-summary",
			Params:    map[string]string{"customer_id": upper},
		})
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		want := map[string]string{"customer_id": lower}
		if !reflect.DeepEqual(created.Params, want) {
			t.Fatalf("created params = %v, want %v", created.Params, want)
		}
	})

	t.Run("nil params becomes non-nil empty object", func(t *testing.T) {
		repo := &fakeViewRepo{}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		created, err := service.Create(ctx, ViewInput{Name: "No Params", ReportKey: "inventory-balance"})
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if repo.createdInput.Params == nil || len(repo.createdInput.Params) != 0 {
			t.Fatalf("stored params = %#v, want non-nil empty map", repo.createdInput.Params)
		}
		if created.Params == nil {
			t.Fatal("created.Params = nil, want non-nil")
		}
		encoded, err := json.Marshal(created)
		if err != nil {
			t.Fatalf("marshal created view: %v", err)
		}
		if !strings.Contains(string(encoded), `"params":{}`) {
			t.Fatalf("created view JSON = %s, want empty params object", encoded)
		}
	})

	t.Run("timestamps use UTC", func(t *testing.T) {
		zone := time.FixedZone("UTC+8", 8*60*60)
		localNow := time.Date(2027, 1, 1, 1, 30, 0, 0, zone)
		repo := &fakeViewRepo{}
		service := NewViewService(repo)
		service.now = func() time.Time { return localNow }
		created, err := service.Create(ctx, ViewInput{Name: "UTC", ReportKey: "inventory-balance"})
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		want := time.Date(2026, 12, 31, 17, 30, 0, 0, time.UTC)
		if !created.CreatedAt.Equal(want) || created.CreatedAt.Location() != time.UTC ||
			!created.UpdatedAt.Equal(want) || created.UpdatedAt.Location() != time.UTC {
			t.Fatalf("timestamps = %v/%v, want %v UTC", created.CreatedAt, created.UpdatedAt, want)
		}
	})

	t.Run("returns repository result with owner flags and non-nil params", func(t *testing.T) {
		repo := &fakeViewRepo{createResult: &domain.ReportView{
			ID: "server-id", TenantID: "t1", OwnerID: "u1", OwnerName: "Alice",
			Name: "Saved", ReportKey: "inventory-balance", Params: nil,
			CreatedAt: now, UpdatedAt: now, IsOwner: false,
		}}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		created, err := service.Create(ctx, ViewInput{Name: "Saved", ReportKey: "inventory-balance"})
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if created.ID != "server-id" || created.OwnerName != "Alice" || !created.IsOwner {
			t.Fatalf("created = %+v, want repository result with IsOwner true", created)
		}
		if created.Params == nil {
			t.Fatal("created.Params = nil, want non-nil")
		}
	})
}

func TestViewServiceCreateValidation(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	ctx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})

	cases := []struct {
		name  string
		input ViewInput
		want  string
	}{
		{"empty name", ViewInput{Name: "", ReportKey: "sales-summary"}, "name"},
		{"whitespace name", ViewInput{Name: "   ", ReportKey: "sales-summary"}, "name"},
		{"name too long", ViewInput{Name: strings.Repeat("名", 101), ReportKey: "sales-summary"}, "name"},
		{"unknown report key", ViewInput{Name: "v", ReportKey: "unknown"}, "report_key"},
		{"empty report key", ViewInput{Name: "v", ReportKey: " "}, "report_key"},
		{"unknown param", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"nope": "x"}}, "nope"},
		{"page param", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"page": "1"}}, "page"},
		{"page_size param", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"page_size": "20"}}, "page_size"},
		{"invalid uuid param", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"customer_id": "bad"}}, "customer_id"},
		{"invalid date param", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"start_date": "2026/12/31", "end_date": "2026-12-31"}}, "start_date"},
		{"partial summary dates", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"start_date": "2026-12-01"}}, "start_date"},
		{"reversed dates", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"start_date": "2026-12-31", "end_date": "2026-12-01"}}, "start_date"},
		{"unknown enum", ViewInput{Name: "v", ReportKey: "sales-detail", Params: map[string]string{"doc_type": "receipt"}}, "doc_type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeViewRepo{}
			service := NewViewService(repo)
			service.now = func() time.Time { return now }
			_, err := service.Create(ctx, tc.input)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Create error = %v, want ErrInvalidInput", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Create error = %q, want mention of %q", err.Error(), tc.want)
			}
			if repo.createCalls != 0 {
				t.Fatalf("repo.Create called %d times for invalid input", repo.createCalls)
			}
		})
	}

	t.Run("100 rune name is accepted and trimmed", func(t *testing.T) {
		name := strings.Repeat("名", 100)
		repo := &fakeViewRepo{}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Create(ctx, ViewInput{Name: " " + name + " ", ReportKey: "inventory-balance"}); err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if repo.createdInput.Name != name {
			t.Fatalf("stored name length = %d, want 100 runes", len([]rune(repo.createdInput.Name)))
		}
	})
}

func TestViewServiceCreatePropagatesRepositoryErrors(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	ctx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})

	t.Run("conflict", func(t *testing.T) {
		repo := &fakeViewRepo{createErr: fmt.Errorf("%w: duplicate name", domain.ErrConflict)}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Create(ctx, ViewInput{Name: "v", ReportKey: "sales-summary"}); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Create error = %v, want ErrConflict", err)
		}
		if repo.createCalls != 1 {
			t.Fatalf("repo.Create calls = %d, want 1", repo.createCalls)
		}
	})

	t.Run("generic error", func(t *testing.T) {
		boom := errors.New("repository failure")
		repo := &fakeViewRepo{createErr: boom}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Create(ctx, ViewInput{Name: "v", ReportKey: "sales-summary"}); !errors.Is(err, boom) {
			t.Fatalf("Create error = %v, want repository failure", err)
		}
	})
}

func TestViewServiceUpdate(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	lower := strings.ToLower(upper)
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	t.Run("owner updates fields and preserves identity timestamps", func(t *testing.T) {
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{byID: map[string]*domain.ReportView{"v1": existing}}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }

		updated, err := service.Update(ownerCtx, "v1", ViewInput{
			Name:      " New View ",
			ReportKey: "sales-detail",
			Params:    map[string]string{"customer_id": " " + upper + " ", "doc_type": " return "},
			IsShared:  true,
		})
		if err != nil {
			t.Fatalf("Update error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "v1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if repo.updateCalls != 1 || repo.updatedInput == nil {
			t.Fatalf("repo.Update calls=%d input=%v", repo.updateCalls, repo.updatedInput)
		}
		stored := repo.updatedInput
		if stored.ID != "v1" || stored.TenantID != "t1" || stored.OwnerID != "u1" || stored.OwnerName != "Owner" {
			t.Fatalf("stored identity = %+v", stored)
		}
		if !stored.CreatedAt.Equal(existing.CreatedAt) || !stored.UpdatedAt.Equal(now) {
			t.Fatalf("stored timestamps = %v/%v", stored.CreatedAt, stored.UpdatedAt)
		}
		if stored.Name != "New View" || stored.ReportKey != "sales-detail" || !stored.IsShared {
			t.Fatalf("stored fields = name:%q report:%q shared:%v", stored.Name, stored.ReportKey, stored.IsShared)
		}
		wantParams := map[string]string{"customer_id": lower, "doc_type": "return"}
		if !reflect.DeepEqual(stored.Params, wantParams) {
			t.Fatalf("stored params = %v, want %v", stored.Params, wantParams)
		}
		if updated == nil || !updated.IsOwner || updated.Name != "New View" || updated.Params == nil {
			t.Fatalf("updated = %+v", updated)
		}
		if existing.Name != "Old View" || existing.ReportKey != "inventory-balance" || !existing.UpdatedAt.Equal(time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)) {
			t.Fatalf("existing view was mutated: %+v", existing)
		}
	})

	t.Run("superadmin updates other owner view", func(t *testing.T) {
		existing := newViewFixture("u2", false)
		repo := &fakeViewRepo{findResult: existing}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }

		updated, err := service.Update(adminCtx, "v1", ViewInput{Name: "Admin Edit", ReportKey: "sales-summary"})
		if err != nil {
			t.Fatalf("Update error = %v", err)
		}
		if repo.updateCalls != 1 {
			t.Fatalf("repo.Update calls = %d, want 1", repo.updateCalls)
		}
		stored := repo.updatedInput
		if stored.ID != "v1" || stored.TenantID != "t1" || stored.OwnerID != "u2" {
			t.Fatalf("stored identity = %+v, want owner u2 preserved", stored)
		}
		if !stored.CreatedAt.Equal(existing.CreatedAt) || !stored.UpdatedAt.Equal(now) {
			t.Fatalf("stored timestamps = %v/%v", stored.CreatedAt, stored.UpdatedAt)
		}
		if updated.IsOwner {
			t.Fatalf("superadmin updated view IsOwner = true, want false")
		}
		if updated.Params == nil {
			t.Fatal("updated.Params = nil, want non-nil")
		}
	})

	t.Run("non-owner shared view forbidden before validation", func(t *testing.T) {
		existing := newViewFixture("u1", true)
		repo := &fakeViewRepo{findResult: existing}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		_, err := service.Update(otherCtx, "v1", ViewInput{Name: "", ReportKey: "missing"})
		if !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("Update error = %v, want ErrForbidden", err)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
	})

	t.Run("non-owner private view not found", func(t *testing.T) {
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{findResult: existing}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		_, err := service.Update(otherCtx, "v1", ViewInput{Name: "Nope", ReportKey: "sales-summary"})
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Update error = %v, want ErrNotFound", err)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
	})

	t.Run("missing view returns not found", func(t *testing.T) {
		repo := &fakeViewRepo{}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Update(ownerCtx, "v1", ViewInput{Name: "Nope", ReportKey: "sales-summary"}); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Update error = %v, want ErrNotFound", err)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
	})

	t.Run("find errors propagate", func(t *testing.T) {
		boom := errors.New("find failure")
		repo := &fakeViewRepo{findErr: boom}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Update(ownerCtx, "v1", ViewInput{Name: "Nope", ReportKey: "sales-summary"}); !errors.Is(err, boom) {
			t.Fatalf("Update error = %v, want find failure", err)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
	})

	validationCases := []struct {
		name  string
		input ViewInput
		want  string
	}{
		{"empty name", ViewInput{Name: " ", ReportKey: "sales-summary"}, "name"},
		{"unknown report key", ViewInput{Name: "v", ReportKey: "unknown"}, "report_key"},
		{"page param", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"page": "1"}}, "page"},
		{"invalid uuid", ViewInput{Name: "v", ReportKey: "sales-summary", Params: map[string]string{"customer_id": "bad"}}, "customer_id"},
		{"invalid doc type", ViewInput{Name: "v", ReportKey: "sales-detail", Params: map[string]string{"doc_type": "receipt"}}, "doc_type"},
	}
	for _, tc := range validationCases {
		t.Run("invalid input "+tc.name, func(t *testing.T) {
			existing := newViewFixture("u1", false)
			repo := &fakeViewRepo{findResult: existing}
			service := NewViewService(repo)
			service.now = func() time.Time { return now }
			_, err := service.Update(ownerCtx, "v1", tc.input)
			if !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Update error = %v, want ErrInvalidInput mentioning %q", err, tc.want)
			}
			if repo.updateCalls != 0 {
				t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
			}
			if existing.Name != "Old View" {
				t.Fatalf("existing mutated on invalid update: %+v", existing)
			}
		})
	}

	t.Run("conflict propagated", func(t *testing.T) {
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{findResult: existing, updateErr: fmt.Errorf("%w: duplicate name", domain.ErrConflict)}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Update(ownerCtx, "v1", ViewInput{Name: "Dup", ReportKey: "sales-summary"}); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Update error = %v, want ErrConflict", err)
		}
		if repo.updateCalls != 1 {
			t.Fatalf("repo.Update calls = %d, want 1", repo.updateCalls)
		}
	})

	t.Run("generic update error propagated", func(t *testing.T) {
		boom := errors.New("update failure")
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{findResult: existing, updateErr: boom}
		service := NewViewService(repo)
		service.now = func() time.Time { return now }
		if _, err := service.Update(ownerCtx, "v1", ViewInput{Name: "New", ReportKey: "sales-summary"}); !errors.Is(err, boom) {
			t.Fatalf("Update error = %v, want update failure", err)
		}
	})
}

func TestViewServiceDelete(t *testing.T) {
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	t.Run("owner deletes", func(t *testing.T) {
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{findResult: existing}
		if err := NewViewService(repo).Delete(ownerCtx, "v1"); err != nil {
			t.Fatalf("Delete error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "v1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if repo.deleteCalls != 1 || repo.deleteTenant != "t1" || repo.deleteID != "v1" {
			t.Fatalf("repo.Delete calls=%d tenant=%q id=%q", repo.deleteCalls, repo.deleteTenant, repo.deleteID)
		}
	})

	t.Run("superadmin deletes other private view", func(t *testing.T) {
		existing := newViewFixture("u2", false)
		repo := &fakeViewRepo{findResult: existing}
		if err := NewViewService(repo).Delete(adminCtx, "v1"); err != nil {
			t.Fatalf("Delete error = %v", err)
		}
		if repo.deleteCalls != 1 {
			t.Fatalf("repo.Delete calls = %d, want 1", repo.deleteCalls)
		}
	})

	t.Run("non-owner shared view forbidden", func(t *testing.T) {
		existing := newViewFixture("u1", true)
		repo := &fakeViewRepo{findResult: existing}
		err := NewViewService(repo).Delete(otherCtx, "v1")
		if !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("Delete error = %v, want ErrForbidden", err)
		}
		if repo.deleteCalls != 0 {
			t.Fatalf("repo.Delete calls = %d, want 0", repo.deleteCalls)
		}
	})

	t.Run("non-owner private view not found", func(t *testing.T) {
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{findResult: existing}
		err := NewViewService(repo).Delete(otherCtx, "v1")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Delete error = %v, want ErrNotFound", err)
		}
		if repo.deleteCalls != 0 {
			t.Fatalf("repo.Delete calls = %d, want 0", repo.deleteCalls)
		}
	})

	t.Run("missing view not found", func(t *testing.T) {
		repo := &fakeViewRepo{}
		err := NewViewService(repo).Delete(ownerCtx, "v1")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Delete error = %v, want ErrNotFound", err)
		}
		if repo.deleteCalls != 0 {
			t.Fatalf("repo.Delete calls = %d, want 0", repo.deleteCalls)
		}
	})

	t.Run("delete errors propagate", func(t *testing.T) {
		existing := newViewFixture("u1", false)
		repo := &fakeViewRepo{findResult: existing, deleteErr: fmt.Errorf("%w: gone", domain.ErrNotFound)}
		if err := NewViewService(repo).Delete(ownerCtx, "v1"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Delete error = %v, want ErrNotFound", err)
		}
		boom := errors.New("delete failure")
		repo = &fakeViewRepo{findResult: newViewFixture("u1", false), deleteErr: boom}
		if err := NewViewService(repo).Delete(ownerCtx, "v1"); !errors.Is(err, boom) {
			t.Fatalf("Delete error = %v, want delete failure", err)
		}
	})

	t.Run("find errors propagate", func(t *testing.T) {
		boom := errors.New("find failure")
		repo := &fakeViewRepo{findErr: boom}
		if err := NewViewService(repo).Delete(ownerCtx, "v1"); !errors.Is(err, boom) {
			t.Fatalf("Delete error = %v, want find failure", err)
		}
		if repo.deleteCalls != 0 {
			t.Fatalf("repo.Delete calls = %d, want 0", repo.deleteCalls)
		}
	})
}

func TestViewServiceList(t *testing.T) {
	actor := auth.Actor{UserID: "u1", TenantID: "t1"}
	ctx := opsActorCtx(actor)

	t.Run("passes actor scope and computes ownership", func(t *testing.T) {
		own := &domain.ReportView{ID: "v1", TenantID: "t1", OwnerID: "u1", Name: "Own", Params: nil, IsShared: false, IsOwner: false}
		shared := &domain.ReportView{ID: "v2", TenantID: "t1", OwnerID: "u2", Name: "Shared", Params: map[string]string{"keyword": "x"}, IsShared: true, IsOwner: true}
		repo := &fakeViewRepo{listResult: []*domain.ReportView{own, shared}}
		views, err := NewViewService(repo).List(ctx, " sales-detail ")
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if repo.listCalls != 1 || repo.listTenant != "t1" || repo.listActor != "u1" || repo.listSuper || repo.listReportKey != "sales-detail" {
			t.Fatalf("ListAccessible calls=%d tenant=%q actor=%q super=%v report_key=%q", repo.listCalls, repo.listTenant, repo.listActor, repo.listSuper, repo.listReportKey)
		}
		if len(views) != 2 {
			t.Fatalf("List len = %d, want 2", len(views))
		}
		if !own.IsOwner || own.Params == nil || len(own.Params) != 0 {
			t.Fatalf("own view = %+v, want IsOwner true and non-nil empty params", own)
		}
		if shared.IsOwner || !shared.IsShared || shared.Params["keyword"] != "x" {
			t.Fatalf("shared view = %+v, want IsOwner false, shared preserved", shared)
		}
	})

	t.Run("nil list returns non-nil empty slice", func(t *testing.T) {
		repo := &fakeViewRepo{}
		views, err := NewViewService(repo).List(ctx, "")
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if views == nil || len(views) != 0 {
			t.Fatalf("List = %#v, want non-nil empty slice", views)
		}
		if repo.listReportKey != "" {
			t.Fatalf("List report key = %q, want empty", repo.listReportKey)
		}
	})

	t.Run("superadmin flag passed and ownership still per user", func(t *testing.T) {
		admin := auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true}
		repo := &fakeViewRepo{listResult: []*domain.ReportView{
			{ID: "v3", OwnerID: "u2", IsOwner: true},
			{ID: "v4", OwnerID: "root", IsOwner: false},
		}}
		views, err := NewViewService(repo).List(opsActorCtx(admin), "")
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if repo.listCalls != 1 || repo.listTenant != "t1" || repo.listActor != "root" || !repo.listSuper {
			t.Fatalf("ListAccessible calls=%d tenant=%q actor=%q super=%v", repo.listCalls, repo.listTenant, repo.listActor, repo.listSuper)
		}
		if views[0].IsOwner || !views[1].IsOwner {
			t.Fatalf("superadmin ownership flags = %v/%v, want false/true", views[0].IsOwner, views[1].IsOwner)
		}
	})

	t.Run("list error propagated", func(t *testing.T) {
		boom := errors.New("list failure")
		repo := &fakeViewRepo{listErr: boom}
		if _, err := NewViewService(repo).List(ctx, ""); !errors.Is(err, boom) {
			t.Fatalf("List error = %v, want list failure", err)
		}
	})
}

func TestViewServiceRequiresActor(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	validInput := ViewInput{Name: "View", ReportKey: "inventory-balance"}
	invalidContexts := []struct {
		name string
		ctx  context.Context
	}{
		{"missing actor", context.Background()},
		{"missing tenant", opsActorCtx(auth.Actor{UserID: "u1"})},
		{"missing user", opsActorCtx(auth.Actor{TenantID: "t1"})},
		{"blank tenant", opsActorCtx(auth.Actor{UserID: "u1", TenantID: "  "})},
		{"blank user", opsActorCtx(auth.Actor{UserID: "\t", TenantID: "t1"})},
	}
	for _, tc := range invalidContexts {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeViewRepo{}
			service := NewViewService(repo)
			service.now = func() time.Time { return now }

			if _, err := service.List(tc.ctx, ""); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("List error = %v, want ErrInvalidInput", err)
			}
			if repo.listCalls != 0 {
				t.Fatalf("ListAccessible calls = %d, want 0", repo.listCalls)
			}
			if _, err := service.Create(tc.ctx, validInput); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Create error = %v, want ErrInvalidInput", err)
			}
			if repo.createCalls != 0 {
				t.Fatalf("repo.Create calls = %d, want 0", repo.createCalls)
			}
			if _, err := service.Update(tc.ctx, "v1", validInput); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Update error = %v, want ErrInvalidInput", err)
			}
			if repo.updateCalls != 0 {
				t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
			}
			if err := service.Delete(tc.ctx, "v1"); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Delete error = %v, want ErrInvalidInput", err)
			}
			if repo.deleteCalls != 0 {
				t.Fatalf("repo.Delete calls = %d, want 0", repo.deleteCalls)
			}
			if repo.findCalls != 0 {
				t.Fatalf("repo.FindByID calls = %d, want 0", repo.findCalls)
			}
		})
	}
}
