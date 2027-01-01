// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"time"

	"github.com/pisati-platform/pisati/internal/mailkit"
)

// Day is a calendar day in UTC, counted from 1970-01-01, day 0.
type Day int64

// DayOf returns the calendar day in UTC that t falls on, whatever t's
// zone.
func DayOf(t time.Time) Day {
	const secondsPerDay = 24 * 60 * 60
	s := t.Unix()
	d := s / secondsPerDay
	if s%secondsPerDay < 0 {
		// Unix time ignores leap seconds, so every day is secondsPerDay
		// long; division truncates towards zero, and days before 1970
		// round down.
		d--
	}
	return Day(d)
}

// RefusalDays is how many different days of refusals remove a
// subscriber.
const RefusalDays = 3

// Refusals counts the days on which the relay refused a subscriber's
// newsletter for good. The zero Refusals is none.
type Refusals struct {
	// Days is how many different days had a refusal since the last
	// accepted message.
	Days int
	// Last is the day of the latest counted refusal; it means nothing
	// while Days is 0.
	Last Day
}

// Refused returns r after a refusal on day d, and true when the
// subscriber is to be removed, at RefusalDays days. A refusal on a day
// after Last adds one; one on Last, or on an earlier day, as a late retry
// may report, adds none. An accepted message sets the count back to the
// zero Refusals.
func (r Refusals) Refused(d Day) (Refusals, bool) {
	if r.Days == 0 || d > r.Last {
		r = Refusals{Days: r.Days + 1, Last: d}
	}
	return r, r.Days >= RefusalDays
}

// Stage is the point of an SMTP session a reply answers. The zero Stage
// is unspecified.
type Stage uint8

// The stages.
const (
	// StageConnect is the relay's greeting, and the commands before the
	// first message: its refusal is the relay's.
	StageConnect Stage = iota + 1
	// StageMailFrom is the MAIL FROM command: its refusal is the
	// relay's, since the sender is the site's own.
	StageMailFrom
	// StageRcpt is the RCPT TO command for one recipient.
	StageRcpt
	// StageData is the reply after a message's text, for its one
	// recipient.
	StageData
)

// String names the stage for a log, as in mail-from; "" for the zero
// Stage and for any value that is not one of the constants.
func (s Stage) String() string {
	switch s {
	case StageConnect:
		return "connect"
	case StageMailFrom:
		return "mail-from"
	case StageRcpt:
		return "rcpt"
	case StageData:
		return "data"
	}
	return ""
}

// Outcome is what one message to one recipient came to.
//
//sumtype:decl
type Outcome interface {
	outcome()
}

// Accepted is the relay taking the message: a refusal count starts again.
type Accepted struct{}

// Refused is the relay refusing the recipient for good: one refusal day
// for a subscriber.
type Refused struct{}

// TryLater is a temporary refusal for the recipient: the message is sent
// again later, and no refusal day counts.
type TryLater struct{}

// RelayFault is a refusal that is the relay's, not the recipient's: the
// sending stops, and no refusal day counts.
type RelayFault struct{}

// Unsendable is a recipient whose address needs SMTPUTF8, on a relay that
// does not offer it: the message is dropped, and no refusal day counts.
// The sender gives it before asking the relay; Judge never returns it.
type Unsendable struct{}

func (Accepted) outcome()   {}
func (Refused) outcome()    {}
func (TryLater) outcome()   {}
func (RelayFault) outcome() {}
func (Unsendable) outcome() {}

// Judge says what a reply of class c at stage at means for the message.
// An accepted reply is Accepted at every stage. At StageConnect and
// StageMailFrom any other reply is a RelayFault. At StageRcpt and
// StageData a temporary refusal is TryLater, a permanent one Refused, and
// a reply of no class, such as a 3xx where a final answer was due, a
// RelayFault. An unspecified stage, or a class that is not one of
// mailkit's, is a RelayFault, which counts against no recipient.
func Judge(c mailkit.Class, at Stage) Outcome {
	switch at {
	case StageConnect, StageMailFrom:
		if c == mailkit.ClassAccepted {
			return Accepted{}
		}
		return RelayFault{}
	case StageRcpt, StageData:
		switch c {
		case mailkit.ClassAccepted:
			return Accepted{}
		case mailkit.ClassTemporary:
			return TryLater{}
		case mailkit.ClassPermanent:
			return Refused{}
		case mailkit.ClassUnknown:
			return RelayFault{}
		}
	}
	return RelayFault{}
}
