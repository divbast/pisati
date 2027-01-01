// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// accountKinds and blogKinds are the kinds each constructor takes.
var (
	accountKinds = []mail.Kind{
		mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
		mail.KindAdminReset, mail.KindReset, mail.KindAddressConfirm, mail.KindAddressChanging,
		mail.KindAddressRemoved, mail.KindAddressTaken, mail.KindAddressReported, mail.KindBlogStanding,
		mail.KindAdminMessage, mail.KindAdminDigest,
	}
	blogKinds = []mail.Kind{mail.KindSubscribeConfirm, mail.KindReplyToConfirm, mail.KindTest, mail.KindNewsletter}
)

// list is a newsletter's list for the tests.
var list = mail.List{ID: "b0bab1e5", Host: "blog.example", UnsubscribeURL: "https://blog.example/_/unsubscribe/tok-en_1"}

// TestEnvelopeHeaders: account mail carries Auto-Submitted and no
// Reply-To; newsletters and tests carry the three list headers exactly;
// a confirmation carries none of them; a Reply-To appears only when
// given; each constructor refuses the other's kinds.
func TestEnvelopeHeaders(t *testing.T) {
	site := mail.Sender{Name: "Pisati", Address: address(t, "noreply@site.example")}
	blog := mail.Sender{Name: "Notes", Address: address(t, "noreply@site.example")}
	to := address(t, "Reader@Example.org")
	replyTo := address(t, "owner@example.net")

	for _, k := range accountKinds {
		e, err := mail.AccountEnvelope(site, to, k)
		if err != nil {
			t.Fatalf("AccountEnvelope(%v) = %v", k, err)
		}
		want := []mail.Header{{Name: "Auto-Submitted", Value: "auto-generated"}}
		if !slices.Equal(e.Headers, want) || e.From != site || e.To != to || e.Kind != k || !e.ReplyTo.IsZero() {
			t.Errorf("AccountEnvelope(%v) = %+v, want From the site, To the reader, no Reply-To, headers %v", k, e, want)
		}
	}

	listHeaders := []mail.Header{
		{Name: "List-Id", Value: `"Notes" <b0bab1e5.list.blog.example>`},
		{Name: "List-Unsubscribe", Value: "<https://blog.example/_/unsubscribe/tok-en_1>"},
		{Name: "List-Unsubscribe-Post", Value: "List-Unsubscribe=One-Click"},
	}
	for _, k := range []mail.Kind{mail.KindNewsletter, mail.KindTest} {
		for _, r := range []mailkit.Address{{}, replyTo} {
			e, err := mail.BlogEnvelope(blog, r, to, k, list)
			if err != nil {
				t.Fatalf("BlogEnvelope(%v) = %v", k, err)
			}
			if !slices.Equal(e.Headers, listHeaders) || e.From != blog || e.To != to || e.ReplyTo != r || e.Kind != k {
				t.Errorf("BlogEnvelope(%v, reply-to %q) = %+v, want headers %v", k, r, e, listHeaders)
			}
		}
	}
	for _, k := range []mail.Kind{mail.KindSubscribeConfirm, mail.KindReplyToConfirm} {
		for _, r := range []mailkit.Address{{}, replyTo} {
			e, err := mail.BlogEnvelope(blog, r, to, k, mail.List{})
			if err != nil {
				t.Fatalf("BlogEnvelope(%v) = %v", k, err)
			}
			if len(e.Headers) != 0 || e.ReplyTo != r {
				t.Errorf("BlogEnvelope(%v, reply-to %q) = %+v, want no headers and that Reply-To", k, r, e)
			}
		}
		if _, err := mail.BlogEnvelope(blog, mailkit.Address{}, to, k, list); !errors.Is(err, mail.ErrList) {
			t.Errorf("BlogEnvelope(%v) with a list = %v, want ErrList", k, err)
		}
	}

	for _, k := range blogKinds {
		if _, err := mail.AccountEnvelope(site, to, k); !errors.Is(err, mail.ErrEnvelopeKind) {
			t.Errorf("AccountEnvelope(%v) = %v, want ErrEnvelopeKind", k, err)
		}
	}
	for _, k := range accountKinds {
		if _, err := mail.BlogEnvelope(blog, mailkit.Address{}, to, k, list); !errors.Is(err, mail.ErrEnvelopeKind) {
			t.Errorf("BlogEnvelope(%v) = %v, want ErrEnvelopeKind", k, err)
		}
	}
	if _, err := mail.AccountEnvelope(site, to, 0); !errors.Is(err, mail.ErrEnvelopeKind) {
		t.Errorf("AccountEnvelope(0) = %v, want ErrEnvelopeKind", err)
	}
	if _, err := mail.BlogEnvelope(blog, mailkit.Address{}, to, 0, list); !errors.Is(err, mail.ErrEnvelopeKind) {
		t.Errorf("BlogEnvelope(0) = %v, want ErrEnvelopeKind", err)
	}
}

