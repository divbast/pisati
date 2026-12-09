// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit_test

import (
	"errors"
	"strings"
	"testing"
	"unicode"

	"github.com/divbast/pisati/internal/mailkit"
)

// longest is an address of exactly MaxAddressBytes: a local part of
// MaxLocalBytes and a domain of three labels of 63, 63 and 61 bytes.
var longest = strings.Repeat("l", mailkit.MaxLocalBytes) + "@" +
	strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 61)

func TestLongestFixture(t *testing.T) {
	if len(longest) != mailkit.MaxAddressBytes {
		t.Fatalf("longest holds %d bytes, want %d", len(longest), mailkit.MaxAddressBytes)
	}
}

// TestParseAddressTable checks what ParseAddress keeps, how it writes what
// it keeps, and the reason it gives for what it refuses.
func TestParseAddressTable(t *testing.T) {
	kept := []struct {
		in, str, fold, domain string
	}{
		{"a@example.org", "a@example.org", "a@example.org", "example.org"},
		{"A.B+tag@Example.ORG", "A.B+tag@example.org", "a.b+tag@example.org", "example.org"},
		{"user@bücher.example", "user@xn--bcher-kva.example", "user@xn--bcher-kva.example", "xn--bcher-kva.example"},
		{"user@XN--BCHER-KVA.example", "user@xn--bcher-kva.example", "user@xn--bcher-kva.example", "xn--bcher-kva.example"},
		{"!#$%&'*+-/=?^_`{|}~@x.org", "!#$%&'*+-/=?^_`{|}~@x.org", "!#$%&'*+-/=?^_`{|}~@x.org", "x.org"},
		{longest, longest, longest, longest[mailkit.MaxLocalBytes+1:]},
	}
	for _, c := range kept {
		a, err := mailkit.ParseAddress(c.in)
		if err != nil {
			t.Errorf("ParseAddress(%q) = %v, want it kept", c.in, err)
			continue
		}
		if got := a.String(); got != c.str {
			t.Errorf("ParseAddress(%q).String() = %q, want %q", c.in, got, c.str)
		}
		if got := a.Fold(); got != c.fold {
			t.Errorf("ParseAddress(%q).Fold() = %q, want %q", c.in, got, c.fold)
		}
		if got := a.Domain(); got != c.domain {
			t.Errorf("ParseAddress(%q).Domain() = %q, want %q", c.in, got, c.domain)
		}
		if a.IsZero() {
			t.Errorf("ParseAddress(%q) is the zero Address", c.in)
		}
		if !a.ASCII() {
			t.Errorf("ParseAddress(%q).ASCII() = false, want true", c.in)
		}
	}

	refused := []struct {
		in   string
		want mailkit.AddressReason
	}{
		{"Name <a@b.org>", mailkit.ReasonDisplayName},
		{"a@b.org (c)", mailkit.ReasonDisplayName},
		{"<a@b.org>", mailkit.ReasonDisplayName},
		{"a@b.org ()", mailkit.ReasonDisplayName},
		{`"a b"@x.org`, mailkit.ReasonQuoted},
		{`"a"@x.org`, mailkit.ReasonQuoted},
		{`"a\"b"@x.org`, mailkit.ReasonQuoted},
		{strings.Repeat("l", mailkit.MaxLocalBytes+1) + "@x.org", mailkit.ReasonLocalTooLong},
		{strings.Repeat("ö", 33) + "@x.org", mailkit.ReasonLocalTooLong},
		{longest + "c", mailkit.ReasonTooLong},
		{strings.Repeat("l", mailkit.MaxLocalBytes) + "@" + strings.Repeat("d.", 95) + "org", mailkit.ReasonTooLong},
		{"a@.x.org", mailkit.ReasonDomain},
		{"a@x,y.org", mailkit.ReasonDomain},
		{"a@", mailkit.ReasonSyntax},
		{"a@x org", mailkit.ReasonSyntax},
		{"a b@x..org", mailkit.ReasonSyntax},
		{"a@localhost", mailkit.ReasonDomain},
		{"a@x..org", mailkit.ReasonDomain},
		{"a@-x.org", mailkit.ReasonDomain},
		{"a@x-.org", mailkit.ReasonDomain},
		{"a@x.org.", mailkit.ReasonDomain},
		{"a@x_y.org", mailkit.ReasonDomain},
		{"a@" + strings.Repeat("d", 64) + ".org", mailkit.ReasonDomain},
		{"a@xn--a.org", mailkit.ReasonDomain},
		{"a@[127.0.0.1]", mailkit.ReasonIPLiteral},
		{"a@[IPv6:::1]", mailkit.ReasonIPLiteral},
		{"a@b.org\r\nBcc: c@d.org", mailkit.ReasonSyntax},
		{"a", mailkit.ReasonSyntax},
		{"@x.org", mailkit.ReasonSyntax},
		{"", mailkit.ReasonSyntax},
		{" a@x.org", mailkit.ReasonSyntax},
		{"a@x.org ", mailkit.ReasonSyntax},
		{"a..b@x.org", mailkit.ReasonSyntax},
		{".a@x.org", mailkit.ReasonSyntax},
		{"a.@x.org", mailkit.ReasonSyntax},
		{"a@b@x.org", mailkit.ReasonSyntax},
		{"a\xff@x.org", mailkit.ReasonSyntax},
		{"a\u037eb@x.org", mailkit.ReasonSyntax},
		{"a, b@x.org", mailkit.ReasonSyntax},
	}
	for _, c := range refused {
		a, err := mailkit.ParseAddress(c.in)
		checkRefused(t, c.in, a, err, c.want)
	}
}

