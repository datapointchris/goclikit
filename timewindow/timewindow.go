// Package timewindow reads a command's --since and --until into two instants.
//
// Each flag takes a span back from now (30m, 12h, 7d, 2w), a day
// (2026-10-01) or an RFC 3339 instant. A CLI that resolves both flags here
// reads one spelling as one instant, the same as every other CLI that does.
//
// The package imports only the standard library and nothing from goclikit,
// so a command file calls it without importing the root package. Its errors
// are plain. A CLI wanting exit code 2 for one wraps it in
// goclikit.UsageError where it reads its flags.
package timewindow

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

// Forms names what --since and --until each take, for a flag's help text.
const Forms = "a span back from now (30m, 12h, 7d, 2w), a day (2026-10-01) or an RFC 3339 instant"

var span = regexp.MustCompile(`^(\d+)([A-Za-z]+)$`)

var units = map[string]time.Duration{
	"s": time.Second,
	"m": time.Minute,
	"h": time.Hour,
	"d": 24 * time.Hour,
	"w": 7 * 24 * time.Hour,
}

// noFixedLength holds the month and year units, which name no fixed
// stretch: the same span would cover a different number of days each month.
var noFixedLength = map[string]bool{"mo": true, "M": true, "y": true, "Y": true}

type form int

const (
	open form = iota
	spanBack
	wholeDay
	instant
)

// Bound is one flag's value, read and not yet resolved. A span resolves
// against the now each call passes, so a program that stays open holds a
// Bound and its window follows the clock. The zero Bound is an open end.
type Bound struct {
	text string
	form form
	// days holds a span written in d or w, and clock a span written in s, m
	// or h. Only one is set. Days step the calendar, so 1d at 09:00 is 09:00
	// the day before across a change of offset too.
	days  int
	clock time.Duration
	// at is a day's first instant, or the instant itself.
	at time.Time
}

// ParseBound reads one flag's text. A day is read in loc.
func ParseBound(text string, loc *time.Location) (Bound, error) {
	if m := span.FindStringSubmatch(text); m != nil {
		unit, ok := units[m[2]]
		if noFixedLength[m[2]] {
			return Bound{}, errors.New("a month or a year has no fixed length; write weeks (26w) or a day")
		}
		if !ok {
			return Bound{}, fmt.Errorf("%q is not a unit; a span takes s, m (minutes), h, d or w", m[2])
		}
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || n > math.MaxInt64/int64(unit) {
			return Bound{}, errors.New("longer than a span can count; write a day instead")
		}
		if day := 24 * time.Hour; unit%day == 0 {
			return Bound{text: text, form: spanBack, days: int(n) * int(unit/day)}, nil
		}
		return Bound{text: text, form: spanBack, clock: time.Duration(n) * unit}, nil
	}
	if day, err := time.ParseInLocation(time.DateOnly, text, loc); err == nil {
		return Bound{text: text, form: wholeDay, at: day}, nil
	}
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return Bound{text: text, form: instant, at: at}, nil
	}
	return Bound{}, errors.New("want " + Forms)
}

// Start is the bound as --since: the first instant inside the window for a
// read at now. A day starts at its first instant. An open end is the zero
// time.
func (b Bound) Start(now time.Time) time.Time {
	if b.form == spanBack {
		return now.AddDate(0, 0, -b.days).Add(-b.clock)
	}
	return b.at
}

// End is the bound as --until: the first instant past the window for a read
// at now. A day ends at the next day's first instant, so the whole day is
// inside. That instant is built in the day's zone, never reached by adding
// hours, so a day a clock shifts on keeps its length.
func (b Bound) End(now time.Time) time.Time {
	if b.form == wholeDay {
		return time.Date(b.at.Year(), b.at.Month(), b.at.Day()+1, 0, 0, 0, 0, b.at.Location())
	}
	return b.Start(now)
}

// IsOpen reports whether the bound leaves its end of the window open.
func (b Bound) IsOpen() bool { return b.form == open }

// String returns the flag text that ParseBound read.
func (b Bound) String() string { return b.text }

// Window is the stretch of time a read keeps.
type Window struct {
	// Since is the first instant inside the window. The zero time is the
	// earliest row.
	Since time.Time
	// Until is the first instant past the window. The zero time is no bound.
	Until time.Time
}

// Contains reports whether t falls inside the window.
func (w Window) Contains(t time.Time) bool {
	return (w.Since.IsZero() || !t.Before(w.Since)) && (w.Until.IsZero() || t.Before(w.Until))
}

// Parse resolves the text of --since and --until against now. An empty text
// leaves its end open. A day is read in now's zone, so a CLI that declares a
// zone passes now in it.
func Parse(since, until string, now time.Time) (Window, error) {
	var w Window
	if since != "" {
		b, err := ParseBound(since, now.Location())
		if err != nil {
			return Window{}, fmt.Errorf("--since %q: %w", since, err)
		}
		w.Since = b.Start(now)
	}
	if until != "" {
		b, err := ParseBound(until, now.Location())
		if err != nil {
			return Window{}, fmt.Errorf("--until %q: %w", until, err)
		}
		w.Until = b.End(now)
	}
	if !w.Since.IsZero() && !w.Until.IsZero() && !w.Since.Before(w.Until) {
		return Window{}, fmt.Errorf("--since %s does not start before --until %s, so nothing is between them", since, until)
	}
	return w, nil
}
