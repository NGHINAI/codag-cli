package cmd

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

// TestRecordChildExitDefersExitCode verifies that a failed child's exit
// code is recorded for Execute to apply after the analytics flush instead
// of os.Exit-ing inside the command, which would skip the completion event
// and drop buffered telemetry for exactly the failed-child runs.
func TestRecordChildExitDefersExitCode(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestTelemetryExitHelper")
	cmd.Env = append(os.Environ(), "CODAG_TELEMETRY_TEST_EXIT=1")
	runErr := cmd.Run()

	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		t.Fatalf("expected ExitError, got %T", runErr)
	}

	childExitCode = 0
	t.Cleanup(func() { childExitCode = 0 })

	if got := recordChildExit(runErr); got != nil {
		t.Fatalf("recordChildExit(ExitError) = %v, want nil", got)
	}
	if childExitCode != 7 {
		t.Fatalf("childExitCode = %d, want 7", childExitCode)
	}
}

func TestRecordChildExitPassesThroughOtherErrors(t *testing.T) {
	childExitCode = 0
	t.Cleanup(func() { childExitCode = 0 })

	sentinel := errors.New("not an exit error")
	if got := recordChildExit(sentinel); !errors.Is(got, sentinel) {
		t.Fatalf("recordChildExit(non-exit error) = %v, want passthrough", got)
	}
	if childExitCode != 0 {
		t.Fatalf("childExitCode = %d, want 0 for non-exit error", childExitCode)
	}
}

func TestRecordChildExitNilIsNoop(t *testing.T) {
	childExitCode = 0
	t.Cleanup(func() { childExitCode = 0 })

	if got := recordChildExit(nil); got != nil {
		t.Fatalf("recordChildExit(nil) = %v, want nil", got)
	}
	if childExitCode != 0 {
		t.Fatalf("childExitCode = %d, want 0 for nil error", childExitCode)
	}
}
