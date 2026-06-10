package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
)

func TestValidateLogCommand_AllowsKnownLogShapes(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"cat", []string{"app.log"}},
		{"tail", []string{"-n", "1000", "app.log"}},
		{"aws", []string{"logs", "tail", "/aws/lambda/fn"}},
		{"gcloud", []string{"logging", "read", "severity>=ERROR"}},
		{"kubectl", []string{"logs", "pod/api"}},
		{"docker", []string{"logs", "api"}},
		{"docker", []string{"compose", "logs", "api"}},
		{"gh", []string{"run", "view", "123", "--log-failed"}},
	}
	for _, c := range cases {
		if err := validateLogCommand(c.bin, c.args); err != nil {
			t.Fatalf("%s %v rejected: %v", c.bin, c.args, err)
		}
	}
}

func TestValidateLogCommand_RejectsMutatingShapes(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"sh", []string{"-c", "cat app.log"}},
		{"aws", []string{"s3", "rm", "s3://bucket/key"}},
		{"docker", []string{"rm", "api"}},
		{"kubectl", []string{"delete", "pod/api"}},
		{"gh", []string{"repo", "delete", "owner/repo"}},
		{"journalctl", []string{"--vacuum-time=1s"}},
	}
	for _, c := range cases {
		if err := validateLogCommand(c.bin, c.args); err == nil {
			t.Fatalf("%s %v accepted; want rejection", c.bin, c.args)
		}
	}
}

func TestValidateLogCommand_RejectsSensitiveLocalFiles(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"cat", []string{".env"}},
		{"tail", []string{"-n", "1000", "/Users/alice/.ssh/id_ed25519"}},
		{"head", []string{"/Users/alice/.aws/credentials"}},
		{"zcat", []string{"/tmp/prod-cert.pem"}},
		{"cat", []string{"/Users/alice/.kube/config"}},
		{"tail", []string{"--files0-from=/Users/alice/.ssh/id_rsa"}},
	}
	for _, c := range cases {
		if err := validateLogCommand(c.bin, c.args); err == nil {
			t.Fatalf("%s %v accepted; want rejection", c.bin, c.args)
		}
	}
}

func TestReadNonEmptyLinesCapsInput(t *testing.T) {
	lines, truncated, err := readNonEmptyLines(strings.NewReader("a\n\nb\nc\n"), 2)
	if err != nil {
		t.Fatalf("readNonEmptyLines: %v", err)
	}
	if got := strings.Join(lines, ","); got != "a,b" {
		t.Fatalf("lines = %q, want a,b", got)
	}
	if !truncated {
		t.Fatal("truncated = false, want true — line c was dropped")
	}
}

func TestReadNonEmptyLinesNoTruncationAtExactCap(t *testing.T) {
	// Blank lines after the cap are not data — reaching the cap with
	// nothing real behind it must not report truncation.
	lines, truncated, err := readNonEmptyLines(strings.NewReader("a\nb\n\n\n"), 2)
	if err != nil {
		t.Fatalf("readNonEmptyLines: %v", err)
	}
	if got := strings.Join(lines, ","); got != "a,b" {
		t.Fatalf("lines = %q, want a,b", got)
	}
	if truncated {
		t.Fatal("truncated = true, want false when nothing non-empty was dropped")
	}
}

func TestWrapAPIErrorBillingRequiredGivesAgentNextSteps(t *testing.T) {
	t.Setenv("CODAG_CONSOLE", "https://console.example.test")
	err := wrapAPIError(&api.BillingError{
		Detail:      "quota_exceeded",
		UpgradePath: "/dashboard/billing",
		Body:        `{"detail":"quota_exceeded"}`,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{
		"CODAG_CREDITS_EXHAUSTED",
		"https://console.example.test/dashboard/billing",
		"`codag disable`",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message %q missing %q", msg, want)
		}
	}
}

func TestMCPErrorCodeClassifies(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{api.ErrUnauthenticated, "unauthenticated"},
		{api.ErrQuotaExceeded, "quota_exceeded"},
		{api.ErrBillingRequired, "billing_required"},
		{&api.HTTPError{Status: 500}, "http_error"},
		{&api.BillingError{UpgradePath: "/dashboard/billing"}, "billing_required"},
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "canceled"},
		{errors.New("boom"), "unknown"},
	}
	for _, c := range cases {
		props := map[string]any{}
		if got := mcpErrorCode(c.err, props); got != c.want {
			t.Fatalf("mcpErrorCode(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	// Structured detail is stamped onto props for the HTTP case.
	props := map[string]any{}
	mcpErrorCode(&api.HTTPError{Status: 503}, props)
	if props["http_status"] != 503 {
		t.Fatalf("http_status not stamped: %v", props["http_status"])
	}
}

func TestCaptureToolCallNoPanicWhenTelemetryDisabled(t *testing.T) {
	// analytics client is uninitialized in tests, so Capture is a no-op; this
	// just guards against a nil-deref / panic regression in the chokepoint.
	captureToolCall("compact", time.Now(), nil)
	captureToolCall("tail_vercel", time.Now(), api.ErrUnauthenticated)
}

func TestCompactRawTextUsesDeterministicFreeCompact(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var freeCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/anonymous/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "cda_mcp-test",
				"token_type": "Bearer",
			})
		case "/v1/free/compact":
			atomic.AddInt32(&freeCalls, 1)
			if got := r.Header.Get("Authorization"); got != "Bearer cda_mcp-test" {
				t.Fatalf("Authorization = %q, want anonymous bearer", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"text":  "[x1] deterministic summary",
				"stats": map[string]any{"elapsed_ms": 1},
			})
		case "/v1/compact":
			t.Fatalf("MCP compact path should not call authenticated /v1/compact")
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	got, err := compactRawText("error 42\n", "info", "api", "")
	if err != nil {
		t.Fatalf("compactRawText: %v", err)
	}
	if got != "[x1] deterministic summary" {
		t.Fatalf("summary = %q", got)
	}
	if freeCalls != 1 {
		t.Fatalf("freeCalls = %d, want 1", freeCalls)
	}
}

// TestCompactRawTextNotesTruncation verifies the agent-visible output says
// when input was cut at the line cap, so the agent doesn't treat a partial
// compact as full log coverage.
func TestCompactRawTextNotesTruncation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/anonymous/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "cda_mcp-test",
				"token_type": "Bearer",
			})
		case "/v1/free/compact":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"text":  "[x1] deterministic summary",
				"stats": map[string]any{"elapsed_ms": 1},
			})
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	raw := strings.Repeat("error 42\n", mcpMaxLines+1)
	got, err := compactRawText(raw, "info", "api", "")
	if err != nil {
		t.Fatalf("compactRawText: %v", err)
	}
	if !strings.HasPrefix(got, "[x1] deterministic summary") {
		t.Fatalf("summary missing from output: %q", got)
	}
	if !strings.Contains(got, "truncated") || !strings.Contains(got, "oldest") {
		t.Fatalf("truncation note missing from output: %q", got)
	}
}