// checkRefused fails t unless ParseAddress(in) gave the zero Address and an
// *AddressError with the reason want, which wraps ErrAddress.
func checkRefused(t *testing.T, in string, a mailkit.Address, err error, want mailkit.AddressReason) {
	t.Helper()
	if err == nil {
		t.Errorf("ParseAddress(%q) kept it as %q, want it refused: %v", in, a.String(), want)
		return
	}
	if !a.IsZero() {
		t.Errorf("ParseAddress(%q) refused it but gave %q", in, a.String())
	}
	if !errors.Is(err, mailkit.ErrAddress) {
		t.Errorf("ParseAddress(%q) = %v, which does not wrap ErrAddress", in, err)
	}
	ae, ok := errors.AsType[*mailkit.AddressError](err)
	if !ok {
		t.Errorf("ParseAddress(%q) = %v, not an *AddressError", in, err)
		return
	}
	if ae.Reason != want {
		t.Errorf("ParseAddress(%q) refused it for %v, want %v", in, ae.Reason, want)
	}
	if len(in) >= 4 && strings.Contains(err.Error(), in) {
		t.Errorf("ParseAddress(%q) = %q, which repeats the input", in, err.Error())
	}
}

// TestUTF8LocalParts checks that a local part in UTF-8 is kept in NFC, and
// that a control, format or space character in it is refused.
func TestUTF8LocalParts(t *testing.T) {
	composed, err := mailkit.ParseAddress("jöran@x.org")
	if err != nil {
		t.Fatalf("ParseAddress(jöran@x.org) = %v, want it kept", err)
	}
	if composed.String() != "jöran@x.org" {
		t.Errorf("String() = %q, want %q", composed.String(), "jöran@x.org")
	}
	if composed.ASCII() {
		t.Errorf("ParseAddress(jöran@x.org).ASCII() = true, want false")
	}
	decomposed, err := mailkit.ParseAddress("jo\u0308ran@x.org")
	if err != nil {
		t.Fatalf("ParseAddress(decomposed jöran) = %v, want it kept", err)
	}
	if decomposed != composed {
		t.Errorf("the decomposed form gives %q, the composed %q", decomposed.String(), composed.String())
	}
	if decomposed.Fold() != composed.Fold() {
		t.Errorf("the decomposed form folds to %q, the composed to %q", decomposed.Fold(), composed.Fold())
	}
	upper, err := mailkit.ParseAddress("JO\u0308RAN@X.ORG")
	if err != nil {
		t.Fatalf("ParseAddress(JÖRAN@X.ORG) = %v, want it kept", err)
	}
	if upper.Fold() != "jöran@x.org" {
		t.Errorf("JÖRAN@X.ORG folds to %q, want %q", upper.Fold(), "jöran@x.org")
	}
	if upper.String() != "JÖRAN@x.org" {
		t.Errorf("JÖRAN@X.ORG is written %q, want %q", upper.String(), "JÖRAN@x.org")
	}

	for _, r := range []string{"\u0085", "\u2028", "\u2029", "\u00a0", "\u3000", "\u200b", "\u200e", "\u202e", "\ufeff", "\u0000", "\u007f", "\t"} {
		in := "jo" + r + "ran@x.org"
		a, err := mailkit.ParseAddress(in)
		checkRefused(t, in, a, err, mailkit.ReasonSyntax)
	}
}

