package goclikit

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/datapointchris/goselfupdate/autoupdate"
)

// ErrUsage marks a failure caused by how the command was typed rather than by
// the command running and failing: an unknown or malformed flag, an unknown
// subcommand, or positional arguments the command's [cobra.Command.Args]
// validator refused. Select exit code 2 for it, as the shell convention and
// Python's argparse do, so a caller can tell "you typed it wrong" from "it ran
// and failed" -- only the former is worth retrying with different arguments.
//
// Cobra reports all three as ordinary errors, which is what flattens every
// failure to exit 1 without this. The argument refusal is told apart by
// [Execute] wrapping the validator of the command it is about to run, never by
// matching message text, which callers must never have to do.
var ErrUsage = errors.New("usage error")

// usageError marks err as [ErrUsage] while leaving its message alone.
//
// Prefixing would put a second label in front of a message that already reads
// as a typing mistake -- a caller printing "error:" would emit "error: usage
// error: unknown flag: --nope". The classification is what the exit code is
// for, so it travels in the error graph rather than in the prose.
type usageError struct{ err error }

func (u usageError) Error() string { return u.err.Error() }

// Unwrap returns both branches so [errors.Is] finds ErrUsage and [errors.As]
// still finds whatever type the caller's own FlagErrorFunc returned.
func (u usageError) Unwrap() []error { return []error{ErrUsage, u.err} }

// UsageError marks err as [ErrUsage] so [Execute]'s caller selects exit code 2
// for it, leaving the message alone.
//
// For the mistakes this package cannot detect on its own: a required-flag or
// mutually-exclusive-flag rule a command validates in RunE. An [cobra.Command.Args]
// validator needs no mark, because [Execute] classifies whatever it refuses. A
// validator marks its refusal only to keep its own wording, which then reaches
// the caller unchanged. The exception is a line giving no arguments, where the
// command or the root sets SilenceUsage: it is answered with the command's help
// instead.
//
//	RunE: func(cmd *cobra.Command, args []string) error {
//		if all && len(names) > 0 {
//			return goclikit.UsageError(errors.New("--all takes no names"))
//		}
//		...
//	},
//
// Without this a consumer has to declare its own marker type to say the same
// thing, which leaves each consumer that does with its own copy of it.
func UsageError(err error) error {
	if err == nil {
		return nil
	}
	return usageError{err}
}

// neverAutoUpdate names commands that must never trigger an update check.
//
// `update` is listed because a check racing the update it is about to perform
// is pointless, `version` because it is what a script calls to find out what is
// installed, and `completion` because a shell's startup runs it.
//
// The command UpdateCommand builds carries NoUpdateCheckAnnotation as well, so
// it is suppressed under whatever name Options gave it.
var neverAutoUpdate = map[string]bool{
	"update":     true,
	"version":    true,
	"completion": true,
	"help":       true,
}

// completionRequested reports whether the command line is cobra's
// shell-completion request. A shell sends one on every TAB press, so a check
// there would add latency to something that must feel instant.
//
// The first word says so, and the target cannot. Cobra adds the command that
// answers the request only inside ExecuteC, after resolveTarget, so Find
// resolves the line to the root. A root taking arbitrary arguments then returns
// no error that would suppress the check either.
func completionRequested(args []string) bool {
	return len(args) > 0 && (args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd)
}

// helpRequested reports whether the command line asks for help rather than for
// work.
//
// The `help` command is on the list above, but `--help` is a flag, so it
// resolves to an ordinary target and passes straight through. Cobra answers it
// by printing and returning, so nothing an update notice is for ever happens —
// and a program crawling a tool's help screens would fire one version check per
// screen. Without this, `<tool> --help` writes the autoupdate state file and
// calls the releases API, held back only by the interval.
//
// Scanning is deliberately literal. A `--` ends the search because everything
// after it is the command's own argument, and a suppression that fires when it
// should not costs a missed notice, which is the cheap direction to be wrong in.
func helpRequested(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}

