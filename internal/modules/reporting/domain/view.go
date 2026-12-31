package domain

import (
	"context"
	"time"
)

// ReportView is a saved set of report filter parameters owned by a user.
type ReportView struct {
	ID        string            `json:"id"`
	TenantID  string            `json:"-"`
	OwnerID   string            `json:"owner_id"`
	OwnerName string            `json:"owner_name"`
	Name      string            `json:"name"`
	ReportKey string            `json:"report_key"`
	Params    map[string]string `json:"params"`
	IsShared  bool              `json:"is_shared"`
	IsOwner   bool              `json:"is_owner"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type ViewRepository interface {
	ListAccessible(ctx context.Context, tenantID, actorUserID string, isSuperAdmin bool, reportKey string) ([]*ReportView, error)
	FindByID(ctx context.Context, tenantID, id string) (*ReportView, error)
	Create(ctx context.Context, view *ReportView) (*ReportView, error)
	Update(ctx context.Context, view *ReportView) (*ReportView, error)
	Delete(ctx context.Context, tenantID, id string) error
}
