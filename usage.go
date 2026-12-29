package goclikit

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// explained carries what is offered after err's own message, leaving the error
// graph underneath it intact.
//
// The names offered and the command pointed at are fields, and Error builds
// the prose from them in one place, so they can be read without parsing a
// sentence. Nothing branches on the prose, so a caller matching with
// [errors.Is] or [errors.As] still finds whatever cobra, pflag or its own
// FlagErrorFunc produced.
type explained struct {
	err error
	// offered is the names suggested after err's message, in order.
	offered []string
	// continued says offered extends the suggestion block that err's message
	// already closes with, rather than opening a block of its own.
	continued bool
	// usage is the command's use line, or empty where none is shown.
	usage string
	// helpFor is the path of the command whose --help the message points at.
	helpFor string
}

// Error trims err's message before appending, because each section opens with
// its own blank line and cobra's suggestion block closes with a newline —
// joined raw they leave a two-line gap in the middle of one error.
func (e explained) Error() string {
	var message strings.Builder
	message.WriteString(strings.TrimRight(e.err.Error(), "\n"))
	switch {
	case e.continued:
		for _, name := range e.offered {
			message.WriteString("\n\t" + name)
		}
	case len(e.offered) > 0:
		message.WriteString("\n\n" + suggestionBlock(e.offered))
	}
	message.WriteString("\n\n")
	if e.usage != "" {
		message.WriteString("Usage: " + e.usage + "\n")
	}
	message.WriteString(helpPointer(e.helpFor))
	return message.String()
}

func (e explained) Unwrap() error { return e.err }

// unknownWord refuses a word that names none of the subcommands of the
// command at path, worded the way cobra words its own refusal.
type unknownWord struct{ word, path string }

func (e unknownWord) Error() string {
	return fmt.Sprintf("unknown command %q for %q", e.word, e.path)
}

// helpPointer names the one command that changes the situation, by its path.
//
// Worded exactly as cobra words it, so a tool reads the same whether the line
// came from here or from cobra printing it itself.
func helpPointer(path string) string {
	return fmt.Sprintf("Run '%v --help' for usage.", path)
}

// suggestionBlock formats names the way cobra formats its own command
// suggestions, so both halves of a mistyped command line look alike.
func suggestionBlock(names []string) string {
	var block strings.Builder
	block.WriteString("Did you mean this?")
	for _, name := range names {
		_, _ = fmt.Fprintf(&block, "\n\t%s", name)
	}
	return block.String()
}

// explainFlagError adds the near-matching flags and the help pointer to a flag
// parse failure.
//
// Cobra names the token it rejected and stops, which states what the parser
// concluded rather than what was expected. The flag set it just consulted and
// the command that prints that set are both what someone who mistyped goes
// looking for next.
func explainFlagError(cmd *cobra.Command, err error) error {
	if err == nil || cmd == nil {
		return err
	}

	return explained{err: err, offered: flagSuggestions(cmd, err), helpFor: cmd.CommandPath()}
}

// explainArgs wraps the positional-argument validator of cmd, so a line it
// refuses comes back marked [ErrUsage] and saying how the command is called.
//
// Cobra refuses a wrong argument count with a plain error: `accepts 2 arg(s),
// received 1` exits 1 and names neither argument. The refusal is classified by
// where it came from rather than by its message. Validating the positional
// arguments is all a validator is for, so whatever it refuses is a mistake in
// how the line was typed.
//
// A line giving none of the arguments is answered with the command's help, on
// stderr: someone who typed the bare command is asking how it is called. That
// holds even for a validator that marked its own refusal with [UsageError].
// Given an argument, such a validator chose its words, so it keeps them. Where
// the CLI lets cobra print the usage after an error, cobra's usage is the
// explanation, and only the mark is added.
//
// Cobra's NoArgs calls a word on a command with no subcommands an unknown
// command, which names a subcommand that command never had. Its refusal is a
// plain error with nothing to match but its prose, so the validator is
// recognized instead: where it is cobra.NoArgs itself, the refusal is reworded
// to say the command takes no arguments. A validator composing NoArgs with
// another keeps cobra's wording.
func explainArgs(cmd *cobra.Command) {
	validate := cmd.Args
	if validate == nil {
		return
	}
	isNoArgs := reflect.ValueOf(validate).Pointer() == reflect.ValueOf(cobra.NoArgs).Pointer()
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		err := validate(cmd, args)
		if err != nil && isNoArgs && len(args) > 0 && !cmd.HasSubCommands() {
			err = fmt.Errorf("%s takes no arguments, and was given %q", cmd.CommandPath(), args[0])
		}
		switch {
		case err == nil:
			return nil
		case !cmd.SilenceUsage && !cmd.Root().SilenceUsage:
			return UsageError(err)
		case len(args) == 0:
			return helpInstead(cmd)
		case errors.Is(err, ErrUsage):
			return err
		}
		return usageError{explained{err: err, usage: cmd.UseLine(), helpFor: cmd.CommandPath()}}
	}
}

