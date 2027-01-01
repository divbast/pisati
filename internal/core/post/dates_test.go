// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post_test

import (
	"errors"
	"testing"
	"time"
	_ "time/tzdata" // the zones these tests read, whatever the host has

	"github.com/pisati-platform/pisati/internal/core/post"
)

// zone loads the zone named name, or fails t.
func zone(t testing.TB, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestWriterDate(t *testing.T) {
	if at, ok := (post.WriterDate{}).Time(); ok || !at.IsZero() {
		t.Fatalf("the zero WriterDate has the time %v", at)
	}
	if _, ok := post.NewWriterDate(time.Time{}).Time(); ok {
		t.Fatal("NewWriterDate of the zero time has a time")
	}
	when := time.Date(2026, 12, 24, 18, 30, 0, 0, time.UTC)
	if at, ok := post.NewWriterDate(when).Time(); !ok || !at.Equal(when) {
		t.Fatalf("NewWriterDate(%v).Time() = %v, %t", when, at, ok)
	}
	if at, ok := (post.FirstPublic{}).Time(); ok || !at.IsZero() {
		t.Fatalf("the zero FirstPublic has the time %v", at)
	}
	if at, ok := post.NewFirstPublic(when).Time(); !ok || !at.Equal(when) {
		t.Fatalf("NewFirstPublic(%v).Time() = %v, %t", when, at, ok)
	}
}

func TestParseWallTime(t *testing.T) {
	for _, in := range []string{"2026-12-24T18:30", "2026-12-24T18:30:15", "2028-02-29T00:00", "2026-12-24T18:30:00"} {
		w, err := post.ParseWallTime(in)
		if err != nil || w.String() != in {
			t.Errorf("ParseWallTime(%q) = %q, %v; want it back as it was", in, w.String(), err)
		}
	}
	for _, in := range []string{
		"2026-13-01T00:00", "2026-12-24", "18:30", "", "2026-12-24T18:30Z",
		"2026-12-24 18:30", "2026-12-24T8:30", "2026-12-24T18:30:5", "2026-02-30T00:00",
		"2026-12-24T24:00", "2026-12-24T18:30:15.5", "2026-12-24T18:30+01:00", " 2026-12-24T18:30",
	} {
		if w, err := post.ParseWallTime(in); !errors.Is(err, post.ErrTimeForm) || w != (post.WallTime{}) {
			t.Errorf("ParseWallTime(%q) = %q, %v; want ErrTimeForm", in, w.String(), err)
		}
	}
	if at, err := (post.WallTime{}).In(time.UTC); !errors.Is(err, post.ErrTimeForm) || !at.IsZero() {
		t.Errorf("the zero WallTime in UTC = %v, %v; want ErrTimeForm", at, err)
	}
}

func TestWallTimeIn(t *testing.T) {
	for _, tc := range []struct {
		name, zone, in string
		// want is the instant, in UTC; the zero time when err is set.
		want time.Time
		err  error
	}{
		{"UTC", "UTC", "2026-12-24T18:30", time.Date(2026, 12, 24, 18, 30, 0, 0, time.UTC), nil},
		{"UTC, with seconds", "UTC", "2026-12-24T18:30:15", time.Date(2026, 12, 24, 18, 30, 15, 0, time.UTC), nil},
		{"no zone is UTC", "", "2026-12-24T18:30", time.Date(2026, 12, 24, 18, 30, 0, 0, time.UTC), nil},
		{"Sydney: skipped", "Australia/Sydney", "2026-10-04T02:30", time.Time{}, post.ErrTimeSkipped},
		{"Sydney: skipped, first minute", "Australia/Sydney", "2026-10-04T02:00", time.Time{}, post.ErrTimeSkipped},
		{"Sydney: before the skip", "Australia/Sydney", "2026-10-04T01:59", time.Date(2026, 10, 3, 15, 59, 0, 0, time.UTC), nil},
		{"Sydney: after the skip", "Australia/Sydney", "2026-10-04T03:00", time.Date(2026, 10, 3, 16, 0, 0, 0, time.UTC), nil},
		{"Sydney: repeated, the earlier (UTC+11)", "Australia/Sydney", "2026-04-05T02:30", time.Date(2026, 4, 4, 15, 30, 0, 0, time.UTC), nil},
		{"Sydney: repeated, first minute", "Australia/Sydney", "2026-04-05T02:00", time.Date(2026, 4, 4, 15, 0, 0, 0, time.UTC), nil},
		{"Sydney: after the repeat", "Australia/Sydney", "2026-04-05T03:00", time.Date(2026, 4, 4, 17, 0, 0, 0, time.UTC), nil},
		{"Lord Howe: skipped (30 minutes)", "Australia/Lord_Howe", "2026-10-04T02:15", time.Time{}, post.ErrTimeSkipped},
		{"Lord Howe: after the skip", "Australia/Lord_Howe", "2026-10-04T02:30", time.Date(2026, 10, 3, 15, 30, 0, 0, time.UTC), nil},
		{"Lord Howe: repeated, the earlier (UTC+11)", "Australia/Lord_Howe", "2026-04-05T01:45", time.Date(2026, 4, 4, 14, 45, 0, 0, time.UTC), nil},
		{"Lord Howe: after the repeat", "Australia/Lord_Howe", "2026-04-05T02:00", time.Date(2026, 4, 4, 15, 30, 0, 0, time.UTC), nil},
		{"Zagreb: skipped", "Europe/Zagreb", "2026-03-29T02:30", time.Time{}, post.ErrTimeSkipped},
		{"Zagreb: repeated, the earlier (UTC+2)", "Europe/Zagreb", "2026-10-25T02:30", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := post.ParseWallTime(tc.in)
			if err != nil {
				t.Fatalf("ParseWallTime(%q): %v", tc.in, err)
			}
			var loc *time.Location
			if tc.zone != "" {
				loc = zone(t, tc.zone)
			}
			got, err := w.In(loc)
			if !errors.Is(err, tc.err) || !got.Equal(tc.want) {
				t.Fatalf("%q in %s = %v, %v; want %v, %v", tc.in, tc.zone, got.UTC(), err, tc.want, tc.err)
			}
		})
	}
}