// suppressed reports whether a command, or anything it is nested under, is on
// the list.
//
// The ancestry is walked rather than only the leaf because `completion` owns a
// subcommand per shell: `tool completion zsh` has leaf name "zsh", and a
// leaf-only check misses it, so every new shell sourcing the completions would
// pay for a version check.
func suppressed(cmd *cobra.Command) bool {
	for current := cmd; current != nil; current = current.Parent() {
		if _, marked := current.Annotations[NoUpdateCheckAnnotation]; marked || neverAutoUpdate[current.Name()] {
			return true
		}
	}
	return false
}

// lineStartsNoCheck reports whether a command line, resolved to target, starts
// no update check.
//
// An unresolvable command line is about to produce a usage error, which is not
// the moment for an update notice.
func lineStartsNoCheck(target *cobra.Command, findErr error, args []string) bool {
	return findErr != nil || target == nil || suppressed(target) || helpRequested(args) || completionRequested(args)
}

// NoUpdateCheckAnnotation is the [cobra.Command] annotation marking a command
// that starts no update check, nor does anything nested under it.
//
// It is for a command that ends the process before [Execute] returns, such as
// one that execs another program. autoupdate stamps its state before the
// request, so a check that the exec cuts off spends the interval and prints no
// notice. The command [UpdateCommand] builds carries it too.
//
// Its presence marks the command and its value is not read.
// [StartsNoUpdateCheck] writes it. Exported so a CLI can write the annotation
// itself and keep this package out of its command files.
const NoUpdateCheckAnnotation = "goclikit.no-update-check"

// StartsNoUpdateCheck marks cmd with [NoUpdateCheckAnnotation], and returns cmd
// so it can be attached inline in an AddCommand list.
func StartsNoUpdateCheck(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[NoUpdateCheckAnnotation] = ""
	return cmd
}

// Execute runs root with an update check racing alongside it.
//
// The check starts before the command and the notice prints after it, so the
// line is not buried in the command's output. A command that outlasts the check
// pays nothing for it, and one that finishes first waits for it, bounded by
// autoupdate.Config.Timeout. This is gh's shape, and it is the reason there is
// no blocking mode.
//
// A command line cobra rejects comes back classified as [ErrUsage] and carrying
// the near-matching flags and the command that lists the valid ones, which
// cobra reports neither of.
//
//	func main() {
//		if err := goclikit.Execute(context.Background(), rootCmd, autoConfig()); err != nil {
//			if !errors.Is(err, goclikit.ErrReported) {
//				fmt.Fprintln(os.Stderr, err)
//			}
//			if errors.Is(err, goclikit.ErrUsage) {
//				os.Exit(2)
//			}
//			os.Exit(1)
//		}
//	}
//
// A command marked with [AsNamespace] refuses a word naming none of its
// subcommands, whether or not a flag follows the word.
//
// A not-found comes back carrying the commands that find a real id, for a
// caller that supplied [WithNotFound] and annotated its resource commands with
// [WithRecoveryHints]. Without the option nothing about an error changes.
//
// A caller that supplied [WithTextFileFlags] gets a --<name>-file twin beside
// each flag it named, on every command that declares one.
//
// Every command runs under ctx carrying the trace and baggage the CLI was
// started under, read from TRACEPARENT, TRACESTATE and BAGGAGE with the W3C
// propagators. [TraceForwardingTransport] sends them on each API request. With
// none of the three set, ctx reaches the command as the caller passed it.
//
// Deliberately not a PersistentPreRun: cobra runs only the *closest*
// PersistentPreRunE in the ancestry, so a hook here would work for a root that
// has none and silently do nothing for one that does.
func Execute(ctx context.Context, root *cobra.Command, config autoupdate.Config, options ...Option) error {
	var opts settings
	for _, apply := range options {
		apply(&opts)
	}
	ctx = withInheritedTrace(ctx)

	// Every command gets its twins, not only the resolved one, so the help of
	// any command lists them.
	if len(opts.textFileFlags) > 0 {
		giveTextFileFlags(root, opts.textFileFlags, completionRequested(commandLineArgs()))
	}

	target, rest, findErr := resolveTarget(root)
	config.Suppress = config.Suppress || lineStartsNoCheck(target, findErr, commandLineArgs())

	// Before the run, because cobra prints the help and returns nil, which
	// leaves nothing afterwards to refuse.
	if findErr == nil {
		if refused := refuseWordWithHelp(target, rest); refused != nil {
			return refused
		}
		if refused := refuseWordAfterHelp(root, target, rest); refused != nil {
			return refused
		}
	}

	// For a namespace whose annotation a CLI writes itself, which AsNamespace
	// never sees. The resolved command is the one cobra runs, so it is the only
	// one that needs a run function.
	if target != nil && isNamespace(target) {
		giveRunFunction(target)
	}

	// The resolved command is the one whose arguments cobra validates, so its
	// validator is the only one wrapped.
	if target != nil && findErr == nil {
		explainArgs(target)
	}

	// Composed with whatever the caller already set rather than replacing it:
	// cobra hands back a working default when nothing is set, so this is safe
	// either way and never silently drops a consumer's own handler.
	//
	// The caller's handler is not consulted for a word a namespace refuses,
	// because that line is answered for the word and reports no flag error.
	//
	// Set on the resolved command, whose flags cobra parses. Cobra calls a
	// command's own handler ahead of any ancestor's, so one set on the root
	// alone is never reached from a command that set its own.
	handled := root
	if target != nil && findErr == nil {
		handled = target
	}
	previous := handled.FlagErrorFunc()
	handled.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		if refused := refuseWordBeforeFlag(cmd); refused != nil {
			return refused
		}
		return usageError{explainFlagError(cmd, previous(cmd, err))}
	})

	session := autoupdate.Start(ctx, config)
	err := root.ExecuteContext(ctx)
	session.Finish()

	// findErr is cobra's own verdict that the command line names nothing it can
	// run, so any error from a line it already rejected is a usage error.
	if err != nil && findErr != nil {
		return usageError{explainCommandError(target, rest, err)}
	}

	// cobra checks required flags and flag groups before any run and returns its refusal unmarked.
	// Its own validators asked again give its verdict on the line, which a failed run cannot share:
	// a run happens only once both have passed.
	if err != nil && target != nil && flagsRefused(target) {
		return usageError{err}
	}

	// After the usage branch, because a line cobra rejected never reached a
	// resource and cannot have produced a not-found.
	return hintNotFound(target, opts.notFound, err)
}

