// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

// TestParseHandleTable checks which text is a handle, and what a handle
// folds to. The user rows follow what a post's mention parser reads.
func TestParseHandleTable(t *testing.T) {
	long := strings.Repeat("a", 63)
	for _, c := range []struct {
		in   string
		want string // "" when refused
	}{
		{"@a@b.c", "a@b.c"},
		{"a@b.c", "a@b.c"},
		{"@A@B.C", "a@b.c"},
		{"@a_b.c-d@xn--bcher-kva.example", "a_b.c-d@xn--bcher-kva.example"},
		{"@a1@sub.b-c.example", "a1@sub.b-c.example"},
		{"@" + strings.Repeat("u", 200) + "@b.c", strings.Repeat("u", 200) + "@b.c"},
		{"@a@" + long + ".c", "a@" + long + ".c"},
		{"@a@b", ""},
		{"@a@b.c:443", ""},
		{"@a@", ""},
		{"a@b.c/x", ""},
		{"@@b.c", ""},
		{"@a@-b.c", ""},
		{"@a@b-.c", ""},
		{"@a@b..c", ""},
		{"@a@b.c.", ""},
		{"@a@.b.c", ""},
		{"@a@" + long + "a.c", ""},
		{"@a@" + strings.Repeat(strings.Repeat("a", 50)+".", 5) + "c", ""},
		{"@a@b_c.d", ""},
		{"@a@b.c@d.e", ""},
		{"@a b@c.d", ""},
		{"@a@b.c d", ""},
		{"@a@bü.c", ""},
		{"@ä@b.c", ""},
		{"@.a@b.c", ""},
		{"@a.@b.c", ""},
		{"@a..b@c.d", ""},
		{"@a.-b@c.d", ""},
		{"@-a@b.c", ""},
		{"@@@b.c", ""},
		{"@a", ""},
		{"@", ""},
		{"", ""},
		{"@a@b.c\n", ""},
		{"acct:a@b.c", ""},
	} {
		h, err := webfinger.ParseHandle(c.in)
		if c.want == "" {
			if !errors.Is(err, webfinger.ErrHandle) || !h.IsZero() {
				t.Errorf("ParseHandle(%q) = %q, %v; want ErrHandle", c.in, h.String(), err)
			}
			continue
		}
		if err != nil || h.String() != c.want {
			t.Errorf("ParseHandle(%q) = %q, %v; want %q", c.in, h.String(), err, c.want)
		}
	}
}

// TestHandleForms checks each way a handle is written.
func TestHandleForms(t *testing.T) {
	h, err := webfinger.ParseHandle("@Alice.B@Mastodon.Example")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"User", h.User(), "alice.b"},
		{"Host", h.Host(), "mastodon.example"},
		{"String", h.String(), "alice.b@mastodon.example"},
		{"At", h.At(), "@alice.b@mastodon.example"},
		{"URI", h.URI(), "acct:alice.b@mastodon.example"},
		{"QueryURL", h.QueryURL(), "https://mastodon.example/.well-known/webfinger?resource=acct%3Aalice.b%40mastodon.example"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	var zero webfinger.Handle
	if !zero.IsZero() || zero.String() != "" || zero.At() != "" || zero.URI() != "" || zero.QueryURL() != "" {
		t.Errorf("the zero Handle writes %q %q %q %q", zero.String(), zero.At(), zero.URI(), zero.QueryURL())
	}
}
