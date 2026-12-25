package timewindow

import (
	"strings"
	"testing"
	"time"
)

func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseReadsEachFormOnEachFlag(t *testing.T) {
	loc := newYork(t)
	now := time.Date(2026, 10, 15, 9, 0, 0, 0, loc)
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, loc)
	}
	cases := []struct {
		since, until string
		want         Window
	}{
		{"30m", "", Window{Since: at(10, 15, 8, 30)}},
		{"12h", "90s", Window{Since: at(10, 14, 21, 0), Until: now.Add(-90 * time.Second)}},
		{"2w", "7d", Window{Since: at(10, 1, 9, 0), Until: at(10, 8, 9, 0)}},
		// A day on --until is the next day's first instant, so the day is inside.
		{"2026-10-01", "2026-10-07", Window{Since: at(10, 1, 0, 0), Until: at(10, 8, 0, 0)}},
		{"", "2026-10-01T14:00:00-04:00", Window{Until: at(10, 1, 14, 0)}},
		{"", "", Window{}},
	}
	for _, c := range cases {
		got, err := Parse(c.since, c.until, now)
		if err != nil {
			t.Errorf("Parse(%q, %q): %v", c.since, c.until, err)
			continue
		}
		if !got.Since.Equal(c.want.Since) || !got.Until.Equal(c.want.Until) {
			t.Errorf("Parse(%q, %q) = %v to %v, want %v to %v", c.since, c.until, got.Since, got.Until, c.want.Since, c.want.Until)
		}
	}
}

// The clocks went back on 2026-11-01 in New York, so the day before 09:00 is
// 25 hours earlier. Subtracting 24 hours would name 10:00.
func TestADaySpanKeepsTheClockAcrossAChangeOfOffset(t *testing.T) {
	loc := newYork(t)
	now := time.Date(2026, 11, 1, 9, 0, 0, 0, loc)
	got, err := Parse("1d", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 10, 31, 9, 0, 0, 0, loc); !got.Since.Equal(want) {
		t.Errorf("--since 1d = %v, want %v", got.Since, want)
	}
}

func TestParseRefusesWhatNamesNoWindow(t *testing.T) {
	now := time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC)
	cases := []struct{ since, until, want string }{
		{"99999999999999999w", "", "longer than a span can count"},
		{"6mo", "", "no fixed length"},
		{"3x", "", `"x" is not a unit`},
		{"", "yesterday", `--until "yesterday": want a span`},
		{"1d", "2d", "does not start before"},
		{"2026-10-07", "2026-10-06", "does not start before"},
	}
	for _, c := range cases {
		_, err := Parse(c.since, c.until, now)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%q, %q) error = %v, want one holding %q", c.since, c.until, err, c.want)
		}
	}
}

func TestASpanBoundResolvesAgainAtEachNow(t *testing.T) {
	b, err := ParseBound("2h", time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC)
	later := first.Add(time.Hour)
	if got := b.Start(later).Sub(b.Start(first)); got != time.Hour {
		t.Errorf("the window moved %v between reads an hour apart", got)
	}
	if b.String() != "2h" || b.IsOpen() || !(Bound{}).IsOpen() {
		t.Errorf("String %q, IsOpen %v, zero IsOpen %v", b.String(), b.IsOpen(), (Bound{}).IsOpen())
	}
}
