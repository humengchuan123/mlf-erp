package inventoryhttp

import (
	"testing"
	"time"
)

func TestParseUUID(t *testing.T) {
	valid := "6f1c2f0e-6a1b-4f7c-9d2e-3b4a5c6d7e8f"

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "valid", input: valid, want: valid},
		{name: "trims whitespace", input: "  " + valid + "  ", want: valid},
		{name: "empty", input: "", want: ""},
		{name: "whitespace only", input: "   ", want: ""},
		{name: "invalid", input: "not-a-uuid", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseUUID(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseUUID(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("parseUUID(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseOptionalDate(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    time.Time
		wantErr bool
	}{
		{name: "empty", input: "", want: time.Time{}},
		{name: "whitespace only", input: "   ", want: time.Time{}},
		{name: "valid", input: "2026-12-01", want: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{name: "trims whitespace", input: " 2026-12-01 ", want: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{name: "invalid format", input: "12/01/2026", wantErr: true},
		{name: "invalid date", input: "2026-13-01", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOptionalDate(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseOptionalDate(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if !got.Equal(tt.want) {
				t.Fatalf("parseOptionalDate(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}
