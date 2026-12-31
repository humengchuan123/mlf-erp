package config

import (
	"strings"
	"testing"
	"time"
)

var reportingEnvKeys = []string{
	"REPORT_STORAGE_DIR",
	"REPORT_WORKER_INTERVAL",
	"REPORT_WORKER_BATCH_SIZE",
	"REPORT_RUN_RETENTION",
	"REPORT_RUN_STALE_AFTER",
}

func clearReportingEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "test")
	for _, key := range reportingEnvKeys {
		t.Setenv(key, "")
	}
}

func TestLoadReportingDefaults(t *testing.T) {
	clearReportingEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	got := cfg.Reporting
	if got.StorageDir != "dist/report-exports" {
		t.Errorf("StorageDir = %q, want %q", got.StorageDir, "dist/report-exports")
	}
	if got.WorkerInterval != 30*time.Second {
		t.Errorf("WorkerInterval = %v, want %v", got.WorkerInterval, 30*time.Second)
	}
	if got.WorkerBatchSize != 20 {
		t.Errorf("WorkerBatchSize = %d, want 20", got.WorkerBatchSize)
	}
	if got.RunRetention != 30 {
		t.Errorf("RunRetention = %d, want 30", got.RunRetention)
	}
	if got.RunStaleAfter != 15*time.Minute {
		t.Errorf("RunStaleAfter = %v, want %v", got.RunStaleAfter, 15*time.Minute)
	}
}

func TestLoadReportingCustomValues(t *testing.T) {
	clearReportingEnv(t)
	t.Setenv("REPORT_STORAGE_DIR", " custom/reports ")
	t.Setenv("REPORT_WORKER_INTERVAL", "250ms")
	t.Setenv("REPORT_WORKER_BATCH_SIZE", "7")
	t.Setenv("REPORT_RUN_RETENTION", "5")
	t.Setenv("REPORT_RUN_STALE_AFTER", "2m")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	got := cfg.Reporting
	if got.StorageDir != "custom/reports" {
		t.Errorf("StorageDir = %q, want %q", got.StorageDir, "custom/reports")
	}
	if got.WorkerInterval != 250*time.Millisecond {
		t.Errorf("WorkerInterval = %v, want %v", got.WorkerInterval, 250*time.Millisecond)
	}
	if got.WorkerBatchSize != 7 {
		t.Errorf("WorkerBatchSize = %d, want 7", got.WorkerBatchSize)
	}
	if got.RunRetention != 5 {
		t.Errorf("RunRetention = %d, want 5", got.RunRetention)
	}
	if got.RunStaleAfter != 2*time.Minute {
		t.Errorf("RunStaleAfter = %v, want %v", got.RunStaleAfter, 2*time.Minute)
	}
}

func TestLoadReportingWhitespaceStorageDirFallsBackToDefault(t *testing.T) {
	clearReportingEnv(t)
	t.Setenv("REPORT_STORAGE_DIR", "   ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Reporting.StorageDir != "dist/report-exports" {
		t.Fatalf("StorageDir = %q, want default", cfg.Reporting.StorageDir)
	}
}

func TestLoadReportingInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   string
		wantEnv string
	}{
		{name: "zero worker interval", key: "REPORT_WORKER_INTERVAL", value: "0s", wantEnv: "REPORT_WORKER_INTERVAL"},
		{name: "negative worker interval", key: "REPORT_WORKER_INTERVAL", value: "-1s", wantEnv: "REPORT_WORKER_INTERVAL"},
		{name: "zero batch size", key: "REPORT_WORKER_BATCH_SIZE", value: "0", wantEnv: "REPORT_WORKER_BATCH_SIZE"},
		{name: "negative batch size", key: "REPORT_WORKER_BATCH_SIZE", value: "-3", wantEnv: "REPORT_WORKER_BATCH_SIZE"},
		{name: "zero run retention", key: "REPORT_RUN_RETENTION", value: "0", wantEnv: "REPORT_RUN_RETENTION"},
		{name: "negative run retention", key: "REPORT_RUN_RETENTION", value: "-1", wantEnv: "REPORT_RUN_RETENTION"},
		{name: "zero stale after", key: "REPORT_RUN_STALE_AFTER", value: "0s", wantEnv: "REPORT_RUN_STALE_AFTER"},
		{name: "negative stale after", key: "REPORT_RUN_STALE_AFTER", value: "-30s", wantEnv: "REPORT_RUN_STALE_AFTER"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearReportingEnv(t)
			t.Setenv(tt.key, tt.value)

			_, err := Load()
			if err == nil {
				t.Fatalf("Load() with %s=%s returned nil error", tt.key, tt.value)
			}
			if !strings.Contains(err.Error(), tt.wantEnv) {
				t.Fatalf("Load() error = %q, want it to mention %s", err.Error(), tt.wantEnv)
			}
		})
	}
}

func TestValidateReportingRejectsEmptyStorageDir(t *testing.T) {
	err := validateReporting(ReportingConfig{
		StorageDir:      "",
		WorkerInterval:  time.Second,
		WorkerBatchSize: 1,
		RunRetention:    1,
		RunStaleAfter:   time.Second,
	})
	if err == nil {
		t.Fatal("validateReporting() returned nil error for empty storage dir")
	}
	if !strings.Contains(err.Error(), "REPORT_STORAGE_DIR") {
		t.Fatalf("error = %q, want it to mention REPORT_STORAGE_DIR", err.Error())
	}
}
