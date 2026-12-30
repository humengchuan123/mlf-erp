package domain

import "time"

const (
	SubjectTypeRole = "role"
	SubjectTypeUser = "user"
	SubjectTypeOrg  = "org"

	FieldReadAllow = "allow"
	FieldReadMask  = "mask"
	FieldReadDeny  = "deny"
)

func ValidSubjectType(value string) bool {
	switch value {
	case SubjectTypeRole, SubjectTypeUser, SubjectTypeOrg:
		return true
	default:
		return false
	}
}

func ValidFieldReadMode(value string) bool {
	switch value {
	case FieldReadAllow, FieldReadMask, FieldReadDeny:
		return true
	default:
		return false
	}
}

type FieldPolicy struct {
	ID           string
	TenantID     string
	SubjectType  string
	SubjectID    string
	SubjectCode  string
	SubjectName  string
	Resource     string
	Field        string
	ReadMode     string
	WriteAllowed bool
	UpdatedBy    string
	UpdatedAt    time.Time
}
