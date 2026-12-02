package postgres

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestCostPeriodVariancePostingLinesPositive(t *testing.T) {
	lines := costPeriodVariancePostingLines(CostPeriodVariancePosting{
		Amount: decimal.RequireFromString("123.456789"),
	})
	if len(lines) != 2 {
		t.Fatalf("line count = %d, want 2", len(lines))
	}
	assertPostingLine(t, lines[0], "inventory", decimal.RequireFromString("123.4568"), decimal.Zero)
	assertPostingLine(t, lines[1], "cost_adjustment", decimal.Zero, decimal.RequireFromString("123.4568"))
	for _, line := range lines {
		if line.Summary != "存货成本期间差异" {
			t.Fatalf("summary = %q, want %q", line.Summary, "存货成本期间差异")
		}
	}
	assertPostingLinesBalanced(t, lines)
}

func TestCostPeriodVariancePostingLinesNegative(t *testing.T) {
	lines := costPeriodVariancePostingLines(CostPeriodVariancePosting{
		Amount: decimal.RequireFromString("-50.000049"),
	})
	if len(lines) != 2 {
		t.Fatalf("line count = %d, want 2", len(lines))
	}
	assertPostingLine(t, lines[0], "cost_adjustment", decimal.RequireFromString("50.0000"), decimal.Zero)
	assertPostingLine(t, lines[1], "inventory", decimal.Zero, decimal.RequireFromString("50.0000"))
	assertPostingLinesBalanced(t, lines)
}

func TestCostPeriodVariancePostingLinesReversalPositive(t *testing.T) {
	lines := costPeriodVariancePostingLines(CostPeriodVariancePosting{
		Amount:   decimal.RequireFromString("50"),
		Reversal: true,
	})
	if len(lines) != 2 {
		t.Fatalf("line count = %d, want 2", len(lines))
	}
	assertPostingLine(t, lines[0], "cost_adjustment", decimal.RequireFromString("50"), decimal.Zero)
	assertPostingLine(t, lines[1], "inventory", decimal.Zero, decimal.RequireFromString("50"))
	for _, line := range lines {
		if line.Summary != "存货成本期间差异冲回" {
			t.Fatalf("summary = %q, want %q", line.Summary, "存货成本期间差异冲回")
		}
	}
	assertPostingLinesBalanced(t, lines)
}

func TestCostPeriodVariancePostingLinesReversalNegative(t *testing.T) {
	lines := costPeriodVariancePostingLines(CostPeriodVariancePosting{
		Amount:   decimal.RequireFromString("-50"),
		Reversal: true,
	})
	if len(lines) != 2 {
		t.Fatalf("line count = %d, want 2", len(lines))
	}
	assertPostingLine(t, lines[0], "inventory", decimal.RequireFromString("50"), decimal.Zero)
	assertPostingLine(t, lines[1], "cost_adjustment", decimal.Zero, decimal.RequireFromString("50"))
	assertPostingLinesBalanced(t, lines)
}

func TestCostPeriodVariancePostingLinesZero(t *testing.T) {
	for _, input := range []CostPeriodVariancePosting{
		{Amount: decimal.RequireFromString("0.00004")},
		{Amount: decimal.RequireFromString("-0.00004"), Reversal: true},
	} {
		lines := costPeriodVariancePostingLines(input)
		if len(lines) != 0 {
			t.Fatalf("line count = %d, want 0", len(lines))
		}
	}
}
