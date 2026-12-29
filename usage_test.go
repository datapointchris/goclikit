package goclikit

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// searchRoot returns a root shaped like a search tool: a leaf carrying several
// long flags, so a near match can be told from the rest of the flag set rather
// than from a set of one.
func searchRoot() *cobra.Command {
	root := &cobra.Command{Use: "demo", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	search := &cobra.Command{Use: "search", Run: func(*cobra.Command, []string) {}}
	search.Flags().Bool("owned", false, "only owned corpora")
	search.Flags().Bool("reference", false, "only reference corpora")
	search.Flags().Int("limit", 10, "how many results")
	search.Flags().Bool("internal", false, "not for public use")
	_ = search.Flags().MarkHidden("internal")
	root.AddCommand(search)

	return root
}

func messageOf(t *testing.T, root *cobra.Command, args ...string) string {
	t.Helper()
	withArgs(t, args...)

	err := execute(t, root)
	if err == nil {
		t.Fatalf("%v returned no error", args)
	}
	return err.Error()
}

// explanationOf runs root on args and returns what its error offered and
// pointed at.
func explanationOf(t *testing.T, root *cobra.Command, args ...string) explained {
	t.Helper()
	withArgs(t, args...)

	var explanation explained
	if err := execute(t, root); !errors.As(err, &explanation) {
		t.Fatalf("%v: error carries no explanation: %v", args, err)
	}
	return explanation
}

// The parser knows the flag set and reports only the token it rejected. Each
// line here is answered with the near flags alone, never the whole flag set,
// and with the help of the command that was actually being run rather than the
// root. That pointer stays even where no guess is offered, because it is what
// lists the alternatives.
func TestAFlagErrorOffersTheNearFlagsAndTheCommandsHelp(t *testing.T) {
	for _, c := range []struct {
		why     string
		typed   string
		tune    func(root *cobra.Command)
		offered []string
	}{
		{why: "a near flag, not the whole set", typed: "--ownd", offered: []string{"--owned"}},
		{why: "a hidden flag is not part of the surface", typed: "--internl"},
		{why: "nothing near", typed: "--xyzzy"},
		// Every long flag is within two edits of one character.
		{why: "a shorthand", typed: "-q"},
		// A consumer turns them off on the root, which is where cobra reads it.
		{why: "suggestions off", typed: "--ownd", tune: func(root *cobra.Command) { root.DisableSuggestions = true }},
		// Cobra calls a command's own handler ahead of the root's, so a wrapper on
		// the root alone never sees this line.
		{why: "the command sets its own handler", typed: "--ownd", offered: []string{"--owned"}, tune: func(root *cobra.Command) {
			search, _, _ := root.Find([]string{"search"})
			search.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return err })
		}},
	} {
		root := searchRoot()
		if c.tune != nil {
			c.tune(root)
		}
		explanation := explanationOf(t, root, "search", c.typed)
		if !slices.Equal(explanation.offered, c.offered) {
			t.Errorf("%s: offered %v, want %v", c.why, explanation.offered, c.offered)
		}
		if explanation.helpFor != "demo search" {
			t.Errorf("%s: points at %q's help, want demo search", c.why, explanation.helpFor)
		}
	}
}

// Two edits reach every one of these names, so the edits alone would offer all
// three. Only `limit` shares enough of its letters with what was typed.
func TestANearNameIsSimilarToWhatWasTypedNotJustFewEditsAway(t *testing.T) {
	for _, c := range []struct {
		typed, name string
		want        bool
	}{
		{"lmt", "limit", true},
		{"all", "api", false},
		{"job", "json", false},
	} {
		if got := near(c.typed, c.name, 2); got != c.want {
			t.Errorf("near(%q, %q, 2) = %v, want %v", c.typed, c.name, got, c.want)
		}
	}
}

// Two tools sharing this bootstrap once differed here: one showed the pointer
// on an unknown command and the other did not.
func TestAnUnknownCommandNamesTheCommandThatListsThem(t *testing.T) {
	if got := explanationOf(t, searchRoot(), "wat").helpFor; got != "demo" {
		t.Errorf("points at %q's help, want demo", got)
	}
}

// Cobra prints the pointer itself when the command has not silenced its error
// output, so adding it to the error there would print it twice.
func TestTheCommandPointerIsNotAddedWhenCobraPrintsItAlready(t *testing.T) {
	root := searchRoot()
	root.SilenceErrors = false
	withArgs(t, "wat")

	err := execute(t, root)
	if err == nil {
		t.Fatal("an unknown command returned no error")
	}
	var explanation explained
	if errors.As(err, &explanation) {
		t.Errorf("the pointer to %q was added on top of cobra's own", explanation.helpFor)
	}
}

