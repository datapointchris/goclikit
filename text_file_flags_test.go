package goclikit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/datapointchris/goselfupdate/autoupdate"
)

// textRoot is a tool whose add command requires --body, so a twin that set it
// only once the run started would be refused before it.
func textRoot(body *string) *cobra.Command {
	root := &cobra.Command{Use: "demo", SilenceErrors: true, SilenceUsage: true}
	add := &cobra.Command{Use: "add", RunE: func(*cobra.Command, []string) error { return nil }}
	add.Flags().StringVar(body, "body", "", "The text")
	_ = add.MarkFlagRequired("body")
	root.AddCommand(add)
	return root
}

func executeWithTextFiles(t *testing.T, root *cobra.Command) error {
	t.Helper()
	return Execute(context.Background(), root, autoupdate.Config{Suppress: true}, WithTextFileFlags("body"))
}

func writeText(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A twin sets its flag as typing the text would, and before the required-flag
// check: the file's text, or stdin's under -, with trailing line breaks
// dropped, and a blank file as the empty value.
func TestATwinSetsItsFlagAsTypingTheTextWould(t *testing.T) {
	for _, c := range []struct {
		name, file, stdin, want string
	}{
		{"a file", writeText(t, "| a | b |\n|---|---|\n\n"), "", "| a | b |\n|---|---|"},
		{"stdin", "-", "it's \"quoted\" $HOME\n", "it's \"quoted\" $HOME"},
		{"a blank file", writeText(t, "\n"), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var body string
			root := textRoot(&body)
			root.SetIn(strings.NewReader(c.stdin))
			withArgs(t, "add", "--body-file", c.file)
			if err := executeWithTextFiles(t, root); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if body != c.want {
				t.Errorf("--body = %q, want %q", body, c.want)
			}
		})
	}
}

// A flag and its twin together are refused in either order, because the later
// one would otherwise replace the other without a word.
func TestAFlagAndItsTwinTogetherAreAUsageError(t *testing.T) {
	file := writeText(t, "from the file\n")
	for _, args := range [][]string{
		{"add", "--body", "typed", "--body-file", file},
		{"add", "--body-file", file, "--body", "typed"},
		{"add", "--body-file", filepath.Join(t.TempDir(), "missing.md")},
	} {
		var body string
		withArgs(t, args...)
		err := executeWithTextFiles(t, textRoot(&body))
		if !errors.Is(err, ErrUsage) {
			t.Errorf("%v = %v, want a usage error", args, err)
		}
	}
}

// A command that declares the twin itself keeps it, because a second
// definition of one flag name panics.
func TestACommandsOwnTwinIsKept(t *testing.T) {
	var body, own string
	root := textRoot(&body)
	add, _, _ := root.Find([]string{"add"})
	add.Flags().StringVar(&own, "body-file", "", "Its own")
	withArgs(t, "add", "--body", "typed", "--body-file", "kept.md")
	if err := executeWithTextFiles(t, root); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if body != "typed" || own != "kept.md" {
		t.Errorf("--body = %q, its own --body-file = %q; want both as typed", body, own)
	}
}

// A TAB press reads no file, because stdin under - would hold the shell's
// completion waiting on input.
func TestATabPressReadsNoFile(t *testing.T) {
	var body string
	root := textRoot(&body)
	root.SetIn(readFails{t})
	root.SetOut(&strings.Builder{})
	root.SetErr(&strings.Builder{})
	withArgs(t, cobra.ShellCompRequestCmd, "add", "--body-file", "-", "")
	_ = executeWithTextFiles(t, root)
}

type readFails struct{ t *testing.T }

func (r readFails) Read([]byte) (int, error) {
	r.t.Error("a completion request read stdin")
	return 0, errors.New("read")
}
