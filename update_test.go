package goclikit_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/datapointchris/goclikit"
	"github.com/datapointchris/goselfupdate"
)

// stubSource serves a fixed release without any network involved.
type stubSource struct {
	tag       string
	changelog []string
	err       error
}

func (s stubSource) LatestRelease(context.Context) (goselfupdate.Release, error) {
	if s.err != nil {
		return goselfupdate.Release{}, s.err
	}
	return goselfupdate.Release{Tag: s.tag}, nil
}

func (s stubSource) Download(context.Context, goselfupdate.Asset) ([]byte, error) {
	return nil, errors.New("not used by --check")
}

func (s stubSource) Changelog(context.Context, string, string) ([]string, error) {
	return s.changelog, nil
}

func config(source goselfupdate.Source, version string) goselfupdate.Config {
	return goselfupdate.Config{Binary: "tool", Version: version, Source: source}
}

// run drives the command with --check. The install path resolves the running
// executable, which under test is the test binary, so it is exercised through
// the library's UpdateTo instead.
func run(t *testing.T, cfg goselfupdate.Config, options ...goclikit.Options) (string, error) {
	t.Helper()

	var out bytes.Buffer
	cmd := goclikit.UpdateCommand(cfg, options...)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--check"})

	err := cmd.Execute()
	return out.String(), err
}

// The tag and the second subject each carry a terminal control sequence, which
// the source returns as it received it. A semantic version's build metadata is
// not validated, so a tag can hold one too.
func TestReportsAvailableUpdateWithChangelog(t *testing.T) {
	source := stubSource{
		tag:       "v2.0.0+\x1b]0;title\abuild",
		changelog: []string{"feat: add a thing", "fix: \x1b[2Jrepair \x1b]52;c;ZWNobw==\aanother"},
	}

	out, err := run(t, config(source, "v1.0.0"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	for _, want := range []string{
		"✓ tool update available: v1.0.0 → v2.0.0+build\n",
		"Changes:",
		"• feat: add a thing",
		"• fix: repair another",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestReportsUpToDate(t *testing.T) {
	out, err := run(t, config(stubSource{tag: "v1.0.0"}, "v1.0.0"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "✓ tool already at latest: v1.0.0") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if strings.Contains(out, "Changes:") {
		t.Errorf("printed a changelog with no update:\n%s", out)
	}
}

func TestSkipChangelogOption(t *testing.T) {
	source := stubSource{tag: "v2.0.0", changelog: []string{"feat: add a thing"}}

	out, err := run(t, config(source, "v1.0.0"), goclikit.Options{SkipChangelog: true})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "Changes:") {
		t.Errorf("changelog printed despite SkipChangelog:\n%s", out)
	}
	if !strings.Contains(out, "update available") {
		t.Errorf("update not reported:\n%s", out)
	}
}

// A failure is written once, in the ✗ format naming its cause, and wrapped so
// a caller's own error printing can suppress the duplicate while errors.Is
// still reaches the source's error. The cause can quote a server's reply, so it
// prints without the control sequence it carries.
func TestFailureIsReportedOnceAndWrapped(t *testing.T) {
	sentinel := errors.New("network \x1b[2Jdown")

	out, err := run(t, config(stubSource{err: sentinel}, "v1.0.0"))
	if !errors.Is(err, goclikit.ErrReported) {
		t.Errorf("error is not wrapped with ErrReported: %v", err)
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("the source error was lost: %v", err)
	}

	if count := strings.Count(out, "✗"); count != 1 {
		t.Errorf("failure reported %d times:\n%s", count, out)
	}
	if !strings.Contains(out, "✗ tool update failed: network down") {
		t.Errorf("output does not report the failure with its cause:\n%s", out)
	}
}

// `update` is the one self-update verb, so the command carries no aliases at
// all -- `upgrade` in particular must not resolve.
func TestDefaultNameAndNoAliases(t *testing.T) {
	cmd := goclikit.UpdateCommand(config(stubSource{tag: "v1.0.0"}, "v1.0.0"))

	if cmd.Use != "update" {
		t.Errorf("Use = %q, want update", cmd.Use)
	}
	if len(cmd.Aliases) != 0 {
		t.Errorf("Aliases = %v, want none", cmd.Aliases)
	}
}

func TestOptionsOverrideName(t *testing.T) {
	cmd := goclikit.UpdateCommand(
		config(stubSource{tag: "v1.0.0"}, "v1.0.0"),
		goclikit.Options{Use: "self-update"},
	)

	if cmd.Use != "self-update" {
		t.Errorf("Use = %q", cmd.Use)
	}
	if len(cmd.Aliases) != 0 {
		t.Errorf("Aliases = %v, want none", cmd.Aliases)
	}
}

// Cobra must not print the error itself, or every failure appears twice.
func TestErrorsAreSilencedOnTheCommand(t *testing.T) {
	cmd := goclikit.UpdateCommand(config(stubSource{tag: "v1.0.0"}, "v1.0.0"))
	if !cmd.SilenceErrors {
		t.Error("SilenceErrors is not set")
	}
	if !cmd.SilenceUsage {
		t.Error("SilenceUsage is not set")
	}
}
