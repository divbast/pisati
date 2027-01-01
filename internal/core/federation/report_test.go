// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

// flagWith returns a Flag naming the blog seed 1 of site, with content,
// as Classify reads it.
func flagWith(t testing.TB, site federation.Addresses, content string, objects ...string) activitypub.Activity {
	t.Helper()
	ids := []activitypub.IRI{}
	for _, o := range append([]string{site.Actor(pidTB(t, 1))}, objects...) {
		i, err := activitypub.ParseIRI(o)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, i)
	}
	id, err := activitypub.ParseIRI("https://remote.example/flags/1")
	if err != nil {
		t.Fatal(err)
	}
	actor, err := activitypub.ParseIRI("https://remote.example/actor")
	if err != nil {
		t.Fatal(err)
	}
	return activitypub.Activity{ID: id, Type: activitypub.FlagActivity, Actor: actor, Objects: ids, Content: content}
}

// pidTB is pid for a fuzz target's testing.TB.
func pidTB(t testing.TB, seed byte) account.PublicID {
	t.Helper()
	var b [16]byte
	for i := range b {
		b[i] = seed + byte(i)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// reportOf returns the Report Classify makes of a.
func reportOf(t testing.TB, a activitypub.Activity, site federation.Addresses) federation.Report {
	t.Helper()
	r, ok := federation.Classify(a, site).(federation.Report)
	if !ok {
		t.Fatalf("Classify = %#v, want a Report", federation.Classify(a, site))
	}
	return r
}

// TestReportComment: a report's comment is kept as plain text, its HTML
// reduced to text, its line breaks and spaces one space, its control and
// format characters gone, and cut at admin.MaxComment characters, never
// inside one.
func TestReportComment(t *testing.T) {
	t.Parallel()

	site := addrs(t)
	long := strings.Repeat("é", admin.MaxComment+5)
	for _, tc := range []struct{ name, in, want string }{
		{"none", "", ""},
		{"plain", "Spam links", "Spam links"},
		{"HTML", `<p>Spam <a href="https://x.example">links</a></p><p>in <b>every</b> post</p>`, "Spam links in every post"},
		{"entities", "a &lt;b&gt; &amp; c", "a <b> & c"},
		{"script and style", `<script>alert(1)</script>Hi<style>p{}</style>`, "Hi"},
		{"comment", "a<!-- hidden -->b", "ab"},
		{"line breaks and tabs", " one\n\ttwo\r\n\u2028three ", "one two three"},
		{"controls", "a\x00b\x1bc\u007f\u0085d", "abc d"},
		{"format characters", "a\u202eb\u2066c\u200bd\ufeffe", "abcde"},
		{"private use and unassigned", "a\ue000b\U000F0000c\u0378d", "abcd"},
		{"joiners kept", "\U0001F469\u200d\U0001F4BB", "\U0001F469\u200d\U0001F4BB"},
		{"cut by characters", long, long[:2*admin.MaxComment]},
		{"no space at the cut", strings.Repeat("a", admin.MaxComment-1) + " b", strings.Repeat("a", admin.MaxComment-1)},
		{"not UTF-8", "a\xffb", "a�b"},
	} {
		if got := reportOf(t, flagWith(t, site, tc.in), site).Comment; got != tc.want {
			t.Errorf("%s: Comment = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestReportPostsCapped: a report keeps the first admin.MaxReportPosts
// posts it names, each once.
func TestReportPostsCapped(t *testing.T) {
	t.Parallel()

	site := addrs(t)
	b := pid(t, 1)
	var objects []string
	for i := range 2 * admin.MaxReportPosts {
		objects = append(objects, site.Object(b, pid(t, byte(10+i)), number(t, 1)), site.Object(b, pid(t, byte(10+i)), number(t, 2)))
	}
	r := reportOf(t, flagWith(t, site, "", objects...), site)
	if len(r.Posts) != admin.MaxReportPosts {
		t.Fatalf("%d posts, want %d", len(r.Posts), admin.MaxReportPosts)
	}
	for i, p := range r.Posts {
		if p.Post != pid(t, byte(10+i)) || p.Number != number(t, 1) {
			t.Errorf("post %d = %v, want the %dth named, at its first number", i, p, i+1)
		}
	}
}

// FuzzReportComment: whatever a report's content holds, its Comment is
// UTF-8 of at most admin.MaxComment characters, with no control
// character and no format character but the joiners.
func FuzzReportComment(f *testing.F) {
	for _, s := range []string{"", "Spam", "<p>a</p>\n<b>b", "<script>x", "&#0;&#x202e;", "a\x00\u202e", "\xff<"} {
		f.Add(s)
	}
	site, err := federation.NewAddresses("https://example.social")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, content string) {
		c := reportOf(t, flagWith(t, site, content), site).Comment
		if !utf8.ValidString(c) || utf8.RuneCountInString(c) > admin.MaxComment {
			t.Fatalf("Comment of %q is %q", content, c)
		}
		for _, r := range c {
			if !unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Zs) && r != '\u200c' && r != '\u200d' {
				t.Fatalf("Comment of %q holds %U", content, r)
			}
		}
	})
}