// Cobra's own message is kept whole and followed by the pointer alone, one
// blank line below it, so its suggestion block never gains a second beside it.
// The message is read from cobra's Find, because its wording is cobra's.
func TestAnUnknownCommandKeepsCobrasOwnSuggestion(t *testing.T) {
	_, _, refusal := searchRoot().Find([]string{"sarch"})
	if refusal == nil {
		t.Fatal("cobra's Find accepted a mistyped command")
	}

	want := strings.TrimRight(refusal.Error(), "\n") + "\n\nRun 'demo --help' for usage."
	if message := messageOf(t, searchRoot(), "sarch"); message != want {
		t.Errorf("message is %q, want %q", message, want)
	}
}

// namespacedRoot is a tree whose every namespace is marked with AsNamespace,
// so each refuses a word that names nothing with UnknownCommand. The root
// accepts any arguments, so cobra's root validator never runs. admin holds a
// hidden subcommand beside a visible one it shares a prefix with, and one
// reached by a SuggestFor word.
func namespacedRoot() *cobra.Command {
	root := AsNamespace(searchRoot())
	root.Args = cobra.ArbitraryArgs
	admin := AsNamespace(&cobra.Command{Use: "admin"})
	run := func(*cobra.Command, []string) {}
	admin.AddCommand(
		&cobra.Command{Use: "update", Run: run},
		&cobra.Command{Use: "updates", Hidden: true, Run: run},
		&cobra.Command{Use: "ls", SuggestFor: []string{"dir"}, Run: run},
	)
	root.AddCommand(admin)
	return root
}

// A word a namespace refuses is answered with the subcommands near it and the
// command that lists every one, by the rule cobra answers a root's with, and
// with the settings read where cobra reads them.
func TestAWordANamespaceRefusesNamesTheNearSubcommands(t *testing.T) {
	for _, c := range []struct {
		why   string
		args  []string
		tune  func(root *cobra.Command)
		named []string
	}{
		{why: "one edit, at the root", args: []string{"sarch"}, named: []string{"search"}},
		{why: "one edit, in a namespace", args: []string{"admin", "uodate"}, named: []string{"update"}},
		{why: "two edits", args: []string{"admin", "uodatw"}, named: []string{"update"}},
		{why: "a prefix", args: []string{"admin", "upd"}, named: []string{"update"}},
		{why: "a SuggestFor word", args: []string{"admin", "dir"}, named: []string{"ls"}},
		{why: "a hidden subcommand", args: []string{"admin", "updatez"}, named: []string{"update"}},
		{
			why: "turned off on the root", args: []string{"admin", "uodate"}, named: nil,
			tune: func(root *cobra.Command) { root.DisableSuggestions = true },
		},
		{
			why: "one edit allowed on the root", args: []string{"admin", "uodatw"}, named: nil,
			tune: func(root *cobra.Command) { root.SuggestionsMinimumDistance = 1 },
		},
	} {
		root := namespacedRoot()
		if c.tune != nil {
			c.tune(root)
		}
		withArgs(t, c.args...)
		err := execute(t, root)
		if !errors.Is(err, ErrUsage) {
			t.Fatalf("%s: error is not ErrUsage: %v", c.why, err)
		}
		var explanation explained
		if !errors.As(err, &explanation) {
			t.Fatalf("%s: error carries no explanation: %v", c.why, err)
		}
		namespace := strings.Join(append([]string{"demo"}, c.args[:len(c.args)-1]...), " ")
		if explanation.helpFor != namespace {
			t.Errorf("%s: points at %q's help, want %q", c.why, explanation.helpFor, namespace)
		}
		if !slices.Equal(explanation.offered, c.named) {
			t.Errorf("%s: offered %v, want %v", c.why, explanation.offered, c.named)
		}
	}
}

