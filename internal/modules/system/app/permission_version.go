package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
)

func bumpPermissionVersion(ctx context.Context, permissions domain.PermissionRepository, tenantID string) error {
	if permissions == nil {
		return nil
	}
	_, err := permissions.BumpVersion(ctx, tenantID)
	return err
}
