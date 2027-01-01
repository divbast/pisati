// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/mailkit"
)

// TestReplyClassTable checks the class of each kind of reply a relay
// gives, with and without an enhanced status code.
func TestReplyClassTable(t *testing.T) {
	cases := []struct {
		code     int
		text     string
		enhanced string
		want     mailkit.Class
	}{
		{250, "2.0.0 OK", "2.0.0", mailkit.ClassAccepted},
		{250, "OK", "", mailkit.ClassAccepted},
		{421, "Service not available", "", mailkit.ClassTemporary},
		{450, "Mailbox busy", "", mailkit.ClassTemporary},
		{451, "4.7.1 Try again later", "4.7.1", mailkit.ClassTemporary},
		{550, "5.1.1 No such user", "5.1.1", mailkit.ClassPermanent},
		{553, "Mailbox name not allowed", "", mailkit.ClassPermanent},
		{554, "5.7.1 Message refused", "5.7.1", mailkit.ClassPermanent},
		{552, "", "", mailkit.ClassTemporary},
		{552, "5.3.4 Message too big", "5.3.4", mailkit.ClassTemporary},
		{550, "5.2.2 Mailbox full", "5.2.2", mailkit.ClassTemporary},
		{550, "5.02.002 Mailbox full", "5.02.002", mailkit.ClassTemporary},
		{550, "4.2.0 Try later", "4.2.0", mailkit.ClassTemporary},
		{450, "5.1.1 No such user", "5.1.1", mailkit.ClassPermanent},
		{550, "2.0.0 odd", "2.0.0", mailkit.ClassAccepted},
		{354, "Start mail input", "", mailkit.ClassUnknown},
		{999, "5.1.1 No such user", "5.1.1", mailkit.ClassUnknown},
		{199, "", "", mailkit.ClassUnknown},
		{600, "", "", mailkit.ClassUnknown},
		{0, "", "", mailkit.ClassUnknown},
		{-550, "", "", mailkit.ClassUnknown},
		{550, "5.1.1\nsecond line", "5.1.1", mailkit.ClassPermanent},
		{550, "5.1.1", "5.1.1", mailkit.ClassPermanent},
		{451, "4.7.1\tTry again", "4.7.1", mailkit.ClassTemporary},
		{451, "4.7.1\r\nTry again", "4.7.1", mailkit.ClassTemporary},
		{550, "3.1.1 not a class", "", mailkit.ClassPermanent},
		{550, "5.1 short", "", mailkit.ClassPermanent},
		{550, "5.1.1234 too many digits", "", mailkit.ClassPermanent},
		{550, "5.1234.1 too many digits", "", mailkit.ClassPermanent},
		{550, "5..1 empty", "", mailkit.ClassPermanent},
		{550, "5.1.1. trailing dot", "", mailkit.ClassPermanent},
		{550, "5.1.1x stuck to a word", "", mailkit.ClassPermanent},
		{550, " 5.1.1 leading space", "", mailkit.ClassPermanent},
		{450, "x 5.1.1 not at the start", "", mailkit.ClassTemporary},
	}
	for _, c := range cases {
		r := mailkit.ParseReply(c.code, c.text)
		if r.Code != c.code || r.Enhanced != c.enhanced {
			t.Errorf("ParseReply(%d, %q) = %+v, want Code %d and Enhanced %q", c.code, c.text, r, c.code, c.enhanced)
		}
		if got := r.Class(); got != c.want {
			t.Errorf("ParseReply(%d, %q).Class() = %v, want %v", c.code, c.text, got, c.want)
		}
	}
}

// TestZeroReply checks that the zero Reply and the zero Class are
// unknown.
func TestZeroReply(t *testing.T) {
	if got := (mailkit.Reply{}).Class(); got != mailkit.ClassUnknown {
		t.Errorf("Reply{}.Class() = %v, want ClassUnknown", got)
	}
	var c mailkit.Class
	if c != mailkit.ClassUnknown {
		t.Errorf("the zero Class is %v, want ClassUnknown", c)
	}
}

// TestClassText checks that each class names itself.
func TestClassText(t *testing.T) {
	cases := map[mailkit.Class]string{
		mailkit.ClassUnknown:   "unknown",
		mailkit.ClassAccepted:  "accepted",
		mailkit.ClassTemporary: "temporary",
		mailkit.ClassPermanent: "permanent",
		mailkit.Class(99):      "unknown",
	}
	for c, want := range cases {
		if got := c.String(); got != want {
			t.Errorf("Class(%d).String() = %q, want %q", int(c), got, want)
		}
	}
}

// FuzzClassify holds ParseReply's promises for any input: it never
// panics, keeps the code, and gives an enhanced code only as a prefix of
// the text whose class digit is 2, 4 or 5.
func FuzzClassify(f *testing.F) {
	f.Add(250, "2.0.0 OK")
	f.Add(550, "5.1.1 No such user")
	f.Add(552, "5.2.2 full")
	f.Add(451, "4.7.1")
	f.Add(999, "")
	f.Add(550, "5.1.1234 x")
	f.Fuzz(func(t *testing.T, code int, text string) {
		r := mailkit.ParseReply(code, text)
		if r.Code != code {
			t.Fatalf("ParseReply(%d, %q).Code = %d", code, text, r.Code)
		}
		if r.Enhanced != "" {
			if !strings.HasPrefix(text, r.Enhanced) || !strings.ContainsAny(r.Enhanced[:1], "245") {
				t.Fatalf("ParseReply(%d, %q).Enhanced = %q", code, text, r.Enhanced)
			}
		}
		if c := r.Class(); (code < 200 || code > 599) && c != mailkit.ClassUnknown {
			t.Fatalf("ParseReply(%d, %q).Class() = %v, want ClassUnknown", code, text, c)
		}
	})
}
