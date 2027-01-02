// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit

import (
	"errors"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"golang.org/x/text/unicode/norm"
)

// The limits on an address's length, in bytes, as RFC 5321 section
// 4.5.3.1 sets them for the local part and for the path, less its angle
// brackets.
const (
	// MaxLocalBytes is the most bytes a local part holds, in NFC, in the
	// case given and as the Fold writes it.
	MaxLocalBytes = 64
	// MaxAddressBytes is the most bytes a whole address holds: the local
	// part in NFC, the @ and the domain in ASCII, with the local part
	// in the case given and as the Fold writes it.
	MaxAddressBytes = 254
)

// maxLabelBytes is the most bytes one label of a domain holds, as RFC
// 1035 section 2.3.4 sets it.
const maxLabelBytes = 63

// ErrAddress is the error every refusal of ParseAddress wraps.
var ErrAddress = errors.New("mailkit: not a usable mail address")

// AddressReason says why ParseAddress refused an address. The zero
// AddressReason is unspecified: ParseAddress never gives it.
type AddressReason int

// The reasons ParseAddress gives.
const (
	_ AddressReason = iota
	// ReasonSyntax is text that is not one address written as
	// local-part@domain: no @, an empty part, a stray character, a space,
	// a line break or another control or format character, or text that
	// is not UTF-8.
	ReasonSyntax
	// ReasonDisplayName is an address with a display name, a comment or
	// angle brackets around it, as in "Name <a@example.org>".
	ReasonDisplayName
	// ReasonQuoted is an address whose local part is a quoted string, as
	// in "a b"@example.org.
	ReasonQuoted
	// ReasonLocalTooLong is a local part over MaxLocalBytes, in the case given
	// or as the Fold writes it.
	ReasonLocalTooLong
	// ReasonTooLong is an address over MaxAddressBytes, in the case given or
	// as the Fold writes it.
	ReasonTooLong
	// ReasonDomain is a domain IDNA refuses, as given or in the ASCII form
	// it writes for it, or one without a dot, with an empty label or with
	// a label over 63 bytes.
	ReasonDomain
	// ReasonIPLiteral is an address whose domain is an IP address in
	// square brackets, as in a@[192.0.2.1].
	ReasonIPLiteral
)

// String names the reason in a few words.
func (r AddressReason) String() string {
	switch r {
	case ReasonSyntax:
		return "not written as local-part@domain"
	case ReasonDisplayName:
		return "has a display name or a comment"
	case ReasonQuoted:
		return "has a quoted local part"
	case ReasonLocalTooLong:
		return "local part too long"
	case ReasonTooLong:
		return "address too long"
	case ReasonDomain:
		return "not a usable domain"
	case ReasonIPLiteral:
		return "has an IP address for a domain"
	default:
		return "unspecified reason"
	}
}

// AddressError is the error ParseAddress gives when it refuses an
// address. It wraps ErrAddress, and its text never holds the address.
type AddressError struct {
	// Reason says why the address was refused.
	Reason AddressReason
}

// Error returns ErrAddress's text and the reason.
func (e *AddressError) Error() string {
	return ErrAddress.Error() + ": " + e.Reason.String()
}

// Unwrap returns ErrAddress.
func (e *AddressError) Unwrap() error {
	return ErrAddress
}

// Address is one mail address that ParseAddress kept: a local part in
// NFC with no quoting, and a domain in ASCII, lower-case. The zero Address
// is none.
type Address struct {
	// local is the local part as it was typed, in NFC.
	local string
	// domain is the domain as IDNA's ToASCII gives it, lower-case.
	domain string
}

// ParseAddress reads s as one bare address, local-part@domain, and gives
// the Address or an *AddressError saying why it refused it.
//
// It refuses a display name, a comment, angle brackets, a quoted local
// part, a domain in square brackets, and any space, control or format
// character in the local part. It keeps a local part in UTF-8, in NFC; the
// mail to such an address needs SMTPUTF8 (see [Address.ASCII]). It writes
// the domain in ASCII with IDNA's lookup profile, which also refuses a
// label that starts or ends with a hyphen and any character other than a
// letter, a digit or a hyphen, and a domain whose ASCII form IDNA refuses
// when it reads it back. It refuses a local part over MaxLocalBytes
// and a whole address over MaxAddressBytes, in the case given or as the
// Fold writes it, so that the Fold of every address it keeps
// parses too; and it refuses a domain without a dot, with an empty label
// or with a label over 63 bytes.
func ParseAddress(s string) (Address, error) {
	if !utf8.ValidString(s) {
		return Address{}, refuse(ReasonSyntax)
	}
	parsed, err := mail.ParseAddress(s)
	if err != nil {
		return Address{}, refuse(unparsed(s))
	}
	at := strings.LastIndexByte(parsed.Address, '@')
	if at < 0 {
		return Address{}, refuse(ReasonSyntax)
	}
	local, domain := parsed.Address[:at], parsed.Address[at+1:]
	if r, refused := shape(s, parsed, domain); refused {
		return Address{}, refuse(r)
	}
	if strings.HasPrefix(domain, "[") {
		return Address{}, refuse(ReasonIPLiteral)
	}
	local = norm.NFC.String(local)
	if !dotAtom(local) {
		return Address{}, refuse(ReasonSyntax)
	}
	// The Fold can take more bytes than the given case, as U+023A takes
	// two and its lower case, U+2C65, three, so the limits hold for the
	// longer of the two, and every kept address's Fold parses too.
	localBytes := max(len(local), len(foldLocal(local)))
	if localBytes > MaxLocalBytes {
		return Address{}, refuse(ReasonLocalTooLong)
	}
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return Address{}, refuse(ReasonDomain)
	}
	ascii = strings.ToLower(ascii)
	// IDNA checks the bidi rule on the labels as given, before it maps
	// them, so the alef symbol, a left-to-right letter, passes beside a
	// label that starts with a digit, though the A-label it maps to, the
	// Hebrew alef, does not. Reading the ASCII back keeps only a domain
	// whose String parses too.
	if again, err := idna.Lookup.ToASCII(ascii); err != nil || again != ascii || !hostName(ascii) {
		return Address{}, refuse(ReasonDomain)
	}
	if localBytes+1+len(ascii) > MaxAddressBytes {
		return Address{}, refuse(ReasonTooLong)
	}
	return Address{local: local, domain: ascii}, nil
}

