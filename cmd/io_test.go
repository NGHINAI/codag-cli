package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadLinesReportsTruncation(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxInputLines+1; i++ {
		b.WriteString("x\n")
	}
	lines, truncated, err := readLines(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("readLines: %v", err)
	}
	if len(lines) != maxInputLines {
		t.Fatalf("got %d lines, want cap of %d", len(lines), maxInputLines)
	}
	if !truncated {
		t.Fatal("truncated = false, want true when input exceeds the cap")
	}
}

func TestReadLinesNoTruncationAtExactCap(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxInputLines; i++ {
		b.WriteString("x\n")
	}
	// Trailing blank lines after the cap are not data — not a truncation.
	b.WriteString("\n\n")
	lines, truncated, err := readLines(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("readLines: %v", err)
	}
	if len(lines) != maxInputLines {
		t.Fatalf("got %d lines, want %d", len(lines), maxInputLines)
	}
	if truncated {
		t.Fatal("truncated = true, want false when input fits exactly at the cap")
	}
}

func TestWarnIncompleteCoverage(t *testing.T) {
	var buf bytes.Buffer
	warnIncomplete(&buf, true, true)
	out := buf.String()
	for _, want := range []string{"20000", "oldest", "1m30s"} {
		if !strings.Contains(out, want) {
			t.Fatalf("warning %q missing %q", out, want)
		}
	}

	buf.Reset()
	warnIncomplete(&buf, false, false)
	if buf.Len() != 0 {
		t.Fatalf("expected no output for complete input, got %q", buf.String())
	}
}
