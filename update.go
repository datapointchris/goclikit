package goclikit

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/datapointchris/goselfupdate"
	"github.com/datapointchris/gotermboard/terminalcontrol"
)

// ErrReported marks an error as already written to stderr. It wraps every error
// [UpdateCommand]'s command returns, and the refusal [Execute] returns after
// printing the help of a command given none of its arguments. A program whose
// main prints the error returned by Execute should skip anything matching
// this, otherwise the failure is reported twice:
//
//	if err := root.Execute(); err != nil {
//		if !errors.Is(err, goclikit.ErrReported) {
//			fmt.Fprintln(os.Stderr, "error:", err)
//		}
//		os.Exit(1)
//	}
//
// Cobra's own error printing is already suppressed on the command.
var ErrReported = errors.New("already reported")

// Options adjusts the generated command.
type Options struct {
	// Use overrides the command name. Defaults to "update".
	//
	// There is no alias option, so `upgrade` never resolves beside the one
	// self-update verb and a reader never guesses which is real.
	Use string

	// SkipChangelog stops a successful update listing the commits between the
	// two versions. The list costs one extra request, and is skipped silently
	// when the source cannot produce one.
	SkipChangelog bool
}

// UpdateCommand returns an update command for cfg.
func UpdateCommand(cfg goselfupdate.Config, options ...Options) *cobra.Command {
	opts := Options{}
	if len(options) > 0 {
		opts = options[0]
	}
	if opts.Use == "" {
		opts.Use = "update"
	}

	var checkOnly bool

	invocation := cfg.Binary + " " + opts.Use
	checkInvocation := invocation + " --check"

	cmd := &cobra.Command{
		Use:   opts.Use,
		Short: fmt.Sprintf("Update %s to the latest release", cfg.Binary),
		Long: fmt.Sprintf(`Download and install the latest %s release from GitHub.

Replaces the running binary with a pre-built release archive, verified against
the release's published checksums. No Go toolchain required.`, cfg.Binary),
		Example: fmt.Sprintf("  %-*s  install the latest release in place of this binary\n"+
			"  %s  report whether a newer release exists, installing nothing",
			len(checkInvocation), invocation, checkInvocation),
		Args:        cobra.NoArgs,
		Annotations: map[string]string{NoUpdateCheckAnnotation: ""},
		// The command writes its own failures in the ✓/✗ format below, so
		// neither cobra nor the caller's main should print them again.
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			run := goselfupdate.Update
			if checkOnly {
				run = goselfupdate.Check
			}

			result, err := run(cmd.Context(), cfg)
			if err != nil {
				printStripped(cmd.ErrOrStderr(), "✗ %s update failed: %s\n", cfg.Binary, err)
				return fmt.Errorf("%w: %w", ErrReported, err)
			}

			report(cmd.Context(), cmd.OutOrStdout(), cfg, opts, result)
			return nil
		},
	}

	cmd.Flags().BoolVar(&checkOnly, "check", false,
		"report whether an update is available without installing it")

	return cmd
}

// printStripped formats a line and writes it without its terminal control
// sequences. A release tag, a commit subject and an error quoting a server's
// reply are remote text, and one holding an escape sequence could otherwise set
// the clipboard or hide and fake the lines around it.
func printStripped(out io.Writer, format string, args ...any) {
	_, _ = io.WriteString(out, terminalcontrol.Strip(fmt.Sprintf(format, args...)))
}

func report(ctx context.Context, out io.Writer, cfg goselfupdate.Config, opts Options, result goselfupdate.Result) {
	if !result.UpdateAvailable() {
		printStripped(out, "✓ %s already at latest: %s\n", cfg.Binary, result.To)
		return
	}

	if result.Applied {
		printStripped(out, "✓ %s updated: %s → %s\n", cfg.Binary, result.From, result.To)
	} else {
		printStripped(out, "✓ %s update available: %s → %s\n", cfg.Binary, result.From, result.To)
	}

	if opts.SkipChangelog {
		return
	}

	subjects, err := goselfupdate.Changelog(ctx, cfg, result.From, result.To)
	if err != nil || len(subjects) == 0 {
		return
	}

	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, "Changes:")
	for _, subject := range subjects {
		printStripped(out, "  • %s\n", subject)
	}
}
