package goclikit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/datapointchris/goselfupdate"
	"github.com/datapointchris/goselfupdate/autoupdate"
)

// buildRoot returns a root shaped like a real CLI: a leaf, a group with its own
// leaf, and the update command this package generates.
func buildRoot() *cobra.Command {
	root := &cobra.Command{Use: "demo", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(&cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(&cobra.Command{Use: "update", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(&cobra.Command{Use: "version", Run: func(*cobra.Command, []string) {}})

	admin := &cobra.Command{Use: "admin"}
	admin.AddCommand(&cobra.Command{Use: "update", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(admin)

	return root
}

func find(t *testing.T, root *cobra.Command, args ...string) *cobra.Command {
	t.Helper()
	target, _, err := root.Find(args)
	if err != nil {
		t.Fatalf("Find(%v): %v", args, err)
	}
	return target
}

// `self-update` is UpdateCommand renamed through Options, which no name on the
// list matches, `completion zsh` resolves to the leaf "zsh", and `exec run`
// sits under a command marked with StartsNoUpdateCheck.
func TestOnlyCommandsAVersionCheckWouldRaceAreSuppressed(t *testing.T) {
	root := buildRoot()
	root.InitDefaultCompletionCmd()
	root.AddCommand(UpdateCommand(goselfupdate.Config{Binary: "demo"}, Options{Use: "self-update"}))
	exec := StartsNoUpdateCheck(&cobra.Command{Use: "exec"})
	exec.AddCommand(&cobra.Command{Use: "run", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(exec)

	for _, c := range []struct {
		args       []string
		suppressed bool
	}{
		{nil, false},
		{[]string{"list"}, false},
		{[]string{"update"}, true},
		{[]string{"version"}, true},
		{[]string{"admin", "update"}, true},
		{[]string{"completion", "zsh"}, true},
		{[]string{"self-update"}, true},
		{[]string{"exec", "run"}, true},
	} {
		if got := suppressed(find(t, root, c.args...)); got != c.suppressed {
			t.Errorf("%v suppressed = %t, want %t", c.args, got, c.suppressed)
		}
	}
}

// Cobra adds the command answering a TAB press only inside ExecuteC, so the
// line resolves to the root. A root taking arbitrary arguments returns no
// error there, so only the first word can suppress the check.
func TestATabPressStartsNoUpdateCheckOnARootTakingArbitraryArguments(t *testing.T) {
	for _, c := range []struct {
		args          []string
		startsNoCheck bool
	}{
		{[]string{cobra.ShellCompRequestCmd, "list", ""}, true},
		{[]string{cobra.ShellCompNoDescRequestCmd, "list", ""}, true},
		{[]string{"list"}, false},
	} {
		root := buildRoot()
		root.Args = cobra.ArbitraryArgs
		withArgs(t, c.args...)
		target, _, err := resolveTarget(root)
		if got := lineStartsNoCheck(target, err, commandLineArgs()); got != c.startsNoCheck {
			t.Errorf("%q starts no check = %t, want %t", c.args, got, c.startsNoCheck)
		}
	}
}

// Find reads a flag a command does not have as taking a value. A command
// lacking its help flag at Find would read `--help list` as --help=list, and
// the namespaced root would refuse the line. `-h admin update` would resolve to
// the root's own `update`.
func TestHelpBeforeASubcommandShowsThatSubcommandsHelp(t *testing.T) {
	for _, line := range [][]string{{"--help", "list"}, {"-h", "admin", "update"}} {
		root := AsNamespace(buildRoot())
		AsNamespace(find(t, root, "admin"))
		var helped string
		root.SetHelpFunc(func(cmd *cobra.Command, _ []string) { helped = cmd.CommandPath() })
		withArgs(t, line...)

		if err := execute(t, root); err != nil {
			t.Errorf("%q: %v", line, err)
		}
		if want := "demo " + strings.Join(line[1:], " "); helped != want {
			t.Errorf("%q showed the help of %q, want %q", line, helped, want)
		}
	}
}

// A line the lookup refused is about to end in a usage error, which is not the
// moment for a notice. The root it leaves as the target would start a check on
// its own, so only the lookup's error can suppress this one.
func TestAnUnresolvableCommandLineIsSuppressed(t *testing.T) {
	refused := errors.New(`unknown command "nonsense" for "demo"`)
	if !lineStartsNoCheck(buildRoot(), refused, []string{"nonsense"}) {
		t.Error("a line the lookup refused starts an update check")
	}
}

// usageRoot returns a root whose failures are all classifiable: a leaf that
// succeeds and one that fails at run time, so a usage error can be told from an
// ordinary one.
func usageRoot() *cobra.Command {
	root := &cobra.Command{Use: "demo", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.AddCommand(&cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(&cobra.Command{
		Use:  "boom",
		RunE: func(*cobra.Command, []string) error { return errors.New("it ran and failed") },
	})
	return root
}

// Execute reads os.Args, which is the only way to drive both the Find and the
// cobra run from one place.
func withArgs(t *testing.T, args ...string) {
	t.Helper()
	original := os.Args
	os.Args = append([]string{"demo"}, args...)
	t.Cleanup(func() { os.Args = original })
}

func execute(t *testing.T, root *cobra.Command) error {
	t.Helper()
	return Execute(context.Background(), root, autoupdate.Config{Suppress: true})
}

func TestUnknownCommandIsAUsageError(t *testing.T) {
	withArgs(t, "bogus")

	err := execute(t, usageRoot())
	if err == nil {
		t.Fatal("an unknown command returned no error")
	}
	if !errors.Is(err, ErrUsage) {
		t.Errorf("error is not ErrUsage: %v", err)
	}
}

func TestUnknownFlagIsAUsageError(t *testing.T) {
	withArgs(t, "list", "--nope")

	err := execute(t, usageRoot())
	if err == nil {
		t.Fatal("an unknown flag returned no error")
	}
	if !errors.Is(err, ErrUsage) {
		t.Errorf("error is not ErrUsage: %v", err)
	}
}

// cobra refuses a broken flag group or a missing required flag before the run, so both exit as
// usage errors, and a run that fails with its flags in order stays an ordinary failure.
func TestAFlagGroupOrRequiredFlagCobraRefusesIsAUsageError(t *testing.T) {
	root := func() *cobra.Command {
		root := usageRoot()
		pick := &cobra.Command{Use: "pick", RunE: func(*cobra.Command, []string) error { return errors.New("it ran and failed") }}
		pick.Flags().Bool("one", false, "")
		pick.Flags().Bool("other", false, "")
		pick.Flags().String("into", "", "")
		pick.MarkFlagsMutuallyExclusive("one", "other")
		_ = pick.MarkFlagRequired("into")
		root.AddCommand(pick)
		return root
	}
	for _, c := range []struct {
		args  []string
		usage bool
	}{
		{[]string{"pick", "--into", "x", "--one", "--other"}, true},
		{[]string{"pick", "--one"}, true},
		{[]string{"pick", "--into", "x", "--one"}, false},
	} {
		withArgs(t, c.args...)
		err := execute(t, root())
		if err == nil || errors.Is(err, ErrUsage) != c.usage {
			t.Errorf("%v: %v, want a usage error %t", c.args, err, c.usage)
		}
	}
}

// Classifying an error must not relabel it. A caller printing "error:" in front
// of a prefixed message says the same thing twice, and every consumer of this
// package prints the error it gets back. What the classification is allowed to
// add is the help this failure owes, which goes after the message rather than
// in front of it.
func TestClassifyingAUsageErrorLeavesTheMessageAlone(t *testing.T) {
	withArgs(t, "list", "--nope")

	err := execute(t, usageRoot())
	if err == nil {
		t.Fatal("an unknown flag returned no error")
	}

	var parsed *pflag.NotExistError
	if !errors.As(err, &parsed) {
		t.Fatalf("the parser's error was lost: %v", err)
	}
	first, _, _ := strings.Cut(err.Error(), "\n")
	if want := parsed.Error(); first != want {
		t.Errorf("message was rewritten: got %q, want %q", first, want)
	}
}

// A caller's own error type survives classification, so a consumer that already
// marks its own usage mistakes keeps matching on them.
func TestACallersErrorTypeSurvivesClassification(t *testing.T) {
	withArgs(t, "list", "--nope")

	type callerUsage struct{ error }

	root := usageRoot()
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return callerUsage{err} })

	err := execute(t, root)
	var theirs callerUsage
	if !errors.As(err, &theirs) {
		t.Errorf("the caller's error type was lost: %v", err)
	}
}

// The mistakes Execute cannot classify on its own reach the same exit code
// through UsageError, without it rewriting their message either.
func TestUsageErrorMarksACallersOwnMistake(t *testing.T) {
	err := UsageError(errors.New("unknown command \"nope\""))

	if !errors.Is(err, ErrUsage) {
		t.Errorf("error is not ErrUsage: %v", err)
	}
	if got, want := err.Error(), "unknown command \"nope\""; got != want {
		t.Errorf("message was rewritten: got %q, want %q", got, want)
	}
}

// Marking a nil error would turn "it succeeded" into a usage failure at every
// call site that forwards a validator's result unconditionally.
func TestUsageErrorPassesNilThrough(t *testing.T) {
	if err := UsageError(nil); err != nil {
		t.Errorf("nil became %v", err)
	}
}

// A bare call gets the help on stderr with stdout left empty, and a word on a
// command taking none is told so rather than called an unknown command.
func TestARefusedArgumentListIsAUsageErrorSayingHowTheCommandIsCalled(t *testing.T) {
	answerRoot := func(out, errOut io.Writer) *cobra.Command {
		root := usageRoot()
		root.SetOut(out)
		root.SetErr(errOut)
		root.AddCommand(&cobra.Command{Use: "answer <key> <n>", Short: "Choose an option", Args: cobra.ExactArgs(2), Run: func(*cobra.Command, []string) {}})
		root.AddCommand(&cobra.Command{Use: "status", Args: cobra.NoArgs, Run: func(*cobra.Command, []string) {}})
		return root
	}

	withArgs(t, "status", "extra")
	err := execute(t, answerRoot(io.Discard, io.Discard))
	if want := `demo status takes no arguments, and was given "extra"`; !errors.Is(err, ErrUsage) || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("a word on a command taking none does not open %q: %v", want, err)
	}

	withArgs(t, "answer", "only-a-key")
	err = execute(t, answerRoot(io.Discard, io.Discard))
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("a short argument list is not ErrUsage: %v", err)
	}
	for _, want := range []string{"Usage: demo answer <key> <n>", "Run 'demo answer --help' for usage."} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message does not carry %q:\n%s", want, err)
		}
	}

	var out, errOut bytes.Buffer
	withArgs(t, "answer")
	err = execute(t, answerRoot(&out, &errOut))
	if !errors.Is(err, ErrUsage) || !errors.Is(err, ErrReported) {
		t.Errorf("a bare call is not both ErrUsage and ErrReported: %v", err)
	}
	if !strings.Contains(errOut.String(), "Choose an option") || out.Len() != 0 {
		t.Errorf("the help belongs on stderr alone; stdout %q, stderr %q", out.String(), errOut.String())
	}
}

// A consumer's test binary holds one root for every line it runs, and a line
// the root ran itself leaves its words parsed on the root's flags.
func TestARootReusedAcrossRunsResolvesEachCommandLineAfresh(t *testing.T) {
	root := usageRoot()
	root.Args = cobra.ArbitraryArgs
	root.Run = func(*cobra.Command, []string) {}
	root.AddCommand(&cobra.Command{Use: "show <tool>", Args: cobra.ExactArgs(1), Run: func(*cobra.Command, []string) {}})

	withArgs(t, "git")
	if err := execute(t, root); err != nil {
		t.Fatalf("the root's own line failed: %v", err)
	}

	withArgs(t, "show", "a", "b")
	if err := execute(t, root); !errors.Is(err, ErrUsage) {
		t.Errorf("the second line resolved against the first, not as a usage error: %v", err)
	}
}

// The distinction the exit code exists for: this one ran, so retrying with
// different arguments is not the fix.
func TestARunTimeFailureIsNotAUsageError(t *testing.T) {
	withArgs(t, "boom")

	err := execute(t, usageRoot())
	if err == nil {
		t.Fatal("boom returned no error")
	}
	if errors.Is(err, ErrUsage) {
		t.Errorf("a run-time failure was classified as a usage error: %v", err)
	}
}

func TestASuccessfulCommandReturnsNil(t *testing.T) {
	withArgs(t, "list")

	if err := execute(t, usageRoot()); err != nil {
		t.Errorf("list failed: %v", err)
	}
}

// A consumer that set its own handler keeps it: the wrapper composes rather
// than replaces, so their error still reaches them, now classifiable.
func TestACallersFlagErrorFuncIsPreserved(t *testing.T) {
	withArgs(t, "list", "--nope")

	called := false
	root := usageRoot()
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		called = true
		return err
	})

	err := execute(t, root)
	if !called {
		t.Error("the caller's FlagErrorFunc was replaced rather than composed with")
	}
	if !errors.Is(err, ErrUsage) {
		t.Errorf("error is not ErrUsage: %v", err)
	}
}

// `help` is a command and is on the list; `--help` is a flag, so it resolves to
// an ordinary target that the list cannot catch. Cobra answers it by printing,
// so nothing a notice is for ever happens — and a reader walking a tool's help
// screens would fire one version check per screen.
func TestTheHelpFlagIsSuppressed(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{"list", "--help"},
		{"list", "-h"},
	} {
		if !helpRequested(args) {
			t.Errorf("%v was not read as a request for help", args)
		}
	}
}

// Everything after `--` belongs to the command, so a literal --help there is an
// argument the command was given rather than a request to print help.
func TestHelpAfterADoubleDashIsAnArgument(t *testing.T) {
	for _, args := range [][]string{
		{"run", "--", "--help"},
		{"list"},
		{},
		{"--json"},
	} {
		if helpRequested(args) {
			t.Errorf("%v was read as a request for help", args)
		}
	}
}