// unparsed gives the reason for s, which net/mail refused: ReasonDomain
// when the text before its last @ is a usable local part and the text
// after it is one word, as in a@x..org, where net/mail refuses the empty
// label; ReasonSyntax otherwise.
func unparsed(s string) AddressReason {
	at := strings.LastIndexByte(s, '@')
	if at < 0 || !dotAtom(norm.NFC.String(s[:at])) {
		return ReasonSyntax
	}
	domain := s[at+1:]
	if domain == "" || strings.IndexFunc(domain, gap) >= 0 {
		return ReasonSyntax
	}
	return ReasonDomain
}

// gap reports whether r ends a word: an @, or a space, control or format
// character.
func gap(r rune) bool {
	return r == '@' || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zs, unicode.Zl, unicode.Zp)
}

// refuse gives the error ParseAddress returns for r.
func refuse(r AddressReason) error {
	return &AddressError{Reason: r}
}

// shape reports why s, which net/mail read as parsed, is not written as a
// bare address, and true; or false when it is. domain is parsed's domain.
func shape(s string, parsed *mail.Address, domain string) (AddressReason, bool) {
	switch {
	case parsed.Name != "":
		return ReasonDisplayName, true
	case s == parsed.Address:
		return 0, false
	case quotedLocal(s, domain):
		return ReasonQuoted, true
	case strings.ContainsAny(s, "<("):
		return ReasonDisplayName, true
	default:
		return ReasonSyntax, true
	}
}

// quotedLocal reports whether s is a quoted string followed by @ and
// domain, and nothing else.
func quotedLocal(s, domain string) bool {
	if !strings.HasPrefix(s, `"`) {
		return false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return s[i+1:] == "@"+domain
		}
	}
	return false
}

// atextSpecials are the ASCII characters other than letters and digits
// that RFC 5322's atext allows.
const atextSpecials = "!#$%&'*+-/=?^_`{|}~"

// dotAtom reports whether local is a dot-string of RFC 5321 as RFC 6531
// extends it: atoms of atext or of UTF-8 characters that are not spaces,
// controls or format characters, joined by single dots. net/mail allows
// more: dots at the ends or doubled. NFC can also turn a character into an
// ASCII one atext does not allow, as U+037E becomes ";", so the check runs
// on the normalised text.
func dotAtom(local string) bool {
	if local == "" || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	for _, r := range local {
		if !atomRune(r) {
			return false
		}
	}
	return true
}

// atomRune reports whether r may stand in an atom of a local part.
func atomRune(r rune) bool {
	if r < utf8.RuneSelf {
		return r == '.' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' ||
			strings.ContainsRune(atextSpecials, r)
	}
	return !gap(r)
}

// hostName reports whether domain, in ASCII and lower-case, has at least
// one dot and labels of 1 to 63 letters, digits and hyphens, none starting
// or ending with a hyphen, the last no number, decimal or hex after 0x: a
// domain that ends in one is an IP address, which no mail reaches without
// its brackets.
func hostName(domain string) bool {
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > maxLabelBytes || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := range len(l) {
			c := l[i]
			if c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
				return false
			}
		}
	}
	last, digits := labels[len(labels)-1], "0123456789"
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		last, digits = hex, "0123456789abcdef"
	}
	return strings.Trim(last, digits) != ""
}

// String returns the address as it is sent: the local part as it was
// typed, in NFC, then @ and the domain in ASCII. It returns "" for the
// zero Address.
func (a Address) String() string {
	if a.IsZero() {
		return ""
	}
	return a.local + "@" + a.domain
}

// Fold returns String with the local part lower-cased and then put in
// NFC again, so that every way of writing one address gives the same
// Fold. ParseAddress reads a Fold back as an Address whose Fold is
// itself. It returns "" for the zero Address.
func (a Address) Fold() string {
	if a.IsZero() {
		return ""
	}
	return foldLocal(a.local) + "@" + a.domain
}

// foldLocal gives the Fold of local, a local part in NFC: lower-cased,
// then in NFC again. Lower case can undo NFC: T and a combining diaeresis
// is NFC, as no capital T with a diaeresis is encoded, but t and the
// diaeresis compose to U+1E97. Without the second NFC that Fold would
// differ from the Fold of U+1E97 typed as such, and would not fold to
// itself once parsed.
func foldLocal(local string) string {
	return norm.NFC.String(strings.ToLower(local))
}

// Domain returns the domain in ASCII, lower-case, or "" for the zero
// Address.
func (a Address) Domain() string {
	return a.domain
}

// IsZero reports whether a is the zero Address.
func (a Address) IsZero() bool {
	return a.local == ""
}

// ASCII reports whether the local part is ASCII, so that a message to the
// address needs no SMTPUTF8. It is true for the zero Address.
func (a Address) ASCII() bool {
	for i := range len(a.local) {
		if a.local[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
