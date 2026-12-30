package domain

const (
	PermissionTypeAPI    = "api"
	PermissionTypeMenu   = "menu"
	PermissionTypeButton = "button"
	PermissionTypeField  = "field"
)

func ValidPermissionType(value string) bool {
	switch value {
	case PermissionTypeAPI, PermissionTypeMenu, PermissionTypeButton, PermissionTypeField:
		return true
	default:
		return false
	}
}

type Permission struct {
	Code          string
	Name          string
	Module        string
	Type          string
	Description   string
	IsSystem      bool
	OwnerTenantID string
}