// helpInstead prints cmd's help to stderr and returns a refusal marked both
// [ErrUsage] and [ErrReported], so the caller exits 2 and prints nothing more.
// Stdout stays empty, because a caller reading it is owed data or nothing.
func helpInstead(cmd *cobra.Command) error {
	out := cmd.OutOrStdout()
	cmd.SetOut(cmd.ErrOrStderr())
	defer cmd.SetOut(out)
	if err := cmd.Help(); err != nil {
		return UsageError(err)
	}
	return usageError{fmt.Errorf("%s was given none of its arguments, so its help is printed: %w", cmd.CommandPath(), ErrReported)}
}

// explainCommandError adds the help pointer to a command line naming nothing
// cobra can run, and the full path of any command deeper in the tree named by
// the word cobra refused. rest is what cobra's Find left once it had matched
// every subcommand it could.
//
// Cobra prints this pointer itself, and only when the resolved command has not
// silenced its own error output — so whether a tool shows it is decided by a
// field its author set for an unrelated reason, which is why two CLIs sharing
// this bootstrap answer the same mistake differently. Putting it in the error
// is what makes every tool show it exactly once: silenced, and it travels with
// the error to whoever prints that; not silenced, and cobra has already
// printed it.
//
// Cobra's own block names the near siblings and closes the message, so the
// deeper commands continue that block where cobra offered one. Whether it did
// is read from SuggestionsFor, the function cobra builds the block from, never
// from the message.
func explainCommandError(cmd *cobra.Command, rest []string, err error) error {
	if err == nil || cmd == nil || !cmd.SilenceErrors {
		return err
	}
	word := firstWord(cmd, rest)
	paths := exactAlternatives(cmd, word)
	return explained{
		err:       err,
		offered:   paths,
		continued: len(paths) > 0 && len(cmd.SuggestionsFor(word)) > 0,
		helpFor:   cmd.CommandPath(),
	}
}

// UnknownCommand is the error for a word that names none of cmd's subcommands:
// the word, the subcommands near it, the full path of any command deeper under
// cmd that it names exactly, cmd's --version flag where the word is "version",
// and the command that lists every one, marked [ErrUsage].
//
// Cobra's unknown-command suggestion comes only from its root validator, which
// runs where the root declares no Args. A command marked with [AsNamespace]
// gets this refusal from [Execute]. A namespace with a run function of its own
// has to say the word is unknown itself, and this is that sentence with the
// alternatives and the pointer in it, worded the way cobra words both.
//
//	RunE: func(cmd *cobra.Command, args []string) error {
//		if len(args) == 0 {
//			return printSummary(cmd)
//		}
//		return goclikit.UnknownCommand(cmd, args[0], args[1:]...)
//	},
//
// The alternatives are in the error rather than added by [Execute] afterwards,
// because only the namespace knows the word was refused for naming nothing.
// Read off the error's presence instead, a flag mistake or an argument-count
// failure on the same line would be answered as a command it never was.
//
// after is what the line held past word, and may be left off. Where its first
// word names a subcommand of cmd that holds a command named word, the two were
// typed in the other order, as `tool list issues` for `tool issues list`. That
// one command is then offered alone, because every other command named word is
// a guess beside it.
func UnknownCommand(cmd *cobra.Command, word string, after ...string) error {
	offered := swappedCommand(cmd, word, after)
	if offered == nil {
		offered = append(commandSuggestions(cmd, word), exactAlternatives(cmd, word)...)
	}
	return usageError{explained{
		err:     unknownWord{word: word, path: cmd.CommandPath()},
		offered: offered,
		helpFor: cmd.CommandPath(),
	}}
}