// TestFoldIsIdempotent checks that an address's Fold, parsed, folds to
// itself.
func TestFoldIsIdempotent(t *testing.T) {
	for _, in := range []string{"a@example.org", "A.B+tag@Example.ORG", "JO\u0308RAN@B\u00dcCHER.example", "Ǆ@x.org", "ΣΑΣ@x.org", "\u212a@x.org", longest} {
		a, err := mailkit.ParseAddress(in)
		if err != nil {
			t.Fatalf("ParseAddress(%q) = %v", in, err)
		}
		checkFold(t, a)
	}
}

// checkFold fails t unless a's Fold parses to an address whose String and
// Fold are both that Fold.
func checkFold(t *testing.T, a mailkit.Address) {
	t.Helper()
	f := a.Fold()
	b, err := mailkit.ParseAddress(f)
	if err != nil {
		t.Fatalf("the Fold %q of %q does not parse: %v", f, a.String(), err)
	}
	if b.String() != f || b.Fold() != f {
		t.Fatalf("the Fold %q of %q parses to %q, folding to %q", f, a.String(), b.String(), b.Fold())
	}
}

// TestFoldFitsTheLimits checks that the limits hold for the Fold as well
// as for the address as given, so that every kept address's Fold parses:
// U+023A takes two bytes and its lower case, U+2C65, three.
func TestFoldFitsTheLimits(t *testing.T) {
	for _, c := range []struct {
		in   string
		want mailkit.AddressReason
	}{
		{growingLocal, mailkit.ReasonLocalTooLong},
		{growingAddress, mailkit.ReasonTooLong},
	} {
		a, err := mailkit.ParseAddress(c.in)
		checkRefused(t, c.in, a, err, c.want)
	}
	fits := strings.Repeat("\u023a", 21) + "@x.org"
	a, err := mailkit.ParseAddress(fits)
	if err != nil {
		t.Fatalf("ParseAddress(%q) = %v, want it kept", fits, err)
	}
	checkFold(t, a)
}

// growingLocal is a local part of MaxLocalBytes whose lower case holds
// 96 bytes.
var growingLocal = strings.Repeat("\u023a", 32) + "@x.org"

// growingAddress is an address of 234 bytes whose Fold holds 255: a local
// part of 42 bytes that grows to 63, and a domain of 191.
var growingAddress = strings.Repeat("\u023a", 21) + "@" +
	strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63)

// TestStringParsesToItself checks that an address's String parses to an
// equal Address.
func TestStringParsesToItself(t *testing.T) {
	for _, in := range []string{"a@example.org", "A.B+tag@Example.ORG", "user@bücher.example", "jo\u0308ran@x.org", "\u212a@x.org", longest} {
		a, err := mailkit.ParseAddress(in)
		if err != nil {
			t.Fatalf("ParseAddress(%q) = %v", in, err)
		}
		checkString(t, a)
	}
}