func TestAWordNamingADeeperCommandIsNamedByItsPath(t *testing.T) {
	tree := func() *cobra.Command {
		run := func(*cobra.Command, []string) {}
		root := &cobra.Command{Use: "demo"}
		issues := &cobra.Command{Use: "issues"}
		initiatives := &cobra.Command{Use: "initiatives", Aliases: []string{"inits"}}
		initiatives.AddCommand(&cobra.Command{Use: "list", Run: run})
		issues.AddCommand(initiatives, &cobra.Command{Use: "list", Run: run})
		internal := &cobra.Command{Use: "internal", Hidden: true}
		internal.AddCommand(&cobra.Command{Use: "initiatives", Run: run})
		root.AddCommand(issues, internal)
		return root
	}
	for _, c := range []struct {
		why   string
		from  []string
		word  string
		tune  func(root *cobra.Command)
		paths []string
	}{
		{why: "two levels down, a hidden copy skipped", word: "initiatives", paths: []string{"demo issues initiatives"}},
		{why: "an alias", word: "inits", paths: []string{"demo issues initiatives"}},
		{why: "every match", word: "list", paths: []string{"demo issues initiatives list", "demo issues list"}},
		{why: "a direct child is never refused", from: []string{"issues"}, word: "list", paths: []string{"demo issues initiatives list"}},
		{why: "nothing named", word: "initiative", paths: nil},
		{
			why: "suggestions off", word: "initiatives", paths: nil,
			tune: func(root *cobra.Command) { root.DisableSuggestions = true },
		},
	} {
		root := tree()
		if c.tune != nil {
			c.tune(root)
		}
		from, _, err := root.Find(c.from)
		if err != nil {
			t.Fatalf("%s: %v", c.why, err)
		}
		if got := commandsNamed(from, c.word); !slices.Equal(got, c.paths) {
			t.Errorf("%s: named %v, want %v", c.why, got, c.paths)
		}
	}
}

// A verb and its group typed in the other order name one command exactly, so
// that command is offered alone rather than among every command named by the
// verb. Without the group's word the verb is still answered with all of them.
func TestAVerbTypedBeforeItsGroupIsAnsweredWithThatOneCommand(t *testing.T) {
	tree := func() *cobra.Command {
		run := func(*cobra.Command, []string) {}
		root := AsNamespace(&cobra.Command{Use: "demo", Args: cobra.ArbitraryArgs, SilenceErrors: true, SilenceUsage: true})
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		issues := AsNamespace(&cobra.Command{Use: "issues"})
		tools := AsNamespace(&cobra.Command{Use: "tools"})
		issues.AddCommand(&cobra.Command{Use: "list", Run: run})
		tools.AddCommand(&cobra.Command{Use: "list", Run: run})
		root.AddCommand(issues, tools)
		return root
	}
	for _, c := range []struct {
		why   string
		args  []string
		named []string
	}{
		{why: "the group after the verb", args: []string{"list", "tools"}, named: []string{"demo tools list"}},
		{why: "a flag after both", args: []string{"list", "tools", "--json"}, named: []string{"demo tools list"}},
		{why: "the verb alone", args: []string{"list"}, named: []string{"demo issues list", "demo tools list"}},
		{why: "a group without the verb", args: []string{"show", "tools"}, named: nil},
	} {
		if got := explanationOf(t, tree(), c.args...).offered; !slices.Equal(got, c.named) {
			t.Errorf("%s: offered %v, want %v", c.why, got, c.named)
		}
	}
}

func TestTheVersionWordIsAnsweredWithTheVersionFlag(t *testing.T) {
	for _, c := range []struct {
		why   string
		word  string
		tune  func(root *cobra.Command)
		named []string
	}{
		{why: "a root with a version", word: "version", named: []string{"demo --version"}},
		{why: "any case", word: "Version", named: []string{"demo --version"}},
		{why: "another word", word: "versions", named: nil},
		{why: "no version set", word: "version", tune: func(root *cobra.Command) { root.Version = "" }, named: nil},
		{why: "suggestions off", word: "version", tune: func(root *cobra.Command) { root.DisableSuggestions = true }, named: nil},
	} {
		root := &cobra.Command{Use: "demo", Version: "v1.2.3"}
		if c.tune != nil {
			c.tune(root)
		}
		if got := versionFlagNamed(root, c.word); !slices.Equal(got, c.named) {
			t.Errorf("%s: named %v, want %v", c.why, got, c.named)
		}
	}
}

// Explaining the failure must not disturb what a caller matches on, which is
// the whole reason the prose is a suffix rather than a replacement.
func TestExplainingAFlagErrorKeepsTheErrorMatchable(t *testing.T) {
	withArgs(t, "search", "--ownd")

	type callerUsage struct{ error }

	root := searchRoot()
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return callerUsage{err} })

	err := execute(t, root)
	var theirs callerUsage
	if !errors.As(err, &theirs) {
		t.Errorf("the caller's error type was lost: %v", err)
	}
	if !errors.Is(err, ErrUsage) {
		t.Errorf("error is not ErrUsage: %v", err)
	}
}

func TestEditDistanceCountsSingleEdits(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"owned", "owned", 0},
		{"ownd", "owned", 1},
		{"Owned", "owned", 0},
		{"", "owned", 5},
		{"owned", "", 5},
		{"nope", "owned", 4},
		{"limit", "owned", 5},
	}

	for _, c := range cases {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