// swappedCommand is the path of the command that word and the first word of
// after name in the other order, or nil where they name none or suggestions
// are off.
func swappedCommand(cmd *cobra.Command, word string, after []string) []string {
	if _, on := suggestionDistance(cmd); !on || len(after) == 0 {
		return nil
	}
	group := availableSubcommand(cmd, after[0])
	if group == nil {
		return nil
	}
	if verb := availableSubcommand(group, word); verb != nil {
		return []string{verb.CommandPath()}
	}
	return nil
}

// availableSubcommand is the subcommand of cmd whose name or alias is word,
// or nil where none is, or where the one there is hidden or deprecated.
func availableSubcommand(cmd *cobra.Command, word string) *cobra.Command {
	for _, sub := range cmd.Commands() {
		if sub.IsAvailableCommand() && (sub.Name() == word || sub.HasAlias(word)) {
			return sub
		}
	}
	return nil
}

// exactAlternatives is every line offered for a word that names exactly
// something other than one of cmd's subcommands: a command deeper in the tree,
// then cmd's --version flag. Both a refused command line and [UnknownCommand]
// offer these, so an alternative added here reaches both.
func exactAlternatives(cmd *cobra.Command, word string) []string {
	return append(commandsNamed(cmd, word), versionFlagNamed(cmd, word)...)
}

// commandsNamed is the full path of every command below cmd's own subcommands
// whose name or alias is word, or nil where suggestions are off.
//
// The edit-distance rule compares a word with cmd's subcommands only, so a
// real command one level further down is never offered. This lookup is
// separate from that rule rather than a wider reach of it: an exact name has no
// false positives, and a distance read across the whole tree would have many.
//
// cmd's own subcommands are skipped, because a word naming one is never
// refused. A hidden or deprecated command is skipped with everything under it,
// as cobra leaves it out of help.
func commandsNamed(cmd *cobra.Command, word string) []string {
	if _, on := suggestionDistance(cmd); !on || word == "" {
		return nil
	}
	var paths []string
	var walk func(parent *cobra.Command)
	walk = func(parent *cobra.Command) {
		for _, sub := range parent.Commands() {
			if !sub.IsAvailableCommand() {
				continue
			}
			if parent != cmd && (sub.Name() == word || sub.HasAlias(word)) {
				paths = append(paths, sub.CommandPath())
			}
			walk(sub)
		}
	}
	walk(cmd)
	return paths
}

// versionFlagNamed is cmd's --version flag, as the line that runs it, where
// word is "version" and cmd has a Version set. It is nil otherwise, or where
// suggestions are off.
//
// Cobra gives a command with a Version a --version flag and no version
// subcommand. A word is compared with subcommands only, so `tool version` is
// refused with nothing offered while `tool --version` works.
func versionFlagNamed(cmd *cobra.Command, word string) []string {
	if _, on := suggestionDistance(cmd); !on || cmd.Version == "" || !strings.EqualFold(word, "version") {
		return nil
	}
	return []string{cmd.CommandPath() + " --version"}
}

// commandSuggestions names the subcommands of cmd near typed, and any whose
// SuggestFor lists it, which is cobra's rule for commands.
//
// Not [cobra.Command.SuggestionsFor], which reads the distance off cmd itself.
// A consumer sets it on the root, where cobra reads it, so on a namespace it is
// zero and would offer only prefixes.
func commandSuggestions(cmd *cobra.Command, typed string) []string {
	distance, on := suggestionDistance(cmd)
	if !on {
		return nil
	}
	var names []string
	for _, sub := range cmd.Commands() {
		if !sub.IsAvailableCommand() {
			continue
		}
		named := slices.ContainsFunc(sub.SuggestFor, func(word string) bool { return strings.EqualFold(word, typed) })
		if near(typed, sub.Name(), distance) || named {
			names = append(names, sub.Name())
		}
	}
	return names
}

