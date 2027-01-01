// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// TestDayOf: a Day is a calendar day in UTC, whatever the time's zone.
func TestDayOf(t *testing.T) {
	plus2 := time.FixedZone("UTC+2", 2*60*60)
	rows := []struct {
		at   time.Time
		want mail.Day
	}{
		{time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), 0},
		{time.Date(1970, 1, 1, 23, 59, 59, 999, time.UTC), 0},
		{time.Date(1970, 1, 2, 0, 0, 0, 0, time.UTC), 1},
		{time.Date(1969, 12, 31, 23, 0, 0, 0, time.UTC), -1},
		{time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), 20797},
		{time.Date(2026, 12, 10, 1, 0, 0, 0, plus2), 20796},
	}
	for _, r := range rows {
		if got := mail.DayOf(r.at); got != r.want {
			t.Errorf("DayOf(%v) = %d, want %d", r.at, got, r.want)
		}
	}
}

// step is a refusal on a day, or, with accept, an accepted message.
type step struct {
	day    mail.Day
	accept bool
}

// TestRefusalsTable: refusals count calendar days, a day after the last
// one adds one and any other adds none; at 3 the subscriber is removed;
// an accepted message sets the count back to none.
func TestRefusalsTable(t *testing.T) {
	rows := []struct {
		name       string
		steps      []step
		want       mail.Refusals
		wantRemove bool
	}{
		{"one refusal", []step{{day: 1}}, mail.Refusals{Days: 1, Last: 1}, false},
		{"same day twice", []step{{day: 1}, {day: 1}}, mail.Refusals{Days: 1, Last: 1}, false},
		{"two days", []step{{day: 1}, {day: 2}}, mail.Refusals{Days: 2, Last: 2}, false},
		{"three days", []step{{day: 1}, {day: 2}, {day: 3}}, mail.Refusals{Days: 3, Last: 3}, true},
		{"three days apart", []step{{day: 1}, {day: 10}, {day: 30}}, mail.Refusals{Days: 3, Last: 30}, true},
		{
			"three days, repeats between",
			[]step{{day: 1}, {day: 1}, {day: 2}, {day: 2}, {day: 3}},
			mail.Refusals{Days: 3, Last: 3},
			true,
		},
		{
			"1, 2, accepted, 3",
			[]step{{day: 1}, {day: 2}, {accept: true}, {day: 3}},
			mail.Refusals{Days: 1, Last: 3},
			false,
		},
		{
			"accepted, then the same day",
			[]step{{day: 4}, {accept: true}, {day: 4}},
			mail.Refusals{Days: 1, Last: 4},
			false,
		},
		{"an earlier day adds none", []step{{day: 5}, {day: 3}}, mail.Refusals{Days: 1, Last: 5}, false},
		{
			"out of order, then on",
			[]step{{day: 5}, {day: 3}, {day: 6}, {day: 4}, {day: 7}},
			mail.Refusals{Days: 3, Last: 7},
			true,
		},
		{"from day 0", []step{{day: 0}, {day: 0}, {day: 1}}, mail.Refusals{Days: 2, Last: 1}, false},
	}
	for _, r := range rows {
		var got mail.Refusals
		remove := false
		for _, s := range r.steps {
			if s.accept {
				got, remove = mail.Refusals{}, false
				continue
			}
			got, remove = got.Refused(s.day)
		}
		if got != r.want || remove != r.wantRemove {
			t.Errorf("%s: %+v, remove %t; want %+v, remove %t", r.name, got, remove, r.want, r.wantRemove)
		}
	}
	if mail.RefusalDays != 3 {
		t.Errorf("RefusalDays = %d, want 3", mail.RefusalDays)
	}
	// A row already at the limit, as read back, is removed at its next
	// refusal on a later day.
	if _, remove := (mail.Refusals{Days: 3, Last: 2}).Refused(3); !remove {
		t.Error("Refused at 4 days = keep, want remove")
	}
}

// TestJudgeTable: the relay's reply at each stage decides the outcome. A
// refusal of the connection or of MAIL FROM is the relay's fault; only a
// refusal at RCPT TO or at the end of DATA is the recipient's.
func TestJudgeTable(t *testing.T) {
	class := func(code int, text string) mailkit.Class { return mailkit.ParseReply(code, text).Class() }
	rows := []struct {
		name  string
		class mailkit.Class
		stage mail.Stage
		want  mail.Outcome
	}{
		{"RCPT 550", class(550, "5.1.1 no such user"), mail.StageRcpt, mail.Refused{}},
		{"RCPT 450", class(450, "4.2.1 try later"), mail.StageRcpt, mail.TryLater{}},
		{"RCPT 552 mailbox full", class(552, "5.2.2 full"), mail.StageRcpt, mail.TryLater{}},
		{"RCPT 250", class(250, "2.1.5 ok"), mail.StageRcpt, mail.Accepted{}},
		{"RCPT 354", class(354, "go ahead"), mail.StageRcpt, mail.RelayFault{}},
		{"MAIL FROM 550", class(550, "5.7.1 not allowed"), mail.StageMailFrom, mail.RelayFault{}},
		{"MAIL FROM 451", class(451, "4.3.0 later"), mail.StageMailFrom, mail.RelayFault{}},
		{"MAIL FROM 250", class(250, "ok"), mail.StageMailFrom, mail.Accepted{}},
		{"DATA 451", class(451, "4.3.0 later"), mail.StageData, mail.TryLater{}},
		{"DATA 554", class(554, "5.6.0 refused"), mail.StageData, mail.Refused{}},
		{"DATA 250", class(250, "2.0.0 queued"), mail.StageData, mail.Accepted{}},
		{"DATA unknown", mailkit.ClassUnknown, mail.StageData, mail.RelayFault{}},
		{"connect 421", class(421, "4.3.2 closing"), mail.StageConnect, mail.RelayFault{}},
		{"connect 554", class(554, "no service"), mail.StageConnect, mail.RelayFault{}},
		{"connect 220 as 2xx", class(220, "ready"), mail.StageConnect, mail.Accepted{}},
		{"connect unknown", mailkit.ClassUnknown, mail.StageConnect, mail.RelayFault{}},
		{"no stage, 550", class(550, "5.1.1"), mail.Stage(0), mail.RelayFault{}},
		{"no stage, 250", class(250, "ok"), mail.Stage(0), mail.RelayFault{}},
		{"a class past the last", mailkit.Class(99), mail.StageRcpt, mail.RelayFault{}},
	}
	for _, r := range rows {
		if got := mail.Judge(r.class, r.stage); got != r.want {
			t.Errorf("%s: Judge(%v, %v) = %#v, want %#v", r.name, r.class, r.stage, got, r.want)
		}
	}
}

// TestStageNames: each stage has a name for logs, and the zero Stage none.
func TestStageNames(t *testing.T) {
	want := map[mail.Stage]string{
		mail.StageConnect: "connect", mail.StageMailFrom: "mail-from", mail.StageRcpt: "rcpt",
		mail.StageData: "data", mail.Stage(0): "", mail.Stage(99): "",
	}
	for s, name := range want {
		if s.String() != name {
			t.Errorf("Stage %d = %q, want %q", s, s.String(), name)
		}
	}
}
