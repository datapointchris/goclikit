package goclikit

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// textFileSuffix names a text flag's twin: --description reads from
// --description-file.
const textFileSuffix = "-file"

// WithTextFileFlags tells [Execute] to give each local string flag with one of
// names a --<name>-file twin, on every command in the tree.
//
//	goclikit.Execute(ctx, root, config, goclikit.WithTextFileFlags("description", "notes"))
//
// Long text quoted on the command line breaks on the first apostrophe, and
// "$(cat notes.md)" is the form a sandbox or command guard is likeliest to
// refuse. The twin reads the text from a file, or from stdin as -, so neither
// is needed. Sessions guess the twin's name from one tool to the next, which
// is why every tool should spell it the same way.
//
// The twin reads its file while the flags parse, so a run, a required-flag
// check and a flag group all see the named flag as set. Trailing line breaks
// are dropped, as "$(cat file)" drops them, so a blank file sets the empty
// value. A flag and its twin passed together are refused as a usage error, in
// either order. A command that declares the twin itself keeps its own, and a
// TAB-completion request reads no file.
func WithTextFileFlags(names ...string) Option {
	return func(s *settings) { s.textFileFlags = append(s.textFileFlags, names...) }
}

// giveTextFileFlags gives cmd and every command under it a twin for each flag
// named, where the command declares that flag as a local string.
func giveTextFileFlags(cmd *cobra.Command, names []string, completing bool) {
	for _, name := range names {
		text := cmd.LocalNonPersistentFlags().Lookup(name)
		if text == nil || text.Value.Type() != "string" || cmd.Flags().Lookup(name+textFileSuffix) != nil {
			continue
		}
		twin := &textFile{cmd: cmd, name: name, completing: completing}
		cmd.Flags().Var(twin, name+textFileSuffix, fmt.Sprintf("File holding --%s, or - for stdin", name))
		text.Value = textGuardedByTwin{Value: text.Value, twin: twin}
	}
	for _, child := range cmd.Commands() {
		giveTextFileFlags(child, names, completing)
	}
}

// textFile is a twin's value. Setting it reads the file and sets the text flag
// through the flag set, so the text flag is marked as given.
type textFile struct {
	cmd        *cobra.Command
	name       string
	path       string
	completing bool
	given      bool
	setting    bool
}

func (f *textFile) String() string { return f.path }

// Type is what help shows as the twin's value.
func (f *textFile) Type() string { return "file" }

func (f *textFile) Set(path string) error {
	flags := f.cmd.Flags()
	if flags.Changed(f.name) && !f.given {
		return bothGiven(f.name)
	}
	f.path, f.given = path, true
	if f.completing {
		return nil
	}
	text, err := readText(f.cmd, path)
	if err != nil {
		return err
	}
	f.setting = true
	defer func() { f.setting = false }()
	return flags.Set(f.name, strings.TrimRight(text, "\r\n"))
}

// textGuardedByTwin refuses the text flag once its twin has set it, so the
// flag typed after its twin cannot silently replace the file's text.
type textGuardedByTwin struct {
	pflag.Value
	twin *textFile
}

func (v textGuardedByTwin) Set(s string) error {
	if v.twin.given && !v.twin.setting {
		return bothGiven(v.twin.name)
	}
	return v.Value.Set(s)
}

func bothGiven(name string) error {
	return fmt.Errorf("pass --%s or --%s%s, not both", name, name, textFileSuffix)
}

// readText reads path, or the command's stdin for -.
func readText(cmd *cobra.Command, path string) (string, error) {
	if path == "" {
		return "", errors.New("name a file, or - for stdin")
	}
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(cmd.InOrStdin())
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