// suggestionDistance is how many edits a typed word may sit from a name and
// still be offered, and false where suggestions are off.
//
// Read up the ancestry, because cobra reads both fields on the root and a
// consumer sets them there. Suggestions are off when any command from cmd to
// the root turns them off, and the distance is the nearest one set, or cobra's
// default of two.
func suggestionDistance(cmd *cobra.Command) (int, bool) {
	distance := 0
	for current := cmd; current != nil; current = current.Parent() {
		if current.DisableSuggestions {
			return 0, false
		}
		if distance == 0 && current.SuggestionsMinimumDistance > 0 {
			distance = current.SuggestionsMinimumDistance
		}
	}
	if distance == 0 {
		distance = 2
	}
	return distance, true
}

// near reports whether typed is close enough to name to offer it: a prefix of
// it, or within distance edits and similar enough. It is the one rule both
// halves of a mistyped command line are answered by here.
//
// Similar enough is a ratio of at least 0.6, where the ratio is twice the
// letters the two share in order over their combined length. That is the
// cutoff Click and argparse apply to difflib's ratio, which counts shared
// letters the same way for words this short.
//
// The edits alone would offer `--api` for `--all` (ratio 0.33) and `--json` for
// `--job` (0.57): two edits turn a three-letter word into either. `--lmt` is
// two insertions from `--limit` and keeps all three letters (0.75), so it is
// still offered.
func near(typed, name string, distance int) bool {
	if strings.HasPrefix(strings.ToLower(name), strings.ToLower(typed)) {
		return true
	}
	if editDistance(typed, name) > distance {
		return false
	}
	// 2*kept/total >= 0.6, kept in integers.
	total := len([]rune(typed)) + len([]rune(name))
	return 20*lettersKept(typed, name) >= 6*total
}

// lettersKept is how many letters of typed appear in name in the same order,
// case-insensitively: the length of their longest common subsequence.
func lettersKept(typed, name string) int {
	first := []rune(strings.ToLower(typed))
	second := []rune(strings.ToLower(name))

	previous := make([]int, len(second)+1)
	current := make([]int, len(second)+1)
	for i := 1; i <= len(first); i++ {
		for j := 1; j <= len(second); j++ {
			if first[i-1] == second[j-1] {
				current[j] = previous[j-1] + 1
			} else {
				current[j] = max(previous[j], current[j-1])
			}
		}
		previous, current = current, previous
	}

	return previous[len(second)]
}

// flagSuggestions names the flags on cmd close enough to what was typed to be
// worth offering.
//
// The rule is cobra's own for commands, applied to flags, so a tool answers a
// mistyped command and a mistyped flag on one command line by one standard. It
// honors the DisableSuggestions and SuggestionsMinimumDistance a consumer set,
// wherever in the ancestry it set them.
//
// Near matches rather than the whole flag set, which is also what Click does.
// A command with a wide flag surface would otherwise answer a typo with a wall,
// and the pointer above already names the command that prints all of them.
func flagSuggestions(cmd *cobra.Command, err error) []string {
	distance, on := suggestionDistance(cmd)
	if !on {
		return nil
	}

	var missing *pflag.NotExistError
	if !errors.As(err, &missing) {
		return nil
	}

	// A shorthand is one character, and nearly every long flag sits within two
	// edits of one character, so suggesting from it would name the flag set.
	if missing.GetSpecifiedShortnames() != "" {
		return nil
	}

	typed := missing.GetSpecifiedName()
	if typed == "" {
		return nil
	}

	var names []string
	cmd.Flags().VisitAll(func(flag *pflag.Flag) {
		if flag.Hidden || flag.Deprecated != "" {
			return
		}
		if near(typed, flag.Name, distance) {
			names = append(names, "--"+flag.Name)
		}
	})
	return names
}

// editDistance is the case-insensitive Levenshtein distance between a and b.
//
// Hand-rolled because cobra keeps its own copy unexported and pflag has none.
// Two rows rather than the full matrix: the flag set is walked once per
// failure, and only the previous row is ever read.
func editDistance(a, b string) int {
	first := []rune(strings.ToLower(a))
	second := []rune(strings.ToLower(b))

	previous := make([]int, len(second)+1)
	current := make([]int, len(second)+1)
	for j := range previous {
		previous[j] = j
	}

	for i := 1; i <= len(first); i++ {
		current[0] = i
		for j := 1; j <= len(second); j++ {
			substitution := previous[j-1]
			if first[i-1] != second[j-1] {
				substitution++
			}
			current[j] = min(substitution, min(previous[j]+1, current[j-1]+1))
		}
		previous, current = current, previous
	}

	return previous[len(second)]
}
