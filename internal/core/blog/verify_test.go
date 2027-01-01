// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/blog"
)

func TestParseVerification(t *testing.T) {
	long := "https://h.example/" + strings.Repeat("a", 2048-len("https://h.example/"))
	for _, in := range []string{
		"https://mastodon.example/@you",
		"HTTPS://mastodon.example/@you",
		"https://h.example:8443/x?y=1#z",
		"https://h.example",
		"https://mastodon.example/@\u062D\u0633\u0646",
		long,
	} {
		v, err := blog.ParseVerification(in)
		if err != nil {
			t.Errorf("ParseVerification(%q): %v", in, err)
			continue
		}
		if got, ok := v.URL(); !ok || got != in {
			t.Errorf("ParseVerification(%q).URL() = %q, %t; want it as it was given", in, got, ok)
		}
	}
	for _, in := range []string{
		"http://mastodon.example/@you",
		"https://u@h.example/",
		"https://u:p@h.example/",
		"javascript:alert(1)",
		"//h.example/x",
		"https:h.example",
		"https:///x",
		"https://:443/x",
		"/x",
		"mastodon.example/@you",
		" https://h.example/",
		"https://h.example/\n",
		"https://h .example/",
		long + "a",
		"\xff",
	} {
		v, err := blog.ParseVerification(in)
		if !errors.Is(err, blog.ErrVerificationForm) || v != (blog.Verification{}) {
			t.Errorf("ParseVerification(%q) = %v, %v; want none and ErrVerificationForm", in, v, err)
		}
	}
	v, err := blog.ParseVerification("")
	if err != nil || v != (blog.Verification{}) {
		t.Errorf("ParseVerification(\"\") = %v, %v; want none and no error", v, err)
	}
	if got, ok := v.URL(); ok || got != "" {
		t.Errorf("no verification's URL() = %q, %t; want none", got, ok)
	}
}

// FuzzParseVerification checks that a link ParseVerification takes is an
// absolute https URL with a host and no user, 2,048 bytes at most, given
// back as it was, that parses again to itself.
func FuzzParseVerification(f *testing.F) {
	for _, s := range []string{"https://mastodon.example/@you", "http://h/", "https://u@h/", "javascript:x", "//h/x", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := blog.ParseVerification(s)
		if err != nil {
			if !errors.Is(err, blog.ErrVerificationForm) || v != (blog.Verification{}) {
				t.Fatalf("ParseVerification(%q) = %v, %v; want none and ErrVerificationForm", s, v, err)
			}
			return
		}
		got, ok := v.URL()
		if !ok {
			if s != "" {
				t.Fatalf("ParseVerification(%q) gave no link and no error", s)
			}
			return
		}
		u, perr := url.Parse(got)
		if got != s || len(got) > 2048 || perr != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			t.Fatalf("ParseVerification(%q) = %q, which breaks a rule", s, got)
		}
		if again, err := blog.ParseVerification(got); err != nil || again != v {
			t.Fatalf("ParseVerification(%q) = %v, %v; want it to parse to itself", got, again, err)
		}
	})
}
