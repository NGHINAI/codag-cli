package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	childexec "github.com/codag-megalith/codag-cli/internal/exec"
)

const (
	mcpMaxLines = 20_000
	mcpTimeout  = 90 * time.Second
)

// errAuthHint is the shape we surface to MCP agents when the codag API
// rejects auth (or no token exists). Lifting it from the raw HTTP error
// to a clear "run `codag auth login`" message lets the agent pass a
// useful next step to the user instead of an opaque transport failure.
func errAuthHint() error {
	return fmt.Errorf("codag is not signed in (or your session expired). " +
		"Run `codag auth login` to sign in via your browser, " +
		"then retry.")
}

// errBillingHint is deliberately agent-addressed. MCP clients surface tool
// errors as text, so a stable marker plus explicit next steps gives the
// agent enough signal to tell the user what happened.
func errBillingHint(err error) error {
	marker := "CODAG_BILLING_REQUIRED"
	reason := "codag needs a billing action before it can compact more logs"
	upgradePath := "/dashboard/billing"

	var bill *api.BillingError
	if errors.As(err, &bill) {
		if bill.UpgradePath != "" {
			upgradePath = bill.UpgradePath
		}
		switch bill.Detail {
		case "quota_exceeded":
			marker = "CODAG_CREDITS_EXHAUSTED"
			reason = "codag credits are exhausted for this org"
		case "subscription_past_due":
			reason = "the codag subscription is past due"
		case "":
			// Keep the generic reason above.
		default:
			reason = reason + " (" + bill.Detail + ")"
		}
	}

	return fmt.Errorf("%s: %s. Tell the user to upgrade or manage billing at %s, or run `codag disable` to remove codag's MCP tools from their agents. After upgrading, retry the original request.",
		marker, reason, billingURL(upgradePath))
}

func billingURL(path string) string {
	if path == "" {
		path = "/dashboard/billing"
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return strings.TrimRight(config.ResolveConsole(), "/") + "/" + strings.TrimLeft(path, "/")
}

// wrapAPIError converts api package errors into MCP-friendly messages.
func wrapAPIError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, api.ErrUnauthenticated) {
		return errAuthHint()
	}
	if errors.Is(err, api.ErrBillingRequired) {
		return errBillingHint(err)
	}
	return err
}

func runChildAndCompact(ctx context.Context, cmd string, args []string, level, service, incidentType string) (string, error) {
	if cmd == "" {
		return "", fmt.Errorf("empty command")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	lines, truncated, runErr := childexec.Collect(ctx, cmd, args, mcpMaxLines, mcpTimeout)
	if len(lines) == 0 {
		if runErr != nil {
			return "", fmt.Errorf("child failed and produced no output: %w", runErr)
		}
		return "", fmt.Errorf("child produced no log lines")
	}
	if errors.Is(runErr, context.Canceled) {
		return "", fmt.Errorf("cancelled: %w", runErr)
	}
	timedOut := errors.Is(runErr, context.DeadlineExceeded)
	if timedOut {
		runErr = nil
	}

	// If the child failed, force level up so the capsule doesn't shrug.
	if runErr != nil && (level == "" || strings.EqualFold(level, "info")) {
		level = "error"
	}

	records := linesToRecords(lines, level, service)
	req := api.CapsuleRequest{Lines: records}
	if incidentType != "" {
		req.Metadata = map[string]interface{}{"incident_type": incidentType}
	}

	resp, err := deterministicCompact(req)
	if err != nil {
		return "", wrapAPIError(err)
	}
	text := resp.Text
	if truncated {
		text += "\n\n" + truncationNote(mcpMaxLines)
	}
	if timedOut {
		text += "\n\n" + timeoutNote(mcpTimeout)
	}
	return text, nil
}

// truncationNote and timeoutNote are appended to the agent-visible tool
// output so a partial compact is never mistaken for full log coverage.
// Collection keeps the oldest lines and drops the newest — for incident
// work the agent usually wants the opposite, so tell it how to narrow.
func truncationNote(maxLines int) string {
	return fmt.Sprintf("[codag] note: input truncated at %d lines — the oldest %d were compacted and the newest dropped. Narrow the log window (e.g. --since, --tail, --limit) and rerun for full coverage.", maxLines, maxLines)
}

func timeoutNote(limit time.Duration) string {
	return fmt.Sprintf("[codag] note: the log command was stopped at the %s collection limit; output may be incomplete. Narrow the log window (e.g. --since, --tail, --limit) and rerun for full coverage.", limit)
}

func compactRawText(raw string, level, service, incidentType string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("empty input")
	}
	lines, truncated, err := readNonEmptyLines(strings.NewReader(raw), mcpMaxLines)
	if err != nil {
		return "", fmt.Errorf("read input: %w", err)
	}
	if len(lines) == 0 {
		return "", fmt.Errorf("no non-empty lines in input")
	}
	records := linesToRecords(lines, level, service)
	req := api.CapsuleRequest{Lines: records}
	if incidentType != "" {
		req.Metadata = map[string]interface{}{"incident_type": incidentType}
	}
	resp, err := deterministicCompact(req)
	if err != nil {
		return "", wrapAPIError(err)
	}
	text := resp.Text
	if truncated {
		text += "\n\n" + truncationNote(mcpMaxLines)
	}
	return text, nil
}

func deterministicCompact(req api.CapsuleRequest) (*api.CompactResponse, error) {
	client := api.New(config.ResolveServer(""))
	return client.FreeCompact(req)
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func strSliceArg(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch xs := v.(type) {
	case []string:
		return xs
	case []interface{}:
		out := make([]string, 0, len(xs))
		for _, x := range xs {
			out = append(out, fmt.Sprintf("%v", x))
		}
		return out
	}
	return nil
}
