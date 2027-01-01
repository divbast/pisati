// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
)

// TestParseName: a blog's name follows the username rules, and is
// refused with the username errors.
func TestParseName(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		err  error
	}{
		{in: "alice", want: "alice"},
		{in: "Alice", want: "alice"},
		{in: "my-blog-2", want: "my-blog-2"},
		{in: strings.Repeat("a", 30), want: strings.Repeat("a", 30)},
		{in: "a", err: account.ErrUsernameLength},
		{in: strings.Repeat("a", 31), err: account.ErrUsernameLength},
		{in: "", err: account.ErrUsernameLength},
		{in: "a\u0142ice", err: account.ErrUsernameForm}, // a Polish l with a stroke
		{in: "\u0430lice", err: account.ErrUsernameForm}, // a Cyrillic a
		{in: "a--b", err: account.ErrUsernameForm},
		{in: "admin", err: account.ErrUsernameReserved},
		{in: "setup", err: account.ErrUsernameReserved},
		{in: "share", err: account.ErrUsernameReserved},
		{in: "Share", err: account.ErrUsernameReserved},
	} {
		got, err := blog.ParseName(c.in)
		if c.err != nil {
			if !errors.Is(err, c.err) || got != (blog.Name{}) {
				t.Errorf("ParseName(%q) = %q, %v; want no name and %v", c.in, got, err, c.err)
			}
			continue
		}
		if err != nil || got.String() != c.want {
			t.Errorf("ParseName(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	var none blog.Name
	if none.String() != "" {
		t.Errorf("the zero Name's String() = %q, want \"\"", none.String())
	}
}

func TestNameOf(t *testing.T) {
	u, err := account.ParseUsername("Alice")
	if err != nil {
		t.Fatal(err)
	}
	n, err := blog.ParseName("alice")
	if err != nil {
		t.Fatal(err)
	}
	if blog.NameOf(u) != n || blog.NameOf(u).String() != "alice" {
		t.Errorf("NameOf(%q) = %q, want %q", u, blog.NameOf(u), n)
	}
}

// FuzzParseName checks that a name ParseName takes is the username
// ParseUsername takes from the same text, and parses again to itself;
// and that each refusal is ParseUsername's.
func FuzzParseName(f *testing.F) {
	for _, s := range []string{"alice", "Alice", "a", "a--b", "admin", "share", "\u0430lice", strings.Repeat("z", 31)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := blog.ParseName(s)
		u, uerr := account.ParseUsername(s)
		if !errors.Is(err, uerr) || (err == nil) != (uerr == nil) {
			t.Fatalf("ParseName(%q) = %v, but ParseUsername gives %v", s, err, uerr)
		}
		if err != nil {
			if n != (blog.Name{}) {
				t.Fatalf("ParseName(%q) refused it with %v, but gave %q", s, err, n)
			}
			return
		}
		if n != blog.NameOf(u) || n.String() != u.String() {
			t.Fatalf("ParseName(%q) = %q, want the username %q", s, n, u)
		}
		if again, err := blog.ParseName(n.String()); err != nil || again != n {
			t.Fatalf("ParseName(%q) = %q, %v; want it to parse to itself", n, again, err)
		}
	})
}