// flagsRefused is cobra's verdict that cmd's parsed flags leave a required one unset, or break a
// group MarkFlagsMutuallyExclusive, MarkFlagsRequiredTogether or MarkFlagsOneRequired declared.
func flagsRefused(cmd *cobra.Command) bool {
	return cmd.ValidateRequiredFlags() != nil || cmd.ValidateFlagGroups() != nil
}

// resolveTarget asks cobra which command the command line will actually run.
//
// Resolved with cobra's own Find so the answer matches what cobra will do with
// flags, aliases and abbreviations, rather than a hand-rolled scan of os.Args
// that would have to reimplement all three.
//
// The arguments returned are what Find left once it had matched every
// subcommand it could, flags included.
//
// The words come from os.Args, never root.Flags().Args(): those are empty
// before cobra runs in a fresh process, and in a test binary that reuses one
// root they hold the previous run's words.
//
// Cobra adds its own help and completion commands inside ExecuteC, so they are
// added here first. Otherwise `completion --help` resolves to the root, and a
// namespaced root refuses "completion" as a word it never matched. Both calls
// leave a tree that already has the command alone.
//
// Cobra gives a command its --help flag only as that command runs, so each
// command gets it here first as well. Find strips flags as it walks down the
// tree, and reads a flag it does not know as taking a value. Without these,
// `tool --help list` swallows "list" as the value of --help and resolves to the
// root, and `tool -h admin update` resolves to the root's `update`.
func resolveTarget(root *cobra.Command) (*cobra.Command, []string, error) {
	args := commandLineArgs()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd(args...)
	giveHelpFlags(root)
	return root.Find(args)
}

// giveHelpFlags gives cmd and every command under it the --help flag, and
// leaves one that already has it alone.
func giveHelpFlags(cmd *cobra.Command) {
	cmd.InitDefaultHelpFlag()
	for _, child := range cmd.Commands() {
		giveHelpFlags(child)
	}
}
