// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"errors"
	"time"
)

// The ways ParseWallTime and WallTime.In refuse. Each is returned as it
// is, so its message is fixed and never holds the time.
var (
	// ErrTimeSkipped is a time the zone's clocks skip when they change.
	ErrTimeSkipped = errors.New("that time does not exist in the zone, because its clocks change then")
	// ErrTimeForm is a date and time not in the form a datetime-local
	// field sends, or not on the calendar.
	ErrTimeForm = errors.New("the date must be a date and a time, such as 2026-12-24T18:30")
)

// The forms ParseWallTime reads: a datetime-local field's, with or
// without seconds.
const (
	minuteLayout = "2006-01-02T15:04"
	secondLayout = "2006-01-02T15:04:05"
)

// WriterDate is the date a writer gave a post: the one shown and the one
// posts are ordered by, in the past or, for a scheduled post, the
// future. The zero WriterDate is none.
type WriterDate struct {
	at time.Time
}

// NewWriterDate returns at as a WriterDate; none for the zero time.
func NewWriterDate(at time.Time) WriterDate {
	return WriterDate{at: at}
}

// Time returns the date and true, or the zero time and false for none.
func (d WriterDate) Time() (time.Time, bool) {
	return d.at, !d.at.IsZero()
}

// FirstPublic is when a post first went public. The zero FirstPublic is
// never.
type FirstPublic struct {
	at time.Time
}

// NewFirstPublic returns at as a FirstPublic; never for the zero time.
func NewFirstPublic(at time.Time) FirstPublic {
	return FirstPublic{at: at}
}

// Time returns when the post first went public and true, or the zero time
// and false for never.
func (f FirstPublic) Time() (time.Time, bool) {
	return f.at, !f.at.IsZero()
}

// DateGiven is the date a writer gives a post as they save it: NoDate,
// a WallTime, read in the zone of the post's blog, or an At.
//
//sumtype:decl
type DateGiven interface {
	dateGiven()
}

// NoDate is a post given no date.
type NoDate struct{}

// WallTime is a date and time of day with no zone yet, as an HTML
// datetime-local field sends it, built by ParseWallTime. The zero
// WallTime is none, which In refuses.
type WallTime struct {
	// wall holds the date and time of day, in UTC.
	wall time.Time
	// layout is the form it was given in, with seconds or without; ""
	// for the zero WallTime.
	layout string
}

// At is an instant, cut to the whole second, in UTC, built by NewAt.
// The zero At is the zero time, which a post takes as no date.
type At struct {
	at time.Time
}

func (NoDate) dateGiven()   {}
func (WallTime) dateGiven() {}
func (At) dateGiven()       {}

// The three dates given.
var (
	_ DateGiven = NoDate{}
	_ DateGiven = WallTime{}
	_ DateGiven = At{}
)

// ParseWallTime returns s as a WallTime. s is a date and time as an HTML
// datetime-local field sends it, 2006-01-02T15:04, with seconds or
// without. It returns ErrTimeForm for anything else: another form, a
// date not on the calendar, or "".
func ParseWallTime(s string) (WallTime, error) {
	layout := minuteLayout
	if len(s) > len(minuteLayout) {
		layout = secondLayout
	}
	wall, err := time.Parse(layout, s)
	// time.Parse takes some other spellings, such as an hour of one digit;
	// only the one form is read.
	if err != nil || wall.Format(layout) != s {
		return WallTime{}, ErrTimeForm
	}
	return WallTime{wall: wall, layout: layout}, nil
}

// String returns w in the form ParseWallTime was given it; "" for the
// zero WallTime.
func (w WallTime) String() string {
	if w.layout == "" {
		return ""
	}
	return w.wall.Format(w.layout)
}

// In returns the instant that the wall clock w shows in loc; a nil loc is
// UTC. It returns ErrTimeSkipped for a time loc's clocks skip when they
// change, and, for a time they show twice, the earlier instant. It
// returns ErrTimeForm for the zero WallTime.
func (w WallTime) In(loc *time.Location) (time.Time, error) {
	if w.layout == "" {
		return time.Time{}, ErrTimeForm
	}
	if loc == nil {
		loc = time.UTC
	}
	wall := w.wall
	t := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc)
	if !sameWall(t, wall) {
		return time.Time{}, ErrTimeSkipped
	}
	// A wall clock shown twice is shown first before a change that sets
	// the clocks back: earlier, by the offsets' difference, in the zone's
	// period before t's. Comparing the offsets finds it for a change of
	// any size, such as Lord Howe Island's 30 minutes.
	if start, _ := t.ZoneBounds(); !start.IsZero() {
		_, after := t.Zone()
		_, before := start.Add(-time.Nanosecond).Zone()
		if before > after {
			if e := t.Add(-time.Duration(before-after) * time.Second); sameWall(e, wall) {
				t = e
			}
		}
	}
	return t, nil
}

// NewAt returns t as an At: the same instant, its fraction of a second
// cut off, in UTC.
func NewAt(t time.Time) At {
	return At{at: t.UTC().Truncate(time.Second)}
}

// Time returns the instant, in UTC.
func (a At) Time() time.Time {
	return a.at
}

// sameWall reports whether t, in its own zone, shows the date and time of
// day that wall does.
func sameWall(t, wall time.Time) bool {
	y, m, d := t.Date()
	wy, wm, wd := wall.Date()
	return y == wy && m == wm && d == wd &&
		t.Hour() == wall.Hour() && t.Minute() == wall.Minute() && t.Second() == wall.Second()
}
