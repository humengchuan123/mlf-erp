package app

import (
	"context"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

func TestPreserveProtectedInput(t *testing.T) {
	if got := preserveProtectedInput(context.Background(), "masterdata.partner", "phone", " 12345 ", "old"); got != "12345" {
		t.Fatalf("no access context value = %q, want trimmed submitted", got)
	}

	allowCtx := fieldperm.WithAccess(context.Background(), fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: fieldperm.ReadAllow},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}}))
	if got := preserveProtectedInput(allowCtx, "masterdata.partner", "phone", "", "old"); got != "" {
		t.Fatalf("allow mode empty value = %q, want clear allowed", got)
	}

	maskCtx := fieldperm.WithAccess(context.Background(), fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}}))
	if got := preserveProtectedInput(maskCtx, "masterdata.partner", "phone", "", "old-phone"); got != "old-phone" {
		t.Fatalf("mask mode empty value = %q, want existing preserved", got)
	}
	if got := preserveProtectedInput(maskCtx, "masterdata.partner", "email", "***", "old@example.com"); got != "old@example.com" {
		t.Fatalf("mask mode sentinel value = %q, want existing preserved", got)
	}
	if got := preserveProtectedInput(maskCtx, "masterdata.partner", "phone", "13900000000", "old-phone"); got != "13900000000" {
		t.Fatalf("mask mode new value = %q, want submitted write", got)
	}
}
