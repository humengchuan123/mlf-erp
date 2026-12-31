package idempotency

import "testing"

func TestDefaultProtectedPathsIncludePeriodReopen(t *testing.T) {
	paths := []string{
		"/api/v1/finance/periods/:id/reopen",
		"/api/v1/inventory/cost-periods/:id/reopen",
	}
	for _, path := range paths {
		if _, ok := DefaultProtectedPaths[path]; !ok {
			t.Fatalf("DefaultProtectedPaths missing %q", path)
		}
	}
}

func TestDefaultProtectedPathsIncludeReportingSchedules(t *testing.T) {
	paths := []string{
		"/api/v1/report-schedules",
		"/api/v1/report-schedules/:id/run-now",
	}
	for _, path := range paths {
		if _, ok := DefaultProtectedPaths[path]; !ok {
			t.Fatalf("DefaultProtectedPaths missing %q", path)
		}
	}
}