// checkString fails t unless a's String parses to a.
func checkString(t *testing.T, a mailkit.Address) {
	t.Helper()
	b, err := mailkit.ParseAddress(a.String())
	if err != nil {
		t.Fatalf("String %q does not parse: %v", a.String(), err)
	}
	if b != a {
		t.Fatalf("String %q parses to %q", a.String(), b.String())
	}
}

// TestZeroAddress checks that the zero Address is none.
func TestZeroAddress(t *testing.T) {
	var a mailkit.Address
	if !a.IsZero() || a.String() != "" || a.Fold() != "" || a.Domain() != "" || !a.ASCII() {
		t.Fatalf("the zero Address is %q, %q, %q, IsZero %t, ASCII %t", a.String(), a.Fold(), a.Domain(), a.IsZero(), a.ASCII())
	}
}

// TestReasonText checks that every reason, and the unspecified one, has
// its own text in the error.
func TestReasonText(t *testing.T) {
	seen := map[string]mailkit.AddressReason{}
	for _, r := range []mailkit.AddressReason{
		0, mailkit.ReasonSyntax, mailkit.ReasonDisplayName, mailkit.ReasonQuoted, mailkit.ReasonLocalTooLong,
		mailkit.ReasonTooLong, mailkit.ReasonDomain, mailkit.ReasonIPLiteral, mailkit.ReasonIPLiteral + 1,
	} {
		msg := (&mailkit.AddressError{Reason: r}).Error()
		if !strings.HasPrefix(msg, mailkit.ErrAddress.Error()) {
			t.Errorf("reason %d gives %q, which does not start with ErrAddress's text", r, msg)
		}
		if other, dup := seen[msg]; dup && r <= mailkit.ReasonIPLiteral {
			t.Errorf("reasons %d and %d both give %q", other, r, msg)
		}
		seen[msg] = r
	}
}

// FuzzParseAddress holds ParseAddress's promises for any input: it never
// panics; it gives an *AddressError and the zero Address, or an Address and
// no error; a kept address's String parses to an equal Address, and its
// Fold to an address that folds to itself; and String and Fold never hold
// CR, LF, a space or a control character.
func FuzzParseAddress(f *testing.F) {
	for _, s := range []string{
		"a@example.org", "A.B+tag@Example.ORG", "user@bücher.example", "jo\u0308ran@x.org",
		"Name <a@b.org>", "a@b.org (c)", `"a b"@x.org`, "a@[127.0.0.1]", "a@x..org", "a@-x.org",
		"a@b.org\r\nBcc: c@d.org", "a\u0085b@x.org", "a\u2028b@x.org", "\u212a@x.org", "a\u037eb@x.org",
		"", "@", "a@xn--bcher-kva.example", longest, "l" + longest,
		growingLocal, growingAddress,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		a, err := mailkit.ParseAddress(s)
		if err != nil {
			if _, ok := errors.AsType[*mailkit.AddressError](err); !ok || !a.IsZero() {
				t.Fatalf("ParseAddress(%q) = %q, %v", s, a.String(), err)
			}
			return
		}
		if a.IsZero() {
			t.Fatalf("ParseAddress(%q) kept the zero Address", s)
		}
		for _, out := range []string{a.String(), a.Fold()} {
			if i := strings.IndexFunc(out, func(r rune) bool { return r == ' ' || unicode.IsControl(r) }); i >= 0 {
				t.Fatalf("ParseAddress(%q) gave %q, with a space or control character at %d", s, out, i)
			}
			if len(out) > mailkit.MaxAddressBytes {
				t.Fatalf("ParseAddress(%q) gave %q, of %d bytes", s, out, len(out))
			}
		}
		checkString(t, a)
		checkFold(t, a)
	})
}
