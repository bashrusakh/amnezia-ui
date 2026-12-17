package web

import (
	"testing"
	"time"
)

// TestClockHelpersNameZone pins the no-JS clock rendering: the server zone is
// named, the date is the server-local date (day rollover), and a zero time is
// the explicit no-data dash. The browser-zone rewrite is clock.js's job
// (tests/clock.test.cjs).
func TestClockHelpersNameZone(t *testing.T) {
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	ts := time.Date(2026, 12, 16, 23, 30, 0, 0, time.UTC)

	time.Local = time.UTC
	cases := []struct{ name, got, want string }{
		{"time", clockTime(ts), "23:30:00 (UTC)"},
		{"hm", clockHM(ts), "23:30 (UTC)"},
		{"stamp", clockStamp(ts), "16.12 23:30 (UTC)"},
		{"short", clockShort(ts), "16.12 23:30"},
		{"zone", serverZone(), "UTC"},
		{"zero", clockTime(time.Time{}), "—"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}

	// Day rollover: in JST the same instant is already the next date.
	time.Local = time.FixedZone("JST", 9*60*60)
	if got, want := clockStamp(ts), "17.12 08:30 (JST)"; got != want {
		t.Errorf("JST stamp = %q, want %q", got, want)
	}
	if got, want := serverZone(), "JST"; got != want {
		t.Errorf("JST zone = %q, want %q", got, want)
	}
}