// TestEnvelopeRefusals: an envelope needs both addresses, and a
// newsletter's list needs an ID, a host and an absolute unsubscribe URL
// that each go into a header as they are.
func TestEnvelopeRefusals(t *testing.T) {
	site := mail.Sender{Name: "Pisati", Address: address(t, "noreply@site.example")}
	to := address(t, "reader@example.org")
	if _, err := mail.AccountEnvelope(mail.Sender{Name: "Pisati"}, to, mail.KindReset); !errors.Is(err, mail.ErrNoAddress) {
		t.Errorf("AccountEnvelope with no sender address = %v, want ErrNoAddress", err)
	}
	if _, err := mail.AccountEnvelope(site, mailkit.Address{}, mail.KindReset); !errors.Is(err, mail.ErrNoAddress) {
		t.Errorf("AccountEnvelope with no recipient = %v, want ErrNoAddress", err)
	}
	if _, err := mail.BlogEnvelope(mail.Sender{}, mailkit.Address{}, to, mail.KindNewsletter, list); !errors.Is(err, mail.ErrNoAddress) {
		t.Errorf("BlogEnvelope with no sender address = %v, want ErrNoAddress", err)
	}
	if _, err := mail.BlogEnvelope(site, mailkit.Address{}, mailkit.Address{}, mail.KindNewsletter, list); !errors.Is(err, mail.ErrNoAddress) {
		t.Errorf("BlogEnvelope with no recipient = %v, want ErrNoAddress", err)
	}
	bad := []mail.List{
		{},
		{Host: "blog.example", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", Host: "blog.example"},
		{ID: "b 0b", Host: "blog.example", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b>", Host: "blog.example", UnsubscribeURL: list.UnsubscribeURL},
		{ID: ".b0b", Host: "blog.example", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", Host: "blog..example", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", Host: "blog.example.", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", Host: "blog.example:8080", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", Host: "blög.example", UnsubscribeURL: list.UnsubscribeURL},
		{ID: "b0b", Host: "blog.example", UnsubscribeURL: "/_/unsubscribe/x"},
		{ID: "b0b", Host: "blog.example", UnsubscribeURL: "javascript:alert(1)"},
		{ID: "b0b", Host: "blog.example", UnsubscribeURL: "https://blog.example/a b"},
		{ID: "b0b", Host: "blog.example", UnsubscribeURL: "https://blog.example/a>b"},
		{ID: "b0b", Host: "blog.example", UnsubscribeURL: "https://blog.example/a\r\nBcc: x@y.z"},
	}
	for _, l := range bad {
		if _, err := mail.BlogEnvelope(site, mailkit.Address{}, to, mail.KindNewsletter, l); !errors.Is(err, mail.ErrList) {
			t.Errorf("BlogEnvelope(newsletter, %+v) = %v, want ErrList", l, err)
		}
	}
}

// TestHeadersRefuseInjection: a blog's title or a site's name with a
// line break or a NUL is refused, and a subject with them is cleaned to
// one line, so neither ever starts a header line of its own.
func TestHeadersRefuseInjection(t *testing.T) {
	from := address(t, "noreply@site.example")
	to := address(t, "reader@example.org")
	for _, name := range []string{"Notes\r\nBcc: victim@example.org", "Notes\nBcc: x@y.z", "Notes\rX: y", "Notes\x00"} {
		s := mail.Sender{Name: name, Address: from}
		if _, err := mail.AccountEnvelope(s, to, mail.KindReset); !errors.Is(err, mail.ErrSenderName) {
			t.Errorf("AccountEnvelope(name %q) = %v, want ErrSenderName", name, err)
		}
		if _, err := mail.BlogEnvelope(s, mailkit.Address{}, to, mail.KindNewsletter, list); !errors.Is(err, mail.ErrSenderName) {
			t.Errorf("BlogEnvelope(name %q) = %v, want ErrSenderName", name, err)
		}
	}
	for _, subject := range []string{
		"Hello\r\nBcc: victim@example.org",
		"=?utf-8?q?Hi?=\r\n\r\n<script>",
		"a\x00b\x1bc\u0085d\u007fe",
	} {
		got := mail.CleanSubject(subject)
		if strings.ContainsFunc(got, func(r rune) bool { return r < ' ' || r == 0x7f || r >= 0x80 && r < 0xa0 }) {
			t.Errorf("CleanSubject(%q) = %q, which holds a control character", subject, got)
		}
	}
}

// TestCleanSubject: controls become spaces, runs of spaces become one,
// the ends are trimmed, and the subject is cut to 200 characters.
func TestCleanSubject(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"A post", "A post"},
		{"Hello\r\nBcc: victim@example.org", "Hello Bcc: victim@example.org"},
		{"  two   spaces\t\tand tabs  ", "two spaces and tabs"},
		{"a\x00b\u0085c", "a b c"},
		{"bad \xff byte", "bad � byte"},
		{"=?utf-8?q?lookalike?=", "=?utf-8?q?lookalike?="},
		{strings.Repeat("é", 201), strings.Repeat("é", 200)},
		{strings.Repeat("a", 199) + " b", strings.Repeat("a", 199)},
	}
	for _, c := range cases {
		if got := mail.CleanSubject(c.in); got != c.want {
			t.Errorf("CleanSubject(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := mail.CleanSubject(strings.Repeat("日本", 300)); utf8.RuneCountInString(got) != mail.MaxSubjectChars || !utf8.ValidString(got) {
		t.Errorf("CleanSubject of 600 characters = %d characters, want %d", utf8.RuneCountInString(got), mail.MaxSubjectChars)
	}
}

// TestSenderNameCut: a sender's name is cut to 78 characters, on a
// character's boundary, and the List-Id carries the cut name.
func TestSenderNameCut(t *testing.T) {
	from := address(t, "noreply@site.example")
	to := address(t, "reader@example.org")
	long := strings.Repeat("ü", 100)
	e, err := mail.BlogEnvelope(mail.Sender{Name: long, Address: from}, mailkit.Address{}, to, mail.KindNewsletter, list)
	if err != nil {
		t.Fatalf("BlogEnvelope = %v", err)
	}
	want := strings.Repeat("ü", mail.MaxSenderNameChars)
	if e.From.Name != want {
		t.Errorf("From.Name = %q (%d characters), want %d characters", e.From.Name, utf8.RuneCountInString(e.From.Name), mail.MaxSenderNameChars)
	}
	if id := mailkit.ListID(want, list.ID, list.Host); len(e.Headers) == 0 || e.Headers[0] != (mail.Header{Name: "List-Id", Value: id}) {
		t.Errorf("headers = %v, want List-Id %q first", e.Headers, id)
	}
	a, err := mail.AccountEnvelope(mail.Sender{Name: strings.Repeat("x", 80), Address: from}, to, mail.KindReset)
	if err != nil || a.From.Name != strings.Repeat("x", 78) {
		t.Errorf("AccountEnvelope cut = %q, %v; want 78 x", a.From.Name, err)
	}
}