func TestEveryMinuteExistsInUTC(t *testing.T) {
	const layout = "2006-01-02T15:04"
	start := time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC)
	for m := range 3 * 24 * 60 {
		want := start.Add(time.Duration(m) * time.Minute)
		w, err := post.ParseWallTime(want.Format(layout))
		if err != nil {
			t.Fatalf("ParseWallTime(%q): %v", want.Format(layout), err)
		}
		if got, err := w.In(time.UTC); err != nil || !got.Equal(want) {
			t.Fatalf("%q in UTC = %v, %v", want.Format(layout), got, err)
		}
	}
}

// TestAtKeepsWholeSeconds: an instant given with a fraction of a second,
// at an offset that isn't UTC, is the same instant cut to the whole
// second, in UTC.
func TestAtKeepsWholeSeconds(t *testing.T) {
	given, err := time.Parse(time.RFC3339Nano, "2026-12-18T09:00:00.999+03:30")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 18, 5, 30, 0, 0, time.UTC)
	// == and not Equal, so the time must be in UTC too.
	if got := post.NewAt(given).Time(); got != want {
		t.Fatalf("NewAt(%v).Time() = %v; want %v", given, got, want)
	}
}

func FuzzWallTime(f *testing.F) {
	for _, s := range []string{
		"2026-12-24T18:30", "2026-12-24T18:30:15", "2026-10-04T02:30", "2026-04-05T02:30",
		"2026-04-05T01:45", "2026-13-01T00:00", "", "0000-01-01T00:00", "9999-12-31T23:59:59",
	} {
		f.Add(s)
	}
	zones := []*time.Location{time.UTC, zone(f, "Australia/Sydney"), zone(f, "Australia/Lord_Howe"), zone(f, "America/St_Johns")}
	f.Fuzz(func(t *testing.T, s string) {
		w, err := post.ParseWallTime(s)
		if err != nil {
			if w != (post.WallTime{}) {
				t.Fatalf("ParseWallTime(%q) refused it with %v, but gave %q", s, err, w.String())
			}
			return
		}
		if w.String() != s {
			t.Fatalf("ParseWallTime(%q).String() = %q", s, w.String())
		}
		layout := "2006-01-02T15:04"
		if len(s) > len(layout) {
			layout += ":05"
		}
		for _, loc := range zones {
			got, err := w.In(loc)
			if err != nil {
				if !got.IsZero() {
					t.Fatalf("%q in %s refused it with %v, but gave %v", s, loc, err, got)
				}
				continue
			}
			if back := got.In(loc).Format(layout); back != s {
				t.Fatalf("%q in %s = %v, which is %q there", s, loc, got, back)
			}
			// No earlier instant within a day shows the same wall clock.
			for d := 15 * time.Minute; d <= 3*time.Hour; d += 15 * time.Minute {
				if got.Add(-d).In(loc).Format(layout) == s {
					t.Fatalf("%q in %s = %v, but %v is earlier and shows it too", s, loc, got, got.Add(-d))
				}
			}
		}
	})
}
