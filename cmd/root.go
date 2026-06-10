package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/codag-megalith/codag-cli/internal/config"
	updatecheck "github.com/codag-megalith/codag-cli/internal/update"
	"github.com/spf13/cobra"
)

var (
	Version   = "0.1.8"
	Commit    = "none"
	BuildDate = "unknown"
)

var (
	cmdStart    time.Time
	cmdName     string
	cmdFullPath string
)

// childExitCode is the exit code of a wrapped child command that failed
// after producing output. runWrap records it via recordChildExit; Execute
// applies it with os.Exit only after the completion event has fired and
// analytics have been flushed.
var childExitCode int

const (
	autoUpdateInterval = 24 * time.Hour
	autoUpdateTimeout  = 2 * time.Second
)

var rootCmd = &cobra.Command{
	Use:   "codag",
	Short: "Token-efficient log compression for AI agents",
	Long: `codag compresses log streams into compact summaries for LLM context windows.

Drop it between any log source (vercel, railway, aws, datadog, sentry, kubectl, etc.)
and your agent to reduce noisy raw output.

Quick start:
  $ codag setup                                       # one-time: register MCP tools with agents
  $ codag disable                                     # remove codag MCP tools from agents
  $ codag wrap -- vercel logs --since=1h              # wrap a provider CLI
  $ codag wrap -- cat /var/log/app.log                # wrap a local file
  $ kubectl logs my-pod | codag wrap                  # or pipe stdin
  $ codag help-llm                                    # paste into an agent for usage`,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		analytics.Init(Version)
		maybeReportUpdate(cmd)
		cmdStart = time.Now()
		cmdName = cmd.Name()
		cmdFullPath = cmd.CommandPath()
		analytics.Capture("cli_command_invoked", map[string]any{
			"command":  cmdName,
			"fullpath": cmdFullPath,
		})
	},
}

func Execute() error {
	err := rootCmd.Execute()
	// Fire completion event regardless of success/failure. PersistentPostRun
	// in cobra is skipped when RunE returns non-nil, so handle it here.
	if cmdName != "" {
		event := "cli_command_completed"
		props := map[string]any{
			"command":     cmdName,
			"fullpath":    cmdFullPath,
			"duration_ms": time.Since(cmdStart).Milliseconds(),
			"ok":          err == nil,
		}
		if err != nil {
			event = "cli_command_failed"
			addTelemetryError(props, err)
		}
		analytics.Capture(event, props)
	}
	analytics.Shutdown()
	// A wrapped child failed; propagate its exit code now that the
	// completion event has fired and the analytics queue is flushed.
	if err == nil && childExitCode != 0 {
		os.Exit(childExitCode)
	}
	return err
}

func init() {
	rootCmd.AddCommand(wrapCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(helpLLMCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(updateCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(setupCmd)
	rootCmd.AddCommand(disableCmd)
	rootCmd.AddCommand(authCmd)
	rootCmd.AddCommand(whoamiCmd)

	for _, c := range []*cobra.Command{wrapCmd} {
		c.Flags().String("server", "", "Override API server URL (default: from config or env CODAG_SERVER)")
		c.Flags().Bool("json", false, "Emit machine-readable JSON to stdout")
		c.Flags().Bool("quiet", false, "Suppress the human-friendly summary on stderr")
	}
}

func maybeReportUpdate(cmd *cobra.Command) {
	if !shouldAutoCheckUpdate(cmd) {
		return
	}

	cfg, err := config.Load()
	if err != nil || cfg == nil {
		return
	}
	now := time.Now()
	if cfg.LastUpdateCheckAt > 0 && now.Sub(time.Unix(cfg.LastUpdateCheckAt, 0)) < autoUpdateInterval {
		return
	}

	cfg.LastUpdateCheckAt = now.Unix()
	_ = config.Save(cfg)

	info, err := updatecheck.New(autoUpdateTimeout).Check(Version)
	if err != nil {
		return
	}
	cfg.LastUpdateLatest = info.Latest
	_ = config.Save(cfg)
	if !info.Available {
		return
	}

	fmt.Fprintf(os.Stderr, "codag %s is available (current %s). Run `codag update`.\n", info.Latest, info.Current)
}

func shouldAutoCheckUpdate(cmd *cobra.Command) bool {
	if cmd == nil || config.UpdateChecksDisabled() || os.Getenv("CI") != "" {
		return false
	}
	if !stderrIsTerminal() {
		return false
	}
	path := cmd.CommandPath()
	if path == "codag wrap" ||
		path == "codag help-llm" ||
		path == "codag update" ||
		strings.HasPrefix(path, "codag completion") ||
		strings.Contains(path, "__complete") ||
		strings.HasPrefix(path, "codag mcp") ||
		strings.HasPrefix(path, "codag config") {
		return false
	}
	if flag := cmd.Flags().Lookup("json"); flag != nil && flag.Changed {
		return false
	}
	return true
}

func stderrIsTerminal() bool {
	stat, err := os.Stderr.Stat()
	return err == nil && (stat.Mode()&os.ModeCharDevice) != 0
}
