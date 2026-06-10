package exec_test

import (
	"context"
	"testing"

	"github.com/codag-megalith/codag-cli/internal/exec"
)

// TestCollect_ReportsTruncation verifies Collect tells the caller when the
// line cap cut the stream short, so callers can surface a truncation
// notice instead of presenting a partial compact as full coverage.
func TestCollect_ReportsTruncation(t *testing.T) {
	lines, truncated, err := exec.Collect(context.Background(), "yes", nil, 50, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !truncated {
		t.Fatal("truncated = false, want true when the cap kills the child")
	}
	if len(lines) < 50 {
		t.Fatalf("got %d lines, want at least the 50-line cap", len(lines))
	}
}

func TestCollect_NoTruncationUnderCap(t *testing.T) {
	lines, truncated, err := exec.Collect(context.Background(), "printf",
		[]string{`a\nb\n`}, 50, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if truncated {
		t.Fatal("truncated = true, want false when output fits under the cap")
	}
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
}
